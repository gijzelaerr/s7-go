package s7

import "bytes"

// The SZL records python-snap7's typed getters read (snap7.szl), following s7-lean's
// SzlRecords model. Each parser takes the bytes ReadSZLRaw returns, the partial-list header
// (record length, record count) included. They are as lenient as python-snap7: a field the
// bytes do not reach keeps its zero value, and text fields end at their first zero byte.

// CPUInfo is SZL 0x001C index 0, as get_cpu_info reads it.
type CPUInfo struct {
	ModuleTypeName string
	SerialNumber   string
	ASName         string
	Copyright      string
	ModuleName     string
}

func szlSlice(d []byte, a, b int) []byte {
	if a > len(d) {
		return nil
	}
	return d[a:min(b, len(d))]
}

func visible(d []byte) []byte {
	if i := bytes.IndexByte(d, 0); i >= 0 {
		return d[:i]
	}
	return d
}

func textField(d []byte, a, b int) []byte {
	if b > len(d) {
		return nil
	}
	return visible(bytes.TrimRight(szlSlice(d, a, b), "\x00"))
}

func szlU16(d []byte, o int) int {
	at := func(i int) int {
		if i < len(d) {
			return int(d[i])
		}
		return 0
	}
	return at(o)<<8 | at(o+1)
}

func szlU32(d []byte, o int) int { return szlU16(d, o)<<16 | szlU16(d, o+2) }

// ParseCPUInfo reads SZL 0x001C.
func ParseCPUInfo(d []byte) CPUInfo {
	return CPUInfo{
		ASName:         string(textField(d, 6, 30)),
		ModuleName:     string(textField(d, 40, 64)),
		Copyright:      string(textField(d, 108, 134)),
		SerialNumber:   string(textField(d, 142, 166)),
		ModuleTypeName: string(textField(d, 176, 208)),
	}
}

// CPUStatus is the operating state get_cpu_state reports.
type CPUStatus int

// The CPU states.
const (
	CPUStatusUnknown CPUStatus = iota
	CPUStatusRun
	CPUStatusStop
)

func (s CPUStatus) String() string {
	return [...]string{"S7CpuStatusUnknown", "S7CpuStatusRun", "S7CpuStatusStop"}[s]
}

// ParseCPUState reads SZL 0x0424; it needs at least 8 bytes.
func ParseCPUState(d []byte) (CPUStatus, error) {
	if len(d) < 8 {
		return 0, decodeError(len(d), "CPU state SZL is shorter than 8 bytes")
	}
	switch m := d[7]; {
	case m == 0:
		return CPUStatusUnknown, nil
	case m%16 == 8:
		return CPUStatusRun, nil
	}
	return CPUStatusStop, nil
}

// CPInfo is SZL 0x0131 index 1, as get_cp_info reads it.
type CPInfo struct {
	MaxPDULength   int
	MaxConnections int
	MaxMPIRate     int
	MaxBusRate     int
}

// ParseCPInfo reads SZL 0x0131.
func ParseCPInfo(d []byte) CPInfo {
	var c CPInfo
	if len(d) >= 8 {
		c.MaxPDULength = szlU16(d, 6)
	}
	if len(d) >= 10 {
		c.MaxConnections = szlU16(d, 8)
	}
	if len(d) >= 14 {
		c.MaxMPIRate = szlU32(d, 10)
	}
	if len(d) >= 18 {
		c.MaxBusRate = szlU32(d, 14)
	}
	return c
}

// Protection is SZL 0x0232 index 4, as get_protection reads it.
type Protection struct {
	SchSchal, SchPar, SchRel, BartSch, AnlSch int
}

// ParseProtection reads SZL 0x0232.
func ParseProtection(d []byte) Protection {
	var p Protection
	fields := []*int{&p.SchSchal, &p.SchPar, &p.SchRel, &p.BartSch, &p.AnlSch}
	for i, f := range fields {
		if len(d) >= 8+2*i {
			*f = szlU16(d, 6+2*i)
		}
	}
	return p
}

// OrderCode is SZL 0x0011, as get_order_code reads it.
type OrderCode struct {
	Code       string
	V1, V2, V3 byte
}

func at(d []byte, i int) byte {
	if i >= 0 && i < len(d) {
		return d[i]
	}
	return 0
}

// ParseOrderCode reads SZL 0x0011: the order number from record 1 and the firmware version
// from record 7, 2 or 1, or, failing those, from wherever "6ES7" appears.
func ParseOrderCode(d []byte) OrderCode {
	o := orderCodeRaw(d)
	o.Code = string(visible([]byte(o.Code)))
	return o
}

func orderCodeRaw(d []byte) OrderCode {
	if len(d) < 4 {
		return OrderCode{}
	}
	n, ndr := szlU16(d, 0), szlU16(d, 2)
	if n < 22 || ndr < 1 || 4+n*ndr > len(d) {
		return OrderCode{}
	}
	var oc OrderCode
	has7, found := false, false
	for i := 0; i < ndr; i++ {
		r := szlSlice(d, 4+i*n, 4+i*n+n)
		switch id := szlU16(r, 0); {
		case id == 1 && n >= 22:
			found = true
			oc.Code = string(bytes.TrimRight(szlSlice(r, 2, 22), "\x00 "))
			if n >= 26 && !has7 && (at(r, 23) != 0 || at(r, 24) != 0) {
				oc.V1, oc.V2, oc.V3 = at(r, 23), at(r, 24), at(r, 25)
			}
		case id == 2 && n >= 26 && oc.V1 == 0 && !has7:
			oc.V1, oc.V2, oc.V3 = at(r, 23), at(r, 24), at(r, 25)
			found = true
		case id == 7 && n >= 28:
			oc.V1, oc.V2, oc.V3 = at(r, n-3), at(r, n-2), at(r, n-1)
			found, has7 = true, true
		case id == 0x81:
			found = true
		}
	}
	if found {
		return oc
	}
	p := d[4:]
	m := bytes.Index(p, []byte("6ES7"))
	if m < 0 {
		return OrderCode{}
	}
	var code string
	if m+20 <= len(p) {
		code = string(bytes.TrimRight(p[m:m+20], "\x00 "))
	}
	if m+24 <= len(p) {
		return OrderCode{code, p[m+21], p[m+22], p[m+23]}
	}
	return OrderCode{Code: code}
}

// DiagnosticEntry is one record of the diagnostic buffer (SZL 0x00A0).
type DiagnosticEntry struct {
	EventID   uint16
	Info      [10]byte
	Timestamp [8]byte // DATE_AND_TIME, BCD; see tag.DecodeDT
}

// ParseDiagnosticBuffer reads the records of an SZL xyA0 diagnostic buffer, newest first.
func ParseDiagnosticBuffer(szl SZL) ([]DiagnosticEntry, error) {
	if len(szl.Data) != int(szl.RecordLength)*int(szl.RecordCount) {
		return nil, decodeError(0, "SZL records do not match their data size")
	}
	if szl.ID&0xFF != 0xA0 {
		return nil, decodeError(0, "not an SZL xyA0 diagnostic buffer")
	}
	if szl.RecordLength != 20 {
		return nil, decodeError(0, "diagnostic buffer records are not 20 bytes")
	}
	if len(szl.Data)%20 != 0 {
		return nil, decodeError(4, "diagnostic buffer data is not a whole number of records")
	}
	out := make([]DiagnosticEntry, 0, len(szl.Data)/20)
	for r := szl.Data; len(r) >= 20; r = r[20:] {
		e := DiagnosticEntry{EventID: uint16(r[0])<<8 | uint16(r[1])}
		copy(e.Info[:], r[2:12])
		copy(e.Timestamp[:], r[12:20])
		out = append(out, e)
	}
	return out, nil
}
