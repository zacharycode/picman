package uiapp

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"golang.org/x/net/html"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"picman/internal/darwin"
	"picman/internal/protocol"
	"slices"
	"strings"
	"time"
)

var collectFormats = []transfer.Format{transfer.FileList, transfer.PNG, transfer.HTML, transfer.URIList, transfer.Text}

const maxCollect = 64 << 20

func readPayload(d transfer.Data) (source, title string, data []byte) {
	data, _ = d.Read(transfer.PNG)
	raw, _ := d.Read(transfer.HTML)
	z := html.NewTokenizer(bytes.NewReader(raw))
	for {
		t := z.Next()
		if t == html.ErrorToken {
			break
		}
		if t != html.StartTagToken && t != html.SelfClosingTagToken {
			continue
		}
		item := z.Token()
		if item.Data != "img" {
			continue
		}
		for _, attr := range item.Attr {
			switch attr.Key {
			case "src":
				source = attr.Val
			case "alt":
				title = attr.Val
			}
		}
		if source != "" {
			break
		}
	}
	if source == "" {
	outer:
		for _, fmt := range []transfer.Format{transfer.URIList, transfer.Text} {
			text, _ := d.Read(fmt)
			for _, l := range strings.Split(string(text), "\n") {
				l = strings.TrimSpace(l)
				if strings.HasPrefix(l, "data:image/") {
					source = l
					break outer
				}
				u, e := url.Parse(l)
				if e != nil || u.Host == "" || u.Scheme != "http" && u.Scheme != "https" {
					continue
				}
				if _, ok := protocol.KindFromExt(u.Path); ok || fmt == transfer.URIList {
					source = l
					break outer
				}
			}
		}
	}
	if strings.HasPrefix(source, "data:image/") {
		if len(data) == 0 {
			if hdr, b, ok := strings.Cut(source, ","); ok && strings.HasSuffix(hdr, ";base64") && len(b) < maxCollect*2 {
				if v, e := base64.StdEncoding.DecodeString(b); e == nil {
					data = v
				}
			}
		}
		source = ""
	}
	if u, e := url.Parse(source); e != nil || u.Host == "" || u.Scheme != "https" && u.Scheme != "http" || u.User != nil {
		source = ""
	} else if title == "" {
		title = filepath.Base(u.Path)
	}
	return
}
func fetchImage(ctx context.Context, link string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return nil, err
	}
	if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
		return nil, errors.New("仅支持 HTTP 图片链接")
	}
	client := http.Client{Timeout: 18 * time.Second}
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, fmt.Errorf("HTTP %d", res.StatusCode)
	}
	return io.ReadAll(io.LimitReader(res.Body, maxCollect+1))
}
func verifyImage(data []byte, title string) (*ui.Bitmap, string, error) {
	if len(data) == 0 || len(data) > maxCollect {
		return nil, "", errors.New("图片为空或超过 64 MB")
	}
	kind := map[string]string{"image/png": ".png", "image/jpeg": ".jpg", "image/gif": ".gif", "image/webp": ".webp"}[http.DetectContentType(data)]
	if kind == "" && darwin.IsJXLData(data) {
		kind = ".jxl"
	}
	if kind == "" {
		if len(data) > 12 && (string(data[4:12]) == "ftypavif" || string(data[4:12]) == "ftypavis") {
			kind = ".avif"
		} else if bytes.Contains(data[:min(2048, len(data))], []byte("<svg")) {
			kind = ".svg"
		} else {
			return nil, "", errors.New("不支持的图片格式")
		}
	}
	title = strings.TrimSpace(filepath.Base(title))
	if _, ok := protocol.KindFromExt(title); ok {
		title = strings.TrimSuffix(title, filepath.Ext(title))
	}
	if title == "" || strings.HasPrefix(title, ".") || len(title) > 200 || strings.ContainsAny(title, "\\/\r\n\x00") {
		title = "clip-" + time.Now().Format("20060102-150405")
	}
	path, err := os.CreateTemp("", "picman-preview-*"+kind)
	if err != nil {
		return nil, "", err
	}
	defer os.Remove(path.Name())
	_, err = path.Write(data)
	if e := path.Close(); err == nil {
		err = e
	}
	if err != nil {
		return nil, "", err
	}
	img, err := darwin.DecodeThumbnail(path.Name(), 240)
	if err != nil {
		return nil, "", err
	}
	return ui.NewBitmap(img), title + kind, nil
}
func (a *AppState) acceptData(d transfer.Data) bool {
	if a.draggingOwn() {
		return false
	}
	if a.catalog == nil || a.activeModal.Peek() != ModalNone || !a.collector.Peek() {
		return false
	}
	if files, _ := d.Files(); len(files) > 0 {
		a.OpenCollectForFiles(files)
		return true
	}
	src, name, data := readPayload(d)
	if len(data) == 0 && src == "" {
		return false
	}
	a.collectDraft = CollectDraft{Title: name, SourceURL: src, ImageBytes: data}
	a.beginCollect()
	return true
}
func (a *AppState) beginCollect() {
	a.folderQuery.Set("")
	a.newFolder.Set("")
	dest := a.pasteFolder() // the folder on screen, else the last one used
	if dest == "" {
		dest = a.prefs.LastCollectFolder
	}
	if dest == "" {
		dest = "/Inbox"
	}
	if a.catalog != nil {
		dest = a.catalog.CanonicalFolder(dest)
	}
	a.modalFolder.Set(dest)
	a.collectBusy.Set(true)
	a.activeModal.Set(ModalCollect)
	draft, ctx := a.collectDraft, a.ctx
	if ctx == nil {
		a.collectBusy.Set(false)
		return
	}
	a.collectSeq++
	seq := a.collectSeq
	request, cancel := context.WithCancel(context.Background())
	a.collectCancel = cancel
	go func() {
		defer cancel()
		var err error
		if len(draft.FilePaths) > 0 {
			img, e := darwin.DecodeThumbnail(draft.FilePaths[0], 240)
			err = e
			if err == nil {
				draft.Preview = ui.NewBitmap(img)
			}
		} else {
			if len(draft.ImageBytes) == 0 {
				draft.ImageBytes, err = fetchImage(request, draft.SourceURL)
			}
			if err == nil {
				draft.Preview, draft.Title, err = verifyImage(draft.ImageBytes, draft.Title)
			}
		}
		ctx.Post(func() {
			if a.collectSeq != seq || a.activeModal.Peek() != ModalCollect {
				return
			}
			if err != nil {
				a.closeDialog()
				a.ToastError("读取图片", err)
				return
			}
			a.collectDraft = draft
			a.collectBusy.Set(false)
		})
	}()
}
func (a *AppState) openMove() {
	a.folderQuery.Set("")
	a.newFolder.Set("")
	a.modalFolder.Set("/")
	a.activeModal.Set(ModalMove)
}
func (a *AppState) confirmDestination() {
	if a.catalog == nil {
		return
	}
	dest := a.modalFolder.Peek()
	if strings.TrimSpace(a.folderQuery.Peek()) != "" && strings.TrimSpace(a.newFolder.Peek()) == "" {
		paths := a.destinations()
		if len(paths) == 0 {
			a.Toast("没有匹配的文件夹")
			return
		}
		if !slices.Contains(paths, dest) {
			dest = paths[0]
			a.modalFolder.Set(dest)
		}
	}
	if v := strings.Trim(strings.TrimSpace(a.newFolder.Peek()), "/"); v != "" {
		dest = "/" + v
	}
	if a.activeModal.Peek() == ModalCollect {
		if !a.collectBusy.Peek() {
			a.ConfirmCollect(dest)
		}
		return
	}
	if a.activeModal.Peek() != ModalMove {
		return
	}
	moved, err := a.catalog.MoveAssets(a.SelectedCatalogIndices(), dest)
	if err != nil {
		a.ToastError("移动", err)
		return
	}
	a.closeDialog()
	a.ClearSelection()
	a.RecomputeFilter()
	a.libraryRev.Update(func(v uint64) uint64 { return v + 1 })
	a.saveCatalog(a.catalog)
	a.autoThumbnails()
	a.Toast(fmt.Sprintf("已移动 %d 个素材到 %s", moved, dest))
}
func (a *AppState) destinationPanel(collect bool) {
	title, confirm := fmt.Sprintf("移动 %d 项到…", len(a.selectedSet)), "移动"
	if collect {
		title = "收藏图片到…"
		confirm = "确认收藏"
	}
	tok := a.tokens()
	a.modalCard(440, func() {
		line(func() {
			ui.Text(title).Style(s.FontSize(fsTitle), s.FontWeight(wSemibold))
			ui.Spacer()
			a.IconBtn("X", "", "关闭", nil, a.closeDialog)
		})
		if collect {
			ui.Dynamic(func() {
				if a.collectBusy.Get() {
					line(func() { ui.Spinner(); ui.Text("正在读取图片…") })
					return
				}
				draft := a.collectDraft
				line(func() {
					ui.Box().Style(s.Width(76), s.Height(68), s.NoShrink(true), s.Background(tok.Surface2)).Draw(func(p *ui.Painter, r ui.Rect) {
						if draft.Preview != nil {
							p.Image(draft.Preview, r, ui.Contain)
						}
					})
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(5)).Children(func() {
						ui.Text(draft.Title).Style(s.FontSize(fsLabel), s.SingleLine(true))
						if draft.SourceURL != "" {
							ui.Text(draft.SourceURL).Style(s.FontSize(fsMeta), s.TextColor(tok.Muted), s.SingleLine(true))
						}
					})
				})
			})
		}
		ui.TextInput(a.folderQuery).Placeholder("搜索文件夹").OnSubmit(a.confirmDestination).Label("筛选目标文件夹").Style(s.Width(s.Fill), s.Height(30))
		ui.ScrollView().Style(s.Width(s.Fill), s.Height(188), s.Radius(rSM), s.BorderWidth(1), s.BorderColor(tok.Border)).Children(func() {
			ui.Column().Style(s.Width(s.Fill)).Children(func() {
				ui.Dynamic(func() {
					options := a.destinations()
					if len(options) == 0 {
						hint("没有匹配的文件夹")
					}
					for _, path := range options {
						label := strings.TrimPrefix(path, "/")
						if path == "/" {
							label = a.catalog.Name + "（库根）"
						}
						ui.Row().Label("目标 "+path).Style(s.Width(s.Fill), s.Height(31), s.Align(s.Center), s.Padding(0, 10), s.Gap(8), s.Cursor(s.CursorPointer), s.Background(func() s.Color {
							if a.modalFolder.Get() == path {
								return tok.AccentBg
							}
							return s.Color{}
						}), s.Hover(s.Background(tok.HoverStrong))).OnPointer(func(e ui.PointerEvent) {
							if e.Kind == ui.PointerPress {
								a.newFolder.Set("")
								a.modalFolder.Set(path)
								if e.Clicks >= 2 {
									a.confirmDestination()
								}
							}
						}).Children(func() {
							RenderSymbol("folder", 14, tok.Text2, "")
							ui.Text(label).Style(s.FontSize(fsBody), s.SingleLine(true))
						})
					}
				})
			})
		})
		line(func() {
			RenderSymbol("FolderPlus", 14, tok.Text2, "")
			ui.TextInput(a.newFolder).Placeholder("新建文件夹，也可输入多级路径").OnSubmit(a.confirmDestination).Label("新建目标文件夹").Style(s.Grow(1), s.Height(30))
		})
		line(func() {
			ui.Text(func() string {
				if dir := strings.TrimSpace(a.newFolder.Get()); dir != "" {
					return "新建 " + dir
				}
				return a.modalFolder.Get()
			}).Style(s.Grow(1), s.FontSize(fsBody), s.TextColor(tok.Text2), s.SingleLine(true))
			a.action("取消", "", a.closeDialog)
			ui.PrimaryButton(confirm).Disabled(func() bool { return collect && a.collectBusy.Get() }).OnClick(a.confirmDestination)
		})
	})
}
