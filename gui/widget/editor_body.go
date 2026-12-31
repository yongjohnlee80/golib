package widget

import (
	"image/color"
	"math"
	"strconv"
	"strings"

	"github.com/yongjohnlee80/golib/gui"
	"github.com/yongjohnlee80/golib/gui/flow"
	"github.com/yongjohnlee80/golib/highlight"
	"github.com/yongjohnlee80/golib/tui"
	"github.com/yongjohnlee80/golib/tui/style"
	"github.com/yongjohnlee80/golib/tui/widget/core"
	"github.com/yongjohnlee80/golib/tui/widget/editor"
)

// editorBody is an Editor's text area: it routes input to the core, draws the text natively in
// pixels, and in cells on a backend without native views.
type editorBody struct {
	core.Base
	e *Editor

	focused    bool
	w, h       int // in cells
	cellTop    int // the cell fallback's first line
	cellCursor int // the cursor's line at the cell fallback's last draw: a move is revealed
	styleTheme *style.Theme

	caret     gui.Rect // the native caret, in the view's pixels, after a paint
	caretBase float32
	caretOn   bool
	// caretFG and caretBG are the colours of the text at the caret, after a paint: what the
	// text being composed there is drawn in.
	caretFG, caretBG color.NRGBA
}

var (
	_ tui.Focusable       = (*editorBody)(nil)
	_ tui.NativeReporter  = (*editorBody)(nil)
	_ tui.NativeScoper    = (*editorBody)(nil)
	_ tui.CursorReporter  = (*editorBody)(nil)
	_ gui.CaretView       = bodyView{}
	_ gui.CaretColorsView = bodyView{}
)

// Init binds the core to this body's context and pixel layout.
func (b *editorBody) Init(ctx *tui.Context) {
	b.Base.Init(ctx)
	b.e.core.Bind(ctx, b.e.layout)
	ctx.OnUnmount(b.e.layout.cancelDiagrams)
}

// AcceptsFocus: the text area takes the keys.
func (b *editorBody) AcceptsFocus() bool { return true }

// Layout is greedy on both axes.
func (b *editorBody) Layout(c tui.Constraints) tui.Size {
	w := c.MaxW
	if w == tui.Unbounded {
		w = max(c.MinW, 1)
	}
	h := c.MaxH
	if h == tui.Unbounded {
		h = max(c.MinH, b.e.core.LineCount())
	}
	b.w, b.h = w, h
	return c.Constrain(tui.Size{W: w, H: h})
}

// native reports whether a gui backend draws this body.
func (b *editorBody) native() bool {
	ctx := b.Context()
	return ctx != nil && ctx.Capabilities().NativeViews
}

// Render draws the lines in cells: what a backend without native views shows, and what a native
// view paints over. It keeps the cursor's line in view.
func (b *editorBody) Render(s tui.Surface) {
	b.styleTheme = s.Theme()
	sz := s.Size()
	s.Fill(tui.Rect{W: sz.W, H: sz.H}, " ", b.e.page)
	// a top set before the rows were known (SetTopLine before the first draw): never so low that the
	// last line is above the bottom row
	if sz.H > 0 {
		b.cellTop = min(b.cellTop, max(b.e.core.LineCount()-sz.H, 0))
	}
	ln, _ := b.e.core.Line()
	if ln != b.cellCursor { // the cursor moved: kept in view; a top set by the host stays otherwise
		b.cellCursor = ln
		if ln < b.cellTop {
			b.cellTop = ln
		}
		if sz.H > 0 && ln >= b.cellTop+sz.H {
			b.cellTop = ln - sz.H + 1
		}
	}
	defer b.e.toldScroll()
	for y := range sz.H {
		i := b.cellTop + y
		if i >= b.e.core.LineCount() {
			break
		}
		page := b.e.page
		if ls, ok := b.e.lineLook(i); ok { // the line's own look, across its row
			page = ls.Inherit(page)
			s.Fill(tui.Rect{Y: y, W: sz.W, H: 1}, " ", page)
		}
		// ci is c's cluster index: counted here, not found again from the line's start for each
		// cluster (which made a long line quadratic, on every frame), and the cluster drawn even
		// where the surface's width of an ambiguous character differs from tui.StringWidth's
		x, ci := 0, 0
		for c := range tui.Graphemes(b.e.core.LineAt(i)) {
			if x >= sz.W {
				break
			}
			st := page
			if b.e.core.Highlighted(i, ci, b.focused) {
				st = st.Reverse(true)
			}
			s.SetCell(x, y, c, st)
			x += max(s.StringWidth(c), 1)
			ci++
		}
	}
}

// clusterAt is the cluster index at cell column x of s.
func clusterAt(s string, x int) int {
	col, i := 0, 0
	for c := range tui.Graphemes(s) {
		if col >= x {
			return i
		}
		col += max(tui.StringWidth(c), 1)
		i++
	}
	return i
}

// Cursor is the cell cursor on a backend without native views; a gui backend draws the native
// caret instead (bodyView.Caret), so there is none.
func (b *editorBody) Cursor() (int, int, bool) {
	if !b.focused || b.native() {
		return 0, 0, false
	}
	return b.cellCaret()
}

// cellCaret is the caret's cell in the cell layout: its line's row, and the width of the clusters
// before it.
func (b *editorBody) cellCaret() (int, int, bool) {
	ln, col := b.e.core.Line()
	if ln < b.cellTop || ln >= b.cellTop+b.h {
		return 0, 0, false
	}
	x := 0
	i := 0
	for c := range tui.Graphemes(b.e.core.LineAt(ln)) {
		if i == col {
			break
		}
		x += max(tui.StringWidth(c), 1)
		i++
	}
	return min(x, max(b.w-1, 0)), ln - b.cellTop, true
}

// caretCell is the body's cell under the caret: the native caret's, through the cell size, once
// painted natively; else the cell cursor's. False when the caret is not on the screen.
func (b *editorBody) caretCell() (x, y int, ok bool) {
	cell := b.e.layout.cell
	if !b.native() || !b.caretOn || cell.W <= 0 || cell.H <= 0 {
		return b.cellCaret() // not painted natively yet: the caret's cell as the cells have it
	}
	x, y = int(b.caret.X/cell.W), int(b.caret.Y/cell.H)
	if x < 0 || y < 0 || x >= b.w || y >= b.h {
		return 0, 0, false
	}
	return x, y, true
}

// HandleEvent routes keys, paste, ticks and focus to the core, and the pointer through the
// pixel layout: the wheel is the body's own, the rest the editor's EditorPointer, as the terminal
// Editor's.
func (b *editorBody) HandleEvent(ev tui.Event) bool {
	c := b.e.core
	if r, ok := diagramResult(ev); ok {
		return b.e.layout.diagramReady(r)
	}
	switch t := ev.(type) {
	case tui.KeyEvent:
		// the key map's menu key: the menu at the caret; off-screen, the key bubbles, the core untouched
		if b.e.pointer.MenuKey(t) {
			return b.e.pointer.OpenMenu()
		}
		if c.HandleKey(t) {
			b.MarkDirty()
			return true
		}
		return false
	case tui.PasteEvent:
		b.MarkDirty()
		return c.HandlePaste(t.Text)
	case tui.TickEvent:
		if b.e.pointer.HandleEvent(t) { // the drag's auto-scroll
			b.MarkDirty()
			return true
		}
		return c.HandleTick()
	case tui.FocusEvent:
		if b.focused != t.Gained {
			b.focused = t.Gained
			b.MarkDirty()
		}
		if !t.Gained {
			c.FocusLost()
		}
		return false
	case tui.PointerCaptureLostEvent:
		return b.e.pointer.HandleEvent(t)
	case tui.MouseEvent:
		return b.mouse(t)
	}
	return false
}

// pixel is a pointer event's position in the view's logical pixels.
func (b *editorBody) pixel(m tui.MouseEvent) (float32, float32) {
	cell := b.e.layout.cell
	if cell.W == 0 {
		if ctx := b.Context(); ctx != nil {
			cp := ctx.CellPixels()
			cell = gui.Size{W: cp.W, H: cp.H}
		}
	}
	return eventPixel(m, cell.W, cell.H)
}

// eventPixel is the pointer's pixel in its component, from its cell and the place inside it:
// (X + SubX) cells of w pixels across, (Y + SubY) of h down.
func eventPixel(m tui.MouseEvent, w, h float32) (x, y float32) {
	return (float32(m.X) + m.SubX) * w, (float32(m.Y) + m.SubY) * h
}

// at is the buffer position under the pointer: through the pixel layout once painted natively,
// else the cell fallback's.
func (b *editorBody) at(m tui.MouseEvent) (int, int) {
	if b.native() && b.e.layout.sh != nil {
		return b.e.layout.at(b.pixel(m))
	}
	ln := min(b.cellTop+max(m.Y, 0), max(b.e.core.LineCount()-1, 0))
	return ln, clusterAt(b.e.core.LineAt(ln), max(m.X, 0))
}

// mouse handles the wheel, the body's own (pixels, sideways with a horizontal wheel or Shift),
// and hands the rest to the editor's EditorPointer: press, drag, release and the right button.
func (b *editorBody) mouse(m tui.MouseEvent) bool {
	l := b.e.layout
	switch {
	case m.Kind == tui.MouseWheel && (m.Button == tui.WheelLeft || m.Button == tui.WheelRight ||
		m.Mods&tui.ModShift != 0 && (m.Button == tui.WheelUp || m.Button == tui.WheelDown)):
		// sideways: a horizontal wheel, or Shift with the vertical one
		d := float32(4) * l.monoCell()
		if m.Button == tui.WheelLeft || m.Button == tui.WheelUp {
			d = -d
		}
		if b.native() && l.scrollX(d) {
			b.MarkDirty()
		}
		return true
	case m.Kind == tui.MouseWheel && (m.Button == tui.WheelUp || m.Button == tui.WheelDown):
		d := float32(3) * l.lineHeight(l.monoFont())
		if m.Button == tui.WheelUp {
			d = -d
		}
		if b.native() && l.scrollBy(d) {
			b.MarkDirty()
		}
		return true
	}
	if b.e.pointer.HandleEvent(m) {
		b.MarkDirty()
		return true
	}
	return false
}

// bodyPointer is the body's tuiwidget.PointerView, in pixels once painted natively.
type bodyPointer struct{ b *editorBody }

func (p bodyPointer) Context() *tui.Context { return p.b.Context() }

func (p bodyPointer) PointerAt(m tui.MouseEvent) (int, int) { return p.b.at(m) }

// PointerEdge is past the text's top or bottom, or its left or right, in pixels; the cell
// fallback has none, and scrolls only as the caret moves.
func (p bodyPointer) PointerEdge(m tui.MouseEvent) (dx, dy int) {
	if !p.b.native() {
		return 0, 0
	}
	l := p.b.e.layout
	x, y := p.b.pixel(m)
	switch {
	case y < 0:
		dy = -1
	case y > l.height:
		dy = 1
	}
	switch {
	case x < padX+l.gutter:
		dx = -1
	case x > padX+l.gutter+l.width:
		dx = 1
	}
	return dx, dy
}

// ScrollStep scrolls a line down or up, and a monospace cell sideways.
func (p bodyPointer) ScrollStep(dx, dy int) {
	l := p.b.e.layout
	if dy != 0 {
		l.scrollBy(float32(dy) * l.lineHeight(l.monoFont()))
	}
	if dx != 0 {
		l.scrollX(float32(dx) * l.monoCell())
	}
	p.b.MarkDirty()
}

func (p bodyPointer) CaretCell() (int, int, bool) { return p.b.caretCell() }

// NativeView is the text drawn in pixels.
func (b *editorBody) NativeView() (any, bool) { return bodyView{b}, true }

// PointerRegions is the I-beam over the text, from the first whole cell past the gutter, as the
// paint just before measured it (padX and the gutter are pixels, not cells): the gutter keeps the
// arrow (gui.PointerRegionsView, asked after Paint).
func (v bodyView) PointerRegions(dst []tui.PointerRegion) []tui.PointerRegion {
	l := v.b.e.layout
	if l.cell.W <= 0 {
		return dst
	}
	x := int(math.Ceil(float64((padX + l.gutter) / l.cell.W)))
	const all = 1 << 16 // cut to the body's cells as they show
	return append(dst, tui.PointerRegion{Rect: tui.Rect{X: x, W: all, H: all}, Shape: tui.PointerText})
}

// NativeScope: the view draws the whole body.
func (b *editorBody) NativeScope() tui.NativeScope { return tui.ScopeSubtree }

// bodyView paints an editorBody, and reports its caret for the input method.
type bodyView struct{ b *editorBody }

// Caret returns the pixel bounds, baseline offset, and visibility of the text caret.
func (v bodyView) Caret() (gui.Rect, float32, bool) { return v.b.caret, v.b.caretBase, v.b.caretOn }

// CaretColors are the text's colours at the caret: the page's, or the caret's block's background
// (a code fence's) when it has one, or the selection's when the caret's cluster is selected.
func (v bodyView) CaretColors() (fg, bg color.NRGBA) { return v.b.caretFG, v.b.caretBG }

// Paint renders the editor body view onto the canvas.
func (v bodyView) Paint(c gui.Canvas) {
	b, e := v.b, v.b.e
	l := e.layout
	fg, bg := e.pageColors(c, b.styleTheme)
	rescaled := l.sh != nil && c.Text().Scale() != l.sh.Scale() // a screen of another scale: everything measures anew
	refonted := c.Fonts().Gen != l.fonts                        // another family or size: shaped anew
	l.fonts = c.Fonts().Gen
	l.sh, l.cell = c.Text(), c.CellSize()
	l.pal = gui.PaletteOf(c)
	th := e.theme(fg, bg, c.TextSize(), b.styleTheme, l.pal)
	prev := l.th
	l.th = th // the gutter is counted in this theme's monospace cells
	l.gutter = float32(e.GutterWidth()) * l.monoCell()
	w, h := c.Size().W-2*padX-l.gutter, c.Size().H
	if w != l.width || th != prev || rescaled || refonted {
		l.invalidate()
	}
	l.th, l.width, l.height = th, max(w, 1), h
	l.ensure()
	if e.pendingTop >= 0 { // a SetTopLine made before the view was first drawn
		l.scrollTo(e.pendingTop)
		e.pendingTop = -1
	}
	defer e.toldScroll()
	c.FillRect(gui.Rect{W: c.Size().W, H: h}, gui.Solid(bg))
	// The text's own canvas: clipped to its area, so a line scrolled sideways never draws over
	// the gutter, and placed at the text's left edge.
	textLeft := padX + l.gutter
	tc := c.Sub(gui.Rect{X: textLeft, W: max(c.Size().W-textLeft, 0), H: h})
	rendered, tint := e.ShownView() == editor.ViewRendered && e.render != nil, b.markTint(l)
	if e.ruler > 0 && e.ShownView() == editor.ViewRaw {
		// the guide sits under the text, so a line that crosses it stays readable
		if x := l.textX() + float32(e.ruler-1)*l.monoCell(); x >= textLeft && x < c.Size().W {
			c.FillRect(gui.Rect{X: x, Y: 0, W: 1, H: h}, gui.Solid(mix(th.Muted, bg, 0.5)))
		}
	}

	var frame *editor.HighlightFrame
	top := 0
	var y float32
	for ; top < len(l.blocks); top++ {
		hh := l.heightOf(top)
		if y+hh > l.scroll {
			break
		}
		y += hh
	}
	if e.ShownView() == editor.ViewRaw && top < len(l.blocks) {
		frame = e.core.BeginHighlight(l.blocks[top].From)
		defer frame.Close()
		if frame.Behind {
			if ctx := b.Context(); ctx != nil {
				ctx.Update(b.MarkDirty)
			}
		}
	}
	b.caretOn = false
	cl, ccol := e.core.Line()
	visualLine := e.core.Mode() == editor.ModeVisualLine
	visual := visualLine || e.core.Mode() == editor.ModeVisual || e.core.Mode() == editor.ModeVisualBlock
	sel := selColor(th)
	for i := top; i < len(l.blocks) && y-l.scroll < h; i++ {
		lb := l.lay(i, frame)
		oy := l.padY() + y - l.scroll
		if lb.bl.Background.A > 0 {
			c.FillRect(gui.Rect{X: textLeft - padX/2, Y: oy, W: l.width + padX, H: lb.bl.Height}, gui.Solid(lb.bl.Background))
		}
		numbered := -1
		for _, ll := range lb.bl.Lines {
			at := gui.Pt(-l.left, oy+ll.Y)
			// the line's own look (WithEditorLineStyle) across its whole row, under all that follows
			if len(ll.Spans) > 0 {
				if lf, ok := e.lineFill(ll.Spans[0].Line, b.styleTheme, bg, l.pal); ok {
					c.FillRect(gui.Rect{X: textLeft - padX/2, Y: oy + ll.Y, W: l.width + padX, H: ll.Para.Height}, gui.Solid(lf))
				}
			}
			// under the text, lowest first: the line's own marks (a quote's bar, a table header's
			// background) and its spans' backgrounds (an inline code span's chip), the core's overlay (a
			// find's every match, the host's marks, in Rendered as the text's highlighting shows them in
			// Raw), then the selection and the current match over all of them; the glyphs over the lot
			for _, m := range ll.Marks {
				tc.FillRect(gui.Rect{X: at.X + m.Rect.X, Y: at.Y + m.Rect.Y, W: m.Rect.W, H: m.Rect.H}, gui.Solid(m.Color))
			}
			// a feature's marked ranges: under the text's own backgrounds in Raw, where the overlay's are
			// among them, and over a rendered line's, whose overlay follows
			if !rendered {
				b.paintRanges(tc, ll, at, th, bg)
			}
			ll.Para.PaintBackgrounds(tc, at, ll.Spans)
			if rendered {
				b.paintRanges(tc, ll, at, th, bg)
				for _, m := range overlayMarks(e.core, ll, tint) {
					tc.FillRect(gui.Rect{X: at.X + m.Rect.X, Y: at.Y + m.Rect.Y, W: m.Rect.W, H: m.Rect.H}, gui.Solid(m.Color))
				}
			}
			for _, r := range selection(e.core, ll, visualLine, l.width, b.focused) {
				tc.FillRect(gui.Rect{X: at.X + r.X, Y: at.Y + r.Y, W: r.W, H: r.H}, gui.Solid(sel))
			}
			ll.Para.PaintText(tc, at, ll.Spans)
			if e.ShownView() == editor.ViewRaw {
				paintIndentMarks(tc, e.core, ll, at, b.focused, l.monoFont(), mix(th.Muted, bg, 0.5))
			}
			if (e.numbers || e.signs) && !ll.Unnumbered && len(ll.Spans) > 0 && ll.Spans[0].Line >= 0 && ll.Spans[0].Line != numbered && len(ll.Para.Lines) > 0 {
				numbered = ll.Spans[0].Line
				b.paintGutter(c, numbered, oy+ll.Y+ll.Para.Lines[0].Baseline, numbered == cl, th, bg)
			}
		}
		if !rendered {
			b.paintLineEnds(tc, lb, i, oy, th, bg)
		}
		if lb.bl.Picture != nil {
			ph := float32(0)
			if n := len(lb.bl.Lines); n > 0 {
				last := lb.bl.Lines[n-1]
				ph = last.Y + last.Para.Height
			}
			lb.bl.Picture.Paint(c.Sub(gui.Rect{X: textLeft, Y: oy + ph, W: lb.bl.PictureSize.W, H: lb.bl.PictureSize.H}))
			if len(lb.bl.Lines) == 0 {
				first := l.blocks[i].From
				// a picture has no line of its own to number: its first
				b.paintGutter(c, first, oy+l.lineHeight(l.monoFont())*0.8, cl >= first && cl < l.blocks[i].To, th, bg)
				if visual && e.core.Highlighted(first, 0, b.focused) { // selected: tinted over
					tint := sel
					tint.A = 96
					c.FillRect(gui.Rect{X: textLeft - padX/2, Y: oy, W: l.width + padX, H: lb.bl.Height}, gui.Solid(tint))
				}
			}
		}
		if cl >= l.blocks[i].From && cl < l.blocks[i].To {
			if li, pos, ok := posIn(lb, cl, ccol); ok {
				ll := lb.bl.Lines[li]
				r := ll.Para.Caret(pos)
				r.X += l.textX()
				r.Y += oy + ll.Y
				b.caret, b.caretBase, b.caretOn = r, r.H*0.8, b.focused
				b.caretFG, b.caretBG = th.Text, bg
				if lb.bl.Background.A > 0 {
					b.caretBG = lb.bl.Background
				}
				if lf, ok := e.lineFill(cl, b.styleTheme, bg, l.pal); ok {
					b.caretBG = lf
				}
				if e.core.Highlighted(cl, ccol, b.focused) {
					b.caretBG = sel // painted under the caret's cluster above
				}
			}
		}
		y += lb.bl.Height
	}
	l.trimFar(h)
	// a stale block laid out again shorter than it was (Relayout), on this paint or an earlier one's
	// Reveal, can leave the scroll past the text's end
	if l.relaid {
		l.relaid = false
		if s := l.snap(max(min(l.scroll, l.total()-(h-2*l.padY())), 0)); s != l.scroll {
			l.scroll = s
			b.MarkDirty()
		}
	}
	if b.caretOn {
		paintCaret(c, b.caret, e.core.Mode(), th)
	}
	if !b.caretOn && b.focused { // no caret: the cursor's line is in a fold, drawn on the fold
		// after the blocks, not with its own: a hidden fold has no height, and no block is painted for it
		if r, hidden, ok := l.foldRect(cl); ok {
			r.X += textLeft
			r.Y += l.padY() - l.scroll
			paintFold(c, r, hidden, th)
		}
	}
}

// paintIndentMarks draws the line's marked indentation over its text (IndentMarks): "·" centred
// in each leading space's box and "→" at the left of each leading tab's, on its row's baseline,
// in the ruler's dim colour. Raw mode only: a rendered line's whitespace is not its source's.
func paintIndentMarks(c gui.Canvas, core *editor.EditorCore, ll LineLayout, at gui.Point, focused bool, f gui.Font, col color.NRGBA) {
	if len(ll.Spans) == 0 || ll.Spans[0].Line < 0 {
		return
	}
	ln := ll.Spans[0].Line
	n := core.IndentMarked(ln, focused)
	if n == 0 {
		return
	}
	space, tab := c.Text().Layout("·", f, 0), c.Text().Layout("→", f, 0)
	for si, sp := range ll.Spans {
		if sp.Line != ln {
			continue
		}
		for k := 0; k < clusters(sp.Text) && sp.Col+k < n; k++ {
			from := flow.Pos{Span: si, Offset: byteOfCluster(sp.Text, k)}
			to := flow.Pos{Span: si, Offset: byteOfCluster(sp.Text, k+1)}
			t, centred := space, true
			if strings.HasPrefix(sp.Text[from.Offset:to.Offset], "\t") {
				t, centred = tab, false
			}
			for _, r := range ll.Para.Rects(from, to) {
				x := at.X + r.X
				if centred {
					x += (r.W - t.Width) / 2
				}
				c.DrawText(t, gui.Pt(x, at.Y+rowBaseline(ll.Para, r.Y)-t.Ascent), gui.Solid(col))
			}
		}
	}
}

// rowBaseline is the baseline of the paragraph row at height y.
func rowBaseline(p *flow.Para, y float32) float32 {
	for _, row := range p.Lines {
		if y < row.Y+row.H {
			return row.Baseline
		}
	}
	if n := len(p.Lines); n > 0 {
		return p.Lines[n-1].Baseline
	}
	return 0
}

// paintGutter draws what the gutter shows of line ln: its sign, and its number.
func (b *editorBody) paintGutter(c gui.Canvas, ln int, baseline float32, current bool, th Theme, bg color.NRGBA) {
	if b.e.signs {
		b.paintSign(c, ln, baseline, th, bg)
	}
	if b.e.numbers {
		b.paintNumber(c, ln, baseline, current, th)
	}
}

// paintNumber draws line ln's number (1-based) right-aligned in the gutter, on the baseline of
// the line's first row: once per line, however many rows it wraps to.
// The cursor's line wears the text's colour, bold, as an editor marks where the caret is; the
// others the line numbers' muted tone.
func (b *editorBody) paintNumber(c gui.Canvas, ln int, baseline float32, current bool, th Theme) {
	l := b.e.layout
	f, col := l.monoFont(), th.LineNumbers
	if current {
		f.Bold, col = true, th.Text
	}
	t := c.Text().Layout(strconv.Itoa(ln+1), f, 0)
	digits := l.gutter - float32(gutterGap)*l.monoCell()
	c.DrawText(t, gui.Pt(padX+digits-t.Width, baseline-t.Ascent), gui.Solid(col))
}

// overlayMarks are a rendered line's clusters the core's overlay marks (a find's every match, the
// host's marks: EditorCore.OverlayStyles), as tinted rects under the text in the paragraph's
// coordinates: Rendered shows what the text's highlighting shows in Raw.
func overlayMarks(core *editor.EditorCore, ll LineLayout, tint func(highlight.Style) (color.NRGBA, bool)) []Mark {
	var out []Mark
	styles := map[int][]highlight.Style{}
	for si, sp := range ll.Spans {
		if sp.Line < 0 {
			continue
		}
		ms, ok := styles[sp.Line]
		if !ok {
			ms = core.OverlayStyles(sp.Line)
			styles[sp.Line] = ms
		}
		if ms == nil {
			continue
		}
		at := func(k int) highlight.Style {
			if c := sp.Col + k; c >= 0 && c < len(ms) {
				return ms[c]
			}
			return highlight.Normal
		}
		n := clusters(sp.Text)
		for k := 0; k < n; {
			j, s := k+1, at(k)
			for j < n && at(j) == s {
				j++
			}
			if col, ok := tint(s); ok && s != highlight.Normal {
				for _, r := range ll.Para.Rects(flow.Pos{Span: si, Offset: byteOfCluster(sp.Text, k)}, flow.Pos{Span: si, Offset: byteOfCluster(sp.Text, j)}) {
					out = append(out, Mark{Rect: r, Color: col})
				}
			}
			k = j
		}
	}
	return out
}

// markTint is the tint a mark of highlight style k lays under rendered text: that style's colour in
// the theme now, translucent; false for a style with no colour.
func (b *editorBody) markTint(l *pixelLayout) func(highlight.Style) (color.NRGBA, bool) {
	dark := isDark(l.th.Background)
	return func(k highlight.Style) (color.NRGBA, bool) {
		st, ok := b.e.core.SyntaxStyle(k)
		if !ok {
			return color.NRGBA{}, false
		}
		fg, set := st.GetForeground()
		if !set {
			return color.NRGBA{}, false
		}
		c, ok := colorOf(fg, b.styleTheme, dark, l.pal)
		c.A = markAlpha
		return c, ok
	}
}

// markAlpha is a mark's tint's opacity: the text over it reads in every theme.
const markAlpha = 0x66

// selection is a line's highlighted clusters (the core's Highlighted: the selection while focused,
// a pinned one, the current match) as rects, in the paragraph's coordinates. A Visual-line
// selection covers each row of the line, the width of the text.
func selection(core *editor.EditorCore, ll LineLayout, wholeLine bool, width float32, focused bool) []gui.Rect {
	if len(ll.Spans) == 0 || ll.Spans[0].Line < 0 {
		return nil
	}
	ln := ll.Spans[0].Line
	if wholeLine {
		if !core.Highlighted(ln, 0, focused) {
			return nil
		}
		var out []gui.Rect
		for _, row := range ll.Para.Lines {
			out = append(out, gui.Rect{Y: row.Y, W: width, H: row.H})
		}
		return out
	}
	var out []gui.Rect
	for si, sp := range ll.Spans {
		n := clusters(sp.Text)
		start := -1
		for k := 0; k <= n; k++ {
			on := k < n && core.Highlighted(ln, sp.Col+k, focused)
			switch {
			case on && start < 0:
				start = k
			case !on && start >= 0:
				out = append(out, ll.Para.Rects(flow.Pos{Span: si, Offset: byteOfCluster(sp.Text, start)},
					flow.Pos{Span: si, Offset: byteOfCluster(sp.Text, k)})...)
				start = -1
			}
		}
	}
	return out
}

// paintCaret draws the caret: a bar in Insert mode, an underline in Replace (as Vim draws it), a
// block over the cluster otherwise.
func paintCaret(c gui.Canvas, r gui.Rect, m editor.EditorMode, th Theme) {
	col := th.Text
	if th.Caret.A > 0 {
		col = th.Caret
	}
	switch m {
	case editor.ModeInsert:
		c.FillRect(gui.Rect{X: r.X, Y: r.Y, W: 2, H: r.H}, gui.Solid(col))
		return
	case editor.ModeReplace:
		c.FillRect(gui.Rect{X: r.X, Y: r.Y + r.H - 2, W: max(th.Mono.Size*0.6, 2), H: 2}, gui.Solid(col))
		return
	}
	col.A = 0x80
	c.FillRect(gui.Rect{X: r.X, Y: r.Y, W: max(th.Mono.Size*0.6, 2), H: r.H}, gui.Solid(col))
}

// selColor is the selection's fill: the accent, faint over the page.
func selColor(th Theme) color.NRGBA { return mix(th.Accent, th.Background, 0.35) }
