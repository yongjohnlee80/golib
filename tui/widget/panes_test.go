package widget_test

// Panes: the arrangement, the borders, what is shown without room, and where the focus goes.

import (
	"errors"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/yongjohnlee80/golib/errs"
	"github.com/yongjohnlee80/golib/tui"
	"github.com/yongjohnlee80/golib/tui/widget/core"
)

// threePanes are panes a, b and c, each four cells by one at least.
func threePanes(opts ...core.PanesOption) (*core.Panes, map[string]*pane) {
	by, ps := map[string]*pane{}, []core.Pane{}
	for _, k := range []string{"a", "b", "c"} {
		by[k] = &pane{fill: k}
		ps = append(ps, core.Pane{Key: k, Content: by[k], Min: tui.Size{W: 4, H: 1}})
	}
	return core.NewPanes(ps, opts...), by
}

// cols is an arrangement: each column's panes, all shares equal.
func cols(columns ...string) core.Arrangement {
	var a core.Arrangement
	for _, c := range columns {
		col := core.PaneColumn{Share: 1}
		for _, k := range strings.Split(c, "") {
			col.Rows = append(col.Rows, core.PaneRow{Key: k, Share: 1})
		}
		a = append(a, col)
	}
	return a
}

// TestPanesShowTheirArrangement: one pane fills them; two columns share the width, and a column's panes its
// height, a border between each; a pane that is left out is off the screen.
func TestPanesShowTheirArrangement(t *testing.T) {
	p, _ := threePanes()
	sh := newShell(p)
	h := startApp(t, sh, 21, 5)
	rows := func() string {
		h.barrier(sh)
		out := make([]string, 5)
		for y := range out {
			out[y] = h.row(y)
		}
		return strings.Join(out, "\n")
	}
	a := strings.Repeat("a", 21)
	if got, want := rows(), strings.Join([]string{a, a, a, a, a}, "\n"); got != want {
		t.Fatalf("at first:\n%s\nwant a alone", got)
	}
	arrange := func(ar core.Arrangement) {
		t.Helper()
		var err error
		h.onLoop(func() { err = p.Arrange(ar) })
		if err != nil {
			t.Fatal(err)
		}
	}
	arrange(cols("a", "bc"))
	a, b, c, line := strings.Repeat("a", 10), strings.Repeat("b", 10), strings.Repeat("c", 10), strings.Repeat("─", 10)
	if got, want := rows(), strings.Join([]string{a + "│" + b, a + "│" + b, a + "│" + line, a + "│" + c, a + "│" + c}, "\n"); got != want {
		t.Fatalf("a beside b over c:\n%s\nwant\n%s", got, want)
	}
	arrange(cols("c", "a"))
	if got, want := firstRow(rows()), c+"│"+a; got != want {
		t.Fatalf("c beside a: %q, want %q", got, want)
	}
	h.onLoop(func() { p.SetLines(false) })
	if got, want := firstRow(rows()), c+" "+a; got != want {
		t.Fatalf("without lines: %q, want %q", got, want)
	}
}

// firstRow is the first line of s.
func firstRow(s string) string { return strings.SplitN(s, "\n", 2)[0] }

// TestPanesKeepAPaneThatMoves: a pane arranged between two others, out, and back is the same component,
// mounted once: what it holds stays.
func TestPanesKeepAPaneThatMoves(t *testing.T) {
	in := core.NewTextInput()
	p := core.NewPanes([]core.Pane{{Key: "a", Content: &pane{fill: "a"}}, {Key: "b", Content: in}, {Key: "c", Content: &pane{fill: "c"}}})
	sh := newShell(p)
	h := startApp(t, sh, 41, 5)
	h.onLoop(func() { _ = p.Arrange(cols("a", "b")) })
	h.barrier(sh)
	h.onLoop(func() { in.SetValue("kept") })
	for _, ar := range []core.Arrangement{cols("a", "c"), cols("b", "c", "a"), cols("cb")} {
		h.onLoop(func() { _ = p.Arrange(ar) })
		h.barrier(sh)
	}
	h.wantContains("kept")
}

// TestPanesRefuseWhatIsNoArrangement: an unknown pane, one that stands twice, a column without a pane, a
// share that is no positive number: an error, and what is shown stays.
func TestPanesRefuseWhatIsNoArrangement(t *testing.T) {
	p, _ := threePanes()
	if err := p.Arrange(cols("a", "b")); err != nil {
		t.Fatal(err)
	}
	zero := cols("a", "b")
	zero[1].Share = 0
	row := cols("ab")
	row[0].Rows[0].Share = -1
	for name, a := range map[string]core.Arrangement{"nothing": nil, "an unknown pane": cols("x"), "one twice": cols("a", "ba"), "an empty column": {{Share: 1}}, "no share": zero, "a negative share": row} {
		if err := p.Arrange(a); !errors.Is(err, core.ErrInvalidArrangement) || !errors.Is(err, errs.ErrInvalidArgument) {
			t.Errorf("%s: %v, want ErrInvalidArrangement", name, err)
		}
	}
	if got := p.Arrangement().Keys(); !slices.Equal(got, []string{"a", "b"}) {
		t.Errorf("after the refusals %v is arranged, want a and b", got)
	}
}

// TestPanesWithoutRoomShowTheCurrentOneAlone: an arrangement wider than the room is kept, the current pane
// alone on the screen, until there is room; Fits says so before.
func TestPanesWithoutRoomShowTheCurrentOneAlone(t *testing.T) {
	p, _ := threePanes()
	sh := newShell(p)
	h := startApp(t, sh, 14, 3)
	h.barrier(sh)
	h.onLoop(func() { _ = p.Arrange(cols("a", "b", "c")) }) // 4+1+4+1+4: just fits
	h.barrier(sh)
	if got := h.row(0); got != "aaaa│bbbb│cccc" {
		t.Fatalf("three of four cells in fourteen: %q", got)
	}
	h.onLoop(func() { p.SetCurrent("b") })
	h.tb.InjectResize(13, 3)
	h.waitFor("b alone", func() bool { return h.row(0) == strings.Repeat("b", 13) })
	var fits3, fits2, alone bool
	h.onLoop(func() { fits3, fits2, alone = p.Fits(cols("a", "b", "c")), p.Fits(cols("a", "b")), p.Alone() })
	if fits3 || !fits2 || !alone {
		t.Errorf("in thirteen cells: three fit %v, two fit %v, alone %v; want false, true, true", fits3, fits2, alone)
	}
	h.onLoop(func() { p.SetCurrent("c") })
	h.waitFor("c alone", func() bool { return h.row(0) == strings.Repeat("c", 13) })
	h.tb.InjectResize(14, 3)
	h.waitFor("the three again", func() bool { return h.row(0) == "aaaa│bbbb│cccc" })
}

// TestPanesBordersMoveWithThePointer: a border follows a drag as far as the least sizes allow, moving its
// two sides alone; the release tells the new arrangement once, and Escape puts the old one back untold.
func TestPanesBordersMoveWithThePointer(t *testing.T) {
	p, _ := threePanes()
	var told []core.Arrangement
	p.SetOnResized(func(a core.Arrangement) { told = append(told, a) })
	sh := newShell(p)
	h := startApp(t, sh, 32, 5) // 10 cells a column
	h.onLoop(func() { _ = p.Arrange(cols("a", "b", "c")) })
	h.barrier(sh)
	events := record[core.PanesResizedEvent](h)
	press := func(x, y int) tui.Event {
		return tui.MouseEvent{Kind: tui.MousePress, Button: tui.MouseLeft, X: x, Y: y}
	}
	move := func(x, y int) tui.Event { return tui.MouseEvent{Kind: tui.MouseMotion, X: x, Y: y} }
	release := func(x, y int) tui.Event {
		return tui.MouseEvent{Kind: tui.MouseRelease, Button: tui.MouseLeft, X: x, Y: y}
	}
	wide := func(a, b, c int) string {
		return strings.Repeat("a", a) + "│" + strings.Repeat("b", b) + "│" + strings.Repeat("c", c)
	}
	h.inject(press(10, 1), move(7, 1), move(1, 4), release(1, 4)) // past a's least
	h.waitFor("a at its least, c where it was", func() bool { return h.row(0) == wide(4, 16, 10) })
	var n int
	h.onLoop(func() { n = len(told) })
	if n != 1 || events.count() != 1 {
		t.Errorf("one drag was told %d times, and published %d times; want once each", n, events.count())
	}
	h.inject(press(21, 1), move(25, 1))
	h.waitFor("the other border dragged", func() bool { return h.row(0) == wide(4, 20, 6) })
	h.inject(tui.KeyEvent{Kind: tui.KeyPress, Code: tui.KeyEscape}, release(25, 1))
	h.waitFor("Escape: as it was", func() bool { return h.row(0) == wide(4, 16, 10) })
	h.onLoop(func() { n = len(told) })
	if n != 1 {
		t.Errorf("a cancelled drag was told: %d in all", n)
	}
	// a border between two rows
	h.onLoop(func() { _ = p.Arrange(cols("a", "bc")) })
	h.barrier(sh)
	h.inject(press(20, 2), move(20, 1), release(20, 1))
	h.waitFor("b one row", func() bool { return strings.Contains(h.row(1), "─") && strings.Contains(h.row(2), "c") })
}

// TestPanesWithoutRoomUnderADrag: a window that becomes too small while a border is held shows one pane, and
// the pointer moves nothing; with the room back the arrangement is as it was.
func TestPanesWithoutRoomUnderADrag(t *testing.T) {
	p, _ := threePanes()
	sh := newShell(p)
	h := startApp(t, sh, 21, 3)
	h.onLoop(func() { _ = p.Arrange(cols("a", "b")) })
	h.barrier(sh)
	h.inject(tui.MouseEvent{Kind: tui.MousePress, Button: tui.MouseLeft, X: 10, Y: 1})
	h.barrier(sh)
	h.tb.InjectResize(6, 3)
	h.waitFor("a alone", func() bool { return h.row(0) == "aaaaaa" })
	h.inject(tui.MouseEvent{Kind: tui.MouseMotion, X: 3, Y: 1}, tui.MouseEvent{Kind: tui.MouseRelease, Button: tui.MouseLeft, X: 3, Y: 1})
	h.barrier(sh)
	h.tb.InjectResize(21, 3)
	h.waitFor("the two as they were", func() bool { return h.row(0) == strings.Repeat("a", 10)+"│"+strings.Repeat("b", 10) })
}

// TestADragThatEndsOtherwise: what the borders were dragged to is told when the runtime takes the pointer back,
// and when the least sizes change under the drag; not when another arrangement replaces it, whose own shares
// stand. Nothing is ever shared out below a cell.
func TestADragThatEndsOtherwise(t *testing.T) {
	p, _ := threePanes()
	var told []core.Arrangement
	p.SetOnResized(func(a core.Arrangement) { told = append(told, a) })
	sh := newShell(p)
	h := startApp(t, sh, 32, 5) // 10 cells a column
	h.onLoop(func() { _ = p.Arrange(cols("a", "b", "c")) })
	h.barrier(sh)
	drag := func() {
		h.inject(tui.MouseEvent{Kind: tui.MousePress, Button: tui.MouseLeft, X: 10, Y: 1}, tui.MouseEvent{Kind: tui.MouseMotion, X: 7, Y: 1})
		h.waitFor("the border dragged", func() bool { return strings.Index(h.row(0), "│") == 7 })
	}
	state := func() (n int, a core.Arrangement) {
		h.barrier(sh)
		h.onLoop(func() { n, a = len(told), p.Arrangement() })
		return n, a
	}
	back := func() { h.onLoop(func() { _ = p.Arrange(cols("a", "b", "c")) }); h.barrier(sh) }

	drag()
	h.onLoop(func() { _ = p.Arrange(cols("a", "b")) })
	if n, a := state(); n != 0 || a[0].Share != 1 || len(a) != 2 {
		t.Errorf("another arrangement under a drag: told %d times, and %+v stands", n, a)
	}
	back()
	drag()
	h.inject(tui.FocusEvent{Terminal: true}) // the window loses the keyboard: the pointer is taken back
	if n, a := state(); n != 1 || a[0].Share != 7 {
		t.Errorf("the pointer taken back: told %d times, and %+v stands", n, a)
	}
	h.inject(tui.FocusEvent{Terminal: true, Gained: true})
	back()
	drag()
	h.onLoop(func() {
		p.SetMinimumWidth(9)
		p.HandleAction(tui.ActionInvocation{Action: core.ResizeUpdateAction{At: tui.Point{X: 1, Y: 1}}})
	})
	if n, a := state(); n != 2 || a[0].Share != 7 {
		t.Errorf("the least sizes changed: told %d times, and %+v stands", n, a)
	}
	for _, c := range cellsOf3(h) {
		if c < 9 {
			t.Errorf("a column has %d cells, under its least", c)
		}
	}
	h.onLoop(func() {
		huge := cols("a", "b", "c")
		for i := range huge {
			huge[i].Share = math.MaxFloat64
		}
		_ = p.Arrange(huge)
	})
	h.barrier(sh)
	if got := cellsOf3(h); got != [3]int{10, 10, 10} {
		t.Errorf("three equal shares as large as a number can be: %v cells", got)
	}
}

// cellsOf3 is how many cells of the first row panes a, b and c have.
func cellsOf3(h *harness) [3]int {
	r := h.row(0)
	return [3]int{strings.Count(r, "a"), strings.Count(r, "b"), strings.Count(r, "c")}
}

// TestPanesKeepTheFocusInASmallWindow: a window too small for the arrangement leaves the focus in the pane that
// it still shows, not in the first thing beside the panes that takes it.
func TestPanesKeepTheFocusInASmallWindow(t *testing.T) {
	side, a, b := core.NewTextInput(), core.NewTextInput(), core.NewTextInput()
	p := core.NewPanes([]core.Pane{{Key: "a", Content: a, Min: tui.Size{W: 15, H: 1}}, {Key: "b", Content: b, Min: tui.Size{W: 15, H: 1}}})
	col := tui.NewFlex(tui.Vertical)
	col.Add(side)
	col.AddWeighted(p, 1)
	sh := newShell(col)
	h := startApp(t, sh, 41, 4)
	h.onLoop(func() { _ = p.Arrange(cols("a", "b")) }) // a is the current one
	h.barrier(sh)
	h.inject(tab(), tab(), tab())
	h.inject(typeString("in b")...)
	h.barrier(sh)
	h.tb.InjectResize(20, 4)
	h.waitFor("a alone", func() bool { var alone bool; h.onLoop(func() { alone = p.Alone() }); return alone })
	h.barrier(sh)
	h.inject(typeString("in a")...)
	h.barrier(sh)
	var sv, av, bv string
	h.onLoop(func() { sv, av, bv = side.Value(), a.Value(), b.Value() })
	if sv != "" || av != "in a" || bv != "in b" {
		t.Errorf("beside the panes %q, a %q, b %q; want the keys in a", sv, av, bv)
	}
}

// TestPanesTakeTheFocusFromAPaneThatGoes: the focus in a pane that an arrangement leaves out goes to the
// current pane; in one that stays, it stays.
func TestPanesTakeTheFocusFromAPaneThatGoes(t *testing.T) {
	a, b := core.NewTextInput(), core.NewTextInput()
	p := core.NewPanes([]core.Pane{{Key: "a", Content: a}, {Key: "b", Content: b}})
	sh := newShell(p)
	h := startApp(t, sh, 41, 3)
	h.onLoop(func() { _ = p.Arrange(cols("a", "b")) })
	h.barrier(sh)
	h.inject(tab(), tab())
	h.inject(typeString("in b")...)
	h.barrier(sh)
	h.onLoop(func() { _ = p.Arrange(cols("b", "a")) })
	h.barrier(sh)
	h.inject(typeString("!")...)
	h.barrier(sh)
	h.onLoop(func() { _ = p.Arrange(cols("a")) })
	h.barrier(sh)
	h.inject(typeString("in a")...)
	h.barrier(sh)
	var av, bv string
	h.onLoop(func() { av, bv = a.Value(), b.Value() })
	if av != "in a" || bv != "in b!" {
		t.Errorf("a holds %q and b %q, want \"in a\" and \"in b!\"", av, bv)
	}
}
