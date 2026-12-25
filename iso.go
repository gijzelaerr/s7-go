package s7

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// COTP TPDU codes and parameters (ISO 8073).
const (
	cotpCR            = 0xE0
	cotpCC            = 0xD0
	cotpDR            = 0x80
	cotpDT            = 0xF0
	cotpParamTPDUSize = 0xC0
	cotpParamCalling  = 0xC1
	cotpParamCalled   = 0xC2
	tpktHeaderSize    = 4
	tpktMinFrame      = 7
	tpktMaxFrame      = 65535
	routingTSAPLength = 28
	routingAddressLen = 16
)

// EncodeTPKT frames a payload in an RFC 1006 TPKT header.
func EncodeTPKT(payload []byte) ([]byte, error) {
	n := tpktHeaderSize + len(payload)
	if n < tpktMinFrame || n > tpktMaxFrame {
		return nil, invalidArgument("TPKT frame of %d bytes out of range", n)
	}
	return concat([]byte{3, 0}, be16(uint16(n)), payload), nil
}

// DecodeTPKT decodes one complete TPKT frame.
func DecodeTPKT(frame []byte) ([]byte, error) {
	if len(frame) < tpktHeaderSize {
		return nil, decodeError(len(frame), "TPKT header is truncated")
	}
	if frame[0] != 3 {
		return nil, decodeError(0, "unsupported TPKT version")
	}
	n := int(frame[2])<<8 | int(frame[3])
	if n < tpktMinFrame {
		return nil, decodeError(2, "invalid TPKT length")
	}
	if n != len(frame) {
		return nil, decodeError(2, "TPKT length does not match the frame")
	}
	return frame[tpktHeaderSize:], nil
}

// TSAP is a 2-byte transport service access point: connection type, rack and slot.
func TSAP(connectionType, rack, slot int) uint16 {
	return uint16(connectionType<<8 | rack<<5 | slot)
}

// Route names the target of a routed connection: a PLC on another S7 subnet behind the
// gateway the TCP connection goes to. The layout of the routed TSAPs is libnodave's, as
// python-snap7 sends it; it has not been tried against a real routing CPU.
type Route struct {
	// SubnetFirst and SubnetSecond are the two halves of the S7 subnet ID, as STEP 7
	// shows it ("0152-0013" is 0x0152 and 0x0013).
	SubnetFirst, SubnetSecond uint16
	// Address is the target's address on its subnet: one MPI/PROFIBUS byte, four IPv4
	// bytes, or up to sixteen bytes.
	Address []byte
	// TSAP is the target's TSAP (connection type, rack and slot).
	TSAP uint16
}

// ParseSubnetID parses an S7 subnet ID written as STEP 7 shows it, "0152-0013".
func ParseSubnetID(text string) (first, second uint16, err error) {
	a, b, ok := strings.Cut(strings.TrimSpace(text), "-")
	if !ok {
		return 0, 0, invalidArgument("S7 subnet ID must look like '0152-0013', got %q", text)
	}
	x, err1 := strconv.ParseUint(strings.TrimSpace(a), 16, 16)
	y, err2 := strconv.ParseUint(strings.TrimSpace(b), 16, 16)
	if err1 != nil || err2 != nil || len(strings.TrimSpace(a)) > 4 || len(strings.TrimSpace(b)) > 4 {
		return 0, 0, invalidArgument("S7 subnet ID must look like '0152-0013', got %q", text)
	}
	return uint16(x), uint16(y), nil
}

func (r Route) valid() error {
	if len(r.Address) < 1 || len(r.Address) > routingAddressLen {
		return invalidArgument("routing address must be 1 to %d bytes, got %d", routingAddressLen, len(r.Address))
	}
	return nil
}

func encodeCallingTSAP(local uint16) []byte {
	return concat([]byte{1, 0, 0, 2}, make([]byte, 22), be16(local))
}

func encodeCalledTSAP(r Route) []byte {
	addr := make([]byte, routingAddressLen)
	copy(addr, r.Address)
	return concat([]byte{1, 6, byte(len(r.Address)), 2}, be16(r.SubnetFirst), []byte{0, 0}, be16(r.SubnetSecond), addr, be16(r.TSAP))
}

// DecodeRoutedTSAP decodes the 28-byte called TSAP of a routed connection request.
func DecodeRoutedTSAP(b []byte) (Route, error) {
	if len(b) != routingTSAPLength || b[0] != 1 || b[1] != 6 || b[3] != 2 || b[6] != 0 || b[7] != 0 {
		return Route{}, decodeError(0, "not a routed called TSAP")
	}
	n := int(b[2])
	if n < 1 || n > routingAddressLen {
		return Route{}, decodeError(2, "invalid routing address length")
	}
	for _, v := range b[10+n : 10+routingAddressLen] {
		if v != 0 {
			return Route{}, decodeError(10+n, "routing address padding is not zero")
		}
	}
	return Route{
		SubnetFirst: uint16(b[4])<<8 | uint16(b[5]), SubnetSecond: uint16(b[8])<<8 | uint16(b[9]),
		Address: append([]byte(nil), b[10:10+n]...), TSAP: uint16(b[26])<<8 | uint16(b[27]),
	}, nil
}

// EncodeConnectionRequest is the COTP connection request (without TPKT). remoteTSAP is
// the called TSAP: two bytes normally, or a longer name such as "SIMATIC-ROOT-HMI".
// With a route the TSAPs are the 28-byte routed ones.
func EncodeConnectionRequest(sourceRef, localTSAP uint16, remoteTSAP []byte, route *Route, tpduExponent byte) ([]byte, error) {
	calling := be16(localTSAP)
	called := remoteTSAP
	if route != nil {
		if err := route.valid(); err != nil {
			return nil, err
		}
		calling = encodeCallingTSAP(localTSAP)
		called = encodeCalledTSAP(*route)
	}
	if len(called) > 255 {
		return nil, invalidArgument("called TSAP too long")
	}
	params := concat([]byte{cotpParamCalling, byte(len(calling))}, calling, []byte{cotpParamCalled, byte(len(called))}, called,
		[]byte{cotpParamTPDUSize, 1, tpduExponent})
	if 6+len(params) > 254 {
		return nil, invalidArgument("connection request too long")
	}
	return concat([]byte{byte(6 + len(params)), cotpCR, 0, 0}, be16(sourceRef), []byte{0}, params), nil
}

// connectionConfirm is a decoded COTP connection confirm.
type connectionConfirm struct {
	destRef, srcRef uint16
	tpduSize        int // 0 when the confirm names none
}

// decodeConnectionConfirm decodes a COTP CC, as python-snap7 reads it: the TPDU size
// parameter, an exponent 7..13 or a 2-byte size 128..8192, is used when valid.
func decodeConnectionConfirm(data []byte) (connectionConfirm, error) {
	if len(data) < 7 {
		return connectionConfirm{}, decodeError(len(data), "COTP connection confirm is too short")
	}
	if data[1] != cotpCC {
		return connectionConfirm{}, decodeError(1, fmt.Sprintf("expected COTP connection confirm, got 0x%02x", data[1]))
	}
	cc := connectionConfirm{destRef: uint16(data[2])<<8 | uint16(data[3]), srcRef: uint16(data[4])<<8 | uint16(data[5])}
	p := data[7:]
	for i := 0; i+2 <= len(p); {
		code, n := p[i], int(p[i+1])
		if i+2+n > len(p) {
			break
		}
		v := p[i+2 : i+2+n]
		if code == cotpParamTPDUSize {
			if n == 1 && v[0] >= 7 && v[0] <= 13 {
				cc.tpduSize = 1 << v[0]
			} else if n == 2 {
				if s := int(v[0])<<8 | int(v[1]); s >= 128 && s <= 8192 {
					cc.tpduSize = s
				}
			}
		}
		i += 2 + n
	}
	return cc, nil
}

// isoConn is an ISO-on-TCP connection: TPKT frames carrying COTP data TPDUs.
type isoConn struct {
	conn    net.Conn
	in      *bufio.Reader // reads conn; use reader()
	timeout time.Duration
	mu      sync.Mutex
	closed  bool
}

// maxReassembly bounds a COTP data unit reassembled from several TPDUs.
const maxReassembly = 1 << 20

// reader buffers what arrives, so that a frame takes one system call, not two.
func (c *isoConn) reader() *bufio.Reader {
	if c.in == nil {
		c.in = bufio.NewReaderSize(c.conn, 8192)
	}
	return c.in
}

func (c *isoConn) deadline() {
	if c.timeout > 0 {
		_ = c.conn.SetDeadline(time.Now().Add(c.timeout))
	} else {
		_ = c.conn.SetDeadline(time.Time{})
	}
}

func (c *isoConn) wrap(err error, what string) error {
	if errors.Is(err, os.ErrDeadlineExceeded) {
		return fmt.Errorf("%w: %s", ErrTimeout, what)
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return fmt.Errorf("%w: %s", ErrTimeout, what)
	}
	return fmt.Errorf("%w: %s: %w", ErrConnection, what, err)
}

func (c *isoConn) writeFrame(payload []byte) error {
	frame, err := EncodeTPKT(payload)
	if err != nil {
		return err
	}
	c.deadline()
	if _, err := c.conn.Write(frame); err != nil {
		return c.wrap(err, "send")
	}
	return nil
}

// readFrame reads one TPKT frame and returns its payload.
func (c *isoConn) readFrame() ([]byte, error) {
	c.deadline()
	return c.readFrameBy()
}

// readFrameBy is readFrame before the deadline already set.
func (c *isoConn) readFrameBy() ([]byte, error) {
	var head [4]byte
	if n, err := io.ReadFull(c.reader(), head[:]); err != nil {
		err = c.wrap(err, "receive")
		if n > 0 {
			err = &partialFrameError{err}
		}
		return nil, err
	}
	if head[0] != 3 {
		return nil, connectionError("invalid TPKT version %d", head[0])
	}
	n := int(head[2])<<8 | int(head[3])
	if n < tpktMinFrame {
		return nil, connectionError("invalid TPKT length %d", n)
	}
	payload := make([]byte, n-tpktHeaderSize)
	if _, err := io.ReadFull(c.reader(), payload); err != nil {
		return nil, &partialFrameError{c.wrap(err, "receive")}
	}
	return payload, nil
}

// partialFrameError is a failure in the middle of a message: what is left of it would be read
// as the start of the next one, so the connection cannot be used any more, even after a timeout.
type partialFrameError struct{ err error }

func (e *partialFrameError) Error() string { return e.err.Error() }
func (e *partialFrameError) Unwrap() error { return e.err }

// send sends S7 PDUs, each in a COTP data TPDU of its own, with one write.
func (c *isoConn) send(pdus ...[]byte) error {
	size := 0
	for _, pdu := range pdus {
		size += tpktMinFrame + len(pdu)
	}
	out := make([]byte, 0, size)
	for _, pdu := range pdus {
		n := tpktMinFrame + len(pdu)
		if n > tpktMaxFrame {
			return invalidArgument("TPKT frame of %d bytes out of range", n)
		}
		out = append(out, 3, 0, byte(n>>8), byte(n), 2, cotpDT, 0x80)
		out = append(out, pdu...)
	}
	c.deadline()
	if _, err := c.conn.Write(out); err != nil {
		return c.wrap(err, "send")
	}
	return nil
}

// receive reads one S7 PDU, reassembling COTP data TPDUs up to the one that ends it.
// The timeout bounds the whole PDU, however slowly it arrives.
func (c *isoConn) receive() ([]byte, error) {
	c.deadline()
	var out []byte // not nil once a TPDU has arrived
	for {
		payload, err := c.readFrameBy()
		if err != nil {
			if out != nil {
				err = &partialFrameError{err}
			}
			return nil, err
		}
		if len(payload) < 3 || payload[0] != 2 || payload[1] != cotpDT {
			if len(payload) >= 2 && payload[1] == cotpDR {
				return nil, connectionError("the peer sent a COTP disconnect request")
			}
			return nil, connectionError("expected a COTP data TPDU")
		}
		if payload[2]&0x7F != 0 {
			return nil, connectionError("invalid class 0 COTP TPDU number")
		}
		if out == nil {
			if payload[2]&0x80 != 0 {
				return payload[3:], nil
			}
			out = make([]byte, 0, len(payload)-3)
		}
		out = append(out, payload[3:]...)
		if len(out) > maxReassembly {
			return nil, connectionError("COTP data unit exceeds %d bytes", maxReassembly)
		}
		if payload[2]&0x80 != 0 {
			return out, nil
		}
	}
}

func (c *isoConn) close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil
	}
	c.closed = true
	// RFC 1006 releases a connection by closing TCP: shut the sending side and give the
	// peer a moment to close its own (python-snap7 #972).
	if tcp, ok := c.conn.(*net.TCPConn); ok {
		_ = tcp.CloseWrite()
		_ = c.conn.SetReadDeadline(time.Now().Add(time.Second))
		buf := make([]byte, 1024)
		for {
			if _, err := c.conn.Read(buf); err != nil {
				break
			}
		}
	}
	return c.conn.Close()
}

// closeOnDone closes conn if ctx ends before the returned function is called with the
// outcome of what ran in between; that function then returns ctx's error instead.
func closeOnDone(ctx context.Context, conn net.Conn) func(err error) error {
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	return func(err error) error {
		if !stop() && ctx.Err() != nil {
			return connectionError("connect: %w", ctx.Err())
		}
		return err
	}
}

// dialISO opens TCP and the COTP connection.
func dialISO(ctx context.Context, address string, cr []byte, timeout time.Duration) (*isoConn, error) {
	d := net.Dialer{Timeout: timeout, KeepAlive: 60 * time.Second}
	conn, err := d.DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, connectionError("TCP connection to %s failed: %w", address, err)
	}
	if tcp, ok := conn.(*net.TCPConn); ok {
		_ = tcp.SetNoDelay(true)
	}
	c := &isoConn{conn: conn, timeout: timeout}
	done := closeOnDone(ctx, conn)
	if err := done(c.requestConnection(cr)); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return c, nil
}

// requestConnection sends a COTP connection request and reads its confirmation.
func (c *isoConn) requestConnection(cr []byte) error {
	if err := c.writeFrame(cr); err != nil {
		return err
	}
	payload, err := c.readFrame()
	if err != nil {
		return err
	}
	if _, err := decodeConnectionConfirm(payload); err != nil {
		return connectionError("%w", err)
	}
	return nil
}
