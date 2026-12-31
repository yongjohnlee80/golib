package editor

import (
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/yongjohnlee80/golib/tui"
	txt "github.com/yongjohnlee80/golib/tui/widget/internal/text"
)

// feedKeys types s, a rune a key: \x1b is Escape, \x12 Ctrl-r and \x16 Ctrl-v.
func feedKeys(c *EditorCore, s string) {
	for _, r := range s {
		switch r {
		case '\x1b':
			c.HandleKey(tui.KeyEvent{Code: tui.KeyEscape})
		case '\x12', '\x16':
			c.HandleKey(tui.KeyEvent{Code: r + 'a' - 1, Mods: tui.ModCtrl})
		default:
			c.HandleKey(tui.KeyEvent{Code: r, Text: string(r)})
		}
	}
}

// shape is a text as its lines' lengths: what a change's places can be applied to without its text.
// A line put in whole is of anyLen, which the change does not say, until a change in it does.
type shape []int

const anyLen = -1

func shapeOf(lines []string) shape {
	s := make(shape, len(lines))
	for i, l := range lines {
		s[i] = len(l)
	}
	return s
}

// apply makes c in s, or says why c is no change of a text of that shape.
func (s shape) apply(c txt.Change) (shape, string) {
	in := func(p txt.Place) bool { return p.Line < len(s) && (s[p.Line] == anyLen || p.Byte <= s[p.Line]) }
	if c.To.Less(c.From) || c.End.Less(c.From) || !in(c.From) || !in(c.To) {
		return s, "it is not in the text"
	}
	if n := s[c.To.Line]; n != anyLen && n-c.To.Byte != c.Rest {
		return s, "what it says is left of the line is not"
	}
	put := slices.Repeat(shape{anyLen}, c.End.Line-c.From.Line+1)
	put[len(put)-1] = c.End.Byte + c.Rest
	return slices.Concat(s[:c.From.Line], put, s[c.To.Line+1:]), ""
}

// TestEveryKeysChangesMakeItsText: over random Vim keys, undo and redo among them, the changes told of
// lead from the text before each key to the text after it.
func TestEveryKeysChangesMakeItsText(t *testing.T) {
	keys := []string{
		"x", "X", "dd", "2dd", "dw", "D", "J", "3J", "gJ", "ia\x1b", "o  b\x1b", "Oc\x1b", "ccd\x1b", "S\x1b", "~", "3~",
		"g~~", "gUU", ">>", "<<", "yyp", "yyP", "ywP", "rz", "Rqq\x1b", "Vjd", "vjd", "vjrx", "VjJ", "Vj>", "p", "P",
		"\x16jld", "\x16jlIx\x1b", "\x16jlAy\x1b", "\x16j$Az\x1b", "\x16jlrw", "\x16jl~", "\x16jl>", "\x16jly", "u", "u", "u", "\x12", "\x12",
		"j", "k", "l", "w", "b", "0", "$", "G", "gg", ".",
	}
	for seed := range uint64(60) {
		rnd := rand.New(rand.NewPCG(seed, 3))
		c := NewEditorCore(CoreModal(true), CoreInitialText("aaaa\n  aa a\naaaa\n\n\taa e\u0301 한a\naaaa"))
		var told []txt.Change
		c.buf.Changed = func(ch txt.Change) { told = append(told, ch) }
		var fed []string
		edits, undone := 0, 0
		for range 150 {
			k := keys[rnd.IntN(len(keys))]
			fed = append(fed, k)
			told = nil
			before, was := c.Value(), shapeOf(c.buf.Lines)
			feedKeys(c, k)
			if len(told) > 0 {
				edits++
				if k == "u" || k == "\x12" {
					undone++
				}
			}
			got := was
			for i, ch := range told {
				var why string
				if got, why = got.apply(ch); why != "" {
					t.Fatalf("seed %d, %q: change %d of %v: %s (%q became %q)", seed, fed, i, told, why, before, c.Value())
				}
			}
			want := shapeOf(c.buf.Lines)
			same := slices.EqualFunc(got, want, func(a, b int) bool { return a == b || a == anyLen })
			if !same || len(told) == 0 && before != c.Value() {
				t.Fatalf("seed %d, %q: %v make lines of %v, there are %v (%q became %q)", seed, fed, told, got, want, before, c.Value())
			}
		}
		if edits < 40 || undone < 4 {
			t.Errorf("seed %d: %d of its keys changed the text, %d of them undo or redo: too few to say anything", seed, edits, undone)
		}
	}
}

// TestUndoTellsWhereTheChangeWas: an undo tells the inverse of each change it takes back, the last first,
// where it was made, and a redo the changes again: not the one replace that brings the text back, which
// for equal letters or lines could be anywhere.
func TestUndoTellsWhereTheChangeWas(t *testing.T) {
	at := func(l, b int) txt.Place { return txt.Place{Line: l, Byte: b} }
	for _, c := range []struct {
		name, text, keys string
		want             []txt.Change
	}{
		{"the last of equal letters", "aaaa", "$x", []txt.Change{{From: at(0, 3), To: at(0, 4), End: at(0, 3)}}},
		{"the second of equal letters", "aaaa", "lx", []txt.Change{{From: at(0, 1), To: at(0, 2), End: at(0, 1), Rest: 2}}},
		{"the middle of equal lines", "a\na\na", "jdd", []txt.Change{{From: at(1, 0), To: at(2, 0), End: at(1, 0), Rest: 1}}},
		{"typed on: one change", "aa", "laaaa\x1b", []txt.Change{{From: at(0, 2), To: at(0, 2), End: at(0, 5)}}},
		{"a join: the blank, then the break and the indent", "a\n  b", "J", []txt.Change{
			{From: at(0, 1), To: at(0, 1), End: at(0, 2)},
			{From: at(0, 2), To: at(1, 2), End: at(0, 2), Rest: 1},
		}},
	} {
		core := NewEditorCore(CoreModal(true), CoreInitialText(c.text))
		var told []txt.Change
		core.buf.Changed = func(ch txt.Change) { told = append(told, ch) }
		feedKeys(core, c.keys)
		after := core.Value()
		var back []txt.Change
		for _, ch := range slices.Backward(c.want) {
			back = append(back, ch.Inverse())
		}
		for round := range 2 {
			told = nil
			core.doUndo()
			if core.Value() != c.text || !slices.Equal(told, back) {
				t.Errorf("%s: undo %d told %v, want %v (text %q)", c.name, round, told, back, core.Value())
			}
			told = nil
			core.doRedo()
			if core.Value() != after || !slices.Equal(told, c.want) {
				t.Errorf("%s: redo %d told %v, want %v (text %q)", c.name, round, told, c.want, core.Value())
			}
		}
	}
}
