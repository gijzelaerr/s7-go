package s7

import (
	"context"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"github.com/gijzelaerr/s7-go/server"
)

func listen(t *testing.T) (net.Listener, *Options) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	return ln, &Options{Port: ln.Addr().(*net.TCPAddr).Port, Timeout: 5 * time.Second}
}

// A peer that accepts TCP and then stays silent must not hold Connect beyond its context.
func TestConnectHonoursContext(t *testing.T) {
	_, opts := listen(t)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := Connect(ctx, "127.0.0.1", 0, 1, opts)
	if !errors.Is(err, context.DeadlineExceeded) || !errors.Is(err, ErrConnection) {
		t.Fatalf("error %v", err)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("Connect returned after %v", d)
	}
}

func TestErrorsWrapTheirCause(t *testing.T) {
	ln, opts := listen(t)
	go func() {
		if conn, err := ln.Accept(); err == nil {
			var b [22]byte
			_, _ = io.ReadFull(conn, b[:]) // the connection request, so that closing sends no reset
			_ = conn.Close()
		}
	}()
	if _, err := Connect(context.Background(), "127.0.0.1", 0, 1, opts); !errors.Is(err, io.EOF) || !errors.Is(err, ErrConnection) {
		t.Fatalf("error %v", err)
	}
}

func TestUnknownWordLengthIsRefused(t *testing.T) {
	c := &Client{pdu: 480}
	item := Item{Area: AreaDB, DB: 1, WordLen: 0x55}
	if err := c.Write(item, []byte{1}); !errors.Is(err, ErrInvalidArgument) {
		t.Errorf("Write: %v", err)
	}
	if _, err := c.WriteMulti([]WriteItem{{Item: item, Data: []byte{1}}}); !errors.Is(err, ErrInvalidArgument) {
		t.Errorf("WriteMulti: %v", err)
	}
	if _, err := EncodeWriteRequest(1, WriteItem{Item: item, Data: []byte{1}}); !errors.Is(err, ErrInvalidArgument) {
		t.Errorf("EncodeWriteRequest: %v", err)
	}
}

func TestPartnerReceiveTimeouts(t *testing.T) {
	near, far := net.Pipe()
	defer far.Close()
	p := &Partner{conn: &isoConn{conn: near, timeout: time.Second}, pdu: 480, timeout: time.Second}
	if _, err := p.Receive(20 * time.Millisecond); !errors.Is(err, ErrTimeout) {
		t.Fatalf("idle: %v", err)
	}
	if p.conn.closed {
		t.Fatal("an idle timeout closed the connection")
	}
	go func() { _, _ = far.Write([]byte{3, 0}) }() // half a TPKT header
	if _, err := p.Receive(100 * time.Millisecond); !errors.Is(err, ErrTimeout) {
		t.Fatalf("half a frame: %v", err)
	}
	if !p.conn.closed {
		t.Fatal("the connection is still open in the middle of a frame")
	}
}

func TestAcceptPartnerAfterCancelledAccept(t *testing.T) {
	ln, opts := listen(t)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := AcceptPartner(ctx, ln, opts); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error %v", err)
	}
	accepted := make(chan error, 1)
	go func() {
		p, err := AcceptPartner(context.Background(), ln, opts)
		if err == nil {
			defer p.Close()
		}
		accepted <- err
	}()
	p, err := ConnectPartner(context.Background(), "127.0.0.1", 0x0100, 0x0102, opts)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if err := <-accepted; err != nil {
		t.Fatal(err)
	}
}

func TestServerStopWithLockedArea(t *testing.T) {
	srv := server.New()
	srv.RegisterArea(server.AreaDB, 1, make([]byte, 4))
	addr, err := srv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srv.Start("127.0.0.1:0"); !errors.Is(err, server.ErrStarted) {
		t.Fatalf("second Start: %v", err)
	}
	c, err := Connect(context.Background(), "127.0.0.1", 0, 1, &Options{Port: addr.(*net.TCPAddr).Port})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := srv.LockArea(server.AreaDB, 1); err != nil {
		t.Fatal(err)
	}
	job := c.AsDBWrite(1, 0, []byte{1})
	time.Sleep(100 * time.Millisecond) // let the request reach the lock
	stopped := make(chan struct{})
	go func() { _ = srv.Stop(); close(stopped) }()
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("Stop hangs")
	}
	if _, err := job.Wait(context.Background()); err == nil {
		t.Error("the write succeeded")
	}
	if data, _ := srv.Area(server.AreaDB, 1); data[0] != 0 {
		t.Error("the write went through the lock")
	}
	if _, err := srv.Start("127.0.0.1:0"); err != nil {
		t.Fatalf("restart: %v", err)
	}
	_ = srv.Stop()
}

// The timeout bounds a whole reply: empty data TPDUs that never end it, each within the timeout, must not extend it.
func TestTricklingReplyTimesOut(t *testing.T) {
	near, far := net.Pipe()
	defer far.Close()
	c := &isoConn{conn: near, timeout: 200 * time.Millisecond}
	go func() {
		for {
			if _, err := far.Write([]byte{3, 0, 0, 7, 2, 0xF0, 0}); err != nil {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
	}()
	start := time.Now()
	if _, err := c.receive(); !errors.Is(err, ErrTimeout) {
		t.Fatalf("error %v", err)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("receive returned after %v", d)
	}
}
