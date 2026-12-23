//go:build darwin

package darwin

import (
	"errors"
	"image"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/video"
)

// Videos decode with AVFoundation through MyGo's video reader: hardware
// decoding, no extra library. The image functions of this package take
// them too, showing a picture from early in the video (its poster), so the
// grid, the viewer and the collect previews need nothing of their own.

// VideoInfo returns a video's upright size and its duration.
func VideoInfo(path string) (w, h int, d time.Duration, err error) {
	r, err := video.NewReader(path, video.ReaderOptions{})
	if err != nil {
		return 0, 0, 0, err
	}
	defer r.Close()
	w, h = r.Size()
	return w, h, r.Duration(), nil
}

// decodeVideoPoster returns the poster of a video scaled to fit maxPx, and
// the video's own size.
func decodeVideoPoster(path string, maxPx int) (*image.RGBA, int, int, error) {
	w, h, d, err := VideoInfo(path)
	if err != nil {
		return nil, 0, 0, err
	}
	if w <= 0 || h <= 0 {
		return nil, 0, 0, errors.New("video has no picture")
	}
	o := video.ReaderOptions{}
	if maxPx > 0 && max(w, h) > maxPx {
		o.MaxWidth, o.MaxHeight = maxPx, maxPx
	}
	r, err := video.NewReader(path, o)
	if err != nil {
		return nil, 0, 0, err
	}
	defer r.Close()
	yuv, _, err := r.Frame(posterAt(d))
	if err != nil {
		return nil, 0, 0, err
	}
	return YUVToRGBA(yuv), w, h, nil
}

// YUVToRGBA converts a decoded video picture to RGBA.
func YUVToRGBA(y *ui.YUVImage) *image.RGBA {
	w, h := y.Width, y.Height
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	// Coefficients of the matrix, for samples scaled to full range.
	var kr, kb float32 = 0.2126, 0.0722 // BT.709
	switch y.Matrix {
	case ui.BT601:
		kr, kb = 0.299, 0.114
	case ui.BT2020:
		kr, kb = 0.2627, 0.0593
	}
	kg := 1 - kr - kb
	rv := 2 * (1 - kr)
	bu := 2 * (1 - kb)
	gu := -bu * kb / kg
	gv := -rv * kr / kg
	ys, yo := float32(1), float32(0)
	cs := float32(1)
	if !y.FullRange {
		ys, yo = 255.0/219, 16
		cs = 255.0 / 224
	}
	clamp := func(v float32) uint8 {
		if v <= 0 {
			return 0
		}
		if v >= 255 {
			return 255
		}
		return uint8(v + 0.5)
	}
	for row := 0; row < h; row++ {
		yl := y.Planes[0][row*y.Strides[0]:]
		dst := out.Pix[row*out.Stride:]
		for col := 0; col < w; col++ {
			var cb, cr byte
			if y.Format == ui.NV12 {
				c := y.Planes[1][(row/2)*y.Strides[1]+(col/2)*2:]
				cb, cr = c[0], c[1]
			} else {
				cb = y.Planes[1][(row/2)*y.Strides[1]+col/2]
				cr = y.Planes[2][(row/2)*y.Strides[2]+col/2]
			}
			L := (float32(yl[col]) - yo) * ys
			u := (float32(cb) - 128) * cs
			v := (float32(cr) - 128) * cs
			d := dst[col*4:]
			d[0] = clamp(L + rv*v)
			d[1] = clamp(L + gu*u + gv*v)
			d[2] = clamp(L + bu*u)
			d[3] = 255
		}
	}
	return out
}
