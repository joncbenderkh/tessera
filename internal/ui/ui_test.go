// SPDX-License-Identifier: GPL-3.0-or-later

package ui

import (
	"errors"
	"fmt"
	"image"
	"strings"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/joncbenderkh/tessera/internal/pluginhost"
	"github.com/joncbenderkh/tessera/internal/ui/theme"
)

var testTheme = theme.New(true, theme.NewShaper(false))

func context(r *input.Router, size image.Point, now time.Time) layout.Context {
	return layout.Context{
		Ops:         new(op.Ops),
		Source:      r.Source(),
		Now:         now,
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(size),
	}
}

func TestStatusOf(t *testing.T) {
	states := func(ss ...pluginhost.State) []pluginhost.PanelState {
		out := make([]pluginhost.PanelState, len(ss))
		for i, s := range ss {
			out[i].State = s
		}
		return out
	}
	stopping := func(err error) []pluginhost.PanelState {
		return []pluginhost.PanelState{{State: pluginhost.Stopping, Err: err}}
	}
	for _, tt := range []struct {
		states []pluginhost.PanelState
		want   Status
	}{
		{nil, Status{"0 panels", ToneOk}},
		{states(pluginhost.Live), Status{"1 panel", ToneOk}},
		{states(pluginhost.Live, pluginhost.Starting), Status{"2 panels · 1 starting", ToneWarn}},
		{states(pluginhost.Stale, pluginhost.Live), Status{"2 panels · 1 stale", ToneWarn}},
		{states(pluginhost.Starting, pluginhost.Crashed), Status{"2 panels · 1 starting · 1 error", ToneError}},
		{states(pluginhost.Restarting, pluginhost.Crashed), Status{"2 panels · 2 errors", ToneError}},
		{stopping(nil), Status{"1 panel · 1 starting", ToneWarn}},
		{[]pluginhost.PanelState{{State: pluginhost.Live, ViewErr: errors.New("view too deep")}}, Status{"1 panel · 1 stale", ToneWarn}},
		{stopping(errors.New("exited")), Status{"1 panel · 1 error", ToneError}},
	} {
		if got := StatusOf(tt.states); got != tt.want {
			t.Errorf("StatusOf(%v) = %+v, want %+v", tt.states, got, tt.want)
		}
	}
}

func TestFitHeader(t *testing.T) {
	for _, tt := range []struct {
		width            unit.Dp
		status, selector bool
	}{
		{1440, true, true},
		{1001, true, true},
		{1000, false, true},
		{561, false, true},
		{560, false, false},
		{320, false, false},
	} {
		f := fitHeader(tt.width)
		if f.status != tt.status || f.selector != tt.selector {
			t.Errorf("at %v dp: status %t, selector %t; want %t, %t", tt.width, f.status, f.selector, tt.status, tt.selector)
		}
	}
}

func TestHeaderLayout(t *testing.T) {
	var r input.Router
	for _, w := range []int{1440, 900, 520, 200} {
		var h Header
		gtx := context(&r, image.Pt(w, 900), time.Now())
		dims := h.Layout(gtx, testTheme, Status{Text: "3 panels"})
		if want := image.Pt(w, int(HeaderHeight)); dims.Size != want {
			t.Errorf("at %d: size %v, want %v", w, dims.Size, want)
		}
	}
}

func TestHeaderThemeToggle(t *testing.T) {
	var r input.Router
	light := theme.New(false, theme.NewShaper(false))
	for _, tt := range []struct {
		name     string
		th       *theme.Theme
		next     string
		nextDark bool
		desc     string
		halfDisc bool
	}{
		{"built-in dark", testTheme, "", false, "Switch to light theme", false},
		{"built-in light", light, "", false, "Switch to dark theme", true},
		{"to a light custom theme", testTheme, "paper", false, "Switch to paper theme", false},
		{"to a dark custom theme", light, "dusk", true, "Switch to dusk theme", true},
		{"from a custom theme to dark", light, "dark", true, "Switch to dark theme", true},
	} {
		h := Header{NextTheme: tt.next, NextDark: tt.nextDark}
		h.Layout(context(&r, image.Pt(1440, 900), time.Now()), tt.th, Status{})
		if h.Theme.Description != tt.desc || (h.Theme.Draw != nil) != tt.halfDisc {
			t.Errorf("%s: %q, half disc %t; want %q, %t", tt.name, h.Theme.Description, h.Theme.Draw != nil, tt.desc, tt.halfDisc)
		}
	}
}

func TestHeaderThemeTip(t *testing.T) {
	var r input.Router
	h := Header{NextTheme: "paper"}
	size := image.Pt(1440, 900)
	frame := func() {
		gtx := context(&r, size, time.Now())
		h.Layout(gtx, testTheme, Status{})
		h.LayoutTip(gtx, testTheme)
		r.Frame(gtx.Ops)
	}
	frame()
	if !h.tipAt.Empty() {
		t.Fatalf("a tip at %v with no pointer over the toggle", h.tipAt)
	}
	c := h.themeAt.Min.Add(h.themeAt.Size().Div(2))
	r.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(float32(c.X), float32(c.Y))})
	frame()
	if h.tipAt.Empty() || h.tipAt.Max.X != h.themeAt.Max.X || h.tipAt.Min.Y <= h.themeAt.Max.Y || h.tipAt.Min.X < 0 {
		t.Fatalf("tip at %v, want it below the toggle at %v, their ends lined up", h.tipAt, h.themeAt)
	}
	if h.Theme.Description != "Switch to paper theme" {
		t.Errorf("the tip says %q", h.Theme.Description)
	}
	// It goes after TipFor.
	late := context(&r, size, time.Now().Add(TipFor))
	h.Layout(late, testTheme, Status{})
	h.LayoutTip(late, testTheme)
	r.Frame(late.Ops)
	if !h.tipAt.Empty() {
		t.Errorf("a tip at %v after TipFor", h.tipAt)
	}
	// A click that changes the next theme puts it up again.
	h.NextTheme = "dusk"
	h.Layout(late, testTheme, Status{})
	h.LayoutTip(late, testTheme)
	if h.tipAt.Empty() || h.Theme.Description != "Switch to dusk theme" {
		t.Errorf("tip at %v saying %q, want it back for dusk", h.tipAt, h.Theme.Description)
	}
	r.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(10, 400)})
	frame()
	if !h.tipAt.Empty() {
		t.Errorf("a tip at %v once the pointer left the toggle", h.tipAt)
	}

	// Under a dialog, the header is disabled and hears no pointer, not
	// even leaving: the tip stays down once the dialog closes.
	r.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(float32(c.X), float32(c.Y))})
	frame()
	if h.tipAt.Empty() {
		t.Fatal("no tip back over the toggle")
	}
	disabled := func() {
		gtx := context(&r, size, time.Now()).Disabled()
		h.Layout(gtx, testTheme, Status{})
		h.LayoutTip(gtx, testTheme)
		r.Frame(gtx.Ops)
	}
	disabled()
	if !h.tipAt.Empty() {
		t.Errorf("a tip at %v under a dialog", h.tipAt)
	}
	r.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(10, 400)})
	disabled()
	frame()
	frame()
	if !h.tipAt.Empty() {
		t.Errorf("a tip at %v after the dialog closed, the pointer elsewhere", h.tipAt)
	}

	// With the pointer still on the toggle after a dialog, a click on it
	// shows it is there: the tip comes back for the next theme.
	at := f32.Pt(float32(c.X), float32(c.Y))
	r.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: at})
	frame()
	disabled()
	frame()
	if !h.tipAt.Empty() {
		t.Fatalf("a tip at %v right after the dialog closed", h.tipAt)
	}
	r.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: at})
	frame()
	r.Queue(pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: at})
	h.NextTheme = "paper"
	frame()
	if h.tipAt.Empty() {
		t.Errorf("no tip for %q after a click on the toggle", h.Theme.Description)
	}
}

func TestButtonFitsLargeText(t *testing.T) {
	var r input.Router
	gtx := context(&r, image.Pt(400, 400), time.Now())
	gtx.Metric.PxPerSp = 3
	gtx.Constraints.Min = image.Point{}
	b := Button{Icon: true}
	dims := b.Layout(gtx, testTheme, "☼")
	if glyph := gtx.Sp(theme.TextIcon); dims.Size.Y < glyph || dims.Size.X < glyph {
		t.Fatalf("button %v is smaller than its %d px glyph", dims.Size, glyph)
	}
}

func TestHeaderButtonsClick(t *testing.T) {
	size := image.Pt(1440, 900)
	for _, tt := range []struct {
		name   string
		button func(*Header) *Button
	}{
		{"theme", func(h *Header) *Button { return &h.Theme }},
		{"edit", func(h *Header) *Button { return &h.Edit }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var r input.Router
			var h Header
			gtx := context(&r, size, time.Now())
			h.Layout(gtx, testTheme, Status{Text: "3 panels"})
			r.Frame(gtx.Ops)
			// The theme button ends 28 dp from the right edge; Edit
			// ends 14 dp before it.
			x := float32(size.X - 28 - 16)
			if tt.name == "edit" {
				x = float32(size.X - 28 - 32 - 14 - 10)
			}
			p := f32.Pt(x, float32(HeaderHeight)/2)
			r.Queue(
				pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: p},
				pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: p},
			)
			if !tt.button(&h).Clicked(context(&r, size, time.Now())) {
				t.Fatal("a click on the button was not seen")
			}
		})
	}
}

func TestHeaderFitsLargeText(t *testing.T) {
	var r input.Router
	for _, scale := range []float32{1, 1.5, 2, 3} {
		for _, w := range []int{360, 560, 1000, 1440} {
			var h Header
			gtx := context(&r, image.Pt(w, 900), time.Now())
			gtx.Metric.PxPerSp = scale
			dims := h.Layout(gtx, testTheme, Status{Text: "10 panels · 1 starting · 1 error"})
			for i, a := range h.placed {
				if !a.In(image.Rectangle{Max: dims.Size}) {
					t.Errorf("text ×%v, %d dp: item %d at %v is outside the %v header", scale, w, i, a, dims.Size)
				}
				for _, b := range h.placed[i+1:] {
					if a.Overlaps(b) {
						t.Errorf("text ×%v, %d dp: items %v and %v overlap", scale, w, a, b)
					}
				}
			}
			if len(h.placed) < 3 {
				t.Errorf("text ×%v, %d dp: only %d items placed, want the brand, Edit, and theme", scale, w, len(h.placed))
			}
		}
	}
}

func TestToaster(t *testing.T) {
	var r input.Router
	t0 := time.Now()
	frame := func(tt *Toaster, at time.Duration) string {
		tt.Layout(context(&r, image.Pt(800, 600), t0.Add(at)), testTheme)
		return tt.Text()
	}
	var toast Toaster
	if got := frame(&toast, 0); got != "" {
		t.Fatalf("an unused toaster shows %q", got)
	}
	toast.Show("one")
	if got := frame(&toast, time.Second); got != "one" {
		t.Fatalf("shows %q, want one", got)
	}
	if got := frame(&toast, time.Second+ToastFor-time.Millisecond); got != "one" {
		t.Fatalf("gone early: %q", got)
	}
	if got := frame(&toast, time.Second+ToastFor); got != "" {
		t.Fatalf("still showing %q after %v", got, ToastFor)
	}

	// A message waits for the one showing; one already waiting is not
	// queued twice, but the one showing can come again.
	toast.Show("two")
	frame(&toast, 10*time.Second)
	toast.Show("three")
	toast.Show("two")
	toast.Show("three")
	if got := frame(&toast, 11*time.Second); got != "two" {
		t.Fatalf("shows %q, want two until its time is up", got)
	}
	if got := frame(&toast, 10*time.Second+ToastFor); got != "three" {
		t.Fatalf("shows %q, want three after two", got)
	}
	// Its clock starts when it is first drawn.
	if got := frame(&toast, 10*time.Second+2*ToastFor-time.Millisecond); got != "three" {
		t.Fatalf("three went early: %q", got)
	}
	if got := frame(&toast, 10*time.Second+2*ToastFor); got != "two" {
		t.Fatalf("shows %q, want two again", got)
	}
	if got := frame(&toast, 10*time.Second+3*ToastFor); got != "" {
		t.Fatalf("still showing %q, though nothing waits", got)
	}
}

func TestToasterKinds(t *testing.T) {
	var r input.Router
	t0 := time.Now()
	frame := func(tt *Toaster, at time.Duration) string {
		tt.Layout(context(&r, image.Pt(800, 600), t0.Add(at)), testTheme)
		return tt.Text()
	}
	var toast Toaster
	toast.Put("reload", "bad 1")
	if got := frame(&toast, 0); got != "bad 1" {
		t.Fatalf("shows %q, want bad 1", got)
	}
	// One of a kind showing is replaced, with a new clock; one waiting
	// is replaced in its place.
	toast.Show("other")
	toast.Put("reload", "bad 2")
	if got := frame(&toast, time.Second); got != "bad 2" {
		t.Fatalf("shows %q, want bad 2 in place of bad 1", got)
	}
	if got := frame(&toast, time.Second+ToastFor-time.Millisecond); got != "bad 2" {
		t.Fatalf("bad 2 went with bad 1's clock: %q", got)
	}
	if got := frame(&toast, time.Second+ToastFor); got != "other" {
		t.Fatalf("shows %q, want other", got)
	}
	toast.Put("reload", "bad 3")
	toast.Put("reload", "bad 4")
	toast.Drop("reload")
	if got := frame(&toast, time.Second+2*ToastFor); got != "" {
		t.Fatalf("shows %q after Drop", got)
	}
	toast.Put("reload", "bad 5")
	frame(&toast, 10*time.Second)
	toast.Drop("reload")
	if got := frame(&toast, 10*time.Second+time.Millisecond); got != "" {
		t.Fatalf("shows %q after dropping the one showing", got)
	}
}

func TestDialogCloses(t *testing.T) {
	size := image.Pt(800, 600)
	click := func(p f32.Point) []event.Event {
		return []event.Event{
			pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: p},
			pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: p},
		}
	}
	for _, tt := range []struct {
		name   string
		events []event.Event
		open   bool
	}{
		{"escape", []event.Event{key.Event{Name: key.NameEscape, State: key.Press}}, false},
		{"click outside", click(f32.Pt(5, 5)), false},
		{"click inside", click(f32.Pt(400, 300)), true},
		{"other key", []event.Event{key.Event{Name: "A", State: key.Press}}, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var r input.Router
			var d Dialog
			d.Open("Plugin details", "clock@1.2.0", "line one\nline two")
			gtx := context(&r, size, time.Now())
			d.Layout(gtx, testTheme)
			r.Frame(gtx.Ops)
			for _, e := range tt.events {
				r.Queue(e)
			}
			gtx = context(&r, size, time.Now())
			d.Layout(gtx, testTheme)
			if d.IsOpen() != tt.open {
				t.Fatalf("open %t, want %t", d.IsOpen(), tt.open)
			}
		})
	}
}

func TestDialogOpensLongBodyAtTheEnd(t *testing.T) {
	var r input.Router
	lines := make([]string, 500)
	for i := range lines {
		lines[i] = fmt.Sprintf("line %d", i)
	}
	var d Dialog
	d.Open("Logs", "", strings.Join(lines, "\n"))
	d.Layout(context(&r, image.Pt(800, 600), time.Now()), testTheme)
	if pos := d.list.Position; pos.BeforeEnd || pos.First < 400 {
		t.Fatalf("list at %+v, want the last lines in view", pos)
	}
}

func TestDialogKeepsCloseInView(t *testing.T) {
	var r input.Router
	size := image.Pt(360, 240)
	long := strings.Repeat("a long heading that wraps ", 40)
	var d Dialog
	d.Open(long, long, strings.Repeat("line\n", 50))
	for _, scale := range []float32{1, 2, 3} {
		// Close sits at the card's bottom right, 24 dp in from its edges.
		inner := context(&r, image.Pt(size.X*9/10-48, size.Y*9/10-48), time.Now())
		inner.Metric.PxPerSp = scale
		if h := d.content(inner, testTheme).Size.Y; h > inner.Constraints.Max.Y {
			t.Errorf("text ×%v: content is %d px tall in %d px", scale, h, inner.Constraints.Max.Y)
		}
	}
}

func TestDialogFitsShortBody(t *testing.T) {
	var r input.Router
	gtx := context(&r, image.Pt(800, 600), time.Now())
	var d Dialog
	d.Open("Logs", "", "")
	empty := d.content(gtx, testTheme).Size.Y
	d.Open("Logs", "", "a\nb")
	short := d.content(gtx, testTheme).Size.Y
	if short-empty > 100 {
		t.Fatalf("a two-line body adds %d px, want it sized to its lines", short-empty)
	}
}

// With more than one layout, the selector is a menu of them.
func TestHeaderLayoutMenu(t *testing.T) {
	var r input.Router
	h := Header{Layouts: []string{"Default", "Focus"}, Shown: "Default"}
	frame := func(events ...event.Event) {
		for _, e := range events {
			r.Queue(e)
		}
		gtx := context(&r, image.Pt(1440, 900), time.Now())
		h.Layout(gtx, testTheme, Status{})
		r.Frame(gtx.Ops)
	}
	frame()
	sel := h.placed[1]
	frame(click(sel.Min.Add(sel.Size().Div(2)))...)
	frame()
	if !h.MenuShown() || h.layouts.box.Empty() {
		t.Fatal("the selector did not open its menu")
	}
	if h.layouts.box.Min.X != sel.Min.X {
		t.Errorf("menu at x %d, want lined up with the selector at %d", h.layouts.box.Min.X, sel.Min.X)
	}
	frame(click(h.layouts.box.Min.Add(image.Pt(20, 6+32+16)))...)
	if name, ok := h.LayoutChosen(); !ok || name != "Focus" {
		t.Errorf("LayoutChosen = %q, %t, want Focus", name, ok)
	}
	frame()
	if _, ok := h.LayoutChosen(); ok || h.MenuShown() {
		t.Error("the choice or the menu stayed")
	}

	// With one layout, the selector names it and opens nothing.
	h = Header{Layouts: []string{"Home"}, Shown: "Home"}
	frame()
	frame(click(h.placed[1].Min.Add(image.Pt(5, 5)))...)
	frame()
	if h.MenuShown() {
		t.Error("a menu opened with one layout")
	}
}

// In a narrow window the selector stays, with more than one layout,
// its name cut short once the rest has given way.
func TestHeaderLayoutMenuNarrow(t *testing.T) {
	var r input.Router
	long := "A layout with a rather long name, 40 ch"
	for _, w := range []int{1440, 520, 300} {
		h := Header{Layouts: []string{long, "Focus"}, Shown: long}
		gtx := context(&r, image.Pt(w, 900), time.Now())
		h.Layout(gtx, testTheme, Status{Text: "3 panels"})
		if len(h.placed) < 2 || h.placed[1].Max.X > h.themeAt.Min.X {
			t.Errorf("at %d: no selector, or one over the end's items: %v", w, h.placed)
		}
		r.Frame(gtx.Ops)
	}
	// With one layout, a narrow window drops it, as before.
	h := Header{Layouts: []string{"Home"}, Shown: "Home"}
	h.Layout(context(&r, image.Pt(520, 900), time.Now()), testTheme, Status{})
	if len(h.placed) != 4 {
		t.Errorf("at 520 with one layout: %d items, want the selector dropped", len(h.placed))
	}
}

// A layout chosen with the keyboard leaves the focus on the selector.
func TestHeaderLayoutMenuKeys(t *testing.T) {
	var r input.Router
	h := Header{Layouts: []string{"Default", "Focus"}, Shown: "Focus"}
	frame := func(events ...event.Event) {
		for _, e := range events {
			r.Queue(e)
		}
		gtx := context(&r, image.Pt(1440, 900), time.Now())
		h.Layout(gtx, testTheme, Status{})
		r.Frame(gtx.Ops)
	}
	frame()
	r.Source().Execute(key.FocusCmd{Tag: &h.layouts.button.Clickable})
	frame(pressKey(key.NameReturn)...)
	frame()
	if !h.MenuShown() {
		t.Fatal("Return did not open the menu")
	}
	frame(pressKey(key.NameReturn)...)
	if name, ok := h.LayoutChosen(); !ok || name != "Default" {
		t.Fatalf("LayoutChosen = %q, %t, want Default", name, ok)
	}
	frame()
	if !r.Source().Focused(&h.layouts.button.Clickable) {
		t.Error("the focus left the selector")
	}
}

// A name cut short keeps a character's marks with it.
func TestCutName(t *testing.T) {
	for _, tc := range []struct {
		name string
		n    int
		want string
	}{
		{"Workspace", -1, "Workspace"},
		{"Workspace", 4, "Work…"},
		{"Work", 4, "Work"},
		{"e\u0301e\u0301e\u0301", 3, "e\u0301…"},   // not between e and its acute
		{"ab\U0001F469\u200d\U0001F4BB", 3, "ab…"}, // not in a joined emoji
		{"ab\U0001F469\u200d\U0001F4BB", 4, "ab…"},
		{"ab\U0001F44D\U0001F3FDc", 3, "ab…"}, // not between a thumb and its skin tone
		{"ab\U0001F1E9\U0001F1EAc", 3, "ab…"}, // not inside a flag
		{"ab\U0001F1E9\U0001F1EAc", 4, "ab\U0001F1E9\U0001F1EA…"},
	} {
		if got := cutName(tc.name, tc.n); got != tc.want {
			t.Errorf("cutName(%q, %d) = %q, want %q", tc.name, tc.n, got, tc.want)
		}
	}
}
