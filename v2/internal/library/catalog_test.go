package library

import (
	"image"
	"image/color"
	"os"
	"runtime"
	"testing"
	"time"

	"picman/internal/protocol"
)

func TestPaletteExtractAndOKLabMatch(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 128, 128))
	// 75% vibrant coral orange, 25% deep navy
	for y := 0; y < 128; y++ {
		for x := 0; x < 128; x++ {
			if y < 96 {
				img.SetRGBA(x, y, color.RGBA{R: 240, G: 95, B: 60, A: 255})
			} else {
				img.SetRGBA(x, y, color.RGBA{R: 20, G: 40, B: 90, A: 255})
			}
		}
	}
	palette := ExtractPalette(img, 5)
	if len(palette) < 2 {
		t.Fatalf("expected at least 2 swatches, got %+v", palette)
	}
	labs := make([]OKLab, len(palette))
	shares := make([]float32, len(palette))
	for i, sw := range palette {
		labs[i] = RGBToOKLab(sw.R, sw.G, sw.B)
		shares[i] = sw.Share
	}

	// Should match coral orange with >= 50% share
	if !MatchesColor(labs, shares, RGBToOKLab(245, 90, 55), 0.12, 0.50) {
		t.Fatalf("expected palette %+v to match coral orange", palette)
	}
	// Should NOT match bright green
	if MatchesColor(labs, shares, RGBToOKLab(20, 220, 40), 0.14, 0.10) {
		t.Fatalf("expected palette %+v NOT to match green", palette)
	}
}

func TestStressLibrary25K(t *testing.T) {
	root := os.Getenv("PICMAN_STRESS_LIBRARY")
	if root == "" {
		root = "/tmp/picman-stress-25000"
	}
	if _, err := os.Stat(root); err != nil {
		t.Skipf("stress library %s not present (run npm run stress:create)", root)
	}

	runtime.GC()
	var mBefore runtime.MemStats
	runtime.ReadMemStats(&mBefore)

	t0 := time.Now()
	cat, err := ScanDirectory(root)
	scanElapsed := time.Since(t0)
	if err != nil {
		t.Fatalf("ScanDirectory: %v", err)
	}
	if len(cat.Assets) < 25000 {
		t.Fatalf("expected >= 25000 assets, got %d", len(cat.Assets))
	}

	runtime.GC()
	var mAfter runtime.MemStats
	runtime.ReadMemStats(&mAfter)
	heapMB := float64(mAfter.HeapAlloc) / (1024 * 1024)

	tSave := time.Now()
	if err := cat.SaveSnapshot(); err != nil {
		t.Fatalf("SaveSnapshot: %v", err)
	}
	saveElapsed := time.Since(tSave)

	tRestore := time.Now()
	restored, ok := LoadFromSnapshot(root)
	restoreElapsed := time.Since(tRestore)
	if !ok || len(restored.Assets) != len(cat.Assets) {
		t.Fatalf("LoadFromSnapshot failed: ok=%v len=%d want=%d", ok, len(restored.Assets), len(cat.Assets))
	}

	// Measure multi-criteria filter speed on 25,000 items
	buf := make([]int, 0, len(cat.Assets))
	tFilter := time.Now()
	for i := 0; i < 10; i++ {
		buf = cat.Filter(FilterQuery{
			Kind:  protocol.KindPNG,
			Query: "asset",
		}, buf)
	}
	avgFilter := time.Since(tFilter) / 10

	t.Logf("25K Stress Results (%d assets, %d folders):", len(cat.Assets), len(cat.Folders))
	t.Logf("  Full parallel scan:   %v (old Tauri/Rust baseline: 727ms)", scanElapsed)
	t.Logf("  JSONL snapshot save:  %v", saveElapsed)
	t.Logf("  JSONL snapshot load:  %v (old Tauri/Rust baseline: 219ms)", restoreElapsed)
	t.Logf("  25k filter avg:       %v (matched %d items)", avgFilter, len(buf))
	t.Logf("  Catalog heap memory:  %.2f MB", heapMB)
}
