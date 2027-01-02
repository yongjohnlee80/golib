package editor

import (
	"slices"
	"strings"
	"testing"

	"github.com/yongjohnlee80/golib/tui"
)

// Detach leaves no buffer holding the editor: not the one it shows, nor one it left a place in
// before, which stays open.
func TestDetachLeavesNoBufferHoldingTheEditor(t *testing.T) {
	e := NewEditorCore(CoreInitialText("a"))
	a := e.Buffer()
	b := NewBuffer(BufferText("b"))
	e.SetBuffer(b)
	if _, ok := a.s.places[e]; !ok {
		t.Fatal("A kept no place for the editor that left it")
	}
	e.Detach()
	if _, ok := a.s.places[e]; ok {
		t.Fatal("A still holds the detached editor's place")
	}
	if _, ok := b.s.places[e]; ok || len(b.s.editors) != 0 {
		t.Fatalf("B still holds the detached editor: places %v, editors %d", b.s.places, len(b.s.editors))
	}
	if len(e.placed) != 0 {
		t.Fatalf("the detached editor still lists %d buffers", len(e.placed))
	}
}

// TestAnEditReachesARenderedViewOfTheSameBuffer: an edit in one editor that adds or takes lines lays the Rendered view
// of another from the new text, at each kind of edit, and the same text stays at its top.
func TestAnEditReachesARenderedViewOfTheSameBuffer(t *testing.T) {
	size := tui.Constraints{MaxW: cacheWidth, MaxH: 4}
	for _, view := range []EditorView{ViewRaw, ViewRendered} {
		a, _ := cacheEditor(t, "")
		b, _ := cacheEditor(t, "")
		b.core.SetBuffer(a.core.Buffer())
		a.SetView(view)
		a.Layout(size)
		b.Layout(size)
		look := func(what string) {
			t.Helper()
			for name, e := range map[string]*Editor{"its own editor": a, "the other": b} {
				if r := e.rowMap().r; r != nil && !slices.Equal(r.lines, e.core.buf.Lines) {
					t.Errorf("%s: %s draws %q, the text is %q", what, name, r.lines, e.core.buf.Lines)
				}
			}
		}
		long := strings.Repeat("word ", 30) // four rows
		a.core.SetValue("# A\n\n" + long + "\n\nbeta\n\ngamma\n\ndelta\n\nlast\n\n" + long + "\n\n" + long)
		look("another document")
		b.core.SetLine(6, 0)
		b.SetTopLine(6)
		top := b.TopLine()
		if top != 6 {
			t.Fatalf("the other's top line is %d, want 6", top)
		}
		if _, err := a.core.Replace(TextRange{}, "one\n\n"+long+"\n\n"); err != nil {
			t.Fatal(err)
		}
		look("lines before the other's top")
		if now := b.TopLine(); now != top+4 {
			t.Errorf("the other's top line was %d and is %d, want its text's", top, now)
		}
		a.core.doUndo()
		look("undone")
		if now := b.TopLine(); now != top {
			t.Errorf("undone, the other's top line is %d, want %d", now, top)
		}
		a.core.doRedo()
		look("done again")
		if now := b.TopLine(); now != top+4 {
			t.Errorf("done again, the other's top line is %d, want %d", now, top+4)
		}
		shared := b.core.Buffer()
		b.core.SetBuffer(NewBuffer())
		b.core.SetBuffer(shared)
		if now := b.TopLine(); now != top+4 {
			t.Errorf("after another buffer was shown, the other's top line is %d, want %d", now, top+4)
		}
		if err := a.core.Batch(func() error {
			_, err := a.core.Replace(TextRange{From: TextPos{Line: 2}, To: TextPos{Line: 9}}, "")
			return err
		}); err != nil {
			t.Fatal(err)
		}
		look("lines taken out in a batch")
		a.core.SetValue("")
		look("emptied")
	}
}
