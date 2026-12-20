package s7

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"net"
	"time"
	"unicode/utf8"
)

// PROFINET DCP Identify: the discovery python-snap7's snap7.discovery does through pnio-dcp,
// following s7-lean's Discovery model. The codecs are pure; Discover and Identify need a
// FrameConn that sends and receives raw Ethernet frames (OpenDCP gives one on Linux).

// DCPBlock is one DCP data block: option, suboption and value.
type DCPBlock struct {
	Option, Suboption byte
	Value             []byte
}

// DCPFrame is a DCP frame on Ethernet.
type DCPFrame struct {
	Destination, Source net.HardwareAddr
	FrameID             uint16
	ServiceID           byte
	ServiceType         byte
	XID                 uint32
	Delay               uint16 // response delay; reserved (0) in responses
	Blocks              []DCPBlock
	Padding             []byte // Ethernet padding after the data
}

// DCPMulticast is the address Identify-All requests go to.
var DCPMulticast = net.HardwareAddr{0x01, 0x0E, 0xCF, 0x00, 0x00, 0x00}

// EncodeDCPFrame writes a DCP frame.
func EncodeDCPFrame(f DCPFrame) ([]byte, error) {
	if len(f.Destination) != 6 || len(f.Source) != 6 {
		return nil, invalidArgument("MAC addresses must be 6 bytes")
	}
	var data []byte
	for _, b := range f.Blocks {
		if len(b.Value) > 0xFFFF {
			return nil, invalidArgument("DCP block too long")
		}
		data = append(append(append(data, b.Option, b.Suboption), be16(uint16(len(b.Value)))...), b.Value...)
		if len(b.Value)%2 == 1 {
			data = append(data, 0)
		}
	}
	if len(data) > 0xFFFF {
		return nil, invalidArgument("DCP data too long")
	}
	return concat(f.Destination, f.Source, []byte{0x88, 0x92}, be16(f.FrameID), []byte{f.ServiceID, f.ServiceType},
		be32(f.XID), be16(f.Delay), be16(uint16(len(data))), data, f.Padding), nil
}

// DecodeDCPFrame reads a DCP frame strictly: every length must match and block padding
// must be zero. The bytes after the data are its padding.
func DecodeDCPFrame(b []byte) (DCPFrame, error) {
	if len(b) < 12 {
		return DCPFrame{}, decodeError(0, "truncated Ethernet header")
	}
	if len(b) < 26 {
		return DCPFrame{}, decodeError(12, "truncated DCP header")
	}
	if b[12] != 0x88 || b[13] != 0x92 {
		return DCPFrame{}, decodeError(12, "not a PROFINET frame")
	}
	f := DCPFrame{Destination: net.HardwareAddr(append([]byte{}, b[:6]...)), Source: net.HardwareAddr(append([]byte{}, b[6:12]...)),
		FrameID: binary.BigEndian.Uint16(b[14:]), ServiceID: b[16], ServiceType: b[17], XID: binary.BigEndian.Uint32(b[18:]),
		Delay: binary.BigEndian.Uint16(b[22:])}
	n := int(binary.BigEndian.Uint16(b[24:]))
	rest := b[26:]
	if len(rest) < n {
		return DCPFrame{}, decodeError(24, "DCP data longer than the frame")
	}
	data := rest[:n]
	f.Padding = append([]byte{}, rest[n:]...)
	for len(data) > 0 {
		if len(data) < 4 {
			return DCPFrame{}, decodeError(26, "truncated DCP block header")
		}
		l := int(binary.BigEndian.Uint16(data[2:]))
		if len(data)-4 < l {
			return DCPFrame{}, decodeError(26, "DCP block longer than the data")
		}
		blk := DCPBlock{Option: data[0], Suboption: data[1], Value: append([]byte{}, data[4:4+l]...)}
		data = data[4+l:]
		if l%2 == 1 {
			if len(data) == 0 {
				return DCPFrame{}, decodeError(26, "DCP block padding missing")
			}
			if data[0] != 0 {
				return DCPFrame{}, decodeError(26, "DCP block padding is not zero")
			}
			data = data[1:]
		}
		f.Blocks = append(f.Blocks, blk)
	}
	return f, nil
}

// EncodeIdentifyRequest writes the Identify request pnio-dcp sends: to DCPMulticast for
// Identify-All, or to one device's MAC address.
func EncodeIdentifyRequest(destination, source net.HardwareAddr, xid uint32) ([]byte, error) {
	return EncodeDCPFrame(DCPFrame{Destination: destination, Source: source, FrameID: 0xFEFE, ServiceID: 5, ServiceType: 0,
		XID: xid, Delay: 0x80, Blocks: []DCPBlock{{0xFF, 0xFF, nil}}})
}

// DecodeIdentifyResponse reads an Identify response: frame ID 0xFEFF, service 5, type
// response, reserved 0, and every block at least its two-byte BlockInfo long.
func DecodeIdentifyResponse(b []byte) (DCPFrame, error) {
	f, err := DecodeDCPFrame(b)
	if err != nil {
		return DCPFrame{}, err
	}
	if f.FrameID != 0xFEFF || f.ServiceID != 5 || f.ServiceType != 1 || f.Delay != 0 {
		return DCPFrame{}, decodeError(14, "not a DCP Identify response")
	}
	for _, blk := range f.Blocks {
		if len(blk.Value) < 2 {
			return DCPFrame{}, decodeError(26, "not a DCP Identify response")
		}
	}
	return f, nil
}

// DCPDevice is a device as python-snap7's discovery reports it.
type DCPDevice struct {
	Name    string
	IP      net.IP
	Netmask net.IP
	Gateway net.IP
	Family  string
	MAC     net.HardwareAddr
}

func stripZeroBytes(b []byte) []byte {
	for len(b) > 0 && b[len(b)-1] == 0 {
		b = b[:len(b)-1]
	}
	return b
}

// DeviceOf builds the device an Identify response describes: the name of station (2, 2),
// device family (2, 1) and IP parameters (1, 2); a later block replaces an earlier one.
func DeviceOf(f DCPFrame) (DCPDevice, error) {
	d := DCPDevice{MAC: f.Source}
	for _, blk := range f.Blocks {
		v := blk.Value[min(2, len(blk.Value)):]
		switch {
		case blk.Option == 2 && blk.Suboption == 2, blk.Option == 2 && blk.Suboption == 1:
			s := stripZeroBytes(v)
			if !utf8.Valid(s) {
				return DCPDevice{}, decodeError(26, "name of station or device family is not UTF-8")
			}
			if blk.Suboption == 2 {
				d.Name = string(s)
			} else {
				d.Family = string(s)
			}
		case blk.Option == 1 && blk.Suboption == 2:
			if len(v) != 12 {
				return DCPDevice{}, decodeError(26, "IP block is not 12 bytes")
			}
			d.IP, d.Netmask, d.Gateway = net.IP(append([]byte{}, v[:4]...)), net.IP(append([]byte{}, v[4:8]...)), net.IP(append([]byte{}, v[8:]...))
		}
	}
	return d, nil
}

// FrameConn sends and receives raw Ethernet frames of EtherType 0x8892.
type FrameConn interface {
	WriteFrame(frame []byte) error
	// ReadFrame returns the next frame, or an error once the deadline has passed.
	ReadFrame(deadline time.Time) ([]byte, error)
	// HardwareAddr is the MAC address frames are sent from.
	HardwareAddr() net.HardwareAddr
}

func randomXID() uint32 {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return binary.BigEndian.Uint32(b[:])
}

// Discover sends an Identify-All request and collects the devices that answer within
// timeout, one per MAC address. Frames that are not answers to this request are ignored.
func Discover(ctx context.Context, conn FrameConn, timeout time.Duration) ([]DCPDevice, error) {
	return identify(ctx, conn, DCPMulticast, timeout, false)
}

// Identify asks the device at mac to identify itself and returns its answer.
func Identify(ctx context.Context, conn FrameConn, mac net.HardwareAddr, timeout time.Duration) (DCPDevice, error) {
	ds, err := identify(ctx, conn, mac, timeout, true)
	if err != nil {
		return DCPDevice{}, err
	}
	if len(ds) == 0 {
		return DCPDevice{}, timeoutError("no DCP answer from %s", mac)
	}
	return ds[0], nil
}

func identify(ctx context.Context, conn FrameConn, dst net.HardwareAddr, timeout time.Duration, one bool) ([]DCPDevice, error) {
	xid := randomXID()
	src := conn.HardwareAddr()
	req, err := EncodeIdentifyRequest(dst, src, xid)
	if err != nil {
		return nil, err
	}
	if err := conn.WriteFrame(req); err != nil {
		return nil, err
	}
	deadline := time.Now().Add(timeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	var devices []DCPDevice
	for time.Now().Before(deadline) && ctx.Err() == nil {
		frame, err := conn.ReadFrame(deadline)
		if err != nil {
			if errors.Is(err, ErrTimeout) {
				break
			}
			return devices, err
		}
		f, err := DecodeIdentifyResponse(frame)
		if err != nil || f.XID != xid || string(f.Destination) != string(src) {
			continue
		}
		d, err := DeviceOf(f)
		if err != nil {
			continue
		}
		replaced := false
		for i := range devices {
			if string(devices[i].MAC) == string(d.MAC) {
				devices[i], replaced = d, true
			}
		}
		if !replaced {
			devices = append(devices, d)
		}
		if one {
			break
		}
	}
	return devices, nil
}
