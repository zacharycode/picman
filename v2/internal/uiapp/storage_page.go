package uiapp

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"picman/internal/darwin"
	"picman/internal/imaging"
	"picman/internal/library"
	"picman/internal/protocol"
)

// The storage part of the library settings: an overview of where the space
// goes, suggestions to win it back, and an analysis to sort through it —
// the largest files (as many as wanted, by format), and the space by
// folder, by format and by year. Every row opens its files in the grid.

// storageTabs are the analyses, in the order of the switch.
var storageTabs = []string{"最大的文件", "按文件夹", "按格式", "按年份"}

// storageAllKinds lists the largest files of every format.
const storageAllKinds = "全部格式"

func storageKindNames() []string {
	names := []string{storageAllKinds}
	for _, k := range storageKinds {
		names = append(names, k.name)
	}
	return names
}

// kindKeep keeps the assets of the format the chart names name.
func kindKeep(name string) func(*library.AssetRecord) bool {
	if name == storageAllKinds || name == "" {
		return func(*library.AssetRecord) bool { return true }
	}
	for k, sk := range storageKinds {
		if sk.name == name {
			return func(r *library.AssetRecord) bool { return storageKindOf(r.Kind) == k }
		}
	}
	return func(*library.AssetRecord) bool { return false }
}

// storageKindOf is the chart's format of kind.
func storageKindOf(kind protocol.AssetKind) int {
	for k, sk := range storageKinds {
		if sk.of(kind) {
			return k
		}
	}
	return len(storageKinds) - 1
}

func folderTitle(f string) string {
	if f == "/" || f == "" {
		return "资源库根目录"
	}
	return strings.TrimPrefix(f, "/")
}

func percent(part, whole int64) string {
	if whole <= 0 {
		return "0%"
	}
	p := float64(part) * 100 / float64(whole)
	if p > 0 && p < 1 {
		return "<1%"
	}
	return fmt.Sprintf("%.0f%%", p)
}

// duplicateSpace is what the last duplicate search found: groups of
// identical files and the space their extra copies take, and groups of
// similar images. ready is false before a search of this library.
func (a *AppState) duplicateSpace() (ready bool, exact, similar int, reclaim int64) {
	_ = a.dupRev.Get()
	_ = a.libraryRev.Get()
	if a.catalog == nil || a.dupCatalog != a.catalog {
		return false, 0, 0, 0
	}
	for _, g := range a.dupGroups {
		idxs := make([]int, 0, len(g.IDs))
		for _, id := range g.IDs {
			if i := a.catalog.FindIndexByID(id); i >= 0 {
				idxs = append(idxs, i)
			}
		}
		if len(idxs) < 2 {
			continue
		}
		if !g.Exact {
			similar++
			continue
		}
		exact++
		k := keeperOf(a.catalog.Assets, idxs)
		for j, i := range idxs {
			if j != k {
				reclaim += assetBytes(&a.catalog.Assets[i])
			}
		}
	}
	return true, exact, similar, reclaim
}

// iconTile is an icon on a soft wash of its tint, as in System Settings.
func (a *AppState) iconTile(icon string, tint s.Color, size float32) {
	dark := a.isDark()
	glyph := size * 0.52
	ui.Box().Style(s.Width(size), s.Height(size), s.NoShrink(true), s.Radius(func() float32 {
		if size <= 22 {
			return rXS + 1
		}
		return rMD
	}()), s.Align(s.Center), s.Justify(s.Center), s.Background(tintBg(tint, dark))).Children(func() {
		ui.Box().Style(s.Width(glyph), s.Height(glyph)).Draw(func(p *ui.Painter, r ui.Rect) { p.Icon(icons[icon], r, tint) })
	})
}

func (a *AppState) isDark() bool {
	return ui.Untrack(func() bool { return a.ctx != nil && a.ctx.Theme() != nil && a.ctx.Theme().Dark })
}

// shareBar is a thin bar filled to share.
func (a *AppState) shareBar(share float64, col s.Color) {
	tok := a.tokens()
	ui.Box().Style(s.Width(88), s.Height(4), s.NoShrink(true)).Draw(func(p *ui.Painter, r ui.Rect) {
		p.Fill(r, tok.Surface2, 2)
		p.Fill(ui.Rect{X: r.X, Y: r.Y, W: max(r.W*float32(min(share, 1)), 3), H: r.H}, col, 2)
	})
}

// segmented is a segmented control over value, as macOS draws one.
func (a *AppState) segmented(value *ui.Signal[string], options []string) {
	tok := a.tokens()
	dark := a.isDark()
	ui.Row().Label("分析方式").Style(s.Padding(2), s.Gap(2), s.Radius(rSM+1), s.Background(tok.Surface2), s.NoShrink(true)).Children(func() {
		for _, o := range options {
			on := func() bool { return value.Get() == o }
			ui.Box().Label(o).Style(s.Height(hControlSM), s.Padding(0, sp3), s.Radius(rSM-1), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
				s.Background(func() s.Color {
					if !on() {
						return s.Color{}
					}
					if dark {
						return tok.BorderHi
					}
					return tok.Bg
				}),
				s.Shadow(func() s.BoxShadow {
					if !on() {
						return s.BoxShadow{}
					}
					return s.BoxShadow{Y: 1, Blur: 3, Color: s.RGBA(0, 0, 0, 0.10)}
				}),
				hoverFade).
				OnClick(func() { value.Set(o) }).
				Children(func() {
					ui.Text(o).Style(s.FontSize(fsBody), s.FontWeight(func() s.Weight {
						if on() {
							return wMedium
						}
						return wRegular
					}), s.TextColor(func() s.Color {
						if on() {
							return tok.TextStrong
						}
						return tok.Text2
					}), s.SingleLine(true))
				})
		}
	})
}

// storageRow is a row of the analysis: a lead (icon tile or thumbnail),
// a title and a line under it, a bar, the size, and hover actions.
func (a *AppState) storageRow(label string, divider bool, lead func(), title, sub string, share float64, col s.Color, size string, open func(), actions func()) {
	tok := a.tokens()
	hovered := ui.NewSignal(false)
	bw := float32(0)
	if divider {
		bw = 1
	}
	ui.Row().
		Label(label).
		Style(s.Width(s.Fill), s.Height(hRow+4), s.Padding(0, sp4, 0, sp3+2), s.Gap(sp3), s.Align(s.Center), s.BorderWidth(0, 0, bw, 0), s.BorderColor(tok.Border),
			s.Cursor(s.CursorPointer), s.Hover(s.Background(tok.Hover)), hoverFade).
		OnHover(hovered.Set).
		OnClick(open).
		Children(func() {
			lead()
			ui.Column().Style(s.Width(0), s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				ui.Text(title).Style(s.Width(s.Fill), s.FontSize(fsBody), s.FontWeight(wMedium), s.TextColor(tok.Text), s.SingleLine(true))
				ui.Text(sub).Style(s.Width(s.Fill), s.FontSize(fsMeta), s.TextColor(tok.Muted), s.SingleLine(true))
			})
			if actions != nil {
				ui.Show(hovered.Get, actions)
			}
			a.shareBar(share, col)
			ui.Text(size).Style(s.Width(72), s.NoShrink(true), s.FontSize(fsBody), s.FontWeight(wMedium), s.TextColor(tok.TextStrong), s.TextAlign(s.End))
		})
}

// thumbLead is a small thumbnail of r.
func (a *AppState) thumbLead(r *library.AssetRecord) func() {
	return func() {
		tok := a.tokens()
		const side = 34
		box := ui.Box().Style(s.Width(side), s.Height(side), s.NoShrink(true)).Draw(func(p *ui.Painter, box ui.Rect) {
			_ = a.texRev.Get()
			p.Fill(box, tok.Surface2, rSM)
			if bmp, stamp, ok := a.texCache.Get(r.ID, r.SourcePath, r.ThumbnailPath, texturePx(box.W, box.H, r.Width, r.Height, p.Scale(), true), len(r.Palette) == 0); ok {
				drawBitmapFade(p, true, bmp, box, rSM, stamp, true)
			}
		})
		ui.Effect(func() { _ = a.texRev.Get(); box.Repaint() })
	}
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
		ui.Column().Style(s.Width(s.Fill), s.Padding(sp4, sp4+2, sp3+2, sp4+2), s.Gap(sp3)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.End), s.Gap(sp2)).Children(func() {
				ui.Text(func() string { return FormatBytes(report().total) }).
					Style(s.FontSize(fsDisplay), s.FontWeight(wSemibold), s.TextColor(tok.TextStrong))
				ui.Text(func() string { return fmt.Sprintf("原图 · %d 个文件", report().count) }).
					Style(s.FontSize(fsBody), s.TextColor(tok.Muted), s.Padding(0, 0, 5, 0))
				ui.Spacer()
				ui.Text(func() string {
					m := a.metrics.Get()
					_ = a.trashRev.Get()
					var trash uint64
					for _, it := range a.trashItems {
						trash += it.SizeKB
					}
					return "缩略图缓存 " + FormatKB(m.disk) + " · 回收站 " + FormatKB(trash)
				}).Style(s.FontSize(fsMeta), s.TextColor(tok.Muted), s.Padding(0, 0, 5, 0))
			})
			// The bar: each format its share of the space.
			bar := ui.Box().Label("各格式占用").Style(s.Width(s.Fill), s.Height(10)).Draw(func(p *ui.Painter, r ui.Rect) {
				rep := report()
				if rep.total <= 0 {
					p.Fill(r, tok.Surface2, r.H/2)
					return
				}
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
			// The legend: a format opens its files in the grid.
			ui.Dynamic(func() {
				rep := report()
				ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(sp1)).Children(func() {
					for _, k := range rep.kinds {
						if k.count == 0 {
							continue
						}
						name := k.name
						ui.Row().Label("查看 "+name).Style(s.Align(s.Center), s.Gap(6), s.Padding(3, 6), s.Radius(rXS+1), s.Cursor(s.CursorPointer), s.Hover(s.Background(tok.Hover)), hoverFade).
							OnClick(func() { a.ShowStorageView(name+" 文件", kindKeep(name)) }).
							Children(func() {
								ui.Box().Style(s.Width(8), s.Height(8), s.Radius(4), s.Background(k.color))
								ui.Text(name).Style(s.FontSize(fsMeta), s.FontWeight(wMedium), s.TextColor(tok.Text))
								ui.Text(fmt.Sprintf("%s · %d", FormatBytes(k.bytes), k.count)).Style(s.FontSize(fsMeta), s.TextColor(tok.Muted))
							})
					}
				})
			})
		})
	})

	a.settingsGroup("节省空间", func() {
		tip := func(icon string, tint s.Color, title string, divider bool, sub func() string, control func(), actions func()) {
			bw := float32(0)
			if divider {
				bw = 1
			}
			ui.Row().
				Label(title).
				Style(s.Width(s.Fill), s.MinHeight(58), s.Padding(sp3-2, sp4, sp3-2, sp3+2), s.Align(s.Center), s.Gap(sp3), s.BorderWidth(0, 0, bw, 0), s.BorderColor(tok.Border)).
				Children(func() {
					a.iconTile(icon, tint, 30)
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
						ui.Text(title).Style(s.FontSize(fsLabel), s.FontWeight(wMedium), s.TextColor(tok.TextStrong), s.SingleLine(true))
						ui.Text(sub).Style(s.FontSize(fsMeta), s.TextColor(tok.Muted), s.Width(s.Fill))
					})
					if control != nil {
						control()
					}
					actions()
				})
		}
		view := func(fn func(), has func() bool) {
			a.action("查看", "", fn).Style(s.Padding(0, sp3)).Disabled(func() bool { return !has() })
		}
		compress := func(fn func(), can func() bool) {
			a.action("压缩…", "Archive", fn).Style(s.Padding(0, sp3)).Disabled(func() bool { return !can() })
		}
		count := func(g storageGroup, what string) string {
			if len(g.idxs) == 0 {
				return "没有" + what
			}
			return fmt.Sprintf("%d 张，共 %s", len(g.idxs), FormatBytes(g.bytes))
		}
		sizeNames, edgeNames := storageSizeNames(), storageEdgeNames()

		tip("Copy", tintIndigo, "重复与相似图片", true,
			func() string {
				ready, exact, similar, reclaim := a.duplicateSpace()
				switch {
				case !ready && a.dupRunning.Get():
					return "正在查找…"
				case !ready:
					return "找出完全相同和看起来相似的图片，只留最好的一张"
				case exact == 0 && similar == 0:
					return "没有发现重复或相似的图片"
				case exact == 0:
					return fmt.Sprintf("%d 组相似图片，可逐组挑选保留", similar)
				case similar == 0:
					return fmt.Sprintf("%d 组完全相同，删去多余副本可省 %s", exact, FormatBytes(reclaim))
				}
				return fmt.Sprintf("%d 组完全相同，可省 %s · %d 组相似", exact, FormatBytes(reclaim), similar)
			},
			nil,
			func() {
				ui.Show(func() bool { ready, _, _, _ := a.duplicateSpace(); return !ready }, func() {
					a.action("查找", "", a.startDuplicateSearch).Style(s.Padding(0, sp3)).Disabled(a.dupRunning.Get)
				})
				view(func() { a.closeDialog(); a.OpenDuplicates() }, func() bool { return a.catalog != nil })
			})

		tip("HardDrive", tintBlue, "大文件", true,
			func() string { return count(report().large, "这么大的文件") },
			func() {
				ui.Select(st.minSize, sizeNames).Label("大文件的大小").Style(s.Width(104), s.Height(hControl))
			},
			func() {
				view(func() {
					least := int64(st.peekMinMB()) << 20
					a.ShowStorageView(fmt.Sprintf("不小于 %d MB 的文件", st.peekMinMB()), func(r *library.AssetRecord) bool { return assetBytes(r) >= least })
				}, func() bool { return len(report().large.idxs) > 0 })
				compress(func() {
					g := report().large
					a.openCompressPreset(fmt.Sprintf("不小于 %d MB 的 %d 张", st.peekMinMB(), len(g.idxs)), g.idxs, 1, 0)
				}, func() bool { return report().large.compressible(a.catalog) > 0 })
			})

		tip("Maximize2", tintOrange, "超大尺寸", true,
			func() string {
				g := report().huge
				if len(g.idxs) == 0 {
					return "没有这么大的图片"
				}
				return count(g, "") + fmt.Sprintf("，压缩时可缩小到最长边 %d px", st.minEdgePx())
			},
			func() {
				ui.Select(st.minEdge, edgeNames).Label("超大尺寸的最长边").Style(s.Width(104), s.Height(hControl))
			},
			func() {
				view(func() {
					edge := uint32(st.peekMinEdgePx())
					a.ShowStorageView(fmt.Sprintf("最长边超过 %d px 的图片", edge), func(r *library.AssetRecord) bool {
						return !isVideoKind(r.Kind) && max(r.Width, r.Height) > edge
					})
				}, func() bool { return len(report().huge.idxs) > 0 })
				compress(func() {
					g := report().huge
					edge := st.peekMinEdgePx()
					a.openCompressPreset(fmt.Sprintf("最长边超过 %d px 的 %d 张", edge, len(g.idxs)), g.idxs, 1, edge)
				}, func() bool { return report().huge.compressible(a.catalog) > 0 })
			})

		tip("Image", tintPurple, "PNG 转 JPEG XL", true,
			func() string {
				g := report().png
				if len(g.idxs) == 0 {
					return "没有 PNG 图片"
				}
				return count(g, "") + "，无损转换，像素完全不变"
			},
			nil,
			func() {
				view(func() {
					a.ShowStorageView("PNG 图片", func(r *library.AssetRecord) bool { return r.Kind == protocol.KindPNG })
				}, func() bool { return len(report().png.idxs) > 0 })
				compress(func() {
					g := report().png
					a.openCompressPreset(fmt.Sprintf("%d 张 PNG", len(g.idxs)), g.idxs, 0, 0)
				}, func() bool { return len(report().png.idxs) > 0 })
			})

		tip("Archive", tintGreen, "JPG 转 JPEG XL", false,
			func() string {
				g := report().jpg
				if len(g.idxs) == 0 {
					return "没有 JPG 图片"
				}
				return count(g, "") + "，无损转换，约小两成，可原样还原为 JPG"
			},
			nil,
			func() {
				view(func() {
					a.ShowStorageView("JPG 图片", func(r *library.AssetRecord) bool { return r.Kind == protocol.KindJPG })
				}, func() bool { return len(report().jpg.idxs) > 0 })
				compress(func() {
					g := report().jpg
					a.openCompressPreset(fmt.Sprintf("%d 张 JPG", len(g.idxs)), g.idxs, 0, 0)
				}, func() bool { return len(report().jpg.idxs) > 0 })
			})
	})
	hint("压缩后原图移入 Picman 回收站，可随时撤销；确认满意后清空回收站，空间才会真正释放。删去的重复副本同样先进回收站。")

	a.settingsGroup("空间分析", func() {
		// The switch, and for the largest files the format they show.
		ui.Row().Style(s.Width(s.Fill), s.Padding(sp3-2, sp4, sp3-2, sp3+2), s.Gap(sp2), s.Align(s.Center), s.BorderWidth(0, 0, 1, 0), s.BorderColor(tok.Border)).Children(func() {
			a.segmented(st.tab, storageTabs)
			ui.Spacer()
			ui.Show(func() bool { return st.tab.Get() == storageTabs[0] }, func() {
				ui.Select(st.kind, storageKindNames()).Label("最大的文件的格式").Style(s.Width(116), s.Height(hControl))
			})
		})
		ui.Watch(st.kind.Get, func(_, _ string) { st.shown.Set(storageTopN) })
		ui.Dynamic(func() {
			rep := report()
			if rep.count == 0 || a.catalog == nil {
				a.settingsRow("资源库里还没有文件", "", false, nil)
				return
			}
			switch st.tab.Get() {
			case storageTabs[1]:
				a.renderStorageFolders(rep)
			case storageTabs[2]:
				a.renderStorageKinds(rep)
			case storageTabs[3]:
				a.renderStorageYears(rep)
			default:
				a.renderStorageLargest(rep)
			}
		})
	})
}

// renderStorageLargest lists the largest files of the chosen format, more
// on request, each opening in the grid.
func (a *AppState) renderStorageLargest(rep storageReport) {
	st := a.storage()
	tok := a.tokens()
	kindName := st.kind.Get()
	keep := kindKeep(kindName)
	var list []int
	for _, i := range rep.top {
		if keep(&a.catalog.Assets[i]) {
			list = append(list, i)
		}
	}
	if len(list) == 0 {
		a.settingsRow("没有"+kindName+"文件", "", false, nil)
		return
	}
	label := "全部文件"
	if kindName != storageAllKinds {
		label = kindName + " 文件"
	}
	openAll := func() { a.ShowStorageView(label, keep) }
	shown := min(st.shown.Get(), len(list))
	largest := assetBytes(&a.catalog.Assets[list[0]])
	for n, i := range list[:shown] {
		r := &a.catalog.Assets[i]
		b := assetBytes(r)
		dims := ""
		if r.Width > 0 && r.Height > 0 {
			dims = fmt.Sprintf(" · %d×%d", r.Width, r.Height)
		}
		idx, id := i, r.ID
		a.storageRow("最大的文件 "+r.Name, true, a.thumbLead(r),
			fmt.Sprintf("%d. %s", n+1, r.Name), folderTitle(r.Folder)+" · "+string(r.Kind)+dims,
			float64(b)/float64(max(largest, 1)), tok.Accent, FormatBytes(b),
			func() {
				openAll()
				for vp, ci := range a.visibleIdx {
					if a.catalog.Assets[ci].ID == id {
						a.SelectSingle(vp)
						a.gallery.ScrollToTile(vp)
						break
					}
				}
			},
			func() {
				a.IconBtn("FolderOpen", "", "在 Finder 中显示", nil, func() { _ = darwin.RevealInFinder(r.SourcePath) })
				if imaging.CanCompressKind(r.Kind) {
					a.IconBtn("Archive", "", "压缩这个文件…", nil, func() { a.openCompress(r.Name, []int{idx}) })
				}
			})
	}
	// The foot: more of the list, or all of it in the grid.
	ui.Row().Style(s.Width(s.Fill), s.Height(40), s.Padding(0, sp4, 0, sp3+2), s.Gap(sp2), s.Align(s.Center)).Children(func() {
		var total int64
		for _, i := range list {
			total += assetBytes(&a.catalog.Assets[i])
		}
		ui.Text(fmt.Sprintf("共 %d 个，%s", len(list), FormatBytes(total))).Style(s.Grow(1), s.FontSize(fsMeta), s.TextColor(tok.Muted))
		if rest := len(list) - shown; rest > 0 {
			a.action(fmt.Sprintf("显示更多（还有 %d 个）", rest), "ChevronDown", func() { st.shown.Set(shown + storageMoreN) }).Style(s.Height(hControlSM+2), s.Padding(0, sp3-2))
		}
		a.action("在网格中查看全部", "", openAll).Style(s.Height(hControlSM+2), s.Padding(0, sp3-2))
	})
}

func (a *AppState) renderStorageFolders(rep storageReport) {
	const most = 50
	list := rep.folders[:min(most, len(rep.folders))]
	largest := list[0].bytes
	for n, f := range list {
		key := f.key
		a.storageRow("文件夹 "+folderTitle(key), n < len(list)-1 || len(rep.folders) > most,
			func() { a.iconTile("folder", tintBlue, 30) },
			folderTitle(key), fmt.Sprintf("%d 个文件 · 占 %s", f.count, percent(f.bytes, rep.total)),
			float64(f.bytes)/float64(max(largest, 1)), tintBlue, FormatBytes(f.bytes),
			func() {
				a.ShowStorageView("文件夹 "+folderTitle(key), func(r *library.AssetRecord) bool {
					rf := r.Folder
					if rf == "" {
						rf = "/"
					}
					return rf == key
				})
			}, nil)
	}
	if len(rep.folders) > most {
		a.settingsRow(fmt.Sprintf("还有 %d 个较小的文件夹", len(rep.folders)-most), "", false, nil)
	}
}

func (a *AppState) renderStorageKinds(rep storageReport) {
	var shown []storageKind
	for _, k := range rep.kinds {
		if k.count > 0 {
			shown = append(shown, k)
		}
	}
	for n, k := range shown {
		name, col := k.name, k.color
		a.storageRow("格式 "+name, n < len(shown)-1,
			func() { a.iconTile("FileImage", col, 30) },
			name, fmt.Sprintf("%d 个文件 · 平均 %s · 占 %s", k.count, FormatBytes(k.bytes/int64(max(k.count, 1))), percent(k.bytes, rep.total)),
			float64(k.bytes)/float64(max(rep.total, 1)), col, FormatBytes(k.bytes),
			func() { a.ShowStorageView(name+" 文件", kindKeep(name)) }, nil)
	}
}

func (a *AppState) renderStorageYears(rep storageReport) {
	var largest int64
	for _, y := range rep.years {
		largest = max(largest, y.bytes)
	}
	for n, y := range rep.years {
		key := y.key
		title := key + " 年"
		if key == "未知" {
			title = "日期未知"
		}
		a.storageRow("年份 "+title, n < len(rep.years)-1,
			func() { a.iconTile("CalendarDays", tintOrange, 30) },
			title, fmt.Sprintf("%d 个文件 · 占 %s · 按修改日期", y.count, percent(y.bytes, rep.total)),
			float64(y.bytes)/float64(max(largest, 1)), tintOrange, FormatBytes(y.bytes),
			func() {
				a.ShowStorageView(title+"的文件", func(r *library.AssetRecord) bool { return storageYear(r) == key })
			}, nil)
	}
}
