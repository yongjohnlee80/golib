package terminal

import (
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/yongjohnlee80/golib/tui/widget/core"

	"github.com/yongjohnlee80/golib/errs"

	"github.com/yongjohnlee80/golib/tui/pty"
)

// The Terminal's process supervision: starting its program (one generation at a time), stopping
// and shutting down, the exit and the output it ingests.

// TerminalSignaler is a [TerminalProcess] that can signal its program's process group. *pty.PTY
// is one; a process that is not cannot be signalled.
type TerminalSignaler interface {
	Signal(sig os.Signal) error
}

// ErrTerminalSignalUnsupported means the Terminal's process is no [TerminalSignaler].
var ErrTerminalSignalUnsupported = errs.Sentinel(errs.ErrUnsupported, "terminal process cannot be signalled")

// Signal sends sig to the running program's process group, as kill -SIG -pgid does: SIGCONT resumes
// a program that stopped itself, such as a CLI suspended by its own Ctrl+Z with no shell to fg it.
// It refuses with ErrTerminalNotRunning when no program is running, and with
// ErrTerminalSignalUnsupported when the process cannot be signalled. On the UI loop.
func (t *Terminal) Signal(sig os.Signal) error {
	if !t.Running() {
		return ErrTerminalNotRunning
	}
	s, ok := t.proc.(TerminalSignaler)
	if !ok {
		return ErrTerminalSignalUnsupported
	}
	return s.Signal(sig)
}

// Start runs the program, unless it is running. Before the mount it runs
// once the Terminal is mounted. After an exit it starts a new one, below
// what the last one left on the screen. A start that fails says so on the
// screen and returns the error; Enter or i in the Terminal, or another
// Start, tries again. The program is started on the UI loop, which waits for
// it: StartAsync starts it off the loop.
func (t *Terminal) Start() error {
	t.procMu.Lock()
	shuttingDown := t.shutdown != nil
	t.procMu.Unlock()
	if shuttingDown {
		return ErrTerminalShutdown
	}
	if t.running || t.starting != nil {
		return nil
	}
	ctx := t.Context()
	if ctx == nil || !t.alive {
		t.pending = true
		return nil
	}
	proc, err := t.cfg.start(t.startCmd())
	return t.land(proc, err)
}

// startCmd is the program to start, at the terminal's size.
func (t *Terminal) startCmd() pty.Cmd {
	env := append(os.Environ(), t.cfg.env...)
	env = append(env, "TERM=xterm-256color", "COLORTERM=truecolor")
	return pty.Cmd{Path: t.cfg.path, Args: t.cfg.args, Env: env, Dir: t.cfg.dir, Rows: t.rows, Cols: t.cols}
}

// land takes a start's outcome on the UI loop: a failure said on the screen, or proc adopted as
// the running program, its output read and its exit awaited. Start and StartAsync share it.
func (t *Terminal) land(proc TerminalProcess, err error) error {
	err, _ = t.landAs(proc, err)
	return err
}

// landAs is land, with the cleanup error of a program a shutdown overtook, closed here: a start
// in flight hands it to the shutdown that joins it (landFlight).
func (t *Terminal) landAs(proc TerminalProcess, err error) (landErr, cleanErr error) {
	if err != nil {
		// A failed start ends like an exit: it says so on the screen, and
		// Enter or i tries again, whoever asked for this start.
		err = fmt.Errorf("terminal: %w", err)
		t.procMu.Lock()
		t.lifecycle = inactiveTerminalStopResult(err)
		t.procMu.Unlock()
		t.exited = true
		t.report(err)
		return err, nil
	}
	ctx := t.Context()
	gen := t.gen + 1
	in := newInputQueue(proc)
	wr := core.NewBufferWriter(func(b []byte) {
		if gen == t.gen { // hidden or not: the screen keeps taking output
			t.ingest(b)
		}
	})
	lifecycle := newTerminalStopResult(proc, gen, in, wr)
	t.procMu.Lock()
	if t.shutdown != nil {
		// shut down since the spawn began (StartAsync's, off the loop): the program is closed,
		// never adopted, or the shutdown, which joined the lifetimes it saw, would miss it
		t.procMu.Unlock()
		in.close()
		wr.Close()
		return ErrTerminalShutdown, closeLate(proc)
	}
	kept := t.lifetimes[:0]
	for _, old := range t.lifetimes {
		select {
		case <-old.Done():
			if old.completion.err != nil {
				kept = append(kept, old)
			}
		default:
			kept = append(kept, old)
		}
	}
	t.lifetimes = append(kept, lifecycle)
	t.lifecycle = lifecycle
	t.procMu.Unlock()
	t.gen = gen
	t.proc = proc
	t.resizer = &ptyResizer{proc: proc}
	mirror, mirrored := proc.(TerminalMirror)
	if !mirrored && t.mirrored.Load() { // the next program finds a screen of the Terminal's own size
		t.scr.Resize(t.rows, t.cols)
	}
	t.mirrored.Store(mirrored)
	t.running, t.exited = true, false
	if mirrored {
		t.resizer.resize(t.rows, t.cols) // its size is its keeper's, until it is asked for ours
	}
	t.in, t.wr = in, wr
	wr.Bind(ctx.App())
	app := ctx.App()
	t.pumps.Add(1)
	go func() {
		defer t.pumps.Done()
		write := func(b []byte) error {
			_, err := wr.Write(b)
			return err
		}
		if mirrored {
			err := t.follow(app, mirror, gen, write)
			if errors.Is(err, core.ErrClosed) {
				return // stopped or unmounted
			}
			if !errors.Is(err, io.EOF) {
				_ = proc.Close() // its keeper is gone, or speaks another language: let go of
			}
		} else {
			buf := make([]byte, 32<<10)
			for {
				n, err := proc.Read(buf)
				if n > 0 && write(buf[:n]) != nil {
					return // stopped or unmounted
				}
				if err != nil {
					break
				}
			}
		}
		code, _ := proc.Wait()
		lifecycle.cleanup(nil) // cleanup also runs if exit cannot be posted to an ended loop
		app.Update(func() {
			if gen == t.gen {
				t.exitWith(code)
			}
		})
	}()
	t.MarkDirty()
	return nil, nil
}

// Stop hangs the program up. It returns at once; the hang-up and its grace
// period run off the UI loop.
func (t *Terminal) Stop() { t.StopWithResult() }

// StopWithResult requests hang-up on the UI loop and returns immediately. The
// generation handle survives repeated calls, natural exit and restart. Before
// mount, it cancels pending Start. Never-started and failed-start outcomes have
// Started false, with StartError distinguishing them; neither needs cleanup.
func (t *Terminal) StopWithResult() *TerminalStopResult {
	t.pending = false
	t.cancelStart() // a start in flight never lands: its program, when it comes, is closed
	t.flushPrefix()
	r := t.CleanupResult()
	if !t.running {
		return r
	}
	t.gen++ // output/exit callbacks are invalidated, not the result's immutable generation
	t.running = false
	t.wr.Close()
	r.cleanup(t.in.finish())
	t.MarkDirty()
	return r
}

// CleanupResult observes the current attempt without requesting Stop. Obtain
// it on the UI loop, or after App.Done; its Wait/Done methods are concurrent-safe.
func (t *Terminal) CleanupResult() *TerminalStopResult {
	t.procMu.Lock()
	if t.lifecycle == nil {
		t.lifecycle = inactiveTerminalStopResult(nil)
	}
	r := t.lifecycle
	t.procMu.Unlock()
	return r
}

// ShutdownWithResult is safe on the UI loop or after App.Done. It uses captured
// lifecycle records, never mutating loop-owned fields concurrently with decl
// destruction. It joins active and already-closing generations off-loop. A caller
// can retain the result and observe it after component destruction.
func (t *Terminal) ShutdownWithResult() *TerminalShutdownResult {
	t.procMu.Lock()
	if t.shutdown != nil {
		r := t.shutdown
		t.procMu.Unlock()
		return r
	}
	// a start in flight is cancelled and joined too, boundedly: a spawn that never returns must not
	// hold the shutdown for ever (startOutGrace)
	t.shutdown = joinTerminalCleanup(append([]*TerminalStopResult(nil), t.lifetimes...))
	if flights := t.cancelFlightsLocked(); len(flights) > 0 {
		// joined only when one is out: with none, the result is done as soon as its generations
		// are (at once with none), which a never-started tab's removal counts on
		t.shutdown = joinShutdowns(append([]*TerminalShutdownResult{t.shutdown}, flights...))
	}
	r := t.shutdown
	t.procMu.Unlock()
	return r
}

// endWithApp hangs the program up once the App has ended (the loop is
// gone, so this runs on the watcher's goroutine).
func (t *Terminal) endWithApp() {
	t.ShutdownWithResult()
}

func (t *Terminal) exitWith(code int) {
	t.running, t.exited, t.exitCode = false, true, code
	t.wr.Close()
	t.in.close()
	t.procMu.Lock()
	r := t.lifecycle
	t.procMu.Unlock()
	if r != nil {
		r.cleanup(nil)
	}
	t.prefix = false
	t.scr.Write(fmt.Appendf(nil, "\r\n[process exited %d]", code))
	if t.cfg.onExit != nil {
		t.cfg.onExit(code)
	}
	t.MarkDirty()
}

// report shows a start failure on the screen, where the program would be.
func (t *Terminal) report(err error) {
	t.scr.Write([]byte("\r\n[" + err.Error() + "]"))
	t.MarkDirty()
}

func (t *Terminal) ingest(b []byte) {
	t.scr.Write(b)
	t.drawn()
}

// drawn is what follows a change of what the screen shows.
func (t *Terminal) drawn() {
	if title := t.scr.Title(); title != t.title {
		t.title = title
		if t.cfg.onTitle != nil {
			t.cfg.onTitle(title)
		}
	}
	t.normal.follow(t)
	t.MarkDirty()
}
