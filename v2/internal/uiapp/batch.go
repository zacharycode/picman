package uiapp

import (
	"fmt"
	"os"
	"picman/internal/imaging"
	"picman/internal/library"
)

func (a *AppState) updatedImage(r *library.AssetRecord, w, h int) {
	r.Width, r.Height = uint32(w), uint32(h)
	if st, err := os.Stat(r.SourcePath); err == nil {
		r.Bytes = st.Size()
		r.ModifiedNS = st.ModTime().UnixNano()
		r.ModifiedUnix = st.ModTime().Unix()
		r.ModifiedAt = st.ModTime().Format("2006-01-02 15:04")
		r.SizeKB = uint64(st.Size()+1023) / 1024
	}
	r.ThumbnailReady = false
	r.ThumbnailPath = ""
	r.ThumbHash = ""
	r.ThumbWidth = 0
	r.ThumbHeight = 0
	r.ThumbSizeKB = 0
	r.Palette = nil
	r.PaletteOKLab = nil
	r.PaletteShares = nil
	delete(a.failures, r.ID)
	a.texCache.Invalidate(r.ID)
	a.lightbox.ClearCache()
}
func (a *AppState) runBatch(opts imaging.BatchOptions) {
	if a.batchRunning.Peek() || a.catalog == nil || a.ctx == nil {
		return
	}
	type task struct {
		path, id string
		info     os.FileInfo
		w, h     int
	}
	targets := []task{}
	for _, i := range a.SelectedCatalogIndices() {
		r := a.catalog.Assets[i]
		if !imaging.CanModifyKind(r.Kind) {
			continue
		}
		st, _ := os.Lstat(r.SourcePath)
		targets = append(targets, task{path: r.SourcePath, id: r.ID, info: st})
	}
	if len(targets) == 0 {
		return
	}
	a.CancelThumbnailGeneration()
	a.batchRunning.Set(true)
	ctx, c := a.ctx, a.catalog
	a.saveWrites.Go(func() {
		done := 0
		for i, t := range targets {
			st, e := os.Lstat(t.path)
			if e != nil || t.info == nil || !st.Mode().IsRegular() || !os.SameFile(st, t.info) || !st.ModTime().Equal(t.info.ModTime()) {
				continue
			}
			w, h, err := imaging.ProcessFile(t.path, opts)
			if err != nil {
				continue
			}
			targets[i].w, targets[i].h = w, h
			done++
		}
		ctx.Post(func() {
			a.batchRunning.Set(false)
			if a.catalog != c {
				return
			}
			for _, item := range targets {
				if item.w == 0 {
					continue
				}
				if i := c.FindIndexByID(item.id); i >= 0 && c.Assets[i].SourcePath == item.path {
					a.updatedImage(&c.Assets[i], item.w, item.h)
				}
			}
			a.closeDialog()
			a.texRev.Update(func(v uint64) uint64 { return v + 1 })
			a.libraryRev.Update(func(v uint64) uint64 { return v + 1 })
			a.RecomputeFilter()
			a.saveCatalog(c)
			a.autoThumbnails()
			if done == len(targets) {
				a.Toast(fmt.Sprintf("批量处理完成，已更新 %d 张", done))
			} else {
				a.Toast(fmt.Sprintf("批量处理完成，已更新 %d 张，失败 %d 张", done, len(targets)-done))
			}
		})
	})
}
