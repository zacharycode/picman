package uiapp

import (
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/transfer"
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
	// Shown in reverse, and only some chosen: the grid's positions are not
	// the library's.
	a.sortDesc.Set(true)
	v.Advance(50 * time.Millisecond)
	a.SelectSingle(1)
	a.SelectRange(3)
	v.Advance(20 * time.Millisecond)
	chosen := map[int]bool{}
	for _, ci := range a.SelectedCatalogIndices() {
		name := filepath.Base(a.catalog.Assets[ci].SourcePath)
		chosen[int(name[0]-'a')] = true
	}
	if len(chosen) != 3 || chosen[3] {
		t.Fatalf("chose %v, want b, c and d's neighbours without the first shown", chosen)
	}

	// Drag the chosen images: the picture is drawn as the drag starts, in
	// the middle of the pointer's event.
	g := a.gallery
	g.dragPicture().img = nil
	tile, ok := g.TileWindowRect(1)
	if !ok {
		t.Fatal("no tile")
	}
	from := ui.Point{X: tile.X + tile.W/2, Y: tile.Y + tile.H/2}
	v.Drag(from, ui.Point{X: from.X + 60, Y: from.Y + 40})
	pic := g.dragPicture()
	if pic.img == nil || pic.img.Rect.Dx() != dragPicSize {
		t.Fatal("dragging drew no picture")
	}
	if dir := os.Getenv("PICMAN_UI_SHOTS"); dir != "" {
		for i, c := range pic.cards {
			f, _ := os.Create(filepath.Join(dir, fmt.Sprintf("drag-card-%d.png", i)))
			png.Encode(f, c)
			f.Close()
		}
	}
	// One card a file, no more: the system piles them and counts them.
	if len(pic.cards) != len(chosen) {
		t.Fatalf("%d cards for %d files", len(pic.cards), len(chosen))
	}
	// colorsOf counts the chosen images' colors img shows.
	colorsOf := func(img *image.RGBA) map[int]int {
		seen := map[int]int{}
		for y := img.Rect.Min.Y; y < img.Rect.Max.Y; y++ {
			for x := img.Rect.Min.X; x < img.Rect.Max.X; x++ {
				c := img.RGBAAt(x, y)
				if c.A < 250 {
					continue
				}
				for i, want := range cols {
					if absDiff(c.R, want.R) < 30 && absDiff(c.G, want.G) < 30 && absDiff(c.B, want.B) < 30 {
						seen[i]++
					}
				}
			}
		}
		return seen
	}
	shown := map[int]bool{}
	for n, card := range pic.cards {
		// Sharp on Retina: two pixels a point, the image's own shape.
		wantW := (dragCardMax + 2*dragBorder + 2*dragPad) * dragScale
		if card.Rect.Dx() != wantW || card.Rect.Dy() >= card.Rect.Dx() {
			t.Fatalf("card %d is %v, want %d wide and landscape", n, card.Rect, wantW)
		}
		// Clear round the edge, so it turns smoothly in the pile.
		if c := card.RGBAAt(0, 0); c.A != 0 {
			t.Fatalf("card %d's corner is painted %v", n, c)
		}
		seen := colorsOf(card)
		if len(seen) != 1 {
			t.Fatalf("card %d shows %v, want one image", n, seen)
		}
		for i, px := range seen {
			if !chosen[i] || shown[i] || px < 4000 {
				t.Fatalf("card %d shows image %d (%d pixels); chosen %v, shown %v", n, i, px, chosen, shown)
			}
			shown[i] = true
		}
	}
	// Until the system takes the pile, MyGo shows the pressed image's card.
	front := colorsOf(pic.img)
	pressed := int(filepath.Base(a.catalog.Assets[a.visibleIdx[1]].SourcePath)[0] - 'a')
	if len(front) != 1 || front[pressed] == 0 {
		t.Fatalf("the picture shows %v, want the pressed image %d", front, pressed)
	}
	if c := pic.img.RGBAAt(1, 1); c.A != 0 {
		t.Fatalf("the corner is painted %v: the picture is not just the card", c)
	}

	// Dropped back on the window while dragging, the grid's own images are
	// not offered for collecting; once the drag ends, dropped files are.
	if !a.draggingOwn() {
		t.Fatal("the drag is not known as the grid's own")
	}
	a.OpenCollectForFiles([]string{a.catalog.Assets[0].SourcePath})
	if a.activeModal.Peek() != ModalNone {
		t.Fatalf("dropping the grid's own images opened %q", a.activeModal.Peek())
	}
	g.dragOptions().Done(transfer.Result{Canceled: true})
	if a.draggingOwn() {
		t.Fatal("still dragging after the drag ended")
	}

	// One image.
	a.ClearSelection()
	a.SelectSingle(0)
	g.drawDragPicture(-1)
	if one := g.dragPicture().img; one == nil {
		t.Fatal("no drag picture for one image")
	}
}

func absDiff(a, b uint8) int {
	if a > b {
		return int(a - b)
	}
	return int(b - a)
}

// TestSelectionBarFloats: choosing several images shows the actions over
// the grid, which stays where it was.
func TestSelectionBarFloats(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := t.TempDir()
	for i := 0; i < 6; i++ {
		createTestPNG(t, filepath.Join(root, string(rune('a'+i))+".png"), 120, 90, color.RGBA{uint8(40 * i), 90, 160, 255})
	}
	a, v := openTestLibrary(t, root, 6)
	defer a.Close()
	defer v.Close()
	v.Advance(100 * time.Millisecond)
	before, ok := a.gallery.TileWindowRect(0)
	if !ok {
		t.Fatal("no tile")
	}
	a.SelectAllVisible()
	v.Advance(400 * time.Millisecond)
	bar, ok := v.Find("多选操作栏")
	if !ok {
		t.Fatal("no selection bar")
	}
	after, _ := a.gallery.TileWindowRect(0)
	if after != before {
		t.Fatalf("the grid moved from %+v to %+v as the bar came", before, after)
	}
	if bar.Y+bar.H > 820-34 || bar.Y < 820/2 {
		t.Fatalf("the bar is not floating over the bottom of the grid: %+v", bar)
	}
	capturePage(t, v, "selection-bar")
	if err := v.Click("移到废纸篓"); err != nil {
		t.Fatal(err)
	}
	a.ClearSelection()
	v.Advance(400 * time.Millisecond)
	if _, ok := v.Find("多选操作栏"); ok {
		t.Fatal("bar kept after the selection went")
	}
}
