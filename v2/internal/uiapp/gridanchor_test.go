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

// Near a column threshold the count holds (hysteresis), and when it does
// change, the tiles glide to their places in under 200 ms instead of
// swapping places in one frame.
func TestGridColumnChangeGlides(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := t.TempDir()
	for i := 0; i < 120; i++ {
		createTestPNG(t, filepath.Join(root, fmt.Sprintf("img-%03d.png", i)), 80+(i%4)*10, 60+(i%3)*20, color.RGBA{R: uint8(i * 2), G: 90, B: 160, A: 255})
	}
	a := NewAppState(root)
	defer a.Close()
	a.viewMode.Set(ViewAdaptive)
	v := ui.NewTester(a.View, 1280, 820)
	defer v.Close()
	v.Advance(100 * time.Millisecond)

	// Find a window width where the column count changes.
	cols0 := a.gallery.cols
	w := float32(1280)
	for a.gallery.cols == cols0 && w > 900 {
		w -= 2
		v.Resize(w, 820)
		v.Frame()
	}
	if a.gallery.cols == cols0 {
		t.Fatal("no column change found")
	}
	cols1 := a.gallery.cols
	if len(a.gallery.morphFrom) == 0 {
		t.Fatal("column change did not start a glide")
	}
	// Mid-glide a tile is between its old and new place.
	v.Advance(20 * time.Millisecond)
	moving := 0
	for i := range a.gallery.drawn {
		lay, _ := a.gallery.tileRectAt(i)
		if d := a.gallery.drawn[i]; abs32(d.X-lay.X) > 1 || abs32(d.Y-lay.Y) > 1 {
			moving++
		}
	}
	if moving == 0 {
		t.Fatal("no tile was mid-glide 60 ms after the change")
	}
	v.Advance(200 * time.Millisecond)
	for i, d := range a.gallery.drawn {
		lay, _ := a.gallery.tileRectAt(i)
		if abs32(d.X-lay.X) > 0.5 || abs32(d.Y-lay.Y) > 0.5 || abs32(d.W-lay.W) > 0.5 {
			t.Fatalf("tile %d still at %+v, laid out at %+v", i, d, lay)
		}
	}
	// Wiggling the edge by a few pixels around the threshold keeps the count.
	for _, dw := range []float32{4, -2, 6, 0, 8, 2} {
		v.Resize(w+dw, 820)
		v.Frame()
		if a.gallery.cols != cols1 {
			t.Fatalf("width %v: columns flipped to %d (was %d)", w+dw, a.gallery.cols, cols1)
		}
	}
}
