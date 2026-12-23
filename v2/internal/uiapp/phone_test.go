package uiapp

import (
	"bytes"
	"image/color"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// TestPhoneTransfer: the panel serves a page at the address its QR code
// holds; a file sent from it lands in the library, and the images selected
// on the Mac are there to save. Closing the panel ends the address.
func TestPhoneTransfer(t *testing.T) {
	if _, err := lanIP(); err != nil {
		t.Skip(err)
	}
	t.Setenv("HOME", t.TempDir())
	root := t.TempDir()
	createTestPNG(t, filepath.Join(root, "mac.png"), 50, 40, color.RGBA{200, 0, 0, 255})
	a := NewAppState(root)
	defer a.Close()
	// The extension is written into HOME in the background at start.
	defer func() { _, _ = a.ensureExtension() }()
	v := ui.NewTester(a.View, 1280, 820)
	defer v.Close()
	v.Advance(100 * time.Millisecond)
	a.closeDialog()
	for i := 0; i < 40 && (a.catalog == nil || len(a.visibleIdx) == 0); i++ {
		v.Advance(50 * time.Millisecond)
		time.Sleep(10 * time.Millisecond)
	}
	a.SelectSingle(0)
	if err := v.Click("手机互传"); err != nil {
		t.Fatal(err)
	}
	v.Advance(50 * time.Millisecond)
	p := a.phone()
	u := p.url.Peek()
	if u == "" {
		t.Fatalf("no address: %s", p.errMsg.Peek())
	}
	if _, ok := v.Find("二维码"); !ok {
		t.Fatal("no QR code")
	}
	capturePage(t, v, "phone-panel")

	page := get(t, u)
	if !strings.Contains(page, "传到 Picman") || !strings.Contains(page, `src="f/0"`) {
		t.Fatalf("page: %.200s", page)
	}
	orig, _ := os.ReadFile(filepath.Join(root, "mac.png"))
	if got := get(t, u+"f/0"); got != string(orig) {
		t.Fatal("offered image is not the original")
	}
	if resp, err := http.Get(strings.Replace(u, p.token, "wrongkey", 1)); err == nil {
		resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("wrong key: %d", resp.StatusCode)
		}
	}

	// A photo sent from the phone; the request waits for the UI thread.
	photo := filepath.Join(t.TempDir(), "IMG_0001.png")
	createTestPNG(t, photo, 64, 48, color.RGBA{0, 0, 200, 255})
	body, _ := os.ReadFile(photo)
	done := make(chan string, 1)
	go func() {
		resp, err := http.Post(u+"up?name=IMG_0001.png", "application/octet-stream", bytes.NewReader(body))
		if err != nil {
			done <- err.Error()
			return
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		done <- string(b)
	}()
	var res string
	for res == "" {
		select {
		case res = <-done:
		default:
			v.Advance(20 * time.Millisecond)
			time.Sleep(10 * time.Millisecond)
		}
	}
	if res != "ok" {
		t.Fatalf("upload: %s", res)
	}
	v.Advance(50 * time.Millisecond)
	if _, err := os.Stat(filepath.Join(root, "Inbox", "IMG_0001.png")); err != nil {
		t.Fatalf("not in the library: %v", err)
	}
	if p.received.Peek() != 1 {
		t.Fatalf("received %d", p.received.Peek())
	}
	resp, err := http.Post(u+"up?name=evil.sh", "application/octet-stream", strings.NewReader("x"))
	if err == nil {
		resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			t.Fatal("took a file that is not an image or video")
		}
	}

	a.closeDialog()
	v.Advance(50 * time.Millisecond)
	if _, err := http.Get(u); err == nil {
		t.Fatal("the address still answers after closing")
	}
}

func get(t *testing.T, u string) string {
	t.Helper()
	resp, err := http.Get(u)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return string(b)
}
