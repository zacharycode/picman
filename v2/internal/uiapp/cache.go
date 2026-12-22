package uiapp

import (
	"context"
	"fmt"
	"os"
	"picman/internal/imaging"
	"picman/internal/library"
	"picman/internal/protocol"
	"slices"
	"strings"
	"sync"
	"time"
)

type cacheMetrics struct {
	indexExists, valid              bool
	records, ready, missing, failed int
	disk, indexSize, source         uint64
}

func (a *AppState) RefreshCacheStats() {
	a.refreshCacheStats(a.activeModal.Peek() == ModalSettings)
}

func (a *AppState) refreshCacheStats(includeDisk bool) {
	c := a.catalog
	if c == nil {
		a.metrics.Set(cacheMetrics{})
		return
	}
	var m cacheMetrics
	for i := range c.Assets {
		r := &c.Assets[i]
		if _, failed := a.failures[r.ID]; failed {
			m.failed++
		} else if r.ThumbnailReady {
			m.ready++
		} else {
			m.missing++
		}
		m.source += r.SizeKB
	}
	root := c.Root
	ctx := a.ctx
	current := a.metrics.Peek()
	m.disk, m.indexSize, m.indexExists, m.valid, m.records = current.disk, current.indexSize, current.indexExists, current.valid, current.records
	a.metrics.Set(m)
	if ctx == nil || !includeDisk {
		return
	}
	a.statsSeq++
	seq := a.statsSeq
	go func() {
		disk := imaging.GetCacheStats(root)
		m.disk = uint64(disk.SizeBytes+1023) / 1024
		st, err := os.Stat(protocol.CatalogPath(root))
		m.indexExists = err == nil
		m.valid = false
		m.records = 0
		m.indexSize = 0
		if err == nil {
			m.indexSize = uint64(st.Size()+1023) / 1024
			// Fast O(1) header-only read instead of parsing 25,000+ JSONL lines!
			if hdr, valid := protocol.ReadCatalogHeader(root); valid {
				m.valid = true
				if hdr.AssetCount != nil {
					m.records = *hdr.AssetCount
				}
			}
		}
		ctx.Post(func() {
			if a.catalog == c && seq == a.statsSeq {
				a.metrics.Set(m)
			}
		})
	}()
}

// An immutable copy is made on the UI thread. Only the last pending
// snapshot is written, in order, even during back-to-back watch events.
func (a *AppState) saveCatalog(c *library.Catalog) {
	if c == nil {
		return
	}
	a.scheduleSharedIndex()
	copyCat := library.Catalog{Root: c.Root, Assets: slices.Clone(c.Assets)}
	a.saveSeq++
	seq := a.saveSeq
	ctx := a.ctx
	a.saveWrites.Add(1)
	go func() {
		defer a.saveWrites.Done()
		a.saveMu.Lock()
		defer a.saveMu.Unlock()
		if a.saveEpoch.Load() > seq {
			return
		}
		a.saveEpoch.Store(seq)
		err := copyCat.SaveSnapshot()
		if ctx != nil {
			ctx.Post(func() {
				if a.catalog != c || seq != a.saveSeq {
					return
				}
				a.indexBusy.Set(false)
				if err != nil {
					a.ToastError("索引写入", err)
				}
				if a.activeModal.Peek() == ModalSettings {
					a.RefreshCacheStats()
				}
			})
		}
	}()
}

func (a *AppState) clearIndex() {
	if a.catalog == nil {
		return
	}
	a.saveMu.Lock()
	a.saveSeq++
	a.saveEpoch.Store(a.saveSeq)
	err := os.Remove(protocol.CatalogPath(a.catalog.Root))
	a.saveMu.Unlock()
	if err != nil && !os.IsNotExist(err) {
		a.ToastError("清理目录索引", err)
		return
	}
	a.refreshCacheStats(true)
	a.Toast("已清理本地目录索引")
}

func (a *AppState) clearCache() {
	if a.catalog == nil || a.thumbRunning.Peek() {
		return
	}
	if err := imaging.ClearCache(a.catalog.Root); err != nil {
		a.ToastError("清理缩略图缓存", err)
		return
	}
	for i := range a.catalog.Assets {
		r := &a.catalog.Assets[i]
		r.ThumbnailReady = false
		r.ThumbnailPath = ""
		r.ThumbHash = ""
		r.ThumbWidth = 0
		r.ThumbHeight = 0
		r.ThumbSizeKB = 0
	}
	clear(a.failures)
	a.texCache.Clear()
	if a.thumbHashes != nil {
		a.thumbHashes.Clear()
	}
	a.progress.Set(0)
	a.thumbProgress.Set("")
	a.RecomputeFilter()
	a.refreshCacheStats(true)
	a.saveCatalog(a.catalog)
	a.Toast("已清理缩略图缓存")
}

func (a *AppState) openedLibrary() {
	if a.catalog == nil {
		return
	}
	a.RefreshCacheStats()
	// Zero-interruption Sooty style: never block the user with an initial modal prompt;
	// silently prioritize viewport tiles and generate HEIC thumbnails in the background.
	a.autoThumbnails()
	a.scheduleTextIndex()
}
func (a *AppState) afterScan() {
	for id := range a.failures {
		if a.catalog.FindIndexByID(id) < 0 {
			delete(a.failures, id)
		}
	}
	a.RefreshCacheStats()
	if a.watchEnabled && a.activeModal.Peek() != ModalPrompt {
		a.autoThumbnails()
	}
	a.scheduleTextIndex()
}
func (a *AppState) selectFolders(all bool) {
	clear(a.checkedFolders)
	if all && a.catalog != nil {
		for _, f := range a.catalog.Folders {
			if f.Path != "/" {
				a.checkedFolders[f.Path] = true
			}
		}
	}
	a.folderRev.Update(func(n int) int { return n + 1 })
}
func (a *AppState) toggleFolder(path string) {
	if a.checkedFolders[path] {
		delete(a.checkedFolders, path)
	} else {
		a.checkedFolders[path] = true
	}
	a.folderRev.Update(func(n int) int { return n + 1 })
}
func (a *AppState) StartThumbnailGeneration(overwrite, onlyActive bool) {
	var folders map[string]bool
	if onlyActive && a.activeFolder.Peek() != "/" {
		folders = map[string]bool{a.activeFolder.Peek(): true}
	}
	a.generate(folders, overwrite, false, false)
}
func (a *AppState) autoThumbnails() {
	if a.watchEnabled && a.activeModal.Peek() != ModalPrompt {
		a.generate(nil, false, false, true)
	}
}

// Queue entries are tied to the file fingerprint, never a mutable row index.
type thumbJob struct {
	mu      sync.Mutex
	pending map[string]library.AssetRecord
	order   []string
	urgent  []string
	next    int
	more    bool
}

func (j *thumbJob) prioritize(ids []string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.urgent = j.urgent[:0]
	for _, id := range ids {
		if _, ok := j.pending[id]; ok {
			j.urgent = append(j.urgent, id)
		}
	}
}
func (j *thumbJob) take() (library.AssetRecord, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	for len(j.pending) > 0 {
		var id string
		if len(j.urgent) > 0 {
			id = j.urgent[0]
			j.urgent = j.urgent[1:]
		} else {
			id = j.order[j.next]
			j.next++
		}
		if r, ok := j.pending[id]; ok {
			delete(j.pending, id)
			return r, true
		}
	}
	return library.AssetRecord{}, false
}

type result struct {
	imaging.GenerateResult
	r  library.AssetRecord
	kb uint64
}

func (a *AppState) generate(folders map[string]bool, overwrite, retry, automatic bool) {
	if a.catalog == nil || a.ctx == nil {
		return
	}
	if a.activeJob != nil {
		if automatic {
			a.activeJob.more = true
		}
		return
	}
	j := &thumbJob{pending: map[string]library.AssetRecord{}}
	for _, r := range a.catalog.Assets {
		if retry && a.failures[r.ID] == "" || automatic && a.failures[r.ID] != "" || !overwrite && r.ThumbnailReady {
			continue
		}
		if folders != nil {
			match := false
			for path := range folders {
				if r.Folder == path || strings.HasPrefix(r.Folder, path+"/") {
					match = true
					break
				}
			}
			if !match {
				continue
			}
		}
		j.pending[r.ID] = r
		j.order = append(j.order, r.ID)
	}
	if len(j.order) == 0 {
		if !automatic {
			a.Toast("没有待生成的缩略图")
		}
		return
	}
	if g := a.gallery; g.lastDrawnEnd <= len(a.visibleIDs) && g.lastDrawnStart < g.lastDrawnEnd {
		j.prioritize(a.visibleIDs[g.lastDrawnStart:g.lastDrawnEnd])
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.thumbCancel = cancel
	a.activeJob = j
	a.thumbRunning.Set(true)
	a.progress.Set(0)
	a.thumbProgress.Set(fmt.Sprintf("准备生成 %d 张缩略图…", len(j.order)))
	root, uiCtx := a.catalog.Root, a.ctx

	results := make(chan result, 48)
	var wg sync.WaitGroup
	for range min(4, len(j.order)) {
		wg.Go(func() {
			for ctx.Err() == nil {
				r, ok := j.take()
				if !ok {
					return
				}
				uri, w, h, tw, th, tb, thash, pal, err := imaging.GenerateOne(root, &r, overwrite)
				var kb uint64
				if err == nil && tb > 0 {
					kb = max(1, uint64(tb+1023)/1024)
				}
				res := result{imaging.GenerateResult{ThumbPath: uri, ThumbHash: thash, Width: w, Height: h, ThumbW: tw, ThumbH: th, ThumbBytes: tb, Palette: pal, Err: err}, r, kb}
				select {
				case results <- res:
				case <-ctx.Done():
					return
				}
			}
		})
	}
	go func() {
		wg.Wait()
		_ = protocol.OpenThumbPack(root).FlushIndex()
		// No automatic size cap: thumbnails are part of the library (as with
		// Eagle or Lightroom previews). Trimming them made the catalog point at
		// deleted entries, so those tiles fell back to decoding originals (10-50x
		// slower) and were regenerated on the next open, only to be trimmed again.
		close(results)
	}()
	go func() {
		defer cancel()
		ticker := time.NewTicker(80 * time.Millisecond)
		defer ticker.Stop()
		var batch []result
		completed := 0
		for {
			done := false
			select {
			case res, ok := <-results:
				if ok {
					batch = append(batch, res)
					if len(batch) < 16 {
						continue
					}
				} else {
					done = true
				}
			case <-ticker.C:
				if len(batch) == 0 {
					continue
				}
			case <-ctx.Done():
				return
			}
			if ctx.Err() != nil {
				return
			}
			chunk := batch
			batch = nil
			completed += len(chunk)
			count := completed
			uiCtx.Post(func() {
				if a.activeJob != j || a.catalog == nil || a.catalog.Root != root {
					return
				}
				a.applyThumbnails(chunk)
				a.progress.Set(float64(count) / float64(len(j.order)))
				if !done {
					if len(chunk) > 0 {
						a.thumbProgress.Set(fmt.Sprintf("进度 %d/%d · 当前：%s", count, len(j.order), chunk[len(chunk)-1].r.Name))
					}
					return
				}
				a.activeJob = nil
				a.thumbRunning.Set(false)
				a.thumbProgress.Set(fmt.Sprintf("上次已完成 %d 个素材 · 失败 %d", count, len(a.failures)))
				a.RefreshCacheStats()
				a.saveCatalog(a.catalog)
				a.RecomputeFilter()
				a.libraryRev.Update(func(v uint64) uint64 { return v + 1 })
				if j.more {
					a.autoThumbnails()
				}
			})
			if done {
				return
			}
		}
	}()
}

func (a *AppState) applyThumbnails(batch []result) {
	for _, res := range batch {
		i := a.catalog.FindIndexByID(res.r.ID)
		if i < 0 {
			continue
		}
		r := &a.catalog.Assets[i]
		if r.ModifiedNS != res.r.ModifiedNS || r.Bytes != res.r.Bytes || r.ModifiedUnix != res.r.ModifiedUnix {
			continue
		}
		if res.Err != nil {
			a.failures[r.ID] = res.Err.Error()
			continue
		}
		delete(a.failures, r.ID)
		a.texCache.SourceImproved(r.ID)
		r.ThumbnailReady = true
		r.ThumbnailPath = res.ThumbPath
		if res.ThumbHash != "" {
			r.ThumbHash = res.ThumbHash
		}
		r.ThumbWidth = res.ThumbW
		r.ThumbHeight = res.ThumbH
		r.ThumbSizeKB = res.kb
		if res.Width > 0 {
			r.Width = res.Width
			r.Height = res.Height
		}
		if len(res.Palette) > 0 {
			r.Palette = res.Palette
			r.PaletteOKLab = nil
			r.PaletteShares = nil
			for _, sw := range res.Palette {
				r.PaletteOKLab = append(r.PaletteOKLab, library.RGBToOKLab(sw.R, sw.G, sw.B))
				r.PaletteShares = append(r.PaletteShares, sw.Share)
			}
		}
	}
	a.texRev.Update(func(v uint64) uint64 { return v + 1 })
}
func (a *AppState) CancelThumbnailGeneration() {
	if a.thumbCancel != nil {
		a.thumbCancel()
		a.thumbCancel = nil
	}
	a.activeJob = nil
	a.thumbRunning.Set(false)
	a.thumbProgress.Set("已停止生成缩略图")
}
