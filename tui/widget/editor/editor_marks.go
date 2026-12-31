package editor

import (
	"slices"
	"strings"

	"github.com/yongjohnlee80/golib/tui"
	"github.com/yongjohnlee80/golib/tui/style"
	txt "github.com/yongjohnlee80/golib/tui/widget/internal/text"
)

// AN EDITOR'S MARKS — how one editor draws its buffer's marks (marks.go): its roles, its sign column, and
// what of a line is marked, worked out for the lines it paints.

// MarkShower draws the marks of the buffer it shows (Buffer.SetMarks).
type MarkShower interface {
	SetMarkRoles(roles []MarkRole)
	SetSignColumn(on bool)
}

// Placer says where a place in the text it shows is, for a popup beside it (core.PopupHost's OpenPopupAt).
type Placer interface {
	PlaceRect(p Place) (tui.Rect, bool)
}

// MarkRole is a role's looks, each over what is under it: a sign's, a range's, a note's.
type MarkRole struct {
	Name              string
	Sign, Range, Note style.Style
}

// signCells is the sign column: two cells, and a gap of one.
const (
	signText  = 2
	signCells = signText + 1
)

// SetMarkRoles sets the roles the editor draws, and their looks. The first ranks highest: its sign is the
// one a line shows, and its look is over another's where two ranges meet. A role not listed is not drawn.
func (c *EditorCore) SetMarkRoles(roles []MarkRole) {
	c.markRoles = slices.Clone(roles)
	c.markDirty()
}

// rank is role's place in the roles, the highest 0; ok is false for one that is not drawn.
func (c *EditorCore) rank(role string) (int, bool) {
	i := slices.IndexFunc(c.markRoles, func(r MarkRole) bool { return r.Name == role })
	return i, i >= 0
}

// MarksAt is what is marked on line in the buffer shown, the highest role first, and the roles that are
// not drawn last; among equals as Buffer.MarksAt has them.
func (c *EditorCore) MarksAt(line int) Marks {
	m := c.Buffer().MarksAt(line)
	by := func(a, b string) int {
		at := func(role string) int {
			if i, ok := c.rank(role); ok {
				return i
			}
			return len(c.markRoles)
		}
		return at(a) - at(b)
	}
	slices.SortStableFunc(m.Signs, func(a, b Sign) int { return by(a.Role, b.Role) })
	slices.SortStableFunc(m.Ranges, func(a, b Range) int { return by(a.Role, b.Role) })
	slices.SortStableFunc(m.Notes, func(a, b Note) int { return by(a.Role, b.Role) })
	return m
}

// LineMarks is what an editor draws of the marks on one line.
type LineMarks struct {
	Sign  StyledText   // the highest role's; no Text for none
	Spans []StyledSpan // the lowest role first: each is laid over those before it
	Notes []StyledText // the highest role first
}

// StyledText is a sign's or a note's text and its look.
type StyledText struct {
	Text  string
	Style style.Style
}

// StyledSpan is clusters [From, To) of a line and the look over them. One that starts at the line's end is
// of the cell after the text.
type StyledSpan struct {
	From, To int
	Style    style.Style
}

// LineMarks is what to draw of the marks on line ln of the buffer shown.
func (c *EditorCore) LineMarks(ln int) LineMarks {
	var d LineMarks
	if len(c.hostMarks.owners) == 0 || len(c.markRoles) == 0 || ln < 0 || ln >= len(c.buf.Lines) {
		return d
	}
	m := c.MarksAt(ln)
	for _, g := range m.Signs {
		if i, ok := c.rank(g.Role); ok {
			d.Sign = StyledText{g.Text, c.markRoles[i].Sign}
			break
		}
	}
	for _, n := range m.Notes {
		if i, ok := c.rank(n.Role); ok {
			text, _, _ := strings.Cut(n.Text, "\n")
			d.Notes = append(d.Notes, StyledText{strings.TrimSuffix(text, "\r"), c.markRoles[i].Note})
		}
	}
	if len(m.Ranges) == 0 {
		return d
	}
	at := []int{0} // where each cluster starts, and the last ends
	for _, cl := range c.buf.LineClusters(ln) {
		at = append(at, at[len(at)-1]+len(cl))
	}
	n := len(at) - 1
	for _, r := range slices.Backward(m.Ranges) {
		i, ok := c.rank(r.Role)
		if !ok {
			continue
		}
		s := StyledSpan{0, n, c.markRoles[i].Range}
		if r.From.Line == ln { // back to the start of the cluster the edge is in
			s.From, ok = slices.BinarySearch(at, r.From.Byte)
			if !ok {
				s.From--
			}
		}
		switch {
		case r.From == r.To: // a point, or the line's end
			s.To = s.From + 1
		case r.To.Line == ln: // on to the end of the one it is in
			s.To, _ = slices.BinarySearch(at, r.To.Byte)
		}
		if s.From < s.To {
			d.Spans = append(d.Spans, s)
		}
	}
	return d
}

// styleAt is st with the spans over cluster col laid on it.
func (d *LineMarks) styleAt(col int, st style.Style) style.Style {
	for _, s := range d.Spans {
		if col >= s.From && col < s.To {
			st = s.Style.Inherit(st)
		}
	}
	return st
}

// SetMarkRoles sets the roles the Editor draws of its buffer's marks (EditorCore.SetMarkRoles).
func (e *Editor) SetMarkRoles(roles []MarkRole) { e.core.SetMarkRoles(roles) }

// MarksAt is what is marked on line, the highest role first (EditorCore.MarksAt).
func (e *Editor) MarksAt(line int) Marks { return e.core.MarksAt(line) }

// SetSignColumn shows or hides the column of signs, left of the line numbers. It is the host's to turn on,
// and does not come and go with the marks: the text would move sideways as one types.
func (e *Editor) SetSignColumn(on bool) {
	if e.cells.signs != on {
		e.cells.signs = on
		e.RequestLayout()
		e.MarkDirty()
	}
}

// TextPosAt is place p of the shown text by its line and cluster, cut to the text: the cluster its byte is
// in, or the line's end.
func (c *EditorCore) TextPosAt(p Place) TextPos {
	at := TextPos{Line: min(max(p.Line, 0), len(c.buf.Lines)-1)}
	if p.Line != at.Line {
		if p.Line > at.Line {
			at.Col = len(c.buf.LineClusters(at.Line))
		}
		return at
	}
	end := 0
	for _, cl := range c.buf.LineClusters(at.Line) {
		if end += len(cl); p.Byte < end {
			break
		}
		at.Col++
	}
	return at
}

// PlaceRect is the cell place p of the text is drawn at now, in the Editor's own frame. ok is false when it
// is scrolled out of the view, or a document view is drawn in the text's place.
func (e *Editor) PlaceRect(p Place) (r tui.Rect, ok bool) {
	if e.doc.Shown() {
		return r, false
	}
	l, b, at := &e.cells, &e.core.buf, e.core.TextPosAt(p)
	x, y, ok := e.rowMap().caret(l.top, l.left, at.Line, at.Col, b.CellsAt(at.Line, at.Col, e.width))
	if !ok || x < 0 || x >= l.w || y < 0 || y >= l.h {
		return r, false
	}
	return tui.Rect{X: l.gutter + x, Y: y + e.headerRows(), W: 1, H: 1}, true
}

// noteRoom is the least a note is drawn in, and noteGap the cells between the text and it.
const (
	noteRoom = 8
	noteGap  = 2
)

// renderSign paints line ln's sign on row y of the gutter.
func (e *Editor) renderSign(s tui.Surface, y, ln int) {
	if !e.cells.signs {
		return
	}
	if g := e.core.LineMarks(ln).Sign; g.Text != "" {
		text, _, _ := strings.Cut(g.Text, "\n")
		drawCells(s, 0, min(signText, e.cells.gutter), y, text, g.Style.Inherit(e.cells.styles.Text))
	}
}

// drawCells draws text from cell x up to cell end, no cluster cut in two, and is where it ended. A cell
// before the surface's first is not drawn.
func drawCells(s tui.Surface, x, end, y int, text string, st style.Style) int {
	for _, cl := range txt.Clusters(text) {
		if cl == "\t" {
			cl = " "
		}
		w := s.StringWidth(cl)
		if w <= 0 {
			continue // a control character has no cell
		}
		if x+w > end {
			break
		}
		if x >= 0 {
			s.SetCell(x, y, cl, st)
		}
		x += w
	}
	return x
}

// lineEnd paints what is marked past line ln's text, which ends at cell x of row y: a point at its end, then
// its notes, up to cell w. It is where the row's paint now ends.
func (p *textPaint) lineEnd(x, y, w, ln int) int {
	d := p.lineMarks(ln)
	if len(d.Spans) == 0 && len(d.Notes) == 0 {
		return x
	}
	under := p.e.cells.styles.Text
	if ls, ok := p.lineLook(ln); ok {
		under = ls.Inherit(under)
	}
	end := x
	n := len(p.e.core.buf.LineClusters(ln))
	if x >= 0 && x < w && slices.ContainsFunc(d.Spans, func(s StyledSpan) bool { return s.From == n }) {
		p.s.SetCell(x, y, " ", d.styleAt(n, under))
		end = x + 1
	}
	for _, note := range d.Notes {
		if w-(x+noteGap) < noteRoom {
			break
		}
		x = drawCells(p.s, x+noteGap, w, y, note.Text, note.Style.Inherit(under))
		end = x
	}
	return end
}

// lineMarks is what is marked on line ln, asked once while the paint is on it.
func (p *textPaint) lineMarks(ln int) *LineMarks {
	if ln != p.marksLn {
		p.marks, p.marksLn = p.e.core.LineMarks(ln), ln
		p.over = nil
		if len(p.marks.Spans) > 0 {
			p.over = p.e.core.OverlayStyles(ln)
		}
	}
	return &p.marks
}
