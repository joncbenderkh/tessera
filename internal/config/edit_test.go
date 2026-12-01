// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestEdit(t *testing.T) {
	refused := errors.New("refused")
	for _, tc := range []struct {
		name    string
		change  Change
		changed bool
		err     bool
	}{
		{"moves a panel", func(c *Config) error { return c.Place("c", 3, 3, 1, 1) }, true, false},
		{"changes nothing", func(c *Config) error { return c.Place("c", 0, 1, 1, 1) }, false, false},
		{"puts back what was there", func(c *Config) error {
			if err := c.Place("c", 3, 3, 1, 1); err != nil {
				return err
			}
			return c.Place("c", 0, 1, 1, 1)
		}, false, false},
		{"returns an error", func(c *Config) error { return refused }, false, true},
		{"leaves an invalid config", func(c *Config) error {
			c.Panels[0].X = 9 // past the grid's 4 columns
			return nil
		}, false, true},
		{"empties a map", func(c *Config) error {
			c.Panels[0].Narrow = map[int]Spot{}
			return nil
		}, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := four(t)
			want := c.clone()
			next, changed, err := Edit(c, tc.change)
			if changed != tc.changed || (err != nil) != tc.err {
				t.Errorf("changed %t, err %v; want changed %t, err %t", changed, err, tc.changed, tc.err)
			}
			if !reflect.DeepEqual(c, want) {
				t.Errorf("the config given became %+v", c)
			}
			if !changed && !reflect.DeepEqual(next, c) {
				t.Errorf("no change, but returned %+v", next)
			}
		})
	}
}

// A change made through Edit shares nothing with the config given:
// settings, enabled state and spots included.
func TestEditSharesNothing(t *testing.T) {
	c := four(t)
	off := false
	c.Panels[0].Enabled = &off
	c.Panels[0].Settings = Settings{"zone": map[string]any{"name": "UTC"}}
	c.Panels[1].Narrow = map[int]Spot{2: {X: 0, Y: 0, W: 1, H: 1}}
	if err := c.AddLayout("Focus"); err != nil {
		t.Fatal(err)
	}
	want := c.clone()
	if _, _, err := Edit(c, func(n *Config) error {
		*n.Panels[0].Enabled = true
		n.Panels[0].Settings["zone"].(map[string]any)["name"] = "Asia/Tokyo"
		n.Panels[1].Narrow[2] = Spot{X: 1, Y: 0, W: 1, H: 1}
		n.Layouts[0].Panels[2].Y = 5
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(c, want) {
		t.Errorf("the config given became %+v, want %+v", c, want)
	}
}

// Edit checks the settings a change alters, but not those it leaves as
// they were, which were checked when read: a long note costs a drag
// nothing.
func TestEditChecksChangedSettingsOnly(t *testing.T) {
	c := four(t)
	if err := c.AddLayout("Focus"); err != nil {
		t.Fatal(err)
	}
	// A value Validate refuses, as if it had slipped past it: kept, it
	// is not checked again; changed to, it is refused.
	bad := Settings{"n": int64(1) << 62}
	c.Panels[0].Settings = bad
	c.Layouts[0].Panels[1].Settings = bad
	if err := c.Validate(); err == nil {
		t.Fatal("Validate took a number past what a plugin receives exactly")
	}
	if _, changed, err := Edit(c, func(c *Config) error { return c.Place("c", 3, 3, 1, 1) }); err != nil || !changed {
		t.Errorf("a move checked settings it left alone: %t, %v", changed, err)
	}
	if _, _, err := Edit(c, func(c *Config) error { return c.SetSettings("c", bad) }); err == nil {
		t.Error("settings changed to a value Validate refuses were taken")
	}
	// Single layout: the same.
	d := four(t)
	d.Panels[0].Settings = bad
	if _, _, err := Edit(d, func(c *Config) error { return c.Place("c", 3, 3, 1, 1) }); err != nil {
		t.Errorf("single layout: %v", err)
	}
}

// TestEditNoOpKeepsSettings: a change that alters nothing is not a
// change, whatever the settings hold: the copy keeps each value's type,
// and nil where it was nil.
func TestEditNoOpKeepsSettings(t *testing.T) {
	for name, s := range map[string]Settings{
		"nested settings": {"n": Settings{"x": "y"}},
		"nil list":        {"l": []any(nil)},
		"nil map":         {"m": map[string]any(nil)},
		"nested list":     {"l": []any{map[string]any{"x": []any{"y"}}}},
	} {
		c := four(t)
		c.Panels[0].Settings = s
		if _, changed, err := Edit(c, func(*Config) error { return nil }); err != nil || changed {
			t.Errorf("%s: a change that alters nothing: changed %t, %v", name, changed, err)
		}
	}
}

// BenchmarkEdit is a drag's frame: a move on 30 panels with long
// settings, in two layouts. Edit checks no settings the move leaves
// alone, so it stays well under a millisecond however long they are.
func BenchmarkEdit(b *testing.B) {
	c := Default()
	c.Grid.Columns = 6
	note := strings.Repeat("A line of a long note. ", 400) // about 9 KB
	for i := range 30 {
		c.Panels = append(c.Panels, Panel{ID: fmt.Sprint("p", i), Plugin: "notes", X: i % 6, Y: i / 6 * 2, W: 1, H: 2,
			Settings: Settings{"title": "Note", "body": note}})
	}
	if err := c.AddLayout("Focus"); err != nil {
		b.Fatal(err)
	}
	if err := c.Validate(); err != nil {
		b.Fatal(err)
	}
	for b.Loop() {
		if _, _, err := Edit(c, func(c *Config) error { return c.Place("p0", 0, 20, 1, 2) }); err != nil {
			b.Fatal(err)
		}
	}
}
