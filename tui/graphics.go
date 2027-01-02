package tui

import (
	"bytes"
	"image"
	_ "image/png" // DecodeConfig reads a PNG's size, to crop an image partly hidden
	"slices"
	"sync/atomic"
)

// GRAPHICS — a raster image over a component's cells, on a terminal that draws images (kitty's
// graphics protocol; Capabilities.DrawsImages).
//
// A component never writes to the terminal. It reports the image it wants shown (ImageReporter),
// and the App, after each frame's paint, compares what every VISIBLE reporter wants with what it
// placed last: a new or changed image, or one whose cells moved (a resize, a relayout), is placed
// again; one whose component was hidden, unmounted or reports none any more is deleted. Placements
// ride in the frame's one write, after its cells, through a backend that implements
// GraphicsBackend. On a backend that does not, nothing is placed, and the component's cells
// (whatever it paints there, a fallback) are what shows.
//
// Only the images this program placed are ever deleted: each placement is by its own id.
//
// WHAT COVERS AN IMAGE. A terminal draws an image over its cells, whatever is written there later: a
// menu, a dialog, a notice. So that they show, the App notes the paint order of the cells for such a
// terminal as for a NativeHost (native.go), and:
//   - where the terminal draws an image by its cells (Capabilities.PictureCells), each cell of it that
//     nothing was painted over shows its piece (Cell.Picture), and the image is told to the backend
//     once, without a place (ImagePlacement.Cells);
//   - elsewhere, and for an image that can't be drawn so (more than PictureCellsMost rows or columns,
//     or a Clip of its own), the image is taken away while anything covers it, and its component's
//     cells show. Inside tmux such an image is never placed.

// PictureCellsMost is how many rows or columns an image drawn by its cells may have: a placeholder
// has marks for no more.
const PictureCellsMost = 297

// imagePlacements is the images visible reporters asked for in this frame's paint (frameImages), and
// what the backend was last told to show, by id (placed).
type imagePlacements struct {
	byCells     bool // this frame's images are drawn by their cells
	frameImages []ImagePlacement
	placed      map[uint32]ImagePlacement
	reported    []PlacedImage // an ImagesReporter's images, a buffer noteImage reuses
	// pieces are the cells of this frame's images that are drawn by them
	pieces []picturePart
}

// picturePart is the part shown of an image drawn by its cells: its cells on the screen, the image's
// first cell there (which may lie outside), and its paint order.
type picturePart struct {
	id     uint32
	shown  Rect
	x0, y0 int
	layer  uint32
}

// Image is a raster image a component shows over its cells: PNG bytes, the id the component keeps
// for it (NewImageID), and a version that changes whenever the bytes do. Clip is the part of the
// PNG shown, in its pixels (Qt's Image.sourceClipRect): empty, the whole of it. A change of Clip
// alone places the image again without sending its bytes, so scrolling a large image is cheap.
type Image struct {
	ID      uint32
	PNG     []byte
	Version uint64
	Clip    Rect
}

// ImageReporter is a component that shows an Image over its whole rect. ok=false shows none.
// Consulted after each frame's paint, for a component that is visible.
type ImageReporter interface {
	Component
	Image() (img Image, ok bool)
}

// ImagesReporter is a component that shows several images, each over cells of its own: a page's
// pictures among its text. At is each image's cells, from the component's origin; a part outside
// the component's visible cells is cut off, as a reporter's partly hidden image is, and an image
// wholly outside shows none. Each image keeps its own ID. Consulted after each frame's paint, for
// a component that is visible; dst is a slice to append to, which the App reuses.
type ImagesReporter interface {
	Component
	PlacedImages(dst []PlacedImage) []PlacedImage
}

// PlacedImage is one image of an ImagesReporter, over the cells At of the component.
type PlacedImage struct {
	Image
	At Rect
}

// ImagePlacement is an image placed on the screen, over the cells X, Y to X+Cols, Y+Rows.
type ImagePlacement struct {
	Image
	X, Y, Cols, Rows int
	// Layer and Covered are set for a backend that is also a NativeHost, which composites images
	// and native views in one paint order: Layer is the reporter's paint order this frame, as a
	// NativePlacement's, and Covered the cells in it written after it, which are drawn over the
	// image. Zero and nil on any other backend.
	Layer   uint32
	Covered []Rect
	// Cells: the image is drawn by the cells that name it (Cell.Picture), Cols by Rows of them in
	// all, and has no place of its own: X and Y are 0. Only for Capabilities.PictureCells.
	Cells bool
}

// GraphicsBackend is a Backend that draws images. Both calls are latched: the next Flush writes
// them, in the order made, in the frame's one write.
type GraphicsBackend interface {
	PlaceImage(p ImagePlacement)
	DeleteImage(id uint32)
}

var imageIDs atomic.Uint32

// NewImageID is an image id no other in this process has.
func NewImageID() uint32 { return 1000 + imageIDs.Add(1) }

// noteImage records a visible reporter's image, or a reporter's images, during the paint.
func (a *App) noteImage(n *node) {
	if ir, ok := n.comp.(ImagesReporter); ok {
		a.images.reported = ir.PlacedImages(a.images.reported[:0])
		for _, p := range a.images.reported {
			a.noteImageAt(n, p.Image, p.At.Translate(n.absRect.X, n.absRect.Y))
		}
		return
	}
	ir, ok := n.comp.(ImageReporter)
	if !ok {
		return
	}
	img, ok := ir.Image()
	if !ok {
		return
	}
	a.noteImageAt(n, img, n.absRect)
}

// noteImageAt records img over whole, screen cells of node n: the part of it n's visible cells
// show, cropped to the same part of the picture.
func (a *App) noteImageAt(n *node, img Image, whole Rect) {
	if img.ID == 0 || len(img.PNG) == 0 {
		return
	}
	r := whole.Intersect(n.visRect) // the part that shows: the screen and every ancestor cut it
	if r.Empty() {
		return // not placed: applyImages deletes it, and places it again when it shows again
	}
	if a.images.byCells && img.Clip.Empty() && whole.W <= PictureCellsMost && whole.H <= PictureCellsMost {
		a.images.frameImages = append(a.images.frameImages, ImagePlacement{Image: img, Cols: whole.W, Rows: whole.H, Cells: true})
		a.images.pieces = append(a.images.pieces, picturePart{id: img.ID, shown: r, x0: whole.X, y0: whole.Y, layer: a.buf.order})
		return
	}
	if a.images.byCells && a.backend.Capabilities().KittyGraphics != TriYes {
		return // inside tmux: placed over its cells it would land elsewhere, so they show
	}
	if r != whole {
		// partly hidden (scrolled out of a ScrollView, or past the screen's edge): show the same
		// part of the picture, cropped through its source rect
		src := img.Clip
		if src.Empty() {
			cfg, _, err := image.DecodeConfig(bytes.NewReader(img.PNG))
			if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
				return // no size, so no crop: not placed while it is cut
			}
			src = Rect{W: cfg.Width, H: cfg.Height}
		}
		img.Clip = cropTo(src, whole, r) // never empty: r and src are not, and it rounds outward
	}
	p := ImagePlacement{Image: img, X: r.X, Y: r.Y, Cols: r.W, Rows: r.H}
	if a.buf.stamping {
		p.Layer = a.buf.order // the node's own paint order: noteImage runs before its children
	}
	a.images.frameImages = append(a.images.frameImages, p)
}

// applyImages places what changed since the last frame and deletes what went.
func (a *App) applyImages() {
	g := a.caps.graphics
	want := a.images.frameImages
	a.images.frameImages = a.images.frameImages[:0]
	if g == nil {
		return
	}
	if a.images.placed == nil {
		a.images.placed = map[uint32]ImagePlacement{}
	}
	seen := make(map[uint32]bool, len(want))
	for _, p := range want {
		if a.buf.stamping && !p.Cells {
			p.Covered = a.coveredAfter(Rect{X: p.X, Y: p.Y, W: p.Cols, H: p.Rows}, p.Layer)
			if a.caps.natives == nil { // it would be drawn over what covers it
				if len(p.Covered) > 0 {
					continue
				}
				p.Layer = 0 // the order of a frame, no change of the image
			}
		}
		seen[p.ID] = true
		old, had := a.images.placed[p.ID]
		if had && old.Version == p.Version && old.Clip == p.Clip && old.X == p.X && old.Y == p.Y && old.Cols == p.Cols && old.Rows == p.Rows &&
			old.Layer == p.Layer && old.Cells == p.Cells && slices.Equal(old.Covered, p.Covered) {
			continue
		}
		g.PlaceImage(p)
		a.images.placed[p.ID] = p
	}
	for id := range a.images.placed {
		if !seen[id] {
			g.DeleteImage(id)
			delete(a.images.placed, id)
		}
	}
}

// applyPieces gives each cell of an image drawn by its cells its piece, where nothing was painted
// after the image's component: a cell painted later keeps what it was painted.
func (a *App) applyPieces() {
	for _, p := range a.images.pieces {
		for y := p.shown.Y; y < p.shown.Y+p.shown.H; y++ {
			for x := p.shown.X; x < p.shown.X+p.shown.W; x++ {
				a.buf.setPiece(x, y, p.layer, PicturePiece{ID: p.id, Row: uint16(y - p.y0), Col: uint16(x - p.x0)})
			}
		}
	}
}

// cropTo is the part of src (pixels) that shows when whole, a node's cells, is cut to vis: the same
// fractions of its width and height come off each side, rounded outward to whole pixels. A visible
// cell always keeps the pixels under it, so an image scaled up over many cells (one pixel over a
// whole pane) is never cropped to nothing; a pixel a cut runs through is shown whole, a little
// stretched, rather than dropped.
func cropTo(src, whole, vis Rect) Rect {
	if whole.W <= 0 || whole.H <= 0 || src.Empty() || vis.Empty() {
		return Rect{}
	}
	x0, x1 := cropSpan(src.X, src.W, vis.X-whole.X, vis.X+vis.W-whole.X, whole.W)
	y0, y1 := cropSpan(src.Y, src.H, vis.Y-whole.Y, vis.Y+vis.H-whole.Y, whole.H)
	return Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
}

// cropSpan is the source pixels, from off, of size pixels laid over n cells, under the cells a to b:
// the first one cell a touches, through the last one cell b-1 does. Non-empty whenever a < b.
func cropSpan(off, size, a, b, n int) (lo, hi int) {
	return off + size*a/n, off + (size*b+n-1)/n
}
