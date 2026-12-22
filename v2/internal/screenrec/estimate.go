package screenrec

import "math"

// Quality is a recording quality preset.
type Quality string

const (
	QualityCompact  Quality = "compact"  // 省空间
	QualityStandard Quality = "standard" // 标准
	QualityHigh     Quality = "high"     // 高画质
)

// BitsPerPixel is the bits per pixel per frame (at 30 fps) of a preset. HEVC
// needs about two thirds of what H.264 needs for the same picture; screen
// content (text, flat colours) needs far less than camera video.
func BitsPerPixel(q Quality, c Codec) float64 {
	bpp := 0.05
	switch q {
	case QualityCompact:
		bpp = 0.03
	case QualityHigh:
		bpp = 0.09
	}
	if c == H264 {
		bpp *= 1.5
	}
	return bpp
}

// Bitrate is the average video bit rate the recorder asks the encoder for.
// It mirrors videoBitrate in swift/Sources/Screenrec/Writer.swift.
func Bitrate(width, height, fps int, bitsPerPixel float64) int {
	if bitsPerPixel <= 0 {
		bitsPerPixel = 0.05
	}
	rate := float64(width*height) * bitsPerPixel * 30 * math.Pow(float64(max(fps, 1))/30, 0.6)
	return int(min(max(rate, 400_000), 80_000_000))
}

// OutputSize is the size of the video recorded from an area of pw×ph
// pixels: capped at maxLongEdge (0 for none) and the codec's limit, and even.
func OutputSize(pw, ph, maxLongEdge int, c Codec) (int, int) {
	limit := 8192
	if c == H264 {
		limit = 4096
	}
	if maxLongEdge > 0 {
		limit = min(limit, maxLongEdge)
	}
	w, h := float64(pw), float64(ph)
	if long := max(w, h); long > float64(limit) {
		w *= float64(limit) / long
		h *= float64(limit) / long
	}
	return max(2, int(math.Round(w))&^1), max(2, int(math.Round(h))&^1)
}

// Audio bit rates of the writer (Writer.swift).
const (
	systemAudioBitrate = 128_000
	micBitrate         = 96_000
)

// BytesPerMinute is the most a minute of recording takes: the video at its
// full bit rate plus the audio. Still or slowly changing screens take a
// fraction of it, since the recorder writes nothing while nothing changes.
func BytesPerMinute(width, height, fps int, bitsPerPixel float64, systemAudio, mic bool) int64 {
	bits := Bitrate(width, height, fps, bitsPerPixel)
	if systemAudio {
		bits += systemAudioBitrate
	}
	if mic {
		bits += micBitrate
	}
	return int64(bits) * 60 / 8
}
