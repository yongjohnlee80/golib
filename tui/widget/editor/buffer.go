package editor

import (
	"strings"

	"github.com/yongjohnlee80/golib/highlight"
	txt "github.com/yongjohnlee80/golib/tui/widget/internal/text"
)

// BUFFERS — an open document, apart from the editors that show it.
//
// A Buffer is what a document is: its text, the changes logged against it, undo and redo, the marks,
// its revision and saved revision, and what its highlighter made of each line. An EditorCore is how
// one editor edits it: the cursor, the mode, the keys, the find, the layout. An editor shows one
// buffer at a time (SetBuffer) and keeps its own cursor in each buffer it has shown, as a place.
//
//	Buffer ──► bufferState ◄──────── EditorCore (embeds the shown buffer's, by pointer)
//	             ├── text *txt.Doc ◄── EditorCore.buf (a txt.Buffer: a cursor over it)
//	             ├── hist, marks, rev, savedRev, revs, hlFrom, source, sourceFactory, jumpDoc
//	             ├── hlText           ◄── EditorCore.hl.text (the editor paints its own styles)
//	             ├── editors          the editors that show it now
//	             └── places           where each editor that has shown it left its cursor
//
// bufferState and txt.Doc are data only, with no methods: an EditorCore embeds the shown
// buffer's bufferState, and its txt.Buffer embeds the text, so c.hist, c.marks, c.rev and c.buf.Lines
// read as they did when the core held them itself, and no method is ever promoted.
//
// An edit made through any editor is logged once in the buffer, and followEdits drains it once:
// the marks, the jump list, the cursors of the other editors showing the buffer and the places of
// the editors that are not, all follow it by one rule (followPos).
//
// # Concurrency Model
//
//   - Ownership: loop-goroutine-owned, as the editors that show it.

// bufferState is everything a document keeps besides its lines' cursor: shared by every editor that
// shows the buffer.
type bufferState struct {
	handle *Buffer // the one Buffer that is this state's: what EditorCore.Buffer returns
	text   *txt.Doc
	hist   editHistory // undo/redo
	// marks is a–z and the previous jump's place: Vim's are per buffer
	marks     markSet
	hostMarks markStore // the features' marks, by owner (marks.go)
	// rev is the text's revision, a fresh value at every edit (revs counts them out, per buffer),
	// and savedRev the revision MarkSaved recorded: Modified compares the two.
	rev, savedRev, revs uint64
	// changeCount is how often the text was changed: raised wherever rev is assigned, an undo's old
	// revision included, and kept out of the undo snapshots, so it never goes back (Buffer.Changes)
	changeCount uint64
	// hlFrom is the first line changed that the highlighter has not looked at yet: an edit takes
	// the buffer's change mark for the layout and leaves it here (takeHighlightChanged).
	hlFrom        int
	hlText        hlText // what the highlighter made of each line (editor_highlight.go)
	sourceFactory func() highlight.Source
	source        highlight.Source
	// sourceFrom is the editor whose highlighting the source is (SetSourceFactory, SetHighlighter,
	// or given at show), at its sourceFromEpoch; nil for the buffer's own (BufferSourceFactory) or
	// none
	sourceFrom      *EditorCore
	sourceFromEpoch uint64
	jumpDoc         string // the document as the jump list knows it (SetJumpDoc, Buffer.SetName)
	// plainOn says the highlighter is the finds' own plain one, installed so a find's marks have a
	// walk to paint on; findPlain, the editors whose active find needs it (needPlain, dropPlain)
	plainOn   bool
	findPlain map[*EditorCore]bool
	// editors are the editors that show the buffer now; places, where each editor that has shown
	// it left its cursor when it switched away
	editors []*EditorCore
	places  map[*EditorCore]place
}

// place is an editor's cursor in a buffer it is not showing: restored by SetBuffer, moved by edits.
type place struct {
	at      txt.Pos
	desired int // the sticky column, -1 unset
	top     int // the first line the editor showed (EditorViewport.VisibleLines); 0 without one
}

// newBufferState is an empty document: one empty line, undo on, its edits logged.
func newBufferState() *bufferState {
	s := &bufferState{
		text:   txt.NewDoc(),
		hist:   editHistory{enabled: true},
		hlFrom: txt.NoChange,
		places: map[*EditorCore]place{},

		findPlain: map[*EditorCore]bool{},
	}
	s.text.Log.On = true // the marks and the other editors' cursors follow the line structure's changes
	s.text.UndoRec = &s.hist
	return s
}

// Buffer is an open document. A host keeps one per open file; an EditorCore shows one at a time
// (SetBuffer), and a core with no widget edits one no editor shows by the same code a user's keys
// run.
type Buffer struct{ s *bufferState }

// newBuffer is an empty document and its handle.
func newBuffer() *Buffer {
	b := &Buffer{s: newBufferState()}
	b.s.handle = b
	return b
}

// BufferOption configures a Buffer under construction.
type BufferOption func(*Buffer)

// NewBuffer is an empty document, or as its options make it.
func NewBuffer(opts ...BufferOption) *Buffer {
	b := newBuffer()
	for _, o := range opts {
		if o != nil {
			o(b)
		}
	}
	return b
}

// BufferText seeds the buffer's text, normalizing newlines: unmodified, with no undo history.
func BufferText(text string) BufferOption {
	return func(b *Buffer) {
		cur := txt.Buffer{Doc: b.s.text}
		cur.SetValue(text)
		b.s.text.Log.Take() // a document's first text is no edit for anything to follow
	}
}

// BufferSourceFactory makes the buffer's highlighting source, as CoreSourceFactory does an editor's.
func BufferSourceFactory(factory func() highlight.Source) BufferOption {
	return func(b *Buffer) {
		b.s.sourceFactory = factory
		source := highlight.Source{}
		if factory != nil {
			source = factory()
		}
		b.s.hlText.setSource(source)
		b.s.source = source
		hostSource(b.s)
	}
}

// BufferName names the buffer as the jump list knows it (Buffer.SetName).
func BufferName(doc string) BufferOption { return func(b *Buffer) { b.s.jumpDoc = doc } }

// Value returns the text, lines joined with newlines.
func (b *Buffer) Value() string { return strings.Join(b.s.text.Lines, "\n") }

// Modified reports whether the text differs from the saved revision (MarkSaved).
func (b *Buffer) Modified() bool { return b.s.rev != b.s.savedRev }

// MarkSaved records the current text as saved.
func (b *Buffer) MarkSaved() { b.s.savedRev = b.s.rev }

// Revision is the text's revision: a new value at every edit, an undo back to a revision its own
// again. Revisions are a buffer's own; two buffers may share a value.
func (b *Buffer) Revision() uint64 { return b.s.rev }

// Changes counts the text's changes: one more at every edit, every undo and redo, and every
// SetValue, so it never goes back, as Revision does on an undo. A reader told of the text at one
// count, a language server's document version say, has it still while the count is the same, and a
// greater count is always the later text. The text a buffer is made with (BufferText, or
// CoreInitialText in an editor's own) is no change; CoreInitialText in a buffer given to the editor
// (CoreBuffer) is one, since others may have read what it replaces.
func (b *Buffer) Changes() uint64 { return b.s.changeCount }

// SetName names the buffer as the jump list knows it: what an editor showing it records in each
// jump (JumpPos.Doc), and what a jump to another document asks the host to show.
func (b *Buffer) SetName(doc string) { b.s.jumpDoc = doc }

// Shown reports whether an editor shows the buffer now.
func (b *Buffer) Shown() bool { return len(b.s.editors) > 0 }

// --- following an edit -------------------------------------------------------------

// followPos moves p with one change to the line structure. gone reports that p's line was removed
// (or the document replaced): a mark is then erased, and a cursor moves instead (followCursorPos).
func followPos(p *txt.Pos, e txt.LineEdit) (gone bool) {
	switch {
	case e.Reset:
		return true
	case e.Move:
		if p.Ln == e.From && (e.All || p.Col >= e.Cut) {
			p.Ln, p.Col = e.To, e.At+max(p.Col-e.Cut, 0)
		}
	case p.Ln >= e.Ln && p.Ln < e.Ln+e.Del:
		return true
	case p.Ln >= e.Ln+e.Del:
		p.Ln += e.Ins - e.Del
	}
	return false
}

// followCursorPos moves a cursor-like position with one change: as followPos, except that a cursor
// on a removed line goes to the start of the first line after the change (the line that took the
// removed lines' place), and a replaced document puts it at the start.
func followCursorPos(p *txt.Pos, e txt.LineEdit) {
	if !followPos(p, e) {
		return
	}
	if e.Reset {
		*p = txt.Pos{}
		return
	}
	p.Ln, p.Col = e.Ln+e.Ins, 0 // clamped into the text by whoever shows it next
}

// followEditor moves another editor's cursor, its Visual anchor and its first shown line with a
// change it did not make.
func followEditor(o *EditorCore, e txt.LineEdit) {
	at := txt.Pos{Ln: o.buf.Ln, Col: o.buf.Col}
	followCursorPos(&at, e)
	o.buf.Ln, o.buf.Col = at.Ln, at.Col
	if o.buf.Anchor != nil {
		followCursorPos(o.buf.Anchor, e)
	}
	followCursorPos(&o.vAnchor, e)
	if v, ok := o.layout.(EditorViewport); ok {
		first, _ := v.VisibleLines()
		top := txt.Pos{Ln: first}
		followCursorPos(&top, e)
		if top.Ln != first {
			moveTop(v, first, top.Ln, true) // the same text stays at the top of the view
		}
	}
}

// moveTop makes line to the first shown in place of line first, keeping how far the view is scrolled into it, or from
// its start. ScrollLines goes by what the view scrolls by, which in the Rendered view is rows, and a line may have
// several.
func moveTop(v EditorViewport, first, to int, keepIn bool) {
	l, ok := v.(*cellLayout)
	if !ok {
		v.ScrollLines(to - first)
		return
	}
	m := l.ed.rowMap()
	if m.r == nil {
		v.ScrollLines(to - first)
		return
	}
	in := 0
	if keepIn {
		in = l.topIn
	}
	to = max(0, min(to, len(m.lines)-1))
	l.top, l.topIn = m.r.atRow(max(0, min(m.r.topRow(to)+in, len(m.r.rows)-l.h)))
	l.ed.topMoved()
	l.ed.MarkDirty()
}

// followPlace moves an editor's place in a buffer it is not showing.
func followPlace(p place, e txt.LineEdit) place {
	followCursorPos(&p.at, e)
	top := txt.Pos{Ln: p.top}
	followCursorPos(&top, e)
	p.top = top.Ln
	return p
}

// --- the finds' plain highlighter ----------------------------------------------------

// needPlain records that c's active find marks the buffer's lines. A find paints on the highlight
// walk, so a buffer with no highlighter gets the finds' plain one (it styles nothing); one with a
// host's highlighter needs nothing.
func needPlain(s *bufferState, c *EditorCore) {
	if s.hlText.hl != nil && !s.plainOn {
		return
	}
	s.findPlain[c] = true
	if !s.plainOn {
		s.hlText.setHighlighter(plainHighlighter)
		s.plainOn = true
	}
}

// dropPlain records that c's find no longer needs the walk: the plain highlighter goes when no
// other editor's find needs it, and only while it is still the one installed.
func dropPlain(s *bufferState, c *EditorCore) {
	delete(s.findPlain, c)
	if s.plainOn && len(s.findPlain) == 0 {
		s.hlText.setHighlighter(nil)
		s.plainOn = false
	}
}

// hostSource records that the host installed the buffer's highlighting source: the finds' plain
// one is gone, and no find may take the host's away.
func hostSource(s *bufferState) {
	s.plainOn = false
	clear(s.findPlain)
}
