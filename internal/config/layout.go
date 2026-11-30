// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
)

// ErrNoPanel is the error of a layout change to a panel the config does
// not have, or does not show, as when the file changed meanwhile.
var ErrNoPanel = errors.New("no such panel")

func byPlace(a, b Panel) int {
	return cmp.Or(cmp.Compare(a.Y, b.Y), cmp.Compare(a.X, b.X))
}

func (p Panel) overlaps(q Panel) bool {
	return p.X < q.X+q.W && q.X < p.X+p.W && p.Y < q.Y+q.H && q.Y < p.Y+p.H
}

// pushDown moves the enabled panels in the way of panels[i] down, each
// just below the panel it would overlap, in the order of their rows and
// then columns, so a panel pushed into another pushes that one down in
// turn. Nothing moves up, and nothing else moves: the grid keeps its
// gaps.
func pushDown(panels []Panel, i int) {
	var order []int
	for j, p := range panels {
		if j != i && p.IsEnabled() {
			order = append(order, j)
		}
	}
	slices.SortStableFunc(order, func(a, b int) int { return byPlace(panels[a], panels[b]) })
	placed := []int{i}
	for _, j := range order {
		p := &panels[j]
		for {
			k := slices.IndexFunc(placed, func(k int) bool { return p.overlaps(panels[k]) })
			if k < 0 {
				break
			}
			q := panels[placed[k]]
			p.Y = q.Y + q.H
		}
		placed = append(placed, j)
	}
}

// Place moves the enabled panel id to column x and row y, with w and h
// as its size, clamped to the grid's columns. The panels in its way move
// down, as pushDown has them; the rest stay where they are.
func (c *Config) Place(id string, x, y, w, h int) error {
	i := slices.IndexFunc(c.Panels, func(p Panel) bool { return p.ID == id && p.IsEnabled() })
	if i < 0 {
		return fmt.Errorf("%w: %q", ErrNoPanel, id)
	}
	p := &c.Panels[i]
	p.W = min(max(w, 1), c.Grid.Columns)
	p.X = min(max(x, 0), c.Grid.Columns-p.W)
	p.H = min(max(h, 1), MaxRows)
	p.Y = max(y, 0)
	pushDown(c.Panels, i)
	return c.fits()
}

// fits reports a panel pushed past the last row.
func (c *Config) fits() error {
	for _, p := range c.Panels {
		if p.IsEnabled() && p.Y+p.H > MaxRows {
			return fmt.Errorf("panel %q would end below row %d", p.ID, MaxRows)
		}
	}
	return nil
}

// SetEnabled shows or hides panel id. A panel hidden leaves its cells
// free; shown again, it goes back to its own row and column, and the
// panels now in its way move down, as Place has them.
func (c *Config) SetEnabled(id string, on bool) error {
	i := slices.IndexFunc(c.Panels, func(p Panel) bool { return p.ID == id })
	if i < 0 {
		return fmt.Errorf("%w: %q", ErrNoPanel, id)
	}
	p := &c.Panels[i]
	if p.IsEnabled() == on {
		return nil
	}
	if !on {
		p.Enabled = &on
		return nil
	}
	p.Enabled = nil
	pushDown(c.Panels, i)
	if err := c.fits(); err != nil {
		return err
	}
	// So in each arrangement it has a spot in. The panels with none
	// there keep none: they go to the first gap around the others.
	for _, n := range slices.Sorted(maps.Keys(c.Panels[i].Narrow)) {
		if n >= c.Grid.Columns {
			continue
		}
		spotted := func(p Panel) bool {
			_, ok := p.Narrow[n]
			return ok
		}
		if err := c.inArrangement(n, func(v *Config) error {
			pushDown(v.Panels, i)
			return v.fits()
		}, spotted); err != nil {
			return fmt.Errorf("in the %d-column arrangement: %w", n, err)
		}
	}
	return nil
}

// NewID is an id for a new panel of plugin: the plugin's name, or that
// name with the first suffix -2, -3, and so on that no panel has.
func (c *Config) NewID(plugin string) string {
	taken := func(id string) bool {
		return slices.ContainsFunc(c.Panels, func(p Panel) bool { return p.ID == id })
	}
	id := plugin
	for n := 2; taken(id); n++ {
		id = plugin + "-" + strconv.Itoa(n)
	}
	return id
}

// Add adds a one-cell panel id of plugin in the first cell, in reading
// order, that the enabled panels leave free.
func (c *Config) Add(id, plugin string) error {
	if slices.ContainsFunc(c.Panels, func(p Panel) bool { return p.ID == id }) {
		return fmt.Errorf("panel %q exists already", id)
	}
	p := Panel{ID: id, Plugin: plugin, W: 1, H: 1}
	taken := func(p Panel) bool {
		return slices.ContainsFunc(c.Panels, func(q Panel) bool { return q.IsEnabled() && p.overlaps(q) })
	}
	for taken(p) {
		p.X++
		if p.X >= c.Grid.Columns {
			p.X, p.Y = 0, p.Y+1
		}
	}
	c.Panels = append(c.Panels, p)
	return c.fits()
}

// Step moves the enabled panel id one cell, left or right by dx and up
// or down by dy, as the arrow keys do. A move up or down onto other
// panels jumps past them, and only them: down, to just below them, with
// any panels there moving down; up, to just above them if those cells
// are free, or else onto their top row, with them moving down. Like a
// drop, a move pushes down every panel overlapping where it lands, so a
// wide panel moving onto a tall one's top row pushes down the panels
// beside it there too. A move sideways onto other panels moves them
// down, as Place does. A panel at the grid's left, right or top edge
// stays when moved past it.
func (c *Config) Step(id string, dx, dy int) error {
	i := slices.IndexFunc(c.Panels, func(p Panel) bool { return p.ID == id && p.IsEnabled() })
	if i < 0 {
		return fmt.Errorf("%w: %q", ErrNoPanel, id)
	}
	p := c.Panels[i]
	to := p
	to.X = min(max(p.X+dx, 0), c.Grid.Columns-p.W)
	to.Y = max(p.Y+dy, 0)
	if to.X == p.X && to.Y == p.Y {
		return nil
	}
	if dy != 0 {
		var in []Panel // the panels in the way
		for j, q := range c.Panels {
			if j != i && q.IsEnabled() && to.overlaps(q) {
				in = append(in, q)
			}
		}
		if len(in) > 0 {
			top, bottom := in[0].Y, in[0].Y+in[0].H
			for _, q := range in {
				top, bottom = min(top, q.Y), max(bottom, q.Y+q.H)
			}
			above := to
			above.Y = top - p.H
			switch {
			case dy > 0:
				to.Y = bottom
			case above.Y >= 0 && !slices.ContainsFunc(c.Panels, func(q Panel) bool {
				return q.ID != id && q.IsEnabled() && above.overlaps(q)
			}):
				to.Y = above.Y
			default:
				to.Y = top
			}
		}
	}
	return c.Place(id, to.X, to.Y, to.W, to.H)
}

// Resize makes the enabled panel id dw columns wider and dh rows taller,
// or narrower and shorter for negative ones, as Shift and the arrow keys
// do. Its column and row stay, so it widens only up to the grid's last
// column; the panels in its way move down.
func (c *Config) Resize(id string, dw, dh int) error {
	i := slices.IndexFunc(c.Panels, func(p Panel) bool { return p.ID == id && p.IsEnabled() })
	if i < 0 {
		return fmt.Errorf("%w: %q", ErrNoPanel, id)
	}
	p := c.Panels[i]
	return c.Place(id, p.X, p.Y, min(max(p.W+dw, 1), c.Grid.Columns-p.X), p.H+dh)
}

// CheckValues reports whether settings hold only values the config
// file can hold (see Validate), as SetSettings requires.
func CheckValues(settings Settings) error {
	return checkSettings(settings, "settings")
}

// SetSettings replaces the settings of the panel id. They must be
// values the config file can hold (see Validate); none, or empty ones,
// drop the panel's settings.
func (c *Config) SetSettings(id string, settings Settings) error {
	i := slices.IndexFunc(c.Panels, func(p Panel) bool { return p.ID == id })
	if i < 0 {
		return fmt.Errorf("%w: %q", ErrNoPanel, id)
	}
	if err := CheckValues(settings); err != nil {
		return err
	}
	if len(settings) == 0 {
		settings = nil
	}
	c.Panels[i].Settings = settings
	return nil
}
