package decl_test

import (
	"io/fs"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/yongjohnlee80/golib/decl"
	"github.com/yongjohnlee80/golib/parse/qml"
	"github.com/yongjohnlee80/golib/tui"
	tuidecl "github.com/yongjohnlee80/golib/tui/decl"
	"github.com/yongjohnlee80/golib/tui/decl/controls"
	"github.com/yongjohnlee80/golib/tui/decl/decltest"
	"github.com/yongjohnlee80/golib/tui/widget/files"
)

// folderdialog_test.go: a FolderDialog is the picker's layout over a folder —
// the document's fields, then the path, over the listing, the preview beside
// it — and answers Select with the folder the path holds.

var notesFS = fstest.MapFS{
	"notes/a.md":       {Data: []byte("# alpha\n")},
	"notes/deep/b.md":  {Data: []byte("# beta\n")},
	"elsewhere/c.md":   {Data: []byte("# gamma\n")},
	"notes/readme.txt": {Data: []byte("plain\n")},
}

func runFolderDialog(t *testing.T, rec *recorder) *decltest.Screen {
	t.Helper()
	return runFolderDialogWith(t, rec, "", "")
}

// runFolderDialogWith is runFolderDialog with more of the Window's properties (window) and of
// the dialog's (dialog), each a line of QML.
func runFolderDialogWith(t *testing.T, rec *recorder, window, dialog string) *decltest.Screen {
	t.Helper()
	return runFolderDialogOn(t, rec, files.FileSource{FS: notesFS, Root: "/"}, window, dialog)
}

// runFolderDialogOn is runFolderDialogWith over the files src.
func runFolderDialogOn(t *testing.T, rec *recorder, src files.FileSource, window, dialog string) *decltest.Screen {
	t.Helper()
	s := decltest.Run(t, 90, 22,
		tuidecl.LayoutSource("main.qml", []byte("import tui 1.0\nimport demo 1.0\n"+`Window {
    `+window+`
    Text { text: "behind" }
    FolderDialog {
        id: fd
        title: "add a workspace"
        currentFolder: "/notes"
        `+dialog+`
        Frame { title: "title"; TextField { id: wsName; text: "untitled" } }
        onAccepted: App.use(wsName.text, selectedFolder)
    }
}`)),
		tuidecl.Singleton("demo", "1.0", "App"),
		tuidecl.Types(controls.Types()...),
		tuidecl.Files(src),
		tuidecl.Handlers(map[string]decl.HandlerFunc{"App.use": rec.handler}))
	s.WaitForText(t, "behind")
	onScreenLoop(t, s, func() {
		if err := s.Program.Call("fd", "open"); err != nil {
			t.Error(err)
		}
	})
	s.WaitForText(t, "add a workspace")
	return s
}

// TestAFolderDialogIsThePickersLayout: the document's field on top, holding
// its text, then the path at the folder, over the listing; the preview beside
// them; Select and Close (q) beneath.
func TestAFolderDialogIsThePickersLayout(t *testing.T) {
	s := runFolderDialog(t, &recorder{})
	s.WaitFor(t, "the whole picker", func(sc string) bool {
		return strings.Contains(sc, "untitled") && strings.Contains(sc, "/notes") && strings.Contains(sc, "a.md") &&
			strings.Contains(sc, "Preview") && strings.Contains(sc, "[ Close (q) ]") && strings.Contains(sc, "[ Select ]")
	})
	rows := strings.Split(s.String(), "\n")
	at := func(sub string) int {
		for i, r := range rows {
			if strings.Contains(r, sub) {
				return i
			}
		}
		t.Fatalf("%q is not on screen:\n%s", sub, s)
		return -1
	}
	if title, folder, list, preview := at("┌ title"), at("┌ Folder"), at("a.md"), at("┌ Preview"); !(title < folder && folder < list && preview == title) {
		t.Fatalf("rows: title %d, Folder %d, list %d, Preview %d; want title over Folder over the list, the preview beside the title\n%s",
			title, folder, list, preview, s)
	}
}

// TestSelectAnswersWithTheFieldAndTheFolder: into a folder by the listing,
// then Select: the handler has what the document's field holds, and the
// folder the path followed to.
func TestSelectAnswersWithTheFieldAndTheFolder(t *testing.T) {
	rec := &recorder{}
	s := runFolderDialog(t, rec)
	s.WaitForText(t, "untitled")
	s.Keys(t, decltest.Ctrl('u')) // the title field has the keyboard first
	s.Keys(t, decltest.Type("kb")...)
	s.Keys(t, decltest.Ctrl('j'), decltest.Ctrl('j'))                                                                    // to the path, then the listing
	s.Keys(t, tui.KeyEvent{Kind: tui.KeyPress, Code: tui.KeyDown}, tui.KeyEvent{Kind: tui.KeyPress, Code: tui.KeyEnter}) // deep/
	s.WaitForText(t, "b.md")
	s.Keys(t, decltest.Rune('s')) // Select, its mnemonic, from the listing
	s.WaitFor(t, "the dialog closed", func(sc string) bool { return !strings.Contains(sc, "add a workspace") })
	got := rec.args()
	if len(got) != 2 || got[0].Raw != "kb" || got[1].Raw != "/notes/deep" {
		t.Fatalf("App.use got %v, want (kb, /notes/deep)", got)
	}
}

// TestSelectTakesTheHighlightedFolder: the path follows the cursor in the listing, so the folder highlighted is the one
// chosen, without going into it; on a file, and on the way up, it is the folder listed.
func TestSelectTakesTheHighlightedFolder(t *testing.T) {
	down, up := tui.KeyEvent{Kind: tui.KeyPress, Code: tui.KeyDown}, tui.KeyEvent{Kind: tui.KeyPress, Code: tui.KeyUp}
	for name, c := range map[string]struct {
		keys []tui.Event
		want string
	}{
		"the way up, as it opens": {nil, "/notes"},
		"a folder":                {[]tui.Event{down}, "/notes/deep"},
		"a file":                  {[]tui.Event{down, down}, "/notes"},
		"and back":                {[]tui.Event{down, down, up}, "/notes/deep"},
		"the way up again":        {[]tui.Event{down, up}, "/notes"},
	} {
		for _, async := range []bool{false, true} {
			rec := &recorder{}
			s := runFolderDialogOn(t, rec, files.FileSource{FS: notesFS, Root: "/", Async: async}, "", "")
			s.WaitForText(t, "readme.txt")
			s.Keys(t, decltest.Ctrl('j'), decltest.Ctrl('j')) // to the path, then the listing
			s.Keys(t, c.keys...)
			s.Keys(t, decltest.Rune('s'))
			s.WaitFor(t, "the dialog closed", func(sc string) bool { return !strings.Contains(sc, "add a workspace") })
			if got := rec.args(); len(got) != 2 || got[1].Raw != c.want {
				t.Errorf("%s (async %v): App.use got %v, want %s", name, async, got, c.want)
			}
		}
	}
}

// TestARowThatAListingHighlightsIsNoChoice: coming up out of a folder the cursor is on that folder, and Select still
// takes the one listed, which the path says; moved away and back, the cursor chooses it.
func TestARowThatAListingHighlightsIsNoChoice(t *testing.T) {
	key := func(code rune) tui.Event { return tui.KeyEvent{Kind: tui.KeyPress, Code: code} }
	for _, c := range []struct {
		moves []tui.Event
		want  string
	}{{nil, "/notes"}, {[]tui.Event{key(tui.KeyUp), key(tui.KeyDown)}, "/notes/deep"}} {
		rec := &recorder{}
		s := runFolderDialog(t, rec)
		s.WaitForText(t, "readme.txt")
		s.Keys(t, decltest.Ctrl('j'), decltest.Ctrl('j'), key(tui.KeyDown), key(tui.KeyEnter)) // the listing, into deep/
		s.WaitForText(t, "b.md")
		s.Keys(t, key(tui.KeyEnter)) // ../
		s.WaitForText(t, "readme.txt")
		s.Keys(t, c.moves...)
		s.Keys(t, decltest.Rune('s'))
		s.WaitFor(t, "the dialog closed", func(sc string) bool { return !strings.Contains(sc, "add a workspace") })
		if got := rec.args(); len(got) != 2 || got[1].Raw != c.want {
			t.Errorf("after %d moves: App.use got %v, want %s", len(c.moves), got, c.want)
		}
	}
}

// TestAFolderDialogRefusesAPathThatIsNotAFolder, and stays open; q closes it
// from the listing.
func TestAFolderDialogRefusesAPathThatIsNotAFolder(t *testing.T) {
	rec := &recorder{}
	s := runFolderDialog(t, rec)
	s.WaitForText(t, "untitled")
	s.Keys(t, decltest.Ctrl('j')) // the path field
	s.Keys(t, decltest.Ctrl('u'))
	s.Keys(t, decltest.Type("/notes/a.md")...)
	s.Keys(t, tui.KeyEvent{Kind: tui.KeyPress, Code: tui.KeyTab}, tui.KeyEvent{Kind: tui.KeyPress, Code: tui.KeyTab}) // past the listing and preview
	s.Keys(t, decltest.Rune('s'))
	s.WaitForText(t, "not a folder")
	if got := rec.args(); len(got) != 0 {
		t.Fatalf("a file was chosen as the folder: %v", got)
	}
	s.Keys(t, decltest.Ctrl('j'), decltest.Rune('q'))
	s.WaitFor(t, "q closed it", func(sc string) bool { return !strings.Contains(sc, "add a workspace") })
}

// statGated is notesFS with each Stat held on its name until the test releases
// it, as a slow mount holds one; held past a few seconds it goes on, so a Stat
// made on the loop fails the test rather than hanging it.
type statGated struct {
	fstest.MapFS
	mu    sync.Mutex
	gates map[string]chan struct{}
	asked atomic.Int32
}

func (g *statGated) gate(name string) chan struct{} {
	g.mu.Lock()
	defer g.mu.Unlock()
	c, ok := g.gates[name]
	if !ok {
		c = make(chan struct{})
		g.gates[name] = c
	}
	return c
}

func (g *statGated) Stat(name string) (fs.FileInfo, error) {
	g.asked.Add(1)
	select {
	case <-g.gate(name):
	case <-time.After(5 * time.Second):
	}
	return g.MapFS.Stat(name)
}

// TestAFolderDialogChecksATypedPathOffTheLoop: of an Async source, Select on a
// typed path asks off the loop whether it is a folder; the dialog stays open
// and the loop answers while the check is held. A folder is then chosen, a
// file refused.
func TestAFolderDialogChecksATypedPathOffTheLoop(t *testing.T) {
	for _, c := range []struct {
		typed, stat string
		folder      bool
	}{{"/elsewhere", "elsewhere", true}, {"/notes/a.md", "notes/a.md", false}} {
		g := &statGated{MapFS: notesFS, gates: map[string]chan struct{}{}}
		rec := &recorder{}
		s := runFolderDialogOn(t, rec, files.FileSource{FS: g, Root: "/", Async: true}, "", "")
		s.WaitForText(t, "a.md")
		s.Keys(t, decltest.Ctrl('j')) // the path field
		s.Keys(t, decltest.Ctrl('u'))
		s.Keys(t, decltest.Type(c.typed)...)
		s.Keys(t, tui.KeyEvent{Kind: tui.KeyPress, Code: tui.KeyTab}, tui.KeyEvent{Kind: tui.KeyPress, Code: tui.KeyTab})
		s.Keys(t, decltest.Rune('s'))
		deadline := time.Now().Add(3 * time.Second)
		for g.asked.Load() < 1 && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
		}
		ran := false
		onScreenLoop(t, s, func() { ran = true })
		if g.asked.Load() < 1 || !ran || !strings.Contains(s.String(), "add a workspace") || len(rec.args()) != 0 {
			t.Fatalf("%s, while the check is held: asked %d, the loop ran %v, args %v\n%s", c.typed, g.asked.Load(), ran, rec.args(), s)
		}
		close(g.gate(c.stat))
		if c.folder {
			s.WaitFor(t, "the dialog closed", func(sc string) bool { return !strings.Contains(sc, "add a workspace") })
			if got := rec.args(); len(got) != 2 || got[1].Raw != c.typed {
				t.Fatalf("App.use got %v, want (untitled, %s)", got, c.typed)
			}
			continue
		}
		s.WaitForText(t, "not a folder")
		if got := rec.args(); len(got) != 0 {
			t.Fatalf("a file was chosen as the folder: %v", got)
		}
	}
}

// args is what the handler got, the last call's.
func (r *recorder) args() []qml.SpecValue {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]qml.SpecValue(nil), r.got...)
}

// TestAFolderDialogStartsAtItsSelectedFolder: selectedFolder, set, is where the dialog opens,
// not its currentFolder; preview: false leaves the listing the whole right of the left column.
func TestAFolderDialogStartsAtItsSelectedFolder(t *testing.T) {
	s := runFolderDialogWith(t, &recorder{}, "", `selectedFolder: "/notes/deep"
        preview: false`)
	s.WaitFor(t, "deep listed", func(sc string) bool { return strings.Contains(sc, "b.md") && strings.Contains(sc, "/notes/deep") })
	if strings.Contains(s.String(), "Preview") {
		t.Fatalf("preview: false, and a preview is on screen:\n%s", s)
	}
}

// TestAFolderDialogWearsTheWindowsPalette: the path field and the listing are dressed in the
// palette the dialog inherits, as a FileDialog's view is.
func TestAFolderDialogWearsTheWindowsPalette(t *testing.T) {
	s := runFolderDialogWith(t, &recorder{}, `palette.base: "blue"; palette.text: "white"`, "")
	s.WaitForText(t, "a.md")
	waitBG(t, s, "/notes", ansi(blue))
}

// TestAFolderDialogsShortcutIsItsKey: a Shortcut among the dialog's children fires while it is
// open, as a Dialog's does.
func TestAFolderDialogsShortcutIsItsKey(t *testing.T) {
	rec := &recorder{}
	s := runFolderDialogWith(t, rec, "", `Shortcut { sequence: "Ctrl+T"; onActivated: App.use("shortcut", "") }`)
	s.WaitForText(t, "untitled")
	s.Keys(t, decltest.Ctrl('t'))
	s.WaitFor(t, "the shortcut", func(string) bool { got := rec.args(); return len(got) > 0 && got[0].Raw == "shortcut" })
}

// TestAFolderDialogRefusesWhatItCannotTake: its buttons are its own, and its properties are typed.
func TestAFolderDialogRefusesWhatItCannotTake(t *testing.T) {
	for name, c := range map[string]struct{ src, want string }{
		"a button box":                          {`FolderDialog { DialogButtonBox { Button { text: "x"; DialogButtonBox.buttonRole: DialogButtonBox.AcceptRole } } }`, "buttons are its own"},
		"a dim that is not a bool":              {`FolderDialog { dim: "yes" }`, "dim"},
		"a FileDialog's children":               {`FileDialog { Text { text: "x" } }`, "takes no children"},
		"a FileDialog's bad mode":               {`FileDialog { fileMode: FileDialog.Nope }`, "fileMode"},
		"a FileDialog's dim that is not a bool": {`FileDialog { dim: "yes" }`, "dim"},
	} {
		if _, err := mountDoc(t, "import tui 1.0\nWindow { "+c.src+" }"); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want an error naming %q", name, err, c.want)
		}
	}
}

// TestASaveDialogsNameStartsEmptyEachOpening: with no selectedFile bound, a name typed and then
// closed away is not there the next time the dialog opens.
func TestASaveDialogsNameStartsEmptyEachOpening(t *testing.T) {
	s := decltest.Run(t, 90, 22,
		tuidecl.LayoutSource("main.qml", []byte("import tui 1.0\nimport demo 1.0\n"+`Window {
    Text { text: "behind" }
    FileDialog {
        id: sd
        title: "new file"
        fileMode: Tui.SaveFile
        currentFolder: "/notes"
    }
}`)),
		tuidecl.Singleton("demo", "1.0", "App"),
		tuidecl.Types(controls.Types()...),
		tuidecl.Files(files.FileSource{FS: notesFS, Root: "/"}))
	s.WaitForText(t, "behind")
	open := func() {
		onScreenLoop(t, s, func() {
			if err := s.Program.Call("sd", "open"); err != nil {
				t.Error(err)
			}
		})
		s.WaitForText(t, "new file")
	}
	open()
	s.Keys(t, decltest.Type("draft-name.md")...) // the name field has the keyboard
	s.WaitForText(t, "draft-name.md")
	s.Keys(t, tui.KeyEvent{Kind: tui.KeyPress, Code: tui.KeyEscape})
	s.WaitFor(t, "the dialog closed", func(sc string) bool { return !strings.Contains(sc, "new file") })
	open()
	s.WaitForText(t, "a.md")
	if strings.Contains(s.String(), "draft-name.md") {
		t.Fatalf("the name typed and closed away is back:\n%s", s)
	}
}

// TestADialogsSourceIsItsOwn: a FileDialog or FolderDialog bound to a host
// widget.FileSource lists it, not the program's Files; one bound to anything
// else is refused, naming the property.
func TestADialogsSourceIsItsOwn(t *testing.T) {
	own := fstest.MapFS{"mine/only-here.md": {Data: []byte("# mine\n")}}
	for _, kind := range []string{"FileDialog", "FolderDialog"} {
		t.Run(kind, func(t *testing.T) {
			s := decltest.Run(t, 90, 22,
				tuidecl.LayoutSource("main.qml", []byte("import tui 1.0\nimport demo 1.0\n"+`Window {
    Text { text: "behind" }
    `+kind+` { id: fd; title: "own files"; currentFolder: "/mine"; source: App.files }
}`)),
				tuidecl.Singleton("demo", "1.0", "App"),
				tuidecl.Types(controls.Types()...),
				tuidecl.Files(files.FileSource{FS: notesFS, Root: "/"}),
				tuidecl.Sources(map[string]any{"App.files": files.FileSource{FS: own, Root: "/"}}))
			s.WaitForText(t, "behind")
			onScreenLoop(t, s, func() {
				if err := s.Program.Call("fd", "open"); err != nil {
					t.Error(err)
				}
			})
			s.WaitForText(t, "only-here.md")
			if strings.Contains(s.String(), "a.md") {
				t.Fatalf("the dialog listed the program's files:\n%s", s)
			}
			// A rebinding lists the new source, at the dialog's folder.
			other := fstest.MapFS{"mine/the-other.md": {Data: []byte("# other\n")}}
			onScreenLoop(t, s, func() {
				if err := s.Program.Set("App.files", files.FileSource{FS: other, Root: "/"}); err != nil {
					t.Error(err)
				}
			})
			s.WaitForText(t, "the-other.md")
		})
	}
	for _, kind := range []string{"FileDialog", "FolderDialog"} {
		if _, err := mountDoc(t, "import tui 1.0\nWindow { "+kind+` { source: "/somewhere" } }`); err == nil ||
			!strings.Contains(err.Error(), "source takes a widget.FileSource the host binds, not a string") {
			t.Errorf("%s with a string source: %v, want it refused, naming source", kind, err)
		}
	}
}
