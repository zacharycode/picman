package uiapp

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"picman"
	"picman/extension"
	"picman/internal/darwin"
)

func line(fn func()) {
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(fn)
}

func hint(msg string) {
	ui.Text(msg).Style(s.FontSize(fsMeta), s.TextColor(s.Palette.TextMuted), s.Width(s.Fill))
}

func (a *AppState) settingsGroup(title string, body func()) {
	tok := a.tokens()
	// As the info panel: a white card on the panel's grey, titled like
	// its sections.
	ui.Column().Style(s.Width(s.Fill), s.Gap(sp2)).Children(func() {
		ui.Text(title).Style(s.FontSize(fsBody), s.FontWeight(wSemibold), s.TextColor(tok.TextStrong), s.Padding(0, sp1))
		ui.Column().
			Style(
				s.Width(s.Fill),
				s.Radius(rLG),
				s.Background(tok.Bg),
				s.BorderWidth(1),
				s.BorderColor(tok.Border),
				s.Overflow(s.Clip),
			).
			Children(body)
	})
}

func (a *AppState) settingsRow(title, subtitle string, divider bool, control func()) {
	tok := a.tokens()
	bw := float32(0)
	if divider {
		bw = 1
	}
	ui.Row().
		Style(
			s.Width(s.Fill),
			s.MinHeight(hRow+2),
			s.Padding(sp3-2, sp4),
			s.Align(s.Center),
			s.Gap(sp3),
			s.BorderWidth(0, 0, bw, 0),
			s.BorderColor(tok.Border),
		).
		Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				ui.Text(title).Style(s.FontSize(fsLabel), s.TextColor(tok.TextStrong), s.SingleLine(true))
				if subtitle != "" {
					ui.Text(subtitle).Style(s.FontSize(fsMeta), s.TextColor(tok.Muted), s.Width(s.Fill))
				}
			})
			if control != nil {
				control()
			}
		})
}

func (a *AppState) renderSettingsDrawer() {
	ui.DynamicOn(func() bool { return a.ctx.Theme().Dark }, func(_ bool) {
		tok := a.tokens()
		ui.Row().
			Label("设置面板").
			// Follows the window: roomy enough to scan many options at a
			// glance, and never a cramped box on a large display.
			Style(
				s.Width(func() s.Length {
					return s.Px(min(max(a.ctx.Size().Get().Width-160, 760), 1100))
				}),
				s.Height(func() s.Length {
					return s.Px(min(max(a.ctx.Size().Get().Height-110, 520), 860))
				}),
				s.MaxWidth(func() s.Length { return s.Px(a.ctx.Size().Get().Width - 24) }),
				s.MaxHeight(func() s.Length { return s.Px(a.ctx.Size().Get().Height - 24) }),
				s.Radius(rXL),
				s.Background(tok.Sidebar),
				s.BorderWidth(1),
				s.BorderColor(tok.BorderHi),
				s.Shadow(s.BoxShadow{Y: 16, Blur: 42, Color: s.RGBA(0, 0, 0, 0.24)}),
				s.Overflow(s.Clip),
				popIn,
			).
			OnPressOutside(func() {
				if a.activeModal.Peek() == ModalSettings {
					a.activeModal.Set(ModalNone)
				}
			}).
			Children(func() {
				// ── Left macOS Settings Navigation Sidebar ──
				ui.Column().
					Style(
						s.Width(196),
						s.Height(s.Fill),
						s.NoShrink(true),
						s.BorderWidth(0, 1, 0, 0),
						s.BorderColor(tok.Border),
						s.Padding(sp4, sp2+2, sp3+2, sp2+2),
						s.Gap(2),
					).
					Children(func() {
						ui.Text("偏好设置").Style(s.FontSize(fsTitle), s.FontWeight(wSemibold), s.TextColor(tok.TextStrong), s.Padding(2, sp2, sp3, sp2))

						// Each pane an icon on a tile of its color, as in
						// macOS System Settings.
						navItem := func(id, icon string, tint s.Color, label string) {
							isActive := func() bool { return a.settingsTab.Get() == id }
							ui.Row().
								Label("设置-"+label).
								Style(
									s.Width(s.Fill),
									s.Height(32),
									s.Padding(0, 6),
									s.Gap(sp2+1),
									s.Radius(rSM+1),
									s.Align(s.Center),
									s.Cursor(s.CursorPointer),
									s.Hover(s.Background(tok.Hover)),
									hoverFade,
								).
								Style(s.Background(func() s.Color {
									if isActive() {
										return tok.HoverStrong
									}
									return s.Color{}
								})).
								OnClick(func() { a.settingsTab.Set(id) }).
								Children(func() {
									ui.Box().Style(s.Width(22), s.Height(22), s.NoShrink(true), s.Radius(rXS+2), s.Background(tint), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
										ui.Box().Style(s.Width(13), s.Height(13)).Draw(func(p *ui.Painter, r ui.Rect) {
											p.Icon(icons[icon], r, s.Hex("#FFFFFF"))
										})
									})
									ui.Text(label).Style(s.FontSize(fsLabel), s.FontWeight(func() s.Weight {
										if isActive() {
											return wMedium
										}
										return wRegular
									}), s.TextColor(func() s.Color {
										if isActive() {
											return tok.TextStrong
										}
										return tok.Text2
									}))
								})
						}

						navItem("general", "slider.horizontal.3", tintGray, "通用")
						navItem("library", "Database", tintBlue, "资源库")
						navItem("external", "FolderOpen", tintCyan, "外部文件夹")
						navItem("record", "Video", tintRed, "录屏")
						navItem("extension", "Puzzle", tintPurple, "浏览器插件")
						navItem("about", "ScanText", tintGreen, "识别与关于")

						ui.Spacer()
						ui.Text("Picman "+picman.Version).Style(s.FontSize(fsMeta), s.TextColor(tok.Muted), s.Padding(0, sp2))
					})

				// ── Right Settings Pane ──
				ui.ZStack().Style(s.Grow(1), s.Height(s.Fill), s.MinWidth(0)).Children(func() {
					ui.ScrollView().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
						// A readable column in the middle of the pane.
						ui.Column().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
							ui.Column().Style(s.Width(s.Fill), s.MaxWidth(700), s.Padding(sp6, sp8, sp8, sp8), s.Gap(sp6)).Children(func() {
								ui.Text(func() string {
									switch a.settingsTab.Get() {
									case "library":
										return "资源库与存储空间"
									case "record":
										return "录屏"
									case "external":
										return "外部文件夹"
									case "extension":
										return "浏览器插件"
									case "about":
										return "文字识别与关于"
									default:
										return "通用"
									}
								}).Style(s.FontSize(fsHeading), s.FontWeight(wSemibold), s.TextColor(tok.TextStrong), s.Padding(0, 4))
								ui.Dynamic(func() {
									switch a.settingsTab.Get() {
									case "library":
										a.renderSettingsLibraryTab()
									case "record":
										a.renderSettingsRecordTab()
									case "external":
										a.renderSettingsExternalTab()
									case "extension":
										a.renderSettingsExtensionTab()
									case "about":
										a.renderSettingsAboutTab()
									default:
										a.renderSettingsGeneralTab()
									}
								})
							})
						})
					})
					a.IconBtn("X", "", "关闭偏好设置", nil, a.closeDialog).
						Style(s.Position(s.Absolute), s.Top(14), s.Right(14), s.Width(26), s.Height(26), s.Radius(13))
				})
			})
	})
}

func (a *AppState) renderSettingsGeneralTab() {
	tok := a.tokens()

	a.settingsGroup("外观与画廊", func() {
		a.settingsRow("主题外观", "", true, func() {
			ui.Row().
				Style(
					s.Width(184),
					s.Height(28),
					s.Padding(2),
					s.Gap(2),
					s.Align(s.Center),
					s.Radius(rSM),
					s.Background(tok.Bg),
					s.BorderWidth(1),
					s.BorderColor(tok.Border),
				).
				Children(func() {
					a.themeBtn("跟随系统", "system")
					a.themeBtn("浅色", "light")
					a.themeBtn("深色", "dark")
				})
		})

		pureMode := ui.NewSignal(!a.showCaptions.Peek())
		ui.Watch(pureMode.Get, func(now, _ bool) {
			if a.showCaptions.Peek() == now {
				a.showCaptions.Set(!now)
				a.ScheduleSavePrefs()
			}
		})
		a.settingsRow("纯净画廊模式", "隐藏网格文件名与角标，悬停时浮现", false, func() {
			ui.Checkbox(pureMode, "").Label("纯净画廊模式开关")
		})
	})

	a.settingsGroup("浏览与交互", func() {
		a.settingsRow("启用图片采集", "拖入窗口或按 ⌘V 粘贴时选择归档位置", true, func() {
			ui.Checkbox(a.collector, "").Label("启用图片采集")
		})

		a.settingsRow("方向键切图", "在画廊网格中切换选中素材的方向", true, func() {
			ui.Select(a.axis, []string{"左右键", "上下键"}).Style(s.Width(112), s.Height(28))
		})

		a.settingsRow("移入回收站", "", false, func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
				ui.ShortcutRecorder(a.deleteKey).Label("删除快捷键").Validate(func(k ui.KeyShortcut) error {
					if k.IsZero() || k.Key == ui.KeyEscape || k.Key == ui.KeyEnter || k.Key == ui.KeySpace || k.Mods == ui.Cmd && (k.Key == ui.KeyA || k.Key == ui.KeyC || k.Key == ui.KeyV || k.Key == ui.KeyO || k.Key == ui.KeyW || k.Key == ui.KeyQ) {
						return errors.New("快捷键冲突")
					}
					return nil
				}).Style(s.Width(122), s.Height(28))
				ui.Text("重置").
					Label("恢复默认快捷键").
					Style(s.FontSize(fsMeta), s.TextColor(tok.Text2), s.Padding(4, 6), s.Radius(rSM), s.Cursor(s.CursorPointer), s.Hover(s.Background(tok.HoverStrong)), hoverFade).
					OnClick(func() { a.deleteKey.Set(ui.KeyShortcut{Mods: ui.Cmd, Key: ui.KeyBackspace}) })
			})
		})
	})

	ui.Text("快捷键：⌘K 命令面板 · ⌘F 搜索 · Space 预览 · ⌘\\ 侧边栏 · ⌘I 信息栏 · ⌘±/0 缩放").
		Style(s.FontSize(fsMeta), s.TextColor(tok.Muted), s.Padding(0, 2))
}

func (a *AppState) renderSettingsExtensionTab() {
	tok := a.tokens()

	dir, dirErr := a.ensureExtension()
	a.settingsGroup("插件文件夹", func() {
		sub := "Picman 每次启动都会把插件更新到这个文件夹，位置固定不变"
		if dirErr != nil {
			sub = "插件文件夹写入失败：" + dirErr.Error()
		}
		a.settingsRow("Picman 采集 "+extension.Version(), sub, true, func() {
			a.action("在 Finder 中显示", "FolderOpen", a.exportExtension).Style(s.Height(28), s.Padding(0, 12))
		})
		a.settingsRow("位置", dir, true, func() {
			a.action("复制路径", "Copy", func() {
				a.ctx.WriteClipboard(dir)
				a.Toast("已复制插件文件夹路径")
			}).Style(s.Height(28), s.Padding(0, 12))
		})
		ui.Column().Style(s.Width(s.Fill), s.Padding(12, 14), s.Gap(6)).Children(func() {
			ui.Text("第一次安装").Style(s.FontSize(fsBody), s.FontWeight(wMedium), s.TextColor(tok.TextStrong))
			for _, step := range []string{
				"1. 在 Chrome 地址栏打开 chrome://extensions（Edge 为 edge://extensions），开启右上角「开发者模式」",
				"2. 点「加载已解压的扩展程序」，在选择窗口按 ⌘⇧G，粘贴上面复制的路径，回车后点「选择」",
			} {
				ui.Text(step).Style(s.FontSize(fsMeta), s.TextColor(tok.Text2), s.Width(s.Fill))
			}
			ui.Text("以后更新").Style(s.FontSize(fsBody), s.FontWeight(wMedium), s.TextColor(tok.TextStrong), s.Margin(6, 0, 0, 0))
			ui.Text("重新安装 Picman 并打开一次，再到 chrome://extensions 点 Picman 采集上的刷新按钮即可，不用重新加载").
				Style(s.FontSize(fsMeta), s.TextColor(tok.Text2), s.Width(s.Fill))
		})
	})

	a.settingsGroup("其他电脑", func() {
		a.settingsRow("下载插件安装包", "存一份 zip 到「下载」文件夹，可以拿到没有装 Picman 的电脑上使用", true, func() {
			a.action("下载插件", "Download", a.downloadExtension).Style(s.Height(28), s.Padding(0, 12))
		})
	})

	a.settingsGroup("采集", func() {
		cur := a.webFolder()
		if cur == "" {
			cur = webFolderUnset
		}
		webFolder := ui.NewSignal(cur)
		ui.Watch(webFolder.Get, func(now, _ string) {
			if now != "" && now != webFolderUnset && now != a.webFolder() {
				a.setWebFolder(now)
			}
		})
		a.settingsRow("默认保存到", "插件采集的图片直接存进这里，存完可在网页上改文件夹或撤销", a.bridgeErr != nil, func() {
			ui.Select(webFolder, a.webFolderOptions()).Style(s.Width(150), s.Height(28))
		})
		if a.bridgeErr != nil {
			a.settingsRow("插件连不上 Picman", fmt.Sprintf("无法监听 127.0.0.1:%d：%v", bridgePort, a.bridgeErr), false, nil)
		}
	})

	ui.Text("使用时请保持 Picman 打开，并在「通用」中启用图片采集。").
		Style(s.FontSize(fsMeta), s.TextColor(tok.Muted), s.Padding(0, 2))
}

func (a *AppState) renderSettingsLibraryTab() {
	tok := a.tokens()

	a.settingsGroup("当前资源库", func() {
		name := "未打开资源库"
		root := "选择一个本地图片文件夹作为资源库"
		displayRoot := root
		if a.catalog != nil {
			name = a.catalog.Name
			root = a.catalog.Root
			displayRoot = root
			if home, err := os.UserHomeDir(); err == nil && home != "" && strings.HasPrefix(displayRoot, home) {
				displayRoot = "~" + strings.TrimPrefix(displayRoot, home)
			}
		}
		ui.Row().
			Style(s.Width(s.Fill), s.MinHeight(50), s.Padding(10, 14), s.Align(s.Center), s.Gap(12)).
			Children(func() {
				ui.Column().Style(s.Width(0), s.Grow(1), s.MinWidth(0), s.Overflow(s.Clip), s.Gap(2)).Children(func() {
					ui.Text(name).Tooltip(name).Style(s.Width(s.Fill), s.FontSize(fsBody), s.FontWeight(wSemibold), s.TextColor(tok.TextStrong), s.SingleLine(true))
					ui.Text(displayRoot).Tooltip(root).Style(s.Width(s.Fill), s.FontSize(fsMeta), s.TextColor(tok.Muted), s.SingleLine(true))
				})
				ui.Row().Style(s.Gap(6), s.NoShrink(true)).Children(func() {
					if a.catalog != nil {
						a.action("Finder", "Maximize2", a.RevealLibraryInFinder).Style(s.Height(28), s.Padding(0, 10))
					}
					a.action("切换…", "FolderOpen", func() { a.closeDialog(); a.PickAndOpenLibrary() }).Style(s.Height(28), s.Padding(0, 10))
				})
			})
	})

	a.renderStorageSettings()

	a.settingsGroup("缩略图与本地索引", func() {
		ui.Row().
			Style(s.Width(s.Fill), s.MinHeight(46), s.Padding(10, 16), s.Align(s.Center), s.Gap(12), s.BorderWidth(0, 0, 1, 0), s.BorderColor(tok.Border)).
			Children(func() {
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
					ui.Text("缩略图").Style(s.FontSize(fsLabel), s.TextColor(tok.TextStrong))
					ui.Text(func() string {
						m := a.metrics.Get()
						ready := fmt.Sprint(m.ready)
						if m.missing > 0 {
							ready = fmt.Sprintf("%d / %d", m.ready, m.ready+m.missing)
						}
						return "已就绪 " + ready + " · 缓存占用 " + FormatKB(m.disk)
					}).Style(s.FontSize(fsMeta), s.TextColor(tok.Muted), s.Width(s.Fill))
				})
			})

		// Progress bar appears ONLY when actively generating thumbnails
		ui.Show(a.thumbRunning, func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(10, 14), s.Gap(6), s.BorderWidth(0, 0, 1, 0), s.BorderColor(tok.Border)).Children(func() {
				ui.ProgressBar(a.progress).Style(s.Width(s.Fill), s.Height(5))
				ui.Text(a.thumbProgress).Style(s.FontSize(fsMeta), s.TextColor(tok.Text2))
			})
		})

		// Failed items list appears ONLY when failures > 0
		ui.Dynamic(func() {
			if a.metrics.Get().failed == 0 || a.catalog == nil {
				return
			}
			ui.Column().Style(s.Width(s.Fill), s.Padding(10, 14), s.Gap(6), s.BorderWidth(0, 0, 1, 0), s.BorderColor(tok.Border)).Children(func() {
				line(func() {
					ui.Text(fmt.Sprintf("%d 项缩略图生成失败", a.metrics.Get().failed)).Style(s.FontSize(fsMeta), s.TextColor(tok.Danger), s.FontWeight(wMedium))
					ui.Spacer()
					ui.Text("重试失败项").Style(s.FontSize(fsMeta), s.TextColor(tok.Accent), s.Cursor(s.CursorPointer)).OnClick(func() {
						if !a.thumbRunning.Peek() {
							a.generate(nil, true, true, false)
						}
					})
				})
				ui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(68)).Children(func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(3)).Children(func() {
						for _, r := range a.catalog.Assets {
							if msg, ok := a.failures[r.ID]; ok {
								src := r.SourcePath
								ui.Text(r.RelativePath+" · "+msg).Tooltip(msg).Style(s.Width(s.Fill), s.FontSize(fsMeta), s.TextColor(tok.Danger), s.Cursor(s.CursorPointer), s.SingleLine(true)).OnClick(func() { _ = darwin.RevealInFinder(src) })
							}
						}
					})
				})
			})
		})

		// Concise maintenance actions
		ui.Column().Style(s.Width(s.Fill), s.Padding(12, 16), s.Gap(10)).Children(func() {
			ui.Text("缩略图为 JPEG（短边 720px，解码快），存放在资源库的 .picman 文件夹中，不设上限，每 1 万张约 1–1.5 GB，打开资源库时后台自动维护。").Style(s.FontSize(fsMeta), s.TextColor(tok.Muted), s.Width(s.Fill))
			ui.Row().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
				ui.Show(a.thumbRunning, func() {
					a.action("停止生成", "X", a.CancelThumbnailGeneration).Style(s.Width(0), s.Grow(1), s.Height(28))
				})
				ui.Show(func() bool { return !a.thumbRunning.Get() }, func() {
					a.action("重建缩略图", "Image", func() { a.StartThumbnailGeneration(true, false) }).Style(s.Width(0), s.Grow(1), s.Height(28)).Disabled(func() bool { return a.catalog == nil })
				})
				a.action("重建索引", "RefreshCw", a.RescanCurrentLibrary).Style(s.Width(0), s.Grow(1), s.Height(28)).Disabled(func() bool { return a.catalog == nil || a.indexBusy.Get() })
				a.action("清理缓存", "Trash2", a.clearCache).Style(s.Width(0), s.Grow(1), s.Height(28)).Disabled(a.thumbRunning)
			})
		})
	})
}

func (a *AppState) renderSettingsAboutTab() {
	tok := a.tokens()

	a.settingsGroup("文字识别 (OCR)", func() {
		a.renderTextIndexSettings()
		a.settingsRow("在线补充识别 (OCR.space)", "默认优先使用 Apple Vision 本机离线识别；配置后可在单图识别弹窗中手动切换补充，不会自动上传图片", true, func() {
			ui.Checkbox(a.cloudOCR, "").Label("使用 OCR.space 在线识别")
		})

		// Show API Key & language neatly when configured/enabled as per-image fallback
		ui.Show(func() bool { return a.cloudOCR.Get() || strings.TrimSpace(a.ocrKey.Get()) != "" }, func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(10, 14, 12, 14), s.Gap(8)).Children(func() {
				ui.TextInput(a.ocrKey).Password(true).Placeholder("输入 OCR.space API Key").Label("OCR.space API Key").Style(s.Width(s.Fill), s.Height(29), s.FontSize(fsBody))
				line(func() {
					ui.Text("在线识别语言").Style(s.FontSize(fsBody), s.TextColor(tok.Text2))
					ui.Spacer()
					ui.Select(a.ocrLanguage, []string{"简体中文", "繁体中文", "英文", "日文", "韩文"}).Style(s.Width(116), s.Height(28))
				})
			})
		})
	})

	a.settingsGroup("关于与更新", func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(12, 14), s.Gap(10)).Children(func() {
			ui.Row().Style(s.Align(s.Center)).Children(func() {
				ui.Column().Style(s.Grow(1), s.Gap(2)).Children(func() {
					ui.Text("Picman "+picman.BuildLabel()+" · Apple Silicon").Tooltip("版本 "+picman.Version+"，构建 "+picman.Build+"，提交 "+picman.Commit).Style(s.FontSize(fsBody), s.FontWeight(wSemibold), s.TextColor(tok.TextStrong))
					ui.Text(a.updateMessage).Style(s.FontSize(fsMeta), s.TextColor(tok.Muted), s.Width(s.Fill))
				})
			})
			ui.Row().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
				a.action("检查更新", "RefreshCw", a.CheckUpdates).Style(s.Width(0), s.Grow(1), s.Height(28)).Disabled(a.updateBusy)
				a.action("发布页面", "Download", func() {
					if err := mygo.Shell.OpenExternal(releasePage); err != nil {
						a.ToastError("打开发布页面", err)
					}
				}).Style(s.Width(0), s.Grow(1), s.Height(28))
				a.action("配置文件", "FolderOpen", func() {
					a.FlushPrefs()
					_ = darwin.RevealInFinder(a.settingsPath)
				}).Style(s.Width(0), s.Grow(1), s.Height(28))
				a.action("运行日志", "FolderOpen", a.revealLog).Tooltip("~/Library/Logs/Picman/Picman.log：出现闪退等问题时，把这个文件发给开发者").Style(s.Width(0), s.Grow(1), s.Height(28))
			})
		})
	})
}

func (a *AppState) folderChecks(height float32) {
	if a.catalog == nil || len(a.catalog.Folders) < 2 {
		return
	}
	tok := a.tokens()
	line(func() {
		ui.Text(func() string {
			_ = a.folderRev.Get()
			return fmt.Sprintf("已选 %d 个文件夹", len(a.checkedFolders))
		}).Style(s.FontSize(fsBody))
		ui.Spacer()
		for _, option := range []string{"全选", "全不选"} {
			ui.Text(option).Style(s.FontSize(fsMeta), s.TextColor(tok.Accent), s.Cursor(s.CursorPointer)).OnClick(func() { a.selectFolders(option == "全选") })
		}
	})
	ui.ScrollView().Style(s.Width(s.Fill), s.Height(height), s.BorderWidth(1), s.BorderColor(tok.BorderHi), s.Radius(rSM)).Children(func() {
		ui.Column().Style(s.Width(s.Fill)).Children(func() {
			for _, f := range a.catalog.Folders {
				if f.Path == "/" {
					continue
				}
				ui.Row().Label("选择文件夹 "+f.Path).Style(s.Height(28), s.Width(s.Fill), s.Padding(0, 8), s.Gap(7), s.Align(s.Center), s.Cursor(s.CursorPointer), s.Hover(s.Background(tok.Hover))).OnClick(func() { a.toggleFolder(f.Path) }).Children(func() {
					check := ui.Box().Style(s.Width(14), s.Height(14), s.NoShrink(true), s.Radius(rXS), s.BorderWidth(1), s.BorderColor(tok.BorderHi)).Draw(func(p *ui.Painter, r ui.Rect) {
						_ = a.folderRev.Get()
						if a.checkedFolders[f.Path] {
							p.Fill(r, tok.Accent, 3)
							p.Icon(icons["Check"], r, s.Hex("#ffffff"))
						}
					})
					ui.Effect(func() { _ = a.folderRev.Get(); check.Repaint() })
					ui.Text(f.Path).Style(s.FontSize(fsBody), s.Grow(1), s.SingleLine(true))
					ui.Text(fmt.Sprint(f.Count)).Style(s.FontSize(fsMeta), s.TextColor(tok.Muted))
				})
			}
		})
	})
}
