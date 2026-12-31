//go:build windows

package term

import (
	"fmt"
	"io"
	"os"
	"unicode/utf16"
	"unicode/utf8"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/yongjohnlee80/golib/errs"
)

// THE CONSOLE'S INPUT, record by record. In VT input mode the console turns each key into the
// characters of its sequence, one key record for each, and among them stand records that carry none: a
// key let go, a focus or a size change. A wait on the handle ends for those too, so a read of the
// character stream after it blocks until somebody types: a program that quit on Enter then stays until
// the next key, for Enter's own release is such a record. And os.File ends a console's stream at Ctrl+Z.
// So the records are read themselves, and nothing else reads this handle.

var (
	kernel32         = windows.NewLazySystemDLL("kernel32.dll")
	readConsoleInput = kernel32.NewProc("ReadConsoleInputW")
	vkKeyScan        = windows.NewLazySystemDLL("user32.dll").NewProc("VkKeyScanW")
)

const (
	waitObject0 = 0x00000000
	waitTimeout = 0x00000102

	keyEvent = 0x0001 // INPUT_RECORD's EventType for a key
	vkSpace  = 0x20
	vkMenu   = 0x12 // Alt: the character of an Alt+numpad code comes as it is let go

	consoleWait  = 100 // ms between two looks at done
	recordsAtime = 256
)

// inputRecord is INPUT_RECORD, with KEY_EVENT_RECORD as its event: the largest of the union.
type inputRecord struct {
	kind    uint16
	_       uint16
	down    int32
	repeat  uint16
	vk      uint16
	scan    uint16
	char    uint16
	control uint32
}

// consoleInput reads a console's characters, until done is closed: what was read of the records, and not
// handed on yet.
type consoleInput struct {
	console windows.Handle
	done    <-chan struct{}
	records [recordsAtime]inputRecord
	left    []byte
	half    rune   // a surrogate pair's first half, whose second has not come
	nul     uint16 // the key that types NUL on this keyboard; 0 is not looked up yet
}

func ttyReader(f *os.File, done <-chan struct{}) io.Reader {
	return &consoleInput{console: windows.Handle(f.Fd()), done: done}
}

// Read waits for console input with a bounded wait, re-checking done between waits, and hands on the
// characters that came. What was read before Stop is this program's, and goes with it: the next program has
// what was not.
func (c *consoleInput) Read(p []byte) (int, error) {
	for {
		select {
		case <-c.done:
			return 0, io.EOF
		default:
		}
		if len(c.left) > 0 {
			n := copy(p, c.left)
			c.left = c.left[n:]
			return n, nil
		}
		ev, err := windows.WaitForSingleObject(c.console, consoleWait)
		if err != nil {
			return 0, err
		}
		switch ev {
		case waitObject0: // a record is there, so the read returns at once
			var n uint32
			ok, _, err := readConsoleInput.Call(uintptr(c.console), uintptr(unsafe.Pointer(&c.records[0])), recordsAtime, uintptr(unsafe.Pointer(&n)))
			if ok == 0 {
				return 0, fmt.Errorf("term: reading the console's input: %w", err)
			}
			c.take(c.records[:n])
		case waitTimeout:
		default:
			return 0, fmt.Errorf("term: console wait returned the undocumented result %d (%w)", ev, errs.ErrFatal)
		}
	}
}

// take adds the characters of rs to what is left.
func (c *consoleInput) take(rs []inputRecord) {
	for _, r := range rs {
		if r.kind != keyEvent || !c.types(r) {
			continue
		}
		for range max(r.repeat, 1) {
			c.add(rune(r.char))
		}
	}
}

// types is whether r carries a character. NUL is one too. The console gives it for Ctrl+Space, Ctrl+2 and
// Ctrl+@ alike, as the key that types NUL on this keyboard (2 on a US one) with Ctrl, seen in Windows
// Terminal and in the console's own window. Ctrl+Space as the keyboard has it is taken too.
func (c *consoleInput) types(r inputRecord) bool {
	switch {
	case r.down == 0:
		return r.vk == vkMenu && r.char != 0
	case r.char != 0:
		return true
	}
	if c.nul == 0 {
		k, _, _ := vkKeyScan.Call(0)
		c.nul = uint16(k)
	}
	const ctrl = 0x0008 | 0x0004 // the right one, the left one
	return r.vk == 0 || (r.vk == c.nul&0xff || r.vk == vkSpace) && r.control&ctrl != 0
}

// add is one UTF-16 unit more. A half that finds no other is U+FFFD.
func (c *consoleInput) add(u rune) {
	if c.half != 0 {
		whole := utf16.DecodeRune(c.half, u)
		c.half = 0
		c.left = utf8.AppendRune(c.left, whole)
		if whole != utf8.RuneError {
			return
		}
	}
	if u >= 0xd800 && u < 0xdc00 {
		c.half = u
		return
	}
	c.left = utf8.AppendRune(c.left, u) // a second half alone: U+FFFD
}
