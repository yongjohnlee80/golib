package terminal

import (
	"fmt"
	"io"
	"math/rand/v2"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yongjohnlee80/golib/tui/pty"
	"github.com/yongjohnlee80/golib/tui/vt"
)

// keeper is a host that keeps a program's screen, and a window's way to it: every change
// is made and told under one lock.
type keeper struct {
	mu      sync.Mutex
	cond    *sync.Cond
	scr     *vt.Screen
	frames  []TerminalFrame
	replies int      // questions the keeper answered
	typed   []string // what the window sent
	asked   [][2]int
	ended   bool
	closed  bool
	lazy    bool // a size that is asked for is not taken yet
	nexts   int  // how often a frame was asked for
}

func newKeeper(rows, cols int) *keeper {
	k := &keeper{}
	k.cond = sync.NewCond(&k.mu)
	k.scr = vt.New(rows, cols, vt.WithReply(func([]byte) { k.replies++ }))
	return k
}

func (k *keeper) push(f TerminalFrame) {
	k.frames = append(k.frames, f)
	k.cond.Broadcast()
}

func (k *keeper) write(s string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.scr.Write([]byte(s))
	k.push(TerminalFrame{Bytes: []byte(s)})
}

func (k *keeper) take(rows, cols int) {
	k.scr.Resize(rows, cols)
	k.push(TerminalFrame{Kind: TerminalFrameSize, Rows: rows, Cols: cols})
}

// attach, and what a window that fell behind gets: whatever was queued is gone.
func (k *keeper) show() {
	k.mu.Lock()
	defer k.mu.Unlock()
	rows, cols := k.scr.Size()
	k.frames = nil
	k.push(TerminalFrame{Kind: TerminalFrameScreen, Rows: rows, Cols: cols, Bytes: k.scr.Snapshot()})
}

func (k *keeper) Next() (TerminalFrame, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.nexts++
	k.cond.Broadcast()
	for len(k.frames) == 0 && !k.ended {
		k.cond.Wait()
	}
	if len(k.frames) == 0 {
		return TerminalFrame{}, io.EOF
	}
	f := k.frames[0]
	k.frames = k.frames[1:]
	return f, nil
}

func (k *keeper) Read([]byte) (int, error) { panic("a mirror is not read") }
func (k *keeper) Write(b []byte) (int, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.typed = append(k.typed, string(b))
	return len(b), nil
}
func (k *keeper) Resize(rows, cols int) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.asked = append(k.asked, [2]int{rows, cols})
	if !k.lazy {
		k.take(rows, cols)
	}
	return nil
}
func (k *keeper) end(closed bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.ended, k.closed = true, k.closed || closed
	k.cond.Broadcast()
}
func (k *keeper) isClosed() bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.closed
}
func (k *keeper) Close() error { k.end(true); return nil }
func (k *keeper) Wait() (int, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	for !k.ended {
		k.cond.Wait()
	}
	return 3, nil
}

func (k *keeper) snapshot() string {
	k.mu.Lock()
	defer k.mu.Unlock()
	return string(k.scr.Snapshot())
}

// eventually waits for ok, asked on the loop.
func eventually(t *testing.T, h interface{ OnLoop(func()) }, what string, ok func() bool, onNever ...func()) {
	t.Helper()
	var never func()
	if len(onNever) > 0 {
		never = onNever[0]
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(2 * time.Millisecond) {
		var done bool
		h.OnLoop(func() { done = ok() })
		if done {
			return
		}
		if time.Now().After(deadline) {
			if never != nil {
				h.OnLoop(never)
			}
			t.Fatalf("never: %s", what)
		}
	}
}

// TestAMirrorShowsItsKeepersScreen: through output, sizes asked for in the middle of it, and
// falling behind, what the Terminal shows is the keeper's screen; and it answers nothing.
func TestAMirrorShowsItsKeepersScreen(t *testing.T) {
	for seed := range 30 {
		r := rand.New(rand.NewPCG(uint64(seed), 1))
		k := newKeeper(7, 33)
		k.write("before anybody looked\r\n\x1b[31m" + strings.Repeat("line\r\n", 12) + "\x1b[3") // in the middle of a sequence
		k.show()
		term, h, _ := mountTerminal(t, k)
		for i := range 60 {
			switch r.IntN(8) {
			case 0:
				h.OnLoop(func() { term.resize(3+r.IntN(9), 5+r.IntN(40)) })
			case 1:
				k.show()
			case 2:
				k.write("\x1b[c\x1b[6n\x1b[?u")
			case 3:
				k.write([]string{"\x1b[?1049h", "\x1b[?1049l", "\x1b[2J", "\x1b]2;t\x07", "\x1b[2;4r"}[r.IntN(5)])
			default:
				k.write(fmt.Sprintf("\x1b[3%dm%d 日本 e\u0301 words that wrap %d\r\n", i%8, seed, i))
			}
		}
		eventually(t, h, "the keeper's screen", func() bool { return string(term.scr.Snapshot()) == k.snapshot() }, func() {
			k.mu.Lock()
			defer k.mu.Unlock()
			r1, c1 := term.scr.Size()
			r2, c2 := k.scr.Size()
			t.Errorf("seed %d: %d by %d, scrollback %d, dropped %d; the keeper's %d by %d, %d, %d; %d frames left, running %v, wish %v", seed, r1, c1, term.scr.Scrollback(), term.scr.Dropped(), r2, c2, k.scr.Scrollback(), k.scr.Dropped(), len(k.frames), term.Running(), k.asked)
			a, b := string(term.scr.Snapshot()), string(k.scr.Snapshot())
			i := 0
			for i < len(a) && i < len(b) && a[i] == b[i] {
				i++
			}
			t.Errorf("at byte %d of %d and %d:\n%.300q\n%.300q", i, len(a), len(b), a[max(i-60, 0):], b[max(i-60, 0):])
		})
		k.mu.Lock()
		typed, answered := k.typed, k.replies
		k.mu.Unlock()
		if len(typed) != 0 {
			t.Fatalf("seed %d: the Terminal answered %q", seed, typed)
		}
		if answered == 0 {
			t.Errorf("seed %d: nothing was asked", seed)
		}
	}
}

// TestAMirrorsSizeIsItsKeepersWord: a size is asked for, and the screen changes when it comes.
func TestAMirrorsSizeIsItsKeepersWord(t *testing.T) {
	k := newKeeper(5, 30)
	k.lazy = true
	k.show()
	term, h, _ := mountTerminal(t, k)
	size := func() string { r, c := term.scr.Size(); return fmt.Sprint(r, " ", c) }
	eventually(t, h, "the keeper's size", func() bool { return size() == "5 30" })
	h.OnLoop(func() { term.resize(9, 11) })
	eventually(t, h, "the wish", func() bool {
		k.mu.Lock()
		defer k.mu.Unlock()
		return len(k.asked) > 1 && k.asked[0] == [2]int{4, 20} && k.asked[len(k.asked)-1] == [2]int{9, 11}
	})
	k.write("text")
	eventually(t, h, "the text", func() bool { return term.scr.Cell(0, 0).Content == "t" })
	h.OnLoop(func() {
		if size() != "5 30" {
			t.Errorf("the screen is %s before its keeper said so", size())
		}
	})
	k.mu.Lock()
	k.take(9, 11)
	k.mu.Unlock()
	eventually(t, h, "the size", func() bool { return size() == "9 11" })
}

// TestAfterAMirror: its end is told as any program's, and an ordinary program after it finds a
// screen of the Terminal's size, which answers.
func TestAfterAMirror(t *testing.T) {
	k := newKeeper(9, 50)
	k.lazy = true
	k.show()
	term, h, _ := mountTerminal(t, k)
	eventually(t, h, "the screen", func() bool { r, _ := term.scr.Size(); return r == 9 })
	k.end(false)
	eventually(t, h, "the end", func() bool { return !term.Running() && term.exitCode == 3 })
	next := newAnsweringProc()
	h.OnLoop(func() {
		term.cfg.start = nextStart(next)
		if err := term.Start(); err != nil {
			t.Fatal(err)
		}
		if r, c := term.scr.Size(); r != term.rows || c != term.cols {
			t.Errorf("the next program's screen is %d by %d, the Terminal %d by %d", r, c, term.rows, term.cols)
		}
	})
	next.w.Write([]byte("\x1b[6n"))
	select {
	case <-next.got:
	case <-time.After(5 * time.Second):
		t.Error("the next program got no answer")
	}
}

// TestAMirrorThatSaysNonsenseIsLetGo: it is closed, and one whose Terminal is stopped is closed.
func TestAMirrorThatSaysNonsenseIsLetGo(t *testing.T) {
	for _, f := range []TerminalFrame{{Kind: TerminalFrameScreen, Rows: 0, Cols: 5}, {Kind: TerminalFrameSize, Rows: 5, Cols: 1 << 20}, {Kind: 9}} {
		k := newKeeper(4, 20)
		k.show()
		k.mu.Lock()
		k.push(f)
		k.mu.Unlock()
		term, h, _ := mountTerminal(t, k)
		eventually(t, h, "the end", func() bool { return !term.Running() })
		pumpsGone(t, term)
		if !k.isClosed() {
			t.Errorf("%+v: it was not let go", f)
		}
	}
	k := newKeeper(4, 20)
	k.show()
	term, h, _ := mountTerminal(t, k)
	h.OnLoop(term.Stop)
	eventually(t, h, "the close", k.isClosed)
	pumpsGone(t, term)
}

// TestAViewOfTheScrollbackStaysWhereItIs when the screen is replaced by one with more below.
func TestAViewOfTheScrollbackStaysWhereItIs(t *testing.T) {
	k := newKeeper(4, 20)
	for i := range 40 {
		k.write(fmt.Sprintf("line %d\r\n", i))
	}
	k.show()
	term, h, _ := mountTerminal(t, k)
	eventually(t, h, "the screen", func() bool { return term.scr.Scrollback() > 30 })
	at := func() string { return strings.TrimSpace(strings.Join(term.texts(term.normal.line), "")) }
	h.OnLoop(func() {
		term.SetMode(TerminalNormal)
		term.normal.line, term.normal.top = 10, 9
		term.normal.clamp(term)
		if at() != "line 10" {
			t.Fatalf("at %q", at())
		}
	})
	for i := range 30 {
		k.write(fmt.Sprintf("line %d\r\n", 40+i))
	}
	k.show() // the window had fallen behind
	eventually(t, h, "the new screen", func() bool { return string(term.scr.Snapshot()) == k.snapshot() })
	h.OnLoop(func() {
		if at() != "line 10" || term.normal.top != 9 {
			t.Errorf("on the new screen, at %q, from %d", at(), term.normal.top)
		}
	})
}

// answeringProc is an ordinary program that tells when it was sent something.
type answeringProc struct {
	*slowProc
	got chan struct{}
	one sync.Once
}

func newAnsweringProc() *answeringProc {
	p := &answeringProc{slowProc: newSlowProc(), got: make(chan struct{})}
	close(p.release)
	return p
}

func (p *answeringProc) Write(b []byte) (int, error) {
	p.one.Do(func() { close(p.got) })
	return len(b), nil
}

func nextStart(p TerminalProcess) func(pty.Cmd) (TerminalProcess, error) {
	return func(pty.Cmd) (TerminalProcess, error) { return p, nil }
}

// TestAMirrorOfOneOrTwoRows: there a snapshot leaves out that the last row went on in one
// that is gone, so lines may be broken otherwise after a change of size. Without one
// since the snapshot, what is shown is the keeper's screen all the same.
func TestAMirrorOfOneOrTwoRows(t *testing.T) {
	for seed := range 20 {
		r := rand.New(rand.NewPCG(uint64(seed), 2))
		k := newKeeper(1+r.IntN(2), 3+r.IntN(20))
		k.show()
		term, h, _ := mountTerminal(t, k)
		for i := range 30 {
			if r.IntN(5) == 0 {
				h.OnLoop(func() { term.resize(1+r.IntN(2), 3+r.IntN(20)) })
			}
			k.write(fmt.Sprintf("%d 日本 e\u0301 wraps %d\r\n", seed, i))
		}
		h.OnLoop(func() { term.resize(1+seed%2, 9) })
		eventually(t, h, "the last size", func() bool {
			k.mu.Lock()
			defer k.mu.Unlock()
			rows, cols := k.scr.Size()
			return rows == 1+seed%2 && cols == 9
		})
		k.show()
		k.write("일이 삼사 the end")
		eventually(t, h, "the keeper's screen", func() bool {
			k.mu.Lock()
			defer k.mu.Unlock()
			return len(k.frames) == 0 && shown(term.scr) == shown(k.scr)
		})
	}
}

// shown is what can be seen of a screen: its rows, its scrollback and the cursor.
func shown(s *vt.Screen) string {
	var b strings.Builder
	for i := range s.Scrollback() {
		fmt.Fprintln(&b, s.Line(i))
	}
	rows, cols := s.Size()
	for i := range rows {
		for j := range cols {
			fmt.Fprint(&b, s.Cell(i, j))
		}
	}
	row, col, visible, _ := s.Cursor()
	fmt.Fprint(&b, row, col, visible)
	return b.String()
}

// TestAProgramStartedWhileAMirrorsScreenIsDrawn gets none of the answers to what is asked in
// it, nor the screen itself: it is drawn off the loop, and belongs to nobody any more.
func TestAProgramStartedWhileAMirrorsScreenIsDrawn(t *testing.T) {
	for range 20 {
		k := newKeeper(4, 20)
		term, h, _ := mountTerminal(t, k)
		k.mu.Lock()
		k.push(TerminalFrame{Kind: TerminalFrameScreen, Rows: 4, Cols: 20, Bytes: []byte(strings.Repeat("\x1b[6n\x1b[cwords that take a while\r\n", 4000))})
		k.mu.Unlock()
		next := newAnsweringProc()
		h.OnLoop(func() {
			term.Stop()
			term.cfg.start = nextStart(next)
			if err := term.Start(); err != nil {
				t.Fatal(err)
			}
		})
		k.mu.Lock()
		for k.nexts < 2 { // the screen has been drawn, and the next frame is asked for
			k.cond.Wait()
		}
		k.mu.Unlock()
		h.OnLoop(func() {
			if strings.Contains(shown(term.scr), "{w 1") {
				t.Fatal("the next program's Terminal shows the mirror's screen")
			}
		})
		select {
		case <-next.got:
			t.Fatal("the next program was sent an answer it never asked for")
		case <-time.After(10 * time.Millisecond):
		}
	}
}

// TestAStalledLoopHoldsOneScreen: a keeper that sends screen after screen waits for the loop.
func TestAStalledLoopHoldsOneScreen(t *testing.T) {
	k := newKeeper(4, 20)
	k.show()
	term, h, _ := mountTerminal(t, k)
	eventually(t, h, "the first screen", func() bool { r, _ := term.scr.Size(); return r == 4 })
	h.OnLoop(func() { // nothing is taken off the queue meanwhile
		k.mu.Lock()
		for range 50 {
			k.push(TerminalFrame{Kind: TerminalFrameScreen, Rows: 4, Cols: 20, Bytes: []byte("x")})
		}
		k.mu.Unlock()
		time.Sleep(50 * time.Millisecond)
		k.mu.Lock()
		left := len(k.frames)
		k.mu.Unlock()
		if left < 48 {
			t.Errorf("%d screens were taken while the loop stood still", 50-left)
		}
	})
	eventually(t, h, "all of them", func() bool { k.mu.Lock(); defer k.mu.Unlock(); return len(k.frames) == 0 })
}
