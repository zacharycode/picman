//go:build !darwin

package darwin

import (
	"errors"
	"time"
)

func ReadClipboardFiles() []string { return nil }
func ClipboardTypes() []string     { return nil }
func ClipboardHasPromises() bool   { return false }
func ReceiveClipboardPromises(string, time.Duration) ([]string, error) {
	return nil, errors.ErrUnsupported
}
