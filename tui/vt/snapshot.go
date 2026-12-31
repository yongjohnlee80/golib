package vt

import (
	"fmt"
	"unicode/utf8"

	"github.com/yongjohnlee80/golib/tui/internal/grapheme"
	"github.com/yongjohnlee80/golib/tui/style"
)

// Snapshot is the screen as the bytes that draw it: written to a new Screen of
// the same size and scrollback, they leave it showing the same cells, with the
// same scrollback, cursor, modes and title, so that the program's output can go
// on there. A host that keeps a program running while nobody watches gives it to
// whoever watches next.
//
// It can be taken after any byte: one taken in the middle of a sequence or of a
// character ends with its beginning. What is not on the screen
// it shows is left out: the alternate screen as it was left (its content, its
// saved cursor, its keyboard flags) while the primary is shown, what REP would
// repeat right after a change of size, and, with one or two rows alone, that the
// last was continued by one that is gone.
//
// Two cells come back a little different, and would be copied so: an erased one
// under a cursor that waits to wrap is a space, and a character that a selector
// made wide, left narrow by a change of size, loses its selector.
func (s *Screen) Snapshot() []byte {
	w := &snapshot{s: s}
	pri := append(s.hist.all(), s.pri.lines...)
	w.lines(pri)
	w.continued(&s.pri)
	w.saved(&s.pri)
	if s.buf == &s.alt {
		w.f("\x1b[0m\x1b[?47h\x1b[H")
		w.pen = Cell{}
		w.lines(s.alt.lines)
		w.continued(&s.alt)
		w.saved(&s.alt)
	}
	w.state()
	return append(w.out, s.p.Begun()...)
}

// snapshot writes a Screen out. pen is the pen the reader has by now.
type snapshot struct {
	s   *Screen
	out []byte
	pen Cell
	// region is that the scroll region is set by now: it is after the saved cursors and before the live one.
	region bool
}

func (w *snapshot) f(format string, args ...any) { w.out = fmt.Appendf(w.out, format, args...) }

// lines draws rows from the top, the rows that don't fit scrolling off as they did.
// The cursor is left anywhere, and the pen is the default's.
func (w *snapshot) lines(ls []line) {
	for i := range ls {
		w.row(ls[i].cells)
		if i+1 == len(ls) {
			break
		}
		w.setPen(Cell{}) // a row that scrolls in takes the pen's background
		if ls[i].wrapped {
			w.wrap(ls[i])
		} else {
			w.f("\r\n")
		}
	}
	w.setPen(Cell{})
}

// continued marks the shown screen's last row as one that goes on, where it once did in a
// row that is gone, or a change of size would break the lines after it otherwise. Only a
// character printed past its end does that: the last two rows are made a region, which
// that scrolls, and scrolled back; then what it cost is drawn again.
func (w *snapshot) continued(b *buffer) {
	last := len(b.lines) - 1
	if !b.lines[last].wrapped || last < 1 || last == 1 && b == &w.s.pri { // at the top, a row would go to the scrollback
		return
	}
	w.f("\x1b[%d;%dr\x1b[%dH", last, last+1, last+1)
	w.row(b.lines[last].cells)
	w.setPen(Cell{})
	w.wrap(b.lines[last])
	w.setPen(Cell{}) // the row that scrolls in takes its background
	w.f("\x1b[A\x1bM\r")
	w.row(b.lines[last-1].cells)
	w.setPen(Cell{})
	if b.lines[last-1].wrapped {
		w.wrap(b.lines[last-1])
	} else {
		w.f("\r\n")
	}
	w.row(b.lines[last].cells)
	w.setPen(Cell{})
	w.f("\x1b[r")
}

// row draws a blank row's cells. The cursor is in its first column.
func (w *snapshot) row(cells []Cell) {
	for col := 0; col < len(cells); {
		c := cells[col]
		if c.Content != "" {
			w.print(c, col+1 == len(cells))
			col += max(int(c.Width), 1)
			continue
		}
		n := 1 // blanks of one background: they were erased, not printed
		for col+n < len(cells) && cells[col+n].Content == "" && cells[col+n].BG == c.BG {
			n++
		}
		if !c.BG.IsDefault() {
			w.erase(c, n)
		}
		if col+n < len(cells) {
			w.f("\x1b[%dC", n)
		}
		col += n
	}
}

// wrap goes from a drawn row to the next one, which continues it: a character is printed
// past its end, as one was, and erased again. The cursor is in the next row's first column.
func (w *snapshot) wrap(ln line) {
	cols := len(ln.cells)
	last := ln.cells[cols-1]
	switch {
	case ln.pad && last == blank(last.BG): // a wide character did not fit in the last column
		w.f("\x1b[%dG\u3000", cols)
	case last.Content != "" || last.Width == 0: // printed just now: the wrap is pending
		w.f(" ")
	default: // erased since it wrapped
		w.f("\x1b[%dG  ", cols)
	}
	w.f("\r\x1b[2X")
	if last.Content == "" && last.Width != 0 && (!ln.pad || !last.BG.IsDefault()) {
		w.f("\x1b[A\x1b[%dG", cols)
		w.erase(last, 1)
		w.f("\x1b[B\r")
	}
}

// print prints a cell's cluster. A sequence before one that is not plain keeps it
// from joining the cluster before it, which it stood apart from. edge is that it stands
// in the last column: a character that a selector makes wide stays narrow only there. One
// that a change of size took elsewhere is printed without its selector, as narrow.
func (w *snapshot) print(c Cell, edge bool) {
	w.setPen(c)
	if c.Content[0] >= 0x80 {
		w.f("\x1b[%sm", penCodes(c))
	}
	text := c.Content
	if c.Width == 1 && !edge && grapheme.ClusterWidth(text, false) == 2 {
		_, n := utf8.DecodeRuneInString(text)
		text = text[:n]
	}
	w.out = append(w.out, text...)
}

// erase blanks n cells at the cursor in c's background, and leaves the cursor.
func (w *snapshot) erase(c Cell, n int) {
	w.setPen(Cell{BG: c.BG})
	w.f("\x1b[%dX", n)
}

func (w *snapshot) setPen(c Cell) {
	c = Cell{Attr: c.Attr, FG: c.FG, BG: c.BG}
	if c != w.pen {
		w.f("\x1b[%sm", penCodes(c))
		w.pen = c
	}
}

// penCodes is the SGR that sets c's look from any other.
func penCodes(c Cell) string {
	b := []byte("0")
	for _, a := range []struct {
		at   Attr
		code int
	}{{AttrBold, 1}, {AttrFaint, 2}, {AttrItalic, 3}, {AttrUnderline, 4}, {AttrBlink, 5}, {AttrReverse, 7}, {AttrInvisible, 8}, {AttrStrike, 9}} {
		if c.Attr&a.at != 0 {
			b = fmt.Appendf(b, ";%d", a.code)
		}
	}
	return string(appendColor(appendColor(b, c.FG, 30), c.BG, 40))
}

// appendColor adds colour c, base 30 for the foreground's codes and 40 for the background's.
func appendColor(b []byte, c style.Color, base int) []byte {
	if n, ok := c.ANSIIndex(); ok {
		if n >= 8 {
			return fmt.Appendf(b, ";%d", base+60+n-8)
		}
		return fmt.Appendf(b, ";%d", base+n)
	}
	if n, ok := c.ANSI256Index(); ok {
		return fmt.Appendf(b, ";%d;5;%d", base+8, n)
	}
	if r, g, bl, ok := c.RGBValues(); ok {
		return fmt.Appendf(b, ";%d;2;%d;%d;%d", base+8, r, g, bl)
	}
	return b
}

// saved gives the shown screen its DECSC slot and its stack of keyboard flags.
func (w *snapshot) saved(b *buffer) {
	for _, flags := range b.kbd {
		w.f("\x1b[>%du", flags)
	}
	if !b.hasSaved {
		return
	}
	w.cursor(b.saved, b)
	w.f("\x1b7\x1b[?6l\x1b(B\x1b)B\x0f\x1b[0m")
	w.pen = Cell{}
	if row, col := min(b.saved.row, w.s.rows-1), w.s.cols-1; b.saved.wrapNext && b.lines[row].cells[col] == blank(b.lines[row].cells[col].BG) {
		w.f("\x1b[%d;%dH", row+1, col+1) // what cursor printed there
		w.erase(b.lines[row].cells[col], 1)
	}
}

// cursor puts the cursor where c is, with all that DECSC saves with it. b is the shown
// buffer, whose last cell is printed again when a wrap is pending after it.
func (w *snapshot) cursor(c cursor, b *buffer) {
	top := 0
	if c.origin {
		w.f("\x1b[?6h")
		if w.region {
			top = w.s.top // rows are counted from it
		}
	}
	row, col := min(c.row, w.s.rows-1), min(c.col, w.s.cols-1)
	cell := b.lines[row].cells[col]
	if c.wrapNext && cell.Width == 0 && col > 0 {
		col--
		cell = b.lines[row].cells[col]
	}
	w.f("\x1b[%d;%dH", row-top+1, col+1)
	if c.wrapNext {
		if cell.Content == "" { // erased since: only a printed character leaves a wrap pending, so it is a space
			cell.Content = " "
		}
		w.print(cell, true)
	}
	w.setPen(c.pen)
	for i, set := range c.charsets {
		w.f("\x1b%c%c", "()"[i], map[charset]byte{csASCII: 'B', csDEC: '0', csUK: 'A'}[set])
	}
	w.f("%c", []byte{0x0f, 0x0e}[c.gl])
}

// state sets what is left: the region, the tab stops, the modes, the title, the cursor.
func (w *snapshot) state() {
	s := w.s
	if s.top != 0 || s.bot != s.rows-1 {
		w.f("\x1b[%d;%dr", s.top+1, s.bot+1)
		w.region = true
	}
	w.tabs()
	w.f("\x1b]2;%s\x1b\\", s.title)
	m := s.modes
	set := func(n int, on bool) {
		if on {
			w.f("\x1b[?%dh", n)
		}
	}
	set(1, m.AppCursor)
	set(66, m.AppKeypad)
	set(1004, m.FocusEvents)
	set(1006, m.MouseSGR)
	set(2004, m.BracketedPaste)
	set(map[MouseMode]int{MouseX10: 9, MouseClick: 1000, MouseDrag: 1002, MouseMotion: 1003}[m.Mouse], m.Mouse != MouseOff)
	w.f("\x1b[%d q", map[CursorShape]int{CursorDefault: 0, CursorBlock: 2, CursorUnderline: 4, CursorBar: 6}[s.shape])
	set(12, m.CursorBlink)
	if !m.CursorVisible {
		w.f("\x1b[?25l")
	}
	// Those that change what printing does come after the last cell is drawn.
	late := func() {
		if !m.Autowrap {
			w.f("\x1b[?7l")
		}
		if m.Insert {
			w.f("\x1b[4h")
		}
		if m.NewLine {
			w.f("\x1b[20h")
		}
		set(2026, m.Synchronized)
	}
	if !w.again(late) {
		w.cursor(s.cur, s.buf)
		late()
	}
}

// again ends the snapshot by printing the last character once more, where the program
// has just printed one: what it writes next may join it (an accent, the rest of an
// emoji), or repeat it. Nothing can follow that. It reports whether it did.
func (w *snapshot) again(late func()) bool {
	s := w.s
	if !s.last.ok || s.cur.origin && (s.last.row < s.top || s.last.row > s.bot) {
		return false
	}
	cell := s.buf.lines[s.last.row].cells[s.last.col]
	at := s.cur
	at.row, at.col, at.wrapNext = s.last.row, s.last.col, false
	w.cursor(at, s.buf)
	late()
	if s.modes.Insert {
		// Printing makes room again, for the first code point: a selector that widens it takes the next cell.
		_, n := utf8.DecodeRuneInString(cell.Content)
		w.f("\x1b[%dP", grapheme.ClusterWidth(cell.Content[:n], false))
	}
	w.print(cell, s.last.col == s.cols-1)
	return true
}

// tabs sets the stops that are not the usual ones.
func (w *snapshot) tabs() {
	usual := true
	for i, on := range w.s.tabs {
		usual = usual && on == (i > 0 && i%8 == 0)
	}
	if usual {
		return
	}
	w.f("\x1b[3g")
	for i, on := range w.s.tabs {
		if on {
			w.f("\x1b[%dG\x1bH", i+1)
		}
	}
}
