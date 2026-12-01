// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"fmt"
	"maps"
	"slices"
)

// Spot is where a panel goes in an arrangement for a window that shows
// fewer of the grid's columns: its column and row, and its span.
type Spot struct {
	X int `yaml:"x"`
	Y int `yaml:"y"`
	W int `yaml:"w"`
	H int `yaml:"h"`
}

func (p Panel) spot() Spot { return Spot{p.X, p.Y, p.W, p.H} }

// panel is a panel at s, for checking what it overlaps.
func (s Spot) panel() Panel { return Panel{X: s.X, Y: s.Y, W: s.W, H: s.H} }

// Arranged reports whether the layout shown has an arrangement of its
// own for a window that shows columns of its grid's columns: whether a
// panel, enabled or not, has a spot for that many. One whose panels
// with spots are all disabled is still one: the others take the first
// gaps, from the top, and enabling one puts it back in its spot.
func (c Config) Arranged(columns int) bool {
	return columns < c.Grid.Columns && len(c.Spots(columns)) > 0
}

// At is the layout shown as a window that shows columns of the grid's
// columns has it: c itself if that is all of them, or else a grid
// columns wide, with the panels, in the same order, where the
// arrangement for that many puts them.
//
// With no arrangement for that many (see Arranged), the enabled panels flow left to
// right and top to bottom in reading order, as CSS grid's
// auto-placement does, each as wide as it is or as the grid, whichever
// is less. With one, each enabled panel goes to its spot, and those
// with none, as a panel added since, to the first place in reading
// order, from the top, that has room for them, as wide as they are or
// as the grid. Disabled panels keep their spot, if they have one.
func (c Config) At(columns int) Config {
	if columns < 1 || columns >= c.Grid.Columns {
		return c
	}
	v := c
	v.Grid.Columns = columns
	v.Panels = slices.Clone(c.Panels)
	var order []int // the enabled panels, in reading order
	for i, p := range v.Panels {
		if s, ok := p.Narrow[columns]; ok {
			v.Panels[i].X, v.Panels[i].Y, v.Panels[i].W, v.Panels[i].H = s.X, s.Y, s.W, s.H
		}
		if p.IsEnabled() {
			order = append(order, i)
		}
	}
	slices.SortStableFunc(order, func(a, b int) int { return byPlace(c.Panels[a], c.Panels[b]) })
	if !c.Arranged(columns) {
		var placed []Panel
		row, col := 0, 0 // the auto-placement cursor, which never moves back
		for _, i := range order {
			p := &v.Panels[i]
			p.W = min(p.W, columns)
			for {
				if col+p.W > columns {
					row, col = row+1, 0
				}
				p.X, p.Y = col, row
				if !slices.ContainsFunc(placed, p.overlaps) {
					break
				}
				col++
			}
			placed = append(placed, *p)
			col += p.W
		}
		return v
	}
	var placed, rest []int
	for _, i := range order {
		if _, ok := c.Panels[i].Narrow[columns]; ok {
			placed = append(placed, i)
		} else {
			rest = append(rest, i)
		}
	}
	for _, i := range rest {
		p := &v.Panels[i]
		p.W = min(p.W, columns)
		p.X, p.Y = 0, 0
		for {
			k := slices.IndexFunc(placed, func(k int) bool { return p.overlaps(v.Panels[k]) })
			if k < 0 {
				break
			}
			p.X = v.Panels[placed[k]].X + v.Panels[placed[k]].W // past the panel in the way
			if p.X+p.W > columns {
				p.X, p.Y = 0, p.Y+1
			}
		}
		placed = append(placed, i)
	}
	return v
}

// PanelAt is panel id as a window that shows columns of the grid's
// columns places it (see At), and whether the layout shown has it.
func (c Config) PanelAt(columns int, id string) (Panel, bool) {
	v := c.At(columns)
	i := slices.IndexFunc(v.Panels, func(p Panel) bool { return p.ID == id })
	if i < 0 {
		return Panel{}, false
	}
	return v.Panels[i], true
}

// WholeGrid is the arrangement a window that shows all the grid's
// columns changes, as ForColumns takes it: the grid itself.
const WholeGrid = 0

// ArrangementFor is the arrangement a window that shows columns of the
// grid's columns changes, as ForColumns takes it: columns, or
// WholeGrid if that is all of them.
func (c Config) ArrangementFor(columns int) int {
	if columns >= c.Grid.Columns {
		return WholeGrid
	}
	return columns
}

// ForColumns is change, as a window that shows columns of the grid's
// columns makes it: in the arrangement for that many (see
// InArrangement), or to the grid itself if columns is WholeGrid. Made
// for fewer, it is refused if the grid no longer has more columns than
// that: the panels a window that wide shows are not those it saw.
func ForColumns(columns int, change Change) Change {
	if columns == WholeGrid {
		return change
	}
	return func(c *Config) error {
		if columns >= c.Grid.Columns {
			return fmt.Errorf("the grid no longer has more than %d columns", columns)
		}
		return c.InArrangement(columns, change)
	}
}

// InArrangement makes change to the layout shown as a window that
// shows columns of the grid's columns has it (see At), and keeps where
// that leaves each enabled panel as the arrangement for that many: a
// change in a narrower window arranges it alone. For all the columns,
// it makes change to c itself.
func (c *Config) InArrangement(columns int, change Change) error {
	return c.inArrangement(columns, change, func(Panel) bool { return true })
}

// inArrangement is InArrangement keeping the spots only of the enabled
// panels keep reports, by the panel before the change.
func (c *Config) inArrangement(columns int, change Change, keep func(Panel) bool) error {
	if columns < 1 {
		return fmt.Errorf("a grid shown %d columns wide has no arrangement", columns)
	}
	if c.ArrangementFor(columns) == WholeGrid {
		return change(c)
	}
	before := c.At(columns)
	v := before
	v.Panels = slices.Clone(before.Panels)
	if err := change(&v); err != nil {
		return err
	}
	if len(v.Panels) != len(c.Panels) {
		return fmt.Errorf("a change to the %d-column arrangement added or removed a panel", columns)
	}
	// A change that moves nothing, as a key against the grid's edge,
	// arranges nothing: the panels keep flowing, and those with no spot
	// keep none.
	if !slices.ContainsFunc(v.Panels, func(p Panel) bool {
		i := slices.IndexFunc(before.Panels, func(q Panel) bool { return q.ID == p.ID })
		return p.IsEnabled() && p.spot() != before.Panels[i].spot()
	}) {
		return nil
	}
	for i := range c.Panels {
		if p := &c.Panels[i]; p.IsEnabled() && keep(*p) {
			if p.Narrow == nil {
				p.Narrow = map[int]Spot{}
			}
			p.Narrow[columns] = v.Panels[i].spot()
		}
	}
	return nil
}

// Unarrange drops the layout shown's arrangement for a window that
// shows columns of its grid's columns, so the panels flow there again.
func (c *Config) Unarrange(columns int) {
	for i := range c.Panels {
		p := &c.Panels[i]
		if _, ok := p.Narrow[columns]; ok {
			delete(p.Narrow, columns)
			if len(p.Narrow) == 0 {
				p.Narrow = nil
			}
		}
	}
}

// Spots is each panel's spot, by id, in the layout shown's arrangement
// for columns of its grid's columns, disabled panels' included: what
// Unarrange drops, and RestoreArrangement puts back.
func (c Config) Spots(columns int) map[string]Spot {
	spots := map[string]Spot{}
	for _, p := range c.Panels {
		if s, ok := p.Narrow[columns]; ok {
			spots[p.ID] = s
		}
	}
	return spots
}

// RestoreArrangement puts spots, as Spots gave them, back as the
// arrangement for columns: the Undo of Unarrange. Panels gone since
// are left out. It is refused if any panel, enabled or not, has a spot
// for that many again, as the panels were arranged for it since, or
// the grid no longer has more columns, or if a spot it puts back now
// overlaps another, as of a panel enabled since. A spot outside the
// grid can only come from a grid changed since, which the first check
// refuses; Validate catches any other.
func (c *Config) RestoreArrangement(columns int, spots map[string]Spot) error {
	if columns < 1 || columns >= c.Grid.Columns {
		return fmt.Errorf("the grid no longer has more than %d columns", columns)
	}
	if len(c.Spots(columns)) > 0 {
		return fmt.Errorf("the panels have been arranged for %d columns again", columns)
	}
	var placed placements
	for i := range c.Panels {
		p := &c.Panels[i]
		s, ok := spots[p.ID]
		if !ok {
			continue
		}
		if p.Narrow == nil {
			p.Narrow = map[int]Spot{}
		}
		p.Narrow[columns] = s
		if !p.IsEnabled() {
			continue
		}
		if other, ok := placed.place(s.panel(), fmt.Sprintf("panel %q", p.ID)); ok {
			return fmt.Errorf("the arrangement no longer fits: panel %q would overlap %s", p.ID, other)
		}
	}
	return nil
}

// validateNarrow checks the panels' spots: each for fewer columns than
// the grid's, inside them, and, among the enabled panels, overlapping
// no other spot for as many.
func validateNarrow(g Grid, panels []Panel, name func(int) string) []error {
	var errs []error
	placed := map[int]*placements{}
	for i, p := range panels {
		for _, n := range slices.Sorted(maps.Keys(p.Narrow)) {
			s := p.Narrow[n]
			where := fmt.Sprintf("%s: narrow %d", name(i), n)
			switch {
			case g.Columns <= 1:
				errs = append(errs, fmt.Errorf("%s: a grid of 1 column has no narrower arrangements", where))
				continue
			case n < 1 || n >= g.Columns:
				errs = append(errs, fmt.Errorf("%s: a window shows from 1 to %d columns of the grid's %d with an arrangement of their own", where, g.Columns-1, g.Columns))
				continue
			case s.W < 1 || s.H < 1:
				errs = append(errs, fmt.Errorf("%s: w and h must be at least 1, got %dx%d", where, s.W, s.H))
				continue
			case s.X < 0 || s.Y < 0:
				errs = append(errs, fmt.Errorf("%s: x and y must not be negative, got (%d, %d)", where, s.X, s.Y))
				continue
			case s.X >= n || s.W > n-s.X:
				errs = append(errs, fmt.Errorf("%s: x %d with w %d does not fit %d columns", where, s.X, s.W, n))
				continue
			case s.Y >= MaxRows || s.H > MaxRows-s.Y:
				errs = append(errs, fmt.Errorf("%s: y %d with h %d is out of range: panels end by row %d", where, s.Y, s.H, MaxRows))
				continue
			}
			if !p.IsEnabled() {
				continue
			}
			if placed[n] == nil {
				placed[n] = &placements{}
			}
			if other, ok := placed[n].place(s.panel(), name(i)); ok {
				errs = append(errs, fmt.Errorf("%s overlaps %s there", where, other))
			}
		}
	}
	return errs
}
