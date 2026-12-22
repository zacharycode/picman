package imaging

import (
	"crypto/sha256"
	"io"
	"math"
	"math/bits"
	"os"
	"slices"

	"picman/internal/library"
)

// Duplicate and near-duplicate detection.
//
// Exact duplicates: same byte size, then the same SHA-256 of the content.
// Similar images: a 64-bit difference hash (dHash) of each asset's decoded ThumbHash,
// matched within a small Hamming distance using multi-index hashing (4 × 16-bit
// chunks; two hashes within distance 3 share at least one chunk exactly), so 25k
// assets never need 25k² comparisons. Aspect ratio and mean color must agree too.

// DupItem is the snapshot of an asset that FindDuplicates needs. It is taken on the
// UI thread so the search can run in the background.
type DupItem struct {
	ID        string
	Path      string
	Bytes     int64
	Width     uint32
	Height    uint32
	ThumbHash string
}

// DupGroup is a set of assets that look the same. Exact means byte-identical.
type DupGroup struct {
	IDs   []string
	Exact bool
}

// DupItemsFrom snapshots catalog assets for FindDuplicates.
func DupItemsFrom(assets []library.AssetRecord) []DupItem {
	out := make([]DupItem, len(assets))
	for i := range assets {
		a := &assets[i]
		out[i] = DupItem{ID: a.ID, Path: a.SourcePath, Bytes: a.Bytes, Width: a.Width, Height: a.Height, ThumbHash: a.ThumbHash}
	}
	return out
}

const similarMaxDistance = 3

type perceptual struct {
	hash   uint64
	mean   [3]float64
	aspect float64
	ok     bool
}

// PerceptualHash derives a 64-bit dHash and mean RGB from a ThumbHash.
func PerceptualHash(thumbHash string) (uint64, [3]float64, bool) {
	img, ok := DecodeThumbHash(thumbHash)
	if !ok || img == nil {
		return 0, [3]float64{}, false
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w < 2 || h < 2 {
		return 0, [3]float64{}, false
	}
	// 9×8 luminance grid by box sampling.
	var grid [8][9]float64
	var mean [3]float64
	for gy := 0; gy < 8; gy++ {
		for gx := 0; gx < 9; gx++ {
			x0, x1 := gx*w/9, max((gx+1)*w/9, gx*w/9+1)
			y0, y1 := gy*h/8, max((gy+1)*h/8, gy*h/8+1)
			var sum float64
			n := 0
			for y := y0; y < y1; y++ {
				for x := x0; x < x1; x++ {
					o := (y-b.Min.Y)*img.Stride + (x-b.Min.X)*4
					r, g, bl := float64(img.Pix[o]), float64(img.Pix[o+1]), float64(img.Pix[o+2])
					sum += 0.299*r + 0.587*g + 0.114*bl
					n++
				}
			}
			grid[gy][gx] = sum / float64(n)
		}
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			o := y*img.Stride + x*4
			mean[0] += float64(img.Pix[o])
			mean[1] += float64(img.Pix[o+1])
			mean[2] += float64(img.Pix[o+2])
		}
	}
	for i := range mean {
		mean[i] /= float64(w * h)
	}
	var hash uint64
	for gy := 0; gy < 8; gy++ {
		for gx := 0; gx < 8; gx++ {
			hash <<= 1
			if grid[gy][gx] > grid[gy][gx+1] {
				hash |= 1
			}
		}
	}
	return hash, mean, true
}

func fileDigest(path string) ([32]byte, bool) {
	f, err := os.Open(path)
	if err != nil {
		return [32]byte{}, false
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return [32]byte{}, false
	}
	var d [32]byte
	copy(d[:], h.Sum(nil))
	return d, true
}

// FindDuplicates groups byte-identical files first, then visually similar images
// among the rest. cancel, when it returns true, stops the search early.
func FindDuplicates(items []DupItem, cancel func() bool) []DupGroup {
	var groups []DupGroup
	inExact := make(map[int]bool)

	// 1. Exact duplicates: same size, then same content digest.
	bySize := make(map[int64][]int)
	for i, it := range items {
		if it.Bytes > 0 {
			bySize[it.Bytes] = append(bySize[it.Bytes], i)
		}
	}
	sizes := make([]int64, 0, len(bySize))
	for sz, idxs := range bySize {
		if len(idxs) > 1 {
			sizes = append(sizes, sz)
		}
	}
	slices.Sort(sizes)
	for _, sz := range sizes {
		if cancel != nil && cancel() {
			return groups
		}
		byDigest := make(map[[32]byte][]int)
		var order [][32]byte
		for _, i := range bySize[sz] {
			d, ok := fileDigest(items[i].Path)
			if !ok {
				continue
			}
			if _, seen := byDigest[d]; !seen {
				order = append(order, d)
			}
			byDigest[d] = append(byDigest[d], i)
		}
		for _, d := range order {
			if idxs := byDigest[d]; len(idxs) > 1 {
				g := DupGroup{Exact: true}
				for _, i := range idxs {
					g.IDs = append(g.IDs, items[i].ID)
					inExact[i] = true
				}
				groups = append(groups, g)
			}
		}
	}

	// 2. Similar images by perceptual hash (one representative per exact group is enough).
	ph := make([]perceptual, len(items))
	for i, it := range items {
		if it.ThumbHash == "" || inExact[i] {
			continue
		}
		hash, mean, ok := PerceptualHash(it.ThumbHash)
		if !ok {
			continue
		}
		aspect := 0.0
		if it.Width > 0 && it.Height > 0 {
			aspect = float64(it.Width) / float64(it.Height)
		}
		ph[i] = perceptual{hash: hash, mean: mean, aspect: aspect, ok: true}
		if cancel != nil && i%2048 == 0 && cancel() {
			return groups
		}
	}
	var index [4]map[uint16][]int
	for k := range index {
		index[k] = make(map[uint16][]int)
	}
	for i := range ph {
		if !ph[i].ok {
			continue
		}
		for k := 0; k < 4; k++ {
			c := uint16(ph[i].hash >> (16 * k))
			index[k][c] = append(index[k][c], i)
		}
	}
	// Flat images (blank backgrounds, solid swatches) have degenerate hashes that would
	// match everything; skip hashes with almost no structure.
	flat := func(h uint64) bool { n := bits.OnesCount64(h); return n <= 2 || n >= 62 }

	parent := make([]int, len(items))
	for i := range parent {
		parent[i] = i
	}
	var find func(int) int
	find = func(x int) int {
		for parent[x] != x {
			parent[x] = parent[parent[x]]
			x = parent[x]
		}
		return x
	}
	similar := func(a, b *perceptual) bool {
		if bits.OnesCount64(a.hash^b.hash) > similarMaxDistance {
			return false
		}
		if a.aspect > 0 && b.aspect > 0 && math.Abs(a.aspect-b.aspect)/math.Max(a.aspect, b.aspect) > 0.04 {
			return false
		}
		d := 0.0
		for c := 0; c < 3; c++ {
			d += math.Abs(a.mean[c] - b.mean[c])
		}
		return d <= 36
	}
	for i := range ph {
		if !ph[i].ok || flat(ph[i].hash) {
			continue
		}
		for k := 0; k < 4; k++ {
			bucket := index[k][uint16(ph[i].hash>>(16*k))]
			if len(bucket) > 512 {
				continue // a chunk shared by hundreds of images carries no signal
			}
			for _, j := range bucket {
				if j <= i || flat(ph[j].hash) || find(i) == find(j) {
					continue
				}
				if similar(&ph[i], &ph[j]) {
					parent[find(j)] = find(i)
				}
			}
		}
	}
	members := make(map[int][]int)
	var roots []int
	for i := range ph {
		if !ph[i].ok {
			continue
		}
		r := find(i)
		if _, ok := members[r]; !ok {
			roots = append(roots, r)
		}
		members[r] = append(members[r], i)
	}
	for _, r := range roots {
		if m := members[r]; len(m) > 1 {
			g := DupGroup{}
			for _, i := range m {
				g.IDs = append(g.IDs, items[i].ID)
			}
			groups = append(groups, g)
		}
	}
	return groups
}
