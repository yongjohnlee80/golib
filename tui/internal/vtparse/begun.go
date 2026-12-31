package vtparse

import (
	"bytes"
	"strconv"
)

// Begun is the beginning of the sequence or the character the parser is in the
// middle of, nothing in ground: fed to a new parser, it leaves that one where this
// one is, so that what comes next is read there as here. It is written from the
// parser's state, not from what was fed, so it is short however long that was: a
// number is as the parser took it, what a limit dropped is gone, and controls
// obeyed on the way are not in it. A clipboard's text is left out.
func (p *Parser) Begun() []byte {
	switch p.state {
	case sGround:
		return nil
	case sUTF8:
		if p.u8alt {
			return append([]byte{0x1B}, p.u8[:p.u8n]...)
		}
		return append([]byte(nil), p.u8[:p.u8n]...)
	case sEscape:
		return []byte{0x1B}
	case sEscInter:
		return append([]byte{0x1B}, p.inter...)
	case sCSIEntry, sCSIParam, sCSIInter:
		return p.seqBegun('[')
	case sCSIIgnore:
		return []byte("\x1b[0<") // malformed: a marker after a parameter
	case sDCSEntry, sDCSParam, sDCSInter:
		return p.seqBegun('P')
	}
	var b []byte
	data := p.data
	switch p.state {
	case sOSC:
		b = []byte("\x1b]")
		if bytes.HasPrefix(data, clipboardOSC) {
			data = clipboardOSC
		}
	case sDCSPass:
		b = append(p.seqBegun('P'), p.final)
	case sAPC:
		b = []byte("\x1b_")
	case sDCSIgnore:
		b, data = []byte("\x1bP0<"), nil
	case sSOSPMAPC:
		b, data = []byte("\x1bX"), nil
	}
	b = append(b, data...)
	switch {
	case p.c2:
		b = append(b, 0xC2)
	case p.Output && len(data) > 0 && data[len(data)-1] == 0xC2:
		// It was data, and what followed it was dropped; so is this, which says so again.
		if p.state == sOSC {
			b = append(b, '\n')
		} else {
			b = append(b, 0x7F)
		}
	}
	return b
}

// seqBegun is a CSI's or a DCS's beginning: its marker, parameters and intermediates.
func (p *Parser) seqBegun(kind byte) []byte {
	b := []byte{0x1B, kind}
	if p.priv != 0 {
		b = append(b, p.priv)
	}
	for i := 0; p.sawParam && i <= p.iParam; i++ {
		if i > 0 {
			b = append(b, ';')
		}
		parts := int(p.subN[i])
		if i == p.iParam && !p.pDiscard {
			parts = p.iSub + 1
		}
		for j := range parts {
			if j > 0 {
				b = append(b, ':')
			}
			if p.hasVal[i][j] {
				b = strconv.AppendInt(b, int64(p.params[i][j]), 10)
			}
		}
	}
	switch { // past a limit, what comes is dropped until the next parameter, or to the end
	case p.pDiscard:
		b = append(b, ';')
	case p.sDiscard:
		b = append(b, ':')
	}
	return append(b, p.inter...)
}
