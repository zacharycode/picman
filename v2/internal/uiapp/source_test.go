package uiapp

import (
	"encoding/json"
	"image/color"
	"path/filepath"
	"testing"
	"time"

	"picman/internal/darwin"
	"picman/internal/protocol"

	"github.com/egoist/mygo/ui"
)

// TestDetailsShowTheSource: the details show where an image came from, read
// from the file, or for an image collected before it was written there, from
// the library's notes, which are then written to the file.
func TestDetailsShowTheSource(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := t.TempDir()
	png1 := filepath.Join(root, "new.png")
	png2 := filepath.Join(root, "old.png")
	createTestPNG(t, png1, 60, 40, color.RGBA{200, 0, 0, 255})
	createTestPNG(t, png2, 60, 40, color.RGBA{0, 200, 0, 255})
	if err := darwin.SetWhereFroms(png1, "https://img.example.com/new.png", "https://example.com/文章/1"); err != nil {
		t.Fatal(err)
	}
	fm, _ := protocol.ReadFolderMetadata(root)
	m := fm.Assets["old.png"]
	m.SourceURL = "https://img.example.com/old.png"
	m.Extra = map[string]json.RawMessage{"pageUrl": json.RawMessage(`"https://example.com/old"`)}
	fm.Assets["old.png"] = m
	if err := protocol.WriteFolderMetadata(root, fm); err != nil {
		t.Fatal(err)
	}

	a := NewAppState(root)
	defer a.Close()
	// The extension is written into HOME in the background at start.
	defer func() { _, _ = a.ensureExtension() }()
	v := ui.NewTester(a.View, 1280, 820)
	defer v.Close()
	v.Advance(100 * time.Millisecond)
	a.closeDialog()
	for i := 0; i < 40 && (a.catalog == nil || len(a.visibleIdx) < 2); i++ {
		v.Advance(50 * time.Millisecond)
		time.Sleep(10 * time.Millisecond)
	}
	for pos, i := range a.visibleIdx {
		name := a.catalog.Assets[i].Name
		a.SelectSingle(pos)
		v.Advance(50 * time.Millisecond)
		if _, ok := v.Find("打开来源网页"); !ok {
			t.Fatalf("%s: no source in the details", name)
		}
		src := assetSource(&a.catalog.Assets[i])
		switch name {
		case "new.png":
			if src.link() != "https://example.com/文章/1" || shortURL(src.link()) != "example.com/文章/1" {
				t.Fatalf("new: %+v %q", src, shortURL(src.link()))
			}
		case "old.png":
			if src.link() != "https://example.com/old" {
				t.Fatalf("old: %+v", src)
			}
			if got := darwin.WhereFroms(png2); len(got) != 2 {
				t.Fatalf("old source not written to the file: %v", got)
			}
		}
	}
}
