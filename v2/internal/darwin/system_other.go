//go:build !darwin

package darwin

import (
	"errors"
	"image"
)

func ProbeDimensions(string) (int, int, error)           { return 0, 0, errors.ErrUnsupported }
func DecodeThumbnail(string, int) (*image.RGBA, error)   { return nil, errors.ErrUnsupported }
func DecodeFull(string) (*image.RGBA, error)             { return nil, errors.ErrUnsupported }
func RecognizeText(string) (string, error)               { return "", errors.ErrUnsupported }
func RevealInFinder(string) error                        { return errors.ErrUnsupported }
func OpenQuickLook(string) error                         { return errors.ErrUnsupported }
func CopyImageToClipboard(string) error                  { return errors.ErrUnsupported }
func ReadClipboardImage() ([]byte, string, bool)         { return nil, "", false }
func SystemMemoryBytes() int64                           { return 16 * 1024 * 1024 * 1024 }
func EncodeImage(*image.RGBA, string, string, int) error { return errors.ErrUnsupported }
