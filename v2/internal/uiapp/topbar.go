package uiapp

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"picman/internal/library"
	"picman/internal/protocol"
)

// renderUnifiedTopBar renders the sleek 44px Sooty-style toolbar spanning ONLY the main canvas
// + Inspector (the full-height sidebar owns the traffic lights on the left; when collapsed,
// this bar dynamically pads for traffic lights and reveals the sidebar expand toggle).
func (a *AppState) renderUnifiedTopBar() {
	ui.Row().
		Style(
			s.Width(s.Fill),
			s.Height(TopBarHeight),
			s.NoShrink(true),
			s.Align(s.Center),
			s.Gap(10),
			s.Background(func() s.Color { return a.tokens().Toolbar }),
			s.BorderWidth(0, 0, 1, 0),
			s.BorderColor(func() s.Color { return a.tokens().Border }),
		).
		Style(s.PaddingLeft(func() float32 {
			if a.sidebarOpen.Get() {
				return 8 // + 6px breadcrumb padding = exact 14px gallery left rail!
			}
			return 78
		}), s.PaddingRight(14)).
		DragWindow().
		Children(func() {
			// When sidebar is collapsed, show native sidebar.left toggle right next to traffic lights
			ui.Show(func() bool { return !a.sidebarOpen.Get() }, func() {
				a.IconBtn("sidebar.left", "◧", "显示/隐藏左侧栏 (⌘\\)", nil, a.ToggleSidebar).Style(s.Width(26), s.Height(26))
			})

			// Current location title / breadcrumb (clickable to jump back to 全部素材)
			ui.Box().
				Style(s.Padding(4, 6), s.Radius(rSM), s.Cursor(s.CursorPointer), s.Hover(s.Background(a.tokens().Hover)), hoverFade, s.MaxWidth(180), s.MinWidth(0), s.Overflow(s.Clip)).
				OnClick(func() {
					a.navSection.Set(NavLibrary)
					a.activeFolder.Set("/")
					a.ScheduleSavePrefs()
				}).
				Children(func() {
					ui.Text(func() string {
						_ = a.libraryRev.Get()
						switch a.navSection.Get() {
						case NavTrash:
							return "回收站"
						case NavFavorites:
							return "已收藏"
						case NavUntagged:
							return "未打标签"
						}
						if a.catalog == nil {
							return "Picman"
						}
						f := a.activeFolder.Get()
						if f == "" || f == "/" {
							return "全部素材"
						}
						return strings.TrimPrefix(f, "/")
					}).Style(
						s.FontSize(fsLabel),
						s.FontWeight(wSemibold),
						s.TextColor(a.tokens().TextStrong),
						s.SingleLine(true),
					)
				})

			// Recessed Sooty-style search pill (native macOS Chinese IME + ⌘F focus)
			ui.Row().
				Style(
					s.Grow(1),
					s.MinWidth(140),
					s.MaxWidth(310),
					s.Align(s.Center),
					s.Height(28),
					s.Gap(6),
					s.Padding(0, 10),
					s.Radius(14),
					s.BorderWidth(1),
					s.BorderColor(func() s.Color { return a.tokens().Border }),
					s.Background(func() s.Color { return a.tokens().SearchBg }),
				).
				Children(func() {
					RenderSymbol("magnifyingglass", 13, a.tokens().Muted, "")
					a.searchInputEl = ui.TextInput(a.searchQuery).
						Placeholder("搜索素材 (⌘F)").
						Label("搜索素材").
						Style(s.MinWidth(0), s.Width(0), s.Grow(1), s.FontSize(fsBody), s.Height(24), s.Padding(0, 2), s.BorderWidth(0), s.Background(func() s.Color { return a.tokens().SearchBg }))
					ui.Show(func() bool { return a.searchQuery.Get() != "" }, func() {
						a.IconBtn("X", "", "清除搜索", nil, func() { a.searchQuery.Set("") }).Style(s.Width(16), s.Height(16))
					})
				})

			ui.Spacer()

			// Group 1: macOS Segmented View Mode Pill + Pure/Caption Mode Toggle
			ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
				tok := a.tokens()
				ui.Row().
					Style(
						s.Height(26),
						s.Padding(2),
						s.Gap(1),
						s.Align(s.Center),
						s.Radius(rSM),
						s.Background(tok.Surface2),
						s.BorderWidth(1),
						s.BorderColor(tok.Border),
					).
					Children(func() {
						a.segmentedViewBtn("square.grid.2x2", "自适应视图", ViewAdaptive)
						a.segmentedViewBtn("rectangle.split.3x1", "瀑布流视图", ViewMasonry)
						a.segmentedViewBtn("list.bullet", "列表视图", ViewList)
					})

				a.IconBtn("Type", "字", "显示/隐藏文件名与角标", func() bool {
					return a.showCaptions.Get()
				}, a.ToggleShowCaptions).Style(s.Width(26), s.Height(26), s.Radius(rSM))
			})

			ui.Box().Style(s.Width(1), s.Height(14), s.Background(func() s.Color { return a.tokens().BorderHi }))

			// Group 2: Sort / Filter / Refresh
			ui.Row().Style(s.Align(s.Center), s.Gap(2)).Children(func() {
				a.IconBtn("arrow.up.arrow.down", "↕", "排序", func() bool {
					return a.sortOpen.Get()
				}, func() {
					a.filterOpen.Set(false)
					a.libraryMenuOpen.Set(false)
					a.sortOpen.Update(func(v bool) bool { return !v })
				}).Style(s.Width(26), s.Height(26), s.Radius(rSM))

				a.IconBtn("line.3.horizontal.decrease.circle", "筛选", "筛选", func() bool {
					return a.filterOpen.Get() || a.activeKind.Get() != "" || a.thumbFilter.Get() != ThumbFilterAll || a.colorIndex.Get() >= 0 || a.customColorHex.Get() != "" || a.navSection.Get() == NavFavorites
				}, func() {
					a.sortOpen.Set(false)
					a.libraryMenuOpen.Set(false)
					a.advancedFilter = false
					a.filterOpen.Update(func(v bool) bool { return !v })
				}).Style(s.Width(26), s.Height(26), s.Radius(rSM)).ContextMenu(func(m *ui.Menu) {
					m.Item("按主色筛选").OnClick(func() { a.filterOpen.Set(false); a.advancedFilter = true; a.filterOpen.Set(true) })
					m.Item("仅看收藏").OnClick(func() {
						if a.navSection.Peek() == NavFavorites {
							a.navSection.Set(NavLibrary)
						} else {
							a.navSection.Set(NavFavorites)
						}
					})
					m.Item("重置筛选").OnClick(a.ClearAllFilters)
				})

				a.IconBtn("arrow.clockwise", "↻", "刷新资源库", nil, func() {
					a.RescanCurrentLibrary()
					a.Toast("正在刷新资源库…")
				}).Style(s.Width(26), s.Height(26), s.Radius(rSM))
			})

			ui.Box().Style(s.Width(1), s.Height(14), s.Background(func() s.Color { return a.tokens().BorderHi }))

			// Group 3: Recorder, Inspector & Settings
			ui.Row().Style(s.Align(s.Center), s.Gap(2)).Children(func() {
				a.renderRecordButton()
				a.IconBtn("Smartphone", "", "手机互传", func() bool { return a.activeModal.Get() == ModalPhone }, a.OpenPhoneTransfer).Style(s.Width(26), s.Height(26), s.Radius(rSM))
				a.IconBtn("sidebar.right", "◧", "显示/隐藏右侧信息栏", func() bool {
					return a.inspectorOpen.Get()
				}, a.ToggleInspector).Style(s.Width(26), s.Height(26), s.Radius(rSM))

				a.IconBtn("slider.horizontal.3", "⚙", "偏好设置", func() bool {
					return a.activeModal.Get() == ModalSettings
				}, func() {
					if a.activeModal.Peek() == ModalSettings {
						a.activeModal.Set(ModalNone)
					} else {
						a.OpenSettings()
					}
				}).Style(s.Width(26), s.Height(26), s.Radius(rSM))
			})
		})
}

func (a *AppState) segmentedViewBtn(iconName, label string, mode ViewMode) {
	isActive := func() bool { return a.viewMode.Get() == mode }
	ui.Box().
		Label(label).
		Tooltip(label).
		Style(
			s.Width(26),
			s.Height(20),
			s.Radius(rSM),
			s.Cursor(s.CursorPointer),
			hoverFade,
		).
		Style(s.Background(func() s.Color {
			if isActive() {
				return a.tokens().Surface
			}
			return s.Color{}
		})).
		Style(s.Shadow(func() s.BoxShadow {
			if isActive() {
				return s.BoxShadow{Y: 1, Blur: 2, Color: s.RGBA(0, 0, 0, 0.10)}
			}
			return s.BoxShadow{}
		})).
		OnClick(func() { a.SetViewMode(mode) }).
		Draw(func(p *ui.Painter, r ui.Rect) {
			tok := a.tokens()
			col := tok.Text2
			if isActive() {
				col = tok.TextStrong
			}
			if icon := icons[iconName]; icon != nil {
				p.Icon(icon, ui.Rect{X: r.X + (r.W-13)/2, Y: r.Y + (r.H-13)/2, W: 13, H: 13}, col)
			}
		})
}

// renderActiveFilterBar replaces the duplicate top tag bar: takes 0px height during normal browsing
// and smoothly reveals removable filter pills ONLY when a tag, type, color, or favorites filter is active.
func (a *AppState) renderActiveFilterBar() {
	hasActiveFilter := func() bool {
		return a.activeTag.Get() != "" ||
			a.activeKind.Get() != "" ||
			a.thumbFilter.Get() != ThumbFilterAll ||
			a.navSection.Get() == NavFavorites ||
			a.navSection.Get() == NavUntagged ||
			a.colorIndex.Get() >= 0 ||
			a.customColorHex.Get() != ""
	}
	ui.Show(hasActiveFilter, func() {
		tok := a.tokens()
		ui.Row().
			Style(
				s.Width(s.Fill),
				s.NoShrink(true),
				s.Height(34),
				s.Padding(0, 12),
				s.Gap(8),
				s.Align(s.Center),
				s.Background(tok.Bg),
				s.BorderWidth(0, 0, 1, 0),
				s.BorderColor(tok.Border),
				barFade,
			).
			Children(func() {
				chip := func(label string, dot *s.Color, onRemove func()) {
					ui.Row().
						Style(
							s.Height(22),
							s.Padding(0, 6, 0, 8),
							s.Gap(5),
							s.Align(s.Center),
							s.Radius(11),
							s.Background(tok.Surface2),
							s.BorderWidth(1),
							s.BorderColor(tok.BorderHi),
						).
						Children(func() {
							if dot != nil {
								ui.Box().Style(s.Width(10), s.Height(10), s.Radius(rSM), s.Background(*dot), s.BorderWidth(0.5), s.BorderColor(s.RGBA(0, 0, 0, 0.2)))
							}
							ui.Text(label).Style(s.FontSize(fsMeta), s.TextColor(tok.Text), s.NoWrap(true))
							a.IconBtn("X", "", "移除筛选 "+label, nil, onRemove).Style(s.Width(16), s.Height(16))
						})
				}

				ui.Dynamic(func() {
					if a.navSection.Get() == NavFavorites {
						chip("仅看收藏", nil, func() { a.navSection.Set(NavLibrary) })
					}
					if a.navSection.Get() == NavUntagged {
						chip("未打标签", nil, func() { a.navSection.Set(NavLibrary) })
					}
					if tg := a.activeTag.Get(); tg != "" {
						chip("标签: "+tg, nil, func() { a.activeTag.Set("") })
					}
					if kd := a.activeKind.Get(); kd != "" {
						chip("类型: "+upperKindLabel(string(kd)), nil, func() { a.activeKind.Set("") })
					}
					if tf := a.thumbFilter.Get(); tf != ThumbFilterAll {
						lbl := "缩略图: 已生成"
						if tf == ThumbFilterPending {
							lbl = "缩略图: 待生成"
						}
						chip(lbl, nil, func() { a.thumbFilter.Set(ThumbFilterAll) })
					}
					if hex := a.customColorHex.Get(); hex != "" {
						c := s.Hex(hex)
						chip("主色 "+hex, &c, a.ClearColorFilter)
					} else if ci := a.colorIndex.Get(); ci >= 0 && ci < len(ColorWall) {
						sw := ColorWall[ci]
						c := s.RGB(sw.R, sw.G, sw.B)
						chip("主色 "+sw.Name, &c, a.ClearColorFilter)
					}
				})

				ui.Spacer()
				ui.Text("清除全部").
					Style(s.FontSize(fsMeta), s.TextColor(tok.Text2), s.Padding(2, 6), s.Radius(rXS), s.Cursor(s.CursorPointer), s.Hover(s.Background(tok.Hover)), hoverFade).
					OnClick(a.ClearAllFilters)
			})
	})
}

// renderMultiSelectBar floats a pill over the bottom of the grid while
// several images are chosen: what to do with them. It lays nothing out, so
// the grid does not move as it comes and goes.
func (a *AppState) renderMultiSelectBar() {
	const (
		btnW   = 32
		countW = 84
		pillH  = 44
	)
	type action struct {
		label, icon string
		fn          func()
		danger      bool
	}
	groups := [][]action{
		{{"向左旋转", "RotateCcw", func() { a.RotateSelected(3) }, false}, {"向右旋转", "RotateCw", func() { a.RotateSelected(1) }, false}},
		{{"压缩…", "Archive", a.OpenCompressSelection, false}, {"批量调整…", "slider.horizontal.3", func() { a.activeModal.Set(ModalBatch) }, false}},
		{{"分享…", "Share2", a.ShareSelected, false}, {"移到废纸篓", "trash", a.TrashSelected, true}},
	}
	// The pill's width: the count, the clear button, the groups and the
	// lines between them, and its padding.
	pillW := float32(8 + countW + 26 + 8)
	for _, g := range groups {
		pillW += 1 + 8 + float32(len(g))*btnW + float32(len(g)-1)*2 + 8
	}
	pillW += 6

	ui.Show(func() bool {
		_ = a.selectionRev.Get()
		return len(a.selectedSet) > 1
	}, func() {
		ui.Row().
			Label("多选操作栏").
			Style(
				s.Position(s.Absolute),
				s.Bottom(34+16),
				s.Left(func() s.Length {
					w := a.ctx.Size().Get().Width - a.EffectiveSidebarWidth()
					if a.inspectorOpen.Get() {
						w -= 5 + float32(a.inspectorWidth.Get())
					}
					return s.Px(max((w-pillW)/2, 8))
				}),
				s.Width(pillW),
				s.Height(pillH),
				s.Padding(0, 6, 0, 8),
				s.Align(s.Center),
				s.Radius(pillH/2),
				s.Background(func() s.Color {
					c := a.tokens().Surface
					c.A = 245
					return c
				}),
				s.BorderWidth(1),
				s.BorderColor(func() s.Color { return a.tokens().Border }),
				s.Shadow(s.BoxShadow{Y: 8, Blur: 28, Color: s.RGBA(0, 0, 0, 0.16)}),
				ui.Animate(&ui.Transition{
					Animation:    ui.Animation{Duration: motionEnter, Ease: easeGlide},
					ExitDuration: motionExit,
					ExitEase:     easeFade,
				}),
				s.Enter(s.Opacity(0), s.Translate(0, 10), s.Scale(0.98)),
				s.Exit(s.Opacity(0), s.Translate(0, 6)),
			).
			Children(func() {
				ui.Text(func() string {
					_ = a.selectionRev.Get()
					return fmt.Sprintf("已选 %d 项", len(a.selectedSet))
				}).Style(s.Width(countW), s.Padding(0, 0, 0, 8), s.FontSize(fsBody), s.FontWeight(wSemibold), s.NoWrap(true),
					s.TextColor(func() s.Color { return a.tokens().Text }))
				ui.Box().Label("取消选择").Tooltip("取消选择 (Esc)").
					Style(s.Width(26), s.Height(26), s.Radius(13), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
						s.Hover(s.Background(a.tokens().HoverStrong)), hoverFade).
					OnClick(a.ClearSelection).
					Children(func() { RenderSymbol("xmark", 11, a.tokens().Muted, "") })
				ui.Box().Style(s.Width(8))
				for _, g := range groups {
					ui.Box().Style(s.Width(1), s.Height(20), s.Background(func() s.Color { return a.tokens().Border }))
					ui.Row().Style(s.Padding(0, 8), s.Gap(2), s.Align(s.Center)).Children(func() {
						for _, b := range g {
							col, hover := a.tokens().Text2, a.tokens().HoverStrong
							if b.danger {
								col, hover = a.tokens().Danger, a.tokens().DangerBg
							}
							ui.Box().Label(b.label).Tooltip(b.label).
								Style(s.Width(btnW), s.Height(btnW), s.Radius(rMD), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
									s.Hover(s.Background(hover)), hoverFade).
								OnClick(b.fn).
								Children(func() { RenderSymbol(b.icon, 16, col, "") })
						}
					})
				}
			})
	})
}

// renderStatusBar renders the sleek 34px macOS Finder / Sooty footer inside the center pane:
// Exact 34px height aligns its top 1px hairline seamlessly with the Sidebar Trash bar!
func (a *AppState) renderStatusBar() {
	ui.Row().
		Style(
			s.Width(s.Fill),
			s.Height(34),
			s.NoShrink(true),
			s.Padding(0, 14),
			s.Align(s.Center),
			s.Gap(10),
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
			}).Style(s.FontSize(fsMeta), s.TextColor(func() s.Color { return a.tokens().Muted }))

			ui.Show(a.thumbRunning, func() {
				ui.Text(a.thumbProgress).Style(s.FontSize(fsMeta), s.TextColor(func() s.Color { return a.tokens().Accent }))
			})
			a.renderJobProgress()

			ui.Spacer()

			ui.Show(func() bool { return a.statusMsg.Get() != "" }, func() {
				ui.Text(a.statusMsg).Style(s.FontSize(fsMeta), s.TextColor(func() s.Color { return a.tokens().Muted }), s.SingleLine(true), s.MaxWidth(240))
			})

			// Refined Apple-native precision grid density control tucked cleanly at bottom-right
			ui.Show(func() bool { return a.viewMode.Get() != ViewList }, func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(2)).Children(func() {
					a.footerDensityBtn("minus.magnifyingglass", "缩小缩略图 (⌘-)", func() { a.AdjustThumbSize(-10) })
					a.sizeSlider()
					a.footerDensityBtn("plus.magnifyingglass", "放大缩略图 (⌘+)", func() { a.AdjustThumbSize(10) })
				})
			})
		})
}

func (a *AppState) footerDensityBtn(iconName, label string, fn func()) {
	ui.Box().
		Label(label).
		Tooltip(label).
		Style(s.Width(20), s.Height(20), s.Radius(rXS), s.Cursor(s.CursorPointer), s.Hover(s.Background(a.tokens().Hover)), hoverFade).
		OnClick(fn).
		Draw(func(p *ui.Painter, r ui.Rect) {
			if icon := icons[iconName]; icon != nil {
				p.Icon(icon, ui.Rect{X: r.X + (r.W-12)/2, Y: r.Y + (r.H-12)/2, W: 12, H: 12}, a.tokens().Muted)
			}
		})
}

// renderSortAndFilterPopovers renders right-aligned SortDropdown and FilterPopover below the unified 44px topbar.
func (a *AppState) renderSortAndFilterPopovers() {
	ui.Show(func() bool { return a.sortOpen.Get() || a.filterOpen.Get() }, func() {
		ui.Box().Style(s.Position(s.Absolute), s.Top(TopBarHeight), s.Left(0), s.Right(0), s.Bottom(0)).OnClick(func() { a.sortOpen.Set(false); a.filterOpen.Set(false) })
	})

	// Sort Dropdown
	ui.Show(a.sortOpen, func() {
		ui.Column().
			Style(
				s.Position(s.Absolute),
				s.Top(TopBarHeight+4), s.Right(130), s.Width(190), s.Shadow(s.BoxShadow{Y: 7, Blur: 16, Color: s.RGBA(0, 0, 0, .22)}),
				s.Radius(rMD),
				s.Padding(6),
				s.Gap(2),
				s.Background(func() s.Color { return a.tokens().Surface }),
				s.BorderWidth(1),
				s.BorderColor(func() s.Color { return a.tokens().BorderHi }),
				popIn,
			).
			Children(func() {
				ui.Text("排序方式").Style(s.FontSize(fsBadge), s.TextColor(func() s.Color { return a.tokens().Muted }), s.Padding(4, 8))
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
				a.sortOptionRow("评分", func() bool { return a.sortField.Get() == library.SortRating }, func() {
					a.sortField.Set(library.SortRating)
					a.sortDesc.Set(true)
					a.sortOpen.Set(false)
					a.ScheduleSavePrefs()
				})
				ui.Divider()
				ui.Text("排列顺序").Style(s.FontSize(fsBadge), s.TextColor(func() s.Color { return a.tokens().Muted }), s.Padding(4, 8))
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
		ui.Column().Style(s.Position(s.Absolute), s.Top(TopBarHeight+4), s.Right(100), s.Width(226), s.Padding(12), s.Gap(10), s.BorderWidth(1), s.BorderColor(tok.BorderHi), s.Radius(rMD), s.Background(tok.Surface), s.Shadow(s.BoxShadow{Y: 10, Blur: 22, Color: s.RGBA(0, 0, 0, .24)}), popIn).Children(func() {
			line(func() {
				ui.Text("筛选").Style(s.FontSize(fsBody), s.FontWeight(wSemibold))
				ui.Spacer()
				a.IconBtn("X", "", "关闭筛选", nil, func() { a.filterOpen.Set(false) }).Style(s.Height(22), s.Width(22))
			})
			if !a.advancedFilter {
				label := strings.ToUpper(string(a.activeKind.Peek()))
				if label == "" {
					label = "全部类型"
				} else if a.activeKind.Peek() == protocol.KindVideo {
					label = "视频"
				}
				kind := ui.NewSignal(label)
				states := map[ThumbFilterState]string{ThumbFilterAll: "全部", ThumbFilterGenerated: "已生成", ThumbFilterPending: "待生成"}
				status := ui.NewSignal(states[a.thumbFilter.Peek()])
				choice := func(name string, v *ui.Signal[string], items []string) {
					ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
						ui.Text(name).Style(s.FontSize(fsMeta), s.TextColor(tok.Text2))
						ui.Select(v, items).Label(name+"筛选").Style(s.Width(s.Fill), s.Height(27), s.FontSize(fsBody))
					})
				}
				choice("文件类型", kind, []string{"全部类型", "PNG", "JPG", "WEBP", "GIF", "AVIF", "SVG", "PDF", "HEIC", "JXL", "视频"})
				choice("缩略图", status, []string{"全部", "已生成", "待生成"})
				ui.Watch(func() [2]string { return [2]string{kind.Get(), status.Get()} }, func(now, _ [2]string) {
					v := now[0]
					if v == "全部类型" {
						v = ""
					} else if v == "视频" {
						v = string(protocol.KindVideo)
					}
					a.activeKind.Set(protocol.AssetKind(strings.ToLower(v)))
					for st, name := range states {
						if name == now[1] {
							a.thumbFilter.Set(st)
						}
					}
				})
				ui.Divider()
			}

			// Always include the OKLab color wall directly inside FilterPopover (no hidden right-click needed!)
			ui.Column().Style(s.Gap(6)).Children(func() {
				ui.Row().Style(s.Align(s.Center)).Children(func() {
					ui.Text("按主色筛选").Style(s.FontSize(fsMeta), s.TextColor(func() s.Color { return a.tokens().Text2 }))
					ui.Spacer()
					ui.Text(func() string {
						return fmt.Sprintf("占比 ≥ %.0f%%", a.colorMinShare.Get()*100)
					}).Style(s.FontSize(fsBadge), s.TextColor(func() s.Color { return a.tokens().Muted }))
				})
				ui.Row().Style(s.Wrap(true), s.Gap(6)).Children(func() {
					for idx, sw := range ColorWall {
						i := idx
						col := s.RGB(sw.R, sw.G, sw.B)
						ui.Box().
							Style(s.Width(20), s.Height(20), s.Radius(rLG), s.Background(col), s.Cursor(s.CursorPointer)).
							Style(s.BorderWidth(func() float32 {
								if a.colorIndex.Get() == i {
									return 2.5
								}
								return 1
							}), s.BorderColor(func() s.Color {
								if a.colorIndex.Get() == i {
									return a.tokens().Accent
								}
								return s.RGBA(0, 0, 0, 0.22)
							})).
							OnClick(func() {
								a.customColorHex.Set("")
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

			ui.Divider()
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
				ui.Text("最低评分").Style(s.FontSize(fsMeta), s.TextColor(func() s.Color { return a.tokens().Text2 }), s.Grow(1))
				a.renderRatingStars(a.minRating.Get, func(n int) {
					if a.minRating.Peek() == n {
						a.minRating.Set(0)
					} else {
						a.minRating.Set(n)
					}
				}, 12, false)
			})

			ui.Divider()
			ui.Row().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
				a.action("清除筛选", "", func() {
					a.ClearAllFilters()
					a.minRating.Set(0)
				}).Style(s.Width(0), s.Grow(1)).Disabled(func() bool { _ = a.filterRev.Get(); return !a.hasActiveFilter() })
				a.action("存为智能文件夹", "sparkles", a.OpenSaveSmartFolder).Style(s.Width(0), s.Grow(2)).Disabled(func() bool { _ = a.filterRev.Get(); return !a.hasActiveFilter() })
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
			s.Radius(rSM),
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
			ui.Text(label).Style(s.FontSize(fsBody), s.Grow(1), s.TextColor(func() s.Color {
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
			}).Style(s.FontSize(fsBody), s.TextColor(func() s.Color { return a.tokens().Accent }))
		})
}
