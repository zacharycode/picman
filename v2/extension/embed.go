// Package extension bundles the browser extension so the app can hand it to
// the user without a separate download.
package extension

import (
	"archive/zip"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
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

// Version is the bundled extension's version, from its manifest.
func Version() string {
	b, err := files.ReadFile("chrome/manifest.json")
	if err != nil {
		return ""
	}
	var m struct {
		Version string `json:"version"`
	}
	_ = json.Unmarshal(b, &m)
	return m.Version
}

// SaveZip writes the Chrome/Edge extension as a zip into dir and returns the
// file's path. It never replaces an existing file: a taken name gets a number.
func SaveZip(dir string) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	folder := "Picman-浏览器插件-" + Version()
	for n := 1; n < 1000; n++ {
		name := folder + ".zip"
		if n > 1 {
			name = fmt.Sprintf("%s %d.zip", folder, n)
		}
		out := filepath.Join(dir, name)
		f, err := os.OpenFile(out, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		err = writeZip(f, folder)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			_ = os.Remove(out)
			return "", err
		}
		return out, nil
	}
	return "", fs.ErrExist
}

// writeZip puts every file under one top folder, the one the browser loads.
func writeZip(w io.Writer, folder string) error {
	zw := zip.NewWriter(w)
	err := fs.WalkDir(files, "chrome", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := files.ReadFile(p)
		if err != nil {
			return err
		}
		fw, err := zw.Create(folder + strings.TrimPrefix(p, "chrome"))
		if err != nil {
			return err
		}
		_, err = fw.Write(b)
		return err
	})
	if err != nil {
		return err
	}
	return zw.Close()
}
