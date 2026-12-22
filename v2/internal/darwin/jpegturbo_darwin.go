//go:build darwin

package darwin

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

// Picman's native JPEG decoder: libjpeg-turbo 3, statically linked into
// libpicman_jpegdec.dylib (native/jpegdec.c, scripts/build-codecs.sh). On a
// 720px thumbnail it is ~1.5-1.8x faster than ImageIO for one image and gives
// ~2.2x the throughput with the texture cache's parallel workers; its DCT
// scaling hands the grid a smaller image for free.
//
// It does no colour management and ignores EXIF orientation, so it only takes
// JPEGs whose pixels are already what Picman draws: sRGB (or untagged), upright,
// not CMYK. Everything else, and every failure, goes back to ImageIO.

var turbo struct {
	once   sync.Once
	ok     bool
	size   func(buf *byte, n uintptr, maxPx int32, w, h *int32) int32
	decode func(buf *byte, n uintptr, maxPx int32, dst *byte, pitch int32) int32
	icc    func(buf *byte, n uintptr, out *unsafe.Pointer, outLen *uintptr) int32
	free   func(p unsafe.Pointer)
}

// errFastJPEG reports that the fast path declined; callers fall back to ImageIO.
var errFastJPEG = errors.New("fast JPEG decode unavailable")

// codecDirs lists where the native codec libraries may live: next to the app
// binary (Contents/Frameworks), PICMAN_CODEC_DIR, or this checkout's
// build/codecs (tests and `go run`).
func codecDirs() []string {
	var dirs []string
	if d := os.Getenv("PICMAN_CODEC_DIR"); d != "" {
		dirs = append(dirs, d)
	}
	if exe, err := os.Executable(); err == nil {
		exe, _ = filepath.EvalSymlinks(exe)
		dirs = append(dirs, filepath.Join(filepath.Dir(exe), "..", "Frameworks"), filepath.Dir(exe))
	}
	if _, file, _, ok := runtime.Caller(0); ok && filepath.IsAbs(file) {
		dirs = append(dirs, filepath.Join(filepath.Dir(file), "..", "..", "build", "codecs"))
	}
	return dirs
}

func openCodec(name string) uintptr {
	for _, d := range codecDirs() {
		p := filepath.Join(d, name)
		if _, err := os.Stat(p); err != nil {
			continue
		}
		if lib, err := purego.Dlopen(p, purego.RTLD_NOW|purego.RTLD_LOCAL); err == nil {
			return lib
		}
	}
	return 0
}

func loadTurbo() bool {
	turbo.once.Do(func() {
		if os.Getenv("PICMAN_DISABLE_FAST_JPEG") != "" {
			return
		}
		lib := openCodec("libpicman_jpegdec.dylib")
		if lib == 0 {
			return
		}
		purego.RegisterLibFunc(&turbo.size, lib, "picman_jpeg_size")
		purego.RegisterLibFunc(&turbo.decode, lib, "picman_jpeg_decode")
		purego.RegisterLibFunc(&turbo.icc, lib, "picman_jpeg_icc")
		purego.RegisterLibFunc(&turbo.free, lib, "picman_jpeg_free")
		turbo.ok = true
	})
	return turbo.ok
}

// FastJPEGAvailable reports whether the libjpeg-turbo decoder is loaded.
func FastJPEGAvailable() bool { return loadTurbo() }

// decodeJPEGFast decodes data with libjpeg-turbo when it is a JPEG Picman can
// draw without colour management or rotation. The result's long edge is at
// least maxPx (the nearest n/8 DCT scale above it), or the full size when the
// image is smaller.
func decodeJPEGFast(data []byte, maxPx int) (*image.RGBA, error) {
	if !jpegFastSafe(data) || !loadTurbo() {
		return nil, errFastJPEG
	}
	var w, h int32
	if turbo.size(&data[0], uintptr(len(data)), int32(maxPx), &w, &h) != 0 || w <= 0 || h <= 0 {
		return nil, errFastJPEG
	}
	rgba := image.NewRGBA(image.Rect(0, 0, int(w), int(h)))
	rc := turbo.decode(&data[0], uintptr(len(data)), int32(maxPx), &rgba.Pix[0], int32(rgba.Stride))
	runtime.KeepAlive(data)
	if rc != 0 {
		return nil, errFastJPEG
	}
	return rgba, nil
}

// DecodeJPEGFileFast decodes a JPEG file through the fast path, or returns an
// error (callers then use DecodeThumbnail).
func DecodeJPEGFileFast(path string, maxPx int) (*image.RGBA, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return decodeJPEGFast(data, maxPx)
}

// jpegFastSafe walks the JPEG header markers: it accepts a JPEG with no ICC
// profile or an sRGB one, no EXIF rotation, and no Adobe (CMYK/YCCK) marker.
func jpegFastSafe(b []byte) bool {
	if len(b) < 4 || b[0] != 0xFF || b[1] != 0xD8 {
		return false
	}
	var icc []byte
	for i := 2; i+4 <= len(b); {
		if b[i] != 0xFF {
			return false
		}
		m := b[i+1]
		if m == 0xFF { // fill byte
			i++
			continue
		}
		if m == 0xD8 || (m >= 0xD0 && m <= 0xD7) || m == 0x01 {
			i += 2
			continue
		}
		n := int(binary.BigEndian.Uint16(b[i+2:]))
		if n < 2 || i+2+n > len(b) {
			return false
		}
		seg := b[i+4 : i+2+n]
		switch {
		case m == 0xDA || m == 0xD9: // start of scan: header done
			return icc == nil || bytes.Contains(icc, []byte("sRGB"))
		case m == 0xE1 && bytes.HasPrefix(seg, []byte("Exif\x00\x00")):
			if o := exifOrientation(seg[6:]); o > 1 {
				return false
			}
		case m == 0xE2 && bytes.HasPrefix(seg, []byte("ICC_PROFILE\x00")) && len(seg) > 14:
			icc = append(icc, seg[14:]...)
		case m == 0xEE && bytes.HasPrefix(seg, []byte("Adobe")):
			return false
		}
		i += 2 + n
	}
	return false
}

// exifOrientation reads tag 0x0112 from a TIFF block (0 when absent).
func exifOrientation(t []byte) int {
	if len(t) < 8 {
		return 0
	}
	var bo binary.ByteOrder
	switch string(t[:2]) {
	case "II":
		bo = binary.LittleEndian
	case "MM":
		bo = binary.BigEndian
	default:
		return 0
	}
	off := int(bo.Uint32(t[4:]))
	if off < 0 || off+2 > len(t) {
		return 0
	}
	cnt := int(bo.Uint16(t[off:]))
	for k := 0; k < cnt; k++ {
		e := off + 2 + 12*k
		if e+12 > len(t) {
			return 0
		}
		if bo.Uint16(t[e:]) == 0x0112 {
			return int(bo.Uint16(t[e+8:]))
		}
	}
	return 0
}
