package jsonrpc_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yongjohnlee80/golib/errs"
	"github.com/yongjohnlee80/golib/lsp/jsonrpc"
)

const wait = 5 * time.Second

// peer is the other side, by hand: what the connection writes is read message by message, and say writes to it.
type peer struct {
	t   *testing.T
	out *bufio.Reader  // what the connection wrote
	in  *io.PipeWriter // what it reads
}

// dial is a connection and its peer.
func dial(t *testing.T, o jsonrpc.Options) (*jsonrpc.Link, *peer) {
	t.Helper()
	toPeer, fromConn := io.Pipe()
	toConn, fromPeer := io.Pipe()
	c := jsonrpc.New(toConn, fromConn, o)
	t.Cleanup(func() { c.Close(nil); _ = toPeer.Close(); _ = fromPeer.Close() })
	return c, &peer{t: t, out: bufio.NewReader(toPeer), in: fromPeer}
}

func (p *peer) say(msg string) {
	p.t.Helper()
	if _, err := fmt.Fprintf(p.in, "Content-Length: %d\r\n\r\n%s", len(msg), msg); err != nil {
		p.t.Errorf("the connection doesn't read: %v", err)
	}
}

// hear is the next message's text.
func (p *peer) hear() string {
	p.t.Helper()
	got := make(chan string, 1)
	go func() {
		n := 0
		for {
			line, err := p.out.ReadString('\n')
			if err != nil {
				got <- "error: " + err.Error()
				return
			}
			if line = strings.TrimSpace(line); line == "" {
				break
			}
			n, _ = strconv.Atoi(strings.TrimPrefix(line, "Content-Length: "))
		}
		b := make([]byte, n)
		_, _ = io.ReadFull(p.out, b)
		got <- string(b)
	}()
	select {
	case s := <-got:
		return s
	case <-time.After(wait):
		p.t.Fatal("the connection wrote nothing")
		return ""
	}
}

func ended(t *testing.T, c *jsonrpc.Link) error {
	t.Helper()
	select {
	case <-c.Done():
		return c.Err()
	case <-time.After(wait):
		t.Fatal("the connection goes on")
		return nil
	}
}

// TestACallAndItsAnswer: a call is a request with an id, its result goes where it belongs however the answers
// come, and the peer's error is an *Error.
func TestACallAndItsAnswer(t *testing.T) {
	c, p := dial(t, jsonrpc.Options{})
	type answer struct {
		got string
		err error
	}
	first, second, third := make(chan answer, 1), make(chan answer, 1), make(chan answer, 1)
	call := func(to chan answer, params any) {
		var got string
		err := c.Call(context.Background(), "ask", params, &got)
		to <- answer{got, err}
	}
	go call(first, map[string]int{"n": 1})
	if got := p.hear(); got != `{"jsonrpc":"2.0","id":1,"method":"ask","params":{"n":1}}` {
		t.Fatalf("the first call is %s", got)
	}
	go call(second, nil)
	if got := p.hear(); got != `{"jsonrpc":"2.0","id":2,"method":"ask"}` {
		t.Fatalf("a call without params is %s", got)
	}
	go call(third, nil)
	p.hear()
	p.say(`{"jsonrpc":"2.0","id":2,"result":"two"}`)
	p.say(`{"jsonrpc":"2.0","id":99,"result":"nobody's"}`)
	p.say(`{"jsonrpc":"2.0","id":1,"result":"one"}`)
	p.say(`{"jsonrpc":"2.0","id":3,"error":{"code":-32801,"message":"modified"}}`)
	if a := <-first; a != (answer{"one", nil}) {
		t.Errorf("the first call's answer: %+v", a)
	}
	if a := <-second; a != (answer{"two", nil}) {
		t.Errorf("the second call's answer: %+v", a)
	}
	var e *jsonrpc.Error
	if a := <-third; !errors.As(a.err, &e) || e.Code != jsonrpc.ContentModified || e.Error() != "modified" {
		t.Errorf("the third call's error: %+v", a.err)
	}
}

// TestThePeerAsks: a request is answered under its id as it came, a number or a string, now or later; what comes is
// handled in order; and without a handler a request is told that there is no such method.
func TestThePeerAsks(t *testing.T) {
	var mu sync.Mutex
	var order []string
	var later jsonrpc.ID
	c, p := dial(t, jsonrpc.Options{Handle: func(c *jsonrpc.Link, id *jsonrpc.ID, method string, params json.RawMessage) {
		mu.Lock()
		defer mu.Unlock()
		order = append(order, method+string(params))
		switch method {
		case "now":
			_ = c.Reply(*id, []int{1, 2}, nil)
		case "later":
			later = *id
		case "refused":
			_ = c.Reply(*id, nil, errors.New("no"))
		}
	}})
	p.say(`{"jsonrpc":"2.0","method":"note","params":[1]}`)
	p.say(`{"jsonrpc":"2.0","id":"a-7","method":"later"}`)
	p.say(`{"jsonrpc":"2.0","id":7,"method":"now"}`)
	if got := p.hear(); got != `{"jsonrpc":"2.0","id":7,"result":[1,2]}` {
		t.Errorf("answered now: %s", got)
	}
	mu.Lock()
	id := later
	mu.Unlock()
	_ = c.Reply(id, nil, nil)
	if got := p.hear(); got != `{"jsonrpc":"2.0","id":"a-7","result":null}` {
		t.Errorf("answered later, with nothing: %s", got)
	}
	p.say(`{"jsonrpc":"2.0","id":8,"method":"refused"}`)
	if got := p.hear(); got != `{"jsonrpc":"2.0","id":8,"error":{"code":-32603,"message":"no"}}` {
		t.Errorf("refused: %s", got)
	}
	mu.Lock()
	if want := []string{"note[1]", "later", "now", "refused"}; !slices.Equal(order, want) {
		t.Errorf("handled as %q, want %q", order, want)
	}
	mu.Unlock()

	_, p = dial(t, jsonrpc.Options{})
	p.say(`{"jsonrpc":"2.0","id":1,"method":"x/y"}`)
	if got := p.hear(); got != `{"jsonrpc":"2.0","id":1,"error":{"code":-32601,"message":"method not found: x/y"}}` {
		t.Errorf("without a handler: %s", got)
	}
}

// TestThePeerAsksWhileItIsAsked: a request that comes while a call waits is answered, and then the call is.
func TestThePeerAsksWhileItIsAsked(t *testing.T) {
	c, p := dial(t, jsonrpc.Options{Handle: func(c *jsonrpc.Link, id *jsonrpc.ID, _ string, _ json.RawMessage) { _ = c.Reply(*id, "mine", nil) }})
	done := make(chan error, 1)
	go func() { done <- c.Call(context.Background(), "ask", nil, nil) }()
	p.hear()
	p.say(`{"jsonrpc":"2.0","id":1,"method":"back"}`)
	if got := p.hear(); got != `{"jsonrpc":"2.0","id":1,"result":"mine"}` {
		t.Fatalf("its own request, of the same id: %s", got)
	}
	p.say(`{"jsonrpc":"2.0","id":1,"result":0}`)
	if err := <-done; err != nil {
		t.Errorf("the call: %v", err)
	}
}

// TestACallThatNobodyWaitsFor: it returns at once as its ctx ends; the peer hears that it is cancelled, and a late
// answer harms nothing. One that the peer wasn't sent yet never is.
func TestACallThatNobodyWaitsFor(t *testing.T) {
	c, p := dial(t, jsonrpc.Options{})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- c.Call(ctx, "slow", nil, nil) }()
	p.hear()
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Errorf("the call: %v", err)
	}
	if got := p.hear(); got != `{"jsonrpc":"2.0","method":"$/cancelRequest","params":{"id":1}}` {
		t.Errorf("the peer heard %s", got)
	}
	p.say(`{"jsonrpc":"2.0","id":1,"result":"late"}`)

	_ = c.Notify("holds the writer", nil) // the peer reads nothing now: this one is being written
	ctx, cancel = context.WithCancel(context.Background())
	go func() { done <- c.Call(ctx, "never sent", nil, nil) }()
	time.Sleep(50 * time.Millisecond) // in the line
	cancel()
	<-done
	_ = c.Notify("after it", nil)
	if first, second := p.hear(), p.hear(); !strings.Contains(first, "holds the writer") || !strings.Contains(second, "after it") {
		t.Errorf("the peer heard %s and %s", first, second)
	}
}

// TestADroppedRequest ends for who waits with the word it was dropped with. turn is called for a request that is
// written, and not for one dropped before.
func TestADroppedRequest(t *testing.T) {
	c, p := dial(t, jsonrpc.Options{})
	turns := make(chan string, 4)
	_ = c.Notify("holds the writer", nil)
	old := errors.New("the text is another")
	first, _ := c.Start("first", nil, func() { turns <- "first" })
	second, _ := c.Start("second", nil, func() { turns <- "second" })
	first.Drop(old)
	first.Drop(errors.New("again"))
	if err := first.Wait(context.Background(), nil); err != old {
		t.Errorf("the dropped one: %v", err)
	}
	if got := p.hear() + p.hear(); strings.Contains(got, "first") || !strings.Contains(got, `"second"`) {
		t.Errorf("the peer heard %s", got)
	}
	if got := <-turns; got != "second" || len(turns) != 0 {
		t.Errorf("the turn of %q came", got)
	}
	second.Drop(old)
	if err := second.Wait(context.Background(), nil); err != old {
		t.Errorf("the one dropped once it was written: %v", err)
	}
	if got := p.hear(); !strings.Contains(got, `"$/cancelRequest","params":{"id":1}`) {
		t.Errorf("the peer heard %s", got)
	}
}

// TestQueueMakesItsMessagesAsTheirTurnComes: what stands in the line is made when the peer is ready for it, and the
// order is the line's.
func TestQueueMakesItsMessagesAsTheirTurnComes(t *testing.T) {
	c, p := dial(t, jsonrpc.Options{})
	var mu sync.Mutex
	text := "old"
	_ = c.Notify("first", nil)
	_ = c.Queue(0, func() []jsonrpc.Note {
		mu.Lock()
		defer mu.Unlock()
		return []jsonrpc.Note{{Method: "text", Params: text}, {Method: "and"}}
	})
	_ = c.Queue(0, func() []jsonrpc.Note { return nil })
	_ = c.Notify("last", nil)
	mu.Lock()
	text = "new"
	mu.Unlock()
	var got []string
	for range 4 {
		got = append(got, p.hear())
	}
	want := []string{`{"jsonrpc":"2.0","method":"first"}`, `{"jsonrpc":"2.0","method":"text","params":"new"}`, `{"jsonrpc":"2.0","method":"and"}`, `{"jsonrpc":"2.0","method":"last"}`}
	if !slices.Equal(got, want) {
		t.Errorf("the peer heard\n%s", strings.Join(got, "\n"))
	}
}

// TestAConnectionThatEnds answers whoever waits, one whose request was never written too, and takes nothing more.
func TestAConnectionThatEnds(t *testing.T) {
	c, p := dial(t, jsonrpc.Options{})
	out := make(chan error, 2)
	go func() { out <- c.Call(context.Background(), "written", nil, nil) }()
	p.hear()
	_ = c.Notify("holds the writer", nil)
	go func() { out <- c.Call(context.Background(), "in the line", nil, nil) }()
	time.Sleep(50 * time.Millisecond)
	_ = p.in.Close()
	if err := ended(t, c); !errors.Is(err, io.EOF) {
		t.Errorf("it ended with %v, want its peer's end", err)
	}
	for range 2 {
		select {
		case err := <-out:
			if !errors.Is(err, io.EOF) {
				t.Errorf("a call that waited: %v", err)
			}
		case <-time.After(wait):
			t.Fatal("a call waits on a connection that has ended")
		}
	}
	if err := c.Notify("x", nil); !errors.Is(err, io.EOF) {
		t.Errorf("a notification after the end: %v", err)
	}
	c, _ = dial(t, jsonrpc.Options{})
	c.Close(nil)
	if err := c.Call(context.Background(), "x", nil, nil); !errors.Is(err, jsonrpc.ErrClosed) || !errors.Is(err, errs.ErrClosed) {
		t.Errorf("after Close: %v", err)
	}
}

// TestWhatIsNoMessageEndsTheConnection, and its error shows what it was; no memory is taken for what a header only says.
func TestWhatIsNoMessageEndsTheConnection(t *testing.T) {
	for name, c := range map[string]struct{ sent, says string }{
		"a program that prints":     {"gopls: starting up\nbye\n", "gopls: starting up"},
		"a header without an end":   {"Content-Length: 1" + strings.Repeat("0", 9000), "Content-Length"},
		"many lines and no message": {strings.Repeat("Content-Type: x\r\n", 600), "Content-Type"},
		"a length of 2 GiB":         {"Content-Length: 2147483648\r\n\r\n{}", "2147483648 bytes"},
		"a length below nothing":    {"Content-Length: -5\r\n\r\n", "-5"},
		"two lengths":               {"Content-Length: 2\r\nContent-Length: 2\r\n\r\n{}", "a second length"},
		"no JSON":                   {"Content-Length: 5\r\n\r\nhello", "hello"},
		"an id that is none":        {"Content-Length: 29\r\n\r\n" + `{"id":{},"method":"x","a":12}`, "method"},
		"an empty object":           {"Content-Length: 2\r\n\r\n{}", "{}"},
	} {
		t.Run(name, func(t *testing.T) {
			conn, p := dial(t, jsonrpc.Options{})
			go func() { _, _ = io.WriteString(p.in, c.sent) }()
			if err := ended(t, conn); !errors.Is(err, jsonrpc.ErrProtocol) || !strings.Contains(err.Error(), c.says) || len(err.Error()) > 1000 {
				t.Errorf("it ended with %v", err)
			}
		})
	}
	conn, p := dial(t, jsonrpc.Options{MaxBytes: 1 << 40})
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, _ = io.WriteString(p.in, "Content-Length: 1099511627776\r\n\r\n{")
	time.Sleep(50 * time.Millisecond)
	runtime.ReadMemStats(&after)
	if took := int64(after.HeapAlloc) - int64(before.HeapAlloc); took > 16<<20 {
		t.Errorf("%d bytes are taken for a message that only says its length", took)
	}
	_ = p.in.Close()
	if err := ended(t, conn); !strings.Contains(err.Error(), "after 1 of") {
		t.Errorf("a message cut short: %v", err)
	}
}

// TestAPeerThatDoesntRead ends the connection once too much waits for it, and no call to write waits for that.
func TestAPeerThatDoesntRead(t *testing.T) {
	c, _ := dial(t, jsonrpc.Options{})
	big := json.RawMessage(`"` + strings.Repeat("x", 8<<20) + `"`)
	began := time.Now()
	var err error
	for range 12 {
		if err = c.Notify("text", big); err != nil {
			break
		}
	}
	if !errors.Is(err, jsonrpc.ErrStuck) || !errors.Is(ended(t, c), jsonrpc.ErrStuck) {
		t.Errorf("after %d bytes that nobody reads: %v", 12*len(big), err)
	}
	if d := time.Since(began); d > wait {
		t.Errorf("writing took %v", d)
	}
}
