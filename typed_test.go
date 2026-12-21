package s7

import (
	"bytes"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestStringCodecs(t *testing.T) {
	d, err := EncodeString("Grüß", 6)
	if err != nil || !bytes.Equal(d, []byte{6, 4, 'G', 'r', 0xFC, 0xDF, ' ', ' '}) {
		t.Fatalf("EncodeString: % x %v", d, err)
	}
	if s, err := DecodeString(d); err != nil || s != "Grüß" {
		t.Fatalf("DecodeString: %q %v", s, err)
	}
	for _, bad := range []struct {
		s string
		n int
	}{{"€", 4}, {"abcde", 4}, {"", 255}, {"", -1}} {
		if _, err := EncodeString(bad.s, bad.n); !errors.Is(err, ErrInvalidArgument) {
			t.Errorf("EncodeString(%q, %d): %v", bad.s, bad.n, err)
		}
	}
	for _, bad := range [][]byte{{4}, {4, 5, 'a', 'b', 'c', 'd', 'e'}, {255, 1, 'a'}, {4, 3, 'a'}} {
		if _, err := DecodeString(bad); !errors.Is(err, ErrProtocol) {
			t.Errorf("DecodeString(% x): %v", bad, err)
		}
	}

	w, err := EncodeWString("aΩ", 3)
	if err != nil || !bytes.Equal(w, []byte{0, 3, 0, 2, 0, 'a', 0x03, 0xA9, 0, 0}) {
		t.Fatalf("EncodeWString: % x %v", w, err)
	}
	if s, err := DecodeWString(w); err != nil || s != "aΩ" {
		t.Fatalf("DecodeWString: %q %v", s, err)
	}
	if _, err := EncodeWString("😀", 4); !errors.Is(err, ErrInvalidArgument) {
		t.Errorf("EncodeWString outside the BMP: %v", err)
	}
	if _, err := EncodeWString("abc", 2); !errors.Is(err, ErrInvalidArgument) {
		t.Errorf("EncodeWString too long: %v", err)
	}
	if _, err := EncodeWString("", 16383); !errors.Is(err, ErrInvalidArgument) {
		t.Errorf("EncodeWString maximum: %v", err)
	}
	for _, bad := range [][]byte{{0, 1, 0}, {0, 1, 0, 2, 0, 'a', 0, 'b'}, {0x40, 0, 0, 0}, {0, 2, 0, 2, 0, 'a'}} {
		if _, err := DecodeWString(bad); !errors.Is(err, ErrProtocol) {
			t.Errorf("DecodeWString(% x): %v", bad, err)
		}
	}
}

func TestParseProcessImagePartitions(t *testing.T) {
	raw := []byte{0, 4, 0, 2, // LENTHDR, N_DR
		0, 0x03, 1, 0,
		3, 0x0C, 61, 0xAA, // the reserved byte is not read
		0xFF} // bytes after the records are ignored
	want := []ProcessImagePartition{{Partition: 0, Usage: 3, OB: 1}, {Partition: 3, Usage: 0x0C, OB: 61}}
	got, err := ParseProcessImagePartitions(raw)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("%+v %v", got, err)
	}
	if got, err := ParseProcessImagePartitions([]byte{0, 4, 0, 0}); err != nil || len(got) != 0 {
		t.Fatalf("empty: %+v %v", got, err)
	}
	for _, bad := range [][]byte{nil, {0, 4, 0}, {0, 8, 0, 1, 0, 0, 0, 0, 0, 0, 0, 0}, {0, 4, 0, 2, 0, 0, 0, 0}, {0, 4, 0, 1, 0, 0, 0}} {
		if _, err := ParseProcessImagePartitions(bad); !errors.Is(err, ErrProtocol) {
			t.Errorf("% x: %v", bad, err)
		}
	}
}

func TestEmulatorTyped(t *testing.T) {
	c := emulator(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check := func(label string, got, want any, err error) {
		t.Helper()
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %v want %v (%v)", label, got, want, err)
		}
	}
	// DB3 offsets 20-91 are free in the other emulator tests.
	must(c.DBWrite(3, 20, make([]byte, 72)))
	must(c.DBWriteBool(3, 20, 5, true))
	must(c.DBWriteBool(3, 20, 1, true))
	must(c.DBWriteBool(3, 20, 5, false))
	b, err := c.DBReadByte(3, 20)
	check("bool byte", b, byte(0x02), err)
	v, err := c.DBReadBool(3, 20, 1)
	check("bool", v, true, err)
	if _, err := c.DBReadBool(3, 20, 8); !errors.Is(err, ErrInvalidArgument) {
		t.Errorf("bit 8: %v", err)
	}
	must(c.DBWriteByte(3, 21, 0xA5))
	must(c.DBWriteInt(3, 22, -2))
	must(c.DBWriteUInt(3, 24, 65000))
	must(c.DBWriteDInt(3, 26, -100000))
	must(c.DBWriteUDInt(3, 30, 4000000000))
	must(c.DBWriteReal(3, 34, 3.5))
	must(c.DBWriteLReal(3, 38, -2.25))
	raw, err := c.DBRead(3, 21, 25)
	check("raw", raw, []byte{0xA5, 0xFF, 0xFE, 0xFD, 0xE8, 0xFF, 0xFE, 0x79, 0x60, 0xEE, 0x6B, 0x28, 0x00,
		0x40, 0x60, 0, 0, 0xC0, 0x02, 0x00, 0, 0, 0, 0, 0}, err)
	i16, err := c.DBReadInt(3, 22)
	check("int", i16, int16(-2), err)
	u16, err := c.DBReadWord(3, 24)
	check("word", u16, uint16(65000), err)
	i32, err := c.DBReadDInt(3, 26)
	check("dint", i32, int32(-100000), err)
	u32, err := c.DBReadDWord(3, 30)
	check("dword", u32, uint32(4000000000), err)
	f32, err := c.DBReadReal(3, 34)
	check("real", f32, float32(3.5), err)
	f64, err := c.DBReadLReal(3, 38)
	check("lreal", f64, -2.25, err)
	must(c.DBWriteString(3, 46, "hello", 20))
	s, err := c.DBReadString(3, 46)
	check("string", s, "hello", err)
	raw, err = c.DBRead(3, 46, 22)
	check("string bytes", raw, append([]byte{20, 5, 'h', 'e', 'l', 'l', 'o'}, []byte(strings.Repeat(" ", 15))...), err)
	must(c.DBWriteWString(3, 68, "Ωmega", 10))
	s, err = c.DBReadWString(3, 68)
	check("wstring", s, "Ωmega", err)
	// DB1 holds bytes(range(256)) * 4.
	i16, err = c.DBReadInt(1, 0xFE)
	check("DB1 int", i16, int16(-257), err)
	u32, err = c.DBReadUDInt(1, 4)
	check("DB1 udint", u32, uint32(0x04050607), err)
}

func TestEmulatorForce(t *testing.T) {
	c := emulator(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	read := func(area Area) byte {
		t.Helper()
		d, err := c.ReadArea(area, 0, 20, 1)
		if err != nil {
			t.Fatal(err)
		}
		return d[0]
	}
	must(c.ABWrite(20, []byte{0}))
	must(c.EBWrite(20, []byte{0}))
	must(c.ForceBit(AreaPA, 20, 3, true))
	must(c.ForceBit(AreaPA, 20, 0, true))
	if got := read(AreaPA); got != 0x09 {
		t.Fatalf("PA20 %02x", got)
	}
	must(c.CancelForce(AreaPA, 20, 3))
	if got := read(AreaPA); got != 0x01 {
		t.Fatalf("PA20 after cancel %02x", got)
	}
	must(c.ForceBit(AreaPE, 20, 7, true))
	if got := read(AreaPE); got != 0x80 {
		t.Fatalf("PE20 %02x", got)
	}
	if err := c.ForceBit(AreaDB, 0, 0, true); !errors.Is(err, ErrInvalidArgument) {
		t.Errorf("DB force: %v", err)
	}
	if err := c.ForceBit(AreaPA, 0, 8, true); !errors.Is(err, ErrInvalidArgument) {
		t.Errorf("bit 8: %v", err)
	}
	// Neither emulator serves SZL 0x0025, like an S7-1200/1500: the refusal is an error and
	// the connection stays usable.
	if table, err := c.ReadProcessImagePartitions(); !errors.Is(err, ErrPLC) {
		t.Fatalf("process image partitions %+v %v", table, err)
	}
	if got := read(AreaPA); got != 0x01 {
		t.Fatalf("PA20 after the process image partitions %02x", got)
	}
}
