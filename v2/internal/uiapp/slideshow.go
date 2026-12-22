package uiapp

import "time"

// Slideshow: the lightbox advances on its own every slideInterval and wraps to the
// first image at the end. P starts or stops it, Space pauses, Esc closes the lightbox.

const slideInterval = 3 * time.Second

// StartSlideshow opens the lightbox on the primary selection (or the first asset)
// if needed and starts advancing.
func (l *LightboxState) StartSlideshow() {
	app := l.app
	if len(app.visibleIdx) == 0 {
		return
	}
	if !l.open.Peek() {
		vp := app.primaryVis.Peek()
		if vp < 0 || vp >= len(app.visibleIdx) {
			vp = 0
		}
		rect, _ := app.gallery.TileWindowRect(vp)
		l.Open(vp, rect)
	}
	l.slideshow.Set(true)
	l.slidePaused.Set(false)
	l.scheduleSlide()
}

func (l *LightboxState) StopSlideshow() {
	l.cancelSlide()
	l.slideshow.Set(false)
	l.slidePaused.Set(false)
}

// ToggleSlideshow starts or stops the slideshow.
func (l *LightboxState) ToggleSlideshow() {
	if l.slideshow.Peek() {
		l.StopSlideshow()
	} else {
		l.StartSlideshow()
	}
}

// ToggleSlidePause pauses or resumes a running slideshow.
func (l *LightboxState) ToggleSlidePause() {
	if !l.slideshow.Peek() {
		return
	}
	if l.slidePaused.Peek() {
		l.slidePaused.Set(false)
		l.scheduleSlide()
	} else {
		l.slidePaused.Set(true)
		l.cancelSlide()
	}
}

func (l *LightboxState) cancelSlide() {
	if l.slideCancel != nil {
		l.slideCancel()
		l.slideCancel = nil
	}
}

func (l *LightboxState) scheduleSlide() {
	l.cancelSlide()
	if l.app.ctx == nil || !l.slideshow.Peek() || l.slidePaused.Peek() {
		return
	}
	l.slideCancel = l.app.ctx.After(slideInterval, l.advanceSlide)
}

func (l *LightboxState) advanceSlide() {
	l.slideCancel = nil
	if !l.open.Peek() || !l.slideshow.Peek() || l.slidePaused.Peek() {
		return
	}
	n := len(l.app.visibleIdx)
	if n == 0 {
		l.StopSlideshow()
		return
	}
	next := l.visPos.Peek() + 1
	if next >= n {
		next = 0
	}
	l.stepTo(next)
	l.scheduleSlide()
}
