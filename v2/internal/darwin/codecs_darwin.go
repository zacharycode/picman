//go:build darwin

package darwin

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"io"
	"os"
	"runtime"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

// Picman's native codecs (native/*.c, scripts/build-codecs.sh), each a small
// dylib statically linking one pinned upstream library:
//
//	libpicman_jxl     libjxl    JPEG XL decode/encode, lossless JPEG transcode
//	libpicman_webp    libwebp   WebP encoding
//	libpicman_jpegli  jpegli    JPEG encoding
//
// (libpicman_jpegdec, libjpeg-turbo, is in jpegturbo_darwin.go.) They are
// called in-process through purego: no helper processes, no temp files.

// ErrCodecUnavailable reports a codec library that is not installed.
var ErrCodecUnavailable = errors.New("编码库不可用")

// ErrNoJPEGData reports a JPEG XL file that was not made from a JPEG, so it
// cannot be turned back into the original JPEG byte for byte.
var ErrNoJPEGData = errors.New("JPEG XL 中没有原始 JPEG 数据")

var jxl struct {
	once        sync.Once
	ok          bool
	free        func(p unsafe.Pointer)
	info        func(buf *byte, n uintptr, w, h, alpha *int32) int32
	decode      func(buf *byte, n uintptr, toSRGB, premul, threads int32, dst *byte, dstLen uintptr, icc *unsafe.Pointer, iccLen *uintptr) int32
	encode      func(px *byte, w, h, stride, alpha int32, icc *byte, iccLen uintptr, distance float32, effort, orientation int32, exif *byte, exifLen uintptr, xmp *byte, xmpLen uintptr, threads int32, out *unsafe.Pointer, outLen *uintptr) int32
	transcode   func(jpeg *byte, n uintptr, effort, threads int32, out *unsafe.Pointer, outLen *uintptr) int32
	reconstruct func(buf *byte, n uintptr, out *unsafe.Pointer, outLen *uintptr) int32
}

var webp struct {
	once   sync.Once
	ok     bool
	free   func(p unsafe.Pointer)
	encode func(px *byte, w, h, stride, lossless, level int32, quality float32, icc *byte, iccLen uintptr, exif *byte, exifLen uintptr, xmp *byte, xmpLen uintptr, out *unsafe.Pointer, outLen *uintptr) int32
}

var jpegli struct {
	once   sync.Once
	ok     bool
	free   func(p unsafe.Pointer)
	encode func(px *byte, w, h, stride int32, distance float32, progressive int32, icc *byte, iccLen uintptr, exif *byte, exifLen uintptr, xmp *byte, xmpLen uintptr, out *unsafe.Pointer, outLen *uintptr) int32
}

func loadJXL() bool {
	jxl.once.Do(func() {
		lib := openCodec("libpicman_jxl.dylib")
		if lib == 0 {
			return
		}
		purego.RegisterLibFunc(&jxl.free, lib, "picman_jxl_free")
		purego.RegisterLibFunc(&jxl.info, lib, "picman_jxl_info")
		purego.RegisterLibFunc(&jxl.decode, lib, "picman_jxl_decode")
		purego.RegisterLibFunc(&jxl.encode, lib, "picman_jxl_encode")
		purego.RegisterLibFunc(&jxl.transcode, lib, "picman_jxl_transcode_jpeg")
		purego.RegisterLibFunc(&jxl.reconstruct, lib, "picman_jxl_reconstruct_jpeg")
		jxl.ok = true
	})
	return jxl.ok
}

func loadWebP() bool {
	webp.once.Do(func() {
		lib := openCodec("libpicman_webp.dylib")
		if lib == 0 {
			return
		}
		purego.RegisterLibFunc(&webp.free, lib, "picman_webp_free")
		purego.RegisterLibFunc(&webp.encode, lib, "picman_webp_encode")
		webp.ok = true
	})
	return webp.ok
}

func loadJpegli() bool {
	jpegli.once.Do(func() {
		lib := openCodec("libpicman_jpegli.dylib")
		if lib == 0 {
			return
		}
		purego.RegisterLibFunc(&jpegli.free, lib, "picman_jpegli_free")
		purego.RegisterLibFunc(&jpegli.encode, lib, "picman_jpegli_encode")
		jpegli.ok = true
	})
	return jpegli.ok
}

// CodecsAvailable reports whether every native codec library is loaded.
func CodecsAvailable() bool {
	return loadTurbo() && loadJXL() && loadWebP() && loadJpegli()
}

// ptr returns a pointer to b's first byte, or nil for an empty slice.
func ptr(b []byte) *byte {
	if len(b) == 0 {
		return nil
	}
	return &b[0]
}

// takeC copies a C buffer into Go memory and releases it.
func takeC(p unsafe.Pointer, n uintptr, free func(unsafe.Pointer)) []byte {
	if p == nil {
		return nil
	}
	out := make([]byte, n)
	copy(out, unsafe.Slice((*byte)(p), n))
	free(p)
	return out
}

// ---------------------------------------------------------------- JPEG XL

// JXLInfo reports a JPEG XL image's displayed size and whether it has alpha.
func JXLInfo(data []byte) (w, h int, alpha bool, err error) {
	if !loadJXL() {
		return 0, 0, false, ErrCodecUnavailable
	}
	if len(data) == 0 {
		return 0, 0, false, errors.New("empty JPEG XL data")
	}
	var cw, ch, ca int32
	if jxl.info(&data[0], uintptr(len(data)), &cw, &ch, &ca) != 0 || cw <= 0 || ch <= 0 {
		return 0, 0, false, errors.New("无效的 JPEG XL 文件")
	}
	runtime.KeepAlive(data)
	return int(cw), int(ch), ca != 0, nil
}

// DecodeJXL decodes a JPEG XL image (orientation applied) to premultiplied
// sRGB, the form Picman draws.
func DecodeJXL(data []byte, threads int) (*image.RGBA, error) {
	w, h, _, err := JXLInfo(data)
	if err != nil {
		return nil, err
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	if jxl.decode(&data[0], uintptr(len(data)), 1, 1, int32(threads), &img.Pix[0], uintptr(len(img.Pix)), nil, nil) != 0 {
		return nil, errors.New("JPEG XL 解码失败")
	}
	runtime.KeepAlive(data)
	return img, nil
}

// DecodeJXLNative decodes a JPEG XL image in its own colour space
// (non-premultiplied) and returns that space's ICC profile.
func DecodeJXLNative(data []byte, threads int) (*image.NRGBA, []byte, error) {
	w, h, _, err := JXLInfo(data)
	if err != nil {
		return nil, nil, err
	}
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	var icc unsafe.Pointer
	var iccLen uintptr
	if jxl.decode(&data[0], uintptr(len(data)), 0, 0, int32(threads), &img.Pix[0], uintptr(len(img.Pix)), &icc, &iccLen) != 0 {
		return nil, nil, errors.New("JPEG XL 解码失败")
	}
	runtime.KeepAlive(data)
	return img, takeC(icc, iccLen, jxl.free), nil
}

// JXLEncodeOptions describes a JPEG XL encode. Pixels are non-premultiplied
// in the colour space of ICC (sRGB when empty).
type JXLEncodeOptions struct {
	Distance    float32 // 0 = lossless; 1.0 = visually lossless
	Effort      int     // 1-10 (7 = libjxl default)
	Alpha       bool
	ICC         []byte
	Orientation int    // EXIF orientation of the stored pixels (1-8)
	Exif        []byte // TIFF block
	XMP         []byte
	Threads     int
}

// EncodeJXL encodes img as JPEG XL.
func EncodeJXL(img *image.NRGBA, o JXLEncodeOptions) ([]byte, error) {
	if !loadJXL() {
		return nil, ErrCodecUnavailable
	}
	b := img.Bounds()
	if b.Dx() <= 0 || b.Dy() <= 0 {
		return nil, errors.New("empty image")
	}
	var out unsafe.Pointer
	var n uintptr
	rc := jxl.encode(&img.Pix[0], int32(b.Dx()), int32(b.Dy()), int32(img.Stride), boolInt(o.Alpha),
		ptr(o.ICC), uintptr(len(o.ICC)), o.Distance, int32(o.Effort), int32(o.Orientation),
		ptr(o.Exif), uintptr(len(o.Exif)), ptr(o.XMP), uintptr(len(o.XMP)), int32(o.Threads), &out, &n)
	runtime.KeepAlive(img.Pix)
	runtime.KeepAlive(o)
	if rc != 0 {
		return nil, errors.New("JPEG XL 编码失败")
	}
	return takeC(out, n, jxl.free), nil
}

// TranscodeJPEGToJXL recompresses a JPEG losslessly. The result can be turned
// back into the identical JPEG with ReconstructJPEG.
func TranscodeJPEGToJXL(jpeg []byte, effort, threads int) ([]byte, error) {
	if !loadJXL() {
		return nil, ErrCodecUnavailable
	}
	if len(jpeg) == 0 {
		return nil, errors.New("empty JPEG")
	}
	var out unsafe.Pointer
	var n uintptr
	rc := jxl.transcode(&jpeg[0], uintptr(len(jpeg)), int32(effort), int32(threads), &out, &n)
	runtime.KeepAlive(jpeg)
	if rc != 0 {
		return nil, errors.New("JPEG 无损转码失败")
	}
	return takeC(out, n, jxl.free), nil
}

// ReconstructJPEG rebuilds the original JPEG stored in a JPEG XL file made by
// TranscodeJPEGToJXL; ErrNoJPEGData when there is none.
func ReconstructJPEG(data []byte) ([]byte, error) {
	if !loadJXL() {
		return nil, ErrCodecUnavailable
	}
	if !JXLHasJPEGData(data) {
		return nil, ErrNoJPEGData
	}
	var out unsafe.Pointer
	var n uintptr
	rc := jxl.reconstruct(&data[0], uintptr(len(data)), &out, &n)
	runtime.KeepAlive(data)
	switch rc {
	case 0:
		return takeC(out, n, jxl.free), nil
	case -2:
		return nil, ErrNoJPEGData
	}
	return nil, errors.New("还原 JPEG 失败")
}

// JXLHasJPEGData reports whether a JPEG XL container carries a "jbrd" box
// (the data needed to rebuild the original JPEG).
func JXLHasJPEGData(data []byte) bool {
	if len(data) < 12 || !bytes.Equal(data[4:8], []byte("JXL ")) {
		return false // bare codestream: no boxes at all
	}
	for i := 0; i+8 <= len(data); {
		size := uint64(binary.BigEndian.Uint32(data[i:]))
		typ := string(data[i+4 : i+8])
		hdr := uint64(8)
		if size == 1 {
			if i+16 > len(data) {
				return false
			}
			size = binary.BigEndian.Uint64(data[i+8:])
			hdr = 16
		}
		if typ == "jbrd" {
			return true
		}
		if size == 0 || size < hdr || uint64(i)+size > uint64(len(data)) {
			return false
		}
		i += int(size)
	}
	return false
}

// IsJXLData reports whether data starts like a JPEG XL file.
func IsJXLData(b []byte) bool {
	return (len(b) >= 2 && b[0] == 0xFF && b[1] == 0x0A) ||
		(len(b) >= 12 && bytes.Equal(b[:12], []byte{0, 0, 0, 0x0C, 'J', 'X', 'L', ' ', 0x0D, 0x0A, 0x87, 0x0A}))
}

// decodeJXLFile decodes a .jxl file for display, scaled to fit maxPx (0 =
// full size), also returning its full size.
func decodeJXLFile(path string, maxPx int) (*image.RGBA, int, int, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, 0, 0, err
	}
	w, h, _, err := JXLInfo(data)
	if err != nil {
		return nil, 0, 0, err
	}
	threads := 2 // thumbnails: several are decoded at once already
	if maxPx <= 0 || maxPx >= 1600 {
		threads = runtime.NumCPU() // one large image on screen
	}
	img, err := DecodeJXL(data, threads)
	if err != nil {
		return nil, w, h, err
	}
	if maxPx > 0 && max(w, h) > maxPx {
		img = resizeRGBA(img, maxPx)
	}
	return img, w, h, nil
}

// probeJXL reads a .jxl file's displayed size.
func probeJXL(path string) (int, int, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, 0, err
	}
	defer f.Close()
	// The header is at the start; 64 KB covers it unless large metadata
	// boxes come first, then the whole file is read.
	head := make([]byte, 64<<10)
	n, _ := io.ReadFull(f, head)
	if w, h, _, err := JXLInfo(head[:n]); err == nil {
		return w, h, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, 0, err
	}
	w, h, _, err := JXLInfo(data)
	return w, h, err
}

// ------------------------------------------------------------------- WebP

// WebPEncodeOptions describes a WebP encode of non-premultiplied pixels.
type WebPEncodeOptions struct {
	Lossless bool
	Level    int     // lossless effort 0-9
	Quality  float32 // lossy quality 0-100
	ICC      []byte
	Exif     []byte // TIFF block
	XMP      []byte
}

// EncodeWebP encodes img as WebP.
func EncodeWebP(img *image.NRGBA, o WebPEncodeOptions) ([]byte, error) {
	if !loadWebP() {
		return nil, ErrCodecUnavailable
	}
	b := img.Bounds()
	if b.Dx() <= 0 || b.Dy() <= 0 || b.Dx() > 16383 || b.Dy() > 16383 {
		return nil, errors.New("WebP 不支持这个尺寸")
	}
	var out unsafe.Pointer
	var n uintptr
	rc := webp.encode(&img.Pix[0], int32(b.Dx()), int32(b.Dy()), int32(img.Stride), boolInt(o.Lossless), int32(o.Level), o.Quality,
		ptr(o.ICC), uintptr(len(o.ICC)), ptr(o.Exif), uintptr(len(o.Exif)), ptr(o.XMP), uintptr(len(o.XMP)), &out, &n)
	runtime.KeepAlive(img.Pix)
	runtime.KeepAlive(o)
	if rc != 0 {
		return nil, errors.New("WebP 编码失败")
	}
	return takeC(out, n, webp.free), nil
}

// ----------------------------------------------------------------- jpegli

// JpegliOptions describes a JPEG encode with jpegli.
type JpegliOptions struct {
	Distance    float32 // butteraugli distance; 1.0 = visually lossless
	Progressive bool
	ICC         []byte
	Exif        []byte // TIFF block
	XMP         []byte
}

// EncodeJpegli encodes img's RGB (alpha must already be flattened) as JPEG.
func EncodeJpegli(img *image.NRGBA, o JpegliOptions) ([]byte, error) {
	if !loadJpegli() {
		return nil, ErrCodecUnavailable
	}
	b := img.Bounds()
	if b.Dx() <= 0 || b.Dy() <= 0 || b.Dx() > 65535 || b.Dy() > 65535 {
		return nil, errors.New("JPEG 不支持这个尺寸")
	}
	var out unsafe.Pointer
	var n uintptr
	rc := jpegli.encode(&img.Pix[0], int32(b.Dx()), int32(b.Dy()), int32(img.Stride), o.Distance, boolInt(o.Progressive),
		ptr(o.ICC), uintptr(len(o.ICC)), ptr(o.Exif), uintptr(len(o.Exif)), ptr(o.XMP), uintptr(len(o.XMP)), &out, &n)
	runtime.KeepAlive(img.Pix)
	runtime.KeepAlive(o)
	if rc != 0 {
		return nil, errors.New("JPEG 编码失败")
	}
	return takeC(out, n, jpegli.free), nil
}

// ------------------------------------------------------- JPEG (raw pixels)

// DecodeJPEGNative decodes a JPEG's pixels as stored (no colour conversion,
// no rotation) and returns its embedded ICC profile. CMYK JPEGs are refused.
func DecodeJPEGNative(data []byte) (*image.NRGBA, []byte, error) {
	if !loadTurbo() {
		return nil, nil, ErrCodecUnavailable
	}
	if len(data) < 4 || data[0] != 0xFF || data[1] != 0xD8 {
		return nil, nil, errors.New("不是 JPEG 文件")
	}
	var w, h int32
	if turbo.size(&data[0], uintptr(len(data)), 0, &w, &h) != 0 || w <= 0 || h <= 0 {
		return nil, nil, errors.New("不支持的 JPEG（可能是 CMYK）")
	}
	img := image.NewNRGBA(image.Rect(0, 0, int(w), int(h)))
	if turbo.decode(&data[0], uintptr(len(data)), 0, &img.Pix[0], int32(img.Stride)) != 0 {
		return nil, nil, errors.New("JPEG 解码失败")
	}
	var icc unsafe.Pointer
	var n uintptr
	turbo.icc(&data[0], uintptr(len(data)), &icc, &n)
	runtime.KeepAlive(data)
	return img, takeC(icc, n, turbo.free), nil
}

func boolInt(b bool) int32 {
	if b {
		return 1
	}
	return 0
}

// ResizeNRGBA scales img down so its long edge is maxPx (high-quality
// interpolation); img is returned as is when it already fits.
func ResizeNRGBA(img *image.NRGBA, maxPx int) *image.NRGBA {
	b := img.Bounds()
	if maxPx <= 0 || max(b.Dx(), b.Dy()) <= maxPx {
		return img
	}
	pre := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	for i := 0; i+3 < len(img.Pix); i += 4 {
		a := uint32(img.Pix[i+3])
		pre.Pix[i] = uint8((uint32(img.Pix[i])*a + 127) / 255)
		pre.Pix[i+1] = uint8((uint32(img.Pix[i+1])*a + 127) / 255)
		pre.Pix[i+2] = uint8((uint32(img.Pix[i+2])*a + 127) / 255)
		pre.Pix[i+3] = uint8(a)
	}
	small := resizeRGBA(pre, maxPx)
	out := image.NewNRGBA(small.Bounds())
	for i := 0; i+3 < len(small.Pix); i += 4 {
		a := uint32(small.Pix[i+3])
		out.Pix[i+3] = uint8(a)
		if a == 0 {
			continue
		}
		out.Pix[i] = uint8(min(255, (uint32(small.Pix[i])*255+a/2)/a))
		out.Pix[i+1] = uint8(min(255, (uint32(small.Pix[i+1])*255+a/2)/a))
		out.Pix[i+2] = uint8(min(255, (uint32(small.Pix[i+2])*255+a/2)/a))
	}
	return out
}
