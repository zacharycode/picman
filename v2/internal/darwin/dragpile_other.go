//go:build !darwin

package darwin

import "image"

// DragCard is the picture of one dragged file: Img at Scale pixels per point.
type DragCard struct {
	Img   *image.RGBA
	Scale float64
}

// PileDraggedItems does nothing off macOS.
func PileDraggedItems([]DragCard, int) {}
