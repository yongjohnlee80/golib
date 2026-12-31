package term

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/yongjohnlee80/golib/tui"
	"github.com/yongjohnlee80/golib/tui/pty"
)

// asConsoleProgram has this test binary be a program on a console of its own: it says each key it is told
// of, and stops at "q" or Enter. "twice" has it start anew then, as the program that takes its place.
const asConsoleProgram = "GOLIB_TERM_TEST_CONSOLE"

func TestMain(m *testing.M) {
	if how := os.Getenv(asConsoleProgram); how != "" {
		runs := 1
		if how == "twice" {
			runs = 2
		}
		for i := range runs {
			if err := consoleProgram(i + 1); err != nil {
				fmt.Println("failed:", err)
				os.Exit(1)
			}
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func consoleProgram(run int) error {
	b, err := Open(WithoutAltScreen(), WithProbeTimeout(200*time.Millisecond))
	if err != nil {
		return err
	}
	if err := b.Start(context.Background()); err != nil {
		return err
	}
	fmt.Printf("ready%d.", run)
	for ev := range b.Events() {
		k, ok := ev.(tui.KeyEvent)
		if !ok {
			continue
		}
		if k.Code == tui.KeyEnter || k.Text == "q" {
			time.Sleep(300 * time.Millisecond) // a program does something before it stops: its reader waits again by then
			at := time.Now()
			err := b.Stop()
			fmt.Printf("stopped%d after %v.", run, time.Since(at) < 2*time.Second)
			return err
		}
		fmt.Printf("key(%s%x%v).", k.Text, k.Code, k.Mods&tui.ModCtrl != 0)
	}
	return fmt.Errorf("the events ended: %w", b.Err())
}

type console struct {
	*pty.PTY
	t    *testing.T
	said chan string
	all  strings.Builder
}

func onConsole(t *testing.T, how string) *console {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	p, err := pty.Start(pty.Cmd{Path: exe, Env: append(os.Environ(), asConsoleProgram+"="+how), Rows: 24, Cols: 200})
	if err != nil {
		t.Fatal(err)
	}
	c := &console{PTY: p, t: t, said: make(chan string, 1024)}
	t.Cleanup(func() { _ = p.Close() })
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := p.Read(buf)
			c.said <- string(buf[:n])
			if err != nil {
				return
			}
		}
	}()
	return c
}

func (c *console) types(s string) {
	c.t.Helper()
	if _, err := c.Write([]byte(s)); err != nil {
		c.t.Fatal(err)
	}
}

func (c *console) says(what string) {
	c.t.Helper()
	late := time.After(20 * time.Second)
	for !strings.Contains(c.all.String(), what) {
		select {
		case s := <-c.said:
			c.all.WriteString(s)
		case <-late:
			c.t.Fatalf("no %q in\n%q", what, c.all.String())
		}
	}
}

// TestAKeyLetGoIsNoInput: a program that stops on a key is over at once, though the console still has that
// key's release for it; nobody has to type again.
func TestAKeyLetGoIsNoInput(t *testing.T) {
	// each key as Windows Terminal sends it: ESC [ key ; scan ; char ; down ; control ; repeat _
	for name, key := range map[string]string{"enter": "\x1b[13;28;13;%d;0;1_", "a letter": "\x1b[81;16;113;%d;0;1_"} {
		t.Run(name, func(t *testing.T) {
			c := onConsole(t, "once")
			c.says("ready1.")
			c.types(fmt.Sprintf(key, 1))
			time.Sleep(100 * time.Millisecond) // a finger's: let go at once, the console drops it with the key
			c.types(fmt.Sprintf(key, 0))
			c.says("stopped1 after true.")
		})
	}
}

// TestCtrlZIsAKey, and not the end of the input, as os.File has it on a console; text beyond one UTF-16
// unit, and one paste beyond a read's size, come whole.
func TestCtrlZIsAKey(t *testing.T) {
	c := onConsole(t, "once")
	c.says("ready1.")
	c.types("\x1a")
	c.says(fmt.Sprintf("key(%x%v).", 'z', true))
	for _, key := range []string{"32;57;0", "32;57;32", "50;3;0"} { // Ctrl+Space, as terminals say it, and Ctrl+2: both NUL
		c.types("\x1b[" + key + ";1;8;1_\x1b[" + key + ";0;8;1_")
		c.says(fmt.Sprintf("key(%x%v).", ' ', true))
		c.all.Reset()
	}
	c.types("한")
	c.says(fmt.Sprintf("key(한%x", '한'))
	c.types("😀")
	c.says(fmt.Sprintf("key(😀%x", '😀'))
	c.types("q")
	c.says("stopped1 after true.")
}

// TestWhatIsTypedNextIsTheNextPrograms: keys typed after the one that ended a program reach the one that
// takes its place on the console.
func TestWhatIsTypedNextIsTheNextPrograms(t *testing.T) {
	c := onConsole(t, "twice")
	c.says("ready1.")
	c.types("\r")
	c.says("stopped1 after true.")
	c.types("x")
	c.says(fmt.Sprintf("key(x%x", 'x'))
	c.types("q")
	c.says("stopped2 after true.")
}

// TestTheRecordsCharacters: which records carry a character, and what is made of halves.
func TestTheRecordsCharacters(t *testing.T) {
	const down = 1
	c := &consoleInput{nul: 0x0332} // Ctrl+Shift+2's key, as on a US keyboard
	c.take([]inputRecord{
		{kind: keyEvent, down: down, repeat: 1, vk: 'A', char: 'a'},
		{kind: keyEvent, vk: 'A', char: 'a'},     // let go
		{kind: 0x0010, down: down, char: 'f'},    // a focus change
		{kind: 0x0002, down: down, char: 'm'},    // the mouse
		{kind: 0x0004, down: down, char: 'w'},    // the size
		{kind: keyEvent, down: down, vk: vkMenu}, // Alt alone
		{kind: keyEvent, down: down, vk: 0x32},   // 2, which types nothing here without Ctrl
		{kind: keyEvent, vk: vkMenu, char: 'é'},  // Alt+0233, as Alt is let go
		{kind: keyEvent, down: down, repeat: 3, char: '-'},
		{kind: keyEvent, down: down, vk: 0x32, control: 0x0008},    // NUL
		{kind: keyEvent, down: down, vk: vkSpace, control: 0x0004}, // Ctrl+Space as the keyboard has it
		{kind: keyEvent, down: down, char: 0xd83d},
	})
	if got, want := string(c.left), "aé---\x00\x00"; got != want {
		t.Errorf("read %q, want %q", got, want)
	}
	c.take([]inputRecord{{kind: keyEvent, down: down, char: 0xde00}, {kind: keyEvent, down: down, char: 0xde00}, {kind: keyEvent, down: down, char: 0xd83d}, {kind: keyEvent, down: down, char: 'b'}})
	if got, want := string(c.left), "aé---\x00\x00😀\ufffd\ufffdb"; got != want {
		t.Errorf("read %q, want %q", got, want)
	}
}
