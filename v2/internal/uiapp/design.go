package uiapp

import (
	s "github.com/egoist/mygo/style"
)

// Design system: one small vocabulary every screen draws from, so type,
// spacing, corners and accents read as one app (as in Apple's own apps,
// Linear or Things). Colors live in PaletteTokens (theme.go); motion in the
// motion system there.
//
// Type follows the macOS point sizes. Each level has one job:
//
//	fsBadge   10.5  format badges, counts on thumbnails, keycaps
//	fsMeta    11    secondary lines: paths, sizes, hints, captions
//	fsBody    12    default UI text: lists, buttons, inputs, menus
//	fsLabel   13    primary names: settings rows, the selected asset
//	fsTitle   14    dialog, sheet and empty-state titles
//	fsHeading 20    page titles (settings panes)
//	fsDisplay 26    one big number (library size)
//
// Weights: regular for reading, medium for names and buttons, semibold for
// titles and headings. Nothing heavier.
const (
	fsBadge   = 10.5
	fsMeta    = 11
	fsBody    = 12
	fsLabel   = 13
	fsTitle   = 14
	fsHeading = 20
	fsDisplay = 26
)

var (
	wRegular  = s.Weight(400)
	wMedium   = s.Weight(500)
	wSemibold = s.Weight(600)
)

// Spacing sits on a 4-point grid.
const (
	sp1 = 4
	sp2 = 8
	sp3 = 12
	sp4 = 16
	sp5 = 20
	sp6 = 24
	sp8 = 32
)

// Corners grow with the size of the thing they round.
const (
	rXS = 4  // chips, keycaps, small icon buttons
	rSM = 6  // buttons, inputs, list rows
	rMD = 8  // icon tiles, thumbnails, popovers
	rLG = 10 // cards and grouped lists
	rXL = 12 // dialogs and panels
)

// Control heights.
const (
	hControlSM = 24 // inline buttons in bars
	hControl   = 28 // buttons and selects in cards and dialogs
	hRow       = 44 // list rows with two lines
)

// Tints are the categorical accents: icon tiles, chart series, format
// legends. Each reads on light and dark backgrounds; tintBg is its wash.
var (
	tintBlue   = s.Hex("#2F80FF")
	tintIndigo = s.Hex("#5E5CE6")
	tintPurple = s.Hex("#8B6CEF")
	tintPink   = s.Hex("#E8608E")
	tintRed    = s.Hex("#EE5B4E")
	tintOrange = s.Hex("#F0A23B")
	tintYellow = s.Hex("#E3B52B")
	tintGreen  = s.Hex("#3FB65A")
	tintTeal   = s.Hex("#23B3A3")
	tintCyan   = s.Hex("#2AA7D8")
	tintGray   = s.Hex("#A3A3AB")
)

// tintBg is c as a soft wash behind an icon in that tint.
func tintBg(c s.Color, dark bool) s.Color {
	if dark {
		c.A = 46
	} else {
		c.A = 30
	}
	return c
}
