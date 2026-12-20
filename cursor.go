package s7

import "encoding/binary"

// cursor reads untrusted bytes; every read is bounds-checked and fails with a
// DecodeError instead of panicking, as s7-lean's bounded Cursor does.
type cursor struct {
	data   []byte
	offset int
}

func newCursor(data []byte) *cursor { return &cursor{data: data} }

func (c *cursor) fail(reason string) error { return &DecodeError{Offset: c.offset, Reason: reason} }

func (c *cursor) remaining() int { return len(c.data) - c.offset }

func (c *cursor) need(n int) error {
	if n < 0 || c.remaining() < n {
		return c.fail("input ends early")
	}
	return nil
}

func (c *cursor) u8() (byte, error) {
	if err := c.need(1); err != nil {
		return 0, err
	}
	v := c.data[c.offset]
	c.offset++
	return v, nil
}

func (c *cursor) u16() (uint16, error) {
	if err := c.need(2); err != nil {
		return 0, err
	}
	v := binary.BigEndian.Uint16(c.data[c.offset:])
	c.offset += 2
	return v, nil
}

func (c *cursor) bytes(n int) ([]byte, error) {
	if err := c.need(n); err != nil {
		return nil, err
	}
	v := c.data[c.offset : c.offset+n : c.offset+n]
	c.offset += n
	return v, nil
}

// finish fails unless every byte has been read.
func (c *cursor) finish() error {
	if c.remaining() != 0 {
		return c.fail("trailing bytes")
	}
	return nil
}

func decodeError(offset int, reason string) error {
	return &DecodeError{Offset: offset, Reason: reason}
}

func be16(v uint16) []byte { return []byte{byte(v >> 8), byte(v)} }

func be24(v uint32) []byte { return []byte{byte(v >> 16), byte(v >> 8), byte(v)} }

func concat(parts ...[]byte) []byte {
	n := 0
	for _, p := range parts {
		n += len(p)
	}
	out := make([]byte, 0, n)
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}
