package uiapp

import (
	"fmt"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"strings"
)

func (a *AppState) renderTrashView() {
	tok := a.tokens()
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(39), s.NoShrink(true), s.Align(s.Center), s.Padding(0, 10), s.Gap(12), s.BorderWidth(0, 0, 1, 0), s.BorderColor(tok.Border)).Children(func() {
			a.action("返回", "ArrowLeft", func() { a.navSection.Set(NavLibrary) }).Label("返回素材库").Style(s.Height(26), s.Width(0), s.MinWidth(0), s.Grow(2), s.Justify(s.Start))
			ui.Text(func() string { _ = a.trashRev.Get(); return fmt.Sprintf("回收站 · %d 项", len(a.trashItems)) }).Style(s.FontSize(fsLabel), s.FontWeight(wSemibold), s.Width(0), s.MinWidth(0), s.Grow(3))
			ui.Row().Style(s.Width(150), s.Gap(4), s.Align(s.Center), s.Justify(s.End)).Children(func() {
				ui.Dynamic(func() {
					_ = a.trashRev.Get()
					label := "恢复所选"
					if n := len(a.trashSelected); n > 0 {
						label += fmt.Sprintf("（%d）", n)
					}
					a.action(label, "RotateCcw", func() {
						ids := []string{}
						for _, it := range a.trashItems {
							if a.trashSelected[it.ID] {
								ids = append(ids, it.ID)
							}
						}
						a.restoreItems(ids)
					}).Label("恢复所选").Disabled(len(a.trashSelected) == 0).Style(s.Height(28), s.Padding(0, 12), s.Gap(6))
				})
				ui.Show(func() bool { _ = a.trashRev.Get(); return len(a.trashItems) > 0 }, func() { a.IconBtn("trash", "", "清空回收站", nil, func() { a.activeModal.Set(ModalEmpty) }) })
			})
		})
		ui.Show(func() bool { _ = a.trashRev.Get(); return len(a.trashItems) == 0 }, func() {
			ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(12)).Children(func() {
				RenderSymbol("trash", 44, tok.Muted, "")
				ui.Text("回收站为空").Style(s.FontSize(fsTitle), s.FontWeight(wSemibold))
				ui.Text("删除的图片会先移动到这里，可随时恢复或永久清空。").Style(s.FontSize(fsBody), s.TextColor(tok.Text2))
			})
		})
		ui.Show(func() bool { _ = a.trashContents.Get(); return len(a.trashItems) > 0 }, func() {
			ui.ScrollView().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Padding(16), s.Gap(16), s.Wrap(true)).Children(func() {
					ui.Dynamic(func() {
						_ = a.libraryRev.Get()
						_ = a.trashContents.Get()
						avail := a.ctx.Size().Get().Width - a.EffectiveSidebarWidth() - 37
						cols := max(1, int((avail+16)/(max(float32(a.tileSize.Get()), 120)+16)))
						w := (avail+16)/float32(cols) - 16
						for _, it := range a.trashItems {
							hover := ui.NewSignal(false)
							toggle := func() {
								if a.trashSelected[it.ID] {
									delete(a.trashSelected, it.ID)
								} else {
									a.trashSelected[it.ID] = true
								}
								a.trashRev.Update(func(v uint64) uint64 { return v + 1 })
							}
							ui.Column().Style(s.Width(w), s.Gap(4), s.Cursor(s.CursorPointer)).OnHover(func(in bool) { hover.Set(in) }).Children(func() {
								ui.ZStack().Style(s.Width(w), s.Height(w)).Children(func() {
									image := ui.Box().Label("回收站 "+it.Name).Tooltip(it.OriginalRelativePath).Style(s.Width(w), s.Height(w), s.Cursor(s.CursorPointer), s.Background(tok.Surface2), s.Radius(rMD)).Draw(func(p *ui.Painter, r ui.Rect) {
										_ = a.texRev.Get()
										_ = a.trashRev.Get()
										if bmp, stamp, ok := a.texCache.Get("trash:"+it.ID, it.TrashFilePath, "", 360, false); ok {
											drawBitmapFade(p, true, bmp, r, 8, stamp, true) // shown directly
										}
										if a.trashSelected[it.ID] {
											p.Border(r, tok.Accent, 2, 8)
										}
									}).OnPointer(func(ev ui.PointerEvent) {
										if ev.Kind != ui.PointerPress {
											return
										}
										if ev.Clicks >= 2 {
											a.RestoreTrashItem(it.ID)
											return
										}
										toggle()
									})
									ui.Effect(func() { _ = a.texRev.Get(); _ = a.trashRev.Get(); image.Repaint() })
									ui.Show(hover, func() {
										ui.Box().Label("恢复 "+it.Name).Tooltip("恢复").Style(s.Position(s.Absolute), s.Width(26), s.Height(26), s.Right(6), s.Top(6), s.Background(s.RGBA(0, 0, 0, .55)), s.Radius(rSM), s.Hover(s.Background(tok.Accent)), s.Align(s.Center), s.Justify(s.Center)).OnClick(func() { a.RestoreTrashItem(it.ID) }).Children(func() { RenderSymbol("RotateCcw", 13, s.Hex("#ffffff"), "") })
									})
								})
								ui.Column().Style(s.Width(s.Fill), s.Padding(2, 2), s.Gap(1)).OnClick(toggle).Children(func() {
									ui.Text(it.Name).Tooltip(it.OriginalRelativePath).Style(s.MaxWidth(w), s.SingleLine(true), s.FontSize(fsBody))
									ui.Text(strings.ReplaceAll(it.DeletedAt, "T", " ")).Style(s.FontSize(fsBadge), s.TextColor(tok.Muted))
								})
							})
						}
					})
				})
			})
		})
	})
}
