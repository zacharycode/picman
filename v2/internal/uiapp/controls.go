package uiapp

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"slices"
	"strings"
)

func (a *AppState) resizer(label string, value *ui.Signal[float64], vertical, reverse bool) {
	var moving bool
	var hovering bool
	var start, base float64
	el := ui.Box().Label(label).Style(s.NoShrink(true))
	if vertical {
		el.Style(s.Width(s.Fill), s.Height(7), s.Cursor(s.CursorResizeRow))
	} else {
		el.Style(s.Width(5), s.Height(s.Fill), s.Cursor(s.CursorResizeColumn))
	}
	el.OnHover(func(in bool) {
		hovering = in
		el.Repaint()
	}).Draw(func(p *ui.Painter, r ui.Rect) {
		tok := a.tokens()
		lineCol := tok.Border
		if moving {
			lineCol = tok.Accent
		} else if hovering {
			lineCol = tok.BorderHi
		}
		if vertical {
			// Single crisp 1px horizontal hairline centered inside the 7px hit area
			p.Fill(ui.Rect{X: r.X, Y: r.Y + 3, W: r.W, H: 1}, lineCol, 0)
		} else {
			// Seamlessly blend left/right pane backgrounds into ONE single 1px vertical hairline
			leftBg, rightBg := tok.Sidebar, tok.Bg
			if reverse {
				leftBg, rightBg = tok.Bg, a.panelColor()
			}
			p.Fill(ui.Rect{X: r.X, Y: r.Y, W: 2, H: r.H}, leftBg, 0)
			p.Fill(ui.Rect{X: r.X + 2, Y: r.Y, W: 1, H: r.H}, lineCol, 0)
			p.Fill(ui.Rect{X: r.X + 3, Y: r.Y, W: r.W - 3, H: r.H}, rightBg, 0)
		}
	}).OnPointer(func(ev ui.PointerEvent) {
		z := float64(ev.Window.X)
		minV, maxV := 176., 340.
		if vertical {
			z = float64(ev.Window.Y)
			minV, maxV = 48., min(700, float64(a.ctx.Size().Peek().Height)-180)
		}
		if reverse {
			z = -z
		}
		switch ev.Kind {
		case ui.PointerPress:
			start, base, moving = z, value.Peek(), true
			el.Repaint()
		case ui.PointerMove:
			if moving {
				value.Set(max(minV, min(maxV, base+z-start)))
			}
		default:
			if moving {
				moving = false
				el.Repaint()
			}
		}
	})
}
func (a *AppState) destinations() []string {
	var out []string
	q := strings.ToLower(strings.TrimSpace(a.folderQuery.Get()))
	add := func(f string) {
		if strings.Contains(strings.ToLower(f), q) || (f == "/" && a.catalog != nil && strings.Contains(strings.ToLower(a.catalog.Name+"（库根）"), q)) {
			out = append(out, f)
		}
	}
	if a.activeModal.Peek() == ModalCollect {
		add("/Inbox")
	} else {
		add("/")
	}
	if a.catalog != nil {
		for _, f := range a.catalog.Folders {
			if f.Path != "/" && (f.Path != "/Inbox" || a.activeModal.Peek() != ModalCollect) {
				add(f.Path)
			}
		}
	}
	return out
}
func (a *AppState) stepFolder(d int) {
	paths := a.destinations()
	if len(paths) == 0 {
		return
	}
	i := slices.Index(paths, a.modalFolder.Peek())
	a.modalFolder.Set(paths[max(0, min(len(paths)-1, i+d))])
}
func (a *AppState) action(label, icon string, fn func()) ui.Element {
	tok := a.tokens()
	return ui.Row().Label(label).Style(s.Height(30), s.MinWidth(0), s.Padding(0, 6), s.Radius(5), s.BorderWidth(1), s.BorderColor(tok.BorderHi), s.Background(tok.Hover), s.Justify(s.Center), s.Align(s.Center), s.Gap(5), s.Cursor(s.CursorPointer), s.Hover(s.Background(tok.HoverStrong)), hoverFade).OnClick(fn).Children(func() {
		if icon != "" {
			RenderSymbol(icon, 13, tok.Text, "")
		}
		if label != "" {
			ui.Text(label).Style(s.FontSize(11.5), s.NoWrap(true), s.Ellipsis("…"))
		}
	})
}
func rule() {
	ui.Box().Style(s.Width(s.Fill), s.Height(1), s.NoShrink(true), s.Background(s.Palette.Border))
}

func (a *AppState) sizeSlider() {
	var pressed bool
	el := ui.Box().Label("缩略图大小").Style(s.Width(88), s.Height(20), s.Cursor(s.CursorPointer)).Draw(func(p *ui.Painter, r ui.Rect) {
		tok := a.tokens()
		p.Fill(ui.Rect{X: r.X, Y: r.Y + 9, W: r.W, H: 2}, tok.BorderHi, 1)
		x := float32((a.tileSize.Get()-90)/150) * (r.W - 13)
		p.Fill(ui.Rect{X: r.X + x, Y: r.Y + 3.5, W: 13, H: 13}, tok.Text, 6.5)
	}).OnPointer(func(e ui.PointerEvent) {
		if e.Kind == ui.PointerPress {
			pressed = true
		}
		if e.Kind == ui.PointerRelease {
			pressed = false
		}
		if pressed {
			a.tileSize.Set(float64(int(max(90, min(240, 90+2*(e.X-6.5))))))
		}
	})
	ui.Effect(func() { _ = a.tileSize.Get(); _ = a.themePref.Get(); el.Repaint() })
}
