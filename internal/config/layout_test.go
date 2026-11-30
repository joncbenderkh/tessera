// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

// grid is a config two columns wide holding panels given as
// "id x y w h", with a "-" after the id for a disabled one.
func grid(t *testing.T, panels ...string) Config {
	t.Helper()
	c := Default()
	c.Grid.Columns = 2
	for _, s := range panels {
		var p Panel
		f := strings.Fields(s)
		if f[1] == "-" {
			off := false
			p.Enabled = &off
			f = append(f[:1], f[2:]...)
		}
		if _, err := fmt.Sscan(strings.Join(f, " "), &p.ID, &p.X, &p.Y, &p.W, &p.H); err != nil {
			t.Fatal(err)
		}
		p.Plugin = "clock"
		c.Panels = append(c.Panels, p)
	}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	return c
}

// places is the panels as "id x y w h", in the config's order, with a
// "-" after a disabled one's id.
func places(c Config) string {
	var out []string
	for _, p := range c.Panels {
		id := p.ID
		if !p.IsEnabled() {
			id += " -"
		}
		out = append(out, fmt.Sprintf("%s %d %d %d %d", id, p.X, p.Y, p.W, p.H))
	}
	return strings.Join(out, ", ")
}

func TestPlace(t *testing.T) {
	for _, tc := range []struct {
		name       string
		panels     []string
		id         string
		x, y, w, h int
		want       string
	}{
		{"up pushes down", []string{"a 0 0 1 1", "b 0 1 1 1"}, "b", 0, 0, 1, 1, "a 0 1 1 1, b 0 0 1 1"},
		{"down pushes down", []string{"a 0 0 1 1", "b 0 1 1 1"}, "a", 0, 1, 1, 1, "a 0 1 1 1, b 0 2 1 1"},
		{"pushed panels push in turn", []string{"a 0 0 1 1", "b 0 1 1 1", "c 0 2 1 1"}, "a", 0, 0, 1, 2, "a 0 0 1 2, b 0 2 1 1, c 0 3 1 1"},
		{"across pushes down", []string{"a 0 0 1 1", "b 1 0 1 1"}, "a", 1, 0, 1, 1, "a 1 0 1 1, b 1 1 1 1"},
		{"into a free column", []string{"a 0 0 1 1", "b 0 1 1 1"}, "b", 1, 0, 1, 1, "a 0 0 1 1, b 1 0 1 1"},
		{"gaps stay", []string{"a 0 0 1 1"}, "a", 0, 7, 1, 1, "a 0 7 1 1"},
		{"the rest stay", []string{"a 0 0 1 1", "b 1 4 1 1"}, "a", 0, 0, 1, 2, "a 0 0 1 2, b 1 4 1 1"},
		{"wider pushes down", []string{"a 0 0 1 1", "b 1 0 1 1"}, "a", 0, 0, 2, 1, "a 0 0 2 1, b 1 1 1 1"},
		{"up and left", []string{"t 0 0 1 1", "a 1 1 1 1"}, "a", 0, 0, 2, 2, "t 0 2 1 1, a 0 0 2 2"},
		{"clamped to the grid", []string{"a 0 0 1 1"}, "a", 5, 0, 9, 0, "a 0 0 2 1"},
		{"disabled stay", []string{"off - 0 0 2 2", "a 0 2 1 1"}, "a", 1, 0, 1, 1, "off - 0 0 2 2, a 1 0 1 1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := grid(t, tc.panels...)
			if err := c.Place(tc.id, tc.x, tc.y, tc.w, tc.h); err != nil {
				t.Fatal(err)
			}
			if got := places(c); got != tc.want {
				t.Errorf("Place = %s, want %s", got, tc.want)
			}
			if err := c.Validate(); err != nil {
				t.Error(err)
			}
		})
	}
}

func TestPlaceRefusesMissingAndDisabledPanels(t *testing.T) {
	c := grid(t, "off - 0 0 1 1")
	for _, id := range []string{"off", "gone"} {
		if err := c.Place(id, 0, 0, 1, 1); !errors.Is(err, ErrNoPanel) {
			t.Errorf("Place(%q) = %v, want ErrNoPanel", id, err)
		}
	}
}

func TestPlaceRefusesPastTheLastRow(t *testing.T) {
	c := grid(t, "a 0 0 1 1", "b 0 1 1 1")
	if err := c.Place("a", 0, 0, 1, MaxRows); err == nil {
		t.Errorf("Place = %s, want an error", places(c))
	}
}

func TestStep(t *testing.T) {
	for _, tc := range []struct {
		name   string
		panels []string
		dx, dy int
		want   string
	}{
		{"down", []string{"a 0 0 1 1"}, 0, 1, "a 0 1 1 1"},
		{"down past a panel", []string{"a 0 0 1 1", "b 0 1 1 2", "c 0 3 1 1"}, 0, 1, "a 0 3 1 1, b 0 1 1 2, c 0 4 1 1"},
		{"up", []string{"a 0 2 1 1"}, 0, -1, "a 0 1 1 1"},
		{"up past a panel", []string{"b 0 1 1 2", "a 0 3 1 1"}, 0, -1, "b 0 1 1 2, a 0 0 1 1"},
		{"up onto a panel with no room above", []string{"b 0 0 1 2", "a 0 2 1 1"}, 0, -1, "b 0 1 1 2, a 0 0 1 1"},
		{"up onto a panel with a panel above it", []string{"c 0 0 1 1", "b 0 1 1 1", "a 0 2 1 1"}, 0, -1, "c 0 0 1 1, b 0 2 1 1, a 0 1 1 1"},
		{"up onto a panel with a panel just above it", []string{"c 0 1 1 1", "b 0 2 1 1", "a 0 3 1 1"}, 0, -1, "c 0 1 1 1, b 0 3 1 1, a 0 2 1 1"},
		{"down past one panel only", []string{"a 0 0 1 2", "b 0 2 1 1", "c 0 3 1 1"}, 0, 1, "a 0 3 1 2, b 0 2 1 1, c 0 5 1 1"},
		{"up at the top stays", []string{"a 0 0 1 1", "b 1 0 1 1"}, 0, -1, "a 0 0 1 1, b 1 0 1 1"},
		{"right", []string{"a 0 0 1 1"}, 1, 0, "a 1 0 1 1"},
		{"right pushes down", []string{"a 0 0 1 1", "b 1 0 1 1"}, 1, 0, "a 1 0 1 1, b 1 1 1 1"},
		{"left at the edge stays", []string{"a 0 0 1 1"}, -1, 0, "a 0 0 1 1"},
		{"only its columns count", []string{"a 0 0 1 1", "b 1 1 1 1"}, 0, 1, "a 0 1 1 1, b 1 1 1 1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := grid(t, tc.panels...)
			if err := c.Step("a", tc.dx, tc.dy); err != nil {
				t.Fatal(err)
			}
			if got := places(c); got != tc.want {
				t.Errorf("Step = %s, want %s", got, tc.want)
			}
		})
	}
}

func TestResize(t *testing.T) {
	for _, tc := range []struct {
		name   string
		panels []string
		dw, dh int
		want   string
	}{
		{"wider pushes down", []string{"a 0 0 1 1", "b 1 0 1 1"}, 1, 0, "a 0 0 2 1, b 1 1 1 1"},
		{"taller", []string{"a 0 0 1 1", "b 0 1 1 1"}, 0, 1, "a 0 0 1 2, b 0 2 1 1"},
		{"wider pushes a tall panel down", []string{"b 0 0 1 1", "a 0 1 1 1", "t 1 0 1 3"}, 1, 0, "b 0 0 1 1, a 0 1 2 1, t 1 2 1 3"},
		{"no wider than the grid's edge", []string{"a 1 0 1 1"}, 1, 0, "a 1 0 1 1"},
		{"no smaller than a cell", []string{"a 0 0 1 1"}, -1, -1, "a 0 0 1 1"},
		{"where it is", []string{"a 0 3 1 1"}, 1, 0, "a 0 3 2 1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := grid(t, tc.panels...)
			if err := c.Resize("a", tc.dw, tc.dh); err != nil {
				t.Fatal(err)
			}
			if got := places(c); got != tc.want {
				t.Errorf("Resize = %s, want %s", got, tc.want)
			}
		})
	}
	c := grid(t, "off - 0 0 1 1")
	if err := c.Resize("off", 1, 0); !errors.Is(err, ErrNoPanel) {
		t.Errorf("Resize(off) = %v, want ErrNoPanel", err)
	}
}

func TestSetEnabled(t *testing.T) {
	c := grid(t, "a 0 0 1 1", "b 0 1 1 1")
	if err := c.SetEnabled("a", false); err != nil {
		t.Fatal(err)
	}
	if got, want := places(c), "a - 0 0 1 1, b 0 1 1 1"; got != want {
		t.Errorf("disabled: %s, want %s", got, want)
	}
	if err := c.SetEnabled("a", true); err != nil {
		t.Fatal(err)
	}
	if got, want := places(c), "a 0 0 1 1, b 0 1 1 1"; got != want {
		t.Errorf("enabled again: %s, want %s", got, want)
	}
	if c.Panels[0].Enabled != nil {
		t.Errorf("enabled: %v, want the field dropped", *c.Panels[0].Enabled)
	}
	// Back to its cells, with the panel moved into them pushed down.
	if err := c.SetEnabled("a", false); err != nil {
		t.Fatal(err)
	}
	if err := c.Place("b", 0, 0, 1, 1); err != nil {
		t.Fatal(err)
	}
	if err := c.SetEnabled("a", true); err != nil {
		t.Fatal(err)
	}
	if got, want := places(c), "a 0 0 1 1, b 0 1 1 1"; got != want {
		t.Errorf("enabled onto b: %s, want %s", got, want)
	}
	if err := c.Validate(); err != nil {
		t.Error(err)
	}
	// A panel added meanwhile stays put (TESS-8).
	c = grid(t, "b 1 0 1 1", "a 0 1 2 1")
	if err := c.SetEnabled("b", false); err != nil {
		t.Fatal(err)
	}
	if err := c.Add("c", "clock"); err != nil {
		t.Fatal(err)
	}
	if err := c.SetEnabled("b", true); err != nil {
		t.Fatal(err)
	}
	if got, want := places(c), "b 1 0 1 1, a 0 1 2 1, c 0 0 1 1"; got != want {
		t.Errorf("enabled after Add: %s, want %s", got, want)
	}
	// The rows the file leaves free stay free.
	c = grid(t, "a 0 0 1 1", "b 0 10 1 1", "c 0 20 1 1")
	if err := c.SetEnabled("b", false); err != nil {
		t.Fatal(err)
	}
	if err := c.SetEnabled("b", true); err != nil {
		t.Fatal(err)
	}
	if got, want := places(c), "a 0 0 1 1, b 0 10 1 1, c 0 20 1 1"; got != want {
		t.Errorf("enabled between: %s, want %s", got, want)
	}
	if err := c.SetEnabled("gone", true); !errors.Is(err, ErrNoPanel) {
		t.Errorf("SetEnabled(gone) = %v, want ErrNoPanel", err)
	}
}

func TestSetEnabledRefusesPastTheLastRow(t *testing.T) {
	c := grid(t, "a 0 0 1 1", fmt.Sprintf("b 0 1 1 %d", MaxRows-1))
	if err := c.SetEnabled("a", false); err != nil {
		t.Fatal(err)
	}
	if err := c.Place("b", 0, 0, 1, MaxRows); err != nil {
		t.Fatal(err)
	}
	if err := c.SetEnabled("a", true); err == nil {
		t.Errorf("SetEnabled = %s, want an error", places(c))
	}
}

func TestAdd(t *testing.T) {
	c := grid(t, "clock 0 0 1 2", "b 1 0 1 1")
	id := c.NewID("clock")
	if id != "clock-2" {
		t.Errorf("NewID = %q, want clock-2", id)
	}
	if err := c.Add(id, "clock"); err != nil {
		t.Fatal(err)
	}
	if got, want := places(c), "clock 0 0 1 2, b 1 0 1 1, clock-2 1 1 1 1"; got != want {
		t.Errorf("Add = %s, want %s", got, want)
	}
	if err := c.Add(id, "clock"); err == nil {
		t.Error("Add of an existing id succeeded")
	}
	if id := c.NewID("notes"); id != "notes" {
		t.Errorf("NewID = %q, want notes", id)
	}
	// A gap left free is filled first.
	c = grid(t, "a 1 1 1 1")
	if err := c.Add("g", "clock"); err != nil {
		t.Fatal(err)
	}
	if got, want := places(c), "a 1 1 1 1, g 0 0 1 1"; got != want {
		t.Errorf("Add into a gap = %s, want %s", got, want)
	}
	c = grid(t, "clock 0 0 1 2", "b 1 0 1 1", "clock-2 1 1 1 1")
	// A full grid gets a new row.
	if err := c.Add("full", "clock"); err != nil {
		t.Fatal(err)
	}
	if got, want := places(c), "clock 0 0 1 2, b 1 0 1 1, clock-2 1 1 1 1, full 0 2 1 1"; got != want {
		t.Errorf("Add to a full grid = %s, want %s", got, want)
	}
}
