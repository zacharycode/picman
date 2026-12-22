package protocol

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

// A pack written in an older format (v1 held HEIC thumbnails) is removed on
// open, so its thumbnails are regenerated instead of being decoded slowly or
// left behind as dead bytes.
func TestThumbPackOldVersionIsDiscarded(t *testing.T) {
	root := t.TempDir()
	dir := ThumbnailsDir(filepath.Clean(root))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	packPath, idxPath := filepath.Join(dir, "thumbs.pack"), filepath.Join(dir, "thumbs.idx")
	if err := os.WriteFile(packPath, []byte("heicdata"), 0o644); err != nil {
		t.Fatal(err)
	}
	idx := make([]byte, 12)
	copy(idx, packIdxMagic)
	binary.LittleEndian.PutUint32(idx[4:8], 1)
	if err := os.WriteFile(idxPath, idx, 0o644); err != nil {
		t.Fatal(err)
	}
	tp := OpenThumbPack(root)
	defer tp.Close()
	if n, _ := tp.Stats(); n != 0 {
		t.Fatalf("old pack entries kept: %d", n)
	}
	if _, err := os.Stat(packPath); !os.IsNotExist(err) {
		t.Fatalf("old pack file not removed: %v", err)
	}
	if err := tp.Put("k", []byte{0xFF, 0xD8, 0xFF}, 10, 10); err != nil {
		t.Fatal(err)
	}
	if b, _, ok := tp.Read("k"); !ok || len(b) != 3 {
		t.Fatal("new pack not writable after discarding the old one")
	}
}
