// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"maps"
	"reflect"
	"slices"
)

// Change is a change to a config, as edit mode, the Configure dialog or
// the header's layout menu asks for. It changes the config it is given
// in place, and returns why it cannot be made, if it cannot; it may
// have changed part of the config by then. Run through Edit, it is
// given a copy that shares nothing with any other config, which Edit
// drops if the change fails.
type Change func(*Config) error

// Edit is c with change made to it, and whether that changed anything.
// It is refused, with c returned as it was, if change returns an error
// or leaves a config Validate refuses. c must be valid, as every config
// Parse or Edit gives is: settings the change leaves as they were are
// not checked again. c itself is never changed: change is made to a
// deep copy of it, slices, maps and settings included. Changed compares
// the whole config, so a change that puts back what was there changes
// nothing.
func Edit(c Config, change Change) (next Config, changed bool, err error) {
	next = c.clone()
	if err := change(&next); err != nil {
		return c, false, err
	}
	next = next.normalized()
	was := c.normalized()
	if reflect.DeepEqual(next, was) {
		return c, false, nil
	}
	if err := next.validate(unchangedSettings(was)); err != nil {
		return c, false, err
	}
	return next, true, nil
}

// unchangedSettings reports the panels whose settings are as in was,
// a valid config, in the same layout: checking them again would find
// nothing, and costs as much as the settings are long, on every frame
// of a drag.
func unchangedSettings(was Config) alreadyValid {
	type key struct{ layout, id string }
	settings := map[key]Settings{}
	layouts := was.stored()
	if len(layouts) == 0 {
		layouts = []Layout{{Name: was.ShownLayout(), Panels: was.Panels}}
	}
	for _, l := range layouts {
		for _, p := range l.Panels {
			settings[key{l.Name, p.ID}] = p.Settings
		}
	}
	return func(layout string, p Panel) bool {
		s, ok := settings[key{layout, p.ID}]
		return ok && reflect.DeepEqual(s, p.Settings)
	}
}

// clone is a copy of c that shares no slice, map, pointer or settings
// with it.
func (c Config) clone() Config {
	c.Themes = maps.Clone(c.Themes)
	return c.withPanels(clonePanels)
}

// normalized is c without the empty maps Parse leaves out, so it
// compares equal to the config its file reads back as. It shares c's
// maps and settings, as it only drops what is empty: c is left as it
// was.
func (c Config) normalized() Config {
	if len(c.Themes) == 0 {
		c.Themes = nil
	}
	return c.withPanels(func(panels []Panel) []Panel {
		panels = slices.Clone(panels)
		for i := range panels {
			if len(panels[i].Narrow) == 0 {
				panels[i].Narrow = nil
			}
		}
		return panels
	})
}

// withPanels is c with its panels, and each of its layouts', as with
// gives them for them. Its layouts are a copy of c's, so c is left as
// it was.
func (c Config) withPanels(with func([]Panel) []Panel) Config {
	c.Panels = with(c.Panels)
	c.Layouts = slices.Clone(c.Layouts)
	for i := range c.Layouts {
		c.Layouts[i].Panels = with(c.Layouts[i].Panels)
	}
	return c
}
