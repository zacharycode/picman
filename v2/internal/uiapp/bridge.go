package uiapp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"picman/extension"
	"picman/internal/darwin"
	"picman/internal/library"
)

// The browser extension talks to Picman over this loopback-only HTTP API.
//
// Web pages cannot use it: every request must carry the X-Picman-Client
// header, which forces a CORS preflight that the server always refuses, and
// any http(s) Origin is rejected outright. The Host check stops DNS-rebinding.
const (
	bridgePort   = 41597
	bridgeHeader = "X-Picman-Client"
	maxBridgeReq = maxCollect*4/3 + 64<<10
)

type bridgeState struct {
	bridgeOnce sync.Once
	bridgeCtx  uiPoster
	bridgeErr  error
	// IDs saved through the bridge in this session, keyed by library root.
	// Only these may be moved or discarded by the extension.
	bridgeSaved map[string]string
}

type uiPoster interface{ Post(func()) }

type bridgeSaveReq struct {
	ImageURL  string `json:"imageUrl"`
	PageURL   string `json:"pageUrl"`
	PageTitle string `json:"pageTitle"`
	Filename  string `json:"filename"`
	Data      string `json:"data"` // base64 image bytes fetched by the extension
	Folder    string `json:"folder"`
}

type bridgeAsset struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Folder    string `json:"folder"`
	Duplicate bool   `json:"duplicate"`
}

type bridgeFolder struct {
	Path  string `json:"path"`
	Name  string `json:"name"`
	Count int    `json:"count"`
}

func (a *AppState) startBridge() {
	a.bridgeOnce.Do(func() {
		if a.ctx == nil {
			return
		}
		a.bridgeCtx = a.ctx
		a.bridgeSaved = map[string]string{}
		ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", bridgePort))
		if err != nil {
			a.bridgeErr = err
			log.Printf("picman: browser bridge unavailable: %v", err)
			return
		}
		srv := &http.Server{Handler: a.bridgeHandler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 60 * time.Second, WriteTimeout: 60 * time.Second}
		go func() { _ = srv.Serve(ln) }()
	})
}

func (a *AppState) bridgeHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/status", a.bridgeStatus)
	mux.HandleFunc("GET /v1/folders", a.bridgeFolders)
	mux.HandleFunc("POST /v1/default", a.bridgeSetDefault)
	mux.HandleFunc("POST /v1/save", a.bridgeSave)
	mux.HandleFunc("POST /v1/move", a.bridgeMove)
	mux.HandleFunc("POST /v1/undo", a.bridgeUndo)
	return bridgeGuard(mux)
}

func bridgeGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, _ := net.SplitHostPort(r.Host)
		origin := r.Header.Get("Origin")
		switch {
		case host != "127.0.0.1" && host != "localhost":
			bridgeFail(w, http.StatusForbidden, errors.New("bad host"))
		case r.Method == http.MethodOptions, r.Header.Get(bridgeHeader) == "":
			bridgeFail(w, http.StatusForbidden, errors.New("not allowed"))
		case origin != "" && !strings.HasPrefix(origin, "chrome-extension://") && !strings.HasPrefix(origin, "moz-extension://") && !strings.HasPrefix(origin, "safari-web-extension://"):
			bridgeFail(w, http.StatusForbidden, errors.New("not allowed"))
		default:
			r.Body = http.MaxBytesReader(w, r.Body, maxBridgeReq)
			next.ServeHTTP(w, r)
		}
	})
}

func bridgeFail(w http.ResponseWriter, code int, err error) {
	bridgeJSON(w, code, map[string]string{"error": err.Error()})
}

func bridgeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// onUI runs fn on the UI thread, where the catalog lives, and waits for it.
func (a *AppState) onUI(ctx context.Context, fn func() (any, error)) (any, error) {
	type result struct {
		v   any
		err error
	}
	ch := make(chan result, 1)
	a.bridgeCtx.Post(func() {
		v, err := fn()
		ch <- result{v, err}
	})
	select {
	case r := <-ch:
		return r.v, r.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (a *AppState) bridgeReply(w http.ResponseWriter, r *http.Request, fn func() (any, error)) {
	v, err := a.onUI(r.Context(), fn)
	if err != nil {
		code := http.StatusBadRequest
		var ce codedErr
		if errors.As(err, &ce) {
			code = ce.code
		}
		bridgeFail(w, code, err)
		return
	}
	bridgeJSON(w, http.StatusOK, v)
}

type codedErr struct {
	code int
	msg  string
}

func (e codedErr) Error() string { return e.msg }

var (
	errNoLibrary = codedErr{http.StatusConflict, "Picman 还没有打开资源库"}
	errDisabled  = codedErr{http.StatusConflict, "Picman 的图片采集已关闭"}
	errGone      = codedErr{http.StatusNotFound, "这张图片已不在资源库中"}

	// errNeedFolder: no save folder chosen yet; the extension asks for one.
	errNeedFolder = codedErr{http.StatusPreconditionRequired, "请先选择插件保存到哪个文件夹"}
)

// webFolder is the folder the extension saves to: the one the user chose,
// spelled as on disk, while it is still in the library; "" when none is
// chosen (or it is gone), and the extension then asks.
func (a *AppState) webFolder() string {
	f := a.prefs.WebCollectFolder
	if f == "" || !a.prefs.WebCollectChosen || a.catalog == nil {
		return ""
	}
	f = a.catalog.CanonicalFolder(f)
	for _, n := range a.catalog.Folders {
		if n.Path == f {
			return f
		}
	}
	return ""
}

// setWebFolder remembers the extension's save folder.
func (a *AppState) setWebFolder(f string) string {
	if a.catalog != nil {
		f = a.catalog.CanonicalFolder(f)
	}
	a.prefs.WebCollectFolder = f
	a.prefs.WebCollectChosen = true
	a.ScheduleSavePrefs()
	return f
}

func (a *AppState) bridgeStatus(w http.ResponseWriter, r *http.Request) {
	a.bridgeReply(w, r, func() (any, error) {
		out := map[string]any{"app": "picman", "api": 1, "enabled": a.collector.Peek(), "defaultFolder": a.webFolder()}
		if a.catalog != nil {
			out["library"] = a.catalog.Name
		}
		return out, nil
	})
}

func (a *AppState) bridgeFolders(w http.ResponseWriter, r *http.Request) {
	a.bridgeReply(w, r, func() (any, error) {
		if a.catalog == nil {
			return nil, errNoLibrary
		}
		folders := []bridgeFolder{{Path: "/", Name: a.catalog.Name + "（库根）"}}
		for _, f := range a.catalog.Folders {
			if f.Path == "/" {
				folders[0].Count = f.Count
				continue
			}
			folders = append(folders, bridgeFolder{Path: f.Path, Name: f.Name, Count: f.Count})
		}
		return map[string]any{"folders": folders, "defaultFolder": a.webFolder()}, nil
	})
}

func cleanFolder(f string) string {
	f = strings.TrimSpace(f)
	if f == "" {
		return ""
	}
	return path.Clean("/" + strings.Trim(f, "/"))
}

func (a *AppState) bridgeSetDefault(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Folder string `json:"folder"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || cleanFolder(req.Folder) == "" {
		bridgeFail(w, http.StatusBadRequest, errors.New("缺少文件夹"))
		return
	}
	a.bridgeReply(w, r, func() (any, error) {
		return map[string]string{"defaultFolder": a.setWebFolder(cleanFolder(req.Folder))}, nil
	})
}

func (a *AppState) bridgeSave(w http.ResponseWriter, r *http.Request) {
	var req bridgeSaveReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		bridgeFail(w, http.StatusBadRequest, errors.New("请求格式错误"))
		return
	}
	data, err := bridgeImageBytes(r.Context(), req)
	if err != nil {
		bridgeFail(w, http.StatusBadGateway, fmt.Errorf("下载图片失败：%w", err))
		return
	}
	name := req.Filename
	if name == "" {
		if u, e := url.Parse(req.ImageURL); e == nil {
			name = path.Base(u.Path)
		}
	}
	_, name, err = verifyImage(data, name)
	if err != nil {
		bridgeFail(w, http.StatusUnsupportedMediaType, err)
		return
	}
	src := library.WebSource{ImageURL: httpURL(req.ImageURL), PageURL: httpURL(req.PageURL), PageTitle: strings.TrimSpace(req.PageTitle)}
	if len(src.PageTitle) > 300 {
		src.PageTitle = src.PageTitle[:300]
	}
	a.bridgeReply(w, r, func() (any, error) {
		if a.catalog == nil {
			return nil, errNoLibrary
		}
		if !a.collector.Peek() {
			return nil, errDisabled
		}
		folder := cleanFolder(req.Folder)
		if folder == "" {
			folder = a.webFolder()
		}
		if folder == "" {
			return nil, errNeedFolder
		}
		idx, created, err := a.catalog.CollectWebImage(data, name, folder, src)
		if err != nil {
			return nil, err
		}
		asset := a.catalog.Assets[idx]
		if created {
			a.bridgeSaved[a.catalog.Root+"\x00"+asset.ID] = asset.ID
			a.libraryChanged()
			a.statusMsg.Set("已从浏览器采集到 " + asset.Folder)
		}
		return bridgeAsset{ID: asset.ID, Name: asset.Name, Folder: asset.Folder, Duplicate: !created}, nil
	})
}

func httpURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || u.User != nil || u.Scheme != "http" && u.Scheme != "https" {
		return ""
	}
	return u.String()
}

// bridgeImageBytes prefers the bytes the extension already fetched with the
// page's cookies; otherwise Picman downloads the URL itself with the page as
// referer, which gets past most hotlink protection.
func bridgeImageBytes(ctx context.Context, req bridgeSaveReq) ([]byte, error) {
	if req.Data != "" {
		return base64.StdEncoding.DecodeString(req.Data)
	}
	if strings.HasPrefix(req.ImageURL, "data:image/") {
		hdr, b, ok := strings.Cut(req.ImageURL, ",")
		if !ok || !strings.HasSuffix(hdr, ";base64") {
			return nil, errors.New("不支持的 data URL")
		}
		return base64.StdEncoding.DecodeString(b)
	}
	link := httpURL(req.ImageURL)
	if link == "" {
		return nil, errors.New("没有可下载的图片地址")
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	hr, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return nil, err
	}
	hr.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Safari/605.1.15")
	hr.Header.Set("Accept", "image/avif,image/webp,image/png,image/svg+xml,image/*;q=0.8,*/*;q=0.5")
	if ref := httpURL(req.PageURL); ref != "" {
		hr.Header.Set("Referer", ref)
	}
	res, err := http.DefaultClient.Do(hr)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", res.StatusCode)
	}
	return io.ReadAll(io.LimitReader(res.Body, maxCollect+1))
}

// bridgeAssetIndex finds an asset the bridge saved in this session.
func (a *AppState) bridgeAssetIndex(id string) (int, string, error) {
	if a.catalog == nil {
		return -1, "", errNoLibrary
	}
	key := a.catalog.Root + "\x00" + id
	cur, ok := a.bridgeSaved[key]
	if !ok {
		return -1, "", errGone
	}
	idx := a.catalog.FindIndexByID(cur)
	if idx < 0 {
		delete(a.bridgeSaved, key)
		return -1, "", errGone
	}
	return idx, key, nil
}

func (a *AppState) bridgeMove(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID     string `json:"id"`
		Folder string `json:"folder"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.ID == "" || cleanFolder(req.Folder) == "" {
		bridgeFail(w, http.StatusBadRequest, errors.New("请求格式错误"))
		return
	}
	a.bridgeReply(w, r, func() (any, error) {
		idx, key, err := a.bridgeAssetIndex(req.ID)
		if err != nil {
			return nil, err
		}
		if _, err := a.catalog.MoveAssets([]int{idx}, cleanFolder(req.Folder)); err != nil {
			return nil, err
		}
		asset := a.catalog.Assets[idx]
		delete(a.bridgeSaved, key)
		a.bridgeSaved[a.catalog.Root+"\x00"+asset.ID] = asset.ID
		a.libraryChanged()
		a.statusMsg.Set("已移到 " + asset.Folder)
		return bridgeAsset{ID: asset.ID, Name: asset.Name, Folder: asset.Folder}, nil
	})
}

func (a *AppState) bridgeUndo(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.ID == "" {
		bridgeFail(w, http.StatusBadRequest, errors.New("请求格式错误"))
		return
	}
	a.bridgeReply(w, r, func() (any, error) {
		idx, key, err := a.bridgeAssetIndex(req.ID)
		if err != nil {
			return nil, err
		}
		if err := a.catalog.DiscardAsset(idx); err != nil {
			return nil, err
		}
		delete(a.bridgeSaved, key)
		a.ClearSelection()
		a.libraryChanged()
		a.statusMsg.Set("已撤销浏览器采集")
		return map[string]bool{"ok": true}, nil
	})
}

// libraryChanged refreshes views and persists the catalog after a write.
func (a *AppState) libraryChanged() {
	a.saveCatalog(a.catalog)
	a.autoThumbnails()
	a.RecomputeFilter()
	a.libraryRev.Update(func(v uint64) uint64 { return v + 1 })
}

// webFolderUnset is shown in settings while no save folder is chosen.
const webFolderUnset = "未选择（首次保存时询问）"

func (a *AppState) webFolderOptions() []string {
	out := []string{}
	if a.webFolder() == "" {
		out = append(out, webFolderUnset)
	}
	add := func(p string) {
		if !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	add("/")
	if a.catalog != nil {
		for _, f := range a.catalog.Folders {
			add(f.Path)
		}
	}
	return out
}

func (a *AppState) bridgeStatusText() string {
	if a.bridgeErr != nil {
		return fmt.Sprintf("无法监听 127.0.0.1:%d，扩展连不上 Picman：%v", bridgePort, a.bridgeErr)
	}
	return "导出后在 Chrome 打开 chrome://extensions，开启「开发者模式」，点「加载已解压的扩展程序」并选择导出的文件夹"
}

// exportExtension writes the bundled extension next to the app settings, so
// the unpacked extension Chrome loads survives app updates, and shows it.
func (a *AppState) exportExtension() {
	dir := filepath.Join(filepath.Dir(a.settingsPath), "BrowserExtension")
	if a.settingsPath == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, "Library", "Application Support", "app.picman.desktop", "BrowserExtension")
	}
	out, err := extension.WriteChrome(dir)
	if err != nil {
		a.ToastError("导出扩展", err)
		return
	}
	_ = darwin.RevealInFinder(out)
	if a.ctx != nil {
		a.ctx.Toast("扩展已导出到 " + out)
	}
}
