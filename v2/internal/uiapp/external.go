package uiapp

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"picman/internal/darwin"
	"picman/internal/library"
	"picman/internal/protocol"
)

// External folders are folders outside any library (a messy Downloads
// folder) listed at the top of the sidebar to browse and tidy. Opening one
// shows it like a library; its metadata lives under Application Support, so
// nothing is written into the folder until you tag or rate an image.
type externalState struct {
	extRev      *ui.Signal[uint64] // the list changed: added, removed, moved, repathed
	extNameRev  *ui.Signal[uint64] // a name changed (kept apart so typing keeps focus)
	externalOn  string             // root of the external folder shown, or ""
	homeLibrary string             // the library to go back to
	homeFolder  string             // and the folder that was open in it
	homeCat     *library.Catalog   // that library, still listed in the sidebar
}

// extDrag is the payload of an external folder row dragged to reorder.
type extDrag struct{ Path string }

// extFolderIcon is a folder with an arrow, as for an alias in Finder: drawn
// in the same color as library folders, it tells an external one apart.
var extFolderIcon = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M2 9V5a2 2 0 0 1 2-2h3.9a2 2 0 0 1 1.69.9l.81 1.2a2 2 0 0 0 1.67.9H20a2 2 0 0 1 2 2v10a2 2 0 0 1-2 2H2"/><path d="m8 16 3-3-3-3"/><path d="M2 16v-1a2 2 0 0 1 2-2h6"/></svg>`))

func (a *AppState) initExternal() {
	a.externalState = externalState{extRev: ui.NewSignal[uint64](0), extNameRev: ui.NewSignal[uint64](0)}
	for _, f := range a.prefs.ExternalFolders {
		protocol.UseExternalMetaDir(f.Path)
	}
}

// externals is the configured list; read it on the UI thread.
func (a *AppState) externals() []protocol.ExternalFolder { return a.prefs.ExternalFolders }

func (a *AppState) setExternals(next []protocol.ExternalFolder, structural bool) {
	a.prefsMu.Lock()
	a.prefs.ExternalFolders = next
	a.prefsMu.Unlock()
	a.ScheduleSavePrefs()
	if structural {
		a.extRev.Update(func(v uint64) uint64 { return v + 1 })
	}
	a.extNameRev.Update(func(v uint64) uint64 { return v + 1 })
}

// libCat is the library's catalog: the one shown, or while an external
// folder is shown, the library open before it.
func (a *AppState) libCat() *library.Catalog {
	if a.isExternal() && a.homeCat != nil {
		return a.homeCat
	}
	return a.catalog
}

// leaveExternal goes back to the library before a library row acts.
func (a *AppState) leaveExternal() {
	if a.isExternal() {
		a.ReturnToLibrary()
	}
}

// isExternal reports whether the catalog shown is an external folder.
func (a *AppState) isExternal() bool {
	return a.externalOn != "" && a.catalog != nil && a.catalog.Root == a.externalOn
}

func (a *AppState) externalIndex(path string) int {
	return slices.IndexFunc(a.externals(), func(f protocol.ExternalFolder) bool { return f.Path == path })
}

func (a *AppState) externalName(path string) string {
	if i := a.externalIndex(path); i >= 0 {
		return a.externals()[i].Name
	}
	return filepath.Base(path)
}

// pickFolder asks for a folder in Finder and runs fn with it on the UI thread.
func (a *AppState) pickFolder(title, button string, fn func(string)) {
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent:      a.window,
			Title:       title,
			ButtonLabel: button,
			Directory:   true,
		})
		if err != nil || len(paths) == 0 || a.ctx == nil {
			return
		}
		a.ctx.Post(func() { fn(filepath.Clean(paths[0])) })
	}()
}

// PickExternalFolder adds a folder chosen in Finder.
func (a *AppState) PickExternalFolder() {
	a.pickFolder("选择要添加的外部文件夹", "添加", func(p string) { a.AddExternalFolder(p, "") })
}

// AddExternalFolder adds path to the end of the list, named name or after
// the folder.
func (a *AppState) AddExternalFolder(path, name string) bool {
	path = filepath.Clean(path)
	if st, err := os.Stat(path); err != nil || !st.IsDir() {
		a.Toast("无法添加：文件夹不存在")
		return false
	}
	if a.externalIndex(path) >= 0 {
		a.Toast("这个外部文件夹已经添加过了")
		return false
	}
	if a.catalog != nil && !a.isExternal() && !a.isSample() && path == filepath.Clean(a.catalog.Root) {
		a.Toast("无法添加：这是当前的资源库")
		return false
	}
	if strings.TrimSpace(name) == "" {
		name = filepath.Base(path)
	}
	protocol.UseExternalMetaDir(path)
	// New ones go first, above every folder; drag them where they belong.
	a.setExternals(slices.Insert(slices.Clone(a.externals()), 0, protocol.ExternalFolder{Name: strings.TrimSpace(name), Path: path}), true)
	a.statusMsg.Set("已添加外部文件夹：" + name)
	return true
}

func (a *AppState) RenameExternalFolder(path, name string) {
	i := a.externalIndex(path)
	name = strings.TrimSpace(name)
	if i < 0 || name == "" || a.externals()[i].Name == name {
		return
	}
	next := slices.Clone(a.externals())
	next[i].Name = name
	a.setExternals(next, false)
}

// RepathExternalFolder points an entry at another folder chosen in Finder.
func (a *AppState) RepathExternalFolder(path string) {
	a.pickFolder("选择新的文件夹位置", "选择", func(p string) {
		i := a.externalIndex(path)
		if i < 0 || p == path {
			return
		}
		if a.externalIndex(p) >= 0 {
			a.Toast("这个外部文件夹已经添加过了")
			return
		}
		protocol.UseExternalMetaDir(p)
		next := slices.Clone(a.externals())
		if next[i].Name == filepath.Base(path) {
			next[i].Name = filepath.Base(p)
		}
		next[i].Path = p
		wasOpen := a.isExternal() && a.externalOn == path
		a.setExternals(next, true)
		if wasOpen {
			a.OpenExternalFolder(p)
		}
	})
}

// RemoveExternalFolder takes it off the list; the folder is not touched.
func (a *AppState) RemoveExternalFolder(path string) {
	i := a.externalIndex(path)
	if i < 0 {
		return
	}
	if a.isExternal() && a.externalOn == path {
		a.ReturnToLibrary()
	}
	a.setExternals(slices.Delete(slices.Clone(a.externals()), i, i+1), true)
}

// OpenExternalFolder shows the folder in the gallery. The library open
// before it is remembered, and is still the one opened at the next launch.
func (a *AppState) OpenExternalFolder(path string) {
	if a.batchRunning.Peek() {
		return
	}
	if st, err := os.Stat(path); err != nil || !st.IsDir() {
		a.Toast("无法打开外部文件夹：找不到 " + path + "，可在设置中更换位置")
		return
	}
	if a.isExternal() && a.externalOn == path {
		a.navSection.Set(NavLibrary)
		a.activeFolder.Set("/")
		return
	}
	if a.catalog != nil && !a.isExternal() {
		a.homeLibrary = a.catalog.Root
		a.homeFolder = a.activeFolder.Peek()
		a.homeCat = a.catalog
	}
	protocol.UseExternalMetaDir(path)
	a.externalOn = filepath.Clean(path)
	a.OpenLibrarySync(path)
	if a.catalog == nil || a.catalog.Root != a.externalOn {
		a.externalOn = ""
		a.homeCat = nil
	}
	a.extNameRev.Update(func(v uint64) uint64 { return v + 1 })
}

// ReturnToLibrary leaves an external folder for the library open before.
func (a *AppState) ReturnToLibrary() {
	if !a.isExternal() {
		return
	}
	home, folder := a.homeLibrary, a.homeFolder
	if home == "" {
		home = a.prefs.LastLibraryRootPath
	}
	a.externalOn = ""
	a.homeCat = nil
	if home == "" {
		home = a.sampleRoot()
	}
	a.OpenLibrarySync(home)
	if a.catalog != nil && folder != "" && slices.ContainsFunc(a.catalog.Folders, func(f library.FolderNode) bool { return f.Path == folder }) {
		a.activeFolder.Set(folder)
	}
	a.extNameRev.Update(func(v uint64) uint64 { return v + 1 })
}

// shortPath writes the home folder as ~.
func shortPath(p string) string {
	if home, err := os.UserHomeDir(); err == nil && home != "" && strings.HasPrefix(p, home+string(filepath.Separator)) {
		return "~" + p[len(home):]
	}
	return p
}

// ── Place among the library's folders ──
//
// An external folder sits right after a library folder (its After), or
// above them all (After ""). Several after the same folder keep list order.

// externalGroups maps a library folder to the external folders after it;
// "" holds those at the top, and those whose folder is not in this library.
// While searching, every match is at the top.
func (a *AppState) externalGroups(cat *library.Catalog, q string) map[string][]string {
	out := map[string][]string{}
	in := map[string]bool{}
	if cat != nil {
		for _, f := range cat.Folders {
			in[f.Path] = true
		}
	}
	for _, f := range a.externals() {
		if q != "" {
			if strings.Contains(strings.ToLower(f.Name+" "+f.Path), q) {
				out[""] = append(out[""], f.Path)
			}
			continue
		}
		after := f.After
		if after == "/" || !in[after] {
			after = ""
		}
		out[after] = append(out[after], f.Path)
	}
	return out
}

// libraryFolderBefore is the library folder shown right above fp, or "".
func libraryFolderBefore(cat *library.Catalog, fp string) string {
	prev := ""
	for _, f := range cat.Folders {
		if f.Path == "/" {
			continue
		}
		if f.Path == fp {
			return prev
		}
		prev = f.Path
	}
	return prev
}

// placeExternal moves the entry at path to just before the entry at before
// (or to the end), after the library folder after.
func (a *AppState) placeExternal(path, after, before string) {
	i := a.externalIndex(path)
	if i < 0 || path == before {
		return
	}
	next := slices.Clone(a.externals())
	f := next[i]
	f.After = after
	next = slices.Delete(next, i, i+1)
	if j := slices.IndexFunc(next, func(e protocol.ExternalFolder) bool { return e.Path == before }); j >= 0 {
		next = slices.Insert(next, j, f)
	} else {
		next = append(next, f)
	}
	a.setExternals(next, true)
}

// dropExternalOnFolder puts an external folder where library folder fp is:
// above it.
func (a *AppState) dropExternalOnFolder(path, fp string) {
	cat := a.libCat()
	if cat == nil {
		return
	}
	a.placeExternal(path, libraryFolderBefore(cat, fp), "")
}

// dropExternalOnExternal puts an external folder where another one is.
func (a *AppState) dropExternalOnExternal(path, target string) {
	j := a.externalIndex(target)
	if j < 0 || path == target {
		return
	}
	after := a.externals()[j].After
	if cat := a.libCat(); cat != nil && after != "" && !slices.ContainsFunc(cat.Folders, func(f library.FolderNode) bool { return f.Path == after }) {
		after = ""
	}
	a.placeExternal(path, after, target)
}

// dropFolderOnExternal puts library folder src where external target is:
// src moves to right after target's folder, and target, with the external
// folders after it in its group, then follow src.
func (a *AppState) dropFolderOnExternal(src, target string) {
	cat := a.libCat()
	j := a.externalIndex(target)
	if cat == nil || j < 0 {
		return
	}
	after := a.externalGroupsAfter(cat, target)
	order := make([]string, 0, len(cat.Folders))
	for _, f := range cat.Folders {
		if f.Path != "/" && f.Path != src {
			order = append(order, f.Path)
		}
	}
	at := 0
	if after != "" {
		at = slices.Index(order, after) + 1
	}
	order = slices.Insert(order, at, src)
	if err := cat.SaveFolderOrder(order); err != nil {
		a.ToastError("保存文件夹顺序", err)
		return
	}
	// target and those after it in its group now follow src
	next := slices.Clone(a.externals())
	group := a.externalGroups(cat, "")[after]
	k := slices.Index(group, target)
	for _, p := range group[max(k, 0):] {
		if i := slices.IndexFunc(next, func(e protocol.ExternalFolder) bool { return e.Path == p }); i >= 0 {
			next[i].After = src
		}
	}
	a.setExternals(next, true)
	a.libraryRev.Update(func(v uint64) uint64 { return v + 1 })
}

// externalGroupsAfter is the library folder target is shown after.
func (a *AppState) externalGroupsAfter(cat *library.Catalog, target string) string {
	for after, g := range a.externalGroups(cat, "") {
		if slices.Contains(g, target) {
			return after
		}
	}
	return ""
}

// dropAssetsOnLibraryFolder moves images dropped on a library folder: within
// the library as before, or out of the external folder shown into it.
func (a *AppState) dropAssetsOnLibraryFolder(ids []string, fp string) {
	if !a.isExternal() {
		a.MoveAssetIDsToFolder(ids, fp)
		return
	}
	cat := a.libCat()
	if cat == nil {
		return
	}
	dir := filepath.Join(cat.Root, filepath.FromSlash(strings.TrimPrefix(fp, "/")))
	moved := 0
	var failed error
	for _, i := range a.indicesForIDs(ids) {
		src := a.catalog.Assets[i].SourcePath
		dst := uniquePath(filepath.Join(dir, filepath.Base(src)))
		if err := os.Rename(src, dst); err != nil {
			failed = err
			continue
		}
		moved++
	}
	if failed != nil {
		a.ToastError("移动到资源库", failed)
	}
	if moved > 0 {
		a.ClearSelection()
		a.RescanCurrentLibrary()
		label := fp
		if fp == "/" {
			label = cat.Name
		}
		a.statusMsg.Set(strconv.Itoa(moved) + " 张图片已移入资源库：" + label)
	}
}

// uniquePath adds " 2", " 3"… before the extension while path exists.
func uniquePath(path string) string {
	if _, err := os.Lstat(path); err != nil {
		return path
	}
	ext := filepath.Ext(path)
	base := strings.TrimSuffix(path, ext)
	for n := 2; ; n++ {
		p := base + " " + strconv.Itoa(n) + ext
		if _, err := os.Lstat(p); err != nil {
			return p
		}
	}
}

// ── Sidebar row ──

// externalRow draws an external folder among the library's folders, and
// while it is open, its subfolders under it.
func (a *AppState) externalRow(path string, cat *library.Catalog) {
	tok := a.tokens()
	open := a.isExternal() && a.externalOn == path
	selected := ui.NewMemo(func() bool {
		return open && a.navSection.Get() == NavLibrary && a.activeFolder.Get() == "/"
	})
	dropOver := ui.NewSignal(false)
	st, err := os.Stat(path)
	missing := err != nil || !st.IsDir()
	a.folderLikeRow(folderRowSpec{
		label:    "外部文件夹 " + a.externalName(path),
		tooltip:  "外部文件夹：" + shortPath(path),
		name:     func() string { _ = a.extNameRev.Get(); return a.externalName(path) },
		icon:     extFolderIcon,
		selected: selected,
		dropOver: dropOver,
		muted:    missing,
		badge: func() string {
			if missing {
				return "找不到"
			}
			if open && a.catalog != nil {
				return strconv.Itoa(len(a.catalog.Assets))
			}
			return ""
		}(),
		onClick: func() { a.OpenExternalFolder(path) },
		decorate: func(row ui.Element) ui.Element {
			return row.
				Drag(extDrag{Path: path}).
				OnDragOver(func(_ extDrag, over bool) { dropOver.Set(over) }).
				OnDrop(func(d extDrag, _ ui.Point) {
					dropOver.Set(false)
					a.dropExternalOnExternal(d.Path, path)
				}).
				OnDragOver(func(_ string, over bool) { dropOver.Set(over) }).
				OnDrop(func(src string, _ ui.Point) {
					dropOver.Set(false)
					a.dropFolderOnExternal(src, path)
				}).
				ContextMenu(func(m *ui.Menu) {
					m.Item("打开").OnClick(func() { a.OpenExternalFolder(path) })
					m.Item("在 Finder 中显示").OnClick(func() { _ = darwin.RevealInFinder(path) })
					m.Separator()
					m.Item("重命名或更换位置…").OnClick(a.openExternalSettings)
					m.Item("从列表移除（不删除文件）").OnClick(func() { a.RemoveExternalFolder(path) })
				})
		},
	})
	if !open || a.catalog == nil {
		return
	}
	for _, f := range a.catalog.Folders {
		if f.Path == "/" {
			continue
		}
		fp := f.Path
		depth := strings.Count(fp, "/")
		sel := ui.NewMemo(func() bool { return a.navSection.Get() == NavLibrary && a.activeFolder.Get() == fp })
		over := ui.NewSignal(false)
		a.folderLikeRow(folderRowSpec{
			label:    "外部子文件夹 " + f.Name,
			tooltip:  shortPath(filepath.Join(path, filepath.FromSlash(strings.TrimPrefix(fp, "/")))),
			name:     func() string { return f.Name },
			icon:     icons["folder"],
			indent:   float32(depth) * 14,
			selected: sel,
			dropOver: over,
			badge:    strconv.Itoa(f.Count),
			onClick: func() {
				a.navSection.Set(NavLibrary)
				a.activeFolder.Set(fp)
			},
			decorate: func(row ui.Element) ui.Element {
				return row.
					OnDragOver(func(_ assetDragPayload, o bool) { over.Set(o) }).
					OnDrop(func(p assetDragPayload, _ ui.Point) {
						over.Set(false)
						a.MoveAssetIDsToFolder(p.IDs, fp)
					}).
					ContextMenu(func(m *ui.Menu) {
						m.Item("在 Finder 中显示").OnClick(func() { a.RevealFolderInFinder(fp) })
					})
			},
		})
	}
	_ = tok
}

type folderRowSpec struct {
	label, tooltip string
	name           func() string
	icon           *ui.SVG
	indent         float32
	selected       *ui.Memo[bool]
	dropOver       *ui.Signal[bool]
	muted          bool
	badge          string
	onClick        func()
	decorate       func(ui.Element) ui.Element
}

// folderLikeRow draws a row the way the sidebar draws library folders.
func (a *AppState) folderLikeRow(r folderRowSpec) {
	tok := a.tokens()
	row := ui.Row().
		Label(r.label).
		Tooltip(r.tooltip).
		Style(
			s.Width(s.Fill), s.Height(28), s.Padding(0, 8, 0, 8+r.indent), s.Radius(rSM), s.Align(s.Center), s.Gap(8),
			s.Cursor(s.CursorPointer), s.Hover(s.Background(tok.Hover)), hoverFade,
		).
		Style(s.Background(func() s.Color {
			if r.dropOver.Get() {
				return tok.AccentBg
			}
			if r.selected.Get() {
				return tok.HoverStrong
			}
			return s.Color{}
		}), s.BorderWidth(func() float32 {
			if r.dropOver.Get() {
				return 1.2
			}
			return 0
		}), s.BorderColor(tok.Accent)).
		OnClick(r.onClick)
	if r.decorate != nil {
		row = r.decorate(row)
	}
	row.Children(func() {
		icon := ui.Box().Style(s.Width(13), s.Height(13), s.NoShrink(true)).Draw(func(p *ui.Painter, rc ui.Rect) {
			col := tok.Text2
			if r.muted {
				col = tok.Muted
			} else if r.selected.Peek() || r.dropOver.Peek() {
				col = tok.TextStrong
			}
			p.Icon(r.icon, rc, col)
		})
		ui.Effect(func() {
			_ = r.selected.Get()
			_ = r.dropOver.Get()
			icon.Repaint()
		})
		ui.Text(r.name).Style(s.FontSize(fsBody), s.FontWeight(func() s.Weight {
			if r.selected.Get() {
				return wMedium
			}
			return wRegular
		}), s.TextColor(func() s.Color {
			if r.muted {
				return tok.Muted
			}
			if r.selected.Get() {
				return tok.TextStrong
			}
			return tok.Text2
		}), s.Grow(1), s.SingleLine(true))
		if r.badge != "" {
			ui.Text(r.badge).Style(s.FontSize(fsMeta), s.TextColor(tok.Muted))
		}
	})
}

// ── Settings ──

func (a *AppState) openExternalSettings() {
	a.settingsTab.Set("external")
	a.activeModal.Set(ModalSettings)
}

// renderSettingsExternalTab lists the external folders: name, place, and
// what can be done with each. Their order is set by dragging in the sidebar.
func (a *AppState) renderSettingsExternalTab() {
	tok := a.tokens()
	ui.Dynamic(func() {
		_ = a.extRev.Get()
		list := a.externals()
		a.settingsGroup("外部文件夹", func() {
			if len(list) == 0 {
				ui.Column().Style(s.Width(s.Fill), s.Padding(22, 14), s.Gap(6), s.Align(s.Center)).Children(func() {
					ui.Text("还没有外部文件夹").Style(s.FontSize(fsBody), s.FontWeight(wMedium), s.TextColor(tok.TextStrong))
					ui.Text("把下载目录等资源库以外的文件夹加进来，就能在侧栏里和其他文件夹一样浏览、整理。").Style(s.FontSize(fsMeta), s.TextColor(tok.Muted))
				})
				return
			}
			for i, f := range list {
				path := f.Path
				name := ui.NewSignal(f.Name)
				ui.Watch(name.Get, func(v, _ string) { a.RenameExternalFolder(path, v) })
				st, err := os.Stat(path)
				missing := err != nil || !st.IsDir()
				bw := float32(1)
				if i == len(list)-1 {
					bw = 0
				}
				ui.Row().Style(
					s.Width(s.Fill), s.Padding(12, 14), s.Align(s.Center), s.Gap(12),
					s.BorderWidth(0, 0, bw, 0), s.BorderColor(tok.Border),
				).Children(func() {
					ui.Box().Style(s.Width(16), s.Height(16), s.NoShrink(true)).Draw(func(p *ui.Painter, r ui.Rect) {
						p.Icon(extFolderIcon, r, tok.Text2)
					})
					ui.Column().Style(s.Width(0), s.Grow(1), s.MinWidth(0), s.Gap(5)).Children(func() {
						ui.TextInput(name).Placeholder("名称").Label("外部文件夹名称").Style(s.Width(s.Fill), s.MaxWidth(320), s.Height(28))
						ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
							if missing {
								ui.Text("找不到文件夹").Style(s.FontSize(fsMeta), s.TextColor(tok.Danger), s.NoShrink(true))
							}
							ui.Text(shortPath(path)).Tooltip(path).Style(s.FontSize(fsMeta), s.TextColor(tok.Muted), s.SingleLine(true), s.Width(0), s.Grow(1), s.MinWidth(0))
						})
					})
					ui.Row().Style(s.NoShrink(true), s.Gap(6), s.Align(s.Center)).Children(func() {
						a.action("更换位置…", "", func() { a.RepathExternalFolder(path) }).Style(s.Height(28), s.Padding(0, 10))
						a.action("", "FolderOpen", func() { _ = darwin.RevealInFinder(path) }).Tooltip("在 Finder 中显示").Style(s.Width(28), s.Height(28), s.Padding(0))
						a.action("", "trash", func() { a.RemoveExternalFolder(path) }).Tooltip("从列表移除（不删除文件）").Style(s.Width(28), s.Height(28), s.Padding(0))
					})
				})
			}
		})
	})
	ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center)).Children(func() {
		a.action("添加外部文件夹…", "Plus", a.PickExternalFolder).Style(s.Height(30), s.Padding(0, 14))
		ui.Text("新添加的排在文件夹列表最上面，可在侧栏拖动调整位置").Style(s.FontSize(fsMeta), s.TextColor(tok.Muted), s.Grow(1))
	})
	ui.Text("外部文件夹不属于资源库，适合下载目录这类零散的图片。缓存和缩略图存放在 Picman 自己的目录里，不会写进这些文件夹；把图片拖到资源库的文件夹上即可移入资源库。").
		Style(s.FontSize(fsMeta), s.TextColor(tok.Muted), s.Width(s.Fill), s.Padding(0, 2))
}
