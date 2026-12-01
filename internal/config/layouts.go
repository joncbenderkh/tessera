// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// DefaultLayout is the name of the layout of a file that names none.
const DefaultLayout = "Default"

// maxLayoutName is the most characters a layout's name has.
const maxLayoutName = 40

// Layout is one of the config's named layouts: a grid and the panels on
// it, each with its own settings.
type Layout struct {
	Name   string  `yaml:"name"`
	Grid   Grid    `yaml:"grid"`
	Panels []Panel `yaml:"panels"`
}

// LayoutNames is the names of the config's layouts, in the file's
// order.
func (c Config) LayoutNames() []string {
	if len(c.Layouts) == 0 {
		return []string{DefaultLayout}
	}
	names := make([]string, len(c.Layouts))
	for i, l := range c.Layouts {
		names[i] = l.Name
	}
	return names
}

// ShownLayout is the name of the layout shown.
func (c Config) ShownLayout() string {
	if len(c.Layouts) == 0 {
		return DefaultLayout
	}
	return c.Layout
}

// shown is the index in Layouts of the layout shown, or -1.
func (c Config) shown() int {
	return slices.IndexFunc(c.Layouts, func(l Layout) bool { return l.Name == c.Layout })
}

// showStored makes the layout the file names, or its first, the one
// shown, as a Config holds it, for a config as the file holds it.
func (c *Config) showStored() error {
	if len(c.Layouts) == 0 {
		if c.Layout != "" {
			return fmt.Errorf("layout %q: the file has no layouts", c.Layout)
		}
		return nil
	}
	if c.Layout == "" {
		c.Layout = c.Layouts[0].Name
	}
	i := c.shown()
	if i < 0 {
		return fmt.Errorf("layout %q: no layout has that name", c.Layout)
	}
	c.Layouts = slices.Clone(c.Layouts)
	c.Grid, c.Panels = c.Layouts[i].Grid, c.Layouts[i].Panels
	c.Layouts[i] = Layout{Name: c.Layout}
	c.single()
	return nil
}

// stored is the layouts as the file holds them, the one shown with its
// grid and panels.
func (c Config) stored() []Layout {
	out := slices.Clone(c.Layouts)
	if i := c.shown(); i >= 0 {
		out[i] = Layout{Name: c.Layout, Grid: c.Grid, Panels: c.Panels}
	}
	return out
}

// CheckLayoutName reports whether name can name a layout: 1 to 40
// characters, none of them control characters, and no space at either
// end.
func CheckLayoutName(name string) error {
	switch n := utf8.RuneCountInString(name); {
	case !utf8.ValidString(name):
		return errors.New("the name is not valid UTF-8")
	case n == 0:
		return errors.New("the name is empty")
	case n > maxLayoutName:
		return fmt.Errorf("the name has %d characters, more than %d", n, maxLayoutName)
	case strings.TrimSpace(name) != name:
		return errors.New("the name starts or ends with a space")
	case strings.ContainsFunc(name, unicode.IsControl):
		return errors.New("the name has a control character")
	}
	return nil
}

// validateLayouts checks the layouts' names and the grid and panels of
// each one not shown; Validate checks those of the one shown.
func (c Config) validateLayouts(skip alreadyValid) []error {
	if len(c.Layouts) == 0 {
		if c.Layout != "" {
			return []error{fmt.Errorf("layout %q: the file has no layouts", c.Layout)}
		}
		return nil
	}
	var errs []error
	seen := map[string]bool{}
	for i, l := range c.Layouts {
		if err := CheckLayoutName(l.Name); err != nil {
			errs = append(errs, fmt.Errorf("layouts[%d].name: %w", i, err))
		}
		if seen[l.Name] {
			errs = append(errs, fmt.Errorf("layouts[%d]: the name %q is not unique", i, l.Name))
		}
		seen[l.Name] = true
		if l.Name != c.Layout {
			for _, err := range validateGrid(l.Grid, l.Panels, func(p Panel) bool { return skip(l.Name, p) }) {
				errs = append(errs, fmt.Errorf("layout %q: %w", l.Name, err))
			}
		}
	}
	if !seen[c.Layout] {
		errs = append(errs, fmt.Errorf("layout %q: no layout has that name", c.Layout))
	}
	return errs
}

// named is the index of the layout name, or an error.
func (c Config) named(name string) (int, error) {
	if i := slices.IndexFunc(c.Layouts, func(l Layout) bool { return l.Name == name }); i >= 0 {
		return i, nil
	}
	if len(c.Layouts) == 0 && name == DefaultLayout {
		return 0, nil
	}
	return -1, fmt.Errorf("no layout is named %q", name)
}

// several makes the config hold its one layout under Layouts, as
// DefaultLayout, if it does not already.
func (c *Config) several() {
	if len(c.Layouts) == 0 {
		c.Layouts, c.Layout = []Layout{{Name: DefaultLayout}}, DefaultLayout
	}
}

// single holds the config's layout at the top again if it is its only
// one and is named DefaultLayout, as a file that names none.
func (c *Config) single() {
	if len(c.Layouts) == 1 && c.Layout == DefaultLayout {
		c.Layouts, c.Layout = nil, ""
	}
}

// ShowLayout shows the layout name.
func (c *Config) ShowLayout(name string) error {
	i, err := c.named(name)
	if err != nil || name == c.ShownLayout() {
		return err
	}
	c.Layouts = c.stored()
	l := c.Layouts[i]
	c.Grid, c.Panels, c.Layout = l.Grid, l.Panels, l.Name
	c.Layouts[i] = Layout{Name: l.Name}
	return nil
}

// AddLayout adds a layout named name, a copy of the one shown, after
// it, and shows it.
func (c *Config) AddLayout(name string) error {
	if err := CheckLayoutName(name); err != nil {
		return err
	}
	if slices.Contains(c.LayoutNames(), name) {
		return fmt.Errorf("a layout is named %q already", name)
	}
	c.several()
	c.Layouts = c.stored()
	i := c.shown()
	c.Layouts = slices.Insert(c.Layouts, i+1, Layout{Name: name})
	c.Layout = name
	c.Panels = clonePanels(c.Panels)
	return nil
}

// clonePanels is a copy of panels sharing no settings with it.
func clonePanels(panels []Panel) []Panel {
	out := slices.Clone(panels)
	for i, p := range out {
		if p.Enabled != nil {
			on := *p.Enabled
			out[i].Enabled = &on
		}
		out[i].Narrow = maps.Clone(p.Narrow)
		out[i].Settings = cloneSetting(p.Settings).(Settings)
	}
	return out
}

// cloneSetting is a copy of v sharing no maps or lists with it, each of
// the same type, nil where v's is, so it compares equal to v.
func cloneSetting(v any) any {
	switch v := v.(type) {
	case Settings:
		return Settings(cloneSetting(map[string]any(v)).(map[string]any))
	case map[string]any:
		if v != nil {
			out := make(map[string]any, len(v))
			for k, x := range v {
				out[k] = cloneSetting(x)
			}
			return out
		}
	case []any:
		if v != nil {
			out := make([]any, len(v))
			for i, x := range v {
				out[i] = cloneSetting(x)
			}
			return out
		}
	}
	return v
}

// RenameLayout names the layout shown name.
func (c *Config) RenameLayout(name string) error {
	if err := CheckLayoutName(name); err != nil {
		return err
	}
	if name == c.ShownLayout() {
		return nil
	}
	if slices.Contains(c.LayoutNames(), name) {
		return fmt.Errorf("a layout is named %q already", name)
	}
	c.several()
	c.Layouts[c.shown()].Name = name
	c.Layout = name
	c.single()
	return nil
}

// DeleteLayout deletes the layout shown and shows the one before it, or
// the next if it was the first. The last layout cannot be deleted.
func (c *Config) DeleteLayout() error {
	if len(c.Layouts) < 2 {
		return errors.New("the only layout cannot be deleted")
	}
	i := c.shown()
	c.Layouts = slices.Delete(c.Layouts, i, i+1)
	next := c.Layouts[max(i-1, 0)]
	c.Grid, c.Panels, c.Layout = next.Grid, next.Panels, next.Name
	c.Layouts[max(i-1, 0)] = Layout{Name: next.Name}
	c.single()
	return nil
}

// Shown is the layout shown, with its grid and panels, and its place
// among the layouts.
func (c Config) Shown() (Layout, int) {
	return Layout{Name: c.ShownLayout(), Grid: c.Grid, Panels: c.Panels}, max(c.shown(), 0)
}

// InsertLayout puts l among the layouts at at, or last if there are
// fewer, and shows it, as Undo does for one deleted.
func (c *Config) InsertLayout(l Layout, at int) error {
	if err := CheckLayoutName(l.Name); err != nil {
		return err
	}
	if slices.Contains(c.LayoutNames(), l.Name) {
		return fmt.Errorf("a layout is named %q already", l.Name)
	}
	c.several()
	c.Layouts = c.stored()
	c.Layouts = slices.Insert(c.Layouts, min(max(at, 0), len(c.Layouts)), Layout{Name: l.Name})
	c.Grid, c.Panels, c.Layout = l.Grid, clonePanels(l.Panels), l.Name
	return nil
}
