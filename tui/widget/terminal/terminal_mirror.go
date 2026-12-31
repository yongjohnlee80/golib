package terminal

import (
	"fmt"

	"github.com/yongjohnlee80/golib/tui"
	"github.com/yongjohnlee80/golib/tui/vt"
)

// TerminalMirror is a [TerminalProcess] whose screen is kept elsewhere: by a host that
// holds the program while nobody watches, and shows it to the Terminal in frames. The
// Terminal then follows that screen rather than keep one of its own:
//
//   - It answers none of the program's questions: the screen's keeper does, once.
//   - Its size is a wish. Resize asks for it, and the Terminal's screen changes at
//     the TerminalFrameSize that comes in its place among the output.
//   - A TerminalFrameScreen takes the place of all that was shown.
//
// Its Read is not used. Close lets go of the program or hangs it up, as the process
// means it.
type TerminalMirror interface {
	TerminalProcess
	// Next waits for the next frame. After the last it returns an error, io.EOF when
	// the program has ended or was let go; Wait then has the code. The Terminal is done
	// with a frame's Bytes when it calls Next again.
	Next() (TerminalFrame, error)
}

// TerminalFrameKind says what a TerminalFrame is.
type TerminalFrameKind uint8

const (
	// TerminalFrameOutput is what the program wrote, after what came before.
	TerminalFrameOutput TerminalFrameKind = iota
	// TerminalFrameScreen begins anew: Bytes draw a screen of Rows by Cols, as
	// [vt.Screen.Snapshot] writes it. It is the first frame.
	TerminalFrameScreen
	// TerminalFrameSize is that the screen changed to Rows by Cols here.
	TerminalFrameSize
)

// TerminalFrame is one piece of what a TerminalMirror shows.
type TerminalFrame struct {
	Kind       TerminalFrameKind
	Rows, Cols int
	Bytes      []byte
}

// maxMirrorSize bounds a mirrored screen's rows and columns: its cells are made at once.
const maxMirrorSize = 4096

// follow shows a mirror's frames, in their order, until its last. gen is the Terminal's
// program they belong to. Off the UI loop, whose queue keeps the order.
func (t *Terminal) follow(app *tui.App, m TerminalMirror, gen int, write func([]byte) error) error {
	for {
		f, err := m.Next()
		if err != nil {
			return err
		}
		if f.Kind != TerminalFrameOutput && (f.Rows < 1 || f.Cols < 1 || f.Rows > maxMirrorSize || f.Cols > maxMirrorSize) {
			return fmt.Errorf("terminal: a mirrored screen of %d by %d", f.Rows, f.Cols)
		}
		switch f.Kind {
		case TerminalFrameOutput:
			if err := write(f.Bytes); err != nil {
				return err
			}
		case TerminalFrameScreen:
			// Drawn here and shown whole: a full scrollback takes longer than a frame may.
			scr := t.screenOf(f.Rows, f.Cols)
			scr.Write(f.Bytes)
			app.Update(func() {
				if gen == t.gen {
					t.replaceScreen(scr)
				}
			})
		case TerminalFrameSize:
			app.Update(func() {
				if gen == t.gen {
					t.scr.Resize(f.Rows, f.Cols)
					t.normal.clamp(t)
					t.MarkDirty()
				}
			})
		default:
			return fmt.Errorf("terminal: a frame of kind %d", f.Kind)
		}
	}
}

// replaceScreen shows scr in place of the screen. A view of the scrollback keeps its
// distance from the end, where the two are the same text.
func (t *Terminal) replaceScreen(scr *vt.Screen) {
	before := t.lineCount()
	t.scr = scr
	if t.mode == TerminalNormal {
		d := t.lineCount() - before
		t.normal.top += d
		t.normal.line += d
		t.normal.aLine += d
		t.normal.dropped = scr.Dropped()
	}
	t.drawn()
}
