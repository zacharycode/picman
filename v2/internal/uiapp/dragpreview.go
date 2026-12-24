package uiapp

import (
	"image"
	"image/color"
	"image/draw"
	"math"

	"github.com/egoist/mygo/transfer"
	xdraw "golang.org/x/image/draw"

	"picman/internal/darwin"
	"picman/internal/library"
	"picman/internal/protocol"
)

// The grid is one drag source, so the system would drag a picture of the
// whole grid. Dragging images shows the images instead: each file its own
// card, drawn at the screen's two pixels a point, and the system piles
// them under the pointer with how many there are, as Finder does.

const (
	dragScale   = 2   // pixels a point of a card
	dragCardMax = 112 // the longest side of an image on its card, in points
	dragBorder  = 3   // the card's white frame, in points
	dragPad     = 6   // clear room round a card for its shadow, in points
	dragDecoded = 5   // cards drawn from their own images at most
	// dragPicSize is the side of MyGo's picture, square, in points: the
	// first card, shown until the system takes the pile's.
	dragPicSize = dragCardMax + 2*dragBorder + 2*dragPad
)

// dragHotspot is the point of the picture under the pointer.
var dragHotspot = image.Pt(dragPicSize/2, dragPicSize/2)

// lazyPicture is the drag picture, drawn as the drag starts: the options
// of a drag are set before, but read once its data is.
type lazyPicture struct {
	img *image.RGBA
	// cards are the files' cards, in the order they are dragged.
	cards []*image.RGBA
	// out says the grid's images are being dragged: dropped back on the
	// window they are not files to collect.
	out bool
}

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
	pic := g.dragPicture()
	return transfer.DragOptions{Preview: pic, Hotspot: dragHotspot, Done: func(transfer.Result) { pic.out = false }}
}

// drawDragPicture draws the cards of the images about to be dragged:
// called as the drag starts, on the UI thread. pressed is the grid position
// of the tile the pointer pressed, or -1.
func (g *GalleryState) drawDragPicture(pressed int) {
	pic := g.dragPicture()
	pic.img, pic.cards = nil, nil
	pic.out = true
	a := g.app
	if a.catalog == nil {
		return
	}
	// The files go in the grid's order; the one pressed shows on top.
	idx := a.SelectedCatalogIndices()
	if len(idx) == 0 {
		return
	}
	leader := 0
	p := pressed
	if p < 0 || p >= len(a.visibleIdx) || !a.selectedSet[p] {
		p = a.primaryVis.Peek()
	}
	if p >= 0 && p < len(a.visibleIdx) && a.selectedSet[p] {
		for i, ci := range idx {
			if ci == a.visibleIdx[p] {
				leader = i
			}
		}
	}
	// Only the top of the pile shows: the cards past the first few repeat
	// the last drawn, but the leader's is its own.
	cards := make([]*image.RGBA, len(idx))
	var last *image.RGBA
	for i, ci := range idx {
		if i < dragDecoded || i == leader {
			cards[i] = dragCard(dragThumb(a.catalog.Root, &a.catalog.Assets[ci]))
			if i < dragDecoded {
				last = cards[i]
			}
		}
	}
	for i := range cards {
		if cards[i] == nil {
			cards[i] = last
		}
	}
	pic.cards = cards
	pic.img = dragPreview(cards[leader])
	pile := make([]darwin.DragCard, len(cards))
	for i, c := range cards {
		pile[i] = darwin.DragCard{Img: c, Scale: dragScale}
	}
	darwin.PileDraggedItems(pile, leader)
}

// dragThumb decodes the small picture of asset the grid shows; nil when it
// has none yet.
func dragThumb(root string, asset *library.AssetRecord) *image.RGBA {
	if tp := asset.ThumbnailPath; tp != "" {
		if key, ok := protocol.ParsePackThumbURI(tp); ok {
			if blob, _, ok := protocol.OpenThumbPack(root).Read(key); ok && !protocol.IsThumbOriginalMarker(blob) {
				if img, err := darwin.DecodeImageData(blob, dragCardMax*dragScale); err == nil && img != nil {
					return img
				}
			}
		} else if img, err := darwin.DecodeThumbnail(tp, dragCardMax*dragScale); err == nil && img != nil {
			return img
		}
	}
	if img, err := darwin.DecodeThumbnail(asset.SourcePath, dragCardMax*dragScale); err == nil && img != nil {
		return img
	}
	return nil
}

// dragPreview is card at one pixel a point, in the middle of MyGo's
// picture.
func dragPreview(card *image.RGBA) *image.RGBA {
	out := image.NewRGBA(image.Rect(0, 0, dragPicSize, dragPicSize))
	w, h := card.Rect.Dx()/dragScale, card.Rect.Dy()/dragScale
	at := image.Rect((dragPicSize-w)/2, (dragPicSize-h)/2, (dragPicSize-w)/2+w, (dragPicSize-h)/2+h)
	xdraw.CatmullRom.Scale(out, at, card, card.Rect, xdraw.Over, nil)
	return out
}

// dragCard is thumb in a white rounded frame, its longest side dragCardMax
// points, with a soft shadow in the clear room round it: dragScale pixels
// a point. The clear edge lets the system turn it in the pile smoothly.
func dragCard(thumb *image.RGBA) *image.RGBA {
	const k = dragScale
	w, h := dragCardMax*k, dragCardMax*3/4*k
	if thumb != nil {
		tw, th := float64(thumb.Rect.Dx()), float64(thumb.Rect.Dy())
		f := math.Min(float64(dragCardMax*k)/tw, float64(dragCardMax*k)/th)
		w, h = max(int(tw*f+0.5), 36*k), max(int(th*f+0.5), 36*k)
	}
	border, pad, radius := dragBorder*k, dragPad*k, 6.0*k
	cw, ch := w+2*border, h+2*border
	out := image.NewRGBA(image.Rect(0, 0, cw+2*pad, ch+2*pad))
	frame := image.Rect(pad, pad, pad+cw, pad+ch)
	shape := image.NewRGBA(out.Rect)
	draw.DrawMask(shape, frame, image.NewUniform(color.RGBA{255, 255, 255, 255}), image.Point{}, roundedMask(cw, ch, radius), image.Point{}, draw.Over)
	dropShadow(out, shape, 3*k, 1*k, 0.28)
	draw.Draw(out, out.Rect, shape, image.Point{}, draw.Over)
	inner := image.NewRGBA(image.Rect(0, 0, w, h))
	if thumb != nil {
		xdraw.CatmullRom.Scale(inner, inner.Rect, thumb, thumb.Rect, xdraw.Src, nil)
	} else {
		draw.Draw(inner, inner.Rect, image.NewUniform(color.RGBA{220, 222, 226, 255}), image.Point{}, draw.Src)
	}
	draw.DrawMask(out, image.Rect(pad+border, pad+border, pad+border+w, pad+border+h), inner, image.Point{}, roundedMask(w, h, radius-float64(border)+1), image.Point{}, draw.Over)
	return out
}

// roundedMask covers a w×h rounded rectangle, its edges smoothed.
func roundedMask(w, h int, r float64) *image.Alpha {
	m := image.NewAlpha(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			px, py := float64(x)+0.5, float64(y)+0.5
			qx := math.Max(math.Max(r-px, px-(float64(w)-r)), 0)
			qy := math.Max(math.Max(r-py, py-(float64(h)-r)), 0)
			cover := 1.0
			if qx > 0 && qy > 0 {
				cover = math.Min(math.Max(r-math.Hypot(qx, qy)+0.5, 0), 1)
			}
			m.Pix[y*m.Stride+x] = uint8(cover*255 + 0.5)
		}
	}
	return m
}

// dropShadow darkens dst under layer's shape, blurred and moved down by dy.
func dropShadow(dst, layer *image.RGBA, blur, dy int, strength float64) {
	W, H := layer.Rect.Dx(), layer.Rect.Dy()
	a := make([]float64, W*H)
	for y := 0; y < H; y++ {
		sy := y - dy
		if sy < 0 || sy >= H {
			continue
		}
		for x := 0; x < W; x++ {
			a[y*W+x] = float64(layer.Pix[sy*layer.Stride+x*4+3]) / 255
		}
	}
	tmp := make([]float64, W*H)
	for pass := 0; pass < 2; pass++ {
		boxBlur(a, tmp, W, H, blur, true)
		boxBlur(tmp, a, W, H, blur, false)
	}
	mask := image.NewAlpha(dst.Rect)
	for i, v := range a {
		mask.Pix[i] = uint8(math.Min(v*strength, 1)*255 + 0.5)
	}
	draw.DrawMask(dst, dst.Rect, image.NewUniform(color.RGBA{0, 0, 0, 255}), image.Point{}, mask, image.Point{}, draw.Over)
}

// boxBlur averages src over 2r+1 pixels along rows, or columns, into dst.
func boxBlur(src, dst []float64, W, H, r int, rows bool) {
	n, m := W, H
	if !rows {
		n, m = H, W
	}
	at := func(line, i int) int {
		if rows {
			return line*W + i
		}
		return i*W + line
	}
	for line := 0; line < m; line++ {
		var sum float64
		for i := -r; i <= r; i++ {
			if i >= 0 && i < n {
				sum += src[at(line, i)]
			}
		}
		for i := 0; i < n; i++ {
			dst[at(line, i)] = sum / float64(2*r+1)
			if j := i - r; j >= 0 {
				sum -= src[at(line, j)]
			}
			if j := i + r + 1; j < n {
				sum += src[at(line, j)]
			}
		}
	}
}

// draggingOwn says the grid's own images are being dragged.
func (a *AppState) draggingOwn() bool {
	return a.gallery != nil && a.gallery.dragPicture().out
}
