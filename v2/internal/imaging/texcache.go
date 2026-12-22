package imaging

import (
	"container/list"
	"errors"
	"image"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"
	"picman/internal/darwin"
	"picman/internal/library"
	"picman/internal/protocol"
)

type texEntry struct {
	key        string
	bitmap     *ui.Bitmap
	width      int
	height     int
	bytes      int64
	loadedAt   time.Time
	releasedPx bool
	// reqPx is the long edge this texture was decoded for; exhausted is set when
	// the decoder returned less than asked (the thumbnail itself is that small),
	// so asking for a sharper copy would be pointless.
	reqPx     int
	exhausted bool
	lruElem   *list.Element
	lruGen    uint64
	lastUsed  atomic.Uint64
}

type decodeJob struct {
	request   uint64
	key       string
	path      string
	thumbPath string
	maxPx     int
	needMeta  bool
	prefetch  bool
	frameGen  uint64
	at        time.Time // when it was queued
}

// DecodedMeta carries asynchronously discovered dimensions, ThumbHash & OKLab palette back to the catalog.
type DecodedMeta struct {
	Path      string
	Key       string
	Width     uint32
	Height    uint32
	ThumbHash string
	Palette   []protocol.ColorSwatch
}

// RecommendedTextureBudget computes a balanced Apple Silicon Unified Memory GPU texture cap.
// Keeps RAM low while avoiding LRU thrashing during 120Hz scrolling.
func RecommendedTextureBudget() int64 {
	memGB := darwin.SystemMemoryBytes() / (1024 * 1024 * 1024)
	// Textures are decoded at on-screen pixel size. Measured on a 1,500-image
	// library (1440x900 @2x): the on-screen working set peaks at ~17-27 MB, so
	// these caps hold 3-5 screens of tiles for instant scroll-back; re-decoding
	// a 720 px HEIC thumbnail beyond that costs a few ms off the main thread. Each texture
	// also keeps one CPU copy (mygo cannot re-create pixels from HEIC data), so
	// real memory is about twice the cap.
	switch {
	case memGB >= 24:
		return 128 * 1024 * 1024
	case memGB >= 16:
		return 96 * 1024 * 1024
	default:
		return 64 * 1024 * 1024
	}
}

// TextureCache manages bounded-memory Metal GPU textures decoded off the main thread.
// Apple Silicon optimizations:
//   - RWMutex + atomic second-chance LRU: 120Hz UI cache hits NEVER contend on an exclusive write lock.
//   - Dual-tier LIFO priority queues: visible viewport tiles ALWAYS preempt off-screen predictive prefetch jobs.
//   - Single-open ImageIO decode + dimension probe (no redundant os.Stat or double file opens).
//   - sync.Cond idle blocking: 0.0% idle CPU when no decodes are queued.
//   - 8ms (120Hz) notification coalescing: multiple worker completions trigger 1 single Metal repaint per frame.
type TextureCache struct {
	maxBytes int64
	onBatch  func(metas []*DecodedMeta)

	mu            sync.RWMutex
	cond          *sync.Cond
	libraryRoot   string
	entries       map[string]*texEntry
	lru           *list.List
	usedBytes     int64
	request       uint64
	pending       map[string]uint64
	failed        map[string]bool
	stack         []decodeJob // High-priority LIFO stack for on-screen visible tiles
	prefetchStack []decodeJob // Low-priority LIFO stack for ahead-of-scroll prefetch
	closed        bool

	currentGen atomic.Uint64
	decodedCt  atomic.Int64
	droppedCt  atomic.Int64

	// 8ms frame-coalesced repaint batching
	notifyMu     sync.Mutex
	pendingMetas []*DecodedMeta
	notifyTimer  *time.Timer
}

func NewTextureCache(maxBytes int64, onBatch func(metas []*DecodedMeta)) *TextureCache {
	if maxBytes <= 0 {
		maxBytes = RecommendedTextureBudget()
	}
	tc := &TextureCache{
		maxBytes:      maxBytes,
		onBatch:       onBatch,
		entries:       make(map[string]*texEntry, 512),
		lru:           list.New(),
		pending:       make(map[string]uint64, 160),
		failed:        make(map[string]bool, 64),
		stack:         make([]decodeJob, 0, 128),
		prefetchStack: make([]decodeJob, 0, 64),
	}
	tc.cond = sync.NewCond(&tc.mu)

	// Scale across Apple Silicon P-cores / Media Engine without saturating memory bandwidth.
	workers := min(max(4, runtime.NumCPU()-2), 8)
	for i := 0; i < workers; i++ {
		go tc.worker()
	}
	return tc
}

// BeginFrame records the active paint frame generation so stale off-screen jobs can be dropped.
func (tc *TextureCache) BeginFrame(gen uint64) {
	tc.currentGen.Store(gen)
}

// SetLibraryRoot binds the active library root so pack:// thumbnails read via O(1) POSIX pread.
func (tc *TextureCache) SetLibraryRoot(root string) {
	tc.mu.Lock()
	tc.libraryRoot = root
	tc.mu.Unlock()
}

func (tc *TextureCache) Close() {
	tc.mu.Lock()
	if !tc.closed {
		tc.closed = true
		tc.stack = nil
		tc.prefetchStack = nil
		tc.cond.Broadcast()
	}
	tc.mu.Unlock()

	tc.notifyMu.Lock()
	if tc.notifyTimer != nil {
		tc.notifyTimer.Stop()
		tc.notifyTimer = nil
	}
	tc.notifyMu.Unlock()
}

func (tc *TextureCache) Clear() {
	tc.mu.Lock()
	tc.entries = make(map[string]*texEntry, 512)
	tc.lru = list.New()
	tc.usedBytes = 0
	tc.pending = make(map[string]uint64, 160)
	tc.failed = make(map[string]bool, 64)
	tc.stack = tc.stack[:0]
	tc.prefetchStack = tc.prefetchStack[:0]
	tc.mu.Unlock()
}

// TrimTo shrinks the resident GPU texture LRU down to targetBytes (e.g. when window hides/goes idle).
func (tc *TextureCache) TrimTo(targetBytes int64) {
	tc.mu.Lock()
	tc.evictToLocked(targetBytes)
	tc.mu.Unlock()
}

func (tc *TextureCache) Invalidate(key string) {
	tc.mu.Lock()
	if ent, ok := tc.entries[key]; ok {
		tc.lru.Remove(ent.lruElem)
		tc.usedBytes -= ent.bytes
		delete(tc.entries, key)
	}
	delete(tc.failed, key)
	delete(tc.pending, key)
	tc.mu.Unlock()
}

const (
	visibleJobTTL  = 250 * time.Millisecond
	prefetchJobTTL = 2 * time.Second
)

// SourceImproved tells the cache that a sharper source now exists for key (a
// thumbnail was regenerated at a higher standard). The current texture keeps
// drawing, but the next Get that needs more pixels re-decodes instead of
// treating the old, smaller texture as the best available.
func (tc *TextureCache) SourceImproved(key string) {
	tc.mu.Lock()
	if ent, ok := tc.entries[key]; ok && ent.exhausted {
		ent.exhausted = false
		ent.reqPx = max(ent.width, ent.height)
	}
	delete(tc.failed, key)
	tc.mu.Unlock()
}

// GetFast checks whether a bitmap is already decoded and resident in cache without enqueuing work.
func (tc *TextureCache) GetFast(key string) (*ui.Bitmap, time.Time, bool) {
	gen := tc.currentGen.Load()
	tc.mu.RLock()
	ent, ok := tc.entries[key]
	if ok {
		ent.lastUsed.Store(gen)
		bmp := ent.bitmap
		loaded := ent.loadedAt
		tc.mu.RUnlock()
		return bmp, loaded, true
	}
	tc.mu.RUnlock()
	return nil, time.Time{}, false
}

// Get returns a ready GPU bitmap and load timestamp, or pushes a high-priority LIFO decode job.
func (tc *TextureCache) Get(key, sourcePath, thumbPath string, maxPx int, needMeta bool) (*ui.Bitmap, time.Time, bool) {
	gen := tc.currentGen.Load()

	// Fast read-only path: zero exclusive lock contention during 120Hz scrolling!
	tc.mu.RLock()
	var (
		have    *ui.Bitmap
		haveAt  time.Time
		upgrade bool
	)
	if ent, ok := tc.entries[key]; ok {
		ent.lastUsed.Store(gen)
		have, haveAt = ent.bitmap, ent.loadedAt
		upgrade = needsUpgrade(ent, maxPx) && tc.pending[key] == 0 && !tc.failed[key] && !tc.closed
		if !upgrade {
			tc.mu.RUnlock()
			return have, haveAt, true
		}
	} else if tc.closed || tc.pending[key] != 0 || tc.failed[key] {
		tc.mu.RUnlock()
		return nil, time.Time{}, false
	}
	tc.mu.RUnlock()

	// Slow path: enqueue a high-priority visible job — a first decode on a miss, or a
	// sharper re-decode when the tile grew (density slider, wider inspector, Retina
	// move). The current texture keeps being drawn until the sharper one lands.
	tc.mu.Lock()
	if ent, ok := tc.entries[key]; ok {
		ent.lastUsed.Store(gen)
		have, haveAt = ent.bitmap, ent.loadedAt
		if !needsUpgrade(ent, maxPx) || tc.pending[key] != 0 || tc.failed[key] || tc.closed {
			tc.mu.Unlock()
			return have, haveAt, true
		}
	} else if tc.closed || tc.pending[key] != 0 || tc.failed[key] {
		tc.mu.Unlock()
		return nil, time.Time{}, false
	}

	const maxQueued = 128
	if len(tc.stack) >= maxQueued {
		drop := tc.stack[0]
		if tc.pending[drop.key] == drop.request {
			delete(tc.pending, drop.key)
		}
		copy(tc.stack, tc.stack[1:])
		tc.stack = tc.stack[:len(tc.stack)-1]
		tc.droppedCt.Add(1)
	}
	tc.request++
	tc.pending[key] = tc.request
	tc.stack = append(tc.stack, decodeJob{
		request:   tc.request,
		key:       key,
		path:      sourcePath,
		thumbPath: thumbPath,
		maxPx:     maxPx,
		needMeta:  needMeta && have == nil,
		frameGen:  gen,
		at:        time.Now(),
	})
	tc.cond.Signal()
	tc.mu.Unlock()
	return have, haveAt, have != nil
}

// needsUpgrade reports whether a cached texture is clearly softer than a tile
// now asking for maxPx. The 1.25x hysteresis keeps small layout jitter from
// re-decoding, and an exhausted texture is already as sharp as its source.
func needsUpgrade(ent *texEntry, maxPx int) bool {
	return !ent.exhausted && ent.reqPx > 0 && float64(maxPx) > float64(ent.reqPx)*1.25
}

// Prefetch enqueues a low-priority decode job for tiles just outside the viewport in the scroll direction.
// Prefetch jobs never preempt visible on-screen tiles and are bounded to avoid memory/CPU waste.
func (tc *TextureCache) Prefetch(key, sourcePath, thumbPath string, maxPx int, needMeta bool) {
	gen := tc.currentGen.Load()

	tc.mu.RLock()
	if tc.closed || tc.entries[key] != nil || tc.pending[key] != 0 || tc.failed[key] {
		tc.mu.RUnlock()
		return
	}
	tc.mu.RUnlock()

	tc.mu.Lock()
	if tc.closed || tc.entries[key] != nil || tc.pending[key] != 0 || tc.failed[key] {
		tc.mu.Unlock()
		return
	}
	const maxPrefetch = 144 // ~2.5 screens ahead/behind plus a hovered place
	if len(tc.prefetchStack) >= maxPrefetch {
		drop := tc.prefetchStack[0]
		if tc.pending[drop.key] == drop.request {
			delete(tc.pending, drop.key)
		}
		copy(tc.prefetchStack, tc.prefetchStack[1:])
		tc.prefetchStack = tc.prefetchStack[:len(tc.prefetchStack)-1]
	}
	tc.request++
	tc.pending[key] = tc.request
	tc.prefetchStack = append(tc.prefetchStack, decodeJob{
		request:   tc.request,
		key:       key,
		path:      sourcePath,
		thumbPath: thumbPath,
		maxPx:     maxPx,
		needMeta:  needMeta,
		prefetch:  true,
		frameGen:  gen,
		at:        time.Now(),
	})
	tc.cond.Signal()
	tc.mu.Unlock()
}

// MarkDrawn releases CPU-side pixel buffers immediately once Metal has uploaded the texture.
func (tc *TextureCache) MarkDrawn(key string) {
	tc.mu.Lock()
	if ent, ok := tc.entries[key]; ok && !ent.releasedPx {
		ent.bitmap.ReleasePixels()
		ent.releasedPx = true
	}
	tc.mu.Unlock()
}

func (tc *TextureCache) Stats() (count int, usedBytes int64, totalDecoded int64) {
	tc.mu.RLock()
	count = len(tc.entries)
	usedBytes = tc.usedBytes
	tc.mu.RUnlock()
	return count, usedBytes, tc.decodedCt.Load()
}

func (tc *TextureCache) popJob() (decodeJob, bool) {
	tc.mu.Lock()
	defer tc.mu.Unlock()
	for {
		for len(tc.stack) == 0 && len(tc.prefetchStack) == 0 && !tc.closed {
			tc.cond.Wait()
		}
		if tc.closed {
			return decodeJob{}, false
		}
		var job decodeJob
		if len(tc.stack) > 0 {
			// High priority LIFO: newest visible viewport tile first!
			last := len(tc.stack) - 1
			job = tc.stack[last]
			tc.stack = tc.stack[:last]
		} else {
			last := len(tc.prefetchStack) - 1
			job = tc.prefetchStack[last]
			tc.prefetchStack = tc.prefetchStack[:last]
		}
		if tc.pending[job.key] != job.request {
			continue
		}

		// Drop jobs that went stale before a decoder got to them. A visible tile
		// asks again every frame it stays on screen, so its job only expires once
		// it has waited visibleJobTTL across several frames (the tile scrolled
		// away). Prefetch jobs (scroll-ahead, hovered place) live prefetchJobTTL:
		// counting frames here would throw them away in ~50 ms at 120 Hz, long
		// before a busy queue reaches them.
		age := time.Since(job.at)
		stale := age > prefetchJobTTL
		if !job.prefetch {
			curGen := tc.currentGen.Load()
			stale = age > visibleJobTTL && job.frameGen > 0 && job.frameGen+3 < curGen
		}
		if stale {
			delete(tc.pending, job.key)
			tc.droppedCt.Add(1)
			continue
		}
		return job, true
	}
}

func (tc *TextureCache) enqueueNotify(meta *DecodedMeta) {
	if tc.onBatch == nil {
		return
	}
	tc.notifyMu.Lock()
	if meta != nil {
		tc.pendingMetas = append(tc.pendingMetas, meta)
	}
	if tc.notifyTimer == nil {
		// Coalesce completions onto a 120Hz (~8ms) frame boundary to minimize Metal repaints.
		tc.notifyTimer = time.AfterFunc(8*time.Millisecond, func() {
			tc.notifyMu.Lock()
			batch := tc.pendingMetas
			tc.pendingMetas = nil
			tc.notifyTimer = nil
			tc.notifyMu.Unlock()
			tc.onBatch(batch)
		})
	}
	tc.notifyMu.Unlock()
}

func (tc *TextureCache) worker() {
	for {
		job, ok := tc.popJob()
		if !ok {
			return
		}

		var (
			rgba         *image.RGBA
			origW, origH int
			err          error
			decodedSrc   bool
		)

		if job.thumbPath != "" {
			if packKey, isPack := protocol.ParsePackThumbURI(job.thumbPath); isPack {
				tc.mu.RLock()
				root := tc.libraryRoot
				tc.mu.RUnlock()
				if root != "" {
					if blob, _, ok := protocol.OpenThumbPack(root).Read(packKey); ok && !protocol.IsThumbOriginalMarker(blob) {
						rgba, err = darwin.DecodeImageData(blob, job.maxPx)
					} // the marker means "show the original": decoded below

				}
			} else {
				// Direct disk thumbnail fallback
				rgba, err = darwin.DecodeThumbnail(job.thumbPath, job.maxPx)
			}
		}
		if err != nil || rgba == nil {
			decodedSrc = true
			rgba, err = nil, errFastSkipped
			if !job.needMeta && isJPEGPath(job.path) {
				// Small originals shown directly: libjpeg-turbo when the file
				// needs no colour management or rotation.
				rgba, err = darwin.DecodeJPEGFileFast(job.path, job.maxPx)
			}
			if err != nil || rgba == nil {
				if job.needMeta {
					rgba, origW, origH, err = darwin.DecodeThumbnailWithMeta(job.path, job.maxPx)
				} else {
					rgba, err = darwin.DecodeThumbnail(job.path, job.maxPx)
				}
			}
		}
		if err != nil || rgba == nil {
			tc.mu.Lock()
			if tc.closed || tc.pending[job.key] != job.request {
				tc.mu.Unlock()
				continue
			}
			delete(tc.pending, job.key)
			tc.failed[job.key] = true
			tc.mu.Unlock()
			continue
		}

		var meta *DecodedMeta
		if job.needMeta {
			if !decodedSrc {
				origW, origH, _ = darwin.ProbeDimensions(job.path)
			}
			pal := library.ExtractPalette(rgba, 5)
			thash := EncodeThumbHash(rgba)
			if origW > 0 || len(pal) > 0 || thash != "" {
				meta = &DecodedMeta{
					Path:      job.path,
					Key:       job.key,
					Width:     uint32(max(0, origW)),
					Height:    uint32(max(0, origH)),
					ThumbHash: thash,
					Palette:   pal,
				}
			}
		}

		bmp := ui.NewBitmap(rgba)
		b := rgba.Bounds()
		bytes := int64(b.Dx()) * int64(b.Dy()) * 4
		curGen := tc.currentGen.Load()

		tc.mu.Lock()
		if tc.closed || tc.pending[job.key] != job.request {
			tc.mu.Unlock()
			continue
		}
		delete(tc.pending, job.key)
		loadedAt := time.Now()
		if old, exists := tc.entries[job.key]; exists {
			tc.lru.Remove(old.lruElem)
			tc.usedBytes -= old.bytes
			loadedAt = old.loadedAt // a sharper re-decode keeps its original stamp
		}
		ent := &texEntry{
			key:       job.key,
			bitmap:    bmp,
			width:     b.Dx(),
			height:    b.Dy(),
			bytes:     bytes,
			loadedAt:  loadedAt,
			lruGen:    curGen,
			reqPx:     job.maxPx,
			exhausted: max(b.Dx(), b.Dy()) < job.maxPx*9/10,
		}
		ent.lastUsed.Store(curGen)
		ent.lruElem = tc.lru.PushFront(ent)
		tc.entries[job.key] = ent
		tc.usedBytes += bytes
		tc.evictToLocked(tc.maxBytes)
		tc.mu.Unlock()

		tc.decodedCt.Add(1)
		tc.enqueueNotify(meta)
	}
}

// evictToLocked uses lazy second-chance promotion based on atomic lastUsed generation,
// giving true LRU behavior without ever acquiring write locks on 120Hz scroll cache hits.
func (tc *TextureCache) evictToLocked(limit int64) {
	maxPasses := tc.lru.Len() + 1
	passes := 0
	for tc.usedBytes > limit && tc.lru.Len() > 16 {
		back := tc.lru.Back()
		if back == nil {
			break
		}
		ent := back.Value.(*texEntry)
		used := ent.lastUsed.Load()
		if used > ent.lruGen && passes < maxPasses {
			ent.lruGen = used
			tc.lru.MoveToFront(back)
			passes++
			continue
		}
		tc.lru.Remove(back)
		delete(tc.entries, ent.key)
		tc.usedBytes -= ent.bytes
	}
}

var errFastSkipped = errors.New("fast decode skipped")

func isJPEGPath(p string) bool {
	switch strings.ToLower(filepath.Ext(p)) {
	case ".jpg", ".jpeg", ".jpe", ".jfif":
		return true
	}
	return false
}
