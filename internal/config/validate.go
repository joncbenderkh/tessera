// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"unicode/utf8"
)

// pluginName is the grammar of plugin names, which are also executable
// file names in the plugins directory, so it admits no path separators.
var pluginName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)

// The grid's bounds keep the window's arithmetic in range and every tile
// usable: a row is tall enough for a failed panel's message and buttons.
const (
	maxColumns   = 24
	minRowHeight = 150
	maxRowHeight = 2000
	// MaxRows is the row no panel reaches below.
	MaxRows = 1000
)

// Validate checks the config's internal consistency. Plugin settings are
// checked only for values Marshal cannot write or a plugin would not
// receive exactly; checking them against each plugin's config schema
// needs its handshake.
func (c Config) Validate() error {
	return c.validate(func(string, Panel) bool { return false })
}

// alreadyValid reports whether panel p's settings, in the layout named
// layout, are known to be valid already, so Validate need not check
// them again.
type alreadyValid func(layout string, p Panel) bool

// validate is Validate, skipping the settings skip reports.
func (c Config) validate(skip alreadyValid) error {
	var errs []error
	if c.Version != SchemaVersion {
		errs = append(errs, fmt.Errorf("version %d is not supported (want %d)", c.Version, SchemaVersion))
	}
	errs = append(errs, c.validateThemes()...)
	errs = append(errs, c.validateLayouts(skip)...)
	for _, err := range validateGrid(c.Grid, c.Panels, func(p Panel) bool { return skip(c.ShownLayout(), p) }) {
		if len(c.Layouts) > 0 {
			err = fmt.Errorf("layout %q: %w", c.Layout, err)
		}
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// validateGrid checks a layout's grid and its panels, but not the
// settings of those skip reports.
func validateGrid(g Grid, panels []Panel, skip func(Panel) bool) []error {
	var errs []error
	c := Config{Grid: g, Panels: panels}
	if c.Grid.Columns < 1 || c.Grid.Columns > maxColumns {
		errs = append(errs, fmt.Errorf("grid.columns must be from 1 to %d, got %d", maxColumns, c.Grid.Columns))
	}
	if c.Grid.RowHeight < minRowHeight || c.Grid.RowHeight > maxRowHeight {
		errs = append(errs, fmt.Errorf("grid.row_height must be from %d to %d, got %d", minRowHeight, maxRowHeight, c.Grid.RowHeight))
	}

	seen := make(map[string]bool, len(c.Panels))
	var placed placements
	for i, p := range c.Panels {
		name := fmt.Sprintf("panels[%d]", i)
		if p.ID != "" {
			name = fmt.Sprintf("panel %q", p.ID)
		}
		switch {
		case p.ID == "":
			errs = append(errs, fmt.Errorf("%s: id is required", name))
		case seen[p.ID]:
			errs = append(errs, fmt.Errorf("%s: id is not unique", name))
		case !utf8.ValidString(p.ID):
			errs = append(errs, fmt.Errorf("%s: id is not valid UTF-8", name))
		}
		seen[p.ID] = true
		switch {
		case p.Plugin == "":
			errs = append(errs, fmt.Errorf("%s: plugin is required", name))
		default:
			if err := ValidPluginName(p.Plugin); err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", name, err))
			}
		}
		if !skip(p) {
			if err := checkSettings(p.Settings, "settings"); err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", name, err))
			}
		}
		if p.W < 1 || p.H < 1 {
			errs = append(errs, fmt.Errorf("%s: w and h must be at least 1, got %dx%d", name, p.W, p.H))
			continue
		}
		if p.X < 0 || p.Y < 0 {
			errs = append(errs, fmt.Errorf("%s: x and y must not be negative, got (%d, %d)", name, p.X, p.Y))
			continue
		}
		// Compared without computing X+W or Y+H, which can overflow.
		if c.Grid.Columns >= 1 && (p.X >= c.Grid.Columns || p.W > c.Grid.Columns-p.X) {
			errs = append(errs, fmt.Errorf("%s: x %d with w %d does not fit the grid's %d columns", name, p.X, p.W, c.Grid.Columns))
			continue
		}
		// As above, without computing Y+H.
		if p.Y >= MaxRows || p.H > MaxRows-p.Y {
			errs = append(errs, fmt.Errorf("%s: y %d with h %d is out of range: panels end by row %d", name, p.Y, p.H, MaxRows))
			continue
		}
		if !p.IsEnabled() {
			continue
		}
		if other, ok := placed.place(p, name); ok {
			errs = append(errs, fmt.Errorf("%s overlaps %s", name, other))
		}
	}
	return append(errs, validateNarrow(c.Grid, c.Panels, func(i int) string {
		if id := c.Panels[i].ID; id != "" {
			return fmt.Sprintf("panel %q", id)
		}
		return fmt.Sprintf("panels[%d]", i)
	})...)
}

// ValidPluginName reports why name cannot be a plugin name, or nil.
func ValidPluginName(name string) error {
	if !pluginName.MatchString(name) {
		return fmt.Errorf("plugin %q must be lowercase letters, digits, and hyphens, starting with a letter or digit, at most 64 characters", name)
	}
	return nil
}

// checkSettings reports the first value in v, at path, that Marshal
// cannot write or a plugin would not receive exactly.
func checkSettings(v any, path string) error {
	switch v := v.(type) {
	case Settings:
		return checkSettings(map[string]any(v), path)
	case map[string]any:
		for _, k := range slices.Sorted(maps.Keys(v)) {
			if !utf8.ValidString(k) {
				return fmt.Errorf("%s: key %q is not valid UTF-8", path, k)
			}
			if err := checkSettings(v[k], path+"."+k); err != nil {
				return err
			}
		}
	case []any:
		for i, e := range v {
			if err := checkSettings(e, fmt.Sprintf("%s[%d]", path, i)); err != nil {
				return err
			}
		}
	default:
		if _, err := scalar(v); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
	}
	return nil
}

type placement struct {
	Panel
	name string
}

// placements are the panels placed so far, each named as errors name it.
type placements []placement

// place adds p, named name, to ps, and returns the name of the first
// panel placed before it that p overlaps, if any.
func (ps *placements) place(p Panel, name string) (other string, overlaps bool) {
	for _, q := range *ps {
		if p.overlaps(q.Panel) {
			other, overlaps = q.name, true
			break
		}
	}
	*ps = append(*ps, placement{p, name})
	return other, overlaps
}
