package decl_test

import (
	"context"
	"errors"
	"testing"

	"github.com/yongjohnlee80/golib/decl"
	"github.com/yongjohnlee80/golib/parse/qml"
	"github.com/yongjohnlee80/golib/tui"
	tuidecl "github.com/yongjohnlee80/golib/tui/decl"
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
