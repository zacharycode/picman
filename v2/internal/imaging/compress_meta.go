package imaging

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"io"
)

// Metadata carried over when an image is re-encoded: the colour profile, the
// EXIF block (as TIFF, without the "Exif\0\0" prefix) and XMP.
type imageMeta struct {
	ICC, Exif, XMP []byte
}

var (
	exifPrefix = []byte("Exif\x00\x00")
	xmpPrefix  = []byte("http://ns.adobe.com/xap/1.0/\x00")
)

// jpegSegments calls fn for each marker segment before the image data, with
// the segment's payload (after the length bytes) as a slice of b.
func jpegSegments(b []byte, fn func(marker byte, payload []byte)) {
	if len(b) < 4 || b[0] != 0xFF || b[1] != 0xD8 {
		return
	}
	for i := 2; i+4 <= len(b); {
		if b[i] != 0xFF {
			return
		}
		m := b[i+1]
		if m == 0xFF { // fill byte
			i++
			continue
		}
		if m == 0xDA || m == 0xD9 { // start of scan / end of image
			return
		}
		n := int(binary.BigEndian.Uint16(b[i+2:]))
		if n < 2 || i+2+n > len(b) {
			return
		}
		fn(m, b[i+4:i+2+n])
		i += 2 + n
	}
}

// jpegMeta returns a JPEG's EXIF and XMP blocks (ICC comes from libjpeg-turbo).
func jpegMeta(b []byte) imageMeta {
	var m imageMeta
	jpegSegments(b, func(marker byte, p []byte) {
		if marker != 0xE1 {
			return
		}
		switch {
		case m.Exif == nil && bytes.HasPrefix(p, exifPrefix):
			m.Exif = bytes.Clone(p[len(exifPrefix):])
		case m.XMP == nil && bytes.HasPrefix(p, xmpPrefix):
			m.XMP = bytes.Clone(p[len(xmpPrefix):])
		}
	})
	return m
}

// jpegExifInPlace returns the EXIF TIFF block of b as a sub-slice, so edits
// change b itself (same length: the JPEG stays valid).
func jpegExifInPlace(b []byte) []byte {
	var out []byte
	jpegSegments(b, func(marker byte, p []byte) {
		if out == nil && marker == 0xE1 && bytes.HasPrefix(p, exifPrefix) {
			out = p[len(exifPrefix):]
		}
	})
	return out
}

// isCMYKJPEG reports an Adobe-marked or 4-component JPEG.
func isCMYKJPEG(b []byte) bool {
	cmyk := false
	jpegSegments(b, func(marker byte, p []byte) {
		switch {
		case marker >= 0xC0 && marker <= 0xCF && marker != 0xC4 && marker != 0xC8 && marker != 0xCC && len(p) >= 6:
			cmyk = cmyk || p[5] == 4
		}
	})
	return cmyk
}

// pngChunks walks a PNG's chunks.
func pngChunks(b []byte, fn func(typ string, data []byte) bool) {
	if len(b) < 8 || !bytes.Equal(b[:8], []byte("\x89PNG\r\n\x1a\n")) {
		return
	}
	for i := 8; i+12 <= len(b); {
		n := int(binary.BigEndian.Uint32(b[i:]))
		if n < 0 || i+12+n > len(b) {
			return
		}
		if !fn(string(b[i+4:i+8]), b[i+8:i+8+n]) {
			return
		}
		i += 12 + n
	}
}

// pngInfo returns a PNG's metadata, bit depth and whether it is animated.
func pngInfo(b []byte) (m imageMeta, depth int, animated bool) {
	pngChunks(b, func(typ string, d []byte) bool {
		switch typ {
		case "IHDR":
			if len(d) >= 9 {
				depth = int(d[8])
			}
		case "acTL":
			animated = true
		case "iCCP":
			// name\0 method compressed-profile
			if i := bytes.IndexByte(d, 0); i > 0 && i+2 <= len(d) {
				if r, err := zlib.NewReader(bytes.NewReader(d[i+2:])); err == nil {
					if icc, err := io.ReadAll(io.LimitReader(r, 16<<20)); err == nil {
						m.ICC = icc
					}
				}
			}
		case "eXIf":
			m.Exif = bytes.Clone(d)
		case "iTXt":
			// keyword\0 compressionFlag method lang\0 translated\0 text
			const key = "XML:com.adobe.xmp\x00"
			if bytes.HasPrefix(d, []byte(key)) && len(d) > len(key)+2 && d[len(key)] == 0 {
				rest := d[len(key)+2:]
				if i := bytes.IndexByte(rest, 0); i >= 0 {
					rest = rest[i+1:]
					if j := bytes.IndexByte(rest, 0); j >= 0 {
						m.XMP = bytes.Clone(rest[j+1:])
					}
				}
			}
		case "IDAT":
			return depth > 0 // metadata after the image data is rare; stop
		}
		return true
	})
	return
}

// tiffOrder returns the byte order of a TIFF block.
func tiffOrder(t []byte) binary.ByteOrder {
	if len(t) < 8 {
		return nil
	}
	switch string(t[:2]) {
	case "II":
		return binary.LittleEndian
	case "MM":
		return binary.BigEndian
	}
	return nil
}

// ifdEntries calls fn with the offset of each 12-byte entry of the IFD at off.
func ifdEntries(t []byte, bo binary.ByteOrder, off uint32, fn func(entry int)) (count int, ok bool) {
	if uint64(off)+2 > uint64(len(t)) {
		return 0, false
	}
	n := int(bo.Uint16(t[off:]))
	if uint64(off)+2+uint64(n)*12 > uint64(len(t)) {
		return 0, false
	}
	for i := 0; i < n; i++ {
		fn(int(off) + 2 + i*12)
	}
	return n, true
}

// exifOrientationTag returns the orientation (1-8) in a TIFF block, and
// where its value is stored (0 when absent).
func exifOrientationTag(t []byte) (int, int) {
	bo := tiffOrder(t)
	if bo == nil {
		return 1, 0
	}
	o, at := 1, 0
	ifdEntries(t, bo, bo.Uint32(t[4:]), func(e int) {
		if bo.Uint16(t[e:]) == 0x0112 {
			if v := int(bo.Uint16(t[e+8:])); v >= 1 && v <= 8 {
				o, at = v, e+8
			}
		}
	})
	return o, at
}

// withExifOrientation returns a copy of the TIFF block with the orientation
// set to o. Used when the orientation moves into the JPEG XL codestream, so
// viewers do not rotate twice.
func withExifOrientation(t []byte, o int) []byte {
	if _, at := exifOrientationTag(t); at > 0 {
		t = bytes.Clone(t)
		tiffOrder(t).PutUint16(t[at:], uint16(o))
	}
	return t
}

// stripExifGPS erases the GPS block of a TIFF block in place: the GPS IFD is
// emptied and every value it pointed at is zeroed. The length does not
// change, so it works inside a JPEG too.
func stripExifGPS(t []byte) bool {
	bo := tiffOrder(t)
	if bo == nil {
		return false
	}
	var gps uint32
	ifdEntries(t, bo, bo.Uint32(t[4:]), func(e int) {
		if bo.Uint16(t[e:]) == 0x8825 {
			gps = bo.Uint32(t[e+8:])
		}
	})
	if gps == 0 {
		return false
	}
	sizes := map[uint16]uint32{1: 1, 2: 1, 3: 2, 4: 4, 5: 8, 7: 1, 9: 4, 10: 8, 11: 4, 12: 8}
	n, ok := ifdEntries(t, bo, gps, func(e int) {
		size := sizes[bo.Uint16(t[e+2:])] * bo.Uint32(t[e+4:])
		if size > 4 {
			if off := bo.Uint32(t[e+8:]); uint64(off)+uint64(size) <= uint64(len(t)) {
				clear(t[off : off+size])
			}
		}
		clear(t[e : e+12])
	})
	if !ok {
		return false
	}
	_ = n
	bo.PutUint16(t[gps:], 0)
	return true
}
