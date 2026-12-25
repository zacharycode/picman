package uiapp

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"picman/internal/imaging"
	"picman/internal/library"
)

// The 相似与重复 view lists duplicate groups back to back in the gallery. The search
// runs in the background and is redone when the library changed since the last run.

// OpenDuplicates switches to the duplicates view and starts a search if needed.
func (a *AppState) OpenDuplicates() {
	if a.catalog == nil {
		return
	}
	if a.lightbox.IsOpen() {
		a.lightbox.Close()
	}
	a.navSection.Set(NavDuplicates)
	if a.dupCatalog != a.catalog || a.dupEpoch != a.saveSeq {
		a.startDuplicateSearch()
	}
}

func (a *AppState) startDuplicateSearch() {
	if a.catalog == nil || a.dupRunning.Peek() {
		return
	}
	items := imaging.DupItemsFrom(a.catalog.Assets)
	missing := 0
	for i := range items {
		if items[i].ThumbHash == "" {
			missing++
		}
	}
	cat, epoch := a.catalog, a.saveSeq
	a.dupRunning.Set(true)
	a.dupCancel.Store(false)
	done := func(groups []imaging.DupGroup) {
		a.dupRunning.Set(false)
		if a.catalog != cat {
			return
		}
		a.dupGroups, a.dupCatalog, a.dupEpoch, a.dupMissing = groups, cat, epoch, missing
		a.dupRev.Update(func(v int) int { return v + 1 })
		if a.navSection.Peek() == NavDuplicates {
			a.RecomputeFilter()
		}
	}
	if a.ctx == nil {
		done(imaging.FindDuplicates(items, nil))
		return
	}
	go func() {
		groups := imaging.FindDuplicates(items, a.dupCancel.Load)
		a.ctx.Post(func() { done(groups) })
	}()
}

// duplicateOrder returns catalog indices of every grouped asset, group by group,
// with each group's keeper first.
func (a *AppState) duplicateOrder() []int {
	var out []int
	for _, g := range a.dupGroups {
		idxs := make([]int, 0, len(g.IDs))
		for _, id := range g.IDs {
			if i := a.catalog.FindIndexByID(id); i >= 0 {
				idxs = append(idxs, i)
			}
		}
		if len(idxs) < 2 {
			continue
		}
		k := keeperOf(a.catalog.Assets, idxs)
		out = append(out, idxs[k])
		for j, i := range idxs {
			if j != k {
				out = append(out, i)
			}
		}
	}
	return out
}

// keeperOf picks the copy to keep: most pixels, then rated/favorited/tagged, then
// the oldest file, then the shortest path.
func keeperOf(assets []library.AssetRecord, idxs []int) int {
	best := 0
	score := func(r *library.AssetRecord) (uint64, int) {
		meta := int(r.Rating) * 4
		if r.Favorite {
			meta += 2
		}
		if len(r.Tags) > 0 || r.Note != "" {
			meta++
		}
		return uint64(r.Width) * uint64(r.Height), meta
	}
	for j := 1; j < len(idxs); j++ {
		x, y := &assets[idxs[j]], &assets[idxs[best]]
		px, mx := score(x)
		py, my := score(y)
		switch {
		case px != py:
			if px > py {
				best = j
			}
		case mx != my:
			if mx > my {
				best = j
			}
		case x.ModifiedUnix != y.ModifiedUnix:
			if x.ModifiedUnix < y.ModifiedUnix {
				best = j
			}
		case len(x.RelativePath) < len(y.RelativePath):
			best = j
		}
	}
	return best
}

// SelectDuplicateExtras selects every copy except the keeper of each group, ready to
// be moved to the trash (with undo).
func (a *AppState) SelectDuplicateExtras() {
	if a.catalog == nil || a.navSection.Peek() != NavDuplicates {
		return
	}
	pos := make(map[int]int, len(a.visibleIdx))
	for vp, ci := range a.visibleIdx {
		pos[ci] = vp
	}
	clear(a.selectedSet)
	first := -1
	for _, g := range a.dupGroups {
		var idxs []int
		for _, id := range g.IDs {
			if i := a.catalog.FindIndexByID(id); i >= 0 {
				idxs = append(idxs, i)
			}
		}
		if len(idxs) < 2 {
			continue
		}
		k := keeperOf(a.catalog.Assets, idxs)
		for j, ci := range idxs {
			if j == k {
				continue
			}
			if vp, ok := pos[ci]; ok {
				a.selectedSet[vp] = true
				if first < 0 || vp < first {
					first = vp
				}
			}
		}
	}
	a.primaryVis.Set(first)
	a.selectionRev.Update(func(v uint64) uint64 { return v + 1 })
	a.statusMsg.Set(fmt.Sprintf("已选中 %d 个多余副本（每组保留分辨率最高的一张）", len(a.selectedSet)))
}

func (a *AppState) renderDuplicatesBar() {
	ui.Show(func() bool { return a.navSection.Get() == NavDuplicates }, func() {
		tok := a.tokens()
		ui.Row().Style(s.Width(s.Fill), s.NoShrink(true), s.Padding(8, 14), s.Gap(10), s.Align(s.Center),
			s.BorderWidth(0, 0, 1, 0), s.BorderColor(tok.Border)).Children(func() {
			ui.Text(func() string {
				_ = a.dupRev.Get()
				if a.dupRunning.Get() {
					return "正在比对画面与文件内容…"
				}
				exact, similar := 0, 0
				for _, g := range a.dupGroups {
					if g.Exact {
						exact++
					} else {
						similar++
					}
				}
				if exact+similar == 0 {
					msg := "没有找到重复或相似的图片"
					if a.dupMissing > 0 {
						msg += fmt.Sprintf("。另有 %d 张尚未生成缩略图，生成后才能比对画面", a.dupMissing)
					}
					return msg
				}
				parts := []string{}
				if exact > 0 {
					parts = append(parts, fmt.Sprintf("完全相同 %d 组", exact))
				}
				if similar > 0 {
					parts = append(parts, fmt.Sprintf("画面相似 %d 组", similar))
				}
				msg := "找到 " + strings.Join(parts, "，") + "。每组第一张为建议保留的版本"
				if a.dupMissing > 0 {
					msg += fmt.Sprintf("（%d 张未生成缩略图，未参与画面比对）", a.dupMissing)
				}
				return msg
			}).Style(s.FontSize(fsMeta), s.TextColor(tok.Text2), s.Grow(1), s.MinWidth(0))
			a.action("重新比对", "arrow.clockwise", a.startDuplicateSearch).Disabled(a.dupRunning)
			a.action("选中多余副本", "Copy", a.SelectDuplicateExtras).Disabled(func() bool {
				_ = a.dupRev.Get()
				return a.dupRunning.Get() || len(a.dupGroups) == 0
			})
		})
	})
}
