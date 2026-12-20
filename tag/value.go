package tag

import (
	"errors"
	"fmt"
	"math"
	"unicode/utf16"
	"unicode/utf8"
)

// The values in a tag's bytes, as python-snap7's decode_tag and encode_tag read and write
// them, following s7-lean's TagValue model:
//
//   - BOOL: bool. A BOOL tag of Count elements is Count bits from its bit on, packed as a
//     data block packs Array of Bool; writing one keeps every other bit of its bytes.
//   - BYTE, USINT, CHAR, WORD, UINT, WCHAR, DWORD, UDINT, LWORD, ULINT: uint64.
//   - SINT, INT, DINT, LINT: int64. TIME is int64 milliseconds, LTIME int64 nanoseconds.
//   - REAL: float32. LREAL: float64.
//   - DATE: uint64 days since 1990-01-01. TOD: uint64 milliseconds since midnight. LTOD:
//     uint64 nanoseconds since midnight. LDT: uint64 nanoseconds since 1970. S5TIME: uint64
//     milliseconds.
//   - DT: DT. DTL: DTL.
//   - STRING[n] and FSTRING[n]: string, latin-1 (each character one byte, up to U+00FF).
//     An FSTRING drops its trailing spaces. WSTRING[n]: string, as UTF-16 code units.
//
// A tag of Count 1 holds one value; Decode and Encode always use a slice of Count values.

// Value is one element of a tag: one of the Go types listed above.
type Value any

// ErrValue is the error for bytes or a value that does not fit the tag's datatype.
var ErrValue = errors.New("tag: value does not fit the datatype")

type kind int

const (
	kUnsigned kind = iota
	kSigned
	kReal
	kLReal
	kDT
	kDTL
	kS5
	kString
	kFString
	kWString
)

type codec struct {
	kind  kind
	width int
	max   uint64
	wchar bool
}

var codecs = map[string]codec{
	"BYTE": {kUnsigned, 1, noMax, false}, "SINT": {kSigned, 1, 0, false}, "USINT": {kUnsigned, 1, noMax, false},
	"CHAR": {kUnsigned, 1, noMax, false}, "INT": {kSigned, 2, 0, false}, "UINT": {kUnsigned, 2, noMax, false},
	"WORD": {kUnsigned, 2, noMax, false}, "WCHAR": {kUnsigned, 2, noMax, true}, "DATE": {kUnsigned, 2, DateMaxDays, false},
	"S5TIME": {kS5, 2, 0, false}, "DINT": {kSigned, 4, 0, false}, "UDINT": {kUnsigned, 4, noMax, false},
	"DWORD": {kUnsigned, 4, noMax, false}, "REAL": {kReal, 4, 0, false}, "TIME": {kSigned, 4, 0, false},
	"TOD": {kUnsigned, 4, TODMaxMs, false}, "LINT": {kSigned, 8, 0, false}, "ULINT": {kUnsigned, 8, noMax, false},
	"LWORD": {kUnsigned, 8, noMax, false}, "LREAL": {kLReal, 8, 0, false}, "LTIME": {kSigned, 8, 0, false},
	"LTOD": {kUnsigned, 8, LTODMaxNs, false}, "LDT": {kUnsigned, 8, LDTMaxNs, false}, "DT": {kDT, 8, 0, false},
	"DTL": {kDTL, 12, 0, false},
}

func layout(datatype string) (codec, bool) {
	if k, n, ok := textType(datatype); ok {
		switch k {
		case fstringType:
			return codec{kFString, n, 0, false}, true
		case stringType:
			return codec{kString, 2 + n, uint64(n), false}, true
		}
		return codec{kWString, 4 + 2*n, uint64(n), false}, true
	}
	c, ok := codecs[datatype]
	return c, ok
}

func (c codec) decode(b []byte) (Value, bool) {
	switch c.kind {
	case kUnsigned:
		v, ok := decodeUnsigned(c.width, c.max, b)
		return v, ok && (!c.wchar || notSurrogate(v))
	case kSigned:
		return decodeSigned(c.width, b)
	case kReal:
		if len(b) != 4 {
			return nil, false
		}
		return math.Float32frombits(uint32(beVal(b))), true
	case kLReal:
		if len(b) != 8 {
			return nil, false
		}
		return math.Float64frombits(beVal(b)), true
	case kDT:
		return DecodeDT(b)
	case kDTL:
		return DecodeDTL(b)
	case kS5:
		return DecodeS5Time(b)
	case kFString:
		if len(b) != c.width {
			return nil, false
		}
		end := len(b)
		for end > 0 && b[end-1] == ' ' {
			end--
		}
		return latin1(b[:end]), true
	case kString:
		n := c.width - 2
		if len(b) != c.width || n > 254 || b[1] > b[0] || b[0] > 254 || int(b[1]) > n {
			return nil, false
		}
		return latin1(b[2 : 2+int(b[1])]), true
	}
	n := (c.width - 4) / 2
	if len(b) != c.width {
		return nil, false
	}
	m, l := int(beVal(b[:2])), int(beVal(b[2:4]))
	if n > 16382 || l > m || m > 16382 || l > n {
		return nil, false
	}
	units := make([]uint16, l)
	for i := range units {
		units[i] = uint16(beVal(b[4+2*i : 6+2*i]))
		if !notSurrogate(uint64(units[i])) {
			return nil, false
		}
	}
	return string(utf16.Decode(units)), true
}

func latin1(b []byte) string {
	r := make([]rune, len(b))
	for i, x := range b {
		r[i] = rune(x)
	}
	return string(r)
}

func unlatin1(s string) ([]byte, bool) {
	out := make([]byte, 0, len(s))
	for _, r := range s {
		if r > 0xFF {
			return nil, false
		}
		out = append(out, byte(r))
	}
	return out, true
}

func toUint(v Value) (uint64, bool) {
	switch x := v.(type) {
	case uint64:
		return x, true
	case uint:
		return uint64(x), true
	case uint8:
		return uint64(x), true
	case uint16:
		return uint64(x), true
	case uint32:
		return uint64(x), true
	case int:
		return uint64(x), x >= 0
	case int64:
		return uint64(x), x >= 0
	case int32:
		return uint64(x), x >= 0
	}
	return 0, false
}

func toInt(v Value) (int64, bool) {
	switch x := v.(type) {
	case int64:
		return x, true
	case int:
		return int64(x), true
	case int8:
		return int64(x), true
	case int16:
		return int64(x), true
	case int32:
		return int64(x), true
	case uint64:
		return int64(x), x <= math.MaxInt64
	}
	return 0, false
}

func (c codec) encode(v Value) ([]byte, bool) {
	switch c.kind {
	case kUnsigned:
		n, ok := toUint(v)
		if !ok || (c.width < 8 && n >= 1<<(8*c.width)) || n > c.max || (c.wchar && !notSurrogate(n)) {
			return nil, false
		}
		return beN(c.width, n), true
	case kSigned:
		n, ok := toInt(v)
		bits := uint(8 * c.width)
		if !ok || (bits < 64 && (n < -(1<<(bits-1)) || n >= 1<<(bits-1))) {
			return nil, false
		}
		return beN(c.width, uint64(n)), true
	case kReal:
		f, ok := v.(float32)
		return beN(4, uint64(math.Float32bits(f))), ok
	case kLReal:
		f, ok := v.(float64)
		return beN(8, math.Float64bits(f)), ok
	case kDT:
		d, ok := v.(DT)
		if !ok || !d.Valid() {
			return nil, false
		}
		return EncodeDT(d), true
	case kDTL:
		d, ok := v.(DTL)
		if !ok || !d.Valid() {
			return nil, false
		}
		return EncodeDTL(d), true
	case kS5:
		ms, ok := toUint(v)
		if !ok {
			return nil, false
		}
		b := EncodeS5Time(ms)
		back, ok := DecodeS5Time(b)
		return b, ok && back == ms
	}
	s, ok := v.(string)
	if !ok {
		return nil, false
	}
	switch c.kind {
	case kFString:
		b, ok := unlatin1(s)
		if !ok || len(b) > c.width || (len(b) > 0 && b[len(b)-1] == ' ') {
			return nil, false
		}
		return append(b, spaces(c.width-len(b))...), true
	case kString:
		b, ok := unlatin1(s)
		n := c.width - 2
		if !ok || len(b) > n || n > 254 {
			return nil, false
		}
		return append(append([]byte{byte(n), byte(len(b))}, b...), spaces(n-len(b))...), true
	}
	n := (c.width - 4) / 2
	if !utf8.ValidString(s) {
		return nil, false
	}
	for _, r := range s {
		if r > 0xFFFF {
			return nil, false // a WSTRING holds no surrogate pairs
		}
	}
	units := utf16.Encode([]rune(s))
	if len(units) > n || n > 16382 {
		return nil, false
	}
	out := append(beN(2, uint64(n)), beN(2, uint64(len(units)))...)
	for _, u := range units {
		out = append(out, byte(u>>8), byte(u))
	}
	return append(out, make([]byte, 2*(n-len(units)))...), true
}

func spaces(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = ' '
	}
	return b
}

// maxEmptyElements bounds the elements of a zero-width type (FSTRING[0]) Decode makes.
const maxEmptyElements = 65536

// Decode reads the tag's Count values from its bytes, which must be exactly Size() bytes.
func Decode(t Tag, data []byte) ([]Value, error) {
	if t.Datatype == boolType {
		if t.Count < 0 || t.Bit < 0 || t.Count > 8*len(data) || t.Bit > 8*len(data) || len(data) != (t.Bit+t.Count+7)/8 {
			return nil, ErrValue
		}
		out := make([]Value, t.Count)
		for i := range out {
			p := t.Bit + i
			out[i] = data[p/8]>>(p%8)&1 == 1
		}
		return out, nil
	}
	c, ok := layout(t.Datatype)
	if !ok {
		return nil, fmt.Errorf("%w: unknown datatype %q", ErrValue, t.Datatype)
	}
	if t.Count < 0 || (c.width == 0 && (len(data) != 0 || t.Count > maxEmptyElements)) ||
		(c.width > 0 && (len(data)%c.width != 0 || len(data)/c.width != t.Count)) {
		return nil, ErrValue
	}
	out := make([]Value, t.Count)
	for i := range out {
		v, ok := c.decode(data[i*c.width : (i+1)*c.width])
		if !ok {
			return nil, fmt.Errorf("%w: element %d", ErrValue, i)
		}
		out[i] = v
	}
	return out, nil
}

// Encode writes the tag's Count values. A BOOL tag needs the tag's current bytes (Size()
// bytes, as read from the PLC), whose other bits it keeps; other tags ignore current.
func Encode(t Tag, current []byte, values []Value) ([]byte, error) {
	if len(values) != t.Count {
		return nil, fmt.Errorf("%w: %d values for a tag of %d", ErrValue, len(values), t.Count)
	}
	if t.Datatype == boolType {
		if t.Bit < 0 || t.Bit > 8*len(current) || len(current) != (t.Bit+t.Count+7)/8 {
			return nil, ErrValue
		}
		out := append([]byte(nil), current...)
		for i, v := range values {
			b, ok := v.(bool)
			if !ok {
				return nil, fmt.Errorf("%w: element %d", ErrValue, i)
			}
			p := t.Bit + i
			if b {
				out[p/8] |= 1 << (p % 8)
			} else {
				out[p/8] &^= 1 << (p % 8)
			}
		}
		return out, nil
	}
	c, ok := layout(t.Datatype)
	if !ok {
		return nil, fmt.Errorf("%w: unknown datatype %q", ErrValue, t.Datatype)
	}
	var out []byte
	for i, v := range values {
		b, ok := c.encode(v)
		if !ok {
			return nil, fmt.Errorf("%w: element %d", ErrValue, i)
		}
		out = append(out, b...)
	}
	return out, nil
}
