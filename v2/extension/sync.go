package extension

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
)

// Sync keeps dir/chrome the bundled extension: the browser loads that
// folder once, and after an app update a reload in chrome://extensions picks
// up the new version. It writes only when the bundle changed, and reports
// whether it did.
func Sync(dir string) (string, bool, error) {
	dest := filepath.Join(dir, "chrome")
	stampFile := filepath.Join(dir, ".chrome-stamp")
	want := stamp()
	if b, err := os.ReadFile(stampFile); err == nil && string(b) == want {
		if _, err := os.Stat(filepath.Join(dest, "manifest.json")); err == nil {
			return dest, false, nil
		}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return dest, false, err
	}
	if _, err := WriteChrome(dir); err != nil {
		return dest, false, err
	}
	return dest, true, os.WriteFile(stampFile, []byte(want), 0o644)
}

// stamp is a hash of every bundled file, names and contents.
func stamp() string {
	h := sha256.New()
	_ = fs.WalkDir(files, "chrome", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := files.ReadFile(p)
		if err != nil {
			return err
		}
		h.Write([]byte(p))
		h.Write([]byte{0})
		h.Write(b)
		return nil
	})
	return hex.EncodeToString(h.Sum(nil))
}
