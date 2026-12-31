package vt

import (
	"fmt"
	"math/rand"
	"reflect"
	"runtime"
	"testing"
)

// TestAPackedLineIsTheLine: whatever a program can put on a screen, both flags, and
// lines of no blanks and of nothing else.
func TestAPackedLineIsTheLine(t *testing.T) {
	seen := 0
	for seed := range 3000 {
		r := rand.New(rand.NewSource(int64(seed)))
		rows, cols := 2+r.Intn(8), 1+r.Intn(200)
		s := New(rows, cols, WithScrollback(0))
		s.Write([]byte(program(r, 5+r.Intn(60), rows, cols)))
		for i, l := range append(s.pri.lines, s.alt.lines...) {
			if got := pack(l).line(); !reflect.DeepEqual(got, l) {
				t.Fatalf("seed %d, row %d\n got %+v\nwant %+v", seed, i, got, l)
			}
			seen++
		}
	}
	if seen == 0 {
		t.Fatal("no line was tried")
	}
}

// TestTheScrollbackIsALedger: against a plain slice, through growing, the ring, a
// change of size and clearing; each line read twice, in no order, as a reader that
// scrolls does.
func TestTheScrollbackIsALedger(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	for _, most := range []int{0, 1, 7, 300} {
		h, want, dropped := history{max: most}, []line(nil), 0
		for i := range 2000 {
			switch {
			case i%700 == 699:
				h.clear()
				dropped += len(want)
				want = nil
			case i%450 == 449:
				ls := append(h.all(), line{cells: []Cell{{Content: "new", Width: 3}}})
				for k := range ls { // a change of size breaks every line anew: nothing read before is of use
					ls[k].cells[0].Content = "re"
				}
				h.set(ls)
				want = append([]line(nil), ls...)
				if most == 0 {
					dropped += len(ls) // what a change of size leaves over counts as gone, kept or not
				}
			default:
				l := line{cells: []Cell{{Content: fmt.Sprint(i % 10), Width: 1}, blank(styleNone)}, wrapped: r.Intn(2) == 0, pad: r.Intn(2) == 0}
				h.push(l)
				want = append(want, line{cells: append([]Cell(nil), l.cells...), wrapped: l.wrapped, pad: l.pad})
				l.cells[0].Content = "changed since" // the row goes on being used
			}
			if over := len(want) - most; over > 0 {
				want = want[over:]
				if most > 0 {
					dropped += over
				}
			}
			if h.len() != len(want) || h.dropped != dropped {
				t.Fatalf("cap %d, step %d: %d lines, %d dropped; want %d, %d", most, i, h.len(), h.dropped, len(want), dropped)
			}
			for range 6 {
				if len(want) == 0 {
					break
				}
				k := r.Intn(len(want))
				if got := h.at(k); !reflect.DeepEqual(got, want[k]) || h.wrapped(k) != want[k].wrapped {
					t.Fatalf("cap %d, step %d, line %d\n got %+v\nwant %+v", most, i, k, got, want[k])
				}
			}
			if len(h.shown) > shownMax {
				t.Fatalf("%d unpacked lines are kept", len(h.shown))
			}
		}
	}
}

func filled(rows, cols int) *Screen {
	s := New(rows, cols)
	for i := range DefaultScrollback + rows {
		fmt.Fprintf(s, "\r\n\x1b[3%dm%6d\x1b[0m the quick brown fox \x1b[1mjumps\x1b[0m over the lazy dog, %d times over and over again", i%8, i, i*i)
	}
	return s
}

// TestAFullScrollbackIsSmall: 5,000 coloured lines of 200 columns, whose cells held
// whole take about 50 MB.
func TestAFullScrollbackIsSmall(t *testing.T) {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	s := filled(50, 200)
	runtime.GC()
	runtime.ReadMemStats(&after)
	if mb := float64(after.HeapAlloc-before.HeapAlloc) / (1 << 20); mb > 5 {
		t.Errorf("it takes %.1f MB", mb)
	}
	runtime.KeepAlive(s)
}

func BenchmarkScrollback(b *testing.B) {
	b.Run("written", func(b *testing.B) {
		s := New(50, 200)
		row := []byte("\r\n\x1b[32m123456\x1b[0m the quick brown fox \x1b[1mjumps\x1b[0m over the lazy dog, again and again and again")
		b.SetBytes(int64(len(row)))
		b.ReportAllocs()
		for b.Loop() {
			s.Write(row)
		}
	})
	s := filled(50, 200)
	b.Run("read, a screen of it", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; b.Loop(); i++ {
			for k := range 50 {
				s.Line((i + k) % s.Scrollback())
			}
		}
	})
	b.Run("resized", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; b.Loop(); i++ {
			s.Resize(50, 199+i%2)
		}
	})
}

func TestText(t *testing.T) {
	for r := rune(0); r < 0x3000; r++ {
		if text(r) != string(r) {
			t.Fatalf("%#x: %q", r, text(r))
		}
	}
}

// TestAChangeOfSizeInTheMiddleOfFastOutput: with a full scrollback, at any byte, in the
// middle of sequences and characters too. Every line that is still there is whole, and
// they are in order with none missing.
func TestAChangeOfSizeInTheMiddleOfFastOutput(t *testing.T) {
	r := rand.New(rand.NewSource(7))
	const most = 400
	s := New(10, 60, WithScrollback(most))
	text := func(i int) string { return fmt.Sprintf("%06d 日本語 e\u0301 👩‍💻 the end of %d", i, i) }
	var out []byte
	for i := range 6000 {
		out = fmt.Appendf(out, "\x1b[3%dm%s\x1b[0m\r\n", i%8, text(i))
	}
	sizes := 0
	for len(out) > 0 {
		n := min(1+r.Intn(4000), len(out))
		s.Write(out[:n])
		out = out[n:]
		if s.Scrollback() == most || sizes > 0 {
			s.Resize(2+r.Intn(30), 20+r.Intn(100))
			sizes++
		}
	}
	if sizes < 50 {
		t.Fatalf("only %d changes of size", sizes)
	}
	var lines []string
	whole := false // the first may have lost its beginning over the top
	rows, _ := s.Size()
	for i := range s.Scrollback() + rows {
		cells, wrapped := s.Line(i), s.LineWrapped(i)
		if k := i - s.Scrollback(); k >= 0 {
			cells, wrapped = s.pri.lines[k].cells, s.Wrapped(k)
		}
		if !whole {
			lines = append(lines, "")
		}
		for _, c := range cells {
			if c.Content == "" && c.Width == 1 {
				continue
			}
			lines[len(lines)-1] += c.Content
		}
		whole = wrapped
	}
	last := -1
	for k, l := range lines[1:] {
		if l == "" {
			continue
		}
		var i int
		if _, err := fmt.Sscanf(l, "%06d", &i); err != nil || l != text(i) {
			t.Fatalf("line %d is %q, %v", k, l, err)
		}
		if last >= 0 && i != last+1 {
			t.Fatalf("after %d comes %d", last, i)
		}
		last = i
	}
	if last != 5999 {
		t.Errorf("the last line is %d", last)
	}
}

// TestARowThatComesBackIsAsWideAsTheScreen, though the one that left was not: a wide
// cluster that a change of size put on a screen of one column takes two cells there.
func TestARowThatComesBackIsAsWideAsTheScreen(t *testing.T) {
	s := New(3, 6)
	s.Write([]byte("日本語"))
	s.Resize(3, 1)
	s.Write([]byte("a\r\nb\r\nc\r\nd\r\ne\r\nf"))
	for i, l := range s.pri.lines {
		if len(l.cells) != 1 {
			t.Errorf("row %d has %d cells", i, len(l.cells))
		}
	}
}
