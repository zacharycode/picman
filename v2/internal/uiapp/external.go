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
}

// extDrag is the payload of an external folder row dragged to reorder.
type extDrag struct{ Path string }

// extColor marks external folders apart from library folders.
var extColor = s.Hex("#E8913A")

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
	a.setExternals(append(slices.Clone(a.externals()), protocol.ExternalFolder{Name: strings.TrimSpace(name), Path: path}), true)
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

// MoveExternalFolder puts the entry at path where the entry at target is.
func (a *AppState) MoveExternalFolder(path, target string) {
	from, to := a.externalIndex(path), a.externalIndex(target)
	if from < 0 || to < 0 || from == to {
		return
	}
	next := slices.Clone(a.externals())
	f := next[from]
	next = slices.Delete(next, from, from+1)
	next = slices.Insert(next, to, f)
	a.setExternals(next, true)
}

// StepExternalFolder moves an entry up (-1) or down (+1).
func (a *AppState) StepExternalFolder(path string, delta int) {
	i := a.externalIndex(path)
	j := i + delta
	if i < 0 || j < 0 || j >= len(a.externals()) {
		return
	}
	a.MoveExternalFolder(path, a.externals()[j].Path)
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
	}
	protocol.UseExternalMetaDir(path)
	a.externalOn = filepath.Clean(path)
	a.OpenLibrarySync(path)
	if a.catalog == nil || a.catalog.Root != a.externalOn {
		a.externalOn = ""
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
	if home == "" {
		home = a.sampleRoot()
	}
	a.OpenLibrarySync(home)
	if a.catalog != nil && folder != "" && slices.ContainsFunc(a.catalog.Folders, func(f library.FolderNode) bool { return f.Path == folder }) {
		a.activeFolder.Set(folder)
	}
	a.extNameRev.Update(func(v uint64) uint64 { return v + 1 })
}

// externalSectionHeight is the room the section takes above the library, so
// the folder pane grows by it instead of squeezing the library's rows.
func (a *AppState) externalSectionHeight() float32 {
	_ = a.extRev.Get()
	n := len(a.externals())
	if n == 0 {
		return 0
	}
	return 24 + 4 + float32(min(n, 6))*29
}

// shortPath writes the home folder as ~.
func shortPath(p string) string {
	if home, err := os.UserHomeDir(); err == nil && home != "" && strings.HasPrefix(p, home+string(filepath.Separator)) {
		return "~" + p[len(home):]
	}
	return p
}

func (a *AppState) homeLibraryName() string {
	home := a.homeLibrary
	if home == "" {
		home = a.prefs.LastLibraryRootPath
	}
	if home == "" {
		return "资源库"
	}
	return filepath.Base(home)
}

// renderExternalFolders draws the external folders section at the top of
// the sidebar's folder pane.
func (a *AppState) renderExternalFolders() {
	ui.Dynamic(func() {
		_ = a.extRev.Get()
		list := a.externals()
		if len(list) == 0 {
			return
		}
		tok := a.tokens()
		ui.Column().Style(s.Width(s.Fill), s.NoShrink(true), s.Padding(0, 8, 4, 8), s.Gap(1)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Height(24), s.Padding(0, 0, 0, 8), s.Align(s.Center)).Children(func() {
				ui.Text("外部文件夹").Style(s.FontSize(11), s.FontWeight(s.Weight(600)), s.TextColor(tok.Muted), s.Grow(1))
				a.IconBtn("Plus", "+", "添加外部文件夹…", nil, a.PickExternalFolder).Style(s.Width(20), s.Height(20), s.Radius(5))
			})
			ui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(28*6+6)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(1)).Children(func() {
					for _, f := range list {
						a.externalRow(f.Path)
					}
				})
			})
		})
	})
}

func (a *AppState) externalRow(path string) {
	tok := a.tokens()
	selected := ui.NewMemo(func() bool {
		_ = a.extNameRev.Get()
		_ = a.libraryRev.Get()
		return a.isExternal() && a.externalOn == path
	})
	dropOver := ui.NewSignal(false)
	missing := func() bool { st, err := os.Stat(path); return err != nil || !st.IsDir() }()
	ui.Row().
		Label("外部文件夹-"+filepath.Base(path)).
		Tooltip(path).
		Style(
			s.Width(s.Fill), s.Height(28), s.Padding(0, 8), s.Radius(6), s.Align(s.Center), s.Gap(8),
			s.Cursor(s.CursorPointer), s.Hover(s.Background(tok.Hover)), hoverFade,
		).
		Style(s.Background(func() s.Color {
			if dropOver.Get() {
				return tok.AccentBg
			}
			if selected.Get() {
				return tok.HoverStrong
			}
			return s.Color{}
		}), s.BorderWidth(func() float32 {
			if dropOver.Get() {
				return 1.2
			}
			return 0
		}), s.BorderColor(tok.Accent)).
		OnClick(func() { a.OpenExternalFolder(path) }).
		Drag(extDrag{Path: path}).
		OnDragOver(func(_ extDrag, over bool) { dropOver.Set(over) }).
		OnDrop(func(d extDrag, _ ui.Point) {
			dropOver.Set(false)
			a.MoveExternalFolder(d.Path, path)
		}).
		ContextMenu(func(m *ui.Menu) {
			m.Item("打开").OnClick(func() { a.OpenExternalFolder(path) })
			m.Item("在 Finder 中显示").OnClick(func() { _ = darwin.RevealInFinder(path) })
			m.Separator()
			m.Item("重命名或更换位置…").OnClick(a.openExternalSettings)
			m.Item("上移").OnClick(func() { a.StepExternalFolder(path, -1) })
			m.Item("下移").OnClick(func() { a.StepExternalFolder(path, 1) })
			m.Separator()
			m.Item("从侧栏移除（不删除文件）").OnClick(func() { a.RemoveExternalFolder(path) })
		}).
		Children(func() {
			ui.Box().Style(s.Width(14), s.Height(14), s.NoShrink(true)).Draw(func(p *ui.Painter, r ui.Rect) {
				col := extColor
				if missing {
					col = tok.Muted
				}
				p.Icon(icons["FolderOpen"], r, col)
			})
			ui.Text(func() string {
				_ = a.extNameRev.Get()
				return a.externalName(path)
			}).Style(s.FontSize(12.5), s.FontWeight(func() s.Weight {
				if selected.Get() {
					return s.Weight(500)
				}
				return s.Weight(400)
			}), s.TextColor(func() s.Color {
				if missing {
					return tok.Muted
				}
				if selected.Get() {
					return tok.TextStrong
				}
				return tok.Text2
			}), s.Grow(1), s.NoWrap(true), s.SingleLine(true))
			if missing {
				ui.Text("找不到").Style(s.FontSize(10.5), s.TextColor(tok.Muted))
			} else {
				ui.Show(selected, func() {
					ui.Text(func() string {
						_ = a.libraryRev.Get()
						if a.catalog == nil {
							return ""
						}
						return strconv.Itoa(len(a.catalog.Assets))
					}).Style(s.FontSize(11), s.TextColor(tok.Muted))
				})
			}
		})
}

func (a *AppState) openExternalSettings() {
	a.settingsTab.Set("external")
	a.activeModal.Set(ModalSettings)
}

// renderSettingsExternalTab lists the external folders: name, place, and
// actions; new ones are added here or with + in the sidebar.
func (a *AppState) renderSettingsExternalTab() {
	tok := a.tokens()
	ui.Text("外部文件夹不属于资源库，适合下载目录这类零散的图片：在侧栏顶部单独列出，点开即可浏览和整理。缓存和缩略图存放在 Picman 自己的目录里，不会写进这些文件夹。").
		Style(s.FontSize(11.5), s.TextColor(tok.Text2), s.Width(s.Fill))
	ui.Dynamic(func() {
		_ = a.extRev.Get()
		list := a.externals()
		a.settingsGroup("已添加的外部文件夹", func() {
			if len(list) == 0 {
				ui.Box().Style(s.Width(s.Fill), s.Padding(18, 14)).Children(func() {
					ui.Text("还没有外部文件夹。点下面的「添加外部文件夹…」，在 Finder 中选择一个文件夹。").Style(s.FontSize(12), s.TextColor(tok.Muted))
				})
				return
			}
			for i, f := range list {
				path := f.Path
				name := ui.NewSignal(f.Name)
				ui.Watch(name.Get, func(_, v string) { a.RenameExternalFolder(path, v) })
				ui.Row().Style(
					s.Width(s.Fill), s.MinHeight(56), s.Padding(10, 14), s.Align(s.Center), s.Gap(12),
					s.BorderWidth(0, 0, func() float32 {
						if i < len(list)-1 {
							return 1
						}
						return 0
					}(), 0), s.BorderColor(tok.Border),
				).Children(func() {
					ui.Box().Style(s.Width(18), s.Height(18), s.NoShrink(true)).Draw(func(p *ui.Painter, r ui.Rect) {
						p.Icon(icons["FolderOpen"], r, extColor)
					})
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
						ui.TextInput(name).Placeholder("名称").Label("外部文件夹名称").Style(s.Width(260), s.Height(28))
						ui.Text(shortPath(path)).Tooltip(path).Style(s.FontSize(11), s.TextColor(tok.Muted), s.SingleLine(true), s.Width(s.Fill))
					})
					ui.Button("上移").Disabled(i == 0).OnClick(func() { a.StepExternalFolder(path, -1) })
					ui.Button("下移").Disabled(i == len(list)-1).OnClick(func() { a.StepExternalFolder(path, 1) })
					ui.Button("更换…").OnClick(func() { a.RepathExternalFolder(path) })
					ui.Button("在 Finder 中显示").OnClick(func() { _ = darwin.RevealInFinder(path) })
					ui.Button("移除").OnClick(func() { a.RemoveExternalFolder(path) })
				})
			}
		})
	})
	ui.Row().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
		a.action("添加外部文件夹…", "Plus", a.PickExternalFolder).Style(s.Height(30), s.Padding(0, 14))
		ui.Spacer()
		ui.Text("也可以在侧栏拖动外部文件夹调整顺序").Style(s.FontSize(11), s.TextColor(tok.Muted))
	})
}
