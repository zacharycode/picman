package imaging

import (
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func scene(w, h int, shift float64, bright int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			fx, fy := float64(x)/float64(w), float64(y)/float64(h)
			v := 0.5 + 0.5*math.Sin(6*fx+shift)*math.Cos(4*fy)
			r := min(255, int(v*200)+bright)
			g := min(255, int(fy*180)+bright)
			b := min(255, int((1-fx)*160)+bright)
			img.Set(x, y, color.RGBA{uint8(r), uint8(g), uint8(b), 255})
		}
	}
	return img
}

func TestFindDuplicates(t *testing.T) {
	dir := t.TempDir()
	same := filepath.Join(dir, "same.bin")
	if err := os.WriteFile(same, []byte("identical-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	copyPath := filepath.Join(dir, "same-copy.bin")
	if err := os.WriteFile(copyPath, []byte("identical-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(dir, "other.bin")
	if err := os.WriteFile(other, []byte("different-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}

	orig := EncodeThumbHash(scene(200, 150, 0, 0))
	retouched := EncodeThumbHash(scene(160, 120, 0, 8)) // smaller and a little brighter
	unrelated := EncodeThumbHash(scene(200, 150, 2.6, 60))

	items := []DupItem{
		{ID: "a.png", Path: same, Bytes: 15},
		{ID: "a-copy.png", Path: copyPath, Bytes: 15},
		{ID: "b.png", Path: other, Bytes: 15},
		{ID: "photo.jpg", Bytes: 1000, Width: 200, Height: 150, ThumbHash: orig},
		{ID: "photo-small.jpg", Bytes: 600, Width: 160, Height: 120, ThumbHash: retouched},
		{ID: "other.jpg", Bytes: 1200, Width: 200, Height: 150, ThumbHash: unrelated},
	}
	groups := FindDuplicates(items, nil)
	var exact, similar []string
	for _, g := range groups {
		ids := slices.Clone(g.IDs)
		slices.Sort(ids)
		if g.Exact {
			exact = append(exact, ids...)
		} else {
			similar = append(similar, ids...)
		}
	}
	if !slices.Equal(exact, []string{"a-copy.png", "a.png"}) {
		t.Fatalf("exact duplicates: %v", exact)
	}
	if !slices.Equal(similar, []string{"photo-small.jpg", "photo.jpg"}) {
		t.Fatalf("similar images: %v (groups %+v)", similar, groups)
	}
}
