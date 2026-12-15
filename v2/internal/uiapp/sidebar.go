package uiapp

import (
	"fmt"
	"path/filepath"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// renderSidebar renders:
// 1) Folder pane (library title + Finder reveal + folder search toggle + flat folder rows)
// 2) Tag pane (全部 + tag chips)
// 3) Trash row (with right-click empty trash)
func (a *AppState) renderSidebar() {
	ui.Column().Style(
		s.Width(func() s.Length { return s.Px(float32(a.sidebarWidth.Get())) }),
		s.NoShrink(true),
		s.Height(s.Fill),
		s.Background(func() s.Color { return a.tokens().Sidebar }),
	).Children(func() {
		// ── 1. Folder Pane ──
		ui.Column().Style(s.Height(func() s.Length { return s.Px(min(float32(a.folderHeight.Get()), a.ctx.Size().Get().Height-180)) }), s.NoShrink(true), s.Width(s.Fill), s.Overflow(s.Clip)).Children(func() {
			// Section header: clickable Library Name + Finder Reveal + Folder Search toggle
			ui.Row().Style(
				s.Height(36),
				s.NoShrink(true),
				s.Padding(0, 8, 0, 10),
				s.Align(s.Center),
				s.Gap(4),
			).Children(func() {
				ui.Box().
					Style(
						s.Grow(1),
						s.Padding(4, 6),
						s.Radius(5),
						s.Cursor(s.CursorPointer),
						s.Hover(s.Background(s.Palette.SurfaceHover)),
					).
					Style(s.Background(func() s.Color {
						if a.navSection.Get() == NavLibrary && a.activeFolder.Get() == "/" {
							return s.Color{}
						}
						return s.Color{}
					})).
					OnClick(func() {
						a.navSection.Set(NavLibrary)
						a.activeFolder.Set("/")
						a.ScheduleSavePrefs()
					}).
					Children(func() {
						ui.Text(func() string {
							_ = a.libraryRev.Get()
							if a.catalog == nil {
								return "未打开资源库"
							}
							return a.catalog.Name
						}).Style(
							s.FontSize(12.5),
							s.FontWeight(s.Bold),
							s.NoWrap(true),
							s.Ellipsis("…"),
						)
					})

				// Reveal library root in Finder
				a.IconBtn("FolderOpen", "📂", "在 Finder 中显示资源库文件夹", nil, a.RevealLibraryInFinder).Style(s.Width(21), s.Height(21))

				// Toggle folder search input
				a.IconBtn("magnifyingglass", "🔍", "搜索文件夹", func() bool {
					return a.folderSearchOpen.Get()
				}, func() {
					open := !a.folderSearchOpen.Peek()
					a.folderSearchOpen.Set(open)
					if !open {
						a.folderSearch.Set("")
					}
				}).Style(s.Width(21), s.Height(21))
			})

			// Collapsible inline folder search box
			ui.Show(a.folderSearchOpen, func() {
				ui.Box().Style(s.Padding(0, 8, 6, 8), s.NoShrink(true), barFade).Children(func() {
					ui.TextInput(a.folderSearch).
						Placeholder("搜索文件夹").AutoFocus().
						Style(s.Width(s.Fill))
				})
			})

			// Scrollable flat folder list (zero-rebuild reactive selection!)
			ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(0), s.Padding(0, 0, 6, 0)).Children(func() {
					ui.Dynamic(func() {
						_ = a.libraryRev.Get()
						q := strings.ToLower(strings.TrimSpace(a.folderSearch.Get()))

						if a.catalog == nil {
							ui.Box().Style(s.Padding(12, 12)).Children(func() {
								ui.Button("打开图片文件夹").Style(s.Width(s.Fill)).OnClick(a.PickAndOpenLibrary)
							})
							return
						}

						tok := a.tokens()
						shown := 0
						for target, folder := range a.catalog.Folders {
							if folder.Path == "/" {
								continue
							}
							if q != "" && !strings.Contains(strings.ToLower(folder.Path+" "+folder.Name), q) {
								continue
							}
							shown++
							fp := folder.Path
							tIdx := target

							isSelected := ui.NewMemo(func() bool {
								return a.navSection.Get() == NavLibrary && a.activeFolder.Get() == fp
							})

							ui.Row().
								Style(
									s.Width(s.Fill),
									s.Height(30),
									s.Padding(0, 13, 0, 18),
									s.Align(s.Center),
									s.Gap(8),
									s.Cursor(s.CursorPointer),
									s.Hover(s.Background(tok.Hover)),
									hoverFade,
								).
								Style(s.Background(func() s.Color {
									if isSelected.Get() {
										return tok.BorderHi
									}
									return s.Color{}
								})).
								OnClick(func() {
									a.navSection.Set(NavLibrary)
									a.activeFolder.Set(fp)
									a.ScheduleSavePrefs()
								}).
								Drag(fp).OnDrop(func(src string, _ ui.Point) {
								for i, f := range a.catalog.Folders {
									if f.Path == src {
										a.ReorderFolder(src, tIdx-i)
										return
									}
								}
							}).
								ContextMenu(func(m *ui.Menu) {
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
									m.Item("为此文件夹生成缩略图").OnClick(func() {
										a.activeFolder.Set(fp)
										a.StartThumbnailGeneration(false, true)
									})
								}).
								Children(func() {
									folderIcon := ui.Box().Style(s.Width(13), s.Height(13), s.NoShrink(true)).Draw(func(p *ui.Painter, r ui.Rect) {
										col := tok.Text2
										if isSelected.Peek() {
											col = tok.TextStrong
										}
										p.Icon(icons["folder"], r, col)
									})
									ui.Effect(func() {
										_ = isSelected.Get()
										folderIcon.Repaint()
									})
									ui.Text(folder.Name).Style(s.FontSize(12.5), s.TextColor(func() s.Color {
										if isSelected.Get() {
											return tok.TextStrong
										}
										return tok.Text2
									}), s.Grow(1), s.NoWrap(true), s.Ellipsis("…"))
									ui.Text(fmt.Sprintf("%d", folder.Count)).Style(s.FontSize(11), s.TextColor(tok.Muted))
								})
						}

						if shown == 0 {
							msg := "暂无子文件夹"
							if q != "" {
								msg = "没有匹配的文件夹"
							}
							ui.Text(msg).Style(s.FontSize(11.5), s.TextColor(a.tokens().Muted), s.Padding(8, 12))
						}
					})
				})
			})
		})

		a.resizer("调整文件夹高度", a.folderHeight, true, false)
		// ── 2. Tag Pane ──
		ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Overflow(s.Clip)).Children(func() {
			ui.Row().Style(s.Height(36), s.Padding(0, 15), s.Align(s.Center), s.NoShrink(true)).Children(func() {
				ui.Text("标签").Style(s.FontSize(12), s.FontWeight(s.Bold))
			})

			ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
				ui.Column().Style(s.Width(s.Fill)).Children(func() {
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
								ui.Text("暂无标签").Style(s.FontSize(11), s.TextColor(tok.Muted), s.Padding(4, 2))
							}
						}
					})
				})
			})
		})

		// ── 3. Trash Row (.sb-trash-row) ──
		ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(func() s.Color { return a.tokens().Border }), s.NoShrink(true))
		ui.Row().Label("回收站").
			Style(
				s.Width(s.Fill),
				s.Height(32),
				s.NoShrink(true),
				s.Padding(0, 12),
				s.Align(s.Center),
				s.Gap(7),
				s.Cursor(s.CursorPointer),
				s.Hover(s.Background(s.Palette.SurfaceHover)),
				hoverFade,
			).
			Style(s.Background(func() s.Color {
				if a.navSection.Get() == NavTrash {
					return a.tokens().AccentBg
				}
				return s.Color{}
			})).
			OnClick(func() {
				clear(a.trashSelected)
				a.navSection.Set(NavTrash)
				a.refreshTrash()
			}).
			ContextMenu(func(m *ui.Menu) {
				m.Item("清空回收站").Danger().Disabled(len(a.trashItems) == 0).OnClick(func() { a.activeModal.Set(ModalEmpty) })
			}).
			Children(func() {
				RenderSymbol("trash", 12, a.tokens().Text2, "")
				ui.Text("回收站").Style(s.FontSize(12.5), s.Grow(1), s.TextColor(func() s.Color {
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
				}).Style(s.FontSize(11), s.TextColor(func() s.Color { return a.tokens().Muted }))
			})
	})
}

func (a *AppState) sidebarTagChip(i int, label, tagValue string, onClick func()) {
	tok := a.tokens()
	isActive := ui.NewMemo(func() bool { return a.activeTag.Get() == tagValue })
	ui.Row().Label("标签 "+label).
		Style(s.Height(28), s.Width(s.Fill), s.Padding(0, 19), s.Align(s.Center), s.Gap(8), s.Cursor(s.CursorPointer), s.Hover(s.Background(tok.HoverStrong)), hoverFade).
		Style(s.Background(func() s.Color {
			if isActive.Get() {
				return tok.BorderHi
			}
			return s.Color{}
		})).
		OnClick(onClick).
		Children(func() {
			RenderSymbol("tag", 13, s.Hex([]string{"#e56587", "#dda524", "#46aec9"}[i%3]), "")
			ui.Text(label).Style(s.FontSize(12.5), s.TextColor(func() s.Color {
				if isActive.Get() {
					return tok.Text
				}
				return tok.Text2
			}), s.NoWrap(true), s.Ellipsis("…"))
		})
}
