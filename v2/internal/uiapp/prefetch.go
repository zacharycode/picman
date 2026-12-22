package uiapp

import (
	"time"
)

// Places open with their images already decoded, as in Photos or Eagle:
// resting the pointer on a sidebar row for hoverPrefetchDelay decodes that
// place's first screen in the background, so by the time the click lands the
// grid can be drawn complete. The delay keeps a pointer just passing over the
// sidebar from queueing work.
const hoverPrefetchDelay = 60 * time.Millisecond

// hoverPrefetch returns an OnHover handler for the sidebar row of a place;
// place reports where a click on the row would go.
func (a *AppState) hoverPrefetch(place func() (NavSection, string, string)) func(bool) {
	return func(in bool) {
		a.hoverSeq++
		if !in || a.ctx == nil {
			return
		}
		seq, ctx := a.hoverSeq, a.ctx
		time.AfterFunc(hoverPrefetchDelay, func() {
			ctx.Post(func() {
				if seq == a.hoverSeq {
					a.prefetchPlace(place())
				}
			})
		})
	}
}

// prefetchPlace decodes the first screen of a place (with the current search,
// filters and sort) at the sizes the gallery will draw it.
func (a *AppState) prefetchPlace(nav NavSection, folder, tag string) {
	if a.catalog == nil || a.isSample() || nav == NavTrash || nav == NavDuplicates {
		return
	}
	if nav == a.navSection.Peek() && folder == a.activeFolder.Peek() && tag == a.activeTag.Peek() {
		return // already on screen
	}
	if a.sortOrderCat != a.catalog {
		a.sortOrder = a.sortOrder[:0]
		a.sortOrderCat = a.catalog
	}
	a.sortOrder, _ = a.catalog.SortedOrder(a.sortOrder, a.sortField.Peek(), a.sortDesc.Peek())
	idx := a.catalog.FilterOrdered(a.filterQuery(nav, folder, tag), a.sortOrder, nil)
	a.gallery.prefetchFirstScreen(idx)
}

// prefetchFirstScreen queues decodes for the tiles a fresh layout of indices
// would show at the top of the current gallery, nearest first. It mirrors the
// layout rules (masonry shortest-column placement, adaptive rows, list rows)
// with the current column width.
func (g *GalleryState) prefetchFirstScreen(indices []int) {
	a := g.app
	if len(indices) == 0 || g.colW <= 0 && g.layoutMode != ViewList {
		return
	}
	viewH := float32(700)
	if a.ctx != nil {
		viewH = max(200, a.ctx.Size().Peek().Height-TopBarHeight-40)
	}
	scale := g.shapeScale
	if scale <= 0 {
		scale = 2
	}
	assets := a.catalog.Assets
	type job struct {
		catIdx int
		px     int
	}
	var jobs []job
	switch g.layoutMode {
	case ViewMasonry:
		textH := float32(0)
		if g.layoutCaptions {
			textH = masonryTextH
		}
		cols := max(1, g.cols)
		colY := make([]float32, cols)
		for c := range colY {
			colY[c] = masonryPadTop
		}
		for _, ci := range indices {
			best := 0
			for c := 1; c < cols; c++ {
				if colY[c] < colY[best] {
					best = c
				}
			}
			if colY[best] > viewH {
				break // every column is past the first screen
			}
			r := &assets[ci]
			imgH := g.colW / r.AspectRatio()
			colY[best] += imgH + textH + g.gapY
			jobs = append(jobs, job{ci, texturePx(g.colW, imgH, r.Width, r.Height, scale, true)})
		}
	case ViewAdaptive:
		cols := max(1, g.cols)
		rows := int(viewH/max(1, g.cardH+g.gapY)) + 1
		for i, ci := range indices {
			if i >= rows*cols {
				break
			}
			r := &assets[ci]
			jobs = append(jobs, job{ci, texturePx(g.colW, g.colW*0.75, r.Width, r.Height, scale, false)})
		}
	default:
		rows := int(viewH/(listRowH+listRowGap)) + 1
		for i, ci := range indices {
			if i >= rows {
				break
			}
			jobs = append(jobs, job{ci, 160})
		}
	}
	// The prefetch queue is LIFO: push the last tile first so the top-left
	// tiles decode first.
	for k := len(jobs) - 1; k >= 0; k-- {
		r := &assets[jobs[k].catIdx]
		if _, failed := a.failures[r.ID]; failed {
			continue
		}
		a.texCache.Prefetch(r.ID, r.SourcePath, r.ThumbnailPath, jobs[k].px, len(r.Palette) == 0)
	}
}
