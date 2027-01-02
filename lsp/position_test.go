package lsp

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestPathsAndTheirAddresses, on both kinds of system. Two spellings of one address are one path.
func TestPathsAndTheirAddresses(t *testing.T) {
	for _, c := range []struct {
		windows   bool
		path, uri string
		others    []string
	}{
		{false, "/home/a b/한#1.go", "file:///home/a%20b/%ED%95%9C%231.go", []string{"file:///home/a b/한%231.go"}},
		{false, "/a/100%.go", "file:///a/100%25.go", nil},
		{true, `C:\work\a b.go`, "file:///C:/work/a%20b.go", []string{"file:///c%3A/work/a%20b.go", "file:///c:/work/a%20b.go"}},
		{true, `\\nas\share\a.go`, "file://nas/share/a.go", nil},
	} {
		if got := pathURI(c.path, c.windows); got != c.uri {
			t.Errorf("%s is %s, want %s", c.path, got, c.uri)
		}
		for _, uri := range append(c.others, c.uri) {
			if got, err := uriPath(uri, c.windows); err != nil || got != c.path {
				t.Errorf("%s is %s (%v), want %s", uri, got, err, c.path)
			}
		}
	}
	for _, c := range []struct {
		windows   bool
		uri, path string
	}{
		{false, "file:///a/./b/../c.go", "/a/c.go"},
		{false, "file://localhost/a.go", "/a.go"},
		{true, "file://localhost/C:/a.go", `C:\a.go`},
		{true, "file:///c:/a/../b.go", `C:\b.go`},
		{true, "file:///c%3A/", `C:\`},
		{true, "file:///C:", `C:\`},
		{true, "file://nas/share/x/../a.go", `\\nas\share\a.go`},
	} {
		if got, err := uriPath(c.uri, c.windows); err != nil || got != c.path {
			t.Errorf("%s is %s (%v), want %s", c.uri, got, err, c.path)
		}
	}
	for _, uri := range []string{"untitled:x", "https://a/b", ":", "file:", "file:a.go", "file://"} {
		for _, windows := range []bool{false, true} {
			if got, err := uriPath(uri, windows); err == nil {
				t.Errorf("%s is the path %q", uri, got)
			}
		}
	}
	if got, err := uriPath("file://nas/a.go", false); err == nil {
		t.Errorf("a file on another machine is %s here", got)
	}
}

func TestPatterns(t *testing.T) {
	for _, c := range []struct {
		glob, path string
		want       bool
	}{
		{"**/*.go", "/a/b/c.go", true},
		{"**/*.go", "c.go", true},
		{"**/*.{go,mod}", "/a/go.mod", true},
		{"**/*.{go,mod}", "/a/go.sum", false},
		{"*.go", "a/b.go", false},
		{"a/**", "a/b/c", true},
		{"a?c", "abc", true},
		{"a?c", "a/c", false},
		{"x.[0-9]", "x.5", true},
		{"x.[!0-9]", "x.5", false},
		{"x.[!0-9]", "x.a", true},
		{"a.b", "axb", false},
		{"한*", "한글", true},
	} {
		re, err := globRegexp(c.glob)
		if err != nil {
			t.Errorf("%s: %v", c.glob, err)
			continue
		}
		if got := re.MatchString(c.path); got != c.want {
			t.Errorf("%s for %s is %t", c.glob, c.path, got)
		}
	}
	for _, glob := range []string{"{a", "[", "[]", "[!]", "[z-a]", strings.Repeat("a", maxPattern+1)} {
		if _, err := globRegexp(glob); err == nil {
			t.Errorf("%s is a pattern", glob)
		}
	}
	base := filepath.Join(t.TempDir(), "proj")
	re, _ := globRegexp("*.work")
	w := Watch{Base: base, Pattern: "*.work", Deleted: true, re: re}
	if !w.Match(FileEvent{filepath.Join(base, "go.work"), FileDeleted}) || w.Match(FileEvent{filepath.Join(base, "go.work"), FileCreated}) ||
		w.MatchPath(filepath.Join(base, "sub", "go.work")) || w.MatchPath(filepath.Join(filepath.Dir(base), "go.work")) {
		t.Error("a pattern in a folder has other files")
	}
}

// TestTheKindsOfSync, in the old form and the new.
func TestTheKindsOfSync(t *testing.T) {
	for _, c := range []struct {
		sync string
		want serverCan
	}{
		{`2`, serverCan{open: true, change: 2}},
		{`0`, serverCan{}},
		{`null`, serverCan{}},
		{`{"openClose":true,"change":1,"save":{}}`, serverCan{open: true, change: 1, save: true}},
		{`{"openClose":true,"save":{"includeText":true}}`, serverCan{open: true, save: true, saveText: true}},
		{`{"openClose":true,"change":2,"save":false}`, serverCan{open: true, change: 2}},
	} {
		hello, want := `{"capabilities":{"textDocumentSync":`+c.sync+`}}`, c.want
		got, err := readHello([]byte(hello))
		if err != nil || got.encoding != encodingUTF16 {
			t.Errorf("%s: %+v, %v", hello, got, err)
		}
		if got.open != want.open || got.change != want.change || got.save != want.save || got.saveText != want.saveText {
			t.Errorf("%s is %+v, want %+v", hello, got, want)
		}
	}
}
