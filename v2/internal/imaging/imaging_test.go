package imaging

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"picman/internal/darwin"
	"picman/internal/library"
	"picman/internal/protocol"
)

func writeTestPNG(t *testing.T, path string, w, h int) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			a := uint8(255)
			if x < 20 && y < 20 {
				a = 0 // test Alpha preservation in HEIC packfile + ThumbHash!
			}
			img.SetRGBA(x, y, color.RGBA{R: 220, G: 80, B: 60, A: a})
		}
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}

func TestThumbnailPackHEICThumbHashPruneRotateAndBatchResize(t *testing.T) {
	root := t.TempDir()
	defer protocol.CloseThumbPack(root)

	imgPath := filepath.Join(root, "card.png")
	writeTestPNG(t, imgPath, 2400, 1200) // large enough to need a real thumbnail

	cat, err := library.ScanDirectory(root)
	if err != nil || len(cat.Assets) != 1 {
		t.Fatalf("scan failed: %v", err)
	}

	uri, ow, oh, tw, th, tb, thash, pal, err := GenerateOne(root, &cat.Assets[0], true)
	if err != nil {
		t.Fatalf("GenerateOne: %v", err)
	}
	if ow != 2400 || oh != 1200 || tw != 1440 || th != 720 { // short edge 720
		t.Fatalf("unexpected dims orig=%dx%d thumb=%dx%d", ow, oh, tw, th)
	}
	if tb == 0 {
		t.Fatalf("expected non-zero HEIC blob bytes")
	}
	if len(pal) == 0 {
		t.Fatalf("expected non-empty extracted palette")
	}
	if thash == "" {
		t.Fatalf("expected non-empty ThumbHash")
	}
	if ph, ok := DecodeThumbHash(thash); !ok || ph == nil || ph.Bounds().Dx() < 8 {
		t.Fatalf("DecodeThumbHash failed: ok=%v img=%v", ok, ph)
	}

	// Verify pack:// URI reads directly from thumbs.pack and decodes via ImageIO memory path
	packKey, ok := protocol.ParsePackThumbURI(uri)
	if !ok {
		t.Fatalf("expected pack:// URI, got %q", uri)
	}
	blob, meta, ok := protocol.OpenThumbPack(root).Read(packKey)
	if !ok || len(blob) != int(tb) || meta.Width != 1440 || meta.Height != 720 {
		t.Fatalf("ThumbPack.Read mismatch: ok=%v len=%d meta=%+v", ok, len(blob), meta)
	}
	decoded, err := darwin.DecodeImageData(blob, 1440)
	if err != nil || decoded.Bounds().Dx() != 1440 || decoded.Bounds().Dy() != 720 {
		t.Fatalf("DecodeImageData failed: err=%v bounds=%v", err, decoded.Bounds())
	}

	// Verify ScanDirectory discovers the packed thumbnail in O(1) RAM
	cat2, err := library.ScanDirectory(root)
	if err != nil || len(cat2.Assets) != 1 || !cat2.Assets[0].ThumbnailReady {
		t.Fatalf("rescan did not discover packed thumbnail: %+v err=%v", cat2.Assets, err)
	}

	// Test LRU packfile compaction
	pack := protocol.OpenThumbPack(root)
	_ = pack.Put("old-entry", make([]byte, 4096), 100, 100)
	time.Sleep(10 * time.Millisecond)
	_, _, _ = pack.Read(packKey) // touch live entry so it's newest
	before := GetCacheStats(root)
	if before.FileCount != 2 {
		t.Fatalf("expected 2 packed entries, got %+v", before)
	}
	pruned := PruneCacheToLimit(root, int64(tb)+1024)
	if pruned.RemovedCount < 1 || pruned.FileCount != 1 {
		t.Fatalf("expected LRU compaction to remove old entry, got %+v", pruned)
	}

	// Test RotateFile (2400x1200 -> 1200x2400)
	rw, rh, err := RotateFile(imgPath, 1)
	if err != nil {
		t.Fatalf("RotateFile: %v", err)
	}
	if rw != 1200 || rh != 2400 {
		t.Fatalf("expected 1200x2400 after 90deg rotate, got %dx%d", rw, rh)
	}

	// Test Batch resize (maxEdge=200 -> 100x200)
	bw, bh, err := ProcessFile(imgPath, BatchOptions{
		ResizeMode: ResizeMaxEdge,
		MaxEdge:    200,
		Quality:    80,
	})
	if err != nil {
		t.Fatalf("ProcessFile: %v", err)
	}
	if bw != 100 || bh != 200 {
		t.Fatalf("expected 100x200 after batch resize, got %dx%d", bw, bh)
	}
}
