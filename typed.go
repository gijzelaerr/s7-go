package s7

import (
	"encoding/binary"
	"math"
	"unicode/utf16"
)

// Typed DB access, process-image forcing and process image partitions: python-snap7's
// db_read_*/db_write_*, force_bit, cancel_force and read_process_image_partitions.

func checkBit(bit int, what string) error {
	if bit < 0 || bit > 7 {
		return invalidArgument("%s must be 0-7, got %d", what, bit)
	}
	return nil
}

// DBReadBool reads bit bitOffset of byte byteOffset of data block db.
func (c *Client) DBReadBool(db, byteOffset, bitOffset int) (bool, error) {
	if err := checkBit(bitOffset, "bit index"); err != nil {
		return false, err
	}
	d, err := c.DBRead(db, byteOffset, 1)
	if err != nil {
		return false, err
	}
	return d[0]>>bitOffset&1 == 1, nil
}

// DBWriteBool sets or clears one bit: it reads the byte, changes the bit and writes the byte back.
func (c *Client) DBWriteBool(db, byteOffset, bitOffset int, value bool) error {
	if err := checkBit(bitOffset, "bit index"); err != nil {
		return err
	}
	d, err := c.DBRead(db, byteOffset, 1)
	if err != nil {
		return err
	}
	if value {
		d[0] |= 1 << bitOffset
	} else {
		d[0] &^= 1 << bitOffset
	}
	return c.DBWrite(db, byteOffset, d[:1])
}

// DBReadByte reads a BYTE (or USINT).
func (c *Client) DBReadByte(db, offset int) (byte, error) {
	d, err := c.DBRead(db, offset, 1)
	if err != nil {
		return 0, err
	}
	return d[0], nil
}

// DBWriteByte writes a BYTE (or USINT).
func (c *Client) DBWriteByte(db, offset int, value byte) error {
	return c.DBWrite(db, offset, []byte{value})
}

func (c *Client) dbReadN(db, offset, n int) ([]byte, error) {
	d, err := c.DBRead(db, offset, n)
	if err == nil && len(d) < n {
		err = protocolError("read %d bytes, expected %d", len(d), n)
	}
	return d, err
}

// DBReadInt reads an INT (16-bit signed).
func (c *Client) DBReadInt(db, offset int) (int16, error) {
	v, err := c.DBReadUInt(db, offset)
	return int16(v), err
}

// DBWriteInt writes an INT (16-bit signed).
func (c *Client) DBWriteInt(db, offset int, value int16) error {
	return c.DBWriteUInt(db, offset, uint16(value))
}

// DBReadUInt reads a UINT (16-bit unsigned).
func (c *Client) DBReadUInt(db, offset int) (uint16, error) {
	d, err := c.dbReadN(db, offset, 2)
	if err != nil {
		return 0, err
	}
	return binary.BigEndian.Uint16(d), nil
}

// DBWriteUInt writes a UINT (16-bit unsigned).
func (c *Client) DBWriteUInt(db, offset int, value uint16) error {
	return c.DBWrite(db, offset, binary.BigEndian.AppendUint16(nil, value))
}

// DBReadWord reads a WORD, as DBReadUInt.
func (c *Client) DBReadWord(db, offset int) (uint16, error) { return c.DBReadUInt(db, offset) }

// DBWriteWord writes a WORD, as DBWriteUInt.
func (c *Client) DBWriteWord(db, offset int, value uint16) error {
	return c.DBWriteUInt(db, offset, value)
}

// DBReadDInt reads a DINT (32-bit signed).
func (c *Client) DBReadDInt(db, offset int) (int32, error) {
	v, err := c.DBReadUDInt(db, offset)
	return int32(v), err
}

// DBWriteDInt writes a DINT (32-bit signed).
func (c *Client) DBWriteDInt(db, offset int, value int32) error {
	return c.DBWriteUDInt(db, offset, uint32(value))
}

// DBReadUDInt reads a UDINT (32-bit unsigned).
func (c *Client) DBReadUDInt(db, offset int) (uint32, error) {
	d, err := c.dbReadN(db, offset, 4)
	if err != nil {
		return 0, err
	}
	return binary.BigEndian.Uint32(d), nil
}

// DBWriteUDInt writes a UDINT (32-bit unsigned).
func (c *Client) DBWriteUDInt(db, offset int, value uint32) error {
	return c.DBWrite(db, offset, binary.BigEndian.AppendUint32(nil, value))
}

// DBReadDWord reads a DWORD, as DBReadUDInt.
func (c *Client) DBReadDWord(db, offset int) (uint32, error) { return c.DBReadUDInt(db, offset) }

// DBWriteDWord writes a DWORD, as DBWriteUDInt.
func (c *Client) DBWriteDWord(db, offset int, value uint32) error {
	return c.DBWriteUDInt(db, offset, value)
}

// DBReadReal reads a REAL (IEEE 754 single precision).
func (c *Client) DBReadReal(db, offset int) (float32, error) {
	v, err := c.DBReadUDInt(db, offset)
	return math.Float32frombits(v), err
}

// DBWriteReal writes a REAL (IEEE 754 single precision).
func (c *Client) DBWriteReal(db, offset int, value float32) error {
	return c.DBWriteUDInt(db, offset, math.Float32bits(value))
}

// DBReadLReal reads an LREAL (IEEE 754 double precision).
func (c *Client) DBReadLReal(db, offset int) (float64, error) {
	d, err := c.dbReadN(db, offset, 8)
	if err != nil {
		return 0, err
	}
	return math.Float64frombits(binary.BigEndian.Uint64(d)), nil
}

// DBWriteLReal writes an LREAL (IEEE 754 double precision).
func (c *Client) DBWriteLReal(db, offset int, value float64) error {
	return c.DBWrite(db, offset, binary.BigEndian.AppendUint64(nil, math.Float64bits(value)))
}

// DBReadString reads a STRING: its 2-byte header, then the characters it holds (Latin-1).
func (c *Client) DBReadString(db, offset int) (string, error) {
	h, err := c.dbReadN(db, offset, 2)
	if err != nil {
		return "", err
	}
	d, err := c.dbReadN(db, offset, 2+int(h[0]))
	if err != nil {
		return "", err
	}
	return DecodeString(d)
}

// DBWriteString writes a STRING[maxLength] (python-snap7's default is 254), padded with spaces.
func (c *Client) DBWriteString(db, offset int, value string, maxLength int) error {
	d, err := EncodeString(value, maxLength)
	if err != nil {
		return err
	}
	return c.DBWrite(db, offset, d)
}

// DBReadWString reads a WSTRING: its 4-byte header, then its whole UTF-16 buffer.
func (c *Client) DBReadWString(db, offset int) (string, error) {
	h, err := c.dbReadN(db, offset, 4)
	if err != nil {
		return "", err
	}
	d, err := c.dbReadN(db, offset, 4+2*int(binary.BigEndian.Uint16(h)))
	if err != nil {
		return "", err
	}
	return DecodeWString(d)
}

// DBWriteWString writes a WSTRING[maxLength] (python-snap7's default is 254).
func (c *Client) DBWriteWString(db, offset int, value string, maxLength int) error {
	d, err := EncodeWString(value, maxLength)
	if err != nil {
		return err
	}
	return c.DBWrite(db, offset, d)
}

// DecodeString reads a STRING (python-snap7's get_string): max length, current length,
// then Latin-1 characters.
func DecodeString(d []byte) (string, error) {
	if len(d) < 2 {
		return "", decodeError(len(d), "STRING needs 2 header bytes")
	}
	maxLen, n := int(d[0]), int(d[1])
	if n > maxLen || maxLen > 254 {
		return "", decodeError(1, "STRING length exceeds its maximum or 254")
	}
	if 2+n > len(d) {
		return "", decodeError(len(d), "STRING is longer than the buffer")
	}
	r := make([]rune, n)
	for i, b := range d[2 : 2+n] {
		r[i] = rune(b)
	}
	return string(r), nil
}

// EncodeString is a STRING[maxLength] holding s (python-snap7's set_string): Latin-1 only,
// at most maxLength (0-254) characters, padded with spaces.
func EncodeString(s string, maxLength int) ([]byte, error) {
	if maxLength < 0 || maxLength > 254 {
		return nil, invalidArgument("STRING maximum length must be 0-254, got %d", maxLength)
	}
	var chars []byte
	for _, r := range s {
		if r > 0xFF {
			return nil, invalidArgument("STRING takes Latin-1 characters only, got %q", r)
		}
		chars = append(chars, byte(r))
	}
	if len(chars) > maxLength {
		return nil, invalidArgument("STRING value has %d characters, more than its maximum %d", len(chars), maxLength)
	}
	d := make([]byte, 2+maxLength)
	d[0], d[1] = byte(maxLength), byte(len(chars))
	copy(d[2:], chars)
	for i := 2 + len(chars); i < len(d); i++ {
		d[i] = ' '
	}
	return d, nil
}

// DecodeWString reads a WSTRING (python-snap7's get_wstring): max length and current length
// as 16-bit words, then UTF-16BE characters.
func DecodeWString(d []byte) (string, error) {
	if len(d) < 4 {
		return "", decodeError(len(d), "WSTRING needs 4 header bytes")
	}
	maxLen, n := int(binary.BigEndian.Uint16(d)), int(binary.BigEndian.Uint16(d[2:]))
	if n > maxLen || maxLen > 16382 {
		return "", decodeError(2, "WSTRING length exceeds its maximum or 16382")
	}
	if 4+2*n > len(d) {
		return "", decodeError(len(d), "WSTRING is longer than the buffer")
	}
	units := make([]uint16, n)
	for i := range units {
		units[i] = binary.BigEndian.Uint16(d[4+2*i:])
	}
	return string(utf16.Decode(units)), nil
}

// EncodeWString is a WSTRING[maxLength] holding s (python-snap7's set_wstring): characters of
// the Basic Multilingual Plane only, at most maxLength (0-16382); the unused buffer is zero.
func EncodeWString(s string, maxLength int) ([]byte, error) {
	if maxLength < 0 || maxLength > 16382 {
		return nil, invalidArgument("WSTRING maximum length must be 0-16382, got %d", maxLength)
	}
	runes := []rune(s)
	for _, r := range runes {
		if r > 0xFFFF {
			return nil, invalidArgument("WSTRING takes characters of the Basic Multilingual Plane only, got %q", r)
		}
	}
	if len(runes) > maxLength {
		return nil, invalidArgument("WSTRING value has %d characters, more than its maximum %d", len(runes), maxLength)
	}
	d := make([]byte, 4+2*maxLength)
	binary.BigEndian.PutUint16(d, uint16(maxLength))
	binary.BigEndian.PutUint16(d[2:], uint16(len(runes)))
	for i, r := range runes {
		binary.BigEndian.PutUint16(d[4+2*i:], uint16(r))
	}
	return d, nil
}

// ProcessImagePartition is one record of SZL 0x0025, "assignment of process image partitions
// to OBs" (Siemens, S7-300/S7-400 system status list). SZL 0x0025 is not a force table: no S7
// CPU reports forced bits through an SZL.
type ProcessImagePartition struct {
	Partition int // process image partition number (0 is OB 1's)
	// Usage is PPI_use: bit 0 inputs and bit 1 outputs are updated by the system for the OB,
	// bit 2 inputs and bit 3 outputs by SYNC_PI/SYNC_PO in a clock-synchronous interrupt OB.
	Usage int
	OB    int // the OB the partition is assigned to
}

func checkForce(area Area, bit int) error {
	if area != AreaPE && area != AreaPA {
		return invalidArgument("force is only supported for inputs (AreaPE) and outputs (AreaPA), got 0x%02X", byte(area))
	}
	return checkBit(bit, "bit")
}

// ForceBit sets or clears one bit of the inputs or outputs by a read-modify-write of the process
// image, as python-snap7's force_bit does. It does not use the CPU's force function, so the bit
// does not appear in the force table and the program may overwrite it.
func (c *Client) ForceBit(area Area, byteOffset, bit int, value bool) error {
	if err := checkForce(area, bit); err != nil {
		return err
	}
	d, err := c.ReadArea(area, 0, byteOffset, 1)
	if err != nil {
		return err
	}
	if len(d) < 1 {
		return protocolError("read 0 bytes, expected 1")
	}
	if value {
		d[0] |= 1 << bit
	} else {
		d[0] &^= 1 << bit
	}
	return c.WriteArea(area, 0, byteOffset, d[:1])
}

// CancelForce clears a bit set with ForceBit.
func (c *Client) CancelForce(area Area, byteOffset, bit int) error {
	return c.ForceBit(area, byteOffset, bit, false)
}

// ReadProcessImagePartitions reads which process image partitions are assigned to which OBs
// (SZL 0x0025). S7-300/S7-400 CPUs answer it; S7-1200/S7-1500 CPUs refuse it (ErrPLC).
func (c *Client) ReadProcessImagePartitions() ([]ProcessImagePartition, error) {
	return c.readProcessImagePartitions(0x0025, 0)
}

// ReadOBProcessImagePartitions reads the process image partitions assigned to one OB
// (SZL 0x0225).
func (c *Client) ReadOBProcessImagePartitions(ob int) ([]ProcessImagePartition, error) {
	if ob < 0 || ob > 0xFFFF {
		return nil, invalidArgument("OB number %d is out of range", ob)
	}
	return c.readProcessImagePartitions(0x0225, uint16(ob))
}

func (c *Client) readProcessImagePartitions(id, index uint16) ([]ProcessImagePartition, error) {
	raw, err := c.ReadSZLRaw(id, index)
	if err != nil {
		return nil, err
	}
	return ParseProcessImagePartitions(raw)
}

// ParseProcessImagePartitions reads an SZL 0x0025, 0x0125 or 0x0225 answer: the LENTHDR/N_DR
// header (LENTHDR 4), then N_DR four-byte records (partition, usage, OB, reserved). Bytes after
// the announced records are ignored.
func ParseProcessImagePartitions(d []byte) ([]ProcessImagePartition, error) {
	if len(d) < 4 {
		return nil, protocolError("SZL 0x0025 reply too short for its header: %d bytes", len(d))
	}
	length, count := int(binary.BigEndian.Uint16(d)), int(binary.BigEndian.Uint16(d[2:]))
	if length != 4 {
		return nil, protocolError("SZL 0x0025 record length is %d, expected 4", length)
	}
	if len(d) < 4+4*count {
		return nil, protocolError("SZL 0x0025 announces %d records but holds %d", count, (len(d)-4)/4)
	}
	records := make([]ProcessImagePartition, 0, count)
	for i := 0; i < count; i++ {
		r := d[4+4*i:]
		records = append(records, ProcessImagePartition{Partition: int(r[0]), Usage: int(r[1]), OB: int(r[2])})
	}
	return records, nil
}
