package library

import (
	"os"
	"path/filepath"
	"testing"
)

// On macOS "Inbox" and "inbox" are one directory: collecting into "/Inbox"
// must use the existing "inbox", not list a second folder.
func TestCollectIntoFolderOfOtherCase(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "inbox"), 0o755); err != nil {
		t.Fatal(err)
	}
	png := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89\x00\x00\x00\rIDATx\x9cc\xf8\xff\xff?\x00\x05\xfe\x02\xfe\xa7\x35\x81\x84\x00\x00\x00\x00IEND\xaeB`\x82")
	if err := os.WriteFile(filepath.Join(root, "inbox", "old.png"), append(png, 1), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := ScanDirectory(root)
	if err != nil {
		t.Fatal(err)
	}
	if got := c.CanonicalFolder("/Inbox"); got != "/inbox" {
		t.Fatalf("canonical %q", got)
	}
	idx, _, err := c.CollectWebImage(png, "new.png", "/Inbox", WebSource{})
	if err != nil {
		t.Fatal(err)
	}
	if f := c.Assets[idx].Folder; f != "/inbox" {
		t.Fatalf("saved under %q", f)
	}
	n := 0
	for _, f := range c.Folders {
		if f.Path == "/Inbox" {
			t.Fatal("a second folder /Inbox is listed")
		}
		if f.Path == "/inbox" {
			n = f.Count
		}
	}
	if n != 2 {
		t.Fatalf("/inbox has %d images", n)
	}
	if p, err := c.CreateFolder("/", "INBOX"); err != nil || p != "/inbox" {
		t.Fatalf("create INBOX: %q %v", p, err)
	}
}
