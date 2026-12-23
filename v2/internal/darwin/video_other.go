//go:build !darwin

package darwin

import (
	"errors"
	"time"
)

func VideoInfo(string) (int, int, time.Duration, error) { return 0, 0, 0, errors.ErrUnsupported }
