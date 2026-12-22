package library

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"picman/internal/protocol"
)

func sharedTestAssets() []AssetRecord {
	assets := textTestAssets()
	for i := range assets {
		assets[i].ModifiedNS = int64(1_700_000_000+i)*1e9 + 123
		assets[i].ModifiedUnix = 1_700_000_000 + int64(i)
		assets[i].Width, assets[i].Height = 1200, 800
	}
	assets[0].Palette = []protocol.ColorSwatch{{R: 255, G: 16, B: 0, Share: 0.6666}}
	return assets
}

func TestSharedIndexWritesOnlyChangedShards(t *testing.T) {
	root := t.TempDir()
	assets := sharedTestAssets()
	x := LoadTextIndex(root)
	x.Put("Ads/poster.jpg", assets[0].Bytes, assets[0].ModifiedNS, "年终特惠", false)

	n, err := WriteSharedIndex(root, "mac-one", assets, x)
	if err != nil || n == 0 {
		t.Fatalf("first write = %d, %v", n, err)
	}
	if n, err = WriteSharedIndex(root, "mac-one", assets, x); err != nil || n != 0 {
		t.Fatalf("an unchanged library must not touch any file, wrote %d, %v", n, err)
	}
	x.Put("menu.png", assets[1].Bytes, assets[1].ModifiedNS, "宫保鸡丁", false)
	if n, _ = WriteSharedIndex(root, "mac-one", assets, x); n != 1 {
		t.Fatalf("one more image read should rewrite one shard, wrote %d", n)
	}
	files, _ := filepath.Glob(filepath.Join(SharedIndexDir(root), "mac-one", "*.jsonl"))
	var all strings.Builder
	for _, f := range files {
		b, _ := os.ReadFile(f)
		all.Write(b)
	}
	for _, want := range []string{`"text":"年终特惠"`, `"text":"宫保鸡丁"`, `"hex":"FF1000","share":0.67`, `"w":1200`} {
		if !strings.Contains(all.String(), want) {
			t.Fatalf("shared index misses %s in\n%s", want, all.String())
		}
	}
	if _, err := WriteSharedIndex(root, "mac-one", nil, x); err != nil {
		t.Fatal(err)
	}
	if left, _ := filepath.Glob(filepath.Join(SharedIndexDir(root), "mac-one", "*.jsonl")); len(left) != 0 {
		t.Fatalf("shards of removed images must go, left %v", left)
	}
}

func TestImportSharedTextFromAnotherMac(t *testing.T) {
	root := t.TempDir()
	assets := sharedTestAssets()
	one := LoadTextIndex(root)
	one.Put("Ads/poster.jpg", assets[0].Bytes, assets[0].ModifiedNS, "年终特惠", false)
	one.Put("menu.png", assets[1].Bytes, assets[1].ModifiedNS, "宫保鸡丁", false)
	if _, err := WriteSharedIndex(root, "mac-one", assets, one); err != nil {
		t.Fatal(err)
	}

	// On the other Mac Dropbox restored whole-second times, and menu.png was edited since.
	assets[0].ModifiedNS = assets[0].ModifiedUnix * 1e9
	assets[1].Bytes++
	two := &TextIndex{root: root, entries: map[string]*textEntry{}}
	if n := ImportSharedText(two, "mac-one", assets); n != 0 {
		t.Fatalf("a Mac must not import its own index, took %d", n)
	}
	if n := ImportSharedText(two, "mac-two", assets); n != 1 {
		t.Fatalf("imported %d, want 1", n)
	}
	if txt, ok := two.Text(&assets[0]); !ok || txt != "年终特惠" {
		t.Fatalf("imported text = %q, %v", txt, ok)
	}
	if _, ok := two.Text(&assets[1]); ok {
		t.Fatal("text of an edited image must not be imported")
	}
}
