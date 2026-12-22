package main

import (
	"log"
	"os"
	"picman/internal/imaging"
	"runtime/debug"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/updater"

	"github.com/egoist/mygo/ui"

	"picman/internal/uiapp"
)

// parseLibraryArg safely extracts -library=... while ignoring macOS LaunchServices
// system arguments (such as -psn_0_*, -AppleLanguages, etc.) that make flag.Parse exit.
func parseLibraryArg(args []string) string {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if v, ok := strings.CutPrefix(arg, "-library="); ok {
			return v
		}
		if v, ok := strings.CutPrefix(arg, "--library="); ok {
			return v
		}
		if (arg == "-library" || arg == "--library") && i+1 < len(args) {
			return args[i+1]
		}
	}
	return ""
}

func main() {
	setupLog()
	// Keep Go heap RSS lean on Apple Silicon Unified Memory without GC thrashing.
	// Decoded thumbnail textures keep a CPU copy in the Go heap, so the soft
	// limit follows the texture budget plus headroom for the catalog and decode
	// buffers; a fixed limit below that would make the GC run continuously while
	// scrolling. Measured: with this limit GC stays under 0.1% CPU while
	// scrolling a 1,500-image library.
	debug.SetGCPercent(50)
	debug.SetMemoryLimit(imaging.RecommendedTextureBudget() + 64<<20)

	libPath := parseLibraryArg(os.Args[1:])

	mygo.App.SetVersion(uiapp.Version)
	mygo.Use(updater.Plugin)
	state := uiapp.NewAppState(libPath)
	defer state.Close()

	mygo.App.WhenReady(func() {
		win := mygo.NewWindow(mygo.WindowOptions{
			Title:                "Picman",
			Width:                1280,
			Height:               820,
			MinWidth:             1080,
			MinHeight:            640,
			TitleBarStyle:        mygo.TitleBarHidden,
			TrafficLightPosition: &mygo.Point{X: 14, Y: 16},
			TitleBarHeight:       uiapp.TopBarHeight,
			Content:              ui.View(state.View),
		})
		state.AttachWindow(win)
		state.StartInReadyApp()

		win.SetMenu(mygo.NewMenu([]*mygo.MenuItem{
			{
				Label: "Picman",
				Submenu: []*mygo.MenuItem{
					{Role: mygo.RoleAbout},
					{Label: "检查更新…", Click: func(*mygo.MenuItem, *mygo.Window) { state.OpenSettings(); state.CheckUpdates() }},
					mygo.Separator(),
					{
						Label:       "偏好设置…",
						Accelerator: "CmdOrCtrl+,",
						Click: func(*mygo.MenuItem, *mygo.Window) {
							state.OpenSettings()
						},
					},
					mygo.Separator(),
					{Role: mygo.RoleHide},
					{Role: mygo.RoleHideOthers},
					{Role: mygo.RoleUnhide},
					mygo.Separator(),
					{Role: mygo.RoleQuit},
				},
			},
			{
				Label: "文件",
				Submenu: []*mygo.MenuItem{
					{
						Label:       "打开资源库…",
						Accelerator: "CmdOrCtrl+O",
						Click: func(*mygo.MenuItem, *mygo.Window) {
							state.PickAndOpenLibrary()
						},
					},
					{
						Label:       "刷新资源库",
						Accelerator: "CmdOrCtrl+R",
						Click: func(*mygo.MenuItem, *mygo.Window) {
							state.RescanCurrentLibrary()
						},
					},
					mygo.Separator(),
					{
						Label:       "粘贴剪贴板图片到收件箱",
						Accelerator: "CmdOrCtrl+V",
						Click: func(*mygo.MenuItem, *mygo.Window) {
							state.PasteFromClipboard()
						},
					},
					mygo.Separator(),
					{Role: mygo.RoleClose},
				},
			},
			{
				Label: "编辑",
				Submenu: []*mygo.MenuItem{
					{Role: mygo.RoleUndo},
					{Role: mygo.RoleRedo},
					mygo.Separator(),
					{Role: mygo.RoleCut},
					{Role: mygo.RoleCopy},
					{Role: mygo.RolePaste},
					{Role: mygo.RoleSelectAll},
				},
			},
			{
				Label: "视图",
				Submenu: []*mygo.MenuItem{
					{
						Label:       "自适应网格",
						Accelerator: "CmdOrCtrl+1",
						Click: func(*mygo.MenuItem, *mygo.Window) {
							state.SetViewMode(uiapp.ViewAdaptive)
						},
					},
					{
						Label:       "瀑布流",
						Accelerator: "CmdOrCtrl+2",
						Click: func(*mygo.MenuItem, *mygo.Window) {
							state.SetViewMode(uiapp.ViewMasonry)
						},
					},
					{
						Label:       "列表视图",
						Accelerator: "CmdOrCtrl+3",
						Click: func(*mygo.MenuItem, *mygo.Window) {
							state.SetViewMode(uiapp.ViewList)
						},
					},
					mygo.Separator(),
					{
						Label:       "切换检查器",
						Accelerator: "CmdOrCtrl+I",
						Click: func(*mygo.MenuItem, *mygo.Window) {
							state.ToggleInspector()
						},
					},
					{Role: mygo.RoleToggleFullScreen},
				},
			},
			{
				Label: "窗口",
				Submenu: []*mygo.MenuItem{
					{Role: mygo.RoleMinimize},
					{Role: mygo.RoleZoom},
				},
			},
		}))

		quitting := false
		mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) { quitting = true; state.FlushPrefs() })
		mygo.App.OnActivate(func(visible bool) {
			if !visible {
				win.Show()
				win.Focus()
			}
		})
		win.OnClose(func(e *mygo.CloseEvent) {
			state.FlushPrefs()
			if !quitting {
				e.PreventDefault()
				win.Hide()
			}
		})
	})

	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
