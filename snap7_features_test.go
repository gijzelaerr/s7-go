package s7

import (
	"bytes"
	"context"
	"errors"
	"net"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/gijzelaerr/s7-go/server"
)

// What native Snap7 offers beyond python-snap7's synchronous calls: asynchronous jobs, the
// execution time, offline block info, and the server's events, masks, area locks and
// read/write callback.

func pgBlock(mc7 int) []byte {
	n := 36 + mc7 + 56
	b := make([]byte, n)
	copy(b, []byte{0x70, 0x70, 0x01, 0x01, 0x05, 0x0A, 0x00, 0x07})
	b[8], b[9], b[10], b[11] = byte(n>>24), byte(n>>16), byte(n>>8), byte(n)
	copy(b[16:22], []byte{1, 2, 3, 4, 0x22, 0x2D})
	b[26], b[27] = 0x22, 0x2E
	b[29], b[33], b[35] = 20, 8, byte(mc7)
	f := b[n-56:]
	copy(f[20:], "AUTHOR  ")
	copy(f[28:], "FAM")
	copy(f[36:], "MYDB    ")
	return b
}

func TestDecodePgBlockInfo(t *testing.T) {
	b := pgBlock(4)
	info, err := DecodePgBlockInfo(b)
	if err != nil {
		t.Fatal(err)
	}
	want := BlockInfo{BlockType: 0x0A, SubBlockType: 0x0A, Number: 7, Language: 5, Flags: 1, MC7Size: 4, LoadSize: 96,
		LocalData: 8, SBBLength: 20, CodeDate: []byte{1, 2, 3, 4, 0x22, 0x2D}, IntfDate: []byte{0, 0, 0, 0, 0x22, 0x2E},
		Author: "AUTHOR", Family: "FAM", Header: "MYDB"}
	if !equalInfo(info, want) {
		t.Fatalf("got %+v, want %+v", info, want)
	}
	for name, bad := range map[string][]byte{
		"truncated header":     b[:35],
		"load size":            append(append([]byte{}, b...), 0),
		"code into the footer": func() []byte { c := append([]byte{}, b...); c[35] = 40; return c }(),
	} {
		var de *DecodeError
		if _, err := DecodePgBlockInfo(bad); !errors.As(err, &de) {
			t.Errorf("%s: got %v", name, err)
		}
	}
}

func equalInfo(a, b BlockInfo) bool {
	return a.BlockType == b.BlockType && a.SubBlockType == b.SubBlockType && a.Number == b.Number &&
		a.Language == b.Language && a.Flags == b.Flags && a.MC7Size == b.MC7Size && a.LoadSize == b.LoadSize &&
		a.LocalData == b.LocalData && a.SBBLength == b.SBBLength && a.Checksum == b.Checksum &&
		a.Version == b.Version && bytes.Equal(a.CodeDate, b.CodeDate) && bytes.Equal(a.IntfDate, b.IntfDate) &&
		a.Author == b.Author && a.Family == b.Family && a.Header == b.Header
}

type recorder struct {
	mu     sync.Mutex
	events []server.Event
}

func (r *recorder) add(e server.Event) {
	r.mu.Lock()
	r.events = append(r.events, e)
	r.mu.Unlock()
}

func (r *recorder) take() []server.Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := r.events
	r.events = nil
	return out
}

func (r *recorder) has(code uint32) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, e := range r.events {
		if e.Code == code {
			return true
		}
	}
	return false
}

func connectTo(t *testing.T, addr net.Addr) *Client {
	t.Helper()
	host, port, _ := net.SplitHostPort(addr.String())
	p, _ := strconv.Atoi(port)
	c, err := Connect(context.Background(), host, 0, 2, &Options{Port: p})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func TestSnap7ServerEvents(t *testing.T) {
	srv := server.New()
	var events recorder
	reads := 0
	srv.SetEventsCallback(events.add)
	srv.SetReadEventsCallback(func(server.Event) { reads++ })
	srv.RegisterArea(server.AreaDB, 1, make([]byte, 64))
	srv.RegisterArea(server.AreaMK, 0, make([]byte, 16))
	addr, err := srv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if !events.has(server.EvcServerStarted) {
		t.Fatal("no start event")
	}
	c := connectTo(t, addr)
	events.take()
	if err := c.DBWrite(1, 10, []byte{9, 8, 7, 6}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.MBRead(2, 3); err != nil {
		t.Fatal(err)
	}
	got := events.take()
	if len(got) != 2 || reads != 1 {
		t.Fatalf("events %+v, reads %d", got, reads)
	}
	w, r := got[0], got[1]
	if w.Code != server.EvcDataWrite || w.Param1 != server.SrvAreaDB || w.Param2 != 1 || w.Param3 != 10 || w.Param4 != 4 ||
		w.Sender != 0x7F000001 {
		t.Errorf("write event %+v", w)
	}
	if r.Code != server.EvcDataRead || r.Param1 != server.SrvAreaMK || r.Param3 != 2 || r.Param4 != 3 || r.Text() != "Read operation completed" {
		t.Errorf("read event %+v", r)
	}
	if (server.Event{Code: 0x1234}).Text() != "Event code: 0x001234" {
		t.Error((server.Event{Code: 0x1234}).Text())
	}
	if _, err := c.DBRead(99, 0, 1); err == nil || len(events.take()) != 0 {
		t.Error("a refused item makes no event")
	}

	// the queue keeps what passes the log mask, the callback what passes the event mask
	srv.ClearEvents()
	_ = srv.SetMask(server.MaskLog, server.EvcDataWrite)
	_ = srv.SetMask(server.MaskEvent, server.EvcDataRead)
	if err := srv.SetMask(5, 0); err == nil {
		t.Error("mask kind 5 accepted")
	}
	_ = c.DBWrite(1, 0, []byte{1})
	_, _ = c.DBRead(1, 0, 1)
	if got := events.take(); len(got) != 1 || got[0].Code != server.EvcDataRead {
		t.Errorf("callback got %+v", got)
	}
	if e, ok := srv.PickEvent(); !ok || e.Code != server.EvcDataWrite {
		t.Errorf("queue gave %+v", e)
	}
	if _, ok := srv.PickEvent(); ok {
		t.Error("queue not empty")
	}
	if m, _ := srv.Mask(server.MaskLog); m != server.EvcDataWrite {
		t.Errorf("log mask %#x", m)
	}
	_ = srv.SetMask(server.MaskLog, 0xFFFFFFFF)
	_ = srv.SetMask(server.MaskEvent, 0xFFFFFFFF)

	// the rw callback serves areas that are not registered
	var written []byte
	srv.SetRWAreaCallback(func(sender uint32, a server.Access, data []byte) bool {
		if a.Area != server.AreaDB || a.Index != 9 {
			return false
		}
		if a.Write {
			written = append([]byte{}, data...)
		} else {
			for i := range data {
				data[i] = byte(a.Start + i)
			}
		}
		return true
	})
	if b, err := c.DBRead(9, 100, 3); err != nil || !bytes.Equal(b, []byte{100, 101, 102}) {
		t.Errorf("rw read %v %v", b, err)
	}
	if err := c.DBWrite(9, 0, []byte{5, 6}); err != nil || !bytes.Equal(written, []byte{5, 6}) {
		t.Errorf("rw write %v %v", written, err)
	}
	if _, err := c.DBRead(1, 0, 1); !errors.Is(err, ErrPLC) {
		t.Errorf("refused by the callback: %v", err)
	}
	srv.SetRWAreaCallback(nil)

	// a client beyond the limit is refused
	if err := srv.SetMaxClients(0); err == nil {
		t.Error("0 clients accepted")
	}
	_ = srv.SetMaxClients(1)
	host, port, _ := net.SplitHostPort(addr.String())
	p, _ := strconv.Atoi(port)
	if second, err := Connect(context.Background(), host, 0, 2, &Options{Port: p, Timeout: time.Second}); err == nil {
		_ = second.Close()
		t.Error("second client accepted")
	}
	if !events.has(server.EvcClientNoRoom) {
		t.Error("no no-room event")
	}
	_ = c.Close()
	_ = srv.Stop()
	if !events.has(server.EvcClientDisconnected) || !events.has(server.EvcServerStopped) {
		t.Error("no disconnect or stop event")
	}
}

func TestSnap7AsyncAndLocks(t *testing.T) {
	srv := server.New()
	srv.RegisterArea(server.AreaDB, 1, make([]byte, 64))
	srv.RegisterArea(server.AreaMK, 0, make([]byte, 16))
	addr, err := srv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Stop()
	c := connectTo(t, addr)
	if c.ExecTime() != 0 {
		t.Error("exec time before any operation")
	}
	var mu sync.Mutex
	ops := map[Op]int{}
	c.SetAsCallback(func(op Op, err error) {
		mu.Lock()
		ops[op]++
		mu.Unlock()
	})
	ctx := context.Background()
	if _, err := c.AsDBWrite(1, 10, []byte{1, 2, 3, 4}).Wait(ctx); err != nil {
		t.Fatal(err)
	}
	job := c.AsDBRead(1, 10, 4)
	if b, err := job.Wait(ctx); err != nil || !bytes.Equal(b, []byte{1, 2, 3, 4}) || !job.Completed() {
		t.Fatalf("%v %v", b, err)
	}
	if _, err := c.AsDBRead(99, 0, 1).Wait(ctx); !errors.Is(err, ErrPLC) {
		t.Errorf("refused job: %v", err)
	}
	// Each callback runs on its job's goroutine, so it may come after Wait returns.
	called := func() bool {
		mu.Lock()
		defer mu.Unlock()
		return ops[OpWriteArea] == 1 && ops[OpReadArea] == 2
	}
	for deadline := time.Now().Add(5 * time.Second); !called() && time.Now().Before(deadline); {
		time.Sleep(time.Millisecond)
	}
	if !called() {
		t.Errorf("callback ops %v", ops)
	}

	// a locked area holds off the job until it is unlocked
	if err := srv.LockArea(server.AreaDB, 7); !errors.Is(err, server.ErrAreaNotRegistered) {
		t.Error(err)
	}
	if err := srv.LockArea(server.AreaDB, 1); err != nil {
		t.Fatal(err)
	}
	job = c.AsDBRead(1, 10, 4)
	short, cancel := context.WithTimeout(ctx, 150*time.Millisecond)
	if _, err := job.Wait(short); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("job did not wait for the lock: %v", err)
	}
	cancel()
	srv.SetArea(server.AreaDB, 1, 10, []byte{7, 7, 7, 7})
	if err := srv.UnlockArea(server.AreaDB, 1); err != nil {
		t.Fatal(err)
	}
	if err := srv.UnlockArea(server.AreaDB, 1); !errors.Is(err, server.ErrAreaNotLocked) {
		t.Error(err)
	}
	if b, err := job.Wait(ctx); err != nil || !bytes.Equal(b, []byte{7, 7, 7, 7}) {
		t.Fatalf("%v %v", b, err)
	}
	if c.ExecTime() < 100*time.Millisecond {
		t.Errorf("exec time %v", c.ExecTime())
	}

	// the other jobs
	if b, err := c.AsDBGet(1, 0).Wait(ctx); err != nil || len(b) != 64 {
		t.Errorf("DBGet %d %v", len(b), err)
	}
	if _, err := c.AsDBFill(1, 0x5A, 0).Wait(ctx); err != nil {
		t.Error(err)
	}
	block, err := c.AsFullUpload(BlockDB, 1).Wait(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if info, err := DecodePgBlockInfo(block); err != nil || info.Number != 1 || info.MC7Size != 64 {
		t.Errorf("block info %+v %v", info, err)
	}
	if ids, err := c.AsReadSZLList().Wait(ctx); err != nil || len(ids) == 0 {
		t.Errorf("SZL list %v %v", ids, err)
	}
	if _, err := c.AsMBWrite(4, []byte{9, 8}).Wait(ctx); err != nil {
		t.Error(err)
	}
	if b, err := c.AsMBRead(4, 2).Wait(ctx); err != nil || !bytes.Equal(b, []byte{9, 8}) {
		t.Errorf("MB %v %v", b, err)
	}
	if _, err := c.AsCompress().Wait(ctx); err != nil {
		t.Error(err)
	}
	if _, err := c.AsCopyRAMToROM().Wait(ctx); err != nil {
		t.Error(err)
	}
}
