package vt

import (
	"fmt"
	"math/rand"
	"strings"
)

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
