package protocol

// Thumbnail sizing standard.
//
// Gallery columns are at most ~340 pt wide (masonry/adaptive at the largest
// density, or the inspector preview), i.e. ~680 px on a 2x Retina display.
// Thumbnails are therefore sized by their SHORT edge, not their long edge, so
// a portrait photo or a long screenshot keeps the full column width instead of
// collapsing to a sliver (a 1170x10000 chat screenshot used to become 45x384).
const (
	// ThumbShortEdge is the target short edge in pixels (covers a 360 pt column at 2x).
	ThumbShortEdge = 720
	// ThumbLongEdgeCap bounds ordinary and wide images (panoramas never need more).
	ThumbLongEdgeCap = 2048
	// ThumbTallLongEdgeCap lets very tall images (long screenshots, articles,
	// comics) keep their full column width so the text stays readable.
	ThumbTallLongEdgeCap = 6144
	// ThumbJPEGQuality is the thumbnail JPEG quality (0-100). High enough that
	// small UI/text strokes in screenshots stay crisp. Thumbnails are JPEG, not
	// HEIC: a 720 px HEIC takes 60-90 ms to decode, a JPEG ~5-12 ms, and decode
	// speed is what lets a folder open with its images already there. The files
	// are ~1.7x larger, which only costs disk.
	ThumbJPEGQuality = 80
)

// ThumbTargetSize returns the thumbnail pixel size for an original of w x h.
// Originals already smaller than the target are kept at their own size.
func ThumbTargetSize(w, h int) (int, int) {
	if w <= 0 || h <= 0 {
		return 0, 0
	}
	short, long := min(w, h), max(w, h)
	longCap := ThumbLongEdgeCap
	if h > 2*w {
		longCap = ThumbTallLongEdgeCap
	}
	scale := min(1, float64(ThumbShortEdge)/float64(short), float64(longCap)/float64(long))
	return max(1, int(float64(w)*scale+0.5)), max(1, int(float64(h)*scale+0.5))
}

// ThumbLongEdge returns the long edge ImageIO should decode to for an original
// of w x h (0 when the original size is unknown).
func ThumbLongEdge(w, h int) int {
	tw, th := ThumbTargetSize(w, h)
	return max(tw, th)
}

// ThumbMeetsStandard reports whether a cached thumbnail of tw x th is good
// enough for an original of w x h. Thumbnails made under the old 384 px
// long-edge standard fail this and are regenerated in the background.
func ThumbMeetsStandard(w, h, tw, th int) bool {
	if tw <= 0 || th <= 0 {
		return false
	}
	if w <= 0 || h <= 0 {
		return max(tw, th) > 384
	}
	want := ThumbLongEdge(w, h)
	return float64(max(tw, th)) >= float64(want)*0.9
}

// Small originals are shown directly instead of keeping a second copy as a
// thumbnail (as Eagle does): their thumbnail entry in thumbs.pack is just
// ThumbOriginalMarker, and the texture cache decodes the original instead.
// Only formats that decode fast qualify (JPEG, PNG, GIF, WebP — never HEIC,
// AVIF or SVG), and only originals close to thumbnail size, so scrolling and
// switching folders stay as fast as with a thumbnail.
var ThumbOriginalMarker = []byte("PICMAN-ORIGINAL")

// IsThumbOriginalMarker reports whether a thumbs.pack entry means "use the original".
func IsThumbOriginalMarker(b []byte) bool {
	return len(b) == len(ThumbOriginalMarker) && string(b) == string(ThumbOriginalMarker)
}

func thumbOriginalKind(k AssetKind) bool {
	switch k {
	case KindJPG, KindPNG, KindGIF, KindWebP:
		return true
	}
	return false
}

// thumbPixelRatio is the original's pixel count over its thumbnail's.
func thumbPixelRatio(w, h int) float64 {
	tw, th := ThumbTargetSize(w, h)
	if tw <= 0 || th <= 0 {
		return 0
	}
	return float64(w) * float64(h) / (float64(tw) * float64(th))
}

// ThumbUseOriginal reports whether an original of w x h pixels and origBytes
// is small enough to show directly: at most 1.5x the thumbnail's pixels (so
// decoding it costs about what a thumbnail would) and at most 3 MB.
func ThumbUseOriginal(kind AssetKind, w, h int, origBytes int64) bool {
	if !thumbOriginalKind(kind) || origBytes <= 0 || origBytes > 3<<20 {
		return false
	}
	r := thumbPixelRatio(w, h)
	return r > 0 && r <= 1.5
}

// ThumbOriginalNotLarger reports whether a JPEG original is hardly larger than
// the thumbnail made from it (thumbnail at least 75% of its size) while still
// cheap to decode (at most 3x the thumbnail's pixels): keeping the thumbnail
// would only duplicate it.
func ThumbOriginalNotLarger(kind AssetKind, w, h int, origBytes, thumbBytes int64) bool {
	if kind != KindJPG || origBytes <= 0 || thumbBytes <= 0 || origBytes > 3<<20 {
		return false
	}
	r := thumbPixelRatio(w, h)
	return r > 0 && r <= 3 && thumbBytes*4 >= origBytes*3
}
