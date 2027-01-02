package lsp_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
	"unicode/utf8"

	"github.com/yongjohnlee80/golib/lsp"
	"github.com/yongjohnlee80/golib/lsp/jsonrpc"
	"github.com/yongjohnlee80/golib/lsp/lsptest"
)

// root is a folder of this system's, and at a file in it.
var root = filepath.Join(filepath.VolumeName(absolute()), string(filepath.Separator), "work", "proj")

func absolute() string { p, _ := filepath.Abs("."); return p }

func at(name string) string { return filepath.Join(root, name) }

// rig is a client and its server, in synctest's bubble.
type rig struct {
	t   *testing.T
	s   *lsp.Server
	srv *lsptest.Server

	mu     sync.Mutex
	events []string
}

func (r *rig) tell(format string, args ...any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, fmt.Sprintf(format, args...))
}

// told is what the client was told since the last time.
func (r *rig) told() []string {
	synctest.Wait()
	r.mu.Lock()
	defer r.mu.Unlock()
	out := r.events
	r.events = nil
	return out
}

func (r *rig) want(what string, want ...string) {
	r.t.Helper()
	if got := r.told(); !slices.Equal(got, want) {
		r.t.Errorf("%s: told\n%s\nwant\n%s", what, strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func (r *rig) heard(what string, want ...string) {
	r.t.Helper()
	synctest.Wait()
	p := r.srv.Program()
	if got := p.Heard(); !slices.Equal(got, want) {
		r.t.Errorf("%s: the server heard\n%s\nwant\n%s", what, strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	p.Forget()
}

func (r *rig) open(name, text string, version uint64) *lsp.Doc {
	r.t.Helper()
	d, err := r.s.Open(at(name), "go", []byte(text), version)
	if err != nil {
		r.t.Fatal(err)
	}
	return d
}

// stuck makes the server read nothing, and waits until the client's writer waits for it.
func (r *rig) stuck() {
	synctest.Wait()
	r.srv.Program().Hold()
	r.s.SettingsChanged()
	synctest.Wait()
}

func (r *rig) letGo() {
	r.srv.Program().Go()
	synctest.Wait()
}

const settingsNote = `workspace/didChangeConfiguration {"settings":null}`

// run runs f with a client whose server is Ready, or is whatever wants says.
func run(t *testing.T, srv *lsptest.Server, want lsp.State, f func(r *rig)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		r := &rig{t: t, srv: srv}
		r.s = lsp.Start(lsp.Config{Name: "testls", Root: root, Launch: srv.Launch,
			Settings: func(section string) any { return map[string]string{"section": section} },
			Events: lsp.Events{
				StateChanged: func(s lsp.State, err error) {
					text := ""
					if err != nil {
						text = ": " + err.Error()
					}
					r.tell("%v%s", s, text)
				},
				Diagnostics: func(path string, version uint64, list []lsp.Diagnostic) {
					text := ""
					for _, d := range list {
						text += " " + d.Message
					}
					r.tell("%s at %d:%s", filepath.Base(path), version, text)
				},
				Watch: func(w []lsp.Watch) { r.tell("%d patterns", len(w)) },
				Progress: func(p lsp.Progress) {
					r.tell("progress %s %s %s %s %d", p.Token, p.Kind, p.Title, p.Message, p.Percent)
				},
				Message: func(m lsp.Message) { r.tell("message %d %s %t", m.Kind, m.Text, m.Shown) },
			}})
		defer func() {
			if err := r.s.Close(context.Background()); err != nil {
				t.Errorf("Close: %v", err)
			}
		}()
		synctest.Wait()
		if got, err := r.s.State(); got != want {
			t.Fatalf("the server is %v (%v), want %v", got, err, want)
		}
		r.told()
		f(r)
	})
}

// answering is a server that takes changes and answers hover with the text it has.
func answering() *lsptest.Server {
	return &lsptest.Server{
		Capabilities: map[string]any{"positionEncoding": "utf-8", "hoverProvider": true, "workspaceSymbolProvider": true,
			"textDocumentSync": map[string]any{"openClose": true, "change": 2, "save": true}},
		Answers: map[string]lsptest.Answer{"textDocument/hover": func(p *lsptest.Program, _ json.RawMessage) (any, error) {
			text, _ := p.Text(at("a.go"))
			return text, nil
		}},
	}
}

// hover asks about a.go off this goroutine; the answer comes as text.
func hover(ctx context.Context, d *lsp.Doc, version uint64) chan string {
	out := make(chan string, 1)
	go func() {
		got, err := lsp.Ask[string](ctx, d, version, "textDocument/hover", map[string]any{"version": version})
		if err != nil {
			got = "error: " + err.Error()
		}
		out <- got
	}()
	synctest.Wait()
	return out
}

func asked(version int) string { return fmt.Sprintf(`textDocument/hover {"version":%d}`, version) }

// TestAServerAndItsFiles: a file opened before the server is Ready is given to it then; changes, a save and a close
// follow, each as little as it can be.
func TestAServerAndItsFiles(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		srv := answering()
		s := lsp.Start(lsp.Config{Name: "testls", Root: root, Launch: srv.Launch})
		d, err := s.Open(at("a.go"), "go", []byte("package a\n"), 7)
		if err != nil {
			t.Fatal(err)
		}
		r := &rig{t: t, s: s, srv: srv}
		r.heard("the start", "textDocument/didOpen package a")
		d.Change([]byte("package ab\n"), 8)
		r.heard("a change", "textDocument/didChange package ab")
		d.Change([]byte("package ab\n"), 9)
		r.heard("a change to the same text")
		d.Save()
		r.heard("a save", "textDocument/didSave package ab")
		if _, err := s.Open(at("a.go"), "go", nil, 1); !errors.Is(err, lsp.ErrOpen) {
			t.Errorf("opened again: %v", err)
		}
		d.Close()
		d.Close()
		d.Change([]byte("x"), 10)
		r.heard("a close", "textDocument/didClose a.go")
		d, _ = s.Open(at("a.go"), "go", []byte("again"), 1)
		r.heard("opened again", "textDocument/didOpen again")
		if d.Path() != at("a.go") {
			t.Errorf("the path is %s", d.Path())
		}
		if err := s.Close(context.Background()); err != nil {
			t.Error(err)
		}
		if p := srv.Program(); !p.Ended() || p.Wait() != nil {
			t.Errorf("the program ended with %v, want by itself", p.Wait())
		}
		if state, _ := s.State(); state != lsp.Closed {
			t.Errorf("after Close it is %v", state)
		}
		if _, err := s.Open(at("b.go"), "go", nil, 1); !errors.Is(err, lsp.ErrServerClosed) {
			t.Errorf("opened after Close: %v", err)
		}
	})
}

// TestTypingWhileTheServerIsStuck: no call waits, and one text for each file is what waits.
func TestTypingWhileTheServerIsStuck(t *testing.T) {
	run(t, answering(), lsp.Ready, func(r *rig) {
		a, b := r.open("a.go", "a", 1), r.open("b.go", "b", 1)
		r.heard("the start", "textDocument/didOpen a", "textDocument/didOpen b")
		r.stuck()
		began := time.Now()
		for i := range 500 {
			a.Change(fmt.Appendf(nil, "a%d", i), uint64(i+2))
			b.Change(fmt.Appendf(nil, "b%d", i), uint64(i+2))
		}
		if d := time.Since(began); d != 0 {
			r.t.Errorf("the changes took %v", d)
		}
		r.letGo()
		r.heard("the changes", settingsNote, "textDocument/didChange a499", "textDocument/didChange b499")
	})
}

// TestAQuestionKeepsItsText: the server hears the text that it is about, the question, and the newer text. Another
// file's changes are merged past it. Without the question the newest text alone.
func TestAQuestionKeepsItsText(t *testing.T) {
	run(t, answering(), lsp.Ready, func(r *rig) {
		a, b := r.open("a.go", "a1", 1), r.open("b.go", "b1", 1)
		r.stuck()
		r.srv.Program().Forget()
		a.Change([]byte("a5"), 5)
		b.Change([]byte("b2"), 2)
		got := hover(context.Background(), a, 5)
		a.Change([]byte("a6"), 6)
		a.Change([]byte("a7"), 7)
		b.Change([]byte("b3"), 3)
		if late := <-hover(context.Background(), a, 5); late != "error: "+lsp.ErrOutdated.Error() {
			r.t.Errorf("a question for the older text: %s", late)
		}
		r.letGo()
		r.heard("the order", settingsNote, "textDocument/didChange a5", "textDocument/didChange b3", asked(5), "textDocument/didChange a7")
		if text := <-got; text != "a5" && text != "a7" { // the answer reads the server's text as it is by then
			r.t.Errorf("the answer: %s", text)
		}

		r.stuck()
		a.Change([]byte("a8"), 8)
		ctx, cancel := context.WithCancel(context.Background())
		first, second := hover(ctx, a, 8), hover(context.Background(), a, 8)
		a.Change([]byte("a9"), 9)
		cancel()
		if text := <-first; text != "error: context canceled" {
			r.t.Errorf("a question that nobody waits for: %s", text)
		}
		r.letGo()
		r.heard("one of two questions", settingsNote, "textDocument/didChange a8", asked(8), "textDocument/didChange a9")
		<-second

		r.stuck()
		a.Change([]byte("a10"), 10)
		ctx, cancel = context.WithCancel(context.Background())
		gone := hover(ctx, a, 10)
		a.Change([]byte("a11"), 11)
		cancel()
		<-gone
		r.letGo()
		r.heard("no question", settingsNote, "textDocument/didChange a11")
	})
}

// TestQuestionsThatEnd: at once for a file that is closed, a text that is another, a thing the server can't do; and for
// one that waits, as its file is closed.
func TestQuestionsThatEnd(t *testing.T) {
	srv := answering()
	srv.Answers["workspace/symbol"] = func(*lsptest.Program, json.RawMessage) (any, error) { return []string{"x"}, nil }
	var busy chan error
	srv.Answers["textDocument/hover"] = func(*lsptest.Program, json.RawMessage) (any, error) { return nil, <-busy }
	run(t, srv, lsp.Ready, func(r *rig) {
		busy = make(chan error) // the bubble's own
		d := r.open("a.go", "a", 1)
		if _, err := lsp.Ask[any](context.Background(), d, 1, "textDocument/rename", nil); !errors.Is(err, lsp.ErrNotSupported) {
			r.t.Errorf("what it can't do: %v", err)
		}
		if got, err := lsp.AskServer[[]string](context.Background(), r.s, "workspace/symbol", map[string]string{"query": "x"}); err != nil || len(got) != 1 {
			r.t.Errorf("about no file: %q, %v", got, err)
		}
		for code, want := range map[int64]string{jsonrpc.ContentModified: lsp.ErrOutdated.Error(), jsonrpc.ServerCancelled: lsp.ErrOutdated.Error(), jsonrpc.RequestFailed: "testls: textDocument/hover: no"} {
			got := hover(context.Background(), d, 1)
			busy <- &jsonrpc.Error{Code: code, Message: "no"}
			if text := <-got; text != "error: "+want {
				r.t.Errorf("the server's error %d: %s", code, text)
			}
		}
		r.stuck()
		d.Change([]byte("b"), 2)
		got := hover(context.Background(), d, 2)
		d.Close()
		if text := <-got; text != "error: "+lsp.ErrOutdated.Error() {
			r.t.Errorf("its file was closed: %s", text)
		}
		r.srv.Program().Forget()
		r.letGo()
		r.heard("the rest", settingsNote, "textDocument/didClose a.go")
		if text := <-hover(context.Background(), d, 2); text != "error: "+lsp.ErrOutdated.Error() {
			r.t.Errorf("about a closed file: %s", text)
		}
	})
}

// TestAQuestionNobodyWaitsFor: the caller is back at once, the server hears that it is cancelled, and its late answer
// harms nothing.
func TestAQuestionNobodyWaitsFor(t *testing.T) {
	srv := answering()
	var busy chan error
	srv.Answers["textDocument/hover"] = func(*lsptest.Program, json.RawMessage) (any, error) { return "late", <-busy }
	run(t, srv, lsp.Ready, func(r *rig) {
		busy = make(chan error) // the bubble's own
		d := r.open("a.go", "a", 1)
		ctx, cancel := context.WithCancel(context.Background())
		got := hover(ctx, d, 1)
		r.srv.Program().Forget()
		cancel()
		if text := <-got; text != "error: context canceled" {
			r.t.Errorf("the question: %s", text)
		}
		r.heard("the cancelled one", `$/cancelRequest {"id":2}`)
		busy <- nil
		d.Change([]byte("b"), 2)
		r.heard("after it", "textDocument/didChange b")
	})
}

// TestTheTextsThatQuestionsKeep don't grow without end: the oldest question ends, and the server goes on.
func TestTheTextsThatQuestionsKeep(t *testing.T) {
	run(t, answering(), lsp.Ready, func(r *rig) {
		d := r.open("a.go", "a", 1)
		r.stuck()
		var got []chan string
		for i := range 6 {
			text := []byte(strings.Repeat(string(rune('b'+i)), lsp.MaxText))
			d.Change(text, uint64(i+2))
			got = append(got, hover(context.Background(), d, uint64(i+2)))
		}
		d.Change([]byte("the end"), 20)
		r.letGo()
		for i, c := range got {
			text := <-c
			if over := text == "error: "+lsp.ErrOutdated.Error(); over != (i < 2) {
				r.t.Errorf("question %d: %.60s", i, text)
			}
		}
		if text, _ := r.srv.Program().Text(at("a.go")); text != "the end" {
			r.t.Errorf("the server has %.60q", text)
		}
		r.want("the server goes on")
	})
}

// TestATextThatIsTooLarge: refused as it is opened; one that grows past the limit is taken from the server with what it
// said of it, and given again once it is smaller.
func TestATextThatIsTooLarge(t *testing.T) {
	run(t, answering(), lsp.Ready, func(r *rig) {
		big := []byte(strings.Repeat("x", lsp.MaxText+1))
		if _, err := r.s.Open(at("big.go"), "go", big, 1); !errors.Is(err, lsp.ErrTooLarge) {
			r.t.Errorf("opened: %v", err)
		}
		d := r.open("a.go", "a", 1)
		synctest.Wait()
		r.srv.Program().Diagnose(at("a.go"), lsp.Diagnostic{Message: "bad"})
		r.want("a diagnostic", "a.go at 1: bad")
		r.srv.Program().Forget()
		d.Change(big, 2)
		r.heard("it grew", "textDocument/didClose a.go")
		r.want("what was said of it", "a.go at 0:")
		if text := <-hover(context.Background(), d, 2); !strings.Contains(text, lsp.ErrTooLarge.Error()) {
			r.t.Errorf("about it: %s", text)
		}
		d.Change([]byte("small"), 3)
		r.heard("smaller again", "textDocument/didOpen small")
		r.srv.Program().Diagnose(at("a.go"), lsp.Diagnostic{Message: "bad"})
		r.want("of the smaller one", "a.go at 3: bad")
	})
}

// TestACrash: the question ends, the caller is told and what the server said is taken back, and the next program has the
// newest texts.
func TestACrash(t *testing.T) {
	srv := answering()
	srv.Answers["textDocument/hover"] = func(*lsptest.Program, json.RawMessage) (any, error) { return "", nil }
	run(t, srv, lsp.Ready, func(r *rig) {
		a, b := r.open("a.go", "a", 1), r.open("b.go", "b", 1)
		r.open("c.go", "c", 1)
		synctest.Wait()
		p := r.srv.Program()
		p.Diagnose(at("a.go"), lsp.Diagnostic{Message: "bad"}, lsp.Diagnostic{Message: "worse"})
		p.Diagnose(at("b.go"), lsp.Diagnostic{Message: "bad"})
		p.Diagnose(at("b.go"))
		p.Diagnose(at("other.go"), lsp.Diagnostic{Message: "x"})
		a.Change([]byte("a2"), 2)
		r.want("diagnostics", "a.go at 1: bad worse", "b.go at 1: bad", "b.go at 1:", "other.go at 0: x")
		r.stuck()
		b.Change([]byte("b2"), 2)
		got := hover(context.Background(), b, 2)
		b.Change([]byte("b3"), 3)
		p.End(errors.New("exit status 2"), "panic: no", "goroutine 1")
		if text := <-got; text != "error: "+lsp.ErrServerEnded.Error() {
			r.t.Errorf("the question: %s", text)
		}
		r.want("the crash", "a.go at 0:", "other.go at 0:", "waiting: testls: exit status 2\npanic: no\ngoroutine 1")
		if text := <-hover(context.Background(), b, 3); text != "error: "+lsp.ErrNotReady.Error() {
			r.t.Errorf("a question while it waits: %s", text)
		}
		time.Sleep(time.Second)
		r.want("the next", "starting", "ready")
		r.heard("the files", "textDocument/didOpen a2", "textDocument/didOpen b3", "textDocument/didOpen c")
		if text := <-hover(context.Background(), b, 3); text != "" {
			r.t.Errorf("a question to the next: %s", text)
		}
	})
}

// TestAServerThatKeepsEnding is tried five times, whether it ends at once, after a while or by never answering the
// hello. Then it has failed, and Restart alone starts it again. One that was Ready for three minutes starts over.
func TestAServerThatKeepsEnding(t *testing.T) {
	for name, c := range map[string]struct {
		srv   *lsptest.Server
		after time.Duration // it ends by itself so long after it began; 0: at once; -1: not
		says  string
	}{
		"at once":      {answering(), 0, "testls: exit status 1\nno memory"},
		"after 45 s":   {answering(), 45 * time.Second, "testls: exit status 1\nno memory"},
		"never a word": {&lsptest.Server{Silent: true}, -1, "testls: it didn't answer the hello in 1m0s"},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := &rig{t: t, srv: c.srv}
				var starts []time.Duration
				began := time.Now()
				r.s = lsp.Start(lsp.Config{Name: "testls", Root: root, Launch: func(ctx context.Context) (lsp.Process, error) {
					starts = append(starts, time.Since(began))
					p, err := c.srv.Launch(ctx)
					if c.after >= 0 {
						time.AfterFunc(c.after, func() { p.(*lsptest.Program).End(errors.New("exit status 1"), "no memory") })
					}
					return p, err
				}})
				time.Sleep(time.Hour)
				synctest.Wait()
				state, err := r.s.State()
				if state != lsp.Failed || err == nil || err.Error() != c.says {
					t.Errorf("after an hour it is %v: %v", state, err)
				}
				if len(starts) != 5 {
					t.Fatalf("it was started at %v, want 5 times", starts)
				}
				for i, pause := range []time.Duration{1, 2, 4, 8} {
					up := max(c.after, 0)
					if c.after < 0 {
						up = time.Minute
					}
					if got := starts[i+1] - starts[i]; got < up+pause*time.Second || got > up+pause*time.Second+time.Second {
						t.Errorf("start %d came %v after the one before, want %v and %v s", i+2, got, up, int(pause))
					}
				}
				r.s.Restart()
				time.Sleep(2 * time.Second)
				if c.srv.Starts() < 6 {
					t.Error("Restart did not start it")
				}
				if err := r.s.Close(context.Background()); err != nil {
					t.Error(err)
				}
			})
		})
	}
	run(t, answering(), lsp.Ready, func(r *rig) {
		for range 8 {
			time.Sleep(3 * time.Minute)
			r.srv.Program().End(errors.New("x"))
			synctest.Wait()
			if state, _ := r.s.State(); state != lsp.Waiting {
				r.t.Fatalf("an end after three good minutes: %v", state)
			}
			time.Sleep(time.Second)
			synctest.Wait()
			if state, _ := r.s.State(); state != lsp.Ready {
				r.t.Fatalf("a second later: %v", state)
			}
		}
	})
}

// TestNoSuchProgram is Failed at once.
func TestNoSuchProgram(t *testing.T) {
	srv := &lsptest.Server{Refuse: func(int) error { return &exec.Error{Name: "testls", Err: exec.ErrNotFound} }}
	run(t, srv, lsp.Failed, func(r *rig) {
		_, err := r.s.State()
		if !errors.Is(err, exec.ErrNotFound) {
			r.t.Errorf("the error: %v", err)
		}
	})
}

// TestRestart ends the program as Close does, and starts the next at once.
func TestRestart(t *testing.T) {
	run(t, answering(), lsp.Ready, func(r *rig) {
		r.open("a.go", "a", 1)
		first := r.srv.Program()
		r.s.Restart()
		r.want("the restart", "starting", "ready")
		if !first.Ended() || first.Wait() != nil {
			r.t.Error("the first program was not asked to end")
		}
		r.heard("the file", "textDocument/didOpen a")
	})
}

// TestCloseOfAServerThatDoesntAnswer: it is killed after two seconds, or as soon as the caller waits no longer.
func TestCloseOfAServerThatDoesntAnswer(t *testing.T) {
	for _, limit := range []time.Duration{time.Minute, 500 * time.Millisecond} {
		srv := answering()
		synctest.Test(t, func(t *testing.T) {
			stop := make(chan struct{})
			srv.Answers["shutdown"] = func(*lsptest.Program, json.RawMessage) (any, error) { <-stop; return nil, nil }
			s := lsp.Start(lsp.Config{Name: "testls", Root: root, Launch: srv.Launch})
			synctest.Wait()
			began := time.Now()
			ctx, cancel := context.WithTimeout(context.Background(), limit)
			defer cancel()
			err := s.Close(ctx)
			if took := time.Since(began); took > 2500*time.Millisecond || (limit < time.Second) != errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("with %v: %v after %v", limit, err, took)
			}
			synctest.Wait()
			if !srv.Program().Killed() {
				t.Error("it was not killed")
			}
			close(stop)
			time.Sleep(time.Second)
		})
	}
	// one that is still in its hello
	srv := &lsptest.Server{Silent: true}
	run(t, srv, lsp.Starting, func(*rig) {})
}

// TestAServerWithDiagnosticsForTooManyFiles is ended, though its caller hears each at once; what it said is taken back.
func TestAServerWithDiagnosticsForTooManyFiles(t *testing.T) {
	defer lsp.SetLimits(20_000, 10_000)()
	run(t, answering(), lsp.Ready, func(r *rig) {
		p := r.srv.Program()
		say := func(from, to int) {
			for i := from; i < to; i++ {
				if p.Diagnose(at(fmt.Sprintf("%d.go", i)), lsp.Diagnostic{Message: "bad"}); i%500 == 0 {
					synctest.Wait()
				}
			}
			synctest.Wait()
		}
		say(0, 10_000)
		say(0, 10) // no new ones
		r.told()
		if state, err := r.s.State(); state != lsp.Ready {
			t.Fatalf("with 10,000 files it is %v: %v", state, err)
		}
		say(10_000, 10_001)
		time.Sleep(time.Second / 2)
		got := r.told()
		if last := got[len(got)-1]; len(got) != 10_001 || !strings.HasPrefix(last, "waiting: testls: it says more than can be taken in") {
			t.Errorf("one more: %d things were told, the last %q", len(got), last)
		}
	})
}

// TestTheLastWords of a server that ends are waited for a moment, also when its stderr stays open; not at a Close.
func TestTheLastWords(t *testing.T) {
	srv := answering()
	srv.Lingers = true
	run(t, srv, lsp.Ready, func(r *rig) {
		r.srv.Program().End(errors.New("exit status 3"), "no space left")
		time.Sleep(300 * time.Millisecond)
		r.want("the end", "waiting: testls: exit status 3\nno space left")
		time.Sleep(time.Second)
		r.want("the next", "starting", "ready")
		began := time.Now()
		if err := r.s.Close(context.Background()); err != nil {
			t.Error(err)
		}
		if took := time.Since(began); took != 0 {
			t.Errorf("a Close of a server that ends at once took %v", took)
		}
	})
}

// TestWhatTheServerAsks is answered, also while the client waits for it.
func TestWhatTheServerAsks(t *testing.T) {
	srv := answering()
	srv.Answers["textDocument/hover"] = func(p *lsptest.Program, _ json.RawMessage) (any, error) {
		var got []map[string]string
		err := p.Ask(context.Background(), "workspace/configuration", map[string]any{"items": []any{map[string]string{"section": "gopls"}, map[string]string{"section": "other"}}}, &got)
		if err != nil {
			return nil, err
		}
		return got[0]["section"] + " " + got[1]["section"], nil
	}
	run(t, srv, lsp.Ready, func(r *rig) {
		d := r.open("a.go", "a", 1)
		if text := <-hover(context.Background(), d, 1); text != "gopls other" {
			r.t.Errorf("its settings: %s", text)
		}
		p, ctx := r.srv.Program(), context.Background()
		var folders []map[string]string
		if err := p.Ask(ctx, "workspace/workspaceFolders", nil, &folders); err != nil || len(folders) != 1 || folders[0]["uri"] != lsp.PathURI(root) || folders[0]["name"] != "proj" {
			r.t.Errorf("its folders: %v, %v", folders, err)
		}
		var e *jsonrpc.Error
		if err := p.Ask(ctx, "x/y", nil, nil); !errors.As(err, &e) || e.Code != jsonrpc.MethodNotFound {
			r.t.Errorf("what nobody knows: %v", err)
		}
		if err := p.Ask(ctx, "window/workDoneProgress/create", map[string]any{"token": 1}, nil); err != nil {
			r.t.Error(err)
		}
		var edit struct{ Applied bool }
		if err := p.Ask(ctx, "workspace/applyEdit", map[string]any{"edit": map[string]any{}}, &edit); err != nil || edit.Applied {
			r.t.Errorf("an edit: %+v, %v", edit, err)
		}
		if err := p.Ask(ctx, "window/showMessageRequest", map[string]any{"type": 1, "message": "choose"}, nil); err != nil {
			r.t.Error(err)
		}
		p.Say("$/progress", map[string]any{"token": "t", "value": map[string]any{"kind": "begin", "title": "Loading"}})
		p.Say("$/progress", map[string]any{"token": "t", "value": map[string]any{"kind": "report", "message": "half", "percentage": 50}})
		p.Say("window/logMessage", map[string]any{"type": 4, "message": "log"})
		p.Say("telemetry/event", map[string]any{"x": 1})
		r.want("what it said", "message 1 choose true", `progress "t" begin Loading  -1`, `progress "t" report  half 50`, "message 4 log false")
	})
}

// TestWhatTheServerRegisters: a method for some files, and the files that it wants to hear of.
func TestWhatTheServerRegisters(t *testing.T) {
	run(t, answering(), lsp.Ready, func(r *rig) {
		goFile := r.open("a.go", "a", 1)
		text, _ := r.s.Open(at("a.txt"), "text", nil, 1)
		p, ctx := r.srv.Program(), context.Background()
		if r.s.Can("textDocument/formatting", goFile) || !r.s.Can("textDocument/hover", text) {
			r.t.Error("what its hello said isn't what it can")
		}
		err := p.Ask(ctx, "client/registerCapability", map[string]any{"registrations": []any{
			map[string]any{"id": "1", "method": "textDocument/formatting", "registerOptions": map[string]any{"documentSelector": []any{map[string]string{"language": "go", "pattern": "**/*.go"}}}},
			map[string]any{"id": "2", "method": "workspace/didChangeWatchedFiles", "registerOptions": map[string]any{"watchers": []any{
				map[string]any{"globPattern": "**/*.{go,mod}"},
				map[string]any{"globPattern": map[string]any{"baseUri": lsp.PathURI(root), "pattern": "*.work"}, "kind": 4},
			}}},
		}}, nil)
		if err != nil {
			r.t.Fatal(err)
		}
		r.want("the patterns", "2 patterns")
		if !r.s.Can("textDocument/formatting", goFile) || r.s.Can("textDocument/formatting", text) || r.s.Can("textDocument/formatting", nil) {
			r.t.Error("a method for Go's files alone isn't")
		}
		r.srv.Program().Forget()
		r.s.FilesChanged(nil)
		r.s.FilesChanged([]lsp.FileEvent{{Path: at("go.mod"), Change: lsp.FileChanged}})
		r.heard("a change on the disk", `workspace/didChangeWatchedFiles {"changes":[{"uri":"`+lsp.PathURI(at("go.mod"))+`","type":2}]}`)
		if err := p.Ask(ctx, "client/unregisterCapability", map[string]any{"unregisterations": []any{map[string]string{"id": "2", "method": "workspace/didChangeWatchedFiles"}, map[string]string{"id": "1", "method": "textDocument/formatting"}}}, nil); err != nil {
			r.t.Fatal(err)
		}
		r.want("taken back", "0 patterns")
		if r.s.Can("textDocument/formatting", goFile) {
			r.t.Error("a method that was taken back is still there")
		}
	})
}

// TestARefusedRegistration takes nothing in and nothing out, whichever of its patterns can't be read.
func TestARefusedRegistration(t *testing.T) {
	run(t, answering(), lsp.Ready, func(r *rig) {
		d := r.open("a.go", "a", 1)
		p, ctx := r.srv.Program(), context.Background()
		watch := func(id string, patterns ...any) map[string]any {
			var w []any
			for _, g := range patterns {
				w = append(w, map[string]any{"globPattern": g})
			}
			return map[string]any{"id": id, "method": "workspace/didChangeWatchedFiles", "registerOptions": map[string]any{"watchers": w}}
		}
		if err := p.Ask(ctx, "client/registerCapability", map[string]any{"registrations": []any{watch("w", "*.go")}}, nil); err != nil {
			r.t.Fatal(err)
		}
		r.want("the first", "1 patterns")
		formatting := func(pattern any) map[string]any {
			return map[string]any{"id": "f", "method": "textDocument/formatting", "registerOptions": map[string]any{"documentSelector": []any{map[string]any{"pattern": pattern}}}}
		}
		many := make([]any, 10_001)
		for i := range many {
			many[i] = "*.go"
		}
		for what, second := range map[string]map[string]any{
			"a set without an end":  watch("x", "*.go", "[a"),
			"a folder that is none": watch("x", map[string]any{"baseUri": "https://x/y", "pattern": "*"}),
			"a long pattern":        watch("x", strings.Repeat("a", 5000)),
			"many patterns":         watch("x", many...),
			"a selector's":          formatting("{a"),
		} {
			first := formatting("**/*.go")
			first["id"] = "first"
			err := p.Ask(ctx, "client/registerCapability", map[string]any{"registrations": []any{first, second}, "unregisterations": []any{map[string]string{"id": "w", "method": "workspace/didChangeWatchedFiles"}}}, nil)
			var e *jsonrpc.Error
			if !errors.As(err, &e) || e.Code != jsonrpc.InvalidParams {
				r.t.Errorf("%s: %v", what, err)
			}
			if r.s.Can("textDocument/formatting", d) {
				r.t.Errorf("%s: what stands before it holds", what)
			}
			r.want(what)
		}
		// more than are kept, in two requests: the second is refused, and "w" isn't taken out with it
		register := func(off []any, on ...any) error {
			return p.Ask(ctx, "client/registerCapability", map[string]any{"registrations": on, "unregisterations": off}, nil)
		}
		if err := register(nil, watch("big", many[:6000]...)); err != nil {
			r.t.Fatal(err)
		}
		r.want("6000 more", "6001 patterns")
		w := []any{map[string]string{"id": "w"}}
		if err := register(w, watch("bigger", many[:6000]...)); err == nil {
			r.t.Error("12000 patterns are kept")
		}
		r.want("refused")
		if err := register(w); err != nil {
			r.t.Error(err)
		}
		r.want("taken out", "6000 patterns")
	})
}

// TestAServerThatSaysMoreThanIsHeard: while the caller is busy its log is left out, and of each file's diagnostics and
// each token's progress the last stays; that is said once. One that fills the line with what can't be left out ends.
func TestAServerThatSaysMoreThanIsHeard(t *testing.T) {
	defer lsp.SetLimits(20_000, 1<<30)()
	for _, files := range []int{3, 30_000} {
		synctest.Test(t, func(t *testing.T) {
			srv := answering()
			r := &rig{t: t, srv: srv}
			busy := make(chan struct{})
			r.s = lsp.Start(lsp.Config{Name: "testls", Root: root, Launch: srv.Launch, Events: lsp.Events{
				StateChanged: func(s lsp.State, err error) {
					if r.tell("%v", s); s == lsp.Ready {
						<-busy
					}
				},
				Diagnostics: func(path string, _ uint64, l []lsp.Diagnostic) {
					if files == 3 && len(l) > 0 {
						r.tell("%s: %s", filepath.Base(path), l[0].Message)
					}
				},
				Progress: func(p lsp.Progress) { r.tell("progress %s %s", p.Token, p.Message) },
				Message:  func(m lsp.Message) { r.tell("message %s", m.Text) },
			}})
			synctest.Wait()
			p := srv.Program()
			for i := range 30_000 {
				p.Say("window/logMessage", map[string]any{"type": 4, "message": "log"})
				p.Say("$/progress", map[string]any{"token": i % 2, "value": map[string]any{"kind": "report", "message": fmt.Sprint(i)}})
				p.Diagnose(at(fmt.Sprintf("%d.go", i%files)), lsp.Diagnostic{Message: fmt.Sprint(i)})
			}
			time.Sleep(time.Second / 2) // its last words are waited for
			synctest.Wait()
			if over := p.Ended(); over != (files > 3) {
				t.Errorf("with %d files the server has ended: %t", files, over)
			}
			close(busy)
			got := r.told()
			if files == 3 {
				last := slices.DeleteFunc(slices.Clone(got), func(s string) bool { return s == "message log" })
				last = last[max(0, len(last)-5):]
				slices.Sort(last)
				want := []string{"0.go: 29997", "1.go: 29998", "2.go: 29999", "progress 0 29998", "progress 1 29999"}
				if !slices.Equal(last, want) || len(got) > 25_000 {
					t.Errorf("%d things were heard, and last %q", len(got), last)
				}
				if n := len(slices.DeleteFunc(slices.Clone(got), func(s string) bool { return !strings.Contains(s, "some of it is left out") })); n != 1 {
					t.Errorf("that something is left out was said %d times", n)
				}
			} else if !slices.Contains(got, "waiting") {
				t.Errorf("no end was told")
			}
			if err := r.s.Close(context.Background()); err != nil {
				t.Error(err)
			}
		})
	}
}

// TestTheVersionsOfDiagnostics are the caller's: that of the text they are for, though a newer one is there.
func TestTheVersionsOfDiagnostics(t *testing.T) {
	run(t, answering(), lsp.Ready, func(r *rig) {
		d := r.open("a.go", "a", 100)
		synctest.Wait()
		d.Change([]byte("b"), 250)
		synctest.Wait()
		d.Change([]byte("c"), 900)
		synctest.Wait()
		uri := lsp.PathURI(at("a.go"))
		for _, v := range []int{1, 2, 3, 77} {
			r.srv.Program().Say("textDocument/publishDiagnostics", map[string]any{"uri": uri, "version": v, "diagnostics": []any{}})
		}
		r.srv.Program().Say("textDocument/publishDiagnostics", map[string]any{"uri": uri, "diagnostics": []any{}})
		r.want("the versions", "a.go at 100:", "a.go at 250:", "a.go at 900:", "a.go at 0:", "a.go at 0:")
		d.Change([]byte("c"), 950) // the same text: what the server said of it holds for it
		synctest.Wait()
		r.srv.Program().Diagnose(at("a.go"))
		r.want("the same text", "a.go at 950:")
	})
}

// TestAServerThatTakesWholeTexts gets them, and one that takes none nothing.
func TestAServerThatTakesWholeTexts(t *testing.T) {
	run(t, &lsptest.Server{Capabilities: map[string]any{"textDocumentSync": 1}}, lsp.Ready, func(r *rig) {
		d := r.open("a.go", "one 😀 two", 1)
		d.Change([]byte("one 😀 three"), 2)
		r.heard("whole texts", "textDocument/didOpen one 😀 three")
		d.Change([]byte("four"), 3)
		d.Save()
		r.heard("whole texts", "textDocument/didChange four")
	})
	run(t, &lsptest.Server{Capabilities: map[string]any{}}, lsp.Ready, func(r *rig) {
		d := r.open("a.go", "a", 1)
		d.Change([]byte("b"), 2)
		d.Close()
		r.heard("nothing")
	})
}

// TestPlaces go to the server and back, in both of its ways to count.
func TestPlaces(t *testing.T) {
	text := []byte("ab\n한é😀x\r\n\nend")
	for encoding, want := range map[string][]lsp.Position{
		"utf-8":  {{Line: 0, Character: 2}, {Line: 1, Character: 3}, {Line: 1, Character: 5}, {Line: 1, Character: 9}, {Line: 1, Character: 10}, {Line: 2, Character: 0}, {Line: 3, Character: 3}},
		"utf-16": {{Line: 0, Character: 2}, {Line: 1, Character: 1}, {Line: 1, Character: 2}, {Line: 1, Character: 4}, {Line: 1, Character: 5}, {Line: 2, Character: 0}, {Line: 3, Character: 3}},
	} {
		srv := &lsptest.Server{Capabilities: map[string]any{"positionEncoding": encoding, "textDocumentSync": 2}}
		run(t, srv, lsp.Ready, func(r *rig) {
			d := r.open("a.go", string(text), 1)
			for i, p := range []lsp.Point{{Line: 0, Byte: 2}, {Line: 1, Byte: 3}, {Line: 1, Byte: 5}, {Line: 1, Byte: 9}, {Line: 1, Byte: 10}, {Line: 2}, {Line: 3, Byte: 3}} {
				if got := d.Position(text, p); got != want[i] {
					r.t.Errorf("%s: %+v is %+v, want %+v", encoding, p, got, want[i])
				}
				if got := d.Point(text, want[i]); got != p {
					r.t.Errorf("%s: %+v back is %+v, want %+v", encoding, want[i], got, p)
				}
			}
			if got := d.Position(text, lsp.Point{Line: 1, Byte: 99}); got != want[4] {
				r.t.Errorf("%s: past a line's end: %+v", encoding, got)
			}
			if got := d.Point(text, lsp.Position{Line: 1, Character: 99}); got != (lsp.Point{Line: 1, Byte: 10}) {
				r.t.Errorf("%s: past a line's end, back: %+v", encoding, got)
			}
			if got := d.Point(text, lsp.Position{Line: 9}); got != (lsp.Point{Line: 3, Byte: 3}) {
				r.t.Errorf("%s: past the last line: %+v", encoding, got)
			}
			if got := d.Position(text, lsp.Point{Line: 1, Byte: 7}); got != want[2] {
				r.t.Errorf("%s: within a character: %+v, want its start", encoding, got)
			}
			within := want[2]
			within.Character++
			if got := d.Point(text, within); got != (lsp.Point{Line: 1, Byte: 5}) {
				r.t.Errorf("%s: within a character, back: %+v, want its start", encoding, got)
			}
			if got := d.Point(text, lsp.Position{Line: 1, Character: 1<<32 - 1}); got != (lsp.Point{Line: 1, Byte: 10}) {
				r.t.Errorf("%s: the last place there can be in a line: %+v", encoding, got)
			}
			if got := d.Point(text, lsp.Position{Line: 1<<32 - 1}); got != (lsp.Point{Line: 3, Byte: 3}) {
				r.t.Errorf("%s: the last line there can be: %+v", encoding, got)
			}
		})
	}
}

// FuzzAChange: what the server has after any change is the new text, in both of its ways to count. A lone CR is a space
// there, and a byte that is no text a question mark.
func FuzzAChange(f *testing.F) {
	for _, c := range [][2]string{
		{"", "a"}, {"a", ""}, {"abc", "axc"}, {"aaa", "aa"}, {"한글", "한국"}, {"é", "è"}, {"😀", "😁"}, {"a\r\nb", "a\nb"}, {"a\nb", "a\r\nb"},
		{"a\r\n", "a\r"}, {"a\r\n\r\n", "a\r\n"}, {"\r\n", "\r\r\n"}, {"x\n\ny", "x\ny"}, {"a\xff", "a\xfe"}, {"한", "\xed"}, {"a\r", "a\n"}, {"\n", "\r\n"}, {"é\n", "\n"},
		{"a\r\nb", "a\r\n\nb"}, {"\u0085", "\u2028"},
	} {
		f.Add(c[0], c[1], true)
		f.Add(c[0], c[1], false)
	}
	f.Fuzz(func(t *testing.T, a, b string, in16 bool) {
		if len(a)+len(b) > 4096 {
			return
		}
		can := map[string]any{"textDocumentSync": 2, "positionEncoding": "utf-8"}
		if in16 {
			delete(can, "positionEncoding")
		}
		run(t, &lsptest.Server{Capabilities: can}, lsp.Ready, func(r *rig) {
			d := r.open("a.go", a, 1)
			synctest.Wait()
			for i, text := range []string{b, a, b + a, a} {
				d.Change([]byte(text), uint64(i+2))
				synctest.Wait()
				if state, err := r.s.State(); state != lsp.Ready {
					t.Fatalf("%q, then %q: the server ended: %v", a, text, err)
				}
				if got, _ := r.srv.Program().Text(at("a.go")); got != asSent(text) {
					t.Fatalf("%q, then %q: the server has %q", a, text, got)
				}
			}
		})
	})
}

// asSent is a text as the server is to have it, written another way than the client's.
func asSent(text string) string {
	var b strings.Builder
	for i, r := range text {
		_, size := utf8.DecodeRuneInString(text[i:])
		switch {
		case r == utf8.RuneError && size == 1:
			b.WriteByte('?')
		case r == '\r' && !strings.HasPrefix(text[i:], "\r\n"):
			b.WriteByte(' ')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}
