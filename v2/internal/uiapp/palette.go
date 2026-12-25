package uiapp

import (
	"fmt"
	"path/filepath"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"picman/internal/library"
)

type paletteCommand struct {
	group    string
	icon     string
	title    string
	subtitle string
	shortcut string
	search   string
	run      func()
}

func (a *AppState) OpenCommandPalette() {
	a.sortOpen.Set(false)
	a.filterOpen.Set(false)
	a.libraryMenuOpen.Set(false)
	a.paletteQuery.Set("")
	a.paletteIdx.Set(0)
	a.paletteOpen.Set(true)
}

func (a *AppState) CloseCommandPalette() {
	a.paletteOpen.Set(false)
}

func (a *AppState) filteredPaletteCommands(query string) []paletteCommand {
	all := make([]paletteCommand, 0, 64)

	// 1. Folders in current library
	if a.catalog != nil {
		for _, f := range a.catalog.Folders {
			if f.Path == "/" {
				continue
			}
			fp := f.Path
			sub := fmt.Sprintf("%d 个素材", f.Count)
			if a.catalog.IsPinnedFolder(fp) {
				sub = "已置顶 · " + sub
			}
			all = append(all, paletteCommand{
				group:    "文件夹",
				icon:     "folder",
				title:    f.Name,
				subtitle: sub,
				search:   f.Name + " " + fp + " 文件夹 folder",
				run: func() {
					a.navSection.Set(NavLibrary)
					a.activeFolder.Set(fp)
					a.ScheduleSavePrefs()
				},
			})
		}

		// 2. Tags in current library
		for _, tag := range a.catalog.Tags {
			tg := tag
			all = append(all, paletteCommand{
				group:    "标签",
				icon:     "tag",
				title:    tg,
				subtitle: "筛选此标签",
				search:   tg + " 标签 tag",
				run: func() {
					a.navSection.Set(NavLibrary)
					a.activeTag.Set(tg)
					a.ScheduleSavePrefs()
				},
			})
		}
	}

	// 2b. Smart folders
	for _, sf := range a.smartFolders {
		sf := sf
		all = append(all, paletteCommand{
			group: "智能文件夹", icon: "sparkles", title: sf.Name, subtitle: "应用保存的筛选条件",
			search: sf.Name + " 智能文件夹 smart",
			run:    func() { a.ApplySmartFolder(sf) },
		})
	}

	// 3. Smart Views & Core Commands
	all = append(all,
		paletteCommand{
			group: "导航", icon: "Copy", title: "相似与重复图片", subtitle: "按画面查找重复或几乎相同的素材",
			search: "重复 相似 查重 duplicate similar",
			run:    a.OpenDuplicates,
		},
		paletteCommand{
			group: "操作", icon: "Play", title: "播放幻灯片", shortcut: "P",
			search: "幻灯片 播放 slideshow play",
			run:    a.lightbox.StartSlideshow,
		},
		paletteCommand{
			group: "操作", icon: "Archive", title: "压缩所选图片…", subtitle: "转为 JPEG XL / WebP，画质不变，体积更小",
			search: "压缩 compress jxl jpeg xl webp 体积 瘦身 节省空间",
			run:    a.OpenCompressSelection,
		},
		paletteCommand{
			group: "操作", icon: "Archive", title: "压缩当前文件夹…", subtitle: "包含子文件夹",
			search: "压缩 文件夹 compress folder jxl 节省空间",
			run:    func() { a.OpenCompressFolder(a.activeFolder.Peek()) },
		},
		paletteCommand{
			group: "操作", icon: "Upload", title: "导出所选副本…", subtitle: "转换格式或缩小尺寸，不改动原图",
			search: "导出 export 转换 格式 jpg png heic webp",
			run:    a.OpenExport,
		},
		paletteCommand{
			group: "操作", icon: "sparkles", title: "将当前筛选存为智能文件夹…",
			search: "智能文件夹 保存筛选 smart folder save",
			run:    a.OpenSaveSmartFolder,
		},
		paletteCommand{
			group: "导航", icon: "Image", title: "全部素材", subtitle: "查看当前资源库全部图片",
			search: "全部素材 all library root 首页",
			run: func() {
				a.navSection.Set(NavLibrary)
				a.activeFolder.Set("/")
				a.ScheduleSavePrefs()
			},
		},
		paletteCommand{
			group: "导航", icon: "heart", title: "已收藏", subtitle: "仅查看收藏的素材",
			search: "已收藏 favorites star 收藏夹",
			run:    func() { a.navSection.Set(NavFavorites) },
		},
		paletteCommand{
			group: "导航", icon: "Inbox", title: "未打标签", subtitle: "查看所有尚未分类打标的素材",
			search: "未打标签 untagged unfiled 无标签 待整理",
			run: func() {
				a.activeTag.Set("")
				a.navSection.Set(NavUntagged)
			},
		},
		paletteCommand{
			group: "导航", icon: "trash", title: "回收站", subtitle: "查看或还原已删除的素材",
			search: "回收站 trash delete",
			run: func() {
				clear(a.trashSelected)
				a.navSection.Set(NavTrash)
				a.refreshTrash()
			},
		},
		paletteCommand{
			group: "视图与界面", icon: "square.grid.2x2", title: "自适应网格视图", subtitle: "切换到等宽自适应网格",
			search: "自适应网格 adaptive grid",
			run:    func() { a.SetViewMode(ViewAdaptive) },
		},
		paletteCommand{
			group: "视图与界面", icon: "rectangle.split.3x1", title: "瀑布流视图", subtitle: "按原图纵横比瀑布流排布",
			search: "瀑布流 masonry waterfall",
			run:    func() { a.SetViewMode(ViewMasonry) },
		},
		paletteCommand{
			group: "视图与界面", icon: "list.bullet", title: "列表视图", subtitle: "切换到紧凑详情列表",
			search: "列表 list table",
			run:    func() { a.SetViewMode(ViewList) },
		},
		paletteCommand{
			group: "视图与界面", icon: "Type", title: "切换纯净画廊 / 文件名模式", subtitle: "隐藏或显示网格文件名与格式角标",
			search: "纯净画廊 文件名 角标 captions pure",
			run:    a.ToggleShowCaptions,
		},
		paletteCommand{
			group: "视图与界面", icon: "sidebar.left", title: "显示 / 隐藏左侧栏", shortcut: "⌘\\",
			search: "左侧栏 侧边栏 sidebar",
			run:    a.ToggleSidebar,
		},
		paletteCommand{
			group: "视图与界面", icon: "sidebar.right", title: "显示 / 隐藏右侧信息栏", shortcut: "⌘I",
			search: "右侧信息栏 inspector 详情",
			run:    a.ToggleInspector,
		},
		paletteCommand{
			group: "操作", icon: "FolderOpen", title: "打开其他图片文件夹…", shortcut: "⌘O",
			search: "打开文件夹 切换资源库 open library",
			run:    a.PickAndOpenLibrary,
		},
		paletteCommand{
			group: "操作", icon: "arrow.clockwise", title: "刷新资源库", subtitle: "重新扫描磁盘文件变更",
			search: "刷新 扫描 refresh rescan",
			run: func() {
				a.RescanCurrentLibrary()
				a.Toast("正在刷新资源库…")
			},
		},
		paletteCommand{
			group: "操作", icon: "X", title: "清除所有筛选条件", subtitle: "重置标签、颜色、格式与搜索关键词",
			search: "清除筛选 重置 clear reset filter",
			run:    a.ClearAllFilters,
		},
		paletteCommand{
			group: "操作", icon: "slider.horizontal.3", title: "偏好设置", shortcut: "⌘,",
			search: "偏好设置 settings preferences 主题 缓存",
			run:    a.OpenSettings,
		},
		paletteCommand{
			group: "外观", icon: "Palette", title: "切换为浅色主题",
			search: "浅色 亮色 light theme",
			run: func() {
				a.themePref.Set("light")
				a.ApplyTheme()
				a.ScheduleSavePrefs()
			},
		},
		paletteCommand{
			group: "外观", icon: "Palette", title: "切换为深色主题",
			search: "深色 暗黑 dark theme",
			run: func() {
				a.themePref.Set("dark")
				a.ApplyTheme()
				a.ScheduleSavePrefs()
			},
		},
	)

	// 4. Recent Libraries
	curRoot := ""
	if a.catalog != nil {
		curRoot = a.catalog.Root
	}
	for _, recent := range a.prefs.RecentLibraries {
		if recent == curRoot {
			continue
		}
		rPath := recent
		name := filepath.Base(rPath)
		all = append(all, paletteCommand{
			group:    "最近资源库",
			icon:     "FolderOpen",
			title:    "切换至 " + name,
			subtitle: rPath,
			search:   name + " 最近 资源库 library switch",
			run: func() {
				a.OpenLibrarySync(rPath)
				a.Toast("已切换资源库：" + name)
			},
		})
	}

	if query == "" {
		return all
	}
	out := make([]paletteCommand, 0, len(all))
	for _, cmd := range all {
		if library.MatchQueryOrPinyin(cmd.title+" "+cmd.search, query) {
			out = append(out, cmd)
		}
	}
	return out
}

func (a *AppState) stepPaletteSelection(delta int) {
	cmds := a.filteredPaletteCommands(a.paletteQuery.Peek())
	if len(cmds) == 0 {
		a.paletteIdx.Set(0)
		return
	}
	next := (a.paletteIdx.Peek() + delta) % len(cmds)
	if next < 0 {
		next += len(cmds)
	}
	a.paletteIdx.Set(next)
}

func (a *AppState) runSelectedPaletteCommand() {
	cmds := a.filteredPaletteCommands(a.paletteQuery.Peek())
	if len(cmds) == 0 {
		return
	}
	idx := a.paletteIdx.Peek()
	if idx < 0 || idx >= len(cmds) {
		idx = 0
	}
	cmd := cmds[idx]
	a.CloseCommandPalette()
	if cmd.run != nil {
		cmd.run()
	}
}

func (a *AppState) renderCommandPalette() {
	ui.Show(a.paletteOpen, func() {
		tok := a.tokens()
		ui.ZStack().
			Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0)).
			Children(func() {
				// Subtle dim backdrop
				ui.Box().
					Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.RGBA(0, 0, 0, 0.24)), backdropFade).
					OnClick(a.CloseCommandPalette)

				// Centered Sooty / Raycast-style Command Palette
				ui.Row().
					Style(s.Position(s.Absolute), s.Top(96), s.Left(0), s.Right(0), s.Justify(s.Center)).
					Children(func() {
						ui.Column().
							Label("命令面板").
							Style(
								s.Width(520),
								s.Radius(rXL),
								s.Background(tok.Surface),
								s.BorderWidth(1),
								s.BorderColor(tok.BorderHi),
								s.Shadow(s.BoxShadow{Y: 18, Blur: 48, Color: s.RGBA(0, 0, 0, 0.28)}),
								s.Overflow(s.Clip),
								popIn,
							).
							Children(func() {
								// Search Input Row
								ui.Row().
									Style(
										s.Width(s.Fill),
										s.Height(46),
										s.Padding(0, 14),
										s.Align(s.Center),
										s.Gap(10),
										s.BorderWidth(0, 0, 1, 0),
										s.BorderColor(tok.Border),
									).
									Children(func() {
										RenderSymbol("magnifyingglass", 15, tok.Muted, "")
										ui.TextInput(a.paletteQuery).
											Placeholder("跳转文件夹、标签、资源库或执行命令…").
											OnSubmit(a.runSelectedPaletteCommand).
											AutoFocus().
											Label("命令面板搜索").
											Style(s.Width(0), s.Grow(1), s.Height(30), s.FontSize(fsLabel), s.BorderWidth(0), s.Background(tok.Surface))
										ui.Text("ESC").Style(s.FontSize(fsBadge), s.TextColor(tok.Muted), s.Padding(2, 5), s.Radius(rXS), s.Background(tok.Surface2), s.BorderWidth(1), s.BorderColor(tok.Border))
									})

								// Reset selection index whenever query changes
								ui.Watch(a.paletteQuery.Get, func(_, _ string) {
									a.paletteIdx.Set(0)
								})

								// Filtered Command List
								ui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(316)).Children(func() {
									ui.Column().Style(s.Width(s.Fill), s.Padding(6, 6)).Children(func() {
										ui.Dynamic(func() {
											_ = a.libraryRev.Get()
											q := a.paletteQuery.Get()
											cmds := a.filteredPaletteCommands(q)
											if len(cmds) == 0 {
												ui.Box().Style(s.Width(s.Fill), s.Padding(26, 12), s.Align(s.Center)).Children(func() {
													ui.Text("没有匹配的文件夹、标签或命令").Style(s.FontSize(fsBody), s.TextColor(tok.Muted))
												})
												return
											}
											lastGroup := ""
											for i, c := range cmds {
												idx := i
												cmd := c
												if cmd.group != lastGroup {
													lastGroup = cmd.group
													ui.Text(cmd.group).Style(s.FontSize(fsBadge), s.FontWeight(wSemibold), s.TextColor(tok.Muted), s.Padding(6, 10, 3, 10))
												}
												isSel := ui.NewMemo(func() bool { return a.paletteIdx.Get() == idx })
												ui.Row().
													Label("命令 "+cmd.title).
													Style(
														s.Width(s.Fill),
														s.Height(34),
														s.Padding(0, 10),
														s.Gap(9),
														s.Radius(rSM),
														s.Align(s.Center),
														s.Cursor(s.CursorPointer),
														s.Hover(s.Background(tok.Hover)),
														hoverFade,
													).
													Style(s.Background(func() s.Color {
														if isSel.Get() {
															return tok.AccentBg
														}
														return s.Color{}
													})).
													OnClick(func() {
														a.CloseCommandPalette()
														if cmd.run != nil {
															cmd.run()
														}
													}).
													Children(func() {
														RenderSymbol(cmd.icon, 14, tok.Text2, "")
														ui.Text(cmd.title).Style(s.FontSize(fsBody), s.FontWeight(wMedium), s.TextColor(tok.TextStrong), s.SingleLine(true))
														if cmd.subtitle != "" {
															ui.Text(cmd.subtitle).Style(s.FontSize(fsMeta), s.TextColor(tok.Muted), s.Grow(1), s.SingleLine(true))
														} else {
															ui.Spacer()
														}
														if cmd.shortcut != "" {
															ui.Text(cmd.shortcut).Style(s.FontSize(fsMeta), s.TextColor(tok.Muted), s.Padding(1, 5), s.Radius(rXS), s.Background(tok.Surface2), s.BorderWidth(1), s.BorderColor(tok.Border))
														}
													})
											}
										})
									})
								})

								// Quiet Footer Hint Bar
								ui.Row().
									Style(
										s.Width(s.Fill),
										s.Height(28),
										s.Padding(0, 14),
										s.Align(s.Center),
										s.Background(tok.Sidebar),
										s.BorderWidth(1, 0, 0, 0),
										s.BorderColor(tok.Border),
									).
									Children(func() {
										ui.Text("↑↓ 选择 · ↵ 执行 · Esc 关闭 · 支持中文拼音首字母").Style(s.FontSize(fsMeta), s.TextColor(tok.Muted))
									})
							})
					})
			})
	})
}
