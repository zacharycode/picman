package uiapp

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/plugins/sfsymbols"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"picman/internal/library"
)

// Crisp, non-blocking micro-motion tokens (85-150ms EaseOut, zero bounce, never delays input or loading).
var (
	hoverFade = ui.Animate(&ui.Transition{
		Animation: ui.Animation{Duration: 85 * time.Millisecond, Ease: ui.EaseOut},
		Colors:    true,
	})
	popIn = s.Of(
		ui.Animate(&ui.Transition{
			Animation:    ui.Animation{Duration: 115 * time.Millisecond, Ease: ui.EaseOut},
			ExitDuration: 75 * time.Millisecond,
		}),
		s.Enter(s.Opacity(0), s.Scale(0.975)),
		s.Exit(s.Opacity(0), s.Scale(0.985)),
	)
	backdropFade = s.Of(
		ui.Animate(&ui.Transition{
			Animation:    ui.Animation{Duration: 110 * time.Millisecond, Ease: ui.EaseOut},
			ExitDuration: 80 * time.Millisecond,
			Opacity:      true,
		}),
		s.Enter(s.Opacity(0)),
		s.Exit(s.Opacity(0)),
	)
	drawerSlide = s.Of(
		ui.Animate(&ui.Transition{
			Animation:    ui.Animation{Duration: 145 * time.Millisecond, Ease: ui.EaseOut},
			ExitDuration: 95 * time.Millisecond,
		}),
		s.Enter(s.Opacity(0), s.Translate(24, 0)),
		s.Exit(s.Opacity(0), s.Translate(18, 0)),
	)
	barFade = s.Of(
		ui.Animate(&ui.Transition{
			Animation:    ui.Animation{Duration: 95 * time.Millisecond, Ease: ui.EaseOut},
			ExitDuration: 70 * time.Millisecond,
			Opacity:      true,
		}),
		s.Enter(s.Opacity(0)),
		s.Exit(s.Opacity(0)),
	)
)

const (
	TopBarHeight      = 38
	DefaultSidebarW   = 218
	DefaultInspectorW = 202
)

// Exact color tokens mirroring original Picman v0.1.97 (src/index.css).
type PaletteTokens struct {
	Toolbar     s.Color
	Sidebar     s.Color
	Bg          s.Color
	Surface     s.Color
	Surface2    s.Color
	Border      s.Color
	BorderHi    s.Color
	Text        s.Color
	Text2       s.Color
	Muted       s.Color
	TextStrong  s.Color
	Accent      s.Color
	AccentBg    s.Color
	Danger      s.Color
	DangerBg    s.Color
	Hover       s.Color
	HoverStrong s.Color
	SearchBg    s.Color
}

var DarkTokens = PaletteTokens{
	Toolbar:     s.Hex("#303030"),
	Sidebar:     s.Hex("#1C1C1C"),
	Bg:          s.Hex("#1A1A1A"),
	Surface:     s.Hex("#222222"),
	Surface2:    s.Hex("#292929"),
	Border:      s.Hex("#303030"),
	BorderHi:    s.Hex("#3A3A3A"),
	Text:        s.Hex("#D2D2D2"),
	Text2:       s.Hex("#969696"),
	Muted:       s.Hex("#666666"),
	TextStrong:  s.Hex("#FFFFFF"),
	Accent:      s.Hex("#2F80FF"),
	AccentBg:    s.RGBA(47, 128, 255, 0.22),
	Danger:      s.Hex("#E05240"),
	DangerBg:    s.RGBA(224, 82, 64, 0.14),
	Hover:       s.RGBA(255, 255, 255, 0.06),
	HoverStrong: s.RGBA(255, 255, 255, 0.10),
	SearchBg:    s.RGBA(0, 0, 0, 0.28),
}

var LightTokens = PaletteTokens{
	Toolbar:     s.Hex("#FAFAFB"),
	Sidebar:     s.Hex("#F7F7F9"),
	Bg:          s.Hex("#FFFFFF"),
	Surface:     s.Hex("#FFFFFF"),
	Surface2:    s.Hex("#F4F5F7"),
	Border:      s.Hex("#E8E8ED"),
	BorderHi:    s.Hex("#DEDFE5"),
	Text:        s.Hex("#1E1E22"),
	Text2:       s.Hex("#5E5F66"),
	Muted:       s.Hex("#8E8F98"),
	TextStrong:  s.Hex("#111114"),
	Accent:      s.Hex("#2F80FF"),
	AccentBg:    s.RGBA(47, 128, 255, 0.12),
	Danger:      s.Hex("#D23B28"),
	DangerBg:    s.RGBA(224, 82, 64, 0.10),
	Hover:       s.RGBA(0, 0, 0, 0.035),
	HoverStrong: s.RGBA(0, 0, 0, 0.065),
	SearchBg:    s.Hex("#F5F5F7"),
}

func (a *AppState) tokens() PaletteTokens {
	if a.ctx != nil && ui.Untrack(func() bool { return a.ctx.Theme() != nil && !a.ctx.Theme().Dark }) {
		return LightTokens
	}
	return DarkTokens
}

// PicmanLightTheme matches original Picman v0.1.97 light appearance.
func PicmanLightTheme() *ui.Theme {
	t := ui.LightTheme()
	t.Background = LightTokens.Bg
	t.Surface = LightTokens.Surface
	t.SurfaceHover = LightTokens.Surface2
	t.SurfacePressed = LightTokens.Border
	t.Border = LightTokens.Border
	t.BorderStrong = LightTokens.BorderHi
	t.Text = LightTokens.Text
	t.TextMuted = LightTokens.Text2
	t.Accent = LightTokens.Accent
	t.AccentHover = s.Hex("#3A88FF")
	t.Danger = LightTokens.Danger
	t.Radius = 6
	return t
}

// PicmanDarkTheme matches original Picman v0.1.97 dark appearance.
func PicmanDarkTheme() *ui.Theme {
	t := ui.DarkTheme()
	t.Background = DarkTokens.Bg
	t.Surface = DarkTokens.Surface
	t.SurfaceHover = DarkTokens.Surface2
	t.SurfacePressed = DarkTokens.BorderHi
	t.Border = DarkTokens.Border
	t.BorderStrong = DarkTokens.BorderHi
	t.Text = DarkTokens.Text
	t.TextMuted = DarkTokens.Text2
	t.Accent = DarkTokens.Accent
	t.AccentHover = s.Hex("#4B93FF")
	t.Danger = DarkTokens.Danger
	t.Radius = 6
	return t
}

// Curated 16-color perceptual spectrum wall for OKLab color search inside FilterPopover.
type ColorWallSwatch struct {
	Name    string
	Hex     string
	R, G, B uint8
	Lab     library.OKLab
}

var ColorWall = func() []ColorWallSwatch {
	raw := []struct {
		name    string
		hex     string
		r, g, b uint8
	}{
		{"绯红", "#EF4444", 239, 68, 68},
		{"珊瑚", "#F97316", 249, 115, 22},
		{"琥珀", "#F59E0B", 245, 158, 11},
		{"柠檬", "#EAB308", 234, 179, 8},
		{"青柠", "#84CC16", 132, 204, 22},
		{"翠绿", "#10B981", 16, 185, 129},
		{"青碧", "#14B8A6", 20, 184, 166},
		{"天青", "#06B6D4", 6, 182, 212},
		{"蔚蓝", "#3B82F6", 59, 130, 246},
		{"靛蓝", "#6366F1", 99, 102, 241},
		{"紫罗兰", "#8B5CF6", 139, 92, 246},
		{"品红", "#D946EF", 217, 70, 239},
		{"玫瑰", "#EC4899", 236, 72, 153},
		{"暖棕", "#92400E", 146, 64, 14},
		{"纯白", "#F8FAFC", 248, 250, 252},
		{"炭黑", "#18181B", 24, 24, 27},
	}
	out := make([]ColorWallSwatch, len(raw))
	for i, c := range raw {
		out[i] = ColorWallSwatch{
			Name: c.name, Hex: c.hex,
			R: c.r, G: c.g, B: c.b,
			Lab: library.RGBToOKLab(c.r, c.g, c.b),
		}
	}
	return out
}()

var QuickTagEmojis = []string{"⭐", "🔥", "🎨", "📌", "🧩", "📱", "💡", "✅"}

// RenderSymbol draws a native macOS SF Symbol if available, otherwise draws fallback text.
func RenderSymbol(name string, size float32, col s.Color, fallback string) {
	if icon := icons[name]; icon != nil {
		ui.Box().Style(s.Width(size), s.Height(size), s.NoShrink(true)).Draw(func(p *ui.Painter, r ui.Rect) { p.Icon(icon, r, col) })
		return
	}
	if sfsymbols.Available() {
		sfsymbols.Symbol(name).Size(size).Color(col)
		return
	}
	if fallback != "" {
		ui.Text(fallback).Style(s.FontSize(size), s.TextColor(col))
	}
}

func (a *AppState) IconBtn(name, fallback, label string, active func() bool, fn func()) ui.Element {
	return ui.Box().Label(label).Tooltip(label).Style(s.Width(25), s.Height(25), s.NoShrink(true), s.Cursor(s.CursorPointer), s.Radius(4),
		s.Background(func() s.Color {
			if active != nil && active() {
				return a.tokens().HoverStrong
			}
			return s.Color{}
		}), s.Hover(s.Background(a.tokens().HoverStrong)), hoverFade).OnClick(fn).Draw(func(p *ui.Painter, r ui.Rect) {
		c := a.tokens().Text2
		if active != nil && active() {
			c = a.tokens().Text
		}
		if icon := icons[name]; icon != nil {
			p.Icon(icon, ui.Rect{X: r.X + (r.W-14)/2, Y: r.Y + (r.H-14)/2, W: 14, H: 14}, c)
		} else {
			p.Text(p.ShapeText(fallback, s.Of(s.FontSize(12)), r.W), r.X+4, r.Y+5, c)
		}
	})
}
func FormatKB(kb uint64) string {
	if kb >= 1024*1024 {
		return fmt.Sprintf("%.2f GB", float64(kb)/(1024*1024))
	}
	if kb >= 1024 {
		return fmt.Sprintf("%.1f MB", float64(kb)/1024.0)
	}
	return fmt.Sprintf("%d KB", kb)
}

func FormatBytes(bytes int64) string {
	if bytes <= 0 {
		return "0 B"
	}
	if bytes >= 1024*1024*1024 {
		return fmt.Sprintf("%.2f GB", float64(bytes)/(1024*1024*1024))
	}
	if bytes >= 1024*1024 {
		return fmt.Sprintf("%.1f MB", float64(bytes)/(1024*1024))
	}
	if bytes >= 1024 {
		return fmt.Sprintf("%.1f KB", float64(bytes)/1024.0)
	}
	return fmt.Sprintf("%d B", bytes)
}
