package widget_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/yongjohnlee80/golib/tui"
	"github.com/yongjohnlee80/golib/tui/widget/core"
	"github.com/yongjohnlee80/golib/tui/widget/files"
)

// picker_test.go: the file views are one layout — the fields over the list in
// the left column, the preview on the right — and Ctrl+h/j/k/l move among
// their parts.

func ctrl(r rune) tui.KeyEvent { return tui.KeyEvent{Code: r, Mods: tui.ModCtrl} }

// TestTheSaveViewsNameIsInTheLeftColumn: with a preview, the name field tops
// the left column, beside the preview, not across it.
func TestTheSaveViewsNameIsInTheLeftColumn(t *testing.T) {
	root := tree(t, map[string]string{"a.txt": "alpha"})
	b := files.NewFileSaveView(files.WithFileViewDir(root), files.WithFileViewPreview(true))
	h := startBrowser(t, b)
	defer h.stop()
	h.shows("Preview")
	name, preview := h.rowWith("File name"), h.rowWith("Preview")
	if name != preview {
		t.Fatalf("the name field (row %d) is not beside the preview (row %d):\n%s", name, preview, h.grid())
	}
	if list := h.rowWith("a.txt"); list <= name {
		t.Fatalf("the list (row %d) is not under the name field (row %d):\n%s", list, name, h.grid())
	}
}

// TestAFolderViewsPathFollowsTheListing: the path field holds the folder
// listed, into a folder and back out, and the folder chosen is the field's.
func TestAFolderViewsPathFollowsTheListing(t *testing.T) {
	root := tree(t, map[string]string{"sub/inner.md": "# in", "top.md": "# top"})
	b := files.NewFileFolderView(files.WithFileViewDir(root))
	h := startBrowser(t, b)
	defer h.stop()
	var p, sel string
	h.onLoop(func() { p, sel = b.Path(), b.Selected() })
	if p != root || sel != root {
		t.Fatalf("at the start: path %q, Selected %q; want %q", p, sel, root)
	}
	h.inject(key(tui.KeyDown), key(tui.KeyEnter)) // sub/
	h.shows("inner.md")
	var ok bool
	h.onLoop(func() { p, sel, ok = b.Path(), b.Selected(), b.Confirm() })
	if want := filepath.Join(root, "sub"); p != want || sel != want || !ok {
		t.Fatalf("in sub: path %q, Selected %q, Confirm %v; want %q, a choice", p, sel, ok, want)
	}
	h.inject(key(tui.KeyEnter)) // ../
	h.shows("top.md")
	h.onLoop(func() { p = b.Path() })
	if p != root {
		t.Fatalf("back out: path %q, want %q", p, root)
	}
}

// TestAPathTypedInTheFolderFieldListsIt, and one that is not a folder says so
// and is not chosen.
func TestAPathTypedInTheFolderFieldListsIt(t *testing.T) {
	root := tree(t, map[string]string{"deep/down/note.md": "# n", "file.md": "f"})
	b := files.NewFileFolderView(files.WithFileViewDir(root))
	h := startBrowser(t, b)
	defer h.stop()
	h.inject(ctrl('k')) // up from the list to the path field
	h.settle()
	h.inject(ctrl('u'))
	for _, r := range filepath.Join(root, "deep", "down") {
		h.inject(key(r))
	}
	h.inject(key(tui.KeyEnter))
	h.shows("note.md")
	h.inject(ctrl('u'))
	for _, r := range filepath.Join(root, "file.md") {
		h.inject(key(r))
	}
	h.inject(key(tui.KeyEnter))
	h.shows("not a folder")
	var ok bool
	var sel string
	h.onLoop(func() { ok, sel = b.Confirm(), b.Selected() })
	if ok || sel != "" {
		t.Fatalf("a file typed as the folder: Confirm %v, Selected %q; want neither", ok, sel)
	}
	if !strings.Contains(h.grid(), "note.md") {
		t.Fatalf("a bad path changed the listing:\n%s", h.grid())
	}
}

// TestAHostsFieldsTopTheColumnAndHaveTheKeyboard: a field the host gives is
// the first part: above the path, and where typing starts.
func TestAHostsFieldsTopTheColumnAndHaveTheKeyboard(t *testing.T) {
	root := tree(t, map[string]string{"n.md": "n"})
	title := core.NewTextInput()
	pane := core.NewBox(title, core.WithTitle("title"))
	b := files.NewFileFolderView(files.WithFileViewDir(root), files.WithFileViewFields(pane))
	h := startBrowser(t, b)
	defer h.stop()
	h.shows("title")
	if top, folder, list := h.rowWith("title"), h.rowWith("Folder"), h.rowWith("n.md"); !(top < folder && folder < list) {
		t.Fatalf("rows title %d, Folder %d, list %d: want them in that order\n%s", top, folder, list, h.grid())
	}
	for _, r := range "kb" {
		h.inject(key(r))
	}
	h.settle()
	var got string
	h.onLoop(func() { got = title.Value() })
	if got != "kb" {
		t.Fatalf("typing reached %q, want the host's field to hold kb", got)
	}
}

// TestCtrlHJKLMoveAmongTheParts: down and up the left column, across to the
// preview and back to where the keyboard was, and nowhere past the ends.
func TestCtrlHJKLMoveAmongTheParts(t *testing.T) {
	root := tree(t, map[string]string{"n.md": "n"})
	title := core.NewTextInput()
	b := files.NewFileFolderView(files.WithFileViewDir(root),
		files.WithFileViewFields(core.NewBox(title, core.WithTitle("title"))))
	h := startBrowser(t, b)
	defer h.stop()
	hint := func() string {
		var s string
		h.onLoop(func() { s = b.Hint() })
		return s
	}
	step := func(k tui.KeyEvent, want string) {
		t.Helper()
		h.inject(k)
		h.settle()
		if got := hint(); !strings.Contains(got, want) {
			t.Fatalf("after Ctrl+%c the keyboard is where the footer says %q, want %q", k.Code, got, want)
		}
	}
	step(ctrl('k'), "Enter:press") // the top: stays in the title field
	step(ctrl('j'), "Enter:go to folder")
	step(ctrl('j'), "↑↓:move")
	step(ctrl('j'), "↑↓:move") // the bottom: stays on the list
	step(ctrl('l'), "scroll")
	step(ctrl('h'), "↑↓:move") // back to the list, where it was
	step(ctrl('k'), "Enter:go to folder")
	step(ctrl('l'), "scroll")
	step(ctrl('h'), "Enter:go to folder") // back to the path, where it was
}

// TestCtrlHLWithoutAPreviewStayAndFromATabbedPreviewReturn: with no preview, Ctrl+l and Ctrl+h
// leave the keyboard on the list; in a preview entered by Tab, Ctrl+h goes back to the list.
func TestCtrlHLWithoutAPreviewStayAndFromATabbedPreviewReturn(t *testing.T) {
	root := tree(t, map[string]string{"n.md": "n"})
	bare := files.NewFileOpenView(files.WithFileViewDir(root), files.WithFileViewPreview(false))
	h := startBrowser(t, bare)
	for _, k := range []tui.KeyEvent{ctrl('l'), ctrl('h')} {
		h.inject(k)
		h.settle()
		var hint string
		h.onLoop(func() { hint = bare.Hint() })
		if !strings.Contains(hint, "or open file") {
			t.Fatalf("with no preview, Ctrl+%c moved the keyboard off the list: %q", k.Code, hint)
		}
	}
	h.stop()

	b := files.NewFileOpenView(files.WithFileViewDir(root))
	h = startBrowser(t, b)
	defer h.stop()
	hint := func() string {
		var s string
		h.onLoop(func() { s = b.Hint() })
		return s
	}
	h.inject(ctrl('h')) // on the list, not in the preview: nothing to go back from
	h.settle()
	if got := hint(); !strings.Contains(got, "or open file") {
		t.Fatalf("Ctrl+h on the list moved the keyboard: %q", got)
	}
	h.inject(tab())
	h.waitFor("the preview", func() bool { return strings.Contains(hint(), "scroll") })
	h.inject(ctrl('h'))
	h.waitFor("back on the list", func() bool { return strings.Contains(hint(), "or open file") })
}

// TestAFolderTypedRelativeIsUnderTheListing: a path typed without a leading / is a folder under
// the one listed.
func TestAFolderTypedRelativeIsUnderTheListing(t *testing.T) {
	root := tree(t, map[string]string{"deep/note.md": "# n", "top.md": "t"})
	b := files.NewFileFolderView(files.WithFileViewDir(root))
	h := startBrowser(t, b)
	defer h.stop()
	h.inject(ctrl('k'))
	h.settle()
	h.inject(ctrl('u'), key('d'), key('e'), key('e'), key('p'), key(tui.KeyEnter))
	h.shows("note.md")
	var sel string
	h.onLoop(func() { sel = b.Selected() })
	if want := filepath.Join(root, "deep"); sel != want {
		t.Fatalf("Selected %q after typing deep, want %q", sel, want)
	}
}

// TestASaveViewsNameIsTheFileNamed: no name is no choice; a name written from the root is that
// file, wherever the listing is.
func TestASaveViewsNameIsTheFileNamed(t *testing.T) {
	root := tree(t, map[string]string{"sub/": "", "a.txt": "a"})
	b := files.NewFileSaveView(files.WithFileViewDir(root))
	h := startBrowser(t, b)
	defer h.stop()
	var ok bool
	var sel string
	h.onLoop(func() { ok, sel = b.Confirm(), b.Selected() })
	if ok || sel != "" {
		t.Fatalf("no name: Confirm %v, Selected %q; want neither", ok, sel)
	}
	want := filepath.Join(root, "sub", "new.txt")
	for _, r := range want {
		h.inject(key(r))
	}
	h.barrier(nil) // every key read before Confirm, which takes the name as it is
	h.onLoop(func() { ok, sel = b.Confirm(), b.Selected() })
	if !ok || sel != want {
		t.Fatalf("named %s: Confirm %v, Selected %q", want, ok, sel)
	}
}
