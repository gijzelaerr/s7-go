package s7

import (
	"context"
	"strconv"
	"strings"
)

// LOGO! 0BA7/0BA8 controllers expose their variable memory (VM) as DB 1, named with short
// addresses as python-snap7's snap7.logo names them: V10.3 (bit 3 of byte 10), V10 (byte),
// VW20 (16-bit word) and VD30 (32-bit double word). The parser follows s7-lean's Logo model.

// VMKind is the width of a VM address.
type VMKind int

// The VM address kinds.
const (
	VMBit VMKind = iota
	VMByte
	VMWord
	VMDWord
)

func (k VMKind) String() string { return [...]string{"bit", "byte", "word", "dword"}[k] }

// VMAddress is a parsed VM address. Start is the byte, or for a bit 8*byte+bit.
type VMAddress struct {
	Kind  VMKind
	Start uint64
}

func vmNumber(s string) (uint64, error) {
	if s == "" {
		return 0, invalidArgument("invalid VM address number")
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, invalidArgument("invalid VM address number")
		}
	}
	v, err := strconv.ParseUint(s, 10, 60)
	if err != nil {
		return 0, invalidArgument("VM address number too large")
	}
	return v, nil
}

// ParseVM parses a VM address: V10.3, V10, VW20 or VD30. A bit address has at most four
// byte digits and a bit from 0 to 7.
func ParseVM(address string) (VMAddress, error) {
	if !strings.HasPrefix(address, "V") {
		return VMAddress{}, invalidArgument("Unknown address format")
	}
	body := address[1:]
	switch {
	case strings.HasPrefix(body, "W"):
		n, err := vmNumber(body[1:])
		return VMAddress{VMWord, n}, err
	case strings.HasPrefix(body, "D"):
		n, err := vmNumber(body[1:])
		return VMAddress{VMDWord, n}, err
	}
	byteText, bitText, isBit := strings.Cut(body, ".")
	if !isBit {
		n, err := vmNumber(body)
		return VMAddress{VMByte, n}, err
	}
	if len(byteText) > 4 {
		return VMAddress{}, invalidArgument("a bit address has at most four byte digits")
	}
	n, err := vmNumber(byteText)
	if err != nil {
		return VMAddress{}, err
	}
	if len(bitText) != 1 || bitText[0] < '0' || bitText[0] > '7' {
		return VMAddress{}, invalidArgument("invalid bit")
	}
	return VMAddress{VMBit, 8*n + uint64(bitText[0]-'0')}, nil
}

// String renders the address as ParseVM reads it.
func (a VMAddress) String() string {
	switch a.Kind {
	case VMBit:
		return "V" + strconv.FormatUint(a.Start/8, 10) + "." + strconv.FormatUint(a.Start%8, 10)
	case VMWord:
		return "VW" + strconv.FormatUint(a.Start, 10)
	case VMDWord:
		return "VD" + strconv.FormatUint(a.Start, 10)
	}
	return "V" + strconv.FormatUint(a.Start, 10)
}

// Access is the DB 1 range the address reads: its first byte and its size.
func (a VMAddress) Access() (offset uint64, size int) {
	switch a.Kind {
	case VMBit:
		return a.Start / 8, 1
	case VMWord:
		return a.Start, 2
	case VMDWord:
		return a.Start, 4
	}
	return a.Start, 1
}

// DecodeVM turns the bytes of the address's range into its value: 0 or 1, an unsigned
// byte, a signed word or a signed double word.
func DecodeVM(a VMAddress, data []byte) (int64, bool) {
	_, size := a.Access()
	if len(data) != size {
		return 0, false
	}
	switch a.Kind {
	case VMBit:
		return int64(data[0] >> (a.Start % 8) & 1), true
	case VMByte:
		return int64(data[0]), true
	case VMWord:
		return int64(int16(uint16(data[0])<<8 | uint16(data[1]))), true
	}
	return int64(int32(uint32(data[0])<<24 | uint32(data[1])<<16 | uint32(data[2])<<8 | uint32(data[3]))), true
}

// EncodeVM writes a value into the address's range. A bit is set by a positive value and
// cleared otherwise, keeping the other bits of current; the other kinds refuse a value
// they cannot hold.
func EncodeVM(a VMAddress, value int64, current byte) ([]byte, error) {
	switch a.Kind {
	case VMBit:
		mask := byte(1) << (a.Start % 8)
		if value > 0 {
			return []byte{current | mask}, nil
		}
		return []byte{current &^ mask}, nil
	case VMByte:
		if value < 0 || value > 255 {
			return nil, invalidArgument("byte value %d out of range", value)
		}
		return []byte{byte(value)}, nil
	case VMWord:
		if value < -32768 || value > 32767 {
			return nil, invalidArgument("word value %d out of range", value)
		}
		return []byte{byte(value >> 8), byte(value)}, nil
	}
	if value < -2147483648 || value > 2147483647 {
		return nil, invalidArgument("double word value %d out of range", value)
	}
	return []byte{byte(value >> 24), byte(value >> 16), byte(value >> 8), byte(value)}, nil
}

// ConnectLogo connects to a LOGO! by its TSAPs, as python-snap7's Logo.connect: localTSAP
// is the client's (for example 0x1000) and remoteTSAP the LOGO!'s (for example 0x2000).
func ConnectLogo(ctx context.Context, host string, localTSAP, remoteTSAP uint16, opts *Options) (*Client, error) {
	return ConnectTSAP(ctx, host, localTSAP, []byte{byte(remoteTSAP >> 8), byte(remoteTSAP)}, opts)
}

func (a VMAddress) dbRange() (int, int, error) {
	offset, size := a.Access()
	if offset > 65535 {
		return 0, 0, invalidArgument("VM address %s is beyond 65535", a)
	}
	return int(offset), size, nil
}

// LogoRead reads a VM address (V10.3, V10, VW20, VD30) from DB 1, as Logo.read.
func (c *Client) LogoRead(address string) (int64, error) {
	a, err := ParseVM(address)
	if err != nil {
		return 0, err
	}
	offset, size, err := a.dbRange()
	if err != nil {
		return 0, err
	}
	data, err := c.DBRead(1, offset, size)
	if err != nil {
		return 0, err
	}
	v, ok := DecodeVM(a, data)
	if !ok {
		return 0, protocolError("the PLC answered %d bytes for %s", len(data), a)
	}
	return v, nil
}

// LogoWrite writes a VM address in DB 1, as Logo.write. A bit is read first so that the
// other bits of its byte keep their values.
func (c *Client) LogoWrite(address string, value int64) error {
	a, err := ParseVM(address)
	if err != nil {
		return err
	}
	offset, _, err := a.dbRange()
	if err != nil {
		return err
	}
	var current byte
	if a.Kind == VMBit {
		b, err := c.DBRead(1, offset, 1)
		if err != nil {
			return err
		}
		current = b[0]
	}
	data, err := EncodeVM(a, value, current)
	if err != nil {
		return err
	}
	return c.DBWrite(1, offset, data)
}
