// SPDX-License-Identifier: GPL-3.0-or-later

package theme

import (
	"testing"

	"gioui.org/font"
	"gioui.org/text"
	"golang.org/x/image/math/fixed"
)

// shape returns s's glyphs set in Body at weight w, 13 px to the em.
func shape(sh *text.Shaper, s string, w font.Weight) []text.Glyph {
	f := Body
	f.Weight = w
	sh.LayoutString(text.Parameters{Font: f, PxPerEm: fixed.I(13), MaxLines: 1, MaxWidth: 1 << 24}, s)
	var gs []text.Glyph
	for g, ok := sh.NextGlyph(); ok; g, ok = sh.NextGlyph() {
		gs = append(gs, g)
	}
	return gs
}

// face is the face the shaper picked for s at weight w. Gio keys glyph
// ids by face, so the high bits differ between faces.
func face(sh *text.Shaper, s string, w font.Weight) text.GlyphID {
	return shape(sh, s, w)[0].ID >> 48
}

// Body text is drawn in the SemiBold file, and Medium and heavier in
// Bold: Regular is too faint without hinting.
func TestFaceWeights(t *testing.T) {
	sh := NewShaper(false)
	normal := face(sh, "C", font.Normal)
	bold := face(sh, "C", font.Bold)
	if normal == bold {
		t.Fatal("Normal and Bold draw in the same face")
	}
	for _, w := range []font.Weight{font.Medium, font.SemiBold} {
		if got := face(sh, "C", w); got != bold {
			t.Errorf("%v draws in face %d, not Bold's %d", w, got, bold)
		}
	}
	for _, ff := range fira() {
		if ff.Font.Typeface != firaName {
			t.Errorf("an embedded face is %q, not %q", ff.Font.Typeface, firaName)
		}
	}
}

// Digits keep one width, so a changing number keeps its width.
func TestTabularDigits(t *testing.T) {
	sh := NewShaper(false)
	width := func(s string) (x fixed.Int26_6) {
		for _, g := range shape(sh, s, font.Normal) {
			x += g.Advance
		}
		return x
	}
	if a, b := width("11.1"), width("88.8"); a != b {
		t.Errorf("11.1 is %v wide, 88.8 is %v", a, b)
	}
}

// With system fonts, the embedded faces still win: an installed Fira
// Code must not draw Body in its light Regular. Faces are numbered in
// the order they load, embedded first, so a system face would differ.
// Only a machine with Fira Code installed can catch a regression here.
func TestEmbeddedBeatsSystem(t *testing.T) {
	want := face(NewShaper(false), "C", font.Normal)
	if got := face(NewShaper(true), "C", font.Normal); got != want {
		t.Errorf("with system fonts, Body draws in face %d, not the embedded %d", got, want)
	}
}
