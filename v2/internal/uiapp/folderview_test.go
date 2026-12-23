package uiapp

import (
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func openTestLibrary(t *testing.T, root string, want int) (*AppState, *ui.Tester) {
	t.Helper()
	a := NewAppState(root)
	v := ui.NewTester(a.View, 1280, 820)
	v.Advance(100 * time.Millisecond)
	a.closeDialog()
	for i := 0; i < 60 && (a.catalog == nil || len(a.catalog.Assets) < want); i++ {
		v.Advance(50 * time.Millisecond)
		time.Sleep(10 * time.Millisecond)
	}
	if a.catalog == nil || len(a.catalog.Assets) < want {
		t.Fatal("library not loaded")
	}
	return a, v
}

// TestEachFolderKeepsItsView: the list chosen in Inbox stays in Inbox,
// other folders keep the view they had, and both are kept after a restart.
func TestEachFolderKeepsItsView(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := t.TempDir()
	for _, f := range []string{"Inbox/a.png", "Work/b.png"} {
		os.MkdirAll(filepath.Join(root, filepath.Dir(f)), 0o755)
		createTestPNG(t, filepath.Join(root, f), 40, 30, color.RGBA{200, 0, 0, 255})
	}
	a, v := openTestLibrary(t, root, 2)
	go2 := func(folder string) {
		a.navSection.Set(NavLibrary)
		a.activeFolder.Set(folder)
		v.Advance(30 * time.Millisecond)
	}
	def := a.viewMode.Peek()
	go2("/Work")
	a.SetViewMode(ViewMasonry)
	go2("/Inbox")
	if a.viewMode.Peek() != def {
		t.Fatalf("Inbox shows %s before it was set, want %s as before Work changed", a.viewMode.Peek(), def)
	}
	a.SetViewMode(ViewList)
	v.Advance(30 * time.Millisecond)
	go2("/Work")
	if got := a.viewMode.Peek(); got != ViewMasonry {
		t.Fatalf("Work shows %s after Inbox changed, want masonry", got)
	}
	go2("/")
	if got := a.viewMode.Peek(); got == ViewList {
		t.Fatal("the whole library took Inbox's view")
	}
	go2("/Inbox")
	if got := a.viewMode.Peek(); got != ViewList {
		t.Fatalf("Inbox shows %s, want the list it was left in", got)
	}
	a.FlushPrefs()
	_, _ = a.ensureExtension()
	v.Close()
	a.Close()

	b, w := openTestLibrary(t, root, 2)
	defer b.Close()
	defer func() { _, _ = b.ensureExtension() }()
	defer w.Close()
	b.navSection.Set(NavLibrary)
	b.activeFolder.Set("/Inbox")
	w.Advance(30 * time.Millisecond)
	if got := b.viewMode.Peek(); got != ViewList {
		t.Fatalf("after a restart Inbox shows %s, want list", got)
	}
	b.activeFolder.Set("/Work")
	w.Advance(30 * time.Millisecond)
	if got := b.viewMode.Peek(); got != ViewMasonry {
		t.Fatalf("after a restart Work shows %s, want masonry", got)
	}
}

// TestDragShowsTheChosenImages: dragging several images shows them stacked
// with their count, not a picture of the whole grid.
func TestDragShowsTheChosenImages(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := t.TempDir()
	cols := []color.RGBA{{220, 40, 40, 255}, {40, 160, 60, 255}, {40, 80, 220, 255}, {230, 200, 30, 255}}
	for i, c := range cols {
		createTestPNG(t, filepath.Join(root, string(rune('a'+i))+".png"), 160, 110, c)
	}
	a, v := openTestLibrary(t, root, 4)
	defer a.Close()
	defer func() { _, _ = a.ensureExtension() }()
	defer v.Close()
	a.StartThumbnailGeneration(false, false)
	for i := 0; i < 100 && a.thumbRunning.Peek(); i++ {
		v.Advance(50 * time.Millisecond)
		time.Sleep(10 * time.Millisecond)
	}
	a.SelectAllVisible()
	v.Advance(20 * time.Millisecond)

	g := a.gallery
	g.drawDragPicture()
	img := g.dragPicture().img
	if img == nil || img.Rect.Dx() != dragPicSize {
		t.Fatal("no drag picture")
	}
	if dir := os.Getenv("PICMAN_UI_SHOTS"); dir != "" {
		f, _ := os.Create(filepath.Join(dir, "drag-picture.png"))
		png.Encode(f, img)
		f.Close()
	}
	if c := img.RGBAAt(1, 1); c.A != 0 {
		t.Fatalf("the corner is painted %v: the picture is not just the images", c)
	}
	var badge, photo int
	for y := 0; y < dragPicSize; y++ {
		for x := 0; x < dragPicSize; x++ {
			c := img.RGBAAt(x, y)
			if c.A < 250 {
				continue
			}
			if c.R > 240 && c.G < 80 && c.B < 70 {
				badge++
			}
			if c.R < 80 && c.G > 120 && c.B < 100 || c.R < 80 && c.B > 180 || c.R > 200 && c.G < 60 && c.B < 60 {
				photo++
			}
		}
	}
	if badge < 100 {
		t.Fatalf("no count badge (%d red pixels)", badge)
	}
	if photo < 2000 {
		t.Fatalf("the images are not drawn (%d pixels)", photo)
	}

	// One image: no badge.
	a.ClearSelection()
	a.SelectSingle(0)
	g.drawDragPicture()
	if one := g.dragPicture().img; one == nil {
		t.Fatal("no drag picture for one image")
	}
}
