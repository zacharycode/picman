package uiapp

import (
	"fmt"
	"sort"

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
func (st *storageState) minMB() int { return stepOf(storageSizeSteps, storageSizeNames(), st.minSize.Get()) }

func (st *storageState) minEdgePx() int {
	return stepOf(storageEdgeSteps, storageEdgeNames(), st.minEdge.Get())
}

func (st *storageState) peekMinMB() int {
	return stepOf(storageSizeSteps, storageSizeNames(), st.minSize.Peek())
}

func (st *storageState) peekMinEdgePx() int {
	return stepOf(storageEdgeSteps, storageEdgeNames(), st.minEdge.Peek())
}

// storageTopN is how many of the largest files the page lists.
const storageTopN = 10

// storageView narrows the grid to some assets, the largest first: set from
// the storage page, dropped when the section or folder changes.
type storageView struct {
	label  string
	keep   func(*library.AssetRecord) bool
	nav    NavSection
	folder string
}

type storageState struct {
	view    *ui.Signal[*storageView]
	minSize *ui.Signal[string] // one of storageSizeNames
	minEdge *ui.Signal[string] // one of storageEdgeNames
}

var storageStates = map[*AppState]*storageState{}

func (a *AppState) storage() *storageState {
	st := storageStates[a]
	if st == nil {
		st = &storageState{
			view:    ui.NewSignal[*storageView](nil),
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
	{"JPEG", s.Hex("#2F80FF"), func(k protocol.AssetKind) bool { return k == protocol.KindJPG }},
	{"PNG", s.Hex("#8B6CEF"), func(k protocol.AssetKind) bool { return k == protocol.KindPNG }},
	{"HEIC", s.Hex("#F0A23B"), func(k protocol.AssetKind) bool { return k == protocol.KindHEIC }},
	{"WebP / AVIF", s.Hex("#23B3A3"), func(k protocol.AssetKind) bool { return k == protocol.KindWebP || k == protocol.KindAVIF }},
	{"JPEG XL", s.Hex("#53C060"), func(k protocol.AssetKind) bool { return k == protocol.KindJXL }},
	{"GIF", s.Hex("#E8608E"), func(k protocol.AssetKind) bool { return k == protocol.KindGIF }},
	{"视频", s.Hex("#EE6D4E"), isVideoKind},
	{"其他", s.Hex("#A3A3AB"), func(protocol.AssetKind) bool { return true }},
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
	top                   []int // the largest files, largest first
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
	for i := range c.Assets {
		a := &c.Assets[i]
		b := assetBytes(a)
		r.total += b
		r.count++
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
	r.top = top[:min(storageTopN, len(top))]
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
				}).Style(s.Grow(1), s.MinWidth(0), s.FontSize(12.5), s.FontWeight(s.Weight(500)), s.TextColor(tok.Text), s.SingleLine(true))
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
				a.IconBtn("X", "", "退出空间视图", nil, a.ClearStorageView).Style(s.Width(24), s.Height(24), s.Radius(6))
			})
	})
}

// renderStorageSettings is the storage part of the library settings.
func (a *AppState) renderStorageSettings() {
	st := a.storage()
	tok := a.tokens()
	report := func() storageReport {
		_ = a.libraryRev.Get()
		return storageReportOf(a.catalog, int64(st.minMB())<<20, st.minEdgePx())
	}

	a.settingsGroup("存储空间", func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(14, 16, 14, 16), s.Gap(10)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.End), s.Gap(8)).Children(func() {
				ui.Text(func() string { return FormatBytes(report().total) }).
					Style(s.FontSize(22), s.FontWeight(s.Weight(600)), s.TextColor(tok.TextStrong))
				ui.Text(func() string { return fmt.Sprintf("原图 · %d 个文件", report().count) }).
					Style(s.FontSize(12), s.TextColor(tok.Muted), s.Padding(0, 0, 4, 0))
				ui.Spacer()
				ui.Text(func() string {
					m := a.metrics.Get()
					_ = a.trashRev.Get()
					var trash uint64
					for _, it := range a.trashItems {
						trash += it.SizeKB
					}
					return "缩略图缓存 " + FormatKB(m.disk) + " · 回收站 " + FormatKB(trash)
				}).Style(s.FontSize(11.5), s.TextColor(tok.Muted), s.Padding(0, 0, 4, 0))
			})
			// The bar: each format its share of the space.
			bar := ui.Box().Label("各格式占用").Style(s.Width(s.Fill), s.Height(10)).Draw(func(p *ui.Painter, r ui.Rect) {
				rep := report()
				if rep.total <= 0 {
					p.Fill(r, tok.Surface2, r.H/2)
					return
				}
				// Each format a rounded segment, a hairline apart.
				const gap = 2
				var shown []storageKind
				for _, k := range rep.kinds {
					if k.bytes > 0 {
						shown = append(shown, k)
					}
				}
				room := r.W - gap*float32(len(shown)-1)
				x := r.X
				for _, k := range shown {
					w := max(room*float32(float64(k.bytes)/float64(rep.total)), r.H)
					w = min(w, r.X+r.W-x)
					p.Fill(ui.Rect{X: x, Y: r.Y, W: w, H: r.H}, k.color, r.H/2)
					x += w + gap
				}
			})
			ui.Effect(func() { _ = report(); bar.Repaint() })
			ui.Dynamic(func() {
				rep := report()
				ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(12)).Children(func() {
					for _, k := range rep.kinds {
						if k.count == 0 {
							continue
						}
						ui.Row().Style(s.Align(s.Center), s.Gap(5)).Children(func() {
							ui.Box().Style(s.Width(8), s.Height(8), s.Radius(4), s.Background(k.color))
							ui.Text(k.name).Style(s.FontSize(11.5), s.TextColor(tok.Text))
							ui.Text(fmt.Sprintf("%s · %d", FormatBytes(k.bytes), k.count)).Style(s.FontSize(11.5), s.TextColor(tok.Muted))
						})
					}
				})
			})
		})
	})

	a.settingsGroup("节省空间", func() {
		suggestion := func(icon string, tint s.Color, title string, divider bool, sub func() string, control func(), has func() bool, view func(), compress func(), canCompress func() bool) {
			bw := float32(0)
			if divider {
				bw = 1
			}
			ui.Row().
				Label(title).
				Style(s.Width(s.Fill), s.MinHeight(56), s.Padding(10, 14), s.Align(s.Center), s.Gap(12), s.BorderWidth(0, 0, bw, 0), s.BorderColor(tok.Border)).
				Children(func() {
					ui.Box().Style(s.Width(30), s.Height(30), s.NoShrink(true), s.Radius(8), s.Align(s.Center), s.Justify(s.Center), s.Background(func() s.Color {
						c := tint
						c.A = 30
						return c
					})).Children(func() {
						ui.Box().Style(s.Width(15), s.Height(15)).Draw(func(p *ui.Painter, r ui.Rect) { p.Icon(icons[icon], r, tint) })
					})
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
						ui.Text(title).Style(s.FontSize(13), s.FontWeight(s.Weight(500)), s.TextColor(tok.TextStrong), s.SingleLine(true))
						ui.Text(sub).Style(s.FontSize(11.5), s.TextColor(tok.Muted), s.Width(s.Fill))
					})
					if control != nil {
						control()
					}
					a.action("查看", "", view).Style(s.Height(28), s.Padding(0, 12)).Disabled(func() bool { return !has() })
					a.action("压缩…", "Archive", compress).Style(s.Height(28), s.Padding(0, 12)).Disabled(func() bool { return !canCompress() })
				})
		}
		count := func(g storageGroup, what string) string {
			if len(g.idxs) == 0 {
				return "没有" + what
			}
			return fmt.Sprintf("%d 张，共 %s", len(g.idxs), FormatBytes(g.bytes))
		}
		sizeNames, edgeNames := storageSizeNames(), storageEdgeNames()

		suggestion("HardDrive", s.Hex("#2F80FF"), "大文件", true,
			func() string { return count(report().large, "这么大的文件") },
			func() { ui.Select(st.minSize, sizeNames).Label("大文件的大小").Style(s.Width(104), s.Height(28)) },
			func() bool { return len(report().large.idxs) > 0 },
			func() {
				least := int64(st.peekMinMB()) << 20
				a.ShowStorageView(fmt.Sprintf("不小于 %d MB 的文件", st.peekMinMB()), func(r *library.AssetRecord) bool { return assetBytes(r) >= least })
			},
			func() {
				g := report().large
				a.openCompressPreset(fmt.Sprintf("不小于 %d MB 的 %d 张", st.peekMinMB(), len(g.idxs)), g.idxs, 1, 0)
			},
			func() bool { return report().large.compressible(a.catalog) > 0 })

		suggestion("Maximize2", s.Hex("#F0A23B"), "超大尺寸", true,
			func() string {
				g := report().huge
				if len(g.idxs) == 0 {
					return "没有这么大的图片"
				}
				return count(g, "") + fmt.Sprintf("，压缩时可缩小到最长边 %d px", st.minEdgePx())
			},
			func() { ui.Select(st.minEdge, edgeNames).Label("超大尺寸的最长边").Style(s.Width(104), s.Height(28)) },
			func() bool { return len(report().huge.idxs) > 0 },
			func() {
				edge := uint32(st.peekMinEdgePx())
				a.ShowStorageView(fmt.Sprintf("最长边超过 %d px 的图片", edge), func(r *library.AssetRecord) bool {
					return !isVideoKind(r.Kind) && max(r.Width, r.Height) > edge
				})
			},
			func() {
				g := report().huge
				edge := st.peekMinEdgePx()
				a.openCompressPreset(fmt.Sprintf("最长边超过 %d px 的 %d 张", edge, len(g.idxs)), g.idxs, 1, edge)
			},
			func() bool { return report().huge.compressible(a.catalog) > 0 })

		suggestion("Image", s.Hex("#8B6CEF"), "PNG 转 JPEG XL", true,
			func() string {
				g := report().png
				if len(g.idxs) == 0 {
					return "没有 PNG 图片"
				}
				return count(g, "") + "，无损转换，像素完全不变"
			},
			nil,
			func() bool { return len(report().png.idxs) > 0 },
			func() {
				a.ShowStorageView("PNG 图片", func(r *library.AssetRecord) bool { return r.Kind == protocol.KindPNG })
			},
			func() {
				g := report().png
				a.openCompressPreset(fmt.Sprintf("%d 张 PNG", len(g.idxs)), g.idxs, 0, 0)
			},
			func() bool { return len(report().png.idxs) > 0 })

		suggestion("Archive", s.Hex("#53C060"), "JPG 转 JPEG XL", false,
			func() string {
				g := report().jpg
				if len(g.idxs) == 0 {
					return "没有 JPG 图片"
				}
				return count(g, "") + "，无损转换，约小两成，可原样还原为 JPG"
			},
			nil,
			func() bool { return len(report().jpg.idxs) > 0 },
			func() {
				a.ShowStorageView("JPG 图片", func(r *library.AssetRecord) bool { return r.Kind == protocol.KindJPG })
			},
			func() {
				g := report().jpg
				a.openCompressPreset(fmt.Sprintf("%d 张 JPG", len(g.idxs)), g.idxs, 0, 0)
			},
			func() bool { return len(report().jpg.idxs) > 0 })
	})
	hint("压缩后原图移入 Picman 回收站，可随时撤销；确认满意后清空回收站，空间才会真正释放。")

	a.settingsGroup("最大的文件", func() {
		ui.Dynamic(func() {
			rep := report()
			if len(rep.top) == 0 || a.catalog == nil {
				a.settingsRow("资源库里还没有文件", "", false, nil)
				return
			}
			largest := assetBytes(&a.catalog.Assets[rep.top[0]])
			topIDs := map[string]bool{}
			for _, i := range rep.top {
				topIDs[a.catalog.Assets[i].ID] = true
			}
			for n, i := range rep.top {
				r := &a.catalog.Assets[i]
				b := assetBytes(r)
				dims := ""
				if r.Width > 0 && r.Height > 0 {
					dims = fmt.Sprintf(" · %d×%d", r.Width, r.Height)
				}
				bw := float32(1)
				if n == len(rep.top)-1 {
					bw = 0
				}
				id := r.ID
				ui.Row().
					Label("最大的文件 "+r.Name).
					Style(s.Width(s.Fill), s.Height(44), s.Padding(0, 14), s.Gap(12), s.Align(s.Center), s.BorderWidth(0, 0, bw, 0), s.BorderColor(tok.Border),
						s.Cursor(s.CursorPointer), s.Hover(s.Background(tok.Hover)), hoverFade).
					OnClick(func() {
						a.ShowStorageView(fmt.Sprintf("最大的 %d 个文件", len(topIDs)), func(r *library.AssetRecord) bool { return topIDs[r.ID] })
						for vp, ci := range a.visibleIdx {
							if a.catalog.Assets[ci].ID == id {
								a.SelectSingle(vp)
								a.gallery.ScrollToTile(vp)
								break
							}
						}
					}).
					Children(func() {
						ui.Column().Style(s.Width(0), s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
							ui.Text(r.Name).Style(s.Width(s.Fill), s.FontSize(12.5), s.TextColor(tok.Text), s.SingleLine(true))
							ui.Text(r.Folder+" · "+string(r.Kind)+dims).Style(s.Width(s.Fill), s.FontSize(11), s.TextColor(tok.Muted), s.SingleLine(true))
						})
						share := float32(float64(b) / float64(max(largest, 1)))
						ui.Box().Style(s.Width(96), s.Height(4), s.NoShrink(true)).Draw(func(p *ui.Painter, rr ui.Rect) {
							p.Fill(rr, tok.Surface2, 2)
							p.Fill(ui.Rect{X: rr.X, Y: rr.Y, W: max(rr.W*share, 3), H: rr.H}, tok.Accent, 2)
						})
						ui.Text(FormatBytes(b)).Style(s.Width(72), s.NoShrink(true), s.FontSize(12), s.FontWeight(s.Weight(500)), s.TextColor(tok.TextStrong), s.TextAlign(s.End))
					})
			}
		})
	})
}
