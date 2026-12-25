package uiapp

import (
	"fmt"

	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"picman/internal/imaging"
)

func (a *AppState) renderModals() {
	// Centered Sooty / Atlas-style macOS Preferences Window (⌘,)
	ui.Show(func() bool { return a.activeModal.Get() == ModalSettings }, func() {
		ui.ZStack().
			Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0), s.Align(s.Center), s.Justify(s.Center)).
			Children(func() {
				// The panel closes on a press outside it; a click on its own
				// blank space must not reach the backdrop.
				ui.Box().
					Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.RGBA(0, 0, 0, 0.28)), backdropFade)
				a.renderSettingsDrawer()
			})
	})

	// Centered Dialog Modals (Batch / Move / Rename / NewFolder / Collect / Vision OCR)
	ui.Show(func() bool {
		m := a.activeModal.Get()
		return m != ModalNone && m != ModalSettings
	}, func() {
		ui.ZStack().
			Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0), s.Align(s.Center), s.Justify(s.Center)).
			Children(func() {
				ui.Box().
					Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.RGBA(0, 0, 0, 0.50)), backdropFade)

				// A dialog closes on a press outside it, never on a click on
				// its own blank space.
				ui.Box().OnPressOutside(func() {
					if m := a.activeModal.Peek(); m != ModalNone && m != ModalSettings {
						a.closeDialog()
					}
				}).Children(func() {
					ui.Dynamic(func() {
						switch a.activeModal.Get() {
						case ModalJobReport:
							a.renderJobReport()
						case ModalPhone:
							a.renderPhoneModal()
						case ModalSmartFolder:
							a.renderSmartFolderModal()
						case ModalExport:
							a.renderExportModal()
						case ModalCompress:
							a.renderCompressModal()
						case ModalCompressReport:
							a.renderCompressReport()
						case ModalEmpty:
							a.modalCard(380, func() {
								ui.Text("清空回收站？").Style(s.FontSize(fsTitle), s.FontWeight(wSemibold))
								hint(fmt.Sprintf("将永久删除回收站中的 %d 个文件。此操作无法撤销。", len(a.trashItems)))
								line(func() {
									ui.Spacer()
									a.action("取消", "", a.closeDialog)
									a.action("永久删除", "trash", func() { a.closeDialog(); a.EmptyTrash() })
								})
							})
						case ModalPrompt:
							a.modalCard(440, func() {
								ui.Text("生成缩略图").Style(s.FontSize(fsTitle), s.FontWeight(wSemibold))
								hint("这个资源库尚未生成缩略图。选择文件夹，或为整个资源库生成缩略图。")
								a.folderChecks(200)
								line(func() {
									a.action("稍后", "", a.closeDialog)
									ui.Spacer()
									a.action("生成所选", "", func() { a.closeDialog(); a.generate(a.checkedFolders, false, false, false) }).Disabled(func() bool { _ = a.folderRev.Get(); return len(a.checkedFolders) == 0 })
									ui.PrimaryButton("生成全部").OnClick(func() { a.closeDialog(); a.StartThumbnailGeneration(false, false) })
								})
							})
						case ModalBatch:
							a.modalBatch()
						case ModalMove:
							a.modalMovePicker()
						case ModalRename:
							a.modalSimpleInput("重命名素材", "输入新文件名（留空扩展名保留原扩展名）", func(val string) {
								if _, idx := a.PrimaryAsset(); idx >= 0 && a.catalog != nil {
									if err := a.catalog.RenameAsset(idx, val); err != nil {
										a.ToastError("重命名", err)
										return
									}
									a.RecomputeFilter()
									a.libraryRev.Update(func(v uint64) uint64 { return v + 1 })
									a.saveCatalog(a.catalog)
									a.autoThumbnails()
									for pos, i := range a.visibleIdx {
										if i == idx {
											a.SelectSingle(pos)
											break
										}
									}
									a.Toast("重命名成功")
								}
							})
						case ModalNewFolder:
							a.modalSimpleInput("新建文件夹", "输入新文件夹名称", func(val string) {
								if a.catalog == nil {
									return
								}
								if created, err := a.catalog.CreateFolder(a.activeFolder.Peek(), val); err != nil {
									a.ToastError("创建", err)
								} else {
									a.activeFolder.Set(created)
									a.libraryRev.Update(func(v uint64) uint64 { return v + 1 })
									a.Toast("已创建文件夹：" + created)
								}
							})
						case ModalRenameDir:
							a.modalSimpleInput("重命名文件夹", "输入新的文件夹名称", func(val string) {
								if a.catalog == nil {
									return
								}
								if renamed, err := a.catalog.RenameFolder(a.activeFolder.Peek(), val); err != nil {
									a.ToastError("重命名", err)
								} else {
									a.activeFolder.Set(renamed)
									a.RecomputeFilter()
									a.libraryRev.Update(func(v uint64) uint64 { return v + 1 })
									a.saveCatalog(a.catalog)
									a.autoThumbnails()
									a.Toast("文件夹已重命名为：" + renamed)
								}
							})
						case ModalCollect:
							a.modalCollect()
						case ModalOCR:
							a.modalOCR()
						case ModalRecordAccess:
							a.modalRecordAccess()
						}
					})
				})
			})
	})
}

func (a *AppState) closeDialog() {
	if a.activeModal.Peek() == ModalOCR {
		a.ocrSeq++
		if a.ocrCancel != nil {
			a.ocrCancel()
		}
		a.ocrRunning.Set(false)
	}
	if a.activeModal.Peek() == ModalCollect {
		if a.collectCancel != nil {
			a.collectCancel()
		}
		a.collectBusy.Set(false)
		a.collectDraft = CollectDraft{}
	}
	if !a.batchRunning.Peek() {
		a.activeModal.Set(ModalNone)
	}
}
func (a *AppState) themeBtn(label, pref string) {
	isActive := func() bool { return a.themePref.Get() == pref }
	ui.Box().Label(label).
		Style(s.Width(0), s.Grow(1), s.Height(24), s.Radius(rSM), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer), hoverFade).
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
		OnClick(func() {
			a.themePref.Set(pref)
			a.ApplyTheme()
			a.ScheduleSavePrefs()
		}).
		Children(func() {
			ui.Text(label).Style(s.FontSize(fsMeta), s.FontWeight(func() s.Weight {
				if isActive() {
					return wMedium
				}
				return wRegular
			}), s.TextColor(func() s.Color {
				if isActive() {
					return a.tokens().TextStrong
				}
				return a.tokens().Text2
			}))
		})
}

func (a *AppState) modalCard(width float32, body func()) {
	tok := a.tokens()
	ui.Column().
		Style(
			s.Width(width),
			s.Radius(rLG),
			s.Padding(18),
			s.Gap(12),
			s.Background(tok.Surface),
			s.BorderWidth(1),
			s.BorderColor(tok.BorderHi),
			popIn,
		).
		Children(body)
}

func (a *AppState) modalSimpleInput(title, placeholder string, onConfirm func(string)) {
	a.modalCard(380, func() {
		ui.Text(title).Style(s.FontSize(fsTitle), s.FontWeight(wSemibold))
		ui.TextInput(a.modalInput).
			Placeholder(placeholder).
			OnSubmit(func() {
				v := strings.TrimSpace(a.modalInput.Peek())
				a.activeModal.Set(ModalNone)
				if v != "" {
					onConfirm(v)
				}
			}).
			AutoFocus().Style(s.Width(s.Fill))
		ui.Row().Style(s.Justify(s.End), s.Gap(8)).Children(func() {
			ui.Button("取消").OnClick(func() { a.activeModal.Set(ModalNone) })
			ui.PrimaryButton("确认").OnClick(func() {
				v := strings.TrimSpace(a.modalInput.Peek())
				a.activeModal.Set(ModalNone)
				if v != "" {
					onConfirm(v)
				}
			})
		})
	})
}

func (a *AppState) modalMovePicker() { a.destinationPanel(false) }
func (a *AppState) modalCollect()    { a.destinationPanel(true) }
func (a *AppState) modalBatch() {
	idxs := a.SelectedCatalogIndices()
	count := 0
	if a.catalog != nil {
		for _, idx := range idxs {
			if imaging.CanModifyKind(a.catalog.Assets[idx].Kind) {
				count++
			}
		}
	}
	tok := a.tokens()
	ui.Column().Label("批处理面板").Style(s.Width(420), s.Radius(rLG), s.Background(a.panelColor), s.Shadow(s.BoxShadow{Y: 12, Blur: 36, Color: s.RGBA(0, 0, 0, .32)})).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(54), s.Padding(0, 16), s.Align(s.Center)).Children(func() {
			ui.Text("调整尺寸与格式").Style(s.FontSize(fsTitle), s.FontWeight(wSemibold))
			ui.Spacer()
			a.IconBtn("X", "", "关闭批处理", nil, a.closeDialog).Disabled(a.batchRunning)
		})
		rule()
		ui.Column().Style(s.Width(s.Fill), s.Padding(14, 16, 16, 16), s.Gap(16)).Children(func() {
			hint(fmt.Sprintf("已选 %d 项 · 可处理 %d 项（PNG / JPG / WebP / HEIC）", len(idxs), count))
			ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
				hint("调整分辨率")
				line(func() {
					for i, mode := range []imaging.ResizeMode{imaging.ResizeNone, imaging.ResizeMaxEdge, imaging.ResizePercent} {
						name := []string{"不调整", "最长边", "百分比"}[i]
						ui.Box().Label(name).Disabled(a.batchRunning).Style(s.Width(0), s.Grow(1), s.Height(28), s.Justify(s.Center), s.Align(s.Center), s.Cursor(s.CursorPointer), s.Radius(rSM), s.Background(func() s.Color {
							if a.batchResize.Get() == mode {
								return tok.Accent
							}
							return tok.Hover
						})).OnClick(func() { a.batchResize.Set(mode) }).Children(func() {
							ui.Text(name).Style(s.FontSize(fsMeta), s.TextColor(func() s.Color {
								if a.batchResize.Get() == mode {
									return s.Hex("#ffffff")
								}
								return tok.Text2
							}))
						})
					}
				})
			})
			ui.Show(func() bool { return a.batchResize.Get() == imaging.ResizeMaxEdge }, func() {
				line(func() {
					ui.Text("最长边 (px)").Style(s.FontSize(fsBody))
					ui.Spacer()
					ui.NumberInput(a.batchMaxEdge, 32, 8000, 1).Style(s.Width(145)).Disabled(a.batchRunning)
				})
			})
			ui.Show(func() bool { return a.batchResize.Get() == imaging.ResizePercent }, func() {
				line(func() {
					ui.Text("缩放比例 (%)").Style(s.FontSize(fsBody))
					ui.Spacer()
					ui.NumberInput(a.batchPercent, 5, 99, 1).Style(s.Width(145)).Disabled(a.batchRunning)
				})
			})
			ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
				ui.Text(func() string { return fmt.Sprintf("压缩质量  %.0f", a.batchQuality.Get()) }).Style(s.FontSize(fsBody), s.TextColor(tok.Text2))
				ui.Slider(a.batchQuality, 30, 100).Style(s.Width(s.Fill), s.Height(22)).Disabled(a.batchRunning)
				ui.Text("质量仅对 JPEG 和 HEIC 有效。PNG 和 WebP 采用无损编码。").Style(s.FontSize(fsMeta), s.TextColor(tok.Muted))
			})
			ui.Text("⚠ 处理会覆盖原图且不可撤销。标签、备注与收藏会保留。").Style(s.Width(s.Fill), s.Padding(9, 10), s.FontSize(fsMeta), s.TextColor(tok.Danger), s.Background(tok.DangerBg), s.Radius(rSM))
			line(func() {
				ui.Spacer()
				a.action("取消", "", a.closeDialog).Style(s.Width(62)).Disabled(a.batchRunning)
				ui.PrimaryButton(fmt.Sprintf("开始处理（%d）", count)).Label("开始处理").Style(s.Width(112), s.Height(32), s.Background(tok.Accent), s.TextColor(s.Hex("#ffffff"))).Disabled(func() bool { return count == 0 || a.batchRunning.Get() }).OnClick(func() {
					a.runBatch(imaging.BatchOptions{ResizeMode: a.batchResize.Peek(), MaxEdge: int(a.batchMaxEdge.Peek()), Percent: int(a.batchPercent.Peek()), Quality: int(a.batchQuality.Peek())})
				})
			})
		})
	})
}
