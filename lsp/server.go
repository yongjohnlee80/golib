package lsp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yongjohnlee80/golib/errs"
	"github.com/yongjohnlee80/golib/lsp/jsonrpc"
)

const (
	helloTime   = 60 * time.Second // for the answer to initialize
	closeTime   = 2 * time.Second  // for a server to end by itself, and for a killed one to be gone
	firstPause  = time.Second      // before the first start after an end; twice as long each time
	longPause   = 30 * time.Second
	goodTime    = 3 * time.Minute // Ready for so long, the ends before count no more
	maxEnds     = 5
	lastWords   = 4 << 10 // of its stderr, for the error of a server that ends
	lastWordsIn = 200 * time.Millisecond
)

var (
	// ErrNotReady is the error of a question while the server isn't Ready.
	ErrNotReady = errs.Sentinel(errs.ErrPrecondition, "lsp: the language server isn't ready")
	// ErrNotSupported is the error of a question that the server never said it can answer.
	ErrNotSupported = errs.Sentinel(errs.ErrUnsupported, "lsp: the language server can't do that")
	// ErrOutdated is the error of a question about a text that is another by now. It is no fault, and nothing to tell
	// the user.
	ErrOutdated = errs.Sentinel(errs.ErrPrecondition, "lsp: the text has changed")
	// ErrServerEnded is the error of a question whose server ended before it answered.
	ErrServerEnded = errs.Sentinel(errs.ErrClosed, "lsp: the language server has ended")
	// ErrServerClosed is the error of a Server after Close.
	ErrServerClosed = errs.Sentinel(errs.ErrClosed, "lsp: the language server is closed")
)

// State is where a Server is.
type State int

const (
	Starting State = iota // the program is started, or says hello
	Ready                 // it answers
	Waiting               // it ended, and is started again after a pause
	Failed                // it ended too often, or can't be started: Restart tries again
	Closed
)

// String is the state's name.
func (s State) String() string {
	return [...]string{"starting", "ready", "waiting", "failed", "closed"}[s]
}

// Config is a language server, and what its caller hears by.
type Config struct {
	Name string // "gopls": in errors
	Root string // the folder, absolute
	// Launch starts the program. It is called again after a crash. An error that wraps exec.ErrNotFound or
	// fs.ErrNotExist says that there is no such program: it isn't tried again. ctx ends when Close comes before Launch
	// has returned, and once the program is over.
	Launch func(ctx context.Context) (Process, error)
	// Settings is the value of a section of the server's settings, nil for none. It is called as the functions of
	// Events are, and must not wait either: the caller keeps the values ready. Server.SettingsChanged says that they
	// are others.
	Settings func(section string) any
	// InitializationOptions are the server's own options of its hello.
	InitializationOptions any
	Events                Events
}

// Events are what a caller hears. Each may be nil, and has to return at once: what comes meanwhile waits. Of a server
// that says more than the caller takes in, its log is left out, and of a file's diagnostics, a token's progress and the
// shown messages all but the last; a Message says so, once. From then on a progress may come without its begin. A
// server that fills the line all the same, or has diagnostics for more than 100,000 files, is ended as a crash does.
type Events struct {
	// StateChanged is told of each state, with the error that led to Waiting or Failed: what ended the server, and the
	// last that it wrote to its stderr.
	StateChanged func(state State, err error)
	// Diagnostics are all that the server has to say about a file, in place of what it said before; none takes it
	// back. version is the caller's count of the text they are for, 0 when the server doesn't say.
	Diagnostics func(path string, version uint64, list []Diagnostic)
	// Watch has every pattern of files that the server wants to hear of (Server.FilesChanged), in place of those before.
	// A pattern may lie anywhere, outside Root too: what is watched of it is the caller's to decide.
	Watch    func(patterns []Watch)
	Progress func(Progress)
	Message  func(Message)
}

// Process is a started server. Its streams are closed here once it is over.
type Process interface {
	Stdin() io.WriteCloser
	Stdout() io.ReadCloser
	Stderr() io.ReadCloser
	// Wait returns once the program has ended. It is called once, while the streams are read, and closes none of them:
	// exec.Cmd's StdoutPipe is closed by its Wait, an os.Pipe isn't.
	Wait() error
	// Kill ends what is left of it: the program, if it still runs, and what it started.
	Kill()
}

// Server is one language server for one folder, kept running until Close.
type Server struct {
	c     Config
	again chan struct{} // of 1: Restart
	close chan struct{} // closed by Close
	hurry chan struct{} // closed when Close waits no longer
	ended chan struct{} // the last goroutine has
	told  *teller

	mu        sync.Mutex
	state     State
	err       error
	closing   bool
	hurried   bool
	run       *run
	docs      map[string]*Doc
	order     []*Doc // as they were opened
	questions []*question
	held      int
}

// run is the server's program from one start to its end.
type run struct {
	conn  *jsonrpc.Link
	can   serverCan
	hello bool // it is Ready, or was
	// under Server.mu
	diagnosed  map[string]bool // the files it has something to say about
	registered map[string]registration
}

type registration struct {
	method    string
	files     []fileFilter
	patterns  []Watch
	everyFile bool // no filter
}

// fileFilter is one of a selector's: which open files a method is for.
type fileFilter struct {
	language, scheme string
	pattern          *Watch // nil for none
}

// Start starts the server. It returns at once, in Starting.
func Start(c Config) *Server {
	s := &Server{c: c, again: make(chan struct{}, 1), close: make(chan struct{}), hurry: make(chan struct{}), ended: make(chan struct{}), docs: map[string]*Doc{}}
	s.told = newTeller(func() {
		if f := c.Events.Message; f != nil {
			f(Message{Kind: MessageWarning, Text: c.Name + " says more than can be taken in: some of it is left out"})
		}
	})
	go s.keep()
	return s
}

// State is where the server is, and the error that led to Waiting or Failed.
func (s *Server) State() (State, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state, s.err
}

// Restart ends the program if it runs, and starts it at once, also out of Failed. The ends before count no more.
func (s *Server) Restart() {
	select {
	case s.again <- struct{}{}:
	default:
	}
}

// Close ends the server: it is asked to, and killed after 2 seconds, or when ctx ends, whose error Close then returns
// without waiting any longer. It is called neither on a UI loop that still runs nor from Events.
func (s *Server) Close(ctx context.Context) error {
	s.mu.Lock()
	if !s.closing {
		s.closing = true
		close(s.close)
	}
	s.mu.Unlock()
	select {
	case <-s.ended:
		return nil
	case <-ctx.Done():
	}
	s.mu.Lock()
	if !s.hurried {
		s.hurried = true
		close(s.hurry)
	}
	s.mu.Unlock()
	return ctx.Err()
}

// Can is whether the server answers a method ("textDocument/hover") for d, or for no one file when d is nil. It is
// false while the server isn't Ready.
func (s *Server) Can(method string, d *Doc) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.canLocked(method, d)
}

func (s *Server) canLocked(method string, d *Doc) bool {
	if !s.ready() {
		return false
	}
	if name, inside, _ := strings.Cut(options[method], "."); name != "" {
		option := s.run.can.all[name]
		if inside != "" {
			var in map[string]json.RawMessage
			_ = json.Unmarshal(option, &in)
			option = in[inside]
		}
		if given(option) {
			return true
		}
	}
	for _, r := range s.run.registered {
		if r.method == method && (r.everyFile || d != nil && slices.ContainsFunc(r.files, d.selected)) {
			return true
		}
	}
	return false
}

// selected is whether the file is one of the filter's.
func (d *Doc) selected(f fileFilter) bool {
	return (f.language == "" || f.language == d.language) && (f.scheme == "" || f.scheme == "file") &&
		(f.pattern == nil || f.pattern.MatchPath(d.path))
}

// FilesChanged tells the server of files that changed on the disk: it reads there what isn't open.
func (s *Server) FilesChanged(events []FileEvent) {
	type change struct {
		URI  string     `json:"uri"`
		Type FileChange `json:"type"`
	}
	changes := make([]change, len(events))
	for i, e := range events {
		changes[i] = change{PathURI(e.Path), e.Change}
	}
	if len(changes) > 0 {
		s.notify("workspace/didChangeWatchedFiles", obj{"changes": changes})
	}
}

// SettingsChanged tells the server that Config.Settings has other values: it asks for them again.
func (s *Server) SettingsChanged() {
	s.notify("workspace/didChangeConfiguration", obj{"settings": nil})
}

// notify sends a notification to a server that is Ready. One that isn't yet reads everything anew.
func (s *Server) notify(method string, params any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ready() {
		_ = s.run.conn.Notify(method, params)
	}
}

// ready is whether the server answers. Under s.mu.
func (s *Server) ready() bool { return s.state == Ready }

func (s *Server) encoding() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.run == nil || !s.run.hello {
		return encodingUTF16
	}
	return s.run.can.encoding
}

// ---- asking ----

// Ask sends a request about d's text at version, the count of changes that its params were made from, and waits for
// the answer. The server has that text as it reads the question, neither an older nor a later one. When the newest text
// that d was given is another already it is ErrOutdated, and nothing is sent; so it is when the server says itself that
// the text has changed. It fails at once with ErrNotReady, ErrNotSupported and ErrTooLarge.
//
// The text may have changed as the answer comes: the caller compares version with the count it has then. There is no
// limit of time but ctx: when it ends, the server is told that nobody waits any more.
func Ask[T any](ctx context.Context, d *Doc, version uint64, method string, params any) (answer T, err error) {
	err = d.s.ask(ctx, d, version, method, params, &answer)
	return answer, err
}

// AskServer is a request about no one file ("workspace/symbol").
func AskServer[T any](ctx context.Context, s *Server, method string, params any) (answer T, err error) {
	err = s.ask(ctx, nil, 0, method, params, &answer)
	return answer, err
}

func (s *Server) ask(ctx context.Context, d *Doc, version uint64, method string, params, answer any) error {
	raw, err := json.Marshal(params)
	if err != nil {
		return fmt.Errorf("lsp: %s: %w", method, err)
	}
	q, err := s.putQuestion(d, version, method, raw)
	if err != nil {
		return err
	}
	err = q.asked.Wait(ctx, answer)
	s.mu.Lock()
	s.release(q)
	s.mu.Unlock()
	var theirs *jsonrpc.Error
	switch {
	case err == nil:
		return nil
	case outdated(err):
		return ErrOutdated
	case errors.As(err, &theirs):
		return fmt.Errorf("%s: %s: %w", s.c.Name, method, err)
	case q.conn.Err() != nil && errors.Is(err, q.conn.Err()):
		return ErrServerEnded
	}
	return err // ctx's, ErrOutdated, or an answer that is no T
}

func (s *Server) putQuestion(d *Doc, version uint64, method string, params json.RawMessage) (*question, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case s.closing:
		return nil, ErrServerClosed
	case d != nil && d.closed:
		return nil, ErrOutdated
	case !s.ready():
		return nil, ErrNotReady
	case !s.canLocked(method, d):
		return nil, fmt.Errorf("%s: %w", method, ErrNotSupported)
	case d != nil && len(d.text) > MaxText:
		return nil, fmt.Errorf("%s: %w", d.path, ErrTooLarge)
	case d != nil && d.version != version:
		return nil, ErrOutdated
	}
	q := &question{d: d, conn: s.run.conn}
	if d != nil && d.on.tail != nil {
		q.step = d.on.tail
		q.step.questions++
	}
	asked, err := s.run.conn.Start(method, params, func() {
		s.mu.Lock()
		s.release(q)
		s.mu.Unlock()
	})
	if err != nil { // it has just ended, and keep hears of it next
		if q.step != nil {
			q.step.questions--
		}
		return nil, ErrServerEnded
	}
	q.asked = asked
	s.questions = append(s.questions, q)
	return q, nil
}

// ---- the program ----

// errEnded is why a connection is closed here: its program is over.
var errEnded = errors.New("the program is over")

// errAgain is Restart's word for the end of a program.
var errAgain = errors.New("started again")

// keep starts the program, and again after it ended, until Close.
func (s *Server) keep() {
	defer close(s.ended)
	defer s.told.end()
	ends, pause := 0, firstPause
	for !s.over() {
		s.become(Starting, nil)
		good, err := s.runOnce()
		if s.over() {
			break
		}
		if good >= goodTime {
			ends, pause = 0, firstPause
		}
		ends++
		switch {
		case errors.Is(err, errAgain):
			ends, pause = 0, firstPause
			continue
		case ends >= maxEnds || errors.Is(err, errNoProgram):
			s.become(Failed, err)
			select {
			case <-s.again:
				ends, pause = 0, firstPause
			case <-s.close:
			}
			continue
		}
		s.become(Waiting, err)
		select {
		case <-time.After(pause):
			pause = min(2*pause, longPause)
		case <-s.again:
			ends, pause = 0, firstPause
		case <-s.close:
		}
	}
	s.become(Closed, nil)
}

func (s *Server) over() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closing
}

func (s *Server) become(state State, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state, s.err = state, err
	s.tellLocked("", 0, func() {
		if f := s.c.Events.StateChanged; f != nil {
			f(state, err)
		}
	})
}

// errNoProgram is the error of a program that isn't there.
var errNoProgram = errors.New("there is no such program")

// runOnce runs the program until it ends, or is ended, and returns how long it was Ready and why it ended.
func (s *Server) runOnce() (good time.Duration, err error) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	launched := make(chan struct{})
	go func() {
		select {
		case <-s.close:
			select {
			case <-launched: // it is asked to end, and not cut off
			default:
				cancel()
			}
		case <-launched:
		}
	}()
	p, err := s.c.Launch(ctx)
	close(launched)
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, fs.ErrNotExist) {
			return 0, fmt.Errorf("%s: %w: %w", s.c.Name, errNoProgram, err)
		}
		return 0, fmt.Errorf("%s: %w", s.c.Name, err)
	}
	words := tailOf(p.Stderr())
	gone := make(chan error, 1)
	go func() { gone <- p.Wait() }()
	r := &run{diagnosed: map[string]bool{}, registered: map[string]registration{}}
	s.mu.Lock()
	s.run = r
	r.conn = jsonrpc.New(p.Stdout(), p.Stdin(), jsonrpc.Options{Handle: func(c *jsonrpc.Link, id *jsonrpc.ID, method string, params json.RawMessage) {
		s.heard(r, c, id, method, params)
	}})
	s.mu.Unlock()

	helloCtx, endHello := context.WithTimeout(ctx, helloTime)
	hello := make(chan error, 1)
	go func() { hello <- s.sayHello(helloCtx, r) }()
	var since time.Time
	ended, asked := false, false
	for err == nil {
		select {
		case err = <-hello:
			hello = nil
			if errors.Is(err, context.DeadlineExceeded) {
				err = fmt.Errorf("it didn't answer the hello in %v", helloTime)
			}
			since = time.Now()
		case e := <-gone:
			ended = true
			if err = e; err == nil {
				err = errors.New("it ended")
			}
		case <-r.conn.Done():
			err = r.conn.Err()
			select { // the program's own end says more than that of its stream
			case e := <-gone:
				ended = true
				if e != nil {
					err = e
				}
			case <-time.After(lastWordsIn):
			}
			if errors.Is(err, io.EOF) {
				err = errors.New("it ended")
			}
		case <-s.again:
			err, asked = errAgain, true
		case <-s.close:
			err, asked = ErrServerClosed, true
		}
	}
	endHello()
	if hello == nil {
		good = time.Since(since)
	}
	s.leave(r)
	if asked && hello == nil && !ended {
		ended = s.goodbye(r, gone)
	}
	p.Kill()
	r.conn.Close(errEnded)
	last := ""
	if !asked {
		last = words.after(lastWordsIn)
	}
	_ = p.Stdin().Close()
	_ = p.Stdout().Close()
	_ = p.Stderr().Close()
	if !ended {
		select {
		case <-gone:
		case <-time.After(closeTime):
		}
	}
	if asked {
		return good, err
	}
	if last != "" {
		return good, fmt.Errorf("%s: %w\n%s", s.c.Name, err, last)
	}
	return good, fmt.Errorf("%s: %w", s.c.Name, err)
}

// goodbye asks the program to end, and is true once it has: for 2 seconds, or until Close's caller waits no longer.
func (s *Server) goodbye(r *run, gone <-chan error) bool {
	ctx, cancel := context.WithTimeout(context.Background(), closeTime)
	defer cancel()
	go func() {
		if r.conn.Call(ctx, "shutdown", nil, nil) == nil {
			_ = r.conn.Notify("exit", nil)
		}
	}()
	select {
	case <-gone:
		return true
	case <-ctx.Done():
	case <-s.hurry:
	}
	return false
}

// sayHello is the protocol's first exchange. Then the server is Ready, and gets the open files.
func (s *Server) sayHello(ctx context.Context, r *run) error {
	root := PathURI(s.c.Root)
	params := obj{
		"processId":        os.Getpid(),
		"rootUri":          root,
		"workspaceFolders": []workspaceFolder{{root, rootName(s.c.Root)}},
		"capabilities":     clientCapabilities(),
	}
	if s.c.InitializationOptions != nil {
		params["initializationOptions"] = s.c.InitializationOptions
	}
	var result json.RawMessage
	if err := r.conn.Call(ctx, "initialize", params, &result); err != nil {
		return err
	}
	can, err := readHello(result)
	if err != nil {
		return fmt.Errorf("its hello: %w", err)
	}
	if err := r.conn.Notify("initialized", obj{}); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.run != r {
		return errEnded
	}
	r.can, r.hello = can, true
	s.state, s.err = Ready, nil
	s.tellLocked("", 0, func() {
		if f := s.c.Events.StateChanged; f != nil {
			f(Ready, nil)
		}
	})
	for _, d := range s.order {
		d.attach(r)
	}
	return nil
}

// leave ends what the program was to the files and the caller, as it is over. Who waits for an answer is told as the
// connection closes.
func (s *Server) leave(r *run) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.run = nil
	if s.state == Ready {
		s.state = Starting // no question is taken any more; keep says what it is next
	}
	for _, d := range s.order {
		d.on = nil
	}
	for _, q := range s.questions {
		q.step = nil
	}
	s.questions, s.held = nil, 0
	for _, path := range slices.Sorted(maps.Keys(r.diagnosed)) {
		s.forget(r, path)
	}
	if len(r.registered) > 0 {
		r.registered = nil
		s.tellWatches(r)
	}
}

// forget tells the caller that the server has nothing to say about a file any more. Under s.mu.
func (s *Server) forget(r *run, path string) {
	if r.diagnosed[path] {
		delete(r.diagnosed, path)
		s.tellDiagnostics(path, 0, nil, 0)
	}
}

// ---- what the program says ----

// heard is a message of the server's, on the reading goroutine.
func (s *Server) heard(r *run, c *jsonrpc.Link, id *jsonrpc.ID, method string, params json.RawMessage) {
	if id == nil {
		s.says(r, method, params)
		return
	}
	reply := func(result any, err error) { _ = c.Reply(*id, result, err) }
	switch method {
	case "workspace/configuration":
		var p struct {
			Items []struct {
				Section string `json:"section"`
			} `json:"items"`
		}
		_ = json.Unmarshal(params, &p)
		s.mu.Lock()
		defer s.mu.Unlock()
		s.tellLocked("", len(params), func() {
			values := make([]any, len(p.Items))
			for i, item := range p.Items {
				if s.c.Settings != nil {
					values[i] = s.c.Settings(item.Section)
				}
			}
			reply(values, nil)
		})
	case "client/registerCapability", "client/unregisterCapability":
		reply(nil, s.register(r, params))
	case "workspace/workspaceFolders":
		reply([]workspaceFolder{{PathURI(s.c.Root), rootName(s.c.Root)}}, nil)
	case "workspace/applyEdit":
		reply(obj{"applied": false, "failureReason": "this client takes no edits"}, nil)
	case "window/workDoneProgress/create":
		reply(nil, nil)
	case "window/showMessageRequest":
		s.says(r, "window/showMessage", params)
		reply(nil, nil)
	default:
		reply(nil, &jsonrpc.Error{Code: jsonrpc.MethodNotFound, Message: "method not found: " + method})
	}
}

// says is a notification of the server's. Those that aren't known are dropped, as the protocol asks.
func (s *Server) says(r *run, method string, params json.RawMessage) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.run != r {
		return
	}
	switch method {
	case "textDocument/publishDiagnostics":
		var p struct {
			URI         string       `json:"uri"`
			Version     int32        `json:"version"`
			Diagnostics []Diagnostic `json:"diagnostics"`
		}
		if json.Unmarshal(params, &p) != nil {
			return
		}
		path, err := URIPath(p.URI)
		if err != nil {
			return
		}
		version := uint64(0)
		if d := s.docs[fileKey(path)]; d != nil {
			path = d.path // as the caller spells it
			if d.on != nil && p.Version > 0 {
				version = d.on.callers(p.Version)
			}
		}
		if len(p.Diagnostics) > 0 {
			if !r.diagnosed[path] && len(r.diagnosed) == maxFiles {
				r.conn.Close(errFlood)
				return
			}
			r.diagnosed[path] = true
		} else {
			delete(r.diagnosed, path)
		}
		s.tellDiagnostics(path, version, p.Diagnostics, len(params))
	case "$/progress":
		var p struct {
			Token json.RawMessage `json:"token"`
			Value struct {
				Kind       string `json:"kind"`
				Title      string `json:"title"`
				Message    string `json:"message"`
				Percentage *int   `json:"percentage"`
			} `json:"value"`
		}
		if json.Unmarshal(params, &p) != nil || s.c.Events.Progress == nil {
			return
		}
		out := Progress{Token: string(p.Token), Kind: p.Value.Kind, Title: p.Value.Title, Message: p.Value.Message, Percent: -1}
		if p.Value.Percentage != nil {
			out.Percent = *p.Value.Percentage
		}
		s.tellLocked("progress "+out.Token, len(params), func() { s.c.Events.Progress(out) })
	case "window/showMessage", "window/logMessage":
		var p struct {
			Type    MessageKind `json:"type"`
			Message string      `json:"message"`
		}
		if json.Unmarshal(params, &p) == nil && s.c.Events.Message != nil {
			key := keyLog
			if method == "window/showMessage" {
				key = "shown"
			}
			s.tellLocked(key, len(params), func() { s.c.Events.Message(Message{p.Type, p.Message, key != keyLog}) })
		}
	}
}

// register keeps what the server says, after its hello, that it can do or wants to hear of, or takes it back. What it
// can't read it refuses whole, and nothing of it holds.
func (s *Server) register(r *run, params json.RawMessage) error {
	refuse := func(err error) error { return &jsonrpc.Error{Code: jsonrpc.InvalidParams, Message: err.Error()} }
	type item struct {
		ID      string          `json:"id"`
		Method  string          `json:"method"`
		Options json.RawMessage `json:"registerOptions"`
	}
	var p struct {
		On  []item `json:"registrations"`
		Off []item `json:"unregisterations"` // the protocol's own spelling
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return refuse(err)
	}
	on, left := make([]registration, len(p.On)), maxPatterns
	for i, item := range p.On {
		n, err := readRegistration(item.Method, item.Options, &left)
		if err != nil {
			return refuse(fmt.Errorf("%s: %w", item.Method, err))
		}
		on[i] = n
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.run != r {
		return nil
	}
	after := maps.Clone(r.registered)
	watches := false
	for _, i := range p.Off {
		watches = watches || after[i.ID].method == watchMethod
		delete(after, i.ID)
	}
	for i, item := range p.On {
		watches = watches || item.Method == watchMethod || after[item.ID].method == watchMethod
		after[item.ID] = on[i]
	}
	n := 0
	for _, reg := range after {
		n += 1 + len(reg.files) + len(reg.patterns)
	}
	if n > maxPatterns {
		return refuse(fmt.Errorf("%d registrations and patterns are more than the %d that are kept", n, maxPatterns))
	}
	r.registered = after
	if watches {
		s.tellWatches(r)
	}
	return nil
}

// readRegistration reads one; left is how many more registrations and patterns may be read.
func readRegistration(method string, options json.RawMessage, left *int) (registration, error) {
	var o struct {
		Selector []struct {
			Language string          `json:"language"`
			Scheme   string          `json:"scheme"`
			Pattern  json.RawMessage `json:"pattern"`
		} `json:"documentSelector"`
		Watchers []struct {
			Pattern json.RawMessage `json:"globPattern"`
			Kind    *int            `json:"kind"`
		} `json:"watchers"`
	}
	if given(options) {
		if err := json.Unmarshal(options, &o); err != nil {
			return registration{}, err
		}
	}
	if *left -= 1 + len(o.Selector) + len(o.Watchers); *left < 0 {
		return registration{}, fmt.Errorf("more than %d registrations and patterns at once", maxPatterns)
	}
	n := registration{method: method, everyFile: o.Selector == nil}
	for _, f := range o.Selector {
		filter := fileFilter{language: f.Language, scheme: f.Scheme}
		if given(f.Pattern) {
			w, err := readPattern(f.Pattern)
			if err != nil {
				return registration{}, err
			}
			filter.pattern = &w
		}
		n.files = append(n.files, filter)
	}
	for _, f := range o.Watchers {
		w, err := readPattern(f.Pattern)
		if err != nil {
			return registration{}, err
		}
		kind := 7
		if f.Kind != nil {
			kind = *f.Kind
		}
		w.Created, w.Changed, w.Deleted = kind&1 != 0, kind&2 != 0, kind&4 != 0
		n.patterns = append(n.patterns, w)
	}
	return n, nil
}

const watchMethod = "workspace/didChangeWatchedFiles"

// readPattern is a pattern of the protocol's: text, or text and the folder it is in.
func readPattern(raw json.RawMessage) (Watch, error) {
	var w Watch
	if json.Unmarshal(raw, &w.Pattern) != nil {
		var p struct {
			Base    json.RawMessage `json:"baseUri"`
			Pattern string          `json:"pattern"`
		}
		if err := json.Unmarshal(raw, &p); err != nil {
			return Watch{}, err
		}
		var uri string
		if json.Unmarshal(p.Base, &uri) != nil {
			var folder workspaceFolder
			if err := json.Unmarshal(p.Base, &folder); err != nil {
				return Watch{}, err
			}
			uri = folder.URI
		}
		base, err := URIPath(uri)
		if err != nil {
			return Watch{}, err
		}
		w.Base, w.Pattern = base, p.Pattern
	}
	re, err := globRegexp(w.Pattern)
	w.re = re
	return w, err
}

// ---- telling the caller ----

func (s *Server) tellDiagnostics(path string, version uint64, list []Diagnostic, size int) {
	if f := s.c.Events.Diagnostics; f != nil {
		s.tellLocked("file "+path, size, func() { f(path, version, list) })
	}
}

func (s *Server) tellWatches(r *run) {
	f := s.c.Events.Watch
	if f == nil {
		return
	}
	var all []Watch
	for _, id := range slices.Sorted(maps.Keys(r.registered)) {
		all = append(all, r.registered[id].patterns...)
	}
	s.tellLocked("watch", 0, func() { f(all) })
}

// tellLocked puts f in the line of what the caller hears: see told for key and size. Under s.mu, which makes the line's
// order the order of what happened. A server that fills the line all the same is ended, as a crash does.
func (s *Server) tellLocked(key string, size int, f func()) {
	if !s.told.put(told{key, size, f}) && s.run != nil {
		s.run.conn.Close(errFlood)
	}
}

// errFlood is why a connection is closed whose program says too much.
var errFlood = errors.New("it says more than can be taken in")

// told is something the caller is to hear. In a line that is too long, of those with one key only the last stays, and
// none of the log (keyLog). One without a key always stays.
type told struct {
	key  string
	size int // about how many bytes it holds
	f    func()
}

const (
	keyLog   = "log"
	maxBytes = 64 << 20 // in the line, as maxTold is
)

var ( // variables for the tests
	maxTold  = 200_000 // in the line; past either it is made shorter, and then half of it is the most that may be left
	maxFiles = 100_000 // that one server has diagnostics for: a large project whose every file has some is no flood
)

// teller calls functions one at a time in the order they were given, on a goroutine of its own.
type teller struct {
	lost func() // called once, in the line, after the first that were left out

	mu    sync.Mutex
	queue []told
	bytes int
	// It is made shorter past most and mostB: what the last shortening left, and half of what is kept more, so that a
	// line which can't be made shorter isn't gone through at each word. They stay as the line empties.
	most, mostB int
	said        bool // lost
	last        bool
	wake        chan struct{}
	done        chan struct{}
}

func newTeller(lost func()) *teller {
	t := &teller{lost: lost, most: maxTold, mostB: maxBytes, wake: make(chan struct{}, 1), done: make(chan struct{})}
	go func() {
		defer close(t.done)
		for range t.wake {
			for {
				t.mu.Lock()
				if len(t.queue) == 0 {
					last := t.last
					t.mu.Unlock()
					if last {
						return
					}
					break
				}
				one := t.queue[0]
				t.queue[0] = told{}
				t.queue = t.queue[1:]
				t.bytes -= one.size
				t.mu.Unlock()
				one.f()
			}
		}
	}()
	return t
}

// put adds to the line, and never waits. It is false when the line is too long though all that may be was left out.
func (t *teller) put(one told) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.last {
		return true
	}
	t.queue = append(t.queue, one)
	t.bytes += one.size
	t.ring()
	return len(t.queue) <= t.most && t.bytes <= t.mostB || t.shorten()
}

// shorten leaves out what may be, under t.mu. It is false when more than half of what the line may hold is left.
func (t *teller) shorten() bool {
	later := map[string]bool{}
	var kept []told
	t.bytes = 0
	for _, one := range slices.Backward(t.queue) {
		if one.key == keyLog || one.key != "" && later[one.key] {
			continue
		}
		later[one.key] = true
		kept = append(kept, one)
		t.bytes += one.size
	}
	slices.Reverse(kept)
	if len(kept) < len(t.queue) && !t.said {
		t.said = true
		kept = append(kept, told{f: t.lost})
	}
	t.queue = kept
	t.most, t.mostB = max(maxTold, len(kept)+maxTold/2), max(maxBytes, t.bytes+maxBytes/2)
	return len(t.queue) <= maxTold/2 && t.bytes <= maxBytes/2
}

func (t *teller) ring() {
	select {
	case t.wake <- struct{}{}:
	default:
	}
}

// end waits until everything that was given is called. Nothing is taken after it.
func (t *teller) end() {
	t.mu.Lock()
	t.last = true
	t.mu.Unlock()
	t.ring()
	<-t.done
}

// words are the last of a stream.
type words struct {
	mu   sync.Mutex
	b    []byte
	done chan struct{}
}

func tailOf(r io.Reader) *words {
	w := &words{done: make(chan struct{})}
	go func() {
		defer close(w.done)
		b := make([]byte, 4<<10)
		for {
			n, err := r.Read(b)
			w.mu.Lock()
			w.b = append(w.b, b[:n]...)
			if len(w.b) > lastWords {
				w.b = bytes.Clone(w.b[len(w.b)-lastWords:])
			}
			w.mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	return w
}

// after is what the stream's last words were: once it has ended, or d has passed.
func (w *words) after(d time.Duration) string {
	select {
	case <-w.done:
	case <-time.After(d):
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return strings.TrimSpace(strings.ToValidUTF8(string(w.b), ""))
}
