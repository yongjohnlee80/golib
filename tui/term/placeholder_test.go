package term

import (
	"encoding/base64"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yongjohnlee80/golib/tui"
)

// pieceOf is the text of a placeholder for row and col of the image whose number has high.
func pieceOf(row, col int, high byte) string {
	return placeholder + string(placeholderMarks[row]) + string(placeholderMarks[col]) + string(placeholderMarks[high])
}

// cellsOfImage are the updates that draw rows by cols of image id at (x, y).
func cellsOfImage(id uint32, x, y, cols, rows int) []tui.CellUpdate {
	var out []tui.CellUpdate
	for r := range rows {
		for c := range cols {
			out = append(out, tui.CellUpdate{X: x + c, Y: y + r, Cell: tui.Cell{Content: ".", Width: 1, Picture: tui.PicturePiece{ID: id, Row: uint16(r), Col: uint16(c)}}})
		}
	}
	return out
}

func flushed(t *testing.T, s *termScript, diff []tui.CellUpdate) string {
	t.Helper()
	mark := len(s.w.String())
	if err := s.b.Flush(diff); err != nil {
		t.Fatal(err)
	}
	return s.w.String()[mark:]
}

// An image drawn by its cells is sent once, placed without a place, and each cell names its piece, whole
// by itself, in the colour that names the image. A menu over it, and its closing, are cells and nothing
// of the image; a new version is its bytes and its placement, and no cell; another size sends no bytes.
func TestAnImageDrawnByItsCellsOnTheWire(t *testing.T) {
	s := started(t)
	number, low, high := pictureNumber(1001, s.b.em.seed)
	p := tui.ImagePlacement{Image: tui.Image{ID: 1001, PNG: []byte("one"), Version: 1}, Cols: 3, Rows: 2, Cells: true}
	sent := func(png string) string {
		return fmt.Sprintf("\x1b_Ga=d,d=I,q=2,i=%d\x1b\\\x1b_Ga=t,f=100,t=d,q=2,i=%[1]d,m=0;%s\x1b\\", number, base64.StdEncoding.EncodeToString([]byte(png)))
	}
	placed := func(cols, rows int) string {
		return fmt.Sprintf("\x1b_Ga=p,U=1,q=2,i=%d,c=%d,r=%d\x1b\\", number, cols, rows)
	}
	sgr := fmt.Sprintf("\x1b[0;38;5;%dm", low)

	s.b.PlaceImage(p)
	out := flushed(t, s, cellsOfImage(1001, 4, 1, 3, 2))
	cells := "\x1b[2;5H" + sgr + pieceOf(0, 0, high) + pieceOf(0, 1, high) + pieceOf(0, 2, high) +
		"\x1b[3;5H" + pieceOf(1, 0, high) + pieceOf(1, 1, high) + pieceOf(1, 2, high)
	if !strings.Contains(out, cells) || !strings.Contains(out, sent("one")+placed(3, 2)) {
		t.Fatalf("the image and its cells: %q", out)
	}

	menu := []tui.CellUpdate{{X: 5, Y: 1, Cell: tui.Cell{Content: "M", Width: 1}}}
	if out := flushed(t, s, menu); strings.Contains(out, "\x1b_G") || !strings.Contains(out, "M") {
		t.Fatalf("a menu over it: %q", out)
	}
	closed := cellsOfImage(1001, 4, 1, 3, 2)[1:2]
	if out := flushed(t, s, closed); strings.Contains(out, "\x1b_G") || !strings.Contains(out, "\x1b[2;6H"+sgr+pieceOf(0, 1, high)) {
		t.Fatalf("the menu closed: %q", out)
	}

	p.PNG, p.Version = []byte("two"), 2
	s.b.PlaceImage(p)
	if out := flushed(t, s, nil); !strings.Contains(out, sent("two")+placed(3, 2)) || strings.Contains(out, placeholder) {
		t.Fatalf("a new version: %q", out)
	}
	p.Cols = 2
	s.b.PlaceImage(p)
	if out := flushed(t, s, nil); !strings.Contains(out, fmt.Sprintf("\x1b_Ga=d,d=i,q=2,i=%d\x1b\\", number)+placed(2, 2)) || strings.Contains(out, "a=t") {
		t.Fatalf("another size: %q", out)
	}
	s.b.DeleteImage(1001)
	freed := fmt.Sprintf("\x1b_Ga=d,d=I,q=2,i=%d\x1b\\", number)
	if out := flushed(t, s, nil); !strings.Contains(out, freed) {
		t.Fatalf("its delete: %q", out)
	}
	s.b.PlaceImage(p)
	flushed(t, s, nil)
	mark := len(s.w.String())
	if err := s.b.Stop(); err != nil {
		t.Fatal(err)
	}
	if out := s.w.String()[mark:]; !strings.Contains(out, freed) {
		t.Fatalf("teardown leaves it: %q", out)
	}
}

// The text after a picture has its own colours again, and a cell whose image is seen through keeps the
// background that was painted there.
func TestACellAfterAPictureHasItsOwnColours(t *testing.T) {
	s := started(t)
	diff := cellsOfImage(1001, 0, 0, 1, 1)
	diff[0].Cell.Attrs.BG = tui.CellColor{Kind: tui.CellColorANSI256, Index: 99}
	diff = append(diff, tui.CellUpdate{X: 1, Cell: tui.Cell{Content: "t", Width: 1}})
	_, low, _ := pictureNumber(1001, s.b.em.seed)
	out := flushed(t, s, diff)
	if !strings.Contains(out, fmt.Sprintf("\x1b[0;38;5;%d;48;5;99m%s", low, placeholder)) || !strings.Contains(out, "\x1b[0mt") {
		t.Fatalf("%q", out)
	}
}

// Each number fits what a placeholder carries, and no two of a program's images share one; the marks
// are those of the protocol, each once.
func TestTheNumbersOfPictures(t *testing.T) {
	for _, seed := range []byte{0, 7, 253} {
		seen := map[uint32]bool{}
		for id := uint32(1001); id < 1001+240*254; id++ {
			n, low, high := pictureNumber(id, seed)
			if low < pictureLow || high == 0 || n != uint32(high)<<24|uint32(low) || seen[n] {
				t.Fatalf("image %d, seed %d: %#x (%d, %d), seen before: %v", id, seed, n, low, high, seen[n])
			}
			seen[n] = true
		}
	}
	marks := slices.Clone(placeholderMarks[:])
	if marks[0] != 0x0305 || marks[1] != 0x030d || marks[296] != 0x1d244 {
		t.Errorf("the marks begin %#x, %#x and end %#x", marks[0], marks[1], marks[296])
	}
	slices.Sort(marks)
	if n := len(slices.Compact(marks)); n != tui.PictureCellsMost {
		t.Errorf("%d different marks, want %d", n, tui.PictureCellsMost)
	}
}

// A terminal draws images by their cells only when it refuses a virtual placement under a parent, and
// draws images at all. Behind tmux the terminal outside may answer after tmux has answered the fence,
// and is waited for a moment; one that says nothing holds the start up no longer.
func TestProbePictureCells(t *testing.T) {
	const ok, no = "\x1b_Gi=31;OK\x1b\\", "\x1b_Gi=32;"
	const fence = "\x1b[?62c"
	in := map[string]string{"TMUX": "/tmp/tmux-1/default,1,0"}
	for _, c := range []struct {
		name, replies string
		env           map[string]string
		want          bool
	}{
		{"kitty", ok + no + "EINVAL:Put command creating a virtual placement cannot refer to a parent\x1b\\" + fence, nil, true},
		{"ghostty", ok + no + "EINVAL: virtual placement cannot refer to a parent\x1b\\" + fence, nil, true},
		{"one that places it", ok + no + "OK\x1b\\" + fence, nil, false},
		{"one that misses the parent", ok + no + "ENOPARENT:no such parent\x1b\\" + fence, nil, false},
		{"one that says nothing", ok + fence, nil, false},
		{"one that draws no images", "\x1b_Gi=31;EINVAL:bad\x1b\\" + no + "EINVAL:bad\x1b\\" + fence, nil, false},
		{"behind tmux, before the fence", ok + no + "EINVAL:x\x1b\\" + fence, in, true},
		{"behind tmux, after the fence", fence + ok + no + "EINVAL:x\x1b\\", in, true},
		{"behind tmux, silent", fence, in, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := newScript(t, WithEnv(func(k string) (string, bool) { v, ok := c.env[k]; return v, ok }), WithProbeTimeout(time.Second))
			s.respond(c.replies)
			begun := time.Now()
			if err := s.start(t.Context()); err != nil {
				t.Fatal(err)
			}
			if took := time.Since(begun); took > 900*time.Millisecond {
				t.Errorf("the start took %v", took)
			}
			if got := s.b.Capabilities().PictureCells; got != c.want {
				t.Errorf("PictureCells = %v, want %v", got, c.want)
			}
			out := s.w.String()
			before := da1Fence
			if c.env != nil {
				before = "\x1b[?1049h" // tmux passes nothing on in the moment after it
			}
			for _, q := range append([]string{graphicsQuery}, cellsQuery...) {
				if q := passthrough(q, c.env != nil); strings.Count(out, q) != 1 || strings.Index(out, q) > strings.Index(out, before) {
					t.Errorf("the question %q is not asked once, before %q", q, before)
				}
			}
		})
	}
}
