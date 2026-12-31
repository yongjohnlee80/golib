package vtparse

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
)

// read is what a parser makes of in, as text.
func read(p *Parser, in []byte) string {
	var b strings.Builder
	for _, c := range in {
		p.Feed(c, func(a *Action) { fmt.Fprintf(&b, "%+v\n", *a) })
	}
	return b.String()
}

// TestBegunGoesOnAsTheParserWould: after any byte of made-up streams, with sequences of
// every kind, malformed ones, and more than each limit holds; on an output and an input.
func TestBegunGoesOnAsTheParserWould(t *testing.T) {
	pieces := []string{"\x1b", "[", "]", "P", "_", "X", "^", "\\", "\x07", "m", "h", "q", "0", "7", "31", ";", ":", "?", "<", ">", " ", "!", "$", "#", "\n", "\x18", "\x7f",
		"\xc2", "\xc2\n", "\xc2\x7f", "\x9b", "\x9c", "\xa3", "\xe6\x97\xa5", "\xf0\x9f", "a", "52;", "2;title", "\x1b[", "\x1b]", "\x1bP", "\x1b[38:2:1",
		strings.Repeat("0", 200), strings.Repeat("9", 9), strings.Repeat("1;", 40), strings.Repeat("1:", 12), strings.Repeat(" ", 20), strings.Repeat("s", 4095), strings.Repeat("£", 2050)}
	for seed := range 1500 {
		r := rand.New(rand.NewSource(int64(seed)))
		stream := func(n int) (out []byte) {
			for range n {
				out = append(out, pieces[r.Intn(len(pieces))]...)
			}
			return out
		}
		in, next := stream(1+r.Intn(8)), stream(1+r.Intn(6))
		p, q := Parser{Output: seed%4 != 0}, Parser{Output: seed%4 != 0}
		read(&p, in)
		begun := p.Begun()
		if len(begun) > 5000 {
			t.Fatalf("seed %d: a beginning of %d bytes", seed, len(begun))
		}
		if done := read(&q, begun); done != "" {
			t.Fatalf("seed %d: the beginning %.80q does %s", seed, begun, done)
		}
		if strings.Contains(string(p.data), "52;") {
			continue // a clipboard's text is left out
		}
		if got, want := read(&q, next), read(&p, next); got != want {
			t.Fatalf("seed %d: after %.200q, begun %.200q, then %.200q\n got %.600s\nwant %.600s", seed, in, begun, next, got, want)
		}
	}

}

// TestBegunOfEachKind: every beginning with every end, on an output and an input.
func TestBegunOfEachKind(t *testing.T) {
	var begins []string
	for _, kind := range []string{"\x1b[", "\x1bP"} {
		for _, priv := range []string{"", "?", ">"} {
			for _, params := range []string{"", ";", "31", "0031", "99999", "1;", ";2", "38:2:1", "38:2:", "38::", "4:3;58:5", "1:2:3:4", "1:2:3:4:5", "1:2:3:4:5:6:7:8", "1:2:3:4:5:6:7:8:9", "1:2:3:4:5:6:7:8:9;7",
				strings.Repeat("0", 9000) + "31", strings.Repeat("1;", 31), strings.Repeat("1;", 31) + "5:6", strings.Repeat("1;", 32), strings.Repeat("1;", 40) + "3"} {
				for _, inter := range []string{"", " ", "$", "  ", strings.Repeat("!", 30)} {
					begins = append(begins, kind+priv+params+inter)
				}
			}
			begins = append(begins, kind+priv+"1<", kind+priv+"1 2")
		}
	}
	for _, s := range []string{"\x1b]", "\x1b_", "\x1bX", "\x1b^", "\x1bPq", "\x1bP1;2$q", "\x1bP1<"} {
		for _, data := range []string{"", "2;t", "日", "\xc2", "£", "\xc2\n", "\xc2\x7f", "\xc2\n\x9c", "\xc2\x7f\x9c", "\xc2\n\x9cright", "\xc2\x7f\x9c\xc2", "\xc2\xc2\n\x9c", strings.Repeat("s", 4095) + "£", strings.Repeat("s", 4096), strings.Repeat("£", 2100)} {
			begins = append(begins, s+data)
		}
	}
	begins = append(begins, "", "a", "\x1b", "\x1b(", "\x1b  ", "\x1b\x1b", "\xc2", "\xe6", "\xe6\x97", "\xf0\x9f\x91", "\x1b\xe6\x97", "\x1b[1\n", "\x1b[1\x18")
	ends := []string{"m", "0m", "5m", ":7m", ";9m", " q", "qm", "m\x9c", "\x9c", "\x9b1m", "\xa3", "\x07", "\x1b\\", "tail\x07", "\xa5b", "\n1m", "<m1m"}
	states := map[pState]bool{}
	for _, output := range []bool{true, false} {
		for _, in := range begins {
			p := Parser{Output: output}
			read(&p, []byte(in))
			states[p.state] = true
			begun := p.Begun()
			if len(begun) > 4200 {
				t.Fatalf("%.60q: a beginning of %d bytes", in, len(begun))
			}
			for _, end := range ends {
				p, q := Parser{Output: output}, Parser{Output: output}
				read(&p, []byte(in))
				if done := read(&q, begun); done != "" {
					t.Fatalf("%.60q: the beginning %.60q does %s", in, begun, done)
				}
				if got, want := read(&q, []byte(end+"z")), read(&p, []byte(end+"z")); got != want {
					t.Fatalf("output %v, after %.60q (%d bytes), begun %.60q, then %q\n got %.300s\nwant %.300s", output, in, len(in), begun, end, got, want)
				}
			}
		}
	}
	for s := sGround; s <= sUTF8; s++ {
		if !states[s] {
			t.Errorf("state %d was never cut", s)
		}
	}
}
