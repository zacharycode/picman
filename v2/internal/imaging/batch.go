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
		err = darwin.EncodeImageWithMetadata(img, tmpName, ext, quality, path)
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
//
// JPEG and HEIC are rotated losslessly by rewriting only the orientation tag, so
// repeated rotation never degrades quality and EXIF/GPS/color profile stay intact.
// PNG and WebP use lossless codecs, so their pixels are rotated and re-encoded
// with the original metadata copied over.
func RotateFile(path string, quarterTurns int) (int, int, error) {
	turns := ((quarterTurns % 4) + 4) % 4
	ext := strings.ToLower(filepath.Ext(path))
	if turns == 0 {
		return darwin.ProbeDimensions(path)
	}
	switch ext {
	case ".jpg", ".jpeg", ".heic", ".heif":
		if w, h, err := rotateByOrientation(path, turns); err == nil {
			return w, h, nil
		}
		// Fall through to pixel rotation if the container refuses a lossless rewrite.
	}
	img, err := darwin.DecodeFull(path)
	if err != nil {
		return 0, 0, fmt.Errorf("读取失败：%w", err)
	}
	rot := RotateRGBA(img, turns)
	if err := saveEncodedAtomically(path, rot, 95); err != nil {
		return 0, 0, err
	}
	return rot.Bounds().Dx(), rot.Bounds().Dy(), nil
}

// RotateOrientation composes EXIF orientation o with a clockwise rotation of quarterTurns.
func RotateOrientation(o, quarterTurns int) int {
	if o < 1 || o > 8 {
		o = 1
	}
	next := map[int]int{1: 6, 6: 3, 3: 8, 8: 1, 2: 7, 7: 4, 4: 5, 5: 2}
	for range ((quarterTurns % 4) + 4) % 4 {
		o = next[o]
	}
	return o
}

func rotateByOrientation(path string, turns int) (int, int, error) {
	o, err := darwin.ReadOrientation(path)
	if err != nil {
		return 0, 0, err
	}
	return replaceAtomically(path, func(tmp string) error {
		return darwin.WriteOrientationLossless(path, tmp, RotateOrientation(o, turns))
	})
}

// replaceAtomically lets write produce a sibling temp file, validates it, keeps the
// original permissions, and renames it over path.
func replaceAtomically(path string, write func(tmp string) error) (int, int, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return 0, 0, err
	}
	if !info.Mode().IsRegular() {
		return 0, 0, fmt.Errorf("仅允许编辑普通图片文件")
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".picman-img-*"+filepath.Ext(path))
	if err != nil {
		return 0, 0, fmt.Errorf("无法在原文件夹写入临时文件：%w", err)
	}
	tmpName := tmp.Name()
	tmp.Close()
	defer os.Remove(tmpName)
	if err := write(tmpName); err != nil {
		return 0, 0, err
	}
	w, h, err := darwin.ProbeDimensions(tmpName)
	if err != nil || w <= 0 || h <= 0 {
		return 0, 0, fmt.Errorf("写入结果校验失败")
	}
	if err := os.Chmod(tmpName, info.Mode().Perm()); err != nil {
		return 0, 0, err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return 0, 0, err
	}
	return w, h, nil
}

// ProcessFile resizes and/or compresses an image file in place according to BatchOptions.
// JPEG/HEIC/PNG go through ImageIO natively so EXIF, GPS and the color profile are kept.
func ProcessFile(path string, opts BatchOptions) (int, int, error) {
	w, h, err := darwin.ProbeDimensions(path)
	if err != nil {
		return 0, 0, fmt.Errorf("读取失败：%w", err)
	}
	targetW, targetH := TargetSize(w, h, opts)
	quality := opts.Quality
	if quality == 0 {
		quality = 82
	}
	ext := strings.ToLower(filepath.Ext(path))
	if ext != ".webp" {
		rw, rh, err := replaceAtomically(path, func(tmp string) error {
			_, _, err := darwin.TranscodeWithMetadata(path, tmp, ext, max(targetW, targetH), quality)
			return err
		})
		if err != nil {
			return 0, 0, fmt.Errorf("%s：%w", filepath.Base(path), err)
		}
		return rw, rh, nil
	}
	src, err := darwin.DecodeFull(path)
	if err != nil {
		return 0, 0, err
	}
	out := src
	if targetW != w || targetH != h {
		dst := image.NewRGBA(image.Rect(0, 0, targetW, targetH))
		draw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Over, nil)
		out = dst
	}
	if err := saveEncodedAtomically(path, out, quality); err != nil {
		return 0, 0, fmt.Errorf("%s：%w", filepath.Base(path), err)
	}
	return targetW, targetH, nil
}

// TargetSize returns the output dimensions for opts applied to a w×h image.
func TargetSize(w, h int, opts BatchOptions) (int, int) {
	switch opts.ResizeMode {
	case ResizeMaxEdge:
		if opts.MaxEdge >= 32 && max(w, h) > opts.MaxEdge {
			scale := float64(opts.MaxEdge) / float64(max(w, h))
			return max(1, int(math.Round(float64(w)*scale))), max(1, int(math.Round(float64(h)*scale)))
		}
	case ResizePercent:
		if opts.Percent >= 5 && opts.Percent < 100 {
			scale := float64(opts.Percent) / 100.0
			return max(1, int(math.Round(float64(w)*scale))), max(1, int(math.Round(float64(h)*scale)))
		}
	}
	return w, h
}
