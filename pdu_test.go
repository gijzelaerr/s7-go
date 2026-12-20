package s7

import (
	"bytes"
	"encoding/hex"
	"errors"
	"testing"
)

func mustHex(t testing.TB, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// Byte-exact requests, from s7-lean's conformance corpus (decode.json).
func TestEncodedRequests(t *testing.T) {
	for _, tc := range []struct {
		name string
		got  func() ([]byte, error)
		want string
	}{
		{"read clock", func() ([]byte, error) { return EncodeReadClock(0) }, "3207000000000008000400011204114701000a000000"},
		{"plc stop", func() ([]byte, error) { return EncodePLCStop(0) }, "3201000000000010000029000000000009505f50524f4752414d"},
		{"cold start", func() ([]byte, error) { return EncodePLCColdStart(0) }, "3201000000000016000028000000000000fd0002432009505f50524f4752414d"},
		{"block info", func() ([]byte, error) { return EncodeBlockInfo(1, BlockOB, 0) }, "3207000000010008000c0001120411430300ff0900083038303030303041"},
		{"insert", func() ([]byte, error) { return EncodeInsertBlock(3, BlockOB, 0) }, "320100000003001a000028000000000000fd000a01003038303030303050055f494e5345"},
		{"download", func() ([]byte, error) { return EncodeRequestDownload(4, BlockOB, 1, 0, 0) }, "320100000004002000001a00010000000000095f30383030303031500d31303030303030303030303030"},
		{"szl", func() ([]byte, error) { return EncodeReadSZL(0, 0x11, 0) }, "320700000000000800080001120411440100ff09000400110000"},
		{"szl next", func() ([]byte, error) { return EncodeReadSZLContinuation(6, 0) }, "320700000006000c00040001120812440100000000000a000000"},
		{"db read", func() ([]byte, error) { return EncodeReadRequest(8, Item{Area: AreaDB, DB: 1, Count: 1}) }, "320100000008000e00000401120a10020001000184000000"},
		{"download fragment", func() ([]byte, error) { return EncodeDownloadFragment(9, false, nil) }, "3203000000090002000400001b01000000fb"},
	} {
		got, err := tc.got()
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if hex.EncodeToString(got) != tc.want {
			t.Errorf("%s: %x, want %s", tc.name, got, tc.want)
		}
	}
}

func TestReadResponse(t *testing.T) {
	r, err := DecodeResponse(mustHex(t, "3203000000010002000800000401ff04002011223344"))
	if err != nil {
		t.Fatal(err)
	}
	data, err := DecodeReadResponse(1, Item{Area: AreaDB, DB: 1, Count: 4}, r)
	if err != nil || !bytes.Equal(data, []byte{0x11, 0x22, 0x33, 0x44}) {
		t.Fatalf("% x, %v", data, err)
	}
	// Another reference, or another size, is refused.
	if _, err := DecodeReadResponse(2, Item{Area: AreaDB, DB: 1, Count: 4}, r); !errors.Is(err, ErrProtocol) {
		t.Fatalf("wrong reference: %v", err)
	}
	if _, err := DecodeReadResponse(1, Item{Area: AreaDB, DB: 1, Count: 3}, r); !errors.Is(err, ErrProtocol) {
		t.Fatalf("wrong size: %v", err)
	}
	// An item error is a PLC error.
	r, _ = DecodeResponse(mustHex(t, "32030000000100020004000004010a000000"))
	if _, err := DecodeReadResponse(1, Item{Area: AreaDB, DB: 1, Count: 4}, r); !errors.Is(err, ErrPLC) {
		t.Fatalf("item error: %v", err)
	}
}

func TestMultiReadResponse(t *testing.T) {
	// Three items: one byte (padded), a failed item, two bytes.
	pdu := mustHex(t, "3203000000010002001000000403ff040008aa000a000000ff040010bbcc")
	r, err := DecodeResponse(pdu)
	if err != nil {
		t.Fatal(err)
	}
	items := []Item{{Area: AreaDB, DB: 1, Count: 1}, {Area: AreaDB, DB: 1, Count: 1}, {Area: AreaDB, DB: 1, Count: 2}}
	rs, err := DecodeMultiReadResponse(1, items, r)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(rs[0].Data, []byte{0xAA}) || rs[1].Code != 0x0A || !bytes.Equal(rs[2].Data, []byte{0xBB, 0xCC}) {
		t.Fatalf("%+v", rs)
	}
}

func TestPassword(t *testing.T) {
	got, err := EncodePassword("secret")
	if err != nil {
		t.Fatal(err)
	}
	// python-snap7: S7Protocol.encode_password("secret").hex()
	if hex.EncodeToString(got) != "2630101720365543" {
		t.Fatalf("%x", got)
	}
	if _, err := EncodePassword("toolongpw"); err == nil {
		t.Fatal("a nine-character password was accepted")
	}
}

func TestClockRoundTrip(t *testing.T) {
	c := Clock{Year: 2089, Month: 12, Day: 31, Hour: 23, Minute: 59, Second: 59, Millisecond: 999, Weekday: 7}
	b, err := EncodeClock(c)
	if err != nil {
		t.Fatal(err)
	}
	back, err := DecodeClock(b)
	if err != nil || back != c {
		t.Fatalf("%+v, %v", back, err)
	}
	if _, err := EncodeClock(Clock{Year: 2023, Month: 2, Day: 29, Weekday: 1}); err == nil {
		t.Fatal("29 February 2023 was accepted")
	}
}

func TestRoutedConnectionRequest(t *testing.T) {
	route := Route{SubnetFirst: 0x0152, SubnetSecond: 0x0013, Address: []byte{192, 168, 0, 10}, TSAP: TSAP(1, 0, 2)}
	cr, err := EncodeConnectionRequest(1, 0x0100, nil, &route, 0x0A)
	if err != nil {
		t.Fatal(err)
	}
	if len(cr) != 70 || cr[0] != 69 {
		t.Fatalf("% x", cr)
	}
	back, err := DecodeRoutedTSAP(cr[39:67])
	if err != nil || back.SubnetFirst != 0x0152 || back.SubnetSecond != 0x13 || !bytes.Equal(back.Address, route.Address) || back.TSAP != 0x0102 {
		t.Fatalf("%+v, %v", back, err)
	}
	a, b, err := ParseSubnetID("0152-0013")
	if err != nil || a != 0x0152 || b != 0x0013 {
		t.Fatal(a, b, err)
	}
}

// The decoders fail with an error, never a panic, on any input.
func FuzzDecoders(f *testing.F) {
	f.Add(mustHex(f, "3203000000010002000800000401ff04002011223344"))
	f.Add(mustHex(f, "320700000001000c0010000112081284010322000000ff09000c042400000004000100000008"))
	f.Add(mustHex(f, "3203000000010002000700001e01000300fbaabbcc"))
	f.Fuzz(func(t *testing.T, b []byte) {
		if r, err := DecodeResponse(b); err == nil {
			_, _ = DecodeReadResponse(r.Reference, Item{Area: AreaDB, Count: 4}, r)
			_, _ = DecodeMultiReadResponse(r.Reference, []Item{{Area: AreaDB, Count: 1}, {Area: AreaCT, Count: 2}}, r)
			_, _ = DecodeWriteResponse(r.Reference, 2, r)
			_, _ = DecodeUploadFragment(r.Reference, r)
			_, _ = DecodeStartUpload(r.Reference, r)
			_ = DecodePLCControl(r.Reference, FunctionPLCControl, r)
			_, _ = DecodeSetupCommunication(r.Reference, r)
		}
		_, _ = DecodeUserDataResponse(1, GroupSZL, SubReadSZL, b)
		_, _ = DecodeJob(b)
		_, _ = DecodeBlockCounts(b)
		_, _ = DecodeBlockEntries(b)
		_, _ = DecodeBlockInfo(b)
		_, _ = DecodeClock(b)
		_, _ = DecodeRoutedTSAP(b)
		_, _ = DecodeTPKT(b)
		_, _ = decodeConnectionConfirm(b)
	})
}
