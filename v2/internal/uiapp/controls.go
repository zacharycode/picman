package uiapp

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"slices"
	"strings"
	"time"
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
		if value == a.inspectorWidth {
			minV, maxV = MinInspectorW, MaxInspectorW
		}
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
	// Inbox leads the collect list, spelled as the library spells it on
	// disk ("/inbox"), so the folder is listed once.
	collect := a.activeModal.Peek() == ModalCollect
	inbox := "/Inbox"
	if a.catalog != nil {
		inbox = a.catalog.CanonicalFolder(inbox)
	}
	if collect {
		add(inbox)
	} else {
		add("/")
	}
	if a.catalog != nil {
		for _, f := range a.catalog.Folders {
			if f.Path != "/" && !(collect && strings.EqualFold(f.Path, inbox)) {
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
	// The secondary button of the design system: a raised face on cards and
	// bars, as macOS push buttons; the face is the surface, its edge a
	// hairline with a soft drop.
	face, edge := tok.Surface, tok.BorderHi
	if ui.Untrack(func() bool { return a.ctx != nil && a.ctx.Theme() != nil && a.ctx.Theme().Dark }) {
		face = tok.Surface2
	}
	return ui.Row().Label(label).Style(s.Height(hControl), s.MinWidth(0), s.NoShrink(true), s.Padding(0, sp2), s.Radius(rSM), s.BorderWidth(1), s.BorderColor(edge), s.Background(face),
		s.Shadow(s.BoxShadow{Y: 1, Blur: 2, Color: s.RGBA(0, 0, 0, 0.04)}),
		s.Justify(s.Center), s.Align(s.Center), s.Gap(5), s.Cursor(s.CursorPointer), s.Hover(s.Background(tok.Surface2)), s.Pressed(s.Background(tok.HoverStrong)), hoverFade).OnClick(fn).Children(func() {
		if icon != "" {
			RenderSymbol(icon, 13, tok.Text2, "")
		}
		if label != "" {
			ui.Text(label).Style(s.FontSize(fsBody), s.TextColor(tok.Text), s.SingleLine(true))
		}
	})
}
func rule() {
	ui.Box().Style(s.Width(s.Fill), s.Height(1), s.NoShrink(true), s.Background(s.Palette.Border))
}

// sizeSlider renders an Apple macOS-native precision density slider:
// thin 3px track with active fill, crisp white elevated knob with hairline ring,
// click-to-jump, smooth drag, and double-click to reset to default 150px.
func (a *AppState) sizeSlider() {
	var pressed bool
	var hovered bool
	var lastPress time.Time
	const (
		minSize  = 90.0
		maxSize  = 240.0
		defSize  = 150.0
		sliderW  = float32(92)
		knobIdle = float32(11.5)
		knobHot  = float32(12.5)
	)
	var el ui.Element
	el = ui.Box().
		Label("缩略图大小").
		Tooltip("拖动调节网格密度（双击重置）").
		Style(s.Width(sliderW), s.Height(20), s.Cursor(s.CursorPointer)).
		OnHover(func(in bool) {
			hovered = in
			el.Repaint()
		}).
		Draw(func(p *ui.Painter, r ui.Rect) {
			tok := a.tokens()
			dark := a.ctx != nil && a.ctx.Theme() != nil && a.ctx.Theme().Dark
			t := float32((a.tileSize.Get() - minSize) / (maxSize - minSize))
			if t < 0 {
				t = 0
			} else if t > 1 {
				t = 1
			}

			knobD := knobIdle
			if hovered || pressed {
				knobD = knobHot
			}
			halfK := knobD / 2
			trackL := r.X + 6
			trackW := r.W - 12
			trackY := r.Y + (r.H-3)/2
			knobCX := trackL + t*trackW

			// Base track rail
			railCol := s.RGBA(0, 0, 0, 0.11)
			if dark {
				railCol = s.RGBA(255, 255, 255, 0.14)
			}
			p.Fill(ui.Rect{X: trackL, Y: trackY, W: trackW, H: 3}, railCol, 1.5)

			// Active filled segment on left of knob
			fillCol := tok.Muted
			if pressed {
				fillCol = tok.Accent
			} else if hovered {
				fillCol = tok.Text2
			}
			if fillW := knobCX - trackL; fillW > 1 {
				p.Fill(ui.Rect{X: trackL, Y: trackY, W: fillW, H: 3}, fillCol, 1.5)
			}

			// Native macOS elevated white circular knob with soft drop shadow + crisp 1px ring
			knobRect := ui.Rect{X: knobCX - halfK, Y: r.Y + (r.H-knobD)/2, W: knobD, H: knobD}
			p.Fill(ui.Rect{X: knobRect.X, Y: knobRect.Y + 0.8, W: knobRect.W, H: knobRect.H}, s.RGBA(0, 0, 0, 0.14), halfK)
			ringCol := s.RGBA(0, 0, 0, 0.22)
			if pressed {
				ringCol = tok.Accent
			} else if dark {
				ringCol = s.RGBA(0, 0, 0, 0.40)
			}
			p.Fill(ui.Rect{X: knobRect.X - 0.75, Y: knobRect.Y - 0.75, W: knobRect.W + 1.5, H: knobRect.H + 1.5}, ringCol, halfK+0.75)
			knobFill := s.Hex("#FFFFFF")
			if dark {
				knobFill = s.Hex("#F2F2F7")
			}
			p.Fill(knobRect, knobFill, halfK)
		}).
		OnPointer(func(e ui.PointerEvent) {
			updateFromX := func(ex float32) {
				frac := float64((ex - 6) / (sliderW - 12))
				if frac < 0 {
					frac = 0
				} else if frac > 1 {
					frac = 1
				}
				val := float64(int(minSize + frac*(maxSize-minSize) + 0.5))
				a.tileSize.Set(val)
			}
			switch e.Kind {
			case ui.PointerPress:
				now := time.Now()
				if now.Sub(lastPress) < 320*time.Millisecond {
					a.tileSize.Set(defSize)
					a.ScheduleSavePrefs()
					lastPress = time.Time{}
					pressed = false
					el.Repaint()
					return
				}
				lastPress = now
				pressed = true
				updateFromX(e.X)
				el.Repaint()
			case ui.PointerMove:
				if pressed {
					updateFromX(e.X)
				}
			case ui.PointerRelease, ui.PointerCancel:
				if pressed {
					pressed = false
					a.ScheduleSavePrefs()
					el.Repaint()
				}
			}
		})
	ui.Effect(func() { _ = a.tileSize.Get(); _ = a.themePref.Get(); el.Repaint() })
}
