package widget_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/yongjohnlee80/golib/highlight"
	"github.com/yongjohnlee80/golib/tui"
	"github.com/yongjohnlee80/golib/tui/style"
	"github.com/yongjohnlee80/golib/tui/widget/core"
	"github.com/yongjohnlee80/golib/tui/widget/editor"
)

var (
	markRed   = style.RGB(0xc0, 0x10, 0x10)
	markAmber = style.RGB(0xc0, 0x90, 0x10)
	markGrey  = style.RGB(0x70, 0x70, 0x70)
	markFind  = style.RGB(0x10, 0x10, 0xc0)
)

// markRoles are an error over a warning, as a host has them.
func markRoles(red style.Color) []editor.MarkRole {
	return []editor.MarkRole{
		{Name: "error", Sign: style.New().Foreground(red), Range: style.New().Background(red), Note: style.New().Foreground(red)},
		{Name: "warning", Sign: style.New().Foreground(markAmber), Range: style.New().Background(markAmber).Underline(true), Note: style.New().Foreground(markAmber)},
	}
}

func cellRGB(c style.Color) tui.CellColor {
	r, g, b, _ := c.RGBValues()
	return tui.CellColor{Kind: tui.CellColorRGB, R: r, G: g, B: b}
}

// markedEditor is a focused editor w×6 with the roles, and set, which sets owner's marks.
func markedEditor(t *testing.T, w int, text string, opts ...editor.EditorOption) (*harness, *editor.Editor, *shell, func(owner string, m editor.Marks)) {
	t.Helper()
	h, ed, sh := focusedEditor(t, w, 6, append([]editor.EditorOption{editor.WithCore(editor.CoreInitialText(text))}, opts...)...)
	h.onLoop(func() { ed.SetMarkRoles(markRoles(markRed)) })
	return h, ed, sh, func(owner string, m editor.Marks) {
		t.Helper()
		h.onLoop(func() {
			if b := ed.Core().Buffer(); !b.SetMarks(owner, b.Changes(), m) {
				t.Error("the marks were refused")
			}
		})
		h.barrier(sh)
	}
}

func span(role string, l1, b1, l2, b2 int) editor.Range {
	return editor.Range{From: editor.Place{Line: l1, Byte: b1}, To: editor.Place{Line: l2, Byte: b2}, Role: role}
}

func (h *harness) wantRows(want ...string) {
	h.t.Helper()
	for y, w := range want {
		if got := strings.TrimRight(h.row(y), " "); got != w {
			h.t.Fatalf("row %d %q, want %q:\n%s", y, got, w, h.grid())
		}
	}
}

// TestMarksArePainted: a sign left of the numbers, on its line's first row, the highest role's; ranges over
// the text's look, the higher role's over the other's; a point on its letter, and past a line's end on the
// cell after it; a note two cells past the end of its line's last row.
func TestMarksArePainted(t *testing.T) {
	h, ed, sh, set := markedEditor(t, 30, "alpha\nbravo charlie delta echo fox\ngolf",
		editor.WithEditorLineNumbers(true), editor.WithEditorWrap(core.WrapSoft))
	h.onLoop(func() { ed.SetSignColumn(true) })
	set("a", editor.Marks{
		Signs:  []editor.Sign{{Line: 0, Text: "W1!", Role: "warning"}, {Line: 1, Text: "한x", Role: "error"}, {Line: 2, Text: "?", Role: "nobody's"}},
		Ranges: []editor.Range{span("warning", 0, 0, 0, 4), span("error", 0, 2, 0, 3), span("error", 2, 4, 2, 4), span("warning", 2, 1, 2, 1), span("nobody's", 2, 0, 2, 4)},
		Notes:  []editor.Note{{Line: 1, Text: "too long\nand more", Role: "error"}, {Line: 2, Text: "unseen", Role: "nobody's"}},
	})
	set("b", editor.Marks{Signs: []editor.Sign{{Line: 0, Text: "E", Role: "error"}}})
	h.wantRows("E     1  alpha", "한    2  bravo charlie delta", "         echo fox  too long", "      3  golf")
	for _, c := range []struct {
		what   string
		x, y   int
		fg, bg *style.Color
		under  bool
	}{
		{"the sign", 0, 0, &markRed, nil, false},
		{"a warned letter", 9, 0, nil, &markAmber, true},
		{"one an error is on too: the error over it, the underline left", 11, 0, nil, &markRed, true},
		{"the letter after the range", 13, 0, nil, nil, false},
		{"the point's letter", 10, 3, nil, &markAmber, true},
		{"the cell past the line's end", 13, 3, nil, &markRed, false},
		{"the letter before it", 12, 3, nil, nil, false},
		{"the note", 19, 2, &markRed, nil, false},
	} {
		a := cellAttrs(h, c.x, c.y)
		if c.fg != nil && a.FG != cellRGB(*c.fg) || c.bg != nil && a.BG != cellRGB(*c.bg) || (a.Mask&tui.AttrUnderline != 0) != c.under {
			t.Errorf("%s (%d,%d): %s", c.what, c.x, c.y, cellLook(tui.Cell{Attrs: a}))
		}
		if c.fg == nil && c.bg == nil && (a.BG == cellRGB(markRed) || a.BG == cellRGB(markAmber)) {
			t.Errorf("%s (%d,%d) is marked: %s", c.what, c.x, c.y, cellLook(tui.Cell{Attrs: a}))
		}
	}
	// a theme's change gives the roles other colours, and no owner is asked
	h.onLoop(func() { ed.SetMarkRoles(markRoles(markGrey)) })
	h.barrier(sh)
	if a := cellAttrs(h, 11, 0); a.BG != cellRGB(markGrey) {
		t.Errorf("the roles' new look is not painted: %s", cellLook(tui.Cell{Attrs: a}))
	}
	// cleared, one owner's marks go and the other's stay
	set("b", editor.Marks{})
	h.wantRows("W1    1  alpha")
	h.onLoop(func() { ed.Core().Buffer().ClearMarks() })
	h.barrier(sh)
	h.wantRows("      1  alpha", "      2  bravo charlie delta", "         echo fox", "      3  golf")
}

// TestTheSignColumnIsTheHosts: it takes three cells when the host shows it, marks or none, with the numbers
// or without, and the caret and a click's place go with the text.
func TestTheSignColumnIsTheHosts(t *testing.T) {
	for _, numbers := range []bool{false, true} {
		h, ed, sh, set := markedEditor(t, 30, "alpha\ngolf", editor.WithEditorLineNumbers(numbers))
		at := func() (gutter, caret int) {
			h.onLoop(func() { gutter = ed.GutterWidth(); caret, _, _ = ed.Cursor() })
			return gutter, caret
		}
		g0, c0 := at()
		set("a", editor.Marks{Signs: []editor.Sign{{Line: 1, Text: "E", Role: "error"}}})
		if g, c := at(); g != g0 || c != c0 {
			t.Errorf("numbers %v: a sign moved the text, the gutter %d and the caret %d, from %d and %d", numbers, g, c, g0, c0)
		}
		h.onLoop(func() { ed.SetSignColumn(true) })
		h.barrier(sh)
		if g, c := at(); g != g0+3 || c != c0+3 {
			t.Errorf("numbers %v: with the column the gutter is %d and the caret at %d, want %d and %d", numbers, g, c, g0+3, c0+3)
		}
		if got := h.row(1); !strings.HasPrefix(got, "E ") || !strings.HasPrefix(got[g0+3:], "golf") {
			t.Errorf("numbers %v: row 1 is %q", numbers, got)
		}
		x := g0 + 3 + 2
		h.inject(tui.MouseEvent{Kind: tui.MousePress, Button: tui.MouseLeft, X: x, Y: 1}, tui.MouseEvent{Kind: tui.MouseRelease, Button: tui.MouseLeft, X: x, Y: 1})
		h.barrier(sh)
		if _, _, ln, col := edState(h, ed); ln != 1 || col != 2 {
			t.Errorf("numbers %v: a click on golf's l put the cursor at %d:%d", numbers, ln, col)
		}
		h.onLoop(func() { ed.SetSignColumn(false) })
		h.barrier(sh)
		if g, _ := at(); g != g0 {
			t.Errorf("numbers %v: without the column the gutter is %d, want %d", numbers, g, g0)
		}
	}
}

// TestAMarkedRangeIsUnderTheOverlayAndTheSelection: over the line's look, and under a find's marks and the
// selection.
func TestAMarkedRangeIsUnderTheOverlayAndTheSelection(t *testing.T) {
	selection := style.RGB(0x80, 0x80, 0xff)
	var syntax editor.SyntaxStyles
	syntax[highlight.Alert] = style.New().Background(markFind)
	h, ed, sh, set := markedEditor(t, 30, "kw marked",
		editor.WithCore(editor.CoreInitialText("kw marked"), editor.CoreSyntaxStyles(syntax),
			editor.CoreHighlighter(highlight.HighlighterFunc(func(_ string, previous highlight.State) ([]highlight.Span, highlight.State) {
				return nil, previous
			}))),
		editor.WithEditorStyles(core.TextInputStyles{Text: style.New(), Selection: style.New().Background(selection)}),
		editor.WithEditorLineStyle(func(int) (style.Style, bool) { return style.New().Background(markGrey), true }))
	h.onLoop(func() {
		ed.Core().SetHighlightOverlay(func(_ string, sem []highlight.Span) []highlight.Span {
			return append(sem, highlight.Span{Start: 3, End: 5, Style: highlight.Alert})
		})
	})
	set("a", editor.Marks{Ranges: []editor.Range{span("error", 0, 0, 0, 7)}})
	h.inject(key('v'))
	h.barrier(sh)
	for x, want := range map[int]style.Color{0: selection, 1: markRed, 3: markFind, 6: markRed, 7: markGrey} {
		if a := cellAttrs(h, x, 0); a.BG != cellRGB(want) {
			t.Errorf("cell %d: %s, want the background %v", x, cellLook(tui.Cell{Attrs: a}), want)
		}
	}
}

// TestANoteTakesNoRoomInTheText: with it the wrap, the caret at the line's end, a copy and a find are as
// without it. It is cut at the edge, and not drawn where fewer than eight cells are left.
func TestANoteTakesNoRoomInTheText(t *testing.T) {
	note := func(text string) editor.Marks {
		return editor.Marks{Notes: []editor.Note{{Line: 0, Text: text, Role: "error"}}}
	}
	for _, wrap := range []core.WrapMode{core.WrapNone, core.WrapSoft} {
		h, ed, sh, set := markedEditor(t, 20, "alpha\ngolf", editor.WithEditorWrap(wrap))
		state := func() (s string) {
			h.inject(key('$'))
			h.barrier(sh)
			h.onLoop(func() {
				x, y, _ := ed.Cursor()
				_, found := ed.Core().Find("needle", editor.TextPos{}, editor.FindOptions{})
				s = fmt.Sprint(x, y, found, ed.Core().Value(), ed.TopLine(), ed.Core().Buffer().Changes())
			})
			return s
		}
		was := state()
		set("a", note("a needle in this line"))
		if now := state(); now != was {
			t.Errorf("wrap %v: with the note %q, want %q", wrap, now, was)
		}
		h.wantRows("alpha  a needle in t", "golf")
		h.onLoop(func() { ed.SetValue("alpha bravo\nx") })
		set("a", note("unseen"))
		h.wantRows("alpha bravo", "x") // 7 cells left after the gap
	}
}

// TestMarksInTheRenderedView: a sign on the row its line is numbered on, a range on its letters; no note.
func TestMarksInTheRenderedView(t *testing.T) {
	h, ed, sh, set := markedEditor(t, 40, "# Title\n\nsome *text* here", editor.WithEditorLineNumbers(true))
	h.onLoop(func() { ed.SetSignColumn(true); ed.SetRenderer(mdRenderer()); ed.SetView(editor.ViewRendered) })
	h.barrier(sh)
	set("a", editor.Marks{
		Signs:  []editor.Sign{{Line: 2, Text: "E", Role: "error"}},
		Ranges: []editor.Range{span("error", 2, 6, 2, 10)},
		Notes:  []editor.Note{{Line: 2, Text: "unseen", Role: "error"}},
	})
	y := -1
	for i := range 6 {
		if strings.Contains(h.row(i), "some text here") {
			y = i
		}
	}
	if y < 0 {
		t.Fatalf("the view is not rendered:\n%s", h.grid())
	}
	if !strings.HasPrefix(h.row(y), "E     3") {
		t.Errorf("the sign is not beside line 3:\n%s", h.grid())
	}
	h.wantNotContains("unseen")
	x := strings.Index(h.row(y), "text")
	for i, want := range []bool{false, true, true, true, true, false} {
		if a := cellAttrs(h, x-1+i, y); (a.BG == cellRGB(markRed)) != want {
			t.Errorf("cell %d of %q: marked %v, want %v", i-1, "text", !want, want)
		}
	}
}

// TestTwoEditorsDrawTheirBuffersMarks: marks set while no editor shows the buffer are there when one does,
// and two that show it both draw them, each by its own roles.
func TestTwoEditorsDrawTheirBuffersMarks(t *testing.T) {
	b := editor.NewBuffer(editor.BufferText("alpha"))
	if !b.SetMarks("a", b.Changes(), editor.Marks{Ranges: []editor.Range{span("error", 0, 1, 0, 2)}}) {
		t.Fatal("refused")
	}
	var spans [2]string
	var cores [2]*editor.EditorCore
	for i := range cores {
		cores[i] = editor.NewEditorCore(editor.CoreBuffer(b))
	}
	cores[0].SetMarkRoles(markRoles(markRed))
	for i, c := range cores {
		for _, s := range c.LineMarks(0).Spans {
			spans[i] += fmt.Sprint(s.From, "-", s.To)
		}
	}
	if spans != [2]string{"1-2", ""} {
		t.Errorf("drawn %q, want the letter by the one with the role, and nothing by the other", spans)
	}
	cores[1].HandlePaste("xy")
	if got := cores[0].LineMarks(0).Spans; len(got) != 1 || got[0].From != 3 {
		t.Errorf("after an edit in the other editor: %v, want the letter two on", got)
	}
}

// TestAPlaceIsWhereItsLetterIsDrawn: past the gutter, on its wrapped row, by its bytes and not its clusters;
// none once it is scrolled away. A place outside the text is cut to it.
func TestAPlaceIsWhereItsLetterIsDrawn(t *testing.T) {
	h, ed, sh, _ := markedEditor(t, 16, "a\u0301한x\none two three\n"+strings.Repeat("y\n", 20),
		editor.WithEditorLineNumbers(true), editor.WithEditorWrap(core.WrapSoft))
	h.onLoop(func() { ed.SetSignColumn(true) }) // the gutter's nine cells, six of text beside the scroll indicator
	h.barrier(sh)
	at := func(line, b int) (r tui.Rect, ok bool) {
		h.onLoop(func() { r, ok = ed.PlaceRect(editor.Place{Line: line, Byte: b}) })
		return r, ok
	}
	for _, c := range []struct{ line, b, x, y int }{
		{0, 0, 9, 0}, {0, 1, 9, 0}, {0, 3, 10, 0}, {0, 6, 12, 0}, {0, 7, 13, 0}, {0, 99, 13, 0}, {1, 4, 9, 2}, {1, 8, 9, 3}, {-1, 5, 9, 0},
	} {
		if r, ok := at(c.line, c.b); !ok || r != (tui.Rect{X: c.x, Y: c.y, W: 1, H: 1}) {
			t.Errorf("%d:%d is at %v (%v), want %d,%d:\n%s", c.line, c.b, r, ok, c.x, c.y, h.grid())
		}
	}
	h.onLoop(func() { ed.SetTopLine(3) })
	h.barrier(sh)
	for _, line := range []int{0, 15} {
		if r, ok := at(line, 0); ok {
			t.Errorf("line %d, not in the view, is at %v", line, r)
		}
	}
	if r, ok := at(3, 0); !ok || r.Y != 0 {
		t.Errorf("the top line is at %v (%v)", r, ok)
	}
}
