package s7

import "fmt"

// S7 header values.
const (
	protocolID      = 0x32
	pduJob          = 0x01
	pduAck          = 0x02
	pduAckData      = 0x03
	pduUserData     = 0x07
	jobHeaderSize   = 10
	ackHeaderSize   = 12
	maxSectionSize  = 65535
	maxItems        = 20
	maxWireAddress  = 0xFFFFFF
	transportBit    = 0x03
	transportByte   = 0x04
	transportInt    = 0x05
	transportReal   = 0x07
	transportOctet  = 0x09
	returnCodeOK    = 0xFF
	addressSpecSize = 12
)

// Function codes of S7 jobs.
const (
	FunctionReadArea        = 0x04
	FunctionWriteArea       = 0x05
	FunctionRequestDownload = 0x1A
	FunctionDownloadBlock   = 0x1B
	FunctionDownloadEnded   = 0x1C
	FunctionStartUpload     = 0x1D
	FunctionUpload          = 0x1E
	FunctionEndUpload       = 0x1F
	FunctionPLCControl      = 0x28
	FunctionPLCStop         = 0x29
	FunctionSetupComm       = 0xF0
)

// Area is a memory area of the PLC.
type Area byte

// The memory areas.
const (
	AreaPE Area = 0x81 // process inputs
	AreaPA Area = 0x82 // process outputs
	AreaMK Area = 0x83 // markers (merkers)
	AreaDB Area = 0x84 // data blocks
	AreaCT Area = 0x1C // counters
	AreaTM Area = 0x1D // timers
)

func (a Area) String() string {
	switch a {
	case AreaPE:
		return "PE"
	case AreaPA:
		return "PA"
	case AreaMK:
		return "MK"
	case AreaDB:
		return "DB"
	case AreaCT:
		return "CT"
	case AreaTM:
		return "TM"
	}
	return fmt.Sprintf("Area(0x%02X)", byte(a))
}

// WordLen is the transport size of an item specification: the size of one element.
type WordLen byte

// The word lengths.
const (
	WordLenBit     WordLen = 0x01
	WordLenByte    WordLen = 0x02
	WordLenChar    WordLen = 0x03
	WordLenWord    WordLen = 0x04
	WordLenInt     WordLen = 0x05
	WordLenDWord   WordLen = 0x06
	WordLenDInt    WordLen = 0x07
	WordLenReal    WordLen = 0x08
	WordLenCounter WordLen = 0x1C
	WordLenTimer   WordLen = 0x1D
)

// Size is the number of bytes one element takes, as python-snap7's WORD_LEN_SIZE has it,
// or 0 for an unknown word length.
func (w WordLen) Size() int {
	switch w {
	case WordLenBit, WordLenByte, WordLenChar:
		return 1
	case WordLenWord, WordLenInt, WordLenCounter, WordLenTimer:
		return 2
	case WordLenDWord, WordLenDInt, WordLenReal:
		return 4
	}
	return 0
}

func (w WordLen) check() error {
	if w.Size() == 0 {
		return invalidArgument("unknown word length 0x%02X", byte(w))
	}
	return nil
}

// elementAddressed reports whether the start of a range counts elements (BIT: bits)
// rather than bytes.
func (w WordLen) elementAddressed() bool {
	return w == WordLenBit || w == WordLenCounter || w == WordLenTimer
}

// defaultWordLen is the word length python-snap7 uses for an area when none is given.
func defaultWordLen(area Area) WordLen {
	switch area {
	case AreaTM:
		return WordLenTimer
	case AreaCT:
		return WordLenCounter
	}
	return WordLenByte
}

// transportSize is the data transport size python-snap7 writes for a word length.
func (w WordLen) transportSize() byte {
	switch w {
	case WordLenBit:
		return transportBit
	case WordLenChar, WordLenCounter, WordLenTimer:
		return transportOctet
	case WordLenInt, WordLenDInt:
		return transportInt
	case WordLenReal:
		return transportReal
	}
	return transportByte
}

// Item names a range of PLC memory: Count elements of WordLen from Start, a byte offset
// (BIT: a bit address; counters and timers: an element number).
type Item struct {
	Area    Area
	DB      int
	Start   int
	WordLen WordLen // 0 means the area's default: bytes, counters or timers
	Count   int
}

func (it Item) wordLen() WordLen {
	if it.WordLen == 0 {
		return defaultWordLen(it.Area)
	}
	return it.WordLen
}

// Bytes is the number of bytes the item covers.
func (it Item) Bytes() int { return it.Count * it.wordLen().Size() }

func checkAddressRange(start int, wl WordLen, count int) error {
	if start < 0 {
		return invalidArgument("start address must be non-negative, got %d", start)
	}
	if err := wl.check(); err != nil {
		return err
	}
	if count < 1 {
		count = 1
	}
	if wl.elementAddressed() {
		if last := start + count - 1; last > maxWireAddress {
			return invalidArgument("range at %d ends at element %d, beyond the 24-bit address field", start, last)
		}
		return nil
	}
	if last := start + count*wl.Size() - 1; last > maxWireAddress/8 {
		return invalidArgument("range at byte %d ends at byte %d, beyond the 24-bit address field", start, last)
	}
	return nil
}

// encodeAddress is the 12-byte S7-Any item specification of an item.
func encodeAddress(it Item) ([]byte, error) {
	wl := it.wordLen()
	if it.Count < 1 || it.Count > maxSectionSize {
		return nil, invalidArgument("element count %d out of range", it.Count)
	}
	if err := checkAddressRange(it.Start, wl, it.Count); err != nil {
		return nil, err
	}
	db := 0
	if it.Area == AreaDB {
		if it.DB < 0 || it.DB > 0xFFFF {
			return nil, invalidArgument("DB number %d out of range", it.DB)
		}
		db = it.DB
	}
	address := it.Start
	if !wl.elementAddressed() {
		address *= 8
	}
	return concat([]byte{0x12, 0x0A, 0x10, byte(wl)}, be16(uint16(it.Count)), be16(uint16(db)),
		[]byte{byte(it.Area)}, be24(uint32(address))), nil
}

// encodeJob is an S7 job PDU (type 1) with the given reference and sections.
func encodeJob(reference uint16, parameters, data []byte) ([]byte, error) {
	return encodeHeader(pduJob, reference, parameters, data)
}

func encodeUserData(reference uint16, parameters, data []byte) ([]byte, error) {
	return encodeHeader(pduUserData, reference, parameters, data)
}

func encodeHeader(pduType byte, reference uint16, parameters, data []byte) ([]byte, error) {
	if len(parameters) > maxSectionSize || len(data) > maxSectionSize {
		return nil, invalidArgument("S7 section too large")
	}
	return concat([]byte{protocolID, pduType, 0, 0}, be16(reference), be16(uint16(len(parameters))),
		be16(uint16(len(data))), parameters, data), nil
}

// encodeAckData is a successful ACK_DATA PDU, as a PLC-driven download is answered.
func encodeAckData(reference uint16, parameters, data []byte) ([]byte, error) {
	if len(parameters) > maxSectionSize || len(data) > maxSectionSize {
		return nil, invalidArgument("S7 section too large")
	}
	return concat([]byte{protocolID, pduAckData, 0, 0}, be16(reference), be16(uint16(len(parameters))),
		be16(uint16(len(data))), []byte{0, 0}, parameters, data), nil
}

// Job is a decoded S7 job (or USER_DATA request) PDU.
type Job struct {
	Reference  uint16
	Parameters []byte
	Data       []byte
}

// DecodeJob decodes an S7 job PDU: a type-1 header whose section lengths cover the PDU.
func DecodeJob(pdu []byte) (Job, error) { return decodeJobOfType(pdu, pduJob) }

func decodeJobOfType(pdu []byte, pduType byte) (Job, error) {
	c := newCursor(pdu)
	id, err := c.u8()
	if err != nil {
		return Job{}, err
	}
	if id != protocolID {
		return Job{}, decodeError(0, "expected S7 protocol ID 0x32")
	}
	t, err := c.u8()
	if err != nil {
		return Job{}, err
	}
	if t != pduType {
		return Job{}, decodeError(1, fmt.Sprintf("expected S7 PDU type %d, got %d", pduType, t))
	}
	if _, err := c.u16(); err != nil {
		return Job{}, err
	}
	ref, err := c.u16()
	if err != nil {
		return Job{}, err
	}
	pl, err := c.u16()
	if err != nil {
		return Job{}, err
	}
	dl, err := c.u16()
	if err != nil {
		return Job{}, err
	}
	if jobHeaderSize+int(pl)+int(dl) != len(pdu) {
		return Job{}, decodeError(6, "S7 section lengths do not match the PDU")
	}
	params, _ := c.bytes(int(pl))
	data, _ := c.bytes(int(dl))
	return Job{Reference: ref, Parameters: params, Data: data}, nil
}

// Response is a decoded ACK or ACK_DATA PDU.
type Response struct {
	PDUType    byte
	Reference  uint16
	Parameters []byte
	Data       []byte
	ErrorClass byte
	ErrorCode  byte
}

// DecodeResponse decodes an ACK or ACK_DATA PDU whose section lengths cover it exactly.
func DecodeResponse(pdu []byte) (Response, error) {
	c := newCursor(pdu)
	id, err := c.u8()
	if err != nil {
		return Response{}, err
	}
	if id != protocolID {
		return Response{}, decodeError(0, "expected S7 protocol ID 0x32")
	}
	t, err := c.u8()
	if err != nil {
		return Response{}, err
	}
	if t != pduAck && t != pduAckData {
		return Response{}, decodeError(1, fmt.Sprintf("expected S7 ACK or ACK_DATA, got %d", t))
	}
	if _, err := c.u16(); err != nil {
		return Response{}, err
	}
	ref, err := c.u16()
	if err != nil {
		return Response{}, err
	}
	pl, err := c.u16()
	if err != nil {
		return Response{}, err
	}
	dl, err := c.u16()
	if err != nil {
		return Response{}, err
	}
	ec, err := c.u8()
	if err != nil {
		return Response{}, err
	}
	ecode, err := c.u8()
	if err != nil {
		return Response{}, err
	}
	if ackHeaderSize+int(pl)+int(dl) != len(pdu) {
		return Response{}, decodeError(6, "S7 section lengths do not match the PDU")
	}
	params, _ := c.bytes(int(pl))
	data, _ := c.bytes(int(dl))
	return Response{PDUType: t, Reference: ref, Parameters: params, Data: data, ErrorClass: ec, ErrorCode: ecode}, nil
}

// validate checks that the response answers reference without a PLC error, is ACK_DATA
// (a plain ACK only refuses) and starts its parameters with function.
func (r Response) validate(reference uint16, function byte, operation string) error {
	if r.Reference != reference {
		return decodeError(4, fmt.Sprintf("expected PDU reference %d, got %d", reference, r.Reference))
	}
	if r.ErrorClass != 0 || r.ErrorCode != 0 {
		return &PLCError{Operation: operation, Class: r.ErrorClass, Code: uint16(r.ErrorCode)}
	}
	if r.PDUType != pduAckData {
		return decodeError(1, "expected S7 ACK_DATA for an error-free job response")
	}
	if len(r.Parameters) < 1 {
		return decodeError(ackHeaderSize, "response has no parameters")
	}
	if r.Parameters[0] != function {
		return decodeError(ackHeaderSize, "unexpected S7 response function")
	}
	return nil
}

// validateAcknowledgement is validate for a job acknowledged by a plain ACK or ACK_DATA
// alike (PLC control).
func (r Response) validateAcknowledgement(reference uint16, function byte, operation string) error {
	r.PDUType = pduAckData
	return r.validate(reference, function, operation)
}

// SetupCommunication are the parameters of the setup-communication job.
type SetupCommunication struct {
	MaxAmqCaller uint16
	MaxAmqCallee uint16
	PDULength    uint16
}

// EncodeSetupCommunication is the setup-communication job.
func EncodeSetupCommunication(reference uint16, s SetupCommunication) ([]byte, error) {
	return encodeJob(reference, concat([]byte{FunctionSetupComm, 0}, be16(s.MaxAmqCaller), be16(s.MaxAmqCallee), be16(s.PDULength)), nil)
}

// DecodeSetupCommunication decodes the answer to the setup-communication job. A PDU
// length below 240 is refused.
func DecodeSetupCommunication(reference uint16, r Response) (SetupCommunication, error) {
	if err := r.validate(reference, FunctionSetupComm, "setup communication"); err != nil {
		return SetupCommunication{}, err
	}
	if len(r.Parameters) != 8 {
		return SetupCommunication{}, decodeError(ackHeaderSize, "setup-communication parameters must be eight bytes")
	}
	p := r.Parameters
	s := SetupCommunication{
		MaxAmqCaller: uint16(p[2])<<8 | uint16(p[3]),
		MaxAmqCallee: uint16(p[4])<<8 | uint16(p[5]),
		PDULength:    uint16(p[6])<<8 | uint16(p[7]),
	}
	if s.PDULength < 240 {
		return SetupCommunication{}, decodeError(ackHeaderSize+6, fmt.Sprintf("negotiated PDU length is too small: %d", s.PDULength))
	}
	return s, nil
}

// EncodeReadRequest is a read job for the items, one to twenty of them.
func EncodeReadRequest(reference uint16, items ...Item) ([]byte, error) {
	if len(items) == 0 || len(items) > maxItems {
		return nil, invalidArgument("a read takes 1 to %d items, got %d", maxItems, len(items))
	}
	params := []byte{FunctionReadArea, byte(len(items))}
	for _, it := range items {
		spec, err := encodeAddress(it)
		if err != nil {
			return nil, err
		}
		params = append(params, spec...)
	}
	return encodeJob(reference, params, nil)
}

// WriteItem is an item and the bytes to write to it.
type WriteItem struct {
	Item
	Data []byte
}

// EncodeWriteRequest is a write job for the items, one to twenty of them. Each item's
// Count is taken from its data.
func EncodeWriteRequest(reference uint16, items ...WriteItem) ([]byte, error) {
	if len(items) == 0 || len(items) > maxItems {
		return nil, invalidArgument("a write takes 1 to %d items, got %d", maxItems, len(items))
	}
	params := []byte{FunctionWriteArea, byte(len(items))}
	var data []byte
	for i, it := range items {
		wl := it.wordLen()
		if err := wl.check(); err != nil {
			return nil, err
		}
		if len(it.Data) == 0 || len(it.Data)%wl.Size() != 0 {
			return nil, invalidArgument("write data length %d is not a whole number of %d-byte elements", len(it.Data), wl.Size())
		}
		item := it.Item
		item.Count = len(it.Data) / wl.Size()
		spec, err := encodeAddress(item)
		if err != nil {
			return nil, err
		}
		params = append(params, spec...)
		ts := wl.transportSize()
		length := len(it.Data)
		if ts == transportByte || ts == transportInt {
			length *= 8
		}
		if wl == WordLenBit {
			length = len(it.Data)
		}
		if length > maxSectionSize {
			return nil, invalidArgument("write item of %d bytes is too large", len(it.Data))
		}
		data = append(data, 0, ts)
		data = append(data, be16(uint16(length))...)
		data = append(data, it.Data...)
		if i < len(items)-1 && len(it.Data)%2 != 0 {
			data = append(data, 0)
		}
	}
	return encodeJob(reference, params, data)
}

// readTransportOK reports whether a read reply's transport size suits the word length.
func readTransportOK(wl WordLen, ts byte) bool {
	switch wl {
	case WordLenBit:
		return ts == transportBit
	case WordLenCounter, WordLenTimer, WordLenChar:
		return ts == transportOctet || ts == transportByte
	case WordLenInt, WordLenDInt:
		return ts == transportInt || ts == transportByte
	case WordLenReal:
		return ts == transportReal || ts == transportByte
	}
	return ts == transportByte
}

// itemPayloadSize is the byte count of a read item's data from its transport size and
// encoded length: bits for BYTE and INT, bytes (BIT: bits, one per byte) otherwise.
func itemPayloadSize(ts byte, length uint16, offset int) (int, error) {
	if ts == transportByte || ts == transportInt {
		if length%8 != 0 {
			return 0, decodeError(offset, "response bit length is not byte aligned")
		}
		return int(length) / 8, nil
	}
	return int(length), nil
}

func (r Response) checkItemCount(reference uint16, function byte, count int, operation string) error {
	if err := r.validate(reference, function, operation); err != nil {
		return err
	}
	if len(r.Parameters) != 2 {
		return decodeError(ackHeaderSize, "expected two-byte item response parameters")
	}
	if int(r.Parameters[1]) != count {
		return decodeError(ackHeaderSize+1, fmt.Sprintf("expected %d response items, got %d", count, r.Parameters[1]))
	}
	return nil
}

// DecodeReadResponse decodes the answer to a single-item read of item: exactly its
// bytes, or the item's PLC error.
func DecodeReadResponse(reference uint16, item Item, r Response) ([]byte, error) {
	if err := r.checkItemCount(reference, FunctionReadArea, 1, "read"); err != nil {
		return nil, err
	}
	c := newCursor(r.Data)
	if len(r.Data) < 4 {
		return nil, decodeError(ackHeaderSize+2, "read item is truncated")
	}
	code, _ := c.u8()
	if code != returnCodeOK {
		return nil, &PLCError{Operation: "read", Code: uint16(code)}
	}
	ts, _ := c.u8()
	wl := item.wordLen()
	if !readTransportOK(wl, ts) {
		return nil, decodeError(ackHeaderSize+3, fmt.Sprintf("unexpected read transport size %d", ts))
	}
	length, _ := c.u16()
	size, err := itemPayloadSize(ts, length, ackHeaderSize+4)
	if err != nil {
		return nil, err
	}
	if size != item.Bytes() {
		return nil, decodeError(ackHeaderSize+4, fmt.Sprintf("expected %d response bytes, got %d", item.Bytes(), size))
	}
	payload, err := c.bytes(size)
	if err != nil {
		return nil, err
	}
	if err := c.finish(); err != nil {
		return nil, err
	}
	return payload, nil
}

// ItemResult is the result of one item of a multi-item read or write.
type ItemResult struct {
	// Code is the item's return code: 0xFF for success.
	Code byte
	// Data is the bytes read, for a successful read item.
	Data []byte
}

// Err is nil for a successful item, else the item's PLCError.
func (r ItemResult) Err() error {
	if r.Code == returnCodeOK {
		return nil
	}
	return &PLCError{Operation: "item", Code: uint16(r.Code)}
}

// DecodeMultiReadResponse decodes the answer to a read of items, in their order. An item
// the PLC refused carries its return code; the reply as a whole is still accepted.
func DecodeMultiReadResponse(reference uint16, items []Item, r Response) ([]ItemResult, error) {
	if len(items) == 0 || len(items) > maxItems {
		return nil, invalidArgument("invalid expected item count %d", len(items))
	}
	if err := r.checkItemCount(reference, FunctionReadArea, len(items), "read"); err != nil {
		return nil, err
	}
	c := newCursor(r.Data)
	results := make([]ItemResult, len(items))
	for i, it := range items {
		offset := ackHeaderSize + 2 + c.offset
		code, err := c.u8()
		if err != nil {
			return nil, err
		}
		ts, err := c.u8()
		if err != nil {
			return nil, err
		}
		length, err := c.u16()
		if err != nil {
			return nil, err
		}
		size, err := itemPayloadSize(ts, length, offset+2)
		if err != nil {
			return nil, err
		}
		payload, err := c.bytes(size)
		if err != nil {
			return nil, err
		}
		if i < len(items)-1 && size%2 != 0 {
			if _, err := c.u8(); err != nil {
				return nil, err
			}
		}
		if code == returnCodeOK {
			if !readTransportOK(it.wordLen(), ts) {
				return nil, decodeError(offset+1, fmt.Sprintf("unexpected read transport size %d", ts))
			}
			if size != it.Bytes() {
				return nil, decodeError(offset+2, fmt.Sprintf("expected %d response bytes, got %d", it.Bytes(), size))
			}
			results[i] = ItemResult{Code: code, Data: payload}
		} else {
			results[i] = ItemResult{Code: code}
		}
	}
	if err := c.finish(); err != nil {
		return nil, err
	}
	return results, nil
}

// DecodeWriteResponse decodes the answer to a write of count items: one return code each.
func DecodeWriteResponse(reference uint16, count int, r Response) ([]ItemResult, error) {
	if count == 0 || count > maxItems {
		return nil, invalidArgument("invalid expected item count %d", count)
	}
	if err := r.checkItemCount(reference, FunctionWriteArea, count, "write"); err != nil {
		return nil, err
	}
	if len(r.Data) != count {
		return nil, decodeError(ackHeaderSize+2, "write response must carry one return code per item")
	}
	results := make([]ItemResult, count)
	for i, code := range r.Data {
		results[i] = ItemResult{Code: code}
	}
	return results, nil
}
