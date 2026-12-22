package imaging

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"picman/internal/darwin"
	"picman/internal/library"
	"picman/internal/protocol"
)

func TestThumbTargetSizeShortEdgeStandard(t *testing.T) {
	cases := []struct{ w, h, tw, th int }{
		{4000, 3000, 960, 720},   // landscape photo: short edge 720
		{3000, 4000, 720, 960},   // portrait photo
		{1170, 2532, 720, 1558},  // phone screenshot (tall but < 2.2:1 → still within 2048)
		{1170, 10000, 719, 6144}, // long chat screenshot: tall cap keeps ~full column width
		{8000, 1000, 2048, 256},  // panorama: ordinary long-edge cap
		{600, 300, 600, 300},     // small originals are never upscaled
		{1080, 1080, 720, 720},
	}
	for _, c := range cases {
		tw, th := protocol.ThumbTargetSize(c.w, c.h)
		if abs(tw-c.tw) > 1 || abs(th-c.th) > 1 {
			t.Errorf("%dx%d → %dx%d, want %dx%d", c.w, c.h, tw, th, c.tw, c.th)
		}
	}
	// Old 384 px long-edge thumbnails must be flagged for regeneration; new ones accepted.
	if protocol.ThumbMeetsStandard(4000, 3000, 384, 288) {
		t.Error("old 384 thumbnail accepted")
	}
	if protocol.ThumbMeetsStandard(1170, 10000, 45, 384) {
		t.Error("old sliver thumbnail of a long screenshot accepted")
	}
	if !protocol.ThumbMeetsStandard(4000, 3000, 960, 720) || !protocol.ThumbMeetsStandard(600, 300, 600, 300) {
		t.Error("current-standard thumbnail rejected")
	}
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// A long screenshot must keep a readable width after a real HEIC round trip,
// and a cached old-standard entry must be regenerated rather than reused.
func TestLongScreenshotThumbnailKeepsWidth(t *testing.T) {
	root := t.TempDir()
	defer protocol.CloseThumbPack(root)
	writeTestPNG(t, filepath.Join(root, "chat.png"), 1170, 9000)
	cat, err := library.ScanDirectory(root)
	if err != nil || len(cat.Assets) != 1 {
		t.Fatalf("scan: %v", err)
	}
	a := &cat.Assets[0]
	key := protocol.ThumbPackKey(a.RelativePath, a.Kind, int64(a.Bytes), a.ModifiedUnix)
	// Simulate a cache entry left by the old 384 px standard.
	if err := protocol.OpenThumbPack(root).Put(key, []byte("old"), 50, 384); err != nil {
		t.Fatal(err)
	}
	uri, _, _, tw, th, _, _, _, err := GenerateOne(root, a, false)
	if err != nil {
		t.Fatalf("GenerateOne: %v", err)
	}
	if tw < 700 || th < 5000 {
		t.Fatalf("long screenshot thumbnail too small: %dx%d", tw, th)
	}
	k, _ := protocol.ParsePackThumbURI(uri)
	blob, _, ok := protocol.OpenThumbPack(root).Read(k)
	if !ok {
		t.Fatal("thumbnail not in pack")
	}
	// This test image has a transparent corner, so it is kept as PNG.
	if len(blob) < 4 || string(blob[1:4]) != "PNG" {
		t.Fatalf("transparent thumbnail is not PNG: % x", blob[:min(12, len(blob))])
	}
	img, err := darwin.DecodeImageData(blob, max(int(tw), int(th)))
	if err != nil || img.Bounds().Dx() < 700 {
		t.Fatalf("round trip: err=%v bounds=%v", err, img.Bounds())
	}
	t.Logf("long screenshot thumb %dx%d, %d KB", tw, th, len(blob)/1024)
}

// Opaque images (photos, screenshots) get JPEG thumbnails: they decode several
// times faster than HEIC, which is what lets a folder open fully drawn.
func TestOpaqueThumbnailIsJPEG(t *testing.T) {
	root := t.TempDir()
	defer protocol.CloseThumbPack(root)
	img := image.NewRGBA(image.Rect(0, 0, 1179, 2556))
	for i := range img.Pix {
		img.Pix[i] = uint8(i * 7)
		if i%4 == 3 {
			img.Pix[i] = 255
		}
	}
	f, err := os.Create(filepath.Join(root, "shot.png"))
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
	f.Close()
	cat, err := library.ScanDirectory(root)
	if err != nil || len(cat.Assets) != 1 {
		t.Fatalf("scan: %v", err)
	}
	uri, _, _, tw, th, _, _, _, err := GenerateOne(root, &cat.Assets[0], false)
	if err != nil {
		t.Fatal(err)
	}
	if tw != 720 {
		t.Fatalf("thumb %dx%d, want short edge 720", tw, th)
	}
	k, _ := protocol.ParsePackThumbURI(uri)
	blob, _, ok := protocol.OpenThumbPack(root).Read(k)
	if !ok || len(blob) < 3 || blob[0] != 0xFF || blob[1] != 0xD8 {
		t.Fatalf("opaque thumbnail is not JPEG")
	}
}
