package s7

import (
	"fmt"
	"time"
)

// USER_DATA function groups and subfunctions.
const (
	GroupBlockInfo = 0x03
	GroupSZL       = 0x04
	GroupSecurity  = 0x05
	GroupClock     = 0x07

	SubListAll          = 0x01
	SubListBlocksOfType = 0x02
	SubBlockInfo        = 0x03
	SubReadSZL          = 0x01
	SubSetPassword      = 0x01
	SubClearPassword    = 0x02
	SubReadClock        = 0x01
	SubSetClock         = 0x02

	userDataRequestMethod  = 0x11
	userDataResponseMethod = 0x12
	userDataRequestType    = 0x40
	userDataResponseType   = 0x80
)

// userDataParameters is the parameter section of a USER_DATA request; a continuation
// carries the previous response's sequence number.
func userDataParameters(group, subfunction, sequence byte, continuation bool) []byte {
	if continuation {
		return []byte{0, 1, 0x12, 0x08, userDataResponseMethod, userDataRequestType | group, subfunction, sequence, 0, 0, 0, 0}
	}
	return []byte{0, 1, 0x12, 0x04, userDataRequestMethod, userDataRequestType | group, subfunction, sequence}
}

var emptyUserData = []byte{0x0A, 0, 0, 0}

// EncodeReadSZL is the USER_DATA request for SZL id and index.
func EncodeReadSZL(reference, id, index uint16) ([]byte, error) {
	return encodeUserData(reference, userDataParameters(GroupSZL, SubReadSZL, 0, false),
		concat([]byte{0xFF, transportOctet}, be16(4), be16(id), be16(index)))
}

// EncodeReadSZLContinuation asks for the next fragment of an SZL answer.
func EncodeReadSZLContinuation(reference uint16, sequence byte) ([]byte, error) {
	return EncodeUserDataContinuation(reference, GroupSZL, SubReadSZL, sequence)
}

// EncodeUserDataContinuation asks for the next fragment of a USER_DATA answer.
func EncodeUserDataContinuation(reference uint16, group, subfunction, sequence byte) ([]byte, error) {
	return encodeUserData(reference, userDataParameters(group, subfunction, sequence, true), emptyUserData)
}

// EncodeReadClock is the USER_DATA request for the PLC clock.
func EncodeReadClock(reference uint16) ([]byte, error) {
	return encodeUserData(reference, userDataParameters(GroupClock, SubReadClock, 0, false), emptyUserData)
}

// EncodeSetClock sets the PLC clock to the 10-byte payload of EncodeClock.
func EncodeSetClock(reference uint16, payload []byte) ([]byte, error) {
	if len(payload) != 10 {
		return nil, invalidArgument("clock payload must be 10 bytes")
	}
	return encodeUserData(reference, userDataParameters(GroupClock, SubSetClock, 0, false),
		concat([]byte{0xFF, transportOctet}, be16(10), payload))
}

// EncodeSetPassword sends a session password encoded by EncodePassword.
func EncodeSetPassword(reference uint16, encoded []byte) ([]byte, error) {
	if len(encoded) != 8 {
		return nil, invalidArgument("encoded session password must be 8 bytes")
	}
	return encodeUserData(reference, userDataParameters(GroupSecurity, SubSetPassword, 0, false),
		concat([]byte{0xFF, transportOctet}, be16(8), encoded))
}

// EncodeClearPassword clears the session password.
func EncodeClearPassword(reference uint16) ([]byte, error) {
	return encodeUserData(reference, userDataParameters(GroupSecurity, SubClearPassword, 0, false), emptyUserData)
}

// EncodePassword encodes a session password of one to eight ASCII characters as Snap7
// does: padded with spaces, XORed with 0x55 and chained to the byte two before.
func EncodePassword(password string) ([]byte, error) {
	if len(password) < 1 || len(password) > 8 {
		return nil, invalidArgument("session password must contain between one and eight ASCII characters")
	}
	raw := []byte("        ")
	for i := 0; i < len(password); i++ {
		if password[i] > 0x7F {
			return nil, invalidArgument("session password must be ASCII")
		}
		raw[i] = password[i]
	}
	out := make([]byte, 8)
	for i := range out {
		out[i] = raw[i] ^ 0x55
		if i >= 2 {
			out[i] ^= out[i-2]
		}
	}
	return out, nil
}

// UserDataResponse is a decoded USER_DATA response.
type UserDataResponse struct {
	Reference         uint16
	Group             byte
	Subfunction       byte
	Sequence          byte
	DataUnitReference byte
	MoreData          bool
	ReturnCode        byte
	TransportSize     byte
	Payload           []byte
}

func supportsNullAck(group, subfunction byte) bool {
	return (group == GroupClock && subfunction == SubSetClock) ||
		(group == GroupSecurity && (subfunction == SubSetPassword || subfunction == SubClearPassword))
}

// DecodeUserDataResponse decodes a USER_DATA response to the request with the given
// reference, function group and subfunction, as s7-lean's decodeUserDataResponse does.
func DecodeUserDataResponse(reference uint16, group, subfunction byte, pdu []byte) (UserDataResponse, error) {
	var zero UserDataResponse
	c := newCursor(pdu)
	id, err := c.u8()
	if err != nil {
		return zero, err
	}
	if id != protocolID {
		return zero, decodeError(0, "expected S7 protocol ID 0x32")
	}
	t, err := c.u8()
	if err != nil {
		return zero, err
	}
	if t != pduUserData {
		return zero, decodeError(1, "expected S7 USER_DATA response")
	}
	if _, err := c.u16(); err != nil {
		return zero, err
	}
	ref, err := c.u16()
	if err != nil {
		return zero, err
	}
	if ref != reference {
		return zero, decodeError(4, fmt.Sprintf("expected PDU reference %d, got %d", reference, ref))
	}
	pl, err := c.u16()
	if err != nil {
		return zero, err
	}
	dl, err := c.u16()
	if err != nil {
		return zero, err
	}
	if len(pdu) != jobHeaderSize+int(pl)+int(dl) {
		return zero, decodeError(6, "S7 section lengths do not match the PDU")
	}
	if pl != 12 {
		return zero, decodeError(jobHeaderSize, "USER_DATA response parameters must be 12 bytes")
	}
	p, _ := c.bytes(12)
	data, _ := c.bytes(int(dl))
	if p[0] != 0 || p[1] != 1 || p[2] != 0x12 {
		return zero, decodeError(jobHeaderSize, "invalid USER_DATA parameter header")
	}
	if p[3] != 8 {
		return zero, decodeError(jobHeaderSize+3, "invalid USER_DATA response parameter length")
	}
	if p[4] != userDataResponseMethod {
		return zero, decodeError(jobHeaderSize+4, "invalid USER_DATA response method")
	}
	typeGroup := p[5]
	if typeGroup&0xF0 != userDataResponseType || typeGroup&0x0F != group {
		return zero, groupMismatch(typeGroup, p, data)
	}
	if p[6] != subfunction {
		return zero, decodeError(jobHeaderSize+6, "unexpected USER_DATA subfunction")
	}
	last := p[9]
	if last != 0 && last != 1 {
		return zero, decodeError(jobHeaderSize+9, "invalid USER_DATA continuation flag")
	}
	if code := uint16(p[10])<<8 | uint16(p[11]); code != 0 {
		return zero, &PLCError{Operation: "USER_DATA request", Code: code}
	}
	if len(data) < 4 {
		return zero, decodeError(jobHeaderSize+12, "USER_DATA data section is truncated")
	}
	rc, ts := data[0], data[1]
	length := int(data[2])<<8 | int(data[3])
	nullAck := rc == 0x0A && supportsNullAck(group, subfunction)
	if rc != returnCodeOK && !nullAck {
		return zero, &PLCError{Operation: "USER_DATA item", Code: uint16(rc)}
	}
	if nullAck {
		if ts != 0 || length != 0 || last != 0 {
			return zero, decodeError(jobHeaderSize+12, "USER_DATA null acknowledgement must be complete and empty")
		}
	} else if ts != transportOctet {
		return zero, decodeError(jobHeaderSize+13, fmt.Sprintf("expected USER_DATA octet transport size, got %d", ts))
	}
	if 4+length != len(data) {
		if 4+length > len(data) {
			return zero, decodeError(jobHeaderSize+16, "USER_DATA payload is truncated")
		}
		return zero, decodeError(jobHeaderSize+16+length, "USER_DATA payload has trailing bytes")
	}
	return UserDataResponse{
		Reference: ref, Group: group, Subfunction: p[6], Sequence: p[7], DataUnitReference: p[8],
		MoreData: last != 0, ReturnCode: rc, TransportSize: ts, Payload: data[4:],
	}, nil
}

// groupMismatch is the error for a response of another type or function group: a PLC
// refusal when it is one (a response with an error code and no data), else a protocol error.
func groupMismatch(typeGroup byte, p, data []byte) error {
	if typeGroup&0xF0 == userDataResponseType && p[9] == 0 && len(data) == 4 {
		code := uint16(p[10])<<8 | uint16(p[11])
		if code != 0 && data[0] != returnCodeOK && data[2] == 0 && data[3] == 0 {
			return &PLCError{Operation: "USER_DATA request", Code: code}
		}
	}
	return decodeError(jobHeaderSize+5, "unexpected USER_DATA type or function group")
}

// SZL is a system status list as read_szl returns it.
type SZL struct {
	ID           uint16
	Index        uint16
	RecordLength uint16
	RecordCount  uint16
	Data         []byte
}

// Records splits the SZL data into its records.
func (s SZL) Records() [][]byte {
	n := int(s.RecordLength)
	if n == 0 {
		return nil
	}
	var out [][]byte
	for i := 0; i+n <= len(s.Data); i += n {
		out = append(out, s.Data[i:i+n])
	}
	return out
}

// Clock is the PLC date and time in its 10-byte clock payload.
type Clock struct {
	Year, Month, Day, Hour, Minute, Second, Millisecond int
	// Weekday is 1 (Sunday) to 7 (Saturday).
	Weekday int
}

// Time is the clock as a time.Time in loc (the PLC keeps no time zone).
func (c Clock) Time(loc *time.Location) time.Time {
	return time.Date(c.Year, time.Month(c.Month), c.Day, c.Hour, c.Minute, c.Second, c.Millisecond*int(time.Millisecond), loc)
}

// ClockOf is the clock reading of t, its weekday S7's (1 Sunday to 7 Saturday).
func ClockOf(t time.Time) Clock {
	return Clock{Year: t.Year(), Month: int(t.Month()), Day: t.Day(), Hour: t.Hour(), Minute: t.Minute(),
		Second: t.Second(), Millisecond: t.Nanosecond() / int(time.Millisecond), Weekday: int(t.Weekday()) + 1}
}

func isLeap(y int) bool { return y%400 == 0 || (y%4 == 0 && y%100 != 0) }

func daysInMonth(y, m int) int {
	switch m {
	case 2:
		if isLeap(y) {
			return 29
		}
		return 28
	case 4, 6, 9, 11:
		return 30
	case 1, 3, 5, 7, 8, 10, 12:
		return 31
	}
	return 0
}

func (c Clock) validate() error {
	switch {
	case c.Year < 1990 || c.Year > 2089:
		return fmt.Errorf("S7 clock year must be between 1990 and 2089")
	case c.Month < 1 || c.Month > 12:
		return fmt.Errorf("month must be between 1 and 12")
	case c.Day < 1 || c.Day > daysInMonth(c.Year, c.Month):
		return fmt.Errorf("day is invalid for the month")
	case c.Hour < 0 || c.Hour > 23 || c.Minute < 0 || c.Minute > 59 || c.Second < 0 || c.Second > 59:
		return fmt.Errorf("time of day is out of range")
	case c.Millisecond < 0 || c.Millisecond > 999:
		return fmt.Errorf("millisecond must be between 0 and 999")
	case c.Weekday < 1 || c.Weekday > 7:
		return fmt.Errorf("weekday must be between 1 and 7")
	}
	return nil
}

func bcd(v int) byte { return byte(v/10*16 + v%10) }

// EncodeClock is the 10-byte payload that sets the clock.
func EncodeClock(c Clock) ([]byte, error) {
	if err := c.validate(); err != nil {
		return nil, invalidArgument("%v", err)
	}
	return []byte{0, 0x19, bcd(c.Year % 100), bcd(c.Month), bcd(c.Day), bcd(c.Hour), bcd(c.Minute),
		bcd(c.Second), bcd(c.Millisecond / 10), byte(c.Millisecond%10*16 + c.Weekday)}, nil
}

// DecodeClock decodes the 10-byte payload of a read-clock answer.
func DecodeClock(payload []byte) (Clock, error) {
	if len(payload) != 10 {
		return Clock{}, decodeError(0, "clock payload must contain 10 bytes")
	}
	digits := func(i int) (int, error) {
		v := payload[i]
		if v>>4 > 9 || v&0x0F > 9 {
			return 0, decodeError(i, "invalid BCD byte")
		}
		return int(v>>4)*10 + int(v&0x0F), nil
	}
	if payload[9]>>4 > 9 {
		return Clock{}, decodeError(9, "invalid BCD millisecond digit")
	}
	var f [7]int
	for i := range f {
		v, err := digits(2 + i)
		if err != nil {
			return Clock{}, err
		}
		f[i] = v
	}
	year := 1900 + f[0]
	if f[0] < 90 {
		year = 2000 + f[0]
	}
	c := Clock{Year: year, Month: f[1], Day: f[2], Hour: f[3], Minute: f[4], Second: f[5],
		Millisecond: f[6]*10 + int(payload[9]>>4), Weekday: int(payload[9] & 0x0F)}
	if err := c.validate(); err != nil {
		return Clock{}, decodeError(0, err.Error())
	}
	return c, nil
}
