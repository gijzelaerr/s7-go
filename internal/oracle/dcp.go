package oracle

import (
	"net"

	s7 "github.com/gijzelaerr/s7-go"
)

func init() {
	register("dcpidentify", func(a []string) string {
		if len(a) != 3 {
			return reject
		}
		dst, ok1 := unhex(a[0])
		src, ok2 := unhex(a[1])
		xid, ok3 := nat(a[2])
		if !ok1 || !ok2 || !ok3 || len(dst) != 6 || len(src) != 6 || xid >= 1<<32 {
			return reject
		}
		b, err := s7.EncodeIdentifyRequest(net.HardwareAddr(dst), net.HardwareAddr(src), uint32(xid))
		if err != nil {
			return reject
		}
		return accept(dashHex(b))
	})
	register("dcpresponse", func(a []string) string {
		if len(a) != 3 {
			return reject
		}
		mac, ok1 := unhex(a[0])
		xid, ok2 := nat(a[1])
		data, ok3 := unhex(a[2])
		if !ok1 || !ok2 || !ok3 {
			return reject
		}
		f, err := s7.DecodeIdentifyResponse(data)
		if err != nil {
			return reject
		}
		if string(f.Destination) != string(mac) || int(f.XID) != xid {
			return "accept ignored"
		}
		d, err := s7.DeviceOf(f)
		if err != nil {
			return reject
		}
		return accept("device", dashHex([]byte(d.Name)), dashHex(d.IP), dashHex(d.Netmask), dashHex(d.Gateway),
			dashHex([]byte(d.Family)), dashHex(d.MAC))
	})
}
