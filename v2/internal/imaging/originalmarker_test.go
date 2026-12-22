package imaging

import (
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"
	"time"

	"picman/internal/library"
	"picman/internal/protocol"
)

func writeNoisyJPEG(t *testing.T, path string, w, h, q int) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	seed := uint32(w*31 + h)
	for i := range img.Pix {
		seed = seed*1664525 + 1013904223
		img.Pix[i] = uint8(seed>>24)/4 + uint8(i/(w*4))%160
		if i%4 == 3 {
			img.Pix[i] = 255
		}
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := jpeg.Encode(f, img, &jpeg.Options{Quality: q}); err != nil {
		t.Fatal(err)
	}
}

func TestThumbUseOriginalRule(t *testing.T) {
	cases := []struct {
		kind  protocol.AssetKind
		w, h  int
		bytes int64
		want  bool
	}{
		{protocol.KindJPG, 800, 600, 120 << 10, true},   // smaller than a thumbnail
		{protocol.KindPNG, 640, 1136, 900 << 10, true},  // small screenshot
		{protocol.KindJPG, 4000, 3000, 2 << 20, false},  // photo: needs a thumbnail
		{protocol.KindPNG, 1179, 2556, 2 << 20, false},  // Retina screenshot: 2.7x pixels
		{protocol.KindHEIC, 800, 600, 100 << 10, false}, // slow to decode
		{protocol.KindJPG, 900, 700, 4 << 20, false},    // too many bytes
	}
	for _, c := range cases {
		if got := protocol.ThumbUseOriginal(c.kind, c.w, c.h, c.bytes); got != c.want {
			t.Errorf("%s %dx%d %dKB: got %v want %v", c.kind, c.w, c.h, c.bytes>>10, got, c.want)
		}
	}
	if !protocol.ThumbOriginalNotLarger(protocol.KindJPG, 1280, 960, 100<<10, 90<<10) {
		t.Error("JPEG barely larger than its thumbnail should be shown directly")
	}
	if protocol.ThumbOriginalNotLarger(protocol.KindJPG, 1280, 960, 400<<10, 90<<10) {
		t.Error("JPEG 4x its thumbnail should keep the thumbnail")
	}
}

// A small JPEG keeps no second copy: its pack entry is the marker, and the
// texture cache shows the original for it.
func TestSmallOriginalStoresMarkerAndDisplaysOriginal(t *testing.T) {
	root := t.TempDir()
	defer protocol.CloseThumbPack(root)
	writeNoisyJPEG(t, filepath.Join(root, "small.jpg"), 800, 600, 85)
	writeNoisyJPEG(t, filepath.Join(root, "photo.jpg"), 3000, 2000, 92)
	cat, err := library.ScanDirectory(root)
	if err != nil || len(cat.Assets) != 2 {
		t.Fatalf("scan: %v", err)
	}
	pack := protocol.OpenThumbPack(root)
	for i := range cat.Assets {
		a := &cat.Assets[i]
		uri, _, _, tw, th, tb, thash, _, err := GenerateOne(root, a, false)
		if err != nil {
			t.Fatal(err)
		}
		k, _ := protocol.ParsePackThumbURI(uri)
		blob, meta, _ := pack.Read(k)
		marker := protocol.IsThumbOriginalMarker(blob)
		switch a.Name {
		case "small.jpg":
			if !marker || tw != 800 || th != 600 || thash == "" {
				t.Fatalf("small: marker=%v %dx%d hash=%q", marker, tw, th, thash)
			}
			if !protocol.ThumbMeetsStandard(800, 600, int(meta.Width), int(meta.Height)) {
				t.Fatal("marker entry must count as a valid thumbnail (no regeneration loop)")
			}
			// Display path: the texture cache decodes the original.
			tc := NewTextureCache(0, nil)
			tc.SetLibraryRoot(root)
			defer tc.Close()
			tc.Get(a.ID, a.SourcePath, uri, 512, false)
			var ok bool
			for end := time.Now().Add(3 * time.Second); time.Now().Before(end) && !ok; time.Sleep(10 * time.Millisecond) {
				_, _, ok = tc.Get(a.ID, a.SourcePath, uri, 512, false)
			}
			if !ok {
				t.Fatal("original not displayed for a marker entry")
			}
		case "photo.jpg":
			if marker || tb < 1000 {
				t.Fatalf("photo must keep a real thumbnail (marker=%v, %d bytes)", marker, tb)
			}
		}
	}
}
