package uiapp

import (
	"fmt"
	"picman/internal/imaging"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (a *AppState) panelColor() s.Color {
	if a.ctx.Theme().Dark {
		return s.Hex("#202020")
	}
	return s.Hex("#FAFAFC")
}

// renderInspector uses a persistent run-once widget tree with reactive text/draw bindings
// so rapid photo clicking & keyboard arrowing never tears down/rebuilds Inspector widgets.
func (a *AppState) renderInspector() {
	ui.Show(a.inspectorOpen, func() {
		a.resizer("调整右侧栏宽度", a.inspectorWidth, false, true)
		ui.ScrollView().Style(s.Width(func() s.Length { return s.Px(float32(a.inspectorWidth.Get())) }), s.MinWidth(MinInspectorW), s.Height(s.Fill), s.NoShrink(true), s.Background(a.panelColor)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(14, 14, 16, 14), s.Gap(10)).Children(func() {
				// Mode 1: Multi-select summary (built once, reactive count!)
				ui.Show(func() bool {
					_ = a.selectionRev.Get()
					_ = a.libraryRev.Get()
					return len(a.selectedSet) > 1
				}, func() {
					a.renderMultiSelectInspector()
				})

				// Mode 2: Empty selection placeholder
				ui.Show(func() bool {
					_ = a.selectionRev.Get()
					_ = a.libraryRev.Get()
					if len(a.selectedSet) > 1 {
						return false
					}
					r, _ := a.PrimaryAsset()
					return r == nil
				}, func() {
					tok := a.tokens()
					ui.Column().Style(
						s.Width(s.Fill),
						s.Padding(func() s.Edges {
							top := max(28, (a.ctx.Size().Get().Height-TopBarHeight-130)/2-14)
							return s.Edges{Top: top, Right: 5, Bottom: 15, Left: 10}
						}),
						s.Align(s.Center),
					).Children(func() {
						ui.Box().Style(s.Width(58), s.Height(58), s.Align(s.Center), s.Justify(s.Center), s.BorderWidth(1), s.BorderColor(tok.BorderHi), s.Background(tok.Surface2), s.Radius(rMD)).Children(func() {
							RenderSymbol("FileImage", 28, tok.Muted, "")
						})
						ui.Box().Style(s.Height(14))
						ui.Text("未选择素材").Style(s.FontSize(fsLabel), s.FontWeight(wSemibold))
						ui.Box().Style(s.Height(5))
						ui.Text("选择一张图片后查看文件信息。").Style(s.MaxWidth(160), s.TextAlign(s.Center), s.FontSize(fsBody), s.TextColor(tok.Text2))
					})
				})

				// Mode 3: Single selection inspector — persistent tree, zero rebuild on photo switch!
				ui.Show(func() bool {
					_ = a.selectionRev.Get()
					_ = a.libraryRev.Get()
					if len(a.selectedSet) > 1 {
						return false
					}
					r, _ := a.PrimaryAsset()
					return r != nil
				}, func() {
					a.renderSingleSelectInspector(true)
				})
			})
		})
	})
}

func (a *AppState) renderSingleSelectInspector(showPreview bool) {
	tok := a.tokens()

	// 1. Live GPU preview box (omitted in Sooty Detail Preview where full-res canvas is right beside!)
	// Shares exact 14px inset left/right rail with buttons, metadata, tags, and notes below!
	if showPreview {
		preview := ui.Box().Label("预览素材").
			Style(
				s.Width(s.Fill),
				s.Height(func() s.Length { return s.Px(max(120, float32(a.inspectorWidth.Get())-28)) }),
				s.Radius(rMD),
				s.Background(tok.Bg),
				s.Cursor(s.CursorPointer),
			).
			Draw(func(p *ui.Painter, box ui.Rect) {
				_ = a.texRev.Get()
				_ = a.selectionRev.Get()
				_ = a.libraryRev.Get()
				r, _ := a.PrimaryAsset()
				if r == nil {
					return
				}
				if _, bad := a.failures[r.ID]; bad || (!r.ThumbnailReady && a.isSample()) {
					placeholder(p, box, r.Swatch, true, bad)
					return
				}
				if bmp, stamp, ok := a.texCache.Get(r.ID, r.SourcePath, r.ThumbnailPath, texturePx(box.W, box.H, r.Width, r.Height, p.Scale(), false), len(r.Palette) == 0); ok {
					drawBitmapFade(p, false, bmp, box, 8, stamp, true) // shown directly
				}
			}).
			OnClick(func() {
				vp := a.primaryVis.Peek()
				if box, ok := a.gallery.TileWindowRect(vp); ok {
					a.lightbox.Open(vp, box)
				}
			})
		ui.Effect(func() {
			_ = a.texRev.Get()
			_ = a.selectionRev.Get()
			_ = a.libraryRev.Get()
			preview.Repaint()
		})
	}

	// 1b. Dominant 5-Color OKLab Palette Swatches (click = copy HEX, right-click = filter similar colors!)
	type palSig struct {
		id    string
		count int
	}
	ui.DynamicOn(func() palSig {
		_ = a.selectionRev.Get()
		_ = a.libraryRev.Get()
		_ = a.texRev.Get()
		if r, _ := a.PrimaryAsset(); r != nil {
			return palSig{id: r.ID, count: len(r.Palette)}
		}
		return palSig{}
	}, func(sig palSig) {
		r, _ := a.PrimaryAsset()
		if r == nil || len(r.Palette) == 0 {
			return
		}
		ui.Column().Style(s.Width(s.Fill), s.Padding(0, 10), s.Gap(5)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
				ui.Text("主色调").Style(s.FontSize(fsBadge), s.TextColor(tok.Muted))
				ui.Spacer()
				first := r.Palette[0]
				ui.Text("搜同色").
					Tooltip("按第一主色筛选全库相似素材").
					Style(s.FontSize(fsBadge), s.TextColor(tok.Accent), s.Cursor(s.CursorPointer), s.Padding(1, 4), s.Radius(rXS), s.Hover(s.Background(tok.AccentBg)), hoverFade).
					OnClick(func() { a.FilterByColorSwatch(first) })
			})
			ui.Row().Style(s.Width(s.Fill), s.Gap(5)).Children(func() {
				for _, sw := range r.Palette[:min(5, len(r.Palette))] {
					swatch := sw
					hex := fmt.Sprintf("#%02X%02X%02X", swatch.R, swatch.G, swatch.B)
					col := s.RGB(swatch.R, swatch.G, swatch.B)
					ui.Box().
						Label("主色 "+hex).
						Tooltip("点击复制 "+hex+" · 右键按此色筛选").
						Style(
							s.Grow(1),
							s.Height(18),
							s.Radius(rSM),
							s.Background(col),
							s.BorderWidth(0.75),
							s.BorderColor(s.RGBA(0, 0, 0, 0.14)),
							s.Cursor(s.CursorPointer),
						).
						OnClick(func() { a.CopyHexColor(hex) }).
						ContextMenu(func(m *ui.Menu) {
							m.Item("复制色值 " + hex).OnClick(func() { a.CopyHexColor(hex) })
							m.Item("按此主色筛选相似素材").OnClick(func() { a.FilterByColorSwatch(swatch) })
						})
				}
			})
		})
	})

	// 2. Title, Favorite button, Relative path & Quick Actions
	ui.Column().Style(s.Width(s.Fill), s.Padding(10, 8, 10, 8), s.Gap(6), s.Radius(rSM), s.Background(tok.Bg)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(4), s.Align(s.Center)).Children(func() {
			ui.Text(func() string {
				_ = a.selectionRev.Get()
				_ = a.libraryRev.Get()
				if r, _ := a.PrimaryAsset(); r != nil {
					return r.Name
				}
				return ""
			}).TooltipTruncated().Style(s.FontSize(fsBody), s.FontWeight(wSemibold), s.Grow(1), s.MinWidth(0), s.SingleLine(true))

			favBtn := ui.Box().Label("切换收藏").
				Style(s.Width(24), s.Height(24), s.NoShrink(true), s.Radius(rXS), s.Align(s.Center), s.Justify(s.Center), s.Background(tok.Hover), s.Cursor(s.CursorPointer)).
				OnClick(a.ToggleFavoriteSelected).
				Draw(func(p *ui.Painter, box ui.Rect) {
					_ = a.selectionRev.Get()
					_ = a.libraryRev.Get()
					icon, c := icons["heart"], tok.Text2
					if r, _ := a.PrimaryAsset(); r != nil && r.Favorite {
						icon, c = icons["heart.fill"], tok.Text
					}
					p.Icon(icon, ui.Rect{X: box.X + (box.W-13)/2, Y: box.Y + (box.H-13)/2, W: 13, H: 13}, c)
				})
			ui.Effect(func() {
				_ = a.selectionRev.Get()
				_ = a.libraryRev.Get()
				favBtn.Repaint()
			})
		})

		ui.Text(func() string {
			_ = a.selectionRev.Get()
			_ = a.libraryRev.Get()
			if r, _ := a.PrimaryAsset(); r != nil {
				return r.RelativePath
			}
			return ""
		}).TooltipTruncated().Style(s.Width(s.Fill), s.FontSize(fsMeta), s.TextColor(tok.Text2), s.SingleLine(true))

		a.renderRatingStars(func() int {
			_ = a.selectionRev.Get()
			_ = a.libraryRev.Get()
			if r, _ := a.PrimaryAsset(); r != nil {
				return int(r.Rating)
			}
			return 0
		}, a.SetRatingSelected, 13, true)

		// Only rebuilds when inspector crosses the 270px narrow/wide threshold (NOT on selection changes!)
		ui.DynamicOn(func() bool { return a.inspectorWidth.Get() < 270 }, func(narrow bool) {
			canRotate := func() bool {
				_ = a.selectionRev.Get()
				_ = a.libraryRev.Get()
				if r, _ := a.PrimaryAsset(); r != nil {
					return !imaging.CanModifyKind(r.Kind)
				}
				return true
			}
			actions := func() {
				a.action("分享", "Share2", a.ShareSelected).Style(s.Width(0), s.Grow(1))
				a.action("识别文字", "ScanText", func() {
					if _, idx := a.PrimaryAsset(); idx >= 0 {
						a.StartVisionOCRForIndex(idx)
					}
				}).Style(s.Width(0), s.Grow(1), s.Padding(0, 1)).Disabled(func() bool {
					_ = a.selectionRev.Get()
					r, _ := a.PrimaryAsset()
					return r != nil && r.Kind.IsVideo()
				})
			}
			turns := func() {
				for _, b := range []struct {
					label, icon string
					n           int
				}{{"向左旋转", "RotateCcw", 3}, {"向右旋转", "RotateCw", 1}} {
					n := b.n
					el := a.action("", b.icon, func() { a.RotateSelected(n) }).Label(b.label).Tooltip(b.label).Disabled(canRotate)
					if narrow {
						el.Style(s.Width(0), s.Grow(1))
					} else {
						el.Style(s.Width(30))
					}
				}
			}
			row := func(fn func()) { ui.Row().Style(s.Width(s.Fill), s.Gap(6)).Children(fn) }
			if narrow {
				row(actions)
				row(turns)
			} else {
				row(func() { actions(); turns() })
			}
		})
	})

	section := func(title string, body func()) {
		ui.Column().Style(s.Width(s.Fill), s.Padding(9, 8), s.Gap(9)).Children(func() {
			ui.Text(title).Style(s.FontSize(fsMeta), s.FontWeight(wSemibold))
			body()
		})
	}

	// 3. Asset Metadata (zero-rebuild reactive rows!)
	section("素材信息", func() {
		a.metaRowReactive("类型", func() string {
			_ = a.selectionRev.Get()
			_ = a.libraryRev.Get()
			if r, _ := a.PrimaryAsset(); r != nil {
				return upperKindLabel(string(r.Kind))
			}
			return "—"
		})
		a.metaRowReactive("文件大小", func() string {
			_ = a.selectionRev.Get()
			_ = a.libraryRev.Get()
			if r, _ := a.PrimaryAsset(); r != nil {
				return FormatKB(r.SizeKB)
			}
			return "—"
		})
		a.metaRowReactive("尺寸", func() string {
			_ = a.selectionRev.Get()
			_ = a.libraryRev.Get()
			_ = a.texRev.Get()
			r, _ := a.PrimaryAsset()
			if r == nil {
				return "未知"
			}
			if r.Kind == "svg" {
				return "vector"
			}
			if r.Width > 0 {
				return fmt.Sprintf("%d x %d", r.Width, r.Height)
			}
			return "未知"
		})
		ui.Show(func() bool {
			_ = a.selectionRev.Get()
			_ = a.libraryRev.Get()
			r, _ := a.PrimaryAsset()
			return r != nil && r.Kind.IsVideo()
		}, func() {
			a.metaRowReactive("时长", func() string {
				_ = a.selectionRev.Get()
				_ = videoDurRev.Get()
				r, _ := a.PrimaryAsset()
				if r == nil {
					return "—"
				}
				var post func(func())
				if a.ctx != nil {
					post = a.ctx.Post
				}
				d, ok := videoInfo.duration(r, post, func() { videoDurRev.Update(func(v uint64) uint64 { return v + 1 }) })
				if !ok {
					return "读取中…"
				}
				if d < 0 {
					return "未知"
				}
				return formatDuration(d)
			})
		})
		a.renderSourceRow()
		a.metaRowReactive("修改时间", func() string {
			_ = a.selectionRev.Get()
			_ = a.libraryRev.Get()
			r, _ := a.PrimaryAsset()
			if r == nil {
				return "—"
			}
			if a.isSample() {
				if sp := strings.IndexByte(r.ModifiedAt, ' '); sp >= 0 {
					return r.ModifiedAt[:sp]
				}
			}
			return r.ModifiedAt
		})
		a.metaRowReactive("缩略图", func() string {
			_ = a.selectionRev.Get()
			_ = a.libraryRev.Get()
			_ = a.texRev.Get()
			r, _ := a.PrimaryAsset()
			if r == nil {
				return "—"
			}
			if _, failed := a.failures[r.ID]; failed {
				return "生成失败"
			}
			if r.ThumbnailReady {
				return "已生成 · HEIC"
			}
			return "待生成"
		})
		ui.Show(func() bool {
			_ = a.selectionRev.Get()
			_ = a.libraryRev.Get()
			_ = a.texRev.Get()
			r, _ := a.PrimaryAsset()
			return r != nil && r.ThumbnailReady
		}, func() {
			a.metaRowReactive("规格", func() string {
				_ = a.selectionRev.Get()
				_ = a.libraryRev.Get()
				_ = a.texRev.Get()
				if r, _ := a.PrimaryAsset(); r != nil && r.ThumbnailReady {
					return fmt.Sprintf("%d x %d · %d KB", r.ThumbWidth, r.ThumbHeight, r.ThumbSizeKB)
				}
				return ""
			})
		})
	})

	// 4. Tags (DynamicOn keyed on actual tag signature: zero rebuild when switching between untagged photos!)
	section("标签", func() {
		type tagSig struct {
			assetTags string
			libRev    uint64
			wBucket   int
		}
		ui.DynamicOn(func() tagSig {
			_ = a.selectionRev.Get()
			lrev := a.libraryRev.Get()
			wb := int(a.inspectorWidth.Get()) / 24
			tagsStr := ""
			if r, _ := a.PrimaryAsset(); r != nil && len(r.Tags) > 0 {
				tagsStr = strings.Join(r.Tags, "\x1f")
			}
			return tagSig{assetTags: tagsStr, libRev: lrev, wBucket: wb}
		}, func(sig tagSig) {
			r, _ := a.PrimaryAsset()
			w := float32(a.inspectorWidth.Peek())
			if r == nil || len(r.Tags) == 0 {
				ui.Text("无标签").Style(s.FontSize(fsBody), s.TextColor(tok.Muted))
			} else {
				ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(6)).Children(func() {
					for _, tag := range r.Tags {
						tg := tag
						ui.Row().Style(s.Height(24), s.Padding(0, 3, 0, 7), s.Gap(5), s.Align(s.Center), s.Background(tok.Hover), s.Radius(rXS)).Children(func() {
							RenderSymbol("tag", 11, tok.Text, "")
							ui.Text(tg).Style(s.FontSize(fsBody), s.MaxWidth(w-100), s.SingleLine(true), s.Cursor(s.CursorPointer)).OnClick(func() { a.activeTag.Set(tg) })
							a.IconBtn("X", "", "移除 "+tg, nil, func() { a.RemoveTagFromPrimary(tg) }).Style(s.Width(18), s.Height(18))
						})
					}
				})
			}
		})

		add := func() { a.AddTagToSelected(a.tagDraft.Peek()); a.emojiOpen.Set(false) }
		// The row is the box; the input inside draws nothing of its own (its
		// default white fill and 28px minimum height would cover the border).
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Height(28), s.BorderWidth(1), s.BorderColor(tok.BorderHi), s.Radius(rSM),
			s.Background(tok.Bg), s.Overflow(s.Clip), s.FocusWithin(s.BorderColor(tok.Accent))).Children(func() {
			ui.TextInput(a.tagDraft).Placeholder("输入标签").OnSubmit(add).Label("输入标签").Style(s.Width(0), s.Grow(1), s.MinWidth(0), s.MinHeight(0), s.FontSize(fsBody), s.BorderWidth(0), s.Background(s.Transparent), s.Height(26), s.Radius(0))
			a.IconBtn("Smile", "", "选择表情", func() bool { return a.emojiOpen.Get() }, func() { a.emojiOpen.Set(!a.emojiOpen.Peek()) })
			a.IconBtn("Plus", "", "添加标签", nil, add)
		})
		ui.Show(a.emojiOpen, func() {
			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(3)).Children(func() {
				for _, e := range QuickTagEmojis {
					em := e
					ui.Text(em).Style(s.FontSize(16), s.Padding(3), s.Cursor(s.CursorPointer)).OnClick(func() { a.tagDraft.Set(strings.TrimSpace(em + " " + a.tagDraft.Peek())); a.emojiOpen.Set(false) })
				}
			})
		})

		// Quick-add tag suggestions: also keyed on tag signature so zero churn!
		type sugSig struct {
			assetTags string
			libRev    uint64
			wBucket   int
		}
		ui.DynamicOn(func() sugSig {
			_ = a.selectionRev.Get()
			lrev := a.libraryRev.Get()
			wb := int(a.inspectorWidth.Get()) / 24
			tagsStr := ""
			if r, _ := a.PrimaryAsset(); r != nil && len(r.Tags) > 0 {
				tagsStr = strings.Join(r.Tags, "\x1f")
			}
			return sugSig{assetTags: tagsStr, libRev: lrev, wBucket: wb}
		}, func(_ sugSig) {
			if a.catalog == nil || len(a.catalog.Tags) == 0 {
				return
			}
			r, _ := a.PrimaryAsset()
			w := float32(a.inspectorWidth.Peek())
			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(5)).Children(func() {
				count := 0
				for _, tag := range a.catalog.Tags {
					if r != nil && slices.Contains(r.Tags, tag) {
						continue
					}
					if count >= 8 {
						break
					}
					count++
					tg := tag
					ui.Text(tg).Style(s.Height(22), s.Padding(2, 9), s.MaxWidth(w-43), s.SingleLine(true), s.Radius(rXS), s.BorderWidth(1), s.BorderColor(tok.BorderHi), s.FontSize(fsBody), s.TextColor(tok.Text2), s.Cursor(s.CursorPointer), s.Hover(s.Background(tok.Hover))).OnClick(func() { a.AddTagToSelected(tg) })
				}
			})
		})
	})

	// 5. Persistent Note TextArea (never torn down on selection switch!)
	section("备注", func() {
		ui.TextArea(a.noteDraft).OnSubmit(a.CommitNotePrimary).Label("素材备注").OnFocusLeave(func() {
			if r, _ := a.PrimaryAsset(); r != nil && a.noteAssetID == r.ID {
				a.CommitNotePrimary()
			}
		}).Style(s.Width(s.Fill), s.Height(72), s.FontSize(fsBody))
	})
}

func (a *AppState) renderMultiSelectInspector() {
	tok := a.tokens()
	ui.Column().Style(s.Width(s.Fill), s.Gap(12)).Children(func() {
		// Compact Sooty multi-select header + total size
		ui.Column().Style(s.Width(s.Fill), s.Padding(12), s.Gap(4), s.Radius(rMD), s.Background(tok.Surface2), s.BorderWidth(1), s.BorderColor(tok.Border)).Children(func() {
			ui.Text(func() string {
				_ = a.selectionRev.Get()
				return fmt.Sprintf("已选择 %d 个素材", len(a.selectedSet))
			}).Style(s.FontSize(fsLabel), s.FontWeight(wSemibold), s.TextColor(tok.TextStrong))
			ui.Text(func() string {
				_ = a.selectionRev.Get()
				_ = a.libraryRev.Get()
				if a.catalog == nil {
					return ""
				}
				var totalKB uint64
				for _, idx := range a.SelectedCatalogIndices() {
					totalKB += a.catalog.Assets[idx].SizeKB
				}
				return "合计体积 " + FormatKB(totalKB)
			}).Style(s.FontSize(fsMeta), s.TextColor(tok.Muted))
		})

		// Quick batch action 2-column grid
		ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
				a.action("收藏/取消", "heart", a.ToggleFavoriteSelected).Style(s.Width(0), s.Grow(1))
				a.action("分享所选", "Share2", a.ShareSelected).Style(s.Width(0), s.Grow(1))
			})
			ui.Row().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
				a.action("左转", "RotateCcw", func() { a.RotateSelected(3) }).Style(s.Width(0), s.Grow(1))
				a.action("右转", "RotateCw", func() { a.RotateSelected(1) }).Style(s.Width(0), s.Grow(1))
			})
			ui.Row().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
				a.action("压缩", "Archive", a.OpenCompressSelection).Style(s.Width(0), s.Grow(1))
				a.action("导出副本", "Upload", a.OpenExport).Style(s.Width(0), s.Grow(1))
			})
			ui.Row().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
				a.action("播放幻灯片", "Play", a.lightbox.StartSlideshow).Style(s.Width(0), s.Grow(1))
				a.action("移入回收站", "trash", a.TrashSelected).Style(s.Width(0), s.Grow(1))
			})
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
				ui.Text("评分").Style(s.FontSize(fsMeta), s.TextColor(tok.Text2), s.Grow(1))
				a.renderRatingStars(func() int {
					_ = a.selectionRev.Get()
					_ = a.libraryRev.Get()
					if a.catalog == nil {
						return 0
					}
					common := -1
					for _, i := range a.SelectedCatalogIndices() {
						r := int(a.catalog.Assets[i].Rating)
						if common >= 0 && r != common {
							return 0
						}
						common = r
					}
					return max(common, 0)
				}, a.SetRatingSelected, 13, true)
			})
		})

		// Sooty-style Batch Tag Editor (common tags + partial tags click-to-apply-all + batch add)
		ui.Column().Style(s.Width(s.Fill), s.Gap(8), s.Padding(12, 0, 0, 0), s.BorderWidth(1, 0, 0, 0), s.BorderColor(tok.Border)).Children(func() {
			ui.Text("批量标签").Style(s.FontSize(fsMeta), s.FontWeight(wSemibold), s.TextColor(tok.TextStrong))

			ui.Dynamic(func() {
				_ = a.selectionRev.Get()
				_ = a.libraryRev.Get()
				if a.catalog == nil {
					return
				}
				idxs := a.SelectedCatalogIndices()
				total := len(idxs)
				if total == 0 {
					return
				}
				counts := make(map[string]int, 16)
				order := make([]string, 0, 16)
				for _, idx := range idxs {
					for _, t := range a.catalog.Assets[idx].Tags {
						if counts[t] == 0 {
							order = append(order, t)
						}
						counts[t]++
					}
				}
				slices.Sort(order)

				if len(order) > 0 {
					ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(5)).Children(func() {
						for _, t := range order {
							tg := t
							cnt := counts[tg]
							isAll := cnt == total
							bg := tok.Surface2
							bCol := tok.BorderHi
							label := tg
							tip := "点击 × 从所有已选素材中移除"
							if !isAll {
								bg = tok.Bg
								label = fmt.Sprintf("%s (%d/%d)", tg, cnt, total)
								tip = fmt.Sprintf("点击应用到全部 %d 个素材；点 × 全部移除", total)
							}
							ui.Row().
								Tooltip(tip).
								Style(s.Height(23), s.Padding(0, 6, 0, 7), s.Gap(4), s.Align(s.Center), s.Radius(rSM), s.Background(bg), s.BorderWidth(1), s.BorderColor(bCol)).
								Children(func() {
									lblEl := ui.Text(label).Style(s.FontSize(fsMeta), s.TextColor(func() s.Color {
										if isAll {
											return tok.Text
										}
										return tok.Text2
									}), s.NoWrap(true))
									if !isAll {
										lblEl.Style(s.Cursor(s.CursorPointer)).OnClick(func() {
											a.AddTagToSelected(tg)
										})
									}
									a.IconBtn("X", "", "批量移除标签 "+tg, nil, func() {
										a.RemoveTagFromSelected(tg)
									}).Style(s.Width(14), s.Height(14))
								})
						}
					})
				}

				// Batch add tag input
				ui.Row().Style(s.Width(s.Fill), s.Gap(5), s.Align(s.Center)).Children(func() {
					ui.TextInput(a.tagDraft).
						Placeholder("批量添加标签，回车确认").
						OnSubmit(func() { a.AddTagToSelected(a.tagDraft.Peek()) }).
						Label("批量输入标签").
						Style(s.Width(0), s.Grow(1), s.Height(28), s.FontSize(fsBody))
					a.IconBtn("Plus", "+", "批量添加标签", nil, func() {
						a.AddTagToSelected(a.tagDraft.Peek())
					}).Style(s.Width(28), s.Height(28), s.Radius(rSM), s.BorderWidth(1), s.BorderColor(tok.BorderHi))
				})

				// Quick tag suggestions not yet on all selected assets
				sug := 0
				ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(5)).Children(func() {
					for _, tag := range a.catalog.Tags {
						if counts[tag] == total {
							continue
						}
						if sug >= 8 {
							break
						}
						sug++
						tg := tag
						ui.Text(tg).
							Style(s.Height(22), s.Padding(2, 8), s.Radius(rXS), s.BorderWidth(1), s.BorderColor(tok.BorderHi), s.FontSize(fsMeta), s.TextColor(tok.Text2), s.Cursor(s.CursorPointer), s.Hover(s.Background(tok.Hover)), hoverFade).
							OnClick(func() { a.AddTagToSelected(tg) })
					}
				})
			})
		})
	})
}

func (a *AppState) metaRowReactive(k string, v func() string) {
	tok := a.tokens()
	ui.Row().Style(s.Width(s.Fill), s.Height(16), s.Align(s.Center), s.Gap(3)).Children(func() {
		ui.Text(k).Style(s.FontSize(fsBody), s.TextColor(tok.Text2), s.NoShrink(true))
		ui.Spacer()
		ui.Text(v).TooltipTruncated().Style(s.SingleLine(true), s.MinWidth(0), s.FontSize(fsMeta), s.TextColor(tok.Text))
	})
}

func findNearestWallColor(r, g, b uint8) int {
	bestIdx := 0
	var bestDist float32 = 999999
	for i, sw := range ColorWall {
		dr := float32(r) - float32(sw.R)
		dg := float32(g) - float32(sw.G)
		db := float32(b) - float32(sw.B)
		d := dr*dr + dg*dg + db*db
		if d < bestDist {
			bestDist = d
			bestIdx = i
		}
	}
	return bestIdx
}
