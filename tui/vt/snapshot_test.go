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
			// Of one or two rows alone, nothing tells that the last continues.
			if d := row(what, i, p[0].lines[i], p[1].lines[i], i == a.rows-1 && (a.rows == 1 || a.rows == 2 && p[0] == &a.pri), p[0] == a.buf && a.cur.wrapNext && i == a.cur.row || p[0].hasSaved && p[0].saved.wrapNext && i == min(p[0].saved.row, a.rows-1)); d != "" {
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
	case string(a.p.Begun()) != string(b.p.Begun()):
		return fmt.Sprintf("in the middle of %.200q, %.200q", a.p.Begun(), b.p.Begun())
	}
	return ""
}

// TestSnapshotOfRecordedPrograms: at some sixty places of a real program's output, in the middle of sequences too, what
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
				if i%step != 0 && i != len(in)-1 {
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
		before, rest := program(r, 5+r.Intn(60), rows, cols), ""
		if r.Intn(2) == 0 { // cut anywhere, in the middle of a sequence or of a character too
			n := r.Intn(len(before))
			before, rest = before[:n], before[n:]
		}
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
		// What it leaves out: of one or two rows, that the last once continued in one that is gone.
		for _, b := range []*buffer{&s.pri, &s.alt} {
			if rows == 1 || rows == 2 && b == &s.pri {
				b.lines[rows-1].wrapped, b.lines[rows-1].pad = false, false
			}
		}
		// And the alternate screen as it was left, while the primary is shown.
		if s.buf == &s.pri {
			s.alt = buffer{lines: s.blankLines(rows, styleNone)}
		}
		after := rest + []string{"", "\u0301", "\u200d💻", "🇷", "\ufe0f", "\x1b[3b"}[r.Intn(6)] + program(r, 30, rows, cols)
		s.Write([]byte(after))
		c.Write([]byte(after))
		if d := differ(s, c); d != "" {
			t.Fatalf("seed %d, %dx%d, after more: %s\nbefore %q\nafter %q", seed, rows, cols, d, before, after)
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

// TestSnapshotAfterEveryByte: in every kind of sequence, in a character, in one that is
// abandoned, and in a string longer than is kept.
func TestSnapshotAfterEveryByte(t *testing.T) {
	in := "a\x1b[1;31mb한\x1b]2;a title 日\x07c\x1b]2;another\x1b\\e\u0301\x1b[?2004h\x1b(0q\x1bPdcs\x1b\\x\xc2\x9b32mz\x1b[4;5Hend\x18k\x1b[3\x1b[34mm\x1b[3\n2mn\x1b[\r7;\bmo" +
		"\x1b]2;" + strings.Repeat("long ", 3000) + "\x1b\\after\x1b[" + strings.Repeat("0", 9000) + "31mred\x1b[" + strings.Repeat("1;", 40) + "2mbold"
	whole := New(5, 20)
	whole.Write([]byte(in))
	for i := range len(in) {
		if i > 200 && i < len(in)-200 && i%997 != 0 {
			continue
		}
		s := New(5, 20)
		s.Write([]byte(in[:i]))
		c := drawn(s)
		if d := differ(s, c); d != "" {
			t.Fatalf("after %q: %s", in[max(i-20, 0):i], d)
		}
		c.Write([]byte(in[i:]))
		if d := differ(whole, c); d != "" {
			t.Fatalf("cut after %q: %s", in[max(i-20, 0):i], d)
		}
	}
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
