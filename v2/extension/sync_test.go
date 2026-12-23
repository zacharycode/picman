package extension

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSync(t *testing.T) {
	dir := t.TempDir()
	dest, changed, err := Sync(dir)
	if err != nil || !changed {
		t.Fatalf("first sync: changed=%v err=%v", changed, err)
	}
	if _, err := os.Stat(filepath.Join(dest, "manifest.json")); err != nil {
		t.Fatal(err)
	}
	if _, changed, err = Sync(dir); err != nil || changed {
		t.Fatalf("second sync rewrote an up-to-date folder: changed=%v err=%v", changed, err)
	}
	// An old copy (or a deleted one) is replaced.
	_ = os.WriteFile(filepath.Join(dir, ".chrome-stamp"), []byte("old"), 0o644)
	_ = os.WriteFile(filepath.Join(dest, "stale.js"), []byte("x"), 0o644)
	if _, changed, err = Sync(dir); err != nil || !changed {
		t.Fatalf("stale sync: changed=%v err=%v", changed, err)
	}
	if _, err := os.Stat(filepath.Join(dest, "stale.js")); !os.IsNotExist(err) {
		t.Fatal("stale file kept")
	}
	_ = os.RemoveAll(dest)
	if _, changed, err = Sync(dir); err != nil || !changed {
		t.Fatalf("missing folder not restored: changed=%v err=%v", changed, err)
	}
}
