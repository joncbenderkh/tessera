// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"context"
	"errors"
	"fmt"
	"image"
	"log"
	"math"
	"strings"
	"sync"
	"time"

	"gioui.org/app"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/paint"
	"gioui.org/unit"

	"github.com/joncbenderkh/tessera/internal/config"
	"github.com/joncbenderkh/tessera/internal/pluginhost"
	"github.com/joncbenderkh/tessera/internal/ui"
	"github.com/joncbenderkh/tessera/internal/ui/theme"
	"github.com/joncbenderkh/tessera/internal/uidebug"
	tesserav1 "github.com/joncbenderkh/tessera/proto/tessera/v1"
)

// reload is the latest valid config Watch read since the window last
// looked, if any, and why a later change could not be used, if one
// could not, as the toast shows it.
type reload struct {
	cfg   config.Config
	seen  int // the number of the latest layout change cfg has
	valid bool
	err   error
}

// queue hands a change Watch reported to the window, folded into one
// the window has not read yet: it keeps the latest valid config, with
// seen, which Apply already runs, and the latest error, unless a valid
// config followed it. Only Watch's goroutine calls it, so the send
// never blocks.
func queue(reloads chan reload, c config.Config, seen int, err error) {
	var r reload
	select {
	case r = <-reloads:
	default:
	}
	if err == nil {
		r.cfg, r.seen, r.valid, r.err = c, seen, true, nil
	} else {
		r.err = err
	}
	reloads <- r
}

// reloadToast is the kind of toast that reports a problem with the
// config file.
const reloadToast = "reload"

// themeSaveToast is the kind of toast that reports a failed theme
// save; the latest failure takes the place of one not yet read.
const themeSaveToast = "theme save"

// reloadError says what err from Watch means for the config file name,
// with detail giving its text: an edit was not applied, or changes may
// be missed.
func reloadError(name string, err error, detail func(error) string) error {
	if werr := (*config.WatchError)(nil); errors.As(err, &werr) {
		return fmt.Errorf("changes to %s may be missed: %s", name, detail(werr.Err))
	}
	return fmt.Errorf("%s not applied: %s", name, detail(err))
}

// brief is err's first problem, on one line, and how many more there
// are: a toast has no room for the list Validate gives, one per line,
// nor for a YAML error's excerpt of the file. The log has them in full.
func brief(err error) string {
	first, more := err, 0
	var joined interface{ Unwrap() []error }
	if errors.As(err, &joined) {
		if errs := joined.Unwrap(); len(errs) > 0 {
			first, more = errs[0], len(errs)-1
		}
	}
	line, _, cut := strings.Cut(first.Error(), "\n")
	switch {
	case more > 0:
		return fmt.Sprintf("%s (and %d more; see the log)", line, more)
	case cut:
		return line + " (see the log)"
	}
	return line
}

// themeOnReload is the theme to show after a reload changes the file's
// theme from was to now. Only a change in the file counts, and a save
// of the host's own still pending means the file is about to hold the
// theme shown; but a theme the file no longer offers gives way to the
// file's.
func themeOnReload(shown, was, now config.Theme, saving bool, offers func(config.Theme) bool) config.Theme {
	if (now == was || saving) && offers(shown) {
		return shown
	}
	return now
}

// minWidth and minHeight are the smallest window, in dp; larger text
// needs a taller one.
const minWidth, minHeight unit.Dp = 360, 240

// minWindowHeight is the smallest window height, in dp, that leaves
// room for the header and a tile of the smallest size, px tall in all.
func minWindowHeight(gtx layout.Context, px int) unit.Dp {
	return max(minHeight, unit.Dp(math.Ceil(float64(px)/float64(gtx.Metric.PxPerDp))))
}

// run draws the window until it is closed: the header, the grid of
// cfg's panels below it, with the edit bar between them in edit mode,
// and the toast and dialog over them. Each reload replaces cfg; one that
// failed keeps the last good one. Edit mode lists the plugins in
// pluginDir, and layouts saves its changes.
func run(window *app.Window, plugins *pluginhost.Manager, pluginDir string, cfg config.Config, reloads <-chan reload, saver *themeSaver, layouts *layoutSaver, debug *uidebug.Server) error {
	go func() {
		for range plugins.Changed() {
			window.Invalidate()
		}
	}()
	shaper := theme.NewShaper(true)
	var toast ui.Toaster
	w := &windowConfig{
		cfg:         cfg,
		theme:       cfg.Theme.OrDefault(),
		fileTheme:   cfg.Theme.OrDefault(),
		reloads:     reloads,
		layouts:     layouts,
		themes:      saver,
		toast:       &toast,
		apply:       plugins.Apply,
		renamed:     plugins.RenameLayout,
		reconfigure: plugins.Reconfigure,
		redraw:      window.Invalidate,
	}
	w.warnContrast()
	look := -1 // the w.look th was made for
	var th *theme.Theme

	shortest := minHeight // the window's least height, which large text raises
	mode := app.Windowed
	var (
		ops         op.Ops
		header      ui.Header
		grid        ui.Grid
		bar         ui.EditBar
		attention   ui.StatusList // the panels needing attention, from the header's status
		dialog      ui.Dialog
		configure   ui.ConfigDialog
		configuring string                // the layout shown when configure opened
		naming      ui.ConfigDialog       // the name for New layout… and Rename layout…
		named       ui.ActionKind         // which of them naming is for
		deleted     *ui.Action            // the Undo of the layout deleted, or the arrangement reset, last, if any
		undoPanel   string                // the panel the toast's Undo enables, if any
		undoLayout  string                // and the layout it is in
		namingFrom  string                // the layout shown when naming opened
		shown       = cfg.ShownLayout()   // the layout shown at the end of the last frame
		drawn       = cfg.ShownLayout()   // the layout the last frame drew, which input this frame was given on
		answers     = make(chan tried, 1) // TrySettings' answers for the Configure dialog
		editing     bool
		installed   []string // the plugins Add panel offers
	)
	w.added = grid.Added // grown once its plugin says what it needs
	// listPlugins lists the plugins installed, for Add panel….
	listPlugins := func() {
		var err error
		if installed, err = pluginhost.List(pluginDir); err != nil {
			toast.Show("Installed plugins not listed: " + err.Error())
		}
	}
	for {
		switch e := window.Event().(type) {
		case app.ConfigEvent:
			// Wayland drops a minimum size set while the window is not
			// windowed, so it is set again on the way back.
			if e.Config.Mode == app.Windowed && mode != app.Windowed {
				window.Option(app.MinSize(minWidth, shortest))
			}
			mode = e.Config.Mode
		case app.DestroyEvent:
			saver.wait()
			layouts.wait()
			return e.Err
		case app.FrameEvent:
			gtx := app.NewContext(&ops, e)
			behind := gtx
			if dialog.IsOpen() || configure.IsOpen() || naming.IsOpen() {
				behind = gtx.Disabled()
			}
			clicked := header.Theme.Clicked(behind)
			w.startFrame(saver.done, clicked)
			select {
			case err := <-layouts.done:
				toast.Show("Change not saved to the config file: " + err.Error())
			default:
			}
			if clicked {
				w.toggleTheme()
			}
			if header.Status.Clicked(behind) {
				attention.Toggle(behind.Focused(&header.Status.Clickable))
				if attention.IsOpen() {
					grid.CloseMenus() // one menu at a time
					bar.Close()
					header.CloseMenu()
				}
			}
			if header.Edit.Clicked(behind) {
				editing = !editing
				if editing {
					listPlugins()
				}
			}
			if id, ok := toast.Acted(behind); ok {
				// The toast holds one action: the panel's Undo if
				// undoPanel is set, else the deleted layout's or the
				// reset arrangement's.
				if undoPanel == "" && id == layoutUndo {
					if deleted != nil {
						// A layout put back over the layout drawn last
						// frame, which the file must still show; an
						// arrangement, into the layout it was reset in.
						a := *deleted
						if a.Origin == "" {
							a.Origin = drawn
						}
						w.change(a)
						deleted = nil
					}
				} else if id == undoPanel {
					w.change(ui.Action{Kind: ui.ActionEnable, Panel: id, Origin: undoLayout})
				}
				undoPanel, deleted = "", nil
			}
			if !editing {
				bar.Close()
			}
			header.Edit.Toggle, header.Edit.Pressed = true, editing
			grid.Edit = editing
			if look != w.look {
				look = w.look
				th, header.NextTheme, header.NextDark = w.themeLook(shaper)
			}
			paint.Fill(gtx.Ops, th.Bg)
			states := plugins.States()
			drawing := w.cfg.ShownLayout() // the layout this frame draws
			header.Layouts, header.Shown = w.cfg.LayoutNames(), drawing
			head := header.Layout(behind, th, ui.StatusOf(states))
			var actions []ui.Action
			if name, ok := header.LayoutChosen(); ok {
				actions = append(actions, ui.Action{Kind: ui.ActionShowLayout, Layout: name})
			}
			if header.MenuShown() {
				grid.CloseMenus() // one menu at a time
				bar.Close()
				attention.Close()
			}
			if h := minWindowHeight(gtx, head.Size.Y+grid.MinHeight(gtx, th)); h != shortest {
				shortest = h
				window.Option(app.MinSize(minWidth, shortest))
			}
			top := head.Size.Y
			if editing {
				bgtx := behind
				bgtx.Constraints = layout.Constraints{Max: image.Pt(gtx.Constraints.Max.X, max(gtx.Constraints.Max.Y-top, 0))}
				st := op.Offset(image.Pt(0, top)).Push(gtx.Ops)
				adding := bar.Adding()
				bar.Shown = grid.ShownColumns()
				dims, chosen := bar.Layout(bgtx, th, w.cfg, installed, grid.EditHint())
				st.Pop()
				if bar.MenuOpened() {
					grid.CloseMenus() // one menu at a time
					header.CloseMenu()
				}
				if bar.Adding() && !adding {
					// Plugins installed since edit mode began show next frame.
					listPlugins()
					gtx.Execute(op.InvalidateCmd{})
				}
				top += dims.Size.Y
				actions = append(actions, chosen...)
			}
			grid.Covered = editing && bar.MenuShown() || attention.IsOpen() || header.MenuShown()
			content := behind
			content.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, max(gtx.Constraints.Max.Y-top, 0)))
			st := op.Offset(image.Pt(0, top)).Push(gtx.Ops)
			_, chosen := grid.Layout(content, th, w.cfg, states)
			st.Pop()
			if grid.MenuOpened() {
				header.CloseMenu() // one menu at a time
				if editing {
					bar.Close()
				}
				gtx.Execute(op.InvalidateCmd{})
			}
			actions = append(actions, chosen...)
			if grid.MenuOpened() || editing && bar.MenuOpened() {
				attention.Close()
			}
			listed := attention.IsOpen()
			actions = append(actions, attention.Layout(behind, th, states, header.StatusAnchor(), &header.Status)...)
			header.LayoutTip(behind, th)
			if listed && !attention.IsOpen() {
				// The grid was drawn covered: drawn again, uncovered.
				gtx.Execute(op.InvalidateCmd{})
			}
			plugins.SetColumns(grid.ShownColumns())
			for _, a := range actions {
				// Asked for of the layout drawn last frame, before any
				// reload or change since; once another is shown, only
				// a switch still makes sense, as the panels the input
				// was given on are gone.
				a.Origin = drawn
				if a.Kind != ui.ActionShowLayout && w.cfg.ShownLayout() != drawn {
					continue
				}
				if (a.Kind == ui.ActionAddLayout || a.Kind == ui.ActionRenameLayout) && a.Layout == "" {
					openNaming(&naming, a.Kind, w.cfg)
					named, namingFrom = a.Kind, drawn
					continue
				}
				if a.Kind == ui.ActionDeleteLayout {
					a.Layout = drawn
					if w.change(a) {
						// As it was deleted, after any reload it took.
						l, at := w.before.Shown()
						deleted = &ui.Action{Kind: ui.ActionRestoreLayout, Restore: &l, At: at}
						undoPanel = ""
						toast.ShowAction("Layout "+l.Name+" deleted", "Undo", layoutUndo)
					}
					continue
				}
				if a.Kind == ui.ActionUnarrange {
					// The spots as they were dropped, after any reload
					// it took.
					if w.change(a) {
						spots := w.before.Spots(a.Columns)
						deleted = &ui.Action{Kind: ui.ActionRestoreArrangement, Columns: a.Columns, Spots: &spots, Origin: a.Origin}
						undoPanel = ""
						toast.ShowAction(fmt.Sprintf("Arrangement for %d columns reset", a.Columns), "Undo", layoutUndo)
					}
					continue
				}
				if changeFor(a, w.cfg) != nil {
					switch changed := w.change(a); {
					case a.Kind == ui.ActionEnable:
						toast.DropAction(a.Panel) // nothing left to undo
					case changed && a.Kind == ui.ActionDisable:
						toast.ShowAction("Panel "+a.Panel+" disabled", "Undo", a.Panel)
						undoPanel, undoLayout, deleted = a.Panel, a.Origin, nil
					}
					continue
				}
				if a.Kind == ui.ActionConfigure {
					openConfigure(&configure, &toast, w.cfg, states, a.Panel)
					configuring = drawn
					continue
				}
				if act(a, plugins, states, &grid, &toast, &dialog) {
					// A scroll range the plugin's queue refused goes
					// again in a moment.
					gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(scrollRetry)})
				}
			}
			select {
			case t := <-answers:
				if configure.IsOpen() && configure.Panel == t.panel {
					w.settingsTried(&configure, t)
				}
			default:
			}
			// Deferred after the tiles' popovers, which are deferred too, so
			// the toast and the dialogs stay on top of them.
			over := op.Record(gtx.Ops)
			toast.Inert = dialog.IsOpen() || configure.IsOpen() || naming.IsOpen()
			toast.Layout(gtx, th)
			configure.Layout(gtx, th)
			naming.Layout(gtx, th)
			if s, ok := naming.Submitted(); ok {
				a := ui.Action{Kind: named, Layout: layoutName(s), Origin: namingFrom}
				if ok, err := w.tryChange(a); err != nil {
					naming.Failed(nil, err.Error())
				} else {
					naming.Close()
					if old := w.before.ShownLayout(); ok && named == ui.ActionRenameLayout {
						// The same layout, named anew: its panel's Undo
						// and growths stay.
						renamed := func(s *string) {
							if *s == old {
								*s = a.Layout
							}
						}
						renamed(&shown)
						renamed(&drawing)
						renamed(&undoLayout)
						if deleted != nil {
							renamed(&deleted.Origin)
						}
					}
				}
			}
			if s, ok := configure.Submitted(); ok {
				t := tried{layout: configuring, panel: configure.Panel, plugin: configure.Plugin, original: configure.Original, settings: s}
				if w.changedSince(t) {
					// Not tried either: the plugin keeps the file's.
					configure.Failed(nil, "Not saved: "+errChanged.Error())
				} else {
					go func() {
						t.err = plugins.TrySettingsIn(context.Background(), t.layout, t.panel, t.settings)
						answers <- t
						window.Invalidate()
					}()
				}
			}
			dialog.Layout(gtx, th)
			drawn = drawing
			if now := w.cfg.ShownLayout(); now != shown {
				// A panel's Undo is for the layout it was disabled in,
				// whose panel ids another layout may use too.
				shown = now
				toast.DropAction(undoPanel)
				undoPanel = ""
				grid.ForgetLayout()
			}
			op.Defer(gtx.Ops, over.Stop())
			debug.Frame(gtx.Ops, e.Size)
			e.Frame(gtx.Ops)
		}
	}
}

// layoutUndo is the tag of the toast whose Undo puts back the layout
// deleted, or the arrangement reset, last; a panel's id tags those that
// enable a panel again.
const layoutUndo = "\x00layout"

// nameSchema is the form naming a layout.
const nameSchema = `{"type": "object", "properties": {"name": {"type": "string", "title": "Name",
"description": "1 to 40 characters, shown in the header's layout menu."}}, "required": ["name"]}`

// openNaming opens d for the name of the layout New layout… (kind
// ActionAddLayout) makes or Rename layout… gives the one cfg shows.
func openNaming(d *ui.ConfigDialog, kind ui.ActionKind, cfg config.Config) {
	shown := cfg.ShownLayout()
	if kind == ui.ActionRenameLayout {
		d.Open("", "", nameSchema, config.Settings{"name": shown})
		d.Title, d.Subtitle = "Rename layout", "Layout "+shown
		return
	}
	d.Open("", "", nameSchema, nil)
	d.Title, d.Subtitle = "New layout", "A copy of "+shown+", with its panels and their settings"
}

// layoutName is the name the naming form gives, or "" if none.
func layoutName(s config.Settings) string {
	name, _ := s["name"].(string)
	return name
}

// outcome is what the host does about an event its plugin did not get.
type outcome struct {
	resend   bool   // a scroll range to send again shortly
	unselect bool   // an activation not to show as done
	toast    string // what to tell the user
	logged   error  // what to log
}

// eventOutcome is the outcome of sending ev, which HandleEvent answered
// with err. A busy plugin gets a scroll range again soon; an activation
// it did not get loses its highlight, and the user hears so if the
// plugin was busy. A panel that is not live is about to get a new view,
// so only other errors are logged.
func eventOutcome(ev *tesserav1.HandleEventRequest, err error) outcome {
	if err == nil {
		return outcome{}
	}
	busy := errors.Is(err, pluginhost.ErrBusy)
	var o outcome
	switch {
	case ev.GetScroll() != nil:
		o.resend = busy
	case ev.GetActivate() != nil:
		o.unselect = true
		if busy {
			o.toast = "Panel busy; try again"
		}
	}
	if !busy && !errors.Is(err, pluginhost.ErrNotLive) {
		o.logged = err
	}
	return o
}

// scrollRetry is how soon a scroll range refused by a busy plugin's
// queue is sent again.
const scrollRetry = 100 * time.Millisecond

// act carries out what the user asked for from a tile, and reports
// whether a frame soon should send a refused scroll range again.
func act(a ui.Action, plugins *pluginhost.Manager, states []pluginhost.PanelState, grid *ui.Grid, toast *ui.Toaster, dialog *ui.Dialog) bool {
	switch a.Kind {
	case ui.ActionRestart:
		switch err := plugins.Restart(a.Panel); {
		case errors.Is(err, pluginhost.ErrStarting):
			toast.Show("Already restarting")
		case err != nil:
			toast.Show("Not restarted: " + err.Error())
		}
	case ui.ActionEvent:
		o := eventOutcome(a.Event, plugins.HandleEvent(a.Panel, a.Event))
		if o.resend {
			grid.Unsent(a.Panel, a.Event.GetScroll().GetWidgetId())
		}
		if o.unselect {
			grid.Unselect(a.Panel, a.Event)
		}
		if o.toast != "" {
			toast.Show(o.toast)
		}
		if o.logged != nil {
			log.Printf("panel %s: event not sent: %v", a.Panel, o.logged)
		}
		return o.resend
	case ui.ActionLogs:
		plugin := a.Panel
		for _, s := range states {
			if s.ID == a.Panel {
				plugin = s.Plugin
			}
		}
		dialog.Open("Logs: "+a.Panel, "Plugin "+plugin+", newest last", strings.Join(plugins.Logs(a.Panel), "\n"))
	}
	return false
}

// themeSaver writes the theme to the config file in the background. It
// rereads the file first, so edits made since tessera started are kept,
// and it never writes over a file it cannot parse or one that changes
// while it saves. Saves run one at a time, each writing the latest
// theme asked for; a failure is reported only if no later save was asked
// for, since that one replaces it.
type themeSaver struct {
	path       string
	done       chan error // a failed save's error
	invalidate func()
	write      func(path string, t config.Theme) error // saveTheme if nil
	logf       func(format string, v ...any)           // log.Printf if nil

	mu      sync.Mutex // held while saving
	want    sync.Mutex // guards theme, asked, handled, written and closed
	theme   config.Theme
	asked   int // saves asked for so far
	handled int // saves asked for when the latest write began
	written int // saves asked for when the latest write ended
	closed  bool
	running sync.WaitGroup
}

// wait returns once every save asked for has finished. Saves asked for
// later are ignored, since the host is exiting.
func (s *themeSaver) wait() {
	s.want.Lock()
	s.closed = true
	s.want.Unlock()
	s.running.Wait()
}

// latest is the number of saves asked for so far.
func (s *themeSaver) latest() int {
	s.want.Lock()
	defer s.want.Unlock()
	return s.asked
}

// pending reports whether a save asked for has not been written yet.
func (s *themeSaver) pending() bool {
	s.want.Lock()
	defer s.want.Unlock()
	return s.asked != s.written
}

func (s *themeSaver) save(t config.Theme) {
	s.want.Lock()
	defer s.want.Unlock()
	if s.closed {
		return
	}
	s.theme = t
	s.asked++
	s.running.Add(1)
	go func() {
		defer s.running.Done()
		s.mu.Lock()
		defer s.mu.Unlock()
		s.want.Lock()
		t, asked := s.theme, s.asked
		if asked == s.handled {
			// An earlier goroutine already wrote this theme.
			s.want.Unlock()
			return
		}
		s.handled = asked
		s.want.Unlock()
		write := s.write
		if write == nil {
			write = saveTheme
		}
		logf := s.logf
		if logf == nil {
			logf = log.Printf
		}
		err := write(s.path, t)
		s.want.Lock()
		superseded := s.asked != asked
		s.written = asked
		s.want.Unlock()
		if err != nil && superseded {
			logf("theme %s not saved, overtaken by a later click: %v", t, err)
		}
		if err != nil && !superseded {
			failed := &themeSaveError{asked: asked, err: err}
			select {
			case s.done <- failed:
			default:
				// The latest failure replaces one not yet shown, which
				// may be for a theme no longer showing. Saves run one at
				// a time, so no other send comes between.
				select {
				case old := <-s.done:
					logf("theme not saved, overtaken by a later failure: %v", old)
				default:
				}
				s.done <- failed
			}
			s.invalidate()
		}
	}()
}

// themeSaveError is a failed theme save.
type themeSaveError struct {
	asked int // the saves asked for when the failed save began
	err   error
}

// toggleTheme shows the next theme and saves it.
func (w *windowConfig) toggleTheme() {
	w.toast.Drop(themeSaveToast) // overtaken
	w.setTheme(w.cfg.NextTheme(w.theme))
	w.themes.save(w.theme)
}

// startFrame takes a reload waiting, then reports a failed theme save
// from saveErrs: the window goes back to the theme of the latest
// reload, the file's as far as it knows, and says so. A reload still to
// come, of the host's own earlier save or an edit, then shows the
// file's theme. A failure a later click has overtaken, clicked being
// one in this frame, is only logged.
func (w *windowConfig) startFrame(saveErrs <-chan error, clicked bool) {
	w.takeReload()
	var err error
	select {
	case err = <-saveErrs:
	default:
		return
	}
	logf := w.logf
	if logf == nil {
		logf = log.Printf
	}
	var failed *themeSaveError
	if clicked || errors.As(err, &failed) && failed.asked != w.themes.latest() {
		logf("theme not saved, overtaken by a later click: %v", err)
		return
	}
	logf("theme not saved: %v", err)
	if w.theme != w.fileTheme {
		w.setTheme(w.fileTheme)
	}
	w.toast.Put(themeSaveToast, "Theme not saved, so showing the config file's: "+brief(err))
}

func (e *themeSaveError) Error() string { return e.err.Error() }
func (e *themeSaveError) Unwrap() error { return e.err }

// errThemeDropped is saveTheme's refusal of a theme the file no longer
// defines.
var errThemeDropped = errors.New("the config file no longer defines it")

// saveTheme writes t as the file's theme, unless the file has dropped
// t since: then it returns errThemeDropped.
func saveTheme(path string, t config.Theme) error {
	return update(path, func(c *config.Config) error {
		if !c.Offers(t) {
			return errThemeDropped
		}
		c.Theme = t
		return nil
	})
}
