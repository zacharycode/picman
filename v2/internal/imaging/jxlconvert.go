package imaging

import (
	"bytes"
	"encoding/binary"
	"image"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"picman/internal/darwin"
)

// Conversions to and from JPEG XL for export, sharing and the clipboard.

// JpegliDistance maps a familiar JPEG quality (30-100) to jpegli's
// butteraugli distance (the libjpeg-compatible scale jpegli itself uses:
// 90 -> 1.0, 85 -> 1.45, 95 -> 0.55).
func JpegliDistance(quality int) float32 {
	q := min(max(quality, 30), 100)
	return 0.1 + float32(100-q)*0.09
}

// jxlBoxes returns the EXIF (as TIFF) and XMP boxes of a JPEG XL container.
func jxlBoxes(data []byte) (exif, xmp []byte) {
	if len(data) < 12 || !bytes.Equal(data[4:8], []byte("JXL ")) {
		return nil, nil
	}
	for i := 0; i+8 <= len(data); {
		size := uint64(binary.BigEndian.Uint32(data[i:]))
		hdr := uint64(8)
		if size == 1 {
			if i+16 > len(data) {
				break
			}
			size, hdr = binary.BigEndian.Uint64(data[i+8:]), 16
		} else if size == 0 {
			size = uint64(len(data) - i)
		}
		if size < hdr || uint64(i)+size > uint64(len(data)) {
			break
		}
		body := data[uint64(i)+hdr : uint64(i)+size]
		switch string(data[i+4 : i+8]) {
		case "Exif":
			if len(body) >= 4 {
				off := binary.BigEndian.Uint32(body)
				if uint64(off)+4 <= uint64(len(body)) {
					exif = bytes.Clone(body[4+off:])
				}
			}
		case "xml ":
			xmp = bytes.Clone(body)
		}
		i += int(size)
	}
	return exif, xmp
}

// JXLToJPEG converts a JPEG XL file to JPEG. A file made from a JPEG gives
// back that JPEG byte for byte (when no downscale is asked for); anything
// else is encoded with jpegli at the given distance, keeping the colour
// profile, EXIF and XMP. Transparency is flattened onto white.
func JXLToJPEG(data []byte, maxEdge int, distance float32) ([]byte, error) {
	w, h, _, err := darwin.JXLInfo(data)
	if err != nil {
		return nil, err
	}
	if (maxEdge <= 0 || max(w, h) <= maxEdge) && darwin.JXLHasJPEGData(data) {
		if jpg, err := darwin.ReconstructJPEG(data); err == nil {
			return jpg, nil
		}
	}
	px, icc, err := darwin.DecodeJXLNative(data, runtime.NumCPU())
	if err != nil {
		return nil, err
	}
	px = darwin.ResizeNRGBA(px, maxEdge)
	flattenOnWhite(px)
	exif, xmp := jxlBoxes(data)
	if exif != nil {
		exif = withExifOrientation(exif, 1) // the decoded pixels are upright
	}
	return darwin.EncodeJpegli(px, darwin.JpegliOptions{Distance: distance, Progressive: true, ICC: icc, Exif: exif, XMP: xmp})
}

func flattenOnWhite(img *image.NRGBA) {
	for i := 0; i+3 < len(img.Pix); i += 4 {
		a := uint32(img.Pix[i+3])
		if a == 255 {
			continue
		}
		for c := 0; c < 3; c++ {
			img.Pix[i+c] = uint8((uint32(img.Pix[i+c])*a + 255*(255-a) + 127) / 255)
		}
		img.Pix[i+3] = 255
	}
}

// ConvertToJXL encodes any image Picman can read as JPEG XL. JPEG and PNG
// keep their colour profile and metadata, and a JPEG that is not resized is
// transcoded losslessly when that is smaller. distance 0 means lossless.
func ConvertToJXL(path string, maxEdge int, distance float32) ([]byte, error) {
	if !darwin.CodecsAvailable() {
		return nil, darwin.ErrCodecUnavailable
	}
	ext := strings.ToLower(filepath.Ext(path))
	if ext == ".jpg" || ext == ".jpeg" || ext == ".png" {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		mode := CompressHigh
		if distance == 0 {
			mode = CompressLossless
		}
		res, err := compressData(path, data, CompressOptions{Mode: mode, Distance: distance, MaxEdge: maxEdge, Threads: runtime.NumCPU()})
		if err == nil && res.Ext == ".jxl" {
			return res.Data, nil
		}
		if err == nil || IsSkip(err) {
			// WebP won for this PNG, or the source is special: encode
			// the decoded pixels below.
		} else {
			return nil, err
		}
	}
	edge := maxEdge
	if edge <= 0 {
		w, h, err := darwin.ProbeDimensions(path)
		if err != nil {
			return nil, err
		}
		edge = max(w, h)
	}
	img, err := darwin.DecodeThumbnail(path, edge)
	if err != nil {
		return nil, err
	}
	px := unpremultiply(img)
	return darwin.EncodeJXL(px, darwin.JXLEncodeOptions{Distance: distance, Effort: jxlEffort, Alpha: hasAlphaN(px), Threads: runtime.NumCPU()})
}

// unpremultiply converts a premultiplied image to straight alpha.
func unpremultiply(img *image.RGBA) *image.NRGBA {
	b := img.Bounds()
	out := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := 0; y < b.Dy(); y++ {
		src := img.Pix[y*img.Stride : y*img.Stride+4*b.Dx()]
		dst := out.Pix[y*out.Stride : y*out.Stride+4*b.Dx()]
		for i := 0; i < len(src); i += 4 {
			a := uint32(src[i+3])
			dst[i+3] = uint8(a)
			switch a {
			case 255:
				copy(dst[i:i+3], src[i:i+3])
			case 0:
			default:
				for c := 0; c < 3; c++ {
					dst[i+c] = uint8(min(255, (uint32(src[i+c])*255+a/2)/a))
				}
			}
		}
	}
	return out
}

// EncodeWebPFromRGBA encodes a decoded (premultiplied sRGB) image as WebP
// with libwebp: lossy at quality, or lossless when quality is 100.
func EncodeWebPFromRGBA(img *image.RGBA, quality int) ([]byte, error) {
	px := unpremultiply(img)
	return darwin.EncodeWebP(px, darwin.WebPEncodeOptions{Lossless: quality >= 100, Level: webpLosslessLevel, Quality: float32(quality)})
}
