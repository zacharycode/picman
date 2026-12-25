package uiapp

import (
	"fmt"
	"sort"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"picman/internal/imaging"
	"picman/internal/library"
	"picman/internal/protocol"
)

// Storage: where the originals' space goes and how to win it back, as the
// storage managers of Google Photos, iCloud and CleanMyMac show it. The
// settings page charts the library by format, suggests what to shrink —
// large files, oversized images, PNGs and JPGs that convert to JPEG XL —
// lists the largest files, and opens them in the grid (a storage view) or
// straight in the compression dialog.

// storageSizeSteps are the sizes, in MB, a file counts as large from.
var storageSizeSteps = []int{2, 5, 10, 20, 50}

// storageEdgeSteps are the longest sides, in pixels, an image counts as
// oversized from.
var storageEdgeSteps = []int{3000, 4000, 6000, 8000}

func storageSizeNames() []string {
	names := make([]string, len(storageSizeSteps))
	for i, n := range storageSizeSteps {
		names[i] = fmt.Sprintf("≥ %d MB", n)
	}
	return names
}

func storageEdgeNames() []string {
	names := make([]string, len(storageEdgeSteps))
	for i, n := range storageEdgeSteps {
		names[i] = fmt.Sprintf("> %d px", n)
	}
	return names
}

// stepOf is the step of steps named name, the middle one when none is.
func stepOf(steps []int, names []string, name string) int {
	for i, n := range names {
		if n == name {
			return steps[i]
		}
	}
	return steps[len(steps)/2]
}

// minMB and minEdgePx are the storage page's thresholds.
func (st *storageState) minMB() int {
	return stepOf(storageSizeSteps, storageSizeNames(), st.minSize.Get())
}

func (st *storageState) minEdgePx() int {
	return stepOf(storageEdgeSteps, storageEdgeNames(), st.minEdge.Get())
}

func (st *storageState) peekMinMB() int {
	return stepOf(storageSizeSteps, storageSizeNames(), st.minSize.Peek())
}

func (st *storageState) peekMinEdgePx() int {
	return stepOf(storageEdgeSteps, storageEdgeNames(), st.minEdge.Peek())
}

// storageTopN is how many of the largest files the page lists at first;
// 显示更多 adds storageMoreN at a time.
const (
	storageTopN  = 10
	storageMoreN = 20
)

// storageView narrows the grid to some assets, the largest first: set from
// the storage page, dropped when the section or folder changes.
type storageView struct {
	label  string
	keep   func(*library.AssetRecord) bool
	nav    NavSection
	folder string
}

type storageState struct {
	view  *ui.Signal[*storageView]
	tab   *ui.Signal[string] // the analysis shown: one of storageTabs
	shown *ui.Signal[int]    // how many of the largest files are listed
	kind  *ui.Signal[string] // the format the largest files are narrowed to

	minSize *ui.Signal[string] // one of storageSizeNames
	minEdge *ui.Signal[string] // one of storageEdgeNames
}

var storageStates = map[*AppState]*storageState{}

func (a *AppState) storage() *storageState {
	st := storageStates[a]
	if st == nil {
		st = &storageState{
			view:    ui.NewSignal[*storageView](nil),
			tab:     ui.NewSignal(storageTabs[0]),
			shown:   ui.NewSignal(storageTopN),
			kind:    ui.NewSignal(storageAllKinds),
			minSize: ui.NewSignal(storageSizeNames()[2]),
			minEdge: ui.NewSignal(storageEdgeNames()[1]),
		}
		storageStates[a] = st
	}
	return st
}

// assetBytes is the size of r's original.
func assetBytes(r *library.AssetRecord) int64 {
	if r.Bytes > 0 {
		return r.Bytes
	}
	return int64(r.SizeKB) * 1024
}

func isVideoKind(k protocol.AssetKind) bool {
	switch k {
	case protocol.KindMP4, protocol.KindMOV, protocol.KindM4V, protocol.Kind3GP, protocol.KindVideo:
		return true
	}
	return false
}

// storageKind is a slice of the library's space: a format or a few.
type storageKind struct {
	name  string
	color s.Color
	bytes int64
	count int
}

// storageKinds names the formats the chart tells apart, in its order.
var storageKinds = []struct {
	name  string
	color s.Color
	of    func(protocol.AssetKind) bool
}{
	{"JPEG", tintBlue, func(k protocol.AssetKind) bool { return k == protocol.KindJPG }},
	{"PNG", tintPurple, func(k protocol.AssetKind) bool { return k == protocol.KindPNG }},
	{"HEIC", tintOrange, func(k protocol.AssetKind) bool { return k == protocol.KindHEIC }},
	{"WebP / AVIF", tintTeal, func(k protocol.AssetKind) bool { return k == protocol.KindWebP || k == protocol.KindAVIF }},
	{"JPEG XL", tintGreen, func(k protocol.AssetKind) bool { return k == protocol.KindJXL }},
	{"GIF", tintPink, func(k protocol.AssetKind) bool { return k == protocol.KindGIF }},
	{"视频", tintRed, isVideoKind},
	{"其他", tintGray, func(protocol.AssetKind) bool { return true }},
}

// storageGroup is some assets and their size.
type storageGroup struct {
	idxs  []int
	bytes int64
}

func (g *storageGroup) add(i int, b int64) {
	g.idxs = append(g.idxs, i)
	g.bytes += b
}

// compressible is how many of g's assets the compression handles.
func (g storageGroup) compressible(c *library.Catalog) int {
	n := 0
	for _, i := range g.idxs {
		if imaging.CanCompressKind(c.Assets[i].Kind) {
			n++
		}
	}
	return n
}

// storageReport is where the library's space goes.
type storageReport struct {
	total int64
	count int
	kinds []storageKind
	// large are the files from minBytes, huge the images longer than
	// minEdge, png and jpg those formats.
	large, huge, png, jpg storageGroup
	top                   []int // every file, the largest first
	// folders and years break the space down, the largest folder and the
	// newest year first.
	folders, years []storageSlice
}

// storageSlice is the part of the space one folder or one year takes.
type storageSlice struct {
	key   string
	bytes int64
	count int
}

// storageYear is the year r was last modified, or 未知.
func storageYear(r *library.AssetRecord) string {
	if r.ModifiedUnix <= 0 {
		return "未知"
	}
	return time.Unix(r.ModifiedUnix, 0).Format("2006")
}

func slicesOf(m map[string]*storageSlice) []storageSlice {
	out := make([]storageSlice, 0, len(m))
	for _, v := range m {
		out = append(out, *v)
	}
	return out
}

func storageReportOf(c *library.Catalog, minBytes int64, minEdge int) storageReport {
	var r storageReport
	if c == nil {
		return r
	}
	r.kinds = make([]storageKind, len(storageKinds))
	for k, sk := range storageKinds {
		r.kinds[k] = storageKind{name: sk.name, color: sk.color}
	}
	folders, years := map[string]*storageSlice{}, map[string]*storageSlice{}
	tally := func(m map[string]*storageSlice, key string, b int64) {
		sl := m[key]
		if sl == nil {
			sl = &storageSlice{key: key}
			m[key] = sl
		}
		sl.bytes += b
		sl.count++
	}
	for i := range c.Assets {
		a := &c.Assets[i]
		b := assetBytes(a)
		r.total += b
		r.count++
		folder := a.Folder
		if folder == "" {
			folder = "/"
		}
		tally(folders, folder, b)
		tally(years, storageYear(a), b)
		for k, sk := range storageKinds {
			if sk.of(a.Kind) {
				r.kinds[k].bytes += b
				r.kinds[k].count++
				break
			}
		}
		if b >= minBytes {
			r.large.add(i, b)
		}
		if !isVideoKind(a.Kind) && int(max(a.Width, a.Height)) > minEdge {
			r.huge.add(i, b)
		}
		switch a.Kind {
		case protocol.KindPNG:
			r.png.add(i, b)
		case protocol.KindJPG:
			r.jpg.add(i, b)
		}
	}
	top := make([]int, len(c.Assets))
	for i := range top {
		top[i] = i
	}
	sort.SliceStable(top, func(x, y int) bool { return assetBytes(&c.Assets[top[x]]) > assetBytes(&c.Assets[top[y]]) })
	r.top = top
	r.folders = slicesOf(folders)
	sort.Slice(r.folders, func(x, y int) bool {
		if r.folders[x].bytes != r.folders[y].bytes {
			return r.folders[x].bytes > r.folders[y].bytes
		}
		return r.folders[x].key < r.folders[y].key
	})
	r.years = slicesOf(years)
	sort.Slice(r.years, func(x, y int) bool { return r.years[x].key > r.years[y].key })
	return r
}

// ShowStorageView shows the assets keep keeps in the grid, the largest
// first, under label.
func (a *AppState) ShowStorageView(label string, keep func(*library.AssetRecord) bool) {
	if a.catalog == nil {
		return
	}
	a.closeDialog()
	if a.navSection.Peek() != NavLibrary {
		a.navSection.Set(NavLibrary)
	}
	if a.activeFolder.Peek() != "/" {
		a.activeFolder.Set("/")
	}
	a.ClearSelection()
	a.storage().view.Set(&storageView{label: label, keep: keep, nav: NavLibrary, folder: "/"})
	a.RecomputeFilter()
	a.gallery.ScrollToTile(0)
}

// ClearStorageView shows the grid as it was.
func (a *AppState) ClearStorageView() {
	if a.storage().view.Peek() == nil {
		return
	}
	a.storage().view.Set(nil)
	a.RecomputeFilter()
}

// applyStorageView narrows filtered to the storage view, the largest first.
func (a *AppState) applyStorageView(filtered []int) []int {
	v := a.storage().view.Peek()
	if v == nil || a.catalog == nil {
		return filtered
	}
	kept := filtered[:0]
	for _, i := range filtered {
		if v.keep(&a.catalog.Assets[i]) {
			kept = append(kept, i)
		}
	}
	assets := a.catalog.Assets
	sort.SliceStable(kept, func(x, y int) bool { return assetBytes(&assets[kept[x]]) > assetBytes(&assets[kept[y]]) })
	return kept
}

// openCompressPreset opens the compression dialog for idxs set up for
// mode, shrinking the images to maxEdge when it is above 0.
func (a *AppState) openCompressPreset(scope string, idxs []int, mode, maxEdge int) {
	cs := a.compress
	cs.mode.Set(mode)
	cs.resize.Set(maxEdge > 0)
	if maxEdge > 0 {
		cs.maxEdge.Set(float64(maxEdge))
	}
	a.openCompress(scope, idxs)
}

// renderStorageViewBar is the bar over the grid while a storage view shows.
func (a *AppState) renderStorageViewBar() {
	st := a.storage()
	// Another section or folder leaves the view.
	ui.Watch(func() string { return string(a.navSection.Get()) + "\x1f" + a.activeFolder.Get() }, func(_, _ string) {
		if v := st.view.Peek(); v != nil && (a.navSection.Peek() != v.nav || a.activeFolder.Peek() != v.folder) {
			a.ClearStorageView()
		}
	})
	ui.Show(func() bool { return st.view.Get() != nil }, func() {
		tok := a.tokens()
		ui.Row().
			Label("空间视图").
			Style(
				s.Width(s.Fill),
				s.NoShrink(true),
				s.Height(38),
				s.Padding(0, 10, 0, 14),
				s.Gap(8),
				s.Align(s.Center),
				s.Background(tok.Bg),
				s.BorderWidth(0, 0, 1, 0),
				s.BorderColor(tok.Border),
				barFade,
			).
			Children(func() {
				ui.Box().Style(s.Width(14), s.Height(14), s.NoShrink(true)).Draw(func(p *ui.Painter, r ui.Rect) {
					p.Icon(icons["HardDrive"], r, tok.Text2)
				})
				ui.Text(func() string {
					_ = a.filterRev.Get()
					v := st.view.Get()
					if v == nil || a.catalog == nil {
						return ""
					}
					var sum int64
					for _, i := range a.visibleIdx {
						sum += assetBytes(&a.catalog.Assets[i])
					}
					return fmt.Sprintf("%s · %d 张 · 共 %s · 从大到小", v.label, len(a.visibleIdx), FormatBytes(sum))
				}).Style(s.Grow(1), s.MinWidth(0), s.FontSize(fsBody), s.FontWeight(wMedium), s.TextColor(tok.Text), s.SingleLine(true))
				a.action("全选", "", a.SelectAllVisible).Style(s.Height(26), s.Padding(0, 10))
				a.action("压缩这些…", "Archive", func() {
					v := st.view.Peek()
					if v == nil {
						return
					}
					a.openCompress(v.label, append([]int(nil), a.visibleIdx...))
				}).Style(s.Height(26), s.Padding(0, 10)).Disabled(func() bool {
					_ = a.filterRev.Get()
					return len(a.visibleIdx) == 0
				})
				a.IconBtn("X", "", "退出空间视图", nil, a.ClearStorageView).Style(s.Width(24), s.Height(24), s.Radius(rSM))
			})
	})
}
