package lsp

import (
	"errors"
	"fmt"
	"slices"

	"github.com/yongjohnlee80/golib/errs"
	"github.com/yongjohnlee80/golib/lsp/jsonrpc"
)

// MaxText is the largest text that a server is given. It is also how much is kept for questions that wait behind a
// change: past it the oldest of them end (ErrOutdated).
const (
	MaxText = 16 << 20
	maxHeld = 64 << 20
)

var (
	// ErrTooLarge is the error of a file whose text is larger than MaxText.
	ErrTooLarge = errs.Sentinel(errs.ErrUnsupported, "lsp: the file is too large for a language server")
	// ErrOpen is the error of Open for a file that is open already.
	ErrOpen = errs.Sentinel(errs.ErrPrecondition, "lsp: the file is open already")
)

// Doc is a file that is open at the server.
type Doc struct {
	s        *Server
	path     string
	language string

	// under s.mu
	text    []byte // the newest
	version uint64 // its count, the caller's
	closed  bool
	on      *docOn // at the server that runs now; nil while none is Ready
}

// docOn is a file at one run of the server's.
type docOn struct {
	d *Doc
	r *run
	// of the writing goroutine alone: what the server has
	opened bool
	has    []byte
	// under s.mu
	tail    *step // the newest step that isn't written yet
	saving  bool
	version int32         // the last one the server was given
	given   []versionPair // which is which, of the last ones, oldest first
}

type versionPair struct {
	server int32
	caller uint64
}

// keptVersions is how many changes back a server's word for an older text is known by the caller's count.
const keptVersions = 1000

// step is a place in the line to the server where a file is brought to a text.
type step struct {
	text      []byte
	version   uint64
	questions int  // those that wait behind it and are for its text
	next      bool // another step for the file waits behind it
}

// Path is the file's path, as it was given.
func (d *Doc) Path() string { return d.path }

// Open gives the server a file: its path, absolute, its language ("go"), and its text. version is the caller's count
// of changes: any numbers that grow. text is kept and never changed. A server that isn't Ready gets the file once it
// is. A text of more than MaxText is ErrTooLarge, and a file that is open already ErrOpen.
func (s *Server) Open(path, language string, text []byte, version uint64) (*Doc, error) {
	if len(text) > MaxText {
		return nil, fmt.Errorf("%s: %w", path, ErrTooLarge)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing {
		return nil, ErrServerClosed
	}
	key := fileKey(path)
	if s.docs[key] != nil {
		return nil, fmt.Errorf("%s: %w", path, ErrOpen)
	}
	d := &Doc{s: s, path: path, language: language, text: text, version: version}
	s.docs[key] = d
	s.order = append(s.order, d)
	if s.ready() {
		d.attach(s.run)
	}
	return d, nil
}

// Change hands over the file's text after a change, and the caller's count. text is kept and never changed.
func (d *Doc) Change(text []byte, version uint64) {
	d.s.mu.Lock()
	defer d.s.mu.Unlock()
	if d.closed {
		return
	}
	d.text, d.version = text, version
	if d.on != nil {
		d.on.bring()
	}
}

// Save says that the file was written to the disk, as its newest text is.
func (d *Doc) Save() {
	d.s.mu.Lock()
	defer d.s.mu.Unlock()
	o := d.on
	if d.closed || o == nil || !o.r.can.save || o.saving {
		return
	}
	o.saving = true
	_ = o.r.conn.Queue(0, func() []jsonrpc.Note {
		d.s.mu.Lock()
		o.saving = false
		d.s.mu.Unlock()
		if !o.opened {
			return nil
		}
		p := saveParams{TextDocument: textDocument{URI: PathURI(d.path)}}
		if o.r.can.saveText {
			text := string(o.has)
			p.Text = &text
		}
		return []jsonrpc.Note{{Method: "textDocument/didSave", Params: p}}
	})
}

// Close takes the file from the server. A question about it that waits to be asked ends with ErrOutdated.
func (d *Doc) Close() {
	s := d.s
	s.mu.Lock()
	defer s.mu.Unlock()
	if d.closed {
		return
	}
	d.closed = true
	delete(s.docs, fileKey(d.path))
	s.order = slices.DeleteFunc(s.order, func(o *Doc) bool { return o == d })
	for _, q := range slices.Clone(s.questions) {
		if q.d == d {
			s.endQuestion(q, ErrOutdated)
		}
	}
	if o := d.on; o != nil {
		_ = o.r.conn.Queue(0, func() []jsonrpc.Note { return o.close() })
	}
}

// attach gives the file to a server that has just become Ready, or is. Under s.mu.
func (d *Doc) attach(r *run) {
	d.on = &docOn{d: d, r: r}
	d.on.bring()
}

// bring puts the file's newest text in the line to the server: in the place of the one that waits there, unless a
// question is for that one. Under s.mu.
func (o *docOn) bring() {
	if !o.r.can.open {
		return
	}
	if t := o.tail; t != nil {
		if t.questions == 0 {
			t.text, t.version = o.d.text, o.d.version
			return
		}
		t.next = true
		o.d.s.hold(t, 1)
	}
	t := &step{text: o.d.text, version: o.d.version}
	o.tail = t
	_ = o.r.conn.Queue(0, func() []jsonrpc.Note { return o.take(t) })
	o.d.s.holdLess()
}

// take is a step's messages, as its turn comes. The comparing is done outside the lock.
func (o *docOn) take(t *step) []jsonrpc.Note {
	s := o.d.s
	s.mu.Lock()
	if o.tail == t {
		o.tail = nil
	}
	if o.d.closed || o.d.on != o || t.next && t.questions == 0 { // the text after it is given in its place
		s.mu.Unlock()
		return nil
	}
	if t.next {
		s.hold(t, -1)
	}
	text, version := t.text, t.version
	t.text = nil
	s.mu.Unlock()
	if len(text) > MaxText { // until it is smaller again
		s.mu.Lock()
		s.forget(o.r, o.d.path)
		s.mu.Unlock()
		return o.close()
	}
	text = sent(text)
	var out []jsonrpc.Note
	if !o.opened {
		n := o.count(version, true)
		var p openParams
		p.TextDocument.URI, p.TextDocument.LanguageID, p.TextDocument.Version, p.TextDocument.Text = PathURI(o.d.path), o.d.language, n, string(text)
		out = []jsonrpc.Note{{Method: "textDocument/didOpen", Params: p}}
	} else if from, oldTo, newTo := changed(o.has, text); from == oldTo && from == newTo || o.r.can.change == syncNone {
		o.count(version, false)
	} else {
		n := o.count(version, true)
		c := contentChange{Text: string(text)}
		if o.r.can.change == syncIncremental {
			c = contentChange{Range: &Range{positionAt(o.r.can.encoding, o.has, from), positionAt(o.r.can.encoding, o.has, oldTo)}, Text: string(text[from:newTo])}
		}
		out = []jsonrpc.Note{{Method: "textDocument/didChange", Params: changeParams{textDocument{PathURI(o.d.path), &n}, []contentChange{c}}}}
	}
	o.opened, o.has = true, text
	return out
}

// close is what takes the file from the server, if it has it.
func (o *docOn) close() []jsonrpc.Note {
	if !o.opened {
		return nil
	}
	o.opened, o.has = false, nil
	o.d.s.mu.Lock()
	o.version, o.given = 0, nil
	o.d.s.mu.Unlock()
	return []jsonrpc.Note{{Method: "textDocument/didClose", Params: docParams{textDocument{URI: PathURI(o.d.path)}}}}
}

// count is the server's number for the text of the caller's version: the next one for another text, and for the same
// text the one it has.
func (o *docOn) count(version uint64, another bool) int32 {
	o.d.s.mu.Lock()
	defer o.d.s.mu.Unlock()
	if !another && len(o.given) > 0 {
		o.given[len(o.given)-1].caller = version
		return o.version
	}
	o.version++
	o.given = append(o.given, versionPair{o.version, version})
	if len(o.given) > keptVersions {
		o.given = slices.Delete(o.given, 0, len(o.given)-keptVersions)
	}
	return o.version
}

// callers is the caller's version for the server's, 0 for one that isn't known. Under s.mu.
func (o *docOn) callers(server int32) uint64 {
	for _, p := range o.given {
		if p.server == server {
			return p.caller
		}
	}
	return 0
}

// ---- texts that are kept for questions ----

// question is an Ask that isn't written yet.
type question struct {
	d     *Doc
	conn  *jsonrpc.Link
	asked *jsonrpc.Asked
	step  *step // the one that it waits behind; nil when the server has the text
}

// hold counts a step's text among those that are kept for questions alone, or no more. Under s.mu.
func (s *Server) hold(t *step, sign int) { s.held += sign * len(t.text) }

// holdLess ends the oldest questions while the texts that are kept for questions alone are too many. Under s.mu.
func (s *Server) holdLess() {
	for s.held > maxHeld {
		i := slices.IndexFunc(s.questions, func(q *question) bool { return q.step != nil && q.step.next })
		if i < 0 {
			return
		}
		s.endQuestion(s.questions[i], ErrOutdated)
	}
}

// endQuestion ends a question that waits. Under s.mu.
func (s *Server) endQuestion(q *question, err error) {
	s.release(q)
	q.asked.Drop(err)
}

// release takes a question from those that wait: it is written, or over. Under s.mu.
func (s *Server) release(q *question) {
	i := slices.Index(s.questions, q)
	if i < 0 {
		return
	}
	s.questions = slices.Delete(s.questions, i, i+1)
	if t := q.step; t != nil {
		if t.questions--; t.questions == 0 && t.next && t.text != nil {
			s.hold(t, -1)
			t.text = nil
		}
	}
}

// outdated is whether err is an answer for a text that is another by now.
func outdated(err error) bool {
	var e *jsonrpc.Error
	return errors.As(err, &e) && slices.Contains([]int64{jsonrpc.ContentModified, jsonrpc.ServerCancelled, jsonrpc.RequestCancelled}, e.Code)
}
