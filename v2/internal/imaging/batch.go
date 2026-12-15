package imaging

import (
	"fmt"
	"github.com/HugoSmits86/nativewebp"
	"image"
	"math"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/image/draw"
	"picman/internal/darwin"
	"picman/internal/protocol"
)

type ResizeMode string

const (
	ResizeNone    ResizeMode = "none"
	ResizeMaxEdge ResizeMode = "maxEdge"
	ResizePercent ResizeMode = "percent"
)

type BatchOptions struct {
	ResizeMode ResizeMode
	MaxEdge    int
	Percent    int
	Quality    int // 30..100 (for JPEG)
}

func CanModifyKind(k protocol.AssetKind) bool {
	return k == protocol.KindPNG || k == protocol.KindJPG || k == protocol.KindWebP || k == protocol.KindHEIC
}

// RotateRGBA rotates an RGBA image clockwise by quarterTurns (1=90°, 2=180°, 3=270°).
func RotateRGBA(src *image.RGBA, quarterTurns int) *image.RGBA {
	turns := ((quarterTurns % 4) + 4) % 4
	if turns == 0 {
		return src
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	switch turns {
	case 1: // 90 deg CW
		dst := image.NewRGBA(image.Rect(0, 0, h, w))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				so := y*src.Stride + x*4
				do := x*dst.Stride + (h-1-y)*4
				copy(dst.Pix[do:do+4], src.Pix[so:so+4])
			}
		}
		return dst
	case 2: // 180 deg
		dst := image.NewRGBA(image.Rect(0, 0, w, h))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				so := y*src.Stride + x*4
				do := (h-1-y)*dst.Stride + (w-1-x)*4
				copy(dst.Pix[do:do+4], src.Pix[so:so+4])
			}
		}
		return dst
	default: // 270 deg CW (90 CCW)
		dst := image.NewRGBA(image.Rect(0, 0, h, w))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				so := y*src.Stride + x*4
				do := (w-1-x)*dst.Stride + y*4
				copy(dst.Pix[do:do+4], src.Pix[so:so+4])
			}
		}
		return dst
	}
}

func saveEncodedAtomically(path string, img *image.RGBA, quality int) error {
	if quality < 30 {
		quality = 30
	}
	if quality > 100 {
		quality = 100
	}
	ext := strings.ToLower(filepath.Ext(path))
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".picman-img-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Close(); err != nil {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("仅允许编辑普通图片文件")
	}
	switch ext {
	case ".webp":
		f, er := os.OpenFile(tmpName, os.O_WRONLY|os.O_TRUNC, 0600)
		if er != nil {
			return er
		}
		err = nativewebp.Encode(f, img, nil)
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
	case ".jpg", ".jpeg", ".heic", ".heif", ".png":
		err = darwin.EncodeImage(img, tmpName, ext, quality)
	default:
		return fmt.Errorf("不支持原格式写回 %s", ext)
	}
	if err != nil {
		return err
	}
	w, h, err := darwin.ProbeDimensions(tmpName)
	if err != nil {
		return err
	}
	if w != img.Bounds().Dx() || h != img.Bounds().Dy() {
		return fmt.Errorf("编码后图片尺寸异常")
	}
	if err = os.Chmod(tmpName, info.Mode().Perm()); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

// RotateFile rotates an image file in place by quarterTurns * 90° clockwise.
func RotateFile(path string, quarterTurns int) (int, int, error) {
	img, err := darwin.DecodeFull(path)
	if err != nil {
		return 0, 0, err
	}
	rot := RotateRGBA(img, quarterTurns)
	if err := saveEncodedAtomically(path, rot, 92); err != nil {
		return 0, 0, err
	}
	return rot.Bounds().Dx(), rot.Bounds().Dy(), nil
}

// ProcessFile resizes and/or compresses an image file in place according to BatchOptions.
func ProcessFile(path string, opts BatchOptions) (int, int, error) {
	src, err := darwin.DecodeFull(path)
	if err != nil {
		return 0, 0, err
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	targetW, targetH := w, h

	switch opts.ResizeMode {
	case ResizeMaxEdge:
		if opts.MaxEdge >= 32 && max(w, h) > opts.MaxEdge {
			scale := float64(opts.MaxEdge) / float64(max(w, h))
			targetW = max(1, int(math.Round(float64(w)*scale)))
			targetH = max(1, int(math.Round(float64(h)*scale)))
		}
	case ResizePercent:
		if opts.Percent >= 5 && opts.Percent < 100 {
			scale := float64(opts.Percent) / 100.0
			targetW = max(1, int(math.Round(float64(w)*scale)))
			targetH = max(1, int(math.Round(float64(h)*scale)))
		}
	}

	out := src
	if targetW != w || targetH != h {
		dst := image.NewRGBA(image.Rect(0, 0, targetW, targetH))
		draw.CatmullRom.Scale(dst, dst.Bounds(), src, b, draw.Over, nil)
		out = dst
	}

	quality := opts.Quality
	if quality == 0 {
		quality = 82
	}
	if err := saveEncodedAtomically(path, out, quality); err != nil {
		return 0, 0, fmt.Errorf("save %s: %w", filepath.Base(path), err)
	}
	return targetW, targetH, nil
}
