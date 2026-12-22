package imaging

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"picman/internal/darwin"
	"picman/internal/protocol"
)

// Image compression: JPEG and PNG originals are re-encoded into the smallest
// file that keeps their quality, using JPEG XL (libjxl) and WebP (libwebp).
//
//	JPEG  lossless  lossless JPEG XL transcode: about 20% smaller, and the
//	                original JPEG can be rebuilt from it byte for byte
//	      high/small JPEG XL at butteraugli distance 1.0 / 2.0, or the
//	                lossless transcode when that is smaller
//	PNG   lossless  lossless JPEG XL or lossless WebP, whichever is smaller
//	      high/small JPEG XL distance 1.0 / 2.0; a lossless result that is at
//	                most 10% larger is preferred
//
// Every result is decoded again before it is accepted (lossless results are
// compared pixel for pixel, transcodes byte for byte), and is kept only when
// it saves at least 5%. Colour profile, EXIF and XMP are carried over.

// CompressMode is the quality tier.
type CompressMode string

const (
	CompressLossless CompressMode = "lossless" // pixels (and JPEG bytes) preserved exactly
	CompressHigh     CompressMode = "high"     // visually lossless
	CompressSmall    CompressMode = "small"    // smaller files, very high quality
)

// Distance returns the butteraugli distance of a lossy tier.
func (m CompressMode) Distance() float32 {
	switch m {
	case CompressHigh:
		return 1.0
	case CompressSmall:
		return 2.0
	}
	return 0
}

// CompressOptions configures a compression.
type CompressOptions struct {
	Mode     CompressMode
	StripGPS bool // erase the GPS location from EXIF
	MaxEdge  int  // lossy tiers only: downscale so the long edge fits (0 = keep size)
	Threads  int  // encoder threads (0 = all cores)
	// Distance overrides the tier's butteraugli distance (export uses it).
	Distance float32
}

func (o CompressOptions) distance() float32 {
	if o.Distance > 0 {
		return o.Distance
	}
	return o.Mode.Distance()
}

// CompressResult is a compressed image, not yet written anywhere.
type CompressResult struct {
	Data     []byte
	Ext      string // ".jxl" or ".webp"
	Method   string
	OldBytes int64
	W, H     int // displayed size of the result
}

// SkipError explains why a file was left as it is.
type SkipError struct{ Reason string }

func (e *SkipError) Error() string { return e.Reason }

func skip(format string, args ...any) error { return &SkipError{Reason: fmt.Sprintf(format, args...)} }

// IsSkip reports whether err only means the file was left alone.
func IsSkip(err error) bool {
	var s *SkipError
	return errors.As(err, &s)
}

const (
	compressMinBytes  = 100 << 10 // smaller files gain too little
	compressMinSaving = 0.05
	jxlEffort         = 7
	webpLosslessLevel = 6 // level 9 is ~20x slower for ~1% smaller files
)

// CanCompressKind reports whether a kind is a compression candidate.
func CanCompressKind(k protocol.AssetKind) bool {
	return k == protocol.KindJPG || k == protocol.KindPNG
}

// CompressFile compresses the image at path in memory.
func CompressFile(path string, o CompressOptions) (*CompressResult, error) {
	if !darwin.CodecsAvailable() {
		return nil, darwin.ErrCodecUnavailable
	}
	if o.Threads <= 0 {
		o.Threads = runtime.NumCPU()
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(data) < compressMinBytes {
		return nil, skip("文件小于 100 KB，压缩收益很小")
	}
	res, err := compressData(path, data, o)
	if err != nil {
		return nil, err
	}
	if float64(len(res.Data)) > float64(len(data))*(1-compressMinSaving) {
		return nil, &SkipError{Reason: "已经很精简，压缩后节省不到 5%"}
	}
	return res, nil
}

func compressData(path string, data []byte, o CompressOptions) (res *CompressResult, err error) {
	switch k, _ := protocol.KindFromExt(path); k {
	case protocol.KindJPG:
		res, err = compressJPEG(data, o)
	case protocol.KindPNG:
		res, err = compressPNG(data, o)
	default:
		return nil, skip("只压缩 JPG 和 PNG，%s 已是高效格式或不适合转换", strings.ToUpper(strings.TrimPrefix(filepath.Ext(path), ".")))
	}
	if err == nil {
		res.OldBytes = int64(len(data))
	}
	return res, err
}

type candidate struct {
	data     []byte
	ext      string
	method   string
	lossless bool
}

// pick returns the smallest candidate, preferring a lossless one that is at
// most 10% larger than the best lossy one.
func pick(cs []candidate) *candidate {
	var best, bestLossless *candidate
	for i := range cs {
		c := &cs[i]
		if best == nil || len(c.data) < len(best.data) {
			best = c
		}
		if c.lossless && (bestLossless == nil || len(c.data) < len(bestLossless.data)) {
			bestLossless = c
		}
	}
	if bestLossless != nil && best != nil && float64(len(bestLossless.data)) <= float64(len(best.data))*1.10 {
		return bestLossless
	}
	return best
}

func compressJPEG(data []byte, o CompressOptions) (*CompressResult, error) {
	if isCMYKJPEG(data) {
		return nil, skip("CMYK 印刷色彩的 JPEG 不转换，以免偏色")
	}
	if o.StripGPS {
		data = bytes.Clone(data)
		if t := jpegExifInPlace(data); t != nil {
			stripExifGPS(t)
		}
	}
	px, icc, err := darwin.DecodeJPEGNative(data)
	if err != nil {
		return nil, skip("无法读取这个 JPEG：%v", err)
	}
	meta := jpegMeta(data)
	meta.ICC = icc
	orient, _ := exifOrientationTag(meta.Exif)
	w, h := orientedSize(px.Bounds().Dx(), px.Bounds().Dy(), orient)

	var cs []candidate
	resize := o.Mode != CompressLossless && o.MaxEdge > 0 && max(w, h) > o.MaxEdge
	if !resize {
		if jxl, err := darwin.TranscodeJPEGToJXL(data, jxlEffort, o.Threads); err == nil {
			back, rerr := darwin.ReconstructJPEG(jxl)
			if rerr == nil && bytes.Equal(back, data) {
				cs = append(cs, candidate{jxl, ".jxl", "JPEG 无损转码为 JPEG XL（可原样还原 JPEG）", true})
			}
		}
	}
	if o.Mode != CompressLossless {
		img := px
		if resize {
			img = darwin.ResizeNRGBA(px, o.MaxEdge)
		}
		enc, err := encodeJXLChecked(img, meta, orient, o.distance(), false, o.Threads)
		if err != nil {
			return nil, err
		}
		cs = append(cs, candidate{enc, ".jxl", fmt.Sprintf("JPEG XL 有损（距离 %.1f）", o.distance()), false})
	}
	if len(cs) == 0 {
		return nil, skip("这个 JPEG 无法无损转码")
	}
	return finish(pick(cs))
}

func compressPNG(data []byte, o CompressOptions) (*CompressResult, error) {
	meta, depth, animated := pngInfo(data)
	if animated {
		return nil, skip("动画 PNG 不转换，以免丢失动画")
	}
	if depth > 8 {
		return nil, skip("16 位 PNG 不转换，以免损失色深")
	}
	src, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, skip("无法读取这个 PNG：%v", err)
	}
	px := toNRGBA(src)
	alpha := hasAlphaN(px)
	if o.StripGPS && meta.Exif != nil {
		meta.Exif = bytes.Clone(meta.Exif)
		stripExifGPS(meta.Exif)
	}
	orient, _ := exifOrientationTag(meta.Exif)
	w, h := orientedSize(px.Bounds().Dx(), px.Bounds().Dy(), orient)

	var cs []candidate
	resize := o.Mode != CompressLossless && o.MaxEdge > 0 && max(w, h) > o.MaxEdge
	if !resize {
		enc, err := encodeJXLChecked(px, meta, orient, 0, alpha, o.Threads)
		if err != nil {
			return nil, err
		}
		cs = append(cs, candidate{enc, ".jxl", "JPEG XL 无损", true})
		// WebP stores orientation only in EXIF, which not every viewer
		// applies, so it is used only for unrotated images.
		if orient == 1 {
			if wp, err := darwin.EncodeWebP(px, darwin.WebPEncodeOptions{Lossless: true, Level: webpLosslessLevel, ICC: meta.ICC, Exif: meta.Exif, XMP: meta.XMP}); err == nil && webpLooksRight(wp, px) {
				cs = append(cs, candidate{wp, ".webp", "WebP 无损", true})
			}
		}
	}
	if o.Mode != CompressLossless {
		img := px
		if resize {
			img = darwin.ResizeNRGBA(px, o.MaxEdge)
		}
		enc, err := encodeJXLChecked(img, meta, orient, o.distance(), alpha, o.Threads)
		if err != nil {
			return nil, err
		}
		cs = append(cs, candidate{enc, ".jxl", fmt.Sprintf("JPEG XL 有损（距离 %.1f）", o.distance()), false})
	}
	return finish(pick(cs))
}

// encodeJXLChecked encodes img and decodes the result again: lossless output
// must give back the same pixels, lossy output the right size.
func encodeJXLChecked(img *image.NRGBA, meta imageMeta, orient int, distance float32, alpha bool, threads int) ([]byte, error) {
	exif := meta.Exif
	if orient != 1 {
		exif = withExifOrientation(exif, 1) // the codestream carries it now
	}
	enc, err := darwin.EncodeJXL(img, darwin.JXLEncodeOptions{
		Distance: distance, Effort: jxlEffort, Alpha: alpha, ICC: meta.ICC,
		Orientation: orient, Exif: exif, XMP: meta.XMP, Threads: threads,
	})
	if err != nil {
		return nil, err
	}
	w, h := orientedSize(img.Bounds().Dx(), img.Bounds().Dy(), orient)
	if distance == 0 {
		back, _, err := darwin.DecodeJXLNative(enc, threads)
		if err != nil {
			return nil, fmt.Errorf("校验失败：%w", err)
		}
		if orient == 1 && !bytes.Equal(back.Pix, img.Pix) {
			return nil, errors.New("校验失败：无损压缩后像素不一致")
		}
		if back.Bounds().Dx() != w || back.Bounds().Dy() != h {
			return nil, errors.New("校验失败：尺寸不一致")
		}
		return enc, nil
	}
	if gw, gh, _, err := darwin.JXLInfo(enc); err != nil || gw != w || gh != h {
		return nil, errors.New("校验失败：压缩结果无法读取")
	}
	return enc, nil
}

// webpLooksRight decodes a WebP again and checks its size.
func webpLooksRight(data []byte, img *image.NRGBA) bool {
	got, err := darwin.DecodeImageDataImageIO(data, 0)
	return err == nil && got.Bounds().Dx() == img.Bounds().Dx() && got.Bounds().Dy() == img.Bounds().Dy()
}

func finish(c *candidate) (*CompressResult, error) {
	if c == nil {
		return nil, skip("没有可用的压缩方式")
	}
	r := &CompressResult{Data: c.data, Ext: c.ext, Method: c.method}
	var err error
	if c.ext == ".jxl" {
		r.W, r.H, _, err = darwin.JXLInfo(c.data)
	} else {
		var img *image.RGBA
		if img, err = darwin.DecodeImageDataImageIO(c.data, 0); err == nil {
			r.W, r.H = img.Bounds().Dx(), img.Bounds().Dy()
		}
	}
	return r, err
}

func orientedSize(w, h, orient int) (int, int) {
	if orient >= 5 {
		return h, w
	}
	return w, h
}

// toNRGBA converts any 8-bit image to non-premultiplied RGBA without loss.
func toNRGBA(src image.Image) *image.NRGBA {
	if n, ok := src.(*image.NRGBA); ok && n.Rect.Min == (image.Point{}) && n.Stride == 4*n.Rect.Dx() {
		return n
	}
	b := src.Bounds()
	dst := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	switch s := src.(type) {
	case *image.RGBA:
		// Go decodes opaque RGB PNGs as RGBA; with alpha it uses NRGBA.
		if isOpaque(s) {
			for y := 0; y < b.Dy(); y++ {
				copy(dst.Pix[y*dst.Stride:y*dst.Stride+4*b.Dx()], s.Pix[(y)*s.Stride:(y)*s.Stride+4*b.Dx()])
			}
			return dst
		}
	}
	draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Src)
	return dst
}

func isOpaque(s *image.RGBA) bool {
	for i := 3; i < len(s.Pix); i += 4 {
		if s.Pix[i] != 255 {
			return false
		}
	}
	return true
}

func hasAlphaN(img *image.NRGBA) bool {
	for i := 3; i < len(img.Pix); i += 4 {
		if img.Pix[i] != 255 {
			return true
		}
	}
	return false
}

// WriteCompressedTemp writes a result next to the original as a hidden temp
// file (same disk, so it can be renamed into place atomically).
func WriteCompressedTemp(origPath string, r *CompressResult) (string, error) {
	f, err := os.CreateTemp(filepath.Dir(origPath), ".picman-compress-*.tmp")
	if err != nil {
		return "", err
	}
	_, err = f.Write(r.Data)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		// Same permissions and modification date as the original, so sorting
		// by date does not change.
		if st, e := os.Stat(origPath); e == nil {
			err = os.Chmod(f.Name(), st.Mode().Perm())
			if err == nil {
				err = os.Chtimes(f.Name(), st.ModTime(), st.ModTime())
			}
		}
	}
	if err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}
