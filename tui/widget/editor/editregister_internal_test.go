package editor

import (
	"testing"

	"github.com/yongjohnlee80/golib/tui"
)

func TestEditRegister(t *testing.T) {
	var r editRegister
	if r.holds() {
		t.Fatal("a zero register holds something")
	}
	r.set("", true) // an empty line, yanked whole
	if !r.holds() {
		t.Fatal("an empty line-wise yank is not pasteable")
	}
	r.set("word", false)
	if text, lw := r.content(); text != "word" || lw {
		t.Fatalf("content %q %v; want word, charwise", text, lw)
	}
}

// TestCoresShareTheirRegisters: what one of two cores yanks or records the other puts and plays, and one
// that may not yank stays so; without ShareRegisters each has its own.
func TestCoresShareTheirRegisters(t *testing.T) {
	keys := func(c *EditorCore, s string) {
		for _, r := range s {
			c.HandleKey(tui.KeyEvent{Code: r, Text: string(r)})
		}
	}
	a, b, apart, viewer := NewEditorCore(), NewEditorCore(), NewEditorCore(), NewEditorCore(CoreYank(false))
	for _, c := range []*EditorCore{a, b, apart, viewer} {
		c.SetValue("one\ntwo")
	}
	b.ShareRegisters(a)
	viewer.ShareRegisters(b)
	b.ShareRegisters(nil)
	keys(a, "yy")
	keys(b, "p")
	keys(apart, "p")
	if got := b.Value(); got != "one\none\ntwo" {
		t.Errorf("a line yanked in a, put in b: %q", got)
	}
	if got := apart.Value(); got != "one\ntwo" {
		t.Errorf("a core of its own put another's line: %q", got)
	}
	keys(a, "qmddq")
	keys(b, "@m")
	if got := b.Value(); got != "one\ntwo" {
		t.Errorf("a macro recorded in a, played in b: %q", got)
	}
	a.SetRegister("kept", false)
	keys(viewer, "yy")
	if text, _ := a.Register(); text != "kept" {
		t.Errorf("a core that may not yank wrote %q into the shared registers", text)
	}
}
