package uiapp

import (
	"encoding/json"
	"fmt"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/updater"
	"io"
	"net/http"
	"picman"
	"strconv"
	"strings"
	"time"
)

const releasePage = "https://github.com/zacharycode/picman/releases"

// Version is the app's version, from VERSION at the module root.
var Version = picman.Version

func checkRelease(endpoint string) (string, error) {
	client := http.Client{Timeout: 12 * time.Second}
	r, err := client.Get(endpoint)
	if err != nil {
		return "", err
	}
	defer r.Body.Close()
	if r.StatusCode != 200 {
		return "", fmt.Errorf("HTTP %d", r.StatusCode)
	}
	var info struct {
		Tag string `json:"tag_name"`
	}
	if err = json.NewDecoder(io.LimitReader(r.Body, 1024*1024)).Decode(&info); err != nil {
		return "", err
	}
	version := strings.TrimPrefix(info.Tag, "v")
	core, _, _ := strings.Cut(version, "-")
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return "", fmt.Errorf("版本号无效")
	}
	current := strings.Split(Version, ".")
	for i, p := range parts {
		n, e := strconv.Atoi(p)
		if e != nil || n < 0 {
			return "", fmt.Errorf("版本号无效")
		}
		old, _ := strconv.Atoi(current[i])
		if n > old {
			return "发现更新 " + version + "，请在发布页面确认 MyGo 安装包。", nil
		}
		if n < old {
			break
		}
	}
	return "当前版本 " + Version + "，暂无更高的正式版本。", nil
}
func (a *AppState) CheckUpdates() {
	if mygo.Updater.Enabled() {
		updater.CheckForUpdates()
		return
	}
	if a.updateBusy.Peek() || a.ctx == nil {
		return
	}
	a.updateBusy.Set(true)
	a.updateMessage.Set("正在检查更新…")
	ctx := a.ctx
	go func() {
		msg, err := checkRelease("https://api.github.com/repos/zacharycode/picman/releases/latest")
		if err != nil {
			msg = "检查更新失败，" + err.Error()
		}
		ctx.Post(func() { a.updateBusy.Set(false); a.updateMessage.Set(msg) })
	}()
}
