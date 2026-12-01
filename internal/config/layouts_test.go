// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

const twoLayouts = `version: 1
layout: Focus
layouts:
  - name: Default
    grid:
      columns: 4
      row_height: 180
    panels:
      - id: clock
        plugin: clock
        x: 0
        y: 0
        w: 1
        h: 1
  - name: Focus
    grid:
      columns: 2
      row_height: 200
    panels:
      - id: notes
        plugin: notes
        x: 1
        y: 0
        w: 1
        h: 1
        settings:
          title: yes
`

func TestParseLayouts(t *testing.T) {
	c, err := Parse([]byte(twoLayouts))
	if err != nil {
		t.Fatal(err)
	}
	if got := c.LayoutNames(); !slices.Equal(got, []string{"Default", "Focus"}) {
		t.Errorf("LayoutNames = %v", got)
	}
	if c.ShownLayout() != "Focus" || c.Grid.Columns != 2 || len(c.Panels) != 1 || c.Panels[0].ID != "notes" {
		t.Errorf("shown: %s %+v %+v", c.ShownLayout(), c.Grid, c.Panels)
	}
	// Settings in a layout are read by the core schema, as at the top.
	if v := c.Panels[0].Settings["title"]; v != "yes" {
		t.Errorf("title = %#v, want the string yes", v)
	}
	out, err := Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	if back, err := Parse(out); err != nil || !reflect.DeepEqual(back, c) {
		t.Errorf("Parse(Marshal(c)) = %+v, %v, want %+v\n%s", back, err, c, out)
	}
	// With no layout named, the first is shown.
	c, err = Parse([]byte(strings.Replace(twoLayouts, "layout: Focus\n", "", 1)))
	if err != nil {
		t.Fatal(err)
	}
	if c.ShownLayout() != "Default" || c.Panels[0].ID != "clock" {
		t.Errorf("shown with none named: %s %+v", c.ShownLayout(), c.Panels)
	}
}

func TestParseLayoutsRefused(t *testing.T) {
	for _, tc := range []struct{ name, file, want string }{
		{"grid at the top too", strings.Replace(twoLayouts, "layout: Focus\n", "layout: Focus\ngrid:\n  columns: 4\n  row_height: 180\n", 1), "each layout has its own grid"},
		{"unknown layout", strings.Replace(twoLayouts, "layout: Focus", "layout: Other", 1), `"Other": no layout has that name`},
		{"same names", strings.NewReplacer("name: Focus", "name: Default", "layout: Focus", "layout: Default").Replace(twoLayouts), "not unique"},
		{"empty name", strings.Replace(twoLayouts, "name: Default", `name: ""`, 1), "the name is empty"},
		{"bad grid in another layout", strings.Replace(twoLayouts, "columns: 4", "columns: 0", 1), `layout "Default": grid.columns`},
		{"layout without layouts", "version: 1\nlayout: Focus\ngrid:\n  columns: 4\n  row_height: 180\npanels: []\n", "the file has no layouts"},
		{"no layouts", "version: 1\nlayouts: []\n", "at least one layout"},
		{"empty layout", strings.Replace(twoLayouts, "layout: Focus", `layout: ""`, 1), "give a layout's name"},
		{"tagged name", strings.Replace(twoLayouts, "name: Focus", "name: !foo Focus", 1), "the tag !foo is not allowed"},
		{"binary name", strings.Replace(twoLayouts, "name: Focus", "name: !!binary aGk=", 1), "the tag !!binary"},
		{"tagged layout", strings.Replace(twoLayouts, "layout: Focus", "layout: !!null ~", 1), "the tag !!null"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Parse([]byte(tc.file)); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("Parse = %v, want an error with %q", err, tc.want)
			}
		})
	}
}

func TestLayoutChanges(t *testing.T) {
	c := grid(t, "a 0 0 1 1")
	c.Panels[0].Settings = Settings{"zone": "UTC"}
	single, err := Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	if got := c.LayoutNames(); !slices.Equal(got, []string{DefaultLayout}) || c.ShownLayout() != DefaultLayout {
		t.Errorf("one layout: %v, shown %s", got, c.ShownLayout())
	}
	if err := c.ShowLayout(DefaultLayout); err != nil {
		t.Errorf("ShowLayout(Default) = %v", err)
	}

	// A new layout is a copy of the one shown, after it, and is shown.
	if err := c.AddLayout("Focus"); err != nil {
		t.Fatal(err)
	}
	if got := c.LayoutNames(); !slices.Equal(got, []string{"Default", "Focus"}) || c.ShownLayout() != "Focus" {
		t.Fatalf("after AddLayout: %v, shown %s", got, c.ShownLayout())
	}
	c.Panels[0].Settings["zone"] = "Asia/Tokyo"
	if err := c.Place("a", 1, 0, 1, 1); err != nil {
		t.Fatal(err)
	}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	if err := c.ShowLayout("Default"); err != nil {
		t.Fatal(err)
	}
	if got := places(c); got != "a 0 0 1 1" || c.Panels[0].Settings["zone"] != "UTC" {
		t.Errorf("Default after editing Focus: %s %v", got, c.Panels[0].Settings)
	}
	if err := c.ShowLayout("Focus"); err != nil {
		t.Fatal(err)
	}
	if got := places(c); got != "a 1 0 1 1" || c.Panels[0].Settings["zone"] != "Asia/Tokyo" {
		t.Errorf("Focus again: %s %v", got, c.Panels[0].Settings)
	}

	// Round trip through the file.
	data, err := Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	back, err := Parse(data)
	if err != nil {
		t.Fatalf("%v\n%s", err, data)
	}
	if !reflect.DeepEqual(back, c) {
		t.Errorf("Parse(Marshal(c)) = %+v, want %+v", back, c)
	}

	for _, name := range []string{"Focus", "Default", "", " x", strings.Repeat("x", 41)} {
		if err := c.AddLayout(name); err == nil {
			t.Errorf("AddLayout(%q) succeeded", name)
		}
	}
	if err := c.ShowLayout("Other"); err == nil {
		t.Error("ShowLayout(Other) succeeded")
	}
	if err := c.RenameLayout("Default"); err == nil {
		t.Error("RenameLayout to a name taken succeeded")
	}
	if err := c.RenameLayout("Deep work"); err != nil {
		t.Fatal(err)
	}
	if got := c.LayoutNames(); !slices.Equal(got, []string{"Default", "Deep work"}) || c.ShownLayout() != "Deep work" {
		t.Errorf("after RenameLayout: %v, shown %s", got, c.ShownLayout())
	}

	// Deleting shows the one before; the last one stays, and a lone
	// Default goes back to the top of the file.
	if err := c.DeleteLayout(); err != nil {
		t.Fatal(err)
	}
	if c.ShownLayout() != DefaultLayout || c.Layouts != nil || places(c) != "a 0 0 1 1" {
		t.Errorf("after DeleteLayout: %s %v %s", c.ShownLayout(), c.Layouts, places(c))
	}
	if data, _ := Marshal(c); string(data) != string(single) {
		t.Errorf("one layout again:\n%s\nwant\n%s", data, single)
	}
	if err := c.DeleteLayout(); err == nil {
		t.Error("deleting the only layout succeeded")
	}

	// A lone layout renamed is kept under layouts, and named back
	// Default goes back to the top.
	if err := c.RenameLayout("Home"); err != nil {
		t.Fatal(err)
	}
	if c.Layout != "Home" || len(c.Layouts) != 1 {
		t.Errorf("renamed lone layout: %q %v", c.Layout, c.Layouts)
	}
	if err := c.RenameLayout(DefaultLayout); err != nil {
		t.Fatal(err)
	}
	if c.Layout != "" || c.Layouts != nil {
		t.Errorf("renamed back: %q %v", c.Layout, c.Layouts)
	}
}

func TestDeleteFirstLayoutShowsTheNext(t *testing.T) {
	c, err := Parse([]byte(strings.Replace(twoLayouts, "layout: Focus", "layout: Default", 1)))
	if err != nil {
		t.Fatal(err)
	}
	if err := c.DeleteLayout(); err != nil {
		t.Fatal(err)
	}
	if c.ShownLayout() != "Focus" || c.Panels[0].ID != "notes" || len(c.Layouts) != 1 {
		t.Errorf("after deleting the first: %s %+v %v", c.ShownLayout(), c.Panels, c.Layouts)
	}
	if err := c.Validate(); err != nil {
		t.Error(err)
	}
}

func TestInsertLayoutUndoesDelete(t *testing.T) {
	c, err := Parse([]byte(twoLayouts))
	if err != nil {
		t.Fatal(err)
	}
	want := c.clone()
	l, at := c.Shown()
	if l.Name != "Focus" || at != 1 || l.Panels[0].ID != "notes" {
		t.Fatalf("Shown = %+v, %d", l, at)
	}
	if err := c.DeleteLayout(); err != nil {
		t.Fatal(err)
	}
	if err := c.InsertLayout(l, at); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(c, want) {
		t.Errorf("after delete and insert: %+v, want %+v", c, want)
	}
	if err := c.InsertLayout(l, at); err == nil {
		t.Error("inserting a name taken succeeded")
	}
}

func TestParseLayoutsEdges(t *testing.T) {
	// The layout shown is read as written, as its name is.
	file := strings.NewReplacer("layout: Focus", "layout: 017", "name: Focus", "name: 017").Replace(twoLayouts)
	c, err := Parse([]byte(file))
	if err != nil {
		t.Fatal(err)
	}
	if c.ShownLayout() != "017" {
		t.Errorf("shown %q, want 017", c.ShownLayout())
	}
	// Tagged as strings, too.
	file = strings.NewReplacer("layout: Focus", "layout: !!str 017", "name: Focus", "name: !!str 017").Replace(twoLayouts)
	if c, err = Parse([]byte(file)); err != nil {
		t.Fatal(err)
	}
	if got := c.LayoutNames(); got[1] != "017" || c.ShownLayout() != "017" {
		t.Errorf("tagged: names %v, shown %q, want 017", got, c.ShownLayout())
	}
	// A file whose one layout is Default is the short form.
	one := "version: 1\nlayouts:\n  - name: Default\n    grid:\n      columns: 4\n      row_height: 180\n    panels: []\n"
	if c, err = Parse([]byte(one)); err != nil {
		t.Fatal(err)
	}
	if out, _ := Marshal(c); strings.Contains(string(out), "layouts") {
		t.Errorf("one Default layout saved as\n%s", out)
	}
	// layouts left empty is no layouts.
	if _, err := Parse([]byte("version: 1\nlayouts:\ngrid:\n  columns: 4\n  row_height: 180\npanels: []\n")); err != nil {
		t.Errorf("layouts: null: %v", err)
	}
	// An error in the layout shown names it.
	bad := strings.Replace(twoLayouts, "row_height: 200", "row_height: 100", 1)
	if _, err := Parse([]byte(bad)); err == nil || !strings.Contains(err.Error(), `layout "Focus": grid.row_height`) {
		t.Errorf("Parse = %v, want the error to name layout Focus", err)
	}
}
