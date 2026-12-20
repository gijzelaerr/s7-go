package s7

import (
	"context"
	"net"
	"testing"
	"time"
)

// fakeLAN answers Identify requests for two devices, plus a stray frame of another xid.
type fakeLAN struct {
	mac     net.HardwareAddr
	pending [][]byte
}

func (l *fakeLAN) HardwareAddr() net.HardwareAddr { return l.mac }

func (l *fakeLAN) WriteFrame(frame []byte) error {
	req, err := DecodeDCPFrame(frame)
	if err != nil {
		return err
	}
	answer := func(mac byte, name string, ip byte, xid uint32) []byte {
		b, _ := EncodeDCPFrame(DCPFrame{Destination: l.mac, Source: net.HardwareAddr{0, 0x1b, 0x1b, 0, 0, mac},
			FrameID: 0xFEFF, ServiceID: 5, ServiceType: 1, XID: xid, Blocks: []DCPBlock{
				{2, 2, append([]byte{0, 0}, name...)},
				{1, 2, []byte{0, 0, 192, 168, 0, ip, 255, 255, 255, 0, 192, 168, 0, 1}},
				{2, 1, append([]byte{0, 0}, "S7-1500\x00"...)},
			}})
		return b
	}
	l.pending = append(l.pending, answer(9, "stray", 9, req.XID+1), answer(1, "plc1", 10, req.XID), []byte{1, 2, 3},
		answer(2, "plc2", 11, req.XID))
	return nil
}

func (l *fakeLAN) ReadFrame(deadline time.Time) ([]byte, error) {
	if len(l.pending) == 0 {
		return nil, timeoutError("no more frames")
	}
	f := l.pending[0]
	l.pending = l.pending[1:]
	return f, nil
}

func TestDiscover(t *testing.T) {
	lan := &fakeLAN{mac: net.HardwareAddr{2, 0, 0, 0, 0, 1}}
	devices, err := Discover(context.Background(), lan, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if len(devices) != 2 || devices[0].Name != "plc1" || devices[1].IP.String() != "192.168.0.11" ||
		devices[0].Family != "S7-1500" || devices[0].Gateway.String() != "192.168.0.1" {
		t.Fatalf("devices %+v", devices)
	}
	d, err := Identify(context.Background(), lan, devices[0].MAC, time.Second)
	if err != nil || d.Name != "plc1" {
		t.Fatalf("Identify = %+v, %v", d, err)
	}
	req, _ := EncodeIdentifyRequest(DCPMulticast, lan.mac, 0x01020304)
	if f, err := DecodeDCPFrame(req); err != nil || f.FrameID != 0xFEFE || f.Delay != 0x80 || len(f.Blocks) != 1 {
		t.Fatalf("request %+v, %v", f, err)
	}
}
