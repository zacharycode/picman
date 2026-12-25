package uiapp

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"picman/internal/darwin"
	"picman/internal/protocol"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"rsc.io/qr"
)

// Between a phone and the Mac, over the Wi-Fi both are on, with nothing to
// install on the phone: the 手机互传 panel shows a QR code; the phone's
// camera opens a page Picman serves, where photos and videos are picked and
// sent into the library, and the images selected on the Mac are offered to
// save. The page lives while the panel is open, at an address with a
// random key. To a nearby iPhone, AirDrop sends the originals in one click.

const ModalPhone ActiveModal = "phone"

func init() {
	icons["Smartphone"] = annSVG(`<rect width="14" height="20" x="5" y="2" rx="2" ry="2"/><path d="M12 18h.01"/>`)
	icons["AirDrop"] = annSVG(`<path d="M4.9 19.1C1 15.2 1 8.8 4.9 4.9"/><path d="M7.8 16.2c-2.3-2.3-2.3-6.1 0-8.5"/><circle cx="12" cy="12" r="2"/><path d="M16.2 7.8c2.3 2.3 2.3 6.1 0 8.5"/><path d="M19.1 4.9C23 8.8 23 15.1 19.1 19"/>`)
}

type phoneFile struct{ name, path string }

type phoneLink struct {
	app *AppState

	mu     sync.Mutex
	srv    *http.Server
	token  string
	offer  []phoneFile
	folder string

	url      *ui.Signal[string]
	errMsg   *ui.Signal[string]
	received *ui.Signal[int]
	busy     *ui.Signal[int] // uploads under way
}

var phoneLinks = map[*AppState]*phoneLink{}

func (a *AppState) phone() *phoneLink {
	p := phoneLinks[a]
	if p == nil {
		p = &phoneLink{app: a, url: ui.NewSignal(""), errMsg: ui.NewSignal(""), received: ui.NewSignal(0), busy: ui.NewSignal(0)}
		phoneLinks[a] = p
	}
	return p
}

// OpenPhoneTransfer shows the panel; the images selected are offered to the
// phone.
func (a *AppState) OpenPhoneTransfer() {
	if a.catalog == nil {
		return
	}
	if a.lightbox.IsOpen() {
		a.lightbox.Close()
	}
	a.activeModal.Set(ModalPhone)
}

// AirDropSelected sends the originals selected by AirDrop.
func (a *AppState) AirDropSelected() {
	paths := a.SelectedFilePaths()
	if len(paths) == 0 {
		a.Toast("先选中要发送的图片")
		return
	}
	if err := darwin.AirDropFiles(paths); err != nil {
		a.ToastError("隔空投送", err)
	}
}

// lanIP is the Mac's address on its local network.
func lanIP() (net.IP, error) {
	ifs, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	var fallback net.IP
	for _, in := range ifs {
		if in.Flags&net.FlagUp == 0 || in.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := in.Addrs()
		for _, ad := range addrs {
			n, ok := ad.(*net.IPNet)
			if !ok || n.IP.To4() == nil || !n.IP.IsPrivate() {
				continue
			}
			// Wi-Fi and Ethernet (en*) before tunnels and bridges.
			if strings.HasPrefix(in.Name, "en") {
				return n.IP.To4(), nil
			}
			if fallback == nil {
				fallback = n.IP.To4()
			}
		}
	}
	if fallback != nil {
		return fallback, nil
	}
	return nil, errors.New("这台 Mac 没有连接局域网（Wi-Fi 或网线）")
}

// start serves the page; the selection at this moment is offered.
func (p *phoneLink) start() {
	a := p.app
	p.stop()
	var offer []phoneFile
	for _, path := range a.SelectedFilePaths() {
		if k, ok := protocol.KindFromExt(path); ok && k != protocol.KindPDF {
			offer = append(offer, phoneFile{filepath.Base(path), path})
		}
		if len(offer) == 200 {
			break
		}
	}
	folder := a.webFolder()
	if folder == "" {
		folder = "/Inbox"
	}
	ip, err := lanIP()
	if err != nil {
		p.errMsg.Set(err.Error())
		p.url.Set("")
		return
	}
	ln, err := net.Listen("tcp4", ip.String()+":0")
	if err != nil {
		p.errMsg.Set("无法开启传输：" + err.Error())
		p.url.Set("")
		return
	}
	var key [12]byte
	_, _ = rand.Read(key[:])
	token := hex.EncodeToString(key[:])
	mux := http.NewServeMux()
	mux.HandleFunc("/"+token+"/", p.serve)
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	p.mu.Lock()
	p.srv, p.token, p.offer, p.folder = srv, token, offer, folder
	p.mu.Unlock()
	go func() { _ = srv.Serve(ln) }()
	p.errMsg.Set("")
	p.received.Set(0)
	p.url.Set(fmt.Sprintf("http://%s/%s/", ln.Addr().String(), token))
}

func (p *phoneLink) stop() {
	p.mu.Lock()
	srv := p.srv
	p.srv, p.token, p.offer = nil, "", nil
	p.mu.Unlock()
	if srv != nil {
		_ = srv.Close()
	}
	p.url.Set("")
}

const maxPhoneUpload = 8 << 30

func (p *phoneLink) serve(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	token, offer, folder := p.token, p.offer, p.folder
	p.mu.Unlock()
	rest, ok := strings.CutPrefix(r.URL.Path, "/"+token+"/")
	if !ok || token == "" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	switch {
	case rest == "" && r.Method == http.MethodGet:
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, phonePage(offer))
	case strings.HasPrefix(rest, "f/") && r.Method == http.MethodGet:
		i, err := strconv.Atoi(strings.TrimPrefix(rest, "f/"))
		if err != nil || i < 0 || i >= len(offer) {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Disposition", "inline; filename*=UTF-8''"+url.PathEscape(offer[i].name))
		http.ServeFile(w, r, offer[i].path)
	case rest == "up" && r.Method == http.MethodPost:
		p.receive(w, r, folder)
	default:
		http.NotFound(w, r)
	}
}

// receive saves one file sent from the page into the library.
func (p *phoneLink) receive(w http.ResponseWriter, r *http.Request, folder string) {
	a := p.app
	name := filepath.Base(strings.TrimSpace(r.URL.Query().Get("name")))
	if name == "." || name == "/" || strings.HasPrefix(name, ".") {
		name = "phone-" + time.Now().Format("20060102-150405") + ".jpg"
	}
	if _, ok := protocol.KindFromExt(name); !ok {
		http.Error(w, "不支持的文件类型", http.StatusUnsupportedMediaType)
		return
	}
	dir, err := os.MkdirTemp("", "picman-phone-")
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	tmp := filepath.Join(dir, name)
	f, err := os.Create(tmp)
	if err == nil {
		_, err = io.Copy(f, http.MaxBytesReader(w, r.Body, maxPhoneUpload))
		err = errors.Join(err, f.Close())
	}
	if err != nil {
		os.RemoveAll(dir)
		http.Error(w, "接收失败", http.StatusBadRequest)
		return
	}
	done := make(chan error, 1)
	a.ctx.Post(func() {
		defer os.RemoveAll(dir)
		if a.catalog == nil {
			done <- errors.New("资源库未打开")
			return
		}
		added, err := a.catalog.CollectFiles([]string{tmp}, folder)
		if err == nil && added > 0 {
			a.saveCatalog(a.catalog)
			a.autoThumbnails()
			a.RecomputeFilter()
			a.libraryRev.Update(func(v uint64) uint64 { return v + 1 })
		}
		if err == nil {
			p.received.Update(func(n int) int { return n + 1 })
		}
		done <- err
	})
	if err := <-done; err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	_, _ = io.WriteString(w, "ok")
}

func phonePage(offer []phoneFile) string {
	var b strings.Builder
	b.WriteString(`<!doctype html><html lang="zh-CN"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1,viewport-fit=cover">
<title>传到 Picman</title>
<style>
:root{color-scheme:light dark;--a:#0a84ff}
body{font:16px -apple-system,system-ui,sans-serif;margin:0;padding:24px 18px 40px;background:Canvas;color:CanvasText}
h1{font-size:22px;margin:4px 0 18px}h2{font-size:15px;margin:30px 0 10px;opacity:.75}
label.pick{display:block;text-align:center;background:var(--a);color:#fff;border-radius:14px;padding:16px;font-weight:600;font-size:17px}
label.pick input{display:none}
#st{margin-top:14px;font-size:14px;opacity:.8;min-height:20px}
.bar{height:6px;border-radius:3px;background:rgba(127,127,127,.25);margin-top:8px;overflow:hidden}.bar i{display:block;height:100%;width:0;background:var(--a)}
.grid{display:grid;grid-template-columns:repeat(3,1fr);gap:6px}.grid a{display:block;aspect-ratio:1;border-radius:8px;overflow:hidden;background:rgba(127,127,127,.15)}
.grid img{width:100%;height:100%;object-fit:cover}.tip{font-size:13px;opacity:.6;margin-top:8px}
</style>
<h1>传到 Picman</h1>
<label class="pick"><input id="f" type="file" multiple accept="image/*,video/*">选择照片或视频</label>
<div id="st"></div><div class="bar"><i id="pb"></i></div>`)
	if len(offer) > 0 {
		fmt.Fprintf(&b, `<h2>电脑上选中的 %d 张</h2><div class="grid">`, len(offer))
		for i, f := range offer {
			fmt.Fprintf(&b, `<a href="f/%d" target="_blank"><img src="f/%d" loading="lazy" alt="%s"></a>`, i, i, html.EscapeString(f.name))
		}
		b.WriteString(`</div><p class="tip">打开后长按图片，即可存到手机相册。</p>`)
	}
	b.WriteString(`<script>
const f=document.getElementById('f'),st=document.getElementById('st'),pb=document.getElementById('pb');
function send(file){return new Promise((ok,no)=>{const x=new XMLHttpRequest();x.open('POST','up?name='+encodeURIComponent(file.name));
x.upload.onprogress=e=>{if(e.lengthComputable)pb.style.width=(100*e.loaded/e.total)+'%'};
x.onload=()=>x.status==200?ok():no(x.responseText||x.status);x.onerror=()=>no('网络中断');x.send(file)})}
f.onchange=async()=>{const fs=[...f.files];let n=0,bad=0;for(const file of fs){st.textContent='正在发送 '+(n+1)+' / '+fs.length+'：'+file.name;pb.style.width='0';
try{await send(file);n++}catch(e){bad++;n++}}
st.textContent='已传到 Picman：'+(fs.length-bad)+' 个'+(bad?'，失败 '+bad+' 个':'');pb.style.width='100%';f.value=''}
</script></html>`)
	return b.String()
}

// renderPhoneModal is the panel: the QR code to scan, and AirDrop.
func (a *AppState) renderPhoneModal() {
	p := a.phone()
	tok := a.tokens()
	p.start()
	ui.OnCleanup(p.stop)
	n := len(a.SelectedFilePaths())
	a.modalCard(420, func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
			ui.Text("手机互传").Style(s.FontSize(fsTitle), s.FontWeight(wSemibold))
			ui.Spacer()
			a.IconBtn("X", "", "关闭", nil, a.closeDialog).Style(s.Width(22), s.Height(22))
		})
		ui.Show(func() bool { return p.errMsg.Get() != "" }, func() {
			hint(p.errMsg.Get())
		})
		ui.Show(func() bool { return p.url.Get() != "" }, func() {
			code, err := qr.Encode(p.url.Peek(), qr.M)
			ui.Row().Style(s.Width(s.Fill), s.Gap(16), s.Align(s.Center)).Children(func() {
				ui.Box().Label("二维码").
					Style(s.Width(150), s.Height(150), s.NoShrink(true), s.Radius(rMD), s.Background(s.Hex("#FFFFFF"))).
					Draw(func(pt *ui.Painter, r ui.Rect) {
						if err != nil {
							return
						}
						quiet := 2
						n := code.Size + quiet*2
						m := r.W / float32(n)
						for y := 0; y < code.Size; y++ {
							for x := 0; x < code.Size; x++ {
								if code.Black(x, y) {
									pt.Fill(ui.Rect{X: r.X + float32(x+quiet)*m, Y: r.Y + float32(y+quiet)*m, W: m + 0.3, H: m + 0.3}, s.Hex("#000000"), 0)
								}
							}
						}
					})
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(6)).Children(func() {
					ui.Text("用手机相机扫码").Style(s.FontSize(fsLabel), s.FontWeight(wMedium))
					hint(fmt.Sprintf("在打开的网页里选择照片或视频，会传到「%s」。手机和电脑需连同一个 Wi-Fi。", strings.TrimPrefix(func() string {
						p.mu.Lock()
						defer p.mu.Unlock()
						return p.folder
					}(), "/")))
					if n > 0 {
						hint(fmt.Sprintf("电脑上选中的 %d 张也会出现在网页里，可存到手机。", n))
					}
					ui.Text(func() string {
						if c := p.received.Get(); c > 0 {
							return fmt.Sprintf("已收到 %d 个", c)
						}
						return ""
					}).Style(s.FontSize(fsBody), s.TextColor(tok.Accent))
				})
			})
		})
		line(func() {
			ui.Text("关闭此窗口后，扫码链接即失效。").Style(s.FontSize(fsMeta), s.TextColor(tok.Muted))
			ui.Spacer()
			if n > 0 {
				a.action(fmt.Sprintf("隔空投送 %d 张", n), "AirDrop", a.AirDropSelected)
			}
		})
	})
}
