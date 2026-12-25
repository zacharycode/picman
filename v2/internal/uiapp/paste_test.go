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

// TestPasteReceivesPromisedFiles: files copied in a remote-desktop app are
// promises (their file URL does not exist yet, a preview image rides along);
// the paste asks for them and stores the real file in the open folder.
func TestPasteReceivesPromisedFiles(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "Work"), 0o755)
	createTestPNG(t, filepath.Join(root, "Work", "b.png"), 40, 30, color.RGBA{200, 0, 0, 255})
	asked := ""
	oldFiles, oldImage, oldHas, oldGet := clipboardFiles, clipboardImage, clipboardHasPromises, clipboardPromises
	defer func() {
		clipboardFiles, clipboardImage, clipboardHasPromises, clipboardPromises = oldFiles, oldImage, oldHas, oldGet
	}()
	clipboardFiles = func() []string { return []string{"/nonexistent/remote/shot.png"} }
	clipboardImage = func() ([]byte, string, bool) { return []byte("preview, not the file"), "preview.png", true }
	clipboardHasPromises = func() bool { return true }
	clipboardPromises = func(dest string, _ time.Duration) ([]string, error) {
		asked = dest
		p := filepath.Join(dest, "remote shot.png")
		createTestPNG(t, p, 64, 48, color.RGBA{0, 160, 0, 255})
		return []string{p}, nil
	}

	a, v := openTestLibrary(t, root, 1)
	defer a.Close()
	defer v.Close()
	a.navSection.Set(NavLibrary)
	a.activeFolder.Set("/Work")
	v.Advance(30 * time.Millisecond)
	a.PasteFromClipboard()
	for i := 0; i < 40 && len(a.catalog.Assets) < 2; i++ {
		v.Advance(30 * time.Millisecond)
		time.Sleep(5 * time.Millisecond)
	}
	if asked == "" {
		t.Fatal("promised files were not asked for")
	}
	if _, err := os.Stat(filepath.Join(root, "Work", "remote shot.png")); err != nil {
		t.Fatalf("promised file not pasted into Work: %v", err)
	}
	if m := a.activeModal.Peek(); m != ModalNone {
		t.Fatalf("paste opened dialog %q", m)
	}
	if _, err := os.Stat(asked); !os.IsNotExist(err) {
		t.Fatalf("scratch folder %s left behind", asked)
	}
}
