package uiapp

import (
	"bytes"
	"image/color"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
)

// TestCopyPutsTheOriginals: ⌘C puts every selected file on the clipboard as
// the file and as its own bytes, unchanged.
func TestCopyPutsTheOriginals(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := t.TempDir()
	createTestPNG(t, filepath.Join(root, "a.png"), 50, 40, color.RGBA{200, 0, 0, 255})
	createTestPNG(t, filepath.Join(root, "b.png"), 60, 40, color.RGBA{0, 200, 0, 255})

	var got transfer.Data
	old := clipboardWrite
	clipboardWrite = func(d transfer.Data) error { got = d; return nil }
	defer func() { clipboardWrite = old }()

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
	a.SelectAllVisible()
	v.Advance(20 * time.Millisecond)
	v.Key(ui.Cmd, ui.KeyC)
	items := got.Items()
	if len(items) != 2 {
		t.Fatalf("items: %d, want 2", len(items))
	}
	for _, it := range items {
		files, err := it.Read(transfer.FileList)
		if err != nil {
			t.Fatal(err)
		}
		name := filepath.Base(string(files))
		orig, _ := os.ReadFile(filepath.Join(root, name))
		b, err := it.Read("image/png")
		if err != nil || !bytes.Equal(b, orig) {
			t.Fatalf("%s: bytes are not the original's (%v)", name, err)
		}
	}
	if q := copyItem("/x/y.heic", "heic"); !hasFormat(q, transfer.PNG) || !hasFormat(q, "image/heic") {
		t.Fatal("HEIC has no PNG to paste where HEIC is not read")
	}
	if q := copyItem("/x/y.mp4", "mp4"); hasFormat(q, transfer.PNG) || !hasFormat(q, transfer.FileList) {
		t.Fatal("a video is copied as its file only")
	}
}

func hasFormat(it transfer.Item, f transfer.Format) bool {
	for _, g := range it.Formats() {
		if g == f {
			return true
		}
	}
	return false
}
