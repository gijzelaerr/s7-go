package s7

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"net"
	"sync/atomic"
	"testing"
)

// parallelPLC grants jobs parallel jobs and a 240-byte PDU. It answers read requests only once
// as many as it expects are waiting, the last one first, and refuses the byte at refuse.
type parallelPLC struct {
	jobs, total int
	refuse      int
	most        atomic.Int32 // the most requests that were waiting at once
}

func (p *parallelPLC) serve(t *testing.T, ln net.Listener) {
	conn, err := ln.Accept()
	if err != nil {
		return
	}
	defer conn.Close()
	iso := &isoConn{conn: conn}
	cr, err := iso.readFrame()
	if err != nil {
		t.Error(err)
		return
	}
	_ = iso.writeFrame([]byte{6, cotpCC, cr[4], cr[5], 0, 1, 0})
	reply := func(req, params, data []byte) []byte {
		return concat([]byte{0x32, 3, 0, 0, req[4], req[5]}, be16(uint16(len(params))), be16(uint16(len(data))), []byte{0, 0}, params, data)
	}
	var waiting [][]byte
	answered := 0
	for {
		req, err := iso.receive()
		if err != nil {
			return
		}
		if req[10] == FunctionSetupComm {
			_ = iso.send(reply(req, concat([]byte{0xF0, 0}, be16(uint16(p.jobs)), be16(uint16(p.jobs)), be16(240)), nil))
			continue
		}
		waiting = append(waiting, req)
		p.most.Store(max(p.most.Load(), int32(len(waiting))))
		if len(waiting) < min(p.jobs, p.total-answered) {
			continue
		}
		for i := len(waiting) - 1; i >= 0; i-- {
			req := waiting[i]
			n := int(binary.BigEndian.Uint16(req[16:]))
			start := (int(req[21])<<16 | int(req[22])<<8 | int(req[23])) >> 3
			data := []byte{0xFF, 4, byte(n * 8 >> 8), byte(n * 8)}
			for k := range n {
				data = append(data, byte((start+k)*7))
			}
			if start <= p.refuse && p.refuse < start+n {
				data = []byte{5, 0, 0, 0}
			}
			_ = iso.send(reply(req, []byte{4, 1}, data))
			answered++
		}
		waiting = nil
		if answered == p.total {
			answered = 0
		}
	}
}

func TestReadKeepsSeveralRequestsOnTheirWay(t *testing.T) {
	const size = 2220 // ten requests of 222 bytes
	want := make([]byte, size)
	for i := range want {
		want[i] = byte(i * 7)
	}
	for _, jobs := range []int{1, 3, 8} {
		ln, opts := listen(t)
		plc := &parallelPLC{jobs: jobs, total: 10, refuse: -1}
		go plc.serve(t, ln)
		c, err := Connect(context.Background(), "127.0.0.1", 0, 1, opts)
		if err != nil {
			t.Fatal(err)
		}
		got, err := c.DBRead(1, 0, size)
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("%d jobs: %v, right data %v", jobs, err, bytes.Equal(got, want))
		}
		if most := int(plc.most.Load()); most != jobs {
			t.Errorf("%d requests were on their way at once, the PLC takes %d", most, jobs)
		}
		_ = c.Close()
	}
}

func TestReadRefusedInTheMiddleKeepsTheConnection(t *testing.T) {
	ln, opts := listen(t)
	plc := &parallelPLC{jobs: 4, total: 4, refuse: 300}
	go plc.serve(t, ln)
	c, err := Connect(context.Background(), "127.0.0.1", 0, 1, opts)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	var refused *PLCError
	if _, err := c.DBRead(1, 0, 4*222); !errors.As(err, &refused) || refused.Code != 5 {
		t.Fatalf("error %v", err)
	}
	got, err := c.DBRead(1, 444, 4*222)
	if err != nil || got[0] != byte(444*7&0xFF) {
		t.Fatalf("the next read: %v", err)
	}
}
