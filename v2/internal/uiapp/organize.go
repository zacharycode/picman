package uiapp

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"picman/internal/library"
	"picman/internal/protocol"
)

// ── Ratings ──────────────────────────────────────────────────────────────────

// SetRatingSelected sets a 0..5 star rating on the selection. Setting the rating
// every selected asset already has clears it, so pressing 3 twice toggles 3 stars.
func (a *AppState) SetRatingSelected(rating int) {
	if a.catalog == nil {
		return
	}
	idxs := a.SelectedCatalogIndices()
	if len(idxs) == 0 {
		return
	}
	rating = min(max(rating, 0), 5)
	if rating > 0 {
		all := true
		for _, i := range idxs {
			if int(a.catalog.Assets[i].Rating) != rating {
				all = false
				break
			}
		}
		if all {
			rating = 0
		}
	}
	n, err := a.catalog.SetRating(idxs, rating)
	if err != nil {
		a.ToastError("设置评分", err)
	}
	if n == 0 {
		return
	}
	a.RecomputeFilter()
	a.libraryRev.Update(func(v uint64) uint64 { return v + 1 })
	a.selectionRev.Update(func(v uint64) uint64 { return v + 1 })
	a.saveCatalog(a.catalog)
	if rating == 0 {
		a.statusMsg.Set(fmt.Sprintf("已清除 %d 个素材的评分", n))
	} else {
		a.statusMsg.Set(fmt.Sprintf("已为 %d 个素材评 %d 星", n, rating))
	}
}

func starsText(n int) string {
	return strings.Repeat("★", n) + strings.Repeat("☆", 5-n)
}

// renderRatingStars draws five clickable stars bound to value; click sets, click on
// the current rating clears. forSelection adds the keyboard shortcuts to the tooltip.
func (a *AppState) renderRatingStars(value func() int, set func(int), size float32, forSelection bool) {
	ui.Row().Style(s.Gap(1), s.Align(s.Center)).Children(func() {
		for i := 1; i <= 5; i++ {
			n := i
			ui.Box().
				Label(fmt.Sprintf("%d 星", n)).
				Tooltip(func() string {
					if forSelection {
						return fmt.Sprintf("%d 星（快捷键 %d，看大图时 ⌥%d；再按一次清除）", n, n, n)
					}
					return fmt.Sprintf("至少 %d 星", n)
				}()).
				Style(s.Width(size+4), s.Height(size+4), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer), s.Radius(rXS), s.Hover(s.Background(a.tokens().Hover)), hoverFade).
				OnClick(func() { set(n) }).
				Children(func() {
					ui.Text(func() string {
						if value() >= n {
							return "★"
						}
						return "☆"
					}).Style(s.FontSize(size), s.TextColor(func() s.Color {
						if value() >= n {
							return s.Hex("#F5A524")
						}
						return a.tokens().Muted
					}))
				})
		}
	})
}

// ── Smart folders ────────────────────────────────────────────────────────────

func (a *AppState) loadSmartFolders() {
	a.smartFolders = nil
	if a.catalog == nil {
		return
	}
	if settings, err := protocol.ReadLibrarySettings(a.catalog.Root); err == nil {
		a.smartFolders = settings.SmartFolders
	}
	a.smartRev.Update(func(v int) int { return v + 1 })
}

func (a *AppState) writeSmartFolders(next []protocol.SmartFolder) error {
	settings, err := protocol.ReadLibrarySettings(a.catalog.Root)
	if err != nil {
		return err
	}
	settings.SmartFolders = next
	if err := protocol.WriteLibrarySettings(a.catalog.Root, settings); err != nil {
		return err
	}
	a.smartFolders = next
	a.smartRev.Update(func(v int) int { return v + 1 })
	return nil
}

// currentFilterSmart captures the active filters as a smart folder definition.
func (a *AppState) currentFilterSmart() protocol.SmartFolder {
	sf := protocol.SmartFolder{
		Query:         strings.TrimSpace(a.searchQuery.Peek()),
		Tag:           a.activeTag.Peek(),
		Kind:          a.activeKind.Peek(),
		FavoritesOnly: a.navSection.Peek() == NavFavorites,
		UntaggedOnly:  a.navSection.Peek() == NavUntagged,
		MinRating:     a.minRating.Peek(),
	}
	if f := a.activeFolder.Peek(); f != "/" {
		sf.Folder = f
	}
	if hex := a.customColorHex.Peek(); hex != "" {
		sf.Color = hex
	} else if ci := a.colorIndex.Peek(); ci >= 0 && ci < len(ColorWall) {
		sf.Color = ColorWall[ci].Hex
	}
	if sf.Color != "" {
		sf.ColorMinShare = a.colorMinShare.Peek()
	}
	return sf
}

func smartFilterEqual(x, y protocol.SmartFolder) bool {
	x.ID, x.Name, y.ID, y.Name = "", "", "", ""
	if x.Color == "" {
		x.ColorMinShare = 0
	}
	if y.Color == "" {
		y.ColorMinShare = 0
	}
	return x == y
}

func (a *AppState) hasActiveFilter() bool {
	return !smartFilterEqual(a.currentFilterSmart(), protocol.SmartFolder{})
}

// ApplySmartFolder sets every filter from sf.
func (a *AppState) ApplySmartFolder(sf protocol.SmartFolder) {
	switch {
	case sf.FavoritesOnly:
		a.navSection.Set(NavFavorites)
	case sf.UntaggedOnly:
		a.navSection.Set(NavUntagged)
	default:
		a.navSection.Set(NavLibrary)
	}
	folder := sf.Folder
	if folder == "" {
		folder = "/"
	}
	a.activeFolder.Set(folder)
	a.activeTag.Set(sf.Tag)
	a.activeKind.Set(sf.Kind)
	a.thumbFilter.Set(ThumbFilterAll)
	a.minRating.Set(sf.MinRating)
	a.colorIndex.Set(-1)
	a.customColorHex.Set("")
	if sw, ok := parseHexSwatch(sf.Color); ok {
		if sf.ColorMinShare > 0 {
			a.colorMinShare.Set(sf.ColorMinShare)
		}
		a.customColorLab = library.RGBToOKLab(sw.R, sw.G, sw.B)
		a.customColorHex.Set(strings.ToUpper(sf.Color))
	}
	a.searchQuery.Set(sf.Query)
}

func parseHexSwatch(hex string) (protocol.ColorSwatch, bool) {
	h := strings.TrimPrefix(hex, "#")
	if len(h) != 6 {
		return protocol.ColorSwatch{}, false
	}
	v, err := strconv.ParseUint(h, 16, 32)
	if err != nil {
		return protocol.ColorSwatch{}, false
	}
	return protocol.ColorSwatch{R: uint8(v >> 16), G: uint8(v >> 8), B: uint8(v)}, true
}

func (a *AppState) isSmartFolderActive(sf protocol.SmartFolder) bool {
	return smartFilterEqual(a.currentFilterSmart(), sf)
}

// OpenSaveSmartFolder asks for a name for the current filters.
func (a *AppState) OpenSaveSmartFolder() {
	if !a.hasActiveFilter() {
		a.Toast("没有可保存的筛选条件")
		return
	}
	a.filterOpen.Set(false)
	a.smartEditID = ""
	a.modalInput.Set(a.suggestSmartName())
	a.activeModal.Set(ModalSmartFolder)
}

func (a *AppState) suggestSmartName() string {
	sf := a.currentFilterSmart()
	var parts []string
	if sf.Query != "" {
		parts = append(parts, "“"+sf.Query+"”")
	}
	if sf.Tag != "" {
		parts = append(parts, "#"+sf.Tag)
	}
	if sf.FavoritesOnly {
		parts = append(parts, "收藏")
	}
	if sf.MinRating > 0 {
		parts = append(parts, fmt.Sprintf("%d 星以上", sf.MinRating))
	}
	if sf.Kind != "" {
		parts = append(parts, strings.ToUpper(string(sf.Kind)))
	}
	if sf.Color != "" {
		parts = append(parts, sf.Color)
	}
	if len(parts) == 0 {
		return "智能文件夹"
	}
	return strings.Join(parts, " · ")
}

// CommitSmartFolder saves (or renames, when editing) a smart folder named name.
func (a *AppState) CommitSmartFolder(name string) {
	name = strings.TrimSpace(name)
	if name == "" || a.catalog == nil {
		return
	}
	next := slices.Clone(a.smartFolders)
	if a.smartEditID != "" {
		for i := range next {
			if next[i].ID == a.smartEditID {
				next[i].Name = name
			}
		}
	} else {
		sf := a.currentFilterSmart()
		sf.ID = strconv.FormatInt(time.Now().UnixNano(), 36)
		sf.Name = name
		next = append(next, sf)
	}
	if err := a.writeSmartFolders(next); err != nil {
		a.ToastError("保存智能文件夹", err)
		return
	}
	a.closeDialog()
	a.statusMsg.Set("已保存智能文件夹：" + name)
}

func (a *AppState) RenameSmartFolder(id string) {
	for _, sf := range a.smartFolders {
		if sf.ID == id {
			a.smartEditID = id
			a.modalInput.Set(sf.Name)
			a.activeModal.Set(ModalSmartFolder)
			return
		}
	}
}

func (a *AppState) DeleteSmartFolder(id string) {
	next := slices.DeleteFunc(slices.Clone(a.smartFolders), func(sf protocol.SmartFolder) bool { return sf.ID == id })
	if err := a.writeSmartFolders(next); err != nil {
		a.ToastError("删除智能文件夹", err)
	}
}

// countSmart counts the assets a smart folder matches.
func (a *AppState) countSmart(sf protocol.SmartFolder) int {
	if a.catalog == nil {
		return 0
	}
	q := library.FilterQuery{
		Folder: sf.Folder, Tag: sf.Tag, Kind: sf.Kind, FavoritesOnly: sf.FavoritesOnly,
		UntaggedOnly: sf.UntaggedOnly, MinRating: uint8(sf.MinRating), Query: sf.Query,
		Text: a.textIndex,
	}
	if sw, ok := parseHexSwatch(sf.Color); ok {
		q.HasColor = true
		q.TargetColor = library.RGBToOKLab(sw.R, sw.G, sw.B)
		q.ColorDist = 0.16
		q.ColorMinShare = float32(sf.ColorMinShare)
	}
	return len(a.catalog.Filter(q, nil))
}

// renderSmartFolders renders the sidebar's smart folder rows.
func (a *AppState) renderSmartFolders(tok PaletteTokens) {
	_ = a.smartRev.Get()
	if len(a.smartFolders) == 0 {
		return
	}
	ui.Text("智能文件夹").Style(s.FontSize(fsMeta), s.FontWeight(wSemibold), s.TextColor(tok.Muted), s.Padding(8, 8, 3, 8))
	for _, sf := range a.smartFolders {
		sf := sf
		isSel := ui.NewMemo(func() bool {
			_ = a.filterRev.Get()
			return a.isSmartFolderActive(sf)
		})
		count := a.countSmart(sf)
		a.sidebarNavRow(sf.Name, "sparkles", count, isSel, func() {
			if isSel.Peek() {
				a.ClearAllFilters()
				a.activeFolder.Set("/")
				return
			}
			a.ApplySmartFolder(sf)
		}, func(m *ui.Menu) {
			m.Item("重命名…").OnClick(func() { a.RenameSmartFolder(sf.ID) })
			m.Item("删除智能文件夹").Danger().OnClick(func() { a.DeleteSmartFolder(sf.ID) })
		})
	}
}

// sidebarNavRow is a 28px sidebar row with an icon, label and count.
func (a *AppState) sidebarNavRow(label, icon string, count int, isSel *ui.Memo[bool], onClick func(), menu func(m *ui.Menu)) {
	tok := a.tokens()
	row := ui.Row().
		Label(label).
		Tooltip(label).
		Style(
			s.Width(s.Fill), s.Height(28), s.Padding(0, 8), s.Radius(rSM), s.Align(s.Center), s.Gap(8),
			s.Cursor(s.CursorPointer), s.Hover(s.Background(tok.Hover)), hoverFade,
		).
		Style(s.Background(func() s.Color {
			if isSel.Get() {
				return tok.HoverStrong
			}
			return s.Color{}
		})).
		OnClick(onClick)
	if menu != nil {
		row.ContextMenu(menu)
	}
	row.Children(func() {
		ic := ui.Box().Style(s.Width(13), s.Height(13), s.NoShrink(true)).Draw(func(p *ui.Painter, r ui.Rect) {
			col := tok.Text2
			if isSel.Peek() {
				col = tok.TextStrong
			}
			if i := icons[icon]; i != nil {
				p.Icon(i, r, col)
			}
		})
		ui.Effect(func() { _ = isSel.Get(); ic.Repaint() })
		ui.Text(label).Style(s.FontSize(fsBody), s.FontWeight(func() s.Weight {
			if isSel.Get() {
				return wMedium
			}
			return wRegular
		}), s.TextColor(func() s.Color {
			if isSel.Get() {
				return tok.TextStrong
			}
			return tok.Text2
		}), s.Grow(1), s.SingleLine(true))
		if count > 0 {
			ui.Text(fmt.Sprintf("%d", count)).Style(s.FontSize(fsMeta), s.TextColor(tok.Muted))
		}
	})
}

func (a *AppState) renderSmartFolderModal() {
	a.modalCard(380, func() {
		title := "保存为智能文件夹"
		if a.smartEditID != "" {
			title = "重命名智能文件夹"
		}
		ui.Text(title).Style(s.FontSize(fsTitle), s.FontWeight(wSemibold))
		if a.smartEditID == "" {
			hint("保存当前的搜索、标签、类型、评分和颜色筛选。智能文件夹保存在资源库中，随资源库一起同步。")
		}
		ui.TextInput(a.modalInput).Placeholder("名称").
			OnSubmit(func() { a.CommitSmartFolder(a.modalInput.Peek()) }).
			AutoFocus().Style(s.Width(s.Fill))
		line(func() {
			ui.Spacer()
			a.action("取消", "", a.closeDialog)
			ui.PrimaryButton("保存").Disabled(func() bool { return strings.TrimSpace(a.modalInput.Get()) == "" }).
				OnClick(func() { a.CommitSmartFolder(a.modalInput.Peek()) })
		})
	})
}
