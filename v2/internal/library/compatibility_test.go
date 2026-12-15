package library

import (
	"os"
	"path/filepath"
	"picman/internal/protocol"
	"testing"
	"time"
)

func TestCompatibilityTrash(t *testing.T) {
	r := t.TempDir()
	os.MkdirAll(protocol.TrashDir(r), 0755)
	os.WriteFile(protocol.TrashIndexPath(r), []byte(`{"items":[{"id":"trash_1","name":"a.png","kind":"png","originalRelativePath":"a.png","trashFileName":"trash_1.png","trashFilePath":"","sizeKb":1,"deletedAt":"2026-07-26T10:30:00","metadata":{}}]}`), 0644)
	items, err := protocol.ReadTrash(r)
	if err != nil || len(items) != 1 {
		t.Errorf("v1 manifest: %v, %d items", err, len(items))
	}
}
func TestCompatibilityCollect(t *testing.T) {
	r := t.TempDir()
	c, err := ScanDirectory(r)
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(protocol.FolderMetadataPath(r), []byte("{broken"), 0644)
	defer func() {
		if v := recover(); v != nil {
			t.Errorf("on broken metadata: %v", v)
		}
	}()
	_, err = c.CollectImageBytes([]byte("sample"), "one.png", "", "/")
	if err == nil {
		t.Errorf("did not reject")
	}
}
func TestCompatibilitySnapshot(t *testing.T) {
	r := t.TempDir()
	p := filepath.Join(r, "a.png")
	os.WriteFile(p, []byte("a"), 0644)
	tm := time.Date(2026, 8, 1, 13, 20, 47, 0, time.Local)
	os.Chtimes(p, tm, tm)
	c, err := ScanDirectory(r)
	if err != nil {
		t.Fatal(err)
	}
	if err = c.SaveSnapshot(); err != nil {
		t.Fatal(err)
	}
	restored, ok := LoadFromSnapshot(r)
	if !ok {
		t.Fatal("not restored")
	}
	if c.Assets[0].ModifiedUnix != restored.Assets[0].ModifiedUnix {
		t.Errorf("mtime mismatch: scanned %v vs restored %v", time.Unix(c.Assets[0].ModifiedUnix, 0), time.Unix(restored.Assets[0].ModifiedUnix, 0))
	}
}
