package library

import (
	"os"
	"testing"

	"picman/internal/protocol"
)

func textTestAssets() []AssetRecord {
	return []AssetRecord{
		{Name: "poster.jpg", NameLower: "poster.jpg", RelativePath: "Ads/poster.jpg", Folder: "/Ads", FolderLower: "/ads", Kind: protocol.KindJPG, Bytes: 100, ModifiedNS: 10},
		{Name: "menu.png", NameLower: "menu.png", RelativePath: "menu.png", Folder: "/", FolderLower: "/", Kind: protocol.KindPNG, Bytes: 200, ModifiedNS: 30},
		{Name: "logo.svg", NameLower: "logo.svg", RelativePath: "logo.svg", Folder: "/", FolderLower: "/", Kind: protocol.KindSVG, Bytes: 300, ModifiedNS: 20},
	}
}

func TestTextIndexPlanSearchAndPersist(t *testing.T) {
	root := t.TempDir()
	assets := textTestAssets()
	x := LoadTextIndex(root)

	todo, total := x.Plan(assets)
	if total != 2 || len(todo) != 2 {
		t.Fatalf("Plan = %d todo of %d, want 2 of 2 (SVG skipped)", len(todo), total)
	}
	if todo[0].Rel != "menu.png" {
		t.Fatalf("Plan should put the newest file first, got %q", todo[0].Rel)
	}

	x.Put("Ads/poster.jpg", 100, 10, "年终 特惠\nSummer Sale 50%", false)
	x.Put("menu.png", 200, 30, "", false)

	cat := &Catalog{Assets: assets}
	search := func(q string) int {
		return len(cat.Filter(FilterQuery{Query: q, Text: x}, nil))
	}
	if n := search("年终特惠"); n != 1 {
		t.Fatalf("a phrase OCR split with a space should match, got %d", n)
	}
	if n := search("summer"); n != 1 {
		t.Fatalf("case-insensitive English should match, got %d", n)
	}
	if n := search("sale 年终"); n != 1 {
		t.Fatalf("every word must match somewhere, got %d", n)
	}
	if n := len(cat.Filter(FilterQuery{Query: "年终特惠"}, nil)); n != 0 {
		t.Fatalf("without the index, image text must not match, got %d", n)
	}
	if done, withText, total := x.Counts(assets); done != 2 || withText != 1 || total != 2 {
		t.Fatalf("Counts = %d/%d/%d, want 2 done, 1 with text, 2 total", done, withText, total)
	}

	if err := x.Save(); err != nil {
		t.Fatal(err)
	}
	y := LoadTextIndex(root)
	if txt, ok := y.Text(&assets[0]); !ok || txt != "年终 特惠\nSummer Sale 50%" {
		t.Fatalf("reloaded text = %q, %v", txt, ok)
	}

	// A changed file no longer matches its old text and is read again.
	assets[0].ModifiedNS = 11
	if _, ok := y.Text(&assets[0]); ok {
		t.Fatal("a modified file must not keep its old text")
	}
	if todo, _ := y.Plan(assets); len(todo) != 1 || todo[0].Rel != "Ads/poster.jpg" {
		t.Fatalf("Plan after a change = %+v", todo)
	}
}

func TestTextIndexCarriesTextAcrossMoves(t *testing.T) {
	root := t.TempDir()
	assets := textTestAssets()
	x := LoadTextIndex(root)
	x.Put("Ads/poster.jpg", 100, 10, "年终特惠", false)
	x.Put("menu.png", 200, 30, "", false)

	assets[0].RelativePath = "Archive/poster.jpg"
	assets[0].Folder = "/Archive"
	todo, _ := x.Plan(assets)
	if len(todo) != 0 {
		t.Fatalf("a moved file should keep its text, still to read: %+v", todo)
	}
	if txt, ok := x.Text(&assets[0]); !ok || txt != "年终特惠" {
		t.Fatalf("moved file text = %q, %v", txt, ok)
	}
	if x.Size() != 2 {
		t.Fatalf("stale entries should be dropped, index holds %d", x.Size())
	}
}

func TestTextIndexDiscardsOtherEngine(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(protocol.CacheDir(root), 0o755); err != nil {
		t.Fatal(err)
	}
	stale := `{"version":1,"engine":"something-older"}` + "\n" + `{"path":"menu.png","bytes":200,"mtimeNs":30,"text":"old"}` + "\n"
	if err := os.WriteFile(TextIndexPath(root), []byte(stale), 0o644); err != nil {
		t.Fatal(err)
	}
	x := LoadTextIndex(root)
	if x.Size() != 0 {
		t.Fatalf("results of another recognizer must be discarded, got %d", x.Size())
	}
	if err := x.Save(); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(TextIndexPath(root))
	if string(b) != `{"version":1,"engine":"`+TextIndexEngine+`"}`+"\n" {
		t.Fatalf("rewritten index = %q", b)
	}
}
