package terminal

import (
	"strings"
	"testing"

	"github.com/yongjohnlee80/golib/tui/vt"
)

// TestCopyAndSearchCrossIntoTheScrollback: what is selected, and what a search finds, is
// the same whether the text stands on the screen or has scrolled off it in part, with
// wide and joined characters and with a line that is wrapped just where the two meet.
func TestCopyAndSearchCrossIntoTheScrollback(t *testing.T) {
	text := "first 日本語 line\r\n" + strings.Repeat("日本e\u0301한 wrapped ", 6) + "end\r\n\x1b[31mred 👩‍💻 needle\x1b[0m\r\nlast 日"
	const cols = 17
	on := func(rows int) *Terminal {
		term := NewTerminal()
		term.rows, term.cols = rows, cols
		term.scr = vt.New(rows, cols)
		term.scr.Write([]byte(text))
		return term
	}
	whole := on(30)
	if whole.scr.Scrollback() != 0 {
		t.Fatal("the tall screen has scrolled")
	}
	row, _, _, _ := whole.scr.Cursor()
	lines := row + 1
	met := false
	for rows := 1; rows < lines; rows++ {
		short := on(rows)
		sb := short.scr.Scrollback()
		if sb != lines-rows {
			t.Fatalf("%d rows: %d lines have scrolled off, want %d", rows, sb, lines-rows)
		}
		met = met || short.wrapped(sb-1)
		for l0 := range lines {
			for l1 := l0; l1 < lines; l1++ {
				for _, n := range []normalState{
					{visual: visualLine, aLine: l0, line: l1},
					{visual: visualChar, aLine: l0, aCol: 3, line: l1, col: 9},
				} {
					if got, want := n.selection(short), n.selection(whole); got != want {
						t.Fatalf("%d rows, lines %d to %d: %q, on one screen %q", rows, l0, l1, got, want)
					}
				}
			}
		}
		for _, q := range []string{"日", "本", "한 w", "needle", "end", "last"} {
			for _, back := range []bool{false, true} {
				a, b := normalState{line: 2}, normalState{line: 2}
				for range 8 {
					a.search(short, q, back)
					b.search(whole, q, back)
					if a.line != b.line || a.col != b.col {
						t.Fatalf("%d rows, %q: at %d,%d, on one screen %d,%d", rows, q, a.line, a.col, b.line, b.col)
					}
				}
			}
		}
	}
	if !met {
		t.Error("no wrapped line stood across the two")
	}
}
