// SPDX-License-Identifier: GPL-3.0-or-later

// Package theme holds the host's design tokens: the palette a theme
// draws with and the spacing, radius, and type scales of the mockups in
// docs/design.
package theme

import (
	"embed"
	"image/color"
	"sync"

	"gioui.org/font"
	"gioui.org/font/gofont"
	"gioui.org/font/opentype"
	"gioui.org/text"
	"gioui.org/unit"

	"github.com/joncbenderkh/tessera/internal/palette"
)

// Palette is one theme's colours; see package palette.
type Palette = palette.Palette

// Light and Dark are the built-in palettes.
var (
	Light = palette.Light
	Dark  = palette.Dark
)

// Scrim dims the window behind a dialog.
var Scrim = color.NRGBA{A: 153}

// Spacing, radius, and type scales, in dp and sp.
const (
	Space4  unit.Dp = 4
	Space8  unit.Dp = 8
	Space12 unit.Dp = 12
	Space16 unit.Dp = 16
	Space24 unit.Dp = 24

	RadiusSmall unit.Dp = 5
	RadiusLarge unit.Dp = 8

	// TextMin is the text floor; no host text is smaller.
	TextMin   unit.Sp = 12
	TextSmall unit.Sp = 13
	// TextBase is body text: buttons and the window's default.
	TextBase  unit.Sp = 14
	TextBody  unit.Sp = 15
	TextValue unit.Sp = 36
	// TextStat is the stat size for compact tiles.
	TextStat unit.Sp = 24
	// TextDialog and TextBrand are the dialog title and the app name.
	TextDialog unit.Sp = 17
	TextBrand  unit.Sp = 18
	// TextIcon is the glyph size of icon buttons.
	TextIcon unit.Sp = 16
)

// Faces. Both are the embedded Fira Code: the user chose its look for
// all text (TESS-11), so Mono stays a name of its own only for where
// the mockups ask for monospace.
var (
	Body = font.Font{Typeface: firaName + ", monospace"}
	Mono = font.Font{Typeface: firaName + ", monospace"}
)

// firaName names the embedded faces. It is not "Fira Code", so an installed
// Fira Code, whose Regular is the light weight these replace, cannot
// match first.
const firaName = "Tessera Fira Code"

// Theme is a palette with the shaper that sets its text.
type Theme struct {
	Palette
	Shaper *text.Shaper
	Dark   bool
}

// firaFiles are Fira Code's SemiBold and Bold (SIL OFL 1.1,
// fonts/OFL.txt), embedded so every machine draws the same weights:
// Gio cannot pick a weight from a variable font, which is what a system
// is likely to have.
//
//go:embed fonts/FiraCode-*.ttf
var firaFiles embed.FS

// faceWeights maps each embedded file to the weights it draws. They are
// two steps heavier than the files' own: Gio draws small text without
// hinting, which makes Regular too faint. Gio falls back to Normal for
// a weight with no exact face, so Bold also fills Medium and SemiBold.
var faceWeights = []struct {
	file    string
	weights []font.Weight
}{
	{"FiraCode-SemiBold.ttf", []font.Weight{font.Normal}},
	{"FiraCode-Bold.ttf", []font.Weight{font.Medium, font.SemiBold, font.Bold}},
}

// fira parses firaFiles once into a face per weight.
var fira = sync.OnceValue(func() []font.FontFace {
	var faces []font.FontFace
	for _, fw := range faceWeights {
		data, err := firaFiles.ReadFile("fonts/" + fw.file)
		if err != nil {
			panic(err)
		}
		parsed, err := opentype.ParseCollection(data)
		if err != nil {
			panic("theme: " + fw.file + ": " + err.Error())
		}
		for _, f := range parsed {
			f.Font.Typeface = firaName
			for _, w := range fw.weights {
				f.Font.Weight = w
				faces = append(faces, f)
			}
		}
	}
	return faces
})

// NewShaper returns a shaper with Fira Code, which Body and Mono name
// first, and the Go fonts to fall back to. With systemFonts false it
// uses nothing else, so text measures the same on every machine, as
// tests need; with it true, system fonts cover the scripts those lack.
func NewShaper(systemFonts bool) *text.Shaper {
	opts := []text.ShaperOption{text.WithCollection(append(fira(), gofont.Collection()...))}
	if !systemFonts {
		opts = append(opts, text.NoSystemFonts())
	}
	return text.NewShaper(opts...)
}

// New returns the dark or light built-in theme.
func New(dark bool, shaper *text.Shaper) *Theme {
	p := Light
	if dark {
		p = Dark
	}
	return &Theme{Palette: p, Shaper: shaper, Dark: dark}
}
