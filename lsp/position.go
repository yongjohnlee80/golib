package lsp

import (
	"bytes"
	"errors"
	"fmt"
	"net/url"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"unicode/utf8"
)

// Point is a place in a text: its line from 0, counted by LF alone, and the bytes before it in that line.
type Point struct{ Line, Byte int }

const (
	encodingUTF8  = "utf-8"
	encodingUTF16 = "utf-16"
)

// line is line n of text, without what ends it, and false past the text's last.
func line(text []byte, n int) ([]byte, bool) {
	for ; n > 0; n-- {
		i := bytes.IndexByte(text, '\n')
		if i < 0 {
			return nil, false
		}
		text = text[i+1:]
	}
	if i := bytes.IndexByte(text, '\n'); i >= 0 {
		text = bytes.TrimSuffix(text[:i], []byte("\r"))
	}
	return text, true
}

// character is how many of the encoding's units stand before byte n of a line.
func character(encoding string, line []byte, n int) uint32 {
	n = max(0, min(n, len(line)))
	if encoding == encodingUTF8 {
		return uint32(n)
	}
	units := 0
	for i := 0; i < n; {
		r, size := utf8.DecodeRune(line[i:])
		if i+size > n {
			break // n is within a character: its start
		}
		if units++; r > 0xFFFF {
			units++
		}
		i += size
	}
	return uint32(units)
}

// byteAt is the byte of a line that the encoding's unit n stands at, its end for one past it.
func byteAt(encoding string, line []byte, n uint32) int {
	if encoding == encodingUTF8 {
		return min(int(n), len(line))
	}
	i, units := 0, 0
	for i < len(line) {
		r, size := utf8.DecodeRune(line[i:])
		if units++; r > 0xFFFF {
			units++
		}
		if units > int(n) {
			break
		}
		i += size
	}
	return i
}

// positionAt is byte n of a text as a place of the protocol's.
func positionAt(encoding string, text []byte, n int) Position {
	start := bytes.LastIndexByte(text[:n], '\n') + 1
	return Position{Line: uint32(bytes.Count(text[:start], []byte("\n"))), Character: character(encoding, text[start:], n-start)}
}

// Position is p, a place in text, as the server counts it. A place past a line's end is its end, and one past the last
// line is the start of a line after it. Until the server has said how it counts it is UTF-16.
func (d *Doc) Position(text []byte, p Point) Position {
	l, _ := line(text, p.Line)
	return Position{Line: uint32(max(0, p.Line)), Character: character(d.s.encoding(), l, p.Byte)}
}

// Point is the server's pos as a place in text. One past a line's end is its end, and one past the last line is the
// text's end.
func (d *Doc) Point(text []byte, pos Position) Point {
	l, ok := line(text, int(pos.Line))
	if !ok {
		return Point{Line: bytes.Count(text, []byte("\n")), Byte: len(text) - 1 - bytes.LastIndexByte(text, '\n')}
	}
	return Point{Line: int(pos.Line), Byte: byteAt(d.s.encoding(), l, pos.Character)}
}

// sent is text as the server gets it, every place in it the same place: a lone CR, which ends a line to the protocol
// and to no editor here, is a space, and a byte that is no UTF-8, which JSON can't carry, a question mark. text itself
// when it has neither.
func sent(text []byte) []byte {
	out, own := text, false
	put := func(i int, b byte) {
		if !own {
			out, own = bytes.Clone(text), true
		}
		out[i] = b
	}
	for i := 0; i < len(text); {
		switch b := text[i]; {
		case b == '\r' && (i+1 == len(text) || text[i+1] != '\n'):
			put(i, ' ')
			i++
		case b < utf8.RuneSelf:
			i++
		default:
			r, size := utf8.DecodeRune(text[i:])
			if r == utf8.RuneError && size == 1 {
				put(i, '?')
			}
			i += size
		}
	}
	return out
}

// changed is the one range that differs between two texts: from:oldTo of old is from:newTo of new. Both ends stand
// between characters, and not between a CR and its LF, where the protocol has no place.
func changed(old, new []byte) (from, oldTo, newTo int) {
	short := min(len(old), len(new))
	for from < short && old[from] == new[from] {
		from++
	}
	within := func(t []byte, i int) bool {
		return i > 0 && i < len(t) && (!utf8.RuneStart(t[i]) || t[i] == '\n' && t[i-1] == '\r')
	}
	for within(old, from) || within(new, from) {
		from--
	}
	same := 0
	for same < short-from && old[len(old)-1-same] == new[len(new)-1-same] {
		same++
	}
	for same > 0 && (within(old, len(old)-same) || within(new, len(new)-same)) {
		same--
	}
	return from, len(old) - same, len(new) - same
}

// ---- paths ----

// PathURI is a file's path as the protocol's address.
func PathURI(p string) string { return pathURI(p, runtime.GOOS == "windows") }

func pathURI(p string, windows bool) string {
	u := url.URL{Scheme: "file", Path: p}
	if windows {
		p = strings.ReplaceAll(p, `\`, "/")
		if rest, ok := strings.CutPrefix(p, "//"); ok { // a share: //host/folder
			host, rest, _ := strings.Cut(rest, "/")
			u.Host, p = host, "/"+rest
		} else {
			p = "/" + p
		}
		u.Path = p
	}
	return u.String()
}

// URIPath is the path of an address of a file's, spelled one way however the address is. Any other address is an
// error.
func URIPath(uri string) (string, error) { return uriPath(uri, runtime.GOOS == "windows") }

func uriPath(uri string, windows bool) (string, error) {
	u, err := url.Parse(uri)
	if err != nil {
		return "", fmt.Errorf("lsp: an address that is none: %w", err)
	}
	if u.Scheme != "file" {
		return "", fmt.Errorf("lsp: %.100q is no file's address", uri)
	}
	if !windows {
		return u.Path, nil
	}
	p := u.Path
	if u.Host != "" {
		p = "//" + u.Host + p
	} else {
		p = strings.TrimPrefix(p, "/")
	}
	return onePath(strings.ReplaceAll(p, "/", `\`), true), nil
}

// onePath is a path as files are told apart by here: a drive's letter is a capital.
func onePath(p string, windows bool) string {
	if windows && len(p) > 1 && p[1] == ':' {
		return strings.ToUpper(p[:1]) + p[1:]
	}
	return p
}

// fileKey is what an open file is found by.
func fileKey(p string) string { return onePath(filepath.Clean(p), runtime.GOOS == "windows") }

// ---- watched files ----

// Watch is a pattern of files that the server wants to hear of when they change on the disk (Server.FilesChanged).
type Watch struct {
	// Base is the folder that Pattern is in; "" when it is for whole paths.
	Base    string
	Pattern string // the protocol's: * ? ** {a,b} [a-z]
	// Created, Changed and Deleted are what it wants to hear of.
	Created, Changed, Deleted bool

	re *regexp.Regexp
}

// Match is whether the server wants to hear of this.
func (w Watch) Match(e FileEvent) bool {
	wanted := map[FileChange]bool{FileCreated: w.Created, FileChanged: w.Changed, FileDeleted: w.Deleted}
	return wanted[e.Change] && w.MatchPath(e.Path)
}

// MatchPath is whether the file is one of the pattern's.
func (w Watch) MatchPath(file string) bool {
	if w.re == nil {
		return false
	}
	p := filepath.ToSlash(file)
	if w.Base != "" {
		rel, err := filepath.Rel(w.Base, file)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return false
		}
		p = filepath.ToSlash(rel)
	}
	return w.re.MatchString(p)
}

var errPattern = errors.New("lsp: a pattern that is none")

// globRegexp is a pattern of the protocol's as a regular expression for a path with slashes.
func globRegexp(glob string) (*regexp.Regexp, error) {
	var b strings.Builder
	b.WriteString("^")
	group := 0
	for i := 0; i < len(glob); {
		switch rest := glob[i:]; {
		case strings.HasPrefix(rest, "**/"):
			b.WriteString("(?:.*/)?")
			i += 3
		case strings.HasPrefix(rest, "**"):
			b.WriteString(".*")
			i += 2
		case rest[0] == '*':
			b.WriteString("[^/]*")
			i++
		case rest[0] == '?':
			b.WriteString("[^/]")
			i++
		case rest[0] == '{':
			b.WriteString("(?:")
			group++
			i++
		case rest[0] == '}' && group > 0:
			b.WriteString(")")
			group--
			i++
		case rest[0] == ',' && group > 0:
			b.WriteString("|")
			i++
		case rest[0] == '[':
			end := strings.IndexByte(rest, ']')
			if end < 2 {
				return nil, errPattern
			}
			set, not := strings.CutPrefix(rest[1:end], "!")
			b.WriteString("[")
			if not {
				b.WriteString("^/")
			}
			b.WriteString(strings.NewReplacer(`\`, `\\`, "^", `\^`, "[", `\[`).Replace(set) + "]")
			i += end + 1
		default:
			_, size := utf8.DecodeRuneInString(rest)
			b.WriteString(regexp.QuoteMeta(rest[:size]))
			i += size
		}
	}
	if group > 0 {
		return nil, errPattern
	}
	re, err := regexp.Compile(b.String() + "$")
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errPattern, err)
	}
	return re, nil
}

// rootName is the name of a folder, for the server to show.
func rootName(root string) string { return path.Base(filepath.ToSlash(root)) }
