package editor

import (
	"strings"
	"unicode"

	"github.com/yongjohnlee80/golib/indent"
	txt "github.com/yongjohnlee80/golib/tui/widget/internal/text"
)

// VIM EDITS — r{char}, J and gJ, ~, and the case and indent operators (g~ gu gU, > <) that M2's
// operators run over a motion or a text object.

// replaceChars is r{char}: count clusters from the cursor become char, the cursor on the last; a
// line break replaces them all with one break, the cursor at the new line's start. Fewer than
// count left: nothing changes.
func (c *EditorCore) replaceChars(char string, count int) {
	b := &c.buf
	cs := b.LineClusters(b.Ln)
	if b.Col+count > len(cs) {
		return
	}
	c.beginGroup()
	lo, hi := txt.Pos{Ln: b.Ln, Col: b.Col}, txt.Pos{Ln: b.Ln, Col: b.Col + count}
	b.DeleteRegion(lo, hi)
	b.Ln, b.Col = lo.Ln, lo.Col
	b.Anchor = nil
	if char == "\n" {
		b.InsertText("\n")
	} else {
		b.InsertText(strings.Repeat(char, count))
		b.Col--
	}
	c.clampNormal()
	c.edited()
}

// joinLines is J (gJ with raw): count lines, at least two, become one. J drops each joined line's
// leading blanks and puts one blank between, none when the line so far ends in a blank, the next
// is empty, or it starts with ')' (Neovim's nojoinspaces); gJ joins them as they are. A count past
// the text's end joins as many as there are; on the last line nothing changes. The cursor lands at
// the last join.
func (c *EditorCore) joinLines(count int, raw bool) {
	b := &c.buf
	n := min(max(count, 2)-1, len(b.Lines)-1-b.Ln)
	if n <= 0 {
		return
	}
	c.beginGroup()
	ln, at := b.Ln, 0
	b.Anchor = nil
	for range n {
		cur, next := b.Lines[ln], b.Lines[ln+1]
		cut := 0
		sep := ""
		if !raw {
			trimmed := strings.TrimLeft(next, " \t")
			cut = len(txt.Clusters(next)) - len(txt.Clusters(trimmed))
			next = trimmed
			if cur != "" && !strings.HasSuffix(cur, " ") && !strings.HasSuffix(cur, "\t") && next != "" && !strings.HasPrefix(next, ")") {
				sep = " "
			}
		}
		at = len(txt.Clusters(cur))
		if sep != "" { // first, so that the joined line's marks come onto its text (Vim's do_join)
			b.SpliceLine(ln, len(cur), len(cur), sep)
		}
		b.DeleteRegion(txt.Pos{Ln: ln, Col: len(txt.Clusters(cur + sep))}, txt.Pos{Ln: ln + 1, Col: cut})
	}
	b.Ln, b.Col = ln, at
	b.Anchor = nil
	c.clampNormal()
	c.edited()
}

// toggleCaseChars is ~: the case of count clusters from the cursor toggled, the cursor past them
// (on the line's last when they reach its end).
func (c *EditorCore) toggleCaseChars(count int) {
	b := &c.buf
	cs := b.LineClusters(b.Ln)
	if b.Col >= len(cs) {
		return
	}
	end := min(b.Col+count, len(cs))
	c.beginGroup()
	c.replaceRegion(txt.Pos{Ln: b.Ln, Col: b.Col}, txt.Pos{Ln: b.Ln, Col: end}, toggleCase(strings.Join(cs[b.Col:end], "")))
	b.Col = min(end, len(cs)-1)
	c.clampNormal()
	c.edited()
}

// replaceRegion puts text in place of [lo, hiEx), the cursor at lo.
func (c *EditorCore) replaceRegion(lo, hiEx txt.Pos, text string) {
	b := &c.buf
	b.DeleteRegion(lo, hiEx)
	b.Ln, b.Col = lo.Ln, lo.Col
	b.Anchor = nil
	b.InsertText(text)
	b.Ln, b.Col = lo.Ln, lo.Col
}

// The case transforms, rune by rune: a cluster's combining marks are runes that have no case,
// and stay as they are.
func toggleCase(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case unicode.IsUpper(r):
			return unicode.ToLower(r)
		case unicode.IsLower(r):
			return unicode.ToUpper(r)
		}
		return r
	}, s)
}

// caseOf is what a case operator does to text.
func caseOf(op Action) func(string) string {
	switch op {
	case ActLowerOp:
		return strings.ToLower
	case ActUpperOp:
		return strings.ToUpper
	}
	return toggleCase
}

// applyCase runs case operator op over r, the cursor at its start.
func (c *EditorCore) applyCase(op Action, r opRange) {
	b := &c.buf
	f := caseOf(op)
	c.beginGroup()
	if r.lines {
		for i := r.lo.Ln; i <= r.hiEx.Ln; i++ {
			b.SpliceLine(i, 0, len(b.Lines[i]), f(b.Lines[i]))
		}
		b.Ln = r.lo.Ln
	} else {
		c.replaceRegion(r.lo, r.hiEx, f(b.TextIn(r.lo, r.hiEx)))
	}
	c.clampNormal()
	c.edited()
}

// applyShift is > (dir 1) and < (dir -1) over every line r touches, linewise whatever the motion,
// the cursor on the first line's first non-blank. (An exclusive range never ends at a later
// line's start here: rangeOf has already moved such an end back, or made the range whole lines.)
func (c *EditorCore) applyShift(dir int, r opRange) { c.applyShiftN(dir, r, 1) }

// applyShiftN is applyShift by n units (Visual's 3>).
func (c *EditorCore) applyShiftN(dir int, r opRange, n int) {
	b := &c.buf
	last := r.hiEx.Ln
	unit := strings.Repeat(c.shiftUnit(), max(n, 1))
	c.beginGroup()
	for i := r.lo.Ln; i <= last; i++ {
		was := len(indent.Leading(b.Lines[i]))
		b.SpliceLine(i, 0, was, strings.TrimSuffix(shiftLine(b.Lines[i], unit, dir), b.Lines[i][was:]))
	}
	b.Ln, b.Col = r.lo.Ln, c.firstNonBlank(r.lo.Ln)
	b.Anchor = nil
	c.clampNormal()
	c.edited()
}

// shiftUnit is one level of indent for > and <: the editor's unit when the host set one, else the
// buffer's own (its first indented line's leading blanks), else a tab's width as spaces.
func (c *EditorCore) shiftUnit() string {
	if c.indentUnit != "" {
		return c.indentUnit
	}
	for _, l := range c.buf.Lines {
		if lead := indent.Leading(l); lead != "" && strings.TrimSpace(l) != "" {
			return lead
		}
	}
	return strings.Repeat(" ", tabCells)
}

// indentWidth is leading blanks' width in columns, a tab counting tabCells.
func indentWidth(lead string) int {
	w := 0
	for _, r := range lead {
		if r == '\t' {
			w += tabCells
		} else {
			w++
		}
	}
	return w
}

// shiftLine moves line's indent one unit's width in (dir 1) or out (dir -1), never below zero, and
// writes it again in the unit's style: tabs for each whole tab and spaces for the rest when the
// unit has a tab, else spaces. A blank line, or an unindented one going out, is left as it is.
func shiftLine(line, unit string, dir int) string {
	lead := indent.Leading(line)
	body := line[len(lead):]
	if body == "" {
		return line
	}
	w := indentWidth(lead)
	if dir < 0 && w == 0 {
		return line
	}
	w = max(0, w+dir*indentWidth(unit))
	if strings.Contains(unit, "\t") {
		return strings.Repeat("\t", w/tabCells) + strings.Repeat(" ", w%tabCells) + body
	}
	return strings.Repeat(" ", w) + body
}
