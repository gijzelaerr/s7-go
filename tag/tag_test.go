package tag

import (
	"errors"
	"reflect"
	"testing"
)

func TestParse(t *testing.T) {
	cases := []struct {
		in      string
		dialect Dialect
		want    Tag
		plc4x   string
		nodeS7  string
	}{
		{"DB1.DBX0.3:BOOL", PLC4X, Tag{AreaDB, 1, 0, 3, "BOOL", 1}, "DB1.DBX0.3:BOOL", "DB1,X0.3"},
		{"db1:10:real[5]", PLC4X, Tag{AreaDB, 1, 10, 0, "REAL", 5}, "DB1:10:REAL[5]", ""},
		{"DB1.DBX9.4:BOOL[6]", PLC4X, Tag{AreaDB, 1, 9, 4, "BOOL", 6}, "DB1.DBX9.4:BOOL[6]", ""},
		{"i0.0:bool[16]", PLC4X, Tag{AreaPE, 0, 0, 0, "BOOL", 16}, "I0.0:BOOL[16]", ""},
		{"%MW20:WORD", PLC4X, Tag{AreaMK, 0, 20, 0, "WORD", 1}, "M20:WORD", "MW20"},
		{"DB2:4:STRING[10]", PLC4X, Tag{AreaDB, 2, 4, 0, "STRING[10]", 1}, "DB2:4:STRING[10]", "DB2,S4.10"},
		{"DB1,R4", NodeS7, Tag{AreaDB, 1, 4, 0, "REAL", 1}, "DB1:4:REAL", "DB1,R4"},
		{"DB1,S10.20", NodeS7, Tag{AreaDB, 1, 10, 0, "STRING[20]", 1}, "DB1:10:STRING[20]", "DB1,S10.20"},
		{"M10.5", NodeS7, Tag{AreaMK, 0, 10, 5, "BOOL", 1}, "M10.5:BOOL", "M10.5"},
		{"EW22", NodeS7, Tag{AreaPE, 0, 22, 0, "WORD", 1}, "I22:WORD", "IW22"},
	}
	for _, c := range cases {
		d, got, err := ParseDialect(c.in, false)
		if err != nil || d != c.dialect || got != c.want {
			t.Errorf("ParseDialect(%q) = %v, %+v, %v", c.in, d, got, err)
			continue
		}
		if s := got.String(); s != c.plc4x {
			t.Errorf("%q renders as %q, want %q", c.in, s, c.plc4x)
		}
		n, ok := got.NodeS7()
		if n != c.nodeS7 || ok != (c.nodeS7 != "") {
			t.Errorf("%q renders in nodeS7 as %q, %v", c.in, n, ok)
		}
	}
	for _, bad := range []string{"", "DB1.DBX0.8:BOOL", "DB1:0.1:INT", "DB1:0:INT[0]", "M10", "DB1,Q4", "DB1:0:FOO", "DB1:0:ÄNT"} {
		if _, err := Parse(bad); !errors.Is(err, ErrSyntax) {
			t.Errorf("Parse(%q) = %v, want ErrSyntax", bad, err)
		}
	}
	if _, err := Parse("M10.5"); err == nil {
		t.Error("strict Parse accepted an address with neither ',' nor ':'")
	}
}

func TestSize(t *testing.T) {
	for in, want := range map[string]int{"DB1.DBX0.6:BOOL[3]": 2, "DB1:0:STRING[10]": 12, "DB1:0:WSTRING[10]": 24,
		"DB1:0:FSTRING[10]": 10, "DB1:0:DTL[2]": 24, "DB1:0:LREAL": 8} {
		tg, err := Parse(in)
		if err != nil {
			t.Fatal(err)
		}
		if n, ok := tg.Size(); !ok || n != want {
			t.Errorf("%s: size %d, %v", in, n, ok)
		}
	}
}

func TestValues(t *testing.T) {
	cases := []struct {
		datatype string
		count    int
		bit      int
		bytes    []byte
		values   []Value
	}{
		{"BOOL", 3, 6, []byte{0x40, 0x01}, []Value{true, false, true}},
		{"INT", 2, 0, []byte{0xFF, 0xFE, 0x00, 0x05}, []Value{int64(-2), int64(5)}},
		{"REAL", 1, 0, []byte{0x3F, 0xC0, 0, 0}, []Value{float32(1.5)}},
		{"STRING[4]", 1, 0, []byte{4, 2, 'h', 0xE9, ' ', ' '}, []Value{"hé"}},
		{"FSTRING[4]", 1, 0, []byte{'a', 'b', ' ', ' '}, []Value{"ab"}},
		{"WSTRING[2]", 1, 0, []byte{0, 2, 0, 1, 0x03, 0xA9, 0, 0}, []Value{"Ω"}},
		{"DATE", 1, 0, []byte{0x41, 0x3C}, []Value{uint64(16700)}},
		{"S5TIME", 1, 0, []byte{0x21, 0x23}, []Value{uint64(123000)}},
		{"DT", 1, 0, []byte{0x26, 0x12, 0x20, 0x13, 0x14, 0x15, 0x12, 0x31},
			[]Value{DT{2026, 12, 20, 13, 14, 15, 123, 1}}},
	}
	for _, c := range cases {
		tg := Tag{Area: AreaDB, DB: 1, Bit: c.bit, Datatype: c.datatype, Count: c.count}
		got, err := Decode(tg, c.bytes)
		if err != nil || !reflect.DeepEqual(got, c.values) {
			t.Errorf("Decode %s %x = %v, %v", c.datatype, c.bytes, got, err)
		}
		current := make([]byte, len(c.bytes))
		if c.datatype == "BOOL" {
			current = c.bytes
		}
		enc, err := Encode(tg, current, c.values)
		if err != nil || !reflect.DeepEqual(enc, c.bytes) {
			t.Errorf("Encode %s %v = %x, %v", c.datatype, c.values, enc, err)
		}
	}
	refuse := []struct {
		datatype string
		value    Value
	}{{"INT", int64(40000)}, {"BYTE", uint64(256)}, {"STRING[2]", "abc"}, {"STRING[4]", "Ω"},
		{"WSTRING[4]", "😀"}, {"FSTRING[4]", "a "}, {"DATE", uint64(DateMaxDays + 1)}, {"REAL", 1.5},
		{"DT", DT{2026, 2, 30, 0, 0, 0, 0, 1}}, {"S5TIME", uint64(12345)}}
	for _, r := range refuse {
		if _, err := Encode(Tag{Datatype: r.datatype, Count: 1}, nil, []Value{r.value}); !errors.Is(err, ErrValue) {
			t.Errorf("Encode %s %v = %v, want ErrValue", r.datatype, r.value, err)
		}
	}
}

func TestParseSpecification(t *testing.T) {
	spec := "# a comment\n0.0 running BOOL\n2   speed  INT\n\n4.0 name STRING[20]\n2 speed DINT\nbad line"
	want := []SpecEntry{{"running", "0.0", "BOOL"}, {"speed", "2", "DINT"}, {"name", "4.0", "STRING[20]"}}
	if got := ParseSpecification(spec); !reflect.DeepEqual(got, want) {
		t.Errorf("ParseSpecification = %+v", got)
	}
	if b, bit, isBool, ok := want[0].RowOffset(); b != 0 || bit != 0 || !isBool || !ok {
		t.Error("RowOffset of a BOOL")
	}
}

func FuzzTag(f *testing.F) {
	for _, s := range []string{"DB1.DBX0.3:BOOL", "DB1,S10.20", "M10.5", "%IW2:INT[3]", "DB1:0:WSTRING[4]"} {
		f.Add(s, []byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12})
	}
	f.Fuzz(func(t *testing.T, address string, data []byte) {
		_, tg, err := ParseDialect(address, false)
		if err != nil {
			return
		}
		again, err := ParsePLC4X(tg.String())
		if size, ok := tg.Size(); ok && tg.Count > 0 && (err != nil || again != tg) {
			t.Fatalf("%q renders as %q, which parses as %+v, %v", address, tg.String(), again, err)
		} else if ok && size <= len(data) {
			if vs, err := Decode(tg, data[:size]); err == nil {
				if _, err := Encode(tg, data[:size], vs); err != nil {
					t.Fatalf("%s: %v decodes but does not encode: %v", tg, vs, err)
				}
			}
		}
		if n, ok := tg.NodeS7(); ok {
			if back, err := ParseNodeS7(n); err != nil || back != tg {
				t.Fatalf("%+v renders in nodeS7 as %q, which parses as %+v, %v", tg, n, back, err)
			}
		}
	})
}
