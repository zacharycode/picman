package uiapp

import (
	"fmt"
	"image/color"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"picman/internal/protocol"
)

func TestExternalFolders(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	lib := t.TempDir()
	for _, d := range []string{"Brand", "Icons"} {
		if err := os.MkdirAll(filepath.Join(lib, d), 0o755); err != nil {
			t.Fatal(err)
		}
		createTestPNG(t, filepath.Join(lib, d, "x.png"), 120, 90, color.RGBA{R: 10, G: 200, B: 90, A: 255})
	}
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
	a := NewAppState(lib)
	defer a.Close()
	a.themePref.Set("light")
	v := ui.NewTester(a.View, 1280, 820)
	defer v.Close()
	v.Advance(50 * time.Millisecond)

	if !a.AddExternalFolder(downloads, "下载参考图") || !a.AddExternalFolder(shots, "") {
		t.Fatal("add failed")
	}
	if a.AddExternalFolder(shots, "again") {
		t.Fatal("added the same folder twice")
	}
	// Newest first, above the library's folders, no section of their own.
	if a.externals()[0].Path != shots {
		t.Fatalf("new folder not at the top: %+v", a.externals())
	}
	v.Advance(50 * time.Millisecond)
	if _, ok := v.Find("添加外部文件夹…"); ok {
		t.Fatal("external folders still have their own section")
	}
	for _, want := range []string{"下载参考图", "截图", "Brand", "Icons"} {
		if !v.HasText(want) {
			t.Fatalf("folder list lacks %q", want)
		}
	}

	// Drag 截图 onto Icons: it goes right above Icons, after Brand.
	a.dropExternalOnFolder(shots, "/Icons")
	if got := a.externalGroups(a.libCat(), "")["/Brand"]; len(got) != 1 || got[0] != shots {
		t.Fatalf("groups after drop on folder: %v", a.externalGroups(a.libCat(), ""))
	}
	// Drag the library folder Icons onto 下载参考图 (at the top): Icons goes first.
	a.dropFolderOnExternal("/Icons", downloads)
	if a.libCat().Folders[1].Path != "/Icons" {
		t.Fatalf("library order %v", a.libCat().Folders)
	}

	// Open: the gallery shows the folder; the sidebar keeps the library's list.
	a.OpenExternalFolder(downloads)
	v.Advance(50 * time.Millisecond)
	if !a.isExternal() || a.catalog.Root != downloads || len(a.catalog.Assets) != 4 {
		t.Fatalf("external open: ext=%v root=%s assets=%d", a.isExternal(), a.catalog.Root, len(a.catalog.Assets))
	}
	for _, want := range []string{"Brand", "Icons", "sub"} {
		if !v.HasText(want) {
			t.Fatalf("sidebar lost %q while the external folder is open", want)
		}
	}
	capturePage(t, v, "go-external-sidebar")
	a.FlushPrefs()
	p, _, _ := protocol.ReadAppSettings()
	if p.LastLibraryRootPath != lib {
		t.Fatalf("external folder became the library: %s", p.LastLibraryRootPath)
	}
	time.Sleep(300 * time.Millisecond)
	if _, err := os.Stat(filepath.Join(downloads, ".picman")); err == nil {
		out, _ := exec.Command("find", filepath.Join(downloads, ".picman")).Output()
		t.Fatalf("metadata written into the external folder: %s", out)
	}

	// Dropping images on a library folder moves them into the library.
	id := a.catalog.Assets[0].ID
	name := a.catalog.Assets[0].Name
	a.dropAssetsOnLibraryFolder([]string{id}, "/Brand")
	if _, err := os.Stat(filepath.Join(lib, "Brand", name)); err != nil {
		t.Fatalf("not moved into the library: %v", err)
	}

	// Clicking a library row goes back to the library.
	a.leaveExternal()
	if a.isExternal() || a.catalog.Root != lib {
		t.Fatalf("return went to %s", a.catalog.Root)
	}

	// Renaming in settings is saved (the watch once stored the previous name).
	a.OpenSettings()
	a.settingsTab.Set("external")
	v.Advance(50 * time.Millisecond)
	if err := v.Focus("外部文件夹名称"); err != nil {
		t.Fatal(err)
	}
	v.Key(ui.Cmd, ui.KeyA)
	v.Type("灵感图")
	v.Advance(50 * time.Millisecond)
	a.FlushPrefs()
	p, _, _ = protocol.ReadAppSettings()
	found := false
	for _, f := range p.ExternalFolders {
		found = found || f.Name == "灵感图"
	}
	if !found {
		t.Fatalf("rename not saved: %+v", p.ExternalFolders)
	}
	capturePage(t, v, "go-settings-external")

	a.RemoveExternalFolder(shots)
	if len(a.externals()) != 1 {
		t.Fatal("remove failed")
	}
	if _, err := os.Stat(shots); err != nil {
		t.Fatal("removing touched the folder")
	}
}
