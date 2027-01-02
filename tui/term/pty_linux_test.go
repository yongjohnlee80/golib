//go:build linux

package term

// Regression gate for the blocking-stdin shutdown hang (db-tui finding
// #1, 2026-07-10): a tty inherited on stdin arrives in BLOCKING mode,
// where SetReadDeadline is a silent no-op — Stop's unblock never
// landed, the pump stayed parked in read(2), and teardown hung on
// wg.Wait. The lifecycle tests miss this because they fake the tty
// pair with pipes, which are poller-registered and deadline-capable.
// This test uses a real pty with the slave opened the way a shell
// hands stdin to a child: a plain blocking fd.

import (
	"context"
	"fmt"
	"io"
	"os"
	"runtime"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/yongjohnlee80/golib/tui"
)

// openBlockingPTY opens a real pty pair: master pollable (for
// draining), slave as a raw blocking fd with no poller registration —
// the exact shape of shell-inherited stdin.
func openBlockingPTY(t *testing.T) (master, slave *os.File) {
	t.Helper()
	m, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		t.Skipf("no /dev/ptmx: %v", err)
	}
	if err := unix.IoctlSetPointerInt(int(m.Fd()), unix.TIOCSPTLCK, 0); err != nil {
		m.Close()
		t.Fatalf("unlockpt: %v", err)
	}
	n, err := unix.IoctlGetInt(int(m.Fd()), unix.TIOCGPTN)
	if err != nil {
		m.Close()
		t.Fatalf("ptsname: %v", err)
	}
	sfd, err := syscall.Open(fmt.Sprintf("/dev/pts/%d", n), syscall.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		m.Close()
		t.Fatalf("open pts/%d: %v", n, err)
	}
	s := os.NewFile(uintptr(sfd), "pty-slave")
	t.Cleanup(func() {
		m.Close()
		s.Close()
	})
	return m, s
}

func TestStopUnblocksBlockingTTYReader(t *testing.T) {
	master, slave := openBlockingPTY(t)

	// Drain backend output (probe + teardown sequences) so writes to
	// the slave can never fill the pty buffer.
	go func() {
		buf := make([]byte, 4096)
		for {
			if _, err := master.Read(buf); err != nil {
				return
			}
		}
	}()

	b, err := Open(WithTTY(slave, slave),
		WithProbeTimeout(50*time.Millisecond), WithoutAltScreen())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := b.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}

	// The pump is parked in read(2) on the slave; nothing will arrive.
	// Stop must unblock and join it promptly.
	done := make(chan error, 1)
	go func() { done <- b.Stop() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Stop: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Stop hung: blocked tty reader was never unblocked")
	}

	// The fallback path flips O_NONBLOCK on the caller's description;
	// teardown must restore it — the description may be shared with a
	// parent shell.
	fl, err := unix.FcntlInt(slave.Fd(), unix.F_GETFL, 0)
	if err != nil {
		t.Fatalf("F_GETFL: %v", err)
	}
	if fl&unix.O_NONBLOCK != 0 {
		t.Error("teardown left the caller's fd in non-blocking mode")
	}

	// Ownership: the fallback wraps a DUP of the caller's fd, never the
	// fd itself — after Stop (and any backend-side finalization) the
	// caller's descriptor must still be usable. Teardown restored the
	// pty's original termios (canonical mode), so the write must carry
	// a newline for the read to complete; the watchdog turns a closed
	// or mangled fd into a failure instead of a suite timeout.
	runtime.GC() // provoke any wrongly-owning finalizer now, not later
	readDone := make(chan error, 1)
	go func() {
		buf := make([]byte, 8)
		_, err := slave.Read(buf)
		readDone <- err
	}()
	if _, err := master.WriteString("z\n"); err != nil {
		t.Fatalf("master write: %v", err)
	}
	select {
	case err := <-readDone:
		if err != nil {
			t.Fatalf("caller's fd unusable after Stop: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("caller's fd unusable after Stop: read never completed")
	}
}

// TestStopPreservesOriginallyNonblockingFd covers the fallback on a
// caller fd that was ALREADY non-blocking (but not poller-registered,
// so deadlines still fail): teardown must restore the exact F_GETFL
// word it found, not force the flag off.
func TestStopPreservesOriginallyNonblockingFd(t *testing.T) {
	master, slave := openBlockingPTY(t)
	go func() {
		buf := make([]byte, 4096)
		for {
			if _, err := master.Read(buf); err != nil {
				return
			}
		}
	}()

	// Flip O_NONBLOCK behind the *os.File's back: the file was wrapped
	// while blocking, so it stays deadline-incapable — the fallback
	// path runs — but the description's flag word now includes
	// O_NONBLOCK on purpose.
	if err := syscall.SetNonblock(int(slave.Fd()), true); err != nil {
		t.Fatalf("SetNonblock: %v", err)
	}

	b, err := Open(WithTTY(slave, slave),
		WithProbeTimeout(50*time.Millisecond), WithoutAltScreen())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := b.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- b.Stop() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Stop: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Stop hung")
	}

	fl, err := unix.FcntlInt(slave.Fd(), unix.F_GETFL, 0)
	if err != nil {
		t.Fatalf("F_GETFL: %v", err)
	}
	if fl&unix.O_NONBLOCK == 0 {
		t.Error("teardown cleared O_NONBLOCK that the caller had set on purpose")
	}
}

// TestStopUnblocksAnOpenFileTTYReader: a tty the caller opened with os.OpenFile is poller-registered
// and takes deadlines, so makePollable keeps it as it is (its first case). Nothing on the way may call
// its Fd(): os.File.Fd reverts the file to blocking, its read then ignores the deadline, and Stop
// hangs on the pump (tui-support-D2).
func TestStopUnblocksAnOpenFileTTYReader(t *testing.T) {
	master, raw := openBlockingPTY(t)
	slave, err := os.OpenFile(fmt.Sprintf("/proc/self/fd/%d", raw.Fd()), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatalf("reopen the slave: %v", err)
	}
	t.Cleanup(func() { slave.Close() })
	go func() {
		buf := make([]byte, 4096)
		for {
			if _, err := master.Read(buf); err != nil {
				return
			}
		}
	}()

	b, err := Open(WithTTY(slave, slave), WithProbeTimeout(50*time.Millisecond), WithoutAltScreen())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := b.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if _, err := b.Size(); err != nil {
		t.Fatalf("Size: %v", err) // a size query reads the fd too
	}
	done := make(chan error, 1)
	go func() { done <- b.Stop() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Stop: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Stop hung: the os.OpenFile tty was made blocking under the reader")
	}
}

// The Backend reads the tty's own erase character before raw mode: a pty whose erase is ^H gets
// Backspace for a lone 0x08, and one whose erase is DEL gets Ctrl+H.
func TestTheBackendReadsTheTTYsEraseCharacter(t *testing.T) {
	for _, c := range []struct {
		erase byte
		want  tui.KeyEvent
	}{
		{0x08, tui.KeyEvent{Code: tui.KeyBackspace}},
		{0x7f, tui.KeyEvent{Code: 'h', Mods: tui.ModCtrl}},
	} {
		master, slave := openBlockingPTY(t)
		tio, err := unix.IoctlGetTermios(int(slave.Fd()), unix.TCGETS)
		if err != nil {
			t.Fatalf("TCGETS: %v", err)
		}
		tio.Cc[unix.VERASE] = c.erase
		if err := unix.IoctlSetTermios(int(slave.Fd()), unix.TCSETS, tio); err != nil {
			t.Fatalf("TCSETS: %v", err)
		}
		go func() {
			buf := make([]byte, 4096)
			for {
				if _, err := master.Read(buf); err != nil {
					return
				}
			}
		}()
		b, err := Open(WithTTY(slave, slave), WithProbeTimeout(50*time.Millisecond), WithoutAltScreen())
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		if err := b.Start(ctx); err != nil {
			cancel()
			t.Fatalf("Start: %v", err)
		}
		if _, err := master.Write([]byte{0x08}); err != nil {
			t.Fatalf("master write: %v", err)
		}
		var got tui.KeyEvent
	wait:
		for {
			select {
			case ev := <-b.Events():
				if k, ok := ev.(tui.KeyEvent); ok {
					got = k
					break wait
				}
			case <-ctx.Done():
				t.Fatalf("erase %#x: no key for 0x08", c.erase)
			}
		}
		cancel()
		if err := b.Stop(); err != nil {
			t.Errorf("Stop: %v", err)
		}
		if got.Code != c.want.Code || got.Mods != c.want.Mods {
			t.Errorf("erase %#x: 0x08 decoded as %#v, want %#v", c.erase, got, c.want)
		}
	}
}

// TestTheShapeOfACellFollowsTheTerminal: read with the size, also when the font alone changed and no count
// of cells. No pixels are no answer: what was known stays.
func TestTheShapeOfACellFollowsTheTerminal(t *testing.T) {
	master, slave := openBlockingPTY(t)
	go func() { _, _ = io.Copy(io.Discard, master) }()
	give := func(w, h, px, py uint16) {
		t.Helper()
		if err := unix.IoctlSetWinsize(int(master.Fd()), unix.TIOCSWINSZ, &unix.Winsize{Col: w, Row: h, Xpixel: px, Ypixel: py}); err != nil {
			t.Fatal(err)
		}
	}
	give(100, 50, 900, 1000)
	b, err := Open(WithTTY(slave, slave), WithProbeTimeout(50*time.Millisecond), WithoutAltScreen())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Stop() })
	if got := b.CellAspect(); got != 0 {
		t.Errorf("before the size was read: %v, want 0", got)
	}
	for _, c := range []struct {
		px, py uint16
		want   float32
	}{{900, 1000, 20.0 / 9}, {1000, 1000, 2}, {0, 0, 2}} {
		give(100, 50, c.px, c.py)
		if size, err := b.Size(); err != nil || size != (tui.Size{W: 100, H: 50}) || b.CellAspect() != c.want {
			t.Errorf("%d by %d pixels: %v, %v, shape %v, want %v", c.px, c.py, size, err, b.CellAspect(), c.want)
		}
	}
}

// TestAnotherShapeOfTheSameCellsIsAResize: the size is looked at again as the terminal gets the focus. A
// font that has changed the shape of the cells alone is told as a resize, and nothing changed is not.
func TestAnotherShapeOfTheSameCellsIsAResize(t *testing.T) {
	master, slave := openBlockingPTY(t)
	go func() { _, _ = io.Copy(io.Discard, master) }()
	give := func(px uint16) {
		t.Helper()
		if err := unix.IoctlSetWinsize(int(master.Fd()), unix.TIOCSWINSZ, &unix.Winsize{Col: 100, Row: 50, Xpixel: px, Ypixel: 1000}); err != nil {
			t.Fatal(err)
		}
	}
	give(900)
	b, err := Open(WithTTY(slave, slave), WithProbeTimeout(50*time.Millisecond), WithoutAltScreen())
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Stop() })
	next := func() tui.Event {
		t.Helper()
		select {
		case ev := <-b.Events():
			return ev
		case <-time.After(5 * time.Second):
			t.Fatal("no event came")
			return nil
		}
	}
	in := tui.Event(tui.FocusEvent{Gained: true, Terminal: true})
	focus := func() {
		t.Helper()
		if _, err := master.WriteString("\x1b[I"); err != nil {
			t.Fatal(err)
		}
	}
	focus()
	if _, err := master.WriteString("x"); err != nil {
		t.Fatal(err)
	}
	if a, z := next(), next(); a != in || z != tui.Event(tui.KeyEvent{Code: 'x', Text: "x"}) {
		t.Fatalf("%#v and %#v; want the focus, and the key right after it", a, z)
	}
	give(1000)
	focus()
	resize := tui.Event(tui.ResizeEvent{W: 100, H: 50})
	// the size comes first when the input had been quiet for long
	if a, z := next(), next(); !(a == in && z == resize || a == resize && z == in) || b.CellAspect() != 2 {
		t.Errorf("%#v and %#v, shape %v; want the focus, a resize of the same cells, and 2", a, z, b.CellAspect())
	}
}
