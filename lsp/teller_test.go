package lsp

import (
	"strconv"
	"testing"
	"time"
)

// TestALineThatCantBeMadeShorter isn't gone through at each word that is added to it: after a flood each file's
// diagnostics are taken back, one by one, while the server's lock is held.
func TestALineThatCantBeMadeShorter(t *testing.T) {
	defer SetLimits(20_000, maxFiles)()
	hold := make(chan struct{})
	tl := newTeller(func() {})
	tl.put(told{f: func() { <-hold }})
	for i := range maxTold + 1 {
		tl.put(told{key: strconv.Itoa(i), f: func() {}})
	}
	began := time.Now()
	for i := range maxTold {
		tl.put(told{key: "more " + strconv.Itoa(i), f: func() {}})
	}
	if took := time.Since(began); took > 2*time.Second { // some milliseconds; 20 s when each word goes through it
		t.Errorf("%d words took %v", maxTold, took)
	}
	close(hold)
	tl.end()
}

// TestTheLogIsLeftOut whole, as the line is made shorter, and that is said in its place.
func TestTheLogIsLeftOut(t *testing.T) {
	defer SetLimits(20_000, maxFiles)()
	hold := make(chan struct{})
	said := 0
	tl := newTeller(func() { said++ })
	tl.put(told{f: func() { <-hold }})
	for tl.length() > 0 { // the first is being told
		time.Sleep(time.Millisecond)
	}
	for range maxTold + 1 {
		tl.put(told{key: keyLog, f: func() { t.Error("a line of the log is told") }})
	}
	if n := tl.length(); n != 1 {
		t.Errorf("%d words are left in the line", n)
	}
	close(hold)
	if tl.end(); said != 1 {
		t.Errorf("that it was left out is said %d times", said)
	}
}

func (t *teller) length() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.queue)
}
