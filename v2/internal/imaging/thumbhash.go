package imaging

import (
	"encoding/base64"
	"image"
	"math"
	"sync"

	"github.com/egoist/mygo/ui"
)

// Pure-Go ThumbHash implementation (Evan Wallace's compact ~25-byte perceptual placeholder).
// Encodes luminance, chrominance, aspect ratio, and optional alpha into ~21-28 bytes so
// hyperscrolling 25,000+ images shows silky soft-focus previews at 0ms before disk HEIC loads.

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// EncodeThumbHash computes a compact base64 ThumbHash (~32 chars) from an RGBA image.
func EncodeThumbHash(img *image.RGBA) string {
	if img == nil {
		return ""
	}
	b := img.Bounds()
	srcW, srcH := b.Dx(), b.Dy()
	if srcW <= 0 || srcH <= 0 {
		return ""
	}

	// Downsample into a <= 32x32 working grid for fast microsecond DCT encoding.
	w, h := srcW, srcH
	if w > 32 || h > 32 {
		if w >= h {
			h = max(1, int(math.Round(float64(h)*32.0/float64(w))))
			w = 32
		} else {
			w = max(1, int(math.Round(float64(w)*32.0/float64(h))))
			h = 32
		}
	}

	n := w * h
	var lBuf [1024]float64
	var pBuf [1024]float64
	var qBuf [1024]float64
	var aBuf [1024]float64
	lChan, pChan, qChan, aChan := lBuf[:n], pBuf[:n], qBuf[:n], aBuf[:n]

	var avgR, avgG, avgB, avgA float64
	hasAlpha := false
	for y := 0; y < h; y++ {
		sy := b.Min.Y + (y*srcH)/h
		rowOff := (sy - b.Min.Y) * img.Stride
		for x := 0; x < w; x++ {
			sx := b.Min.X + (x*srcW)/w
			off := rowOff + (sx-b.Min.X)*4
			a := float64(img.Pix[off+3]) / 255.0
			if a < 0.99 {
				hasAlpha = true
			}
			// img.Pix from CoreGraphics cgPremultipliedLast is premultiplied; unpremultiply safely
			r := float64(img.Pix[off]) / 255.0
			g := float64(img.Pix[off+1]) / 255.0
			bl := float64(img.Pix[off+2]) / 255.0
			avgR += r
			avgG += g
			avgB += bl
			avgA += a
		}
	}
	if avgA > 0 {
		avgR /= avgA
		avgG /= avgA
		avgB /= avgA
	}

	idx := 0
	for y := 0; y < h; y++ {
		sy := b.Min.Y + (y*srcH)/h
		rowOff := (sy - b.Min.Y) * img.Stride
		for x := 0; x < w; x++ {
			sx := b.Min.X + (x*srcW)/w
			off := rowOff + (sx-b.Min.X)*4
			a := float64(img.Pix[off+3]) / 255.0
			// Composite premultiplied pixel over average color for clean DCT edges
			r := avgR*(1-a) + float64(img.Pix[off])/255.0
			g := avgG*(1-a) + float64(img.Pix[off+1])/255.0
			bl := avgB*(1-a) + float64(img.Pix[off+2])/255.0
			lChan[idx] = (r + g + bl) / 3.0
			pChan[idx] = (r+g)/2.0 - bl
			qChan[idx] = r - g
			aChan[idx] = a
			idx++
		}
	}

	lLimit := 7
	if hasAlpha {
		lLimit = 5
	}
	isLandscape := w > h
	lx := max(3, lLimit)
	ly := max(3, lLimit)
	if isLandscape {
		ly = max(3, int(math.Round(float64(lLimit*h)/float64(w))))
	} else {
		lx = max(3, int(math.Round(float64(lLimit*w)/float64(h))))
	}

	encodeChannel := func(ch []float64, nx, ny int) (dc float64, ac []float64, scale float64) {
		var fx [32]float64
		for cy := 0; cy < ny; cy++ {
			for cx := 0; cx*ny < nx*(ny-cy); cx++ {
				var f float64
				for x := 0; x < w; x++ {
					fx[x] = math.Cos(math.Pi / float64(w) * float64(cx) * (float64(x) + 0.5))
				}
				for y := 0; y < h; y++ {
					fy := math.Cos(math.Pi / float64(h) * float64(cy) * (float64(y) + 0.5))
					row := y * w
					for x := 0; x < w; x++ {
						f += ch[row+x] * fx[x] * fy
					}
				}
				f /= float64(w * h)
				if cx > 0 || cy > 0 {
					ac = append(ac, f)
					if af := math.Abs(f); af > scale {
						scale = af
					}
				} else {
					dc = f
				}
			}
		}
		if scale > 0 {
			for i := range ac {
				ac[i] = 0.5 + 0.5/scale*ac[i]
			}
		}
		return dc, ac, scale
	}

	lDC, lAC, lScale := encodeChannel(lChan, max(3, lx), max(3, ly))
	pDC, pAC, pScale := encodeChannel(pChan, 3, 3)
	qDC, qAC, qScale := encodeChannel(qChan, 3, 3)
	var aDC, aScale float64
	var aAC []float64
	if hasAlpha {
		aDC, aAC, aScale = encodeChannel(aChan, 5, 5)
	}

	header24 := uint32(math.Round(63.0*clamp01(lDC))) |
		(uint32(math.Round(31.5+31.5*max(-1, min(1, pDC)))) << 6) |
		(uint32(math.Round(31.5+31.5*max(-1, min(1, qDC)))) << 12) |
		(uint32(math.Round(31.0*clamp01(lScale))) << 18)
	if hasAlpha {
		header24 |= 1 << 23
	}

	dimVal := uint16(lx)
	if isLandscape {
		dimVal = uint16(ly)
	}
	header16 := dimVal |
		(uint16(math.Round(63.0*clamp01(pScale*1.25))) << 3) |
		(uint16(math.Round(63.0*clamp01(qScale*1.25))) << 9)
	if isLandscape {
		header16 |= 1 << 15
	}

	hash := make([]byte, 0, 32)
	hash = append(hash,
		byte(header24&0xff),
		byte((header24>>8)&0xff),
		byte((header24>>16)&0xff),
		byte(header16&0xff),
		byte((header16>>8)&0xff),
	)
	if hasAlpha {
		hash = append(hash, byte(math.Round(15.0*clamp01(aDC)))|(byte(math.Round(15.0*clamp01(aScale)))<<4))
	}

	isOdd := false
	writeAC := func(ac []float64) {
		for _, v := range ac {
			nibble := byte(math.Round(15.0 * clamp01(v)))
			if isOdd {
				hash[len(hash)-1] |= nibble << 4
			} else {
				hash = append(hash, nibble)
			}
			isOdd = !isOdd
		}
	}
	writeAC(lAC)
	writeAC(pAC)
	writeAC(qAC)
	if hasAlpha {
		writeAC(aAC)
	}

	return base64.RawStdEncoding.EncodeToString(hash)
}

// DecodeThumbHash decodes a base64 ThumbHash into a smooth ~32px RGBA placeholder (~8µs).
func DecodeThumbHash(b64 string) (*image.RGBA, bool) {
	if b64 == "" {
		return nil, false
	}
	hash, err := base64.RawStdEncoding.DecodeString(b64)
	if err != nil || len(hash) < 5 {
		return nil, false
	}

	header24 := uint32(hash[0]) | (uint32(hash[1]) << 8) | (uint32(hash[2]) << 16)
	header16 := uint16(hash[3]) | (uint16(hash[4]) << 8)
	lDC := float64(header24&63) / 63.0
	pDC := float64((header24>>6)&63)/31.5 - 1.0
	qDC := float64((header24>>12)&63)/31.5 - 1.0
	lScale := float64((header24>>18)&31) / 31.0
	hasAlpha := (header24 >> 23) != 0
	pScale := float64((header16>>3)&63) / 63.0 / 1.25
	qScale := float64((header16>>9)&63) / 63.0 / 1.25
	isLandscape := (header16 >> 15) != 0

	lMax := 7
	if hasAlpha {
		lMax = 5
	}
	lx := int(header16 & 7)
	ly := lMax
	if isLandscape {
		lx, ly = lMax, int(header16&7)
	}
	if lx < 3 {
		lx = 3
	}
	if ly < 3 {
		ly = 3
	}

	aDC := 1.0
	aScale := 1.0
	acStart := 5
	if hasAlpha {
		if len(hash) < 6 {
			return nil, false
		}
		aDC = float64(hash[5]&15) / 15.0
		aScale = float64(hash[5]>>4) / 15.0
		acStart = 6
	}

	acIndex := 0
	decodeChannel := func(nx, ny int, scale float64) []float64 {
		var ac []float64
		for cy := 0; cy < ny; cy++ {
			for cx := 0; cx*ny < nx*(ny-cy); cx++ {
				if cx == 0 && cy == 0 {
					continue
				}
				byteIdx := acStart + (acIndex >> 1)
				if byteIdx >= len(hash) {
					ac = append(ac, 0)
				} else {
					nib := (hash[byteIdx] >> ((acIndex & 1) * 4)) & 15
					ac = append(ac, (float64(nib)/7.5-1.0)*scale)
				}
				acIndex++
			}
		}
		return ac
	}

	lAC := decodeChannel(lx, ly, lScale)
	pAC := decodeChannel(3, 3, pScale)
	qAC := decodeChannel(3, 3, qScale)
	var aAC []float64
	if hasAlpha {
		aAC = decodeChannel(5, 5, aScale)
	}

	ratio := float64(lx) / float64(ly)
	w, h := 32, 32
	if ratio > 1 {
		h = max(1, int(math.Round(32.0/ratio)))
	} else {
		w = max(1, int(math.Round(32.0*ratio)))
	}

	img := image.NewRGBA(image.Rect(0, 0, w, h))
	var fx [8]float64
	var fy [8]float64

	for y := 0; y < h; y++ {
		for cy := 0; cy < 7; cy++ {
			fy[cy] = math.Cos(math.Pi / float64(h) * (float64(y) + 0.5) * float64(cy))
		}
		rowOff := y * img.Stride
		for x := 0; x < w; x++ {
			for cx := 0; cx < 7; cx++ {
				fx[cx] = math.Cos(math.Pi / float64(w) * (float64(x) + 0.5) * float64(cx))
			}

			l := lDC
			j := 0
			for cy := 0; cy < ly; cy++ {
				fy2 := fy[cy] * 2.0
				for cx := 0; cx*ly < lx*(ly-cy); cx++ {
					if cx == 0 && cy == 0 {
						continue
					}
					l += lAC[j] * fx[cx] * fy2
					j++
				}
			}

			p, q := pDC, qDC
			j = 0
			for cy := 0; cy < 3; cy++ {
				fy2 := fy[cy] * 2.0
				for cx := 0; cx < 3-cy; cx++ {
					if cx == 0 && cy == 0 {
						continue
					}
					f := fx[cx] * fy2
					p += pAC[j] * f
					q += qAC[j] * f
					j++
				}
			}

			a := aDC
			if hasAlpha {
				j = 0
				for cy := 0; cy < 5; cy++ {
					fy2 := fy[cy] * 2.0
					for cx := 0; cx < 5-cy; cx++ {
						if cx == 0 && cy == 0 {
							continue
						}
						a += aAC[j] * fx[cx] * fy2
						j++
					}
				}
			}

			bl := l - 2.0/3.0*p
			r := (3.0*l - bl + q) / 2.0
			g := r - q

			ca := clamp01(a)
			// Premultiply RGB by alpha for Metal / MyGo ui.NewBitmap rendering
			off := rowOff + x*4
			img.Pix[off] = uint8(math.Round(clamp01(r) * ca * 255.0))
			img.Pix[off+1] = uint8(math.Round(clamp01(g) * ca * 255.0))
			img.Pix[off+2] = uint8(math.Round(clamp01(bl) * ca * 255.0))
			img.Pix[off+3] = uint8(math.Round(ca * 255.0))
		}
	}
	return img, true
}

// ThumbHashCache is a tiny bounded cache of decoded ThumbHash GPU bitmaps (<1 MB total).
type ThumbHashCache struct {
	mu      sync.RWMutex
	entries map[string]*ui.Bitmap
}

func NewThumbHashCache() *ThumbHashCache {
	return &ThumbHashCache{entries: make(map[string]*ui.Bitmap, 128)}
}

func (c *ThumbHashCache) Get(hash string) *ui.Bitmap {
	if hash == "" {
		return nil
	}
	c.mu.RLock()
	bmp, ok := c.entries[hash]
	c.mu.RUnlock()
	if ok {
		return bmp
	}
	rgba, ok := DecodeThumbHash(hash)
	if !ok || rgba == nil {
		return nil
	}
	bmp = ui.NewBitmap(rgba)
	c.mu.Lock()
	if len(c.entries) >= 256 {
		clear(c.entries)
	}
	c.entries[hash] = bmp
	c.mu.Unlock()
	return bmp
}

func (c *ThumbHashCache) Clear() {
	c.mu.Lock()
	clear(c.entries)
	c.mu.Unlock()
}
