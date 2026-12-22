package uiapp

import (
	"fmt"
	"image/color"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// Resizing the window changes the column count; the image at the top of
// the view must stay there instead of the grid jumping to other rows.
func TestGridKeepsTopImageOnResize(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := t.TempDir()
	for i := 0; i < 240; i++ {
		w, h := 60+(i%5)*20, 60+(i%7)*15
		createTestPNG(t, filepath.Join(root, fmt.Sprintf("img-%03d.png", i)), w, h, color.RGBA{R: uint8(i), G: 120, B: 200, A: 255})
	}
	_ = os.MkdirAll(root, 0o755)
	for _, mode := range []ViewMode{ViewAdaptive, ViewMasonry} {
		t.Run(string(mode), func(t *testing.T) {
			a := NewAppState(root)
			defer a.Close()
			a.viewMode.Set(mode)
			v := ui.NewTester(a.View, 1280, 820)
			defer v.Close()
			if len(a.visibleIdx) < 200 {
				t.Fatalf("library has %d items", len(a.visibleIdx))
			}
			for i := 0; i < 8; i++ {
				v.Scroll(ui.Point{X: 600, Y: 400}, 0, 400)
				v.Advance(16 * time.Millisecond)
			}
			v.Advance(300 * time.Millisecond)
			startY := a.gallery.scroll.Y()
			if startY < 500 {
				t.Fatalf("did not scroll: %v", startY)
			}
			want, _ := a.gallery.anchorAt(startY)
			cols := map[int]bool{}
			for _, w := range []float32{1180, 1060, 940, 1010, 1240, 1500, 1280} {
				v.Resize(w, 820)
				v.Frame()
				cols[a.gallery.cols] = true
				y, h := a.gallery.tileSpan(want)
				if sy := a.gallery.scroll.Y(); sy < y-0.5 || sy >= y+h {
					t.Fatalf("width %v (%d cols): image %d spans %v..%v, view top at %v", w, a.gallery.cols, want, y, y+h, sy)
				}
			}
			if len(cols) < 3 {
				t.Fatalf("resizes did not change the column count: %v", cols)
			}
		})
	}
}
