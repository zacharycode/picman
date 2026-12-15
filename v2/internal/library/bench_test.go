package library

import (
	"image"
	"image/color"
	"os"
	"testing"
)

func BenchmarkCatalog25K_Scan(b *testing.B) {
	root := "/tmp/picman-stress-25000"
	if _, err := os.Stat(root); err != nil {
		b.Skip("stress library not present")
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := ScanDirectory(root); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkCatalog25K_LoadSnapshot(b *testing.B) {
	root := "/tmp/picman-stress-25000"
	if _, err := os.Stat(root); err != nil {
		b.Skip("stress library not present")
	}
	cat, err := ScanDirectory(root)
	if err != nil {
		b.Fatal(err)
	}
	if err := cat.SaveSnapshot(); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, ok := LoadFromSnapshot(root); !ok {
			b.Fatal("snapshot load failed")
		}
	}
}

func BenchmarkCatalog25K_FilterAndSortName(b *testing.B) {
	root := "/tmp/picman-stress-25000"
	if _, err := os.Stat(root); err != nil {
		b.Skip("stress library not present")
	}
	cat, ok := LoadFromSnapshot(root)
	if !ok {
		var err error
		cat, err = ScanDirectory(root)
		if err != nil {
			b.Fatal(err)
		}
	}
	dst := make([]int, 0, len(cat.Assets))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		dst = cat.Filter(FilterQuery{Folder: "/", Query: "asset"}, dst[:0])
		cat.Sort(dst, SortName, false)
	}
}

func BenchmarkCatalog25K_SortDate(b *testing.B) {
	root := "/tmp/picman-stress-25000"
	if _, err := os.Stat(root); err != nil {
		b.Skip("stress library not present")
	}
	cat, ok := LoadFromSnapshot(root)
	if !ok {
		var err error
		cat, err = ScanDirectory(root)
		if err != nil {
			b.Fatal(err)
		}
	}
	base := make([]int, len(cat.Assets))
	for i := range base {
		base[i] = i
	}
	work := make([]int, len(base))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		copy(work, base)
		cat.Sort(work, SortDate, true)
	}
}

func BenchmarkExtractPalette(b *testing.B) {
	img := image.NewRGBA(image.Rect(0, 0, 240, 180))
	for y := 0; y < 180; y++ {
		for x := 0; x < 240; x++ {
			img.SetRGBA(x, y, color.RGBA{R: uint8(x), G: uint8(y), B: uint8((x + y) / 2), A: 255})
		}
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = ExtractPalette(img, 5)
	}
}
