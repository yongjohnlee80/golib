package text

import (
	"math/rand/v2"
	"slices"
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
		what := rnd.IntN(9)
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
		case 8:
			ln := rnd.IntN(len(b.Lines))
			joins := make([]Join, rnd.IntN(len(b.Lines)-ln))
			for i := range joins {
				joins[i] = Join{Cut: rnd.IntN(len(b.Lines[ln+1+i]) + 1), Sep: []string{"", " "}[rnd.IntN(2)]}
			}
			b.JoinLines(ln, joins)
		}
		after := b.Value()
		if !slices.Equal(told, rec.changes) || len(told) == 0 && before != after {
			t.Fatalf("step %d (%d): told %v, undo %v; %q became %q", step, what, told, rec.changes, before, after)
		}
		text := before
		for i, c := range told {
			from, to := offset(t, text, c.From), offset(t, text, c.To)
			// but for the last, a change only takes out (RemoveLines of every line), or puts a join's blank in
			next := text[:from] + text[to:]
			if from == to {
				next = text[:from] + " " + text[to:]
			}
			if i == len(told)-1 {
				next = after
			}
			end := offset(t, next, c.End)
			if next[:from] != text[:from] || next[end:] != text[to:] {
				t.Fatalf("step %d (%d): %v of %v does not lead from %q to %q", step, what, c, told, before, after)
			}
			if c.Below && (end != len(next) || to != len(text) || c.From.Byte != len(strings.Split(text, "\n")[c.From.Line]) || max(c.To.Line, c.End.Line) == c.From.Line) {
				t.Fatalf("step %d (%d): %v is not of whole lines below its first", step, what, c)
			}
			if inv := c.Inverse(); inv.Inverse() != c || inv.From != c.From || inv.To != c.End {
				t.Fatalf("step %d: the inverse of %v is %v", step, c, inv)
			}
			text = next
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
		want []Change
	}{
		{"aaaa", func(b *Buffer) { b.DeleteRegion(Pos{0, 0}, Pos{0, 1}) }, []Change{{To: Place{0, 1}}}},
		{"aaaa", func(b *Buffer) { b.DeleteRegion(Pos{0, 3}, Pos{0, 4}) }, []Change{{From: Place{0, 3}, To: Place{0, 4}, End: Place{0, 3}}}},
		{"x\nx\nx", func(b *Buffer) { b.RemoveLines(0, 1) }, []Change{{To: Place{1, 0}}}},
		{"x\nx\nx", func(b *Buffer) { b.RemoveLines(2, 3) }, []Change{{From: Place{1, 1}, To: Place{2, 1}, End: Place{1, 1}, Below: true}}},
		{"x\nx", func(b *Buffer) { b.RemoveLines(0, 2) }, []Change{{From: Place{0, 1}, To: Place{1, 1}, End: Place{0, 1}, Below: true}, {To: Place{0, 1}}}},
	} {
		b := NewBuffer()
		b.SetValue(c.text)
		var got []Change
		b.Changed = func(c Change) { got = append(got, c) }
		c.do(&b)
		if !slices.Equal(got, c.want) {
			t.Errorf("%q became %q by %v, want %v", c.text, b.Value(), got, c.want)
		}
	}
}
