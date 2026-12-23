package uiapp

import (
	"encoding/base64"
	"encoding/json"
	"image/color"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

type inlinePoster struct{}

func (inlinePoster) Post(fn func()) { fn() }

func bridgeCall(t *testing.T, h http.Handler, method, path, body string, hdr map[string]string) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(method, "http://127.0.0.1:41597"+path, strings.NewReader(body))
	req.Header.Set(bridgeHeader, "test")
	for k, v := range hdr {
		if v == "" {
			req.Header.Del(k)
		} else {
			req.Header.Set(k, v)
		}
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	out := map[string]any{}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func TestBridgeSaveMoveUndo(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := t.TempDir()
	// The user's own "inbox": on macOS the same directory as "Inbox".
	createTestPNG(t, filepath.Join(root, "inbox", "old.png"), 32, 32, color.RGBA{G: 200, A: 255})
	app := NewAppState(root)
	defer app.Close()
	tester := ui.NewTester(app.View, 1000, 700)
	defer tester.Close()
	app.bridgeCtx = inlinePoster{}
	app.bridgeSaved = map[string]string{}
	h := app.bridgeHandler()

	src := filepath.Join(t.TempDir(), "x.png")
	createTestPNG(t, src, 64, 48, color.RGBA{R: 200, A: 255})
	raw, _ := os.ReadFile(src)
	save, _ := json.Marshal(bridgeSaveReq{ImageURL: "https://cdn.example.com/p/cat.png?x=1", PageURL: "https://example.com/post", PageTitle: "Cats", Data: base64.StdEncoding.EncodeToString(raw)})

	// Web pages are refused: missing header, foreign origin, preflight, bad host.
	if code, _ := bridgeCall(t, h, "POST", "/v1/save", string(save), map[string]string{bridgeHeader: ""}); code != http.StatusForbidden {
		t.Fatalf("missing header: %d", code)
	}
	if code, _ := bridgeCall(t, h, "POST", "/v1/save", string(save), map[string]string{"Origin": "https://evil.example"}); code != http.StatusForbidden {
		t.Fatalf("web origin: %d", code)
	}
	if code, _ := bridgeCall(t, h, "OPTIONS", "/v1/save", "", nil); code != http.StatusForbidden {
		t.Fatalf("preflight: %d", code)
	}
	if len(app.catalog.Assets) != 1 {
		t.Fatal("refused request wrote a file")
	}

	// No folder chosen yet (the old "/Inbox" default does not count): the
	// extension is told to ask, and nothing is written.
	ext := map[string]string{"Origin": "chrome-extension://abc"}
	app.prefs.WebCollectFolder = "/Inbox"
	if code, got := bridgeCall(t, h, "POST", "/v1/save", string(save), ext); code != http.StatusPreconditionRequired {
		t.Fatalf("save without a chosen folder: %d %v", code, got)
	}
	if code, got := bridgeCall(t, h, "GET", "/v1/folders", "", ext); code != 200 || got["defaultFolder"] != "" {
		t.Fatalf("folders before choosing: %d %v", code, got)
	}
	// Choosing "Inbox" picks the user's own "inbox", spelled as on disk.
	if code, got := bridgeCall(t, h, "POST", "/v1/default", `{"folder":"Inbox"}`, ext); code != 200 || got["defaultFolder"] != "/inbox" {
		t.Fatalf("choose: %d %v", code, got)
	}
	code, got := bridgeCall(t, h, "POST", "/v1/save", string(save), ext)
	if code != 200 || got["folder"] != "/inbox" || got["name"] != "cat.png" || got["duplicate"] != false {
		t.Fatalf("save: %d %v", code, got)
	}
	id := got["id"].(string)
	if _, err := os.Stat(filepath.Join(root, "inbox", "cat.png")); err != nil {
		t.Fatal(err)
	}
	for _, f := range app.catalog.Folders {
		if f.Path == "/Inbox" {
			t.Fatal("a second Inbox folder is listed")
		}
	}
	if code, got := bridgeCall(t, h, "POST", "/v1/save", string(save), ext); code != 200 || got["duplicate"] != true {
		t.Fatalf("duplicate save: %d %v", code, got)
	}

	code, got = bridgeCall(t, h, "POST", "/v1/move", `{"id":"`+id+`","folder":"Refs/Cats"}`, ext)
	if code != 200 || got["folder"] != "/Refs/Cats" {
		t.Fatalf("move: %d %v", code, got)
	}
	moved := got["id"].(string)
	if code, _ := bridgeCall(t, h, "POST", "/v1/undo", `{"id":"`+id+`"}`, ext); code != http.StatusNotFound {
		t.Fatalf("stale id should be gone: %d", code)
	}
	if code, got := bridgeCall(t, h, "POST", "/v1/undo", `{"id":"`+moved+`"}`, ext); code != 200 {
		t.Fatalf("undo: %d %v", code, got)
	}
	if _, err := os.Stat(filepath.Join(root, "Refs", "Cats", "cat.png")); !os.IsNotExist(err) {
		t.Fatalf("undo left the file: %v", err)
	}
	if len(app.catalog.Assets) != 1 {
		t.Fatalf("undo left the asset: %+v", app.catalog.Assets)
	}

	// A chosen folder that is gone (Refs went with the undo) is no default.
	code, got = bridgeCall(t, h, "POST", "/v1/default", `{"folder":"Refs"}`, ext)
	if code != 200 || app.prefs.WebCollectFolder != "/Refs" {
		t.Fatalf("default: %d %v", code, got)
	}
	if code, got = bridgeCall(t, h, "GET", "/v1/folders", "", ext); code != 200 || got["defaultFolder"] != "" {
		t.Fatalf("folders: %d %v", code, got)
	}
	bridgeCall(t, h, "POST", "/v1/default", `{"folder":"INBOX"}`, ext)
	if code, got = bridgeCall(t, h, "GET", "/v1/folders", "", ext); code != 200 || got["defaultFolder"] != "/inbox" {
		t.Fatalf("folders: %d %v", code, got)
	}
}
