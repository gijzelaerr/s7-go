package s7

import (
	"errors"
	"fmt"
	"io"
	"sync"
)

// PPI is the S7-200 serial bus. python-snap7's snap7.ppi frames S7 PDUs in the PROFIBUS
// FDL telegrams SD1, SD2, SD3 and the short acknowledgement SC; this follows it and s7-lean's
// Ppi and PpiExchange models. The serial port is the caller's: any io.ReadWriter set to
// 8E1 whose reads return (0, nil) or an error after the read timeout.

// PPI frame types (start delimiters).
const (
	PPISC  byte = 0xE5
	PPISD1 byte = 0x10
	PPISD2 byte = 0x68
	PPISD3 byte = 0xA2
)

// PPIFrame is a decoded PPI frame.
type PPIFrame struct {
	Type        byte // PPISC, PPISD1, PPISD2 or PPISD3
	Destination byte
	Source      byte
	Control     byte
	Payload     []byte
}

func ppiChecksum(body []byte) byte {
	var s byte
	for _, b := range body {
		s += b
	}
	return s
}

func ppiStations(destination, source int) error {
	if destination < 0 || destination > 126 || source < 0 || source > 126 {
		return invalidArgument("PPI station address must be between 0 and 126")
	}
	return nil
}

func ppiControl(control int) error {
	if control < 0 || control > 255 {
		return invalidArgument("bytes must be in range(0, 256)")
	}
	return nil
}

// EncodePPISD1 writes an SD1 frame (no payload).
func EncodePPISD1(destination, source, control int) ([]byte, error) {
	if err := ppiStations(destination, source); err != nil {
		return nil, err
	}
	if err := ppiControl(control); err != nil {
		return nil, err
	}
	body := []byte{byte(destination), byte(source), byte(control)}
	return concat([]byte{PPISD1}, body, []byte{ppiChecksum(body), 0x16}), nil
}

// EncodePPISD2 writes an SD2 frame with a payload of at most 246 bytes.
func EncodePPISD2(destination, source, control int, payload []byte) ([]byte, error) {
	if err := ppiStations(destination, source); err != nil {
		return nil, err
	}
	if err := ppiControl(control); err != nil {
		return nil, err
	}
	if len(payload)+3 > 249 {
		return nil, invalidArgument("SD2 body exceeds the 249-byte limit")
	}
	body := concat([]byte{byte(destination), byte(source), byte(control)}, payload)
	le := byte(len(body))
	return concat([]byte{PPISD2, le, le, PPISD2}, body, []byte{ppiChecksum(body), 0x16}), nil
}

// EncodePPISD3 writes an SD3 frame with exactly 8 payload bytes.
func EncodePPISD3(destination, source, control int, payload []byte) ([]byte, error) {
	if err := ppiStations(destination, source); err != nil {
		return nil, err
	}
	if len(payload) != 8 {
		return nil, invalidArgument("SD3 payload must contain exactly 8 bytes")
	}
	if err := ppiControl(control); err != nil {
		return nil, err
	}
	body := concat([]byte{byte(destination), byte(source), byte(control)}, payload)
	return concat([]byte{PPISD3}, body, []byte{ppiChecksum(body), 0x16}), nil
}

func ppiFinish(t byte, body []byte, k, e byte) (PPIFrame, error) {
	if e != 0x16 {
		return PPIFrame{}, decodeError(0, "Invalid PPI end delimiter")
	}
	if k != ppiChecksum(body) {
		return PPIFrame{}, decodeError(0, "Invalid PPI frame checksum")
	}
	if len(body) < 3 {
		return PPIFrame{}, decodeError(0, "PPI frame body is too short")
	}
	f := PPIFrame{Type: t, Destination: body[0], Source: body[1], Control: body[2]}
	if t != PPISD1 {
		f.Payload = append([]byte{}, body[3:]...)
	}
	return f, nil
}

// DecodePPIFrame reads exactly one frame, as python-snap7's decode_frame: delimiters,
// lengths and the checksum are checked, station addresses are not.
func DecodePPIFrame(b []byte) (PPIFrame, error) {
	if len(b) == 0 {
		return PPIFrame{}, decodeError(0, "Empty PPI frame")
	}
	rest := b[1:]
	split := func(r []byte) ([]byte, byte, byte, bool) {
		if len(r) < 2 {
			return nil, 0, 0, false
		}
		return r[:len(r)-2], r[len(r)-2], r[len(r)-1], true
	}
	switch b[0] {
	case PPISC:
		if len(rest) != 0 {
			return PPIFrame{}, decodeError(1, "SC acknowledgement must be exactly one byte")
		}
		return PPIFrame{Type: PPISC}, nil
	case PPISD1, PPISD3:
		want := 3
		if b[0] == PPISD3 {
			want = 11
		}
		body, k, e, ok := split(rest)
		if !ok || len(body) != want {
			return PPIFrame{}, decodeError(0, "SD1 frame must be 6 bytes and SD3 frame 14 bytes")
		}
		return ppiFinish(b[0], body, k, e)
	case PPISD2:
		if len(rest) < 3 {
			return PPIFrame{}, decodeError(0, "SD2 frame is too short")
		}
		if rest[0] != rest[1] || rest[2] != PPISD2 {
			return PPIFrame{}, decodeError(1, "Invalid SD2 repeated length or delimiter")
		}
		body, k, e, ok := split(rest[3:])
		if !ok || len(body) != int(rest[0]) {
			return PPIFrame{}, decodeError(1, "SD2 length mismatch")
		}
		return ppiFinish(PPISD2, body, k, e)
	}
	return PPIFrame{}, decodeError(0, "Unknown PPI start delimiter")
}

// PPITransport exchanges S7 PDUs with one S7-200 station over a serial port, as
// python-snap7's PPITransport.
type PPITransport struct {
	Port         io.ReadWriter
	Station      int // the S7-200's address, 2 by default in python-snap7
	LocalStation int // this master's address
	Retries      int // at least 1
	mu           sync.Mutex
}

// NewPPITransport makes a transport with python-snap7's defaults: station 2, master 0,
// three retries.
func NewPPITransport(port io.ReadWriter) *PPITransport {
	return &PPITransport{Port: port, Station: 2, LocalStation: 0, Retries: 3}
}

// errPPITimeout marks a read that ran out of bytes; protocol errors are ErrProtocol.
var errPPITimeout = fmt.Errorf("%w: timeout while reading PPI frame", ErrConnection)

func (t *PPITransport) readExact(n int) ([]byte, error) {
	buf := make([]byte, n)
	got := 0
	for got < n {
		k, err := t.Port.Read(buf[got:])
		got += k
		if k == 0 || err != nil {
			if got == n {
				break
			}
			if err != nil && !errors.Is(err, io.EOF) && !isTimeoutErr(err) {
				return nil, fmt.Errorf("%w: %v", ErrConnection, err)
			}
			return nil, errPPITimeout
		}
	}
	return buf, nil
}

func isTimeoutErr(err error) bool {
	var te interface{ Timeout() bool }
	return errors.As(err, &te) && te.Timeout()
}

func (t *PPITransport) readFrame() (PPIFrame, error) {
	start, err := t.readExact(1)
	if err != nil {
		return PPIFrame{}, err
	}
	var more []byte
	switch start[0] {
	case PPISC:
		return PPIFrame{Type: PPISC}, nil
	case PPISD1:
		more, err = t.readExact(5)
	case PPISD3:
		more, err = t.readExact(13)
	case PPISD2:
		var prefix []byte
		if prefix, err = t.readExact(3); err != nil {
			return PPIFrame{}, err
		}
		if prefix[0] != prefix[1] || prefix[2] != PPISD2 {
			return PPIFrame{}, protocolError("Invalid SD2 repeated length or delimiter")
		}
		if more, err = t.readExact(int(prefix[0]) + 2); err != nil {
			return PPIFrame{}, err
		}
		more = append(prefix, more...)
	default:
		return PPIFrame{}, protocolError("Unknown PPI start delimiter: 0x%02x", start[0])
	}
	if err != nil {
		return PPIFrame{}, err
	}
	return DecodePPIFrame(append(start, more...))
}

func (t *PPITransport) write(frame []byte) error {
	n, err := t.Port.Write(frame)
	if err != nil {
		return fmt.Errorf("%w: PPI serial write: %v", ErrConnection, err)
	}
	if n != len(frame) {
		return connectionError("Short PPI serial write (%d/%d bytes)", n, len(frame))
	}
	return nil
}

// Exchange sends one S7 PDU to the station and returns its reply: the request in an SD2
// frame (sent again after a read error, up to Retries times), the station's E5
// acknowledgement, then SD1 polls until the station answers with an SD2 frame.
func (t *PPITransport) Exchange(pdu []byte) ([]byte, error) {
	request, err := EncodePPISD2(t.Station, t.LocalStation, 0x6C, pdu)
	if err != nil {
		return nil, err
	}
	if t.Retries < 1 {
		return nil, invalidArgument("retries must be at least 1")
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	for attempt := 0; attempt < t.Retries; attempt++ {
		if err := t.write(request); err != nil {
			return nil, err
		}
		ack, err := t.readFrame()
		if err != nil {
			if attempt+1 == t.Retries {
				return nil, err
			}
			continue
		}
		if ack.Type != PPISC {
			return nil, protocolError("Expected E5 acknowledgement after PPI request")
		}
		break
	}
	control := 0x5C
	poll, _ := EncodePPISD1(t.Station, t.LocalStation, control)
	if err := t.write(poll); err != nil {
		return nil, err
	}
	for i := 0; i < 2*t.Retries; i++ {
		f, err := t.readFrame()
		if errors.Is(err, ErrProtocol) {
			continue // a corrupt frame can precede a good one already buffered
		}
		if err != nil {
			return nil, err
		}
		switch {
		case f.Type == PPISC:
			control ^= 0x5C ^ 0x7C
			poll, _ := EncodePPISD1(t.Station, t.LocalStation, control)
			if err := t.write(poll); err != nil {
				return nil, err
			}
			continue
		case f.Type != PPISD2:
			return nil, protocolError("Expected SD2 PPI response")
		case int(f.Destination) != t.LocalStation || int(f.Source) != t.Station:
			return nil, protocolError("Unexpected PPI response addresses: %d -> %d", f.Source, f.Destination)
		}
		return f.Payload, nil
	}
	return nil, connectionError("PPI response was not available after polling")
}

// PPIArea is an S7-200 memory area.
type PPIArea int

// The S7-200 areas.
const (
	PPIAreaS PPIArea = iota
	PPIAreaSM
	PPIAreaAI
	PPIAreaAQ
	PPIAreaI
	PPIAreaQ
	PPIAreaM
	PPIAreaV
	PPIAreaC
	PPIAreaT
)

// ppiAreaSpec is _area_spec: the wire area, DB number and word length.
func ppiAreaSpec(a PPIArea) (byte, uint16, byte) {
	switch a {
	case PPIAreaV:
		return 0x84, 1, 0x02
	case PPIAreaAI:
		return 0x06, 0, 0x04
	case PPIAreaAQ:
		return 0x07, 0, 0x04
	case PPIAreaC:
		return 0x1E, 0, 0x1E
	case PPIAreaT:
		return 0x1F, 0, 0x1F
	case PPIAreaS:
		return 0x03, 0, 0x02
	case PPIAreaSM:
		return 0x05, 0, 0x02
	case PPIAreaI:
		return 0x81, 0, 0x02
	case PPIAreaQ:
		return 0x82, 0, 0x02
	}
	return 0x83, 0, 0x02
}

func ppiItemSize(wordLen byte) int {
	if wordLen == 0x02 {
		return 1
	}
	return 2
}

func ppiStartFits(start, count int, wordLen byte) bool {
	if wordLen == 0x1E || wordLen == 0x1F {
		return start >= 0 && start+count-1 <= 0xFFFFFF
	}
	return start >= 0 && start <= 0x1FFFFF && start+count*ppiItemSize(wordLen)-1 <= 0x1FFFFF
}

func ppiAddressSpec(area PPIArea, start, count int) []byte {
	code, db, wordLen := ppiAreaSpec(area)
	address := start * 8
	if wordLen == 0x1E || wordLen == 0x1F {
		address = start
	}
	return concat([]byte{0x0A, 0x10, wordLen}, be16(uint16(count)), be16(db),
		[]byte{code, byte(address >> 16), byte(address >> 8), byte(address)})
}

// EncodePPIReadRequest is the S7 PDU PPIClient.read_area sends for count items (bytes, or
// 16-bit words for AI, AQ, C and T) from start, for a PDU length of pdu.
func EncodePPIReadRequest(reference uint16, area PPIArea, start, count, pdu int) ([]byte, error) {
	_, _, wordLen := ppiAreaSpec(area)
	switch {
	case count < 1:
		return nil, invalidArgument("count must be at least 1")
	case count > pdu || count*ppiItemSize(wordLen)+18 > pdu:
		return nil, invalidArgument("PPI read exceeds the negotiated PDU size")
	case !ppiStartFits(start, count, wordLen):
		return nil, invalidArgument("start out of range")
	}
	return concat([]byte{0x32, 0x01, 0, 0}, be16(reference), []byte{0x00, 0x0E, 0x00, 0x00, 0x04, 0x01, 0x12},
		ppiAddressSpec(area, start, count)), nil
}

// EncodePPIWriteRequest is the S7 PDU PPIClient.write_area sends.
func EncodePPIWriteRequest(reference uint16, area PPIArea, start int, data []byte, pdu int) ([]byte, error) {
	_, _, wordLen := ppiAreaSpec(area)
	size := ppiItemSize(wordLen)
	switch {
	case len(data) == 0 || len(data)%size != 0:
		return nil, invalidArgument("data length must be a non-zero multiple of the item size")
	case len(data)+35 > pdu:
		return nil, invalidArgument("PPI write exceeds the negotiated PDU size")
	case !ppiStartFits(start, len(data)/size, wordLen):
		return nil, invalidArgument("start out of range")
	}
	return concat([]byte{0x32, 0x01, 0, 0}, be16(reference), []byte{0x00, 0x0E}, be16(uint16(4+len(data))),
		[]byte{0x05, 0x01, 0x12}, ppiAddressSpec(area, start, len(data)/size),
		[]byte{0x00, 0x04}, be16(uint16(len(data)*8)), data), nil
}

// PPIClient reads and writes an S7-200 over a PPITransport, as python-snap7's PPIClient.
type PPIClient struct {
	transport *PPITransport
	mu        sync.Mutex
	ref       uint16
	pdu       int
}

// ConnectPPI negotiates the PDU length with the station (at most 246, what an SD2 frame
// carries).
func ConnectPPI(t *PPITransport) (*PPIClient, error) {
	c := &PPIClient{transport: t, pdu: 240}
	ref := c.nextRef()
	req, err := EncodeSetupCommunication(ref, SetupCommunication{MaxAmqCaller: 1, MaxAmqCallee: 1, PDULength: 240})
	if err != nil {
		return nil, err
	}
	resp, err := c.exchange(req)
	if err != nil {
		return nil, err
	}
	setup, err := DecodeSetupCommunication(ref, resp)
	if err != nil {
		return nil, err
	}
	c.pdu = min(int(setup.PDULength), 246)
	return c, nil
}

func (c *PPIClient) nextRef() uint16 {
	c.ref++
	return c.ref
}

func (c *PPIClient) exchange(req []byte) (Response, error) {
	reply, err := c.transport.Exchange(req)
	if err != nil {
		return Response{}, err
	}
	return DecodeResponse(reply)
}

// PDULength is the negotiated PDU length.
func (c *PPIClient) PDULength() int { return c.pdu }

// ReadArea reads count items from start: bytes for S, SM, I, Q, M and V, 16-bit words for
// AI, AQ, C and T.
func (c *PPIClient) ReadArea(area PPIArea, start, count int) ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	ref := c.nextRef()
	req, err := EncodePPIReadRequest(ref, area, start, count, c.pdu)
	if err != nil {
		return nil, err
	}
	r, err := c.exchange(req)
	if err != nil {
		return nil, err
	}
	if err := r.checkItemCount(ref, FunctionReadArea, 1, "read"); err != nil {
		return nil, err
	}
	_, _, wordLen := ppiAreaSpec(area)
	want := count * ppiItemSize(wordLen)
	d := r.Data
	if len(d) < 4 {
		return nil, decodeError(ackHeaderSize+2, "read item is truncated")
	}
	if d[0] != returnCodeOK {
		return nil, &PLCError{Operation: "read", Code: uint16(d[0])}
	}
	declared := int(d[2])<<8 | int(d[3])
	switch d[1] {
	case 0x04, 0x05:
		if declared != want*8 {
			return nil, decodeError(ackHeaderSize+4, "Read response declared length does not match requested size")
		}
	case 0x03, 0x06, 0x07, 0x09:
		if declared != want {
			return nil, decodeError(ackHeaderSize+4, "Read response declared length does not match requested size")
		}
	default:
		return nil, decodeError(ackHeaderSize+3, "Invalid read response transport size")
	}
	if len(d)-4 != want {
		return nil, decodeError(ackHeaderSize+6, fmt.Sprintf("Read response size mismatch: expected %d bytes, received %d", want, len(d)-4))
	}
	return append([]byte{}, d[4:]...), nil
}

// WriteArea writes data from start (a whole number of items, see ReadArea).
func (c *PPIClient) WriteArea(area PPIArea, start int, data []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	ref := c.nextRef()
	req, err := EncodePPIWriteRequest(ref, area, start, data, c.pdu)
	if err != nil {
		return err
	}
	r, err := c.exchange(req)
	if err != nil {
		return err
	}
	rs, err := DecodeWriteResponse(ref, 1, r)
	if err != nil {
		return err
	}
	return rs[0].Err()
}

// VRead reads bytes of V memory (DB 1 on the wire).
func (c *PPIClient) VRead(start, size int) ([]byte, error) { return c.ReadArea(PPIAreaV, start, size) }

// VWrite writes bytes of V memory.
func (c *PPIClient) VWrite(start int, data []byte) error { return c.WriteArea(PPIAreaV, start, data) }

// ReadPPIFrame reads one frame from a serial port, as PPITransport._read_frame: a
// timeout (the port ran out of bytes) is ErrConnection, anything else ErrProtocol.
func ReadPPIFrame(port io.Reader) (PPIFrame, error) {
	t := PPITransport{Port: readOnly{port}}
	return t.readFrame()
}

type readOnly struct{ io.Reader }

func (readOnly) Write(p []byte) (int, error) { return 0, errors.New("read only") }
