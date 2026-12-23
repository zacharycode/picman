package library

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"

	"picman/internal/darwin"
)

// TestCollectedImageKeepsItsSource: an image saved from the web keeps where
// it came from on the file itself, with its bytes unchanged, and a copy
// Picman makes keeps it too.
func TestCollectedImageKeepsItsSource(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS only")
	}
	root := t.TempDir()
	cat, err := ScanDirectory(root)
	if err != nil {
		t.Fatal(err)
	}
	src := WebSource{ImageURL: "https://img.example.com/a.png", PageURL: "https://example.com/post"}
	idx, _, err := cat.CollectWebImage([]byte("web-bytes"), "a.png", "/Inbox", src)
	if err != nil {
		t.Fatal(err)
	}
	p := cat.Assets[idx].SourcePath
	if got := darwin.WhereFroms(p); !reflect.DeepEqual(got, []string{src.ImageURL, src.PageURL}) {
		t.Fatalf("where-from: %v", got)
	}
	if b, _ := os.ReadFile(p); string(b) != "web-bytes" {
		t.Fatalf("bytes changed: %q", b)
	}
	// Pasted from the clipboard: no address, nothing written.
	idx2, _, err := cat.CollectWebImage([]byte("pasted"), "b.png", "/Inbox", WebSource{})
	if err != nil {
		t.Fatal(err)
	}
	if got := darwin.WhereFroms(cat.Assets[idx2].SourcePath); got != nil {
		t.Fatalf("pasted image has a source: %v", got)
	}
	dst := filepath.Join(t.TempDir(), "copy.png")
	if err := copyFile(p, dst); err != nil {
		t.Fatal(err)
	}
	if got := darwin.WhereFroms(dst); len(got) != 2 {
		t.Fatalf("copy lost the source: %v", got)
	}
}
