package uiapp

import (
	"fmt"
	"sync"
	"time"

	"picman/internal/darwin"
	"picman/internal/library"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Video durations, read once per file in the background for the grid's
// badges and the details panel. Keyed by path and modification time so an
// edited file is read again.

type videoMeta struct {
	mu      sync.Mutex
	dur     map[string]time.Duration
	pending map[string]bool
	sem     chan struct{}
}

func newVideoMeta() *videoMeta {
	return &videoMeta{dur: map[string]time.Duration{}, pending: map[string]bool{}, sem: make(chan struct{}, 2)}
}

func videoKey(a *library.AssetRecord) string {
	return fmt.Sprintf("%s|%d", a.SourcePath, a.ModifiedNS)
}

// duration returns a video's duration if known, asking for it otherwise;
// done runs on the UI thread once it is read.
func (m *videoMeta) duration(a *library.AssetRecord, post func(func()), done func()) (time.Duration, bool) {
	k := videoKey(a)
	m.mu.Lock()
	defer m.mu.Unlock()
	if d, ok := m.dur[k]; ok {
		return d, true
	}
	if m.pending[k] || post == nil {
		return 0, false
	}
	m.pending[k] = true
	path := a.SourcePath
	go func() {
		m.sem <- struct{}{}
		_, _, d, err := darwin.VideoInfo(path)
		<-m.sem
		m.mu.Lock()
		delete(m.pending, k)
		if err == nil {
			m.dur[k] = d
		} else {
			m.dur[k] = -1 // unreadable: don't ask again
		}
		m.mu.Unlock()
		if done != nil {
			post(done)
		}
	}()
	return 0, false
}

// formatDuration is m:ss, or h:mm:ss for an hour or more.
func formatDuration(d time.Duration) string {
	sec := int(d.Round(time.Second) / time.Second)
	if sec >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", sec/3600, sec/60%60, sec%60)
	}
	return fmt.Sprintf("%d:%02d", sec/60, sec%60)
}

// videoInfo holds the durations read so far, for the whole app;
// videoDurRev moves when one more is known.
var (
	videoInfo   = newVideoMeta()
	videoDurRev = ui.NewSignal[uint64](0)
)

// drawVideoBadge marks a video's tile: a play sign and, once read, its
// duration, in a dark pill at the bottom left, always shown.
func (g *GalleryState) drawVideoBadge(p *ui.Painter, asset *library.AssetRecord, img ui.Rect, style s.Attr) {
	var post func(func())
	if ctx := g.app.ctx; ctx != nil {
		post = ctx.Post
	}
	d, ok := videoInfo.duration(asset, post, func() {
		videoDurRev.Update(func(v uint64) uint64 { return v + 1 })
		if g.canvasEl != (ui.Element{}) {
			g.canvasEl.Repaint()
		}
	})
	label := ""
	if ok && d > 0 {
		label = formatDuration(d)
	}
	w := float32(18)
	var tl shapedText
	if label != "" && img.W >= 72 {
		tl = g.shapeCached(p, label, style, 80, shapeKindBadge)
		w += tl.width + 4
	}
	pill := ui.Rect{X: img.X + 6, Y: img.Y + img.H - 22, W: w, H: 16}
	p.Fill(pill, s.RGBA(0, 0, 0, .55), 8)
	p.Icon(icons["Play"], ui.Rect{X: pill.X + 5, Y: pill.Y + 3.5, W: 9, H: 9}, s.RGBA(255, 255, 255, .95))
	if label != "" && img.W >= 72 {
		tl.draw(p, pill.X+17, pill.Y+2, s.RGBA(255, 255, 255, .95))
	}
}
