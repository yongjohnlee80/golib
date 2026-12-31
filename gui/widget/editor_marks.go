package widget

import (
	"image/color"
	"math"
	"strings"

	"github.com/yongjohnlee80/golib/gui"
	"github.com/yongjohnlee80/golib/gui/flow"
	"github.com/yongjohnlee80/golib/tui"
	"github.com/yongjohnlee80/golib/tui/style"
	"github.com/yongjohnlee80/golib/tui/widget/editor"
)

// A BUFFER'S MARKS IN THE NATIVE EDITOR — its features' signs, ranges and notes (editor.Buffer.SetMarks),
// drawn where the tui Editor draws them: EditorCore.LineMarks says what is marked on each line painted, and
// this file, in what pixels.

// signCells is the sign column's cells: two, and a gap of one, as the tui Editor's.
const (
	signText  = 2
	signCells = signText + 1
)

// noteGap is the cells between a line's text and its first note, or two notes; noteRoom, the least a note
// is drawn in.
const (
	noteGap  = 2
	noteRoom = 8
)

// SetMarkRoles sets the roles the Editor draws of its buffer's marks (editor.EditorCore.SetMarkRoles). A
// range's background is laid under its text, and its underline, in the range's own colour, under its
// letters. A range with neither is tinted in its colour: the letters keep their syntax colours.
func (e *Editor) SetMarkRoles(roles []editor.MarkRole) {
	e.core.SetMarkRoles(roles)
	e.body.MarkDirty()
}

// MarksAt is what is marked on line, the highest role first (editor.EditorCore.MarksAt).
func (e *Editor) MarksAt(line int) editor.Marks { return e.core.MarksAt(line) }

// SetSignColumn shows or hides the column of signs, left of the line numbers.
func (e *Editor) SetSignColumn(on bool) {
	if e.signs == on {
		return
	}
	e.signs = on
	e.body.MarkDirty() // the paint lays the text out again for the width it has now
}

// PlaceRect is the cells place p of the text is drawn in now, in the Editor's own frame: its row's height,
// one cell wide. ok is false before the first paint, when p is scrolled out of the view or in a fold, and
// while a document view is drawn in the text's place.
func (e *Editor) PlaceRect(p editor.Place) (r tui.Rect, ok bool) {
	b, l := e.body, e.layout
	at := e.core.TextPosAt(p)
	px, ok := l.caretAt(at.Line, at.Col)
	if !ok || !b.native() || e.doc.Shown() || l.cell.W <= 0 || l.cell.H <= 0 {
		return r, false
	}
	x, top := px.X+l.textX(), px.Y+l.padY()-l.scroll
	if x < padX+l.gutter || x > padX+l.gutter+l.width || top+px.H <= 0 || top >= l.height {
		return r, false
	}
	top = max(top, 0)
	r = tui.Rect{X: int(x / l.cell.W), Y: int(top / l.cell.H), W: 1}
	r.H = max(int(math.Ceil(float64((min(px.Y+l.padY()-l.scroll+px.H, l.height))/l.cell.H)))-r.Y, 1)
	own, body := e.Context(), b.Context()
	if own == nil || body == nil {
		return tui.Rect{}, false
	}
	frame, ok1 := own.ResolveAnchor(own.NodeAnchor())
	in, ok2 := body.ResolveAnchor(body.NodeAnchor())
	if !ok1 || !ok2 {
		return tui.Rect{}, false
	}
	r.X, r.Y = r.X+in.X-frame.X, r.Y+in.Y-frame.Y
	return r, true
}

// markColor is c of a role's style in pixels, or false for none.
func (b *editorBody) markColor(c style.Color, set bool, bg color.NRGBA) (color.NRGBA, bool) {
	if !set {
		return color.NRGBA{}, false
	}
	return colorOf(c, b.styleTheme, isDark(bg), b.e.layout.pal)
}

// paintSpan lays a range's look over rects of a row whose baseline is given: its background, or a tint in
// its colour when it has neither that nor an underline; and its underline.
func (b *editorBody) paintSpan(c gui.Canvas, st style.Style, r gui.Rect, baseline float32, th Theme, bg color.NRGBA) {
	fc, set := st.GetForeground()
	ink, inked := b.markColor(fc, set, bg)
	bc, set := st.GetBackground()
	fill, filled := b.markColor(bc, set, bg)
	under, _ := st.GetUnderline()
	switch {
	case filled:
		c.FillRect(r, gui.Solid(fill))
	case inked && !under:
		ink.A = markAlpha
		c.FillRect(r, gui.Solid(ink))
	}
	if under {
		if !inked {
			ink = th.Text
		}
		w := max(r.H/16, 1)
		c.FillRect(gui.Rect{X: r.X, Y: min(baseline+w, r.Y+r.H-w), W: r.W, H: w}, gui.Solid(ink))
	}
}

// paintRanges lays the ranges marked on ll's source line under its text, the lowest role first.
func (b *editorBody) paintRanges(c gui.Canvas, ll LineLayout, at gui.Point, th Theme, bg color.NRGBA) {
	marks := map[int]editor.LineMarks{} // a rendered line may be of more than one source line
	for si, sp := range ll.Spans {
		if sp.Line < 0 || sp.Hidden {
			continue
		}
		d, ok := marks[sp.Line]
		if !ok {
			d = b.e.core.LineMarks(sp.Line)
			marks[sp.Line] = d
		}
		if len(d.Spans) == 0 {
			continue
		}
		n := clusters(sp.Text)
		for _, m := range d.Spans {
			from, to := max(m.From-sp.Col, 0), min(m.To-sp.Col, n)
			if from >= to {
				continue
			}
			for _, r := range ll.Para.Rects(flow.Pos{Span: si, Offset: byteOfCluster(sp.Text, from)}, flow.Pos{Span: si, Offset: byteOfCluster(sp.Text, to)}) {
				base := rowBaseline(ll.Para, r.Y)
				b.paintSpan(c, m.Style, gui.Rect{X: at.X + r.X, Y: at.Y + r.Y, W: r.W, H: r.H}, at.Y+base, th, bg)
			}
		}
	}
}

// paintLineEnds draws what is marked past the text of block i's lines, laid as lb with its top at oy: a
// point at a line's end, on the cell after it, and the line's notes. Raw mode only, as in the tui Editor.
func (b *editorBody) paintLineEnds(c gui.Canvas, lb *laidBlock, i int, oy float32, th Theme, bg color.NRGBA) {
	l, core := b.e.layout, b.e.core
	cell := l.monoCell()
	for ln := l.blocks[i].From; ln < l.blocks[i].To; ln++ {
		d := core.LineMarks(ln)
		if len(d.Spans) == 0 && len(d.Notes) == 0 {
			continue
		}
		end := core.TextPosAt(editor.Place{Line: ln, Byte: math.MaxInt}).Col
		li, pos, ok := posIn(lb, ln, end)
		if !ok {
			continue // in a fold
		}
		ll := lb.bl.Lines[li]
		caret := ll.Para.Caret(pos)
		x, top := caret.X-l.left, oy+ll.Y+caret.Y
		base := oy + ll.Y + rowBaseline(ll.Para, caret.Y)
		for _, m := range d.Spans {
			if m.From == end {
				b.paintSpan(c, m.Style, gui.Rect{X: x, Y: top, W: cell, H: caret.H}, base, th, bg)
			}
		}
		for _, n := range d.Notes {
			x += noteGap * cell
			if l.width-x < noteRoom*cell {
				break
			}
			t := fittedText(c, n.Text, l.monoFont(), l.width-x)
			b.paintMarkText(c, t, n.Style, gui.Pt(x, base), caret.H, th, bg)
			x += t.Width
		}
	}
}

// paintSign draws line ln's sign in its column, two cells of it at most.
func (b *editorBody) paintSign(c gui.Canvas, ln int, baseline float32, th Theme, bg color.NRGBA) {
	l := b.e.layout
	if s := b.e.core.LineMarks(ln).Sign; s.Text != "" {
		t := fittedText(c, s.Text, l.monoFont(), signText*l.monoCell()+0.5)
		b.paintMarkText(c, t, s.Style, gui.Pt(padX, baseline), l.lineHeight(l.monoFont()), th, bg)
	}
}

// paintMarkText draws t, a sign or a note, with its baseline's start at at, on a row h high.
func (b *editorBody) paintMarkText(c gui.Canvas, t *gui.TextLayout, st style.Style, at gui.Point, h float32, th Theme, bg color.NRGBA) {
	bc, set := st.GetBackground()
	if fill, ok := b.markColor(bc, set, bg); ok {
		c.FillRect(gui.Rect{X: at.X, Y: at.Y - t.Ascent, W: t.Width, H: h}, gui.Solid(fill))
	}
	fc, set := st.GetForeground()
	ink, ok := b.markColor(fc, set, bg)
	if !ok {
		ink = th.Muted
	}
	c.DrawText(t, gui.Pt(at.X, at.Y-t.Ascent), gui.Solid(ink))
}

// fittedText is as much of text's first line as is no wider than w, no cluster cut in two.
func fittedText(c gui.Canvas, text string, f gui.Font, w float32) *gui.TextLayout {
	text, _, _ = strings.Cut(text, "\n")
	text = strings.TrimSuffix(text, "\r")
	if m := c.Text().Measure(text, f); m.Width() > w {
		n := 0 // the clusters that fit
		for n < len(m.Clusters) && m.X[n+1] <= w {
			n++
		}
		text = text[:m.Clusters[n]]
	}
	return c.Text().Layout(text, f, 0)
}
