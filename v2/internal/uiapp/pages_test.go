package uiapp

import (
	"context"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"picman/internal/protocol"
)

func capturePage(t *testing.T, tester *ui.Tester, name string) {
	t.Helper()
	tester.Advance(80 * time.Millisecond)
	dir := os.Getenv("PICMAN_UI_SHOTS")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err = png.Encode(f, tester.Image()); err != nil {
		t.Fatal(err)
	}
}
func TestNativePages(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	a := NewAppState("")
	defer a.Close()
	a.themePref.Set("light")
	if err := a.openSample(); err != nil {
		t.Fatal(err)
	}
	v := ui.NewTester(a.View, 1280, 820)
	defer v.Close()
	shot := func(name string) { capturePage(t, v, "go-"+name) }
	click := func(name string) {
		t.Helper()
		if err := v.Click(name); err != nil {
			t.Fatal(name, err)
		}
		v.Advance(35 * time.Millisecond)
	}
	shot("base")
	tile0, ok := a.gallery.TileWindowRect(0)
	if !ok {
		t.Fatal("tile 0 rect unavailable")
	}
	v.MoveTo(tile0.Center())
	v.MoveTo(ui.Point{X: tile0.Center().X + 6, Y: tile0.Center().Y})
	shot("hover")
	if a.gallery.hoveredVis != 0 {
		t.Fatalf("expected hover on tile 0, got index=%d", a.gallery.hoveredVis)
	}
	v.MoveTo(ui.Point{X: 1110, Y: 150})
	v.Advance(40 * time.Millisecond)
	if a.gallery.hoveredVis != -1 {
		t.Fatal("hover state persisted on exit")
	}
	// Verify Pure Gallery Mode toggle + Library Switcher popover
	wasCaptions := a.showCaptions.Peek()
	click("显示/隐藏文件名与角标")
	if a.showCaptions.Peek() == wasCaptions {
		t.Fatal("pure gallery mode toggle did not change showCaptions")
	}
	shot("captions")
	click("显示/隐藏文件名与角标")
	click("切换资源库")
	if !a.libraryMenuOpen.Peek() {
		t.Fatal("library switcher did not open")
	}
	shot("switcher")
	v.Key(0, ui.KeyEscape)
	v.Advance(32 * time.Millisecond)
	if a.libraryMenuOpen.Peek() {
		t.Fatal("library switcher did not close on Escape")
	}
	// Verify full-height sidebar collapse & expand (Sooty-style)
	click("显示/隐藏左侧栏 (⌘\\)")
	if a.sidebarOpen.Peek() {
		t.Fatal("sidebar did not collapse")
	}
	shot("collapsed")
	click("显示/隐藏左侧栏 (⌘\\)")
	if !a.sidebarOpen.Peek() {
		t.Fatal("sidebar did not expand")
	}
	r, _ := a.PrimaryAsset()
	if len(a.visibleIdx) != 6 || r == nil || r.Name != "navigation-home.png" {
		t.Fatalf("sample selection %v %d", r, len(a.visibleIdx))
	}
	for _, item := range []struct {
		label string
		mode  ViewMode
	}{{"瀑布流视图", ViewMasonry}, {"列表视图", ViewList}, {"自适应视图", ViewAdaptive}} {
		click(item.label)
		if a.viewMode.Peek() != item.mode {
			t.Fatal(item.label)
		}
		if item.mode != ViewAdaptive {
			shot(string(item.mode))
		}
	}
	// Verify long library name truncates cleanly without overlapping icons
	origName := a.catalog.Name
	a.catalog.Name = "2026-超长设计素材灵感集合-DesignAssets-Collection"
	a.libraryRev.Update(func(v uint64) uint64 { return v + 1 })
	shot("longname")
	a.catalog.Name = origName
	a.libraryRev.Update(func(v uint64) uint64 { return v + 1 })

	click("偏好设置")
	if a.activeModal.Peek() != ModalSettings {
		t.Fatal("settings not opened")
	}
	shot("settings")
	click("设置-资源库")
	shot("settings-lib")
	click("设置-浏览器插件")
	shot("settings-extension")
	click("设置-识别与关于")
	shot("settings-about")
	// A click on a blank part of the panel keeps it open; outside closes it.
	click("设置-外部文件夹")
	if r, ok := v.Find("设置面板"); !ok {
		t.Fatal("no settings panel")
	} else {
		v.ClickAt(ui.Point{X: r.X + r.W - 40, Y: r.Y + r.H - 30})
		v.Advance(time.Millisecond * 30)
		if a.activeModal.Peek() != ModalSettings {
			t.Fatal("blank click inside settings closed it")
		}
		v.ClickAt(ui.Point{X: 4, Y: 4})
		v.Advance(time.Millisecond * 30)
		if a.activeModal.Peek() != ModalNone {
			t.Fatal("click outside settings did not close it")
		}
	}
	click("偏好设置")
	click("设置-通用")
	v.Key(0, ui.KeyEscape)
	v.Advance(time.Millisecond * 30)
	// The same for a dialog.
	a.activeModal.Set(ModalNewFolder)
	v.Advance(time.Millisecond * 30)
	if r, ok := v.Find("新建文件夹"); !ok {
		t.Fatal("no new-folder dialog")
	} else {
		// The title spans the card; its right end is blank space.
		v.ClickAt(ui.Point{X: r.X + r.W - 10, Y: r.Y + 4})
		v.Advance(time.Millisecond * 30)
		if a.activeModal.Peek() != ModalNewFolder {
			t.Fatal("blank click inside a dialog closed it")
		}
		v.ClickAt(ui.Point{X: 4, Y: 4})
		v.Advance(time.Millisecond * 30)
		if a.activeModal.Peek() != ModalNone {
			t.Fatal("click outside a dialog did not close it")
		}
	}
	click("偏好设置")
	click("设置-通用")
	v.Key(0, ui.KeyEscape)
	v.Advance(time.Millisecond * 30)
	if a.activeModal.Peek() != ModalNone {
		t.Fatal("settings did not close")
	}
	click("排序")
	shot("sort")
	click("降序")
	if !a.sortDesc.Peek() {
		t.Fatal("sort failed")
	}
	a.sortDesc.Set(false)
	v.Advance(32 * time.Millisecond)
	click("筛选")
	shot("filter")
	v.Key(0, ui.KeyEscape)
	v.Advance(32 * time.Millisecond)
	click("标签 icon")
	if len(a.visibleIdx) != 2 {
		t.Fatalf("tag %d", len(a.visibleIdx))
	}
	click("标签 全部")
	if len(a.visibleIdx) != 6 {
		t.Fatal("tag reset failed")
	}
	click("Icons")
	if len(a.visibleIdx) != 2 {
		t.Fatalf("folder %d", len(a.visibleIdx))
	}
	click("全部素材")
	v.Key(ui.Cmd, ui.KeyK)
	v.Advance(50 * time.Millisecond)
	if !a.paletteOpen.Peek() {
		t.Fatal("⌘K command palette did not open")
	}
	shot("palette")
	v.Key(0, ui.KeyEscape)
	v.Advance(32 * time.Millisecond)
	if a.paletteOpen.Peek() {
		t.Fatal("⌘K command palette did not close on Escape")
	}
	v.Key(ui.Cmd, ui.KeyA)
	shot("multi")
	if len(a.selectedSet) != 6 {
		t.Fatalf("multiselect %d", len(a.selectedSet))
	}
	click("批量调整…")
	shot("batch")
	v.Key(0, ui.KeyEscape)
	click("压缩…")
	shot("compress")
	v.Key(0, ui.KeyEscape)
	a.SelectSingle(1)
	v.Advance(time.Millisecond * 32)
	v.Key(0, ui.KeySpace)
	v.Advance(time.Second)
	waitUntil(t, v, func() bool { return a.lightbox.bmp.Peek() != nil })
	v.Advance(500 * time.Millisecond)
	if a.lightbox.prog.Peek() < .98 {
		t.Fatalf("open progress %.4f", a.lightbox.prog.Peek())
	}
	shot("lightbox")
	if a.lightbox.stageRect.W < 390 || v.Image().RGBAAt(40, 100).R < 220 {
		t.Fatalf("stale lightbox frame %v bg=%v", a.lightbox.stageRect, v.Image().RGBAAt(40, 100))
	}
	click("详情信息栏 (⌘I)")
	if !a.lightbox.inspectorOpen.Peek() {
		t.Fatal("lightbox detail inspector did not open")
	}
	shot("lightbox-inspector")
	click("深色背景 (B)")
	shot("lightbox-dark")
	click("深色背景 (B)")
	click("详情信息栏 (⌘I)")
	click("下一张")
	click("放大")
	if a.lightbox.visPos.Peek() != 2 || a.lightbox.zoom.Target() <= 1 {
		t.Fatal("lightbox controls failed")
	}
	click("关闭大图")
	v.Advance(time.Second)
	a.selectFolders(true)
	a.activeModal.Set(ModalPrompt)
	shot("prompt")
	click("全不选")
	if len(a.checkedFolders) != 0 {
		t.Fatal("prompt deselect failed")
	}
	click("稍后")
	v.Drag(ui.Point{X: 220, Y: 400}, ui.Point{X: 250, Y: 400})
	v.Advance(time.Millisecond * 30)
	if a.sidebarWidth.Peek() < 235 {
		t.Fatalf("sidebar drag %v", a.sidebarWidth.Peek())
	}
	v.Drag(ui.Point{X: 91, Y: 270}, ui.Point{X: 91, Y: 309})
	v.Advance(time.Millisecond * 30)
	if a.folderHeight.Peek() < 250 {
		t.Fatalf("folder drag %v", a.folderHeight.Peek())
	}
	rz, ok := v.Find("调整右侧栏宽度")
	if !ok {
		t.Fatal("inspector resizer missing")
	}
	rx := rz.X + rz.W/2
	v.Drag(ui.Point{X: rx, Y: 414}, ui.Point{X: rx - 30, Y: 414})
	v.Advance(30 * time.Millisecond)
	if a.inspectorWidth.Peek() < DefaultInspectorW+25 {
		t.Fatalf("inspector resize %v", a.inspectorWidth.Peek())
	}
	// Dragging far past the minimum stops at MinInspectorW so the panel never squeezes its content.
	rz, _ = v.Find("调整右侧栏宽度")
	rx = rz.X + rz.W/2
	v.Drag(ui.Point{X: rx, Y: 414}, ui.Point{X: rx + 400, Y: 414})
	v.Advance(30 * time.Millisecond)
	if a.inspectorWidth.Peek() != MinInspectorW {
		t.Fatalf("inspector min clamp %v", a.inspectorWidth.Peek())
	}
	rz, _ = v.Find("调整右侧栏宽度")
	rx = rz.X + rz.W/2
	v.Drag(ui.Point{X: rx, Y: 414}, ui.Point{X: rx - 600, Y: 414})
	v.Advance(30 * time.Millisecond)
	if a.inspectorWidth.Peek() != MaxInspectorW {
		t.Fatalf("inspector max clamp %v", a.inspectorWidth.Peek())
	}
	a.inspectorWidth.Set(DefaultInspectorW)
	v.Advance(30 * time.Millisecond)
	for _, open := range []bool{false, true} {
		click("显示/隐藏右侧信息栏")
		if a.inspectorOpen.Peek() != open {
			t.Fatal("inspector toggle")
		}
	}
	click("搜索素材")
	v.Type("checkout")
	v.Advance(50 * time.Millisecond)
	if len(a.visibleIdx) != 1 {
		t.Fatalf("search %d", len(a.visibleIdx))
	}
	click("清除搜索")
	if len(a.visibleIdx) != 6 {
		t.Fatal("search reset")
	}
	a.SelectSingle(2)
	v.Resize(1080, 640)
	checkTheme := func(dark bool) {
		t.Helper()
		img := v.Image()
		for _, p := range [][2]int{{450, 10}, {10, 185}, {257, 569}, {250, 569}, {1070, 240}} {
			px := img.RGBAAt(p[0], p[1])
			if dark && px.R > 75 || !dark && px.R < 210 {
				t.Errorf("dark=%t at %v got %v", dark, p, px)
			}
		}
	}
	for _, pref := range []string{"深色", "浅色"} {
		click("偏好设置")
		click("设置-通用")
		click(pref)
		v.Advance(150 * time.Millisecond)
		if (pref == "深色") != a.ctx.Theme().Dark {
			t.Fatal("theme switch")
		}
		click("关闭偏好设置")
		if pref == "深色" {
			shot("dark")
		}
		checkTheme(pref == "深色")
		if pref == "深色" {
			click("偏好设置")
			shot("dark-settings")
			click("关闭偏好设置")
		}
	}
}
func waitUntil(t *testing.T, v *ui.Tester, done func() bool) {
	t.Helper()
	for until := time.Now().Add(7 * time.Second); time.Now().Before(until); {
		v.Advance(time.Millisecond * 32)
		if done() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("timed out waiting for UI state")
}

func TestNativeFileFlows(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := t.TempDir()
	external := filepath.Join(t.TempDir(), "test.png")
	for _, p := range []string{external, filepath.Join(root, "Icons", "a.png"), filepath.Join(root, "Brand", "b.png")} {
		createTestPNG(t, p, 128, 96, color.RGBA{R: 238, B: 54, A: 255})
	}
	a := NewAppState(root)
	defer a.Close()
	a.themePref.Set("light")
	v := ui.NewTester(a.View, 1280, 820)
	defer v.Close()
	shot := func(name string) { capturePage(t, v, "go-"+name) }
	click := func(name string) {
		t.Helper()
		if err := v.Click(name); err != nil {
			t.Fatal(name, err)
		}
		v.Advance(time.Millisecond * 32)
	}
	v.ClickAt(ui.Point{X: 318, Y: 192})
	v.Advance(32 * time.Millisecond)
	if len(a.selectedSet) != 1 {
		t.Fatal("tile hit")
	}
	click("切换收藏")
	click("输入标签")
	v.Type("案例")
	v.Key(0, ui.KeyEnter)
	v.Advance(45 * time.Millisecond)
	a.noteDraft.Set("样本")
	a.CommitNotePrimary()
	r, _ := a.PrimaryAsset()
	if r == nil || !r.Favorite || len(r.Tags) != 1 || r.Note != "样本" {
		t.Fatalf("metadata %v", r)
	}
	a.modalInput.Set("renamed")
	a.activeModal.Set(ModalRename)
	shot("rename")
	click("确认")
	if _, err := os.Stat(filepath.Join(root, "Icons", "renamed.png")); err != nil {
		t.Fatal(err)
	}
	for pos, i := range a.visibleIdx {
		if a.catalog.Assets[i].Name == "renamed.png" {
			a.SelectSingle(pos)
		}
	}
	a.openMove()
	shot("move")
	click("新建目标文件夹")
	v.Type("Sub/Folder")
	click("移动")
	path := filepath.Join(root, "Sub", "Folder", "renamed.png")
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err, a.statusMsg.Peek())
	}
	a.SelectAllVisible()
	v.Advance(32 * time.Millisecond)
	a.activeModal.Set(ModalBatch)
	v.Advance(32 * time.Millisecond)
	click("百分比")
	click("开始处理")
	waitUntil(t, v, func() bool { return !a.batchRunning.Peek() && a.activeModal.Peek() == ModalNone })
	for _, r := range a.catalog.Assets {
		if r.Width != 64 || r.Height != 48 {
			t.Fatalf("batch %d x %d", r.Width, r.Height)
		}
	}
	v.Key(ui.Cmd, ui.KeyBackspace)
	v.Advance(60 * time.Millisecond)
	if len(a.trashItems) != 2 || len(a.visibleIdx) != 0 {
		t.Fatalf("delete %s %d", a.statusMsg.Peek(), len(a.trashItems))
	}
	shot("after-delete")
	click("回收站")
	v.Advance(time.Millisecond * 50)
	waitUntil(t, v, func() bool { c := v.Image().RGBAAt(316, 178); return c.R > 140 && c.G < 75 })
	shot("trash")
	click("回收站 renamed.png")
	click("回收站 b.png")
	if len(a.trashSelected) != 2 {
		t.Fatalf("selection %v", a.trashSelected)
	}
	click("清空回收站")
	shot("empty-confirm")
	click("取消")
	click("恢复所选")
	shot("trash-empty")
	// The bin icon is centered in the available pane.
	emptyFrame := v.Image()
	found := false
	for x := 731; x < 773 && !found; x++ {
		for y := 392; y < 440; y++ {
			if emptyFrame.RGBAAt(x, y).R < 185 {
				found = true
				break
			}
		}
	}
	if !found {
		t.Fatal("empty state is not centered")
	}
	if len(a.catalog.Assets) != 2 || len(a.trashItems) != 0 {
		t.Fatalf("restore %s", a.statusMsg.Peek())
	}
	fm, err := protocol.ReadFolderMetadata(filepath.Dir(path))
	if err != nil || fm.Assets["renamed.png"].Note != "样本" || !fm.Assets["renamed.png"].Favorite {
		t.Fatal("metadata lost", err)
	}
	click("返回素材库")
	if !v.DropFiles(ui.Point{X: 400, Y: 425}, external) {
		t.Fatal("file drop rejected")
	}
	waitUntil(t, v, func() bool { return !a.collectBusy.Peek() && a.activeModal.Peek() == ModalCollect })
	shot("collect")
	click("确认收藏")
	if _, err = os.Stat(filepath.Join(root, "Inbox", "test.png")); err != nil {
		t.Fatal(err)
	}
	createTestPNG(t, external, 95, 82, color.RGBA{B: 255, A: 255})
	raw, err := os.ReadFile(external)
	if err != nil {
		t.Fatal(err)
	}
	data := transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, raw), transfer.Bytes(transfer.HTML, []byte(`<img src="https://example.invalid/picture.png" alt="new"/>`))))
	if !a.acceptData(data) {
		t.Fatal("image drop rejected")
	}
	waitUntil(t, v, func() bool { return !a.collectBusy.Peek() })
	click("确认收藏")
	fm, err = protocol.ReadFolderMetadata(filepath.Join(root, "Inbox"))
	if err != nil || fm.Assets["new.png"].SourceURL != "https://example.invalid/picture.png" {
		t.Fatalf("collected metadata %v %v", fm, err)
	}
	if !a.acceptData(data) {
		t.Fatal("second drop rejected")
	}
	waitUntil(t, v, func() bool { return !a.collectBusy.Peek() })
	click("确认收藏")
	if len(a.catalog.Assets) != 4 {
		t.Fatal("deduplication did not preserve unique assets")
	}
	a.collector.Set(false)
	if a.acceptData(data) {
		t.Fatal("disabled collector accepted an image")
	}
	a.collector.Set(true)
	a.StartThumbnailGeneration(false, false)
	waitUntil(t, v, func() bool { return !a.thumbRunning.Peek() })
	if a.metrics.Peek().ready != 4 {
		t.Fatalf("generation %+v %v", a.metrics.Peek(), a.failures)
	}
	a.OpenSettings()
	shot("settings-ready")
	a.clearCache()
	if a.metrics.Peek().ready != 0 {
		t.Fatal("clear cache failed")
	}
	a.saveWrites.Wait()
	a.clearIndex()
	if _, err = os.Stat(protocol.CatalogPath(root)); !os.IsNotExist(err) {
		t.Fatalf("clear index: %v", err)
	}
	a.RescanCurrentLibrary()
	waitUntil(t, v, func() bool { return !a.indexBusy.Peek() && a.metrics.Peek().records == 4 })
	a.closeDialog()
	a.SelectSingle(0)
	r, i := a.PrimaryAsset()
	targetID := r.ID
	a.cloudOCR.Set(true)
	a.ocrKey.Set("")
	a.StartCloudOCRForIndex(i)
	waitUntil(t, v, func() bool { return !a.ocrRunning.Peek() })
	if a.ocrError.Peek() == "" {
		t.Fatal("missing key")
	}
	shot("ocr-error")
	a.ocrRunning.Set(true)
	v.Advance(32 * time.Millisecond)
	a.ocrError.Set("")
	a.ocrText.Set("文字识别测试")
	a.ocrRunning.Set(false)
	shot("ocr")
	a.SelectSingle(1)
	click("追加到备注")
	if !strings.Contains(a.catalog.Assets[a.catalog.FindIndexByID(targetID)].Note, "文字识别测试") {
		t.Fatal("OCR appended to wrong image")
	}
	a.SelectSingle(0)
	a.TrashSelected()
	a.EmptyTrash()
	if len(a.trashItems) != 0 {
		t.Fatal("empty trash failed")
	}
	a.axis.Set("上下键")
	a.sidebarWidth.Set(256)
	a.folderHeight.Set(207)
	a.ocrLanguage.Set("日文")
	a.FlushPrefs()
	p, _, e := protocol.ReadAppSettings()
	if e != nil || p.SidebarWidth != 256 || p.FolderPaneHeight != 207 || p.OCRLanguage != "jpn" || p.SelectionKeyAxis != "vertical" || !p.CloudOCR {
		t.Fatalf("settings %+v %v", p, e)
	}
}

func TestServiceContracts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.png")
	createTestPNG(t, path, 64, 24, color.RGBA{G: 199, A: 255})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest":
			w.Write([]byte(`{"tag_name":"v99.0.0"}`))
		case "/old":
			w.Write([]byte(`{"tag_name":"v0.1.97"}`))
		case "/ocr":
			if r.Header.Get("apikey") != "test" || r.FormValue("language") != "chs" || !strings.HasPrefix(r.FormValue("base64Image"), "data:image/jpeg;base64,") {
				t.Error("unexpected OCR request")
			}
			w.Write([]byte(`{"ParsedResults":[{"ParsedText":"Hello\r\n图片 "}]}`))
		case "/image":
			http.ServeFile(w, r, path)
		default:
			http.Error(w, "unavailable", 500)
		}
	}))
	defer srv.Close()
	if msg, e := checkRelease(srv.URL + "/latest"); e != nil || !strings.Contains(msg, "99.0.0") {
		t.Fatal(msg, e)
	}
	if msg, e := checkRelease(srv.URL + "/old"); e != nil || !strings.Contains(msg, "暂无") {
		t.Fatal(msg, e)
	}
	if _, e := checkRelease(srv.URL + "/failed"); e == nil {
		t.Fatal("release error")
	}
	if txt, e := requestOCR(context.Background(), srv.URL+"/ocr", path, "chs", "test"); e != nil || txt != "Hello\n图片" {
		t.Fatal(txt, e)
	}
	if _, e := requestOCR(context.Background(), srv.URL+"/bad", path, "eng", "test"); e == nil {
		t.Fatal("ocr error")
	}
	b, e := fetchImage(context.Background(), srv.URL+"/image")
	if e != nil {
		t.Fatal(e)
	}
	if _, name, e := verifyImage(b, "card.jpg"); e != nil || name != "card.png" {
		t.Fatal(name, e)
	}
	if _, _, e := verifyImage([]byte("html"), "card.png"); e == nil {
		t.Fatal("accepted invalid bytes")
	}
}

func TestNativeRecoveryAndShortcuts(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := t.TempDir()
	valid := filepath.Join(root, "A", "first.png")
	bad := filepath.Join(root, "B", "second.png")
	createTestPNG(t, valid, 700, 350, color.RGBA{B: 180, A: 255})
	if err := os.MkdirAll(filepath.Dir(bad), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bad, []byte("not an image"), 0600); err != nil {
		t.Fatal(err)
	}
	a := NewAppState(root)
	defer a.Close()
	v := ui.NewTester(a.View, 1280, 820)
	defer v.Close()
	a.openedLibrary()
	v.Advance(50 * time.Millisecond)
	// P0: opening a library never interrupts the user with a blocking ModalPrompt!
	if a.activeModal.Peek() != ModalNone {
		t.Fatalf("expected silent auto-thumbnailing without blocking modal, got %q", a.activeModal.Peek())
	}
	// Verify folder selection modal still works when triggered explicitly
	a.selectFolders(true)
	a.activeModal.Set(ModalPrompt)
	v.Advance(40 * time.Millisecond)
	if err := v.Click("选择文件夹 /B"); err != nil {
		t.Fatal(err)
	}
	if err := v.Click("生成所选"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, v, func() bool { return !a.thumbRunning.Peek() })
	if m := a.metrics.Peek(); m.ready != 1 || m.missing != 1 || m.failed != 0 {
		t.Fatalf("partial %+v", m)
	}
	a.StartThumbnailGeneration(false, false)
	waitUntil(t, v, func() bool { return !a.thumbRunning.Peek() })
	if m := a.metrics.Peek(); m.failed != 1 || m.ready != 1 || m.missing != 0 {
		t.Fatalf("failed %+v", m)
	}
	a.OpenSettings()
	v.Scroll(ui.Point{X: 1180, Y: 375}, 0, 530)
	capturePage(t, v, "go-failure")
	createTestPNG(t, bad, 170, 75, color.RGBA{R: 181, A: 255})
	a.generate(nil, true, true, false)
	waitUntil(t, v, func() bool { return !a.thumbRunning.Peek() })
	if m := a.metrics.Peek(); m.failed != 0 || m.ready != 2 {
		t.Fatalf("retry %+v", m)
	}
	a.closeDialog()
	a.axis.Set("上下键")
	a.SelectSingle(0)
	v.Advance(time.Millisecond * 30)
	v.Key(0, ui.KeyDown)
	if a.primaryVis.Peek() != 1 {
		t.Fatal("vertical keyboard selection")
	}
	v.Key(ui.Shift, ui.KeyUp)
	if len(a.selectedSet) != 2 {
		t.Fatal("shift selection")
	}
	v.Key(0, ui.KeyEscape)
	a.SelectSingle(0)
	a.deleteKey.Set(ui.KeyShortcut{Mods: ui.Cmd | ui.Shift, Key: ui.KeyBackspace})
	v.Advance(30 * time.Millisecond)
	v.Key(ui.Cmd, ui.KeyBackspace)
	if len(a.trashItems) != 0 {
		t.Fatal("old delete shortcut still active")
	}
	v.Key(ui.Cmd|ui.Shift, ui.KeyBackspace)
	if len(a.trashItems) != 1 {
		t.Fatal("new delete shortcut not active")
	}
	a.RestoreTrashItem(a.trashItems[0].ID)
	a.ReorderFolder("/B", -1)
	if a.catalog.Folders[1].Path != "/B" {
		t.Fatal("folder order")
	}
	a.SelectSingle(0)
	a.ToggleFavoriteSelected()
	if a.catalog.Folders[1].Path != "/B" {
		t.Fatal("lost folder order after editing")
	}
	a.saveWrites.Wait()
	other := t.TempDir()
	createTestPNG(t, filepath.Join(other, "A", "first.png"), 114, 117, color.RGBA{G: 220, A: 255})
	a.StartThumbnailGeneration(true, false)
	a.OpenLibrarySync(other)
	if a.thumbRunning.Peek() || len(a.selectedSet) != 0 || len(a.catalog.Assets) != 1 {
		t.Fatal("stale state on library change")
	}
	waitUntil(t, v, func() bool { return a.catalog.Assets[0].Width == 114 })
	if r := a.catalog.Assets[0]; r.Height != 117 || r.Favorite {
		t.Fatalf("stale file from previous library %v", r)
	}
}

func TestNativeWatcher(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := t.TempDir()
	a := NewAppState(root)
	defer a.Close()
	v := ui.NewTester(a.View, 1280, 820)
	defer v.Close()
	a.StartInReadyApp()
	path := filepath.Join(root, "external.png")
	createTestPNG(t, path, 130, 95, color.RGBA{R: 110, G: 55, A: 255})
	waitUntil(t, v, func() bool { return len(a.catalog.Assets) == 1 && a.catalog.Assets[0].ThumbnailReady })
	a.SelectSingle(0)
	if err := os.Rename(path, filepath.Join(root, "changed.png")); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, v, func() bool {
		return len(a.catalog.Assets) == 1 && a.catalog.Assets[0].Name == "changed.png" && a.catalog.Assets[0].ThumbnailReady
	})
	if len(a.selectedSet) > 0 {
		t.Fatal("external rename transferred selection")
	}
}
