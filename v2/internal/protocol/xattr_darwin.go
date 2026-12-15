//go:build darwin

package protocol

import "golang.org/x/sys/unix"

// MarkCacheLocal sets the Dropbox ignore extended attribute so derived cache
// files are never synced across machines.
func MarkCacheLocal(dir string) error {
	return unix.Setxattr(dir, "com.dropbox.ignored", []byte("1"), 0)
}
