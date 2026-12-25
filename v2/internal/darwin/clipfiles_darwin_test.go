//go:build darwin

package darwin

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/ebitengine/purego/objc"
)

// Finder's Copy leaves one public.file-url per file; ReadClipboardFiles must
// give their paths back. A private pasteboard leaves the user's clipboard alone.
func TestReadClipboardFilesLikeFinder(t *testing.T) {
	if err := loadPasteboard(); err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	var want []string
	for _, n := range []string{"a.png", "b c.jpg"} {
		p := filepath.Join(dir, n)
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		real, _ := filepath.EvalSymlinks(p)
		want = append(want, real)
	}
	pool := pbState.poolPush()
	defer pbState.poolPop(pool)
	private := objc.Send[objc.ID](objc.ID(pbState.clsNSPasteboard), objc.RegisterName("pasteboardWithUniqueName"))
	defer private.Send(objc.RegisterName("releaseGlobally"))

	private.Send(pbState.selClearContents)
	urls := objc.ID(pbState.clsNSArray).Send(objc.RegisterName("array"))
	for _, p := range want {
		u := objc.ID(pbState.clsNSURL).Send(pbState.selFileURLWithPath, makeNSString(p))
		// Finder writes file reference URLs.
		if ref := u.Send(objc.RegisterName("fileReferenceURL")); ref != 0 {
			u = ref
		}
		urls = urls.Send(objc.RegisterName("arrayByAddingObject:"), u)
	}
	private.Send(pbState.selWriteObjects, urls)

	got := pasteboardFiles(private)
	for i := range got {
		got[i], _ = filepath.EvalSymlinks(got[i])
	}
	if !slices.Equal(got, want) {
		t.Fatalf("files %q, want %q (types %q)", got, want, pasteboardTypes(private))
	}
	if !slices.Contains(pasteboardTypes(private), "public.file-url") {
		t.Fatalf("types %q lack public.file-url", pasteboardTypes(private))
	}
}
