package uiapp

import (
	"errors"
	"fmt"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"picman/internal/darwin"

	"strings"
)

func line(fn func()) {
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(fn)
}
func hint(msg string) {
	ui.Text(msg).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted), s.Width(s.Fill))
}
func (a *AppState) settingsSection(title string, body func()) {
	ui.Column().Style(s.Width(s.Fill), s.Padding(16), s.Gap(12), s.BorderWidth(0, 0, 1, 0), s.BorderColor(a.tokens().Border)).Children(func() {
		ui.Text(title).Style(s.FontSize(10.5), s.FontWeight(s.Weight(600)), s.TextColor(a.tokens().Muted))
		body()
	})
}
func (a *AppState) metric(icon, name string, value func(cacheMetrics) string) {
	tok := a.tokens()
	ui.Column().Style(s.Width(138), s.Height(75), s.Padding(9, 12), s.Gap(3), s.Radius(7), s.Background(tok.Surface2), s.BorderWidth(1), s.BorderColor(tok.BorderHi)).Children(func() {
		RenderSymbol(icon, 14, tok.Text, "")
		ui.Text(name).Style(s.FontSize(11), s.TextColor(tok.Text2))
		ui.Text(func() string { return value(a.metrics.Get()) }).Style(s.FontSize(16), s.FontWeight(s.Weight(600)))
	})
}
func (a *AppState) renderSettingsDrawer() {
	ui.Column().Label("设置面板").Style(s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Right(0), s.Width(320), s.Background(a.panelColor), s.BorderWidth(0, 0, 0, 1), s.BorderColor(s.Palette.Border), drawerSlide).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(53), s.NoShrink(true), s.Padding(0, 16), s.Align(s.Center), s.BorderWidth(0, 0, 1, 0), s.BorderColor(s.Palette.Border)).Children(func() {
			ui.Text("偏好设置").Style(s.FontSize(13), s.FontWeight(s.Weight(600)))
			ui.Spacer()
			a.IconBtn("X", "", "关闭偏好设置", nil, a.closeDialog).Style(s.Background(func() s.Color { _ = a.ctx.Theme().Dark; return a.tokens().Hover }))
		})
		ui.ScrollView().Style(s.Width(s.Fill), s.MinHeight(0), s.Grow(1)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(0, 5, 0, 0)).Children(func() {
				ui.DynamicOn(func() bool { return a.ctx.Theme().Dark }, func(_ bool) {
					tok := a.tokens()

					a.settingsSection("资源库", func() {
						line(func() {
							ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
								ui.Text("当前资源库").Style(s.FontSize(10.5), s.TextColor(tok.Muted))
								ui.Text(func() string {
									_ = a.libraryRev.Get()
									if a.catalog == nil {
										return "未打开资源库"
									}
									return a.catalog.Name
								}).Style(s.FontSize(12.5), s.FontWeight(s.Weight(600)), s.NoWrap(true), s.Ellipsis("…"))
							})
							a.action("打开文件夹", "FolderOpen", func() { a.closeDialog(); a.PickAndOpenLibrary() }).Style(s.Width(105), s.Height(28))
						})
					})
					a.settingsSection("本地目录索引", func() {
						line(func() {
							a.metric("Database", "索引记录", func(m cacheMetrics) string { return fmt.Sprint(m.records) })
							a.metric("HardDrive", "索引占用", func(m cacheMetrics) string { return FormatKB(m.indexSize) })
						})
						ui.Text(func() string {
							m := a.metrics.Get()
							if a.indexBusy.Get() {
								return "正在刷新目录索引…"
							}
							if !m.indexExists {
								return "当前没有索引，下次刷新或重新打开资源库时可自动重建。"
							}
							if !m.valid {
								return "当前索引不可用，请重新建立。"
							}
							return "索引已就绪。打开资源库时会先读取索引，再核对文件变化。"
						}).Style(s.Width(s.Fill), s.FontSize(11.5), s.TextColor(tok.Text2))
						line(func() {
							a.action("重建索引", "RefreshCw", a.RescanCurrentLibrary).Style(s.Width(138)).Disabled(func() bool { return a.catalog == nil || a.indexBusy.Get() })
							a.action("清理索引", "Trash2", a.clearIndex).Style(s.Width(138)).Disabled(func() bool { return !a.metrics.Get().indexExists || a.indexBusy.Get() })
						})
					})
					a.settingsSection("缩略图缓存", func() {
						ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
							line(func() {
								a.metric("Image", "已生成", func(m cacheMetrics) string { return fmt.Sprint(m.ready) })
								a.metric("HardDrive", "缓存占用", func(m cacheMetrics) string { return FormatKB(m.disk) })
							})
							line(func() {
								a.metric("FileImage", "源文件", func(m cacheMetrics) string { return FormatKB(m.source) })
								a.metric("Archive", "待生成", func(m cacheMetrics) string { return fmt.Sprint(m.missing) })
							})
							a.metric("TriangleAlert", "生成失败", func(m cacheMetrics) string { return fmt.Sprint(m.failed) })
						})
						hint("采用 Apple 硬件 HEIC 单容器缓存（自动上限 512 MB），兼具 Retina 清晰度与极小体积。")
						ui.Column().Style(s.Width(s.Fill), s.Padding(10), s.Gap(7), s.Background(tok.Surface2), s.Radius(6), s.BorderWidth(1), s.BorderColor(tok.BorderHi)).Children(func() {
							ui.Text("手动生成缩略图").Style(s.FontSize(11.5), s.FontWeight(s.Weight(600)))
							ui.ProgressBar(a.progress).Style(s.Width(s.Fill), s.Height(6))
							ui.Text(func() string {
								if msg := a.thumbProgress.Get(); msg != "" {
									return msg
								}
								return "新增素材会自动生成缩略图，也可以在这里批量重新生成。"
							}).Style(s.Width(s.Fill), s.FontSize(11), s.TextColor(tok.Text2))
						})
						ui.Dynamic(func() {
							if a.metrics.Get().failed == 0 {
								return
							}
							hint("生成失败 · 点击文件名在 Finder 中查看")
							ui.ScrollView().Style(s.Width(s.Fill), s.Height(95)).Children(func() {
								ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
									for _, r := range a.catalog.Assets {
										if msg, ok := a.failures[r.ID]; ok {
											ui.Text(r.RelativePath+" · "+msg).Tooltip(msg).Style(s.Width(s.Fill), s.FontSize(11), s.TextColor(tok.Danger), s.Cursor(s.CursorPointer)).OnClick(func() { _ = darwin.RevealInFinder(r.SourcePath) })
										}
									}
								})
							})
							a.action("重试失败项", "RefreshCw", func() { a.generate(nil, true, true, false) }).Disabled(a.thumbRunning)
						})

						a.folderChecks(146)
						a.action("生成所选文件夹", "Image", func() { a.generate(a.checkedFolders, true, false, false) }).Style(s.Width(s.Fill)).Disabled(func() bool { _ = a.folderRev.Get(); return len(a.checkedFolders) == 0 || a.thumbRunning.Get() })
						line(func() {
							a.action("生成全部缩略图", "Image", func() { a.StartThumbnailGeneration(true, false) }).Style(s.Width(138)).Disabled(a.thumbRunning)
							ui.Show(a.thumbRunning, func() { a.action("停止生成", "X", a.CancelThumbnailGeneration).Style(s.Width(138)) })
							ui.Show(func() bool { return !a.thumbRunning.Get() }, func() { a.action("清理缓存", "Trash2", a.clearCache).Style(s.Width(138)) })
						})
					})
					a.settingsSection("通用", func() {
						line(func() {
							a.themeBtn("跟随系统", "system")
							a.themeBtn("浅色", "light")
							a.themeBtn("深色", "dark")
						})
						ui.Checkbox(a.collector, "启用图片采集").Style(s.FontSize(12))
						hint("将图片拖入窗口，或按 ⌘V 粘贴后选择保存位置。")
						line(func() {
							ui.Text("选择方向").Style(s.FontSize(12))
							ui.Spacer()
							ui.Select(a.axis, []string{"左右键", "上下键"}).Style(s.Width(125), s.Height(28))
						})
						line(func() {
							ui.Text("移入回收站").Style(s.FontSize(12))
							ui.Spacer()
							ui.ShortcutRecorder(a.deleteKey).Label("删除快捷键").Validate(func(k ui.KeyShortcut) error {
								if k.IsZero() || k.Key == ui.KeyEscape || k.Key == ui.KeyEnter || k.Key == ui.KeySpace || k.Mods == ui.Cmd && (k.Key == ui.KeyA || k.Key == ui.KeyC || k.Key == ui.KeyV || k.Key == ui.KeyO || k.Key == ui.KeyW || k.Key == ui.KeyQ) {
									return errors.New("快捷键冲突")
								}
								return nil
							}).Style(s.Width(145), s.Height(28))
						})
						a.action("恢复默认快捷键", "RotateCcw", func() { a.deleteKey.Set(ui.KeyShortcut{Mods: ui.Cmd, Key: ui.KeyBackspace}) })
					})
					a.settingsSection("文字识别", func() {
						ui.Checkbox(a.cloudOCR, "使用 OCR.space 在线识别").Style(s.FontSize(12))
						hint("默认使用本机 Apple Vision。启用在线识别后，点击识别文字会将该图发送到 OCR.space。")
						ui.TextInput(a.ocrKey).Password(true).Placeholder("OCR.space API Key").Label("OCR.space API Key").Style(s.Width(s.Fill), s.Height(29), s.FontSize(12))
						line(func() {
							ui.Text("识别语言").Style(s.FontSize(12))
							ui.Spacer()
							ui.Select(a.ocrLanguage, []string{"简体中文", "繁体中文", "英文", "日文", "韩文"}).Style(s.Width(136), s.Height(28))
						})
					})
					a.settingsSection("软件更新", func() {
						ui.Text(a.updateMessage).Style(s.Width(s.Fill), s.FontSize(11.5), s.TextColor(tok.Text2))
						line(func() {
							a.action("检查更新", "RefreshCw", a.CheckUpdates).Disabled(a.updateBusy)
							a.action("发布页面", "Download", func() {
								if err := mygo.Shell.OpenExternal(releasePage); err != nil {
									a.Toast(err.Error())
								}
							})
						})
					})
					a.settingsSection("文件结构", func() {
						hint("DesignAssets/\n  ├─ .picman/settings.json\n  ├─ .picman/cache/\n  ├─ .picman/trash/\n  └─ Icons/\n       ├─ .picman.folder.json\n       └─ navigation-home.png")
						hint("同一文件夹内的收藏、标签与备注写在 .picman.folder.json。")
						hint("{\n  \"version\": 1,\n  \"assets\": {\n    \"navigation-home.png\": {\n      \"favorite\": true,\n      \"tags\": [\"icon\", \"ui\"]\n    }\n  }\n}")
						hint("本机设置\n" + strings.TrimSpace(a.settingsPath))
						a.action("在 Finder 中显示设置文件", "FolderOpen", func() { a.FlushPrefs(); _ = darwin.RevealInFinder(a.settingsPath) })
					})
				})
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
		}).Style(s.FontSize(12))
		ui.Spacer()
		for _, option := range []string{"全选", "全不选"} {
			ui.Text(option).Style(s.FontSize(11.5), s.TextColor(tok.Accent), s.Cursor(s.CursorPointer)).OnClick(func() { a.selectFolders(option == "全选") })
		}
	})
	ui.ScrollView().Style(s.Width(s.Fill), s.Height(height), s.BorderWidth(1), s.BorderColor(tok.BorderHi), s.Radius(5)).Children(func() {
		ui.Column().Style(s.Width(s.Fill)).Children(func() {
			for _, f := range a.catalog.Folders {
				if f.Path == "/" {
					continue
				}
				ui.Row().Label("选择文件夹 "+f.Path).Style(s.Height(28), s.Width(s.Fill), s.Padding(0, 8), s.Gap(7), s.Align(s.Center), s.Cursor(s.CursorPointer), s.Hover(s.Background(tok.Hover))).OnClick(func() { a.toggleFolder(f.Path) }).Children(func() {
					check := ui.Box().Style(s.Width(14), s.Height(14), s.NoShrink(true), s.Radius(3), s.BorderWidth(1), s.BorderColor(tok.BorderHi)).Draw(func(p *ui.Painter, r ui.Rect) {
						_ = a.folderRev.Get()
						if a.checkedFolders[f.Path] {
							p.Fill(r, tok.Accent, 3)
							p.Icon(icons["Check"], r, s.Hex("#ffffff"))
						}
					})
					ui.Effect(func() { _ = a.folderRev.Get(); check.Repaint() })
					ui.Text(f.Path).Style(s.FontSize(12), s.Grow(1), s.NoWrap(true), s.Ellipsis("…"))
					ui.Text(fmt.Sprint(f.Count)).Style(s.FontSize(11), s.TextColor(tok.Muted))
				})
			}
		})
	})
}
