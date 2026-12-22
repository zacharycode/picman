package uiapp

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// Switching folders never shows a half-loaded grid: until every visible tile
// of the new folder has its image, the previous folder stays on screen (held),
// then the new one appears in a single frame.
func TestFolderSwitchNeverShowsHalfLoadedGrid(t *testing.T) {
	root := t.TempDir()
	for _, folder := range []string{"A", "B"} {
		dir := filepath.Join(root, folder)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 16; i++ {
			img := image.NewRGBA(image.Rect(0, 0, 1600, 1200))
			c := color.RGBA{uint8(40 + i*12), uint8(90 + i*5), 160, 255}
			for p := 0; p < len(img.Pix); p += 4 {
				img.Pix[p], img.Pix[p+1], img.Pix[p+2], img.Pix[p+3] = c.R, c.G, c.B, 255
			}
			f, err := os.Create(filepath.Join(dir, folder+string(rune('a'+i))+".png"))
			if err != nil {
				t.Fatal(err)
			}
			if err := png.Encode(f, img); err != nil {
				t.Fatal(err)
			}
			f.Close()
		}
	}
	t.Setenv("HOME", t.TempDir())
	a := NewAppState(root)
	defer a.Close()
	a.viewMode.Set(ViewMasonry)
	v := ui.NewTester(a.View, 1280, 800)
	defer v.Close()
	g := a.gallery
	visibleMissing := func() (missing, visible int) {
		for i := g.lastDrawnStart; i < g.lastDrawnEnd && i < len(a.visibleIdx); i++ {
			r, ok := g.TileWindowRect(i)
			if !ok || r.Y > 800 || r.Y+r.H < TopBarHeight {
				continue
			}
			visible++
			if _, _, ok := a.texCache.GetFast(a.catalog.Assets[a.visibleIdx[i]].ID); !ok {
				missing++
			}
		}
		return
	}
	a.activeFolder.Set("/A")
	waitUntil(t, v, func() bool { m, n := visibleMissing(); return n > 0 && m == 0 })

	a.texCache.Clear() // the new folder must decode: a hold is needed
	a.activeFolder.Set("/B")
	start := time.Now()
	held := false
	for i := 0; i < 200; i++ {
		v.Advance(16 * time.Millisecond)
		if g.holding {
			held = true
		} else if m, n := visibleMissing(); m > 0 && time.Since(start) < maxHold {
			t.Fatalf("frame %d: new folder shown with %d/%d tiles missing their image", i, m, n)
		} else if n > 0 && m == 0 {
			break
		}
		time.Sleep(4 * time.Millisecond)
	}
	if !held {
		t.Fatal("previous folder was not held while the new one decoded")
	}
	if g.holding {
		t.Fatal("hold never ended")
	}
}
