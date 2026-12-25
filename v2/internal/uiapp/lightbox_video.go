package uiapp

import (
	"time"

	"picman/internal/library"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/video"
)

// Videos in the viewer: the stage draws the video's poster as it does an
// image (opening from the grid, stepping, the cross-fade), and once it has
// landed a player plays the video in the same place, with a control bar.

var (
	iconVolume = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M11 4.702a.705.705 0 0 0-1.203-.498L6.413 7.587A1.4 1.4 0 0 1 5.416 8H3a1 1 0 0 0-1 1v6a1 1 0 0 0 1 1h2.416a1.4 1.4 0 0 1 .997.413l3.383 3.384A.705.705 0 0 0 11 19.298z"/><path d="M16 9a5 5 0 0 1 0 6"/><path d="M19.364 18.364a9 9 0 0 0 0-12.728"/></svg>`))
	iconMuted  = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M11 4.702a.705.705 0 0 0-1.203-.498L6.413 7.587A1.4 1.4 0 0 1 5.416 8H3a1 1 0 0 0-1 1v6a1 1 0 0 0 1 1h2.416a1.4 1.4 0 0 1 .997.413l3.383 3.384A.705.705 0 0 0 11 19.298z"/><line x1="22" x2="16" y1="9" y2="15"/><line x1="16" x2="22" y1="9" y2="15"/></svg>`))
)

// videoBarH is the height of the player's control bar.
const videoBarH = 34

// lbVideoState is the viewer's player: one at a time, for the video shown.
type lbVideoState struct {
	path    string
	player  *ui.VideoPlayer
	cur     *ui.Signal[*ui.VideoPlayer]
	playing *ui.Signal[bool]
	muted   *ui.Signal[bool]
	seeking bool
	// trackX and trackW are where the seek track is drawn, in its box.
	trackX, trackW float32
}

var lbVid = &lbVideoState{
	cur:     ui.NewSignal[*ui.VideoPlayer](nil),
	playing: ui.NewSignal(false),
	muted:   ui.NewSignal(false),
}

// currentAsset is the asset the viewer shows, if any.
func (l *LightboxState) currentAsset() *library.AssetRecord {
	pos := l.visPos.Peek()
	if l.app.catalog == nil || pos < 0 || pos >= len(l.app.visibleIdx) {
		return nil
	}
	i := l.app.visibleIdx[pos]
	if i < 0 || i >= len(l.app.catalog.Assets) {
		return nil
	}
	return &l.app.catalog.Assets[i]
}

// currentIsVideo reports whether the viewer shows a video.
func (l *LightboxState) currentIsVideo() bool {
	a := l.currentAsset()
	return a != nil && a.Kind.IsVideo()
}

// syncVideo opens a player for the video shown, closing any other.
func (l *LightboxState) syncVideo() {
	v := lbVid
	var want string
	if l.open.Peek() {
		if a := l.currentAsset(); a != nil && a.Kind.IsVideo() {
			want = a.SourcePath
		}
	}
	if want == v.path {
		return
	}
	if v.player != nil {
		v.player.Close()
		v.player = nil
	}
	v.path = want
	if want != "" {
		if p, err := video.Open(want); err == nil {
			p.SetLoop(true)
			p.SetMuted(v.muted.Peek())
			p.Play()
			v.player = p
		}
	}
	v.cur.Set(v.player)
	v.playing.Set(v.player != nil)
}

// ToggleVideoPlay plays or pauses the video shown; false when none is.
func (l *LightboxState) ToggleVideoPlay() bool {
	p := lbVid.player
	if p == nil || !l.open.Peek() {
		return false
	}
	if p.Playing() {
		p.Pause()
	} else {
		p.Play()
	}
	lbVid.playing.Set(p.Playing())
	return true
}

// renderVideo is the player over the stage, where the stage draws the
// poster: the same box (the stage's padding) and the same fit.
func (l *LightboxState) renderVideo() {
	ui.Effect(func() {
		_ = l.open.Get()
		_ = l.visPos.Get()
		_ = l.app.filterRev.Get()
		l.syncVideo()
	})
	ui.OnCleanup(func() {
		if lbVid.player != nil {
			lbVid.player.Close()
			lbVid.player = nil
		}
		lbVid.path = ""
		lbVid.cur.Set(nil)
		lbVid.playing.Set(false)
	})
	ui.Show(func() bool {
		p := lbVid.cur.Get()
		if p == nil || !l.open.Get() {
			return false
		}
		t := float32(1)
		if l.prog != nil {
			t = l.prog.Get()
		}
		return t >= 0.999
	}, func() {
		p := lbVid.cur.Peek()
		ui.Column().
			Style(s.Position(s.Absolute), s.Top(22), s.Left(62), s.Right(62), s.Bottom(72)).
			Children(func() {
				ui.Video(p).Fit(ui.Contain).
					Label("视频").
					Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Cursor(s.CursorPointer)).
					OnClick(func() { l.ToggleVideoPlay() })
				l.renderVideoBar(p)
			})
	})
}

// renderVideoBar is the control bar under the video: play/pause, time,
// a track to seek on, and sound.
func (l *LightboxState) renderVideoBar(p *ui.VideoPlayer) {
	a := l.app
	tok := a.tokens()
	dark := l.isDarkStudio()
	fg := s.RGBA(30, 30, 34, .9)
	track := s.RGBA(0, 0, 0, .12)
	if dark {
		fg = s.RGBA(240, 240, 244, .92)
		track = s.RGBA(255, 255, 255, .18)
	}
	ui.Row().
		Style(s.Width(s.Fill), s.Height(videoBarH), s.NoShrink(true), s.Padding(0, 4), s.Gap(8), s.Align(s.Center)).
		Children(func() {
			btn := ui.Box().Label("播放或暂停").Tooltip("播放或暂停（空格）").
				Style(s.Width(28), s.Height(28), s.NoShrink(true), s.Radius(rXS), s.Cursor(s.CursorPointer), s.Hover(s.Background(tok.Hover))).
				Draw(func(pt *ui.Painter, r ui.Rect) {
					ic := icons["Play"]
					if lbVid.playing.Peek() {
						ic = icons["Pause"]
					}
					pt.Icon(ic, ui.Rect{X: r.X + 7, Y: r.Y + 7, W: 14, H: 14}, fg)
				}).
				OnClick(func() { l.ToggleVideoPlay() })
			ui.Effect(func() { _ = lbVid.playing.Get(); btn.Repaint() })
			ui.Box().Label("视频进度").
				Style(s.Grow(1), s.Height(28), s.Cursor(s.CursorPointer)).
				Draw(func(pt *ui.Painter, r ui.Rect) {
					pos, dur := p.Position(), p.Duration()
					label := formatDuration(pos)
					if dur > 0 {
						label += " / " + formatDuration(dur)
					}
					lay := pt.ShapeText(label, s.Of(s.FontSize(fsMeta), s.FontFeatures("tnum")), 160)
					lw := max(lay.Width, 78)
					pt.Text(lay, r.X, r.Y+r.H/2-8, fg)
					tr := ui.Rect{X: r.X + lw + 12, Y: r.Y + r.H/2 - 2, W: max(0, r.W-lw-12), H: 4}
					lbVid.trackX, lbVid.trackW = lw+12, tr.W
					pt.Fill(tr, track, 2)
					if dur > 0 {
						f := min(1, max(0, float32(pos)/float32(dur)))
						pt.Fill(ui.Rect{X: tr.X, Y: tr.Y, W: tr.W * f, H: tr.H}, tok.Accent, 2)
						pt.Fill(ui.Rect{X: tr.X + tr.W*f - 5, Y: tr.Y - 3, W: 10, H: 10}, s.RGBA(255, 255, 255, 1), 5)
					}
					if p.Playing() || lbVid.seeking {
						pt.AnimationFrameRate(30)
					}
				}).
				OnPointer(func(ev ui.PointerEvent) {
					seek := func(x float32) {
						if lbVid.trackW <= 0 {
							return
						}
						f := min(1, max(0, (x-lbVid.trackX)/lbVid.trackW))
						p.Seek(time.Duration(float64(p.Duration()) * float64(f)))
					}
					switch ev.Kind {
					case ui.PointerPress:
						lbVid.seeking = true
						seek(ev.X)
					case ui.PointerMove:
						if lbVid.seeking {
							seek(ev.X)
						}
					case ui.PointerRelease, ui.PointerCancel:
						lbVid.seeking = false
					}
				})
			mute := ui.Box().Label("静音").Tooltip("静音").
				Style(s.Width(28), s.Height(28), s.NoShrink(true), s.Radius(rXS), s.Cursor(s.CursorPointer), s.Hover(s.Background(tok.Hover))).
				Draw(func(pt *ui.Painter, r ui.Rect) {
					ic := iconVolume
					if lbVid.muted.Peek() {
						ic = iconMuted
					}
					pt.Icon(ic, ui.Rect{X: r.X + 7, Y: r.Y + 7, W: 14, H: 14}, fg)
				}).
				OnClick(func() {
					m := !lbVid.muted.Peek()
					lbVid.muted.Set(m)
					p.SetMuted(m)
				})
			ui.Effect(func() { _ = lbVid.muted.Get(); mute.Repaint() })
		})
}
