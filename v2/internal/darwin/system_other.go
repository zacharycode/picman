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
func RecognizeTextForIndex(string) (string, error)       { return "", errors.ErrUnsupported }
func BackgroundWorkPaused() string                       { return "" }
func LowerCurrentThreadQoS()                             {}
func RevealInFinder(string) error                        { return errors.ErrUnsupported }
func OpenQuickLook(string) error                         { return errors.ErrUnsupported }
func CopyImageToClipboard(string) error                  { return errors.ErrUnsupported }
func ReadClipboardImage() ([]byte, string, bool)         { return nil, "", false }
func SystemMemoryBytes() int64                           { return 16 * 1024 * 1024 * 1024 }
func EncodeImage(*image.RGBA, string, string, int) error { return errors.ErrUnsupported }
func ReadOrientation(string) (int, error)                { return 1, errors.ErrUnsupported }
func WriteOrientationLossless(string, string, int) error { return errors.ErrUnsupported }
func TranscodeWithMetadata(string, string, string, int, int) (int, int, error) {
	return 0, 0, errors.ErrUnsupported
}
func EncodeImageWithMetadata(*image.RGBA, string, string, int, string) error {
	return errors.ErrUnsupported
}

func DecodeJPEGFileFast(string, int) (*image.RGBA, error) { return nil, errors.ErrUnsupported }
func FastJPEGAvailable() bool                             { return false }
