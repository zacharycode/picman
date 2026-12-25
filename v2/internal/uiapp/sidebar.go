package uiapp

import (
	"fmt"
	"path/filepath"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"picman/internal/darwin"
)

// renderSidebar renders a full-height macOS / Sooty-style sidebar spanning from Y=0 to window bottom:
// 0) 44px draggable header strip housing macOS traffic lights + sidebar collapse button
// 1) Folder pane (Library Switcher + Open/Search + Smart Nav [全部素材 / 已收藏 / 未打标签] + pinned & drag-target folders)
// 2) Tag pane (inset rounded tag rows that also accept dropped assets for instant batch tagging!)
// 3) Bottom Trash row (accepts dropped assets + right-click empty trash, aligned 34px hairline with Status Bar)
func (a *AppState) renderSidebar() {
	ui.Column().Style(
		s.Width(func() s.Length { return s.Px(float32(a.sidebarWidth.Get())) }),
		s.NoShrink(true),
		s.Height(s.Fill),
		s.Background(func() s.Color { return a.tokens().Sidebar }),
	).Children(func() {
		// ── 0. Full-Height Top Traffic-Light Header (44px, draggable) ──
		// Right-aligned 24x24 toggle shares the exact W-8 right rail with the search icon below!
		ui.Row().
			Style(
				s.Width(s.Fill),
				s.Height(TopBarHeight),
				s.NoShrink(true),
				s.Padding(0, 8, 0, 76),
				s.Align(s.Center),
				s.Gap(4),
			).
			DragWindow().
			Children(func() {
				ui.Spacer()
				a.IconBtn("sidebar.left", "◧", "显示/隐藏左侧栏 (⌘\\)", nil, a.ToggleSidebar).Style(s.Width(24), s.Height(24), s.Radius(rSM))
			})

		// ── 1. Library & Folder Pane ──
		ui.Column().Style(s.Height(func() s.Length {
			return s.Px(min(float32(a.folderHeight.Get()), a.ctx.Size().Get().Height-180))
		}), s.NoShrink(true), s.Width(s.Fill), s.Overflow(s.Clip)).Children(func() {
			// Library Switcher header + Open Folder + Folder Search toggle (unified 8px outer rail & 24x24 icon buttons)
			ui.Row().Style(
				s.Width(s.Fill),
				s.Height(34),
				s.NoShrink(true),
				s.Padding(0, 8, 2, 8),
				s.Align(s.Center),
				s.Gap(2),
				s.Overflow(s.Clip),
			).Children(func() {
				ui.Row().
					Label("切换资源库").
					Tooltip(func() string {
						_ = a.libraryRev.Get()
						if a.libCat() == nil {
							return "切换资源库或查看最近打开"
						}
						return a.libCat().Name + "（点击切换资源库）"
					}).
					Style(
						s.Width(0),
						s.Grow(1),
						s.MinWidth(0),
						s.Overflow(s.Clip),
						s.Padding(4, 8),
						s.Gap(4),
						s.Align(s.Center),
						s.Radius(rSM),
						s.Cursor(s.CursorPointer),
						s.Hover(s.Background(a.tokens().Hover)),
						hoverFade,
					).
					OnClick(func() {
						a.sortOpen.Set(false)
						a.filterOpen.Set(false)
						a.libraryMenuOpen.Update(func(v bool) bool { return !v })
					}).
					Children(func() {
						ui.Text(func() string {
							_ = a.libraryRev.Get()
							if c := a.libCat(); c != nil {
								return c.Name
							}
							return "未打开资源库"
						}).Style(
							s.FontSize(fsLabel),
							s.FontWeight(wSemibold),
							s.TextColor(a.tokens().TextStrong),
							s.SingleLine(true),
						)
						RenderSymbol("ChevronDown", 12, a.tokens().Muted, "▾")
					})

				// Open a new folder as library (⌘O)
				a.IconBtn("FolderOpen", "📂", "打开图片文件夹作为资源库 (⌘O)", nil, a.PickAndOpenLibrary).Style(s.Width(24), s.Height(24), s.Radius(rSM))

				// Toggle folder search input (aligned vertically to exact same X as sidebar.left above!)
				a.IconBtn("magnifyingglass", "🔍", "搜索文件夹", func() bool {
					return a.folderSearchOpen.Get()
				}, func() {
					open := !a.folderSearchOpen.Peek()
					a.folderSearchOpen.Set(open)
					if !open {
						a.folderSearch.Set("")
					}
				}).Style(s.Width(24), s.Height(24), s.Radius(rSM))
			})

			// Collapsible inline folder search box
			ui.Show(a.folderSearchOpen, func() {
				ui.Box().Style(s.Padding(0, 10, 6, 10), s.NoShrink(true), barFade).Children(func() {
					ui.TextInput(a.folderSearch).
						Placeholder("搜索文件夹").AutoFocus().
						Style(s.Width(s.Fill))
				})
			})

			// Scrollable inset-rounded macOS sidebar rows (zero-rebuild reactive selection + drag-and-drop targets!)
			ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(1), s.Padding(2, 8, 8, 8)).Children(func() {
					ui.Dynamic(func() {
						_ = a.libraryRev.Get()
						_ = a.extRev.Get()
						q := strings.ToLower(strings.TrimSpace(a.folderSearch.Get()))
						// While an external folder is open the list stays the
						// library's, with the external folders among its folders.
						cat := a.libCat()
						ext := a.isExternal()
						extGroups := a.externalGroups(cat, q)

						if cat == nil {
							ui.Box().Style(s.Padding(8, 4)).Children(func() {
								ui.Button("打开图片文件夹").Style(s.Width(s.Fill)).OnClick(a.PickAndOpenLibrary)
							})
							return
						}

						tok := a.tokens()
						if q == "" {
							// 1) "全部素材" row (drop assets here to move to library root "/")
							isAllSel := ui.NewMemo(func() bool {
								return !ext && a.navSection.Get() == NavLibrary && a.activeFolder.Get() == "/"
							})
							allDropOver := ui.NewSignal(false)
							ui.Row().
								Label("全部素材").
								Style(
									s.Width(s.Fill),
									s.Height(28),
									s.Padding(0, 8),
									s.Radius(rSM),
									s.Align(s.Center),
									s.Gap(8),
									s.Cursor(s.CursorPointer),
									s.Hover(s.Background(tok.Hover)),
									hoverFade,
								).
								Style(s.Background(func() s.Color {
									if allDropOver.Get() {
										return tok.AccentBg
									}
									if isAllSel.Get() {
										return tok.HoverStrong
									}
									return s.Color{}
								}), s.BorderWidth(func() float32 {
									if allDropOver.Get() {
										return 1.2
									}
									return 0
								}), s.BorderColor(tok.Accent)).
								OnDragOver(func(_ assetDragPayload, over bool) { allDropOver.Set(over) }).
								OnDrop(func(p assetDragPayload, _ ui.Point) {
									allDropOver.Set(false)
									a.dropAssetsOnLibraryFolder(p.IDs, "/")
								}).
								OnClick(func() {
									a.leaveExternal()
									a.navSection.Set(NavLibrary)
									a.activeFolder.Set("/")
									a.ScheduleSavePrefs()
								}).
								OnHover(a.hoverPrefetch(func() (NavSection, string, string) { return NavLibrary, "/", a.activeTag.Peek() })).
								Children(func() {
									allIcon := ui.Box().Style(s.Width(13), s.Height(13), s.NoShrink(true)).Draw(func(p *ui.Painter, r ui.Rect) {
										col := tok.Text2
										if isAllSel.Peek() {
											col = tok.TextStrong
										}
										p.Icon(icons["Image"], r, col)
									})
									ui.Effect(func() {
										_ = isAllSel.Get()
										allIcon.Repaint()
									})
									ui.Text("全部素材").Style(s.FontSize(fsBody), s.FontWeight(func() s.Weight {
										if isAllSel.Get() {
											return wMedium
										}
										return wRegular
									}), s.TextColor(func() s.Color {
										if isAllSel.Get() {
											return tok.TextStrong
										}
										return tok.Text2
									}), s.Grow(1), s.NoWrap(true))
									ui.Text(fmt.Sprintf("%d", len(cat.Assets))).Style(s.FontSize(fsMeta), s.TextColor(tok.Muted))
								})

							// 2) "已收藏" quick smart filter row (drop assets here to mark Favorite!)
							favCount, untaggedCount := 0, 0
							for i := range cat.Assets {
								if cat.Assets[i].Favorite {
									favCount++
								}
								if len(cat.Assets[i].Tags) == 0 {
									untaggedCount++
								}
							}
							isFavSel := ui.NewMemo(func() bool {
								return a.navSection.Get() == NavFavorites
							})
							favDropOver := ui.NewSignal(false)
							ui.Row().
								Label("已收藏").
								Style(
									s.Width(s.Fill),
									s.Height(28),
									s.Padding(0, 8),
									s.Radius(rSM),
									s.Align(s.Center),
									s.Gap(8),
									s.Cursor(s.CursorPointer),
									s.Hover(s.Background(tok.Hover)),
									hoverFade,
								).
								Style(s.Background(func() s.Color {
									if favDropOver.Get() {
										return tok.AccentBg
									}
									if isFavSel.Get() {
										return tok.HoverStrong
									}
									return s.Color{}
								}), s.BorderWidth(func() float32 {
									if favDropOver.Get() {
										return 1.2
									}
									return 0
								}), s.BorderColor(tok.Accent)).
								OnDragOver(func(_ assetDragPayload, over bool) { favDropOver.Set(over) }).
								OnDrop(func(p assetDragPayload, _ ui.Point) {
									favDropOver.Set(false)
									a.SetFavoriteByIDs(p.IDs, true)
								}).
								OnClick(func() {
									a.leaveExternal()
									if a.navSection.Peek() == NavFavorites {
										a.navSection.Set(NavLibrary)
									} else {
										a.navSection.Set(NavFavorites)
									}
								}).
								OnHover(a.hoverPrefetch(func() (NavSection, string, string) { return NavFavorites, a.activeFolder.Peek(), a.activeTag.Peek() })).
								Children(func() {
									favIcon := ui.Box().Style(s.Width(13), s.Height(13), s.NoShrink(true)).Draw(func(p *ui.Painter, r ui.Rect) {
										if isFavSel.Peek() || favDropOver.Peek() {
											p.Icon(icons["heart.fill"], r, s.Hex("#EF5B5B"))
										} else {
											p.Icon(icons["heart"], r, tok.Text2)
										}
									})
									ui.Effect(func() {
										_ = isFavSel.Get()
										_ = favDropOver.Get()
										favIcon.Repaint()
									})
									ui.Text("已收藏").Style(s.FontSize(fsBody), s.FontWeight(func() s.Weight {
										if isFavSel.Get() {
											return wMedium
										}
										return wRegular
									}), s.TextColor(func() s.Color {
										if isFavSel.Get() {
											return tok.TextStrong
										}
										return tok.Text2
									}), s.Grow(1), s.NoWrap(true))
									if favCount > 0 {
										ui.Text(fmt.Sprintf("%d", favCount)).Style(s.FontSize(fsMeta), s.TextColor(tok.Muted))
									}
								})

							// 3) "未打标签" Sooty-style smart view (shown cleanly right under 已收藏)
							isUntaggedSel := ui.NewMemo(func() bool {
								return a.navSection.Get() == NavUntagged
							})
							ui.Row().
								Label("未打标签").
								Style(
									s.Width(s.Fill),
									s.Height(28),
									s.Padding(0, 8),
									s.Radius(rSM),
									s.Align(s.Center),
									s.Gap(8),
									s.Cursor(s.CursorPointer),
									s.Hover(s.Background(tok.Hover)),
									hoverFade,
								).
								Style(s.Background(func() s.Color {
									if isUntaggedSel.Get() {
										return tok.HoverStrong
									}
									return s.Color{}
								})).
								OnClick(func() {
									a.leaveExternal()
									if a.navSection.Peek() == NavUntagged {
										a.navSection.Set(NavLibrary)
									} else {
										a.activeTag.Set("")
										a.navSection.Set(NavUntagged)
									}
								}).
								OnHover(a.hoverPrefetch(func() (NavSection, string, string) { return NavUntagged, a.activeFolder.Peek(), "" })).
								Children(func() {
									utIcon := ui.Box().Style(s.Width(13), s.Height(13), s.NoShrink(true)).Draw(func(p *ui.Painter, r ui.Rect) {
										col := tok.Text2
										if isUntaggedSel.Peek() {
											col = tok.TextStrong
										}
										p.Icon(icons["Inbox"], r, col)
									})
									ui.Effect(func() {
										_ = isUntaggedSel.Get()
										utIcon.Repaint()
									})
									ui.Text("未打标签").Style(s.FontSize(fsBody), s.FontWeight(func() s.Weight {
										if isUntaggedSel.Get() {
											return wMedium
										}
										return wRegular
									}), s.TextColor(func() s.Color {
										if isUntaggedSel.Get() {
											return tok.TextStrong
										}
										return tok.Text2
									}), s.Grow(1), s.NoWrap(true))
									if untaggedCount > 0 {
										ui.Text(fmt.Sprintf("%d", untaggedCount)).Style(s.FontSize(fsMeta), s.TextColor(tok.Muted))
									}
								})

							a.sidebarNavRow("相似与重复", "Copy", func() int {
								_ = a.dupRev.Get()
								if a.dupCatalog != a.catalog {
									return 0
								}
								return len(a.dupGroups)
							}(), ui.NewMemo(func() bool { return a.navSection.Get() == NavDuplicates }), func() {
								a.leaveExternal()
								if a.navSection.Peek() == NavDuplicates {
									a.navSection.Set(NavLibrary)
								} else {
									a.OpenDuplicates()
								}
							}, nil)

							a.renderSmartFolders(tok)

							if len(cat.Folders) > 1 || len(a.externals()) > 0 {
								ui.Text("文件夹").Style(s.FontSize(fsMeta), s.FontWeight(wSemibold), s.TextColor(tok.Muted), s.Padding(8, 8, 3, 8))
							}
						}

						shown := len(extGroups[""])
						for _, xp := range extGroups[""] {
							a.externalRow(xp, cat)
						}
						for target, folder := range cat.Folders {
							if folder.Path == "/" {
								continue
							}
							if q != "" && !strings.Contains(strings.ToLower(folder.Path+" "+folder.Name), q) {
								continue
							}
							shown++
							fp := folder.Path
							tIdx := target
							isPinned := cat.IsPinnedFolder(fp)

							isSelected := ui.NewMemo(func() bool {
								return !ext && a.navSection.Get() == NavLibrary && a.activeFolder.Get() == fp
							})
							dropOver := ui.NewSignal(false)

							ui.Row().
								Style(
									s.Width(s.Fill),
									s.Height(28),
									s.Padding(0, 8),
									s.Radius(rSM),
									s.Align(s.Center),
									s.Gap(8),
									s.Cursor(s.CursorPointer),
									s.Hover(s.Background(tok.Hover)),
									hoverFade,
								).
								Style(s.Background(func() s.Color {
									if dropOver.Get() {
										return tok.AccentBg
									}
									if isSelected.Get() {
										return tok.HoverStrong
									}
									return s.Color{}
								}), s.BorderWidth(func() float32 {
									if dropOver.Get() {
										return 1.2
									}
									return 0
								}), s.BorderColor(tok.Accent)).
								OnClick(func() {
									a.leaveExternal()
									a.navSection.Set(NavLibrary)
									a.activeFolder.Set(fp)
									a.ScheduleSavePrefs()
								}).
								OnHover(a.hoverPrefetch(func() (NavSection, string, string) { return NavLibrary, fp, a.activeTag.Peek() })).
								Drag(fp).
								OnDragOver(func(_ extDrag, over bool) { dropOver.Set(over) }).
								OnDrop(func(d extDrag, _ ui.Point) {
									dropOver.Set(false)
									a.dropExternalOnFolder(d.Path, fp)
								}).
								OnDrop(func(src string, _ ui.Point) {
									for i, f := range cat.Folders {
										if f.Path == src {
											a.ReorderFolder(src, tIdx-i)
											return
										}
									}
								}).
								OnDragOver(func(_ assetDragPayload, over bool) { dropOver.Set(over) }).
								OnDrop(func(p assetDragPayload, _ ui.Point) {
									dropOver.Set(false)
									a.dropAssetsOnLibraryFolder(p.IDs, fp)
								}).
								OnFileDragOver(func(over bool) { dropOver.Set(over) }).
								OnFileDrop(func(files []string) {
									dropOver.Set(false)
									a.CollectFilesDirectToFolder(files, fp)
								}).
								ContextMenu(func(m *ui.Menu) {
									if ext { // the menu's actions work on the library open
										m.Item("打开").OnClick(func() {
											a.leaveExternal()
											a.activeFolder.Set(fp)
										})
										m.Item("在 Finder 中显示").OnClick(func() {
											_ = darwin.RevealInFinder(filepath.Join(cat.Root, filepath.FromSlash(strings.TrimPrefix(fp, "/"))))
										})
										return
									}
									if isPinned {
										m.Item("取消置顶").OnClick(func() { a.TogglePinFolder(fp) })
									} else {
										m.Item("置顶文件夹").OnClick(func() { a.TogglePinFolder(fp) })
									}
									m.Separator()
									m.Item("重命名").OnClick(func() {
										a.activeFolder.Set(fp)
										a.modalInput.Set(filepath.Base(fp))
										a.activeModal.Set(ModalRenameDir)
									})
									m.Item("在 Finder 中显示").OnClick(func() {
										a.RevealFolderInFinder(fp)
									})
									m.Separator()
									m.Item("新建子文件夹…").OnClick(func() {
										a.activeFolder.Set(fp)
										a.modalInput.Set("")
										a.activeModal.Set(ModalNewFolder)
									})
									m.Item("上移排序").OnClick(func() { a.ReorderFolder(fp, -1) })
									m.Item("下移排序").OnClick(func() { a.ReorderFolder(fp, 1) })
									m.Separator()
									m.Item("压缩此文件夹的图片…").OnClick(func() { a.OpenCompressFolder(fp) })
									m.Item("为此文件夹生成缩略图").OnClick(func() {
										a.activeFolder.Set(fp)
										a.StartThumbnailGeneration(false, true)
									})
								}).
								Children(func() {
									folderIcon := ui.Box().Style(s.Width(13), s.Height(13), s.NoShrink(true)).Draw(func(p *ui.Painter, r ui.Rect) {
										col := tok.Text2
										if isSelected.Peek() || dropOver.Peek() {
											col = tok.TextStrong
										}
										p.Icon(icons["folder"], r, col)
									})
									ui.Effect(func() {
										_ = isSelected.Get()
										_ = dropOver.Get()
										folderIcon.Repaint()
									})
									ui.Text(folder.Name).Style(s.FontSize(fsBody), s.FontWeight(func() s.Weight {
										if isSelected.Get() {
											return wMedium
										}
										return wRegular
									}), s.TextColor(func() s.Color {
										if isSelected.Get() {
											return tok.TextStrong
										}
										return tok.Text2
									}), s.Grow(1), s.SingleLine(true))
									if isPinned {
										RenderSymbol("Pin", 10.5, tok.Accent, "")
									}
									ui.Text(fmt.Sprintf("%d", folder.Count)).Style(s.FontSize(fsMeta), s.TextColor(tok.Muted))
								})
							for _, xp := range extGroups[fp] {
								shown++
								a.externalRow(xp, cat)
							}
						}

						if shown == 0 {
							msg := "暂无子文件夹"
							if q != "" {
								msg = "没有匹配的文件夹"
							}
							ui.Text(msg).Style(s.FontSize(fsMeta), s.TextColor(a.tokens().Muted), s.Padding(6, 8))
						}
					})
				})
			})
		})

		a.resizer("调整文件夹高度", a.folderHeight, true, false)

		// ── 2. Tag Pane ──
		ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Overflow(s.Clip)).Children(func() {
			ui.Row().Style(s.Height(28), s.Padding(4, 16, 0, 16), s.Align(s.Center), s.NoShrink(true)).Children(func() {
				ui.Text("标签").Style(s.FontSize(fsMeta), s.FontWeight(wSemibold), s.TextColor(a.tokens().Muted))
			})

			ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(1), s.Padding(2, 8, 8, 8)).Children(func() {
					ui.Dynamic(func() {
						_ = a.libraryRev.Get()
						tok := a.tokens()

						a.sidebarTagChip(0, "全部", "", func() {
							a.navSection.Set(NavLibrary)
							a.activeTag.Set("")
							a.ScheduleSavePrefs()
						})

						if a.catalog != nil {
							for i, tag := range a.catalog.Tags {
								tg := tag
								a.sidebarTagChip(i+1, tg, tg, func() {
									a.navSection.Set(NavLibrary)
									if a.activeTag.Peek() == tg {
										a.activeTag.Set("")
									} else {
										a.activeTag.Set(tg)
									}
									a.ScheduleSavePrefs()
								})
							}
							if len(a.catalog.Tags) == 0 {
								ui.Text("暂无标签").Style(s.FontSize(fsMeta), s.TextColor(tok.Muted), s.Padding(4, 8))
							}
						}
					})
				})
			})
		})

		// ── 3. Trash Row (exact 34px total height so bottom hairline meets Center Status Bar!) ──
		trashDropOver := ui.NewSignal(false)
		ui.Row().
			Style(
				s.Width(s.Fill),
				s.Height(34),
				s.NoShrink(true),
				s.Padding(0, 8),
				s.Align(s.Center),
				s.BorderWidth(1, 0, 0, 0),
				s.BorderColor(func() s.Color { return a.tokens().Border }),
			).
			Children(func() {
				ui.Row().Label("回收站").
					Style(
						s.Width(s.Fill),
						s.Height(26),
						s.Padding(0, 8),
						s.Radius(rSM),
						s.Align(s.Center),
						s.Gap(8),
						s.Cursor(s.CursorPointer),
						s.Hover(s.Background(a.tokens().Hover)),
						hoverFade,
					).
					Style(s.Background(func() s.Color {
						if trashDropOver.Get() {
							return a.tokens().DangerBg
						}
						if a.navSection.Get() == NavTrash {
							return a.tokens().HoverStrong
						}
						return s.Color{}
					}), s.BorderWidth(func() float32 {
						if trashDropOver.Get() {
							return 1.2
						}
						return 0
					}), s.BorderColor(a.tokens().Danger)).
					OnDragOver(func(_ assetDragPayload, over bool) { trashDropOver.Set(over) }).
					OnDrop(func(p assetDragPayload, _ ui.Point) {
						trashDropOver.Set(false)
						a.TrashAssetIDs(p.IDs)
					}).
					OnClick(func() {
						clear(a.trashSelected)
						a.navSection.Set(NavTrash)
						a.refreshTrash()
					}).
					ContextMenu(func(m *ui.Menu) {
						m.Item("清空回收站").Danger().Disabled(len(a.trashItems) == 0).OnClick(func() { a.activeModal.Set(ModalEmpty) })
					}).
					Children(func() {
						RenderSymbol("trash", 13, a.tokens().Text2, "")
						ui.Text("回收站").Style(s.FontSize(fsBody), s.Grow(1), s.TextColor(func() s.Color {
							if a.navSection.Get() == NavTrash {
								return a.tokens().TextStrong
							}
							return a.tokens().Text2
						}))
						ui.Text(func() string {
							_ = a.trashRev.Get()
							if len(a.trashItems) == 0 {
								return ""
							}
							return fmt.Sprintf("%d", len(a.trashItems))
						}).Style(s.FontSize(fsMeta), s.TextColor(func() s.Color { return a.tokens().Muted }))
					})
			})
	})
}

func (a *AppState) sidebarTagChip(i int, label, tagValue string, onClick func()) {
	tok := a.tokens()
	isActive := ui.NewMemo(func() bool { return a.activeTag.Get() == tagValue })
	dropOver := ui.NewSignal(false)
	row := ui.Row().Label("标签 "+label).
		Style(s.Height(27), s.Width(s.Fill), s.Padding(0, 8), s.Radius(rSM), s.Align(s.Center), s.Gap(8), s.Cursor(s.CursorPointer), s.Hover(s.Background(tok.Hover)), hoverFade).
		Style(s.Background(func() s.Color {
			if dropOver.Get() {
				return tok.AccentBg
			}
			if isActive.Get() {
				return tok.HoverStrong
			}
			return s.Color{}
		}), s.BorderWidth(func() float32 {
			if dropOver.Get() {
				return 1.2
			}
			return 0
		}), s.BorderColor(tok.Accent)).
		OnClick(onClick).
		OnHover(a.hoverPrefetch(func() (NavSection, string, string) { return NavLibrary, a.activeFolder.Peek(), tagValue }))
	if tagValue != "" {
		tg := tagValue
		row.OnDragOver(func(_ assetDragPayload, over bool) { dropOver.Set(over) }).
			OnDrop(func(p assetDragPayload, _ ui.Point) {
				dropOver.Set(false)
				a.AddTagToAssetIDs(p.IDs, tg)
			})
	}
	row.Children(func() {
		RenderSymbol("tag", 12.5, s.Hex([]string{"#e56587", "#dda524", "#46aec9"}[i%3]), "")
		ui.Text(label).Style(s.FontSize(fsBody), s.FontWeight(func() s.Weight {
			if isActive.Get() {
				return wMedium
			}
			return wRegular
		}), s.TextColor(func() s.Color {
			if isActive.Get() {
				return tok.TextStrong
			}
			return tok.Text2
		}), s.Grow(1), s.SingleLine(true))
	})
}

// renderLibrarySwitcherPopover renders a sleek recent-libraries & quick-actions menu under the sidebar title.
func (a *AppState) renderLibrarySwitcherPopover() {
	ui.Show(a.libraryMenuOpen, func() {
		tok := a.tokens()
		ui.Box().Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0)).OnClick(func() {
			a.libraryMenuOpen.Set(false)
		})
		ui.Column().
			Style(
				s.Position(s.Absolute),
				s.Top(TopBarHeight+34),
				s.Left(10),
				s.Width(236),
				s.Padding(6),
				s.Gap(2),
				s.Radius(rMD),
				s.Background(tok.Surface),
				s.BorderWidth(1),
				s.BorderColor(tok.BorderHi),
				s.Shadow(s.BoxShadow{Y: 8, Blur: 20, Color: s.RGBA(0, 0, 0, .20)}),
				popIn,
			).
			Children(func() {
				menuItem := func(icon, label string, active bool, fn func()) {
					ui.Row().
						Style(s.Width(s.Fill), s.Height(28), s.Padding(0, 8), s.Gap(7), s.Radius(rSM), s.Align(s.Center), s.Cursor(s.CursorPointer), s.Hover(s.Background(tok.Hover)), hoverFade).
						OnClick(func() {
							a.libraryMenuOpen.Set(false)
							fn()
						}).
						Children(func() {
							RenderSymbol(icon, 13, tok.Text2, "")
							ui.Text(label).Style(s.FontSize(fsBody), s.Grow(1), s.SingleLine(true), s.TextColor(tok.Text))
							if active {
								RenderSymbol("Check", 12, tok.Accent, "✓")
							}
						})
				}

				if a.catalog != nil {
					menuItem("Image", "查看全部素材 ("+a.catalog.Name+")", a.activeFolder.Peek() == "/" && a.navSection.Peek() == NavLibrary, func() {
						a.navSection.Set(NavLibrary)
						a.activeFolder.Set("/")
						a.ScheduleSavePrefs()
					})
				}

				if len(a.prefs.RecentLibraries) > 0 {
					ui.Divider()
					ui.Text("最近打开的资源库").Style(s.FontSize(fsBadge), s.TextColor(tok.Muted), s.Padding(3, 8))
					curRoot := ""
					if a.catalog != nil {
						curRoot = a.catalog.Root
					}
					for _, recent := range a.prefs.RecentLibraries {
						rPath := recent
						menuItem("folder", filepath.Base(rPath), rPath == curRoot, func() {
							if rPath != curRoot {
								a.OpenLibrarySync(rPath)
								a.Toast("已切换资源库：" + filepath.Base(rPath))
							}
						})
					}
				}

				ui.Divider()
				menuItem("FolderOpen", "打开其他文件夹…", false, a.PickAndOpenLibrary)
				menuItem("FolderPlus", "新建文件夹…", false, func() {
					a.modalInput.Set("")
					a.activeModal.Set(ModalNewFolder)
				})
				if a.catalog != nil {
					menuItem("Maximize2", "在 Finder 中显示当前库", false, a.RevealLibraryInFinder)
				}
			})
	})
}
