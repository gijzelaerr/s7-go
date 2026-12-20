package s7

import "fmt"

// Partner (peer-to-peer) frames: BSEND/BRCV data units and their acknowledgements, and
// USEND frames, as python-snap7's snap7.partner builds them, read strictly as s7-lean's
// Partner model reads them.

// BsendUnit is one BSEND data unit. The first unit of a block has Sequence 0 and carries
// the length of the whole block in BlockLength; the following ones carry the sequence
// number the receiver acknowledged with and no length (BlockLength -1).
type BsendUnit struct {
	PDURef      uint16
	Sequence    byte
	DURef       byte
	Last        bool
	RID         uint32
	BlockLength int
	Payload     []byte
}

// EncodeBsend writes a BSEND data unit (Partner._build_partner_data_pdu).
func EncodeBsend(u BsendUnit) ([]byte, error) {
	spec := concat([]byte{0x12, 0x06, 0x13, 0x00}, be32(u.RID))
	if u.Sequence == 0 {
		if u.BlockLength < 0 || u.BlockLength > 0xFFFF {
			return nil, invalidArgument("the first data unit needs a block length")
		}
		spec = append(spec, be16(uint16(u.BlockLength))...)
	} else if u.BlockLength >= 0 {
		return nil, invalidArgument("only the first data unit carries a block length")
	}
	if len(spec)+len(u.Payload) > 0xFFFF-4 {
		return nil, invalidArgument("data unit of %d bytes is too long", len(u.Payload))
	}
	data := concat([]byte{0xFF, 0x09}, be16(uint16(len(spec)+len(u.Payload))), spec, u.Payload)
	last := byte(1)
	if u.Last {
		last = 0
	}
	params := []byte{0x00, 0x01, 0x12, 0x08, 0x12, 0x46, 0x01, u.Sequence, u.DURef, last, 0x00, 0x00}
	return concat([]byte{0x32, 0x07, 0, 0}, be16(u.PDURef), be16(12), be16(uint16(len(data))), params, data), nil
}

func be32(v uint32) []byte { return []byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)} }

func val16(b []byte) int { return int(b[0])<<8 | int(b[1]) }

func hasPrefix(b, p []byte) bool {
	if len(b) < len(p) {
		return false
	}
	for i := range p {
		if b[i] != p[i] {
			return false
		}
	}
	return true
}

// DecodeBsend reads a BSEND data unit, checking every constant and length.
func DecodeBsend(b []byte) (BsendUnit, error) {
	if len(b) < 10 || !hasPrefix(b, []byte{0x32, 0x07, 0, 0}) {
		return BsendUnit{}, decodeError(0, "not a USERDATA frame")
	}
	if val16(b[6:]) != 12 {
		return BsendUnit{}, decodeError(6, "parameter length")
	}
	dataLen := val16(b[8:])
	rest := b[10:]
	if len(rest) != 12+dataLen {
		return BsendUnit{}, decodeError(8, "section lengths")
	}
	if len(rest) < 24 || !hasPrefix(rest, []byte{0x00, 0x01, 0x12, 0x08, 0x12, 0x46, 0x01}) || rest[10] != 0 || rest[11] != 0 ||
		rest[12] != 0xFF || rest[13] != 0x09 || !hasPrefix(rest[16:], []byte{0x12, 0x06, 0x13, 0x00}) {
		return BsendUnit{}, decodeError(10, "not a BSEND data frame")
	}
	if val16(rest[14:])+4 != dataLen {
		return BsendUnit{}, decodeError(24, "data length")
	}
	if rest[9] > 1 {
		return BsendUnit{}, decodeError(19, "last-unit flag")
	}
	u := BsendUnit{PDURef: uint16(val16(b[4:])), Sequence: rest[7], DURef: rest[8], Last: rest[9] == 0,
		RID: uint32(val16(rest[20:]))<<16 | uint32(val16(rest[22:])), BlockLength: -1}
	tail := rest[24:]
	if u.Sequence == 0 {
		if len(tail) < 2 {
			return BsendUnit{}, decodeError(34, "first data unit without a block length")
		}
		u.BlockLength = val16(tail)
		tail = tail[2:]
	}
	u.Payload = append([]byte{}, tail...)
	return u, nil
}

// PartnerAck acknowledges a BSEND data unit.
type PartnerAck struct {
	PDURef    uint16
	Sequence  byte
	ErrorCode uint16
}

// EncodePartnerAck writes an acknowledgement (Partner._build_partner_ack).
func EncodePartnerAck(a PartnerAck) []byte {
	return concat([]byte{0x32, 0x07, 0, 0}, be16(a.PDURef), []byte{0x00, 0x0C, 0x00, 0x04,
		0x00, 0x01, 0x12, 0x08, 0x12, 0x86, 0x01, a.Sequence, 0x00, 0x00}, be16(a.ErrorCode), []byte{0x0A, 0, 0, 0})
}

// DecodePartnerAck reads an acknowledgement exactly as EncodePartnerAck writes it.
func DecodePartnerAck(b []byte) (PartnerAck, error) {
	if len(b) == 26 {
		a := PartnerAck{PDURef: uint16(val16(b[4:])), Sequence: b[17], ErrorCode: uint16(val16(b[20:]))}
		if want := EncodePartnerAck(a); string(want) == string(b) {
			return a, nil
		}
	}
	return PartnerAck{}, decodeError(0, "not a BSEND acknowledgement")
}

// UsendFrame is a USEND frame: one to four data blocks, unacknowledged.
type UsendFrame struct {
	PDURef uint16
	RID    uint32
	Items  [][]byte
}

// EncodeUsend writes a USEND frame (Partner._build_partner_data_pdu_u).
func EncodeUsend(f UsendFrame) ([]byte, error) {
	if len(f.Items) < 1 || len(f.Items) > 4 {
		return nil, invalidArgument("a USEND frame carries one to four data blocks")
	}
	data := concat([]byte{0xFF, 0x02}, be16(uint16(len(f.Items))))
	for i, x := range f.Items {
		if len(x) >= 8192 {
			return nil, invalidArgument("data block of %d bytes is too long", len(x))
		}
		data = append(append(data, concat([]byte{0x00, 0x04}, be16(uint16(len(x)*8)))...), x...)
		if i < len(f.Items)-1 && len(x)%2 == 1 {
			data = append(data, 0)
		}
	}
	if len(data) > 0xFFFF {
		return nil, invalidArgument("USEND data too long")
	}
	return concat([]byte{0x32, 0x07, 0, 0}, be16(f.PDURef), be16(10), be16(uint16(len(data))),
		[]byte{0x00, 0x01, 0x12, 0x06, 0x13, 0x00}, be32(f.RID), data), nil
}

// DecodeUsend reads a USEND frame, checking every constant, length and fill byte.
func DecodeUsend(b []byte) (UsendFrame, error) {
	head := []byte{0x00, 0x01, 0x12, 0x06, 0x13, 0x00}
	if len(b) < 24 || !hasPrefix(b, []byte{0x32, 0x07, 0, 0}) || !hasPrefix(b[10:], head) || b[20] != 0xFF || b[21] != 0x02 {
		return UsendFrame{}, decodeError(0, "not a USEND frame")
	}
	if val16(b[6:]) != 10 {
		return UsendFrame{}, decodeError(6, "parameter length")
	}
	rest := b[24:]
	if len(rest)+4 != val16(b[8:]) {
		return UsendFrame{}, decodeError(8, "data length")
	}
	count := val16(b[22:])
	if count < 1 || count > 4 {
		return UsendFrame{}, decodeError(22, "one to four data blocks")
	}
	f := UsendFrame{PDURef: uint16(val16(b[4:])), RID: uint32(val16(b[16:]))<<16 | uint32(val16(b[18:]))}
	for n := count; n > 0; n-- {
		if len(rest) < 4 || rest[0] != 0x00 || rest[1] != 0x04 {
			return UsendFrame{}, decodeError(len(b)-len(rest), "not a USEND data block")
		}
		bits := val16(rest[2:])
		if bits%8 != 0 {
			return UsendFrame{}, decodeError(len(b)-len(rest), "a length that is not whole bytes")
		}
		rest = rest[4:]
		if len(rest) < bits/8 {
			return UsendFrame{}, decodeError(len(b)-len(rest), "data block too short")
		}
		x := append([]byte{}, rest[:bits/8]...)
		rest = rest[bits/8:]
		f.Items = append(f.Items, x)
		switch {
		case n == 1:
			if len(rest) != 0 {
				return UsendFrame{}, decodeError(len(b)-len(rest), "bytes after the last data block")
			}
		case len(x)%2 == 1:
			if len(rest) < 1 || rest[0] != 0 {
				return UsendFrame{}, decodeError(len(b)-len(rest), "missing fill byte")
			}
			rest = rest[1:]
		}
	}
	return f, nil
}

// bsendChunks splits a block as Partner.b_send does: the first data unit carries first
// bytes, the others rest bytes.
func bsendChunks(first, rest int, data []byte) [][]byte {
	if len(data) <= first {
		return [][]byte{data}
	}
	out := [][]byte{data[:first]}
	data = data[first:]
	for len(data) > rest && rest > 0 {
		out = append(out, data[:rest])
		data = data[rest:]
	}
	return append(out, data)
}

func nextPartnerSequence(c int) int {
	c = (c + 1) % 256
	if c == 0 {
		c = 1
	}
	return c
}

// bsendReceiver reassembles BSEND data units as Partner._b_recv_loop.
type bsendReceiver struct {
	fragmented bool
	acc        []byte
	total      int
	counter    int
}

// PartnerReceived is what a partner received: a BSEND block (one item) or a USEND frame.
type PartnerReceived struct {
	RID   uint32
	USend bool
	Items [][]byte
}

// step takes one frame. It returns the sequence number to acknowledge a BSEND unit with
// (ack false for USEND), and the finished block or frame when there is one.
func (r *bsendReceiver) step(frame []byte) (seq byte, ack bool, done *PartnerReceived, err error) {
	u, err := DecodeBsend(frame)
	if err != nil {
		f, uerr := DecodeUsend(frame)
		if uerr != nil {
			return 0, false, nil, fmt.Errorf("%w (and not a USEND frame: %v)", err, uerr)
		}
		if r.fragmented {
			return 0, false, nil, protocolError("Received u_send data during a fragmented `bsend` reception")
		}
		return 0, false, &PartnerReceived{RID: f.RID, USend: true, Items: f.Items}, nil
	}
	seq = u.Sequence
	if u.Sequence == 0 {
		r.counter = nextPartnerSequence(r.counter)
		seq = byte(r.counter)
		r.total = max(u.BlockLength, 0)
	}
	if u.Last {
		received, reassembled := u.Payload, r.acc
		if r.fragmented {
			received = append(append([]byte{}, r.acc...), u.Payload...)
			reassembled = received
		}
		switch {
		case r.fragmented && r.total != len(received):
			return 0, false, nil, protocolError("Incorrect bsend-lenght")
		case len(reassembled) > 65534 || len(received) > 65534:
			return 0, false, nil, protocolError("Received b_send data too long (>65534 bytes)")
		case r.total < len(reassembled):
			return 0, false, nil, protocolError("Received b_send data too long (>announced length)")
		}
		r.acc = reassembled
		return seq, true, &PartnerReceived{RID: u.RID, Items: [][]byte{received}}, nil
	}
	r.acc = append(r.acc, u.Payload...)
	r.fragmented = true
	switch {
	case len(r.acc) > 65534 || len(u.Payload) > 65534:
		return 0, false, nil, protocolError("Received b_send data too long (>65534 bytes)")
	case r.total < len(r.acc):
		return 0, false, nil, protocolError("Received b_send data too long (>announced length)")
	}
	return seq, true, nil, nil
}

// PartnerReceiveTrace runs Partner.Receive's reassembly over frames, starting from the
// sequence counter counter, without IO: the block or USEND frame received (nil if the
// frames end first), the acknowledgements sent and the final counter. It exists for
// conformance testing.
func PartnerReceiveTrace(counter int, frames [][]byte) (*PartnerReceived, []PartnerAck, int, error) {
	r := bsendReceiver{counter: counter}
	var acks []PartnerAck
	for _, f := range frames {
		seq, ack, done, err := r.step(f)
		if err != nil {
			return nil, nil, 0, err
		}
		if ack {
			acks = append(acks, PartnerAck{PDURef: uint16(val16(f[4:])), Sequence: seq})
		}
		if done != nil {
			return done, acks, r.counter, nil
		}
	}
	return nil, acks, r.counter, nil
}
