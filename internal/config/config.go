// SPDX-License-Identifier: GPL-3.0-or-later

// Package config loads, validates, and saves the user's tessera config: the
// grid, the placement of each panel, and each panel's plugin settings.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/goccy/go-yaml"
	"github.com/goccy/go-yaml/ast"
	"github.com/goccy/go-yaml/parser"
)

// SchemaVersion is the config schema version this build reads and writes.
const SchemaVersion = 1

// FileName is the config file's name inside the tessera config directory.
const FileName = "config.yaml"

// Config is the whole user config file.
//
// Grid and Panels are the layout shown. A file with one layout holds
// them at the top; one with several holds every layout under layouts,
// and Layout names the one shown. In a Config, the shown layout's entry
// in Layouts is its name alone: its grid and panels are Grid and
// Panels. See layouts.go.
type Config struct {
	Version int   `yaml:"version"`
	Theme   Theme `yaml:"theme,omitempty"`
	// Themes overrides the built-in themes' colours and adds custom
	// themes, by name.
	Themes  map[Theme]ThemeColours `yaml:"themes,omitempty"`
	Layout  string                 `yaml:"layout,omitempty"`
	Layouts []Layout               `yaml:"layouts,omitempty"`
	Grid    Grid                   `yaml:"grid"`
	Panels  []Panel                `yaml:"panels"`
}

// Theme names a colour theme: a built-in one or one under the config's
// themes. The zero value means the default, ThemeDark.
type Theme string

// The built-in themes.
const (
	ThemeDark  Theme = "dark"
	ThemeLight Theme = "light"
)

// Grid sets the shape of the panel grid.
type Grid struct {
	Columns   int `yaml:"columns"`
	RowHeight int `yaml:"row_height"`
}

// Settings are a panel's plugin settings, resolved by YAML 1.2's core
// schema; see extractPanels.
type Settings map[string]any

// Panel places one plugin instance on the grid. X and Y are the zero-based
// column and row of its top-left cell; W and H are its span in cells.
type Panel struct {
	ID      string `yaml:"id"`
	Plugin  string `yaml:"plugin"`
	Enabled *bool  `yaml:"enabled,omitempty"`
	X       int    `yaml:"x"`
	Y       int    `yaml:"y"`
	W       int    `yaml:"w"`
	H       int    `yaml:"h"`
	// Narrow places the panel in windows that show fewer of the grid's
	// columns, by how many they show; see At.
	Narrow   map[int]Spot `yaml:"narrow,omitempty"`
	Settings Settings     `yaml:"settings,omitempty"`
}

// IsEnabled reports whether the panel is shown; panels are enabled unless
// the config says otherwise.
func (p Panel) IsEnabled() bool {
	return p.Enabled == nil || *p.Enabled
}

// Default is the config written on first run.
func Default() Config {
	return Config{
		Version: SchemaVersion,
		Grid:    Grid{Columns: 4, RowHeight: 180},
		Panels:  []Panel{},
	}
}

// DefaultPath is config.yaml in the tessera directory under the user config
// directory ($XDG_CONFIG_HOME, or ~/.config).
func DefaultPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "tessera", FileName), nil
}

// Parse decodes and validates a config. Unknown fields, fractional numbers
// in integer fields, and extra YAML documents are errors, so mistakes
// surface instead of being silently ignored or truncated.
func Parse(data []byte) (Config, error) {
	file, err := parser.ParseBytes(data, 0)
	if err != nil {
		return Config{}, err
	}
	if len(file.Docs) > 1 {
		return Config{}, fmt.Errorf("found %d YAML documents, want one", len(file.Docs))
	}
	if err := rejectSharing(file); err != nil {
		return Config{}, err
	}
	if err := checkThemes(file); err != nil {
		return Config{}, err
	}
	fields, err := extractPanels(file)
	if err != nil {
		return Config{}, err
	}
	var c Config
	if len(file.Docs) > 0 && file.Docs[0].Body != nil {
		body := file.Docs[0].Body
		if l := value(body, "layouts"); l != nil && !isNull(l) {
			if seq, ok := unwrap(l).(*ast.SequenceNode); ok && len(seq.Values) == 0 {
				return Config{}, errors.New("layouts: give at least one layout, or leave layouts out")
			}
			for _, key := range []string{"grid", "panels"} {
				if value(body, key) != nil {
					return Config{}, fmt.Errorf("%s: with layouts, each layout has its own grid and panels", key)
				}
			}
		}
		if err := yaml.NodeToValue(body, &c,
			yaml.Strict(), yaml.DisallowUnknownField(), yaml.CustomUnmarshaler(decodeInt),
		); err != nil {
			return Config{}, err
		}
	}
	if len(fields.panels) != len(c.Panels) || len(fields.layouts) != len(c.Layouts) {
		return Config{}, errors.New("panels: syntax tree and decoded config disagree")
	}
	if len(c.Themes) == 0 {
		c.Themes = nil // as Marshal leaves out themes: {}
	}
	if len(file.Docs) > 0 {
		c.Theme = themeAsWritten(file.Docs[0].Body, c.Theme)
		c.Layout = scalarAsWritten(file.Docs[0].Body, "layout", c.Layout)
		if l := value(file.Docs[0].Body, "layout"); l != nil && !isNull(l) && c.Layout == "" {
			return Config{}, errors.New("layout: give a layout's name, or leave layout out")
		}
	}
	if len(file.Docs) > 0 {
		if err := plainStrings(file.Docs[0].Body, fields.entries); err != nil {
			return Config{}, err
		}
	}
	if err := withFields(c.Panels, fields.panels); err != nil {
		return Config{}, err
	}
	for i, l := range c.Layouts {
		if err := withFields(l.Panels, fields.layouts[i]); err != nil {
			return Config{}, err
		}
		c.Layouts[i].Name = scalarAsWritten(fields.entries[i], "name", l.Name)
	}
	if err := c.showStored(); err != nil {
		return Config{}, err
	}
	if err := c.Validate(); err != nil {
		return Config{}, err
	}
	return c, nil
}

// plainStrings refuses a tag other than !!str on layout and on the
// layouts' names, entries, as checkThemes does on theme: the text is
// taken as written, which another tag would read otherwise.
func plainStrings(body ast.Node, entries []ast.Node) error {
	check := func(n ast.Node, where string) error {
		for n != nil {
			switch v := n.(type) {
			case *ast.AnchorNode:
				n = v.Value
				continue
			case *ast.TagNode:
				if tag := v.Start.Value; tag != "!!str" {
					return fmt.Errorf("%s: the tag %s is not allowed; a name is a string", where, tag)
				}
				n = v.Value
				continue
			}
			break
		}
		return nil
	}
	if err := check(value(body, "layout"), "layout"); err != nil {
		return err
	}
	for i, e := range entries {
		if err := check(value(e, "name"), fmt.Sprintf("layouts[%d].name", i)); err != nil {
			return err
		}
	}
	return nil
}

// isNull reports whether n is a null, as an empty value is.
func isNull(n ast.Node) bool {
	_, ok := unwrap(n).(*ast.NullNode)
	return ok
}

// withFields gives panels their settings, ids and plugins as fields has
// them, from the syntax tree.
func withFields(panels []Panel, fields []panelFields) error {
	if len(fields) != len(panels) {
		return errors.New("panels: syntax tree and decoded config disagree")
	}
	for i, f := range fields {
		p := &panels[i]
		p.Settings = f.Settings
		if f.ID != nil {
			p.ID = *f.ID
		}
		if f.Plugin != nil {
			p.Plugin = *f.Plugin
		}
		if f.Narrow != len(p.Narrow) {
			return fmt.Errorf("panel %q: narrow could not be read as written", p.ID)
		}
		if len(p.Narrow) == 0 {
			p.Narrow = nil // as Marshal leaves out narrow: {}
		}
	}
	return nil
}

// decodeInt accepts only YAML integers that fit an int. By default the
// decoder truncates floats, so "x: -0.5" would silently become 0.
func decodeInt(dst *int, data []byte) error {
	var v any
	if err := yaml.Unmarshal(data, &v); err != nil {
		return err
	}
	switch n := v.(type) {
	case int64:
		if n < math.MinInt || n > math.MaxInt {
			return fmt.Errorf("%d is out of range", n)
		}
		*dst = int(n)
	case uint64:
		if n > math.MaxInt {
			return fmt.Errorf("%d is out of range", n)
		}
		*dst = int(n)
	default:
		return fmt.Errorf("%s is not an integer", bytes.TrimSpace(data))
	}
	return nil
}

// Marshal encodes a config as YAML. It writes the file itself rather than
// through the YAML encoder, which quotes by YAML 1.1 rules: every key and
// string is quoted unless the core schema reads it back unchanged.
func Marshal(c Config) ([]byte, error) {
	var b strings.Builder
	fmt.Fprintf(&b, "version: %d\n", c.Version)
	if c.Theme != "" {
		fmt.Fprintf(&b, "theme: %s\n", scalarString(string(c.Theme)))
	}
	writeThemes(&b, c.Themes)
	if len(c.Layouts) == 0 {
		if err := writeLayout(&b, c.Grid, c.Panels, ""); err != nil {
			return nil, err
		}
		return []byte(b.String()), nil
	}
	fmt.Fprintf(&b, "layout: %s\n", scalarString(c.Layout))
	b.WriteString("layouts:\n")
	for _, l := range c.stored() {
		fmt.Fprintf(&b, "  - name: %s\n", scalarString(l.Name))
		if err := writeLayout(&b, l.Grid, l.Panels, "    "); err != nil {
			return nil, fmt.Errorf("layout %q: %w", l.Name, err)
		}
	}
	return []byte(b.String()), nil
}

// writeLayout writes a layout's grid and panels, each line indented by
// indent.
func writeLayout(b *strings.Builder, g Grid, panels []Panel, indent string) error {
	fmt.Fprintf(b, "%sgrid:\n%s  columns: %d\n%s  row_height: %d\n", indent, indent, g.Columns, indent, g.RowHeight)
	if len(panels) == 0 {
		fmt.Fprintf(b, "%spanels: []\n", indent)
		return nil
	}
	fmt.Fprintf(b, "%spanels:\n", indent)
	for _, p := range panels {
		fmt.Fprintf(b, "%s  - id: %s\n%s    plugin: %s\n", indent, scalarString(p.ID), indent, scalarString(p.Plugin))
		if p.Enabled != nil {
			fmt.Fprintf(b, "%s    enabled: %t\n", indent, *p.Enabled)
		}
		fmt.Fprintf(b, "%s    x: %d\n%s    y: %d\n%s    w: %d\n%s    h: %d\n", indent, p.X, indent, p.Y, indent, p.W, indent, p.H)
		if len(p.Narrow) > 0 {
			fmt.Fprintf(b, "%s    narrow:\n", indent)
			for _, n := range slices.Sorted(maps.Keys(p.Narrow)) {
				s := p.Narrow[n]
				fmt.Fprintf(b, "%s      %d: {x: %d, y: %d, w: %d, h: %d}\n", indent, n, s.X, s.Y, s.W, s.H)
			}
		}
		if len(p.Settings) > 0 {
			fmt.Fprintf(b, "%s    settings:\n", indent)
			if err := writeMap(b, p.Settings, len(indent)+6, "settings"); err != nil {
				return fmt.Errorf("panel %q: %w", p.ID, err)
			}
		}
	}
	return nil
}

// Load reads the config at path. If the file does not exist, it writes
// Default there and returns it.
func Load(path string) (Config, error) {
	c, _, err := Read(path)
	return c, err
}

// Read is Load, and also returns the file's content, which Watch takes
// as the content to compare the file with. A symlink to a file that is
// not there is an error: writing Default would replace the link.
func Read(path string) (Config, []byte, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		if to, lerr := os.Readlink(path); lerr == nil {
			return Config{}, nil, fmt.Errorf("%s is a link to %s, which does not exist", path, to)
		}
		// So is a linked directory, which Save cannot create.
		dir := filepath.Dir(path)
		if to, lerr := os.Readlink(dir); lerr == nil {
			if _, serr := os.Stat(dir); serr != nil {
				return Config{}, nil, fmt.Errorf("%s is a link to %s, which does not exist", dir, to)
			}
		}
		c := Default()
		if err := Save(path, c); err != nil {
			return c, nil, err
		}
		data, err := Marshal(c)
		return c, data, err
	}
	if err != nil {
		return Config{}, nil, err
	}
	c, err := Parse(data)
	if err != nil {
		return Config{}, nil, fmt.Errorf("%s: %w", path, err)
	}
	return c, data, nil
}

// Save validates c and writes it to path atomically: readers see either the
// old file or the complete new one, never a partial write.
func Save(path string, c Config) error {
	if err := c.Validate(); err != nil {
		return err
	}
	data, err := Marshal(c)
	if err != nil {
		return err
	}
	return writeAtomic(path, data, nil)
}

// ErrChanged is Update's error when the file changed while it was being
// updated, and was left as it was.
var ErrChanged = errors.New("the file changed while it was being updated")

// Update reads the config at path, applies change to it, and saves it.
// If change returns an error, Update returns it. If change leaves the
// config as it was, the file is not rewritten, since a save drops its
// comments. If the file's contents change meanwhile, Update leaves it
// alone and returns ErrChanged, so an edit made in an editor is not
// lost. A save or a replacement that keeps the contents is no change,
// since the watcher reports none and the edit would be lost unsaved.
// The check runs just before the final rename, which narrows the
// window for losing such an edit but cannot close it.
func Update(path string, change func(*Config) error) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	c, err := Parse(data)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if err := change(&c); err != nil {
		return err
	}
	if was, _ := Parse(data); reflect.DeepEqual(c, was) {
		return nil
	}
	if err := c.Validate(); err != nil {
		return err
	}
	updated, err := Marshal(c)
	if err != nil {
		return err
	}
	return writeAtomic(path, updated, func() error {
		current, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if !bytes.Equal(current, data) {
			return ErrChanged
		}
		return nil
	})
}

// writeAtomic keeps the permissions of the file it replaces. A new file is
// private (0600), since plugin settings may hold credentials. A symlink to
// an existing file is followed, so that file is replaced and the link
// kept; a dangling one would be replaced, so Read refuses one before any
// write. If check is not nil, it runs just
// before the rename, which happens only if it returns nil.
func writeAtomic(path string, data []byte, check func() error) (err error) {
	if target, err := filepath.EvalSymlinks(path); err == nil {
		path = target
	}
	perm := fs.FileMode(0o600)
	if info, err := os.Stat(path); err == nil {
		perm = info.Mode().Perm()
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			tmp.Close()
			os.Remove(tmp.Name())
		}
	}()
	if _, err = tmp.Write(data); err != nil {
		return err
	}
	if err = tmp.Chmod(perm); err != nil {
		return err
	}
	if err = tmp.Sync(); err != nil {
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	if check != nil {
		if err = check(); err != nil {
			return err
		}
	}
	return os.Rename(tmp.Name(), path)
}
