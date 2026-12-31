package editor

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	txt "github.com/yongjohnlee80/golib/tui/widget/internal/text"
)

// marked is a core over text with one owner's marks.
func marked(t *testing.T, text string, m Marks) *EditorCore {
	t.Helper()
	c := NewEditorCore(CoreModal(true), CoreInitialText(text))
	setMarks(t, c, "o", m)
	return c
}

func setMarks(t *testing.T, c *EditorCore, owner string, m Marks) {
	t.Helper()
	if b := c.Buffer(); !b.SetMarks(owner, b.Changes(), m) {
		t.Fatal("the marks were refused")
	}
}

// shownMarks is every mark of the buffer, by line, in short: s a sign, n a note, r a range, with its places.
func shownMarks(c *EditorCore) string {
	var out []string
	seen := map[string]bool{}
	for ln := range c.buf.Lines {
		m := c.Buffer().MarksAt(ln)
		for _, s := range m.Signs {
			out = append(out, fmt.Sprintf("s%s%d", s.Role, s.Line))
		}
		for _, n := range m.Notes {
			out = append(out, fmt.Sprintf("n%s%d", n.Role, n.Line))
		}
		for _, r := range m.Ranges {
			at := fmt.Sprintf("r%s%d:%d-%d:%d", r.Role, r.From.Line, r.From.Byte, r.To.Line, r.To.Byte)
			if !seen[at] { // once, however many lines it is on
				out, seen[at] = append(out, at), true
			}
		}
	}
	return strings.Join(out, " ")
}

func rng(role string, l1, b1, l2, b2 int) Range { return Range{Place{l1, b1}, Place{l2, b2}, role} }

// TestWhereAMarkGoes: what an edit does to a mark, what its undo does, and its redo.
func TestWhereAMarkGoes(t *testing.T) {
	r := func(l1, b1, l2, b2 int) Marks { return Marks{Ranges: []Range{rng("", l1, b1, l2, b2)}} }
	s := func(ln int) Marks { return Marks{Signs: []Sign{{Line: ln}}, Notes: []Note{{Line: ln}}} }
	for _, c := range []struct {
		name, text       string
		m                Marks
		keys             string
		edit, undo, redo string
	}{
		{"the first of equal letters deleted", "aaaa", r(0, 0, 0, 1), "x", "", "", ""},
		{"the last of equal letters deleted", "aaaa", r(0, 0, 0, 1), "$x", "r0:0-0:1", "r0:0-0:1", "r0:0-0:1"},
		{"typed at its start: not widened", "abcd", r(0, 1, 0, 3), "lixy\x1b", "r0:3-0:5", "r0:1-0:3", "r0:3-0:5"},
		{"typed at its end: not widened", "abcd", r(0, 1, 0, 3), "3lixy\x1b", "r0:1-0:3", "r0:1-0:3", "r0:1-0:3"},
		{"typed inside: it grows", "abcd", r(0, 1, 0, 3), "2lixy\x1b", "r0:1-0:5", "r0:1-0:3", "r0:1-0:5"},
		{"its first edge removed", "abcdef", r(0, 1, 0, 4), "2x", "r0:0-0:2", "r0:2-0:4", "r0:0-0:2"},
		{"its last edge removed", "abcdef", r(0, 1, 0, 4), "3l2x", "r0:1-0:3", "r0:1-0:3", "r0:1-0:3"},
		{"written over", "abcd", r(0, 1, 0, 2), "lrz", "", "", ""},
		{"a letter in it written over", "abcd", r(0, 0, 0, 3), "lrz", "r0:0-0:3", "r0:0-0:3", "r0:0-0:3"},
		{"over lines, one of them removed", "ab\ncd\nef", r(0, 1, 2, 1), "jdd", "r0:1-1:1", "r0:1-2:1", "r0:1-1:1"},
		{"indented", "ab\ncd", r(1, 0, 1, 2), "jV>", "r1:4-1:6", "r1:0-1:2", "r1:4-1:6"},

		{"a point, typed before it", "abcd", r(0, 1, 0, 1), "lixy\x1b", "r0:3-0:3", "r0:1-0:1", "r0:3-0:3"},
		{"a point, typed after it", "abcd", r(0, 1, 0, 1), "2lixy\x1b", "r0:1-0:1", "r0:1-0:1", "r0:1-0:1"},
		{"a point, its letter removed", "abcd", r(0, 1, 0, 1), "lx", "", "", ""},
		{"a line's end, typed at", "ab", r(0, 2, 0, 2), "Acd\x1b", "r0:4-0:4", "r0:2-0:2", "r0:4-0:4"},
		{"a line's end, its line removed", "ab\ncd", r(0, 2, 0, 2), "dd", "", "", ""},
		{"an empty line's", "ab\n\ncd", r(1, 0, 1, 0), "jicd\x1b", "r1:2-1:2", "r1:0-1:0", "r1:2-1:2"},

		{"a sign, its line typed in", "ab\ncd", s(1), "jix\x1bA y\x1b", "s1 n1", "s1 n1", "s1 n1"},
		{"a sign, a line opened above", "ab\ncd", s(1), "jOx\x1b", "s2 n2", "s1 n1", "s2 n2"},
		{"a sign, a break typed at its start", "ab\ncd", s(1), "ji<\x1b", "s2 n2", "s1 n1", "s2 n2"},
		{"a sign, a break typed further on", "ab\ncd", s(1), "jli<\x1b", "s1 n1", "s1 n1", "s1 n1"},
		{"a sign, joined to the line above", "ab\ncd", s(1), "J", "s0 n0", "s0 n0", "s0 n0"}, // both lines' signs are one line's now,
		{"a sign, lines joined with a count", "ab\n  cd\nef", s(2), "3J", "s0 n0", "s0 n0", "s0 n0"},
		{"a sign, joined as they are", "ab\n  cd", s(1), "gJ", "s0 n0", "s0 n0", "s0 n0"},
		{"ranges on lines joined", "ab\n  cd\n\tef", Marks{Ranges: []Range{rng("", 0, 1, 0, 2), rng("", 1, 2, 1, 3), rng("", 2, 1, 2, 3)}},
			"3J", "r0:1-0:2 r0:3-0:4 r0:6-0:8", "r0:1-0:2 r1:2-1:3 r2:1-2:3", "r0:1-0:2 r0:3-0:4 r0:6-0:8"},
		{"an accent at the start of a joined line", "ae\n\u0301b", Marks{Ranges: []Range{rng("", 1, 2, 1, 3)}}, "gJ", "r0:4-0:5", "r1:2-1:3", "r0:4-0:5"},
		{"a sign, its line removed", "ab\ncd\nef", s(1), "jdd", "", "", ""},
		{"a sign, the first of equal lines removed", "a\na\na", s(2), "dd", "s1 n1", "s2 n2", "s1 n1"},
		{"a sign on the first of equal lines, the last removed", "a\na\na", s(0), "Gdd", "s0 n0", "s0 n0", "s0 n0"},
		{"a sign, the last line removed", "ab\ncd", s(1), "Gdd", "", "", ""},
		{"a sign, its text removed", "ab\ncd\nef", s(1), "jD", "s1 n1", "s1 n1", "s1 n1"},
		{"a sign, its text changed", "ab\ncd\nef", s(1), "jccx\x1b", "s1 n1", "s1 n1", "s1 n1"},
		{"a sign on an empty last line, a line opened above", "ab\n", s(1), "jO\x1b", "s2 n2", "s1 n1", "s2 n2"},
		{"a sign on an empty line, the last line below it removed", "ab\n\ncd", s(1), "Gdd", "s1 n1", "s1 n1", "s1 n1"},
		{"a sign on an empty last line, a line opened below", "ab\n", s(1), "Gox\x1b", "s1 n1", "s1 n1", "s1 n1"},
		{"a sign, all below an empty first line removed", "\nab", s(1), "jdd", "", "", ""},
		{"every line removed", "ab\ncd", Marks{Signs: []Sign{{Line: 1}}, Ranges: []Range{rng("", 1, 0, 1, 1)}}, "2dd", "", "", ""},

		{"between two places of one group", "ab\nm\nab", Marks{Signs: []Sign{{Line: 1}}, Ranges: []Range{rng("", 1, 0, 1, 1)}},
			"\x16jjIx\x1b", "s1 r1:1-1:2", "s1 r1:0-1:1", "s1 r1:1-1:2"},
	} {
		t.Run(c.name, func(t *testing.T) {
			core := marked(t, c.text, c.m)
			first := shownMarks(core)
			feedKeys(core, strings.ReplaceAll(c.keys, "<", "\n"))
			text := core.Value()
			if text == c.text {
				t.Fatalf("%q changed nothing", c.keys)
			}
			if got := shownMarks(core); got != c.edit {
				t.Errorf("after %q (%q): %q, want %q (from %q)", c.keys, text, got, c.edit, first)
			}
			for range 2 {
				for core.Value() != c.text {
					core.doUndo()
				}
				if got := shownMarks(core); got != c.undo {
					t.Errorf("undone: %q, want %q", got, c.undo)
				}
				for core.Value() != text {
					core.doRedo()
				}
				if got := shownMarks(core); got != c.redo {
					t.Errorf("redone: %q, want %q", got, c.redo)
				}
			}
		})
	}
}

// TestAnEditOfBeforeTheMark: a letter typed at the start or the end of equal ones, then a mark on the
// first, then the undo. Where it was typed is known, though nothing was marked then.
func TestAnEditOfBeforeTheMark(t *testing.T) {
	for _, c := range []struct{ keys, undo, redo string }{
		{"ia\x1b", "", ""},
		{"Aa\x1b", "r0:0-0:1", "r0:0-0:1"},
	} {
		core := NewEditorCore(CoreModal(true), CoreInitialText("aaa"))
		feedKeys(core, c.keys)
		setMarks(t, core, "o", Marks{Ranges: []Range{rng("", 0, 0, 0, 1)}})
		core.doUndo()
		if got := shownMarks(core); got != c.undo {
			t.Errorf("%q, marked, undone: %q, want %q", c.keys, got, c.undo)
		}
		core.doRedo()
		if got := shownMarks(core); got != c.redo {
			t.Errorf("%q, marked, undone and redone: %q, want %q", c.keys, got, c.redo)
		}
	}
}

// TestAnAccentAtAnEdge: an accent joins the letter before it into one cluster. The mark's bytes do not
// change by it, what is drawn is the whole cluster, and the undo leaves the mark as it was.
func TestAnAccentAtAnEdge(t *testing.T) {
	for _, m := range []Range{rng("", 0, 3, 0, 4), rng("", 0, 3, 0, 3)} { // a range, and a point
		c := NewEditorCore(CoreModal(true), CoreInitialText("cafe"))
		c.SetMarkRoles([]MarkRole{{}})
		setMarks(t, c, "o", Marks{Ranges: []Range{m}})
		spans := func() string {
			var out []string
			for _, s := range c.LineMarks(0).Spans {
				out = append(out, fmt.Sprint(s.From, "-", s.To, " of ", len(c.buf.LineClusters(0))))
			}
			return strings.Join(out, " ")
		}
		was := shownMarks(c)
		for range 2 {
			feedKeys(c, "A\u0301\x1b")
			if got := spans(); got != "3-4 of 4" || shownMarks(c) != was {
				t.Errorf("the accent typed: drawn %q, kept %q, want 3-4 of 4 and %q", got, shownMarks(c), was)
			}
			c.doUndo()
			if got := spans(); got != "3-4 of 4" || shownMarks(c) != was || c.Value() != "cafe" {
				t.Errorf("undone: drawn %q, kept %q, want 3-4 of 4 and %q (%q)", got, shownMarks(c), was, c.Value())
			}
		}
	}
}

// atom is one byte of the model's text, with an identity: its line's sign, for the byte that starts one.
type atom struct {
	b  byte
	id int
}

// TestMarksFollowRandomEdits: over random edits a mark is where a model has it, in which every byte and
// every line has an identity of its own and each kind of edit says for itself what it does to them.
func TestMarksFollowRandomEdits(t *testing.T) {
	rnd := rand.New(rand.NewPCG(1, 9))
	word := func() string { return []string{"a", "a", "aa", "", "한"}[rnd.IntN(5)] }
	for round := range 3000 {
		var ls []string
		for range 1 + rnd.IntN(6) {
			ls = append(ls, word()+word())
		}
		c := NewEditorCore(CoreInitialText(strings.Join(ls, "\n")))
		b := &c.buf
		next := 0
		fresh := func(s string) (out []atom) {
			for i := range len(s) {
				next++
				out = append(out, atom{s[i], next})
			}
			return out
		}
		text := fresh(c.Value())
		var lines []int // each line's identity
		for range b.Lines {
			next++
			lines = append(lines, next)
		}
		place := func(at int) Place {
			p := Place{}
			for _, a := range text[:at] {
				if p.Byte++; a.b == '\n' {
					p = Place{p.Line + 1, 0}
				}
			}
			return p
		}
		offset := func(p Place) int {
			at := p.Byte
			for _, l := range b.Lines[:p.Line] {
				at += len(l) + 1
			}
			return at
		}
		type span struct {
			ids  map[int]bool
			role string
		}
		var spans []span
		signs := map[int]string{} // by the line's identity
		var m Marks
		for i := range 4 {
			if len(text) > 0 {
				from := rnd.IntN(len(text))
				to := from + 1 + rnd.IntN(len(text)-from)
				s := span{map[int]bool{}, fmt.Sprint(i)}
				for _, a := range text[from:to] {
					s.ids[a.id] = true
				}
				spans = append(spans, s)
				m.Ranges = append(m.Ranges, Range{place(from), place(to), s.role})
			}
			ln := rnd.IntN(len(lines))
			signs[lines[ln]] += fmt.Sprint(i)
			m.Signs = append(m.Signs, Sign{Line: ln, Role: fmt.Sprint(i)})
		}
		setMarks(t, c, "o", m)
		// the model's two edits, of its bytes
		remove := func(from, to int) { text = slices.Delete(text, from, to) }
		insert := func(at int, s string) {
			in := fresh(s)
			for _, sp := range spans {
				before := slices.ContainsFunc(text[:at], func(a atom) bool { return sp.ids[a.id] })
				after := slices.ContainsFunc(text[at:], func(a atom) bool { return sp.ids[a.id] })
				if before && after {
					for _, a := range in {
						sp.ids[a.id] = true
					}
				}
			}
			text = slices.Insert(text, at, in...)
		}
		newLines := func(n int) (out []int) {
			for range n {
				next++
				out = append(out, next)
			}
			return out
		}
		var did []string
		for range 8 {
			ln := rnd.IntN(len(b.Lines))
			col := rnd.IntN(len(b.LineClusters(ln)) + 1)
			byteOf := func(ln, col int) int { return len(strings.Join(b.LineClusters(ln)[:col], "")) }
			switch rnd.IntN(5) {
			case 0: // typed
				s := word() + []string{"", "\n", "\n\n"}[rnd.IntN(3)] + word()
				did = append(did, fmt.Sprintf("type %q at %d,%d", s, ln, col))
				insert(offset(Place{ln, byteOf(ln, col)}), s)
				n := strings.Count(s, "\n")
				at := ln + 1 // a line keeps its first part
				if col == 0 {
					at = ln // but at its start it goes down whole
				}
				lines = slices.Insert(lines, at, newLines(n)...)
				b.Ln, b.Col, b.Anchor = ln, col, nil
				b.InsertText(s)
			case 1: // a region removed
				l2 := rnd.IntN(len(b.Lines))
				lo, hi := txt.Ordered(txt.Pos{Ln: ln, Col: col}, txt.Pos{Ln: l2, Col: rnd.IntN(len(b.LineClusters(l2)) + 1)})
				did = append(did, fmt.Sprintf("remove %v to %v", lo, hi))
				from, to := Place{lo.Ln, byteOf(lo.Ln, lo.Col)}, Place{hi.Ln, byteOf(hi.Ln, hi.Col)}
				if hi.Ln > lo.Ln {
					keep := []int{lines[lo.Ln]}
					if from.Byte == 0 { // the first line went whole
						delete(signs, lines[lo.Ln])
					}
					signs[keep[0]] += signs[lines[hi.Ln]]
					lines = slices.Replace(lines, lo.Ln, hi.Ln+1, keep...)
				}
				remove(offset(from), offset(to))
				b.DeleteRegion(lo, hi)
			case 2: // lines put in
				at := rnd.IntN(len(b.Lines) + 1)
				in := []string{word(), word()}[:1+rnd.IntN(2)]
				did = append(did, fmt.Sprintf("lines %q at %d", in, at))
				if at == len(b.Lines) {
					insert(len(text), "\n"+strings.Join(in, "\n"))
				} else {
					insert(offset(Place{at, 0}), strings.Join(in, "\n")+"\n")
				}
				lines = slices.Insert(lines, at, newLines(len(in))...)
				b.InsertLines(at, in...)
			case 3: // lines removed, never all, which TestWhereAMarkGoes has
				hi := min(ln+1+rnd.IntN(2), len(b.Lines))
				if ln == 0 && hi == len(b.Lines) {
					continue
				}
				did = append(did, fmt.Sprintf("remove lines %d to %d", ln, hi))
				if hi == len(b.Lines) {
					remove(offset(Place{ln, 0})-1, len(text))
				} else {
					remove(offset(Place{ln, 0}), offset(Place{hi, 0}))
				}
				lines = slices.Delete(lines, ln, hi)
				b.RemoveLines(ln, hi)
			case 4: // written over, within a line
				to := col + rnd.IntN(len(b.LineClusters(ln))-col+1)
				s := word()
				did = append(did, fmt.Sprintf("%q over %d,%d-%d", s, ln, col, to))
				from, end := byteOf(ln, col), byteOf(ln, to)
				at := offset(Place{ln, from})
				remove(at, at+end-from)
				insert(at, s)
				b.SpliceLine(ln, from, end, s)
			}
			c.edited()
			var model []byte
			for _, a := range text {
				model = append(model, a.b)
			}
			if string(model) != c.Value() || len(lines) != len(b.Lines) {
				t.Fatalf("round %d: after %q the model has %q, the buffer %q", round, did, model, c.Value())
			}
			var want, got []string
			for _, sp := range spans {
				from := slices.IndexFunc(text, func(a atom) bool { return sp.ids[a.id] })
				if from < 0 {
					continue
				}
				to := from
				for i, a := range text {
					if sp.ids[a.id] {
						to = i + 1
					}
				}
				want = append(want, fmt.Sprintf("r%s %v-%v", sp.role, place(from), place(to)))
			}
			for i, id := range lines {
				for _, role := range signs[id] {
					want = append(want, fmt.Sprintf("s%c %d", role, i))
				}
			}
			for i := range b.Lines {
				at := c.Buffer().MarksAt(i)
				for _, s := range at.Signs {
					got = append(got, fmt.Sprintf("s%s %d", s.Role, s.Line))
				}
				for _, r := range at.Ranges {
					got = append(got, fmt.Sprintf("r%s %v-%v", r.Role, r.From, r.To))
				}
			}
			slices.Sort(got)
			got = slices.Compact(got)
			slices.Sort(want)
			// a range of a line's break alone, at a line's start, is on no line after it, and on the one before
			if !slices.Equal(got, want) {
				t.Fatalf("round %d: from %q, after %q: marked are\n%q, want\n%q", round, ls, did, got, want)
			}
		}
	}
}

// TestMarksAreOfOneText: a set worked out for a text that has moved on is refused, after an edit and its
// undo too, and the marks are as they were. Setting them changes nothing of the text.
func TestMarksAreOfOneText(t *testing.T) {
	c := marked(t, "abc", Marks{Signs: []Sign{{Role: "first"}}})
	b := c.Buffer()
	at, rev := b.Changes(), b.Revision()
	feedKeys(c, "ix\x1b")
	c.doUndo()
	if b.SetMarks("o", at, Marks{}) || shownMarks(c) != "sfirst0" {
		t.Errorf("marks for a text gone by were taken: %q", shownMarks(c))
	}
	if b.Revision() != rev || b.Modified() {
		t.Error("the undone text is not the first one's revision")
	}
	at = b.Changes()
	setMarks(t, c, "o", Marks{Signs: []Sign{{Role: "second"}}})
	setMarks(t, c, "p", Marks{Notes: []Note{{Role: "third"}}})
	if got := shownMarks(c); got != "ssecond0 nthird0" || b.Changes() != at || b.Modified() || !c.hist.canRedo() {
		t.Errorf("set again: %q; changes %d, were %d; redo %v", got, b.Changes(), at, c.hist.canRedo())
	}
	c.SetValue("abc")
	if got := shownMarks(c); got != "" {
		t.Errorf("a new document has marks: %q", got)
	}
}

// TestAMarkOutsideTheTextIsCutToIt, in lines and bytes, and one whose end is before its start is a point.
func TestAMarkOutsideTheTextIsCutToIt(t *testing.T) {
	c := marked(t, "ab\ncd", Marks{
		Signs:  []Sign{{Line: 9, Role: "a"}, {Line: -1, Role: "b"}},
		Notes:  []Note{{Line: 9, Role: "c"}},
		Ranges: []Range{rng("d", 0, 1, 9, 9), rng("e", -3, 2, 0, 9), rng("f", 9, 0, 9, 1), rng("g", 1, 1, 0, 0)},
	})
	if got, want := shownMarks(c), "sb0 re0:0-0:2 rd0:1-1:2 sa1 nc1 rg1:1-1:1 rf1:2-1:2"; got != want {
		t.Errorf("%q, want %q", got, want)
	}
}

// TestMarksAreListedByOwnerAndByRank: a buffer has them by owner; an editor, by its roles.
func TestMarksAreListedByOwnerAndByRank(t *testing.T) {
	c := NewEditorCore(CoreInitialText("abc"))
	sign := func(roles ...string) (m Marks) {
		for _, r := range roles {
			m.Signs = append(m.Signs, Sign{Role: r})
		}
		return m
	}
	setMarks(t, c, "z", sign("high"))
	setMarks(t, c, "a", sign("none", "low"))
	c.SetMarkRoles([]MarkRole{{Name: "high"}, {Name: "low"}})
	list := func(m Marks) (out []string) {
		for _, s := range m.Signs {
			out = append(out, s.Role)
		}
		return out
	}
	if got := list(c.Buffer().MarksAt(0)); !slices.Equal(got, []string{"none", "low", "high"}) {
		t.Errorf("the buffer has %q", got)
	}
	if got := list(c.MarksAt(0)); !slices.Equal(got, []string{"high", "low", "none"}) {
		t.Errorf("the editor has %q", got)
	}
	if m := c.Buffer().MarksAt(7); len(m.Signs)+len(m.Ranges)+len(m.Notes) > 0 {
		t.Errorf("a line the text has not is marked: %v", m)
	}
}

// TestABufferWithNoMarksTellsNobodyOfEdits: the marks hear of edits from the first set to the last one's
// clearing.
func TestABufferWithNoMarksTellsNobodyOfEdits(t *testing.T) {
	c := NewEditorCore(CoreInitialText("abc"))
	told := func() bool { return c.buf.Changed != nil }
	if told() {
		t.Error("told with no mark ever set")
	}
	setMarks(t, c, "o", Marks{Signs: []Sign{{}}})
	if !told() {
		t.Error("not told with one set")
	}
	setMarks(t, c, "o", Marks{})
	if told() {
		t.Error("told with the last one cleared")
	}
}

// TestALineAsksForItsOwnMarksAlone: of ten thousand marks, a line's are found without a look at the rest.
func TestALineAsksForItsOwnMarksAlone(t *testing.T) {
	const n = 10000
	var m Marks
	for i := range n {
		m.Signs = append(m.Signs, Sign{Line: i})
		m.Ranges = append(m.Ranges, rng("", i, 0, i, 1))
	}
	m.Ranges = append(m.Ranges, rng("", n-3, 0, n-1, 1))
	c := marked(t, strings.Repeat("ab\n", n), m)
	c.Buffer().MarksAt(0) // the ranges' reach is worked out once after an edit
	asked := 0
	c.hostMarks.on(n-2, func(markKind, *ownerMarks, int) { asked++ })
	if asked != 3 {
		t.Errorf("%d marks on the line, want its sign, its range and the one over three lines", asked)
	}
	if a := testing.AllocsPerRun(20, func() { c.Buffer().MarksAt(n - 2) }); a > 12 {
		t.Errorf("%v allocations to list one line's marks", a)
	}
}

// BenchmarkTypingAmongMarks: a letter typed at the top of a text with ten thousand signs and ranges below,
// and with none.
func BenchmarkTypingAmongMarks(b *testing.B) {
	for _, n := range []int{0, 10000} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			var m Marks
			for i := range n {
				m.Signs = append(m.Signs, Sign{Line: i})
				m.Ranges = append(m.Ranges, rng("", i, 0, i, 1))
			}
			c := NewEditorCore(CoreInitialText(strings.Repeat("ab\n", 10000)))
			c.Buffer().SetMarks("o", c.Buffer().Changes(), m)
			b.ReportAllocs()
			for b.Loop() {
				c.HandlePaste("x")
				c.LineMarks(0)
				c.doUndo()
			}
		})
	}
}

// TestALineHasTheRangesOverIt: one that starts far above, past shorter ones after it, and none that ends at
// the line's start.
func TestALineHasTheRangesOverIt(t *testing.T) {
	c := marked(t, "a\nb\nc\nd\ne", Marks{Ranges: []Range{rng("long", 0, 0, 3, 1), rng("short", 1, 0, 1, 1), rng("to d", 2, 0, 3, 0)}})
	for ln, want := range []string{"long", "long short", "long to d", "long", ""} {
		var got []string
		for _, r := range c.Buffer().MarksAt(ln).Ranges {
			got = append(got, r.Role)
		}
		if strings.Join(got, " ") != want {
			t.Errorf("line %d has %q, want %q", ln, got, want)
		}
	}
}

// TestARangeIsDrawnOnWholeClusters: with an edge inside one, all of it.
func TestARangeIsDrawnOnWholeClusters(t *testing.T) {
	c := marked(t, "ae\u0301b", Marks{Ranges: []Range{rng("from", 0, 2, 0, 5), rng("to", 0, 0, 0, 2)}})
	c.SetMarkRoles([]MarkRole{{Name: "from"}, {Name: "to"}})
	var got []string
	for _, s := range c.LineMarks(0).Spans {
		got = append(got, fmt.Sprint(s.From, "-", s.To))
	}
	if want := []string{"0-2", "1-3"}; !slices.Equal(got, want) {
		t.Errorf("drawn on %q, want %q", got, want)
	}
}

// TestLinesPutBelowATypedTextAreAChangeOfTheirOwn: in one group, though they go on where it ends. Taken
// together they would be of lines below alone, though the first is not.
func TestLinesPutBelowATypedTextAreAChangeOfTheirOwn(t *testing.T) {
	b, h := recordingBuffer("ab")
	b.Ln, b.Col = 0, 2
	b.InsertText("cd")
	b.InsertLines(1, "ef")
	want := []txt.Change{
		{From: txt.Place{Byte: 2}, To: txt.Place{Byte: 2}, End: txt.Place{Byte: 4}},
		{From: txt.Place{Byte: 4}, To: txt.Place{Byte: 4}, End: txt.Place{Line: 1, Byte: 2}, Below: true},
	}
	if got := h.undo[0].changes; !slices.Equal(got, want) {
		t.Errorf("kept %v, want %v", got, want)
	}
}
