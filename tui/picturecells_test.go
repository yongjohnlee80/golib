package tui

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/yongjohnlee80/golib/tui/style"
)

// imageBox is a box that reports an image over its whole rect.
type imageBox struct {
	*box
	img Image
}

func (b *imageBox) Image() (Image, bool) { return b.img, b.img.ID != 0 }

// startPictures runs root on a terminal that draws images, by their cells or not.
func startPictures(t *testing.T, root Component, w, h int, cells bool) *harness {
	t.Helper()
	return startOn(t, root, w, h, Capabilities{KittyGraphics: TriYes, PictureCells: cells})
}

func startOn(t *testing.T, root Component, w, h int, caps Capabilities) *harness {
	t.Helper()
	tb := NewTestBackend(w, h, WithTestCapabilities(caps))
	return runApp(t, NewApp(root, WithBackend(tb), WithMinFrameInterval(0)), tb)
}

// pieces draws the grid: an image's cell as the last digits of its row and column, any other as its
// text.
func (h *harness) pieces() string {
	h.t.Helper()
	h.sync()
	var b strings.Builder
	for _, row := range h.tb.Snapshot() {
		for _, c := range row {
			if p := c.Picture; p.ID != 0 {
				fmt.Fprintf(&b, "%d%d", p.Row%10, p.Col%10)
			} else {
				b.WriteString(c.Content + c.Content)
			}
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func (h *harness) waitPieces(when, want string) {
	h.t.Helper()
	got := ""
	waitFor(h.t, when, func() bool { got = h.pieces(); return got == want || h.t.Failed() })
	if got != want {
		h.t.Fatalf("%s:\n%s\nwant\n%s", when, got, want)
	}
}

// Each cell of an image shows its own piece, and what is painted over the image later, of any shape,
// takes the pieces' place. When it goes, they are back. The image is told to the backend once, and
// neither a menu over it, nor a move, nor a part of it out of sight is a reason to tell it again.
func TestAnImagesCellsGiveWayToWhatIsPaintedOverThem(t *testing.T) {
	pic := Image{ID: 77, PNG: []byte("png"), Version: 1}
	img, menu, note := &imageBox{&box{fill: "."}, pic}, &box{fill: "M"}, &box{fill: "N"}
	root := &box{fill: "-", rects: []Rect{{X: 1, Y: 0, W: 5, H: 3}, {X: 2, Y: 1, W: 2, H: 1}, {X: 4, Y: 2, W: 2, H: 1}}}
	root.Add(img, menu, note)
	h := startPictures(t, root, 7, 4, true)
	h.waitPieces("a menu and a notice over it", ""+
		"--0001020304--\n"+
		"--10MMMM1314--\n"+
		"--202122NNNN--\n"+
		"--------------\n")
	once := map[uint32]ImagePlacement{77: {Image: pic, Cols: 5, Rows: 3, Cells: true}}
	h.waitImages(once)
	place := func(rects ...Rect) {
		h.onLoop(func() { root.rects = rects; root.ctx.RequestLayout() })
	}
	none := Rect{X: 0, Y: 3, W: 1, H: 1}
	quiet := func(when string) {
		h.t.Helper()
		h.onLoop(func() {
			if n := len(h.tb.images.ops); n != 0 {
				t.Errorf("%s: %d image commands latched", when, n)
			}
		})
		h.waitImages(once)
	}
	place(Rect{X: 1, Y: 0, W: 5, H: 3}, none, none)
	h.waitPieces("nothing over it", ""+
		"--0001020304--\n"+
		"--1011121314--\n"+
		"--2021222324--\n"+
		"NN------------\n")
	quiet("the menu closed")
	place(Rect{X: 2, Y: 1, W: 5, H: 3}, none, none)
	h.waitPieces("moved, its last row under the edge of nothing", ""+
		"--------------\n"+
		"----0001020304\n"+
		"----1011121314\n"+
		"NN--2021222324\n")
	quiet("moved")
	place(Rect{X: -2, Y: -1, W: 5, H: 3}, none, none)
	h.waitPieces("partly out of sight", ""+
		"121314--------\n"+
		"222324--------\n"+
		"--------------\n"+
		"NN------------\n")
	quiet("partly out of sight")
	place(Rect{X: 1, Y: 0, W: 4, H: 2}, none, none) // another size is another placement
	h.waitImages(map[uint32]ImagePlacement{77: {Image: pic, Cols: 4, Rows: 2, Cells: true}})
}

// What the component painted under its image stays the cells' text, for whoever reads them; a wide
// character there is none, as each cell shows a piece of its own.
func TestAnImagesCellsKeepTheirText(t *testing.T) {
	root := &box{rects: []Rect{{W: 4, H: 1}, {X: 4, W: 1, H: 1}}}
	root.Add(&wideUnderImage{&imageBox{&box{}, Image{ID: 5, PNG: []byte("x"), Version: 1}}}, &box{fill: "-"}) // one painted after it, beside it
	h := startPictures(t, root, 5, 1, true)
	h.waitPieces("its pieces", "00010203--\n")
	row := h.tb.Snapshot()[0]
	for x, want := range []string{"a", " ", " ", "b"} {
		if row[x].Content != want || row[x].Width != 1 {
			t.Errorf("cell %d: %q, %d wide; want %q, 1", x, row[x].Content, row[x].Width, want)
		}
	}
}

// A wide character of what lies under an image, half of it beside the image: that half is a blank of its
// own, on either side.
func TestHalfAWideCharacterBesideAnImageIsBlank(t *testing.T) {
	for _, c := range []struct {
		name  string
		at    Rect
		want  string
		blank int
	}{
		{"its right half", Rect{W: 2, H: 1}, "0001  bb\n", 2},
		{"its left half", Rect{X: 2, W: 2, H: 1}, "aa  0001\n", 1},
	} {
		root := &box{rects: []Rect{{W: 4, H: 1}, c.at}}
		root.Add(&wideUnderImage{&imageBox{&box{}, Image{}}}, &imageBox{&box{}, Image{ID: 5, PNG: []byte("x"), Version: 1}})
		h := startPictures(t, root, 4, 1, true)
		h.waitPieces(c.name, c.want)
		if got := h.tb.Snapshot()[0][c.blank]; got.Content != " " || got.Width != 1 {
			t.Errorf("%s: %q, %d wide; want a blank", c.name, got.Content, got.Width)
		}
	}
}

// wideUnderImage paints "a", a wide character and "b" beneath its image.
type wideUnderImage struct{ *imageBox }

func (wideUnderImage) Render(s Surface) {
	s.SetCell(0, 0, "a", style.New())
	s.SetCell(1, 0, "界", style.New())
	s.SetCell(3, 0, "b", style.New())
}

// An image of more rows or columns than a placeholder can name, or one that shows a part of its
// picture only, is placed over its cells as on any terminal.
func TestWhichImagesAreDrawnByTheirCells(t *testing.T) {
	for _, c := range []struct {
		name  string
		w, h  int
		clip  Rect
		cells bool
	}{
		{"297 columns", 297, 2, Rect{}, true},
		{"298 columns", 298, 2, Rect{}, false},
		{"297 rows", 2, 297, Rect{}, true},
		{"298 rows", 2, 298, Rect{}, false},
		{"a part of its picture", 4, 2, Rect{W: 1, H: 1}, false},
	} {
		img := Image{ID: 9, PNG: []byte("x"), Version: 1, Clip: c.clip}
		h := startPictures(t, &imageBox{&box{}, img}, c.w, c.h, true)
		h.waitImages(map[uint32]ImagePlacement{9: {Image: img, Cols: c.w, Rows: c.h, Cells: c.cells}})
		last := h.tb.Snapshot()[c.h-1][c.w-1].Picture
		want := PicturePiece{}
		if c.cells {
			want = PicturePiece{ID: 9, Row: uint16(c.h - 1), Col: uint16(c.w - 1)}
		}
		if last != want {
			t.Errorf("%s: its last cell shows %+v, want %+v", c.name, last, want)
		}
	}
}

// Inside tmux an image placed over its cells lands elsewhere: one that can't be drawn by them isn't
// placed at all, and its component's cells show.
func TestInsideTmuxOnlyImagesDrawnByTheirCells(t *testing.T) {
	part := Image{ID: 8, PNG: []byte("x"), Version: 1, Clip: Rect{W: 1, H: 1}}
	whole := Image{ID: 9, PNG: []byte("x"), Version: 1}
	root := &box{rects: []Rect{{W: 2, H: 1}, {X: 2, W: 2, H: 1}}}
	root.Add(&imageBox{&box{fill: "."}, part}, &imageBox{&box{fill: "."}, whole})
	h := startOn(t, root, 4, 1, Capabilities{PictureCells: true})
	h.waitPieces("one of two", "....0001\n")
	h.waitImages(map[uint32]ImagePlacement{9: {Image: whole, Cols: 2, Rows: 1, Cells: true}})
}

// What an image is made for: the backend's pixels where it knows them, a terminal's shape alone, or
// nothing.
func TestTheShapeOfACell(t *testing.T) {
	ask := func(b Backend, tb *TestBackend) (got float32) {
		h := runApp(t, NewApp(&box{}, WithBackend(b), WithMinFrameInterval(0)), tb)
		h.onLoop(func() { got = h.app.CellAspect() })
		return got
	}
	plain, shaped, sized := NewTestBackend(2, 1), NewTestBackend(2, 1), NewTestBackend(2, 1)
	shaped.SetCellAspect(2.5)
	sized.SetCellAspect(2.5)
	if got := ask(plain, plain); got != 0 {
		t.Errorf("a backend that says nothing: %v", got)
	}
	if got := ask(shaped, shaped); got != 2.5 {
		t.Errorf("a terminal's shape: %v, want 2.5", got)
	}
	if got := ask(pixelBackend{sized}, sized); got != 2 {
		t.Errorf("pixels known: %v, want 2, their shape", got)
	}
}

type pixelBackend struct{ *TestBackend }

func (pixelBackend) CellPixels() CellPixels { return CellPixels{W: 10, H: 20} }

// On a terminal that draws an image over its cells, whatever is written there, the image is taken away
// while anything covers it, and its component's own cells show; then it is back. Elsewhere on the
// screen a menu is no reason.
func TestAnImageIsTakenAwayWhileItIsCovered(t *testing.T) {
	for name, known := range map[string]Tri{"known to draw images": TriYes, "that may": TriUnknown} {
		t.Run(name, func(t *testing.T) {
			pic := Image{ID: 77, PNG: []byte("png"), Version: 1}
			menu := &box{fill: "M"}
			root := &box{fill: "-", rects: []Rect{{X: 1, W: 3, H: 2}, {X: 5, W: 1, H: 1}}}
			root.Add(&imageBox{&box{fill: "."}, pic}, menu)
			h := startOn(t, root, 6, 2, Capabilities{KittyGraphics: known})
			shown := map[uint32]ImagePlacement{77: {Image: pic, X: 1, Cols: 3, Rows: 2}}
			h.waitImages(shown)
			menuAt := func(r Rect) { h.onLoop(func() { root.rects[1] = r; root.ctx.RequestLayout() }) }
			menuAt(Rect{X: 3, Y: 1, W: 2, H: 1})
			h.waitImages(map[uint32]ImagePlacement{})
			h.waitPieces("covered", "--......----\n--....MMMM--\n")
			menuAt(Rect{X: 4, Y: 1, W: 2, H: 1}) // beside it
			h.waitImages(shown)
		})
	}
}

// A terminal is asked nothing and given no views for it: a component that a window would draw natively
// paints its cells, as on any terminal.
func TestPicturesMakeNoNativeViews(t *testing.T) {
	r := reporterBox{&box{fill: "v", view: "view", report: true}}
	h := startPictures(t, r, 2, 1, true)
	h.waitPieces("its cells", "vvvv\n")
	h.onLoop(func() {
		if len(h.app.native.natives) != 0 || h.app.nodes[r.ctx.ID()].drawnNatively {
			t.Errorf("drawn natively on a terminal: %+v", h.app.native.natives)
		}
	})
}

// A menu over a moving picture: each new version is told, its cells stay as they are.
func TestAMovingPictureKeepsItsCells(t *testing.T) {
	img := &imageBox{&box{}, Image{ID: 3, PNG: []byte("1"), Version: 1}}
	menu := &box{fill: "M"}
	root := &box{rects: []Rect{{W: 3, H: 1}, {X: 1, W: 1, H: 1}}}
	root.Add(img, menu)
	h := startPictures(t, root, 3, 1, true)
	h.waitPieces("at first", "00MM02\n")
	before := h.tb.Snapshot()
	for v := uint64(2); v < 5; v++ {
		h.onLoop(func() {
			img.img.PNG, img.img.Version = fmt.Append(nil, v), v
			root.ctx.MarkDirty()
		})
		h.waitImages(map[uint32]ImagePlacement{3: {Image: Image{ID: 3, PNG: fmt.Append(nil, v), Version: v}, Cols: 3, Rows: 1, Cells: true}})
	}
	if after := h.tb.Snapshot(); !reflect.DeepEqual(before, after) {
		t.Fatalf("its cells changed: %v, then %v", before, after)
	}
}

// BenchmarkPaintWithStamps is what noting the paint order costs a frame of 200 by 60 cells.
func BenchmarkPaintWithStamps(b *testing.B) {
	for _, stamping := range []bool{false, true} {
		b.Run(fmt.Sprintf("stamping=%v", stamping), func(b *testing.B) {
			buf := newBuffer(200, 60)
			c := narrow("x")
			for b.Loop() {
				buf.clear()
				buf.stamping = stamping
				if stamping {
					buf.resetStamps()
				}
				for y := range 60 {
					for x := range 200 {
						buf.setCell(x, y, c)
					}
				}
				buf.diff()
			}
		})
	}
}
