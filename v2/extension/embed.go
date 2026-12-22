// Package extension bundles the browser extension so the app can hand it to
// the user without a separate download.
package extension

import (
	"embed"
	"io/fs"
	"os"
	"path/filepath"
)

//go:embed chrome
var files embed.FS

// WriteChrome copies the Chrome/Edge extension into dir/chrome, replacing any
// older copy, and returns that folder.
func WriteChrome(dir string) (string, error) {
	dest := filepath.Join(dir, "chrome")
	if err := os.RemoveAll(dest); err != nil {
		return "", err
	}
	err := fs.WalkDir(files, "chrome", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		out := filepath.Join(dir, filepath.FromSlash(p))
		if d.IsDir() {
			return os.MkdirAll(out, 0o755)
		}
		b, err := files.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(out, b, 0o644)
	})
	return dest, err
}
