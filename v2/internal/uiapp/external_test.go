package uiapp

import (
	"fmt"
	"image/color"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"picman/internal/protocol"
)

func TestExternalFolders(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	downloads := filepath.Join(t.TempDir(), "Downloads", "参考图")
	shots := filepath.Join(t.TempDir(), "截图")
	for i, dir := range []string{downloads, shots} {
		if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o755); err != nil {
			t.Fatal(err)
		}
		for j := 0; j < 3+i; j++ {
			createTestPNG(t, filepath.Join(dir, fmt.Sprintf("a-%d.png", j)), 200, 150, color.RGBA{R: uint8(40 * j), G: 120, B: 200, A: 255})
		}
		createTestPNG(t, filepath.Join(dir, "sub", "b.png"), 200, 150, color.RGBA{R: 200, G: 40, B: 90, A: 255})
	}
	a := NewAppState("")
	defer a.Close()
	a.themePref.Set("light")
	if err := a.openSample(); err != nil {
		t.Fatal(err)
	}
	sample := a.catalog.Root
	v := ui.NewTester(a.View, 1280, 820)
	defer v.Close()
	v.Advance(50 * time.Millisecond)
	if v.HasText("外部文件夹") {
		t.Fatal("the section shows with no external folder")
	}

	if !a.AddExternalFolder(downloads, "下载参考图") || !a.AddExternalFolder(shots, "") {
		t.Fatal("add failed")
	}
	if a.AddExternalFolder(shots, "again") {
		t.Fatal("added the same folder twice")
	}
	v.Advance(50 * time.Millisecond)
	for _, want := range []string{"外部文件夹", "下载参考图", "截图"} {
		if !v.HasText(want) {
			t.Fatalf("sidebar lacks %q", want)
		}
	}

	// Open: the gallery shows the folder; the library stays the one to come back to.
	a.OpenExternalFolder(downloads)
	v.Advance(50 * time.Millisecond)
	if !a.isExternal() || a.catalog.Root != downloads || len(a.catalog.Assets) != 4 {
		t.Fatalf("external open: ext=%v root=%s assets=%d", a.isExternal(), a.catalog.Root, len(a.catalog.Assets))
	}
	if !v.HasText("外部") {
		t.Fatal("header does not mark the external folder")
	}
	capturePage(t, v, "go-external-sidebar")
	a.FlushPrefs()
	p, _, _ := protocol.ReadAppSettings()
	if p.LastLibraryRootPath == downloads || len(p.RecentLibraries) > 0 && p.RecentLibraries[0] == downloads {
		t.Fatalf("external folder became the library: %+v", p.RecentLibraries)
	}
	if len(p.ExternalFolders) != 2 || p.ExternalFolders[0].Name != "下载参考图" {
		t.Fatalf("saved %+v", p.ExternalFolders)
	}
	time.Sleep(300 * time.Millisecond) // background scan and saves
	if _, err := os.Stat(filepath.Join(downloads, ".picman")); err == nil {
		t.Fatal("metadata written into the external folder")
	}

	// Reorder (sidebar drag drops one row on another), rename, back home.
	a.MoveExternalFolder(shots, downloads)
	if a.externals()[0].Path != shots {
		t.Fatalf("order %+v", a.externals())
	}
	a.RenameExternalFolder(downloads, "灵感")
	v.Advance(50 * time.Millisecond)
	if !v.HasText("灵感") {
		t.Fatal("rename not shown")
	}
	a.ReturnToLibrary()
	if a.isExternal() || a.catalog.Root != sample {
		t.Fatalf("return went to %s", a.catalog.Root)
	}

	a.OpenSettings()
	a.settingsTab.Set("external")
	v.Advance(50 * time.Millisecond)
	capturePage(t, v, "go-settings-external")
	for _, want := range []string{"已添加的外部文件夹", "添加外部文件夹…", "更换…"} {
		if !v.HasText(want) {
			t.Fatalf("settings lack %q", want)
		}
	}
	a.RemoveExternalFolder(shots)
	if len(a.externals()) != 1 {
		t.Fatal("remove failed")
	}
	if _, err := os.Stat(shots); err != nil {
		t.Fatal("removing touched the folder")
	}
}
