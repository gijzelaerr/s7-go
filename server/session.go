package server

// The ISO connection of python-snap7's Server._handle_client, following s7-lean's
// ServerSession model: one connection request answered with a confirmation, then S7 PDUs
// reassembled from COTP data frames, each answered in one data frame.

type iso struct {
	dstRef   int
	tpduSize byte
	calling  []byte
	called   []byte
}

func parseCR(payload []byte) (iso, bool) {
	if len(payload) < 7 || payload[1] != 0xE0 {
		return iso{}, false
	}
	c := iso{dstRef: val16(payload, 4), tpduSize: 0x0A}
	params := payload[7:]
	for len(params) >= 2 {
		code, n := params[0], int(params[1])
		rest := params[2:]
		if len(rest) < n {
			break
		}
		value := append([]byte{}, rest[:n]...)
		switch code {
		case 0xC0:
			if n == 1 && value[0] >= 7 && value[0] <= 13 {
				c.tpduSize = value[0]
			}
		case 0xC1:
			c.calling = value
		case 0xC2:
			c.called = value
		}
		params = rest[n:]
	}
	return c, true
}

func tpkt(payload []byte) []byte { return cat([]byte{3, 0}, be16(len(payload)+4), payload) }

func tsapParam(code byte, v []byte) []byte {
	if v == nil {
		return nil
	}
	return cat([]byte{code, byte(len(v))}, v)
}

func (c iso) ccBytes() ([]byte, bool) {
	params := cat([]byte{0xC0, 1, c.tpduSize}, tsapParam(0xC1, c.calling), tsapParam(0xC2, c.called))
	if 6+len(params) > 255 {
		return nil, false
	}
	return tpkt(cat([]byte{byte(6 + len(params)), 0xD0}, be16(c.dstRef), be16(1), []byte{0}, params)), true
}

func (c iso) dcBytes() []byte { return tpkt(cat([]byte{5, 0xC0}, be16(c.dstRef), be16(1))) }

const maxReassembled = 1 << 20

func sendFrame(pdu []byte) ([]byte, bool) {
	if len(pdu)+7 > 65535 {
		return nil, false
	}
	return tpkt(cat([]byte{2, 0xF0, 0x80}, pdu)), true
}

// frameSource yields TPKT frames: the payload, or ok false when the stream ends or is
// broken.
type frameSource interface {
	// header returns the next 4 header bytes, or false at the end of the stream.
	next(n int) ([]byte, bool)
}

// readTPKT reads one TPKT frame for the data phase: version 3, length above 4.
func readTPKT(src frameSource, strictLength bool) ([]byte, bool) {
	h, ok := src.next(4)
	if !ok || h[0] != 3 {
		return nil, false
	}
	n := val16(h, 2)
	if n < 4 || (strictLength && n == 4) {
		return nil, false
	}
	return src.next(n - 4)
}

// receivePDU reassembles one PDU from data frames. A disconnect request is answered with
// dc (the bytes to send) and ends the connection, as does anything else unexpected.
func (c iso) receivePDU(src frameSource) (pdu []byte, dc []byte, ok bool) {
	var acc []byte
	for {
		payload, ok := readTPKT(src, true)
		if !ok || len(payload) < 3 {
			return nil, nil, false
		}
		t, eot, fragment := payload[1], payload[2], payload[3:]
		switch {
		case t == 0x80:
			return nil, c.dcBytes(), false
		case t != 0xF0:
			return nil, nil, false
		case len(acc)+len(fragment) > maxReassembled:
			return nil, nil, false
		}
		acc = append(acc, fragment...)
		if eot&0x80 != 0 {
			return acc, nil, true
		}
	}
}

type byteStream struct{ b []byte }

func (s *byteStream) next(n int) ([]byte, bool) {
	if len(s.b) < n {
		s.b = nil
		return nil, false
	}
	out := s.b[:n]
	s.b = s.b[n:]
	return out, true
}

// Session runs one whole client conversation on the bytes the client sends and returns
// what the server sends back and the final CPU state, updating mem. It is the pure model
// of a connection that conformance tests compare with python-snap7's server.
func Session(now Clock, cpu byte, mem []*Area, stream []byte) ([]byte, byte) {
	src := &byteStream{b: stream}
	payload, ok := readTPKT(src, false)
	if !ok {
		return nil, cpu
	}
	c, ok := parseCR(payload)
	if !ok {
		return nil, cpu
	}
	cc, ok := c.ccBytes()
	if !ok {
		return nil, cpu
	}
	out := cc
	s := state{cpu: &cpu, mem: memory(mem), ses: &session{}}
	for {
		pdu, dc, ok := c.receivePDU(src)
		if !ok {
			return append(out, dc...), cpu
		}
		for _, f := range serve(now, s, pdu) {
			b, ok := sendFrame(f)
			if !ok {
				return out, cpu
			}
			out = append(out, b...)
		}
	}
}

// Serve answers a sequence of PDUs on one connection, each with the frames the server
// sends (none, a reply, or a reply and a download request). It is the pure model of the
// job handling, for conformance tests.
func Serve(now Clock, cpu byte, mem []*Area, pdus [][]byte) ([][][]byte, byte) {
	s := state{cpu: &cpu, mem: memory(mem), ses: &session{}}
	out := make([][][]byte, len(pdus))
	for i, pdu := range pdus {
		out[i] = serve(now, s, pdu)
	}
	return out, cpu
}
