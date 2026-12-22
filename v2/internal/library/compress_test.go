package library

import (
	"os"
	"path/filepath"
	"testing"

	"picman/internal/protocol"
)

func TestReplaceWithCompressedAndUndo(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "Photos")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	orig := filepath.Join(dir, "beach.jpg")
	if err := os.WriteFile(orig, []byte("original-jpeg-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	cat, err := ScanDirectory(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := cat.AddTag(0, "旅行"); err != nil {
		t.Fatal(err)
	}
	if _, err := cat.SetRating([]int{0}, 4); err != nil {
		t.Fatal(err)
	}
	cat.Assets[0].Width, cat.Assets[0].Height = 4000, 3000
	info, _ := os.Lstat(orig)
	tmp := filepath.Join(dir, ".picman-compress-1.tmp")
	if err := os.WriteFile(tmp, []byte("jxl"), 0o644); err != nil {
		t.Fatal(err)
	}

	done, skipped, err := cat.ReplaceWithCompressed([]Replacement{{ID: cat.Assets[0].ID, Info: info, TmpPath: tmp, Ext: ".jxl", W: 4000, H: 3000}})
	if err != nil || len(done) != 1 || len(skipped) != 0 {
		t.Fatalf("replace: done=%v skipped=%v err=%v", done, skipped, err)
	}
	a := cat.Assets[0]
	if a.Name != "beach.jxl" || a.Kind != protocol.KindJXL || a.Rating != 4 || len(a.Tags) != 1 || a.ID != "Photos/beach.jxl" {
		t.Fatalf("record after replace: %+v", a)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "beach.jxl")); string(b) != "jxl" {
		t.Fatal("compressed copy not in place")
	}
	if _, err := os.Stat(orig); !os.IsNotExist(err) {
		t.Fatal("original still in the folder")
	}
	fm, _ := protocol.ReadFolderMetadata(dir)
	if fm.Assets["beach.jxl"].Rating != 4 || len(fm.Assets["beach.jxl"].Tags) != 1 {
		t.Fatalf("metadata not moved: %+v", fm.Assets)
	}
	if _, err := os.Stat(tmp); !os.IsNotExist(err) {
		t.Fatal("temp file left behind")
	}

	// A tag added after compressing survives the undo.
	if err := cat.AddTag(0, "海边"); err != nil {
		t.Fatal(err)
	}
	if n, err := cat.RestoreFromTrash([]string{done[0].Trash.ID}); err != nil || n != 1 {
		t.Fatalf("undo: n=%d err=%v", n, err)
	}
	if len(cat.Assets) != 1 {
		t.Fatalf("want 1 asset after undo, got %d", len(cat.Assets))
	}
	a = cat.Assets[0]
	if a.Name != "beach.jpg" || a.Kind != protocol.KindJPG || a.Rating != 4 || len(a.Tags) != 2 || a.Width != 4000 {
		t.Fatalf("record after undo: %+v", a)
	}
	if b, _ := os.ReadFile(orig); string(b) != "original-jpeg-bytes" {
		t.Fatal("original not restored")
	}
	if _, err := os.Stat(filepath.Join(dir, "beach.jxl")); !os.IsNotExist(err) {
		t.Fatal("compressed copy not removed on undo")
	}
	entries, _ := os.ReadDir(protocol.TrashDir(root))
	if len(entries) != 1 || entries[0].Name() != protocol.TrashIndexFileName {
		t.Fatalf("trash should be empty, has %v", entries)
	}
}

func TestReplaceSkipsChangedOriginal(t *testing.T) {
	root := t.TempDir()
	orig := filepath.Join(root, "a.png")
	os.WriteFile(orig, []byte("v1"), 0o644)
	cat, _ := ScanDirectory(root)
	info, _ := os.Lstat(orig)
	os.WriteFile(orig, []byte("v2-changed"), 0o644)
	tmp := filepath.Join(root, ".picman-compress-2.tmp")
	os.WriteFile(tmp, []byte("x"), 0o644)
	done, skipped, err := cat.ReplaceWithCompressed([]Replacement{{ID: cat.Assets[0].ID, Info: info, TmpPath: tmp, Ext: ".webp"}})
	if err != nil || len(done) != 0 || len(skipped) != 1 {
		t.Fatalf("done=%v skipped=%v err=%v", done, skipped, err)
	}
	if _, err := os.Stat(tmp); !os.IsNotExist(err) {
		t.Fatal("temp file not removed")
	}
	if b, _ := os.ReadFile(orig); string(b) != "v2-changed" {
		t.Fatal("changed original touched")
	}
}
