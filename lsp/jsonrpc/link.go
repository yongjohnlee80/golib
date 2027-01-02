// Package jsonrpc speaks JSON-RPC 2.0 over two byte streams as language servers do: each message has a
// Content-Length header before it, and both sides may ask.
//
// It isn't server/rpc's protocol: there one side asks, and a message is a line.
//
// # Concurrency Model
//
//   - One goroutine reads and one writes. Messages leave in the order they were queued.
//   - Options.Handle is called on the reading goroutine, in the order the messages came. It must not wait for the
//     peer: nothing that it says is read meanwhile.
//   - Every method may be called from any goroutine, under a lock of the caller's too, and none but Link.Call and
//     Asked.Wait waits for the peer. The functions given to Queue and Start are called on the writing goroutine,
//     and may take that lock.
package jsonrpc

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/yongjohnlee80/golib/errs"
)

var (
	// ErrClosed is the error of a connection that its own side closed (Close(nil)).
	ErrClosed = errs.Sentinel(errs.ErrClosed, "jsonrpc: connection closed")
	// ErrStuck is the error of a connection whose peer doesn't read: more than MaxQueued bytes wait for it.
	ErrStuck = errs.Sentinel(errs.ErrTimeout, "jsonrpc: the peer doesn't read what it is sent")
	// ErrProtocol is the error of a connection whose peer wrote something that is no message.
	ErrProtocol = errs.Sentinel(errs.ErrProtocol, "jsonrpc: not a message")
)

const (
	// MaxQueued is the most bytes that wait to be written before the connection ends with ErrStuck.
	MaxQueued = 64 << 20
	// maxBytes is the largest message read when Options has none.
	maxBytes = 64 << 20
	// maxHeader is the longest header, its lines together.
	maxHeader = 8 << 10
	// shownBytes is how much of what is no message its error shows.
	shownBytes = 200
)

// ID names a request: a number or a string, kept as it came.
type ID struct{ raw string }

// String is the id as it stands in a message.
func (id ID) String() string { return id.raw }

// MarshalJSON writes the id as it came.
func (id ID) MarshalJSON() ([]byte, error) {
	if id.raw == "" {
		return []byte("null"), nil
	}
	return []byte(id.raw), nil
}

// Options are what a connection hears by.
type Options struct {
	// Handle answers a request, by Link.Reply then or later, or hears a notification, whose id is nil. nil
	// answers every request with MethodNotFound, and drops the notifications.
	Handle func(c *Link, id *ID, method string, params json.RawMessage)
	// MaxBytes is the largest message read; 0 is 64 MiB. A larger one ends the connection.
	MaxBytes int64
}

// Note is a notification of this side's.
type Note struct {
	Method string
	Params any // nil for none
}

// queued is a place in the line to the writer, one of the three.
type queued struct {
	size  int64
	raw   []byte        // an answer
	notes func() []Note // makes the notifications as their turn comes
	ask   *Asked
}

// Link is a connection. It lasts until its peer's stream ends, something on it is no message, or Close.
type Link struct {
	o  Options
	r  *bufio.Reader
	w  io.Writer
	mu sync.Mutex
	// under mu
	queue   []queued
	waiting int64 // bytes in queue
	lastID  int64
	pending map[string]*Asked
	err     error

	wake chan struct{} // of 1: the queue has something
	done chan struct{}
}

// New is a connection that reads the peer's messages from r and writes to w. Both streams stay the caller's: once
// the connection has ended, close them, or the goroutine that waits on one stays.
func New(r io.Reader, w io.Writer, o Options) *Link {
	if o.MaxBytes <= 0 {
		o.MaxBytes = maxBytes
	}
	c := &Link{o: o, r: bufio.NewReader(r), w: w, pending: map[string]*Asked{}, wake: make(chan struct{}, 1), done: make(chan struct{})}
	go c.read()
	go c.write()
	return c
}

// Done is closed once the connection has ended, and Err then says why.
func (c *Link) Done() <-chan struct{} { return c.done }

// Err is why the connection ended: io.EOF when the peer's stream did, ErrClosed for a Close without an error. nil
// while it lasts.
func (c *Link) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

// Close ends the connection with err, ErrClosed for nil. Every request that waits ends with it. What is queued is not
// written.
func (c *Link) Close(err error) {
	if err == nil {
		err = ErrClosed
	}
	c.mu.Lock()
	waiting := c.endLocked(err)
	c.mu.Unlock()
	for _, a := range waiting {
		a.finish(nil, err)
	}
}

// endLocked ends the connection under c.mu, and returns the requests that are to be told.
func (c *Link) endLocked(err error) []*Asked {
	if c.err != nil {
		return nil
	}
	c.err = err
	waiting := slices.Collect(maps.Values(c.pending))
	for _, q := range c.queue { // one that was never written is waited for too
		if q.ask != nil {
			waiting = append(waiting, q.ask)
		}
	}
	c.pending, c.queue, c.waiting = nil, nil, 0
	close(c.done)
	return waiting
}

// Queue puts notes in the line of what is to be written. As its turn comes it is called, on the writing goroutine,
// and makes the notifications, which are written one after another: so what several changes come to is worked out
// once, when the peer is ready for it. It may make none. size is how many bytes it stands for, towards MaxQueued.
// It isn't called when the connection ends first, and after the end Queue returns the error.
func (c *Link) Queue(size int64, notes func() []Note) error {
	return c.put(queued{size: size, notes: notes})
}

func (c *Link) put(q queued) error {
	c.mu.Lock()
	if err := c.err; err != nil {
		c.mu.Unlock()
		return err
	}
	if c.waiting+q.size > MaxQueued {
		waiting := c.endLocked(ErrStuck)
		c.mu.Unlock()
		for _, a := range waiting {
			a.finish(nil, ErrStuck)
		}
		return ErrStuck
	}
	c.queue = append(c.queue, q)
	c.waiting += q.size
	c.mu.Unlock()
	select {
	case c.wake <- struct{}{}:
	default:
	}
	return nil
}

// Notify sends a notification. It doesn't wait: the message is queued.
func (c *Link) Notify(method string, params any) error {
	raw, err := marshalParams(params)
	if err != nil {
		return fmt.Errorf("jsonrpc: %s: %w", method, err)
	}
	return c.Queue(int64(len(raw)), func() []Note { return []Note{{Method: method, Params: raw}} })
}

// Call asks and waits for the answer, which goes into result (nil drops it). When ctx ends first, Call returns its
// error at once, as Asked.Wait does.
func (c *Link) Call(ctx context.Context, method string, params, result any) error {
	a, err := c.Start(method, params, nil)
	if err != nil {
		return err
	}
	return a.Wait(ctx, result)
}

// Asked is a request of this side's.
type Asked struct {
	c      *Link
	method string
	params json.RawMessage
	turn   func()

	mu       sync.Mutex
	id       string // once it is written
	over     bool
	answered chan answer // of 1
}

type answer struct {
	result json.RawMessage
	err    error
}

// Start puts a request in the line of what is to be written, and returns at once. turn, when there is one, is called
// as the request's turn comes, on the writing goroutine, before it is written; not for one that is over by then.
func (c *Link) Start(method string, params any, turn func()) (*Asked, error) {
	raw, err := marshalParams(params)
	if err != nil {
		return nil, fmt.Errorf("jsonrpc: %s: %w", method, err)
	}
	a := &Asked{c: c, method: method, params: raw, turn: turn, answered: make(chan answer, 1)}
	if err := c.put(queued{size: int64(len(raw) + len(method)), ask: a}); err != nil {
		return nil, err
	}
	return a, nil
}

// Wait is the request's answer, put into result (nil drops it), or the error: the peer's (*Error), the
// connection's, or Drop's. When ctx ends first it is ctx's, and the request is dropped. It is called once.
func (a *Asked) Wait(ctx context.Context, result any) error {
	var got answer
	select {
	case got = <-a.answered:
	case <-ctx.Done():
		a.Drop(ctx.Err())
		got = <-a.answered // ctx's error, or what came just before it
	}
	if got.err != nil || result == nil {
		return got.err
	}
	if err := json.Unmarshal(got.result, result); err != nil {
		return fmt.Errorf("jsonrpc: %s: the answer: %w", a.method, err)
	}
	return nil
}

// Drop ends the request with err, for the one who waits. The peer is told ($/cancelRequest) when it has the request,
// and its late answer is dropped; one that isn't written yet never is. It doesn't wait, and does nothing to a request
// that is over.
func (a *Asked) Drop(err error) {
	if !a.finish(nil, err) {
		return
	}
	a.mu.Lock()
	id := a.id // set before it was over, or never
	a.mu.Unlock()
	if id == "" {
		return
	}
	a.c.mu.Lock()
	delete(a.c.pending, id)
	a.c.mu.Unlock()
	_ = a.c.Notify("$/cancelRequest", struct {
		ID ID `json:"id"`
	}{ID{id}})
}

// finish gives the answer to the one who waits, and is false for a request that has one.
func (a *Asked) finish(result json.RawMessage, err error) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.over {
		return false
	}
	a.over = true
	a.answered <- answer{result, err}
	return true
}

// Reply answers the peer's request id, with result, or with err: an *Error as it is, any other as InternalError.
func (c *Link) Reply(id ID, result any, err error) error {
	m := message{Version: version, ID: &id}
	if err != nil {
		if !errors.As(err, &m.Error) {
			m.Error = &Error{Code: InternalError, Message: err.Error()}
		}
	} else if m.Result, err = json.Marshal(result); err != nil {
		m.Result, m.Error = nil, &Error{Code: InternalError, Message: err.Error()}
	}
	raw, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return c.put(queued{size: int64(len(raw)), raw: raw})
}

const version = "2.0"

// message is any message: a request has an id and a method, a notification a method, an answer an id.
type message struct {
	Version string          `json:"jsonrpc"`
	ID      *ID             `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *Error          `json:"error,omitempty"`
}

// UnmarshalJSON keeps the id as it came. null is none.
func (id *ID) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || b[0] != '"' && b[0] != '-' && (b[0] < '0' || b[0] > '9') {
		return fmt.Errorf("an id is a number or a string, not %.40s", b)
	}
	id.raw = string(b)
	return nil
}

func marshalParams(params any) (json.RawMessage, error) {
	if params == nil {
		return nil, nil
	}
	if raw, ok := params.(json.RawMessage); ok {
		return raw, nil
	}
	return json.Marshal(params)
}

// ---- writing ----

func (c *Link) write() {
	for {
		select {
		case <-c.done:
			return
		case <-c.wake:
		}
		for {
			c.mu.Lock()
			if len(c.queue) == 0 {
				c.mu.Unlock()
				break
			}
			q := c.queue[0]
			c.queue[0] = queued{}
			c.queue = c.queue[1:]
			c.waiting -= q.size
			c.mu.Unlock()
			if err := c.writeOne(q); err != nil {
				c.Close(fmt.Errorf("jsonrpc: writing: %w", err))
				return
			}
		}
	}
}

func (c *Link) writeOne(q queued) error {
	switch {
	case q.ask != nil:
		return c.writeAsked(q.ask)
	case q.notes == nil:
		return c.frame(q.raw)
	}
	for _, n := range q.notes() {
		params, err := marshalParams(n.Params)
		if err != nil {
			return fmt.Errorf("%s: %w", n.Method, err)
		}
		if err := c.send(message{Method: n.Method, Params: params}); err != nil {
			return err
		}
	}
	return nil
}

func (c *Link) writeAsked(a *Asked) error {
	a.mu.Lock()
	if a.over {
		a.mu.Unlock()
		return nil
	}
	c.mu.Lock()
	if err := c.err; err != nil { // it ended after this one left the line: nobody else tells it
		c.mu.Unlock()
		a.mu.Unlock()
		a.finish(nil, err)
		return err
	}
	c.lastID++
	id := strconv.FormatInt(c.lastID, 10)
	c.pending[id] = a
	c.mu.Unlock()
	a.id = id // from here on a Drop is told to the peer, after the request: this goroutine writes both
	a.mu.Unlock()
	if a.turn != nil {
		a.turn()
	}
	return c.send(message{ID: &ID{id}, Method: a.method, Params: a.params})
}

func (c *Link) send(m message) error {
	m.Version = version
	raw, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return c.frame(raw)
}

// frame writes one message with its header, in one Write.
func (c *Link) frame(raw []byte) error {
	b := make([]byte, 0, len(raw)+32)
	b = append(b, "Content-Length: "...)
	b = strconv.AppendInt(b, int64(len(raw)), 10)
	b = append(append(b, "\r\n\r\n"...), raw...)
	_, err := c.w.Write(b)
	return err
}

// ---- reading ----

func (c *Link) read() {
	for {
		raw, err := c.readFrame()
		if err != nil {
			c.Close(err)
			return
		}
		var m message
		if err := json.Unmarshal(raw, &m); err != nil || m.Method == "" && m.ID == nil && m.Error == nil {
			c.Close(fmt.Errorf("%w: %s", ErrProtocol, shown(raw)))
			return
		}
		if c.Err() != nil {
			return // what came after the end is nobody's
		}
		switch {
		case m.Method != "" && c.o.Handle != nil:
			c.o.Handle(c, m.ID, m.Method, m.Params)
		case m.Method != "":
			if m.ID != nil {
				_ = c.Reply(*m.ID, nil, &Error{Code: MethodNotFound, Message: "method not found: " + m.Method})
			}
		case m.ID != nil:
			c.mu.Lock()
			a := c.pending[m.ID.raw]
			delete(c.pending, m.ID.raw)
			c.mu.Unlock()
			switch {
			case a == nil: // dropped, or no request of ours
			case m.Error != nil:
				a.finish(nil, m.Error)
			default:
				if m.Result == nil {
					m.Result = json.RawMessage("null")
				}
				a.finish(m.Result, nil)
			}
		}
	}
}

// readFrame is the next message's text. Anything but a header before it is an error, which shows it: a program that
// prints to its stdout.
func (c *Link) readFrame() ([]byte, error) {
	length, seen := int64(-1), 0
	for {
		line, err := c.r.ReadSlice('\n')
		seen += len(line)
		switch {
		case err == io.EOF && seen == 0:
			return nil, io.EOF
		case errors.Is(err, bufio.ErrBufferFull) || seen > maxHeader || err == io.EOF:
			return nil, fmt.Errorf("%w: %s", ErrProtocol, shown(line))
		case err != nil:
			return nil, fmt.Errorf("jsonrpc: reading: %w", err)
		}
		text := strings.TrimRight(string(line), "\r\n")
		if text == "" && length >= 0 {
			break
		}
		name, value, ok := strings.Cut(text, ":")
		switch {
		case ok && strings.EqualFold(name, "Content-Length"):
			if length >= 0 { // two: which one is meant nobody knows
				return nil, fmt.Errorf("%w: a second length: %s", ErrProtocol, shown(line))
			}
			if length, err = strconv.ParseInt(strings.TrimSpace(value), 10, 64); err != nil || length < 0 {
				return nil, fmt.Errorf("%w: %s", ErrProtocol, shown(line))
			}
		case ok && strings.EqualFold(name, "Content-Type"):
		default:
			more, _ := c.r.Peek(min(c.r.Buffered(), shownBytes))
			return nil, fmt.Errorf("%w: %s", ErrProtocol, shown(append([]byte(text+"\n"), more...)))
		}
	}
	if length > c.o.MaxBytes {
		return nil, fmt.Errorf("%w: a message of %d bytes, more than the %d that are read", ErrProtocol, length, c.o.MaxBytes)
	}
	var b bytes.Buffer // grows with what comes, not with what the header says
	if n, err := io.CopyN(&b, c.r, length); err != nil {
		return nil, fmt.Errorf("%w: it ends after %d of %d bytes", ErrProtocol, n, length)
	}
	return b.Bytes(), nil
}

// shown is the first of b, for an error, on one line.
func shown(b []byte) string {
	if len(b) > shownBytes {
		b = b[:shownBytes]
	}
	return strconv.Quote(strings.TrimSpace(strings.ToValidUTF8(string(b), "\uFFFD")))
}

// ---- errors ----

// The codes of JSON-RPC, and those that the language server protocol adds.
const (
	ParseError           = -32700
	InvalidRequest       = -32600
	MethodNotFound       = -32601
	InvalidParams        = -32602
	InternalError        = -32603
	ServerNotInitialized = -32002
	RequestFailed        = -32803
	ServerCancelled      = -32802
	ContentModified      = -32801
	RequestCancelled     = -32800
)

// Error is the peer's answer that it can't.
type Error struct {
	Code    int64           `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

// Error is the message, and the code for one that says nothing.
func (e *Error) Error() string {
	if e.Message == "" {
		return "jsonrpc: error " + strconv.FormatInt(e.Code, 10)
	}
	return e.Message
}
