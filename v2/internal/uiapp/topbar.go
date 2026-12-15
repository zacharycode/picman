package uiapp

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"picman/internal/library"
	"picman/internal/protocol"
)

// renderGlobalTopBar follows Picman v0.1.97 TopBar.tsx:
// 38px full-width toolbar with macOS inset traffic lights on left, drag region across middle,
// and Inspector Toggle + Settings icon buttons on far right.
func (a *AppState) renderGlobalTopBar() {
	ui.Row().
		Style(
			s.Width(s.Fill),
			s.Height(TopBarHeight),
			s.NoShrink(true),
			s.Padding(0, 12, 0, 76),
			s.Align(s.Center),
			s.Gap(4),
			s.Background(func() s.Color { return a.tokens().Toolbar }),
			s.BorderWidth(0, 0, 1, 0),
			s.BorderColor(func() s.Color { return a.tokens().Border }),
		).
		DragWindow().
		Children(func() {
			ui.Spacer()
			a.IconBtn("sidebar.right", "◧", "显示/隐藏右侧信息栏", func() bool {
				return a.inspectorOpen.Get()
			}, a.ToggleInspector)
			a.IconBtn("slider.horizontal.3", "⚙", "偏好设置", func() bool {
				return a.activeModal.Get() == ModalSettings
			}, func() {
				if a.activeModal.Peek() == ModalSettings {
					a.activeModal.Set(ModalNone)
				} else {
					a.OpenSettings()
				}
			})
		})
}

// renderViewToolbar follows Picman v0.1.97 LibraryView.tsx .view-toolbar:
// Breadcrumb | Search input | [- Slider 90..240 +] | Spacer | Sort / Filter / Refresh | Adaptive / Masonry / List
func (a *AppState) renderViewToolbar() {
	ui.Row().
		Style(
			s.Width(s.Fill),
			s.Height(39),
			s.NoShrink(true),
			s.Padding(0, 10), s.Align(s.Center), s.Gap(12),
			s.Background(func() s.Color { return a.tokens().Bg }),
			s.BorderWidth(0, 0, 1, 0),
			s.BorderColor(func() s.Color { return a.tokens().Border }),
		).
		Children(func() {
			// Breadcrumb path
			ui.Text(func() string {
				_ = a.libraryRev.Get()
				if a.catalog == nil {
					return "Picman"
				}
				f := a.activeFolder.Get()
				if f == "" || f == "/" {
					return a.catalog.Name
				}
				return strings.TrimPrefix(f, "/")
			}).Style(
				s.FontSize(13),
				s.FontWeight(s.Weight(600)),
				s.NoWrap(true),
				s.Ellipsis("…"),
				s.Width(0), s.MinWidth(0), s.Grow(2),
			)

			// Search box (native macOS Chinese IME)
			ui.Row().Style(s.Width(0), s.MinWidth(0), s.Grow(3), s.Align(s.Center), s.Height(30), s.Gap(5), s.Padding(0, 12), s.Radius(15), s.BorderWidth(1), s.BorderColor(s.Palette.BorderStrong), s.Background(s.Palette.Surface)).Children(func() {
				RenderSymbol("magnifyingglass", 13, s.Palette.TextMuted, "")
				ui.TextInput(a.searchQuery).Placeholder("搜索素材").Label("搜索素材").Style(s.MinWidth(0), s.Width(0), s.Grow(1), s.FontSize(12), s.Height(26), s.Padding(0, 4), s.BorderWidth(0), s.Background(s.Color{}))
				ui.Show(func() bool { return a.searchQuery.Get() != "" }, func() { a.IconBtn("X", "", "清除搜索", nil, func() { a.searchQuery.Set("") }).Style(s.Width(16)) })
			})

			// Thumbnail size slider with - / + steppers (exact 90..240 range)
			ui.Row().Style(s.Align(s.Center), s.Gap(4)).Children(func() {
				a.IconBtn("minus.magnifyingglass", "−", "缩小缩略图", nil, func() { a.AdjustThumbSize(-10) }).Style(s.Width(21))
				a.sizeSlider()
				a.IconBtn("plus.magnifyingglass", "+", "放大缩略图", nil, func() { a.AdjustThumbSize(10) }).Style(s.Width(21))
			})

			// Action Group 1: Sort / Filter / Refresh
			ui.Row().Style(s.Align(s.Center), s.Gap(2)).Children(func() {
				a.IconBtn("arrow.up.arrow.down", "↕", "排序", func() bool {
					return a.sortOpen.Get()
				}, func() {
					a.filterOpen.Set(false)
					a.sortOpen.Update(func(v bool) bool { return !v })
				})

				a.IconBtn("line.3.horizontal.decrease.circle", "筛选", "筛选", func() bool {
					return a.filterOpen.Get() || a.activeKind.Get() != "" || a.thumbFilter.Get() != ThumbFilterAll || a.colorIndex.Get() >= 0
				}, func() {
					a.sortOpen.Set(false)
					a.advancedFilter = false
					a.filterOpen.Update(func(v bool) bool { return !v })
				}).ContextMenu(func(m *ui.Menu) {
					m.Item("按主色筛选").OnClick(func() { a.filterOpen.Set(false); a.advancedFilter = true; a.filterOpen.Set(true) })
					m.Item("仅看收藏").OnClick(func() {
						if a.navSection.Peek() == NavFavorites {
							a.navSection.Set(NavLibrary)
						} else {
							a.navSection.Set(NavFavorites)
						}
					})
					m.Item("重置筛选").OnClick(func() {
						a.navSection.Set(NavLibrary)
						a.activeKind.Set("")
						a.thumbFilter.Set(ThumbFilterAll)
						a.colorIndex.Set(-1)
					})
				})

				a.IconBtn("arrow.clockwise", "↻", "刷新资源库", nil, func() {
					a.RescanCurrentLibrary()
					a.Toast("正在刷新资源库…")
				})
			})

			// Vertical hairline separator
			ui.Box().Style(s.Width(1), s.Height(16), s.Background(func() s.Color { return a.tokens().BorderHi }))

			// Action Group 2: Adaptive / Masonry / List view mode buttons
			ui.Row().Style(s.Align(s.Center), s.Gap(2)).Children(func() {
				a.IconBtn("square.grid.2x2", "网格", "自适应视图", func() bool {
					return a.viewMode.Get() == ViewAdaptive
				}, func() { a.SetViewMode(ViewAdaptive) })

				a.IconBtn("rectangle.split.3x1", "瀑布", "瀑布流视图", func() bool {
					return a.viewMode.Get() == ViewMasonry
				}, func() { a.SetViewMode(ViewMasonry) })

				a.IconBtn("list.bullet", "列表", "列表视图", func() bool {
					return a.viewMode.Get() == ViewList
				}, func() { a.SetViewMode(ViewList) })
			})
		})
}

// renderTagBar mirrors original Picman .tag-bar (height 34px, 全部 + top 10 tags + active filter clear chips).
func (a *AppState) renderTagBar() {
	ui.Row().Style(s.Width(s.Fill), s.NoShrink(true), s.Height(39), s.Padding(0, 12), s.Gap(15), s.Align(s.Center), s.Overflow(s.Clip)).Children(func() {
		ui.Dynamic(func() {
			_ = a.libraryRev.Get()
			item := func(tag string) {
				label := tag
				if label == "" {
					label = "全部"
				}
				ui.Row().Label("筛选 "+label).Style(s.Align(s.Center), s.Gap(4), s.NoShrink(true), s.Cursor(s.CursorPointer), s.Hover(s.Background(a.tokens().HoverStrong)), hoverFade).OnClick(func() {
					next := tag
					if a.activeTag.Peek() == tag {
						next = ""
					}
					a.activeTag.Set(next)
					a.navSection.Set(NavLibrary)
				}).Children(func() {
					ui.Text(label).Style(s.FontSize(12), s.TextColor(func() s.Color {
						if a.activeTag.Get() == tag {
							return a.tokens().TextStrong
						}
						return a.tokens().Text
					}))
					ui.Text("▾").Style(s.FontSize(9), s.TextColor(a.tokens().Muted))
				})
			}
			item("")
			if a.catalog != nil {
				for _, tag := range a.catalog.Tags[:min(len(a.catalog.Tags), 10)] {
					item(tag)
				}
			}
		})
	})
}

// renderMultiSelectBar mirrors original Picman .multiselect-bar (shown when selectedCount > 1).
func (a *AppState) renderMultiSelectBar() {
	ui.Show(func() bool {
		_ = a.selectionRev.Get()
		return len(a.selectedSet) > 1
	}, func() {
		ui.Row().
			Style(
				s.Width(s.Fill),
				s.Height(34),
				s.NoShrink(true),
				s.Padding(0, 12),
				s.Align(s.Center),
				s.Gap(6), s.Background(func() s.Color { return a.tokens().AccentBg }),
				s.BorderWidth(0, 0, 1, 0),
				s.BorderColor(func() s.Color { return a.tokens().Border }),
				barFade,
			).
			Children(func() {
				ui.Text(func() string {
					_ = a.selectionRev.Get()
					return fmt.Sprintf("已选择 %d 个素材", len(a.selectedSet))
				}).Style(s.FontSize(11.5), s.NoWrap(true), s.TextColor(s.Palette.Accent))
				ui.Show(func() bool {
					w := a.ctx.Size().Get().Width - float32(a.sidebarWidth.Get())
					if a.inspectorOpen.Get() {
						w -= float32(a.inspectorWidth.Get())
					}
					return w >= 710
				}, func() {
					ui.Text("Shift+点击连续选择 · ⌘/Ctrl+点击切换选择").Style(s.FontSize(11), s.TextColor(s.Palette.Accent), s.NoWrap(true))
				})
				ui.Spacer()
				for _, b := range []struct {
					label, icon string
					fn          func()
				}{
					{"左转", "RotateCcw", func() { a.RotateSelected(3) }}, {"右转", "RotateCw", func() { a.RotateSelected(1) }}, {"调整/压缩", "slider.horizontal.3", func() { a.activeModal.Set(ModalBatch) }}, {"分享", "Share2", a.ShareSelected}, {"删除", "trash", a.TrashSelected},
				} {
					col := a.tokens().Accent
					if b.label == "删除" {
						col = a.tokens().Danger
					}

					width := float32(61)
					if b.label == "调整/压缩" {
						width = 87
					}
					ui.Row().Label(b.label).Style(s.Width(width), s.MinWidth(35), s.Height(24), s.Align(s.Center), s.Justify(s.Center), s.Gap(4), s.BorderColor(col), s.BorderWidth(.6), s.Radius(4), s.Cursor(s.CursorPointer), s.Hover(s.Background(a.tokens().HoverStrong))).OnClick(b.fn).Children(func() {
						RenderSymbol(b.icon, 13, col, "")
						ui.Text(b.label).Style(s.FontSize(11.5), s.TextColor(col), s.NoWrap(true))
					})
				}

			})
	})
}

// renderStatusBar mirrors original Picman .assets-statusbar (height 26px at bottom of center pane).
func (a *AppState) renderStatusBar() {
	ui.Row().
		Style(
			s.Width(s.Fill),
			s.Height(26),
			s.NoShrink(true),
			s.Padding(0, 10), s.Align(s.Center), s.Gap(12),
			s.Background(func() s.Color { return a.tokens().Bg }),
			s.BorderWidth(1, 0, 0, 0),
			s.BorderColor(func() s.Color { return a.tokens().Border }),
		).
		Children(func() {
			ui.Text(func() string {
				_ = a.filterRev.Get()
				_ = a.selectionRev.Get()
				visCount := len(a.visibleIdx)
				selCount := len(a.selectedSet)
				if selCount > 0 {
					return fmt.Sprintf("%d 个素材 · 已选择 %d 个", visCount, selCount)
				}
				return fmt.Sprintf("%d 个素材", visCount)
			}).Style(s.FontSize(11), s.TextColor(func() s.Color { return a.tokens().Muted }))

			ui.Show(a.thumbRunning, func() {
				ui.Text(a.thumbProgress).Style(s.FontSize(11), s.TextColor(func() s.Color { return a.tokens().Accent }))
			})

			ui.Spacer()

			ui.Text(func() string {
				mode := map[ViewMode]string{ViewList: "列表", ViewMasonry: "瀑布流", ViewAdaptive: "自适应"}[a.viewMode.Get()]
				if msg := a.statusMsg.Get(); msg != "" {
					return mode + " · " + msg
				}
				return mode

			}).Style(s.FontSize(11), s.TextColor(func() s.Color { return a.tokens().Muted }))
		})
}

// renderSortAndFilterPopovers renders right-aligned SortDropdown and FilterPopover below view-toolbar.
func (a *AppState) renderSortAndFilterPopovers() {
	ui.Show(func() bool { return a.sortOpen.Get() || a.filterOpen.Get() }, func() {
		ui.Box().Style(s.Position(s.Absolute), s.Top(39), s.Left(0), s.Right(0), s.Bottom(0)).OnClick(func() { a.sortOpen.Set(false); a.filterOpen.Set(false) })
	})

	// Sort Dropdown (matching SortDropdown.tsx)
	ui.Show(a.sortOpen, func() {
		ui.Column().
			Style(
				s.Position(s.Absolute),
				s.Top(38), s.Right(162), s.Width(190), s.Shadow(s.BoxShadow{Y: 7, Blur: 16, Color: s.RGBA(0, 0, 0, .28)}),
				s.Radius(8),
				s.Padding(6),
				s.Gap(2),
				s.Background(func() s.Color { return a.tokens().Surface }),
				s.BorderWidth(1),
				s.BorderColor(func() s.Color { return a.tokens().BorderHi }),
				popIn,
			).
			Children(func() {
				ui.Text("排序方式").Style(s.FontSize(10.5), s.TextColor(func() s.Color { return a.tokens().Muted }), s.Padding(4, 8))
				a.sortOptionRow("名称", func() bool { return a.sortField.Get() == library.SortName }, func() {
					a.sortField.Set(library.SortName)
					a.sortOpen.Set(false)
					a.ScheduleSavePrefs()
				})
				a.sortOptionRow("修改时间", func() bool { return a.sortField.Get() == library.SortDate }, func() {
					a.sortField.Set(library.SortDate)
					a.sortOpen.Set(false)
					a.ScheduleSavePrefs()
				})
				a.sortOptionRow("文件大小", func() bool { return a.sortField.Get() == library.SortSize }, func() {
					a.sortField.Set(library.SortSize)
					a.sortOpen.Set(false)
					a.ScheduleSavePrefs()
				})
				a.sortOptionRow("文件类型", func() bool { return a.sortField.Get() == library.SortType }, func() {
					a.sortField.Set(library.SortType)
					a.sortOpen.Set(false)
					a.ScheduleSavePrefs()
				})
				ui.Divider()
				ui.Text("排列顺序").Style(s.FontSize(10.5), s.TextColor(func() s.Color { return a.tokens().Muted }), s.Padding(4, 8))
				a.sortOptionRow("升序", func() bool { return !a.sortDesc.Get() }, func() {
					a.sortDesc.Set(false)
					a.sortOpen.Set(false)
					a.ScheduleSavePrefs()
				})
				a.sortOptionRow("降序", func() bool { return a.sortDesc.Get() }, func() {
					a.sortDesc.Set(true)
					a.sortOpen.Set(false)
					a.ScheduleSavePrefs()
				})
			})
	})

	ui.Show(a.filterOpen, func() {
		tok := a.tokens()
		ui.Column().Style(s.Position(s.Absolute), s.Top(78), s.Right(8), s.Width(220), s.Padding(12), s.Gap(10), s.BorderWidth(1), s.BorderColor(tok.BorderHi), s.Radius(7), s.Background(tok.Surface2), s.Shadow(s.BoxShadow{Y: 10, Blur: 22, Color: s.RGBA(0, 0, 0, .35)}), popIn).Children(func() {
			line(func() {
				ui.Text("筛选").Style(s.FontSize(12), s.FontWeight(s.Weight(600)))
				ui.Spacer()
				a.IconBtn("X", "", "关闭筛选", nil, func() { a.filterOpen.Set(false) }).Style(s.Height(24), s.Background(tok.Hover))
			})
			if !a.advancedFilter {
				label := strings.ToUpper(string(a.activeKind.Peek()))
				if label == "" {
					label = "全部类型"
				}
				kind := ui.NewSignal(label)
				states := map[ThumbFilterState]string{ThumbFilterAll: "全部", ThumbFilterGenerated: "已生成", ThumbFilterPending: "待生成"}
				status := ui.NewSignal(states[a.thumbFilter.Peek()])
				choice := func(name string, v *ui.Signal[string], items []string) {
					ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
						ui.Text(name).Style(s.FontSize(11.5), s.TextColor(tok.Text2))
						ui.Select(v, items).Label(name+"筛选").Style(s.Width(s.Fill), s.Height(27), s.FontSize(12))
					})
				}
				choice("文件类型", kind, []string{"全部类型", "PNG", "JPG", "WEBP", "GIF", "AVIF", "SVG", "PDF", "HEIC"})
				choice("缩略图", status, []string{"全部", "已生成", "待生成"})
				ui.Watch(func() [2]string { return [2]string{kind.Get(), status.Get()} }, func(now, _ [2]string) {
					v := now[0]
					if v == "全部类型" {
						v = ""
					}
					a.activeKind.Set(protocol.AssetKind(strings.ToLower(v)))
					for st, name := range states {
						if name == now[1] {
							a.thumbFilter.Set(st)
						}
					}
				})
				return
			}

			ui.Column().Style(s.Gap(5)).Children(func() {
				ui.Row().Style(s.Align(s.Center)).Children(func() {
					ui.Text("按主色筛选").Style(s.FontSize(11), s.TextColor(func() s.Color { return a.tokens().Text2 }))
					ui.Spacer()
					ui.Text(func() string {
						return fmt.Sprintf("占比 ≥ %.0f%%", a.colorMinShare.Get()*100)
					}).Style(s.FontSize(10.5), s.TextColor(func() s.Color { return a.tokens().Muted }))
				})
				ui.Row().Style(s.Wrap(true), s.Gap(6)).Children(func() {
					for idx, sw := range ColorWall {
						i := idx
						col := s.RGB(sw.R, sw.G, sw.B)
						ui.Box().
							Style(s.Width(20), s.Height(20), s.Radius(10), s.Background(col), s.Cursor(s.CursorPointer)).
							Style(s.BorderWidth(func() float32 {
								if a.colorIndex.Get() == i {
									return 2.5
								}
								return 1
							}), s.BorderColor(func() s.Color {
								if a.colorIndex.Get() == i {
									return a.tokens().Accent
								}
								return s.RGBA(0, 0, 0, 0.25)
							})).
							OnClick(func() {
								if a.colorIndex.Peek() == i {
									a.colorIndex.Set(-1)
								} else {
									a.colorIndex.Set(i)
								}
							})
					}
				})
				ui.Slider(a.colorMinShare, 0.08, 0.60).Style(s.Width(s.Fill))
			})
		})
	})
}

func (a *AppState) sortOptionRow(label string, activeFn func() bool, onClick func()) {
	ui.Row().
		Style(
			s.Width(s.Fill),
			s.Height(28),
			s.Padding(0, 8),
			s.Radius(5),
			s.Align(s.Center),
			s.Cursor(s.CursorPointer),
			s.Hover(s.Background(s.Palette.SurfaceHover)),
			hoverFade,
		).
		Style(s.Background(func() s.Color {
			if activeFn() {
				return a.tokens().AccentBg
			}
			return s.Color{}
		})).
		OnClick(onClick).
		Children(func() {
			ui.Text(label).Style(s.FontSize(12), s.Grow(1), s.TextColor(func() s.Color {
				if activeFn() {
					return a.tokens().Accent
				}
				return a.tokens().Text
			}))
			ui.Text(func() string {
				if activeFn() {
					return "✓"
				}
				return ""
			}).Style(s.FontSize(12), s.TextColor(func() s.Color { return a.tokens().Accent }))
		})
}
