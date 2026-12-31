package vt

import (
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// drawn is s as somebody sees it who gets its snapshot.
func drawn(s *Screen) *Screen {
	c := New(s.rows, s.cols, WithScrollback(s.hist.max))
	c.Write(s.Snapshot())
	return c
}

// differ says how two screens differ, or "".
func differ(a, b *Screen) string {
	// pending is a row a cursor waits at the end of: a character was printed there to make it wait.
	row := func(what string, i int, x, y line, last, pending bool) string {
		if !reflect.DeepEqual(x.cells, y.cells) {
			for j := range x.cells {
				narrow := x.cells[j] // one left narrow by a change of size loses its selector
				if narrow.Width == 1 && strings.HasSuffix(narrow.Content, "\ufe0f") && y.cells[j].Content+"\ufe0f" == narrow.Content {
					narrow.Content = y.cells[j].Content
				}
				if pending && j == len(x.cells)-1 && narrow.Content == "" && y.cells[j].Content == " " {
					narrow.Content = " " // under a cursor whose wrap is pending, an erased cell is a space
				}
				if narrow != y.cells[j] {
					return fmt.Sprintf("%s %d, column %d: %+v, %+v", what, i, j, x.cells[j], y.cells[j])
				}
			}
		}
		if !last && (x.wrapped != y.wrapped || x.wrapped && x.pad != y.pad && !pending && x.cells[len(x.cells)-1] == blank(x.cells[len(x.cells)-1].BG)) {
			return fmt.Sprintf("%s %d: wrapped %v %v, pad %v %v", what, i, x.wrapped, y.wrapped, x.pad, y.pad)
		}
		return ""
	}
	if a.hist.len() != b.hist.len() {
		return fmt.Sprintf("scrollback of %d, %d", a.hist.len(), b.hist.len())
	}
	for i := range a.hist.len() {
		if d := row("scrollback", i, a.hist.at(i), b.hist.at(i), false, false); d != "" {
			return d
		}
	}
	bufs := map[string][2]*buffer{"row": {&a.pri, &b.pri}}
	if a.buf == &a.alt {
		bufs["alternate row"] = [2]*buffer{&a.alt, &b.alt}
	}
	for what, p := range bufs {
		for i := range p[0].lines {
			// Nothing can be told of the last row's continuing: there is no row after it.
			if d := row(what, i, p[0].lines[i], p[1].lines[i], i == a.rows-1, p[0] == a.buf && a.cur.wrapNext && i == a.cur.row || p[0].hasSaved && p[0].saved.wrapNext && i == min(p[0].saved.row, a.rows-1)); d != "" {
				return d
			}
		}
		if p[0].hasSaved != p[1].hasSaved || p[0].hasSaved && p[0].saved != p[1].saved {
			return fmt.Sprintf("%s: saved %+v, %+v", what, p[0].saved, p[1].saved)
		}
		if fmt.Sprint(p[0].kbd) != fmt.Sprint(p[1].kbd) {
			return fmt.Sprintf("%s: keyboard %v, %v", what, p[0].kbd, p[1].kbd)
		}
	}
	x, y := a.modes, b.modes
	x.Origin, y.Origin = a.cur.origin, b.cur.origin // DECRC brings back the cursor's, and leaves the mode's
	switch {
	case x != y:
		return fmt.Sprintf("modes %+v, %+v", x, y)
	case a.cur != b.cur:
		return fmt.Sprintf("cursor %+v, %+v", a.cur, b.cur)
	case a.top != b.top || a.bot != b.bot:
		return fmt.Sprintf("region %d-%d, %d-%d", a.top, a.bot, b.top, b.bot)
	case a.title != b.title || a.shape != b.shape:
		return fmt.Sprintf("title %q %q, shape %v %v", a.title, b.title, a.shape, b.shape)
	case !reflect.DeepEqual(a.tabs, b.tabs):
		return fmt.Sprintf("tabs %v, %v", a.tabs, b.tabs)
	case a.last.ok != b.last.ok || a.last.ok && a.last != b.last || a.last.ok && a.lastGraphic != b.lastGraphic:
		return fmt.Sprintf("last %+v %q, %+v %q", a.last, a.lastGraphic, b.last, b.lastGraphic)
	case !b.Settled():
		return "the snapshot ends in the middle of a sequence"
	}
	return ""
}

// TestSnapshotOfRecordedPrograms: at every whole step of a real program's output, what
// is drawn from the snapshot is the screen, and stays so through all that follows.
func TestSnapshotOfRecordedPrograms(t *testing.T) {
	bins, _ := filepath.Glob(filepath.Join("testdata", "transcripts", "*.0.bin"))
	if len(bins) == 0 {
		t.Fatal("no transcripts recorded")
	}
	for _, first := range bins {
		name := strings.TrimSuffix(filepath.Base(first), ".0.bin")
		t.Run(name, func(t *testing.T) {
			var in []byte
			for i := 0; ; i++ {
				b, err := os.ReadFile(filepath.Join("testdata", "transcripts", fmt.Sprintf("%s.%d.bin", name, i)))
				if err != nil {
					break
				}
				in = append(in, b...)
			}
			s, taken := New(recRows, recCols), 0
			step := max(len(in)/60, 1)
			for i, b := range in {
				s.Write([]byte{b})
				if i%step != 0 && i != len(in)-1 || !s.Settled() {
					continue
				}
				taken++
				c := drawn(s)
				if d := differ(s, c); d != "" {
					t.Fatalf("after byte %d: %s", i, d)
				}
				end := New(recRows, recCols)
				end.Write(in)
				c.Write(in[i+1:])
				if d := differ(end, c); d != "" {
					t.Fatalf("taken after byte %d, at the end: %s", i, d)
				}
			}
			if taken < 10 {
				t.Errorf("only %d were taken", taken)
			}
		})
	}
}

// program writes n random pieces of what programs write: text with wide and joined
// characters, colours, moves, erasing, regions, modes and both screens.
func program(r *rand.Rand, n, rows, cols int) string {
	var b strings.Builder
	num := func(most int) int { return 1 + r.Intn(most) }
	text := []string{"a", "word ", "日本", "é", "e\u0301", "👩‍💻", "🇰🇷", "🇰", "\u2764\ufe0f", "x\u0308", "한", "l", "q", "~", "#"}
	for range n {
		switch r.Intn(34) {
		case 0, 1, 2, 3, 4, 5, 6, 7:
			for range num(cols) {
				b.WriteString(text[r.Intn(len(text))])
			}
		case 8, 9, 10:
			b.WriteString("\r\n")
		case 11:
			b.WriteString([]string{"\n", "\r", "\b", "\t", "\x0e", "\x0f"}[r.Intn(6)])
		case 12, 13:
			fmt.Fprintf(&b, "\x1b[%d;%dH", num(rows), num(cols))
		case 14:
			fmt.Fprintf(&b, "\x1b[%d%c", num(5), "ABCDEFGd`"[r.Intn(9)])
		case 15, 16:
			b.WriteString([]string{"\x1b[31m", "\x1b[1;44m", "\x1b[38;5;99m", "\x1b[48;2;1;2;3m", "\x1b[7;4;97;101m", "\x1b[0m", "\x1b[2;3;5;8;9m", "\x1b[39;49m"}[r.Intn(8)])
		case 17:
			fmt.Fprintf(&b, "\x1b[%dJ", r.Intn(4))
		case 18, 19:
			fmt.Fprintf(&b, "\x1b[%dK", r.Intn(3))
		case 20:
			fmt.Fprintf(&b, "\x1b[%d%c", num(4), "@PXLMSTb"[r.Intn(8)])
		case 21:
			fmt.Fprintf(&b, "\x1b[%d;%dr", num(rows), num(rows))
		case 22:
			b.WriteString([]string{"\x1b7", "\x1b8", "\x1bM", "\x1bD", "\x1bE", "\x1bH", "\x1b[3g", "\x1b[g"}[r.Intn(8)])
		case 23:
			b.WriteString([]string{"\x1b(0", "\x1b(B", "\x1b)0", "\x1b)A"}[r.Intn(4)])
		case 24, 25:
			fmt.Fprintf(&b, "\x1b[?%d%c", []int{1, 6, 7, 9, 12, 25, 66, 1000, 1002, 1003, 1004, 1006, 2004, 2026}[r.Intn(14)], "hl"[r.Intn(2)])
		case 26:
			fmt.Fprintf(&b, "\x1b[?%d%c", []int{47, 1047, 1048, 1049}[r.Intn(4)], "hl"[r.Intn(2)])
		case 27:
			fmt.Fprintf(&b, "\x1b[%d%c", []int{4, 20}[r.Intn(2)], "hl"[r.Intn(2)])
		case 28:
			fmt.Fprintf(&b, "\x1b[%d q", r.Intn(7))
		case 29:
			b.WriteString([]string{"\x1b[>1u", "\x1b[<u", "\x1b[=1;1u", "\x1b[>0u"}[r.Intn(4)])
		case 30:
			fmt.Fprintf(&b, "\x1b]2;title %d; 日\x07", r.Intn(9))
		case 31:
			b.WriteString([]string{"\x1b=", "\x1b>", "\x1b#8", "\x1b[!p"}[r.Intn(4)])
		default:
			b.WriteString("plain text that goes on ")
		}
	}
	return b.String()
}

// TestSnapshotOfAnything: the same for made-up programs, on small screens, where edges
// are met often, and through changes of size.
func TestSnapshotOfAnything(t *testing.T) {
	seeds := 6000
	if testing.Short() {
		seeds = 600
	}
	for seed := range seeds {
		r := rand.New(rand.NewSource(int64(seed)))
		rows, cols := 2+r.Intn(8), 2+r.Intn(14)
		s := New(rows, cols, WithScrollback([]int{0, 3, 50}[r.Intn(3)]))
		before := program(r, 5+r.Intn(60), rows, cols)
		s.Write([]byte(before))
		if r.Intn(3) == 0 {
			rows, cols = 2+r.Intn(8), 2+r.Intn(14)
			s.Resize(rows, cols)
			more := program(r, r.Intn(10), rows, cols)
			s.Write([]byte(more))
			before += " [size] " + more
		}
		if !s.modes.Autowrap {
			s.cur.wrapNext = false // a change of size can leave a wrap pending with autowrap off, which no program can
		}
		if s.cur.origin && (s.cur.row < s.top || s.cur.row > s.bot) {
			continue // DECRC brought it back outside a region that changed since: no move leads there
		}
		c := drawn(s)
		if d := differ(s, c); d != "" {
			t.Fatalf("seed %d, %dx%d: %s\nwritten %q\nsnapshot %q", seed, rows, cols, d, before, s.Snapshot())
		}
		// A column left blank is only told as such while it is (differ): the rest of pad is of no use.
		for i := range s.pri.lines {
			c.pri.lines[i].pad, c.alt.lines[i].pad = s.pri.lines[i].pad, s.alt.lines[i].pad
		}
		if at := &s.buf.lines[s.cur.row].cells[cols-1]; s.cur.wrapNext && *at == blank(at.BG) {
			at.Content = " " // the space under a waiting cursor (differ)
		}
		if !s.last.ok {
			s.lastGraphic = "" // a change of size forgets where it stands, and REP alone still knows it
		}
		// What it leaves out: that the last row once continued in one that is gone.
		for _, b := range []*buffer{&s.pri, &s.alt} {
			b.lines[rows-1].wrapped, b.lines[rows-1].pad = false, false
		}
		// And the alternate screen as it was left, while the primary is shown.
		if s.buf == &s.pri {
			s.alt = buffer{lines: s.blankLines(rows, styleNone)}
		}
		after := []string{"", "\u0301", "\u200d💻", "🇷", "\ufe0f", "\x1b[3b"}[r.Intn(6)] + program(r, 30, rows, cols)
		s.Write([]byte(after))
		c.Write([]byte(after))
		if d := differ(s, c); d != "" {
			t.Fatalf("seed %d, %dx%d, after more: %s\nbefore %q\nafter %q", seed, rows, cols, d, before, after)
		}
	}
}

// TestSettled: not in the middle of a sequence or of a character.
func TestSettled(t *testing.T) {
	s := New(2, 10)
	for _, c := range []struct {
		in   string
		want bool
	}{{"a", true}, {"\x1b", false}, {"[3", false}, {"1m", true}, {"\xe6\x97", false}, {"\xa5", true}, {"\x1b]2;t", false}, {"\x07", true}} {
		s.Write([]byte(c.in))
		if s.Settled() != c.want {
			t.Errorf("after %q: %v", c.in, !c.want)
		}
	}
}

// BenchmarkSnapshot is a full scrollback of coloured text on a large screen: taken, and drawn.
func BenchmarkSnapshot(b *testing.B) {
	s := New(50, 200)
	for i := range DefaultScrollback + 50 {
		fmt.Fprintf(s, "\r\n\x1b[3%dm%6d\x1b[0m the quick brown fox \x1b[1mjumps\x1b[0m over the lazy dog, %d times over and over again", i%8, i, i*i)
	}
	b.Run("taken", func(b *testing.B) {
		for b.Loop() {
			b.SetBytes(int64(len(s.Snapshot())))
		}
	})
	snap := s.Snapshot()
	b.Run("drawn", func(b *testing.B) {
		b.SetBytes(int64(len(snap)))
		for b.Loop() {
			New(50, 200).Write(snap)
		}
	})
}

// TestSnapshotInTheMiddleOfACharacter: what comes next joins what was printed last, at
// every place in clusters of several code points, in insert mode, at the right edge and
// under a colour; and REP repeats it.
func TestSnapshotInTheMiddleOfACharacter(t *testing.T) {
	for _, set := range []string{"", "\x1b[4h", "\x1b[?7l", "\x1b[1;31;44m", "\x1b[2;4r\x1b[?6h\x1b[2;3H", "\x1b[?1049h"} {
		for _, line := range []string{"e\u0301x\u0308\u0323", "👩‍💻👩‍👩‍👧", "🇰🇷🇰🇷", "한❤\ufe0f한", "ab\x1b[3b", "\x1b(0qx\x1b[2b"} {
			for _, col := range []int{1, 5, 6, 7, 8} {
				in := []rune("tail here\r" + set + fmt.Sprintf("\x1b[%dG", col) + line)
				for i := range in {
					whole, s := New(5, 8), New(5, 8)
					whole.Write([]byte(string(in)))
					s.Write([]byte(string(in[:i])))
					if !s.Settled() {
						continue
					}
					c := drawn(s)
					if d := differ(s, c); d != "" {
						t.Fatalf("%q at %d: %s", string(in), i, d)
					}
					c.Write([]byte(string(in[i:])))
					if d := differ(whole, c); d != "" {
						t.Fatalf("%q cut at %d: %s", string(in), i, d)
					}
				}
			}
		}
	}
}
