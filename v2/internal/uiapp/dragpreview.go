package uiapp

import (
	"image"
	"image/color"
	"strconv"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"picman/internal/darwin"
	"picman/internal/library"
	"picman/internal/protocol"
)

// The grid is one drag source, so the system would drag a picture of the
// whole grid. Dragging images shows the images instead: the first ones
// chosen, stacked, with how many there are.

const (
	dragPicSize = 168 // the picture, square, in points
	dragCardMax = 124 // the longest side of an image in it
	dragStack   = 3   // images shown at most
)

// dragHotspot is the point of the picture under the pointer.
var dragHotspot = image.Pt(dragPicSize/2, dragPicSize/2+8)

// lazyPicture is the drag picture, drawn as the drag starts: the options
// of a drag are set before, but read once its data is.
type lazyPicture struct{ img *image.RGBA }

func (l *lazyPicture) ColorModel() color.Model { return color.RGBAModel }

func (l *lazyPicture) Bounds() image.Rectangle { return image.Rect(0, 0, dragPicSize, dragPicSize) }

func (l *lazyPicture) At(x, y int) color.Color {
	if l.img == nil {
		return color.RGBA{}
	}
	return l.img.RGBAAt(x, y)
}

var dragPictures = map[*GalleryState]*lazyPicture{}

func (g *GalleryState) dragPicture() *lazyPicture {
	pic := dragPictures[g]
	if pic == nil {
		pic = &lazyPicture{}
		dragPictures[g] = pic
	}
	return pic
}

// dragOptions shows the images being dragged under the pointer.
func (g *GalleryState) dragOptions() transfer.DragOptions {
	return transfer.DragOptions{Preview: g.dragPicture(), Hotspot: dragHotspot}
}

// drawDragPicture draws the images at paths about to be dragged: called as
// the drag starts, on the UI thread.
func (g *GalleryState) drawDragPicture() {
	pic := g.dragPicture()
	pic.img = nil
	a := g.app
	if a.catalog == nil {
		return
	}
	var idx []int
	if p := a.primaryVis.Peek(); p >= 0 && p < len(a.visibleIdx) && a.selectedSet[a.visibleIdx[p]] {
		idx = append(idx, a.visibleIdx[p])
	}
	for _, vi := range a.visibleIdx {
		if len(idx) >= dragStack {
			break
		}
		if a.selectedSet[vi] && (len(idx) == 0 || idx[0] != vi) {
			idx = append(idx, vi)
		}
	}
	if len(idx) == 0 {
		return
	}
	var thumbs []*image.RGBA
	for _, i := range idx {
		thumbs = append(thumbs, dragThumb(a.catalog.Root, &a.catalog.Assets[i]))
	}
	pic.img = renderDragPicture(thumbs, len(a.selectedSet))
}

// dragThumb decodes the small picture of asset the grid shows; nil when it
// has none yet.
func dragThumb(root string, asset *library.AssetRecord) *image.RGBA {
	if tp := asset.ThumbnailPath; tp != "" {
		if key, ok := protocol.ParsePackThumbURI(tp); ok {
			if blob, _, ok := protocol.OpenThumbPack(root).Read(key); ok && !protocol.IsThumbOriginalMarker(blob) {
				if img, err := darwin.DecodeImageData(blob, dragCardMax*2); err == nil && img != nil {
					return img
				}
			}
		} else if img, err := darwin.DecodeThumbnail(tp, dragCardMax*2); err == nil && img != nil {
			return img
		}
	}
	if img, err := darwin.DecodeThumbnail(asset.SourcePath, dragCardMax*2); err == nil && img != nil {
		return img
	}
	return nil
}

// renderDragPicture draws thumbs as a stack, the first in front, with a
// badge counting n images when there are more than one.
func renderDragPicture(thumbs []*image.RGBA, n int) *image.RGBA {
	type card struct {
		bm     *ui.Bitmap
		sw, sh float32 // the thumbnail's pixels
		w, h   float32
	}
	cards := make([]card, len(thumbs))
	for i, t := range thumbs {
		w, h := float32(dragCardMax), float32(dragCardMax)*3/4
		if t != nil {
			tw, th := float32(t.Rect.Dx()), float32(t.Rect.Dy())
			k := min(dragCardMax/tw, dragCardMax/th)
			w, h = max(tw*k, 36), max(th*k, 36)
			cards[i].bm, cards[i].sw, cards[i].sh = ui.NewBitmap(t), tw, th
		}
		cards[i].w, cards[i].h = w, h
	}
	draw := func(p *ui.Painter, r ui.Rect) {
		cx, cy := r.W/2, r.H/2+4
		var front ui.Rect
		for i := len(cards) - 1; i >= 0; i-- {
			c := cards[i]
			off := float32(i) * 9
			box := ui.Rect{X: cx - c.w/2 + off, Y: cy - c.h/2 - off, W: c.w, H: c.h}
			p.Shadow(box, 6, 0, 3, 10, 0, s.RGBA(0, 0, 0, .35))
			p.Fill(ui.Rect{X: box.X - 3, Y: box.Y - 3, W: box.W + 6, H: box.H + 6}, s.RGB(255, 255, 255), 7)
			if c.bm != nil {
				p.Clip(box, 4, func() {
					p.ImageRegion(c.bm, ui.Rect{W: c.sw, H: c.sh}, box)
				})
			} else {
				p.Fill(box, s.RGB(220, 222, 226), 4)
			}
			if i == 0 {
				front = box
			}
		}
		if n > 1 {
			label := strconv.Itoa(n)
			lay := p.ShapeText(label, s.Of(s.FontSize(13), s.FontWeight(s.Bold)), 100)
			w := max(24, lay.Width+14)
			b := ui.Rect{X: min(front.X+front.W-w/2+2, r.W-w-2), Y: max(front.Y-12, 2), W: w, H: 24}
			p.Shadow(b, 12, 0, 1, 4, 0, s.RGBA(0, 0, 0, .3))
			p.Fill(b, s.RGB(255, 59, 48), 12)
			p.Text(lay, b.X+(b.W-lay.Width)/2, b.Y+(b.H-lay.Height)/2, s.RGB(255, 255, 255))
		}
	}
	// Render paints a background: draw on black and on white, and take
	// how much each pixel let through for its transparency.
	on := func(bg s.Color) *image.RGBA {
		return ui.Render(func() {
			ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Draw(func(p *ui.Painter, r ui.Rect) {
				p.Fill(r, bg, 0)
				draw(p, r)
			})
		}, dragPicSize, dragPicSize, 1)
	}
	return unmatte(on(s.RGB(0, 0, 0)), on(s.RGB(255, 255, 255)))
}

// unmatte gives the picture drawn on black as blk and on white as wht,
// with its transparency (premultiplied, as image.RGBA is).
func unmatte(blk, wht *image.RGBA) *image.RGBA {
	out := image.NewRGBA(blk.Rect)
	for i := 0; i+3 < len(out.Pix) && i+3 < len(wht.Pix); i += 4 {
		var through int
		for c := 0; c < 3; c++ {
			through += int(wht.Pix[i+c]) - int(blk.Pix[i+c])
		}
		alpha := 255 - min(max(through/3, 0), 255)
		out.Pix[i], out.Pix[i+1], out.Pix[i+2] = min(blk.Pix[i], uint8(alpha)), min(blk.Pix[i+1], uint8(alpha)), min(blk.Pix[i+2], uint8(alpha))
		out.Pix[i+3] = uint8(alpha)
	}
	return out
}
