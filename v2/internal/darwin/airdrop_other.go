//go:build !darwin

package darwin

import "errors"

func AirDropFiles(paths []string) error { return errors.ErrUnsupported }
