package widget

import (
	"image/color"
	"slices"
	"testing"

	"github.com/yongjohnlee80/golib/gui"
	"github.com/yongjohnlee80/golib/highlight"
	"github.com/yongjohnlee80/golib/tui"
	"github.com/yongjohnlee80/golib/tui/style"
	"github.com/yongjohnlee80/golib/tui/widget/core"
	"github.com/yongjohnlee80/golib/tui/widget/editor"
)

var (
	markRed  = color.NRGBA{R: 200, A: 0xff}
	markBlue = color.NRGBA{B: 200, A: 0xff}
)

// markedEditor is an editor w×h cells over text, with an error's role over a hint's, and set, which sets
// the marks.
func markedEditor(t *testing.T, w, h int, text string, opts ...EditorOption) (*edHarness, func(m editor.Marks)) {
	t.Helper()
	hh := startEditor(t, w, h, append([]EditorOption{WithCore(editor.CoreInitialText(text)), WithRenderer(NewMarkdownRenderer())}, opts...)...)
	red, blue := style.RGB(200, 0, 0), style.RGB(0, 0, 200)
	hh.onLoop(func() {
		hh.e.SetMarkRoles([]editor.MarkRole{
			{Name: "error", Sign: style.New().Foreground(red), Range: style.New().Background(red), Note: style.New().Foreground(red)},
			{Name: "hint", Sign: style.New().Foreground(blue), Range: style.New().Foreground(blue).Underline(true)},
		})
	})
	return hh, func(m editor.Marks) {
		t.Helper()
		hh.onLoop(func() {
			if b := hh.e.Core().Buffer(); !b.SetMarks("a", b.Changes(), m) {
				t.Error("the marks were refused")
			}
		})
	}
}

func span(role string, line, from, to int) editor.Range {
	return editor.Range{From: editor.Place{Line: line, Byte: from}, To: editor.Place{Line: line, Byte: to}, Role: role}
}

// inColour is the painted rects, or texts, of a colour.
func inColour(rc *gui.RecordingCanvas, op string, col color.NRGBA) (out []gui.PaintCall) {
	for _, c := range rc.Calls {
		if c.Op == op && c.Brush.Color == col {
			out = append(out, c)
		}
	}
	return out
}

func near(a, b float32) bool { return a-b < 0.6 && b-a < 0.6 }

// TestTheWindowDrawsMarks: a range's background under its letters and an underline under its; a point at a
// line's end on the cell after it; a note two cells past the end; the highest role's sign at the gutter's
// left, on its line's row.
func TestTheWindowDrawsMarks(t *testing.T) {
	h, set := markedEditor(t, 60, 8, "alpha\nbravo\ngolf", WithLineNumbers(true))
	h.onLoop(func() { h.e.SetSignColumn(true) })
	set(editor.Marks{
		Signs:  []editor.Sign{{Line: 1, Text: "H", Role: "hint"}, {Line: 1, Text: "Err", Role: "error"}},
		Ranges: []editor.Range{span("error", 0, 1, 3), span("hint", 1, 0, 2), span("error", 2, 4, 4)},
		Notes:  []editor.Note{{Line: 1, Text: "a note", Role: "error"}},
	})
	rc := h.paint()
	at := func(line, col int) gui.Rect { // where the text has (line, col), in the view
		var r gui.Rect
		h.onLoop(func() { r, _ = h.e.layout.caretAt(line, col); r.X += h.e.layout.textX(); r.Y += h.e.layout.padY() })
		return r
	}
	var cell float32
	h.onLoop(func() { cell = h.e.layout.monoCell() })
	fills := inColour(rc, "FillRect", markRed)
	if len(fills) != 2 {
		t.Fatalf("%d red rects, want the range's and the line's end's: %+v", len(fills), fills)
	}
	if a, b := at(0, 1), at(0, 3); !near(fills[0].Rect.X, a.X) || !near(fills[0].Rect.W, b.X-a.X) || !near(fills[0].Rect.Y, a.Y) {
		t.Errorf("the range is at %+v, want from %+v to %+v", fills[0].Rect, a, b)
	}
	if a := at(2, 4); !near(fills[1].Rect.X, a.X) || !near(fills[1].Rect.W, cell) || !near(fills[1].Rect.Y, a.Y) {
		t.Errorf("the line's end is marked at %+v, want at %+v, a cell wide", fills[1].Rect, a)
	}
	if u := inColour(rc, "FillRect", markBlue); len(u) != 1 || u[0].Rect.H > 3 || !near(u[0].Rect.W, at(1, 2).X-at(1, 0).X) || u[0].Rect.Y <= at(1, 0).Y+at(1, 0).H/2 {
		t.Errorf("the underline is %+v", u)
	}
	texts := inColour(rc, "DrawText", markRed)
	if len(texts) != 2 {
		t.Fatalf("%d red texts, want the note and the sign: %+v", len(texts), texts)
	}
	slices.SortFunc(texts, func(a, b gui.PaintCall) int { return int(a.Rect.X - b.Rect.X) })
	if s := texts[0]; !near(s.Rect.X, padX) || s.Rect.W > 2*cell+1 || s.Rect.W < cell+1 || !near(s.Rect.Y, at(1, 0).Y) && s.Rect.Y < at(1, 0).Y-2 {
		t.Errorf("the sign is at %+v, want two cells at the left of line 2's row, %+v", s.Rect, at(1, 0))
	}
	if n, a := texts[1], at(1, 5); !near(n.Rect.X, a.X+2*cell) {
		t.Errorf("the note is at %+v, want two cells past %+v", n.Rect, a)
	}
	if len(inColour(rc, "DrawText", markBlue)) != 0 {
		t.Error("the hint's sign is drawn beside the error's")
	}
}

// TestTheWindowsSignColumn: three cells of the gutter, with the numbers or without, which marks alone never
// move; the caret and a click go with the text.
func TestTheWindowsSignColumn(t *testing.T) {
	for _, numbers := range []bool{false, true} {
		h, set := markedEditor(t, 60, 8, "alpha\ngolf", WithLineNumbers(numbers))
		x := func() (g float32) { h.paint(); h.onLoop(func() { g = h.e.layout.textX() }); return g }
		was := x()
		set(editor.Marks{Signs: []editor.Sign{{Line: 1, Text: "E", Role: "error"}}})
		if now := x(); now != was {
			t.Errorf("numbers %v: a sign moved the text from %v to %v", numbers, was, now)
		}
		if n := len(inColour(h.paint(), "DrawText", markRed)); n != 0 {
			t.Errorf("numbers %v: %d signs drawn with no column", numbers, n)
		}
		h.onLoop(func() { h.e.SetSignColumn(true) })
		var cell float32
		now := x()
		h.onLoop(func() { cell = h.e.layout.monoCell() })
		if !near(now-was, 3*cell) {
			t.Errorf("numbers %v: the column moved the text by %v, want three cells of %v", numbers, now-was, cell)
		}
		rc, gutter, want := h.paint(), 0, 1 // the sign, and the two lines' numbers
		if numbers {
			want = 3
		}
		for _, c := range rc.Calls {
			if c.Op == "DrawText" && c.Rect.X+c.Rect.W < now {
				gutter++
			}
		}
		if n := len(inColour(rc, "DrawText", markRed)); n != 1 || gutter != want {
			t.Errorf("numbers %v: %d signs drawn, want one, among %d texts in the gutter, want %d", numbers, n, gutter, want)
		}
		h.clickAt(h.caretPoint(1, 2))
		if ln, col := h.line(); ln != 1 || col != 2 {
			t.Errorf("numbers %v: a click on golf's l put the cursor at %d:%d", numbers, ln, col)
		}
	}
}

// TestTheWindowsMarksAreUnderTheSelectionAndTheOverlay, in Raw and in Rendered, where no note is drawn.
func TestTheWindowsMarksAreUnderTheSelectionAndTheOverlay(t *testing.T) {
	h, set := markedEditor(t, 60, 8, "alpha beta")
	var st editor.SyntaxStyles
	st[highlight.Alert] = style.New().Background(style.RGB(0, 200, 0)).Foreground(style.RGB(0, 200, 0))
	h.onLoop(func() {
		h.e.core.SetSyntaxStyles(st)
		h.e.core.SetFind("beta", editor.FindOptions{})
	})
	set(editor.Marks{Ranges: []editor.Range{span("error", 0, 0, 10)}, Notes: []editor.Note{{Text: "unseen", Role: "error"}}})
	h.keys(tui.KeyEvent{Code: 'v', Text: "v"})
	for _, view := range []editor.EditorView{editor.ViewRaw, editor.ViewRendered} {
		h.onLoop(func() { h.e.SetView(view) })
		rc := h.paint()
		var sel color.NRGBA
		h.onLoop(func() { sel = selColor(h.e.layout.th) })
		last := func(ok func(c gui.PaintCall) bool) int {
			for i, c := range slices.Backward(rc.Calls) {
				if ok(c) {
					return i
				}
			}
			return -1
		}
		fill := func(col color.NRGBA) func(c gui.PaintCall) bool {
			return func(c gui.PaintCall) bool { return c.Op == "FillRect" && c.Brush.Color == col }
		}
		mark, selected := last(fill(markRed)), last(fill(sel))
		found := last(func(c gui.PaintCall) bool {
			return c.Op == "FillRect" && c.Brush.Color.G == 200 && c.Brush.Color.R == 0
		})
		// a find in Raw is in its letters' colour, over any background
		if mark < 0 || selected < mark || view == editor.ViewRendered && found < mark {
			t.Errorf("view %v: the mark is painted at %d, the selection at %d, the find at %d; want it first", view, mark, selected, found)
		}
		if n := len(inColour(rc, "DrawText", markRed)); (n == 1) != (view == editor.ViewRaw) {
			t.Errorf("view %v: %d notes drawn", view, n)
		}
	}
}

// TestTheWindowsNoteIsCutAtTheEdge, and not drawn where fewer than eight cells are left. A wrapped line has
// it on its last row.
func TestTheWindowsNoteIsCutAtTheEdge(t *testing.T) {
	h, set := markedEditor(t, 28, 8, "alpha bravo\nalpha bravo charlie delta")
	h.onLoop(func() { h.e.SetWrap(core.WrapSoft) })
	set(editor.Marks{Notes: []editor.Note{{Line: 0, Text: "a long note that has no room", Role: "error"}, {Line: 1, Text: "a last note", Role: "error"}}})
	texts := inColour(h.paint(), "DrawText", markRed)
	if len(texts) != 2 {
		t.Fatalf("%d notes drawn, want two: %+v", len(texts), texts)
	}
	var right, row float32
	h.onLoop(func() {
		right = h.e.layout.textX() + h.e.layout.width
		r, _ := h.e.layout.caretAt(1, 25)
		row = r.Y + h.e.layout.padY()
	})
	for _, n := range texts {
		if n.Rect.X+n.Rect.W > right+0.5 {
			t.Errorf("a note ends at %v, past the text's edge at %v", n.Rect.X+n.Rect.W, right)
		}
	}
	if y := texts[1].Rect.Y; y < row-2 || y > row+8 {
		t.Errorf("the wrapped line's note is at %v, want on its last row, %v", y, row)
	}
	h.onLoop(func() { h.e.SetValue("alpha bravo charlie d") })
	set(editor.Marks{Notes: []editor.Note{{Text: "unseen", Role: "error"}}})
	if n := len(inColour(h.paint(), "DrawText", markRed)); n != 0 {
		t.Errorf("%d notes drawn in under eight cells", n)
	}
}

// TestTheWindowSaysWhereAPlaceIs: the cells its letter is drawn in, in the Editor's frame, and none once it
// is scrolled away.
func TestTheWindowSaysWhereAPlaceIs(t *testing.T) {
	h, _ := markedEditor(t, 60, 6, "alpha\nbravo\n1\n2\n3\n4\n5\n6\n7\n8\n9\n10\n11\n12", WithLineNumbers(true))
	place := func(line, b int) (r tui.Rect, ok bool) {
		h.onLoop(func() { r, ok = h.e.PlaceRect(editor.Place{Line: line, Byte: b}) })
		return r, ok
	}
	var x, top, bottom float32 // bravo's v, in the body's pixels
	h.onLoop(func() {
		r, _ := h.e.layout.caretAt(1, 3)
		x, top = h.e.layout.textX()+r.X, h.e.layout.padY()+r.Y
		bottom = top + r.H
	})
	ox, oy := h.bodyOrigin()
	r, ok := place(1, 3)
	if !ok || r.X != ox+int(x/cellW) || r.Y != oy+int(top/cellH) || float32(r.Y+r.H-oy)*cellH < bottom || float32(r.Y+r.H-1-oy)*cellH >= bottom {
		t.Errorf("bravo's v is at %v (%v), want over %v,%v to %v pixels, from cell %d,%d", r, ok, x, top, bottom, ox, oy)
	}
	h.onLoop(func() { h.e.SetTopLine(6) })
	h.paint()
	if r, ok := place(0, 0); ok {
		t.Errorf("a line above the view is at %v", r)
	}
	if _, ok := place(7, 0); !ok {
		t.Error("a line in the view is nowhere")
	}
}
