package protocol

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
)

const AppIdentifier = "app.picman.desktop"

// AppSettings stores device-local UI preferences in Application Support/app.picman.desktop/settings.json,
// remaining 100% compatible with Picman v0.1.96's native settings JSON.
type AppSettings struct {
	CloudOCR            bool                       `json:"cloudOcr,omitempty"`
	TextIndexEnabled    *bool                      `json:"textIndexEnabled,omitempty"`
	FolderPaneHeight    float64                    `json:"folderPaneHeight,omitempty"`
	DeleteShortcut      string                     `json:"deleteShortcut,omitempty"`
	SelectionKeyAxis    string                     `json:"selectionKeyAxis,omitempty"`
	OCRLanguage         string                     `json:"ocrLanguage,omitempty"`
	OCRAPIKey           string                     `json:"ocrApiKey,omitempty"`
	Version             int                        `json:"version"`
	ActiveFolder        string                     `json:"activeFolder,omitempty"`
	ActiveTag           string                     `json:"activeTag,omitempty"`
	CacheLimitGB        float64                    `json:"cacheLimitGb,omitempty"`
	CollectorEnabled    *bool                      `json:"collectorEnabled,omitempty"`
	InspectorVisible    *bool                      `json:"inspectorVisible,omitempty"`
	LastCollectFolder   string                     `json:"lastCollectFolder,omitempty"`
	LastLibraryRootPath string                     `json:"lastLibraryRootPath,omitempty"`
	RecentLibraries     []string                   `json:"recentLibraries,omitempty"`
	ScrollPositions     map[string]float64         `json:"scrollPositions,omitempty"`
	ShowCaptions        *bool                      `json:"showCaptions,omitempty"`
	SidebarWidth        float64                    `json:"sidebarWidth,omitempty"`
	SortDir             string                     `json:"sortDir,omitempty"`
	SortField           string                     `json:"sortField,omitempty"`
	ThemePref           string                     `json:"themePref,omitempty"`
	ThumbSize           float64                    `json:"thumbSize,omitempty"`
	ThumbnailQuality    string                     `json:"thumbnailQuality,omitempty"`
	ViewMode            string                     `json:"viewMode,omitempty"`
	FolderViews         map[string]string          `json:"folderViews,omitempty"` // the view of each folder shown in one other than ViewMode
	WebCollectFolder    string                     `json:"webCollectFolder,omitempty"`
	WebCollectChosen    bool                       `json:"webCollectChosen,omitempty"` // the user picked WebCollectFolder (it was once a default)
	ScreenRecording     *ScreenRecordingPrefs      `json:"screenRecording,omitempty"`
	ExternalFolders     []ExternalFolder           `json:"externalFolders,omitempty"`
	Extra               map[string]json.RawMessage `json:"-"`
}

// ExternalFolder is a folder outside any library (Downloads and the like)
// shown at the top of the sidebar to browse and tidy. Its order is the
// order among the library's folders: see After.
type ExternalFolder struct {
	Name  string `json:"name"`
	Path  string `json:"path"`
	After string `json:"after,omitempty"` // shown after this library folder; "" = above all
}

// ScreenRecordingPrefs are the screen recorder's settings. Zero values mean
// the defaults: standard quality, native resolution, 30 fps, HEVC, cursor
// shown, no audio, saved to ~/Movies/Picman 录屏 and shown in Finder.
type ScreenRecordingPrefs struct {
	Quality     string `json:"quality,omitempty"`    // compact | standard | high
	Resolution  string `json:"resolution,omitempty"` // native | 1080 | 720
	FPS         int    `json:"fps,omitempty"`
	Codec       string `json:"codec,omitempty"` // hevc | h264
	HideCursor  bool   `json:"hideCursor,omitempty"`
	SystemAudio bool   `json:"systemAudio,omitempty"`
	Microphone  bool   `json:"microphone,omitempty"`
	Dir         string `json:"dir,omitempty"`
	NoReveal    bool   `json:"noReveal,omitempty"`
}

func DefaultAppSettings() AppSettings {
	insp := true
	coll := true
	caps := false
	return AppSettings{
		Version:           1,
		ActiveFolder:      "/",
		CacheLimitGB:      2.0,
		CollectorEnabled:  &coll,
		InspectorVisible:  &insp,
		LastCollectFolder: "/Inbox",
		ShowCaptions:      &caps,
		SidebarWidth:      218,
		FolderPaneHeight:  226,
		DeleteShortcut:    "Meta+Backspace",
		SelectionKeyAxis:  "horizontal",
		OCRLanguage:       "chs",
		SortDir:           "asc",
		SortField:         "name",
		ThemePref:         "system",
		ThumbSize:         150,
		ThumbnailQuality:  "standard",
		ViewMode:          "adaptive",
		Extra:             map[string]json.RawMessage{},
	}
}

func (s *AppSettings) UnmarshalJSON(data []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	def := DefaultAppSettings()
	*s = def
	s.Extra = make(map[string]json.RawMessage)

	for k, v := range raw {
		switch k {
		case "folderPaneHeight":
			_ = json.Unmarshal(v, &s.FolderPaneHeight)
		case "deleteShortcut":
			_ = json.Unmarshal(v, &s.DeleteShortcut)
		case "selectionKeyAxis":
			_ = json.Unmarshal(v, &s.SelectionKeyAxis)
		case "cloudOcr":
			_ = json.Unmarshal(v, &s.CloudOCR)
		case "textIndexEnabled":
			var b bool
			if json.Unmarshal(v, &b) == nil {
				s.TextIndexEnabled = &b
			}
		case "ocrLanguage":
			_ = json.Unmarshal(v, &s.OCRLanguage)
		case "ocrApiKey":
			_ = json.Unmarshal(v, &s.OCRAPIKey)
		case "version":
			_ = json.Unmarshal(v, &s.Version)
		case "activeFolder":
			_ = json.Unmarshal(v, &s.ActiveFolder)
		case "activeTag":
			_ = json.Unmarshal(v, &s.ActiveTag)
		case "cacheLimitGb":
			_ = json.Unmarshal(v, &s.CacheLimitGB)
		case "collectorEnabled":
			var b bool
			if json.Unmarshal(v, &b) == nil {
				s.CollectorEnabled = &b
			}
		case "inspectorVisible":
			var b bool
			if json.Unmarshal(v, &b) == nil {
				s.InspectorVisible = &b
			}
		case "lastCollectFolder":
			_ = json.Unmarshal(v, &s.LastCollectFolder)
		case "lastLibraryRootPath":
			_ = json.Unmarshal(v, &s.LastLibraryRootPath)
		case "recentLibraries":
			_ = json.Unmarshal(v, &s.RecentLibraries)
		case "scrollPositions":
			_ = json.Unmarshal(v, &s.ScrollPositions)
		case "showCaptions":
			var b bool
			if json.Unmarshal(v, &b) == nil {
				s.ShowCaptions = &b
			}
		case "sidebarWidth":
			_ = json.Unmarshal(v, &s.SidebarWidth)
		case "sortDir":
			_ = json.Unmarshal(v, &s.SortDir)
		case "sortField":
			_ = json.Unmarshal(v, &s.SortField)
		case "themePref":
			_ = json.Unmarshal(v, &s.ThemePref)
		case "thumbSize":
			_ = json.Unmarshal(v, &s.ThumbSize)
		case "thumbnailQuality":
			_ = json.Unmarshal(v, &s.ThumbnailQuality)
		case "viewMode":
			_ = json.Unmarshal(v, &s.ViewMode)
		case "folderViews":
			_ = json.Unmarshal(v, &s.FolderViews)
		case "webCollectFolder":
			_ = json.Unmarshal(v, &s.WebCollectFolder)
		case "webCollectChosen":
			_ = json.Unmarshal(v, &s.WebCollectChosen)
		case "externalFolders":
			_ = json.Unmarshal(v, &s.ExternalFolders)
		case "screenRecording":
			var r ScreenRecordingPrefs
			if json.Unmarshal(v, &r) == nil {
				s.ScreenRecording = &r
			}
		default:
			s.Extra[k] = v
		}
	}
	if s.Version == 0 {
		s.Version = 1
	}
	return nil
}

func (s AppSettings) MarshalJSON() ([]byte, error) {
	out := make(map[string]any, len(s.Extra)+18)
	for k, v := range s.Extra {
		out[k] = v
	}
	out["folderPaneHeight"] = s.FolderPaneHeight
	out["selectionKeyAxis"] = s.SelectionKeyAxis
	out["deleteShortcut"] = s.DeleteShortcut
	out["cloudOcr"] = s.CloudOCR
	if s.TextIndexEnabled != nil {
		out["textIndexEnabled"] = *s.TextIndexEnabled
	}
	out["ocrApiKey"] = s.OCRAPIKey
	out["ocrLanguage"] = s.OCRLanguage
	out["version"] = max(1, s.Version)
	if s.ActiveFolder != "" {
		out["activeFolder"] = s.ActiveFolder
	}
	if s.ActiveTag != "" {
		out["activeTag"] = s.ActiveTag
	}
	if s.CacheLimitGB > 0 {
		out["cacheLimitGb"] = s.CacheLimitGB
	}
	if s.CollectorEnabled != nil {
		out["collectorEnabled"] = *s.CollectorEnabled
	}
	if s.InspectorVisible != nil {
		out["inspectorVisible"] = *s.InspectorVisible
	}
	if s.LastCollectFolder != "" {
		out["lastCollectFolder"] = s.LastCollectFolder
	}
	if s.LastLibraryRootPath != "" {
		out["lastLibraryRootPath"] = s.LastLibraryRootPath
	}
	if len(s.RecentLibraries) > 0 {
		out["recentLibraries"] = s.RecentLibraries
	}
	if len(s.ScrollPositions) > 0 {
		out["scrollPositions"] = s.ScrollPositions
	}
	if s.ShowCaptions != nil {
		out["showCaptions"] = *s.ShowCaptions
	}
	if s.SidebarWidth > 0 {
		out["sidebarWidth"] = s.SidebarWidth
	}
	if s.SortDir != "" {
		out["sortDir"] = s.SortDir
	}
	if s.SortField != "" {
		out["sortField"] = s.SortField
	}
	if s.WebCollectChosen {
		out["webCollectChosen"] = true
	}
	if s.WebCollectFolder != "" {
		out["webCollectFolder"] = s.WebCollectFolder
	}
	if s.ThemePref != "" {
		out["themePref"] = s.ThemePref
	}
	if s.ThumbSize > 0 {
		out["thumbSize"] = s.ThumbSize
	}
	if s.ThumbnailQuality != "" {
		out["thumbnailQuality"] = s.ThumbnailQuality
	}
	if s.ViewMode != "" {
		out["viewMode"] = s.ViewMode
	}
	if len(s.FolderViews) > 0 {
		out["folderViews"] = s.FolderViews
	}
	if s.ScreenRecording != nil {
		out["screenRecording"] = s.ScreenRecording
	}
	if len(s.ExternalFolders) > 0 {
		out["externalFolders"] = s.ExternalFolders
	}
	return json.MarshalIndent(out, "", "  ")
}

// AppSettingsPath returns ~/Library/Application Support/app.picman.desktop/settings.json on macOS.
func AppSettingsPath() (string, error) {
	if runtime.GOOS == "darwin" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(home, "Library", "Application Support", AppIdentifier, "settings.json"), nil
	}
	cfgDir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(cfgDir, AppIdentifier, "settings.json"), nil
}

func ReadAppSettings() (AppSettings, string, error) {
	path, err := AppSettingsPath()
	if err != nil {
		return DefaultAppSettings(), "", err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return DefaultAppSettings(), path, nil
	}
	if err != nil {
		return DefaultAppSettings(), path, err
	}
	var s AppSettings
	if err := json.Unmarshal(data, &s); err != nil {
		return DefaultAppSettings(), path, err
	}
	return s, path, nil
}

func WriteAppSettings(s AppSettings) (string, error) {
	path, err := AppSettingsPath()
	if err != nil {
		return "", err
	}
	data, err := json.Marshal(s)
	if err != nil {
		return path, err
	}
	data = append(data, '\n')
	return path, atomicWriteFile(path, data, 0o600)
}
