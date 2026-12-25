package uiapp

import (
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestPasteLandsInOpenFolder: a file copied in Finder pastes straight into
// the folder on screen; with no single folder on screen the collect dialog
// asks where, and lists the library's "inbox" folder once.
func TestPasteLandsInOpenFolder(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := t.TempDir()
	for _, f := range []string{"inbox/a.png", "Work/b.png"} {
		os.MkdirAll(filepath.Join(root, filepath.Dir(f)), 0o755)
		createTestPNG(t, filepath.Join(root, f), 40, 30, color.RGBA{200, 0, 0, 255})
	}
	outside := filepath.Join(t.TempDir(), "copied.png")
	createTestPNG(t, outside, 50, 20, color.RGBA{0, 0, 200, 255})
	oldFiles, oldImage := clipboardFiles, clipboardImage
	defer func() { clipboardFiles, clipboardImage = oldFiles, oldImage }()
	clipboardFiles = func() []string { return []string{outside} }
	clipboardImage = func() ([]byte, string, bool) { return nil, "", false }

	a, v := openTestLibrary(t, root, 2)
	defer a.Close()
	defer v.Close()

	a.navSection.Set(NavLibrary)
	a.activeFolder.Set("/Work")
	v.Advance(30 * time.Millisecond)
	a.PasteFromClipboard()
	v.Advance(30 * time.Millisecond)
	if m := a.activeModal.Peek(); m != ModalNone {
		t.Fatalf("paste in a folder opened dialog %q", m)
	}
	if _, err := os.Stat(filepath.Join(root, "Work", "copied.png")); err != nil {
		t.Fatalf("pasted file not in Work: %v", err)
	}
	if len(a.catalog.Assets) != 3 {
		t.Fatalf("%d assets after paste, want 3", len(a.catalog.Assets))
	}

	// All images: no single folder, so the dialog asks.
	a.activeFolder.Set("/")
	v.Advance(30 * time.Millisecond)
	a.PasteFromClipboard()
	v.Advance(100 * time.Millisecond)
	if m := a.activeModal.Peek(); m != ModalCollect {
		t.Fatalf("paste in all images: modal %q, want collect", m)
	}
	inboxes := 0
	for _, d := range a.destinations() {
		if strings.EqualFold(d, "/inbox") {
			inboxes++
		}
	}
	if inboxes != 1 {
		t.Fatalf("collect list %q has %d inbox folders, want 1", a.destinations(), inboxes)
	}
	if got := a.modalFolder.Peek(); got != "/Work" && !strings.EqualFold(got, "/inbox") {
		t.Fatalf("dialog preselects %q", got)
	}
	if got := a.modalFolder.Peek(); strings.EqualFold(got, "/inbox") && got != a.destinations()[0] {
		t.Fatalf("dialog preselects %q, list spells it %q", got, a.destinations()[0])
	}
	a.closeDialog()

	// A drag into a folder on screen preselects that folder.
	a.activeFolder.Set("/Work")
	v.Advance(30 * time.Millisecond)
	a.OpenCollectForFiles([]string{outside})
	v.Advance(30 * time.Millisecond)
	if got := a.modalFolder.Peek(); got != "/Work" {
		t.Fatalf("drag dialog preselects %q, want /Work", got)
	}
	a.closeDialog()
}
