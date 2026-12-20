package s7

import (
	"bytes"
	"errors"
	"testing"
)

// fakeS7200 is a serial port with an S7-200 at station 2 behind it: it acknowledges each
// SD2 request with E5, answers the next poll with its reply, and keeps V memory.
type fakeS7200 struct {
	out     []byte
	pending []byte
	v       [256]byte
	polls   int
}

func (f *fakeS7200) Read(p []byte) (int, error) {
	n := copy(p, f.out)
	f.out = f.out[n:]
	return n, nil
}

func (f *fakeS7200) Write(p []byte) (int, error) {
	frame, err := DecodePPIFrame(p)
	if err != nil {
		return 0, err
	}
	switch frame.Type {
	case PPISD2:
		f.out = append(f.out, PPISC)
		f.pending = f.answer(frame.Payload)
	case PPISD1:
		f.polls++
		if f.polls%2 == 1 { // make the master poll twice
			f.out = append(f.out, PPISC)
			break
		}
		reply, _ := EncodePPISD2(0, 2, 0x08, f.pending)
		f.out = append(f.out, reply...)
	}
	return len(p), nil
}

func (f *fakeS7200) answer(req []byte) []byte {
	ref := req[4:6]
	switch req[10] {
	case 0xF0:
		return concat([]byte{0x32, 3, 0, 0}, ref, []byte{0, 8, 0, 0, 0, 0}, req[10:18])
	case FunctionReadArea:
		count, start := int(req[16])<<8|int(req[17]), (int(req[22])<<8|int(req[23]))/8
		return concat([]byte{0x32, 3, 0, 0}, ref, []byte{0, 2}, be16(uint16(4+count)), []byte{0, 0, 4, 1, 0xFF, 4},
			be16(uint16(count*8)), f.v[start:start+count])
	case FunctionWriteArea:
		count, start := int(req[16])<<8|int(req[17]), (int(req[22])<<8|int(req[23]))/8
		copy(f.v[start:], req[28:28+count])
		return concat([]byte{0x32, 3, 0, 0}, ref, []byte{0, 2, 0, 1, 0, 0, 5, 1, 0xFF})
	}
	return nil
}

func TestPPIClient(t *testing.T) {
	port := &fakeS7200{}
	c, err := ConnectPPI(NewPPITransport(port))
	if err != nil {
		t.Fatal(err)
	}
	if c.PDULength() != 240 {
		t.Fatalf("PDU length %d", c.PDULength())
	}
	if err := c.VWrite(10, []byte{1, 2, 3}); err != nil {
		t.Fatal(err)
	}
	got, err := c.VRead(9, 5)
	if err != nil || !bytes.Equal(got, []byte{0, 1, 2, 3, 0}) {
		t.Fatalf("VRead = %x, %v", got, err)
	}
	if _, err := c.ReadArea(PPIAreaAI, 0, 200); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("an oversized read gave %v", err)
	}
}

func TestPPIFrames(t *testing.T) {
	sd2, err := EncodePPISD2(2, 0, 0x6C, []byte{1, 2, 3})
	if err != nil || !bytes.Equal(sd2, []byte{0x68, 6, 6, 0x68, 2, 0, 0x6C, 1, 2, 3, 0x74, 0x16}) {
		t.Fatalf("SD2 = %x, %v", sd2, err)
	}
	f, err := DecodePPIFrame(sd2)
	if err != nil || f.Type != PPISD2 || f.Destination != 2 || !bytes.Equal(f.Payload, []byte{1, 2, 3}) {
		t.Fatalf("decode %+v, %v", f, err)
	}
	sd2[10]++
	if _, err := DecodePPIFrame(sd2); !errors.Is(err, ErrProtocol) {
		t.Fatal("bad checksum accepted")
	}
	if _, err := EncodePPISD1(127, 0, 0x5C); !errors.Is(err, ErrInvalidArgument) {
		t.Fatal("station 127 accepted")
	}
}
