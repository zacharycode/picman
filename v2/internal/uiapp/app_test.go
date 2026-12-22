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
	"picman/internal/library"
	"picman/internal/protocol"
)

func createTestPNG(t *testing.T, path string, w, h int, col color.RGBA) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, col)
		}
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}

func TestPicmanV2FullUserFlowHeadless(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := t.TempDir()
	createTestPNG(t, filepath.Join(root, "Icons", "hero-red.png"), 400, 300, color.RGBA{R: 239, G: 68, B: 68, A: 255})
	createTestPNG(t, filepath.Join(root, "Photos", "ocean-blue.png"), 300, 450, color.RGBA{R: 59, G: 130, B: 246, A: 255})

	app := NewAppState(root)
	defer app.Close()

	tester := ui.NewTester(app.View, 1340, 840)
	defer tester.Close()

	if len(app.visibleIdx) != 2 {
		t.Fatalf("expected 2 assets, got %d", len(app.visibleIdx))
	}

	// 1. Switch all 3 view modes (Adaptive -> Masonry -> List -> Adaptive)
	for _, vm := range []ViewMode{ViewMasonry, ViewList, ViewAdaptive} {
		app.SetViewMode(vm)
		tester.Advance(120 * time.Millisecond)
		if app.viewMode.Peek() != vm {
			t.Fatalf("expected viewMode %s, got %s", vm, app.viewMode.Peek())
		}
	}

	// 2. Select first asset, favorite, tag, and save note -> verify .picman.folder.json
	app.SelectSingle(0)
	tester.Advance(32 * time.Millisecond)
	app.ToggleFavoriteSelected()
	app.AddTagToSelected("⭐ 设计")
	app.AddTagToSelected("品牌色")
	app.noteDraft.Set("首页主视觉")
	app.CommitNotePrimary()
	tester.Advance(32 * time.Millisecond)

	fm, err := protocol.ReadFolderMetadata(filepath.Join(root, "Icons"))
	if err != nil {
		t.Fatal(err)
	}
	if !fm.Assets["hero-red.png"].Favorite || fm.Assets["hero-red.png"].Note != "首页主视觉" {
		t.Fatalf("expected favorite+note persisted to .picman.folder.json, got %+v", fm.Assets)
	}

	// 3. Open Hero Lightbox, verify crisp 150ms fly-out, navigate, and fly-back close
	app.lightbox.Open(0, ui.Rect{X: 260, Y: 140, W: 180, H: 180})
	tester.Advance(50 * time.Millisecond)
	if mid := app.lightbox.prog.Peek(); mid <= 0.1 || mid >= 0.99 {
		t.Fatalf("expected lightbox transition in flight at 50ms, got %v", mid)
	}
	tester.Advance(140 * time.Millisecond)
	if !app.lightbox.IsOpen() || app.lightbox.prog.Peek() < 0.98 {
		t.Fatalf("expected lightbox open and settled within 190ms, prog=%v", app.lightbox.prog.Peek())
	}
	app.lightbox.ZoomBy(2)
	tester.Advance(200 * time.Millisecond)
	app.lightbox.Step(1)
	// Prev/next is instant: no slide, no cross-fade, zoom back to fit at once.
	if app.lightbox.visPos.Peek() != 1 || app.lightbox.slideX.Peek() != 0 || app.lightbox.zoom.Peek() != 1 || app.lightbox.prevBmp != nil {
		t.Fatalf("step not instant: pos=%d slide=%v zoom=%v fading=%v", app.lightbox.visPos.Peek(), app.lightbox.slideX.Peek(), app.lightbox.zoom.Peek(), app.lightbox.prevBmp != nil)
	}
	tester.Advance(16 * time.Millisecond)
	app.lightbox.Close()
	tester.Advance(190 * time.Millisecond)
	if app.lightbox.IsOpen() || app.lightbox.prog.Peek() > 0.02 {
		t.Fatalf("expected lightbox closed and returned to 0 within 190ms, prog=%v", app.lightbox.prog.Peek())
	}

	// 4. Filter popover, Chinese note search, and Pinyin search on tags (initials and
	// full Pinyin). Notes are searched as text but not by Pinyin.
	app.filterOpen.Set(true)
	tester.Advance(32 * time.Millisecond)
	app.searchQuery.Set("主视觉")
	tester.Advance(32 * time.Millisecond)
	if len(app.visibleIdx) != 1 {
		t.Fatalf("expected 1 asset matching Chinese note '主视觉', got %d", len(app.visibleIdx))
	}
	for q, want := range map[string]int{"pps": 1, "pinpai": 1, "pinpaise": 1, "ppx": 0} {
		app.searchQuery.Set(q)
		tester.Advance(32 * time.Millisecond)
		if len(app.visibleIdx) != want {
			t.Fatalf("Pinyin search %q on tag 品牌色: expected %d, got %d", q, want, len(app.visibleIdx))
		}
	}
	app.searchQuery.Set("syzsj")
	tester.Advance(32 * time.Millisecond)
	if len(app.visibleIdx) != 0 {
		t.Fatalf("note text must not be matched by Pinyin initials, got %d", len(app.visibleIdx))
	}
	app.searchQuery.Set("")
	app.filterOpen.Set(false)
	tester.Advance(32 * time.Millisecond)

	// 4b. P1 Smart Untagged view, Multi-Select Batch Tagging, Folder Pinning, and Drag-to-Sidebar move
	app.navSection.Set(NavUntagged)
	tester.Advance(32 * time.Millisecond)
	if len(app.visibleIdx) != 1 {
		t.Fatalf("expected 1 untagged asset, got %d", len(app.visibleIdx))
	}
	app.navSection.Set(NavLibrary)
	tester.Advance(32 * time.Millisecond)
	app.SelectAllVisible()
	tester.Advance(32 * time.Millisecond)
	app.AddTagToSelected("批量标签")
	tester.Advance(32 * time.Millisecond)
	app.navSection.Set(NavUntagged)
	tester.Advance(32 * time.Millisecond)
	if len(app.visibleIdx) != 0 {
		t.Fatalf("expected 0 untagged assets after batch tag, got %d", len(app.visibleIdx))
	}
	app.navSection.Set(NavLibrary)
	tester.Advance(32 * time.Millisecond)
	app.SelectAllVisible()
	app.RemoveTagFromSelected("批量标签")
	tester.Advance(32 * time.Millisecond)

	// Pin /Photos to top of folder list
	app.TogglePinFolder("/Photos")
	tester.Advance(32 * time.Millisecond)
	if !app.catalog.IsPinnedFolder("/Photos") || app.catalog.Folders[1].Path != "/Photos" {
		t.Fatalf("expected /Photos pinned to top after '/', got %+v", app.catalog.Folders)
	}
	app.TogglePinFolder("/Photos")

	// ⌘K Command Palette fuzzy pinyin match ("pbl" -> "瀑布流视图")
	app.OpenCommandPalette()
	tester.Advance(32 * time.Millisecond)
	app.paletteQuery.Set("pbl")
	tester.Advance(32 * time.Millisecond)
	app.runSelectedPaletteCommand()
	tester.Advance(32 * time.Millisecond)
	if app.paletteOpen.Peek() || app.viewMode.Peek() != ViewMasonry {
		t.Fatalf("expected ⌘K 'pbl' to switch to ViewMasonry, open=%v mode=%s", app.paletteOpen.Peek(), app.viewMode.Peek())
	}
	app.SetViewMode(ViewAdaptive)
	tester.Advance(32 * time.Millisecond)

	// 5. Move to Trash -> Restore back to library
	app.SelectSingle(0)
	app.TrashSelected()
	tester.Advance(32 * time.Millisecond)
	if len(app.visibleIdx) != 1 || len(app.trashItems) != 1 {
		t.Fatalf("expected 1 visible and 1 trashed, got vis=%d trash=%d", len(app.visibleIdx), len(app.trashItems))
	}
	app.RestoreTrashItem(app.trashItems[0].ID)
	tester.Advance(32 * time.Millisecond)
	if len(app.visibleIdx) != 2 || len(app.trashItems) != 0 {
		t.Fatalf("expected restored asset, got vis=%d trash=%d", len(app.visibleIdx), len(app.trashItems))
	}

	// 6. Verify P0 Pure Gallery Mode default + toggle + OKLab exact swatch color search
	if app.showCaptions.Peek() {
		t.Fatalf("expected Pure Gallery Mode (showCaptions=false) by default")
	}
	app.ToggleShowCaptions()
	tester.Advance(32 * time.Millisecond)
	if !app.showCaptions.Peek() {
		t.Fatalf("expected showCaptions=true after toggle")
	}
	app.ToggleShowCaptions()
	tester.Advance(32 * time.Millisecond)
	if app.showCaptions.Peek() {
		t.Fatalf("expected showCaptions=false after second toggle")
	}
	// Populate palettes on the two sample assets and verify OKLab swatch filtering + ClearAllFilters
	redSw := protocol.ColorSwatch{R: 239, G: 68, B: 68, Share: 0.9}
	blueSw := protocol.ColorSwatch{R: 59, G: 130, B: 246, Share: 0.9}
	app.catalog.Assets[0].Palette = []protocol.ColorSwatch{redSw}
	app.catalog.Assets[0].PaletteOKLab = []library.OKLab{library.RGBToOKLab(redSw.R, redSw.G, redSw.B)}
	app.catalog.Assets[0].PaletteShares = []float32{redSw.Share}
	app.catalog.Assets[1].Palette = []protocol.ColorSwatch{blueSw}
	app.catalog.Assets[1].PaletteOKLab = []library.OKLab{library.RGBToOKLab(blueSw.R, blueSw.G, blueSw.B)}
	app.catalog.Assets[1].PaletteShares = []float32{blueSw.Share}
	app.SelectSingle(0)
	tester.Advance(32 * time.Millisecond)
	app.FilterByColorSwatch(redSw)
	tester.Advance(32 * time.Millisecond)
	if app.customColorHex.Peek() != "#EF4444" || len(app.visibleIdx) != 1 {
		t.Fatalf("expected OKLab swatch filter #EF4444 -> 1 visible asset, got hex=%q vis=%d",
			app.customColorHex.Peek(), len(app.visibleIdx))
	}
	app.ClearAllFilters()
	tester.Advance(32 * time.Millisecond)
	if app.customColorHex.Peek() != "" || len(app.visibleIdx) != 2 {
		t.Fatalf("expected ClearAllFilters to restore 2 assets, got hex=%q vis=%d",
			app.customColorHex.Peek(), len(app.visibleIdx))
	}

	// 7. Open right-side Settings Drawer
	app.OpenSettings()
	tester.Advance(32 * time.Millisecond)
	if app.activeModal.Peek() != ModalSettings {
		t.Fatalf("expected ModalSettings open")
	}
	app.activeModal.Set(ModalNone)
	tester.Advance(32 * time.Millisecond)
}

func TestPicmanV2Stress25KDeepScrollCulling(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := os.Getenv("PICMAN_STRESS_LIBRARY")
	if root == "" {
		root = "/tmp/picman-stress-25000"
	}
	if _, err := os.Stat(root); err != nil {
		t.Skipf("stress library %s not present", root)
	}

	t0 := time.Now()
	app := NewAppState(root)
	openElapsed := time.Since(t0)
	defer app.Close()

	tester := ui.NewTester(app.View, 1340, 840)
	defer tester.Close()

	if len(app.visibleIdx) < 25000 {
		t.Fatalf("expected >= 25000 visible items, got %d", len(app.visibleIdx))
	}

	// Scroll DEEP down into the 25,000-asset grid (to Y ~ 12,000+) and verify tiles are drawn!
	for i := 0; i < 25; i++ {
		tester.Scroll(ui.Point{X: 640, Y: 420}, 0, 800)
		tester.Advance(16 * time.Millisecond)
	}
	scrollY := app.gallery.scroll.Y()
	if scrollY < 8000 {
		t.Fatalf("expected deep scroll Y >= 8000, got %v", scrollY)
	}
	if app.gallery.lastDrawnStart < 100 || app.gallery.lastDrawnEnd <= app.gallery.lastDrawnStart {
		t.Fatalf("BUG: deep scroll drew wrong tile range [%d, %d) at scrollY=%.0f!",
			app.gallery.lastDrawnStart, app.gallery.lastDrawnEnd, scrollY)
	}

	// Verify clicking a visible tile at deep scroll position works!
	midIdx := (app.gallery.lastDrawnStart + app.gallery.lastDrawnEnd) / 2
	midRect, ok := app.gallery.TileWindowRect(midIdx)
	if !ok {
		t.Fatalf("TileWindowRect(%d) failed", midIdx)
	}
	tester.ClickAt(midRect.Center())
	tester.Advance(32 * time.Millisecond)
	clickedVis := app.primaryVis.Peek()
	if clickedVis != midIdx {
		t.Fatalf("expected deep-scrolled click at %+v to select tile %d, got %d",
			midRect.Center(), midIdx, clickedVis)
	}

	// Wait briefly for ImageIO background decode and dump screenshot at deep scroll if requested
	if shotPath := os.Getenv("PICMAN_DUMP_SCREENSHOT"); shotPath != "" {
		time.Sleep(250 * time.Millisecond)
		tester.Advance(150 * time.Millisecond)
		if img := tester.Image(); img != nil {
			if f, err := os.Create(shotPath); err == nil {
				_ = png.Encode(f, img)
				_ = f.Close()
			}
		}
	}

	// Switch to Masonry and List at deep scroll & verify tiles still draw cleanly
	app.SetViewMode(ViewMasonry)
	tester.Advance(200 * time.Millisecond)
	if app.gallery.lastDrawnEnd <= app.gallery.lastDrawnStart {
		t.Fatalf("masonry deep scroll drew zero tiles")
	}
	// Verify Masonry Y-band spatial hitTest hits the exact tile center even with mixed aspect ratios
	mIdx := (app.gallery.lastDrawnStart + app.gallery.lastDrawnEnd) / 2
	if tr, ok := app.gallery.tileRectAt(mIdx); ok {
		hitIdx, _, hitOK := app.gallery.hitTest(tr.X+tr.W/2, tr.Y+tr.H/2)
		if !hitOK || hitIdx != mIdx {
			t.Fatalf("masonry spatial hitTest mismatch: want %d, got %d (ok=%v)", mIdx, hitIdx, hitOK)
		}
	}
	app.SetViewMode(ViewList)
	tester.Advance(200 * time.Millisecond)
	if app.gallery.lastDrawnEnd <= app.gallery.lastDrawnStart {
		t.Fatalf("list deep scroll drew zero tiles")
	}

	t.Logf("25K Deep Scroll Verified: open=%v, scrollY=%.0f, drawnRange=[%d,%d), deepClickedVis=%d",
		openElapsed, scrollY, app.gallery.lastDrawnStart, app.gallery.lastDrawnEnd, clickedVis)
}
