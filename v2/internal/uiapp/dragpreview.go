package uiapp

import (
	"image"
	"image/color"
	"image/draw"
	"math"

	"github.com/egoist/mygo/transfer"
	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/math/f64"

	"picman/internal/darwin"
	"picman/internal/library"
	"picman/internal/protocol"
)

// The grid is one drag source, so the system would drag a picture of the
// whole grid. Dragging images shows the images instead: the first ones
// chosen, fanned in a stack, and the system piles the files under the
// pointer with how many there are.

const (
	dragPicSize = 168 // the picture, square, in points
	dragCardMax = 124 // the longest side of an image in it
	dragStack   = 3   // images shown at most
)

// dragHotspot is the point of the picture under the pointer.
var dragHotspot = image.Pt(dragPicSize/2, dragPicSize/2+8)

// lazyPicture is the drag picture, drawn as the drag starts: the options
// of a drag are set before, but read once its data is.
type lazyPicture struct {
	img *image.RGBA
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

// drawDragPicture draws the images at paths about to be dragged: called as
// the drag starts, on the UI thread.
func (g *GalleryState) drawDragPicture() {
	pic := g.dragPicture()
	pic.img = nil
	pic.out = true
	a := g.app
	if a.catalog == nil {
		return
	}
	// selectedSet holds positions in the grid; the one pressed shows in front.
	var idx []int
	if p := a.primaryVis.Peek(); p >= 0 && p < len(a.visibleIdx) && a.selectedSet[p] {
		idx = append(idx, a.visibleIdx[p])
	}
	for _, ci := range a.SelectedCatalogIndices() {
		if len(idx) >= dragStack {
			break
		}
		if len(idx) == 0 || idx[0] != ci {
			idx = append(idx, ci)
		}
	}
	if len(idx) == 0 {
		return
	}
	var thumbs []*image.RGBA
	for _, i := range idx {
		thumbs = append(thumbs, dragThumb(a.catalog.Root, &a.catalog.Assets[i]))
	}
	pic.img = renderDragPicture(thumbs)
	darwin.PileDraggedItems()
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

// renderDragPicture draws thumbs as a small fanned stack, the first in
// front. The system adds the count of the files dragged. It is drawn in Go,
// not by the UI, as the drag starts in the middle of the UI's event.
func renderDragPicture(thumbs []*image.RGBA) *image.RGBA {
	out := image.NewRGBA(image.Rect(0, 0, dragPicSize, dragPicSize))
	type place struct{ dx, dy, deg float64 }
	fan := []place{{0, 0, 0}, {-5, -3, -6}, {6, -4, 5}}
	cx, cy := float64(dragPicSize)/2, float64(dragPicSize)/2+4
	for i := len(thumbs) - 1; i >= 0; i-- {
		card := dragCard(thumbs[i])
		f := fan[i]
		layer := image.NewRGBA(out.Rect)
		rad := f.deg * math.Pi / 180
		cos, sin := math.Cos(rad), math.Sin(rad)
		hw, hh := float64(card.Rect.Dx())/2, float64(card.Rect.Dy())/2
		tx, ty := cx+f.dx, cy+f.dy
		// card point (x, y) goes to the layer at the turned offset from its middle.
		m := f64.Aff3{cos, -sin, tx - cos*hw + sin*hh, sin, cos, ty - sin*hw - cos*hh}
		xdraw.BiLinear.Transform(layer, m, card, card.Rect, xdraw.Over, nil)
		dropShadow(out, layer, 4, 3, 0.32)
		draw.Draw(out, out.Rect, layer, image.Point{}, draw.Over)
	}
	return out
}

// dragCard is thumb in a white rounded frame, the longest side dragCardMax.
func dragCard(thumb *image.RGBA) *image.RGBA {
	const border, radius = 3, 6.0
	w, h := dragCardMax, dragCardMax*3/4
	if thumb != nil {
		tw, th := float64(thumb.Rect.Dx()), float64(thumb.Rect.Dy())
		k := math.Min(dragCardMax/tw, dragCardMax/th)
		w, h = max(int(tw*k+0.5), 36), max(int(th*k+0.5), 36)
	}
	cw, ch := w+2*border, h+2*border
	card := image.NewRGBA(image.Rect(0, 0, cw, ch))
	draw.DrawMask(card, card.Rect, image.NewUniform(color.RGBA{255, 255, 255, 255}), image.Point{}, roundedMask(cw, ch, radius), image.Point{}, draw.Over)
	inner := image.NewRGBA(image.Rect(0, 0, w, h))
	if thumb != nil {
		xdraw.CatmullRom.Scale(inner, inner.Rect, thumb, thumb.Rect, xdraw.Src, nil)
	} else {
		draw.Draw(inner, inner.Rect, image.NewUniform(color.RGBA{220, 222, 226, 255}), image.Point{}, draw.Src)
	}
	draw.DrawMask(card, image.Rect(border, border, border+w, border+h), inner, image.Point{}, roundedMask(w, h, radius-border+1), image.Point{}, draw.Over)
	return card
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
