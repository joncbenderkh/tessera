// SPDX-License-Identifier: GPL-3.0-or-later

package palette

import (
	"image/color"
	"math"
	"slices"
	"strings"
	"testing"
)

func TestOKLCH(t *testing.T) {
	for _, tt := range []struct {
		l, c, h float64
		want    color.NRGBA
	}{
		{1, 0, 0, color.NRGBA{255, 255, 255, 255}},
		{0, 0, 0, color.NRGBA{0, 0, 0, 255}},
		{.627955, .257683, 29.2339, color.NRGBA{255, 0, 0, 255}}, // CSS red
		{.519752, .176858, 142.495, color.NRGBA{0, 128, 0, 255}}, // CSS green
		{.452014, .313214, 264.052, color.NRGBA{0, 0, 255, 255}}, // CSS blue
	} {
		got := OKLCH(tt.l, tt.c, tt.h)
		if !near(got, tt.want) {
			t.Errorf("oklch(%v %v %v) = %v, want %v", tt.l, tt.c, tt.h, got, tt.want)
		}
	}
}

func near(a, b color.NRGBA) bool {
	d := func(x, y uint8) bool { return max(x, y)-min(x, y) <= 1 }
	return d(a.R, b.R) && d(a.G, b.G) && d(a.B, b.B) && a.A == b.A
}

func TestParse(t *testing.T) {
	for _, tt := range []struct {
		in   string
		want color.NRGBA
	}{
		{"#fff", color.NRGBA{255, 255, 255, 255}},
		{"#1E1e2e", color.NRGBA{0x1e, 0x1e, 0x2e, 255}},
		{"#a1b", color.NRGBA{0xaa, 0x11, 0xbb, 255}},
		{"oklch(1 0 0)", color.NRGBA{255, 255, 255, 255}},
		{"oklch(62.7955% .257683 29.2339)", color.NRGBA{255, 0, 0, 255}},
		{"oklch( 0.519752  0.176858 142.495 )", color.NRGBA{0, 128, 0, 255}},
		{"oklch(.452014 .313214 -95.948)", color.NRGBA{0, 0, 255, 255}},
		{"oklch(.452014 .313214 3864.052)", color.NRGBA{0, 0, 255, 255}}, // ten turns more
		{"oklch(0.5 1 0)", OKLCH(.5, 1, 0)},
	} {
		got, err := Parse(tt.in)
		if err != nil || !near(got, tt.want) {
			t.Errorf("Parse(%q) = %v, %v; want %v", tt.in, got, err, tt.want)
		}
	}
	for _, in := range []string{
		"", "fff", "#ffff", "#fffffff", "#ggg", "#ffffff80", "red",
		"oklch(1 0)", "oklch(1 0 0 0)", "oklch(1 0 0 / 1)", "OKLCH(1 0 0)", "oklch(1,0,0)",
		"oklch(1.1 0 0)", "oklch(101% 0 0)", "oklch(-0.1 0 0)", "oklch(1 -0.1 0)",
		"oklch(1 0 0deg)", "oklch(0.5 1.01 0)", "oklch(0.5 1" + strings.Repeat("0", 400) + " 0)", "oklch(NaN 0 0)", "oklch(1 Inf 0)", "oklch(1 0 1e2)", "oklch(1 0x1 0)", "oklch(1 0 0) ", "oklch(1. 0 0)", "oklch(50.% 0 0)",
	} {
		if c, err := Parse(in); err == nil {
			t.Errorf("Parse(%q) = %v, want an error", in, c)
		}
	}
}

func TestParseHueTooLarge(t *testing.T) {
	_, err := Parse("oklch(0.5 0.1 1" + strings.Repeat("0", 400) + ")")
	if err == nil || !strings.Contains(err.Error(), "hue is too large") {
		t.Errorf("Parse with a 401-digit hue: %v, want it too large", err)
	}
}

func TestParseCommas(t *testing.T) {
	_, err := Parse("oklch(0.5, 0.1, 120)")
	if err == nil || !strings.Contains(err.Error(), "with spaces, not commas") {
		t.Errorf("Parse with commas: %v, want the commas named", err)
	}
}

// A hue too large to turn into radians is still a hue.
func TestParseHugeHue(t *testing.T) {
	huge, err := Parse("oklch(0.5 0.1 1" + strings.Repeat("0", 307) + ")")
	if err != nil {
		t.Fatal(err)
	}
	if want := OKLCH(.5, .1, math.Mod(1e307, 360)); huge != want {
		t.Errorf("a huge hue gave %v, want %v", huge, want)
	}
}

func TestContrast(t *testing.T) {
	black, white := color.NRGBA{A: 255}, color.NRGBA{255, 255, 255, 255}
	if r := Contrast(black, white); r < 20.99 || r > 21.01 {
		t.Errorf("black on white: %v, want 21", r)
	}
	if r := Contrast(white, white); r != 1 {
		t.Errorf("white on white: %v, want 1", r)
	}
}

func TestBuiltinsReadable(t *testing.T) {
	for name, p := range map[string]Palette{"light": Light, "dark": Dark} {
		if s := p.Shortfalls(); len(s) > 0 {
			t.Errorf("%s: %v", name, s)
		}
	}
}

// The built-in themes go past the warnings' bar (TESS-9): all text,
// accent too, is 4.5:1 on every background it is drawn on.
func TestBuiltinsContrast(t *testing.T) {
	for name, p := range map[string]Palette{"light": Light, "dark": Dark} {
		for _, text := range []string{"fg", "muted", "accent", "ok", "warn", "error"} {
			for _, on := range []string{"bg", "surface", "hover", "inset"} {
				if r := Contrast(*p.Token(text), *p.Token(on)); r < 4.5 {
					t.Errorf("%s: %s on %s is %.2f:1, want 4.5:1", name, text, on, r)
				}
			}
		}
	}
	// Light's white tiles need a window darker than the mockups' bg, and
	// firmer borders, to stand out as dark's do by their tones.
	if r := Contrast(Light.Surface, Light.Bg); r < 1.1 {
		t.Errorf("light: surface on bg is %.2f:1, want 1.1:1", r)
	}
	if r := Contrast(Light.Border, Light.Surface); r < 1.5 {
		t.Errorf("light: border on surface is %.2f:1, want 1.5:1", r)
	}
}

func TestShortfalls(t *testing.T) {
	p := Dark
	p.Muted = p.Surface
	p.Accent = OKLCH(.4, .14, 150)
	got := p.Shortfalls()
	var names []string
	for _, s := range got {
		names = append(names, s.Text+"/"+s.On)
	}
	if want := []string{"muted/bg", "muted/surface", "accent/bg", "accent/surface"}; !slices.Equal(names, want) {
		t.Fatalf("shortfalls %v, want %v", got, want)
	}
	if s := got[1].String(); s != "muted on surface has contrast 1.00:1, below 4.5:1" {
		t.Errorf("String() = %q", s)
	}
}

// A ratio is judged as shown, to two decimals rounded down: 4.497
// shows as 4.49, below 4.5.
func TestShortfallsRounding(t *testing.T) {
	var just color.NRGBA
	for g := 0; g < 256 && just.A == 0; g++ {
		for b := 0; b < 256; b++ {
			c := color.NRGBA{R: uint8(g), G: uint8(g), B: uint8(b), A: 255}
			if r := Contrast(c, Dark.Bg); r >= 4.495 && r < 4.5 {
				just = c
				break
			}
		}
	}
	if just.A == 0 {
		t.Fatal("no colour with contrast from 4.495 to 4.5 on bg")
	}
	p := Dark
	p.Fg, p.Surface = just, Dark.Bg
	got := p.Shortfalls()
	if len(got) != 2 || got[0].Text != "fg" || got[0].On != "bg" || got[0].Ratio != 4.49 {
		t.Errorf("shortfalls %v, want fg on bg and surface at 4.49", got)
	}
}

func TestTokens(t *testing.T) {
	var p Palette
	seen := map[*color.NRGBA]bool{}
	for _, name := range Tokens() {
		c := p.Token(name)
		if c == nil || seen[c] {
			t.Errorf("token %q: %p", name, c)
		}
		seen[c] = true
	}
	if p.Token("nope") != nil {
		t.Error("unknown token found")
	}
}

// A number that is not a plain decimal is reported as such, not as out
// of range.
func TestParseNotDecimal(t *testing.T) {
	for in, want := range map[string]string{
		"oklch(5. .1 30)":  "lightness must be a plain decimal",
		"oklch(1e-1 0 0)":  "lightness must be a plain decimal",
		"oklch(.5 1e-1 0)": "chroma must be a plain decimal",
		"oklch(1.1 0 0)":   "lightness must be from 0 to 1",
		"oklch(.5 1.01 0)": "chroma must be from 0 to 1",
	} {
		if _, err := Parse(in); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Parse(%q) = %v; want %q", in, err, want)
		}
	}
}
