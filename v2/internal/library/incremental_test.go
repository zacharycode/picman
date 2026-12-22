package library

import (
	"os"
	"path/filepath"
	"testing"

	"picman/internal/protocol"
)

func writeFile(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("\x89PNG\r\n\x1a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestIncrementalReconcile(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "A", "a1.png"))
	writeFile(t, filepath.Join(root, "A", "a2.png"))
	writeFile(t, filepath.Join(root, "B", "C", "c1.png"))
	cat, err := ScanDirectory(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(cat.Assets) != 3 {
		t.Fatalf("expected 3 assets, got %d", len(cat.Assets))
	}
	reconcile := func(folders ...string) (bool, []string) {
		return cat.ApplyFolderScan(ScanFolders(cat.Root, folders, cat.KnownFolders()))
	}

	// Picman's own metadata write must not count as a change.
	idx := cat.FindIndexByID("A/a1.png")
	if err := cat.AddTag(idx, "logo"); err != nil {
		t.Fatal(err)
	}
	if changed, _ := reconcile("/A"); changed {
		t.Fatalf("own sidecar write was treated as an external change")
	}

	// An external metadata edit is picked up without touching file content.
	fm, _ := protocol.ReadFolderMetadata(filepath.Join(root, "A"))
	e := fm.Assets["a2.png"]
	e.Favorite = true
	e.Rating = 4
	fm.Assets["a2.png"] = e
	if err := protocol.WriteFolderMetadata(filepath.Join(root, "A"), fm); err != nil {
		t.Fatal(err)
	}
	changed, content := reconcile("/A")
	a2 := cat.Assets[cat.FindIndexByID("A/a2.png")]
	if !changed || len(content) != 0 || !a2.Favorite || a2.Rating != 4 {
		t.Fatalf("external meta edit: changed=%v content=%v fav=%v rating=%d", changed, content, a2.Favorite, a2.Rating)
	}

	// New file in a known folder.
	writeFile(t, filepath.Join(root, "A", "a3.png"))
	if changed, _ := reconcile("/A"); !changed || cat.FindIndexByID("A/a3.png") < 0 {
		t.Fatalf("new file not picked up")
	}

	// A new subtree appears under B.
	writeFile(t, filepath.Join(root, "B", "D", "E", "e1.png"))
	if changed, _ := reconcile("/B"); !changed || cat.FindIndexByID("B/D/E/e1.png") < 0 {
		t.Fatalf("new subtree not picked up")
	}
	if !cat.KnownFolders()["/B/D/E"] {
		t.Fatalf("new folders not registered")
	}

	// A subtree disappears.
	if err := os.RemoveAll(filepath.Join(root, "B", "C")); err != nil {
		t.Fatal(err)
	}
	changed, content = reconcile("/B")
	if !changed || cat.FindIndexByID("B/C/c1.png") >= 0 || cat.KnownFolders()["/B/C"] {
		t.Fatalf("removed subtree still present")
	}
	if len(content) != 1 || content[0] != "B/C/c1.png" {
		t.Fatalf("expected removed asset reported, got %v", content)
	}

	// The incremental result matches a full rescan.
	full, err := ScanDirectory(root)
	if err != nil {
		t.Fatal(err)
	}
	if !cat.SameContent(full) {
		t.Fatalf("incremental catalog differs from a full scan")
	}
	// Byte-identical re-scan is a no-op.
	if changed, _ := reconcile("/A", "/B", "/B/D", "/B/D/E"); changed {
		t.Fatalf("unchanged folders reported a change")
	}
}

func TestSortedOrderReuse(t *testing.T) {
	root := t.TempDir()
	for _, n := range []string{"b.png", "a10.png", "a2.png"} {
		writeFile(t, filepath.Join(root, n))
	}
	cat, _ := ScanDirectory(root)
	order, sorted := cat.SortedOrder(nil, SortName, false)
	if !sorted || cat.Assets[order[0]].Name != "a2.png" || cat.Assets[order[1]].Name != "a10.png" {
		t.Fatalf("unexpected natural order")
	}
	if _, resorted := cat.SortedOrder(order, SortName, false); resorted {
		t.Fatalf("a still-sorted order must be reused")
	}
	got := cat.FilterOrdered(FilterQuery{Query: "a"}, order, nil)
	if len(got) != 2 || cat.Assets[got[0]].Name != "a2.png" {
		t.Fatalf("FilterOrdered must keep the sort order, got %v", got)
	}
}
