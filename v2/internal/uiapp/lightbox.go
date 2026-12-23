package uiapp

import (
	"container/list"
	"fmt"
	"image"
	"math"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"picman/internal/darwin"
	"picman/internal/library"
)

type lbCacheEntry struct {
	key     string
	bmp     *ui.Bitmap
	maxPx   int
	bytes   int64
	lruElem *list.Element
}

type lbDecodeReq struct {
	key    string
	path   string
	maxPx  int
	active bool
	gen    uint64
}

type lbBackdrop int

const (
	lbBackdropAuto lbBackdrop = iota
	lbBackdropLight
	lbBackdropDark
	lbBackdropCheck
)

const (
	lbMaxEntries = 12
	lbMaxBytes   = 96 * 1024 * 1024 // 96 MB bounded high-res Lightbox LRU
)

// LightboxState implements a Sooty-style native Spacebar Detail Preview with:
//   - Theme-adaptive opaque studio canvas (Light / Dark / Checkerboard backdrop switcher)
//   - Crisp 150ms Shared-Element Hero fly-out/fly-back ; prev/next switch instantly
//   - Floating frosted-glass bottom control pill (Zoom / 1:1 / Rotate / OCR / Backdrop)
//   - Collapsible right-side Detail Inspector (⌘I) sharing live 5-color OKLab palette, tags & notes
//   - Two-finger trackpad horizontal swipe, pinch/wheel zoom, double-click 2x toggle, drag pan
//   - Adaptive Retina screen-fit decoding + lazy 4096px zoom upgrade + 2-worker prioritized LRU pool
type LightboxState struct {
	app *AppState

	open          *ui.Signal[bool]
	inspectorOpen *ui.Signal[bool]
	backdrop      *ui.Signal[lbBackdrop]
	visPos        *ui.Signal[int]
	bmp           *ui.Signal[*ui.Bitmap]
	srcRect       ui.Rect
	stageRect     ui.Rect // in window coordinates
	lastFitScale  float32
	currentKey    string
	currentMaxPx  int
	currentAssetW int
	currentAssetH int
	lastDir       int // +1 forward, -1 backward

	// Cross-fade on prev/next: the image being left, where it was drawn (stage
	// coordinates) and when the step happened.
	prevBmp  *ui.Bitmap
	prevRect ui.Rect
	swapAt   time.Time

	// Created inside View() to bind to window frame clock
	prog   *ui.Animated // 0 = tile rect, 1 = centered studio stage
	slideX *ui.Animated // horizontal slide offset on prev/next step
	zoom   *ui.Animated // 1 = fit, up to 8x
	panX   *ui.Animated
	panY   *ui.Animated

	// Drag pan & trackpad swipe debounce state
	dragging      bool
	dragStart     ui.Point
	panStart      ui.Point
	dragMoved     bool
	lastSwipeTime time.Time

	// Bounded LRU cache + 2-worker prioritized decode pool + in-flight dedup
	mu        sync.Mutex
	cond      *sync.Cond
	cache     map[string]*lbCacheEntry
	lru       *list.List
	usedBytes int64
	inFlight  map[string]int // key -> decoding maxPx
	activeQ   []lbDecodeReq  // LIFO high priority (active image)
	prefetchQ []lbDecodeReq  // FIFO low priority (directional prefetch / prewarm)
	closed    bool
	reqGen    atomic.Uint64

	// Idle dwell pre-warm timer (single reusable timer, zero alloc during rapid arrowing)
	prewarmMu    sync.Mutex
	prewarmTimer *time.Timer
	prewarmPos   int

	// Slideshow (see slideshow.go)
	slideshow   *ui.Signal[bool]
	slidePaused *ui.Signal[bool]
	slideCancel func()
}

func NewLightboxState(app *AppState) *LightboxState {
	l := &LightboxState{
		app:           app,
		open:          ui.NewSignal(false),
		inspectorOpen: ui.NewSignal(false),
		backdrop:      ui.NewSignal(lbBackdropAuto),
		visPos:        ui.NewSignal(-1),
		bmp:           ui.NewSignal[*ui.Bitmap](nil),
		slideshow:     ui.NewSignal(false),
		slidePaused:   ui.NewSignal(false),
		lastFitScale:  1,
		lastDir:       1,
		cache:         make(map[string]*lbCacheEntry, lbMaxEntries),
		lru:           list.New(),
		inFlight:      make(map[string]int, 8),
		activeQ:       make([]lbDecodeReq, 0, 8),
		prefetchQ:     make([]lbDecodeReq, 0, 16),
	}
	l.cond = sync.NewCond(&l.mu)
	// Two dedicated Lightbox decode workers: active image + lookahead neighbor in parallel!
	for range 2 {
		go l.worker()
	}
	return l
}

func (l *LightboxState) CloseWorkers() {
	l.prewarmMu.Lock()
	if l.prewarmTimer != nil {
		l.prewarmTimer.Stop()
		l.prewarmTimer = nil
	}
	l.prewarmMu.Unlock()

	l.mu.Lock()
	if !l.closed {
		l.closed = true
		l.activeQ = nil
		l.prefetchQ = nil
		l.cond.Broadcast()
	}
	l.mu.Unlock()
}

func (l *LightboxState) ClearCache() {
	l.reqGen.Add(1)
	l.mu.Lock()
	clear(l.cache)
	l.lru.Init()
	l.usedBytes = 0
	l.activeQ = l.activeQ[:0]
	l.prefetchQ = l.prefetchQ[:0]
	l.mu.Unlock()
}

func (l *LightboxState) InitAnimations() {
	// Open/close: the image glides from its tile to the stage and lands softly
	// (motionStage on easeGlide, no overshoot). Steps, zoom and pan share the
	// shorter motionShift so navigation stays quick.
	l.prog = ui.NewAnimated(0, ui.Animation{
		Duration: motionStage,
		Ease:     easeGlide,
	})
	quick := ui.Animation{Duration: motionShift, Ease: easeGlide}
	l.slideX = ui.NewAnimated(0, quick)
	l.zoom = ui.NewAnimated(1, quick)
	l.panX = ui.NewAnimated(0, quick)
	l.panY = ui.NewAnimated(0, quick)
}

func (l *LightboxState) IsOpen() bool {
	return l.open.Peek()
}

func (l *LightboxState) ToggleInspector() {
	l.inspectorOpen.Update(func(v bool) bool { return !v })
}

func (l *LightboxState) SetBackdrop(b lbBackdrop) {
	if l.backdrop.Peek() == b {
		l.backdrop.Set(lbBackdropAuto)
	} else {
		l.backdrop.Set(b)
	}
}

func (l *LightboxState) CycleBackdrop() {
	next := (l.backdrop.Peek() + 1) % 4
	l.backdrop.Set(next)
}

func (l *LightboxState) isDarkStudio() bool {
	switch l.backdrop.Get() {
	case lbBackdropLight:
		return false
	case lbBackdropDark:
		return true
	default:
		return l.app.ctx != nil && l.app.ctx.Theme() != nil && l.app.ctx.Theme().Dark
	}
}

// screenFitMaxPx returns an optimal Retina-sharp decode pixel size (1600..2560px)
// for initial Lightbox display — 2x to 4x faster and 4x lower RAM than unconditional 4096px!
func (l *LightboxState) screenFitMaxPx() int {
	maxDim := float32(1280)
	if l.app.ctx != nil {
		sz := l.app.ctx.Size().Peek()
		if m := max(sz.Width, sz.Height); m > 200 {
			maxDim = m
		}
	}
	px := int(maxDim * 2.0)
	if px < 1600 {
		px = 1600
	}
	if px > 2560 {
		px = 2560
	}
	return px
}

func (l *LightboxState) Open(visPos int, srcRect ui.Rect) {
	if l.app.catalog == nil || visPos < 0 || visPos >= len(l.app.visibleIdx) {
		return
	}
	l.srcRect = srcRect
	l.visPos.Set(visPos)
	l.app.SelectSingle(visPos)
	l.open.Set(true)
	if l.zoom != nil {
		l.slideX.Jump(0)
		l.zoom.Jump(1)
		l.panX.Jump(0)
		l.panY.Jump(0)
		l.prog.Set(1)
	}
	l.loadAndPrefetch(visPos)
}

func (l *LightboxState) Close() {
	if !l.open.Peek() {
		return
	}
	l.StopSlideshow()
	pos := l.visPos.Peek()
	l.app.gallery.ScrollToTile(pos)
	if rect, ok := l.app.gallery.TileWindowRect(pos); ok {
		l.srcRect = rect
	}
	if l.prog != nil {
		l.slideX.Jump(0)
		l.zoom.Set(1)
		l.panX.Set(0)
		l.panY.Set(0)
		l.prog.Set(0)
	}
	l.open.Set(false)
}

func (l *LightboxState) Step(delta int) {
	if !l.open.Peek() {
		return
	}
	next := l.visPos.Peek() + delta
	if next < 0 || next >= len(l.app.visibleIdx) {
		return
	}
	l.stepTo(next)
	if l.slideshow.Peek() {
		l.scheduleSlide() // a manual step restarts the slideshow interval
	}
}

// stepTo shows visible position next at once: no glide, no cross-fade, so
// holding an arrow key flips through images as fast as they can be drawn.
// The next image's thumbnail shows in the same frame until its full preview
// is decoded (see loadAndPrefetch).
func (l *LightboxState) stepTo(next int) {
	delta := next - l.visPos.Peek()
	l.prevBmp = nil
	if delta > 0 {
		l.lastDir = 1
	} else if delta < 0 {
		l.lastDir = -1
	}
	l.visPos.Set(next)
	l.app.SelectSingle(next)
	l.app.gallery.ScrollToTile(next)
	if rect, ok := l.app.gallery.TileWindowRect(next); ok {
		l.srcRect = rect
	}
	if l.zoom != nil {
		l.slideX.Jump(0)
		l.zoom.Jump(1)
		l.panX.Jump(0)
		l.panY.Jump(0)
	}
	l.loadAndPrefetch(next)
}

func (l *LightboxState) ZoomBy(factor float32) {
	if l.zoom == nil || l.currentIsVideo() {
		return
	}
	next := l.zoom.Target() * factor
	if next < 0.2 {
		next = 0.2
	}
	if next > 8.0 {
		next = 8.0
	}
	l.zoom.Set(next)
	if next <= 1.01 {
		l.panX.Set(0)
		l.panY.Set(0)
	}
	if next > 1.35 && l.currentMaxPx < 4096 {
		l.maybeUpgradeForZoom()
	}
}

func (l *LightboxState) ToggleActualSize() {
	if l.zoom == nil || l.currentIsVideo() {
		return
	}
	if l.zoom.Target() > 1.05 {
		l.ResetZoom()
		return
	}
	target := float32(2.0)
	if l.lastFitScale > 0.05 && l.lastFitScale < 0.95 {
		target = min(8.0, 1.0/l.lastFitScale)
	}
	l.zoom.Set(target)
	l.panX.Set(0)
	l.panY.Set(0)
	if target > 1.35 && l.currentMaxPx < 4096 {
		l.maybeUpgradeForZoom()
	}
}

func (l *LightboxState) maybeUpgradeForZoom() {
	if !l.open.Peek() || l.app.catalog == nil {
		return
	}
	pos := l.visPos.Peek()
	if pos < 0 || pos >= len(l.app.visibleIdx) {
		return
	}
	asset := l.app.catalog.Assets[l.app.visibleIdx[pos]]
	if asset.Width > 0 && asset.Height > 0 && max(int(asset.Width), int(asset.Height)) <= l.currentMaxPx {
		return
	}
	key := previewKey(asset)
	gen := l.reqGen.Load()
	l.enqueue(lbDecodeReq{
		key:    key,
		path:   l.previewPath(asset),
		maxPx:  4096,
		active: true,
		gen:    gen,
	})
}

func (l *LightboxState) ResetZoom() {
	if l.zoom == nil {
		return
	}
	l.zoom.Set(1)
	l.panX.Set(0)
	l.panY.Set(0)
}

// SchedulePrewarm gently pre-decodes the currently selected image after a 140ms idle dwell
// so opening Lightbox via Space/Enter/Double-Click is instantaneous (<1ms!).
func (l *LightboxState) SchedulePrewarm(visPos int) {
	if l.app.ctx == nil || l.app.catalog == nil || l.open.Peek() || visPos < 0 || visPos >= len(l.app.visibleIdx) {
		return
	}
	l.prewarmMu.Lock()
	l.prewarmPos = visPos
	if l.prewarmTimer == nil {
		l.prewarmTimer = time.AfterFunc(140*time.Millisecond, l.runPrewarm)
	} else {
		l.prewarmTimer.Reset(140 * time.Millisecond)
	}
	l.prewarmMu.Unlock()
}

func (l *LightboxState) runPrewarm() {
	ctx := l.app.ctx
	if ctx == nil {
		return
	}
	ctx.Post(func() {
		if l.open.Peek() || l.app.catalog == nil {
			return
		}
		l.prewarmMu.Lock()
		pos := l.prewarmPos
		l.prewarmMu.Unlock()
		if pos != l.app.primaryVis.Peek() || pos < 0 || pos >= len(l.app.visibleIdx) {
			return
		}
		asset := l.app.catalog.Assets[l.app.visibleIdx[pos]]
		l.enqueue(lbDecodeReq{
			key:    previewKey(asset),
			path:   l.previewPath(asset),
			maxPx:  l.screenFitMaxPx(),
			active: false,
			gen:    l.reqGen.Load(),
		})
	})
}

func previewKey(r library.AssetRecord) string {
	return fmt.Sprintf("%s:%d:%d", r.SourcePath, r.ModifiedNS, r.Bytes)
}

func (l *LightboxState) previewPath(r library.AssetRecord) string {
	if l.app.isSample() {
		for _, item := range samples() {
			if item.RelativePath == r.RelativePath && strings.HasPrefix(r.ModifiedAt, item.ModifiedAt) {
				return "sample/" + filepath.Base(item.PreviewURL)
			}
		}
	}
	return r.SourcePath
}

func decodePreview(path string, maxPx int) (*image.RGBA, error) {
	if strings.HasPrefix(path, "sample/") {
		b, err := exampleFiles.ReadFile(path)
		if err != nil {
			return nil, err
		}
		icon, err := ui.ParseSVG(b)
		if err != nil {
			return nil, err
		}
		return icon.Image(400, 400, nil), nil
	}
	return darwin.DecodeThumbnail(path, maxPx)
}

func (l *LightboxState) loadAndPrefetch(visPos int) {
	if l.app.catalog == nil || visPos < 0 || visPos >= len(l.app.visibleIdx) {
		return
	}
	catIdx := l.app.visibleIdx[visPos]
	asset := l.app.catalog.Assets[catIdx]
	key := previewKey(asset)
	targetPx := l.screenFitMaxPx()
	gen := l.reqGen.Add(1)

	l.currentKey = key
	l.currentAssetW = int(asset.Width)
	l.currentAssetH = int(asset.Height)

	// 1. Check bounded Lightbox LRU cache first (<0.01ms hit!)
	l.mu.Lock()
	if ent, ok := l.cache[key]; ok {
		l.lru.MoveToFront(ent.lruElem)
		bmp := ent.bmp
		entPx := ent.maxPx
		l.mu.Unlock()
		l.currentMaxPx = entPx
		l.bmp.Set(bmp)
		l.prefetchNeighbors(visPos, targetPx, gen)
		return
	}
	l.mu.Unlock()

	// 2. Immediately show cached GPU thumbnail (zero-flash, zero size-jump via currentAssetW/H)
	l.currentMaxPx = 0
	if thumb, _, ok := l.app.texCache.GetFast(asset.ID); ok {
		l.bmp.Set(thumb)
	} else if thumb, _, ok := l.app.texCache.Get(asset.ID, asset.SourcePath, asset.ThumbnailPath, 512, false); ok {
		l.bmp.Set(thumb)
	} else {
		l.bmp.Set(nil)
	}

	// 3. Enqueue active high-priority Retina decode (preempts all prefetch jobs!)
	l.enqueue(lbDecodeReq{
		key:    key,
		path:   l.previewPath(asset),
		maxPx:  targetPx,
		active: true,
		gen:    gen,
	})

	l.prefetchNeighbors(visPos, targetPx, gen)
}

func (l *LightboxState) prefetchNeighbors(visPos int, targetPx int, gen uint64) {
	offsets := [4]int{1, 2, -1, 3}
	if l.lastDir < 0 {
		offsets = [4]int{-1, -2, 1, -3}
	}
	for _, offset := range offsets {
		np := visPos + offset
		if np < 0 || np >= len(l.app.visibleIdx) {
			continue
		}
		asset := l.app.catalog.Assets[l.app.visibleIdx[np]]
		l.enqueue(lbDecodeReq{
			key:    previewKey(asset),
			path:   l.previewPath(asset),
			maxPx:  targetPx,
			active: false,
			gen:    gen,
		})
	}
}

func (l *LightboxState) enqueue(req lbDecodeReq) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return
	}
	if ent, ok := l.cache[req.key]; ok && ent.maxPx >= req.maxPx {
		l.lru.MoveToFront(ent.lruElem)
		return
	}
	if inflightPx, ok := l.inFlight[req.key]; ok && inflightPx >= req.maxPx {
		return
	}
	l.inFlight[req.key] = req.maxPx
	if req.active {
		if len(l.activeQ) >= 4 {
			dropped := l.activeQ[0]
			delete(l.inFlight, dropped.key)
			copy(l.activeQ, l.activeQ[1:])
			l.activeQ = l.activeQ[:len(l.activeQ)-1]
		}
		l.activeQ = append(l.activeQ, req)
	} else {
		if len(l.prefetchQ) >= 8 {
			dropped := l.prefetchQ[0]
			delete(l.inFlight, dropped.key)
			copy(l.prefetchQ, l.prefetchQ[1:])
			l.prefetchQ = l.prefetchQ[:len(l.prefetchQ)-1]
		}
		l.prefetchQ = append(l.prefetchQ, req)
	}
	l.cond.Signal()
}

func (l *LightboxState) popReq() (lbDecodeReq, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for {
		for len(l.activeQ) == 0 && len(l.prefetchQ) == 0 && !l.closed {
			l.cond.Wait()
		}
		if l.closed {
			return lbDecodeReq{}, false
		}
		curGen := l.reqGen.Load()
		if len(l.activeQ) > 0 {
			last := len(l.activeQ) - 1
			req := l.activeQ[last]
			l.activeQ = l.activeQ[:last]
			if req.gen != curGen {
				delete(l.inFlight, req.key)
				continue
			}
			return req, true
		}
		req := l.prefetchQ[0]
		copy(l.prefetchQ, l.prefetchQ[1:])
		l.prefetchQ = l.prefetchQ[:len(l.prefetchQ)-1]
		if req.gen != curGen {
			delete(l.inFlight, req.key)
			continue
		}
		return req, true
	}
}

func (l *LightboxState) worker() {
	for {
		req, ok := l.popReq()
		if !ok {
			return
		}
		rgba, err := decodePreview(req.path, req.maxPx)
		if err != nil || rgba == nil {
			l.mu.Lock()
			if l.inFlight[req.key] == req.maxPx {
				delete(l.inFlight, req.key)
			}
			l.mu.Unlock()
			continue
		}

		bmp := ui.NewBitmap(rgba)
		b := rgba.Bounds()
		bytes := int64(b.Dx()) * int64(b.Dy()) * 4

		l.mu.Lock()
		if l.inFlight[req.key] == req.maxPx {
			delete(l.inFlight, req.key)
		}
		if old, exists := l.cache[req.key]; exists {
			if old.maxPx >= req.maxPx {
				l.mu.Unlock()
				continue
			}
			l.lru.Remove(old.lruElem)
			l.usedBytes -= old.bytes
		}
		ent := &lbCacheEntry{
			key:   req.key,
			bmp:   bmp,
			maxPx: req.maxPx,
			bytes: bytes,
		}
		ent.lruElem = l.lru.PushFront(ent)
		l.cache[req.key] = ent
		l.usedBytes += bytes
		for (l.usedBytes > lbMaxBytes || l.lru.Len() > lbMaxEntries) && l.lru.Len() > 2 {
			back := l.lru.Back()
			if back == nil {
				break
			}
			ev := back.Value.(*lbCacheEntry)
			l.lru.Remove(back)
			delete(l.cache, ev.key)
			l.usedBytes -= ev.bytes
		}
		l.mu.Unlock()

		if ctx := l.app.ctx; ctx != nil {
			ctx.Post(func() {
				if l.open.Peek() && l.currentKey == req.key && req.maxPx >= l.currentMaxPx {
					l.currentMaxPx = req.maxPx
					l.bmp.Set(bmp)
				}
			})
		}
	}
}

func drawCheckerboard(p *ui.Painter, r ui.Rect, dark bool) {
	c1, c2 := s.Hex("#FFFFFF"), s.Hex("#EBEBEF")
	if dark {
		c1, c2 = s.Hex("#1E1E22"), s.Hex("#28282E")
	}
	p.Fill(r, c1, 0)
	const step = float32(10)
	for row := 0; float32(row)*step < r.H; row++ {
		y := r.Y + float32(row)*step
		h := min(step, r.Y+r.H-y)
		startCol := row % 2
		for col := startCol; float32(col)*step < r.W; col += 2 {
			x := r.X + float32(col)*step
			w := min(step, r.X+r.W-x)
			p.Fill(ui.Rect{X: x, Y: y, W: w, H: h}, c2, 0)
		}
	}
}

func (l *LightboxState) Render() {
	ui.Show(func() bool {
		return l.open.Get() || (l.prog != nil && l.prog.Get() > 0.003)
	}, func() {
		ui.Column().
			Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0)).
			Children(func() {
				// ── 1. Sooty 44px Integrated Detail Topbar (fades cleanly with open state) ──
				ui.Show(l.open, func() {
					l.renderDetailTopBar()
				})

				// ── 2. Studio Canvas + Optional Right Detail Inspector ──
				ui.Row().Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Stretch), s.Overflow(s.Clip)).Children(func() {
					// Studio Canvas ZStack
					ui.ZStack().Style(s.Grow(1), s.Height(s.Fill), s.Overflow(s.Clip)).Children(func() {
						stage := ui.Box().
							Style(s.Width(s.Fill), s.Height(s.Fill)).
							Draw(func(p *ui.Painter, r ui.Rect) {
								t := float32(1)
								if l.prog != nil {
									t = l.prog.Get()
								}
								if t < 0 {
									t = 0
								} else if t > 1 {
									t = 1
								}

								// Theme-adaptive opaque studio surface (fades in smoothly during Hero fly-out)
								darkStudio := l.isDarkStudio()
								bg := s.RGBA(245, 245, 247, t)
								if darkStudio {
									bg = s.RGBA(19, 19, 21, t)
								}
								p.Fill(r, bg, 0)

								bmp := l.bmp.Get()
								padX, padTop, padBot := float32(62), float32(22), float32(72)
								isVideo := l.currentIsVideo()
								if isVideo {
									padBot += videoBarH // the player's control bar
								}
								availW := max(120, r.W-padX*2)
								availH := max(120, r.H-padTop-padBot)
								dstW, dstH := availW, availH

								refW, refH := l.currentAssetW, l.currentAssetH
								if (refW <= 0 || refH <= 0) && bmp != nil {
									refW, refH = bmp.Size()
								}
								fitScale := float32(1)
								if refW > 0 && refH > 0 {
									fitScale = min(float32(1), availW/float32(refW), availH/float32(refH))
									if isVideo {
										// The player fills its box, as the poster does.
										fitScale = min(availW/float32(refW), availH/float32(refH))
									}
									dstW = float32(refW) * fitScale
									dstH = float32(refH) * fitScale
								}
								l.lastFitScale = fitScale

								z := float32(1)
								px, py, sx := float32(0), float32(0), float32(0)
								if l.zoom != nil {
									z = l.zoom.Get()
									px = l.panX.Get()
									py = l.panY.Get()
								}
								if l.slideX != nil {
									sx = l.slideX.Get()
								}
								dstW *= z
								dstH *= z

								targetRect := ui.Rect{
									X: r.X + (r.W-dstW)/2 + px + sx,
									Y: r.Y + padTop + (availH-dstH)/2 + py,
									W: dstW,
									H: dstH,
								}
								// r, srcRect and stageRect are all in the window's
								// coordinates (r starts under the top bar).
								src := l.srcRect
								if src.W <= 0 || src.H <= 0 {
									src = ui.Rect{X: r.X + r.W/2 - 60, Y: r.Y + r.H/2 - 45, W: 120, H: 90}
								}
								cur := ui.Rect{
									X: src.X + (targetRect.X-src.X)*t,
									Y: src.Y + (targetRect.Y-src.Y)*t,
									W: src.W + (targetRect.W-src.W)*t,
									H: src.H + (targetRect.H-src.H)*t,
								}
								l.stageRect = cur

								// Subtle studio corner radius (6px at fit zoom -> 0px when zoomed in)
								corner := float32(6)
								if z > 1.15 {
									corner = 0
								}
								shadowAlpha := float32(0.14)
								if darkStudio {
									shadowAlpha = 0.50
								}
								p.Shadow(cur, corner, 0, 12*t, 34*t, 0, s.RGBA(0, 0, 0, shadowAlpha*t))

								// Step cross-fade: the previous image fades out in place while the
								// new one fades in (and glides via slideX). Reduced motion cuts.
								inA := float32(1)
								if l.prevBmp != nil {
									age := time.Since(l.swapAt)
									if age < motionShift && !p.ReduceMotion() && t >= 0.999 {
										inA = easeFade(float32(age) / float32(motionShift))
										pb := l.prevBmp
										pr := l.prevRect
										pw, ph := pb.Size()
										p.Clip(pr, corner, func() {
											p.ImageRegion(pb, ui.Rect{X: 0, Y: 0, W: float32(pw), H: float32(ph)}, pr, ui.ImageOptions{Tint: s.RGBA(255, 255, 255, 1-inA)})
										})
										p.AnimationFrame()
									} else {
										l.prevBmp = nil
									}
								}
								p.Clip(cur, corner, func() {
									if l.backdrop.Peek() == lbBackdropCheck {
										drawCheckerboard(p, cur, darkStudio)
									}
									if bmp != nil {
										bw, bh := bmp.Size()
										src := ui.Rect{X: 0, Y: 0, W: float32(bw), H: float32(bh)}
										if inA < 0.999 {
											p.ImageRegion(bmp, src, cur, ui.ImageOptions{Tint: s.RGBA(255, 255, 255, inA)})
										} else {
											p.ImageRegion(bmp, src, cur)
										}
									} else {
										p.Fill(cur, s.RGBA(120, 125, 135, 0.16*inA), 0)
									}
								})
								// Delicate 1px hairline around image edge so pure-white UI shots stand out cleanly on light canvas!
								if z <= 1.15 {
									ring := s.RGBA(0, 0, 0, 0.08*t)
									if darkStudio {
										ring = s.RGBA(255, 255, 255, 0.10*t)
									}
									p.Fill(ui.Rect{X: cur.X, Y: cur.Y, W: cur.W, H: 1}, ring, 0)
									p.Fill(ui.Rect{X: cur.X, Y: cur.Y + cur.H - 1, W: cur.W, H: 1}, ring, 0)
									p.Fill(ui.Rect{X: cur.X, Y: cur.Y, W: 1, H: cur.H}, ring, 0)
									p.Fill(ui.Rect{X: cur.X + cur.W - 1, Y: cur.Y, W: 1, H: cur.H}, ring, 0)
								}
							}).
							OnPinch(func(ev ui.Pinch) {
								if ev.Scale > 0 {
									l.ZoomBy(ev.Scale)
								}
							}).
							OnScroll(func(ev ui.ScrollEvent) bool {
								// Continuous Sooty two-finger horizontal swipe switches prev/next at fit zoom!
								if l.zoom != nil && l.zoom.Target() <= 1.03 && math.Abs(float64(ev.DX)) > math.Abs(float64(ev.DY))*1.4 && math.Abs(float64(ev.DX)) > 7 {
									now := time.Now()
									if now.Sub(l.lastSwipeTime) > 260*time.Millisecond {
										l.lastSwipeTime = now
										if ev.DX > 0 {
											l.Step(1)
										} else {
											l.Step(-1)
										}
									}
									return true
								}
								if ev.DY < 0 {
									l.ZoomBy(1.10)
								} else if ev.DY > 0 {
									l.ZoomBy(0.91)
								}
								return true
							}).
							OnPointer(func(ev ui.PointerEvent) {
								switch ev.Kind {
								case ui.PointerPress:
									if ev.Button != 0 {
										return
									}
									if ev.Clicks >= 2 {
										if l.zoom != nil && l.zoom.Target() > 1.1 {
											l.ResetZoom()
										} else {
											l.ZoomBy(2.0)
										}
										return
									}
									l.dragging = true
									l.dragMoved = false
									l.dragStart = ui.Point{X: ev.X, Y: ev.Y}
									if l.panX != nil {
										l.panStart = ui.Point{X: l.panX.Peek(), Y: l.panY.Peek()}
									}
								case ui.PointerMove:
									if !l.dragging || l.zoom == nil {
										return
									}
									dx := ev.X - l.dragStart.X
									dy := ev.Y - l.dragStart.Y
									if dx*dx+dy*dy > 16 {
										l.dragMoved = true
									}
									if l.zoom.Peek() > 1.05 {
										l.panX.Jump(l.panStart.X + dx)
										l.panY.Jump(l.panStart.Y + dy)
									}
								case ui.PointerRelease:
									wasDragging := l.dragging
									moved := l.dragMoved
									l.dragging = false
									if wasDragging && !moved && !l.stageRect.Contains(ev.Window) {
										l.Close()
									}
								}
							})

						ui.Effect(func() {
							_ = l.prog.Get()
							_ = l.slideX.Get()
							_ = l.bmp.Get()
							_ = l.zoom.Get()
							_ = l.panX.Get()
							_ = l.panY.Get()
							_ = l.backdrop.Get()
							_ = l.inspectorOpen.Get()
							stage.Repaint()
						})

						l.renderVideo()

						// Floating glass Prev/Next chevrons + Sooty Bottom Floating Control Pill
						ui.Show(l.open, func() {
							l.renderFloatingStageControls()
						})
					})

					// Collapsible Right-Side Detail Inspector (⌘I, shares live OKLab palette, tags & notes!)
					ui.Show(func() bool { return l.open.Get() && l.inspectorOpen.Get() }, func() {
						tok := l.app.tokens()
						ui.ScrollView().
							Style(
								s.Width(248),
								s.Height(s.Fill),
								s.NoShrink(true),
								s.Background(l.app.panelColor),
								s.BorderWidth(0, 0, 0, 1),
								s.BorderColor(tok.Border),
							).
							Children(func() {
								ui.Column().Style(s.Width(s.Fill), s.Padding(14, 14, 18, 14), s.Gap(10)).Children(func() {
									l.app.renderSingleSelectInspector(false)
								})
							})
					})
				})
			})
		l.renderAnnotator()
	})
}

func (l *LightboxState) renderDetailTopBar() {
	ui.DynamicOn(func() bool { return l.isDarkStudio() }, func(dark bool) {
		barBg := s.Hex("#FFFFFF")
		barBorder := s.Hex("#E8E8EE")
		textStrong := s.Hex("#1D1D1F")
		textMuted := s.Hex("#7A7A84")
		hoverBg := s.RGBA(0, 0, 0, 0.055)
		activeBg := s.RGBA(0, 0, 0, 0.09)
		if dark {
			barBg = s.Hex("#1A1A1D")
			barBorder = s.Hex("#2C2C32")
			textStrong = s.Hex("#F2F2F7")
			textMuted = s.Hex("#8E8E98")
			hoverBg = s.RGBA(255, 255, 255, 0.08)
			activeBg = s.RGBA(255, 255, 255, 0.14)
		}

		hdrBtn := func(icon, label string, active func() bool, fn func()) ui.Element {
			return ui.Box().
				Label(label).
				Tooltip(label).
				Style(
					s.Width(28),
					s.Height(28),
					s.NoShrink(true),
					s.Radius(7),
					s.Cursor(s.CursorPointer),
					s.Hover(s.Background(hoverBg)),
					hoverFade,
				).
				Style(s.Background(func() s.Color {
					if active != nil && active() {
						return activeBg
					}
					return s.Color{}
				})).
				OnClick(fn).
				Draw(func(p *ui.Painter, r ui.Rect) {
					col := textMuted
					if active != nil && active() {
						col = textStrong
					}
					if ic := icons[icon]; ic != nil {
						p.Icon(ic, ui.Rect{X: r.X + (r.W-15)/2, Y: r.Y + (r.H-15)/2, W: 15, H: 15}, col)
					}
				})
		}

		ui.Row().
			Style(
				s.Width(s.Fill),
				s.Height(TopBarHeight),
				s.NoShrink(true),
				s.Padding(0, 12, 0, 78),
				s.Align(s.Center),
				s.Gap(8),
				s.Background(barBg),
				s.BorderWidth(0, 0, 1, 0),
				s.BorderColor(barBorder),
			).
			DragWindow().
			Children(func() {
				// Crisp Sooty Back Pill (returns smoothly to grid)
				ui.Row().
					Label("关闭大图").
					Tooltip("返回画廊 (Space / Esc)").
					Style(
						s.Height(28),
						s.Padding(0, 9, 0, 7),
						s.Gap(4),
						s.Radius(7),
						s.Align(s.Center),
						s.NoShrink(true),
						s.Cursor(s.CursorPointer),
						s.Background(hoverBg),
						s.Hover(s.Background(activeBg)),
						hoverFade,
					).
					OnClick(l.Close).
					Children(func() {
						RenderSymbol("ArrowLeft", 14, textStrong, "←")
						ui.Text("返回").Style(s.FontSize(12), s.FontWeight(s.Weight(500)), s.TextColor(textStrong))
					})

				// File Name + Quiet Specs Summary
				ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(8), s.Overflow(s.Clip)).Children(func() {
					ui.Text(func() string {
						_ = l.app.selectionRev.Get()
						_ = l.visPos.Get()
						if r, _ := l.app.PrimaryAsset(); r != nil {
							return r.Name
						}
						return ""
					}).Style(s.FontSize(13), s.FontWeight(s.Weight(600)), s.TextColor(textStrong), s.SingleLine(true))

					ui.Text(func() string {
						_ = l.app.filterRev.Get()
						_ = l.app.selectionRev.Get()
						pos := l.visPos.Get()
						total := len(l.app.visibleIdx)
						if r, _ := l.app.PrimaryAsset(); r != nil {
							return fmt.Sprintf("%d / %d · %s · %d × %d · %s", pos+1, total, upperKindLabel(string(r.Kind)), r.Width, r.Height, FormatKB(r.SizeKB))
						}
						return fmt.Sprintf("%d / %d", pos+1, total)
					}).Style(s.FontSize(11.5), s.TextColor(textMuted), s.NoWrap(true), s.NoShrink(true))
				})

				// Right Quick Actions: Favorite | Copy | Finder | Share | Inspector
				ui.Row().Style(s.Align(s.Center), s.Gap(3), s.NoShrink(true)).Children(func() {
					favBox := ui.Box().
						Label("收藏素材").
						Tooltip("收藏 / 取消收藏 (F)").
						Style(s.Width(28), s.Height(28), s.Radius(7), s.Cursor(s.CursorPointer), s.Hover(s.Background(hoverBg)), hoverFade).
						OnClick(l.app.ToggleFavoriteSelected).
						Draw(func(p *ui.Painter, r ui.Rect) {
							_ = l.app.selectionRev.Get()
							_ = l.app.libraryRev.Get()
							fav := false
							if a, _ := l.app.PrimaryAsset(); a != nil {
								fav = a.Favorite
							}
							ir := ui.Rect{X: r.X + (r.W-15)/2, Y: r.Y + (r.H-15)/2, W: 15, H: 15}
							if fav {
								p.Icon(icons["heart.fill"], ir, s.Hex("#EF5B5B"))
							} else {
								p.Icon(icons["heart"], ir, textMuted)
							}
						})
					ui.Effect(func() {
						_ = l.app.selectionRev.Get()
						_ = l.app.libraryRev.Get()
						favBox.Repaint()
					})

					ui.Show(func() bool {
						_ = l.visPos.Get()
						_ = l.app.filterRev.Get()
						a := l.currentAsset()
						return a != nil && canAnnotate(a.Kind)
					}, func() {
						hdrBtn("PenLine", "标注 (E)", nil, l.OpenAnnotate)
					})
					hdrBtn("Copy", "复制图片 (⌘C)", nil, l.app.CopyPrimaryToClipboard)
					hdrBtn("FolderOpen", "在 Finder 中显示", nil, l.app.RevealPrimaryInFinder)
					hdrBtn("Share2", "分享图片", nil, l.app.ShareSelected)

					ui.Box().Style(s.Width(1), s.Height(14), s.Margin(0, 3), s.Background(barBorder))

					hdrBtn("sidebar.right", "详情信息栏 (⌘I)", l.inspectorOpen.Get, l.ToggleInspector)
				})
			})
	})
}

func (l *LightboxState) renderFloatingStageControls() {
	ui.DynamicOn(func() bool { return l.isDarkStudio() }, func(dark bool) {
		pillBg := s.RGBA(255, 255, 255, 0.90)
		pillBorder := s.RGBA(0, 0, 0, 0.09)
		pillShadow := s.BoxShadow{Y: 6, Blur: 20, Color: s.RGBA(0, 0, 0, 0.10)}
		iconCol := s.Hex("#2C2C30")
		hoverBg := s.RGBA(0, 0, 0, 0.06)
		sepCol := s.RGBA(0, 0, 0, 0.10)
		if dark {
			pillBg = s.RGBA(34, 34, 38, 0.88)
			pillBorder = s.RGBA(255, 255, 255, 0.12)
			pillShadow = s.BoxShadow{Y: 8, Blur: 24, Color: s.RGBA(0, 0, 0, 0.42)}
			iconCol = s.Hex("#ECECF2")
			hoverBg = s.RGBA(255, 255, 255, 0.10)
			sepCol = s.RGBA(255, 255, 255, 0.12)
		}

		edgeHoverBg := s.Hex("#FFFFFF")
		if dark {
			edgeHoverBg = s.RGBA(48, 48, 54, 0.94)
		}

		// Left / Right Floating Frosted-Glass Edge Chevrons
		edgeNav := func(label, icon string, fn func()) ui.Element {
			return ui.Box().
				Label(label).
				Tooltip(label).
				Style(
					s.Width(36),
					s.Height(36),
					s.Radius(18),
					s.Background(pillBg),
					s.BorderWidth(1),
					s.BorderColor(pillBorder),
					s.Shadow(pillShadow),
					s.Hover(s.Background(edgeHoverBg)),
					hoverFade,
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Cursor(s.CursorPointer),
				).
				OnClick(fn).
				Children(func() { RenderSymbol(icon, 18, iconCol, "") })
		}

		middleY := func() s.Length { return s.Px((l.app.ctx.Size().Get().Height-TopBarHeight)/2 - 18) }
		ui.Show(func() bool { return l.visPos.Get() > 0 }, func() {
			edgeNav("上一张", "ChevronLeft", func() { l.Step(-1) }).Style(s.Position(s.Absolute), s.Left(16), s.Top(middleY))
		})
		ui.Show(func() bool { _ = l.app.filterRev.Get(); return l.visPos.Get()+1 < len(l.app.visibleIdx) }, func() {
			edgeNav("下一张", "ChevronRight", func() { l.Step(1) }).Style(s.Position(s.Absolute), s.Right(16), s.Top(middleY))
		})

		// Sooty Floating Frosted-Glass Bottom Control Capsule
		pillBtn := func(label, icon string, fn func()) ui.Element {
			return ui.Box().
				Label(label).
				Tooltip(label).
				Style(
					s.Width(28),
					s.Height(28),
					s.Radius(14),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Cursor(s.CursorPointer),
					s.Hover(s.Background(hoverBg)),
					hoverFade,
				).
				OnClick(fn).
				Children(func() { RenderSymbol(icon, 14, iconCol, "") })
		}

		backdropDot := func(label string, mode lbBackdrop, drawFn func(p *ui.Painter, r ui.Rect)) {
			isActive := func() bool { return l.backdrop.Get() == mode }
			dot := ui.Box().
				Label(label).
				Tooltip(label).
				Style(s.Width(22), s.Height(22), s.Radius(11), s.Cursor(s.CursorPointer), s.Hover(s.Background(hoverBg)), hoverFade).
				OnClick(func() { l.SetBackdrop(mode) }).
				Draw(func(p *ui.Painter, r ui.Rect) {
					inner := ui.Rect{X: r.X + 4, Y: r.Y + 4, W: 14, H: 14}
					if isActive() {
						p.Fill(ui.Rect{X: inner.X - 2, Y: inner.Y - 2, W: 18, H: 18}, l.app.tokens().Accent, 9)
					} else {
						p.Fill(ui.Rect{X: inner.X - 1, Y: inner.Y - 1, W: 16, H: 16}, sepCol, 8)
					}
					p.Clip(inner, 7, func() { drawFn(p, inner) })
				})
			ui.Effect(func() { _ = l.backdrop.Get(); dot.Repaint() })
		}

		ui.Row().
			Style(
				s.Position(s.Absolute),
				s.Left(0),
				s.Right(0),
				s.Bottom(18),
				s.Justify(s.Center),
			).
			Children(func() {
				ui.Row().
					Style(
						s.Height(36),
						s.Padding(0, 8),
						s.Gap(2),
						s.Align(s.Center),
						s.Radius(18),
						s.Background(pillBg),
						s.BorderWidth(1),
						s.BorderColor(pillBorder),
						s.Shadow(pillShadow),
					).
					Children(func() {
						// Zoom, rotation and text recognition are for images.
						isImage := func() bool {
							_ = l.visPos.Get()
							_ = l.app.filterRev.Get()
							return !l.currentIsVideo()
						}
						ui.Show(isImage, func() {
							// Zoom Group
							pillBtn("缩小", "minus.magnifyingglass", func() { l.ZoomBy(0.8) })
							ui.Box().
								Label("重置缩放").
								Tooltip("点击自适应窗口 (0)").
								Style(s.Height(26), s.MinWidth(46), s.Padding(0, 6), s.Radius(13), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer), s.Hover(s.Background(hoverBg)), hoverFade).
								OnClick(l.ResetZoom).
								Children(func() {
									ui.Text(func() string { return fmt.Sprintf("%.0f%%", l.zoom.Get()*100) }).
										Style(s.FontSize(11.5), s.FontWeight(s.Weight(500)), s.TextColor(iconCol))
								})
							pillBtn("放大", "plus.magnifyingglass", func() { l.ZoomBy(1.25) })
							ui.Box().
								Label("实际像素").
								Tooltip("切换 1:1 实际像素 (1)").
								Style(s.Height(26), s.Padding(0, 7), s.Radius(13), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer), s.Hover(s.Background(hoverBg)), hoverFade).
								OnClick(l.ToggleActualSize).
								Children(func() {
									ui.Text("1:1").Style(s.FontSize(11), s.FontWeight(s.Weight(600)), s.TextColor(iconCol))
								})

							ui.Box().Style(s.Width(1), s.Height(15), s.Margin(0, 4), s.Background(sepCol))
						})

						// Slideshow
						ui.DynamicOn(func() bool { return l.slideshow.Get() && !l.slidePaused.Get() }, func(playing bool) {
							if playing {
								pillBtn("暂停幻灯片 (空格)", "Pause", l.ToggleSlidePause)
							} else if l.slideshow.Peek() {
								pillBtn("继续幻灯片 (空格)", "Play", l.ToggleSlidePause)
							} else {
								pillBtn("播放幻灯片 (P)", "Play", l.StartSlideshow)
							}
						})

						ui.Box().Style(s.Width(1), s.Height(15), s.Margin(0, 4), s.Background(sepCol))

						ui.Show(isImage, func() {
							// Quick Edit Group
							pillBtn("向左旋转", "RotateCcw", func() { l.app.RotateSelected(3) })
							pillBtn("向右旋转", "RotateCw", func() { l.app.RotateSelected(1) })
							pillBtn("识别文字", "ScanText", func() {
								if _, idx := l.app.PrimaryAsset(); idx >= 0 {
									l.app.StartVisionOCRForIndex(idx)
								}
							})

							ui.Box().Style(s.Width(1), s.Height(15), s.Margin(0, 4), s.Background(sepCol))
						})

						// Studio Backdrop Switcher (Light / Dark / Transparent Checkerboard)
						backdropDot("浅色背景 (B)", lbBackdropLight, func(p *ui.Painter, r ui.Rect) {
							p.Fill(r, s.Hex("#FFFFFF"), 0)
						})
						backdropDot("深色背景 (B)", lbBackdropDark, func(p *ui.Painter, r ui.Rect) {
							p.Fill(r, s.Hex("#18181C"), 0)
						})
						backdropDot("透明棋盘格 (B)", lbBackdropCheck, func(p *ui.Painter, r ui.Rect) {
							p.Fill(r, s.Hex("#FFFFFF"), 0)
							p.Fill(ui.Rect{X: r.X, Y: r.Y, W: 7, H: 7}, s.Hex("#C8C8D0"), 0)
							p.Fill(ui.Rect{X: r.X + 7, Y: r.Y + 7, W: 7, H: 7}, s.Hex("#C8C8D0"), 0)
						})
					})
			})
	})
}
