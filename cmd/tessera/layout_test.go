// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"context"
	"errors"
	"fmt"
	"image"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/joncbenderkh/tessera/internal/config"
	"github.com/joncbenderkh/tessera/internal/ui"
)

// edited is cfg with change made to it through config.Edit.
func edited(cfg config.Config, change config.Change) (config.Config, error) {
	next, _, err := config.Edit(cfg, change)
	return next, err
}

func layoutConfig() config.Config {
	c := config.Default()
	c.Panels = []config.Panel{
		{ID: "a", Plugin: "clock", X: 0, Y: 0, W: 1, H: 1},
		{ID: "b", Plugin: "clock", X: 0, Y: 1, W: 1, H: 1},
	}
	return c
}

func TestChangeForStepMovesPastTheNextPanel(t *testing.T) {
	cfg, err := edited(layoutConfig(), changeFor(ui.Action{Kind: ui.ActionStep, Panel: "a", Step: image.Pt(0, 1)}, layoutConfig()))
	if err != nil {
		t.Fatal(err)
	}
	if a, b := cfg.Panels[0], cfg.Panels[1]; a.Y != 2 || b.Y != 1 {
		t.Errorf("a at row %d, b at %d, want 2 and 1", a.Y, b.Y)
	}
}

func TestChangeForAddsANewID(t *testing.T) {
	cfg, err := edited(layoutConfig(), changeFor(ui.Action{Kind: ui.ActionAdd, Plugin: "clock"}, layoutConfig()))
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Panels[len(cfg.Panels)-1]; got.ID != "clock" || got.Plugin != "clock" {
		t.Errorf("added %q of %q, want clock", got.ID, got.Plugin)
	}
}

func TestChangeForAddRefusesATakenID(t *testing.T) {
	change := changeFor(ui.Action{Kind: ui.ActionAdd, Plugin: "clock"}, layoutConfig())
	file := layoutConfig()
	file.Panels = append(file.Panels, config.Panel{ID: "clock", Plugin: "notes", X: 1, W: 1, H: 1})
	if _, err := edited(file, change); err == nil {
		t.Error("added a panel whose id the file has for another plugin")
	}
}

// Shift and arrow keys resize from where the panel is when the change
// applies, after a move in the same frame.
func TestChangeForResizeAfterStep(t *testing.T) {
	cfg := layoutConfig()
	cfg.Grid.Columns = 2
	for _, a := range []ui.Action{
		{Kind: ui.ActionStep, Panel: "a", Step: image.Pt(1, 0)},
		{Kind: ui.ActionResize, Panel: "a", Step: image.Pt(0, 1)},
	} {
		var err error
		if cfg, err = edited(cfg, changeFor(a, cfg)); err != nil {
			t.Fatal(err)
		}
	}
	if a := cfg.Panels[0]; a.X != 1 || a.H != 2 {
		t.Errorf("a at column %d, %d rows tall, want 1 and 2", a.X, a.H)
	}
}

// A move from a window that shows fewer columns than the grid arranges
// the panels for that many, leaving the grid's own places; Reset drops
// the arrangement. One from a window whose count the grid no longer
// exceeds is refused.
func TestChangeForArrangement(t *testing.T) {
	cfg := layoutConfig() // 4 columns
	place := ui.Action{Kind: ui.ActionPlace, Panel: "b", Cell: ui.Cell{ID: "b", X: 1, Y: 1, W: 1, H: 1}, Columns: 2}
	got, err := edited(cfg, changeFor(place, cfg))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Panels[1].Narrow, map[int]config.Spot{2: {X: 1, Y: 1, W: 1, H: 1}}) || got.Panels[1].Y != 1 {
		t.Errorf("b at row %d, narrow %v, want row 1 and its spot for 2 at column 1, row 1", got.Panels[1].Y, got.Panels[1].Narrow)
	}
	if cfg.Panels[1].Narrow != nil {
		t.Errorf("the config given gained %v", cfg.Panels[1].Narrow)
	}
	reset, err := edited(got, changeFor(ui.Action{Kind: ui.ActionUnarrange, Columns: 2}, got))
	if err != nil {
		t.Fatal(err)
	}
	if reset.Arranged(2) {
		t.Error("still arranged for 2 after Reset")
	}
	narrower := layoutConfig()
	narrower.Grid.Columns = 2
	if _, err := edited(narrower, changeFor(place, narrower)); err == nil {
		t.Error("arranged for 2 columns a grid that has only 2")
	}
}

func TestChangeForIgnoresOtherActions(t *testing.T) {
	for _, k := range []ui.ActionKind{ui.ActionConfigure, ui.ActionRestart, ui.ActionLogs, ui.ActionEvent} {
		if changeFor(ui.Action{Kind: k, Panel: "a"}, layoutConfig()) != nil {
			t.Errorf("kind %d is a layout change", k)
		}
	}
}

func TestLayoutSaverWritesInOrder(t *testing.T) {
	var mu sync.Mutex
	var order []int
	release := make(chan struct{})
	s := &layoutSaver{done: make(chan error, 1), invalidate: func() {},
		write: func(_ string, change config.Change) error {
			<-release
			var c config.Config
			err := change(&c)
			mu.Lock()
			order = append(order, c.Grid.Columns)
			mu.Unlock()
			return err
		}}
	failed := errors.New("read-only")
	for i := range 3 {
		s.save(func(c *config.Config) error {
			c.Grid.Columns = i
			if i == 1 {
				return failed
			}
			return nil
		})
	}
	if n := len(s.since(0)); n != 3 {
		t.Errorf("%d changes, want 3", n)
	}
	close(release)
	s.wait()
	if !slices.Equal(order, []int{0, 1, 2}) {
		t.Errorf("written in order %v, want 0 1 2", order)
	}
	// The failed one is not applied to a config read again.
	if n := len(s.since(0)); n != 2 {
		t.Errorf("%d changes after the writes, want 2", n)
	}
	select {
	case err := <-s.done:
		if err != failed {
			t.Errorf("error %v, want %v", err, failed)
		}
	default:
		t.Error("the failed write was not reported")
	}
	s.save(func(*config.Config) error { t.Error("written after wait"); return nil })
	s.wait()
}

// With the file not watched, no reload replays changes, so none are
// kept for one.
func TestLayoutSaverUnwatched(t *testing.T) {
	s := &layoutSaver{done: make(chan error, 1), invalidate: func() {},
		write: func(string, config.Change) error { return nil }}
	s.save(func(*config.Config) error { return nil })
	s.unwatch()
	s.save(func(*config.Config) error { return nil })
	s.wait()
	if n := len(s.since(0)); n != 0 {
		t.Errorf("%d changes kept, want none", n)
	}
}

func TestLayoutSaverKeepsTheFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	cfg := layoutConfig()
	cfg.Grid.Columns = 6 // an edit made while tessera runs
	if err := config.Save(path, cfg); err != nil {
		t.Fatal(err)
	}
	s := &layoutSaver{path: path, done: make(chan error, 1), invalidate: func() {}}
	s.save(changeFor(ui.Action{Kind: ui.ActionDisable, Panel: "a"}, layoutConfig()))
	s.wait()
	select {
	case err := <-s.done:
		t.Fatal(err)
	default:
	}
	got, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.Grid.Columns != 6 || got.Panels[0].IsEnabled() {
		t.Errorf("got %d columns, a enabled %t, want 6 and false", got.Grid.Columns, got.Panels[0].IsEnabled())
	}
}

// readConfig reads the config file as Watch does through s, with the
// number of the latest change it has.
func readConfig(t *testing.T, s *layoutSaver) (config.Config, int) {
	t.Helper()
	data, err := s.readFile(s.path)
	if err != nil {
		t.Fatal(err)
	}
	c, err := config.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	return c, s.lastRead()
}

// A config read from the file comes with the number of the latest
// change it has, so the window applies only the later ones, even when
// a write lands between Watch's read and the window's.
func TestLayoutSaverReadsInStep(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := config.Save(path, layoutConfig()); err != nil {
		t.Fatal(err)
	}
	// Each write waits for a release; the first is released already.
	release := make(chan struct{}, 1)
	release <- struct{}{}
	s := &layoutSaver{path: path, done: make(chan error, 1), invalidate: func() {}}
	s.write = func(path string, change config.Change) error {
		<-release
		return config.Update(path, change)
	}
	disable := func(id string) config.Change {
		return changeFor(ui.Action{Kind: ui.ActionDisable, Panel: id}, layoutConfig())
	}
	s.save(disable("a"))
	s.running.Wait()
	cfg, seen := readConfig(t, s)
	if seen != 1 || cfg.Panels[0].IsEnabled() {
		t.Errorf("read change %d, a enabled %t, want 1 and false", seen, cfg.Panels[0].IsEnabled())
	}
	s.save(disable("b"))
	if later := s.since(seen); len(later) != 1 {
		t.Fatalf("%d changes after %d, want 1", len(later), seen)
	}
	s.forget(seen)
	if n := len(s.since(0)); n != 1 {
		t.Errorf("%d changes kept after forget, want 1", n)
	}
	release <- struct{}{}
	s.wait()
	if _, seen := readConfig(t, s); seen != 2 || len(s.since(seen)) != 0 {
		t.Errorf("read change %d with %d after it, want 2 and none", seen, len(s.since(seen)))
	}
}

// A reload goes to the window with the number of the latest change the
// file had when Watch read it, and to the plugins with the changes
// saved since.
func TestReloadedPairsTheRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := config.Save(path, layoutConfig()); err != nil {
		t.Fatal(err)
	}
	s := &layoutSaver{path: path, done: make(chan error, 1), invalidate: func() {}}
	stale, _ := readConfig(t, s) // read before the change is written
	s.save(changeFor(ui.Action{Kind: ui.ActionDisable, Panel: "a"}, layoutConfig()))
	s.wait()
	reloads := make(chan reload, 1)
	var applied config.Config
	reloaded(stale, nil, s, func(c config.Config) { applied = c }, reloads)
	if r := <-reloads; !r.valid || r.seen != 0 || !r.cfg.Panels[0].IsEnabled() {
		t.Errorf("reload of change %d, valid %t, a enabled %t, want 0, true and true", r.seen, r.valid, r.cfg.Panels[0].IsEnabled())
	}
	if applied.Panels[0].IsEnabled() {
		t.Error("the plugins run a enabled, without the change saved since")
	}

	// An error goes to the window alone.
	applied = config.Config{}
	reloaded(config.Config{}, errors.New("bad"), s, func(c config.Config) { applied = c }, reloads)
	if r := <-reloads; r.valid || r.err == nil {
		t.Errorf("reload valid %t, error %v, want an error alone", r.valid, r.err)
	}
	if applied.Panels != nil {
		t.Error("the plugins got a config")
	}
}

// Watch reads the file through the saver, so the change the host just
// saved comes back numbered and is not applied again.
func TestWatchReadsThroughTheSaver(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := config.Save(path, layoutConfig()); err != nil {
		t.Fatal(err)
	}
	from, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	s := &layoutSaver{path: path, done: make(chan error, 1), invalidate: func() {}}
	reloads := make(chan reload, 1)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- config.Watch(ctx, path, from, s.readFile, func(c config.Config, err error) {
			reloaded(c, err, s, func(config.Config) {}, reloads)
		})
	}()
	defer func() { cancel(); <-done }()
	s.save(changeFor(ui.Action{Kind: ui.ActionDisable, Panel: "a"}, layoutConfig()))
	select {
	case r := <-reloads:
		if !r.valid || r.seen != 1 || r.cfg.Panels[0].IsEnabled() {
			t.Errorf("reload of change %d, valid %t, a enabled %t, want 1, true and false", r.seen, r.valid, r.cfg.Panels[0].IsEnabled())
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no reload")
	}
	s.wait()
}

// A reload forgets the changes the file had when read and replays the
// later ones on it.
func TestLayoutSaverReplay(t *testing.T) {
	s := &layoutSaver{done: make(chan error, 1), invalidate: func() {},
		write: func(string, config.Change) error { return nil }}
	disable := func(id string) config.Change {
		return changeFor(ui.Action{Kind: ui.ActionDisable, Panel: id}, layoutConfig())
	}
	s.save(disable("a"))
	s.save(disable("b"))
	s.wait()
	file := layoutConfig()
	off := false
	file.Panels[0].Enabled = &off // change 1 is in the file
	got := s.replay(reload{cfg: file, seen: 1, valid: true})
	if got.Panels[0].IsEnabled() || got.Panels[1].IsEnabled() {
		t.Errorf("a enabled %t, b enabled %t, want both disabled", got.Panels[0].IsEnabled(), got.Panels[1].IsEnabled())
	}
	if n := len(s.since(0)); n != 1 {
		t.Errorf("%d changes kept, want change 2 alone", n)
	}
}

// A change takes the reload waiting first, so Add picks an id the file
// has free, and the plugins and the file get the change on top of it.
func TestWindowConfigChange(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	file := layoutConfig()
	file.Panels = append(file.Panels, config.Panel{ID: "clock", Plugin: "clock", X: 1, Y: 0, W: 1, H: 1})
	file.Theme = config.ThemeLight
	if err := config.Save(path, file); err != nil {
		t.Fatal(err)
	}
	layouts := &layoutSaver{path: path, done: make(chan error, 1), invalidate: func() {}}
	reloads := make(chan reload, 1)
	reloads <- reload{cfg: file, valid: true}
	var applied []config.Config
	var added []string
	redraws := 0
	w := &windowConfig{
		cfg:       layoutConfig(),
		theme:     config.ThemeDark,
		fileTheme: config.ThemeDark,
		reloads:   reloads,
		layouts:   layouts,
		themes:    &themeSaver{},
		toast:     &ui.Toaster{},
		apply:     func(c config.Config) { applied = append(applied, c) },
		redraw:    func() { redraws++ },
		added:     func(id string) { added = append(added, id) },
	}
	if !w.change(ui.Action{Kind: ui.ActionAdd, Plugin: "clock"}) {
		t.Fatal("Add changed nothing")
	}
	if !slices.Equal(added, []string{"clock-2"}) {
		t.Errorf("told of panels %v added, want [clock-2]: the id the reload left free", added)
	}
	ids := func(c config.Config) []string {
		var ids []string
		for _, p := range c.Panels {
			ids = append(ids, p.ID)
		}
		return ids
	}
	if got, want := strings.Join(ids(w.cfg), " "), "a b clock clock-2"; got != want {
		t.Errorf("panels %s, want %s", got, want)
	}
	if w.theme != config.ThemeLight {
		t.Errorf("theme %q after a reload to the light theme", w.theme)
	}
	if len(applied) != 2 || !reflect.DeepEqual(applied[1], w.cfg) {
		t.Errorf("applied %d configs, the last not the window's", len(applied))
	}
	if redraws == 0 {
		t.Error("no frame asked for")
	}

	// One that changes nothing shown is neither applied nor saved.
	applied = nil
	if w.change(ui.Action{Kind: ui.ActionEnable, Panel: "a"}) {
		t.Error("enabling a shown panel changed the grid")
	}
	if applied != nil {
		t.Errorf("applied %d configs", len(applied))
	}
	layouts.wait()
	saved, _ := readConfig(t, layouts)
	if got, want := strings.Join(ids(saved), " "), "a b clock clock-2"; got != want {
		t.Errorf("file has %s, want %s", got, want)
	}
	if layouts.last != 1 {
		t.Errorf("%d saves, want 1", layouts.last)
	}
}

func TestChangeForLayouts(t *testing.T) {
	apply := func(cfg config.Config, a ui.Action) config.Config {
		t.Helper()
		next, changed, err := config.Edit(cfg, changeFor(a, cfg))
		if err != nil {
			t.Fatalf("%v: %v", a, err)
		}
		if !changed {
			t.Errorf("%v: no change seen", a)
		}
		return next
	}
	cfg := layoutConfig()
	cfg = apply(cfg, ui.Action{Kind: ui.ActionAddLayout, Layout: "Focus"})
	if cfg.ShownLayout() != "Focus" || len(cfg.Panels) != 2 {
		t.Errorf("after New layout: %s %v", cfg.ShownLayout(), cfg.Panels)
	}
	// Showing a layout with the same panels is a change.
	cfg = apply(cfg, ui.Action{Kind: ui.ActionShowLayout, Layout: "Default"})
	cfg = apply(cfg, ui.Action{Kind: ui.ActionRenameLayout, Layout: "Home"})
	if got := cfg.LayoutNames(); !slices.Equal(got, []string{"Home", "Focus"}) {
		t.Errorf("after Rename: %v", got)
	}
	// Delete takes the layout the window showed, and no other.
	if _, err := edited(cfg, changeFor(ui.Action{Kind: ui.ActionDeleteLayout, Layout: "Focus"}, cfg)); err == nil {
		t.Error("deleting a layout not shown succeeded")
	}
	l, at := cfg.Shown()
	cfg = apply(cfg, ui.Action{Kind: ui.ActionDeleteLayout, Layout: "Home"})
	cfg = apply(cfg, ui.Action{Kind: ui.ActionRestoreLayout, Restore: &l, At: at})
	if got := cfg.LayoutNames(); !slices.Equal(got, []string{"Home", "Focus"}) || cfg.ShownLayout() != "Home" {
		t.Errorf("after Undo: %v, shown %s", got, cfg.ShownLayout())
	}
	if err := cfg.Validate(); err != nil {
		t.Error(err)
	}
}

// A change made to one layout is not written to another the file shows
// by then.
func TestChangeForRefusesAnotherLayout(t *testing.T) {
	cfg := layoutConfig()
	move := changeFor(ui.Action{Kind: ui.ActionStep, Panel: "a", Step: image.Pt(1, 0)}, cfg)
	file := layoutConfig()
	if err := file.AddLayout("Focus"); err != nil {
		t.Fatal(err)
	}
	if _, err := edited(file, move); err == nil {
		t.Error("a move made in Default was applied to Focus")
	}
	if _, err := edited(layoutConfig(), move); err != nil {
		t.Errorf("in Default: %v", err)
	}
}

// A change asked for of the layout the window drew is refused once a
// reload taken meanwhile shows another, though it is made from the
// reloaded config.
func TestChangeForOrigin(t *testing.T) {
	reloaded := layoutConfig()
	if err := reloaded.AddLayout("Focus"); err != nil {
		t.Fatal(err)
	}
	for _, a := range []ui.Action{
		{Kind: ui.ActionStep, Panel: "a", Step: image.Pt(1, 0), Origin: config.DefaultLayout},
		{Kind: ui.ActionEnable, Panel: "a", Origin: config.DefaultLayout},
		{Kind: ui.ActionRenameLayout, Layout: "Home", Origin: config.DefaultLayout},
		{Kind: ui.ActionAddLayout, Layout: "Copy", Origin: config.DefaultLayout},
	} {
		if _, err := edited(reloaded, changeFor(a, reloaded)); err == nil {
			t.Errorf("%v: applied to Focus", a)
		}
	}
}

// Deleting a layout takes any reload first, and before holds the
// layout as it was deleted, for its Undo.
func TestChangeDeleteAfterReload(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	two := layoutConfig()
	if err := two.AddLayout("Focus"); err != nil {
		t.Fatal(err)
	}
	if err := config.Save(path, two); err != nil {
		t.Fatal(err)
	}
	file := two
	file.Panels = append(slices.Clone(file.Panels), config.Panel{ID: "new", Plugin: "clock", X: 1, Y: 0, W: 1, H: 1})
	reloads := make(chan reload, 1)
	reloads <- reload{cfg: file, valid: true}
	w := &windowConfig{
		cfg:       two,
		theme:     config.ThemeDark,
		fileTheme: config.ThemeDark,
		reloads:   reloads,
		layouts:   &layoutSaver{path: path, done: make(chan error, 1), invalidate: func() {}},
		themes:    &themeSaver{},
		toast:     &ui.Toaster{},
		apply:     func(config.Config) {},
		redraw:    func() {},
	}
	if !w.change(ui.Action{Kind: ui.ActionDeleteLayout, Layout: "Focus", Origin: "Focus"}) {
		t.Fatal("Delete changed nothing")
	}
	w.layouts.wait()
	l, at := w.before.Shown()
	if l.Name != "Focus" || at != 1 || len(l.Panels) != 3 {
		t.Errorf("before: %s at %d with %d panels, want Focus at 1 with the reload's 3", l.Name, at, len(l.Panels))
	}
	ok, err := w.tryChange(ui.Action{Kind: ui.ActionAddLayout, Layout: "Default", Origin: "Default"})
	if ok || err == nil {
		t.Errorf("a new layout with a name taken: %t, %v, want an error to show in the dialog", ok, err)
	}
}

// The Undo of a deleted layout is refused once the file shows another
// layout than the one the Undo was pressed over.
func TestChangeForRestoreOrigin(t *testing.T) {
	cfg := layoutConfig()
	if err := cfg.AddLayout("Focus"); err != nil {
		t.Fatal(err)
	}
	gone, at := cfg.Shown()
	if err := cfg.DeleteLayout(); err != nil {
		t.Fatal(err)
	}
	restore := ui.Action{Kind: ui.ActionRestoreLayout, Restore: &gone, At: at, Origin: config.DefaultLayout}
	if _, err := edited(cfg, changeFor(restore, cfg)); err != nil {
		t.Errorf("over Default: %v", err)
	}
	other := cfg
	if err := other.AddLayout("Third"); err != nil {
		t.Fatal(err)
	}
	if _, err := edited(other, changeFor(restore, other)); err == nil {
		t.Error("restored over Third, a layout the Undo was not pressed over")
	}
}

// The Undo of Reset puts the spots back, disabled panels' included,
// unless the panels have been arranged for as many columns again.
func TestChangeForRestoreArrangement(t *testing.T) {
	cfg := layoutConfig()
	cfg.Panels = append(cfg.Panels, config.Panel{ID: "off", Plugin: "clock", Enabled: new(bool), X: 1, Y: 0, W: 1, H: 1})
	cfg.Panels[2].Narrow = map[int]config.Spot{2: {X: 1, Y: 3, W: 1, H: 1}}
	arranged, err := edited(cfg, changeFor(ui.Action{Kind: ui.ActionStep, Panel: "a", Step: image.Pt(1, 0), Columns: 2}, cfg))
	if err != nil {
		t.Fatal(err)
	}
	spots := arranged.Spots(2)
	if len(spots) != 3 {
		t.Fatalf("spots %v, want a, b and the disabled panel's", spots)
	}
	reset, err := edited(arranged, changeFor(ui.Action{Kind: ui.ActionUnarrange, Columns: 2}, arranged))
	if err != nil {
		t.Fatal(err)
	}
	undo := ui.Action{Kind: ui.ActionRestoreArrangement, Columns: 2, Spots: &spots, Origin: config.DefaultLayout}
	back, err := edited(reset, changeFor(undo, reset))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(back, arranged) {
		t.Errorf("restored %+v, want %+v", back.Panels, arranged.Panels)
	}
	if _, err := edited(back, changeFor(undo, back)); err == nil {
		t.Error("restored over an arrangement made since")
	}
	// Arranged again, with every panel that has a spot disabled since.
	again, err := edited(reset, changeFor(ui.Action{Kind: ui.ActionStep, Panel: "a", Step: image.Pt(1, 0), Columns: 2}, reset))
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"a", "b"} {
		if err := again.SetEnabled(id, false); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := edited(again, changeFor(undo, again)); err == nil {
		t.Error("restored over an arrangement made since, its panels disabled")
	}
	// Into another layout than the one it was reset in.
	other := reset
	if err := other.AddLayout("Focus"); err != nil {
		t.Fatal(err)
	}
	if _, err := edited(other, changeFor(undo, other)); err == nil {
		t.Error("restored into Focus an arrangement reset in Default")
	}
}

// A rename tells the plugins before they get the config so renamed.
func TestChangeRenameTellsThePlugins(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := config.Save(path, layoutConfig()); err != nil {
		t.Fatal(err)
	}
	var calls []string
	w := &windowConfig{
		cfg:       layoutConfig(),
		theme:     config.ThemeDark,
		fileTheme: config.ThemeDark,
		reloads:   make(chan reload, 1),
		layouts:   &layoutSaver{path: path, done: make(chan error, 1), invalidate: func() {}},
		themes:    &themeSaver{},
		toast:     &ui.Toaster{},
		apply:     func(c config.Config) { calls = append(calls, "apply "+c.ShownLayout()) },
		renamed:   func(old, new string) { calls = append(calls, "renamed "+old+" "+new) },
		redraw:    func() {},
	}
	if ok, err := w.tryChange(ui.Action{Kind: ui.ActionRenameLayout, Layout: "Home", Origin: config.DefaultLayout}); !ok || err != nil {
		t.Fatalf("rename: %t, %v", ok, err)
	}
	w.layouts.wait()
	if want := []string{"renamed Default Home", "apply Home"}; !slices.Equal(calls, want) {
		t.Errorf("calls %v, want %v", calls, want)
	}
}

// changeFor adds to a move only its origin layout: while that layout
// is shown, for random drags, steps and resizes, at random widths, on
// layouts with arrangements, it makes the change a.Change makes, which
// the grid previews.
func TestChangeForAddsOnlyOrigin(t *testing.T) {
	for seed := range uint64(200) {
		r := rand.New(rand.NewPCG(seed, 14))
		cfg := config.Default()
		cfg.Grid.Columns = 2 + r.IntN(5)
		for i := range 2 + r.IntN(6) {
			id := fmt.Sprint("p", i)
			if next, err := edited(cfg, func(c *config.Config) error { return c.Add(id, "clock") }); err == nil {
				cfg = next
			}
		}
		for range 30 {
			a := ui.Action{Panel: fmt.Sprint("p", r.IntN(len(cfg.Panels)))}
			switch r.IntN(3) {
			case 0:
				a.Kind = ui.ActionPlace
				a.Cell = ui.Cell{ID: a.Panel, X: r.IntN(cfg.Grid.Columns), Y: r.IntN(8), W: 1 + r.IntN(3), H: 1 + r.IntN(3)}
			case 1:
				a.Kind, a.Step = ui.ActionStep, image.Pt(r.IntN(3)-1, r.IntN(3)-1)
			default:
				a.Kind, a.Step = ui.ActionResize, image.Pt(r.IntN(3)-1, r.IntN(3)-1)
			}
			if r.IntN(2) == 0 {
				a.Columns = 1 + r.IntN(cfg.Grid.Columns-1)
			}
			preview, pChanged, pErr := config.Edit(cfg, a.Change())
			a.Origin = cfg.ShownLayout()
			commit, cChanged, cErr := config.Edit(cfg, changeFor(a, cfg))
			if pChanged != cChanged || (pErr == nil) != (cErr == nil) || !reflect.DeepEqual(preview, commit) {
				t.Fatalf("seed %d, %+v: preview %t %v, commit %t %v", seed, a, pChanged, pErr, cChanged, cErr)
			}
			cfg = commit
		}
	}
}

// A change that would leave the config invalid is refused before the
// window or the plugins get it, and nothing is saved.
func TestChangeRefusesAnInvalidResult(t *testing.T) {
	cfg := layoutConfig() // a 0 0, b 0 1, on 4 columns
	// A spot for 2 columns at column 5, which RestoreArrangement takes
	// and only Validate refuses.
	spots := map[string]config.Spot{"a": {X: 5, Y: 0, W: 1, H: 1}}
	applied, saved := false, false
	w := &windowConfig{
		cfg:     cfg,
		theme:   config.ThemeDark,
		reloads: make(chan reload, 1),
		layouts: &layoutSaver{done: make(chan error, 1), invalidate: func() {},
			write: func(string, config.Change) error { saved = true; return nil }},
		themes: &themeSaver{},
		toast:  &ui.Toaster{},
		apply:  func(config.Config) { applied = true },
		redraw: func() {},
	}
	ok, err := w.tryChange(ui.Action{Kind: ui.ActionRestoreArrangement, Columns: 2, Spots: &spots, Origin: config.DefaultLayout})
	w.layouts.wait()
	if ok || err == nil || !strings.Contains(err.Error(), "does not fit 2 columns") {
		t.Errorf("tryChange = %t, %v, want refused by Validate", ok, err)
	}
	if applied || saved || !reflect.DeepEqual(w.cfg, cfg) {
		t.Errorf("applied %t, saved %t, config %+v: want none and the config as it was", applied, saved, w.cfg.Panels)
	}
}
