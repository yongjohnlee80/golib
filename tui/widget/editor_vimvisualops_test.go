package widget_test

import (
	"testing"

	"github.com/yongjohnlee80/golib/tui/widget/editor"
)

// Visual's operators over the selection: c (s), r{c}, ~ u U, > and < (with a count), and o.
func TestVimVisualOperators(t *testing.T) {
	runEdits(t, []editCase{
		{what: "v c", text: "abcd", seq: "vlcX<esc>", want: "Xcd"},
		{what: "v s", text: "abcd", seq: "vlsX<esc>", want: "Xcd"},
		{what: "V c keeps the indent", text: "  ab\ncd", seq: "VcX<esc>", want: "  X\ncd"},
		{what: "v r", text: "abcd", seq: "vlr-", want: "--cd", cursor: true},
		{what: "v r across lines keeps the breaks", text: "ab\ncd", col: 1, seq: "vjr-", want: "a-\n--"},
		{what: "V r", text: "ab\ncd", seq: "Vr-", want: "--\ncd"},
		{what: "v ~", text: "aBc", seq: "vl~", want: "Abc"},
		{what: "v u", text: "ABC", seq: "vlu", want: "abC"},
		{what: "v U", text: "abc", seq: "vlU", want: "ABc"},
		{what: "V >", text: "a\nb", seq: "Vj>", want: "    a\n    b"},
		{what: "V 3>", text: "a", seq: "V3>", want: "            a"},
		{what: "V <", text: "    a\n    b", seq: "Vj<", want: "a\nb"},
		{what: "v o: the other end", text: "abcdef", col: 2, seq: "vllohd", want: "af"},
		{what: "v r then Esc cancels r", text: "abcd", seq: "vlr<esc>", want: "abcd"},
		{what: "u after v U", text: "abc", seq: "vlUu", want: "abc"},
		{what: "v d on an empty line takes its break (Neovim)", text: "a\n\nb", ln: 1, seq: "vd", want: "a\nb"},
		{what: "v ending on an empty line takes its break (Neovim)", text: "ab\n\ncd", col: 1, seq: "vjd", want: "acd"},
		{what: "v d on an empty line before an empty last (Neovim)", text: "a\n\n", ln: 1, seq: "vd", want: "a\n"},
	})
}

// . repeats a Visual operation over a region of the same size from the cursor, a c's text with it.
func TestVimVisualRepeat(t *testing.T) {
	runEdits(t, []editCase{
		{what: "v d then .", text: "abcdef", seq: "vld.", want: "ef"},
		{what: "v d from a column, then .: the same count of characters", text: "abcdef", col: 1, seq: "vld.", want: "af"},
		{what: "V d then .", text: "a\nb\nc\nd", seq: "Vjd.", want: ""},
		{what: "v c then .", text: "abcd", seq: "vlcX<esc>l.", want: "XX"},
		{what: "v r then .", text: "abcd", seq: "vlr-ll.", want: "----"},
		{what: "V > then .", text: "a\nb", seq: "V>j.", want: "    a\n    b"},
		{what: "v across lines, then .: the lines, and the last line's end column (Vim's visual-repeat)", text: "ab\ncd\nef\ngh", col: 1, seq: "vjdj.", want: "a\n"},
		{what: "v d across lines, then . on the last line at $ (Neovim)", text: "abcd\nefgh\n0123456789", seq: "vjldG$.", want: "gh\n0"},
		{what: "v d across lines, then . on the last line at 5l (Neovim)", text: "abcd\nefgh\n0123456789", seq: "vjldG5l.", want: "gh\n06789"},
		{what: "v d across lines, then . on the last line at l (Neovim)", text: "abcd\nefgh\n0123456789", seq: "vjldGl.", want: "gh\n023456789"},
		{what: "v d across lines, then . on the last line at 0 (Neovim)", text: "abcd\nefgh\n0123456789", seq: "vjldG0.", want: "gh\n23456789"},
		{what: "v r across lines, then . on the last line (Neovim)", text: "abcd\nefgh\n0123456789", seq: "vjlrxG5l.", want: "xxxx\nxxgh\n0xxxxx6789"},
		{what: "v c across lines, then . on the last line (Neovim)", text: "abcd\nefgh\n0123456789", seq: "vjlcZ<esc>G5l.", want: "Zgh\n0Z6789"},
		{what: "v d to an empty line, then . on the last line (Neovim)", text: "abcd\n\n0123456789", seq: "vjdG5l.", want: "6789"},
	})
}

// On a viewer the Visual operators bubble, the text unchanged; o still moves.
func TestVimVisualOperatorsOnAViewer(t *testing.T) {
	c, _ := coreWith(t, "abc", editor.CoreReadOnly(true))
	vimSeq(c, "vl")
	for _, k := range []rune{'~', 'u', 'U', 'c', '>', 'r'} {
		if c.HandleKey(key(k)) {
			t.Errorf("a viewer consumed Visual %q", k)
		}
	}
	if c.Value() != "abc" {
		t.Fatalf("a viewer's Visual operators changed it: %q", c.Value())
	}
}

// Insert's Ctrl-w and Ctrl-u, as Vim's ins_bs: blanks then one class; to the indent, then the
// line's start; a join at a line's start; a stop once where this Insert began.
func TestVimInsertDeleteBack(t *testing.T) {
	runEdits(t, []editCase{
		{what: "Ctrl-w a word", text: "foo bar", seq: "A<ctw><esc>", want: "foo "},
		{what: "Ctrl-w blanks, then a word", text: "foo bar  ", seq: "A<ctw><esc>", want: "foo "},
		{what: "Ctrl-w one class", text: "foo.bar", seq: "A<ctw><esc>", want: "foo."},
		{what: "Ctrl-w twice", text: "foo bar", seq: "A<ctw><ctw><esc>", want: ""},
		{what: "Ctrl-w stops where Insert began", text: "foo bar", seq: "A baz<ctw><ctw><esc>", want: "foo bar"},
		{what: "Ctrl-w goes on past it", text: "foo bar", seq: "A baz<ctw><ctw><ctw><esc>", want: "foo "},
		{what: "past it, the stop moves back with it", text: "ab..", seq: "A<ctw>cd<ctw><esc>", want: "ab"},
		{what: "Ctrl-w at a line's start joins", text: "ab\ncd", ln: 1, seq: "i<ctw><esc>", want: "abcd"},
		{what: "Ctrl-w at the text's start does nothing", text: "ab", seq: "i<ctw><esc>", want: "ab"},
		{what: "Ctrl-u keeps the indent", text: "    foo bar", seq: "A<ctu><esc>", want: "    "},
		{what: "Ctrl-u then the indent", text: "    foo bar", seq: "A<ctu><ctu><esc>", want: ""},
		{what: "Ctrl-u stops where Insert began", text: "foo", seq: "A bar<ctu><esc>", want: "foo"},
		{what: "Ctrl-u at a line's start joins", text: "ab\ncd", ln: 1, seq: "i<ctu><esc>", want: "abcd"},
		{what: ". replays Ctrl-w", text: "x\ny", seq: "Afoo bar<ctw><esc>j.", want: "xfoo \nyfoo "},
		{what: "u undoes the Insert with its Ctrl-w", text: "foo bar", seq: "Abaz<ctw><esc>u", want: "foo bar"},
	})
}
