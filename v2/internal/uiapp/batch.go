package uiapp

import (
	"os"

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
