package core

import (
	"fmt"
	"math"
	"slices"

	"github.com/yongjohnlee80/golib/errs"
	"github.com/yongjohnlee80/golib/tui"
	"github.com/yongjohnlee80/golib/tui/style"
	"github.com/yongjohnlee80/golib/tui/widget/internal/kit"
)

// PANES — several contents side by side, in columns, each column one above the other.
//
//	 0      1          0 │ 1
//	┌──────┬──────┐    Arrangement{
//	│ a    │ b    │        {Share: 1, Rows: []PaneRow{{Key: "a", Share: 1}}},
//	│      ├──────┤        {Share: 1, Rows: []PaneRow{{Key: "b", Share: 1}, {Key: "c", Share: 2}}},
//	│      │ c    │    }
//	│      │      │
//	└──────┴──────┘
//
// The children are given once and stay mounted. What is shown, and where, is the ARRANGEMENT: a pane that
// is not in it takes no room and no focus, and comes back as it was. So a pane goes between two others, or
// to another column, with no component moved in the tree: an editor keeps its cursor and its scroll.
//
// Split divides one extent between two children fixed at construction, and the Tiles place windows at the
// edges of a centre. Panes is for the parts of one window that come and go.
//
// # No room
//
// An arrangement that doesn't fit the size the Panes have (every pane its Min, and the borders) is kept and
// not shown: the CURRENT pane has all of it (SetCurrent), until the room is back. Fits asks beforehand.
//
// # Concurrency Model
//
//   - Ownership: loop-goroutine-owned, as every component.

// ErrInvalidArrangement is an Arrangement that these Panes can't show. It is an errs.ErrInvalidArgument.
var ErrInvalidArrangement = errs.Sentinel(errs.ErrInvalidArgument, "widget: invalid arrangement")

// Pane is a child of the Panes: its key in an arrangement, and its least size in cells.
type Pane struct {
	Key     string
	Content tui.Component
	Min     tui.Size
}

// Arrangement is what the Panes show: columns from left to right.
type Arrangement []PaneColumn

// PaneColumn is one column: its share of the width against the other columns' shares, and its panes from
// top to bottom.
type PaneColumn struct {
	Share float64
	Rows  []PaneRow
}

// PaneRow is one pane in a column: its share of the column's height against the others'.
type PaneRow struct {
	Key   string
	Share float64
}

// Clone is a copy that shares nothing with a.
func (a Arrangement) Clone() Arrangement {
	out := slices.Clone(a)
	for i := range out {
		out[i].Rows = slices.Clone(out[i].Rows)
	}
	return out
}

// Keys are the panes of a, column by column.
func (a Arrangement) Keys() []string {
	var out []string
	for _, c := range a {
		for _, r := range c.Rows {
			out = append(out, r.Key)
		}
	}
	return out
}

// PanesResizedEvent is published when a drag of a border is over and has moved it: the arrangement with its
// new shares.
type PanesResizedEvent struct {
	Owner       tui.NodeID
	Arrangement Arrangement
}

// Panes shows some of its children, arranged in columns.
type Panes struct {
	Base
	panes   []Pane
	arr     Arrangement // as asked for, or dragged to
	current string

	// what the last commit placed: the panes' rects, the borders between them, and the size they share
	rects   map[string]tui.Rect
	borders []paneBorder
	size    tui.Size
	sized   bool

	drag      kit.PointerDrag[panesDrag]
	onResized func(Arrangement)
	divider   style.Style
	glyphV    string
	glyphH    string
}

var _ tui.Component = (*Panes)(nil)

// PanesOption customizes Panes under construction.
type PanesOption func(*Panes)

// WithPanesDividerStyle replaces the borders' style (default style.TokenBorder foreground).
func WithPanesDividerStyle(st style.Style) PanesOption { return func(p *Panes) { p.divider = st } }

// NewPanes holds panes, and shows the first of them alone until it is given an arrangement. Two panes of one
// key, none at all, or one without content is the caller's mistake, and panics.
func NewPanes(panes []Pane, opts ...PanesOption) *Panes {
	if len(panes) == 0 {
		panic(errs.Fatal{Op: "widget: NewPanes", Rule: "no panes"})
	}
	p := &Panes{panes: slices.Clone(panes), divider: defaultDividerStyle(), glyphV: "│", glyphH: "─"}
	for i, pane := range panes {
		if pane.Key == "" || pane.Content == nil || pane.Min.W < 0 || pane.Min.H < 0 {
			panic(errs.Fatal{Op: "widget: NewPanes", Rule: fmt.Sprintf("pane %d has no key, no content, or a negative size", i)})
		}
		if slices.ContainsFunc(panes[:i], func(o Pane) bool { return o.Key == pane.Key }) {
			panic(errs.Fatal{Op: "widget: NewPanes", Rule: fmt.Sprintf("two panes are %q", pane.Key)})
		}
	}
	p.current = panes[0].Key
	p.arr = Arrangement{{Share: 1, Rows: []PaneRow{{Key: panes[0].Key, Share: 1}}}}
	for _, o := range opts {
		if o != nil {
			o(p)
		}
	}
	return p
}

// SetDividerStyle replaces the borders' style.
func (p *Panes) SetDividerStyle(st style.Style) {
	p.divider = st
	p.MarkDirty()
}

// SetLines draws the borders as lines, as they are by default, or leaves their cells blank: between panes that
// each have a frame of their own. The pointer drags them either way.
func (p *Panes) SetLines(on bool) {
	p.glyphV, p.glyphH = " ", " "
	if on {
		p.glyphV, p.glyphH = "│", "─"
	}
	p.RequestLayout() // a line can be wider than a blank
	p.MarkDirty()
}

// SetMinimumWidth and SetMinimumHeight give every pane one least size on an axis, in cells; below none is
// none.
func (p *Panes) SetMinimumWidth(cells int) { p.setMin(func(m *tui.Size) { m.W = max(cells, 0) }) }

// SetMinimumHeight is SetMinimumWidth down.
func (p *Panes) SetMinimumHeight(cells int) { p.setMin(func(m *tui.Size) { m.H = max(cells, 0) }) }

func (p *Panes) setMin(set func(*tui.Size)) {
	p.endDrag() // the borders are still where the old sizes put them
	for i := range p.panes {
		set(&p.panes[i].Min)
	}
	p.RequestLayout()
	p.MarkDirty()
}

// pane is the pane of key; nil when there is none.
func (p *Panes) pane(key string) *Pane {
	if i := slices.IndexFunc(p.panes, func(x Pane) bool { return x.Key == key }); i >= 0 {
		return &p.panes[i]
	}
	return nil
}

// check is why a is no arrangement of these panes; nil when it is one.
func (p *Panes) check(a Arrangement) error {
	share := func(s float64) bool { return s > 0 && !math.IsInf(s, 0) && !math.IsNaN(s) }
	seen := map[string]bool{}
	if len(a) == 0 {
		return fmt.Errorf("%w: an arrangement without a column", ErrInvalidArrangement)
	}
	for i, c := range a {
		if len(c.Rows) == 0 || !share(c.Share) {
			return fmt.Errorf("%w: column %d has no pane, or the share %v", ErrInvalidArrangement, i, c.Share)
		}
		for _, r := range c.Rows {
			switch {
			case p.pane(r.Key) == nil:
				return fmt.Errorf("%w: no pane is %q", ErrInvalidArrangement, r.Key)
			case seen[r.Key]:
				return fmt.Errorf("%w: the pane %q stands twice in an arrangement", ErrInvalidArrangement, r.Key)
			case !share(r.Share):
				return fmt.Errorf("%w: the pane %q has the share %v", ErrInvalidArrangement, r.Key, r.Share)
			}
			seen[r.Key] = true
		}
	}
	return nil
}

// Arrange shows a. An arrangement with an unknown key, one that stands in it twice, an empty column or a
// share that is no positive number is an error, and nothing changes. The focus, in a pane that a leaves
// out, goes to the current pane.
func (p *Panes) Arrange(a Arrangement) error {
	if err := p.check(a); err != nil {
		return err
	}
	_, _ = p.drag.End() // its border may be gone, and its arrangement is: there is nothing to tell of it
	p.arr = a.Clone()
	if !slices.Contains(a.Keys(), p.current) {
		p.current = a[0].Rows[0].Key
	}
	p.homeFocus()
	p.RequestLayout()
	p.MarkDirty()
	return nil
}

// Arrangement is what was asked for last, with the shares the borders were dragged to.
func (p *Panes) Arrangement() Arrangement { return p.arr.Clone() }

// SetCurrent names the pane that is shown alone while the arrangement has no room. A key that the
// arrangement doesn't have changes nothing.
func (p *Panes) SetCurrent(key string) {
	if key == p.current || !slices.Contains(p.arr.Keys(), key) {
		return
	}
	p.current = key
	if p.sized && !p.fits(p.arr, p.size) {
		p.homeFocus()
		p.RequestLayout()
		p.MarkDirty()
	}
}

// Current is the pane SetCurrent named, or the first.
func (p *Panes) Current() string { return p.current }

// SetOnResized has fn hear each PanesResizedEvent's arrangement, without a subscription.
func (p *Panes) SetOnResized(fn func(Arrangement)) { p.onResized = fn }

// Fits reports whether a has room in the size the Panes have now. An arrangement that Arrange refuses has
// none, and neither has any before the first layout.
func (p *Panes) Fits(a Arrangement) bool { return p.sized && p.check(a) == nil && p.fits(a, p.size) }

// Alone reports whether the current pane is shown alone for want of room.
func (p *Panes) Alone() bool { return p.sized && !p.fits(p.arr, p.size) }

// dividerCells is how many cells a border between two columns takes: its glyph's width under the active
// policy. One between two rows takes one.
func (p *Panes) dividerCells() int {
	if ctx := p.Context(); ctx != nil {
		return max(ctx.StringWidth(p.glyphV), 1)
	}
	return 1
}

// minW is the least width of column c, and minH the least height of row r.
func (p *Panes) minW(c PaneColumn) int {
	w := 1
	for _, r := range c.Rows {
		w = max(w, p.pane(r.Key).Min.W)
	}
	return w
}

func (p *Panes) minH(r PaneRow) int { return max(p.pane(r.Key).Min.H, 1) }

func (p *Panes) fits(a Arrangement, size tui.Size) bool {
	w := (len(a) - 1) * p.dividerCells()
	for _, c := range a {
		w += p.minW(c)
		h := len(c.Rows) - 1
		for _, r := range c.Rows {
			h += p.minH(r)
		}
		if h > size.H {
			return false
		}
	}
	return w <= size.W
}

// shareCells divides n cells by shares, each at least its least: what the least sizes leave short of their
// share is taken from the others'. The cells lost to rounding go to the largest remainders, the first of
// equals. The leasts must fit in n.
func shareCells(n int, shares []float64, least []int) []int {
	out := make([]int, len(shares))
	held := make([]bool, len(shares)) // at its least
	shares = slices.Clone(shares)
	for i, most := 0, slices.Max(shares); i < len(shares); i++ {
		shares[i] /= most // against the largest, so that no sum of them is infinite
	}
	for {
		left, sum := n, 0.0
		for i := range shares {
			if held[i] {
				left -= least[i]
			} else {
				sum += shares[i]
			}
		}
		again := false
		for i := range shares {
			if !held[i] && float64(left)*shares[i]/sum < float64(least[i]) {
				held[i], again = true, true
			}
		}
		if again {
			continue
		}
		rest := left
		order := make([]int, 0, len(shares))
		for i := range shares {
			if held[i] {
				out[i] = least[i]
				continue
			}
			out[i] = int(math.Floor(float64(left) * shares[i] / sum))
			rest -= out[i]
			order = append(order, i)
		}
		part := func(i int) float64 { x := float64(left) * shares[i] / sum; return x - math.Floor(x) }
		slices.SortStableFunc(order, func(i, j int) int {
			switch a, b := part(i), part(j); {
			case a > b:
				return -1
			case a < b:
				return 1
			}
			return 0
		})
		for k := 0; k < rest && k < len(order); k++ {
			out[order[k]]++
		}
		return out
	}
}

// paneBorder is a border between two columns (row < 0: column col and the next), or between two panes of
// column col (row and the next), and where it is drawn.
type paneBorder struct {
	col, row int
	rect     tui.Rect
}

func (b paneBorder) handle() Handle {
	if b.row < 0 {
		return HandleVerticalDivider
	}
	return HandleHorizontalDivider
}

// plan is where a's panes and borders go in size, which has room for it.
func (p *Panes) plan(a Arrangement, size tui.Size) (map[string]tui.Rect, []paneBorder) {
	rects, div := map[string]tui.Rect{}, p.dividerCells()
	var borders []paneBorder
	shares, least := make([]float64, len(a)), make([]int, len(a))
	for i, c := range a {
		shares[i], least[i] = c.Share, p.minW(c)
	}
	x := 0
	for i, w := range shareCells(size.W-(len(a)-1)*div, shares, least) {
		rows := a[i].Rows
		shares, least := make([]float64, len(rows)), make([]int, len(rows))
		for j, r := range rows {
			shares[j], least[j] = r.Share, p.minH(r)
		}
		y := 0
		for j, h := range shareCells(size.H-(len(rows)-1), shares, least) {
			rects[rows[j].Key] = tui.Rect{X: x, Y: y, W: w, H: h}
			if y += h; j < len(rows)-1 {
				borders = append(borders, paneBorder{col: i, row: j, rect: tui.Rect{X: x, Y: y, W: w, H: 1}})
				y++
			}
		}
		if x += w; i < len(a)-1 {
			borders = append(borders, paneBorder{col: i, row: -1, rect: tui.Rect{X: x, Y: 0, W: div, H: size.H}})
			x += div
		}
	}
	return rects, borders
}

// ListChildren feeds the package's focus walk: the panes shown, in the arrangement's order.
func (p *Panes) ListChildren() []tui.Component {
	if p.Alone() {
		return []tui.Component{p.pane(p.current).Content}
	}
	var out []tui.Component
	for _, k := range p.arr.Keys() {
		out = append(out, p.pane(k).Content)
	}
	return out
}

// homeFocus moves the focus to the current pane when it is in one that is shown no more. With nothing there
// that takes it, it is left in place, for the layout's own repair.
func (p *Panes) homeFocus() {
	ctx := p.Context()
	if ctx == nil || ctx.FocusPending() { // it has been sent somewhere, and goes there with the next layout
		return
	}
	shown := p.ListChildren()
	for _, x := range p.panes {
		if !slices.Contains(shown, x.Content) && ctx.FocusWithin(x.Content) {
			_ = focusFirst(ctx, p.pane(p.current).Content)
			return
		}
	}
}

// Init mounts every pane, shown or not. Re-entrant across remounts.
func (p *Panes) Init(ctx *tui.Context) {
	p.Base.Init(ctx)
	p.drag = kit.PointerDrag[panesDrag]{} // a gesture never spans two mounts
	ctx.SetDefaultActionResolvers(tui.ActionResolverFunc(p.resolve))
	for _, x := range p.panes {
		ctx.Mount(x.Content)
	}
}

// panesCommitKey identifies the Panes' commit record.
const panesCommitKey tui.CommitKey = "widget.panes"

// Layout places the arrangement's panes, or the current one alone.
func (p *Panes) Layout(c tui.Constraints) tui.Size {
	size := tui.Size{W: kit.BoundedMax(c.MaxW, c.MinW), H: kit.BoundedMax(c.MaxH, c.MinH)}
	rects, borders := map[string]tui.Rect{p.current: {W: size.W, H: size.H}}, []paneBorder(nil)
	if p.fits(p.arr, size) {
		rects, borders = p.plan(p.arr, size)
	}
	for _, x := range p.panes {
		if r, ok := rects[x.Key]; ok {
			p.ctx.LayoutChild(x.Content, tui.Tight(tui.Size{W: r.W, H: r.H}))
			p.ctx.PlaceChild(x.Content, r)
		}
	}
	// the commit stores it: Layout itself has no effect that outlives it
	p.ctx.AfterLayout(panesCommitKey, func() {
		p.rects, p.borders, p.size, p.sized = rects, borders, size, true
		if size.W > 0 && size.H > 0 {
			p.homeFocus() // the pane with the focus may have lost its room
		}
	})
	return c.Constrain(size)
}

// Render draws the borders.
func (p *Panes) Render(s tui.Surface) {
	for _, b := range p.borders {
		if b.row < 0 {
			s.Fill(b.rect, p.glyphV, p.divider)
		} else {
			s.Fill(b.rect, p.glyphH, p.divider)
		}
	}
}

// PointerShapes are the borders' resize arrows.
func (p *Panes) PointerShapes(dst []tui.PointerRegion) []tui.PointerRegion {
	for _, b := range p.borders {
		dst = append(dst, tui.PointerRegion{Rect: b.rect, Shape: b.handle().pointerShape()})
	}
	return dst
}

// panesDrag is what a border's gesture began from.
type panesDrag struct {
	border paneBorder
	arr    Arrangement
}

func (p *Panes) borderAt(at tui.Point) (paneBorder, bool) {
	i := slices.IndexFunc(p.borders, func(b paneBorder) bool { return b.rect.Contains(at.X, at.Y) })
	if i < 0 {
		return paneBorder{}, false
	}
	return p.borders[i], true
}

// resolve maps the pointer on a border onto the shared resize vocabulary.
func (p *Panes) resolve(ev tui.Event) (tui.Action, bool) {
	e, ok := ev.(tui.MouseEvent)
	if !ok {
		return nil, false
	}
	at := tui.Point{X: e.X, Y: e.Y}
	return resizeGesture(e, at, p.drag.On, func() (Handle, bool) {
		b, ok := p.borderAt(at)
		return b.handle(), ok
	})
}

// ResolveCaptureEscape cancels a drag wherever the keyboard is, which stays in its pane.
func (p *Panes) ResolveCaptureEscape(tui.KeyEvent) (tui.Action, bool) {
	return ResizeCancelAction{}, p.drag.On // the runtime matched tui.CancelCapture before asking
}

// HandleAction moves the border that a gesture began on.
func (p *Panes) HandleAction(inv tui.ActionInvocation) bool {
	switch a := actionValue(inv.Action).(type) {
	case ResizeBeginAction:
		b, ok := p.borderAt(a.At)
		if !ok || b.handle() != a.Handle {
			return false
		}
		p.drag.Begin(panesDrag{border: b, arr: p.arr.Clone()})
		p.drag.Capture(p.Context())
		return true
	case ResizeUpdateAction:
		if !p.drag.On {
			return false
		}
		p.moveBorder(p.drag.Start.border, a.At)
		return true
	case ResizeEndAction:
		return p.endDrag()
	case ResizeCancelAction:
		start, ok := p.drag.End()
		if ok {
			p.setShares(start.arr)
		}
		return ok
	}
	return false
}

// moveBorder puts border b at at, as far as the least sizes of the two sides it divides allow. Every share
// of its column, or of its row of columns, becomes the cells that are on screen, so that only the two
// change.
func (p *Panes) moveBorder(b paneBorder, at tui.Point) {
	if p.Alone() {
		return // the window became too small under the drag: no border is on screen
	}
	arr := p.arr.Clone()
	if b.row < 0 {
		for i, c := range arr {
			arr[i].Share = float64(p.rects[c.Rows[0].Key].W)
		}
		left, right := p.rects[arr[b.col].Rows[0].Key], p.rects[arr[b.col+1].Rows[0].Key]
		both := left.W + right.W
		if both < p.minW(arr[b.col])+p.minW(arr[b.col+1]) {
			return
		}
		w := min(max(at.X-left.X, p.minW(arr[b.col])), both-p.minW(arr[b.col+1]))
		arr[b.col].Share, arr[b.col+1].Share = float64(w), float64(both-w)
	} else {
		rows := arr[b.col].Rows
		for j, r := range rows {
			rows[j].Share = float64(p.rects[r.Key].H)
		}
		top, under := p.rects[rows[b.row].Key], p.rects[rows[b.row+1].Key]
		both := top.H + under.H
		if both < p.minH(rows[b.row])+p.minH(rows[b.row+1]) {
			return
		}
		h := min(max(at.Y-top.Y, p.minH(rows[b.row])), both-p.minH(rows[b.row+1]))
		rows[b.row].Share, rows[b.row+1].Share = float64(h), float64(both-h)
	}
	p.setShares(arr)
}

func (p *Panes) setShares(arr Arrangement) {
	p.arr = arr
	p.RequestLayout()
	p.MarkDirty()
}

// endDrag ends the gesture where it is, and says so when the border has moved.
func (p *Panes) endDrag() bool {
	start, ok := p.drag.End()
	if ok {
		p.tellMoved(start)
	}
	return ok
}

// tellMoved says the arrangement now, when it isn't the one that the gesture began from.
func (p *Panes) tellMoved(start panesDrag) {
	if !slices.EqualFunc(start.arr, p.arr, func(a, b PaneColumn) bool { return a.Share == b.Share && slices.Equal(a.Rows, b.Rows) }) {
		if p.onResized != nil {
			p.onResized(p.arr.Clone())
		}
		p.Publish(PanesResizedEvent{Owner: p.NodeID(), Arrangement: p.arr.Clone()})
	}
}

// HandleEvent ends a gesture whose capture the runtime took back: what it reached stands, and is told.
func (p *Panes) HandleEvent(ev tui.Event) bool {
	if _, ok := ev.(tui.PointerCaptureLostEvent); ok && p.drag.On {
		start := p.drag.Start
		p.drag.Lost()
		p.tellMoved(start)
	}
	return false
}
