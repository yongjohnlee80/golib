// Package lsptest is a language server to test with. It runs in the test, over pipes, says and answers what the test
// gives it, and keeps the files as a real one does: from the changes that it is sent.
//
// # Concurrency Model
//
// Every method may be called from any goroutine. Nothing here waits for the time that passes, so a test may run in
// testing/synctest's bubble.
package lsptest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"sync"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/yongjohnlee80/golib/lsp"
	"github.com/yongjohnlee80/golib/lsp/jsonrpc"
)

// Answer answers a request of the client's. An error that is a *jsonrpc.Error goes as it is.
type Answer func(p *Program, params json.RawMessage) (any, error)

// Server makes programs: its Launch is for lsp.Config. Set its fields before the first.
type Server struct {
	// Capabilities are what it says it can do. nil is a server that takes changes, and counts as UTF-8 if it may.
	Capabilities map[string]any
	// Answers are its answers by method. Those of initialize and shutdown are its own unless they are here.
	Answers map[string]Answer
	// Refuse, when there is one, is asked before each start, which fails with its error.
	Refuse func(start int) error
	// Silent makes a program that answers nothing and ends only when it is killed.
	Silent bool
	// Lingers makes a program whose stderr stays open after its end, as one does that something it started holds.
	Lingers bool

	mu       sync.Mutex
	programs []*Program
}

// Program is one that was started.
type Program struct {
	s    *Server
	conn *jsonrpc.Link
	in   *pipe // what the client writes
	out  *pipe
	errs *pipe
	gone chan struct{}
	once sync.Once

	mu     sync.Mutex
	err    error
	killed bool
	utf16  bool
	heard  []string
	files  map[string]file
}

type file struct {
	text    string
	version int32
}

// Launch starts a program.
func (s *Server) Launch(context.Context) (lsp.Process, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Refuse != nil {
		if err := s.Refuse(len(s.programs) + 1); err != nil {
			return nil, err
		}
	}
	p := &Program{s: s, in: newPipe(), out: newPipe(), errs: newPipe(), gone: make(chan struct{}), files: map[string]file{}}
	p.conn = jsonrpc.New(p.in, p.out, jsonrpc.Options{Handle: p.handle})
	s.programs = append(s.programs, p)
	return p, nil
}

// Starts is how many programs were started.
func (s *Server) Starts() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.programs)
}

// Program is the one that was started last, nil for none.
func (s *Server) Program() *Program {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.programs) == 0 {
		return nil
	}
	return s.programs[len(s.programs)-1]
}

// Stdin is the program's.
func (p *Program) Stdin() io.WriteCloser { return p.in }

// Stdout is the program's.
func (p *Program) Stdout() io.ReadCloser { return p.out }

// Stderr is the program's.
func (p *Program) Stderr() io.ReadCloser { return p.errs }

// Wait returns once the program has ended.
func (p *Program) Wait() error {
	<-p.gone
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.err
}

// Kill ends the program, as the client does it.
func (p *Program) Kill() {
	p.mu.Lock()
	p.killed = true
	p.mu.Unlock()
	p.End(errors.New("killed"))
}

// Killed is whether the client killed it, also after its end.
func (p *Program) Killed() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.killed
}

// Ended is whether the program is over.
func (p *Program) Ended() bool {
	select {
	case <-p.gone:
		return true
	default:
		return false
	}
}

// End ends the program by itself: err is what Wait returns, and words its last on stderr.
func (p *Program) End(err error, words ...string) {
	p.once.Do(func() {
		p.mu.Lock()
		p.err = err
		p.mu.Unlock()
		p.errs.put(strings.Join(words, "\n"))
		close(p.gone)
		p.conn.Close(nil)
		p.in.end()
		p.out.end()
		if !p.s.Lingers {
			p.errs.end()
		}
	})
}

// Hold makes the program read nothing until Go. What the client writes first then waits to be read, and the rest in the
// client's line.
func (p *Program) Hold() { p.in.hold(true) }

// Go lets the program read again.
func (p *Program) Go() { p.in.hold(false) }

// Say sends a notification of the server's.
func (p *Program) Say(method string, params any) { _ = p.conn.Notify(method, params) }

// Print writes text where the protocol's messages go.
func (p *Program) Print(text string) { p.out.put(text) }

// Ask asks the client something, and waits for its answer.
func (p *Program) Ask(ctx context.Context, method string, params, result any) error {
	return p.conn.Call(ctx, method, params, result)
}

// Diagnose says what is wrong in a file, for the version that the program has; for none when it hasn't it open.
func (p *Program) Diagnose(path string, list ...lsp.Diagnostic) {
	p.mu.Lock()
	f, open := p.files[lsp.PathURI(path)]
	p.mu.Unlock()
	params := map[string]any{"uri": lsp.PathURI(path), "diagnostics": append([]lsp.Diagnostic{}, list...)}
	if open {
		params["version"] = f.version
	}
	p.Say("textDocument/publishDiagnostics", params)
}

// Heard is what the client sent after the hello, in order: the method, and for a file's its new text or what else
// tells one from another.
func (p *Program) Heard() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.heard)
}

// Forget empties Heard.
func (p *Program) Forget() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.heard = nil
}

// Text is a file as the program has it, and false when it isn't open there.
func (p *Program) Text(path string) (string, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	f, ok := p.files[lsp.PathURI(path)]
	return f.text, ok
}

// Files are the addresses of the open files.
func (p *Program) Files() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Sorted(maps.Keys(p.files))
}

func (p *Program) handle(c *jsonrpc.Link, id *jsonrpc.ID, method string, params json.RawMessage) {
	if p.s.Silent {
		return
	}
	if id == nil {
		if err := p.take(method, params); err != nil {
			p.End(err, err.Error())
		}
		return
	}
	answer := p.s.Answers[method]
	if method != "initialize" && method != "shutdown" {
		p.note(method + " " + string(params))
	}
	switch {
	case answer != nil:
		go func() { // it may wait
			result, err := answer(p, params)
			_ = c.Reply(*id, result, err)
		}()
	case method == "initialize":
		result, err := p.hello(params)
		_ = c.Reply(*id, result, err)
	case method == "shutdown":
		_ = c.Reply(*id, nil, nil)
	default:
		_ = c.Reply(*id, nil, &jsonrpc.Error{Code: jsonrpc.MethodNotFound, Message: "no " + method})
	}
}

func (p *Program) note(what string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.heard = append(p.heard, what)
}

func (p *Program) hello(params json.RawMessage) (any, error) {
	var h struct {
		Capabilities struct {
			General struct {
				Encodings []string `json:"positionEncodings"`
			} `json:"general"`
		} `json:"capabilities"`
	}
	if err := json.Unmarshal(params, &h); err != nil {
		return nil, err
	}
	can := p.s.Capabilities
	if can == nil {
		can = map[string]any{"positionEncoding": "utf-8", "textDocumentSync": map[string]any{"openClose": true, "change": 2, "save": true}}
	}
	encoding, _ := can["positionEncoding"].(string)
	if encoding != "" && !slices.Contains(h.Capabilities.General.Encodings, encoding) {
		return nil, fmt.Errorf("the client can't count as %s", encoding)
	}
	p.mu.Lock()
	p.utf16 = encoding != "utf-8"
	p.mu.Unlock()
	return map[string]any{"capabilities": can}, nil
}

// take is a notification of the client's. An error is a client that broke the protocol.
func (p *Program) take(method string, params json.RawMessage) error {
	if method == "exit" {
		p.End(nil)
		return nil
	}
	var m struct {
		TextDocument struct {
			URI     string `json:"uri"`
			Version int32  `json:"version"`
			Text    string `json:"text"`
		} `json:"textDocument"`
		Changes []struct {
			Range *lsp.Range `json:"range"`
			Text  string     `json:"text"`
		} `json:"contentChanges"`
	}
	_ = json.Unmarshal(params, &m)
	p.mu.Lock()
	defer p.mu.Unlock()
	uri := m.TextDocument.URI
	f, open := p.files[uri]
	what := ""
	switch method {
	case "initialized":
		return nil
	case "textDocument/didOpen":
		if open {
			return fmt.Errorf("%s was opened twice", uri)
		}
		f = file{m.TextDocument.Text, m.TextDocument.Version}
		p.files[uri] = f
		what = f.text
	case "textDocument/didChange":
		if !open || m.TextDocument.Version <= f.version {
			return fmt.Errorf("a change to version %d of %s: open %t, at %d", m.TextDocument.Version, uri, open, f.version)
		}
		for _, c := range m.Changes {
			if c.Range == nil {
				f.text = c.Text
				continue
			}
			from, ok1 := offset(f.text, c.Range.Start, p.utf16)
			to, ok2 := offset(f.text, c.Range.End, p.utf16)
			if !ok1 || !ok2 || from > to {
				return fmt.Errorf("a change at %+v, which is no place in %q", *c.Range, f.text)
			}
			f.text = f.text[:from] + c.Text + f.text[to:]
		}
		f.version = m.TextDocument.Version
		p.files[uri] = f
		what = f.text
	case "textDocument/didClose":
		if !open {
			return fmt.Errorf("%s was closed and isn't open", uri)
		}
		delete(p.files, uri)
		what = uri[strings.LastIndexByte(uri, '/')+1:]
	case "textDocument/didSave":
		if !open {
			return fmt.Errorf("%s was saved and isn't open", uri)
		}
		what = f.text
	default:
		what = string(params)
	}
	if len(what) > 200 {
		what = what[:200]
	}
	p.heard = append(p.heard, strings.TrimSpace(method+" "+what))
	return nil
}

// offset is a place of the protocol's as a byte of text, and false for one that isn't between two characters of a line.
// It is written apart from the client's own counting, which it is to find wrong.
func offset(text string, pos lsp.Position, in16 bool) (int, bool) {
	start := 0
	for range pos.Line {
		i := strings.IndexAny(text[start:], "\r\n")
		if i < 0 {
			return 0, false
		}
		if strings.HasPrefix(text[start+i:], "\r\n") {
			i++
		}
		start += i + 1
	}
	units := 0
	for i, r := range text[start:] + "\n" {
		if units == int(pos.Character) {
			return start + i, true
		}
		if r == '\n' || r == '\r' {
			return 0, false
		}
		if in16 {
			units += utf16.RuneLen(r)
		} else {
			units += utf8.RuneLen(r)
		}
	}
	return 0, false
}

// pipe is a stream whose reader may be held. A write waits until what was written before is read.
type pipe struct {
	mu   sync.Mutex
	cond *sync.Cond
	b    []byte
	held bool
	over bool
}

func newPipe() *pipe {
	p := &pipe{}
	p.cond = sync.NewCond(&p.mu)
	return p
}

func (p *pipe) Read(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for (p.held || len(p.b) == 0) && !p.over {
		p.cond.Wait()
	}
	if len(p.b) == 0 {
		return 0, io.EOF
	}
	n := copy(b, p.b)
	p.b = p.b[n:]
	p.cond.Broadcast()
	return n, nil
}

func (p *pipe) Write(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for (p.held || len(p.b) > 0) && !p.over {
		p.cond.Wait()
	}
	if p.over {
		return 0, io.ErrClosedPipe
	}
	p.b = append(p.b, b...)
	p.cond.Broadcast()
	return len(b), nil
}

// put writes without waiting.
func (p *pipe) put(text string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.over {
		p.b = append(p.b, text...)
		p.cond.Broadcast()
	}
}

func (p *pipe) hold(held bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.held = held
	p.cond.Broadcast()
}

// end ends the stream: what was written is still read.
func (p *pipe) end() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.over = true
	p.cond.Broadcast()
}

// Close is the client's.
func (p *pipe) Close() error {
	p.end()
	return nil
}
