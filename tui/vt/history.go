package vt

import (
	"encoding/binary"

	"github.com/yongjohnlee80/golib/tui/style"
)

// history is the scrollback: a ring of at most max lines, each packed (pack), since a
// cell held whole takes some fifty bytes and most lines are never looked at again.
type history struct {
	lines   []packed
	start   int
	n       int
	max     int
	dropped int // lines that have left the top, ever

	// shown are lines unpacked lately, by their number since the screen was made: a
	// reader draws the same ones frame after frame.
	shown map[int]line
}

// shownMax is how many unpacked lines are kept: a tall screen's, twice.
const shownMax = 256

// packed is a line as pack writes it.
type packed struct {
	cells        []byte
	wrapped, pad bool
}

func (h *history) len() int { return h.n }

// at is line i, oldest first. Its cells are shared with every other caller.
func (h *history) at(i int) line {
	no := h.dropped + i
	if l, ok := h.shown[no]; ok {
		return l
	}
	l := h.lines[(h.start+i)%len(h.lines)].line()
	if h.shown == nil || len(h.shown) >= shownMax {
		h.shown = make(map[int]line, shownMax)
	}
	h.shown[no] = l
	return l
}

// wrapped is whether line i continues in the next one.
func (h *history) wrapped(i int) bool { return h.lines[(h.start+i)%len(h.lines)].wrapped }

// push takes l as the newest line. It keeps nothing of l's cells.
func (h *history) push(l line) {
	if h.max == 0 {
		return
	}
	p := pack(l)
	if len(h.lines) < h.max && h.start == 0 && h.n == len(h.lines) {
		h.lines = append(h.lines, p) // grow until the cap, then the ring overwrites the oldest
		h.n++
		return
	}
	if h.n < len(h.lines) {
		h.lines[(h.start+h.n)%len(h.lines)] = p
		h.n++
		return
	}
	h.lines[h.start] = p
	h.start = (h.start + 1) % len(h.lines)
	h.dropped++
}

// all returns the scrollback oldest first, unpacked, the caller's own.
func (h *history) all() []line {
	out := make([]line, h.n)
	for i := range out {
		out[i] = h.lines[(h.start+i)%len(h.lines)].line()
	}
	return out
}

// set replaces the scrollback with ls, keeping the newest max.
func (h *history) set(ls []line) {
	if len(ls) > h.max {
		h.dropped += len(ls) - h.max
		ls = ls[len(ls)-h.max:]
	}
	h.lines = make([]packed, len(ls))
	for i, l := range ls {
		h.lines[i] = pack(l)
	}
	h.start, h.n, h.shown = 0, len(ls), nil
}

func (h *history) clear() {
	h.dropped += h.n
	h.lines, h.start, h.n, h.shown = nil, 0, 0, nil
}

// What a packed line is made of: looks and cells in their order. A byte of 0x20 to
// 0x7E is a cell that shows that character; the others are these.
const (
	packBlanks  = 0x00 // and how many: blank cells of width 1
	packTail    = 0x01 // a wide cluster's second cell
	packCluster = 0x02 // width, length, bytes: any other content
	packLook    = 0x03 // attributes, foreground, background: the look from here on
)

// pack writes a line's cells down. The first look is the default one.
func pack(l line) packed {
	var room [512]byte
	b := room[:0]
	look := Cell{}
	for i := 0; i < len(l.cells); i++ {
		c := &l.cells[i] // some fifty bytes: read where it is, line after line
		if c.Attr != look.Attr || c.FG != look.FG || c.BG != look.BG {
			look = Cell{Attr: c.Attr, FG: c.FG, BG: c.BG}
			b = append(b, packLook)
			b = binary.AppendUvarint(b, uint64(c.Attr))
			b = packColor(packColor(b, c.FG), c.BG)
		}
		switch {
		case c.Content == "" && c.Width == 1:
			n := 1
			for ; i+n < len(l.cells); n++ {
				if d := &l.cells[i+n]; d.Content != "" || d.Width != 1 || d.Attr != c.Attr || d.BG != c.BG || d.FG != c.FG {
					break
				}
			}
			b = binary.AppendUvarint(append(b, packBlanks), uint64(n))
			i += n - 1
		case c.Content == "" && c.Width == 0:
			b = append(b, packTail)
		case len(c.Content) == 1 && c.Width == 1 && c.Content[0] >= 0x20 && c.Content[0] < 0x7F:
			b = append(b, c.Content[0])
		default:
			b = binary.AppendUvarint(append(b, packCluster, c.Width), uint64(len(c.Content)))
			b = append(b, c.Content...)
		}
	}
	return packed{cells: append(make([]byte, 0, len(b)), b...), wrapped: l.wrapped, pad: l.pad}
}

// line reads a packed line back.
func (p packed) line() line {
	n := 0
	p.each(func(_ Cell, k int) { n += k })
	cells := make([]Cell, 0, n)
	p.each(func(c Cell, k int) {
		for range k {
			cells = append(cells, c)
		}
	})
	return line{cells: cells, wrapped: p.wrapped, pad: p.pad}
}

// each calls f with every cell, or with a run of k equal ones.
func (p packed) each(f func(c Cell, k int)) {
	b, look := p.cells, Cell{}
	number := func() int {
		v, n := binary.Uvarint(b)
		b = b[n:]
		return int(v)
	}
	for len(b) > 0 {
		kind := b[0]
		b = b[1:]
		c := look
		switch kind {
		case packBlanks:
			c.Width = 1
			f(c, number())
		case packTail:
			f(c, 1)
		case packCluster:
			c.Width = b[0]
			b = b[1:]
			n := number()
			c.Content = string(b[:n])
			b = b[n:]
			f(c, 1)
		case packLook:
			look.Attr = Attr(number())
			look.FG, b = unpackColor(b)
			look.BG, b = unpackColor(b)
		default:
			c.Content, c.Width = text(rune(kind)), 1
			f(c, 1)
		}
	}
}

// packColor adds a colour a program can set: the default, one of 16, one of 256, or RGB.
func packColor(b []byte, c style.Color) []byte {
	if n, ok := c.ANSIIndex(); ok {
		return append(b, 1, byte(n))
	}
	if n, ok := c.ANSI256Index(); ok {
		return append(b, 2, byte(n))
	}
	if r, g, bl, ok := c.RGBValues(); ok {
		return append(b, 3, r, g, bl)
	}
	return append(b, 0)
}

func unpackColor(b []byte) (style.Color, []byte) {
	switch b[0] {
	case 1:
		return style.ANSI(int(b[1])), b[2:]
	case 2:
		return style.ANSI256(int(b[1])), b[2:]
	case 3:
		return style.RGB(b[1], b[2], b[3]), b[4:]
	}
	return style.Color{}, b[1:]
}
