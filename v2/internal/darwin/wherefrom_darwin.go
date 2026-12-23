//go:build darwin

package darwin

import (
	"errors"

	"golang.org/x/sys/unix"
)

// SetWhereFroms records urls (the file's address, then its page) as where
// the file at path came from. Nothing is written when none is http(s).
func SetWhereFroms(path string, urls ...string) error {
	urls = SourceURLs(urls...)
	if len(urls) == 0 {
		return nil
	}
	return unix.Setxattr(path, whereFromsAttr, encodeStringsPlist(urls), 0)
}

// WhereFroms returns where the file at path came from, as SetWhereFroms or
// a browser recorded it; nil when nothing is.
func WhereFroms(path string) []string {
	sz, err := unix.Getxattr(path, whereFromsAttr, nil)
	if err != nil || sz <= 0 || sz > 1<<20 {
		return nil
	}
	b := make([]byte, sz)
	n, err := unix.Getxattr(path, whereFromsAttr, b)
	if err != nil {
		return nil
	}
	urls, err := decodeStringsPlist(b[:n])
	if err != nil {
		return nil
	}
	return SourceURLs(urls...)
}

// CopyWhereFroms gives dst the where-from of src, if it has one: a copy of
// the bytes alone would lose it.
func CopyWhereFroms(src, dst string) error {
	sz, err := unix.Getxattr(src, whereFromsAttr, nil)
	if err != nil || sz <= 0 {
		if errors.Is(err, unix.ENOATTR) {
			return nil
		}
		return err
	}
	b := make([]byte, sz)
	n, err := unix.Getxattr(src, whereFromsAttr, b)
	if err != nil {
		return err
	}
	return unix.Setxattr(dst, whereFromsAttr, b[:n], 0)
}
