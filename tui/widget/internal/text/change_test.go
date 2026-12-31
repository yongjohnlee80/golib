package text

import (
	"math/rand/v2"
	"strings"
	"testing"
)

// kept is an undo recorder that takes everything.
type kept struct{ changes []Change }

func (*kept) Recording() bool         { return true }
func (*kept) Record(UndoOp)           {}
func (k *kept) RecordChange(c Change) { k.changes = append(k.changes, c) }

// offset is p as a byte of the whole text.
func offset(t *testing.T, text string, p Place) int {
	t.Helper()
	at := 0
	lines := strings.Split(text, "\n")
	if p.Line >= len(lines) || p.Byte > len(lines[p.Line]) {
		t.Fatalf("%v is no place in %q", p, text)
	}
	for _, l := range lines[:p.Line] {
		at += len(l) + 1
	}
	return at + p.Byte
}

// TestAChangeSaysWhereItWasMade: each line primitive's change, applied to the text before it with the
// bytes the text after it has there, gives the text after it; its inverse, the text before. Told to undo
// and to what moves with the text alike. Over random edits, in lines that are often the same.
func TestAChangeSaysWhereItWasMade(t *testing.T) {
	rnd := rand.New(rand.NewPCG(7, 11))
	word := func() string { return []string{"", "a", "aa", " ", "e\u0301", "\u0301", "한"}[rnd.IntN(7)] }
	b := NewBuffer()
	rec := &kept{}
	var told []Change
	b.UndoRec, b.Changed = rec, func(c Change) { told = append(told, c) }
	at := func() Pos { ln := rnd.IntN(len(b.Lines)); return Pos{ln, rnd.IntN(len(b.LineClusters(ln)) + 1)} }
	for step := range 20000 {
		before := b.Value()
		rec.changes, told = nil, nil
		what := rnd.IntN(8)
		switch what {
		case 0, 1:
			p := at()
			b.Ln, b.Col, b.Anchor = p.Ln, p.Col, nil
			b.InsertText(strings.Join([]string{word(), word(), word()}, []string{"", "", "\n"}[rnd.IntN(3)]))
		case 2:
			lo, hi := Ordered(at(), at())
			b.DeleteRegion(lo, hi)
		case 3:
			b.InsertLines(rnd.IntN(len(b.Lines)+1), []string{word(), word()}[:rnd.IntN(3)]...)
		case 4:
			lo := rnd.IntN(len(b.Lines) + 1)
			b.RemoveLines(lo, lo+rnd.IntN(len(b.Lines)-lo+1))
		case 5:
			lo := rnd.IntN(len(b.Lines) + 1)
			hi := lo + rnd.IntN(len(b.Lines)-lo+1)
			ls := []string{word(), word()}[:rnd.IntN(3)]
			if hi-lo == len(b.Lines) && len(ls) == 0 {
				continue // no document: its callers never ask for one
			}
			b.ReplaceLines(lo, hi, ls...)
		case 6:
			p := at()
			cs := b.LineClusters(p.Ln)
			b.PutLine(p.Ln, strings.Join(cs[:p.Col], ""), word(), strings.Join(cs[min(p.Col+1, len(cs)):], ""))
		case 7:
			ln := rnd.IntN(len(b.Lines))
			from := rnd.IntN(len(b.Lines[ln]) + 1)
			b.SpliceLine(ln, from, from+rnd.IntN(len(b.Lines[ln])-from+1), word())
		}
		after := b.Value()
		if len(told) != len(rec.changes) || len(told) > 1 || len(told) == 0 && before != after {
			t.Fatalf("step %d (%d): told %v, undo %v; %q became %q", step, what, told, rec.changes, before, after)
		}
		for i, c := range told {
			from, to, end := offset(t, before, c.From), offset(t, before, c.To), offset(t, after, c.End)
			if from2 := offset(t, after, c.From); c != rec.changes[i] || from != from2 || before[:from]+after[from:end]+before[to:] != after {
				t.Fatalf("step %d (%d): %v does not make %q of %q", step, what, c, after, before)
			}
			if rest := strings.IndexByte(before[to:]+"\n", '\n'); rest != c.Rest {
				t.Fatalf("step %d (%d): %v says %d bytes are left of its line, there are %d", step, what, c, c.Rest, rest)
			}
			if inv := c.Inverse(); inv.Inverse() != c || inv.From != c.From || inv.To != c.End {
				t.Fatalf("step %d: the inverse of %v is %v", step, c, inv)
			}
		}
		if len(b.Lines) > 12 {
			b.RemoveLines(4, len(b.Lines))
		}
	}
}

// TestTheSameTextLeftByTwoChanges: the first or the last a deleted from aaaa, and the first or the last of
// three equal lines removed, are told apart.
func TestTheSameTextLeftByTwoChanges(t *testing.T) {
	for _, c := range []struct {
		text string
		do   func(b *Buffer)
		want Change
	}{
		{"aaaa", func(b *Buffer) { b.DeleteRegion(Pos{0, 0}, Pos{0, 1}) }, Change{Place{0, 0}, Place{0, 1}, Place{0, 0}, 3}},
		{"aaaa", func(b *Buffer) { b.DeleteRegion(Pos{0, 3}, Pos{0, 4}) }, Change{Place{0, 3}, Place{0, 4}, Place{0, 3}, 0}},
		{"x\nx\nx", func(b *Buffer) { b.RemoveLines(0, 1) }, Change{Place{0, 0}, Place{1, 0}, Place{0, 0}, 1}},
		{"x\nx\nx", func(b *Buffer) { b.RemoveLines(2, 3) }, Change{Place{1, 1}, Place{2, 1}, Place{1, 1}, 0}},
		{"x\nx", func(b *Buffer) { b.RemoveLines(0, 2) }, Change{Place{0, 0}, Place{1, 1}, Place{0, 0}, 0}},
	} {
		b := NewBuffer()
		b.SetValue(c.text)
		var got []Change
		b.Changed = func(c Change) { got = append(got, c) }
		c.do(&b)
		if len(got) != 1 || got[0] != c.want {
			t.Errorf("%q became %q by %v, want %v", c.text, b.Value(), got, c.want)
		}
	}
}
