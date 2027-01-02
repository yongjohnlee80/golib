package tui

// Focus tests: Tab traversal with wrap and skips, trapping scopes, restore
// on scope unmount, repair on focused-node unmount.

import (
	"fmt"
	"slices"
	"testing"
)

// focusedID reads the loop-owned focus state safely.
func focusedID(h *harness) NodeID {
	var id NodeID
	h.onLoop(func() { id = h.app.focus.focused })
	return id
}

// TestTabTraversalWrapsAndSkips: Tab from the last
// focusable wraps to the first; AcceptsFocus()==false and zero-Rect nodes
// are skipped.
func TestTabTraversalWrapsAndSkips(t *testing.T) {
	t.Parallel()
	a := newFocusProbe("a", Size{W: 2, H: 1})
	b := newFocusProbe("b", Size{W: 2, H: 1})
	b.accepts.Store(false) // temporarily unfocusable: skipped
	c := newFocusProbe("c", Size{W: 2, H: 1})
	d := newFocusProbe("d", Size{}) // zero-Rect: not a tab stop
	root := NewFlex(Vertical)
	root.Add(a, b, c, d)
	h := startApp(t, root, 8, 8)

	h.inject(tabEv(false)) // nothing focused → first stop
	waitFor(t, "focus a", func() bool { return focusedID(h) == a.nodeID() })
	h.inject(tabEv(false)) // b skipped (AcceptsFocus false)
	waitFor(t, "focus c", func() bool { return focusedID(h) == c.nodeID() })
	h.inject(tabEv(false)) // d skipped (zero rect) → wraps to a
	waitFor(t, "wrap to a", func() bool { return focusedID(h) == a.nodeID() })
	h.inject(tabEv(true)) // Shift-Tab wraps backward to c
	waitFor(t, "shift-tab to c", func() bool { return focusedID(h) == c.nodeID() })
}

// TestFocusComponent: cross-node programmatic focus — a controller hands focus
// to another mounted component, not the calling node (RequestFocus is self).
func TestFocusComponent(t *testing.T) {
	t.Parallel()
	a := newFocusProbe("a", Size{W: 2, H: 1})
	b := newFocusProbe("b", Size{W: 2, H: 1})
	root := NewFlex(Vertical)
	root.Add(a, b)
	h := startApp(t, root, 8, 8)

	h.onLoop(func() { a.ctx.RequestFocus() })
	waitFor(t, "a focused", func() bool { return focusedID(h) == a.nodeID() })
	h.onLoop(func() { a.ctx.FocusComponent(b) }) // focus a different node
	waitFor(t, "b focused via FocusComponent", func() bool { return focusedID(h) == b.nodeID() })
}

// TestFocusEventsAndBubble: every move delivers Gained=false to the loser
// then Gained=true to the gainer, and FocusEvents bubble so ancestors can
// restyle.
func TestFocusEventsAndBubble(t *testing.T) {
	t.Parallel()
	a := newFocusProbe("a", Size{W: 2, H: 1})
	b := newFocusProbe("b", Size{W: 2, H: 1})
	seen := &callLog{}
	record := func(name string) func(*probe, Event) bool {
		return func(_ *probe, ev Event) bool {
			if f, ok := ev.(FocusEvent); ok {
				if f.Gained {
					seen.add(name + ".gained")
				} else {
					seen.add(name + ".lost")
				}
			}
			return false
		}
	}
	a.onEvent = record("a")
	b.onEvent = record("b")
	root := NewFlex(Vertical)
	root.Add(a, b)

	h := startApp(t, root, 8, 4)
	h.inject(tabEv(false))
	waitFor(t, "a focused", func() bool { return focusedID(h) == a.nodeID() })
	h.inject(tabEv(false))
	waitFor(t, "b focused", func() bool { return focusedID(h) == b.nodeID() })

	got := seen.get()
	want := []string{"a.gained", "a.lost", "b.gained"}
	if len(got) != len(want) {
		t.Fatalf("focus events = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("focus events = %v, want %v (loser first, then gainer)", got, want)
		}
	}
}

// TestFocusScopeTrapsAndRestores: a trapping FocusScope
// confines Tab within its subtree; closing the scope restores focus to the
// pre-modal node. b is the first stop, ahead of a, so the restore is not the
// repair that would hand focus to the first focusable.
func TestFocusScopeTrapsAndRestores(t *testing.T) {
	t.Parallel()
	b := newFocusProbe("b", Size{W: 2, H: 1})
	a := newFocusProbe("a", Size{W: 2, H: 1})
	m1 := newFocusProbe("m1", Size{W: 2, H: 1})
	m2 := newFocusProbe("m2", Size{W: 2, H: 1})
	modal := newScopeProbe(true)
	modal.Add(m1, m2)
	root := NewFlex(Vertical)
	root.Add(b, a, modal)
	h := startApp(t, root, 8, 8)

	// Focus a, then enter the modal via RequestFocus (pushes the scope).
	h.onLoop(func() { a.ctx.RequestFocus() })
	waitFor(t, "a focused", func() bool { return focusedID(h) == a.nodeID() })
	h.onLoop(func() { m1.ctx.RequestFocus() })
	waitFor(t, "m1 focused", func() bool { return focusedID(h) == m1.nodeID() })

	// Tab cycles inside the trap and cannot escape to a.
	h.inject(tabEv(false))
	waitFor(t, "m2 focused", func() bool { return focusedID(h) == m2.nodeID() })
	h.inject(tabEv(false))
	waitFor(t, "trapped wrap to m1", func() bool { return focusedID(h) == m1.nodeID() })

	// Closing the scope restores focus to the pre-modal node.
	h.onLoop(func() { root.Remove(modal) })
	waitFor(t, "focus restored to a", func() bool { return focusedID(h) == a.nodeID() })
}

// TestScopeRestoreSkipsANodeHiddenMeanwhile: closing a modal does not restore focus to the node
// it was opened from when that node was hidden while the modal was open; focus is repaired to a
// live candidate in the same drain, before any layout could notice (tui-core-D4).
func TestScopeRestoreSkipsANodeHiddenMeanwhile(t *testing.T) {
	t.Parallel()
	a := newFocusProbe("a", Size{W: 2, H: 1})
	c := newFocusProbe("c", Size{W: 2, H: 1})
	m1 := newFocusProbe("m1", Size{W: 2, H: 1})
	pane := NewFlex(Vertical)
	pane.Add(a)
	modal := newScopeProbe(true)
	modal.Add(m1)
	root := NewFlex(Vertical)
	root.Add(pane, c, modal)
	h := startApp(t, root, 8, 8)

	h.onLoop(func() { a.ctx.RequestFocus() })
	waitFor(t, "a focused", func() bool { return focusedID(h) == a.nodeID() })
	h.onLoop(func() { m1.ctx.RequestFocus() })
	waitFor(t, "m1 focused", func() bool { return focusedID(h) == m1.nodeID() })
	h.onLoop(func() { pane.SetVisible(false) })
	h.sync()

	var restored NodeID
	h.onLoop(func() {
		root.Remove(modal)
		restored = h.app.focus.focused // in the same drain: no layout has run
	})
	if restored != c.nodeID() {
		t.Fatalf("focus after closing the modal = %d, want c (%d), not the hidden a (%d)", restored, c.nodeID(), a.nodeID())
	}
}

// TestTrapExcludedFromOuterRing: an open (unfocused) trap's stops are not
// part of the enclosing scope's Tab ring.
func TestTrapExcludedFromOuterRing(t *testing.T) {
	t.Parallel()
	a := newFocusProbe("a", Size{W: 2, H: 1})
	b := newFocusProbe("b", Size{W: 2, H: 1})
	m1 := newFocusProbe("m1", Size{W: 2, H: 1})
	modal := newScopeProbe(true)
	modal.Add(m1)
	root := NewFlex(Vertical)
	root.Add(a, modal, b)
	h := startApp(t, root, 8, 8)

	h.inject(tabEv(false), tabEv(false)) // a → b (m1 is inside a trap)
	waitFor(t, "b focused, m1 skipped", func() bool { return focusedID(h) == b.nodeID() })
}

// TestUnmountFocusedRepairsFocus: unmounting the focused
// node repairs focus within the same frame (no dangling ID).
func TestUnmountFocusedRepairsFocus(t *testing.T) {
	t.Parallel()
	a := newFocusProbe("a", Size{W: 2, H: 1})
	b := newFocusProbe("b", Size{W: 2, H: 1})
	root := NewFlex(Vertical)
	root.Add(a, b)
	h := startApp(t, root, 8, 4)

	h.onLoop(func() { b.ctx.RequestFocus() })
	waitFor(t, "b focused", func() bool { return focusedID(h) == b.nodeID() })
	var repaired NodeID
	h.onLoop(func() {
		root.Remove(b)
		repaired = h.app.focus.focused // observed INSIDE the same drain — same frame
	})
	if repaired != a.nodeID() {
		t.Fatalf("focus after unmount = %d, want repaired to a (%d) within the cascade", repaired, a.nodeID())
	}
}

// TestRequestFocusIgnoredForNonFocusable: RequestFocus on a non-Focusable
// component is a no-op.
func TestRequestFocusIgnoredForNonFocusable(t *testing.T) {
	t.Parallel()
	plain := &probe{name: "plain", pref: Size{W: 2, H: 1}}
	root := NewFlex(Vertical)
	root.Add(plain)
	h := startApp(t, root, 8, 4)
	h.onLoop(func() { plain.ctx.RequestFocus() })
	if got := focusedID(h); got != 0 {
		t.Fatalf("focused = %d after RequestFocus on non-Focusable, want 0", got)
	}
}

// lossHearer is a container that writes down the focus news that reaches it, and whether the focus is
// within it at that moment.
type lossHearer struct {
	*Flex
	name string
	seen *callLog
	ctx  *Context
}

func (f *lossHearer) Init(ctx *Context) { f.ctx = ctx; f.Flex.Init(ctx) }

func (f *lossHearer) HandleEvent(ev Event) bool {
	if e, ok := ev.(FocusEvent); ok {
		f.seen.add(fmt.Sprintf("%s gained=%v within=%v", f.name, e.Gained, f.ctx.FocusWithin(f)))
	}
	return false
}

// TestAncestorsHearOfAFocusTakenOutOfTheTree: a focused node that is taken out can't say that it lost the
// focus, so the containers that held it hear it from the runtime: once, before the gain of the node the focus
// goes to, and also when it goes nowhere.
func TestAncestorsHearOfAFocusTakenOutOfTheTree(t *testing.T) {
	t.Parallel()
	a, b, c := newFocusProbe("a", Size{W: 2, H: 1}), newFocusProbe("b", Size{W: 2, H: 1}), newFocusProbe("c", Size{W: 2, H: 1})
	seen := &callLog{}
	one, two := &lossHearer{Flex: NewFlex(Vertical), name: "one", seen: seen}, &lossHearer{Flex: NewFlex(Vertical), name: "two", seen: seen}
	inner := NewFlex(Vertical) // taken out whole, the focused one in it
	inner.Add(b)
	one.Add(a, inner)
	two.Add(c)
	root := NewFlex(Vertical)
	root.Add(one, two)
	h := startApp(t, root, 8, 8)
	h.inject(tabEv(false))
	waitFor(t, "a focused", func() bool { return focusedID(h) == a.nodeID() })

	h.onLoop(func() { one.Remove(a) })
	waitFor(t, "b focused", func() bool { return focusedID(h) == b.nodeID() })
	h.onLoop(func() { one.Remove(inner) })
	waitFor(t, "c focused", func() bool { return focusedID(h) == c.nodeID() })
	h.onLoop(func() { two.Remove(c) })
	want := []string{
		"one gained=true within=true",
		"one gained=false within=true", "one gained=true within=true", // a to b: it stays within
		"one gained=false within=false", "two gained=true within=true",
		"two gained=false within=false", // nowhere to go
	}
	waitFor(t, "the last loss", func() bool { return len(seen.get()) >= len(want) })
	h.inject(tabEv(false))
	h.onLoop(func() {})
	if got := seen.get(); !slices.Equal(got, want) {
		t.Errorf("the containers heard\n%q, want\n%q", got, want)
	}
}

// TestAHookThatMovesTheFocusIsHeardOnce: an OnUnmount hook that sends the focus on, while its node is still there,
// has the last word: the focus stays where it sent it, and the containers hear one loss and one gain.
func TestAHookThatMovesTheFocusIsHeardOnce(t *testing.T) {
	t.Parallel()
	a, b, c := newFocusProbe("a", Size{W: 2, H: 1}), newFocusProbe("b", Size{W: 2, H: 1}), newFocusProbe("c", Size{W: 2, H: 1})
	seen := &callLog{}
	one, two := &lossHearer{Flex: NewFlex(Vertical), name: "one", seen: seen}, &lossHearer{Flex: NewFlex(Vertical), name: "two", seen: seen}
	a.onInit = func(_ *probe, ctx *Context) { ctx.OnUnmount(func() { ctx.FocusComponent(c) }) }
	one.Add(a, b) // b is what a repair would take
	two.Add(c)
	root := NewFlex(Vertical)
	root.Add(one, two)
	h := startApp(t, root, 8, 8)
	h.inject(tabEv(false))
	waitFor(t, "a focused", func() bool { return focusedID(h) == a.nodeID() })
	h.onLoop(func() { one.Remove(a) })
	waitFor(t, "c focused", func() bool { return focusedID(h) == c.nodeID() })
	h.onLoop(func() {})
	want := []string{"one gained=true within=true", "one gained=false within=false", "two gained=true within=true"}
	if got := seen.get(); !slices.Equal(got, want) {
		t.Errorf("the containers heard\n%q, want\n%q", got, want)
	}
}

// TestAHookThatFocusesWhatGoesToo: nothing was focused, and a hook sends the focus to a component that is unmounted
// with its own: the focus doesn't stay with one that is gone.
func TestAHookThatFocusesWhatGoesToo(t *testing.T) {
	t.Parallel()
	a, b, left := newFocusProbe("a", Size{W: 2, H: 1}), newFocusProbe("b", Size{W: 2, H: 1}), newFocusProbe("left", Size{W: 2, H: 1})
	a.onInit = func(_ *probe, ctx *Context) { ctx.OnUnmount(func() { ctx.FocusComponent(b) }) } // whichever goes first
	b.onInit = func(_ *probe, ctx *Context) { ctx.OnUnmount(func() { ctx.FocusComponent(a) }) }
	goes, root := NewFlex(Vertical), NewFlex(Vertical)
	goes.Add(a, b)
	root.Add(goes, left)
	h := startApp(t, root, 8, 8)
	h.onLoop(func() {})
	if got := focusedID(h); got != 0 {
		t.Fatalf("%v is focused before anything was", got)
	}
	h.onLoop(func() { root.Remove(goes) })
	waitFor(t, "the focus with what is left", func() bool { return focusedID(h) == left.nodeID() })
}
