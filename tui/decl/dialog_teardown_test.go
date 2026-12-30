package decl_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/yongjohnlee80/golib/decl"
	"github.com/yongjohnlee80/golib/parse/qml"
	"github.com/yongjohnlee80/golib/tui"
	tuidecl "github.com/yongjohnlee80/golib/tui/decl"
	"github.com/yongjohnlee80/golib/tui/decl/decltest"
)

// TestAProgramEndsWithADialogOpen: a program ended while a dialog with an onClosed handler is open ends
// as any other does. No handler runs and no error is kept; one closed before the end is heard once.
func TestAProgramEndsWithADialogOpen(t *testing.T) {
	for _, dialog := range []string{
		`Dialog { id: ask; title: "asked"; onClosed: App.closed(); onRejected: App.closed(); Text { text: "sure?" } }`,
		`FileDialog { id: ask; title: "asked"; onClosed: App.closed(); onRejected: App.closed() }`,
	} {
		for _, closeFirst := range []bool{false, true} {
			heard := 0
			src := "import tui 1.0\nimport app 1.0\nWindow {\n    Text { text: \"page\" }\n    " + dialog + "\n}\n"
			backend := tui.NewTestBackend(60, 20)
			p, err := tuidecl.NewProgram(
				tuidecl.Singleton("app", "1.0", "App"),
				tuidecl.LayoutSource("main.qml", []byte(src)),
				tuidecl.Handlers(map[string]decl.HandlerFunc{"App.closed": func([]qml.SpecValue) error { heard++; return nil }}),
				tuidecl.ErrorSink(func(err error) { t.Errorf("an error was kept: %v", err) }),
				tuidecl.AppOptions(tui.WithBackend(backend)))
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			p.Post(func() {
				if err := p.Call("ask", "open"); err != nil {
					t.Error(err)
				}
				if closeFirst {
					if err := p.Call("ask", "close"); err != nil {
						t.Error(err)
					}
				}
				p.Post(cancel)
			})
			if err := p.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
				t.Errorf("closed first %v: the run ended with %v", closeFirst, err)
			}
			if want := map[bool]int{false: 0, true: 1}[closeFirst]; heard != want {
				t.Errorf("closed first %v: a handler ran %d times, want %d", closeFirst, heard, want)
			}
		}
	}
}

// TestADialogThatGoesLiveRaisesNothing: a reload that drops an open dialog, one that builds it anew, and
// a delegate whose row goes close it on screen, and no handler of it runs: they went with the node. The
// program goes on, and a dialog of it that is closed is heard.
func TestADialogThatGoesLiveRaisesNothing(t *testing.T) {
	doc := func(rest string) string {
		return "import tui 1.0\nimport app 1.0\nWindow {\n    Text { text: \"page\" }\n" + rest +
			"    Dialog { id: other; title: \"other\"; onClosed: App.closed(\"other\"); Text { text: \"stays\" } }\n}\n"
	}
	ask := func(title string) string {
		return "    Dialog { id: ask; title: \"" + title + "\"; width: " + map[string]string{"one": "20", "two": "24"}[title] +
			"; onClosed: App.closed(\"ask\"); Text { text: \"sure?\" } }\n"
	}
	rows := tuidecl.NewListModel("key", "label")
	for _, c := range []struct {
		name, before, open string
		gone               func(p *tuidecl.Program) error
	}{
		{"dropped by a reload", ask("one"), "ask", func(p *tuidecl.Program) error { _, err := p.Reload([]byte(doc(""))); return err }},
		{"built anew by a reload", ask("one"), "ask", func(p *tuidecl.Program) error { _, err := p.Reload([]byte(doc(ask("two")))); return err }},
		{"its row gone", "    Instantiator { model: App.rows; Dialog { title: model.label; onClosed: App.closed(\"ask\"); Text { text: \"sure?\" } } }\n", "",
			func(*tuidecl.Program) error { rows.Reset(nil); return nil }},
	} {
		t.Run(c.name, func(t *testing.T) {
			rows.Reset([]tuidecl.Row{{"key": "a", "label": "one"}})
			var heard []string
			s := decltest.Run(t, 60, 20, tuidecl.Singleton("app", "1.0", "App"), tuidecl.LayoutSource("main.qml", []byte(doc(c.before))),
				tuidecl.Sources(map[string]any{"App.rows": rows}),
				tuidecl.Handlers(map[string]decl.HandlerFunc{
					"App.closed": func(a []qml.SpecValue) error { heard = append(heard, a[0].Raw); return nil }}))
			call := func(id, method string) {
				onScreenLoop(t, s, func() {
					if err := s.Program.Call(id, method); err != nil {
						t.Error(err)
					}
				})
			}
			if c.open != "" {
				call(c.open, "open")
			} else {
				onScreenLoop(t, s, func() { // a delegate's id is its own: opened by its node
					tree := s.Program.Tree()
					for _, n := range tree.Children(tree.Root()) {
						if typ, _ := tree.TypeOf(n); typ == "Dialog" {
							if err := s.Program.InvokeNode(n, "open"); err != nil {
								t.Error(err)
							}
							return
						}
					}
					t.Error("the delegate built no dialog")
				})
			}
			s.WaitForText(t, "sure?")
			onScreenLoop(t, s, func() {
				if err := c.gone(s.Program); err != nil {
					t.Error(err)
				}
			})
			s.WaitFor(t, "the dialog gone", func(sc string) bool { return !strings.Contains(sc, "sure?") })
			call("other", "open")
			s.WaitForText(t, "stays")
			call("other", "close")
			onScreenLoop(t, s, func() {
				if !slices.Equal(heard, []string{"other"}) {
					t.Errorf("heard %q, want the other dialog's close alone", heard)
				}
			})
		})
	}
}
