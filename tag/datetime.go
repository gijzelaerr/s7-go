package tag

// The date, time and character types as python-snap7's snap7.util getters and setters read
// and write them, following s7-lean's DateTime model. Values are plain numbers: days, milli-
// and nanoseconds. Ranges follow TIA Portal's documentation where it is stricter than
// python-snap7.

// Upper bounds of the bounded types.
const (
	DateMaxDays = 65378               // D#2168-12-31, days after 1990-01-01
	TODMaxMs    = 86399999            // TOD#23:59:59.999
	LTODMaxNs   = 86399999999999      // LTOD#23:59:59.999999999
	LDTMaxNs    = 9223372036854775807 // LDT#2262-04-11-23:47:16.854775807
)

func beVal(b []byte) uint64 {
	var v uint64
	for _, x := range b {
		v = v<<8 | uint64(x)
	}
	return v
}

func beN(k int, v uint64) []byte {
	out := make([]byte, k)
	for i := k - 1; i >= 0; i-- {
		out[i] = byte(v)
		v >>= 8
	}
	return out
}

func decodeUnsigned(k int, max uint64, b []byte) (uint64, bool) {
	if len(b) != k {
		return 0, false
	}
	v := beVal(b)
	return v, v <= max
}

func decodeSigned(k int, b []byte) (int64, bool) {
	if len(b) != k {
		return 0, false
	}
	v := beVal(b)
	shift := uint(64 - 8*k)
	return int64(v<<shift) >> shift, true
}

const noMax = ^uint64(0)

// DecodeDate reads a DATE: days since 1990-01-01.
func DecodeDate(b []byte) (uint64, bool) { return decodeUnsigned(2, DateMaxDays, b) }

// DecodeTOD reads a TIME_OF_DAY: milliseconds since midnight.
func DecodeTOD(b []byte) (uint64, bool) { return decodeUnsigned(4, TODMaxMs, b) }

// DecodeLTOD reads an LTIME_OF_DAY: nanoseconds since midnight.
func DecodeLTOD(b []byte) (uint64, bool) { return decodeUnsigned(8, LTODMaxNs, b) }

// DecodeLDT reads an LDT: nanoseconds since 1970-01-01.
func DecodeLDT(b []byte) (uint64, bool) { return decodeUnsigned(8, LDTMaxNs, b) }

// DecodeChar reads a CHAR.
func DecodeChar(b []byte) (uint64, bool) { return decodeUnsigned(1, noMax, b) }

// DecodeWChar reads a WCHAR, a UTF-16 code unit that is not a surrogate.
func DecodeWChar(b []byte) (uint64, bool) {
	v, ok := decodeUnsigned(2, noMax, b)
	return v, ok && notSurrogate(v)
}

// DecodeTime reads a TIME: signed milliseconds.
func DecodeTime(b []byte) (int64, bool) { return decodeSigned(4, b) }

// DecodeLTime reads an LTIME: signed nanoseconds.
func DecodeLTime(b []byte) (int64, bool) { return decodeSigned(8, b) }

func notSurrogate(u uint64) bool { return u < 0xD800 || u > 0xDFFF }

func bcd(n int) byte { return byte(n/10*16 + n%10) }

func unbcd(b byte) (int, bool) {
	if b>>4 > 9 || b&15 > 9 {
		return 0, false
	}
	return int(b>>4)*10 + int(b&15), true
}

func isLeap(y int) bool { return y%4 == 0 && (y%100 != 0 || y%400 == 0) }

func daysInMonth(y, m int) int {
	switch m {
	case 2:
		if isLeap(y) {
			return 29
		}
		return 28
	case 4, 6, 9, 11:
		return 30
	}
	return 31
}

func validDate(y, m, d int) bool { return m >= 1 && m <= 12 && d >= 1 && d <= daysInMonth(y, m) }

// DT is a DATE_AND_TIME value: eight BCD bytes, years 1990 to 2089.
type DT struct {
	Year, Month, Day, Hour, Minute, Second, Millisecond int
	Weekday                                             int // 1 (Sunday) to 7; any 0-15 is kept
}

// Valid reports whether the value can be written as a DT.
func (v DT) Valid() bool {
	return v.Year >= 1990 && v.Year <= 2089 && validDate(v.Year, v.Month, v.Day) && v.Hour >= 0 && v.Hour < 24 &&
		v.Minute >= 0 && v.Minute < 60 && v.Second >= 0 && v.Second < 60 && v.Millisecond >= 0 && v.Millisecond < 1000 &&
		v.Weekday >= 0 && v.Weekday < 16
}

// EncodeDT writes a DT value; it does not check it (see Valid).
func EncodeDT(v DT) []byte {
	yy := v.Year - 1900
	if v.Year >= 2000 {
		yy = v.Year - 2000
	}
	return []byte{bcd(yy), bcd(v.Month), bcd(v.Day), bcd(v.Hour), bcd(v.Minute), bcd(v.Second),
		bcd(v.Millisecond / 10), byte(v.Millisecond%10*16 + v.Weekday)}
}

// DecodeDT reads a DT value.
func DecodeDT(b []byte) (DT, bool) {
	if len(b) != 8 {
		return DT{}, false
	}
	var f [7]int
	for i := range f {
		n, ok := unbcd(b[i])
		if !ok {
			return DT{}, false
		}
		f[i] = n
	}
	year := 1900 + f[0]
	if f[0] < 90 {
		year = 2000 + f[0]
	}
	v := DT{year, f[1], f[2], f[3], f[4], f[5], f[6]*10 + int(b[7]>>4), int(b[7] & 15)}
	return v, b[7]>>4 <= 9 && v.Valid()
}

// DTL is a DTL value: twelve binary bytes, 1970-01-01 to 2262-04-11 23:47:16.854775807.
type DTL struct {
	Year, Month, Day, Weekday, Hour, Minute, Second int
	Nanosecond                                      int
}

func (v DTL) key() uint64 {
	return ((((uint64(v.Month)*32+uint64(v.Day))*24+uint64(v.Hour))*60+uint64(v.Minute))*60+uint64(v.Second))*1000000000 +
		uint64(v.Nanosecond)
}

// Valid reports whether the value can be written as a DTL.
func (v DTL) Valid() bool {
	return v.Year >= 1970 && v.Year <= 2262 && validDate(v.Year, v.Month, v.Day) && v.Weekday >= 1 && v.Weekday <= 7 &&
		v.Hour >= 0 && v.Hour < 24 && v.Minute >= 0 && v.Minute < 60 && v.Second >= 0 && v.Second < 60 &&
		v.Nanosecond >= 0 && v.Nanosecond < 1000000000 &&
		(v.Year < 2262 || v.key() <= DTL{2262, 4, 11, 0, 23, 47, 16, 854775807}.key())
}

// EncodeDTL writes a DTL value; it does not check it (see Valid).
func EncodeDTL(v DTL) []byte {
	return append(append(beN(2, uint64(v.Year)), byte(v.Month), byte(v.Day), byte(v.Weekday), byte(v.Hour),
		byte(v.Minute), byte(v.Second)), beN(4, uint64(v.Nanosecond))...)
}

// DecodeDTL reads a DTL value.
func DecodeDTL(b []byte) (DTL, bool) {
	if len(b) != 12 {
		return DTL{}, false
	}
	v := DTL{int(beVal(b[:2])), int(b[2]), int(b[3]), int(b[4]), int(b[5]), int(b[6]), int(b[7]), int(beVal(b[8:]))}
	return v, v.Valid()
}

var s5BaseMs = [4]uint64{10, 100, 1000, 10000}

// DecodeS5Time reads an S5TIME in milliseconds.
func DecodeS5Time(b []byte) (uint64, bool) {
	if len(b) != 2 || b[0]&15 > 9 || b[1]>>4 > 9 || b[1]&15 > 9 {
		return 0, false
	}
	count := uint64(b[0]&15)*100 + uint64(b[1]>>4)*10 + uint64(b[1]&15)
	return count * s5BaseMs[b[0]>>4&3], true
}

// EncodeS5Time writes milliseconds as an S5TIME with the finest time base that holds them,
// dropping what that base cannot hold.
func EncodeS5Time(ms uint64) []byte {
	base := 3
	switch {
	case ms/10 <= 999:
		base = 0
	case ms/100 <= 999:
		base = 1
	case ms/1000 <= 999:
		base = 2
	}
	count := ms / s5BaseMs[base]
	return []byte{byte(uint64(base)*16 + count/100), byte(count/10%10*16 + count%10)}
}
