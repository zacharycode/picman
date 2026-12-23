package imaging

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"os"
	"runtime"
	"sync"
	"sync/atomic"

	"picman/internal/darwin"
	"picman/internal/library"
	"picman/internal/protocol"
)

// Thumbnails follow the short-edge standard in protocol/thumbspec.go
// (720 px short edge, long edge capped at 2048, or 6144 for very tall images).
const ThumbJPEGQuality = protocol.ThumbJPEGQuality

// ThumbnailQuality is kept as a lightweight alias for legacy API/test compatibility;
// all thumbnails use the single short-edge Retina standard.
type ThumbnailQuality string

const (
	QualityStandard ThumbnailQuality = "retina"
)

type CacheStats struct {
	FileCount    int
	SizeBytes    int64
	RemovedCount int
}

type GenerateProgress struct {
	Completed int
	Failed    int
	Total     int
	Current   string
	Done      bool
}

type GenerateResult struct {
	AssetIndex int
	ThumbPath  string
	ThumbHash  string
	Width      uint32
	Height     uint32
	ThumbW     uint32
	ThumbH     uint32
	ThumbBytes uint32
	Palette    []protocol.ColorSwatch
	Err        error
}

var heavyDecodeSlot = make(chan struct{}, 1)

func heavyDecode(k protocol.AssetKind, w, h int) bool {
	switch k {
	case protocol.KindJPG, protocol.KindHEIC, protocol.KindSVG:
		return false // ImageIO scales these while decoding
	}
	if k.IsVideo() {
		return false // the video decoder scales its pictures
	}
	return w <= 0 || h <= 0 || int64(w)*int64(h) > 8_000_000
}

func hasTransparency(img *image.RGBA) bool {
	b := img.Bounds()
	stepY := max(1, b.Dy()/32)
	stepX := max(1, b.Dx()/32)
	for y := b.Min.Y; y < b.Max.Y; y += stepY {
		row := (y - b.Min.Y) * img.Stride
		for x := b.Min.X; x < b.Max.X; x += stepX {
			if img.Pix[row+(x-b.Min.X)*4+3] < 250 {
				return true
			}
		}
	}
	return false
}

// GenerateOne creates or reuses a Retina short-edge JPEG thumbnail inside the library's
// single packfile container (.picman/cache/thumbnails/thumbs.pack), extracts dominant OKLab
// colors, and computes a 25-byte ThumbHash placeholder — with ZERO temporary files on disk.
func GenerateOne(root string, asset *library.AssetRecord, overwrite bool) (thumbURI string, origW, origH, thumbW, thumbH, thumbBytes uint32, thumbHash string, palette []protocol.ColorSwatch, err error) {
	pack := protocol.OpenThumbPack(root)

	st, err := os.Stat(asset.SourcePath)
	if err != nil {
		return "", 0, 0, 0, 0, 0, "", nil, err
	}
	key := protocol.ThumbPackKey(asset.RelativePath, asset.Kind, st.Size(), st.ModTime().Unix())
	uri := protocol.PackThumbURI(key)

	if !overwrite {
		if meta, ok := pack.Lookup(key); ok && meta.Width > 0 && meta.Height > 0 {
			w, h := asset.Width, asset.Height
			if w == 0 || h == 0 {
				if pw, ph, pe := darwin.ProbeDimensions(asset.SourcePath); pe == nil {
					w, h = uint32(pw), uint32(ph)
				}
			}
			if protocol.ThumbMeetsStandard(int(w), int(h), int(meta.Width), int(meta.Height)) {
				return uri, w, h, meta.Width, meta.Height, meta.Length, asset.ThumbHash, asset.Palette, nil
			}
		}
	}

	// Single-open hardware ImageIO decode + original dimension probe.
	// The decode size depends on the original's shape (short-edge standard),
	// so read the header first when the catalog does not know it yet.
	origW, origH = asset.Width, asset.Height
	if origW == 0 || origH == 0 {
		if pw, ph, pe := darwin.ProbeDimensions(asset.SourcePath); pe == nil && pw > 0 && ph > 0 {
			origW, origH = uint32(pw), uint32(ph)
		}
	}
	// Formats without an embedded preview or DCT/tile scaling (PNG, WebP, GIF,
	// TIFF...) are decoded at full size by ImageIO before downsampling: a
	// 1170x12000 PNG briefly needs ~56 MB. Let only one such huge decode run at
	// a time so the 4 generation workers cannot stack several of them.
	if heavyDecode(asset.Kind, int(origW), int(origH)) {
		heavyDecodeSlot <- struct{}{}
		defer func() { <-heavyDecodeSlot }()
	}
	var rgba *image.RGBA
	if edge := protocol.ThumbLongEdge(int(origW), int(origH)); edge > 0 {
		rgba, err = darwin.DecodeThumbnail(asset.SourcePath, edge)
	} else {
		var pw, ph int
		rgba, pw, ph, err = darwin.DecodeThumbnailWithMeta(asset.SourcePath, protocol.ThumbShortEdge)
		if pw > 0 && ph > 0 {
			origW, origH = uint32(pw), uint32(ph)
		}
	}
	if err != nil || rgba == nil {
		if err == nil {
			err = fmt.Errorf("empty decoded thumbnail")
		}
		return "", origW, origH, 0, 0, 0, "", nil, err
	}

	palette = library.ExtractPalette(rgba, 5)
	thumbHash = EncodeThumbHash(rgba)
	b := rgba.Bounds()
	tw, th := uint32(b.Dx()), uint32(b.Dy())

	// Small originals are shown directly: store only the marker.
	if protocol.ThumbUseOriginal(asset.Kind, int(origW), int(origH), st.Size()) {
		return putOriginalMarker(pack, key, uri, asset, st, origW, origH, tw, th, thumbHash, palette)
	}

	// Encode in memory: JPEG for fast decoding (see protocol.ThumbJPEGQuality),
	// PNG only for images that need their transparency.
	usePNG := (asset.Kind == protocol.KindPNG || asset.Kind == protocol.KindWebP || asset.Kind == protocol.KindSVG || asset.Kind == protocol.KindGIF || asset.Kind == protocol.KindHEIC || asset.Kind == protocol.KindJXL) && hasTransparency(rgba)
	var encoded []byte
	var encErr error
	if usePNG {
		var buf bytes.Buffer
		enc := png.Encoder{CompressionLevel: png.BestSpeed}
		encErr = enc.Encode(&buf, rgba)
		encoded = buf.Bytes()
	} else {
		encoded, encErr = darwin.EncodeImageData(rgba, ".jpg", ThumbJPEGQuality)
		if encErr != nil || len(encoded) == 0 {
			var buf bytes.Buffer
			encErr = jpeg.Encode(&buf, rgba, &jpeg.Options{Quality: ThumbJPEGQuality})
			encoded = buf.Bytes()
		}
	}
	if encErr != nil {
		return "", origW, origH, 0, 0, 0, thumbHash, palette, encErr
	}
	if protocol.ThumbOriginalNotLarger(asset.Kind, int(origW), int(origH), st.Size(), int64(len(encoded))) {
		return putOriginalMarker(pack, key, uri, asset, st, origW, origH, tw, th, thumbHash, palette)
	}

	if latest, e := os.Stat(asset.SourcePath); e != nil || !os.SameFile(st, latest) || !latest.ModTime().Equal(st.ModTime()) {
		return "", origW, origH, 0, 0, 0, thumbHash, palette, fmt.Errorf("源文件有变化，请重试")
	}

	if err := pack.Put(key, encoded, tw, th); err != nil {
		return "", origW, origH, tw, th, 0, thumbHash, palette, err
	}
	return uri, origW, origH, tw, th, uint32(len(encoded)), thumbHash, palette, nil
}

// putOriginalMarker records that asset is displayed from its original (see
// protocol.ThumbUseOriginal). The entry keeps the displayed size, so it meets
// the thumbnail standard and is reused like a real thumbnail.
func putOriginalMarker(pack *protocol.ThumbPack, key, uri string, asset *library.AssetRecord, st os.FileInfo, origW, origH, tw, th uint32, thumbHash string, palette []protocol.ColorSwatch) (string, uint32, uint32, uint32, uint32, uint32, string, []protocol.ColorSwatch, error) {
	if latest, e := os.Stat(asset.SourcePath); e != nil || !os.SameFile(st, latest) || !latest.ModTime().Equal(st.ModTime()) {
		return "", origW, origH, 0, 0, 0, thumbHash, palette, fmt.Errorf("源文件有变化，请重试")
	}
	if err := pack.Put(key, protocol.ThumbOriginalMarker, tw, th); err != nil {
		return "", origW, origH, tw, th, 0, thumbHash, palette, err
	}
	return uri, origW, origH, tw, th, uint32(len(protocol.ThumbOriginalMarker)), thumbHash, palette, nil
}

// GenerateBatch runs bounded concurrent thumbnail, ThumbHash & palette generation.
func GenerateBatch(
	ctx context.Context,
	root string,
	cat *library.Catalog,
	indices []int,
	overwrite bool,
	onProgress func(GenerateProgress),
	onResult func(GenerateResult),
) {
	total := len(indices)
	if total == 0 {
		if onProgress != nil {
			onProgress(GenerateProgress{Done: true})
		}
		return
	}

	workers := min(max(4, runtime.NumCPU()/2+1), 6)
	jobs := make(chan int, min(total, 64))

	var completed atomic.Int64
	var failed atomic.Int64
	var wg sync.WaitGroup

	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idx := range jobs {
				if ctx.Err() != nil {
					return
				}
				asset := cat.Assets[idx]
				uri, ow, oh, tw, th, tb, thash, palette, err := GenerateOne(root, &asset, overwrite)
				if err != nil {
					failed.Add(1)
				}
				done := int(completed.Add(1))
				if onResult != nil {
					onResult(GenerateResult{
						AssetIndex: idx,
						ThumbPath:  uri,
						ThumbHash:  thash,
						Width:      ow,
						Height:     oh,
						ThumbW:     tw,
						ThumbH:     th,
						ThumbBytes: tb,
						Palette:    palette,
						Err:        err,
					})
				}
				if onProgress != nil && (done%8 == 0 || done == total) {
					onProgress(GenerateProgress{
						Completed: done,
						Failed:    int(failed.Load()),
						Total:     total,
						Current:   asset.Name,
					})
				}
			}
		}()
	}

	for _, idx := range indices {
		select {
		case <-ctx.Done():
			break
		case jobs <- idx:
		}
	}
	close(jobs)
	wg.Wait()

	_ = protocol.OpenThumbPack(root).FlushIndex()

	if onProgress != nil {
		onProgress(GenerateProgress{
			Completed: int(completed.Load()),
			Failed:    int(failed.Load()),
			Total:     total,
			Done:      true,
		})
	}
}

func GetCacheStats(root string) CacheStats {
	count, size := protocol.OpenThumbPack(root).Stats()
	return CacheStats{
		FileCount: count,
		SizeBytes: size,
	}
}

// PruneCacheToLimit compacts thumbs.pack to stay within maxBytes, keeping newest-accessed thumbnails.
func PruneCacheToLimit(root string, maxBytes int64) CacheStats {
	removed, count, size := protocol.OpenThumbPack(root).PruneToLimit(maxBytes)
	return CacheStats{
		FileCount:    count,
		SizeBytes:    size,
		RemovedCount: removed,
	}
}

func ClearCache(root string) error {
	return protocol.OpenThumbPack(root).Clear()
}
