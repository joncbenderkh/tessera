// SPDX-License-Identifier: GPL-3.0-or-later

package ui

import (
	"fmt"
	"image"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/op/clip"

	"github.com/joncbenderkh/tessera/internal/config"
	"github.com/joncbenderkh/tessera/internal/pluginhost"
	tesserav1 "github.com/joncbenderkh/tessera/proto/tessera/v1"
)

func pt(p image.Point) f32.Point { return f32.Pt(float32(p.X), float32(p.Y)) }

// drag presses at from, moves to to, and releases there.
func drag(from, to image.Point) []event.Event {
	return []event.Event{
		pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: pt(from)},
		pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: pt(to)},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: pt(to)},
	}
}

// editGrid is a grid in edit mode, laid out once in a 1440 by 900 window,
// whose 4 columns are 335 px wide and 14 px apart, and rows 190 px tall.
func editGrid(r *input.Router, cfg config.Config) *Grid {
	g := &Grid{Edit: true}
	frame(r, g, cfg, live("a", "b"), time.Now())
	return g
}

func TestEditDragMoves(t *testing.T) {
	var r input.Router
	cfg := gridConfig([]config.Panel{panel("a", 0, 0, 1, 1), panel("b", 1, 0, 1, 1)})
	g := editGrid(&r, cfg)
	if !g.Movable() {
		t.Fatal("not movable in edit mode with all columns")
	}
	head := g.placed["a"].Min.Add(image.Pt(60, 22))
	// Two columns right and a row down, less than half a cell off.
	to := head.Add(image.Pt(2*349+100, 204+60))
	actions := frame(&r, g, cfg, live("a", "b"), time.Now(), drag(head, to)...)
	want := []Action{{Kind: ActionPlace, Panel: "a", Cell: cell("a", 2, 1, 1, 1)}}
	if !slices.Equal(actions, want) {
		t.Errorf("actions %v, want %v", actions, want)
	}
}

func TestEditDragShowsWhereTheTileGoes(t *testing.T) {
	var r input.Router
	cfg := gridConfig([]config.Panel{panel("a", 0, 0, 1, 1)})
	g := editGrid(&r, cfg)
	head := g.placed["a"].Min.Add(image.Pt(60, 22))
	events := drag(head, head.Add(image.Pt(349, 0)))
	frame(&r, g, cfg, live("a"), time.Now(), events[:2]...)
	if tl := g.tiles["a"]; tl.drag != dragMove || dragTarget(cell("a", 0, 0, 1, 1), tl.drag, tl.dragBy, image.Pt(349, 204), 4, image.Pt(1, 1)) != cell("a", 1, 0, 1, 1) {
		t.Errorf("dragging: %v by %v, want a move one column right", tl.drag, tl.dragBy)
	}
}

// The preview shows where Place puts the tile, not the cell under it.
func TestLanding(t *testing.T) {
	cfg := gridConfig([]config.Panel{panel("a", 0, 0, 1, 1), panel("b", 0, 1, 1, 3)})
	for _, tc := range []struct {
		to, want Cell
		refused  bool
	}{
		{cell("a", 0, 2, 1, 1), cell("a", 0, 2, 1, 1), false},    // onto b: b moves down
		{cell("a", 1, 5, 1, 1), cell("a", 1, 5, 1, 1), false},    // into a free column: stays
		{cell("a", 0, 2, 1, 999), cell("a", 0, 2, 1, 999), true}, // past the last row: as dragged, refused
	} {
		if got, refused := landing(cfg, Action{Kind: ActionPlace, Panel: tc.to.ID, Cell: tc.to}, 4); got != tc.want || refused != tc.refused {
			t.Errorf("landing(%v) = %v, %t, want %v, %t", tc.to, got, refused, tc.want, tc.refused)
		}
	}
	if cfg.Panels[0].Y != 0 || cfg.Panels[1].Y != 1 {
		t.Errorf("cfg changed: %v", cfg.Panels)
	}
}

// The handle covers none of the body: a drag on its last pixel does not
// resize the panel.
func TestEditResizeHandleLeavesTheBody(t *testing.T) {
	var r input.Router
	cfg := gridConfig([]config.Panel{panel("a", 0, 0, 1, 1)})
	g := editGrid(&r, cfg)
	body := g.placed["a"].Max.Sub(image.Pt(17, 17))
	if actions := frame(&r, g, cfg, live("a"), time.Now(), drag(body, body.Add(image.Pt(349, 204)))...); len(actions) != 0 {
		t.Errorf("actions %v, want none", actions)
	}
}

// touchDrag is a finger moved from one point to another in steps, each
// read in a frame of its own.
func touchDrag(from, to image.Point) []event.Event {
	ev := []event.Event{pointer.Event{Kind: pointer.Press, Source: pointer.Touch, Position: pt(from)}}
	for i := 1; i <= 10; i++ {
		p := from.Add(to.Sub(from).Mul(i).Div(10))
		ev = append(ev, pointer.Event{Kind: pointer.Move, Source: pointer.Touch, Position: pt(p)})
	}
	return append(ev, pointer.Event{Kind: pointer.Release, Source: pointer.Touch, Position: pt(to)})
}

func TestEditTouchDrag(t *testing.T) {
	for _, tc := range []struct {
		name     string
		from, by image.Point
		want     Cell
	}{
		{"move", image.Pt(60, 22), image.Pt(2*349+100, 204+60), cell("a", 2, 1, 1, 1)},
		{"resize", image.Pt(335-9, 190-9), image.Pt(349, 204), cell("a", 0, 0, 2, 2)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var r input.Router
			cfg := gridConfig([]config.Panel{panel("a", 0, 0, 1, 1), panel("b", 1, 0, 1, 1)})
			g := editGrid(&r, cfg)
			// The grid's scroll must not take a drag that moves down.
			from := g.placed["a"].Min.Add(tc.from)
			var actions []Action
			for _, e := range touchDrag(from, from.Add(tc.by)) {
				actions = append(actions, frame(&r, g, cfg, live("a", "b"), time.Now(), e)...)
			}
			want := []Action{{Kind: ActionPlace, Panel: "a", Cell: tc.want}}
			if !slices.Equal(actions, want) {
				t.Errorf("actions %v, want %v", actions, want)
			}
		})
	}
}

func TestEditEscapeEndsADrag(t *testing.T) {
	var r input.Router
	cfg := gridConfig([]config.Panel{panel("a", 0, 0, 1, 1), panel("b", 1, 0, 1, 1)})
	g := editGrid(&r, cfg)
	head := g.placed["a"].Min.Add(image.Pt(60, 22))
	to := head.Add(image.Pt(2*349+100, 0))
	ev := drag(head, to)
	frame(&r, g, cfg, live("a", "b"), time.Now(), ev[:2]...)
	frame(&r, g, cfg, live("a", "b"), time.Now(), key.Event{Name: key.NameEscape, State: key.Press})
	if actions := frame(&r, g, cfg, live("a", "b"), time.Now(), ev[2]); len(actions) != 0 {
		t.Errorf("drop after Escape: actions %v, want none", actions)
	}
	want := []Action{{Kind: ActionPlace, Panel: "a", Cell: cell("a", 2, 0, 1, 1)}}
	if actions := frame(&r, g, cfg, live("a", "b"), time.Now(), drag(head, to)...); !slices.Equal(actions, want) {
		t.Errorf("next drag: actions %v, want %v", actions, want)
	}
}

func TestEditDragResizes(t *testing.T) {
	var r input.Router
	cfg := gridConfig([]config.Panel{panel("a", 0, 0, 1, 1)})
	g := editGrid(&r, cfg)
	corner := g.placed["a"].Max.Sub(image.Pt(9, 9))
	actions := frame(&r, g, cfg, live("a"), time.Now(), drag(corner, corner.Add(image.Pt(349, 204)))...)
	want := []Action{{Kind: ActionPlace, Panel: "a", Cell: cell("a", 0, 0, 2, 2)}}
	if !slices.Equal(actions, want) {
		t.Errorf("actions %v, want %v", actions, want)
	}
}

func TestEditDragResizesByEdges(t *testing.T) {
	for _, tc := range []struct {
		name string
		at   func(r image.Rectangle) image.Point
		by   image.Point
		want Cell
	}{
		{"left", func(r image.Rectangle) image.Point { return image.Pt(r.Min.X+3, r.Min.Y+250) }, image.Pt(-349, 0), cell("a", 0, 1, 3, 2)},
		{"top", func(r image.Rectangle) image.Point { return image.Pt(r.Min.X+300, r.Min.Y+3) }, image.Pt(0, -204), cell("a", 1, 0, 2, 3)},
		{"right", func(r image.Rectangle) image.Point { return image.Pt(r.Max.X-3, r.Min.Y+250) }, image.Pt(349, 0), cell("a", 1, 1, 3, 2)},
		{"bottom", func(r image.Rectangle) image.Point { return image.Pt(r.Min.X+300, r.Max.Y-3) }, image.Pt(0, 204), cell("a", 1, 1, 2, 3)},
		{"top left", func(r image.Rectangle) image.Point { return r.Min.Add(image.Pt(9, 9)) }, image.Pt(-349, -204), cell("a", 0, 0, 3, 3)},
		{"top right", func(r image.Rectangle) image.Point { return image.Pt(r.Max.X-9, r.Min.Y+9) }, image.Pt(349, -204), cell("a", 1, 0, 3, 3)},
		{"bottom left", func(r image.Rectangle) image.Point { return image.Pt(r.Min.X+9, r.Max.Y-9) }, image.Pt(-349, 204), cell("a", 0, 1, 3, 3)},
		{"left edge in shrinks", func(r image.Rectangle) image.Point { return image.Pt(r.Min.X+3, r.Min.Y+250) }, image.Pt(349, 0), cell("a", 2, 1, 1, 2)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var r input.Router
			cfg := gridConfig([]config.Panel{panel("a", 1, 1, 2, 2)})
			g := editGrid(&r, cfg)
			from := tc.at(g.placed["a"])
			actions := frame(&r, g, cfg, live("a"), time.Now(), drag(from, from.Add(tc.by))...)
			want := []Action{{Kind: ActionPlace, Panel: "a", Cell: tc.want}}
			if !slices.Equal(actions, want) {
				t.Errorf("actions %v, want %v", actions, want)
			}
		})
	}
}

func TestDragTargetEdgesKeepTheLeastSize(t *testing.T) {
	c := cell("a", 1, 1, 2, 2)
	step := image.Pt(100, 100)
	if got, want := dragTarget(c, edgeLeft|edgeTop, f32.Pt(500, 500), step, 4, image.Pt(2, 1)), cell("a", 1, 2, 2, 1); got != want {
		t.Errorf("top left dragged in = %v, want %v", got, want)
	}
	if got, want := dragTarget(c, edgeLeft|edgeTop, f32.Pt(-500, -500), step, 4, image.Pt(1, 1)), cell("a", 0, 0, 3, 3); got != want {
		t.Errorf("top left dragged out = %v, want %v", got, want)
	}
}

// Edit mode scrolls past the last panel, to the empty rows below it.
func TestEditScrollsPastTheLastPanel(t *testing.T) {
	for _, edit := range []bool{false, true} {
		var r input.Router
		cfg := gridConfig([]config.Panel{panel("a", 0, 0, 1, 10)})
		g := &Grid{Edit: edit}
		frame(&r, g, cfg, live("a"), time.Now())
		wheel := pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: f32.Pt(700, 500), Scroll: f32.Pt(0, 100000)}
		frame(&r, g, cfg, live("a"), time.Now(), wheel)
		frame(&r, g, cfg, live("a"), time.Now())
		bottom := g.placed["a"].Max.Y
		if edit && bottom > 100 {
			t.Errorf("in edit mode, a ends at %d px, want scrolled out of the top", bottom)
		}
		if !edit && bottom < 800 {
			t.Errorf("out of edit mode, a ends at %d px, want at the window's bottom", bottom)
		}
	}
}

func TestEditClickIsNoMove(t *testing.T) {
	var r input.Router
	cfg := gridConfig([]config.Panel{panel("a", 0, 0, 1, 1)})
	g := editGrid(&r, cfg)
	head := g.placed["a"].Min.Add(image.Pt(60, 22))
	if actions := frame(&r, g, cfg, live("a"), time.Now(), click(head)...); len(actions) != 0 {
		t.Errorf("actions %v, want none", actions)
	}
}

func TestEditKeys(t *testing.T) {
	var r input.Router
	cfg := gridConfig([]config.Panel{panel("a", 0, 0, 1, 1)})
	g := editGrid(&r, cfg)
	// A click on the head focuses it.
	frame(&r, g, cfg, live("a"), time.Now(), click(g.placed["a"].Min.Add(image.Pt(60, 22)))...)
	actions := frame(&r, g, cfg, live("a"), time.Now(),
		key.Event{Name: key.NameDownArrow, State: key.Press},
		key.Event{Name: key.NameRightArrow, State: key.Press, Modifiers: key.ModShift})
	want := []Action{
		{Kind: ActionStep, Panel: "a", Step: image.Pt(0, 1)},
		{Kind: ActionResize, Panel: "a", Step: image.Pt(1, 0)},
	}
	if !slices.Equal(actions, want) {
		t.Errorf("actions %v, want %v", actions, want)
	}
}

// needing is live(ids...) with plugins whose views need at least a 400
// by 200 dp body: 2 by 2 cells of editGrid's.
func needing(ids ...string) []pluginhost.PanelState {
	states := live(ids...)
	for i := range states {
		states[i].Info = &tesserav1.DescribeResponse{Name: states[i].Plugin, MinBody: &tesserav1.BodySize{Width: 400, Height: 200}}
	}
	return states
}

func TestMinCells(t *testing.T) {
	var r input.Router
	gtx := context(&r, image.Pt(1440, 900), time.Now())
	for _, tc := range []struct {
		body *tesserav1.BodySize
		want image.Point
	}{
		{nil, image.Pt(1, 1)},
		{&tesserav1.BodySize{}, image.Pt(1, 1)},
		{&tesserav1.BodySize{Width: 303, Height: 130}, image.Pt(1, 1)}, // all a 1 by 1 tile leaves
		{&tesserav1.BodySize{Width: 304, Height: 131}, image.Pt(2, 2)},
		{&tesserav1.BodySize{Width: 652, Height: 334}, image.Pt(2, 2)},
		{&tesserav1.BodySize{Width: 653, Height: 335}, image.Pt(2, 3)},         // its width read as 600
		{&tesserav1.BodySize{Width: 1 << 31, Height: 1 << 31}, image.Pt(2, 4)}, // read as 600
	} {
		if got := minCells(gtx, tc.body, 335, 190, 14, 44); got != tc.want {
			t.Errorf("minCells(%v) = %v, want %v", tc.body, got, tc.want)
		}
	}
	// Large text needs more, and small text no less.
	gtx.Metric.PxPerSp = 2
	if got := minCells(gtx, &tesserav1.BodySize{Width: 303, Height: 130}, 335, 190, 14, 44); got != image.Pt(2, 2) {
		t.Errorf("at twice the text size: %v, want (2,2)", got)
	}
	gtx.Metric.PxPerSp = 0.5
	if got := minCells(gtx, &tesserav1.BodySize{Width: 304, Height: 131}, 335, 190, 14, 44); got != image.Pt(2, 2) {
		t.Errorf("at half the text size: %v, want (2,2)", got)
	}
}

// Resizing stops at the size the plugin needs, and a panel smaller
// than that already can still grow but not shrink.
func TestEditResizeKeepsTheLeastSize(t *testing.T) {
	var r input.Router
	cfg := gridConfig([]config.Panel{panel("a", 0, 0, 2, 2), panel("b", 2, 0, 1, 1)})
	g := &Grid{Edit: true}
	states := needing("a", "b")
	frame(&r, g, cfg, states, time.Now())
	keys := func(id string, names ...key.Name) []Action {
		t.Helper()
		frame(&r, g, cfg, states, time.Now(), click(g.placed[id].Min.Add(image.Pt(60, 22)))...)
		var events []event.Event
		for _, n := range names {
			events = append(events, key.Event{Name: n, State: key.Press, Modifiers: key.ModShift})
		}
		return frame(&r, g, cfg, states, time.Now(), events...)
	}
	if got := keys("a", key.NameLeftArrow, key.NameUpArrow); len(got) != 0 {
		t.Errorf("a at its least size shrank: %v", got)
	}
	want := []Action{{Kind: ActionResize, Panel: "a", Step: image.Pt(1, 0)}, {Kind: ActionResize, Panel: "a", Step: image.Pt(-1, 0)}}
	if got := keys("a", key.NameRightArrow, key.NameLeftArrow, key.NameLeftArrow); !slices.Equal(got, want) {
		t.Errorf("a grown and shrunk: %v, want %v", got, want)
	}
	if got := keys("b", key.NameLeftArrow, key.NameUpArrow); len(got) != 0 {
		t.Errorf("b, below its least size, shrank: %v", got)
	}
	want = []Action{{Kind: ActionResize, Panel: "b", Step: image.Pt(0, 1)}}
	if got := keys("b", key.NameDownArrow); !slices.Equal(got, want) {
		t.Errorf("b grown: %v, want %v", got, want)
	}

	// The corner, dragged a cell in, leaves a as it is.
	corner := g.placed["a"].Max.Sub(image.Pt(9, 9))
	if got := frame(&r, g, cfg, states, time.Now(), drag(corner, corner.Sub(image.Pt(349, 204)))...); len(got) != 0 {
		t.Errorf("a dragged smaller: %v", got)
	}
	corner = g.placed["b"].Max.Sub(image.Pt(9, 9))
	want = []Action{{Kind: ActionPlace, Panel: "b", Cell: cell("b", 2, 0, 1, 2)}}
	if got := frame(&r, g, cfg, states, time.Now(), drag(corner, corner.Add(image.Pt(-349, 204)))...); !slices.Equal(got, want) {
		t.Errorf("b dragged a row taller and a column narrower: %v, want %v", got, want)
	}
	// So do the left edge and the top left corner.
	left := image.Pt(g.placed["a"].Min.X+3, g.placed["a"].Min.Y+250)
	if got := frame(&r, g, cfg, states, time.Now(), drag(left, left.Add(image.Pt(349, 0)))...); len(got) != 0 {
		t.Errorf("a dragged narrower by its left edge: %v", got)
	}
	topLeft := g.placed["a"].Min.Add(image.Pt(9, 9))
	if got := frame(&r, g, cfg, states, time.Now(), drag(topLeft, topLeft.Add(image.Pt(349, 204)))...); len(got) != 0 {
		t.Errorf("a dragged smaller by its top left corner: %v", got)
	}
}

// A panel Add panel made grows to its plugin's default size and the
// size its view needs, once the plugin has described itself, and only
// once: moved left where the grid's edge is in the way, only in a
// window that shows all the grid's columns, and not at all once edit
// mode is over.
func TestAddedPanelGrows(t *testing.T) {
	var r input.Router
	cfg := gridConfig([]config.Panel{panel("a", 0, 0, 1, 1), panel("b", 3, 0, 1, 1)})
	g := &Grid{Edit: true}
	g.Added("a")
	g.Added("b")
	g.Added("gone")
	starting := live("a", "b")
	for i := range starting {
		starting[i].State = pluginhost.Starting
	}
	if got := frame(&r, g, cfg, starting, time.Now()); len(got) != 0 {
		t.Errorf("before the plugins describe themselves: %v", got)
	}
	states := needing("a", "b")
	states[1].Info.MinBody = nil
	states[1].Info.DefaultSize = &tesserav1.GridSize{Columns: 3, Rows: 1}
	// A window too narrow for the grid's columns leaves them waiting:
	// they grow on the config's own grid.
	narrow := context(&r, image.Pt(560, 900), time.Now())
	if _, got := g.Layout(narrow, testTheme, cfg, states); len(got) != 0 {
		t.Errorf("in a narrow window: %v", got)
	}
	r.Frame(narrow.Ops)
	// One a frame, each from the layout the one before left.
	want := []Action{{Kind: ActionPlace, Panel: "a", Cell: cell("a", 0, 0, 2, 2)}}
	if got := frame(&r, g, cfg, states, time.Now()); !slices.Equal(got, want) {
		t.Errorf("once described: %v, want %v", got, want)
	}
	if _, ok := r.WakeupTime(); !ok {
		t.Error("no frame asked for to grow b")
	}
	cfg = gridConfig([]config.Panel{panel("a", 0, 0, 2, 2), panel("b", 3, 0, 1, 1)})
	// b has no room to grow where it is, beside a, so it grows below a,
	// pushing nothing down.
	want = []Action{{Kind: ActionPlace, Panel: "b", Cell: cell("b", 0, 2, 3, 1)}}
	if got := frame(&r, g, cfg, states, time.Now()); !slices.Equal(got, want) {
		t.Errorf("the frame after: %v, want %v", got, want)
	}
	if got := frame(&r, g, cfg, states, time.Now()); len(got) != 0 {
		t.Errorf("grown again: %v", got)
	}
	if len(g.grow) != 0 {
		t.Errorf("still to grow: %v", g.grow)
	}

	g.Added("a")
	g.Edit = false
	frame(&r, g, cfg, starting, time.Now())
	g.Edit = true
	if got := frame(&r, g, cfg, states, time.Now()); len(got) != 0 {
		t.Errorf("grown after edit mode ended: %v", got)
	}
}

// A growth with no room above the last row waits until the layout has
// room for it.
func TestAddedPanelGrowsWhenThereIsRoom(t *testing.T) {
	var r input.Router
	cfg := gridConfig([]config.Panel{panel("a", 0, 0, 1, 1), panel("z", 0, 1, 4, 999)})
	g := &Grid{Edit: true}
	g.Added("a")
	states := needing("a")
	if got := frame(&r, g, cfg, states, time.Now()); len(got) != 0 {
		t.Errorf("with no room: %v", got)
	}
	if !g.grow["a"] {
		t.Fatal("a is no longer to grow")
	}
	// Room beside z, in the first place it fits.
	cfg = gridConfig([]config.Panel{panel("a", 0, 0, 1, 1), panel("z", 0, 1, 1, 999)})
	want := []Action{{Kind: ActionPlace, Panel: "a", Cell: cell("a", 1, 0, 2, 2)}}
	if got := frame(&r, g, cfg, states, time.Now()); !slices.Equal(got, want) {
		t.Errorf("with room: %v, want %v", got, want)
	}
	// With room only by pushing z down, it waits.
	g.Added("a")
	cfg = gridConfig([]config.Panel{panel("a", 0, 0, 1, 1), panel("z", 0, 1, 4, config.MaxRows-2)})
	if got := frame(&r, g, cfg, states, time.Now()); len(got) != 0 {
		t.Errorf("with room only by pushing z down: %v", got)
	}
	// On the last row, with no room below it but room further up.
	g.Added("a")
	cfg = gridConfig([]config.Panel{panel("a", 0, config.MaxRows-1, 1, 1)})
	want = []Action{{Kind: ActionPlace, Panel: "a", Cell: cell("a", 0, 0, 2, 2)}}
	if got := frame(&r, g, cfg, states, time.Now()); !slices.Equal(got, want) {
		t.Errorf("on the last row: %v, want %v", got, want)
	}
}

// Keys in one frame each start from the size the one before leaves:
// a Shift+Right at the grid's edge does nothing, so a Shift+Left after
// it is still refused at the least size.
func TestEditResizeKeysAtTheEdge(t *testing.T) {
	var r input.Router
	cfg := gridConfig([]config.Panel{panel("a", 2, 0, 2, 2)})
	g := &Grid{Edit: true}
	states := needing("a")
	frame(&r, g, cfg, states, time.Now())
	frame(&r, g, cfg, states, time.Now(), click(g.placed["a"].Min.Add(image.Pt(60, 22)))...)
	got := frame(&r, g, cfg, states, time.Now(),
		key.Event{Name: key.NameRightArrow, State: key.Press, Modifiers: key.ModShift},
		key.Event{Name: key.NameLeftArrow, State: key.Press, Modifiers: key.ModShift})
	if len(got) != 0 {
		t.Errorf("actions %v, want none", got)
	}
}

// A menu over the grid, opened by a click, leaves the head focused but
// takes the arrow keys from it.
func TestEditKeysCovered(t *testing.T) {
	var r input.Router
	cfg := gridConfig([]config.Panel{panel("a", 0, 0, 1, 1)})
	g := editGrid(&r, cfg)
	frame(&r, g, cfg, live("a"), time.Now(), click(g.placed["a"].Min.Add(image.Pt(60, 22)))...)
	down := key.Event{Name: key.NameDownArrow, State: key.Press}
	g.Covered = true
	frame(&r, g, cfg, live("a"), time.Now())
	if actions := frame(&r, g, cfg, live("a"), time.Now(), down); len(actions) != 0 {
		t.Errorf("covered: actions %v, want none", actions)
	}
	g.Covered = false
	frame(&r, g, cfg, live("a"), time.Now())
	want := []Action{{Kind: ActionStep, Panel: "a", Step: image.Pt(0, 1)}}
	if actions := frame(&r, g, cfg, live("a"), time.Now(), down); !slices.Equal(actions, want) {
		t.Errorf("uncovered: actions %v, want %v", actions, want)
	}
}

// A panel the keyboard moves out of sight is scrolled into view, and
// keeps the focus.
func TestEditKeysFollowThePanel(t *testing.T) {
	var r input.Router
	cfg := gridConfig([]config.Panel{panel("a", 0, 0, 1, 1), panel("b", 0, 1, 1, 10)})
	g := editGrid(&r, cfg)
	frame(&r, g, cfg, live("a", "b"), time.Now(), click(g.placed["a"].Min.Add(image.Pt(60, 22)))...)
	actions := frame(&r, g, cfg, live("a", "b"), time.Now(), key.Event{Name: key.NameDownArrow, State: key.Press})
	if len(actions) != 1 {
		t.Fatalf("actions %v, want a step", actions)
	}
	if err := cfg.Step("a", 0, 1); err != nil { // as the host does
		t.Fatal(err)
	}
	frame(&r, g, cfg, live("a", "b"), time.Now())
	if a := g.placed["a"]; !a.In(image.Rect(0, 0, 1440, 900)) {
		t.Errorf("a at %v, out of the window's view", a)
	}
	actions = frame(&r, g, cfg, live("a", "b"), time.Now(), key.Event{Name: key.NameUpArrow, State: key.Press})
	if want := []Action{{Kind: ActionStep, Panel: "a", Step: image.Pt(0, -1)}}; !slices.Equal(actions, want) {
		t.Errorf("actions after the move %v, want %v", actions, want)
	}
}

// A drag whose release came while the window took no input, as with a
// dialog open, ends.
func TestEditDragEndsWhenDisabled(t *testing.T) {
	var r input.Router
	cfg := gridConfig([]config.Panel{panel("a", 0, 0, 1, 1)})
	g := editGrid(&r, cfg)
	head := g.placed["a"].Min.Add(image.Pt(60, 22))
	frame(&r, g, cfg, live("a"), time.Now(), drag(head, head.Add(image.Pt(349, 0)))[:2]...)
	if g.tiles["a"].drag != dragMove {
		t.Fatal("not dragging")
	}
	gtx := context(&r, image.Pt(1440, 900), time.Now()).Disabled()
	g.Layout(gtx, testTheme, cfg, live("a"))
	r.Frame(gtx.Ops)
	if g.tiles["a"].drag != dragNone {
		t.Error("still dragging after a disabled frame")
	}
	// The release went by while disabled; the next drag still moves it.
	gtx = context(&r, image.Pt(1440, 900), time.Now()).Disabled()
	r.Queue(pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: pt(head)})
	g.Layout(gtx, testTheme, cfg, live("a"))
	r.Frame(gtx.Ops)
	frame(&r, g, cfg, live("a"), time.Now()) // the dialog closed
	actions := frame(&r, g, cfg, live("a"), time.Now(), drag(head, head.Add(image.Pt(349, 0)))...)
	if want := []Action{{Kind: ActionPlace, Panel: "a", Cell: cell("a", 1, 0, 1, 1)}}; !slices.Equal(actions, want) {
		t.Errorf("next drag: actions %v, want %v", actions, want)
	}
}

// Each arrow key is an action of its own, in the order pressed.
func TestEditKeysInTurn(t *testing.T) {
	var r input.Router
	cfg := gridConfig([]config.Panel{panel("a", 0, 0, 1, 1)})
	g := editGrid(&r, cfg)
	frame(&r, g, cfg, live("a"), time.Now(), click(g.placed["a"].Min.Add(image.Pt(60, 22)))...)
	actions := frame(&r, g, cfg, live("a"), time.Now(),
		key.Event{Name: key.NameRightArrow, State: key.Press, Modifiers: key.ModShift},
		key.Event{Name: key.NameDownArrow, State: key.Press},
		key.Event{Name: key.NameDownArrow, State: key.Press})
	want := []Action{
		{Kind: ActionResize, Panel: "a", Step: image.Pt(1, 0)},
		{Kind: ActionStep, Panel: "a", Step: image.Pt(0, 1)},
		{Kind: ActionStep, Panel: "a", Step: image.Pt(0, 1)},
	}
	if !slices.Equal(actions, want) {
		t.Errorf("actions %v, want %v", actions, want)
	}
}

// With fewer columns than the config's, a drag or a key arranges the
// panels for that many: its action says how many.
func TestEditNarrowArranges(t *testing.T) {
	var r input.Router
	cfg := gridConfig([]config.Panel{panel("a", 0, 0, 1, 1), panel("b", 3, 0, 1, 1)})
	g := &Grid{Edit: true}
	layoutAt := func(events ...event.Event) []Action {
		for _, e := range events {
			r.Queue(e)
		}
		gtx := context(&r, image.Pt(900, 900), time.Now())
		_, actions := g.Layout(gtx, testTheme, cfg, live("a", "b"))
		r.Frame(gtx.Ops)
		return actions
	}
	layoutAt()
	if !g.Movable() || g.ShownColumns() != 2 {
		t.Fatalf("movable %t with %d columns, want movable with 2", g.Movable(), g.ShownColumns())
	}
	// Flowed, b is beside a; dragged a row down, it goes below a.
	head := g.placed["b"].Min.Add(image.Pt(60, 22))
	step := g.placed["b"].Dy() + 14
	want := []Action{{Kind: ActionPlace, Panel: "b", Cell: cell("b", 1, 1, 1, 1), Columns: 2}}
	if got := layoutAt(drag(head, head.Add(image.Pt(0, step)))...); !slices.Equal(got, want) {
		t.Errorf("actions %v, want %v", got, want)
	}
	// So do the arrow keys, which the preview makes in that arrangement:
	// a is two columns wide there once Shift and Right make it wider.
	layoutAt(click(g.placed["a"].Min.Add(image.Pt(60, 22)))...)
	want = []Action{
		{Kind: ActionStep, Panel: "a", Step: image.Pt(0, 1), Columns: 2},
		{Kind: ActionResize, Panel: "a", Step: image.Pt(1, 0), Columns: 2},
	}
	got := layoutAt(
		key.Event{Name: key.NameDownArrow, State: key.Press},
		key.Event{Name: key.NameRightArrow, State: key.Press, Modifiers: key.ModShift},
		key.Event{Name: key.NameRightArrow, State: key.Press, Modifiers: key.ModShift})
	if !slices.Equal(got, want) {
		t.Errorf("keys: %v, want %v: the second widening is past the 2 columns' edge", got, want)
	}
}

func TestEditBar(t *testing.T) {
	cfg := gridConfig([]config.Panel{panel("a", 0, 0, 1, 1), disabled(panel("notes", 1, 0, 1, 1))})
	plugins := []string{"clock", "notes"}
	var r input.Router
	var b EditBar
	layoutBar := func(events ...event.Event) []Action {
		for _, e := range events {
			r.Queue(e)
		}
		gtx := context(&r, image.Pt(1440, 900), time.Now())
		_, actions := b.Layout(gtx, testTheme, cfg, plugins, HintMove)
		r.Frame(gtx.Ops)
		return actions
	}
	layoutBar()
	if len(b.boxes) != 3 {
		t.Fatalf("%d buttons, want Enable notes, Layout… and Add panel", len(b.boxes))
	}
	center := func(r image.Rectangle) image.Point { return r.Min.Add(r.Size().Div(2)) }
	if actions := layoutBar(click(center(b.boxes[0]))...); !slices.Equal(actions, []Action{{Kind: ActionEnable, Panel: "notes"}}) {
		t.Errorf("Enable: actions %v", actions)
	}
	// A click leaves the focus alone.
	cfg.Panels[1].Enabled = nil
	if layoutBar(); r.Source().Focused(&b.add.button.Clickable) {
		t.Error("Add panel focused after a click on Enable")
	}
	if layoutBar(click(center(b.boxes[len(b.boxes)-1]))...); !b.MenuOpened() {
		t.Error("opening Add panel's menu not reported")
	}
	layoutBar() // the menu is drawn
	if !b.Adding() || b.add.box.Empty() {
		t.Fatal("Add panel did not open its menu")
	}
	// The second item, below the first; items are 32 px tall below 6 px
	// of padding.
	item := b.add.box.Min.Add(image.Pt(20, 6+32+16))
	if actions := layoutBar(click(item)...); !slices.Equal(actions, []Action{{Kind: ActionAdd, Plugin: "notes"}}) {
		t.Errorf("Add: actions %v", actions)
	}
	if b.add.open {
		t.Error("the menu stayed open")
	}
	if layoutBar(); r.Source().Focused(&b.add.button.Clickable) {
		t.Error("Add panel focused after a click on an item")
	}
	// Nor after a click on the first item, which a click does not focus.
	layoutBar(click(center(b.boxes[len(b.boxes)-1]))...)
	layoutBar()
	first := b.add.box.Min.Add(image.Pt(20, 6+16))
	if actions := layoutBar(click(first)...); !slices.Equal(actions, []Action{{Kind: ActionAdd, Plugin: "clock"}}) {
		t.Errorf("Add first: actions %v", actions)
	}
	if layoutBar(); r.Source().Focused(&b.add.button.Clickable) {
		t.Error("Add panel focused after a click on the first item")
	}
	// Chosen with the keyboard, the focus goes back to Add panel….
	r.Source().Execute(key.FocusCmd{Tag: &b.add.button.Clickable})
	layoutBar(pressKey(key.NameReturn)...)
	layoutBar() // the menu is drawn, its first item focused
	if actions := layoutBar(pressKey(key.NameReturn)...); !slices.Equal(actions, []Action{{Kind: ActionAdd, Plugin: "clock"}}) {
		t.Errorf("Add by key: actions %v", actions)
	}
	if layoutBar(); !r.Source().Focused(&b.add.button.Clickable) {
		t.Error("Add panel not focused after a choice by key")
	}
	layoutBar(click(center(b.boxes[len(b.boxes)-1]))...)
	b.Close()
	if layoutBar(); b.add.open || !b.add.box.Empty() {
		t.Error("the menu is open after Close")
	}
}

// pressKey is a press and release of the key name.
func pressKey(name key.Name) []event.Event {
	return []event.Event{key.Event{Name: name, State: key.Press}, key.Event{Name: name, State: key.Release}}
}

// The button that takes the place of an Enable button that went takes
// its focus, though Enable… goes too.
func TestEditBarEnableKeepsTheFocus(t *testing.T) {
	var panels []config.Panel
	for _, id := range []string{"a", "b", "c", "d", "e"} {
		panels = append(panels, disabled(panel(id, 0, 0, 1, 1)))
	}
	cfg := gridConfig(panels)
	var r input.Router
	var b EditBar
	layoutBar := func(events ...event.Event) []Action {
		for _, e := range events {
			r.Queue(e)
		}
		gtx := context(&r, image.Pt(1440, 900), time.Now())
		_, actions := b.Layout(gtx, testTheme, cfg, []string{"clock"}, HintMove)
		r.Frame(gtx.Ops)
		return actions
	}
	layoutBar()
	// Enable c, the last inline one, before Enable… for d and e, by key.
	r.Source().Execute(key.FocusCmd{Tag: &b.enable["c"].Clickable})
	if actions := layoutBar(pressKey(key.NameReturn)...); !slices.Equal(actions, []Action{{Kind: ActionEnable, Panel: "c"}}) {
		t.Fatalf("actions %v", actions)
	}
	cfg.Panels[2].Enabled = nil
	layoutBar()
	if !r.Source().Focused(&b.enable["d"].Clickable) {
		t.Error("Enable d, now where Enable c was, not focused")
	}
}

// A choice from Enable… by key leaves the focus on Enable…, or on
// Layout…, in its place, once Enable… goes with it.
func TestEditBarEnableMenuKeepsTheFocus(t *testing.T) {
	var panels []config.Panel
	for _, id := range []string{"a", "b", "c", "d", "e"} {
		panels = append(panels, disabled(panel(id, 0, 0, 1, 1)))
	}
	cfg := gridConfig(panels)
	var r input.Router
	var b EditBar
	layoutBar := func(events ...event.Event) []Action {
		for _, e := range events {
			r.Queue(e)
		}
		gtx := context(&r, image.Pt(1440, 900), time.Now())
		_, actions := b.Layout(gtx, testTheme, cfg, []string{"clock"}, HintMove)
		r.Frame(gtx.Ops)
		return actions
	}
	layoutBar()
	r.Source().Execute(key.FocusCmd{Tag: &b.more.button.Clickable})
	layoutBar(pressKey(key.NameReturn)...)
	layoutBar()
	if !b.more.open {
		t.Fatal("Enable… did not open its menu")
	}
	if actions := layoutBar(pressKey(key.NameReturn)...); !slices.Equal(actions, []Action{{Kind: ActionEnable, Panel: "d"}}) {
		t.Fatalf("actions %v", actions)
	}
	cfg.Panels[3].Enabled = nil
	layoutBar()
	if !r.Source().Focused(&b.lay.button.Clickable) {
		t.Error("Layout…, now where Enable… was, not focused once Enable… went")
	}
}

// A list that changes while its menu is open, as when Add panel… lists
// the plugins anew, keeps the focus in the menu.
func TestEditBarMenuKeepsTheFocusOnANewList(t *testing.T) {
	cfg := gridConfig([]config.Panel{panel("a", 0, 0, 1, 1)})
	plugins := []string{"clock"}
	var r input.Router
	var b EditBar
	layoutBar := func(events ...event.Event) []Action {
		for _, e := range events {
			r.Queue(e)
		}
		gtx := context(&r, image.Pt(1440, 900), time.Now())
		_, actions := b.Layout(gtx, testTheme, cfg, plugins, HintMove)
		r.Frame(gtx.Ops)
		return actions
	}
	layoutBar()
	r.Source().Execute(key.FocusCmd{Tag: &b.add.button.Clickable})
	layoutBar(pressKey(key.NameReturn)...)
	layoutBar() // the menu is drawn, its first item focused
	plugins = []string{"clock", "notes"}
	layoutBar()
	if actions := layoutBar(pressKey(key.NameReturn)...); !slices.Equal(actions, []Action{{Kind: ActionAdd, Plugin: "clock"}}) {
		t.Errorf("actions %v, want clock added", actions)
	}
}

// A menu scrolled down and closed opens again at the top: by a key,
// with its first item focused and in view, so Return chooses it.
func TestEditBarMenuReopensAtTheTop(t *testing.T) {
	cfg := gridConfig([]config.Panel{panel("a", 0, 0, 1, 1)})
	var plugins []string
	for i := range 40 {
		plugins = append(plugins, fmt.Sprintf("plugin%02d", i))
	}
	var r input.Router
	var b EditBar
	layoutBar := func(events ...event.Event) []Action {
		for _, e := range events {
			r.Queue(e)
		}
		gtx := context(&r, image.Pt(1440, 400), time.Now())
		_, actions := b.Layout(gtx, testTheme, cfg, plugins, HintMove)
		r.Frame(gtx.Ops)
		return actions
	}
	layoutBar()
	r.Source().Execute(key.FocusCmd{Tag: &b.add.button.Clickable})
	layoutBar(pressKey(key.NameReturn)...)
	layoutBar()
	if !b.add.open {
		t.Fatal("Add panel… did not open its menu")
	}
	b.add.list.Position.First = 30 // scrolled down
	layoutBar()
	r.Source().Execute(key.FocusCmd{Tag: &b.add.button.Clickable})
	layoutBar(pressKey(key.NameReturn)...) // closes it
	if b.add.open {
		t.Fatal("Add panel… did not close")
	}
	layoutBar(pressKey(key.NameReturn)...) // opens it again
	layoutBar()
	if actions := layoutBar(pressKey(key.NameReturn)...); !slices.Equal(actions, []Action{{Kind: ActionAdd, Plugin: "plugin00"}}) {
		t.Errorf("actions %v, want plugin00 added", actions)
	}

	// Opened by a click, it starts at the top too.
	b.add.open, b.add.list.Position.First = false, 30
	r.Source().Execute(key.FocusCmd{}) // a click does not focus the button
	layoutBar()
	layoutBar(click(b.add.anchor.Min.Add(b.add.anchor.Size().Div(2)))...)
	layoutBar()
	if !b.add.open || b.add.list.Position.First != 0 {
		t.Errorf("clicked open %t at item %d, want open at 0", b.add.open, b.add.list.Position.First)
	}
}

// A window that shows fewer columns than the layout says it arranges
// the panels for that many.
func TestEditHint(t *testing.T) {
	for _, tc := range []struct {
		columns int
		width   int
		scale   float32
		shown   int  // 0 for all of them
		wide    bool // more columns than any window shows
	}{
		{4, 1440, 1, 0, false},
		{4, 900, 1, 2, false},
		{7, 1440, 1, 6, false},
		{8, 3000, 1, 7, true},
		{7, 3000, 2, 5, true}, // large text widens the columns
	} {
		cfg := gridConfig([]config.Panel{panel("a", 0, 0, 1, 1)})
		cfg.Grid.Columns = tc.columns
		var r input.Router
		// Laid out before edit mode, as the frame it starts in finds it.
		g := &Grid{}
		gtx := context(&r, image.Pt(tc.width, 900), time.Now())
		gtx.Metric.PxPerSp = tc.scale
		g.Layout(gtx, testTheme, cfg, live("a"))
		g.Edit = true
		want := HintMove
		if tc.shown > 0 {
			want = fmt.Sprintf(HintNarrow, tc.shown, tc.columns)
		}
		if tc.wide {
			want += " " + HintWide
		}
		if got := g.EditHint(); got != want || !g.Movable() {
			t.Errorf("%d columns, %d px, text ×%v: %q, movable %t, want %q, movable", tc.columns, tc.width, tc.scale, got, g.Movable(), want)
		}
	}
}

// A long panel id is cut short, so its button stays in the bar.
func TestEditBarLongID(t *testing.T) {
	cfg := gridConfig([]config.Panel{disabled(panel(strings.Repeat("long-", 40), 0, 0, 1, 1))})
	var r input.Router
	var b EditBar
	gtx := context(&r, image.Pt(400, 900), time.Now())
	b.Layout(gtx, testTheme, cfg, nil, HintMove)
	for i, box := range b.boxes {
		if box.Min.X < 0 || box.Max.X > 400 {
			t.Errorf("button %d at %v, outside the 400 px window", i, box)
		}
	}
}

// A tile's menu opening is reported, so the bar's can close, and
// CloseMenus closes it when one of the bar's opens.
func TestGridMenuOpened(t *testing.T) {
	cfg := gridConfig([]config.Panel{panel("clock", 0, 0, 1, 1)})
	var r input.Router
	var g Grid
	frame(&r, &g, cfg, live("clock"), time.Now())
	rect := g.placed["clock"]
	frame(&r, &g, cfg, live("clock"), time.Now(), click(image.Pt(rect.Max.X-16-13, rect.Min.Y+22))...)
	if !g.MenuOpened() || !g.tiles["clock"].open {
		t.Fatal("the menu's opening not reported")
	}
	if frame(&r, &g, cfg, live("clock"), time.Now()); g.MenuOpened() {
		t.Error("reported again on the next frame")
	}
	g.CloseMenus()
	if g.tiles["clock"].open {
		t.Error("open after CloseMenus")
	}
}

// In the smallest window, the buttons keep to one line, the Enable
// buttons that do not fit going into Enable…, and the hint to one, so
// the grid keeps room.
func TestEditBarSmallWindow(t *testing.T) {
	var panels []config.Panel
	for _, id := range []string{"clock", "weather", "notes", "disk"} {
		panels = append(panels, disabled(panel(id, 0, 0, 1, 1)))
	}
	cfg := gridConfig(panels)
	var r input.Router
	var b EditBar
	gtx := context(&r, image.Pt(360, 184), time.Now()) // 240 dp less the header
	dims, _ := b.Layout(gtx, testTheme, cfg, nil, HintMove)
	for i, box := range b.boxes {
		if box.Min.Y != b.boxes[0].Min.Y || box.Max.X > 360 {
			t.Errorf("button %d at %v, not on the first line in the window", i, box)
		}
	}
	if len(b.boxes) > 4 {
		t.Errorf("%d buttons, want some Enable buttons in Enable…", len(b.boxes))
	}
	if h := dims.Size.Y; h > 120 {
		t.Errorf("bar %d px high, want room for the grid", h)
	}
}

// Layout…'s menu makes, renames and, with more than one layout,
// deletes layouts; in a window that shows fewer columns than the
// layout, once the panels are arranged for that, it resets them.
func TestEditBarLayoutMenu(t *testing.T) {
	cfg := gridConfig([]config.Panel{panel("a", 0, 0, 1, 1)})
	var r input.Router
	var b EditBar
	layoutBar := func(events ...event.Event) []Action {
		for _, e := range events {
			r.Queue(e)
		}
		gtx := context(&r, image.Pt(1440, 900), time.Now())
		_, actions := b.Layout(gtx, testTheme, cfg, []string{"clock"}, HintMove)
		r.Frame(gtx.Ops)
		return actions
	}
	center := func(r image.Rectangle) image.Point { return r.Min.Add(r.Size().Div(2)) }
	choose := func(n int) []Action {
		t.Helper()
		layoutBar(click(center(b.boxes[len(b.boxes)-2]))...)
		layoutBar()
		if !b.lay.open || b.lay.box.Empty() {
			t.Fatal("Layout… did not open its menu")
		}
		return layoutBar(click(b.lay.box.Min.Add(image.Pt(20, 6+n*32+16)))...)
	}
	layoutBar()
	if got := choose(0); !slices.Equal(got, []Action{{Kind: ActionAddLayout}}) {
		t.Errorf("New layout…: %v", got)
	}
	if got := choose(1); !slices.Equal(got, []Action{{Kind: ActionRenameLayout}}) {
		t.Errorf("Rename layout…: %v", got)
	}
	if got := choose(2); len(got) != 0 {
		t.Errorf("a third item with one layout: %v", got)
	}
	layoutBar(key.Event{Name: key.NameEscape, State: key.Press})
	if err := cfg.AddLayout("Focus"); err != nil {
		t.Fatal(err)
	}
	layoutBar()
	if got := choose(2); !slices.Equal(got, []Action{{Kind: ActionDeleteLayout, Layout: "Focus"}}) {
		t.Errorf("Delete layout: %v", got)
	}
	if got := choose(3); len(got) != 0 {
		t.Errorf("a fourth item with no arrangement: %v", got)
	}

	// In a window that shows 2 of the 4 columns, once they are
	// arranged for that, the menu resets them.
	layoutBar(key.Event{Name: key.NameEscape, State: key.Press})
	b.Shown = 2
	layoutBar()
	if got := choose(3); len(got) != 0 {
		t.Errorf("Reset with the panels flowed: %v", got)
	}
	layoutBar(key.Event{Name: key.NameEscape, State: key.Press})
	if err := cfg.RestoreArrangement(2, map[string]config.Spot{"a": {X: 0, Y: 0, W: 1, H: 1}}); err != nil {
		t.Fatal(err)
	}
	layoutBar()
	if got := choose(3); !slices.Equal(got, []Action{{Kind: ActionUnarrange, Columns: 2}}) {
		t.Errorf("Reset this width's arrangement: %v", got)
	}
}

// Past a few disabled panels, the rest are in Enable…'s menu.
func TestEditBarEnableMenu(t *testing.T) {
	var panels []config.Panel
	for _, id := range []string{"a", "b", "c", "d", "e", "f"} {
		panels = append(panels, disabled(panel(id, 0, 0, 1, 1)))
	}
	cfg := gridConfig(panels)
	var r input.Router
	var b EditBar
	layoutBar := func(events ...event.Event) []Action {
		for _, e := range events {
			r.Queue(e)
		}
		gtx := context(&r, image.Pt(1440, 900), time.Now())
		_, actions := b.Layout(gtx, testTheme, cfg, []string{"clock"}, HintMove)
		r.Frame(gtx.Ops)
		return actions
	}
	layoutBar()
	// Enable a, b and c, Enable…, Layout…, and Add panel.
	if len(b.boxes) != inlineEnable+2 {
		t.Fatalf("%d buttons, want %d", len(b.boxes), inlineEnable+2)
	}
	center := func(r image.Rectangle) image.Point { return r.Min.Add(r.Size().Div(2)) }
	layoutBar(click(center(b.boxes[inlineEnable-1]))...)
	layoutBar()
	if !b.more.open || b.more.box.Empty() {
		t.Fatal("Enable… did not open its menu")
	}
	// The last item, f's: items are 32 px tall below 6 px of padding.
	// It is f's still when a is enabled meanwhile, and the menu lists
	// only e and f once it is drawn again.
	item := b.more.box.Min.Add(image.Pt(20, 6+2*32+16))
	cfg.Panels[0].Enabled = nil
	if actions := layoutBar(click(item)...); !slices.Equal(actions, []Action{{Kind: ActionEnable, Panel: "f"}}) {
		t.Errorf("Enable…: actions %v", actions)
	}
}

// Behind a dialog, neither Tab nor a click reaches a toast's action.
func TestToasterInert(t *testing.T) {
	for _, inert := range []bool{false, true} {
		var r input.Router
		var toast Toaster
		toast.ShowAction("Panel notes disabled", "Undo", "notes")
		toast.Inert = inert
		for range 2 {
			gtx := context(&r, image.Pt(800, 600), time.Now())
			toast.Layout(gtx, testTheme)
			r.Frame(gtx.Ops)
		}
		r.MoveFocus(key.FocusForward) // Tab, as the window does it
		gtx := context(&r, image.Pt(800, 600), time.Now())
		toast.Layout(gtx, testTheme)
		r.Frame(gtx.Ops)
		if got := r.Source().Focused(&toast.act.Clickable); got == inert {
			t.Errorf("inert %t: action focused %t", inert, got)
		}
		for _, e := range click(toast.actBox.Min.Add(toast.actBox.Size().Div(2))) {
			r.Queue(e)
		}
		gtx = context(&r, image.Pt(800, 600), time.Now())
		if _, ok := toast.Acted(gtx); ok == inert {
			t.Errorf("inert %t: clicked %t", inert, ok)
		}
	}
}

func TestToasterAction(t *testing.T) {
	var r input.Router
	t0 := time.Now()
	var toast Toaster
	layoutToast := func(at time.Duration, events ...event.Event) (string, bool) {
		for _, e := range events {
			r.Queue(e)
		}
		gtx := context(&r, image.Pt(800, 600), t0.Add(at))
		tag, ok := toast.Acted(gtx)
		toast.Layout(gtx, testTheme)
		r.Frame(gtx.Ops)
		return tag, ok
	}
	toast.ShowAction("Panel notes disabled", "Undo", "notes")
	layoutToast(0)
	if box := toast.actBox; box.Empty() || box.Dx() > 200 || box.Dy() > 60 {
		t.Fatalf("action drawn at %v, want a small button", box)
	}
	// It outlasts a plain toast.
	layoutToast(ToastFor + time.Second)
	if toast.Text() == "" {
		t.Fatalf("gone after %v", ToastFor+time.Second)
	}
	center := toast.actBox.Min.Add(toast.actBox.Size().Div(2))
	tag, ok := layoutToast(ToastFor+time.Second, click(center)...)
	if !ok || tag != "notes" {
		t.Errorf("Acted = %q, %t, want notes", tag, ok)
	}
	if toast.Text() != "" {
		t.Errorf("still showing %q after its action", toast.Text())
	}
	// A later one takes the place of the one showing.
	toast.ShowAction("Panel a disabled", "Undo", "a")
	layoutToast(time.Minute)
	toast.ShowAction("Panel b disabled", "Undo", "b")
	layoutToast(time.Minute + time.Second)
	if toast.Text() != "Panel b disabled" {
		t.Errorf("showing %q, want b's", toast.Text())
	}
	center = toast.actBox.Min.Add(toast.actBox.Size().Div(2))
	if tag, ok := layoutToast(time.Minute+time.Second, click(center)...); tag != "b" || !ok {
		t.Errorf("Acted = %q, %t, want b", tag, ok)
	}
	toast.ShowAction("Panel a disabled", "Undo", "a")
	layoutToast(time.Minute)
	if layoutToast(time.Minute + ActionFor); toast.Text() != "" {
		t.Errorf("still showing %q after %v", toast.Text(), ActionFor)
	}
	// Undone some other way, it goes, and leaves other messages be.
	toast.ShowAction("Panel a disabled", "Undo", "a")
	layoutToast(2 * time.Minute)
	toast.Show("Layout not saved")
	toast.DropAction("b")
	if toast.Text() != "Panel a disabled" {
		t.Errorf("showing %q after dropping b's, want a's", toast.Text())
	}
	toast.DropAction("a")
	if layoutToast(2*time.Minute + time.Second); toast.Text() != "Layout not saved" {
		t.Errorf("showing %q after dropping a's, want the next message", toast.Text())
	}
	// An action's toast goes ahead of the messages waiting.
	toast.Show("one")
	layoutToast(3 * time.Minute)
	toast.Show("two")
	toast.ShowAction("Panel b disabled", "Undo", "b")
	if layoutToast(3*time.Minute + ToastFor); toast.Text() != "Panel b disabled" {
		t.Errorf("showing %q after the first message, want the action's", toast.Text())
	}
	toast.DropAction("b")
	layoutToast(3*time.Minute + ToastFor)
	if toast.Text() != "two" {
		t.Errorf("showing %q after the action's, want two", toast.Text())
	}
	if layoutToast(3*time.Minute + 2*ToastFor + time.Second); toast.Text() != "" {
		t.Fatalf("showing %q, want the queue empty", toast.Text())
	}
	// A message waiting cuts an action's toast short, to ToastFor.
	toast.ShowAction("Panel a disabled", "Undo", "a")
	layoutToast(4 * time.Minute)
	toast.Show("Layout not saved for a")
	layoutToast(4*time.Minute + time.Second)
	if layoutToast(4*time.Minute + time.Second + ToastFor); toast.Text() != "Layout not saved for a" {
		t.Errorf("showing %q %v after a message came, want the message", toast.Text(), ToastFor)
	}
	// So does one waiting when the action's toast comes from the queue.
	toast.Show("one")
	layoutToast(5 * time.Minute)
	toast.Show("two")
	toast.ShowAction("Panel c disabled", "Undo", "c")
	layoutToast(5*time.Minute + ToastFor)
	if toast.Text() != "Panel c disabled" {
		t.Fatalf("showing %q, want the action's", toast.Text())
	}
	if layoutToast(5*time.Minute + 2*ToastFor); toast.Text() != "two" {
		t.Errorf("showing %q %v after the action's toast came, want two", toast.Text(), ToastFor)
	}
}

// A press on the toast, beside its action, does not reach what is
// below it.
func TestToasterTakesPresses(t *testing.T) {
	var r input.Router
	var toast Toaster
	var below int // the presses that reach the area below
	layoutAll := func(events ...event.Event) {
		for _, e := range events {
			r.Queue(e)
		}
		gtx := context(&r, image.Pt(800, 600), time.Now())
		for {
			e, ok := gtx.Event(pointer.Filter{Target: &below, Kinds: pointer.Press})
			if !ok {
				break
			}
			if e, ok := e.(pointer.Event); ok && e.Kind == pointer.Press {
				below++
			}
		}
		area := clip.Rect{Max: image.Pt(800, 600)}.Push(gtx.Ops)
		event.Op(gtx.Ops, &below)
		area.Pop()
		toast.Layout(gtx, testTheme)
		r.Frame(gtx.Ops)
	}
	toast.ShowAction("Panel notes disabled", "Undo", "notes")
	layoutAll()
	beside := image.Pt(toast.actBox.Min.X-4, toast.actBox.Min.Y+toast.actBox.Dy()/2)
	layoutAll(click(beside)...)
	layoutAll()
	if below != 0 {
		t.Errorf("%d presses on the toast reached the area below", below)
	}
	// One away from the toast still does.
	layoutAll(click(image.Pt(10, 10))...)
	layoutAll()
	if below != 1 {
		t.Errorf("%d presses reached the area below, want 1", below)
	}
}

// A move among the keys of a frame counts too: a panel moved to the
// grid's edge cannot grow there, so a shrink after is still refused.
func TestEditResizeKeysAfterAMove(t *testing.T) {
	var r input.Router
	cfg := gridConfig([]config.Panel{panel("a", 1, 0, 2, 2)})
	g := &Grid{Edit: true}
	states := needing("a")
	frame(&r, g, cfg, states, time.Now())
	frame(&r, g, cfg, states, time.Now(), click(g.placed["a"].Min.Add(image.Pt(60, 22)))...)
	got := frame(&r, g, cfg, states, time.Now(),
		key.Event{Name: key.NameRightArrow, State: key.Press},
		key.Event{Name: key.NameRightArrow, State: key.Press, Modifiers: key.ModShift},
		key.Event{Name: key.NameLeftArrow, State: key.Press, Modifiers: key.ModShift})
	want := []Action{{Kind: ActionStep, Panel: "a", Step: image.Pt(1, 0)}}
	if !slices.Equal(got, want) {
		t.Errorf("actions %v, want %v", got, want)
	}
}

// A panel dragged when its plugin describes itself grows after the
// drop, which would otherwise place it at its old size.
func TestAddedPanelGrowsAfterADrag(t *testing.T) {
	var r input.Router
	cfg := gridConfig([]config.Panel{panel("a", 0, 0, 1, 1)})
	g := &Grid{Edit: true}
	g.Added("a")
	starting := live("a")
	starting[0].State = pluginhost.Starting
	frame(&r, g, cfg, starting, time.Now())
	head := g.placed["a"].Min.Add(image.Pt(60, 22))
	events := drag(head, head.Add(image.Pt(349, 0)))
	frame(&r, g, cfg, starting, time.Now(), events[:2]...)
	states := needing("a")
	want := []Action{{Kind: ActionPlace, Panel: "a", Cell: cell("a", 1, 0, 1, 1)}}
	if got := frame(&r, g, cfg, states, time.Now(), events[2:]...); !slices.Equal(got, want) {
		t.Errorf("at the drop: %v, want %v", got, want)
	}
	cfg = gridConfig([]config.Panel{panel("a", 1, 0, 1, 1)})
	want = []Action{{Kind: ActionPlace, Panel: "a", Cell: cell("a", 1, 0, 2, 2)}}
	if got := frame(&r, g, cfg, states, time.Now()); !slices.Equal(got, want) {
		t.Errorf("after it: %v, want %v", got, want)
	}
}

// Another tile dragged when the plugin describes itself delays the
// growth too, which would move that tile from under the pointer.
func TestAddedPanelGrowsAfterAnotherDrag(t *testing.T) {
	var r input.Router
	cfg := gridConfig([]config.Panel{panel("a", 0, 0, 1, 1), panel("b", 2, 0, 1, 1)})
	g := &Grid{Edit: true}
	g.Added("a")
	starting := live("a", "b")
	starting[0].State = pluginhost.Starting
	frame(&r, g, cfg, starting, time.Now())
	head := g.placed["b"].Min.Add(image.Pt(60, 22))
	events := drag(head, head.Add(image.Pt(349, 0)))
	frame(&r, g, cfg, starting, time.Now(), events[:2]...)
	states := needing("a", "b")
	if got := frame(&r, g, cfg, states, time.Now()); len(got) != 0 {
		t.Errorf("while b is dragged: %v", got)
	}
	want := []Action{{Kind: ActionPlace, Panel: "b", Cell: cell("b", 3, 0, 1, 1)}}
	if got := frame(&r, g, cfg, states, time.Now(), events[2:]...); !slices.Equal(got, want) {
		t.Errorf("at the drop: %v, want %v", got, want)
	}
	cfg = gridConfig([]config.Panel{panel("a", 0, 0, 1, 1), panel("b", 3, 0, 1, 1)})
	want = []Action{{Kind: ActionPlace, Panel: "a", Cell: cell("a", 0, 0, 2, 2)}}
	if got := frame(&r, g, cfg, states, time.Now()); !slices.Equal(got, want) {
		t.Errorf("after it: %v, want %v", got, want)
	}
}

// A resize the host would refuse, past the last row, leaves the panel
// as it is, so a shrink after it in the frame is still held to the
// least size.
func TestEditResizeKeysPastTheLastRow(t *testing.T) {
	var r input.Router
	cfg := gridConfig([]config.Panel{panel("a", 0, 0, 2, 2), panel("b", 0, 2, 1, 998)})
	g := &Grid{Edit: true}
	states := needing("a", "b")
	frame(&r, g, cfg, states, time.Now())
	frame(&r, g, cfg, states, time.Now(), click(g.placed["a"].Min.Add(image.Pt(60, 22)))...)
	got := frame(&r, g, cfg, states, time.Now(),
		key.Event{Name: key.NameDownArrow, State: key.Press, Modifiers: key.ModShift},
		key.Event{Name: key.NameUpArrow, State: key.Press, Modifiers: key.ModShift})
	if len(got) != 0 {
		t.Errorf("actions %v, want none", got)
	}
}

// A whole drag in one frame, as a stalled frame can bring, delays the
// growth too.
func TestAddedPanelGrowsAfterAQuickDrag(t *testing.T) {
	var r input.Router
	cfg := gridConfig([]config.Panel{panel("a", 0, 0, 1, 1)})
	g := &Grid{Edit: true}
	g.Added("a")
	starting := live("a")
	starting[0].State = pluginhost.Starting
	frame(&r, g, cfg, starting, time.Now())
	head := g.placed["a"].Min.Add(image.Pt(60, 22))
	states := needing("a")
	want := []Action{{Kind: ActionPlace, Panel: "a", Cell: cell("a", 1, 0, 1, 1)}}
	if got := frame(&r, g, cfg, states, time.Now(), drag(head, head.Add(image.Pt(349, 0)))...); !slices.Equal(got, want) {
		t.Errorf("at the drop: %v, want %v", got, want)
	}
	cfg = gridConfig([]config.Panel{panel("a", 1, 0, 1, 1)})
	want = []Action{{Kind: ActionPlace, Panel: "a", Cell: cell("a", 1, 0, 2, 2)}}
	if got := frame(&r, g, cfg, states, time.Now()); !slices.Equal(got, want) {
		t.Errorf("after it: %v, want %v", got, want)
	}
}

// Keys on the tile in the frame its plugin describes itself delay the
// growth, which would put the panel back where it was.
func TestAddedPanelGrowsAfterKeys(t *testing.T) {
	var r input.Router
	cfg := gridConfig([]config.Panel{panel("a", 0, 0, 1, 1)})
	g := &Grid{Edit: true}
	g.Added("a")
	starting := live("a")
	starting[0].State = pluginhost.Starting
	frame(&r, g, cfg, starting, time.Now())
	frame(&r, g, cfg, starting, time.Now(), click(g.placed["a"].Min.Add(image.Pt(60, 22)))...)
	states := needing("a")
	want := []Action{{Kind: ActionStep, Panel: "a", Step: image.Pt(1, 0)}}
	if got := frame(&r, g, cfg, states, time.Now(), key.Event{Name: key.NameRightArrow, State: key.Press}); !slices.Equal(got, want) {
		t.Errorf("with the key: %v, want %v", got, want)
	}
	cfg = gridConfig([]config.Panel{panel("a", 1, 0, 1, 1)})
	want = []Action{{Kind: ActionPlace, Panel: "a", Cell: cell("a", 1, 0, 2, 2)}}
	if got := frame(&r, g, cfg, states, time.Now()); !slices.Equal(got, want) {
		t.Errorf("after it: %v, want %v", got, want)
	}
}

// Another tile's drop in the frame a new panel's plugin describes
// itself delays the growth to the next frame, which it asks for.
func TestAddedPanelGrowsAfterAnotherDrop(t *testing.T) {
	var r input.Router
	cfg := gridConfig([]config.Panel{panel("a", 0, 0, 1, 1), panel("b", 1, 0, 1, 1)})
	g := &Grid{Edit: true}
	g.Added("b")
	starting := live("a", "b")
	starting[1].State = pluginhost.Starting
	frame(&r, g, cfg, starting, time.Now())
	head := g.placed["a"].Min.Add(image.Pt(60, 22))
	events := drag(head, head.Add(image.Pt(0, 204)))
	frame(&r, g, cfg, starting, time.Now(), events[:2]...)
	states := needing("a", "b")
	states[0].Info = nil
	want := []Action{{Kind: ActionPlace, Panel: "a", Cell: cell("a", 0, 1, 1, 1)}}
	if got := frame(&r, g, cfg, states, time.Now(), events[2:]...); !slices.Equal(got, want) {
		t.Errorf("at the drop: %v, want %v", got, want)
	}
	if _, ok := r.WakeupTime(); !ok {
		t.Error("no frame asked for to grow b")
	}
	cfg = gridConfig([]config.Panel{panel("a", 0, 1, 1, 1), panel("b", 1, 0, 1, 1)})
	want = []Action{{Kind: ActionPlace, Panel: "b", Cell: cell("b", 1, 0, 2, 2)}}
	if got := frame(&r, g, cfg, states, time.Now()); !slices.Equal(got, want) {
		t.Errorf("the frame after: %v, want %v", got, want)
	}
}

// A new panel's own tile dropped where it was, which moves nothing,
// grows at the drop.
func TestAddedPanelGrowsAfterADropInPlace(t *testing.T) {
	var r input.Router
	cfg := gridConfig([]config.Panel{panel("a", 0, 0, 1, 1)})
	g := &Grid{Edit: true}
	g.Added("a")
	starting := live("a")
	starting[0].State = pluginhost.Starting
	frame(&r, g, cfg, starting, time.Now())
	head := g.placed["a"].Min.Add(image.Pt(60, 22))
	events := drag(head, head.Add(image.Pt(5, 5)))
	states := needing("a")
	if got := frame(&r, g, cfg, states, time.Now(), events[:2]...); len(got) != 0 {
		t.Errorf("while dragged: %v", got)
	}
	want := []Action{{Kind: ActionPlace, Panel: "a", Cell: cell("a", 0, 0, 2, 2)}}
	if got := frame(&r, g, cfg, states, time.Now(), events[2:]...); !slices.Equal(got, want) {
		t.Errorf("at the drop: %v, want %v", got, want)
	}
}

// A frame with no room, as while the window is minimized, leaves the
// columns shown as they were.
func TestShownColumnsKeptWithNoRoom(t *testing.T) {
	var r input.Router
	cfg := gridConfig([]config.Panel{panel("a", 0, 0, 3, 1)})
	var g Grid
	frame(&r, &g, cfg, live("a"), time.Now())
	if got := g.ShownColumns(); got != 4 {
		t.Fatalf("shown columns %d, want 4", got)
	}
	gtx := context(&r, image.Pt(0, 0), time.Now())
	g.Layout(gtx, testTheme, cfg, live("a"))
	if got := g.ShownColumns(); got != 4 {
		t.Errorf("after a frame with no room: %d, want 4", got)
	}
}

// Another layout shown, a panel there with the id of one Add panel
// made is another panel, which does not grow.
func TestForgetLayoutGrowth(t *testing.T) {
	var r input.Router
	cfg := gridConfig([]config.Panel{panel("a", 0, 0, 1, 1)})
	g := &Grid{Edit: true}
	g.Added("a")
	frame(&r, g, cfg, live("a"), time.Now())
	g.ForgetLayout()
	if got := frame(&r, g, cfg, needing("a"), time.Now()); len(got) != 0 {
		t.Errorf("grown after ForgetLayout: %v", got)
	}
}

// A drag under way when another layout is shown drops nothing on the
// panel there with the same id.
func TestForgetLayoutDrag(t *testing.T) {
	var r input.Router
	cfg := gridConfig([]config.Panel{panel("a", 0, 0, 1, 1)})
	g := editGrid(&r, cfg)
	head := g.placed["a"].Min.Add(image.Pt(60, 22))
	ev := drag(head, head.Add(image.Pt(2*349, 0)))
	frame(&r, g, cfg, live("a"), time.Now(), ev[:2]...)
	g.ForgetLayout()
	if got := frame(&r, g, cfg, live("a"), time.Now(), ev[2]); len(got) != 0 {
		t.Errorf("released after ForgetLayout: %v", got)
	}
}

// The drag preview shows where the host's change puts the tile, at
// any width: for random drops on random layouts, landing is the cell
// the committed config shows the panel in.
func TestLandingMatchesCommit(t *testing.T) {
	for seed := range uint64(200) {
		r := rand.New(rand.NewPCG(seed, 14))
		cfg := gridConfig(nil)
		cfg.Grid.Columns = 2 + r.IntN(5)
		for i := range 2 + r.IntN(6) {
			id := fmt.Sprint("p", i)
			if next, _, err := config.Edit(cfg, func(c *config.Config) error { return c.Add(id, "clock") }); err == nil {
				cfg = next
			}
		}
		for range 20 {
			columns := cfg.Grid.Columns
			a := Action{Kind: ActionPlace, Panel: fmt.Sprint("p", r.IntN(len(cfg.Panels)))}
			if r.IntN(2) == 0 {
				columns = 1 + r.IntN(cfg.Grid.Columns-1)
			}
			a.Columns = cfg.ArrangementFor(columns)
			a.Cell = Cell{ID: a.Panel, X: r.IntN(columns), Y: r.IntN(8), W: 1 + r.IntN(columns), H: 1 + r.IntN(3)}
			got, refused := landing(cfg, a, columns)
			commit, _, err := config.Edit(cfg, a.Change())
			if refused != (err != nil) || !refused && got != cellOf(commit, a.Panel, columns) {
				t.Fatalf("seed %d, %+v: landing %v, refused %t; commit %v, %v", seed, a, got, refused, cellOf(commit, a.Panel, columns), err)
			}
			cfg = commit
		}
	}
}

// The arrow keys send what the host makes as the grid foresaw: for
// random key sequences on random layouts, at any width, each action
// carries the arrangement the window shows, and each resize, made by
// the host in turn, changes the panel's size and leaves it no smaller
// than the least size, or than it was if that is less.
func TestKeyActionsMatchCommit(t *testing.T) {
	g := &Grid{}
	for seed := range uint64(200) {
		r := rand.New(rand.NewPCG(seed, 41))
		cfg := gridConfig(nil)
		cfg.Grid.Columns = 2 + r.IntN(5)
		for i := range 2 + r.IntN(6) {
			id := fmt.Sprint("p", i)
			if next, _, err := config.Edit(cfg, func(c *config.Config) error { return c.Add(id, "clock") }); err == nil {
				cfg = next
			}
		}
		columns := cfg.Grid.Columns
		if r.IntN(2) == 0 {
			columns = 1 + r.IntN(cfg.Grid.Columns-1)
		}
		id := fmt.Sprint("p", r.IntN(len(cfg.Panels)))
		var keys []Action
		for range 1 + r.IntN(8) {
			kind := ActionStep
			if r.IntN(2) == 0 {
				kind = ActionResize
			}
			keys = append(keys, Action{Kind: kind, Step: image.Pt(r.IntN(3)-1, r.IntN(3)-1)})
		}
		fewest := image.Pt(1+r.IntN(2), 1+r.IntN(2))
		var actions []Action
		g.keyActions(&actions, cfg, cellOf(cfg, id, columns), keys, fewest, columns)
		commit := cfg
		for _, a := range actions {
			if want := cfg.ArrangementFor(columns); a.Columns != want {
				t.Fatalf("seed %d: %+v carries %d columns, want %d", seed, a, a.Columns, want)
			}
			was := cellOf(commit, id, columns)
			if next, _, err := config.Edit(commit, a.Change()); err == nil {
				commit = next
			}
			if a.Kind != ActionResize {
				continue
			}
			now := cellOf(commit, id, columns)
			if now.W == was.W && now.H == was.H {
				t.Fatalf("seed %d: %+v sent, but changes no size", seed, a)
			}
			if now.W < min(fewest.X, was.W) || now.H < min(fewest.Y, was.H) {
				t.Fatalf("seed %d: %+v takes %v below %v, from %v", seed, a, now, fewest, was)
			}
		}
	}
}
