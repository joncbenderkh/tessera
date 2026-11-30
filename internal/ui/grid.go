// SPDX-License-Identifier: GPL-3.0-or-later

package ui

import (
	"cmp"
	"fmt"
	"image"
	"math"
	"slices"

	"gioui.org/f32"
	"gioui.org/gesture"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"

	"github.com/joncbenderkh/tessera/internal/config"
	"github.com/joncbenderkh/tessera/internal/pluginhost"
	"github.com/joncbenderkh/tessera/internal/ui/theme"
	tesserav1 "github.com/joncbenderkh/tessera/proto/tessera/v1"
)

// Cell is a panel's place on the grid, in cells.
type Cell struct {
	ID         string
	X, Y, W, H int
}

func (c Cell) overlaps(d Cell) bool {
	return c.X < d.X+d.W && d.X < c.X+c.W && c.Y < d.Y+d.H && d.Y < c.Y+c.H
}

// Columns is how many grid columns a window width dp wide shows: the
// configured count, at most 2 at Compact widths and 1 at Narrow ones,
// and never so many that a column is narrower than minColumn.
func Columns(width unit.Dp, configured int) int {
	switch {
	case width <= Narrow:
		return 1
	case width <= Compact:
		configured = min(configured, 2)
	}
	content := min(width-2*contentPadding(width), maxContent)
	return max(min(configured, int((content+gridGap)/(minColumn+gridGap))), 1)
}

// Arrange places the enabled panels on a grid columns wide, for a config
// whose grid is configured columns wide, as config.Config.At has them:
// on a grid as wide as the config's, each where the config puts it,
// gaps and all; on a narrower one, where its arrangement for that many
// columns does, or flowed in reading order if it has none. The cells
// come in reading order.
func Arrange(panels []config.Panel, configured, columns int) []Cell {
	v := config.Config{Grid: config.Grid{Columns: configured}, Panels: panels}.At(columns)
	var cells []Cell
	for _, p := range v.Panels {
		if p.IsEnabled() {
			cells = append(cells, Cell{ID: p.ID, X: p.X, Y: p.Y, W: p.W, H: p.H})
		}
	}
	slices.SortStableFunc(cells, func(a, b Cell) int { return cmp.Or(cmp.Compare(a.Y, b.Y), cmp.Compare(a.X, b.X)) })
	return cells
}

// Grid lays out the panels of a config as tiles, and scrolls them when
// they are taller than the window.
type Grid struct {
	// Edit is edit mode: the tiles can be dragged by the head to move
	// them, by any edge or corner to resize them, and moved and resized
	// with the arrow keys. In a window that shows fewer than all the
	// config's columns, that arranges the panels for that many.
	Edit bool
	// Covered is set while a menu over the grid takes the keys, so the
	// arrow keys move no panel behind it.
	Covered bool

	columns    int    // the columns the last Layout showed
	configured int    // the columns of the last Layout's config
	wide       bool   // the last Layout's config has more columns than any window shows
	opened     bool   // the last Layout opened a tile's menu
	follow     string // the panel the keyboard moved last frame, kept in view
	tiles      map[string]*tile
	scroll     gesture.Scroll
	offset     int                        // px scrolled down
	placed     map[string]image.Rectangle // each tile's bounds, for tests
	sizes      tileSizes                  // minTile's last result
	// grow holds the panels Add panel made in this edit mode, until
	// their plugins describe themselves while the panels can move, and
	// they grow to their default and least sizes.
	grow map[string]bool
}

// tileSizes caches minTile for a text size and head.
type tileSizes struct {
	metric     unit.Metric
	th         *theme.Theme
	narrow, ok bool
	least      image.Point
	stacked    int
	head       int
}

// minTile is minTile, measured again only when the text size, the
// theme or the head changes.
func (g *Grid) minTile(gtx layout.Context, th *theme.Theme, narrow bool) (image.Point, int, int) {
	if s := g.sizes; !s.ok || s.metric != gtx.Metric || s.th != th || s.narrow != narrow {
		least, stacked, head := minTile(gtx, th, narrow)
		g.sizes = tileSizes{metric: gtx.Metric, th: th, narrow: narrow, ok: true, least: least, stacked: stacked, head: head}
	}
	return g.sizes.least, g.sizes.stacked, g.sizes.head
}

// Added tells the grid that Add panel made panel id. Once its plugin
// has described itself, while the panels can move (see Movable), the
// grid asks, with an ActionPlace, to make it as large as the plugin's
// default size and its least size, moved left if the grid's edge is in
// the way. Leaving edit mode first forgets it.
func (g *Grid) Added(id string) {
	if g.grow == nil {
		g.grow = map[string]bool{}
	}
	g.grow[id] = true
}

// ForgetLayout drops what the tiles hold for the layout shown, as when
// another is shown, whose panel with the same id is another panel: the
// growths Add panel's panels wait for, a drag under way, which its
// release then drops nowhere, and an open menu.
func (g *Grid) ForgetLayout() {
	g.grow = nil
	for _, t := range g.tiles {
		t.drag, t.dropped, t.open = dragNone, dragNone, false
	}
}

// ShownColumns is how many columns the last Layout showed, or 0 before
// the first.
func (g *Grid) ShownColumns() int { return g.columns }

// MinHeight is the shortest content area, at gtx's width and text size,
// that shows a whole tile of the smallest size: one whose menu, or
// failed panel's buttons, just fit. The window keeps at least this much
// room below its header.
func (g *Grid) MinHeight(gtx layout.Context, th *theme.Theme) int {
	width := widthDp(gtx)
	least, stacked, _ := g.minTile(gtx, th, width <= Narrow)
	return 2*gtx.Dp(contentPadding(width)) + max(least.Y, stacked)
}

// ActionKind is what the user asked for from a tile.
type ActionKind int

const (
	// ActionConfigure is the menu's Configure…, which opens the
	// panel's settings.
	ActionConfigure ActionKind = iota
	// ActionDisable is the menu's Disable panel.
	ActionDisable
	// ActionRestart is the error tile's Restart.
	ActionRestart
	// ActionLogs is the error tile's Logs.
	ActionLogs
	// ActionEvent is input for the panel's plugin, in Event.
	ActionEvent
	// ActionPlace moves or resizes the panel to Cell, from a drag in
	// edit mode, or to the size a panel Add panel made needs (see
	// Grid.Added).
	ActionPlace
	// ActionStep moves the panel by Step, from an arrow key in edit
	// mode: a column sideways, or past the next panel up or down, as
	// config.Config.Step does.
	ActionStep
	// ActionResize makes the panel wider and taller by Step, from Shift
	// and an arrow key in edit mode, as config.Config.Resize does.
	ActionResize
	// ActionEnable is the edit bar's Enable for a disabled panel.
	ActionEnable
	// ActionAdd is the edit bar's Add panel, with the plugin in Plugin.
	ActionAdd
	// ActionShowLayout is the header's layout menu, with the layout
	// chosen in Layout.
	ActionShowLayout
	// ActionAddLayout is the edit bar's New layout…: with no Layout,
	// it asks for the name; with one, it adds a copy of the layout
	// shown by that name.
	ActionAddLayout
	// ActionRenameLayout is the edit bar's Rename layout…: with no
	// Layout, it asks for the name; with one, it renames the layout
	// shown to it.
	ActionRenameLayout
	// ActionDeleteLayout is the edit bar's Delete layout, of the
	// layout shown.
	ActionDeleteLayout
	// ActionRestoreLayout puts Restore back at At among the layouts,
	// and shows it: the Undo of a deleted layout.
	ActionRestoreLayout
	// ActionUnarrange is the edit bar's Reset arrangement, which drops
	// the arrangement for Columns, so the panels flow there again.
	ActionUnarrange
	// ActionRestoreArrangement puts Spots back as the arrangement for
	// Columns: the Undo of ActionUnarrange.
	ActionRestoreArrangement
)

// Action is a request from panel Panel's tile, or from the edit bar,
// which the host carries out.
type Action struct {
	Kind   ActionKind
	Panel  string
	Event  *tesserav1.HandleEventRequest // for ActionEvent
	Cell   Cell                          // for ActionPlace
	Step   image.Point                   // for ActionStep and ActionResize
	Plugin string                        // for ActionAdd
	Layout string                        // for the layout actions
	// Columns, for ActionPlace, ActionStep and ActionResize from a
	// window that showed fewer than all the grid's columns, is how many
	// it showed: the change is to the arrangement for that many (see
	// config.Config.InArrangement). For ActionUnarrange, it is the
	// arrangement dropped.
	Columns int
	// Origin, if set, is the layout shown when the user asked for the
	// action, which a change to a layout or its panels must still find
	// shown; the host sets it.
	Origin string
	// Restore and At are the layout ActionRestoreLayout puts back,
	// and where.
	Restore *config.Layout
	At      int
	// Spots, by panel id, are the arrangement ActionRestoreArrangement
	// puts back; a pointer, so an Action stays comparable.
	Spots *map[string]config.Spot
}

// Change is the config change a, an ActionPlace, ActionStep or
// ActionResize, asks for, as the host makes it and the grid previews
// it; nil for other kinds. With Columns set, it is made in the
// arrangement for that many (see config.Config.InArrangement), and
// refused if the grid no longer has more columns than that: the panels
// a window that wide shows are not those a saw.
func (a Action) Change() config.Change {
	var change config.Change
	switch a.Kind {
	case ActionPlace:
		change = func(c *config.Config) error { return c.Place(a.Panel, a.Cell.X, a.Cell.Y, a.Cell.W, a.Cell.H) }
	case ActionStep:
		change = func(c *config.Config) error { return c.Step(a.Panel, a.Step.X, a.Step.Y) }
	case ActionResize:
		change = func(c *config.Config) error { return c.Resize(a.Panel, a.Step.X, a.Step.Y) }
	default:
		return nil
	}
	if a.Columns == 0 {
		return change
	}
	return func(c *config.Config) error {
		if a.Columns >= c.Grid.Columns {
			return fmt.Errorf("the grid no longer has more than %d columns", a.Columns)
		}
		return c.InArrangement(a.Columns, change)
	}
}

// Movable reports whether the last Layout let the panels move: it was in
// edit mode, and showed a column or more.
func (g *Grid) Movable() bool { return g.Edit && g.columns > 0 }

// MenuOpened reports whether the last Layout opened a tile's menu.
func (g *Grid) MenuOpened() bool { return g.opened }

// CloseMenus closes the tiles' menus, as when another menu opens.
func (g *Grid) CloseMenus() {
	for _, t := range g.tiles {
		t.open = false
	}
}

// EditHint is the hint for the edit bar after the last Layout: how to
// move panels, and, in a window that shows fewer than all the config's
// columns, that this arranges them for that many. It holds for the
// frame edit mode starts in too, since the last Layout measured the
// columns.
func (g *Grid) EditHint() string {
	if g.columns > 0 && g.columns < g.configured {
		hint := fmt.Sprintf(HintNarrow, g.columns, g.configured)
		if g.wide {
			hint += " " + HintWide
		}
		return hint
	}
	return HintMove
}

const (
	gridGap    unit.Dp = 14   // the space between tiles
	maxContent unit.Dp = 1600 // the widest the grid gets
	// minColumn is the narrowest a column gets; large text widens it
	// further, to fit a failed panel's buttons (minTile).
	minColumn unit.Dp = 200
)

// Unselect takes back the activation that sent event in panel's latest
// frame, one its plugin did not get, and highlights the last activation
// left, or the one from before the frame.
func (g *Grid) Unselect(panel string, event *tesserav1.HandleEventRequest) {
	t := g.tiles[panel]
	if t == nil {
		return
	}
	h := t.content.history
	for i := len(h) - 1; i > 0; i-- {
		if h[i].event == event {
			t.content.history = slices.Delete(h, i, i+1)
			t.content.selected = t.content.history[len(t.content.history)-1].id
			return
		}
	}
}

// Unsent makes panel's view send the visible range of its widget id
// again on the next frame, for one its plugin's queue refused.
func (g *Grid) Unsent(panel, id string) {
	if t := g.tiles[panel]; t != nil {
		delete(t.content.sent, "id:"+id)
	}
}

// contentPadding is the padding around the grid at a window width.
func contentPadding(width unit.Dp) unit.Dp {
	switch {
	case width <= Narrow:
		return 14
	case width <= Compact:
		return 20
	}
	return 28
}

// Layout draws cfg's enabled panels, with the state of each from states,
// over gtx's constraints, and returns what the user asked for from them.
func (g *Grid) Layout(gtx layout.Context, th *theme.Theme, cfg config.Config, states []pluginhost.PanelState) (layout.Dimensions, []Action) {
	if !g.Edit {
		g.grow = nil // panels added in edit mode grow only there
	}
	area := gtx.Constraints.Max
	width := widthDp(gtx)
	pad := gtx.Dp(contentPadding(width))
	content := max(min(area.X-2*pad, gtx.Dp(maxContent)), 0)
	// Large text takes fewer columns and taller rows: a tile never gets
	// too small for a failed panel's buttons.
	least, stacked, headH := g.minTile(gtx, th, width <= Narrow)
	gap := gtx.Dp(gridGap)
	columns := max(min(Columns(width, cfg.Grid.Columns), (content+gap)/(least.X+gap)), 1)
	// The layout as this window shows it, which edit mode changes.
	view := cfg.At(columns)
	cells := Arrange(view.Panels, columns, columns)
	// stamp gives a move from this window the columns it shows, if fewer
	// than the grid's: the arrangement it changes.
	stamp := func(a Action) Action {
		if columns < cfg.Grid.Columns {
			a.Columns = columns
		}
		return a
	}
	colW := max((content-gap*(columns-1))/columns, 0)
	rowH := max(gtx.Dp(unit.Dp(cfg.Grid.RowHeight)), least.Y)
	if colW < least.X {
		rowH = max(rowH, stacked)
	}
	rows := 0
	for _, c := range cells {
		rows = max(rows, c.Y+c.H)
	}
	height := 2 * pad
	if rows > 0 {
		height += rows*rowH + (rows-1)*gap
	}
	if g.Edit {
		// Room to scroll the last panel out of the top, so a drag can
		// reach the empty rows below it.
		height += max(area.Y-2*pad, 0)
	}

	overflow := max(height-area.Y, 0)
	g.offset += g.scroll.Update(gtx.Metric, gtx.Source, gtx.Now, gesture.Vertical,
		pointer.ScrollRange{}, pointer.ScrollRange{Min: -g.offset, Max: overflow - g.offset})
	g.offset = min(max(g.offset, 0), overflow)
	// A panel the keyboard moved is scrolled into view, its top first,
	// so it stays laid out and keeps the focus.
	if i := slices.IndexFunc(cells, func(c Cell) bool { return c.ID == g.follow }); i >= 0 {
		c := cells[i]
		top := pad + c.Y*(rowH+gap)
		bottom := top + c.H*rowH + (c.H-1)*gap
		g.offset = min(max(g.offset, bottom+pad-area.Y), top-pad)
		g.offset = min(max(g.offset, 0), overflow)
	}
	g.follow = ""
	defer clip.Rect{Max: area}.Push(gtx.Ops).Pop()
	g.scroll.Add(gtx.Ops)
	defer viewport(gtx, image.Rectangle{Max: area})()

	byID := make(map[string]pluginhost.PanelState, len(states))
	for _, s := range states {
		byID[s.ID] = s
	}
	plugins := make(map[string]string, len(cfg.Panels))
	for _, p := range cfg.Panels {
		plugins[p.ID] = p.Plugin
	}
	seen := make(map[string]*tile, len(cells))
	g.placed = make(map[string]image.Rectangle, len(cells))
	var actions []Action
	var opened *tile // the tile whose menu opened this frame
	origin := image.Pt((area.X-content)/2, pad-g.offset)
	// The most columns any window shows, at this text size.
	most := max(min(Columns(2*maxContent, cfg.Grid.Columns), (gtx.Dp(maxContent)+gap)/(least.X+gap)), 1)
	wide := cfg.Grid.Columns > most
	if area.X > 0 { // a window with no room, as while minimized, shows none
		if columns != g.columns || cfg.Grid.Columns != g.configured || wide != g.wide {
			// The edit bar, drawn before the grid, says which
			// arrangement edit mode changes.
			gtx.Execute(op.InvalidateCmd{})
		}
		g.columns, g.configured, g.wide = columns, cfg.Grid.Columns, wide
	}
	mode := editOff
	switch {
	case g.Movable():
		mode = editMove
	case g.Edit:
		mode = editOn
	}
	step := image.Pt(colW+gap, rowH+gap)
	if mode == editMove {
		cellGrid(gtx, th, origin, step, image.Pt(colW, rowH), columns)
	}
	var growth []Action         // panels Add panel made, grown
	var preview image.Rectangle // where a dragged tile would go
	refused := false            // and it cannot go there
	for _, c := range cells {
		t := g.tiles[c.ID]
		if t == nil {
			t = &tile{}
		}
		seen[c.ID] = t
		s, ok := byID[c.ID]
		if !ok { // just added; Apply has not reported it yet
			s = pluginhost.PanelState{ID: c.ID, Plugin: plugins[c.ID], State: pluginhost.Starting}
		}
		// The least size the plugin asks for, at most the grid.
		fewest := minCells(gtx, s.Info.GetMinBody(), colW, rowH, gap, headH)
		fewest.X = min(fewest.X, columns)
		// A panel Add panel made grows, but not while its tile is
		// dragged: the drop would place it at its old size. A growth
		// with no room, as above the last row, waits for a layout that
		// has room.
		// It grows on the config's own grid, so only in a window that
		// shows all its columns: its size there is what the
		// arrangements for fewer start from.
		grow := func() {
			if mode == editMove && columns >= cfg.Grid.Columns && g.grow[c.ID] && s.Info != nil && t.drag == dragNone {
				switch a, smaller, room := grown(c, cells, columns, s.Info, fewest); {
				case !smaller:
					delete(g.grow, c.ID)
				case room:
					if _, refused := landing(cfg, a, columns); !refused {
						growth = append(growth, a)
					}
				}
			}
		}
		r := image.Rectangle{
			Min: origin.Add(image.Pt(c.X*(colW+gap), c.Y*(rowH+gap))),
		}
		r.Max = r.Min.Add(image.Pt(c.W*colW+(c.W-1)*gap, c.H*rowH+(c.H-1)*gap))
		g.placed[c.ID] = r
		// Tiles out of sight are not laid out: a grid can be far taller
		// than the window. One that was open closes.
		if !r.Overlaps(image.Rectangle{Max: area}) {
			t.open = false
			grow()
			continue
		}
		t.view = image.Rectangle{Max: area}.Sub(r.Min)
		tgtx := gtx
		tgtx.Constraints = layout.Exact(r.Size())
		st := op.Offset(r.Min).Push(gtx.Ops)
		wasOpen := t.open
		t.covered = g.Covered
		kinds, events := t.Layout(tgtx, th, s, width <= Narrow, mode)
		for _, k := range kinds {
			actions = append(actions, Action{Kind: k, Panel: c.ID})
		}
		for _, e := range events {
			actions = append(actions, Action{Kind: ActionEvent, Panel: c.ID, Event: e})
		}
		st.Pop()
		if mode == editMove {
			if t.drag != dragNone {
				var to Cell
				to, refused = landing(cfg, stamp(Action{Kind: ActionPlace, Panel: c.ID, Cell: dragTarget(c, t.drag, t.dragBy, step, columns, fewest)}), columns)
				preview = image.Rectangle{Min: origin.Add(image.Pt(to.X*step.X, to.Y*step.Y))}
				preview.Max = preview.Min.Add(image.Pt(to.W*step.X-gap, to.H*step.Y-gap))
			}
			if t.dropped != dragNone {
				if to := dragTarget(c, t.dropped, t.dragBy, step, columns, fewest); to != c {
					actions = append(actions, stamp(Action{Kind: ActionPlace, Panel: c.ID, Cell: to}))
				}
			}
			g.keyActions(&actions, cfg, c, t.keys, fewest, stamp, columns)
		}
		grow()
		if t.open && !wasOpen {
			opened = t
		}
	}
	if !preview.Empty() {
		rr := gtx.Dp(theme.RadiusLarge)
		ink := th.Accent
		if refused {
			ink = th.Error
		}
		fill := ink
		fill.A = 0x1a
		paint.FillShape(gtx.Ops, fill, clip.UniformRRect(preview, rr).Op(gtx.Ops))
		strokeRRect(gtx, preview, rr, gtx.Dp(2), ink)
	}
	// One menu at a time: the keyboard can reach another tile's ⋯ past
	// an open menu's backdrop.
	if opened != nil {
		for _, t := range seen {
			t.open = t == opened
		}
	}
	g.opened = opened != nil
	g.tiles = seen
	// Each growth is worked out from this frame's layout, so it waits
	// for a frame that moves nothing else: a drop or a key, of its own
	// tile or another, or another growth, would undo it or land off.
	// One a frame, then, and the next frame is asked for. Nor does one
	// move a tile being dragged from under the pointer.
	moved := slices.ContainsFunc(actions, func(a Action) bool { return moves(a.Kind) })
	for _, t := range seen {
		moved = moved || t.drag != dragNone
	}
	if len(growth) > 0 && !moved {
		actions = append(actions, growth[0])
		delete(g.grow, growth[0].Panel)
		growth = growth[1:]
	}
	if len(growth) > 0 {
		gtx.Execute(op.InvalidateCmd{})
	}
	for id := range g.grow {
		if seen[id] == nil { // gone, as when its save failed
			delete(g.grow, id)
		}
	}
	return layout.Dimensions{Size: area}, actions
}

// moves reports whether an action of kind moves or resizes a panel.
func moves(kind ActionKind) bool {
	return kind == ActionPlace || kind == ActionStep || kind == ActionResize
}

// cellGrid outlines the cells in view that a panel can be dropped on,
// columns wide, from origin, step px apart and size px large.
func cellGrid(gtx layout.Context, th *theme.Theme, origin, step, size image.Point, columns int) {
	ink := th.Border
	ink.A /= 2
	rr := gtx.Dp(theme.RadiusLarge)
	view := gtx.Constraints.Max.Y
	for y := 0; origin.Y+y*step.Y < view; y++ {
		top := origin.Y + y*step.Y
		if top+size.Y < 0 {
			continue
		}
		for x := range columns {
			r := image.Rectangle{Min: image.Pt(origin.X+x*step.X, top)}
			r.Max = r.Min.Add(size)
			strokeRRect(gtx, r, rr, gtx.Dp(1), ink)
		}
	}
}

// landing is where a, an ActionPlace, puts its panel, as a window
// columns wide shows cfg once the host has made a's change, with the
// panels in its way moved down; or a's cell, refused, if the host would
// refuse it. It is where a dragged tile is shown to go.
func landing(cfg config.Config, a Action, columns int) (_ Cell, refused bool) {
	next, _, err := config.Edit(cfg, a.Change())
	if err != nil {
		return a.Cell, true
	}
	return cellOf(next, a.Panel, columns), false
}

// cellOf is where a window columns wide shows panel id of cfg.
func cellOf(cfg config.Config, id string, columns int) Cell {
	v := cfg.At(columns)
	i := slices.IndexFunc(v.Panels, func(p config.Panel) bool { return p.ID == id })
	p := v.Panels[i]
	return Cell{ID: p.ID, X: p.X, Y: p.Y, W: p.W, H: p.H}
}

// keyActions adds to actions those of keys, the arrow keys pressed on
// cell c's tile this frame, stamped with the columns a window columns
// wide shows. Each is made in turn to cfg as the host makes it, so each
// resize is held to fewest cells from where the keys before it leave
// the panel. A change the host would refuse, as past the last row,
// leaves the layout as it was; a resize that changes nothing, so, or
// at the grid's edge, is dropped.
func (g *Grid) keyActions(actions *[]Action, cfg config.Config, c Cell, keys []Action, fewest image.Point, stamp func(Action) Action, columns int) {
	for _, a := range keys {
		a.Panel = c.ID
		a = stamp(a)
		was := cellOf(cfg, c.ID, columns)
		if a.Kind == ActionResize {
			// Never below the least size, or below the panel's size
			// if it is less already.
			floor := image.Pt(min(fewest.X, was.W), min(fewest.Y, was.H))
			a.Step = image.Pt(max(a.Step.X, floor.X-was.W), max(a.Step.Y, floor.Y-was.H))
		}
		if next, _, err := config.Edit(cfg, a.Change()); err == nil {
			cfg = next
		}
		if p := cellOf(cfg, c.ID, columns); a.Kind == ActionResize && p.W == was.W && p.H == was.H {
			continue
		}
		*actions = append(*actions, a)
		g.follow = c.ID
	}
}

// grown is the ActionPlace that makes cell c, on a grid columns wide,
// as large as its plugin's default size, from info, and fewest cells,
// and whether it is smaller than that in either dimension. It grows
// where it is, moved left as far as the grid's right edge needs, if the
// other cells leave room there; otherwise in the first place, in
// reading order, that has room, so it pushes no panel down. With no
// room above the last row, room is false: it waits.
func grown(c Cell, cells []Cell, columns int, info *tesserav1.DescribeResponse, fewest image.Point) (a Action, smaller, room bool) {
	def := image.Pt(int(min(info.GetDefaultSize().GetColumns(), 24)), int(min(info.GetDefaultSize().GetRows(), config.MaxRows)))
	w := min(max(c.W, def.X, fewest.X), columns)
	h := max(c.H, def.Y, fewest.Y)
	if w == c.W && h == c.H {
		return Action{}, false, false
	}
	others := slices.DeleteFunc(slices.Clone(cells), func(d Cell) bool { return d.ID == c.ID })
	// in is the index of a cell in to's way, or -1.
	in := func(to Cell) int { return slices.IndexFunc(others, to.overlaps) }
	place := func(to Cell) Action { return Action{Kind: ActionPlace, Panel: c.ID, Cell: to} }
	here := Cell{ID: c.ID, X: min(c.X, columns-w), Y: c.Y, W: w, H: h}
	if here.Y+h <= config.MaxRows && in(here) < 0 {
		return place(here), true, true
	}
	for to := (Cell{ID: c.ID, W: w, H: h}); to.Y+h <= config.MaxRows; {
		k := in(to)
		if k < 0 {
			return place(to), true, true
		}
		to.X = others[k].X + others[k].W // past the cell in the way
		if to.X+w > columns {
			to.X, to.Y = 0, to.Y+1
		}
	}
	return Action{}, true, false
}

// dragTarget is where cell c goes when its tile is dragged by by px, by
// the head to move it or by edges to resize it, on a grid columns wide
// whose cells are step px apart. A resize moves only the edges dragged,
// and stops at fewest cells, or at c's size if that is less, and at the
// grid's edges.
func dragTarget(c Cell, kind dragKind, by f32.Point, step image.Point, columns int, fewest image.Point) Cell {
	dx := int(math.Round(float64(by.X) / float64(max(step.X, 1))))
	dy := int(math.Round(float64(by.Y) / float64(max(step.Y, 1))))
	if kind == dragMove {
		c.X = min(max(c.X+dx, 0), columns-c.W)
		c.Y = max(c.Y+dy, 0)
		return c
	}
	least := image.Pt(max(min(fewest.X, c.W), 1), max(min(fewest.Y, c.H), 1))
	if kind&edgeRight != 0 {
		c.W = min(max(c.W+dx, least.X), columns-c.X)
	}
	if kind&edgeLeft != 0 {
		right := c.X + c.W
		c.X = min(max(c.X+dx, 0), right-least.X)
		c.W = right - c.X
	}
	if kind&edgeBottom != 0 {
		c.H = max(c.H+dy, least.Y)
	}
	if kind&edgeTop != 0 {
		bottom := c.Y + c.H
		c.Y = min(max(c.Y+dy, 0), bottom-least.Y)
		c.H = bottom - c.Y
	}
	return c
}
