package library

import (
	"image"
	"math"
	"slices"
	"sync"

	"picman/internal/protocol"
)

// OKLab represents a color in Björn Ottosson's perceptual OKLab color space.
type OKLab struct {
	L, A, B float32
}

var srgbLinearLUT [256]float64

func init() {
	for i := 0; i < 256; i++ {
		v := float64(i) / 255.0
		if v <= 0.04045 {
			srgbLinearLUT[i] = v / 12.92
		} else {
			srgbLinearLUT[i] = math.Pow((v+0.055)/1.055, 2.4)
		}
	}
}

// RGBToOKLab converts an 8-bit sRGB triple to OKLab using precomputed sRGB-linear LUT.
func RGBToOKLab(r, g, b uint8) OKLab {
	lr := srgbLinearLUT[r]
	lg := srgbLinearLUT[g]
	lb := srgbLinearLUT[b]

	l := math.Cbrt(0.4122214708*lr + 0.5363325363*lg + 0.0514459929*lb)
	m := math.Cbrt(0.2119034982*lr + 0.6806995451*lg + 0.1073969566*lb)
	s := math.Cbrt(0.0883024619*lr + 0.2817188376*lg + 0.6299787005*lb)

	return OKLab{
		L: float32(0.2104542553*l + 0.7936177850*m - 0.0040720468*s),
		A: float32(1.9779984951*l - 2.4285922050*m + 0.4505937099*s),
		B: float32(0.0259040371*l + 0.7827717662*m - 0.8086757660*s),
	}
}

// OKLabDistSq returns squared Euclidean distance in OKLab space.
func OKLabDistSq(a, b OKLab) float32 {
	dl := a.L - b.L
	da := a.A - b.A
	db := a.B - b.B
	return dl*dl + da*da + db*db
}

type paletteBucket struct {
	sumR, sumG, sumB uint32
	count            uint32
}

type paletteCluster struct {
	r, g, b uint8
	lab     OKLab
	count   uint32
}

type paletteScratch struct {
	bins     [4096]paletteBucket
	used     []uint16
	clusters []paletteCluster
}

var paletteScratchPool = sync.Pool{
	New: func() any {
		return &paletteScratch{
			used:     make([]uint16, 0, 128),
			clusters: make([]paletteCluster, 0, 128),
		}
	},
}

// ExtractPalette extracts up to maxColors dominant perceptual colors from an RGBA image.
// Uses a pooled 4096-bin flat histogram (zero map allocations) and precomputed sRGB LUT.
func ExtractPalette(img *image.RGBA, maxColors int) []protocol.ColorSwatch {
	if img == nil || maxColors <= 0 {
		return nil
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil
	}

	stepX := max(1, w/32)
	stepY := max(1, h/32)

	sc := paletteScratchPool.Get().(*paletteScratch)
	sc.used = sc.used[:0]
	sc.clusters = sc.clusters[:0]
	var total uint32

	pix := img.Pix
	stride := img.Stride
	minX, maxX := b.Min.X, b.Max.X
	minY, maxY := b.Min.Y, b.Max.Y

	for y := minY; y < maxY; y += stepY {
		rowOff := (y - minY) * stride
		for x := minX; x < maxX; x += stepX {
			off := rowOff + (x-minX)*4
			if pix[off+3] < 32 {
				continue
			}
			r := pix[off]
			g := pix[off+1]
			bl := pix[off+2]
			key := (uint16(r>>4) << 8) | (uint16(g>>4) << 4) | uint16(bl>>4)
			bk := &sc.bins[key]
			if bk.count == 0 {
				sc.used = append(sc.used, key)
			}
			bk.sumR += uint32(r)
			bk.sumG += uint32(g)
			bk.sumB += uint32(bl)
			bk.count++
			total++
		}
	}
	if total == 0 {
		paletteScratchPool.Put(sc)
		return nil
	}

	for _, key := range sc.used {
		bk := &sc.bins[key]
		r := uint8(bk.sumR / bk.count)
		g := uint8(bk.sumG / bk.count)
		bl := uint8(bk.sumB / bk.count)
		sc.clusters = append(sc.clusters, paletteCluster{
			r:     r,
			g:     g,
			b:     bl,
			lab:   RGBToOKLab(r, g, bl),
			count: bk.count,
		})
		*bk = paletteBucket{} // clear touched bin for reuse
	}

	slices.SortFunc(sc.clusters, func(a, b paletteCluster) int {
		if a.count > b.count {
			return -1
		}
		if a.count < b.count {
			return 1
		}
		return 0
	})

	// Greedy OKLab merge so visually identical shades collapse into one swatch.
	const mergeDistSq float32 = 0.08 * 0.08
	var mergedBuf [16]paletteCluster
	merged := mergedBuf[:0]
	limit := maxColors * 2
	if limit > len(mergedBuf) {
		merged = make([]paletteCluster, 0, limit)
	}
	for _, c := range sc.clusters {
		joined := false
		for i := range merged {
			if OKLabDistSq(merged[i].lab, c.lab) <= mergeDistSq {
				merged[i].count += c.count
				joined = true
				break
			}
		}
		if !joined {
			merged = append(merged, c)
			if len(merged) >= limit {
				break
			}
		}
	}
	slices.SortFunc(merged, func(a, b paletteCluster) int {
		if a.count > b.count {
			return -1
		}
		if a.count < b.count {
			return 1
		}
		return 0
	})
	if len(merged) > maxColors {
		merged = merged[:maxColors]
	}

	out := make([]protocol.ColorSwatch, len(merged))
	invTotal := float32(1.0) / float32(total)
	for i, c := range merged {
		out[i] = protocol.ColorSwatch{
			R:     c.r,
			G:     c.g,
			B:     c.b,
			Share: float32(c.count) * invTotal,
		}
	}
	paletteScratchPool.Put(sc)
	return out
}

// MatchesColor checks if a palette matches target within maxDist (OKLab Euclidean)
// with cumulative matching share >= minShare.
func MatchesColor(labs []OKLab, shares []float32, target OKLab, maxDist float32, minShare float32) bool {
	if len(labs) == 0 {
		return false
	}
	maxDistSq := maxDist * maxDist
	var matchedShare float32
	for i, lab := range labs {
		if OKLabDistSq(lab, target) <= maxDistSq {
			matchedShare += shares[i]
			if matchedShare >= minShare {
				return true
			}
		}
	}
	return false
}
