package uiapp

import (
	"errors"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"strings"

	"picman/internal/darwin"
	"picman/internal/protocol"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Annotation: in the viewer, E (or the pen in the top bar) opens an editor
// over the image to draw rectangles, ellipses, arrows, lines by hand and
// text on it, and to pixelate or blur parts of it. Saving writes a new
// image beside the original, which is never changed.
//
// What is drawn is kept in the image's own proportions (0..1 of its width
// and height; sizes as a share of its longer side), so the screen shows it
// on a preview and the saved file draws it again on the full image.

type annTool int

const (
	annRect annTool = iota
	annEllipse
	annArrow
	annPen
	annText
	annMosaic
	annBlur
)

type annOp struct {
	tool           annTool
	x0, y0, x1, y1 float32      // corners or ends, in the image's proportions
	pts            [][2]float32 // annPen
	color          s.Color
	width          float32 // stroke, as a share of the longer side
	text           string
	size           float32 // text size, as a share of the longer side
}

func (op *annOp) effect() bool { return op.tool == annMosaic || op.tool == annBlur }

var (
	annColors  = []s.Color{s.Hex("#FF3B30"), s.Hex("#FF9500"), s.Hex("#FFCC00"), s.Hex("#34C759"), s.Hex("#0A84FF"), s.Hex("#FFFFFF"), s.Hex("#1C1C1E")}
	annStrokes = []float32{0.0035, 0.006, 0.010}
	annSizes   = []float32{0.026, 0.038, 0.055}
)

func annSVG(body string) *ui.SVG {
	return ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">` + body + `</svg>`))
}

func init() {
	icons["PenLine"] = annSVG(`<path d="M13 21h8"/><path d="M21.174 6.812a1 1 0 0 0-3.986-3.987L3.842 16.174a2 2 0 0 0-.5.83l-1.321 4.352a.5.5 0 0 0 .623.622l4.353-1.32a2 2 0 0 0 .83-.497z"/>`)
	icons["annRect"] = annSVG(`<rect width="18" height="16" x="3" y="4" rx="2"/>`)
	icons["annEllipse"] = annSVG(`<circle cx="12" cy="12" r="9"/>`)
	icons["annArrow"] = annSVG(`<path d="M7 7h10v10"/><path d="M7 17 17 7"/>`)
	icons["annPen"] = annSVG(`<path d="M21.174 6.812a1 1 0 0 0-3.986-3.987L3.842 16.174a2 2 0 0 0-.5.83l-1.321 4.352a.5.5 0 0 0 .623.622l4.353-1.32a2 2 0 0 0 .83-.497z"/><path d="m15 5 4 4"/>`)
	icons["annMosaic"] = annSVG(`<rect width="18" height="18" x="3" y="3" rx="2"/><path d="M3 9h18"/><path d="M3 15h18"/><path d="M9 3v18"/><path d="M15 3v18"/>`)
	icons["annBlur"] = annSVG(`<path d="M12 22a7 7 0 0 0 7-7c0-2-1-3.9-3-5.5s-3.5-4-4-6.5c-.5 2.5-2 4.9-4 6.5C6 11.1 5 13 5 15a7 7 0 0 0 7 7z"/>`)
	icons["Undo"] = annSVG(`<path d="M9 14 4 9l5-5"/><path d="M4 9h10.5a5.5 5.5 0 0 1 5.5 5.5a5.5 5.5 0 0 1-5.5 5.5H11"/>`)
}

// canAnnotate reports whether the editor takes an asset: still pictures.
func canAnnotate(k protocol.AssetKind) bool {
	switch k {
	case protocol.KindSVG, protocol.KindPDF, protocol.KindGIF:
		return false
	}
	return !k.IsVideo()
}

// annotator is the editor's state: one at a time, for the image shown.
type annotator struct {
	app    *AppState
	active *ui.Signal[bool]
	rev    *ui.Signal[uint64] // moves as the drawing changes

	path, name, folder string
	base, view         *image.RGBA // the preview, and it with the effects
	bmp                *ui.Bitmap
	ops                []annOp
	drag               *annOp
	imgRect            ui.Rect // the image, in the canvas's box

	tool   *ui.Signal[annTool]
	color  *ui.Signal[int]
	stroke *ui.Signal[int]

	editing   *ui.Signal[bool]
	draft     *ui.Signal[string]
	textAt    [2]float32
	textInput ui.Element

	saving *ui.Signal[bool]
	canvas ui.Element
}

func newAnnotator(a *AppState) *annotator {
	return &annotator{
		app:     a,
		active:  ui.NewSignal(false),
		rev:     ui.NewSignal[uint64](0),
		tool:    ui.NewSignal(annRect),
		color:   ui.NewSignal(0),
		stroke:  ui.NewSignal(1),
		editing: ui.NewSignal(false),
		draft:   ui.NewSignal(""),
		saving:  ui.NewSignal(false),
	}
}

var annots = map[*AppState]*annotator{}

func (a *AppState) annot() *annotator {
	an := annots[a]
	if an == nil {
		an = newAnnotator(a)
		annots[a] = an
	}
	return an
}

func (an *annotator) touch() {
	an.rev.Update(func(v uint64) uint64 { return v + 1 })
	if an.canvas != (ui.Element{}) {
		an.canvas.Repaint()
	}
}

// Open starts the editor on the image the viewer shows.
func (l *LightboxState) OpenAnnotate() {
	as := l.currentAsset()
	if as == nil || !canAnnotate(as.Kind) || !l.open.Peek() {
		return
	}
	an := l.app.annot()
	if an.active.Peek() {
		return
	}
	img, err := darwin.DecodeThumbnail(as.SourcePath, 2400)
	if err != nil || img == nil {
		l.app.ToastError("标注", errors.Join(errors.New("读不出这张图片"), err))
		return
	}
	an.path, an.name, an.folder = as.SourcePath, as.Name, as.Folder
	an.base = img
	an.view = cloneRGBA(img)
	an.bmp = ui.NewBitmap(an.view)
	an.ops = nil
	an.drag = nil
	an.editing.Set(false)
	an.draft.Set("")
	an.saving.Set(false)
	an.active.Set(true)
	an.touch()
}

// Close leaves the editor; what was drawn and not saved is dropped.
func (an *annotator) Close() {
	an.active.Set(false)
	an.editing.Set(false)
	an.ops, an.drag, an.base, an.view, an.bmp = nil, nil, nil, nil, nil
}

func (an *annotator) Undo() {
	if an.editing.Peek() {
		an.editing.Set(false)
		return
	}
	if len(an.ops) == 0 {
		return
	}
	last := an.ops[len(an.ops)-1]
	an.ops = an.ops[:len(an.ops)-1]
	if last.effect() {
		an.reapply()
	}
	an.touch()
}

func (an *annotator) add(op annOp) {
	an.ops = append(an.ops, op)
	if op.effect() {
		an.reapply()
	}
	an.touch()
}

// reapply draws the preview anew with the pixelating and blurring.
func (an *annotator) reapply() {
	if an.base == nil {
		return
	}
	v := cloneRGBA(an.base)
	applyAnnEffects(v, an.ops)
	an.view = v
	an.bmp.Update(v)
}

// commitText puts the text being typed on the image.
func (an *annotator) commitText() {
	if !an.editing.Peek() {
		return
	}
	t := strings.TrimSpace(an.draft.Peek())
	an.editing.Set(false)
	if t == "" {
		return
	}
	an.add(annOp{tool: annText, x0: an.textAt[0], y0: an.textAt[1], color: annColors[an.color.Peek()], size: annSizes[an.stroke.Peek()], text: t})
}

// norm turns a point in the canvas's box into the image's proportions.
func (an *annotator) norm(x, y float32) (float32, float32) {
	r := an.imgRect
	if r.W <= 0 || r.H <= 0 {
		return 0, 0
	}
	return min(1, max(0, (x-r.X)/r.W)), min(1, max(0, (y-r.Y)/r.H))
}

func (an *annotator) pointer(ev ui.PointerEvent) {
	if an.saving.Peek() || ev.Button != 0 {
		return
	}
	nx, ny := an.norm(ev.X, ev.Y)
	switch ev.Kind {
	case ui.PointerPress:
		tool := an.tool.Peek()
		if tool == annText {
			an.commitText()
			an.textAt = [2]float32{nx, ny}
			an.draft.Set("")
			an.editing.Set(true)
			return
		}
		an.commitText()
		op := annOp{tool: tool, x0: nx, y0: ny, x1: nx, y1: ny, color: annColors[an.color.Peek()], width: annStrokes[an.stroke.Peek()]}
		if tool == annPen {
			op.pts = [][2]float32{{nx, ny}}
		}
		an.drag = &op
		an.touch()
	case ui.PointerMove:
		if an.drag == nil {
			return
		}
		an.drag.x1, an.drag.y1 = nx, ny
		if an.drag.tool == annPen {
			an.drag.pts = append(an.drag.pts, [2]float32{nx, ny})
		}
		an.touch()
	case ui.PointerRelease, ui.PointerCancel:
		op := an.drag
		an.drag = nil
		if op == nil || ev.Kind == ui.PointerCancel {
			an.touch()
			return
		}
		r := an.imgRect
		dx, dy := (op.x1-op.x0)*r.W, (op.y1-op.y0)*r.H
		if op.tool != annPen && dx*dx+dy*dy < 16 {
			an.touch() // a click, not a shape
			return
		}
		if op.tool == annPen && len(op.pts) < 2 {
			an.touch()
			return
		}
		an.add(*op)
	}
}

// drawAnnOps draws the shapes and text on an image drawn in r.
func drawAnnOps(p *ui.Painter, r ui.Rect, ops []annOp) {
	for i := range ops {
		if !ops[i].effect() { // those are in the pixels
			drawAnnOp(p, r, &ops[i])
		}
	}
}

func drawAnnOp(p *ui.Painter, r ui.Rect, op *annOp) {
	L := max(r.W, r.H)
	X := func(n float32) float32 { return r.X + n*r.W }
	Y := func(n float32) float32 { return r.Y + n*r.H }
	w := max(1.5, op.width*L)
	x0, y0, x1, y1 := X(op.x0), Y(op.y0), X(op.x1), Y(op.y1)
	switch op.tool {
	case annRect:
		lx, ly, hx, hy := min(x0, x1), min(y0, y1), max(x0, x1), max(y0, y1)
		p.StrokePath(new(ui.Path).MoveTo(lx, ly).LineTo(hx, ly).LineTo(hx, hy).LineTo(lx, hy).Close(), w, op.color)
	case annEllipse:
		cx, cy := (x0+x1)/2, (y0+y1)/2
		rx, ry := abs32(x1-x0)/2, abs32(y1-y0)/2
		const k = 0.5523
		path := new(ui.Path).MoveTo(cx+rx, cy).
			CubeTo(cx+rx, cy+k*ry, cx+k*rx, cy+ry, cx, cy+ry).
			CubeTo(cx-k*rx, cy+ry, cx-rx, cy+k*ry, cx-rx, cy).
			CubeTo(cx-rx, cy-k*ry, cx-k*rx, cy-ry, cx, cy-ry).
			CubeTo(cx+k*rx, cy-ry, cx+rx, cy-k*ry, cx+rx, cy).Close()
		p.StrokePath(path, w, op.color)
	case annArrow:
		dx, dy := x1-x0, y1-y0
		n := sqrt32(dx*dx + dy*dy)
		if n < 1 {
			return
		}
		ux, uy := dx/n, dy/n
		head := min(n*0.6, max(w*4.2, 10))
		bx, by := x1-ux*head, y1-uy*head
		px, py := -uy*head*0.55, ux*head*0.55
		p.StrokePath(new(ui.Path).MoveTo(x0, y0).LineTo(x1-ux*head*0.5, y1-uy*head*0.5), w, op.color)
		p.FillPath(new(ui.Path).MoveTo(x1, y1).LineTo(bx+px, by+py).LineTo(bx-px, by-py).Close(), op.color)
	case annPen:
		pts := make([][2]float32, len(op.pts))
		for i, q := range op.pts {
			pts[i] = [2]float32{X(q[0]), Y(q[1])}
		}
		p.StrokePolyline(pts, w, op.color)
	case annText:
		size := max(8, op.size*L)
		lay := p.ShapeText(op.text, s.Of(s.FontSize(size), s.FontWeight(wSemibold)), max(40, r.X+r.W-x0))
		halo := s.RGBA(255, 255, 255, .9)
		if lum(op.color) > 0.6 {
			halo = s.RGBA(0, 0, 0, .75)
		}
		o := max(1, size*0.06)
		for _, d := range [][2]float32{{-o, 0}, {o, 0}, {0, -o}, {0, o}, {-o, -o}, {o, o}, {-o, o}, {o, -o}} {
			p.Text(lay, x0+d[0], y0-size*0.6+d[1], halo)
		}
		p.Text(lay, x0, y0-size*0.6, op.color)
	case annMosaic, annBlur: // the area being dragged out
		lx, ly, hx, hy := min(x0, x1), min(y0, y1), max(x0, x1), max(y0, y1)
		p.StrokeDashed(ui.Rect{X: lx, Y: ly, W: hx - lx, H: hy - ly}, s.RGBA(255, 255, 255, .95), 0, 1.5)
	}
}

func lum(c s.Color) float64 {
	return (0.299*float64(c.R) + 0.587*float64(c.G) + 0.114*float64(c.B)) / 255
}

func sqrt32(v float32) float32 {
	if v <= 0 {
		return 0
	}
	x := v
	for i := 0; i < 20; i++ {
		x = (x + v/x) / 2
	}
	return x
}

// renderAnnotator is the editor, over the viewer while it is open.
func (l *LightboxState) renderAnnotator() {
	a := l.app
	an := a.annot()
	ui.Shortcut(0, ui.KeyE, func() {
		if a.ctx.FocusTakesText() || !l.open.Peek() || an.active.Peek() || a.activeModal.Peek() != ModalNone {
			return
		}
		l.OpenAnnotate()
	})
	ui.Show(func() bool { return an.active.Get() && l.open.Get() }, func() {
		tok := a.tokens()
		ui.OnCleanup(func() {
			if an.active.Peek() {
				an.Close()
			}
		})
		// The editor takes the keys the viewer and the grid would.
		for _, k := range []ui.Key{ui.KeyLeft, ui.KeyRight, ui.KeyUp, ui.KeyDown, ui.KeySpace, ui.KeyEnter, ui.KeyBackspace, ui.KeyDelete, ui.KeyF, ui.KeyP, ui.KeyB, ui.KeyE, ui.Key0, ui.Key1} {
			ui.Shortcut(0, k, func() {})
		}
		for _, k := range []ui.Key{ui.KeyC, ui.KeyV, ui.KeyA, ui.KeyI, ui.KeyK, ui.KeyF, ui.KeyEnter, ui.KeyBackspace, ui.KeyDelete, ui.KeyEqual, ui.KeyMinus, ui.Key0, ui.KeyW} {
			ui.Shortcut(ui.Cmd, k, func() {})
		}
		ui.Shortcut(0, ui.KeyEscape, func() {
			if an.editing.Peek() {
				an.editing.Set(false)
				return
			}
			an.Close()
		})
		ui.Shortcut(ui.Cmd, ui.KeyZ, an.Undo)
		ui.Shortcut(ui.Cmd, ui.KeyS, an.Save)
		toolKeys := map[ui.Key]annTool{ui.KeyR: annRect, ui.KeyO: annEllipse, ui.KeyA: annArrow, ui.KeyD: annPen, ui.KeyT: annText, ui.KeyM: annMosaic, ui.KeyU: annBlur}
		for k, t := range toolKeys {
			ui.Shortcut(0, k, func() { an.commitText(); an.tool.Set(t) })
		}

		ui.Column().
			Label("标注").
			Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0), s.Background(tok.Bg)).
			Children(func() {
				an.renderToolbar(tok)
				ui.ZStack().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Overflow(s.Clip), s.Background(tok.Surface2)).Children(func() {
					an.canvas = ui.Box().Label("标注画布").
						Style(s.Width(s.Fill), s.Height(s.Fill), s.Cursor(func() s.CursorShape {
							if an.tool.Get() == annText {
								return s.CursorText
							}
							return s.CursorCrosshair
						})).
						Draw(func(p *ui.Painter, r ui.Rect) {
							if an.bmp == nil || an.view == nil {
								return
							}
							iw, ih := float32(an.view.Bounds().Dx()), float32(an.view.Bounds().Dy())
							pad := float32(28)
							sc := min((r.W-pad*2)/iw, (r.H-pad*2)/ih)
							if sc <= 0 {
								return
							}
							w, h := iw*sc, ih*sc
							ir := ui.Rect{X: r.X + (r.W-w)/2, Y: r.Y + (r.H-h)/2, W: w, H: h}
							an.imgRect = ui.Rect{X: ir.X - r.X, Y: ir.Y - r.Y, W: w, H: h}
							p.Shadow(ir, 2, 0, 4, 18, 0, s.RGBA(0, 0, 0, .14))
							p.ImageRegion(an.bmp, ui.Rect{W: iw, H: ih}, ir)
							p.Clip(ir, 0, func() {
								drawAnnOps(p, ir, an.ops)
								if an.drag != nil {
									drawAnnOp(p, ir, an.drag)
								}
							})
						}).
						OnPointer(an.pointer)
					ui.Effect(func() { _ = an.rev.Get(); _ = a.themePref.Get(); an.canvas.Repaint() })

					// The text being typed, where it goes on the image.
					ui.Show(an.editing, func() {
						r := an.imgRect
						L := max(r.W, r.H)
						size := max(10, annSizes[an.stroke.Peek()]*L)
						x := r.X + an.textAt[0]*r.W
						y := r.Y + an.textAt[1]*r.H - size*0.6 - 4
						c := annColors[an.color.Peek()]
						in := ui.TextInput(an.draft).Placeholder("输入文字，回车完成").
							OnSubmit(an.commitText)
						in.Style(s.Position(s.Absolute), s.Left(x-6), s.Top(y), s.MinWidth(160), s.Height(size*1.25+8), s.FontSize(size), s.FontWeight(wSemibold),
							s.TextColor(c), s.Background(s.RGBA(255, 255, 255, .18)), s.BorderWidth(1), s.BorderColor(tok.Accent), s.Radius(rXS), s.Padding(0, 5)).
							AutoFocus()
						an.textInput = in.Element
					})
				})
			})
	})
}

func (an *annotator) renderToolbar(tok PaletteTokens) {
	a := an.app
	btn := func(icon, label string, on func() bool, fn func()) ui.Element {
		el := ui.Box().Label(label).Tooltip(label).
			Style(s.Width(30), s.Height(30), s.Radius(rSM), s.NoShrink(true), s.Cursor(s.CursorPointer), s.Hover(s.Background(tok.Hover)),
				s.Background(func() s.Color {
					if on != nil && on() {
						return tok.AccentBg
					}
					return s.Transparent
				})).
			Draw(func(p *ui.Painter, r ui.Rect) {
				c := tok.Text
				if on != nil && on() {
					c = tok.Accent
				}
				p.Icon(icons[icon], ui.Rect{X: r.X + 7.5, Y: r.Y + 7.5, W: 15, H: 15}, c)
			}).
			OnClick(fn)
		return el
	}
	sep := func() { ui.Box().Style(s.Width(1), s.Height(18), s.Margin(0, 6), s.Background(tok.Border)) }

	ui.Row().
		Style(s.Width(s.Fill), s.Height(48), s.NoShrink(true), s.Padding(0, 14), s.Gap(4), s.Align(s.Center),
			s.BorderWidth(0, 0, 1, 0), s.BorderColor(tok.Border), s.Background(a.panelColor)).
		Children(func() {
			ui.Button("取消").OnClick(an.Close)
			ui.Spacer()
			tools := []struct {
				t           annTool
				icon, label string
			}{
				{annRect, "annRect", "矩形 (R)"}, {annEllipse, "annEllipse", "椭圆 (O)"}, {annArrow, "annArrow", "箭头 (A)"},
				{annPen, "annPen", "画笔 (D)"}, {annText, "Type", "文字 (T)"}, {annMosaic, "annMosaic", "马赛克 (M)"}, {annBlur, "annBlur", "模糊 (U)"},
			}
			for _, t := range tools {
				el := btn(t.icon, t.label, func() bool { return an.tool.Get() == t.t }, func() { an.commitText(); an.tool.Set(t.t) })
				ui.Effect(func() { _ = an.tool.Get(); el.Repaint() })
			}
			sep()
			for i, c := range annColors {
				el := ui.Box().Label("颜色").Tooltip("颜色").
					Style(s.Width(22), s.Height(22), s.NoShrink(true), s.Cursor(s.CursorPointer)).
					Draw(func(p *ui.Painter, r ui.Rect) {
						if an.color.Peek() == i {
							p.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: r.H}, tok.Accent, r.W/2)
							p.Fill(ui.Rect{X: r.X + 2, Y: r.Y + 2, W: r.W - 4, H: r.H - 4}, tok.Bg, r.W/2-2)
						}
						p.Fill(ui.Rect{X: r.X + 4, Y: r.Y + 4, W: r.W - 8, H: r.H - 8}, c, r.W/2-4)
						if lum(c) > 0.9 {
							p.StrokeDashed(ui.Rect{X: r.X + 4, Y: r.Y + 4, W: r.W - 8, H: r.H - 8}, tok.Border, r.W/2-4, 1)
						}
					}).
					OnClick(func() { an.color.Set(i); an.recolorText() })
				ui.Effect(func() { _ = an.color.Get(); el.Repaint() })
			}
			sep()
			for i, label := range []string{"细", "中", "粗"} {
				el := ui.Box().Label(label).Tooltip("粗细："+label).
					Style(s.Width(26), s.Height(26), s.Radius(rSM), s.NoShrink(true), s.Cursor(s.CursorPointer), s.Hover(s.Background(tok.Hover))).
					Draw(func(p *ui.Painter, r ui.Rect) {
						d := float32(4 + i*3)
						c := tok.Muted
						if an.stroke.Peek() == i {
							c = tok.Accent
						}
						p.Fill(ui.Rect{X: r.X + (r.W-d)/2, Y: r.Y + (r.H-d)/2, W: d, H: d}, c, d/2)
					}).
					OnClick(func() { an.stroke.Set(i) })
				ui.Effect(func() { _ = an.stroke.Get(); el.Repaint() })
			}
			sep()
			btn("Undo", "撤销 (⌘Z)", nil, an.Undo)
			ui.Spacer()
			ui.PrimaryButton(func() string {
				if an.saving.Get() {
					return "保存中…"
				}
				return "保存为新图片"
			}).Disabled(an.saving.Get).OnClick(an.Save)
		})
}

// recolorText changes the color of the text being typed.
func (an *annotator) recolorText() {
	if an.editing.Peek() {
		// The field shows in the new color from its next mount.
		t := an.draft.Peek()
		an.editing.Set(false)
		an.draft.Set(t)
		an.editing.Set(true)
	}
}

// Save draws what was drawn on the full image and adds it to the library
// beside the original, as "<name> 标注".
func (an *annotator) Save() {
	if an.saving.Peek() || !an.active.Peek() {
		return
	}
	an.commitText()
	if len(an.ops) == 0 {
		an.app.Toast("还没有标注")
		return
	}
	a := an.app
	ops := append([]annOp(nil), an.ops...)
	src, name, folder := an.path, an.name, an.folder
	an.saving.Set(true)
	fail := func(err error) {
		a.ctx.Post(func() {
			an.saving.Set(false)
			a.ToastError("保存标注", err)
		})
	}
	go func() {
		w, h, err := darwin.ProbeDimensions(src)
		if err != nil {
			fail(err)
			return
		}
		full, err := darwin.DecodeThumbnail(src, max(w, h))
		if err != nil {
			fail(err)
			return
		}
		applyAnnEffects(full, ops)
		a.ctx.Post(func() {
			out := renderAnnotated(full, ops)
			go func() {
				ext := strings.ToLower(filepath.Ext(name))
				switch ext {
				case ".jpg", ".jpeg", ".png", ".heic":
				default:
					ext = ".png"
				}
				data, err := darwin.EncodeImageData(out, ext, 92)
				if err != nil {
					fail(err)
					return
				}
				dir, err := os.MkdirTemp("", "picman-annot-")
				if err != nil {
					fail(err)
					return
				}
				base := strings.TrimSuffix(name, filepath.Ext(name)) + " 标注" + ext
				tmp := filepath.Join(dir, base)
				if err := os.WriteFile(tmp, data, 0o644); err != nil {
					fail(err)
					return
				}
				a.ctx.Post(func() {
					defer os.RemoveAll(dir)
					an.saving.Set(false)
					if a.catalog == nil {
						return
					}
					added, err := a.catalog.CollectFiles([]string{tmp}, folder)
					if err != nil {
						a.ToastError("保存标注", err)
						return
					}
					if added > 0 {
						a.saveCatalog(a.catalog)
						a.autoThumbnails()
						a.RecomputeFilter()
						a.libraryRev.Update(func(v uint64) uint64 { return v + 1 })
					}
					an.Close()
					a.Toast(fmt.Sprintf("已保存「%s」，原图未改动", base))
				})
			}()
		})
	}()
}

// renderAnnotated draws ops on img at its own size, on the CPU.
func renderAnnotated(img *image.RGBA, ops []annOp) *image.RGBA {
	W, H := img.Bounds().Dx(), img.Bounds().Dy()
	bm := ui.NewBitmap(img)
	return ui.Render(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Draw(func(p *ui.Painter, r ui.Rect) {
			p.ImageRegion(bm, ui.Rect{W: float32(W), H: float32(H)}, r)
			drawAnnOps(p, r, ops)
		})
	}, W, H, 1)
}

func cloneRGBA(src *image.RGBA) *image.RGBA {
	dst := image.NewRGBA(image.Rect(0, 0, src.Bounds().Dx(), src.Bounds().Dy()))
	for y := 0; y < dst.Rect.Dy(); y++ {
		copy(dst.Pix[y*dst.Stride:][:dst.Rect.Dx()*4], src.Pix[src.PixOffset(src.Rect.Min.X, src.Rect.Min.Y+y):][:dst.Rect.Dx()*4])
	}
	return dst
}

// applyAnnEffects pixelates and blurs img where ops say, in order.
func applyAnnEffects(img *image.RGBA, ops []annOp) {
	W, H := img.Rect.Dx(), img.Rect.Dy()
	L := max(W, H)
	for i := range ops {
		op := &ops[i]
		if !op.effect() {
			continue
		}
		r := image.Rect(int(min(op.x0, op.x1)*float32(W)), int(min(op.y0, op.y1)*float32(H)),
			int(max(op.x0, op.x1)*float32(W)+0.999), int(max(op.y0, op.y1)*float32(H)+0.999)).Intersect(image.Rect(0, 0, W, H))
		if r.Empty() {
			continue
		}
		if op.tool == annMosaic {
			pixelate(img, r, max(4, L/64))
		} else {
			blurRegion(img, r, max(3, L/110))
		}
	}
}

func pixelate(img *image.RGBA, r image.Rectangle, block int) {
	for by := r.Min.Y; by < r.Max.Y; by += block {
		for bx := r.Min.X; bx < r.Max.X; bx += block {
			ex, ey := min(bx+block, r.Max.X), min(by+block, r.Max.Y)
			var sr, sg, sb, sa, n int
			for y := by; y < ey; y++ {
				o := y*img.Stride + bx*4
				for x := bx; x < ex; x++ {
					sr += int(img.Pix[o])
					sg += int(img.Pix[o+1])
					sb += int(img.Pix[o+2])
					sa += int(img.Pix[o+3])
					o += 4
					n++
				}
			}
			cr, cg, cb, ca := uint8(sr/n), uint8(sg/n), uint8(sb/n), uint8(sa/n)
			for y := by; y < ey; y++ {
				o := y*img.Stride + bx*4
				for x := bx; x < ex; x++ {
					img.Pix[o], img.Pix[o+1], img.Pix[o+2], img.Pix[o+3] = cr, cg, cb, ca
					o += 4
				}
			}
		}
	}
}

// blurRegion blurs r of img as a Gaussian of about radius, by three box
// blurs, reading only pixels inside r.
func blurRegion(img *image.RGBA, r image.Rectangle, radius int) {
	w, h := r.Dx(), r.Dy()
	buf := make([]int32, w*h*4)
	for y := 0; y < h; y++ {
		o := (r.Min.Y+y)*img.Stride + r.Min.X*4
		for i := 0; i < w*4; i++ {
			buf[y*w*4+i] = int32(img.Pix[o+i])
		}
	}
	tmp := make([]int32, len(buf))
	rad := max(1, radius/2)
	for pass := 0; pass < 3; pass++ {
		boxPass(buf, tmp, w, h, rad, true)
		boxPass(tmp, buf, w, h, rad, false)
	}
	for y := 0; y < h; y++ {
		o := (r.Min.Y+y)*img.Stride + r.Min.X*4
		for i := 0; i < w*4; i++ {
			img.Pix[o+i] = uint8(buf[y*w*4+i])
		}
	}
}

// boxPass averages src over 2*rad+1 pixels along rows (or columns) into
// dst, the edges repeated.
func boxPass(src, dst []int32, w, h, rad int, rows bool) {
	n, lines, step, lstep := w, h, 4, w*4
	if !rows {
		n, lines, step, lstep = h, w, w*4, 4
	}
	div := int32(2*rad + 1)
	for l := 0; l < lines; l++ {
		base := l * lstep
		at := func(i int) int { return base + min(max(i, 0), n-1)*step }
		for c := 0; c < 4; c++ {
			var sum int32
			for i := -rad; i <= rad; i++ {
				sum += src[at(i)+c]
			}
			for i := 0; i < n; i++ {
				dst[base+i*step+c] = sum / div
				sum += src[at(i+rad+1)+c] - src[at(i-rad)+c]
			}
		}
	}
}
