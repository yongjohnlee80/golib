package term

import (
	"bytes"
	"encoding/base64"
	"strconv"

	"github.com/yongjohnlee80/golib/tui"
)

// Images by kitty's graphics protocol (https://sw.kovidgoyal.net/kitty/graphics-protocol/): a PNG
// is transmitted and placed in one command (a=T, f=100), over the cells it is given (c, r), the
// part of it shown its clip (x, y, w, h, in its pixels), the cursor left where it was (C=1),
// replies suppressed (q=2), in base64 chunks of at most 4096 bytes (m=1 on every chunk but the
// last). The same version placed again — a new clip, new cells — deletes only the old placement
// (a=d, d=i) and places the bytes the terminal holds (a=p): a scroll sends no image. A new version,
// and a delete, free the image and its data (a=d, d=I). Inside tmux each command is passed through
// to the terminal outside (tmux's allow-passthrough option must be on). A terminal that can draws an
// image by its cells instead (placeholder.go).

const graphicsChunk = 4096

// PlaceImage implements tui.GraphicsBackend: latches a placement for the next Flush.
func (b *Backend) PlaceImage(p tui.ImagePlacement) {
	b.latch(func() { b.images.Place(p) })
}

// DeleteImage implements tui.GraphicsBackend: latches a delete for the next Flush.
func (b *Backend) DeleteImage(id uint32) {
	b.latch(func() { b.images.Delete(id) })
}

// writeImages emits the latched image commands into the frame's buffer.
func (e *emitter) writeImages(ops []tui.ImageOp) {
	if len(ops) == 0 {
		return
	}
	if e.placed == nil {
		e.placed, e.sent = map[uint32]bool{}, map[uint32]uint64{}
	}
	for _, op := range ops {
		if op.Place == nil {
			// whichever way it was drawn
			cells, _, _ := pictureNumber(op.Delete, e.seed)
			e.forget(op.Delete)
			e.forget(cells)
			continue
		}
		p := op.Place
		// drawn the other way until now, the terminal has it under the other number too
		other := p.ID
		if !p.Cells {
			other, _, _ = pictureNumber(p.ID, e.seed)
		}
		e.forget(other)
		held, ok := e.sent[e.number(p)]
		ok = ok && held == p.Version
		switch {
		case p.Cells:
			e.writePicture(p, ok)
		case ok:
			e.writePlacementDelete(&e.buf, p.ID) // the old placement goes; the bytes stay
			e.writeCUP(p.X, p.Y)
			e.writeAPC(&e.buf, "a=p,C=1,q=2,i="+strconv.FormatUint(uint64(p.ID), 10)+placementKeys(p), "")
		default:
			e.writeImageDelete(&e.buf, p.ID) // the old image goes, wherever it was
			e.writeCUP(p.X, p.Y)
			e.writeImagePNG(&e.buf, p)
		}
		e.sent[e.number(p)] = p.Version
		e.penKnown = false // the next cell anchors absolutely
		e.placed[e.number(p)] = true
	}
}

// forget deletes the image that the terminal has under the number n, if it has one.
func (e *emitter) forget(n uint32) {
	if e.placed[n] {
		e.writeImageDelete(&e.buf, n)
	}
	delete(e.placed, n)
	delete(e.sent, n)
}

// placementKeys are a placement's cells, and its clip when it has one.
func placementKeys(p *tui.ImagePlacement) string {
	keys := ",c=" + strconv.Itoa(p.Cols) + ",r=" + strconv.Itoa(p.Rows)
	if c := p.Clip; !c.Empty() {
		keys += ",x=" + strconv.Itoa(c.X) + ",y=" + strconv.Itoa(c.Y) + ",w=" + strconv.Itoa(c.W) + ",h=" + strconv.Itoa(c.H)
	}
	return keys
}

func (e *emitter) writeImageDelete(buf *bytes.Buffer, id uint32) {
	e.writeAPC(buf, "a=d,d=I,q=2,i="+strconv.FormatUint(uint64(id), 10), "")
}

// writePlacementDelete deletes an image's placements and keeps its data.
func (e *emitter) writePlacementDelete(buf *bytes.Buffer, id uint32) {
	e.writeAPC(buf, "a=d,d=i,q=2,i="+strconv.FormatUint(uint64(id), 10), "")
}

func (e *emitter) writeImagePNG(buf *bytes.Buffer, p *tui.ImagePlacement) {
	e.writeChunks(buf, "a=T,f=100,t=d,C=1,q=2,i="+strconv.FormatUint(uint64(p.ID), 10)+placementKeys(p), p.PNG)
}

// writeChunks writes the command ctrl with png's bytes, in chunks.
func (e *emitter) writeChunks(buf *bytes.Buffer, ctrl string, png []byte) {
	data := base64.StdEncoding.EncodeToString(png)
	for first := true; len(data) > 0 || first; first = false {
		n := min(len(data), graphicsChunk)
		chunk := data[:n]
		data = data[n:]
		keys := "m=0"
		if len(data) > 0 {
			keys = "m=1"
		}
		if first {
			keys = ctrl + "," + keys
		}
		e.writeAPC(buf, keys, chunk)
	}
}

// number is the one the terminal knows p's image by: its id, or for one drawn by its cells one that a
// placeholder can carry.
func (e *emitter) number(p *tui.ImagePlacement) uint32 {
	if !p.Cells {
		return p.ID
	}
	n, _, _ := pictureNumber(p.ID, e.seed)
	return n
}

// writePicture sends the image of p, unless the terminal holds it, and says how many cells it is drawn
// by: one that the terminal holds and that has another size is placed anew. Its cells are written as
// cells are (writePiece).
func (e *emitter) writePicture(p *tui.ImagePlacement, held bool) {
	n := e.number(p)
	if held {
		e.writePlacementDelete(&e.buf, n)
	} else {
		e.writeImageDelete(&e.buf, n)
		e.writeChunks(&e.buf, "a=t,f=100,t=d,q=2,i="+strconv.FormatUint(uint64(n), 10), p.PNG)
	}
	e.writeAPC(&e.buf, "a=p,U=1,q=2,i="+strconv.FormatUint(uint64(n), 10)+placementKeys(p), "")
}

// writeAPC writes one graphics command, passed through tmux when inside it.
func (e *emitter) writeAPC(buf *bytes.Buffer, ctrl, payload string) {
	seq := "\x1b_G" + ctrl
	if payload != "" {
		seq += ";" + payload
	}
	seq += "\x1b\\"
	buf.WriteString(passthrough(seq, e.tmux))
}
