package tui

// NATIVE VIEWS — a component drawn natively by the backend, over its cells.
//
// A backend that draws more than cells (a golib/gui window) implements NativeHost. After each
// frame's paint, before Flush, the App hands it every visible component that is drawn natively:
// one that reports a view itself (NativeReporter), or one the backend offers to draw
// (NativeStyler: a native style of a tui primitive). The component still lays out in cells and
// still paints them; on any other backend its cells are what shows.
//
// A native view sits in the paint order: whatever tui paints after it covers it. While a
// NativeHost is attached, every cell write is stamped with the paint order of the node that made
// it (implicit writes too: freeing half of a wide character), and each placement lists the cells
// inside it painted later (Covered). The host composites in placement order: each view under
// what was painted after it, and a later view over an earlier one.
//
// On a backend that is not a NativeHost there are no placements, and no stamps but for what covers an
// image of a terminal (graphics.go) or cuts a pointer shape.

// nativeState is this frame's native placements, and styledDepth how many subtree-scoped placements
// the paint is inside; nativeStyler is the backend's, for this frame.
type nativeState struct {
	natives      []NativePlacement
	styledDepth  int
	nativeStyler NativeStyler
}

// NativeScope is what a native view draws for, and so what covers it.
type NativeScope uint8

const (
	// ScopeChrome: the node's own look, beneath its children (a frame, a dialog's surface). Its
	// descendants are painted and offered as usual, and their cells cover it.
	ScopeChrome NativeScope = iota
	// ScopeSubtree: the node's whole subtree, drawn as one control (a checkbox and the button
	// inside it). Its descendants are never offered or reported, and only cells painted after the
	// whole subtree cover it.
	ScopeSubtree
)

// NativeReporter is a component that a NativeHost draws natively over its cells.
type NativeReporter interface {
	Component
	// NativeView is what the host draws; its type is the host's business. ok=false: nothing
	// natively this frame.
	NativeView() (view any, ok bool)
}

// NativeScoper is an optional NativeReporter capability: the scope of its view. A reporter
// without it is ScopeChrome.
type NativeScoper interface {
	NativeScope() NativeScope
}

// NativeStyler is an optional NativeHost capability: the backend offers to draw a component
// natively although it did not ask to be, as a native style of a tui primitive. Asked once per
// visible node per frame, outside subtree-scoped views.
type NativeStyler interface {
	NativeFor(c Component) (view any, scope NativeScope, ok bool)
}

// NativePlacement is one native view this frame, over the screen cells X, Y to X+Cols, Y+Rows.
type NativePlacement struct {
	View  any
	Node  NodeID
	Scope NativeScope
	Layer uint32 // the node's paint order
	End   uint32 // the last paint order inside its subtree
	// X, Y, Cols, Rows are the part of the node that shows: bounded by the screen and every
	// ancestor, so a backend may index the grid with them.
	X, Y, Cols, Rows int
	// Full is the node's whole rect (absolute cells; it may start above or left of the screen)
	// when that differs from the part that shows (a ScrollView's child half scrolled out); zero
	// otherwise. A backend that draws views lays the view out at Full's size from Full's origin and
	// clips it to X, Y, Cols, Rows; one that reads only the bounded fields is as it was.
	Full    Rect
	Covered []Rect // cells inside it painted after it (after its subtree, for ScopeSubtree)
}

// NativeHost is a Backend that draws native views. PlaceNatives is called once per frame, before
// Flush, with every placement in paint order (none, when nothing is native), so the host can
// remove what is gone.
type NativeHost interface {
	PlaceNatives(ps []NativePlacement)
}

// beginNatives starts a frame's native placements, when the backend hosts them.
func (a *App) beginNatives() {
	hosts := a.caps.natives != nil
	// a terminal that draws images draws them over every cell: what covers one is known by the same
	// stamps (graphics.go), as what cuts a pointer shape is
	pictures := false
	a.images.byCells = false
	if a.caps.graphics != nil && !hosts {
		c := a.backend.Capabilities()
		pictures = c.KittyGraphics != TriNo
		a.images.byCells = pictures && c.PictureCells
	}
	a.buf.stamping = hosts || a.caps.shapes != nil || pictures
	a.native.natives = a.native.natives[:0]
	a.native.styledDepth = 0
	a.native.nativeStyler = nil
	if a.buf.stamping {
		a.buf.resetStamps()
	}
	if hosts {
		a.native.nativeStyler = a.caps.styler
	}
}

// noteNative records n's native placement, if it has one, and returns its index in a.native.natives, or
// -1. Called with n's paint order current, before n paints.
func (a *App) noteNative(n *node) int {
	if a.caps.natives == nil {
		return -1 // stamped for an image or a pointer shape: nobody draws a view
	}
	if a.native.styledDepth > 0 {
		return -1 // inside a subtree-scoped view: the owner draws it all
	}
	var (
		view  any
		scope NativeScope
		ok    bool
	)
	if r, is := n.comp.(NativeReporter); is {
		view, ok = r.NativeView()
		if sc, has := n.comp.(NativeScoper); has {
			scope = sc.NativeScope()
		}
	} else if a.native.nativeStyler != nil {
		view, scope, ok = a.native.nativeStyler.NativeFor(n.comp)
	}
	if !ok {
		return -1
	}
	r := n.visRect // already cut by the screen and every ancestor: bounded, as coverage scans assume
	if r.Empty() {
		return -1
	}
	var full Rect
	if r != n.absRect {
		full = n.absRect // the view lays out at its whole size, shown only inside r
	}
	a.native.natives = append(a.native.natives, NativePlacement{
		View: view, Node: n.id, Scope: scope, Layer: a.buf.order,
		X: r.X, Y: r.Y, Cols: r.W, Rows: r.H, Full: full,
	})
	return len(a.native.natives) - 1
}

// applyNatives works out each placement's Covered cells and hands the frame's placements to the
// host.
func (a *App) applyNatives() {
	host := a.caps.natives
	if host == nil {
		return
	}
	for i := range a.native.natives {
		p := &a.native.natives[i]
		after := p.Layer
		if p.Scope == ScopeSubtree {
			after = p.End
		}
		p.Covered = a.coveredAfter(Rect{X: p.X, Y: p.Y, W: p.Cols, H: p.Rows}, after)
	}
	host.PlaceNatives(a.native.natives)
}

// coveredAfter is the cells of r stamped later than order, as one Rect per run on each row.
func (a *App) coveredAfter(r Rect, order uint32) []Rect {
	var out []Rect
	for y := r.Y; y < r.Y+r.H; y++ {
		start := -1
		for x := r.X; x <= r.X+r.W; x++ {
			later := x < r.X+r.W && a.buf.stamp[y*a.buf.w+x] > order
			switch {
			case later && start < 0:
				start = x
			case !later && start >= 0:
				out = append(out, Rect{X: start, Y: y, W: x - start, H: 1})
				start = -1
			}
		}
	}
	return out
}

// DrawnNatively reports whether a native view draws this component this frame: the backend is a
// NativeHost that took it (it reports a view, or the backend's style paints it). Read it in
// Render, to skip cell work the view replaces, such as a fill that would hide what is beneath.
// False on every other backend.
func (c *Context) DrawnNatively() bool { return c.node.drawnNatively }
