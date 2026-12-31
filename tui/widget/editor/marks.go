package editor

import (
	"cmp"
	"maps"
	"slices"
	"sort"

	txt "github.com/yongjohnlee80/golib/tui/widget/internal/text"
)

// MARKS — what features know of places in a buffer: a sign beside a line, a range of the text, a note
// after a line's end.
//
// They are the buffer's, by owner, so every editor that shows it draws them. An owner sets its marks
// whole, for the text at one count of Buffer.Changes. Until it sets them again they follow each edit by
// the exact place the edit was made (txt.Change), and an undo change by change. A role names a look: an
// editor draws the roles its host gave it (SetMarkRoles), and no other.
//
// Vim's marks (a–z, ') are another thing: a user's, of lines, and followed by the line log.

// Place is a place in a text: a line, and a byte offset in it.
type Place struct{ Line, Byte int }

// Sign is a mark beside a line: Text, of two cells at most (it is cut there), in the sign column.
type Sign struct {
	Line       int
	Text, Role string
}

// Range is a marked stretch of text, [From, To). An empty one marks the cluster at From, or at a line's
// end the end itself, wherever it comes to be as one types on.
type Range struct {
	From, To Place
	Role     string
}

// Note is text shown after a line's end, which is no part of the text: no cursor, copy or find sees it.
type Note struct {
	Line       int
	Text, Role string // Text to its first line break
}

// Marks is what one owner marks in a buffer.
type Marks struct {
	Signs  []Sign
	Ranges []Range
	Notes  []Note
}

// SetMarks replaces owner's marks, whole; the zero Marks clears them. It reports false, and changes
// nothing, when at is not Changes() now: the marks were worked out for a text that has moved on. A place
// outside the text is cut to it. The text, its revision and its undo are as they were.
func (b *Buffer) SetMarks(owner string, at uint64, m Marks) bool {
	s := b.s
	if at != s.changeCount {
		return false
	}
	had := s.hostMarks.owners[owner] != nil
	s.hostMarks.set(owner, s.text.Lines, m)
	if had || s.hostMarks.owners[owner] != nil {
		marksChanged(s)
	}
	return true
}

// ClearMarks drops every owner's marks.
func (b *Buffer) ClearMarks() {
	if len(b.s.hostMarks.owners) > 0 {
		b.s.hostMarks.owners = nil
		marksChanged(b.s)
	}
}

// MarksAt is what is marked on line: by owner, each owner's in the text's order. A range that goes over
// the line is among them. An editor's own MarksAt has them by its roles' rank.
func (b *Buffer) MarksAt(line int) Marks {
	var m Marks
	b.s.hostMarks.on(line, func(k markKind, o *ownerMarks, i int) {
		switch k {
		case signKind:
			m.Signs = append(m.Signs, Sign(o.signs[i]))
		case noteKind:
			m.Notes = append(m.Notes, Note(o.notes[i]))
		case endKind:
			end := Place{line, len(b.s.text.Lines[line])}
			m.Ranges = append(m.Ranges, Range{end, end, o.ends[i].Role})
		case rangeKind:
			r := o.ranges[i]
			to := r.to
			if r.point {
				to = r.from
			}
			m.Ranges = append(m.Ranges, Range{Place(r.from), Place(to), r.role})
		}
	})
	return m
}

// marksChanged has the buffer's edits told to its marks, while it has any, and its editors paint again.
func marksChanged(s *bufferState) {
	s.text.Changed, s.text.Renewed = nil, nil
	if len(s.hostMarks.owners) > 0 {
		s.text.Changed = s.hostMarks.moved
		s.text.Renewed = func() { s.hostMarks.owners = nil }
	}
	for _, c := range s.editors {
		c.markDirty()
	}
}

// lineMark is a mark of a whole line: a sign, a note, or a point at the line's end (whose Text is unused).
type lineMark struct {
	Line       int
	Text, Role string
}

// rangeMark is a range as it is kept: its edges are bytes, wherever edits put them, and only drawing
// widens them to whole clusters. A point is the bytes of its cluster.
type rangeMark struct {
	from, to txt.Place
	role     string
	point    bool
}

// ownerMarks is one owner's marks, each list in the text's order. An edit keeps the order: places move
// without passing one another.
type ownerMarks struct {
	signs, notes, ends []lineMark
	ranges             []rangeMark
	// reach[i] is the last line any of ranges[:i+1] is on, so the ranges over a line are found from the
	// last that starts by it, back to where none reaches it. nil when they have come to other lines since.
	reach []int
}

// markStore is a buffer's marks, by owner; an owner with none has no entry.
type markStore struct{ owners map[string]*ownerMarks }

func (s *markStore) set(owner string, lines []string, m Marks) {
	o := &ownerMarks{}
	last := len(lines) - 1
	line := func(ln int) int { return min(max(ln, 0), last) }
	in := func(p Place) txt.Place {
		switch {
		case p.Line < 0:
			return txt.Place{}
		case p.Line > last:
			return txt.Place{Line: last, Byte: len(lines[last])}
		}
		return txt.Place{Line: p.Line, Byte: min(max(p.Byte, 0), len(lines[p.Line]))}
	}
	for _, g := range m.Signs {
		g.Line = line(g.Line)
		o.signs = append(o.signs, lineMark(g))
	}
	for _, n := range m.Notes {
		n.Line = line(n.Line)
		o.notes = append(o.notes, lineMark(n))
	}
	for _, r := range m.Ranges {
		k := rangeMark{from: in(r.From), to: in(r.To), role: r.Role}
		if !k.from.Less(k.to) {
			if k.from.Byte == len(lines[k.from.Line]) {
				o.ends = append(o.ends, lineMark{Line: k.from.Line, Role: r.Role})
				continue
			}
			k.point, k.to = true, k.from
			k.from.Byte, k.to.Byte = clusterAt(lines[k.from.Line], k.from.Byte)
		}
		o.ranges = append(o.ranges, k)
	}
	for _, l := range [][]lineMark{o.signs, o.notes, o.ends} {
		slices.SortStableFunc(l, func(a, b lineMark) int { return cmp.Compare(a.Line, b.Line) })
	}
	slices.SortStableFunc(o.ranges, func(a, b rangeMark) int {
		return cmp.Or(cmp.Compare(a.from.Line, b.from.Line), cmp.Compare(a.from.Byte, b.from.Byte))
	})
	if len(o.signs)+len(o.notes)+len(o.ends)+len(o.ranges) == 0 {
		delete(s.owners, owner)
		return
	}
	if s.owners == nil {
		s.owners = map[string]*ownerMarks{}
	}
	s.owners[owner] = o
}

// clusterAt is the bytes of the cluster of line that byte at is in.
func clusterAt(line string, at int) (from, to int) {
	for _, cl := range txt.Clusters(line) {
		if to = from + len(cl); at < to {
			return from, to
		}
		from = to
	}
	return from, from
}

// moved has every mark follow one change to the text. One within a line, as a letter typed is, moves
// nothing but the ranges on it.
func (s *markStore) moved(c txt.Change) {
	inLine := c.From.Line == c.To.Line && c.From.Line == c.End.Line
	for _, o := range s.owners {
		if !inLine {
			o.signs, o.notes, o.ends = movedLines(o.signs, c), movedLines(o.notes, c), movedLines(o.ends, c)
		}
		first := sort.Search(len(o.ranges), func(i int) bool { return !o.ranges[i].from.Less(c.From) })
		kept := o.ranges[:0]
		for i, r := range o.ranges {
			if i < first && !c.From.Less(r.to) || inLine && r.from.Line > c.From.Line {
				kept = append(kept, r) // all of it before the change, or on lines after it
				continue
			}
			if r.from, r.to = movedFrom(r.from, c), movedTo(r.to, c); r.from.Less(r.to) {
				kept = append(kept, r)
			}
		}
		if !inLine || len(kept) < len(o.ranges) {
			o.reach = nil
		}
		clear(o.ranges[len(kept):])
		o.ranges = kept
	}
}

// shifted is where the text at p, not before the change's end, is after it.
func shifted(p txt.Place, c txt.Change) txt.Place {
	if p.Line == c.To.Line {
		return txt.Place{Line: c.End.Line, Byte: c.End.Byte + p.Byte - c.To.Byte}
	}
	p.Line += c.End.Line - c.To.Line
	return p
}

// movedFrom and movedTo are a range's edges after c. What was put in at an edge, or in place of one, is
// not in the range; what was put in between them is.
func movedFrom(p txt.Place, c txt.Change) txt.Place {
	switch {
	case p.Less(c.From):
		return p
	case p.Less(c.To):
		return c.End
	}
	return shifted(p, c)
}

func movedTo(p txt.Place, c txt.Change) txt.Place {
	switch {
	case !c.From.Less(p):
		return p
	case !c.To.Less(p):
		return c.From
	}
	return shifted(p, c)
}

// movedLines has marks of whole lines follow c.
func movedLines(ms []lineMark, c txt.Change) []lineMark {
	i := sort.Search(len(ms), func(i int) bool { return ms[i].Line >= c.From.Line })
	kept := ms[:i]
	for ; i < len(ms); i++ {
		if ln, ok := movedLine(ms[i].Line, c); ok {
			ms[i].Line = ln
			kept = append(kept, ms[i])
		}
	}
	clear(ms[len(kept):])
	return kept
}

// movedLine is where a mark of line ln goes: with the text at the line's start. ok is false when the line
// went whole, its break with it. A line whose text alone went is still there, empty.
func movedLine(ln int, c txt.Change) (to int, ok bool) {
	switch {
	case ln < c.From.Line || ln == c.From.Line && (c.From.Byte > 0 || c.Below):
		return ln, true // the change is further on in the line, or below it
	case ln < c.To.Line || c.Below:
		return 0, false
	}
	return ln + c.End.Line - c.To.Line, true
}

type markKind int

const (
	signKind markKind = iota
	rangeKind
	endKind
	noteKind
)

// on calls fn with each mark on line ln, by owner's name, each owner's in the text's order.
func (s *markStore) on(ln int, fn func(k markKind, o *ownerMarks, i int)) {
	for _, name := range slices.Sorted(maps.Keys(s.owners)) {
		o := s.owners[name]
		lines := func(k markKind, ms []lineMark) {
			for i := sort.Search(len(ms), func(i int) bool { return ms[i].Line >= ln }); i < len(ms) && ms[i].Line == ln; i++ {
				fn(k, o, i)
			}
		}
		lines(signKind, o.signs)
		if o.reach == nil {
			o.reach = make([]int, len(o.ranges))
			for i, r := range o.ranges {
				o.reach[i] = r.to.Line
				if i > 0 {
					o.reach[i] = max(o.reach[i], o.reach[i-1])
				}
			}
		}
		end := sort.Search(len(o.ranges), func(i int) bool { return o.ranges[i].from.Line > ln })
		first := end
		for first > 0 && o.reach[first-1] >= ln {
			first--
		}
		for i := first; i < end; i++ {
			// one that ends at the line's start has nothing on it
			if to := o.ranges[i].to; to.Line > ln || to.Line == ln && to.Byte > 0 {
				fn(rangeKind, o, i)
			}
		}
		lines(endKind, o.ends)
		lines(noteKind, o.notes)
	}
}
