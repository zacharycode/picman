package extension

import (
	"archive/zip"
	"io"
	"testing"
)

func TestSaveZip(t *testing.T) {
	dir := t.TempDir()
	first, err := SaveZip(dir)
	if err != nil {
		t.Fatal(err)
	}
	second, err := SaveZip(dir)
	if err != nil {
		t.Fatal(err)
	}
	if first == second {
		t.Fatal("second download replaced the first")
	}
	if Version() == "" {
		t.Fatal("no version in manifest")
	}
	r, err := zip.OpenReader(first)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	root := "Picman-浏览器插件-" + Version() + "/"
	for _, name := range []string{"manifest.json", "background.js", "content.js", "popup.html", "popup.js", "icons/icon128.png"} {
		f, err := r.Open(root + name)
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(f)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
		want, _ := files.ReadFile("chrome/" + name)
		if string(got) != string(want) {
			t.Fatalf("%s differs from the bundled file", name)
		}
	}
}
