// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"strings"
	"testing"
)

// four is a config four columns wide: a 0 0 2 1, b 2 0 2 2, c 0 1 1 1.
func four(t *testing.T) Config {
	t.Helper()
	c := Default()
	c.Grid.Columns = 4
	c.Panels = []Panel{
		{ID: "a", Plugin: "clock", X: 0, Y: 0, W: 2, H: 1},
		{ID: "b", Plugin: "clock", X: 2, Y: 0, W: 2, H: 2},
		{ID: "c", Plugin: "clock", X: 0, Y: 1, W: 1, H: 1},
	}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	return c
}

// arrange saves where the panels flow at columns as its arrangement,
// as the first change there does.
func arrange(c *Config, columns int) error {
	return c.RestoreArrangement(columns, shownSpots(c.At(columns)))
}

// shownSpots is each enabled panel's place in v.
func shownSpots(v Config) map[string]Spot {
	spots := map[string]Spot{}
	for _, p := range v.Panels {
		if p.IsEnabled() {
			spots[p.ID] = p.spot()
		}
	}
	return spots
}

func TestAtFlowsWithoutAnArrangement(t *testing.T) {
	c := four(t)
	if got := places(c.At(4)); got != places(c) {
		t.Errorf("At(4) = %s, want the config's own", got)
	}
	if got, want := places(c.At(2)), "a 0 0 2 1, b 0 1 2 2, c 0 3 1 1"; got != want {
		t.Errorf("At(2) = %s, want %s", got, want)
	}
	if got, want := places(c.At(1)), "a 0 0 1 1, b 0 1 1 2, c 0 3 1 1"; got != want {
		t.Errorf("At(1) = %s, want %s", got, want)
	}
	if c.At(2).Grid.Columns != 2 || c.Grid.Columns != 4 {
		t.Errorf("At(2) has %d columns and leaves the config %d, want 2 and 4", c.At(2).Grid.Columns, c.Grid.Columns)
	}
}

func TestInArrangementKeepsEveryPanelsSpot(t *testing.T) {
	c := four(t)
	if err := c.InArrangement(2, func(v *Config) error { return v.Place("c", 1, 0, 1, 1) }); err != nil {
		t.Fatal(err)
	}
	if got := places(c); got != places(four(t)) {
		t.Errorf("the full grid became %s, want it unchanged", got)
	}
	// c lands beside a, which is pushed below it; b below a.
	want := "a 0 1 2 1, b 0 2 2 2, c 1 0 1 1"
	if got := places(c.At(2)); got != want {
		t.Errorf("At(2) = %s, want %s", got, want)
	}
	for _, p := range c.Panels {
		if _, ok := p.Narrow[2]; !ok {
			t.Errorf("panel %q has no spot for 2 columns", p.ID)
		}
	}
	if !c.Arranged(2) || c.Arranged(1) {
		t.Errorf("Arranged(2), Arranged(1) = %t, %t, want true, false", c.Arranged(2), c.Arranged(1))
	}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	data, err := Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	back, err := Parse(data)
	if err != nil {
		t.Fatalf("%v\n%s", err, data)
	}
	if got := places(back.At(2)); got != want {
		t.Errorf("read back, At(2) = %s, want %s", got, want)
	}
	if !strings.Contains(string(data), "    narrow:\n      2: {x: 1, y: 0, w: 1, h: 1}\n") {
		t.Errorf("Marshal wrote\n%s\nwant c's narrow spot as a flow mapping", data)
	}
}

// Through Edit, a change to an arrangement leaves the config given as
// it was.
func TestInArrangementThroughEditLeavesTheGivenConfigAlone(t *testing.T) {
	c := four(t)
	if err := c.InArrangement(2, func(v *Config) error { return v.Place("c", 1, 0, 1, 1) }); err != nil {
		t.Fatal(err)
	}
	before := places(c.At(2))
	next, changed, err := Edit(c, func(c *Config) error {
		return c.InArrangement(2, func(v *Config) error { return v.Place("c", 0, 5, 1, 1) })
	})
	if err != nil || !changed {
		t.Fatalf("changed %t, err %v", changed, err)
	}
	if got := places(c.At(2)); got != before {
		t.Errorf("the edit moved the original's spots: %s, want %s", got, before)
	}
	if got := places(next.At(2)); got == before {
		t.Errorf("the edit moved nothing: %s", got)
	}
}

func TestAtPlacesPanelsWithoutASpotInTheFirstGap(t *testing.T) {
	c := four(t)
	if err := c.InArrangement(2, func(v *Config) error { return v.Place("c", 1, 4, 1, 1) }); err != nil {
		t.Fatal(err)
	}
	if err := c.Add("d", "clock"); err != nil {
		t.Fatal(err)
	}
	// a 0 0 2 1, b 0 1 2 2, c 1 4: the first gap is 0 3.
	if got, want := places(c.At(2)), "a 0 0 2 1, b 0 1 2 2, c 1 4 1 1, d 0 3 1 1"; got != want {
		t.Errorf("At(2) = %s, want %s", got, want)
	}
}

func TestSetEnabledPushesDownInEachArrangement(t *testing.T) {
	c := four(t)
	if err := arrange(&c, 2); err != nil {
		t.Fatal(err)
	}
	if err := c.SetEnabled("a", false); err != nil {
		t.Fatal(err)
	}
	if err := c.InArrangement(2, func(v *Config) error { return v.Place("c", 0, 0, 1, 1) }); err != nil {
		t.Fatal(err)
	}
	if err := c.SetEnabled("a", true); err != nil {
		t.Fatal(err)
	}
	// a goes back to its spot; c, there now, moves below it, and b
	// below c.
	if got, want := places(c.At(2)), "a 0 0 2 1, b 0 2 2 2, c 0 1 1 1"; got != want {
		t.Errorf("At(2) = %s, want %s", got, want)
	}
	if err := c.Validate(); err != nil {
		t.Error(err)
	}
}

func TestUnarrange(t *testing.T) {
	c := four(t)
	if err := c.InArrangement(2, func(v *Config) error { return v.Place("c", 1, 4, 1, 1) }); err != nil {
		t.Fatal(err)
	}
	if err := arrange(&c, 1); err != nil {
		t.Fatal(err)
	}
	c.Unarrange(2)
	if c.Arranged(2) || !c.Arranged(1) {
		t.Errorf("Arranged(2), Arranged(1) = %t, %t, want false, true", c.Arranged(2), c.Arranged(1))
	}
	c.Unarrange(1)
	for _, p := range c.Panels {
		if p.Narrow != nil {
			t.Errorf("panel %q keeps narrow %v", p.ID, p.Narrow)
		}
	}
}

func TestParseNarrow(t *testing.T) {
	const head = "version: 1\ngrid: {columns: 3, row_height: 180}\npanels:\n"
	for _, tc := range []struct{ name, panels, err string }{
		{"valid", "  - {id: a, plugin: clock, x: 0, y: 0, w: 3, h: 1, narrow: {2: {x: 0, y: 0, w: 2, h: 1}}}\n", ""},
		{"empty", "  - {id: a, plugin: clock, x: 0, y: 0, w: 1, h: 1, narrow: {}}\n", ""},
		{"all columns", "  - {id: a, plugin: clock, x: 0, y: 0, w: 1, h: 1, narrow: {3: {x: 0, y: 0, w: 1, h: 1}}}\n", "narrow 3"},
		{"zero", "  - {id: a, plugin: clock, x: 0, y: 0, w: 1, h: 1, narrow: {0: {x: 0, y: 0, w: 1, h: 1}}}\n", "narrow 0"},
		{"too wide", "  - {id: a, plugin: clock, x: 0, y: 0, w: 1, h: 1, narrow: {2: {x: 1, y: 0, w: 2, h: 1}}}\n", "does not fit 2 columns"},
		{"empty spot", "  - {id: a, plugin: clock, x: 0, y: 0, w: 1, h: 1, narrow: {2: {x: 0, y: 0, w: 0, h: 1}}}\n", "at least 1"},
		{"twice", "  - {id: a, plugin: clock, x: 0, y: 0, w: 1, h: 1, narrow: {2: {x: 0, y: 0, w: 1, h: 1}, 2: {x: 1, y: 0, w: 1, h: 1}}}\n", "already defined"},
		{"octal", "  - {id: a, plugin: clock, x: 0, y: 0, w: 1, h: 1, narrow: {02: {x: 0, y: 0, w: 1, h: 1}}}\n", "decimal"},
		{"hex", "  - {id: a, plugin: clock, x: 0, y: 0, w: 1, h: 1, narrow: {0x2: {x: 0, y: 0, w: 1, h: 1}}}\n", "decimal"},
		{"not a count", "  - {id: a, plugin: clock, x: 0, y: 0, w: 1, h: 1, narrow: {two: {x: 0, y: 0, w: 1, h: 1}}}\n", "decimal"},
		{"unknown field", "  - {id: a, plugin: clock, x: 0, y: 0, w: 1, h: 1, narrow: {2: {x: 0, y: 0, w: 1, h: 1, z: 1}}}\n", "unknown"},
		{"overlap", "  - {id: a, plugin: clock, x: 0, y: 0, w: 1, h: 1, narrow: {2: {x: 0, y: 0, w: 2, h: 1}}}\n  - {id: b, plugin: clock, x: 1, y: 0, w: 1, h: 1, narrow: {2: {x: 1, y: 0, w: 1, h: 1}}}\n", "overlaps"},
		{"overlap disabled", "  - {id: a, plugin: clock, x: 0, y: 0, w: 1, h: 1, narrow: {2: {x: 0, y: 0, w: 2, h: 1}}}\n  - {id: b, plugin: clock, enabled: false, x: 1, y: 0, w: 1, h: 1, narrow: {2: {x: 1, y: 0, w: 1, h: 1}}}\n", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, err := Parse([]byte(head + tc.panels))
			switch {
			case tc.err == "" && err != nil:
				t.Fatal(err)
			case tc.err != "" && (err == nil || !strings.Contains(err.Error(), tc.err)):
				t.Fatalf("err = %v, want one with %q", err, tc.err)
			}
			if err == nil && tc.name == "empty" && c.Panels[0].Narrow != nil {
				t.Errorf("narrow: {} read as %#v, want nil", c.Panels[0].Narrow)
			}
		})
	}
}

func TestAddLayoutCopiesSpots(t *testing.T) {
	c := four(t)
	if err := arrange(&c, 2); err != nil {
		t.Fatal(err)
	}
	if err := c.AddLayout("Copy"); err != nil {
		t.Fatal(err)
	}
	if err := c.InArrangement(2, func(v *Config) error { return v.Place("c", 1, 4, 1, 1) }); err != nil {
		t.Fatal(err)
	}
	if err := c.ShowLayout(DefaultLayout); err != nil {
		t.Fatal(err)
	}
	if got, want := places(c.At(2)), "a 0 0 2 1, b 0 1 2 2, c 0 3 1 1"; got != want {
		t.Errorf("the original's At(2) = %s, want %s: the copy shares its spots", got, want)
	}
}

// Enabling a panel saves no spot for a panel that had none there: it
// still goes to the first gap.
func TestSetEnabledLeavesPanelsWithoutASpotUnsaved(t *testing.T) {
	c := four(t)
	if err := arrange(&c, 2); err != nil {
		t.Fatal(err)
	}
	if err := c.SetEnabled("c", false); err != nil {
		t.Fatal(err)
	}
	if err := c.Add("d", "clock"); err != nil {
		t.Fatal(err)
	}
	if err := c.SetEnabled("c", true); err != nil {
		t.Fatal(err)
	}
	if d := c.Panels[3]; d.Narrow != nil {
		t.Errorf("d gained spots %v", d.Narrow)
	}
	// a 0 0 2 1, b 0 1 2 2, c 0 3: d goes to the first gap, 1 3.
	if got, want := places(c.At(2)), "a 0 0 2 1, b 0 1 2 2, c 0 3 1 1, d 1 3 1 1"; got != want {
		t.Errorf("At(2) = %s, want %s", got, want)
	}
}

// The Undo of Reset, through Edit, is refused where a spot it puts back
// overlaps another's, as of a panel enabled since.
func TestRestoreArrangementRefusesOverlaps(t *testing.T) {
	c := four(t)
	if err := arrange(&c, 2); err != nil {
		t.Fatal(err)
	}
	if err := c.SetEnabled("c", false); err != nil {
		t.Fatal(err)
	}
	// a onto c's spot, 0 3.
	if err := c.InArrangement(2, func(v *Config) error { return v.Place("a", 0, 3, 1, 1) }); err != nil {
		t.Fatal(err)
	}
	spots := c.Spots(2)
	c.Unarrange(2)
	if err := c.SetEnabled("c", true); err != nil {
		t.Fatal(err)
	}
	before := places(c.At(2))
	next, _, err := Edit(c, func(c *Config) error { return c.RestoreArrangement(2, spots) })
	if err == nil {
		t.Error("restored a and c onto one spot")
	}
	if got := places(next.At(2)); got != before || next.Arranged(2) {
		t.Errorf("a refused restore left %s, arranged %t, want %s, flowed", got, next.Arranged(2), before)
	}
}

// An arrangement whose panels with spots are all disabled is still one:
// the others are packed from the top, not flowed, and Reset drops it.
func TestArrangedWithItsPanelsDisabled(t *testing.T) {
	c := four(t)
	if err := c.InArrangement(2, func(v *Config) error { return v.Place("c", 1, 0, 1, 1) }); err != nil {
		t.Fatal(err)
	}
	if err := c.Add("d", "clock"); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"a", "b", "c"} {
		if err := c.SetEnabled(id, false); err != nil {
			t.Fatal(err)
		}
	}
	if !c.Arranged(2) {
		t.Error("not arranged with its panels disabled")
	}
	if err := c.SetEnabled("c", true); err != nil {
		t.Fatal(err)
	}
	if got, want := places(c.At(2)), "a - 0 1 2 1, b - 0 2 2 2, c 1 0 1 1, d 0 0 1 1"; got != want {
		t.Errorf("At(2) = %s, want %s", got, want)
	}
}

// A change that moves nothing, as a step against the grid's edge,
// arranges nothing.
func TestInArrangementNoMoveArrangesNothing(t *testing.T) {
	c := four(t)
	if err := c.InArrangement(2, func(v *Config) error { return v.Step("a", -1, 0) }); err != nil {
		t.Fatal(err)
	}
	if c.Arranged(2) {
		t.Errorf("arranged by a step that moved nothing: %v", c.Spots(2))
	}
}

// PanelAt is a panel where At puts it: on the grid itself at full
// width, where the panels flow at fewer columns.
func TestPanelAt(t *testing.T) {
	c := four(t)
	for _, tt := range []struct {
		columns int
		want    Spot
	}{
		{4, Spot{2, 0, 2, 2}},
		{5, Spot{2, 0, 2, 2}},
		{2, Spot{0, 1, 2, 2}},
	} {
		if p, ok := c.PanelAt(tt.columns, "b"); !ok || p.spot() != tt.want {
			t.Errorf("at %d columns: b at %v, %t; want %v", tt.columns, p.spot(), ok, tt.want)
		}
	}
	if _, ok := c.PanelAt(2, "gone"); ok {
		t.Error("a panel the layout lacks was found")
	}
}

// A window that shows all the grid's columns changes the grid itself;
// one that shows fewer, the arrangement for that many.
func TestArrangementFor(t *testing.T) {
	c := four(t)
	for columns, want := range map[int]int{1: 1, 3: 3, 4: 0, 6: 0} {
		if got := c.ArrangementFor(columns); got != want {
			t.Errorf("ArrangementFor(%d) = %d, want %d", columns, got, want)
		}
	}
}
