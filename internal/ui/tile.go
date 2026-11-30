// SPDX-License-Identifier: GPL-3.0-or-later

package ui

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"time"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/gesture"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget/material"

	"github.com/joncbenderkh/tessera/internal/pluginhost"
	"github.com/joncbenderkh/tessera/internal/ui/theme"
	tesserav1 "github.com/joncbenderkh/tessera/proto/tessera/v1"
)

// Menu items, in the order the tile menu lists them.
var menuItems = [...]struct {
	label string
	kind  ActionKind
}{
	{"Configure…", ActionConfigure},
	{"Disable panel", ActionDisable},
}

// editMode is how a tile shows the grid's edit mode.
type editMode int

const (
	editOff  editMode = iota
	editOn            // in edit mode, with the panels where they are
	editMove          // in edit mode, and the panel can move
)

// dragKind is what dragging a tile does: move the panel, by the head,
// or resize it, by the edges it holds.
type dragKind int

const (
	dragNone   dragKind = 0
	dragMove   dragKind = 1 << (iota - 1) // the head, to move the panel
	edgeLeft                              // the left edge, to resize it
	edgeTop                               // the top edge
	edgeRight                             // the right edge
	edgeBottom                            // the bottom edge
)

// handles are the tile's resize handles: its four edges, then its four
// corners.
var handles = [...]dragKind{
	edgeLeft, edgeTop, edgeRight, edgeBottom,
	edgeLeft | edgeTop, edgeRight | edgeTop, edgeLeft | edgeBottom, edgeRight | edgeBottom,
}

// tile is one panel's frame: its head, with the title, the plugin on
// hover, and the options menu, and a body for its state: a live panel's
// view, or why it has none. In edit mode, the head has a grip and moves
// the panel, and each edge and corner resizes it.
type tile struct {
	move    gesture.Drag               // the head, in edit mode
	resize  [len(handles)]gesture.Drag // the edges and corners, as handles has them
	grip    bool                       // its address tags the head for the keyboard in edit mode
	drag    dragKind                   // the drag under way
	dragAt  f32.Point                  // where it started, in the dragged area
	dragBy  f32.Point                  // how far it has gone, or went if dropped
	dropped dragKind                   // the drag that ended this frame
	keys    []Action                   // the arrow keys pressed this frame, in turn, as Steps and Resizes
	covered bool                       // a menu over the grid takes the arrow keys

	content  viewState
	launch   *tesserav1.DescribeResponse // the launch content is for: each answers Describe anew
	head     gesture.Hover
	menu     Button
	items    [len(menuItems)]Button
	open     bool // the menu is showing
	focus    bool // move the focus into the menu on the next frame
	outside  gesture.Click
	inside   gesture.Click // the menu's own area, so clicks there stay
	restart  Button
	logs     Button
	headSize image.Point
	// menuTop and menuEnd are the top and bottom of the head's ⋯
	// button; the top resize edge stays above it, and the plugin
	// popover below it.
	menuTop, menuEnd int
	// view is the grid's visible area, in the tile's coordinates, which
	// the popovers stay inside.
	view    image.Rectangle
	menuBox image.Rectangle // where the menu was drawn; for tests
	infoBox image.Rectangle // where the plugin popover was drawn; for tests
	buttons image.Rectangle // where Restart and Logs were drawn; for tests
}

// panelKind sorts a panel's state as the header's status does.
type panelKind int

const (
	kindLive panelKind = iota
	kindStarting
	kindStale
	kindFailing
)

func kindOf(s pluginhost.PanelState) panelKind {
	switch s.State {
	case pluginhost.Starting:
		return kindStarting
	case pluginhost.Stale:
		return kindStale
	case pluginhost.Live:
		// A view over a limit: no more are read until a restart.
		if s.ViewErr != nil {
			return kindStale
		}
	case pluginhost.Stopping:
		// Without an error, a restart the user asked for.
		if s.Err != nil {
			return kindFailing
		}
		return kindStarting
	case pluginhost.Restarting, pluginhost.Crashed:
		return kindFailing
	}
	return kindLive
}

// title is the panel's title: its view's, or else its id.
func title(s pluginhost.PanelState) string {
	if t := s.View.GetTitle(); t != "" {
		return t
	}
	return s.ID
}

// pluginInfo is the plugin's name, version, and view version, shown on
// hover over the tile's head.
func pluginInfo(s pluginhost.PanelState) string {
	if s.Info == nil {
		return s.Plugin
	}
	return fmt.Sprintf("%s · v%s · view/v%d", s.Info.GetName(), s.Info.GetVersion(), s.Info.GetViewVersion())
}

// Layout draws the tile over exactly gtx's constraints and returns the
// actions the user chose and the input for the plugin.
func (t *tile) Layout(gtx layout.Context, th *theme.Theme, s pluginhost.PanelState, narrow bool, edit editMode) ([]ActionKind, []*tesserav1.HandleEventRequest) {
	var actions []ActionKind
	var events []*tesserav1.HandleEventRequest
	t.updateEdit(gtx, edit)
	if !gtx.Enabled() {
		// A dialog is open. The menu's backdrop would draw over it and
		// take its clicks, and a disabled gtx never sees them close it.
		t.open = false
	}
	if t.menu.Clicked(gtx) {
		t.open = !t.open
		t.focus = t.open
	}
	for i := range t.items {
		if t.items[i].Clicked(gtx) {
			actions = append(actions, menuItems[i].kind)
			t.open = false
		}
	}
	if t.open {
		for {
			if _, ok := t.inside.Update(gtx.Source); !ok {
				break
			}
		}
		for {
			e, ok := t.outside.Update(gtx.Source)
			if !ok {
				break
			}
			if e.Kind == gesture.KindClick {
				t.open = false
			}
		}
		for {
			e, ok := gtx.Event(key.Filter{Name: key.NameEscape})
			if !ok {
				break
			}
			if e, ok := e.(key.Event); ok && e.State == key.Press {
				t.open = false
				gtx.Execute(key.FocusCmd{Tag: &t.menu.Clickable})
			}
		}
	}
	if t.restart.Clicked(gtx) {
		actions = append(actions, ActionRestart)
	}
	if t.logs.Clicked(gtx) {
		actions = append(actions, ActionLogs)
	}

	size := gtx.Constraints.Max
	kind := kindOf(s)
	frame := image.Rectangle{Max: size}
	rr := gtx.Dp(theme.RadiusLarge)
	border := th.Border
	if kind == kindFailing {
		border = mix(th.Error, th.Border, 0.35)
	}
	paint.FillShape(gtx.Ops, th.Surface, clip.UniformRRect(frame, rr).Op(gtx.Ops))
	strokeRRect(gtx, frame, rr, gtx.Dp(1), border)
	if edit != editOff {
		dashGaps(gtx, frame, rr, gtx.Dp(1), th.Surface)
	}
	defer clip.UniformRRect(frame, rr).Push(gtx.Ops).Pop()

	headH := t.layoutHead(gtx, th, s, kind, narrow, edit)
	body := gtx
	padX := gtx.Dp(theme.Space16)
	body.Constraints = layout.Constraints{Max: bodySize(gtx, size, headH)}
	st := op.Offset(image.Pt(padX, headH)).Push(gtx.Ops)
	if kind == kindStarting || kind == kindFailing || s.View == nil || s.Info != t.launch {
		// A new launch starts afresh: its first view's ranges are sent.
		// Its Info tells it apart even with no frame drawn in between.
		t.content = viewState{}
		t.launch = s.Info
	}
	switch {
	case kind == kindStarting:
		label(th, "Starting "+s.Plugin+"…", theme.TextMin, th.Muted, theme.Mono).Layout(body)
	case kind == kindFailing:
		t.errorBody(body, th, s, narrow)
		t.buttons = t.buttons.Add(image.Pt(padX, headH))
	case s.View != nil:
		events = t.content.Layout(body, th, s.View)
	case s.ViewErr != nil:
		// A view over a limit, shown no more until a restart, or a polled
		// panel's failed Render before its first view, until one works.
		wrapped(th, s.ViewErr.Error(), theme.TextMin, th.Muted, theme.Mono).Layout(body)
	}
	st.Pop()
	if edit == editMove {
		t.resizeHandles(gtx, th)
	}
	return actions, events
}

// updateEdit reads the drags and arrow keys of edit mode.
func (t *tile) updateEdit(gtx layout.Context, edit editMode) {
	t.dropped, t.keys = dragNone, t.keys[:0]
	// A drag whose release a disabled frame missed, as when a dialog
	// opened during it, ends too.
	if edit != editMove || !gtx.Enabled() {
		t.drag = dragNone
		t.move, t.resize = gesture.Drag{}, [len(handles)]gesture.Drag{}
		return
	}
	type drag struct {
		gesture *gesture.Drag
		kind    dragKind
	}
	drags := []drag{{&t.move, dragMove}}
	for i, k := range handles {
		drags = append(drags, drag{&t.resize[i], k})
	}
	for _, d := range drags {
		for {
			e, ok := d.gesture.Update(gtx.Metric, gtx.Source, gesture.Both)
			if !ok {
				break
			}
			switch e.Kind {
			case pointer.Press:
				t.drag, t.dragAt, t.dragBy = d.kind, e.Position, f32.Point{}
				// Before the grid's scroll can take a touch drag.
				gtx.Execute(pointer.GrabCmd{Tag: d.gesture, ID: e.PointerID})
				gtx.Execute(key.FocusCmd{Tag: &t.grip})
			case pointer.Drag:
				if t.drag == d.kind {
					t.dragBy = e.Position.Sub(t.dragAt)
				}
			case pointer.Release:
				if t.drag == d.kind {
					t.dragBy = e.Position.Sub(t.dragAt)
					t.drag, t.dropped = dragNone, d.kind
				}
			case pointer.Cancel:
				t.drag = dragNone
			}
		}
	}
	arrows := map[key.Name]image.Point{
		key.NameLeftArrow: {-1, 0}, key.NameRightArrow: {1, 0},
		key.NameUpArrow: {0, -1}, key.NameDownArrow: {0, 1},
	}
	filters := []event.Filter{key.FocusFilter{Target: &t.grip}}
	if !t.covered {
		for name := range arrows {
			filters = append(filters, key.Filter{Focus: &t.grip, Name: name, Optional: key.ModShift})
		}
	}
	if t.drag != dragNone {
		// The press focused the head.
		filters = append(filters, key.Filter{Focus: &t.grip, Name: key.NameEscape})
	}
	for {
		e, ok := gtx.Event(filters...)
		if !ok {
			break
		}
		if e, ok := e.(key.Event); ok && e.State == key.Press {
			if e.Name == key.NameEscape {
				t.drag = dragNone // its release then drops nothing
				continue
			}
			kind := ActionStep
			if e.Modifiers.Contain(key.ModShift) {
				kind = ActionResize
			}
			t.keys = append(t.keys, Action{Kind: kind, Step: arrows[e.Name]})
		}
	}
}

// resizeHandles takes the drags of the edges and corners that resize
// the panel, and draws two short diagonal strokes in the bottom right
// corner, where the body's padding leaves room, to show they do, and an
// accent line along the edges a resize under way moves.
func (t *tile) resizeHandles(gtx layout.Context, th *theme.Theme) {
	size := gtx.Constraints.Max
	// The top edge is thinner, and stays above the head's menu button.
	edge, top, corner := gtx.Dp(6), min(gtx.Dp(4), t.menuTop), gtx.Dp(theme.Space16)
	areas := [len(handles)]image.Rectangle{
		image.Rect(0, corner, edge, size.Y-corner),
		image.Rect(corner, 0, size.X-corner, top),
		image.Rect(size.X-edge, corner, size.X, size.Y-corner),
		image.Rect(corner, size.Y-edge, size.X-corner, size.Y),
		image.Rect(0, 0, corner, corner),
		image.Rect(size.X-corner, 0, size.X, corner),
		image.Rect(0, size.Y-corner, corner, size.Y),
		image.Rect(size.X-corner, size.Y-corner, size.X, size.Y),
	}
	for i, k := range handles {
		area := clip.Rect(areas[i]).Push(gtx.Ops)
		resizeCursor(k).Add(gtx.Ops)
		t.resize[i].Add(gtx.Ops)
		area.Pop()
	}
	resizing := t.drag != dragNone && t.drag != dragMove
	c := th.Muted
	if resizing {
		c = th.Accent
	}
	var p clip.Path
	p.Begin(gtx.Ops)
	at := size.Sub(image.Pt(corner, corner))
	end := float32(corner - gtx.Dp(5))
	for _, from := range []float32{float32(gtx.Dp(5)), end - float32(gtx.Dp(5))} {
		p.MoveTo(f32.Pt(float32(at.X)+end, float32(at.Y)+from))
		p.LineTo(f32.Pt(float32(at.X)+from, float32(at.Y)+end))
	}
	paint.FillShape(gtx.Ops, c, clip.Stroke{Path: p.End(), Width: float32(gtx.Dp(1.5))}.Op())
	if !resizing {
		return
	}
	w := gtx.Dp(2)
	for _, e := range []struct {
		kind dragKind
		r    image.Rectangle
	}{
		{edgeLeft, image.Rect(0, 0, w, size.Y)},
		{edgeTop, image.Rect(0, 0, size.X, w)},
		{edgeRight, image.Rect(size.X-w, 0, size.X, size.Y)},
		{edgeBottom, image.Rect(0, size.Y-w, size.X, size.Y)},
	} {
		if t.drag&e.kind != 0 {
			fillRect(gtx, e.r, th.Accent)
		}
	}
}

// resizeCursor is the pointer over the handle that resizes by edges k.
func resizeCursor(k dragKind) pointer.Cursor {
	switch k {
	case edgeLeft, edgeRight:
		return pointer.CursorEastWestResize
	case edgeTop, edgeBottom:
		return pointer.CursorNorthSouthResize
	case edgeLeft | edgeTop, edgeRight | edgeBottom:
		return pointer.CursorNorthWestSouthEastResize
	}
	return pointer.CursorNorthEastSouthWestResize
}

// dashGaps paints c over every other stretch of the straight edges of
// the outline of r, width px wide, so it shows dashed.
func dashGaps(gtx layout.Context, r image.Rectangle, radius, width int, c color.NRGBA) {
	dash := gtx.Dp(5)
	for x := r.Min.X + radius + dash; x < r.Max.X-radius; x += 2 * dash {
		end := min(x+dash, r.Max.X-radius)
		fillRect(gtx, image.Rect(x, r.Min.Y, end, r.Min.Y+width), c)
		fillRect(gtx, image.Rect(x, r.Max.Y-width, end, r.Max.Y), c)
	}
	for y := r.Min.Y + radius + dash; y < r.Max.Y-radius; y += 2 * dash {
		end := min(y+dash, r.Max.Y-radius)
		fillRect(gtx, image.Rect(r.Min.X, y, r.Min.X+width, end), c)
		fillRect(gtx, image.Rect(r.Max.X-width, y, r.Max.X, end), c)
	}
}

// layoutHead draws the head and returns its height. The plugin popover
// and the menu are deferred, so they draw over the tiles after this one;
// deferring drops the grid's clip, so they clip to t.view themselves.
func (t *tile) layoutHead(gtx layout.Context, th *theme.Theme, s pluginhost.PanelState, kind panelKind, narrow bool, edit editMode) int {
	width := gtx.Constraints.Max.X
	pad := gtx.Dp(theme.Space16)
	inner := gtx
	inner.Constraints = layout.Constraints{Max: image.Pt(max(width-2*pad, 0), gtx.Constraints.Max.Y)}
	t.menu.Icon, t.menu.Bare = true, true
	t.menu.Description = title(s) + " panel options"
	menu := record(inner, func(gtx layout.Context) layout.Dimensions { return t.menu.Layout(gtx, th, "⋯") })
	var tag recorded
	if kind == kindStale {
		tag = recordLabel(inner, th, "stale", theme.TextMin, th.Warn, theme.Mono)
	}
	gap := gtx.Dp(theme.Space8)
	gripW := 0
	if edit == editMove {
		gripW = gtx.Dp(gripWidth) + gap
	}
	titleW := max(inner.Constraints.Max.X-menu.dims.Size.X-tag.dims.Size.X-2*gap-gripW, 0)
	tgtx := inner
	tgtx.Constraints = layout.Constraints{Max: image.Pt(titleW, gtx.Constraints.Max.Y)}
	name := record(tgtx, titleLabel(th, title(s)).Layout)
	headH := headHeight(gtx, name.dims.Size.Y, menu.dims.Size.Y, narrow)
	t.headSize = image.Pt(width, headH)
	area := clip.Rect{Max: t.headSize}.Push(gtx.Ops)
	t.head.Add(gtx.Ops)
	if edit == editMove {
		cursor := pointer.CursorGrab
		if t.drag == dragMove {
			cursor = pointer.CursorGrabbing
		}
		cursor.Add(gtx.Ops)
		t.move.Add(gtx.Ops)
		event.Op(gtx.Ops, &t.grip)
		semanticArea(gtx, image.Rectangle{Max: t.headSize}, func() {
			semantic.DescriptionOp("Move " + title(s) + ": arrow keys move it, Shift and arrow keys resize it").Add(gtx.Ops)
		})
	}
	area.Pop()
	hovered := t.head.Update(gtx.Source)

	if edit == editMove {
		grip := image.Rectangle{Max: image.Pt(gtx.Dp(gripWidth), headH)}.Add(image.Pt(pad, 0))
		gripDots(gtx, grip, th.Muted)
		if gtx.Focused(&t.grip) {
			ring := gtx.Dp(2)
			focus := image.Rect(grip.Min.X-gtx.Dp(4), (headH-gtx.Dp(22))/2, grip.Max.X+gtx.Dp(4), (headH+gtx.Dp(22))/2)
			strokeRRect(gtx, focus, gtx.Dp(theme.RadiusSmall), ring, th.Accent)
		}
	}
	name.at(gtx, image.Pt(pad+gripW, (headH-name.dims.Size.Y)/2))
	x := width - pad - menu.dims.Size.X
	t.menuTop = (headH - menu.dims.Size.Y) / 2
	menu.at(gtx, image.Pt(x, t.menuTop))
	t.menuEnd = t.menuTop + menu.dims.Size.Y
	if kind == kindStale {
		x -= gap + tag.dims.Size.X
		tag.at(gtx, image.Pt(x, (headH-tag.dims.Size.Y)/2))
	}

	t.infoBox = image.Rectangle{}
	pop := op.Record(gtx.Ops)
	// ⋯ sits over the head's hover area, so hovering it counts too.
	if (hovered || t.menu.Hovered() || gtx.Focused(&t.menu.Clickable)) && !t.open && t.drag == dragNone {
		t.infoPopover(gtx, th, s, narrow)
	}
	if t.open {
		t.menuPopover(gtx, th, narrow)
	}
	op.Defer(gtx.Ops, pop.Stop())
	return headH
}

// gripWidth is the width of the grip at the start of a head in edit
// mode.
const gripWidth unit.Dp = 8

// gripDots draws the grip, ⠿: two columns of three dots, centred in r.
func gripDots(gtx layout.Context, r image.Rectangle, c color.NRGBA) {
	dot, space := gtx.Dp(2), gtx.Dp(4)
	w, h := dot+space, 2*space+dot
	at := r.Min.Add(r.Size().Sub(image.Pt(w, h)).Div(2))
	for i := range 6 {
		p := at.Add(image.Pt(i%2*space, i/2*space))
		paint.FillShape(gtx.Ops, c, clip.Ellipse(image.Rectangle{Min: p, Max: p.Add(image.Pt(dot, dot))}).Op(gtx.Ops))
	}
}

// infoPopover shows the plugin below the head's end. It takes no input,
// as CSS pointer-events: none.
func (t *tile) infoPopover(gtx layout.Context, th *theme.Theme, s pluginhost.PanelState, narrow bool) {
	top := gtx.Dp(36)
	if narrow {
		top = gtx.Dp(28)
	}
	top = max(top, t.menuEnd) // large text makes the head taller
	padX, padY := gtx.Dp(10), gtx.Dp(theme.Space8)
	lgtx := gtx
	lgtx.Constraints = layout.Constraints{Max: image.Pt(max(t.view.Dx()-2*padX, 0), gtx.Constraints.Max.Y)}
	text := recordLabel(lgtx, th, pluginInfo(s), theme.TextMin, th.Fg, theme.Mono)
	box := image.Rectangle{Max: text.dims.Size.Add(image.Pt(2*padX, 2*padY))}
	at := t.inView(image.Pt(gtx.Constraints.Max.X-gtx.Dp(theme.Space12)-box.Dx(), top), box.Size())
	t.infoBox = box.Add(at)
	defer clip.Rect(t.view).Push(gtx.Ops).Pop()
	defer op.Offset(at).Push(gtx.Ops).Pop()
	rr := gtx.Dp(theme.RadiusSmall)
	paint.FillShape(gtx.Ops, th.Inset, clip.UniformRRect(box, rr).Op(gtx.Ops))
	strokeRRect(gtx, box, rr, gtx.Dp(1), th.Border)
	text.at(gtx, image.Pt(padX, padY))
}

// menuPopover shows the menu below the head's end, over a backdrop that
// closes it on a click anywhere else.
func (t *tile) menuPopover(gtx layout.Context, th *theme.Theme, narrow bool) {
	far := image.Rectangle{Min: image.Pt(-1<<20, -1<<20), Max: image.Pt(1<<20, 1<<20)}
	backdrop := clip.Rect(far).Push(gtx.Ops)
	t.outside.Add(gtx.Ops)
	backdrop.Pop()
	modalLayer(gtx, far)

	if t.focus {
		t.focus = false
		gtx.Execute(key.FocusCmd{Tag: &t.items[0].Clickable})
	}
	pad := gtx.Dp(menuPad)
	igtx := gtx
	igtx.Constraints = layout.Constraints{Max: image.Pt(max(min(gtx.Dp(240), t.view.Dx()-2*pad), 0), gtx.Dp(400))}
	widest := 0
	for i := range t.items {
		t.items[i].Bare = true
		widest = max(widest, record(igtx, func(gtx layout.Context) layout.Dimensions {
			return t.items[i].Layout(gtx, th, menuItems[i].label)
		}).dims.Size.X)
	}
	igtx.Constraints.Min.X = widest
	var items []recorded
	height := 0
	for i := range t.items {
		r := record(igtx, func(gtx layout.Context) layout.Dimensions {
			return t.items[i].Layout(gtx, th, menuItems[i].label)
		})
		items = append(items, r)
		height += r.dims.Size.Y
	}
	box := image.Rectangle{Max: image.Pt(widest+2*pad, height+2*pad)}
	top := t.headSize.Y
	// Moved up if it would run past the visible area's bottom, so its
	// items stay reachable at the window's edge.
	at := t.inView(image.Pt(gtx.Constraints.Max.X-gtx.Dp(theme.Space8)-box.Dx(), top), box.Size())
	t.menuBox = box.Add(at)
	defer clip.Rect(t.view).Push(gtx.Ops).Pop()
	defer op.Offset(at).Push(gtx.Ops).Pop()
	rr := gtx.Dp(theme.RadiusSmall)
	paint.FillShape(gtx.Ops, th.Surface, clip.UniformRRect(box, rr).Op(gtx.Ops))
	strokeRRect(gtx, box, rr, gtx.Dp(1), th.Border)
	// The menu takes the clicks on it, so they do not reach the backdrop.
	card := clip.Rect(box).Push(gtx.Ops)
	t.inside.Add(gtx.Ops)
	card.Pop()
	y := pad
	for _, r := range items {
		r.at(gtx, image.Pt(pad, y))
		y += r.dims.Size.Y
	}
}

// inView is where a popover of size, meant to sit at at, stays inside
// the visible area: moved up and left past its bottom and right edges,
// then down and right past its top and left ones if it is larger.
func (t *tile) inView(at, size image.Point) image.Point {
	return image.Pt(
		max(min(at.X, t.view.Max.X-size.X), t.view.Min.X),
		max(min(at.Y, t.view.Max.Y-size.Y), t.view.Min.Y),
	)
}

// titleLabel is a tile head's title, in SemiBold, not the mockups'
// 550: Gio draws a weight it has no face for as Regular.
func titleLabel(th *theme.Theme, text string) material.LabelStyle {
	return material.LabelStyle{
		Text: text, TextSize: theme.TextSmall, Color: th.Fg,
		Font: font.Font{Typeface: theme.Body.Typeface, Weight: font.SemiBold}, MaxLines: 1, Shaper: th.Shaper,
	}
}

// bodySize is what a tile of size leaves the panel's view below a head
// headH tall: all but the padding at its sides and bottom.
func bodySize(gtx layout.Context, size image.Point, headH int) image.Point {
	pad := gtx.Dp(theme.Space16)
	return image.Pt(max(size.X-2*pad, 0), max(size.Y-headH-pad, 0))
}

// headHeight is the height of a tile head whose title and menu button
// are nameH and menuH tall.
func headHeight(gtx layout.Context, nameH, menuH int, narrow bool) int {
	h := unit.Dp(44)
	if narrow {
		h = 32
	}
	gap := gtx.Dp(theme.Space8)
	return max(gtx.Dp(h), nameH+gap, menuH+gap)
}

// minTile is the smallest tile that holds its head and, below it, a
// failed panel's Restart and Logs buttons side by side, or its open
// menu, at gtx's text size, and the height that holds the buttons one
// above the other, as a narrower tile has them. No column is narrower,
// if the window allows, and no row shorter, so all of them stay in
// reach. head is the head's height.
func minTile(gtx layout.Context, th *theme.Theme, narrow bool) (least image.Point, stacked, head int) {
	gtx.Constraints = layout.Constraints{Max: image.Pt(1<<20, 1<<20)}
	var restart, logs, menu Button
	menu.Icon, menu.Bare = true, true
	measure := func(b *Button, label string) image.Point {
		return record(gtx, func(gtx layout.Context) layout.Dimensions { return b.Layout(gtx, th, label) }).dims.Size
	}
	r, l, m := measure(&restart, "Restart"), measure(&logs, "Logs"), measure(&menu, "⋯")
	items := 2 * gtx.Dp(menuPad)
	for _, it := range menuItems {
		item := Button{Bare: true}
		items += measure(&item, it.label).Y
	}
	name := record(gtx, titleLabel(th, "Ag").Layout).dims.Size
	pad, space := gtx.Dp(theme.Space16), gtx.Dp(theme.Space8)
	head = headHeight(gtx, name.Y, m.Y, narrow)
	return image.Pt(2*pad+r.X+space+l.X, max(head+max(r.Y, l.Y)+pad, head+items)), max(head+r.Y+space+l.Y+pad, head+items), head
}

// maxMinBody is the most of a plugin's min_body the host reads, in dp,
// in each dimension.
const maxMinBody = 600

// minCells is the fewest columns and rows a panel spans for its tile to
// leave body, the plugin's min_body, to its view below a head headH
// tall, on a grid of columns colW wide and rows rowH tall, gap apart.
// Body is in dp at the default text size, so it grows with larger text,
// but not below its size in dp with smaller text, since the view's
// gaps and dials stay in dp. A dimension of body that is zero needs
// one cell.
func minCells(gtx layout.Context, body *tesserav1.BodySize, colW, rowH, gap, headH int) image.Point {
	pad := gtx.Dp(theme.Space16)
	need := func(dp uint32, around, cell int) int {
		if dp == 0 {
			return 1
		}
		// n cells span n*cell + (n-1)*gap px.
		dp = min(dp, maxMinBody)
		px := max(gtx.Sp(unit.Sp(dp)), gtx.Dp(unit.Dp(dp))) + around
		return max((px+gap+cell+gap-1)/max(cell+gap, 1), 1)
	}
	return image.Pt(need(body.GetWidth(), 2*pad, colW), need(body.GetHeight(), headH+pad, rowH))
}

// menuPad is the padding around the tile menu's items.
const menuPad unit.Dp = 6

// errorBody is a failed panel's body: what went wrong, when it restarts,
// and the Restart and Logs buttons.
func (t *tile) errorBody(gtx layout.Context, th *theme.Theme, s pluginhost.PanelState, narrow bool) {
	symbol := gtx.Dp(32)
	gap := gtx.Dp(15)
	copyGtx := gtx
	copyGtx.Constraints = layout.Constraints{Max: image.Pt(max(gtx.Constraints.Max.X-symbol-gap, 0), gtx.Constraints.Max.Y)}
	next, line := retryText(s, gtx.Now)
	if !next.IsZero() {
		gtx.Execute(op.InvalidateCmd{At: next})
	}
	detail := record(copyGtx, material.LabelStyle{
		Text: line, TextSize: theme.TextMin, Color: th.Muted, Font: theme.Mono,
		MaxLines: 2, Shaper: th.Shaper,
	}.Layout)
	restart := record(gtx, func(gtx layout.Context) layout.Dimensions { return t.restart.Layout(gtx, th, "Restart") })
	logs := record(gtx, func(gtx layout.Context) layout.Dimensions { return t.logs.Layout(gtx, th, "Logs") })

	// The buttons sit in a row beside the symbol, or below it if they do
	// not fit there, or one above the other if they do not fit in a row.
	space := gtx.Dp(theme.Space8)
	x, logsAt := symbol+gap, image.Pt(restart.dims.Size.X+space, 0)
	buttons := image.Pt(logsAt.X+logs.dims.Size.X, max(restart.dims.Size.Y, logs.dims.Size.Y))
	if narrow || x+buttons.X > gtx.Constraints.Max.X {
		x = 0
	}
	if buttons.X > gtx.Constraints.Max.X {
		logsAt = image.Pt(0, restart.dims.Size.Y+space)
		buttons = image.Pt(max(restart.dims.Size.X, logs.dims.Size.X), logsAt.Y+logs.dims.Size.Y)
	}

	// The buttons come first: in a short tile the message gives up lines,
	// then the text is cut off above the buttons, so they stay reachable.
	// The full message is in the Logs.
	buttonsH := buttons.Y
	lineGap, buttonGap := gtx.Dp(7), gtx.Dp(theme.Space12)
	room := gtx.Constraints.Max.Y - buttonsH - buttonGap
	var msg recorded
	for lines := 3; lines > 0; lines-- {
		msg = record(copyGtx, material.LabelStyle{
			Text: errorText(s), TextSize: theme.TextSmall, Color: th.Fg, Font: theme.Body,
			MaxLines: lines, Shaper: th.Shaper,
		}.Layout)
		if msg.dims.Size.Y+lineGap+detail.dims.Size.Y <= room {
			break
		}
	}
	y := max(symbol, msg.dims.Size.Y+lineGap+detail.dims.Size.Y) + buttonGap
	y = max(min(y, gtx.Constraints.Max.Y-buttonsH), 0)

	text := clip.Rect{Max: image.Pt(gtx.Constraints.Max.X, max(y-buttonGap, 0))}.Push(gtx.Ops)
	box := image.Rectangle{Max: image.Pt(symbol, symbol)}
	rr := gtx.Dp(6)
	strokeRRect(gtx, box, rr, gtx.Dp(1), th.Error)
	mark := recordLabel(gtx, th, "!", theme.TextBrand, th.Error, theme.Body)
	mark.at(gtx, box.Max.Sub(mark.dims.Size).Div(2))
	msg.at(gtx, image.Pt(symbol+gap, 0))
	detail.at(gtx, image.Pt(symbol+gap, msg.dims.Size.Y+lineGap))
	text.Pop()

	at := image.Pt(x, y)
	restart.at(gtx, at)
	logs.at(gtx, at.Add(logsAt))
	t.buttons = image.Rectangle{Min: at, Max: at.Add(buttons)}
}

// errorText says why the panel failed.
func errorText(s pluginhost.PanelState) string {
	switch {
	case s.Err != nil:
		return s.Err.Error()
	case s.ExitStatus != "":
		return "Plugin exited: " + s.ExitStatus
	}
	return "Plugin failed"
}

// retryText says what happens next to a failed panel, and when that
// text next changes, if it does.
func retryText(s pluginhost.PanelState, now time.Time) (time.Time, string) {
	switch s.State {
	case pluginhost.Restarting:
		left := s.RestartAt.Sub(now)
		secs := int(math.Ceil(left.Seconds()))
		if secs < 1 {
			return time.Time{}, fmt.Sprintf("Restarting — attempt %d/%d", s.Failures+1, s.MaxAttempts)
		}
		next := s.RestartAt.Add(-time.Duration(secs-1) * time.Second)
		return next, fmt.Sprintf("Restarting in %ds — attempt %d/%d", secs, s.Failures+1, s.MaxAttempts)
	case pluginhost.Crashed:
		if s.Failures >= s.MaxAttempts {
			return time.Time{}, fmt.Sprintf("Gave up after %d attempts", s.Failures)
		}
		return time.Time{}, "Not restarting: this needs a fix first"
	}
	return time.Time{}, "Stopping…"
}

// mix is a with weight w over b, as CSS color-mix, but in sRGB.
func mix(a, b color.NRGBA, w float64) color.NRGBA {
	ch := func(x, y uint8) uint8 { return uint8(math.Round(float64(x)*w + float64(y)*(1-w))) }
	return color.NRGBA{R: ch(a.R, b.R), G: ch(a.G, b.G), B: ch(a.B, b.B), A: ch(a.A, b.A)}
}
