package uiapp

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"picman/internal/library"
)

type shapedText struct {
	width float32
	draw  func(p *ui.Painter, x, y float32, c s.Color)
}

type TileRect struct {
	CatalogIdx int
	X, Y, W, H float32
}

type textShapeKey struct {
	txt  string
	maxW int32
	kind uint8
}

const (
	shapeKindName uint8 = iota
	shapeKindDim
	shapeKindBadge
	shapeKindListMeta
)

const masonryBandH float32 = 512

// GalleryState renders Adaptive, Masonry, and List views on Metal GPU matching
// original Picman v0.1.97's exact spacing, card proportions, badges, and selection ring.
//
// Performance architecture:
//   - Adaptive & List: O(1) analytic layout, culling, and hit-testing (zero 25k TileRect loops/allocs).
//   - Masonry: O(N) shortest-column build with O(1) Y-band spatial index for exact viewport culling & hit-testing.
//   - Bounded CoreText *text.Layout cache + (W,H) string cache: eliminates ~98% of per-frame text shaping.
//   - Scroll-direction predictive prefetching: pre-decodes upcoming rows onto GPU before they enter the viewport.
//
// heldTile is one tile image as drawn last frame, in viewport coordinates.
type heldTile struct {
	bmp    *ui.Bitmap
	rect   ui.Rect
	fill   s.Color
	cover  bool
	radius float32
}

type GalleryState struct {
	// Switching places without a flash: when a new place opens (gateNext), the
	// grid keeps showing the previous place's tiles (held, captured every frame
	// in viewport coordinates) until every visible tile of the new place has its
	// image, then swaps in a single frame — never a half-loaded grid. holdUntil
	// caps the wait (maxHold) so a slow disk cannot make a click feel stuck.
	gateNext  bool
	holding   bool
	holdUntil time.Time
	held      []heldTile
	heldNext  []heldTile

	app      *AppState
	scroll   *ui.ScrollState
	canvasEl ui.Element

	// Cached layout geometry
	layoutWidth    float32
	layoutTile     float32
	layoutMode     ViewMode
	layoutCaptions bool
	layoutRev      uint64
	layoutCount    int
	layoutIndices  []int
	totalHeight    float32
	maxTileHeight  float32
	cols           int

	// Analytic geometry for O(1) Adaptive & List modes
	colW  float32
	cardH float32
	gapX  float32
	gapY  float32
	rowW  float32

	// Masonry tiles + Y-band spatial index
	tiles        []TileRect
	masonryBands [][]int
	visMark      []uint32
	visMarkGen   uint32
	visScratch   []int

	// Bounded per-frame CoreText & dimension caches
	shapeCache map[textShapeKey]shapedText
	shapeDark  bool
	shapeScale float32
	dimsCache  map[uint64]string

	// Scroll velocity/direction tracking for predictive prefetch
	lastVisY float32

	// The image a reflow keeps at the top of the view (see ensureLayout),
	// while the view stays where the reflow put it (anchorY).
	anchorKeep     int
	anchorKeepFrac float32
	anchorY        float32

	// Column changes: see columns and startMorph.
	stickyCols int
	drawn      map[int]ui.Rect // where each tile was drawn last frame (element-local)
	drawnNext  map[int]ui.Rect
	morphFrom  map[int]ui.Rect
	morphAt    time.Time
	frameNow   time.Time // the time of the last frame painted (Painter.Now)
	scrollDir  int       // +1 down, -1 up, 0 idle

	frameGen   uint64
	hoveredVis int

	// Diagnostic range of last Draw pass (verified by deep-scroll tests)
	lastDrawnStart int
	lastDrawnEnd   int
	lastPrioStart  int
	lastPrioEnd    int

	// GPU rubber-band marquee drag selection
	marqueeActive    bool
	marqueeStart     ui.Point
	marqueeCur       ui.Point
	marqueeBase      map[int]bool
	pendingSingleVis int
	// pressedVis is the grid position of the tile pressed last, or -1.
	pressedVis int
}

func NewGalleryState(app *AppState) *GalleryState {
	return &GalleryState{
		app:              app,
		scroll:           ui.NewScrollState(),
		hoveredVis:       -1,
		pendingSingleVis: -1,
		pressedVis:       -1,
		cols:             4,
		anchorKeep:       -1,
		shapeCache:       make(map[textShapeKey]shapedText, 256),
		dimsCache:        make(map[uint64]string, 64),
		lastPrioStart:    -1,
		lastPrioEnd:      -1,
	}
}

// Exact layout constants copied from original Picman src/components/LibraryView.tsx.
const (
	adaptiveGapX      float32 = 16
	adaptiveGapY      float32 = 30
	adaptivePadX      float32 = 14
	adaptivePadTop    float32 = 12
	adaptivePadBottom float32 = 22
	adaptiveTextH     float32 = 42

	masonryGapX      float32 = 18
	masonryGapY      float32 = 26
	masonryPadX      float32 = 14
	masonryPadTop    float32 = 12
	masonryPadBottom float32 = 28
	masonryTextH     float32 = 42

	listRowH      float32 = 66
	listRowGap    float32 = 0
	listPadX      float32 = 0
	listPadTop    float32 = 4
	listPadBottom float32 = 22
)

// colHysteresis is how far past a column threshold the width must go
// before the column count follows, while the window is being resized.
const colHysteresis float32 = 18

// morphDur is how long tiles take to glide to their places after the column
// count changes. Short and decelerating: the grid settles at once, but every
// image is seen to move rather than to swap places.
const morphDur = 180 * time.Millisecond

// columns returns how many columns of at least minW, gap apart, fit avail,
// keeping the current count (stickyCols) until the width is colHysteresis
// beyond the point where it would change.
func (g *GalleryState) columns(avail, minW, gap float32) int {
	fit := func(w float32) int { return max(1, int((w+gap)/(minW+gap))) }
	cols := fit(avail)
	if prev := g.stickyCols; prev > 0 && cols != prev {
		if cols > prev && fit(avail-colHysteresis) <= prev {
			return prev
		}
		if cols < prev && fit(avail+colHysteresis) >= prev {
			// Narrower than prev columns allow: keep them only if they
			// still fit at a pinch (a column a few pixels under minW).
			if colW := (avail - gap*float32(prev-1)) / float32(prev); colW >= minW-colHysteresis {
				return prev
			}
		}
	}
	return cols
}

// startMorph makes the tiles drawn last frame glide from there to their new
// places (FLIP). shift is how far the view's top moved with the reflow, so a
// tile starts where it was on the screen. A change during a glide starts
// from where the tiles are drawn mid-way.
func (g *GalleryState) startMorph(shift float32) {
	if len(g.drawn) == 0 {
		return
	}
	if g.morphFrom == nil {
		g.morphFrom = make(map[int]ui.Rect, len(g.drawn))
	}
	clear(g.morphFrom)
	for i, r := range g.drawn {
		r.Y += shift
		g.morphFrom[i] = r
	}
	g.morphAt = time.Time{} // the frame that paints it starts the clock
}

// morphed returns where tile i, laid out at t, is drawn now.
func (g *GalleryState) morphed(i int, t TileRect, reduce bool) (x, y, w, h float32, moving bool) {
	x, y, w, h = t.X, t.Y, t.W, t.H
	if len(g.morphFrom) == 0 || reduce {
		return
	}
	k := float32(g.frameNow.Sub(g.morphAt)) / float32(morphDur)
	if k >= 1 {
		clear(g.morphFrom)
		return
	}
	from, ok := g.morphFrom[i]
	if !ok {
		return
	}
	e := 1 - (1-k)*(1-k)*(1-k) // ease-out cubic
	lerp := func(a, b float32) float32 { return a + (b-a)*e }
	return lerp(from.X, x), lerp(from.Y, y), lerp(from.W, w), lerp(from.H, h), true
}

// tileSpan returns the top and height of the card at visible position i, as
// the current layout places it.
func (g *GalleryState) tileSpan(i int) (y, h float32) {
	if g.layoutMode == ViewAdaptive {
		cols := max(1, g.cols)
		return adaptivePadTop + float32(i/cols)*(g.cardH+g.gapY), g.cardH + g.gapY
	}
	if i < len(g.tiles) {
		return g.tiles[i].Y, g.tiles[i].H + g.gapY
	}
	return 0, 0
}

// anchorAt returns the first card at the top edge y of the view, and how far
// down that card (0..1) the edge is.
func (g *GalleryState) anchorAt(y float32) (int, float32) {
	n := g.layoutCount
	if g.layoutMode == ViewAdaptive {
		cols := max(1, g.cols)
		step := g.cardH + g.gapY
		if step <= 0 {
			return -1, 0
		}
		row := int(max(0, y-adaptivePadTop) / step)
		i := min(row*cols, n-1)
		ty, th := g.tileSpan(i)
		return i, min(1, max(0, (y-ty)/th))
	}
	best := -1
	for i := 0; i < len(g.tiles) && i < n; i++ {
		t := g.tiles[i]
		if t.Y <= y && y < t.Y+t.H+g.gapY {
			best = i
			break
		}
		if best < 0 && t.Y >= y {
			best = i
		}
	}
	if best < 0 {
		return -1, 0
	}
	ty, th := g.tileSpan(best)
	if th <= 0 {
		return best, 0
	}
	return best, min(1, max(0, (y-ty)/th))
}

func (g *GalleryState) ensureLayout(width float32, mode ViewMode, thumbSize float32, rev uint64, indices []int) {
	showCaptions := g.app.showCaptions.Peek()
	if width < 220 {
		width = 780
	}
	if thumbSize < 90 {
		thumbSize = 90
	}
	if thumbSize > 240 {
		thumbSize = 240
	}
	if width == g.layoutWidth && thumbSize == g.layoutTile && mode == g.layoutMode &&
		showCaptions == g.layoutCaptions && rev == g.layoutRev && len(indices) == g.layoutCount {
		return
	}
	// A reflow of the same items (the window resized, the tile size or the
	// captions changed) keeps the image at the top of the view where it was,
	// as Photos and Finder do. Kept in pixels instead, the scroll offset lands
	// on other rows once the column count changes, and the whole grid seems
	// to jump with every column added or dropped.
	anchor, anchorFrac := -1, float32(0)
	reflow := mode == g.layoutMode && mode != ViewList && rev == g.layoutRev && len(indices) == g.layoutCount && g.layoutCount > 0
	// Column hysteresis applies while only the width changes: dragging the
	// window edge back and forth near a threshold does not flip the column
	// count (and every image's place) with each pixel.
	g.stickyCols = 0
	if reflow && thumbSize == g.layoutTile && showCaptions == g.layoutCaptions {
		g.stickyCols = g.cols
	}
	prevCols, prevTop := g.cols, g.lastVisY
	if reflow && g.lastVisY > 0 && g.scroll != nil {
		if g.anchorKeep >= 0 && abs32(g.lastVisY-g.anchorY) < 1 {
			// Still the same resize, not scrolled since: the same image,
			// or a drag across several column counts drifts row by row.
			anchor, anchorFrac = g.anchorKeep, g.anchorKeepFrac
		} else {
			anchor, anchorFrac = g.anchorAt(g.lastVisY)
		}
	}
	defer func() {
		if reflow && g.cols != prevCols {
			g.startMorph(g.lastVisY - prevTop)
		}
	}()
	defer func() {
		if anchor < 0 {
			return
		}
		y, h := g.tileSpan(anchor)
		top := max(0, y+anchorFrac*h)
		if top != g.lastVisY {
			// Applied after this layout, before the frame is painted.
			g.scroll.ScrollTo(0, top)
			g.lastVisY = top
		}
		g.anchorKeep, g.anchorKeepFrac, g.anchorY = anchor, anchorFrac, top
	}()
	g.layoutWidth = width
	g.layoutTile = thumbSize
	g.layoutMode = mode
	g.layoutCaptions = showCaptions
	g.layoutRev = rev
	g.layoutCount = len(indices)
	g.layoutIndices = indices

	if len(indices) == 0 {
		g.totalHeight = 400
		g.maxTileHeight = 100
		g.cols = 1
		g.tiles = g.tiles[:0]
		return
	}

	// O(1) analytic layout for List: zero per-item loop or TileRect slice!
	if mode == ViewList {
		g.rowW = max(260, width-listPadX*2)
		g.totalHeight = listPadTop + float32(len(indices))*(listRowH+listRowGap) + listPadBottom
		g.maxTileHeight = listRowH
		g.cols = 1
		return
	}

	// O(1) analytic layout for Adaptive: zero per-item loop or TileRect slice!
	if mode == ViewAdaptive {
		gapX, gapY, textH := adaptiveGapX, adaptiveGapY, adaptiveTextH
		if !showCaptions {
			gapX, gapY, textH = 12, 12, 0
		}
		avail := max(140, width-adaptivePadX*2)
		cols := g.columns(avail, max(178, thumbSize+34), gapX)
		colW := float32(int((avail - gapX*float32(cols-1)) / float32(cols)))
		cardH := colW*0.75 + textH
		g.cols = cols
		g.colW = colW
		g.cardH = cardH
		g.gapX = gapX
		g.gapY = gapY
		rows := (len(indices) + cols - 1) / cols
		g.totalHeight = adaptivePadTop + float32(rows)*(cardH+gapY) - gapY + adaptivePadBottom
		g.maxTileHeight = cardH
		return
	}

	// Masonry: shortest-column placement + O(1) Y-band spatial index (exact culling & hit-testing).
	gapX, gapY, textH := masonryGapX, masonryGapY, masonryTextH
	if !showCaptions {
		gapX, gapY, textH = 12, 12, 0
	}
	if cap(g.tiles) < len(indices) {
		g.tiles = make([]TileRect, len(indices))
	} else {
		g.tiles = g.tiles[:len(indices)]
	}
	if cap(g.visMark) < len(indices) {
		g.visMark = make([]uint32, len(indices))
	} else {
		g.visMark = g.visMark[:len(indices)]
	}

	avail := max(140, width-masonryPadX*2)
	cols := g.columns(avail, max(124, thumbSize), gapX)
	colW := float32(int((avail - gapX*float32(cols-1)) / float32(cols)))
	g.cols = cols
	g.colW = colW
	g.gapX = gapX
	g.gapY = gapY

	var colYBuf [16]float32
	colY := colYBuf[:0]
	if cols <= len(colYBuf) {
		colY = colYBuf[:cols]
	} else {
		colY = make([]float32, cols)
	}
	for c := range colY {
		colY[c] = masonryPadTop
	}

	var maxH float32
	assets := g.app.catalog.Assets
	for i, catIdx := range indices {
		bestCol := 0
		bestY := colY[0]
		for c := 1; c < cols; c++ {
			if colY[c] < bestY {
				bestY = colY[c]
				bestCol = c
			}
		}
		ratio := assets[catIdx].AspectRatio()
		cardH := colW/ratio + textH
		g.tiles[i] = TileRect{
			CatalogIdx: catIdx,
			X:          masonryPadX + float32(bestCol)*(colW+gapX),
			Y:          bestY,
			W:          colW,
			H:          cardH,
		}
		colY[bestCol] = bestY + cardH + gapY
		if cardH > maxH {
			maxH = cardH
		}
	}

	var bottom float32 = masonryPadTop + 200
	for _, y := range colY {
		if y > bottom {
			bottom = y
		}
	}
	g.totalHeight = bottom - gapY + masonryPadBottom
	g.maxTileHeight = maxH

	// Populate spatial Y-bands (reusing backing slices for zero allocs on resize).
	numBands := max(1, int(g.totalHeight/masonryBandH)+2)
	if cap(g.masonryBands) < numBands {
		old := g.masonryBands
		g.masonryBands = make([][]int, numBands)
		copy(g.masonryBands, old)
	} else {
		g.masonryBands = g.masonryBands[:numBands]
	}
	for b := range g.masonryBands {
		g.masonryBands[b] = g.masonryBands[b][:0]
	}
	for i := range g.tiles {
		t := g.tiles[i]
		b0 := max(0, int(t.Y/masonryBandH))
		b1 := min(numBands-1, int((t.Y+t.H)/masonryBandH))
		for b := b0; b <= b1; b++ {
			g.masonryBands[b] = append(g.masonryBands[b], i)
		}
	}
}

func (g *GalleryState) tileRectAt(visPos int) (TileRect, bool) {
	if visPos < 0 || visPos >= g.layoutCount {
		return TileRect{}, false
	}
	if g.layoutMode == ViewMasonry {
		if visPos >= len(g.tiles) {
			return TileRect{}, false
		}
		return g.tiles[visPos], true
	}
	catIdx := -1
	if visPos < len(g.layoutIndices) {
		catIdx = g.layoutIndices[visPos]
	}
	if g.layoutMode == ViewList {
		return TileRect{
			CatalogIdx: catIdx,
			X:          listPadX,
			Y:          listPadTop + float32(visPos)*(listRowH+listRowGap),
			W:          g.rowW,
			H:          listRowH,
		}, true
	}
	cols := max(1, g.cols)
	col := visPos % cols
	row := visPos / cols
	return TileRect{
		CatalogIdx: catIdx,
		X:          adaptivePadX + float32(col)*(g.colW+g.gapX),
		Y:          adaptivePadTop + float32(row)*(g.cardH+g.gapY),
		W:          g.colW,
		H:          g.cardH,
	}, true
}

// visibleRange computes O(1) visible index range for Adaptive and List modes.
func (g *GalleryState) visibleRange(localVis ui.Rect) (int, int) {
	n := g.layoutCount
	if n == 0 {
		return 0, 0
	}
	minY := localVis.Y - 120
	maxY := localVis.Y + localVis.H + 200

	if g.layoutMode == ViewList {
		stepY := listRowH + listRowGap
		start := max(0, int((minY-listPadTop)/stepY))
		end := min(n, max(0, int((maxY-listPadTop)/stepY)+1))
		if start > end {
			start = end
		}
		return start, end
	}

	cols := max(1, g.cols)
	stepY := g.cardH + g.gapY
	if stepY <= 0 {
		return 0, min(n, cols*4)
	}
	minRow := max(0, int((minY-adaptivePadTop-g.cardH)/stepY))
	maxRow := max(0, int((maxY-adaptivePadTop)/stepY)+1)
	start := min(n, minRow*cols)
	end := min(n, maxRow*cols)
	if start > end {
		start = end
	}
	return start, end
}

// collectMasonryVisible gathers exact visible tile indices in O(visible) via Y-band spatial index.
func (g *GalleryState) collectMasonryVisible(localVis ui.Rect) []int {
	g.visScratch = g.visScratch[:0]
	if len(g.masonryBands) == 0 || len(g.tiles) == 0 {
		return g.visScratch
	}
	minY := localVis.Y - 120
	maxY := localVis.Y + localVis.H + 200
	b0 := max(0, int(minY/masonryBandH))
	b1 := min(len(g.masonryBands)-1, max(0, int(maxY/masonryBandH)))
	if b0 > b1 {
		return g.visScratch
	}
	g.visMarkGen++
	gen := g.visMarkGen
	if gen == 0 {
		clear(g.visMark)
		g.visMarkGen = 1
		gen = 1
	}
	for b := b0; b <= b1; b++ {
		for _, idx := range g.masonryBands[b] {
			if g.visMark[idx] == gen {
				continue
			}
			g.visMark[idx] = gen
			t := g.tiles[idx]
			if t.Y+t.H >= minY && t.Y <= maxY {
				g.visScratch = append(g.visScratch, idx)
			}
		}
	}
	return g.visScratch
}

func swatchColor(name string, dark bool) s.Color {
	if dark {
		switch name {
		case "swatch-blue":
			return s.Hex("#202B3A")
		case "swatch-violet":
			return s.Hex("#2A223D")
		case "swatch-emerald":
			return s.Hex("#1A2E29")
		case "swatch-amber":
			return s.Hex("#33291B")
		case "swatch-rose":
			return s.Hex("#352028")
		default:
			return s.Hex("#222222")
		}
	}
	switch name {
	case "swatch-blue":
		return s.Hex("#DFE9F6")
	case "swatch-violet":
		return s.Hex("#EAE2F8")
	case "swatch-emerald":
		return s.Hex("#DCF1EA")
	case "swatch-amber":
		return s.Hex("#F6EBD7")
	case "swatch-rose":
		return s.Hex("#F7E1E7")
	default:
		return s.Hex("#F3F4F6")
	}
}

func (g *GalleryState) hitTest(x, y float32) (int, TileRect, bool) {
	if g.layoutCount == 0 {
		return -1, TileRect{}, false
	}
	if g.layoutMode == ViewList {
		if y < listPadTop {
			return -1, TileRect{}, false
		}
		idx := int((y - listPadTop) / (listRowH + listRowGap))
		if t, ok := g.tileRectAt(idx); ok && x >= t.X && x <= t.X+t.W && y >= t.Y && y <= t.Y+t.H {
			return idx, t, true
		}
		return -1, TileRect{}, false
	}
	if g.layoutMode == ViewAdaptive {
		if y < adaptivePadTop || x < adaptivePadX {
			return -1, TileRect{}, false
		}
		stepX := g.colW + g.gapX
		stepY := g.cardH + g.gapY
		if stepX <= 0 || stepY <= 0 {
			return -1, TileRect{}, false
		}
		col := int((x - adaptivePadX) / stepX)
		row := int((y - adaptivePadTop) / stepY)
		if col < 0 || col >= g.cols || row < 0 {
			return -1, TileRect{}, false
		}
		idx := row*g.cols + col
		if t, ok := g.tileRectAt(idx); ok && x >= t.X && x <= t.X+t.W && y >= t.Y && y <= t.Y+t.H {
			return idx, t, true
		}
		return -1, TileRect{}, false
	}

	// Masonry: O(1) lookup in the single spatial band containing y!
	if len(g.masonryBands) == 0 || y < 0 {
		return -1, TileRect{}, false
	}
	b := int(y / masonryBandH)
	if b < 0 || b >= len(g.masonryBands) {
		return -1, TileRect{}, false
	}
	for _, idx := range g.masonryBands[b] {
		t := g.tiles[idx]
		if x >= t.X && x <= t.X+t.W && y >= t.Y && y <= t.Y+t.H {
			return idx, t, true
		}
	}
	return -1, TileRect{}, false
}

// TileWindowRect returns a tile's image rect in window coordinates for Hero Lightbox fly-out/fly-back.
func (g *GalleryState) TileWindowRect(visPos int) (ui.Rect, bool) {
	t, ok := g.tileRectAt(visPos)
	if !ok {
		return ui.Rect{}, false
	}
	bounds := g.canvasEl.Bounds()
	if g.layoutMode == ViewList {
		return ui.Rect{
			X: bounds.X + t.X + 8,
			Y: bounds.Y + t.Y + 8,
			W: 48,
			H: 48,
		}, true
	}
	var textH float32
	if g.layoutCaptions {
		textH = adaptiveTextH
		if g.layoutMode == ViewMasonry {
			textH = masonryTextH
		}
	}
	return ui.Rect{
		X: bounds.X + t.X,
		Y: bounds.Y + t.Y,
		W: t.W,
		H: max(32, t.H-textH),
	}, true
}

func (g *GalleryState) ScrollToTile(visPos int) {
	t, ok := g.tileRectAt(visPos)
	if !ok {
		return
	}
	curY := g.scroll.Y()
	viewH := float32(640)
	if g.app.ctx != nil {
		if sz := g.app.ctx.Size().Peek(); sz.Height > 160 {
			viewH = sz.Height - 140
		}
	}
	if t.Y < curY+16 {
		target := max(float32(0), t.Y-20)
		g.scroll.ScrollTo(0, target, scrollGlide)
	} else if t.Y+t.H > curY+viewH-16 {
		target := max(float32(0), t.Y+t.H-viewH+28)
		g.scroll.ScrollTo(0, target, scrollGlide)
	}
}

func (g *GalleryState) StepSelection(dx, dy int, extend bool) {
	n := len(g.app.visibleIdx)
	if n == 0 {
		return
	}
	cur := g.app.primaryVis.Peek()
	if cur < 0 {
		g.app.SelectSingle(0)
		g.ScrollToTile(0)
		return
	}
	cols := max(1, g.cols)
	next := cur + dx + dy*cols
	if next < 0 {
		next = 0
	}
	if next >= n {
		next = n - 1
	}
	if extend {
		g.app.SelectRange(next)
	} else {
		g.app.SelectSingle(next)
	}
	g.ScrollToTile(next)
}

func (g *GalleryState) marqueeRect() ui.Rect {
	x0 := min(g.marqueeStart.X, g.marqueeCur.X)
	y0 := min(g.marqueeStart.Y, g.marqueeCur.Y)
	x1 := max(g.marqueeStart.X, g.marqueeCur.X)
	y1 := max(g.marqueeStart.Y, g.marqueeCur.Y)
	return ui.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
}

func rectsOverlap(a, b ui.Rect) bool {
	return a.X < b.X+b.W && a.X+a.W > b.X && a.Y < b.Y+b.H && a.Y+a.H > b.Y
}

func (g *GalleryState) updateMarqueeSelection() {
	mr := g.marqueeRect()
	clear(g.app.selectedSet)
	first := -1
	for k := range g.marqueeBase {
		g.app.selectedSet[k] = true
		if first < 0 || k < first {
			first = k
		}
	}
	query := ui.Rect{X: 0, Y: mr.Y - 120, W: g.layoutWidth, H: mr.H + 240}
	if g.layoutMode == ViewMasonry {
		for _, i := range g.collectMasonryVisible(query) {
			t := g.tiles[i]
			if rectsOverlap(mr, ui.Rect{X: t.X, Y: t.Y, W: t.W, H: t.H}) {
				g.app.selectedSet[i] = true
				if first < 0 || i < first {
					first = i
				}
			}
		}
	} else {
		start, end := g.visibleRange(query)
		for i := start; i < end; i++ {
			t, _ := g.tileRectAt(i)
			if rectsOverlap(mr, ui.Rect{X: t.X, Y: t.Y, W: t.W, H: t.H}) {
				g.app.selectedSet[i] = true
				if first < 0 || i < first {
					first = i
				}
			}
		}
	}
	g.app.primaryVis.Set(first)
	g.app.selectionRev.Update(func(v uint64) uint64 { return v + 1 })
}

func (g *GalleryState) shapeCached(p *ui.Painter, txt string, st s.Attr, maxW float32, kind uint8) shapedText {
	key := textShapeKey{txt: txt, maxW: int32(maxW + 0.5), kind: kind}
	if l, ok := g.shapeCache[key]; ok {
		return l
	}
	if len(g.shapeCache) >= 640 {
		clear(g.shapeCache)
	}
	layout := p.ShapeText(txt, st, maxW)
	ent := shapedText{
		width: layout.Width,
		draw: func(pt *ui.Painter, x, y float32, c s.Color) {
			pt.Text(layout, x, y, c)
		},
	}
	g.shapeCache[key] = ent
	return ent
}

func (g *GalleryState) dimsString(kind string, w, h uint32) string {
	if kind == "svg" {
		return "vector"
	}
	if w == 0 || h == 0 {
		return "—"
	}
	key := (uint64(w) << 32) | uint64(h)
	if cached, ok := g.dimsCache[key]; ok {
		return cached
	}
	if len(g.dimsCache) >= 512 {
		clear(g.dimsCache)
	}
	var buf [32]byte
	b := strconv.AppendUint(buf[:0], uint64(w), 10)
	b = append(b, '*')
	b = strconv.AppendUint(b, uint64(h), 10)
	str := string(b)
	g.dimsCache[key] = str
	return str
}

var upperKinds = map[string]string{
	"png":  "PNG",
	"jpg":  "JPG",
	"jpeg": "JPEG",
	"webp": "WEBP",
	"gif":  "GIF",
	"avif": "AVIF",
	"svg":  "SVG",
	"pdf":  "PDF",
	"heic": "HEIC",
	"jxl":  "JXL",
}

func upperKindLabel(kind string) string {
	if u, ok := upperKinds[kind]; ok {
		return u
	}
	return strings.ToUpper(kind)
}

func (g *GalleryState) Draw(p *ui.Painter, r ui.Rect) {
	_ = g.app.texRev.Get()
	_ = g.app.selectionRev.Get()
	_ = g.app.libraryRev.Get()
	rev := g.app.filterRev.Get()
	mode := g.app.viewMode.Get()
	tileSz := float32(g.app.tileSize.Get())
	showCaptions := g.app.showCaptions.Get()

	if g.app.catalog == nil || len(g.app.visibleIdx) == 0 {
		g.lastDrawnStart, g.lastDrawnEnd = 0, 0
		return
	}
	indices := g.app.visibleIdx
	g.ensureLayout(r.W, mode, tileSz, rev, indices)

	g.frameGen++
	g.app.texCache.BeginFrame(g.frameGen)

	// CRITICAL: p.Visible() is in WINDOW coordinates, while tile coords are ELEMENT-LOCAL.
	vis := p.Visible()
	localVis := ui.Rect{
		X: vis.X - r.X,
		Y: vis.Y - r.Y,
		W: vis.W,
		H: vis.H,
	}

	// Track scroll velocity direction for predictive ahead-of-scroll GPU prefetching.
	dy := localVis.Y - g.lastVisY
	if dy > 2 {
		g.scrollDir = 1
	} else if dy < -2 {
		g.scrollDir = -1
	}
	g.lastVisY = localVis.Y

	theme := p.Theme()
	dark := theme.Dark
	scale := p.Scale()
	if dark != g.shapeDark || scale != g.shapeScale {
		clear(g.shapeCache)
		g.shapeDark = dark
		g.shapeScale = scale
	}

	tok := DarkTokens
	if !dark {
		tok = LightTokens
	}
	assets := g.app.catalog.Assets

	const radius float32 = 4
	nameStyle := s.Of(s.FontSize(fsBody), s.TextColor(tok.Text))
	dimStyle := s.Of(s.FontSize(fsBadge), s.TextColor(tok.Muted))
	badgeColor := s.Hex("#232327")
	if dark {
		badgeColor = s.Hex("#d8d8d8")
	}
	badgeStyle := s.Of(s.FontSize(fsBadge), s.FontWeight(wMedium), s.TextColor(badgeColor))

	var textH float32
	if showCaptions {
		textH = adaptiveTextH
		if mode == ViewMasonry {
			textH = masonryTextH
		}
	}
	const cardRadius float32 = 6
	canHover := g.app.activeModal.Peek() == ModalNone && !g.app.lightbox.IsOpen()
	isSample := g.app.isSample()

	// hold records a drawn tile image for the place-switch hold (see holding).
	g.heldNext = g.heldNext[:0]
	hold := func(bmp *ui.Bitmap, rect ui.Rect, fill s.Color, cover bool, radius float32) {
		rect.X -= vis.X
		rect.Y -= vis.Y
		g.heldNext = append(g.heldNext, heldTile{bmp: bmp, rect: rect, fill: fill, cover: cover, radius: radius})
	}

	reduceMotion := p.ReduceMotion()
	g.frameNow = p.Now()
	if g.morphAt.IsZero() {
		g.morphAt = g.frameNow
	}
	morphing := false
	if g.drawnNext == nil {
		g.drawnNext = make(map[int]ui.Rect, 128)
	}
	clear(g.drawnNext)
	drawTile := func(i int, t TileRect) {
		catIdx := t.CatalogIdx
		if catIdx < 0 || catIdx >= len(assets) {
			return
		}
		asset := &assets[catIdx]
		isSel := g.app.selectedSet[i]
		isHov := canHover && i == g.hoveredVis

		drawX, drawY, drawW, drawH, moving := g.morphed(i, t, reduceMotion)
		if moving {
			morphing = true
		}
		g.drawnNext[i] = ui.Rect{X: drawX, Y: drawY, W: drawW, H: drawH}
		dimsStr := g.dimsString(string(asset.Kind), asset.Width, asset.Height)

		if mode == ViewList {
			rowRect := ui.Rect{X: r.X + drawX, Y: r.Y + drawY, W: drawW, H: drawH}
			if isSel {
				p.Fill(rowRect, tok.AccentBg, 0)
			} else if isHov {
				p.Fill(rowRect, tok.Hover, 6)
			}

			thumbRect := ui.Rect{X: rowRect.X + 14, Y: rowRect.Y + 9, W: 48, H: 48}
			p.Fill(thumbRect, swatchColor(asset.Swatch, dark), radius)
			if _, bad := g.app.failures[asset.ID]; bad || (!asset.ThumbnailReady && isSample) {
				placeholder(p, thumbRect, asset.Swatch, false, bad)
			} else if bmp, _, ok := g.app.texCache.Get(asset.ID, asset.SourcePath, asset.ThumbnailPath, 160, len(asset.Palette) == 0); ok {
				drawBitmapAt(p, false, bmp, thumbRect, radius, 1)
				hold(bmp, thumbRect, swatchColor(asset.Swatch, dark), false, radius)
			} else if ph := g.placeholder(asset); ph != nil {
				drawBitmapAt(p, false, ph, thumbRect, radius, 1)
				hold(ph, thumbRect, swatchColor(asset.Swatch, dark), false, radius)
			}

			if asset.Favorite {
				p.Icon(icons["heart.fill"], ui.Rect{X: thumbRect.X + 31, Y: thumbRect.Y + 31, W: 12, H: 12}, g.app.tokens().Text2)
			}
			textX := thumbRect.X + 68
			w := max(64, rowRect.W-285)
			p.Clip(ui.Rect{X: textX, Y: rowRect.Y, W: w, H: rowRect.H}, 0, func() {
				g.shapeCached(p, asset.Name, nameStyle, 2400, shapeKindName).draw(p, textX, rowRect.Y+9, tok.Text)
				g.shapeCached(p, dimsStr, dimStyle, 2400, shapeKindDim).draw(p, textX, rowRect.Y+25, tok.Muted)
				g.shapeCached(p, asset.RelativePath, dimStyle, 2400, shapeKindDim).draw(p, textX, rowRect.Y+41, tok.Muted)
			})
			date := asset.ModifiedAt
			if isSample {
				if sp := strings.IndexByte(date, ' '); sp >= 0 {
					date = date[:sp]
				}
			}
			kl := g.shapeCached(p, upperKindLabel(string(asset.Kind)), dimStyle, 160, shapeKindListMeta)
			kl.draw(p, rowRect.X+rowRect.W-194, rowRect.Y+25, tok.Text2)
			sl := g.shapeCached(p, FormatKB(asset.SizeKB), dimStyle, 160, shapeKindListMeta)
			sl.draw(p, rowRect.X+rowRect.W-134, rowRect.Y+25, tok.Text2)
			dl := g.shapeCached(p, date, dimStyle, 160, shapeKindListMeta)
			dl.draw(p, rowRect.X+rowRect.W-14-dl.width, rowRect.Y+25, tok.Text2)
			return
		}

		// Adaptive / Masonry card (Sooty-inspired Pure Gallery Mode + crisp no-dark-veil hover!)
		imgRect := ui.Rect{
			X: r.X + drawX,
			Y: r.Y + drawY,
			W: drawW,
			H: max(32, drawH-textH),
		}

		p.Fill(imgRect, swatchColor(asset.Swatch, dark), cardRadius)

		maxPx := texturePx(imgRect.W, imgRect.H, asset.Width, asset.Height, scale, mode == ViewMasonry)
		if _, failed := g.app.failures[asset.ID]; failed || (!asset.ThumbnailReady && isSample) {
			placeholder(p, imgRect, asset.Swatch, false, failed)
		} else if bmp, _, ok := g.app.texCache.Get(asset.ID, asset.SourcePath, asset.ThumbnailPath, maxPx, len(asset.Palette) == 0); ok {
			// Shown directly, as Photos / Eagle do: images are prepared ahead
			// (hover prefetch, first-frame wait, scroll prefetch) so there is
			// nothing to fade in. Only a tile whose image is not ready yet (a
			// very fast fling) shows its blurred placeholder meanwhile.
			drawBitmapAt(p, mode == ViewMasonry, bmp, imgRect, cardRadius, 1)
			hold(bmp, imgRect, swatchColor(asset.Swatch, dark), mode == ViewMasonry, cardRadius)
		} else if ph := g.placeholder(asset); ph != nil {
			drawBitmapAt(p, mode == ViewMasonry, ph, imgRect, cardRadius, 1)
			hold(ph, imgRect, swatchColor(asset.Swatch, dark), mode == ViewMasonry, cardRadius)
		} else {
			hold(nil, imgRect, swatchColor(asset.Swatch, dark), false, cardRadius)
		}

		// Format badge only shown in Caption mode (or on hover in Pure mode) — keeps gallery pristine!
		if showCaptions || isHov {
			kindLabel := upperKindLabel(string(asset.Kind))
			bl := g.shapeCached(p, kindLabel, badgeStyle, 64, shapeKindBadge)
			pill := ui.Rect{X: imgRect.X + 6, Y: imgRect.Y + 6, W: bl.width + 10, H: 16}
			pillBg := s.RGBA(255, 255, 255, .86)
			pillFg := s.Hex("#202024")
			if dark {
				pillBg = s.RGBA(24, 24, 28, .78)
				pillFg = s.Hex("#E4E4E8")
			}
			p.Fill(pill, pillBg, 4)
			bl.draw(p, pill.X+5, pill.Y+2, pillFg)
		}
		if asset.Favorite && imgRect.W >= 40 && imgRect.H >= 28 {
			drawFavoriteBadge(p, imgRect, dark)
		}
		if asset.Kind.IsVideo() && imgRect.W >= 40 && imgRect.H >= 28 {
			g.drawVideoBadge(p, asset, imgRect, badgeStyle)
		}

		// Sooty-style crisp hover: zero dark color-muddying veil over the image!
		// Instead: floating translucent corner quick-expand pill + floating filename chip in Pure mode.
		if isHov {
			btnBg := s.RGBA(255, 255, 255, .90)
			btnFg := s.Hex("#1A1A1E")
			if dark {
				btnBg = s.RGBA(24, 24, 28, .82)
				btnFg = s.Hex("#F4F4F6")
			}
			expBtn := ui.Rect{X: imgRect.X + imgRect.W - 28, Y: imgRect.Y + 6, W: 22, H: 22}
			p.Fill(expBtn, btnBg, 5)
			p.Icon(icons["Maximize2"], ui.Rect{X: expBtn.X + 5, Y: expBtn.Y + 5, W: 12, H: 12}, btnFg)

			if !showCaptions {
				lbl := g.shapeCached(p, asset.Name, nameStyle, max(40, imgRect.W-36), shapeKindName)
				chipW := min(imgRect.W-12, lbl.width+14)
				chip := ui.Rect{X: imgRect.X + 6, Y: imgRect.Y + imgRect.H - 24, W: chipW, H: 18}
				p.Fill(chip, btnBg, 4)
				p.Clip(chip, 4, func() {
					lbl.draw(p, chip.X+7, chip.Y+2, btnFg)
				})
			}
		}
		if isSel {
			p.Border(imgRect, tok.Accent, 2, cardRadius)
		} else if isHov {
			hovBorder := s.RGBA(0, 0, 0, .20)
			if dark {
				hovBorder = s.RGBA(255, 255, 255, .30)
			}
			p.Border(imgRect, hovBorder, 1.25, cardRadius)
		}

		// Optional 2-line footer (only when Caption Mode is toggled on)
		if showCaptions {
			lbl := g.shapeCached(p, asset.Name, nameStyle, drawW-2, shapeKindName)
			labelX, dimX := r.X+drawX, r.X+drawX
			if mode == ViewAdaptive {
				labelX += (drawW - lbl.width) / 2
			}
			lbl.draw(p, labelX, imgRect.Y+imgRect.H+7, tok.Text)
			dimL := g.shapeCached(p, dimsStr, dimStyle, drawW-2, shapeKindDim)
			if mode == ViewAdaptive {
				dimX += (drawW - dimL.width) / 2
			}
			dimL.draw(p, dimX, imgRect.Y+imgRect.H+24, tok.Muted)
		}
	}

	// A new place opened: hold the previous place's tiles on screen until the
	// new first screen is complete (see GalleryState.holding).
	if g.gateNext {
		g.gateNext = false
		if !isSample && len(g.held) > 0 {
			g.holding = true
			g.holdUntil = time.Now().Add(maxHold)
		}
	}
	if g.holding {
		missing := 0
		request := func(t TileRect) {
			catIdx := t.CatalogIdx
			if catIdx < 0 || catIdx >= len(assets) {
				return
			}
			a := &assets[catIdx]
			if _, failed := g.app.failures[a.ID]; failed {
				return
			}
			px := 160
			if mode != ViewList {
				px = texturePx(t.W, max(32, t.H-textH), a.Width, a.Height, scale, mode == ViewMasonry)
			}
			if _, _, ok := g.app.texCache.Get(a.ID, a.SourcePath, a.ThumbnailPath, px, len(a.Palette) == 0); !ok {
				missing++
			}
		}
		var s0, s1 int
		if mode == ViewMasonry {
			s0, s1 = len(g.app.visibleIdx), 0
			for _, idx := range g.collectMasonryVisible(localVis) {
				request(g.tiles[idx])
				s0, s1 = min(s0, idx), max(s1, idx+1)
			}
		} else {
			s0, s1 = g.visibleRange(localVis)
			for i := s0; i < s1; i++ {
				t, _ := g.tileRectAt(i)
				request(t)
			}
		}
		if j := g.app.activeJob; j != nil && s0 < s1 && s1 <= len(g.app.visibleIDs) {
			j.prioritize(g.app.visibleIDs[s0:s1]) // generate the new place's thumbnails first
		}
		// The scroll reset to the top lands a frame after the switch: only a
		// complete screen at the top ends the hold.
		atTop := localVis.Y < 1
		if (missing == 0 && atTop) || !time.Now().Before(g.holdUntil) {
			g.holding = false
		} else {
			for _, h := range g.held {
				rr := ui.Rect{X: vis.X + h.rect.X, Y: vis.Y + h.rect.Y, W: h.rect.W, H: h.rect.H}
				p.Fill(rr, h.fill, h.radius)
				if h.bmp != nil {
					drawBitmapAt(p, h.cover, h.bmp, rr, h.radius, 1)
				}
			}
			p.AnimationFrame() // check again next frame (decodes also bump texRev)
			return
		}
	}

	var start, end int
	if mode == ViewMasonry {
		visList := g.collectMasonryVisible(localVis)
		if len(visList) > 0 {
			minIdx, maxIdx := visList[0], visList[0]
			for _, idx := range visList {
				if idx < minIdx {
					minIdx = idx
				}
				if idx > maxIdx {
					maxIdx = idx
				}
				drawTile(idx, g.tiles[idx])
			}
			start, end = minIdx, maxIdx+1
		}
	} else {
		start, end = g.visibleRange(localVis)
		for i := start; i < end; i++ {
			t, _ := g.tileRectAt(i)
			drawTile(i, t)
		}
	}

	g.lastDrawnStart, g.lastDrawnEnd = start, end
	g.drawn, g.drawnNext = g.drawnNext, g.drawn
	if morphing {
		p.AnimationFrame()
	}
	if j := g.app.activeJob; j != nil && end <= len(g.app.visibleIDs) && (start != g.lastPrioStart || end != g.lastPrioEnd) {
		g.lastPrioStart, g.lastPrioEnd = start, end
		j.prioritize(g.app.visibleIDs[start:end])
	}

	// Scroll prefetch, so scrolled-in tiles already have their images: about 1.5
	// screens ahead in the scroll direction and a third behind — what fits the
	// texture budget next to the visible screen and a hovered place (a screen is
	// ~25-40 MB of textures) without evicting either. Nearest first. Only a
	// fling faster than the decoders can follow shows placeholders.
	if !isSample && end > start {
		visCount := end - start
		ahead := min(72, max(12, visCount*3/2))
		behind := min(24, max(4, visCount/3))
		var near []int // tile indices, nearest first
		if g.scrollDir < 0 {
			for i := start - 1; i >= max(0, start-ahead); i-- {
				near = append(near, i)
			}
			for i := end; i < min(g.layoutCount, end+behind); i++ {
				near = append(near, i)
			}
		} else {
			for i := end; i < min(g.layoutCount, end+ahead); i++ {
				near = append(near, i)
			}
			for i := start - 1; i >= max(0, start-behind); i-- {
				near = append(near, i)
			}
		}
		// The prefetch queue is LIFO: push the farthest first.
		for k := len(near) - 1; k >= 0; k-- {
			i := near[k]
			catIdx := indices[i]
			if catIdx < 0 || catIdx >= len(assets) {
				continue
			}
			a := &assets[catIdx]
			prefetchMaxPx := 160
			switch mode {
			case ViewMasonry:
				prefetchMaxPx = texturePx(g.colW, g.colW/a.AspectRatio(), a.Width, a.Height, scale, true)
			case ViewAdaptive:
				prefetchMaxPx = texturePx(g.colW, g.colW*0.75, a.Width, a.Height, scale, false)
			}
			if _, failed := g.app.failures[a.ID]; !failed {
				g.app.texCache.Prefetch(a.ID, a.SourcePath, a.ThumbnailPath, prefetchMaxPx, len(a.Palette) == 0)
			}
		}
	}

	g.held, g.heldNext = g.heldNext, g.held

	if g.marqueeActive {
		mr := g.marqueeRect()
		drawMR := ui.Rect{X: r.X + mr.X, Y: r.Y + mr.Y, W: mr.W, H: mr.H}
		p.Fill(drawMR, s.RGBA(47, 128, 255, 0.16), 3)
		p.Border(drawMR, tok.Accent, 1.2, 3)
	}

}

// maxHold caps how long a newly opened place keeps the previous one on screen
// while its first screen decodes (normally 1-3 frames: thumbnails are JPEG and
// prefetched on hover). It stays under ~100-150 ms, where a response still
// feels immediate; past it the new place shows and late tiles fill in.
const maxHold = 140 * time.Millisecond

// placeholder returns the asset's blurred ThumbHash, shown only while its
// image has not been decoded yet.
func (g *GalleryState) placeholder(asset *library.AssetRecord) *ui.Bitmap {
	if asset.ThumbHash == "" || g.app.thumbHashes == nil {
		return nil
	}
	return g.app.thumbHashes.Get(asset.ThumbHash)
}

// drawBitmapFade draws bmp into imgRect, cover-cropped or contained. Images
// are shown directly (loadedAt and reduceMotion are kept for callers).
func drawBitmapFade(p *ui.Painter, cover bool, bmp *ui.Bitmap, imgRect ui.Rect, radius float32, _ time.Time, _ bool) bool {
	drawBitmapAt(p, cover, bmp, imgRect, radius, 1)
	return false
}

func drawBitmapAt(p *ui.Painter, cover bool, bmp *ui.Bitmap, imgRect ui.Rect, radius, alpha float32) {
	bw, bh := bmp.Size()
	if bw <= 0 || bh <= 0 || alpha <= 0.001 {
		return
	}
	srcRect := ui.Rect{X: 0, Y: 0, W: float32(bw), H: float32(bh)}
	dstRect := coverFitRect(float32(bw), float32(bh), imgRect)
	if !cover {
		ratio := min(imgRect.W/float32(bw), imgRect.H/float32(bh))
		w, h := float32(bw)*ratio, float32(bh)*ratio
		dstRect = ui.Rect{X: imgRect.X + (imgRect.W-w)/2, Y: imgRect.Y + (imgRect.H-h)/2, W: w, H: h}
	}
	p.Clip(imgRect, radius, func() {
		if alpha < 0.999 {
			p.ImageRegion(bmp, srcRect, dstRect, ui.ImageOptions{Tint: s.RGBA(255, 255, 255, alpha)})
		} else {
			p.ImageRegion(bmp, srcRect, dstRect)
		}
	})
}

// texturePx returns the long edge (in pixels) a texture must be decoded at to
// fill a dispW x dispH point box at the display scale without upscaling: the
// box is covered (masonry, which crops) or contained (adaptive, inspector).
// For a long screenshot in a masonry column this is driven by the column WIDTH,
// so the decode is tall enough to keep text legible. Rounded up to 64 px so
// small layout changes share one texture.
func texturePx(dispW, dispH float32, srcW, srcH uint32, scale float32, cover bool) int {
	if scale <= 0 {
		scale = 1
	}
	need := max(dispW, dispH) * scale
	if srcW > 0 && srcH > 0 {
		kw, kh := dispW/float32(srcW), dispH/float32(srcH)
		k := min(kw, kh)
		if cover {
			k = max(kw, kh)
		}
		need = k * float32(max(srcW, srcH)) * scale
	}
	px := (int(need) + 63) / 64 * 64
	return min(max(px, 128), 6144)
}

func coverFitRect(srcW, srcH float32, dst ui.Rect) ui.Rect {
	if srcW <= 0 || srcH <= 0 || dst.W <= 0 || dst.H <= 0 {
		return dst
	}
	srcAR := srcW / srcH
	dstAR := dst.W / dst.H
	if srcAR > dstAR {
		w := dst.H * srcAR
		return ui.Rect{X: dst.X - (w-dst.W)/2, Y: dst.Y, W: w, H: dst.H}
	}
	h := dst.W / srcAR
	if srcAR < 0.5 {
		// Long screenshots / articles: show their beginning (title, first lines)
		// instead of an arbitrary middle slice.
		return ui.Rect{X: dst.X, Y: dst.Y, W: dst.W, H: h}
	}
	return ui.Rect{X: dst.X, Y: dst.Y - (h-dst.H)/2, W: dst.W, H: h}
}

// Render builds the scrollable virtualized Metal GPU gallery matching original Picman's interactions.
func (g *GalleryState) Render() {
	ui.Show(func() bool {
		_ = g.app.filterRev.Get()
		_ = g.app.libraryRev.Get()
		return g.app.catalog == nil || len(g.app.visibleIdx) == 0
	}, func() {
		ui.Column().
			Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(10), s.Padding(40)).
			Children(func() {
				RenderSymbol("FolderOpen", 44, g.app.tokens().Muted, "")
				ui.Text("这里还没有素材").Style(s.FontSize(fsTitle), s.FontWeight(wSemibold))
				ui.Text("打开包含 PNG、JPG、HEIC、WEBP、SVG、GIF、AVIF 或 PDF 的文件夹。").
					Style(s.FontSize(fsBody), s.TextColor(s.Palette.TextMuted))
				ui.Box().Style(s.Height(4))
				ui.Row().Label("打开图片文件夹").Style(s.Background(g.app.tokens().Accent), s.Height(30), s.Align(s.Center), s.Cursor(s.CursorPointer), s.Gap(6), s.Radius(rSM), s.Padding(0, 14)).OnClick(g.app.PickAndOpenLibrary).Children(func() {
					RenderSymbol("FolderOpen", 14, s.Hex("#ffffff"), "")
					ui.Text("打开图片文件夹").Style(s.FontSize(fsBody), s.TextColor(s.Hex("#ffffff")))
				})
			})
	})

	ui.Show(func() bool {
		_ = g.app.filterRev.Get()
		_ = g.app.libraryRev.Get()
		return g.app.catalog != nil && len(g.app.visibleIdx) > 0
	}, func() {
		// Switching folder / tag / section: the new place starts at its top and
		// its first frame waits briefly for its images (see gateNext), so it
		// appears directly and complete — no fade, no tiles popping in.
		g.gateNext = true // a library just opened (or the grid came back): first frame complete
		type navKey struct {
			sec         NavSection
			folder, tag string
		}
		ui.Watch(func() navKey {
			return navKey{g.app.navSection.Get(), g.app.activeFolder.Get(), g.app.activeTag.Get()}
		}, func(v, prev navKey) {
			if v == prev {
				return
			}
			g.scroll.ScrollTo(0, 0)
			g.gateNext = true
		})
		ui.ScrollView().
			TrackScroll(g.scroll).
			Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).
			OnPinch(func(ev ui.Pinch) {
				if ev.Scale <= 0 {
					return
				}
				next := g.app.tileSize.Peek() * float64(ev.Scale)
				if next < 90 {
					next = 90
				}
				if next > 240 {
					next = 240
				}
				g.app.tileSize.Set(next)
				g.app.ScheduleSavePrefs()
			}).
			OnFileDrop(func(files []string) {
				g.app.OpenCollectForFiles(files)
			}).
			Children(func() {
				el := ui.Box().
					Style(s.Width(s.Fill)).
					Style(s.Height(func() s.Length {
						rev := g.app.filterRev.Get()
						mode := g.app.viewMode.Get()
						tileSz := float32(g.app.tileSize.Get())
						_ = g.app.showCaptions.Get()
						w := g.app.ctx.Size().Get().Width - g.app.EffectiveSidebarWidth()
						if g.app.inspectorOpen.Get() {
							w -= 5 + float32(g.app.inspectorWidth.Get())
						}
						w = max(w, 180)

						g.ensureLayout(w, mode, tileSz, rev, g.app.visibleIdx)
						return s.Px(g.totalHeight)
					})).
					Draw(g.Draw).
					DragFrom(func() any {
						if g.marqueeActive {
							return nil
						}
						ids := g.app.SelectedAssetIDs()
						if len(ids) == 0 {
							return nil
						}
						g.pendingSingleVis = -1
						return assetDragPayload{IDs: ids}
					}).
					DragDataFrom(func() transfer.Data {
						if g.marqueeActive {
							return transfer.Data{}
						}
						paths := g.app.SelectedFilePaths()
						if len(paths) == 0 {
							return transfer.Data{}
						}
						g.pendingSingleVis = -1
						data, err := transfer.FileData(paths...)
						if err != nil {
							return transfer.Data{}
						}
						g.drawDragPicture(g.pressedVis)
						return data
					}, g.dragOptions()).
					ContextMenu(func(m *ui.Menu) {
						count := len(g.app.selectedSet)
						if count == 0 {
							m.Item("打开图片文件夹…").OnClick(g.app.PickAndOpenLibrary)
							m.Item("刷新资源库").OnClick(func() { g.app.RescanCurrentLibrary() })
							m.Item("粘贴剪贴板图片").OnClick(g.app.PasteFromClipboard)
							m.Item("播放幻灯片").Shortcut(0, ui.KeyP).OnClick(g.app.lightbox.StartSlideshow)
							m.Item("查找相似与重复图片").OnClick(g.app.OpenDuplicates)
							return
						}
						if count == 1 {
							m.Item("查看大图").OnClick(func() {
								vp := g.app.primaryVis.Peek()
								if rect, ok := g.TileWindowRect(vp); ok {
									g.app.lightbox.Open(vp, rect)
								}
							})
							m.Item("Quick Look 预览").Shortcut(0, ui.KeySpace).OnClick(g.app.QuickLookPrimary)
							m.Item("在 Finder 中显示").OnClick(g.app.RevealPrimaryInFinder)
							m.Item("复制原图").Shortcut(ui.Cmd, ui.KeyC).OnClick(g.app.CopyPrimaryToClipboard)
							m.Item("分享…").OnClick(g.app.ShareSelected)
							m.Item("隔空投送…").OnClick(g.app.AirDropSelected)
							m.Item("发到手机…").OnClick(g.app.OpenPhoneTransfer)
							if g.app.selectionHasJXL() {
								m.Item("以 JPEG 格式分享…").OnClick(g.app.ShareSelectedAsJPEG)
							}
							m.Separator()
							m.Item("识别文字").OnClick(func() {
								if _, idx := g.app.PrimaryAsset(); idx >= 0 {
									g.app.StartVisionOCRForIndex(idx)
								}
							})
							m.Item("重命名…").OnClick(func() {
								if asset, _ := g.app.PrimaryAsset(); asset != nil {
									g.app.modalInput.Set(asset.Name)
									g.app.activeModal.Set(ModalRename)
								}
							})
						} else {
							m.Item(fmt.Sprintf("分享所选 (%d)…", count)).OnClick(g.app.ShareSelected)
							if g.app.selectionHasJXL() {
								m.Item("以 JPEG 格式分享…").OnClick(g.app.ShareSelectedAsJPEG)
							}
						}
						m.Item(fmt.Sprintf("收藏 / 取消收藏 (%d)", count)).OnClick(g.app.ToggleFavoriteSelected)
						m.Submenu("评分", func(sm *ui.Menu) {
							for n := 5; n >= 1; n-- {
								stars := n
								sm.Item(starsText(stars)).Shortcut(0, []ui.Key{ui.Key0, ui.Key1, ui.Key2, ui.Key3, ui.Key4, ui.Key5}[stars]).OnClick(func() { g.app.SetRatingSelected(stars) })
							}
							sm.Separator()
							sm.Item("清除评分").Shortcut(0, ui.Key0).OnClick(func() { g.app.SetRatingSelected(0) })
						})
						m.Item("移动到文件夹…").OnClick(func() {
							g.app.modalFolder.Set("/")
							g.app.openMove()
						})
						m.Submenu("旋转图片", func(sm *ui.Menu) {
							sm.Item("向左旋转 90°").OnClick(func() { g.app.RotateSelected(3) })
							sm.Item("向右旋转 90°").OnClick(func() { g.app.RotateSelected(1) })
							sm.Item("旋转 180°").OnClick(func() { g.app.RotateSelected(2) })
						})
						m.Item(fmt.Sprintf("压缩图片 (%d)…", count)).OnClick(g.app.OpenCompressSelection)
						m.Item("调整尺寸与格式…").OnClick(func() {
							g.app.activeModal.Set(ModalBatch)
						})
						m.Item(fmt.Sprintf("导出副本 (%d)…", count)).OnClick(g.app.OpenExport)
						m.Item("从这里播放幻灯片").Shortcut(0, ui.KeyP).OnClick(g.app.lightbox.StartSlideshow)
						m.Separator()
						m.Item(fmt.Sprintf("移到回收站 (%d)", count)).Danger().OnClick(g.app.TrashSelected)
					}).
					OnPointerMove(func(x, y float32) {
						idx, _, ok := g.hitTest(x, y)
						if !ok {
							idx = -1
						}
						if idx != g.hoveredVis {
							g.hoveredVis = idx
							g.canvasEl.Repaint()
						}
					}).
					OnHover(func(in bool) {
						if !in && g.hoveredVis != -1 {
							g.hoveredVis = -1
							g.canvasEl.Repaint()
						}
					}).
					OnPointer(func(ev ui.PointerEvent) {
						switch ev.Kind {
						case ui.PointerMove:
							if g.marqueeActive {
								g.marqueeCur = ui.Point{X: ev.X, Y: ev.Y}
								g.updateMarqueeSelection()
								g.canvasEl.Repaint()
								return
							}
							idx, _, ok := g.hitTest(ev.X, ev.Y)
							if !ok {
								idx = -1
							}
							// Only repaint when hovered tile actually changed!
							if idx != g.hoveredVis {
								g.hoveredVis = idx
								g.canvasEl.Repaint()
							}
						case ui.PointerPress:
							g.app.sortOpen.Set(false)
							g.app.filterOpen.Set(false)
							idx, _, ok := g.hitTest(ev.X, ev.Y)
							g.pressedVis = -1
							if ok {
								g.pressedVis = idx
							}
							if ev.Button == 1 {
								if ok && !g.app.selectedSet[idx] {
									g.app.SelectSingle(idx)
								}
								return
							}
							if ev.Button != 0 {
								return
							}
							if !ok {
								g.pendingSingleVis = -1
								if ev.Mods&(ui.Cmd|ui.Shift) == 0 {
									g.app.ClearSelection()
									g.marqueeBase = nil
								} else {
									g.marqueeBase = make(map[int]bool, len(g.app.selectedSet))
									for k := range g.app.selectedSet {
										g.marqueeBase[k] = true
									}
								}
								g.marqueeActive = true
								g.marqueeStart = ui.Point{X: ev.X, Y: ev.Y}
								g.marqueeCur = g.marqueeStart
								return
							}
							if ev.Mods&ui.Shift != 0 {
								g.pendingSingleVis = -1
								g.app.SelectRange(idx)
								return
							}
							if ev.Mods&ui.Cmd != 0 {
								g.pendingSingleVis = -1
								g.app.ToggleSelect(idx)
								return
							}
							// Preserve multi-selection on press so dragging any selected tile drags ALL selected assets!
							if ev.Clicks < 2 && len(g.app.selectedSet) > 1 && g.app.selectedSet[idx] {
								g.pendingSingleVis = idx
								return
							}
							g.pendingSingleVis = -1
							g.app.SelectSingle(idx)
							if ev.Clicks >= 2 {
								if rect, ok := g.TileWindowRect(idx); ok {
									g.app.lightbox.Open(idx, rect)
								}
							}
						case ui.PointerRelease:
							if g.marqueeActive {
								g.marqueeActive = false
								g.marqueeBase = nil
								g.app.selectionRev.Update(func(v uint64) uint64 { return v + 1 })
								g.canvasEl.Repaint()
							} else if g.pendingSingleVis >= 0 {
								idx := g.pendingSingleVis
								g.pendingSingleVis = -1
								g.app.SelectSingle(idx)
							}
						case ui.PointerCancel:
							g.pendingSingleVis = -1
							if g.marqueeActive {
								g.marqueeActive = false
								g.marqueeBase = nil
								g.canvasEl.Repaint()
							}
						}
					})
				g.canvasEl = el
				ui.Effect(func() {
					_ = g.app.texRev.Get()
					_ = g.app.filterRev.Get()
					_ = g.app.libraryRev.Get()
					_ = g.app.selectionRev.Get()
					_ = g.app.themePref.Get()
					_ = g.app.showCaptions.Get()
					_ = g.app.viewMode.Get()
					_ = g.app.tileSize.Get()
					el.Repaint()
				})
			})
	})
}

func abs32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

// drawFavoriteBadge marks a favorite in the tile's corner, quietly: a small
// heart on the same frosted chip as the file type, not a red one.
func drawFavoriteBadge(p *ui.Painter, img ui.Rect, dark bool) {
	bg, fg := s.RGBA(255, 255, 255, .86), s.Hex("#3A3A40")
	if dark {
		bg, fg = s.RGBA(24, 24, 28, .78), s.Hex("#D8D8DE")
	}
	chip := ui.Rect{X: img.X + img.W - 24, Y: img.Y + img.H - 22, W: 18, H: 16}
	p.Fill(chip, bg, 4)
	p.Icon(icons["heart.fill"], ui.Rect{X: chip.X + 4, Y: chip.Y + 3, W: 10, H: 10}, fg)
}
