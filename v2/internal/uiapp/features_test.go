package uiapp

import (
	"image"
	"image/color"
	"image/gif"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"picman/internal/darwin"
	"picman/internal/library"
	"picman/internal/protocol"
)

func newFeatureApp(t *testing.T) (*AppState, *ui.Tester, string) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	root := t.TempDir()
	createTestPNG(t, filepath.Join(root, "Shots", "a.png"), 120, 80, color.RGBA{R: 200, G: 40, B: 40, A: 255})
	createTestPNG(t, filepath.Join(root, "Shots", "b.png"), 90, 60, color.RGBA{R: 40, G: 200, B: 40, A: 255})
	createTestPNG(t, filepath.Join(root, "Shots", "c.png"), 60, 60, color.RGBA{R: 40, G: 40, B: 200, A: 255})
	app := NewAppState(root)
	t.Cleanup(app.Close)
	tester := ui.NewTester(app.View, 1340, 840)
	t.Cleanup(tester.Close)
	return app, tester, root
}

func selectByName(t *testing.T, app *AppState, names ...string) {
	t.Helper()
	clear(app.selectedSet)
	app.primaryVis.Set(-1)
	for vp, ci := range app.visibleIdx {
		for _, n := range names {
			if app.catalog.Assets[ci].Name == n {
				app.selectedSet[vp] = true
				if app.primaryVis.Peek() < 0 {
					app.primaryVis.Set(vp)
				}
			}
		}
	}
	if len(app.selectedSet) != len(names) {
		t.Fatalf("selected %d of %v", len(app.selectedSet), names)
	}
	app.selectionRev.Update(func(v uint64) uint64 { return v + 1 })
}

func TestRatingsFilterAndSort(t *testing.T) {
	app, tester, root := newFeatureApp(t)
	selectByName(t, app, "a.png", "b.png")
	app.SetRatingSelected(4)
	tester.Advance(32 * time.Millisecond)
	fm, err := protocol.ReadFolderMetadata(filepath.Join(root, "Shots"))
	if err != nil || fm.Assets["a.png"].Rating != 4 || fm.Assets["b.png"].Rating != 4 {
		t.Fatalf("rating not persisted: %+v %v", fm.Assets, err)
	}
	selectByName(t, app, "c.png")
	app.SetRatingSelected(2)

	app.minRating.Set(3)
	tester.Advance(32 * time.Millisecond)
	if len(app.visibleIdx) != 2 {
		t.Fatalf("min rating 3: expected 2, got %d", len(app.visibleIdx))
	}
	app.minRating.Set(0)
	app.sortField.Set(library.SortRating)
	app.sortDesc.Set(true)
	tester.Advance(32 * time.Millisecond)
	if last := app.catalog.Assets[app.visibleIdx[len(app.visibleIdx)-1]]; last.Name != "c.png" {
		t.Fatalf("rating sort desc: last is %s", last.Name)
	}

	// Pressing the current rating again clears it.
	selectByName(t, app, "c.png")
	app.SetRatingSelected(2)
	if r := app.catalog.Assets[app.catalog.FindIndexByID("Shots/c.png")].Rating; r != 0 {
		t.Fatalf("toggling the same rating should clear it, got %d", r)
	}
}

func TestSmartFolders(t *testing.T) {
	app, tester, root := newFeatureApp(t)
	selectByName(t, app, "a.png")
	app.SetRatingSelected(5)
	app.searchQuery.Set("a")
	app.minRating.Set(5)
	tester.Advance(64 * time.Millisecond)
	want := len(app.visibleIdx)
	if want != 1 {
		t.Fatalf("expected 1 match before saving, got %d", want)
	}
	app.OpenSaveSmartFolder()
	if app.activeModal.Peek() != ModalSmartFolder || app.modalInput.Peek() == "" {
		t.Fatalf("save dialog not open with a suggested name")
	}
	app.CommitSmartFolder("五星 a")
	settings, _ := protocol.ReadLibrarySettings(root)
	if len(settings.SmartFolders) != 1 || settings.SmartFolders[0].MinRating != 5 || settings.SmartFolders[0].Query != "a" {
		t.Fatalf("smart folder not stored in the library: %+v", settings.SmartFolders)
	}
	sf := settings.SmartFolders[0]

	app.ClearAllFilters()
	tester.Advance(64 * time.Millisecond)
	if len(app.visibleIdx) != 3 || app.isSmartFolderActive(sf) {
		t.Fatalf("filters not cleared")
	}
	app.ApplySmartFolder(sf)
	tester.Advance(64 * time.Millisecond)
	if len(app.visibleIdx) != want || !app.isSmartFolderActive(sf) {
		t.Fatalf("applying the smart folder gave %d assets", len(app.visibleIdx))
	}
	if app.countSmart(sf) != want {
		t.Fatalf("sidebar count %d", app.countSmart(sf))
	}
	app.DeleteSmartFolder(sf.ID)
	if settings, _ := protocol.ReadLibrarySettings(root); len(settings.SmartFolders) != 0 {
		t.Fatalf("smart folder not deleted")
	}
}

func TestTrashUndo(t *testing.T) {
	app, tester, _ := newFeatureApp(t)
	selectByName(t, app, "b.png")
	app.TrashSelected()
	tester.Advance(32 * time.Millisecond)
	if len(app.catalog.Assets) != 2 || !tester.HasText("撤销") {
		t.Fatalf("trash did not offer undo: %d assets, texts %q", len(app.catalog.Assets), tester.Texts())
	}
	tester.Click("撤销")
	tester.Advance(32 * time.Millisecond)
	if len(app.catalog.Assets) != 3 || app.catalog.FindIndexByID("Shots/b.png") < 0 {
		t.Fatalf("undo did not restore the asset")
	}
}

func TestRotateRunsInBackgroundAndReportsFailures(t *testing.T) {
	app, tester, root := newFeatureApp(t)
	// A GIF cannot be written back: it must show up in the failure report.
	f, err := os.Create(filepath.Join(root, "Shots", "anim.gif"))
	if err != nil {
		t.Fatal(err)
	}
	_ = gif.Encode(f, image.NewPaletted(image.Rect(0, 0, 10, 10), []color.Color{color.Black, color.White}), nil)
	f.Close()
	app.RescanCurrentLibrary()
	waitUntil(t, tester, func() bool { return app.catalog.FindIndexByID("Shots/anim.gif") >= 0 })

	selectByName(t, app, "a.png", "anim.gif")
	app.RotateSelected(1)
	waitUntil(t, tester, func() bool { return !app.batchRunning.Peek() && app.activeModal.Peek() == ModalJobReport })
	if len(app.jobFailures) != 1 || app.jobFailures[0].Name != "anim.gif" {
		t.Fatalf("expected the GIF in the report, got %+v", app.jobFailures)
	}
	w, h, err := darwin.ProbeDimensions(filepath.Join(root, "Shots", "a.png"))
	if err != nil || w != 80 || h != 120 {
		t.Fatalf("a.png not rotated: %dx%d %v", w, h, err)
	}
	if r := app.catalog.Assets[app.catalog.FindIndexByID("Shots/a.png")]; r.Width != 80 || r.Height != 120 {
		t.Fatalf("catalog not updated: %dx%d", r.Width, r.Height)
	}
}

func TestExportCopies(t *testing.T) {
	app, tester, root := newFeatureApp(t)
	out := t.TempDir()
	selectByName(t, app, "a.png", "b.png")
	before, _ := os.ReadFile(filepath.Join(root, "Shots", "a.png"))
	app.exportTo(out, "JPG", 60, 80)
	waitUntil(t, tester, func() bool { return !app.batchRunning.Peek() })
	for _, name := range []string{"a.jpg", "b.jpg"} {
		w, h, err := darwin.ProbeDimensions(filepath.Join(out, name))
		if err != nil || max(w, h) != 60 {
			t.Fatalf("%s: %dx%d %v", name, w, h, err)
		}
	}
	// Exporting again never overwrites: it numbers the copy.
	app.exportTo(out, "JPG", 60, 80)
	waitUntil(t, tester, func() bool { return !app.batchRunning.Peek() })
	if _, err := os.Stat(filepath.Join(out, "a (2).jpg")); err != nil {
		t.Fatalf("second export did not get a numbered name: %v", err)
	}
	after, _ := os.ReadFile(filepath.Join(root, "Shots", "a.png"))
	if string(before) != string(after) {
		t.Fatalf("export changed the original")
	}
	app.exportTo(root, "PNG", 0, 80)
	if app.batchRunning.Peek() {
		t.Fatalf("export into the library itself must be refused")
	}
}

func TestSlideshow(t *testing.T) {
	app, tester, _ := newFeatureApp(t)
	app.SelectSingle(0)
	app.lightbox.StartSlideshow()
	tester.Advance(32 * time.Millisecond)
	if !app.lightbox.IsOpen() || app.lightbox.visPos.Peek() != 0 {
		t.Fatalf("slideshow did not open the lightbox")
	}
	tester.Advance(slideInterval + 50*time.Millisecond)
	if app.lightbox.visPos.Peek() != 1 {
		t.Fatalf("expected slide 1, got %d", app.lightbox.visPos.Peek())
	}
	tester.Advance(2 * (slideInterval + 50*time.Millisecond))
	if app.lightbox.visPos.Peek() != 0 {
		t.Fatalf("slideshow should wrap to 0, got %d", app.lightbox.visPos.Peek())
	}
	app.lightbox.ToggleSlidePause()
	tester.Advance(2 * slideInterval)
	if app.lightbox.visPos.Peek() != 0 {
		t.Fatalf("paused slideshow advanced")
	}
	app.lightbox.Close()
	if app.lightbox.slideshow.Peek() {
		t.Fatalf("closing the lightbox must stop the slideshow")
	}
}

func TestDuplicatesView(t *testing.T) {
	app, tester, root := newFeatureApp(t)
	src, _ := os.ReadFile(filepath.Join(root, "Shots", "a.png"))
	if err := os.WriteFile(filepath.Join(root, "a-copy.png"), src, 0o644); err != nil {
		t.Fatal(err)
	}
	app.RescanCurrentLibrary()
	waitUntil(t, tester, func() bool { return len(app.catalog.Assets) == 4 })
	app.OpenDuplicates()
	waitUntil(t, tester, func() bool { return !app.dupRunning.Peek() && len(app.visibleIdx) == 2 })
	if !app.dupGroups[0].Exact {
		t.Fatalf("byte-identical copy should be an exact group")
	}
	app.SelectDuplicateExtras()
	if len(app.selectedSet) != 1 {
		t.Fatalf("expected 1 extra copy selected, got %d", len(app.selectedSet))
	}
	app.navSection.Set(NavLibrary)
	tester.Advance(32 * time.Millisecond)
	if len(app.visibleIdx) != 4 {
		t.Fatalf("leaving the view should restore the library, got %d", len(app.visibleIdx))
	}
}

func TestOwnWritesDoNotRescan(t *testing.T) {
	app, tester, _ := newFeatureApp(t)
	app.StartInReadyApp()
	// Thumbnail generation saves the catalog when it finishes; let it settle first.
	waitUntil(t, tester, func() bool {
		if app.indexBusy.Peek() || app.thumbRunning.Peek() {
			return false
		}
		for i := range app.catalog.Assets {
			if !app.catalog.Assets[i].ThumbnailReady {
				return false
			}
		}
		return true
	})
	tester.Advance(time.Second)
	time.Sleep(900 * time.Millisecond)
	tester.Advance(time.Second)

	selectByName(t, app, "a.png")
	app.AddTagToSelected("logo")
	cat, saves := app.catalog, app.saveSeq
	for range 15 {
		tester.Advance(100 * time.Millisecond)
		time.Sleep(100 * time.Millisecond)
	}
	if app.catalog != cat || app.saveSeq != saves {
		t.Fatalf("Picman's own metadata write triggered a library refresh (saves %d → %d)", saves, app.saveSeq)
	}
	if r := app.catalog.Assets[app.catalog.FindIndexByID("Shots/a.png")]; len(r.Tags) != 1 {
		t.Fatalf("tag lost: %v", r.Tags)
	}
	// An external change in the same folder is still picked up.
	createTestPNG(t, filepath.Join(cat.Root, "Shots", "d.png"), 30, 30, color.RGBA{A: 255})
	waitUntil(t, tester, func() bool { return app.catalog.FindIndexByID("Shots/d.png") >= 0 })
}
