package decl_test

import (
	"strings"
	"testing"

	"github.com/yongjohnlee80/golib/decl"
	"github.com/yongjohnlee80/golib/parse/qml"
	"github.com/yongjohnlee80/golib/tui"
	tuidecl "github.com/yongjohnlee80/golib/tui/decl"
	"github.com/yongjohnlee80/golib/tui/decl/controls"
	"github.com/yongjohnlee80/golib/tui/decl/decltest"
	"github.com/yongjohnlee80/golib/tui/widget/core"
)

func sideBySide(keys ...string) core.Arrangement {
	var a core.Arrangement
	for _, k := range keys {
		a = append(a, core.PaneColumn{Share: 1, Rows: []core.PaneRow{{Key: k, Share: 1}}})
	}
	return a
}

// TestAHostArrangesADeclaredPanesByItsChildrensIds: the first child is shown alone until the host arranges
// them, by the ids they are declared with, a component's use by the id on the use; a declared TabStrip
// shows the host's tabs.
func TestAHostArrangesADeclaredPanesByItsChildrensIds(t *testing.T) {
	const page = `import tui 1.0
import demo 1.0
import demo.ui 1.0
Window {
    Shortcut { sequence: "F2"; onActivated: App.arrange() }
    Flex {
        direction: Tui.Vertical
        TabStrip { id: strip }
        SplitPanes {
            id: panes; Layout.fillHeight: true; minimumWidth: 8
            Text { id: one; text: "first" }
            SignIn { id: two }
            Text { id: three; text: "third" }
        }
    }
}`
	var panes *core.Panes
	var fits bool
	s := decltest.RunWith(t, 31, 5, func(p *tuidecl.Program) error {
		c, _ := p.Find("panes")
		panes, _ = tuidecl.PanesOf(c)
		c, _ = p.Find("strip")
		strip, ok := tuidecl.TabStripOf(c)
		if panes == nil || !ok {
			t.Fatal("the program finds no SplitPanes, or no TabStrip")
		}
		strip.SetTabs([]core.StripTab{{ID: "1", Label: "alpha"}})
		return nil
	}, tuidecl.LayoutSource("main.qml", []byte(page)), tuidecl.Singleton("demo", "1.0", "App"),
		tuidecl.Components(signIn, "ui", "demo.ui", "1.0"), tuidecl.Types(controls.Types()...),
		tuidecl.Handlers(map[string]decl.HandlerFunc{
			"App.login": func([]qml.SpecValue) error { return nil },
			"App.arrange": func([]qml.SpecValue) error {
				fits = panes.Fits(sideBySide("three", "one", "two", "two")) || panes.Fits(sideBySide("three", "two", "one"))
				return panes.Arrange(sideBySide("three", "two"))
			}}))
	s.WaitFor(t, "the tab, and the first child alone", func(screen string) bool {
		return strings.Contains(screen, "alpha") && strings.Contains(screen, "first") && !strings.Contains(screen, "│")
	})
	s.Keys(t, press(tui.KeyF2))
	s.WaitFor(t, "the third child beside the second", func(screen string) bool {
		rows := strings.Split(screen, "\n")
		return strings.HasPrefix(rows[1], "third") && strings.Contains(rows[1], "│") && !strings.Contains(screen, "first")
	})
	if !fits {
		t.Error("three panes of at least eight cells don't fit in thirty-one")
	}
}

// TestPanesChildrenNeedIds: a child without an id can't be arranged, and the refusal says so.
func TestPanesChildrenNeedIds(t *testing.T) {
	for body, want := range map[string]string{
		`SplitPanes { Text { id: a; text: "a" } Text { text: "b" } }`: "child 1 has none",
		`SplitPanes { }`:                                             "at least one child",
		`TabStrip { Text { text: "a" } }`:                            "its tabs are the host's",
		`SplitPanes { minimumWidth: -1; Text { id: a; text: "a" } }`: "whole number of cells",
	} {
		_, err := tuidecl.NewProgram(tuidecl.LayoutSource("main.qml", []byte("import tui 1.0\nWindow {\n"+body+"\n}")))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v; want it refused with %q", body, err, want)
		}
	}
}

// TestAFocusScopeSaysWhenFocusComesAndGoes: once as the focus comes within it, and once as it leaves, not
// for a move inside it, nor for the terminal's own focus; and it says so too when the focused widget was
// taken out of the tree.
func TestAFocusScopeSaysWhenFocusComesAndGoes(t *testing.T) {
	const page = `import tui 1.0
import demo 1.0
Window {
    Shortcut { sequence: "F2"; onActivated: App.drop() }
    Flex {
        direction: Tui.Vertical
        FocusScope {
            onActiveFocusChanged: App.one(active)
            Flex { id: row; direction: Tui.Vertical
                Button { id: a; text: "a" }
                Button { id: b; text: "b" }
            }
        }
        FocusScope {
            onActiveFocusChanged: App.two(active)
            Button { id: c; text: "c" }
        }
    }
}`
	one, two, both := &recorder{}, &recorder{}, &recorder{}
	hear := func(r *recorder) decl.HandlerFunc {
		return func(args []qml.SpecValue) error { _ = both.handler(args); return r.handler(args) }
	}
	var row *tui.Flex
	var a, b tui.Component
	s := decltest.RunWith(t, 20, 6, func(p *tuidecl.Program) error {
		c, _ := p.Find("row")
		row, _ = c.(*tui.Flex)
		a, _ = p.Find("a")
		b, _ = p.Find("b")
		if row == nil || a == nil || b == nil {
			t.Fatal("the program finds no row, a or b")
		}
		return nil
	}, tuidecl.LayoutSource("main.qml", []byte(page)), tuidecl.Singleton("demo", "1.0", "App"), tuidecl.Types(controls.Types()...),
		tuidecl.Handlers(map[string]decl.HandlerFunc{"App.one": hear(one), "App.two": hear(two),
			"App.drop": func([]qml.SpecValue) error { row.Remove(a); row.Remove(b); return nil }}))
	s.WaitForText(t, "c")
	tab := press(tui.KeyTab)
	said := func(want1, want2 string) {
		t.Helper()
		of := func(rec *recorder, want string) string {
			return strings.Join(hits(t, rec, len(strings.Fields(want))), " ")
		}
		g1, g2 := of(one, want1), of(two, want2)
		if g1 != want1 || g2 != want2 {
			t.Fatalf("the scopes said %q and %q, want %q and %q", g1, g2, want1, want2)
		}
	}
	for len(one.all()) == 0 { // the first Tab, unless the program starts with a focused
		s.Keys(t, tab)
	}
	s.Keys(t, tui.FocusEvent{Terminal: true}, tui.FocusEvent{Terminal: true, Gained: true})
	said("true", "")
	s.Keys(t, tab) // to b, or from b on: a's scope has two stops
	if len(two.all()) == 0 {
		s.Keys(t, tab)
	}
	said("true false", "true")
	s.Keys(t, tab)
	said("true false true", "true false")
	s.Keys(t, press(tui.KeyF2))
	said("true false true false", "true false true")
	all := hits(t, both, 7)
	if last := strings.Join(all[len(all)-2:], " "); last != "false true" {
		t.Errorf("as its widgets were taken out the scopes said %q last; want the loss before the gain", last)
	}
}
