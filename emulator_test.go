package s7

import (
	"bytes"
	"context"
	"errors"
	"net"
	"os"
	"strconv"
	"testing"
	"time"
)

// emulator connects to python-snap7's server emulator that integration/run.py starts and
// names in S7_EMULATOR; the test is skipped without it.
func emulator(t *testing.T) *Client {
	t.Helper()
	address := os.Getenv("S7_EMULATOR")
	if address == "" {
		t.Skip("S7_EMULATOR is not set; integration/run.py sets it")
	}
	host, portText, err := net.SplitHostPort(address)
	if err != nil {
		t.Fatal(err)
	}
	port, _ := strconv.Atoi(portText)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, err := Connect(ctx, host, 0, 1, &Options{Port: port})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func TestEmulatorConnect(t *testing.T) {
	c := emulator(t)
	if c.PDULength() < 240 {
		t.Fatalf("PDU length %d", c.PDULength())
	}
}

func TestEmulatorDB(t *testing.T) {
	c := emulator(t)
	got, err := c.DBRead(1, 10, 6)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, []byte{10, 11, 12, 13, 14, 15}) {
		t.Fatalf("DB1.10: % x", got)
	}
	if err := c.DBWrite(3, 4, []byte{1, 2, 3}); err != nil {
		t.Fatal(err)
	}
	got, err = c.DBRead(3, 3, 5)
	if err != nil || !bytes.Equal(got, []byte{0, 1, 2, 3, 0}) {
		t.Fatalf("DB3 after write: % x, %v", got, err)
	}
}

// A range larger than the PDU is read and written in chunks.
func TestEmulatorChunked(t *testing.T) {
	c := emulator(t)
	data := make([]byte, 5000)
	for i := range data {
		data[i] = byte(i * 7)
	}
	if err := c.DBWrite(2, 1000, data); err != nil {
		t.Fatal(err)
	}
	got, err := c.DBRead(2, 1000, len(data))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, data) {
		t.Fatal("chunked read differs from the chunked write")
	}
	whole, err := c.DBRead(1, 0, 1024)
	if err != nil {
		t.Fatal(err)
	}
	for i, b := range whole {
		if b != byte(i) {
			t.Fatalf("DB1[%d] = %d", i, b)
		}
	}
}

func TestEmulatorAreas(t *testing.T) {
	c := emulator(t)
	for _, tc := range []struct {
		write func(int, []byte) error
		read  func(int, int) ([]byte, error)
		size  int
		data  []byte
	}{
		{c.MBWrite, c.MBRead, 3, []byte{9, 8, 7}},
		{c.EBWrite, c.EBRead, 2, []byte{1, 2}},
		{c.ABWrite, c.ABRead, 2, []byte{3, 4}},
		{c.TMWrite, c.TMRead, 2, []byte{0, 5, 0, 6}},
		{c.CTWrite, c.CTRead, 1, []byte{0x12, 0x34}},
	} {
		if err := tc.write(4, tc.data); err != nil {
			t.Fatal(err)
		}
		got, err := tc.read(4, tc.size)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, tc.data) {
			t.Fatalf("read % x after writing % x", got, tc.data)
		}
	}
}

func TestEmulatorMulti(t *testing.T) {
	c := emulator(t)
	writes := []WriteItem{
		{Item: Item{Area: AreaDB, DB: 3, Start: 20}, Data: []byte{0xAA}},
		{Item: Item{Area: AreaMK, Start: 50}, Data: []byte{0xBB, 0xCC}},
	}
	results, err := c.WriteMulti(writes)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range results {
		if r.Err() != nil {
			t.Fatal(r.Err())
		}
	}
	reads, err := c.ReadMulti([]Item{
		{Area: AreaDB, DB: 3, Start: 20, Count: 1},
		{Area: AreaMK, Start: 50, Count: 2},
		{Area: AreaDB, DB: 1, Start: 100, Count: 3},
		{Area: AreaDB, DB: 999, Start: 0, Count: 2},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(reads[0].Data, []byte{0xAA}) || !bytes.Equal(reads[1].Data, []byte{0xBB, 0xCC}) ||
		!bytes.Equal(reads[2].Data, []byte{100, 101, 102}) {
		t.Fatalf("multi read: %+v", reads)
	}
	if reads[3].Err() == nil {
		t.Fatal("a read of an unknown DB succeeded")
	}
	// More items than one request holds.
	var many []Item
	for i := 0; i < 45; i++ {
		many = append(many, Item{Area: AreaDB, DB: 1, Start: i, Count: 1})
	}
	reads, err = c.ReadMulti(many)
	if err != nil {
		t.Fatal(err)
	}
	for i, r := range reads {
		if r.Err() != nil || !bytes.Equal(r.Data, []byte{byte(i)}) {
			t.Fatalf("item %d: %+v", i, r)
		}
	}
}

func TestEmulatorUnknownDB(t *testing.T) {
	c := emulator(t)
	_, err := c.DBRead(999, 0, 4)
	if !errors.Is(err, ErrPLC) {
		t.Fatalf("read of DB999: %v", err)
	}
	if _, err := c.DBRead(1, 0, 1); err != nil {
		t.Fatalf("the connection did not survive a refused read: %v", err)
	}
}

func TestEmulatorSZL(t *testing.T) {
	c := emulator(t)
	ids, err := c.ReadSZLList()
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) == 0 {
		t.Fatal("no SZL ids")
	}
	szl, err := c.ReadSZL(0x0424, 0)
	if err != nil {
		t.Fatal(err)
	}
	if szl.RecordCount < 1 {
		t.Fatalf("SZL 0x0424: %+v", szl)
	}
}

func TestEmulatorClock(t *testing.T) {
	c := emulator(t)
	if _, err := c.Clock(); err != nil {
		t.Fatal(err)
	}
	want := Clock{Year: 2024, Month: 2, Day: 29, Hour: 13, Minute: 14, Second: 15, Millisecond: 160, Weekday: 5}
	if err := c.SetClock(want); err != nil {
		t.Fatal(err)
	}
}

func TestEmulatorBlocks(t *testing.T) {
	c := emulator(t)
	counts, err := c.ListBlocks()
	if err != nil {
		t.Fatal(err)
	}
	if counts.DB < 3 {
		t.Fatalf("block counts %+v", counts)
	}
	dbs, err := c.ListBlocksOfType(BlockDB)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range dbs {
		found = found || e.Number == 1
	}
	if !found {
		t.Fatalf("DB1 not listed: %+v", dbs)
	}
	info, err := c.BlockInfo(BlockDB, 1)
	if err != nil {
		t.Fatal(err)
	}
	if info.Number != 1 {
		t.Fatalf("block info %+v", info)
	}
}

func TestEmulatorUploadDownload(t *testing.T) {
	c := emulator(t)
	full, err := c.FullUpload(BlockDB, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(full) < 36 {
		t.Fatalf("full upload of %d bytes", len(full))
	}
	if _, err := c.Upload(1); err != nil {
		t.Fatal(err)
	}
	block := make([]byte, 100)
	for i := range block {
		block[i] = byte(200 - i)
	}
	if err := c.Download(block, 3); err != nil {
		t.Fatal(err)
	}
	got, err := c.DBRead(3, 0, 100)
	if err != nil {
		t.Fatalf("read after download: %v", err)
	}
	if !bytes.Equal(got, block) {
		t.Fatalf("DB3 after download: % x", got)
	}
}

func TestEmulatorControl(t *testing.T) {
	c := emulator(t)
	for name, f := range map[string]func() error{
		"stop": c.PLCStop, "hot": c.PLCHotStart, "cold": c.PLCColdStart,
		"compress": c.Compress, "copy": c.CopyRAMToROM,
	} {
		if err := f(); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := c.SetSessionPassword("secret"); err != nil {
		t.Errorf("set password: %v", err)
	}
	if err := c.ClearSessionPassword(); err != nil {
		t.Errorf("clear password: %v", err)
	}
}
