package darwin

import (
	"path/filepath"
	"strings"
	"time"
)

// VideoExts are the video files Picman manages: those macOS plays itself
// (H.264, HEVC, ProRes and AV1 where the Mac decodes it, in MP4, MOV, M4V
// and 3GP). WebM, MKV and AVI would need a decoder of Picman's own.
var VideoExts = []string{".mp4", ".mov", ".m4v", ".3gp", ".3g2"}

// IsVideoPath reports whether path names a video file Picman manages.
func IsVideoPath(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	for _, e := range VideoExts {
		if ext == e {
			return true
		}
	}
	return false
}

// posterAt is the moment a video's poster is taken: a second in, or a
// tenth of the way for shorter videos, past black first frames.
func posterAt(d time.Duration) time.Duration {
	if d <= 0 {
		return 0
	}
	return min(time.Second, d/10)
}
