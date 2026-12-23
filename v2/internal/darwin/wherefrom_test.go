package darwin

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func TestStringsPlistRoundTrip(t *testing.T) {
	long := "https://example.com/" + strings.Repeat("a", 300)
	in := []string{"https://img.example.com/a.png", "https://example.com/文章?x=1", long}
	got, err := decodeStringsPlist(encodeStringsPlist(in))
	if err != nil || !reflect.DeepEqual(got, in) {
		t.Fatalf("round trip: %v %v", got, err)
	}
	if _, err := decodeStringsPlist([]byte("bplist00 too short")); err == nil {
		t.Fatal("short input decoded")
	}
	if got := SourceURLs("data:image/png;base64,xx", " https://a.com/x ", "https://a.com/x", "", "blob:https://a.com/1"); !reflect.DeepEqual(got, []string{"https://a.com/x"}) {
		t.Fatalf("SourceURLs: %v", got)
	}
}

// TestWhereFromsOnFile: the attribute is what macOS reads as kMDItemWhereFroms,
// and a copy carries it.
func TestWhereFromsOnFile(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS only")
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "a.png")
	if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	urls := []string{"https://img.example.com/a.png", "https://example.com/文章"}
	if err := SetWhereFroms(p, urls...); err != nil {
		t.Fatal(err)
	}
	if got := WhereFroms(p); !reflect.DeepEqual(got, urls) {
		t.Fatalf("WhereFroms: %v", got)
	}
	// macOS's own reader of property lists agrees.
	cmd := exec.Command("sh", "-c", `xattr -px "$1" "$2" | xxd -r -p | plutil -convert json -o - -`, "sh", whereFromsAttr, p)
	if out, err := cmd.Output(); err == nil {
		if !strings.Contains(string(out), "img.example.com") || !strings.Contains(string(out), "\u6587\u7ae0") && !strings.Contains(string(out), `\u6587`) {
			t.Fatalf("plutil read %s", out)
		}
	}
	q := filepath.Join(dir, "b.png")
	_ = os.WriteFile(q, []byte("x"), 0o644)
	if err := CopyWhereFroms(p, q); err != nil {
		t.Fatal(err)
	}
	if got := WhereFroms(q); !reflect.DeepEqual(got, urls) {
		t.Fatalf("copied: %v", got)
	}
	r := filepath.Join(dir, "c.png")
	_ = os.WriteFile(r, []byte("x"), 0o644)
	if err := CopyWhereFroms(r, q); err != nil {
		t.Fatalf("copy from a file without one: %v", err)
	}
}

// TestPlistMatchesBrowsers: the bytes are those Chrome writes for a download.
func TestPlistMatchesBrowsers(t *testing.T) {
	const chrome = "62706c6973743030a201025f101f68747470733a2f2f796f7365692e6170702f6d61632f596f7365692e646d675f101568747470733a2f2f796f7365692e6170702f676574080b2d0000000000000101000000000000000300000000000000000000000000000045"
	if got := fmt.Sprintf("%x", encodeStringsPlist([]string{"https://yosei.app/mac/Yosei.dmg", "https://yosei.app/get"})); got != chrome {
		t.Fatalf("got %s", got)
	}
}
