package uiapp

import (
	"os"
	"path/filepath"
	"sync"

	"picman/extension"
)

// The browser plugin lives in one fixed folder that Picman keeps current:
// Chrome loads it once, and after a Picman update a reload on its extensions
// page picks up the new version.

var extensionMu sync.Mutex

// extensionDir holds the plugin folder (chrome) next to the app settings.
func (a *AppState) extensionDir() string {
	if a.settingsPath != "" {
		return filepath.Join(filepath.Dir(a.settingsPath), "BrowserExtension")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Library", "Application Support", "app.picman.desktop", "BrowserExtension")
}

// ensureExtension writes the bundled plugin into its folder when that is
// missing or older, and returns the folder.
func (a *AppState) ensureExtension() (string, error) {
	extensionMu.Lock()
	defer extensionMu.Unlock()
	dir, _, err := extension.Sync(a.extensionDir())
	return dir, err
}
