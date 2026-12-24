//go:build linux

package s7

import (
	"errors"
	"net"
	"syscall"
	"time"
)

const etherTypeProfinet = 0x8892

// packetConn is a Linux AF_PACKET socket bound to one interface and EtherType 0x8892.
type packetConn struct {
	fd    int
	iface *net.Interface
}

func htons(v uint16) uint16 { return v<<8 | v>>8 }

// OpenDCP opens a raw PROFINET socket on the named interface for Discover and Identify.
// It needs the CAP_NET_RAW capability (root). Close it with Close.
func OpenDCP(interfaceName string) (FrameConn, error) {
	iface, err := net.InterfaceByName(interfaceName)
	if err != nil {
		return nil, connectionError("interface %s: %w", interfaceName, err)
	}
	if len(iface.HardwareAddr) != 6 {
		return nil, invalidArgument("interface %s has no Ethernet address", interfaceName)
	}
	fd, err := syscall.Socket(syscall.AF_PACKET, syscall.SOCK_RAW, int(htons(etherTypeProfinet)))
	if err != nil {
		return nil, connectionError("raw socket: %w", err)
	}
	if err := syscall.Bind(fd, &syscall.SockaddrLinklayer{Protocol: htons(etherTypeProfinet), Ifindex: iface.Index}); err != nil {
		_ = syscall.Close(fd)
		return nil, connectionError("bind to %s: %w", interfaceName, err)
	}
	return &packetConn{fd: fd, iface: iface}, nil
}

func (c *packetConn) HardwareAddr() net.HardwareAddr { return c.iface.HardwareAddr }

func (c *packetConn) WriteFrame(frame []byte) error {
	if len(frame) < 60 {
		frame = append(frame, make([]byte, 60-len(frame))...) // Ethernet minimum, without FCS
	}
	addr := &syscall.SockaddrLinklayer{Protocol: htons(etherTypeProfinet), Ifindex: c.iface.Index, Halen: 6}
	copy(addr.Addr[:], frame[:6])
	if err := syscall.Sendto(c.fd, frame, 0, addr); err != nil {
		return connectionError("send: %w", err)
	}
	return nil
}

func (c *packetConn) ReadFrame(deadline time.Time) ([]byte, error) {
	buf := make([]byte, 1600)
	for {
		wait := time.Until(deadline)
		if wait <= 0 {
			return nil, timeoutError("DCP receive")
		}
		tv := syscall.NsecToTimeval(wait.Nanoseconds())
		if err := syscall.SetsockoptTimeval(c.fd, syscall.SOL_SOCKET, syscall.SO_RCVTIMEO, &tv); err != nil {
			return nil, connectionError("receive timeout: %w", err)
		}
		n, _, err := syscall.Recvfrom(c.fd, buf, 0)
		switch {
		case errors.Is(err, syscall.EINTR):
			continue // a signal, not the deadline
		case errors.Is(err, syscall.EAGAIN):
			return nil, timeoutError("DCP receive")
		case err != nil:
			return nil, connectionError("receive: %w", err)
		}
		return buf[:n], nil
	}
}

// Close closes the socket.
func (c *packetConn) Close() error { return syscall.Close(c.fd) }
