// Package server is an S7 server emulator, a port of python-snap7's snap7.server.Server:
// it answers setup communication, read and write var (one item or several), USER_DATA
// (block lists, block info, SZL, clock, passwords), PLC control, upload and download from
// registered memory areas. Its job handling follows s7-lean's Server and ServerSession
// models, which are checked against python-snap7.
//
// Use it to test clients without a PLC:
//
//	srv := server.New()
//	srv.RegisterArea(server.AreaDB, 1, make([]byte, 100))
//	addr, err := srv.Start("127.0.0.1:0")
//	defer srv.Stop()
package server

import (
	"bytes"
	"strconv"
)

// Area codes, as on the wire.
const (
	AreaPE byte = 0x81
	AreaPA byte = 0x82
	AreaMK byte = 0x83
	AreaDB byte = 0x84
	AreaCT byte = 0x1C
	AreaTM byte = 0x1D
)

// Area is a registered memory area.
type Area struct {
	Code     byte
	Index    int
	Data     []byte
	ReadOnly bool
}

// Clock is the time the server reports as the PLC clock.
type Clock struct {
	Year, Month, Day, Hour, Minute, Second, Millisecond, Weekday int
}

// memory is the registered areas, in registration order. Several areas may share a code
// and index: the first is looked up, a write updates all of them, as in python-snap7's
// model.
type memory []*Area

func (m memory) lookup(code byte, index int) *Area {
	for _, a := range m {
		if a.Code == code && a.Index == index {
			return a
		}
	}
	return nil
}

func (m memory) update(code byte, index int, f func([]byte) []byte) {
	for _, a := range m {
		if a.Code == code && a.Index == index {
			a.Data = f(a.Data)
		}
	}
}

func be16(n int) []byte { return []byte{byte(n >> 8), byte(n)} }
func be32(n int) []byte { return []byte{byte(n >> 24), byte(n >> 16), byte(n >> 8), byte(n)} }
func val16(b []byte, i int) int {
	return int(at(b, i))<<8 | int(at(b, i+1))
}

func at(b []byte, i int) byte {
	if i >= 0 && i < len(b) {
		return b[i]
	}
	return 0
}

func cat(parts ...[]byte) []byte {
	var out []byte
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

func take(b []byte, n int) []byte {
	if n < 0 {
		n = 0
	}
	return b[:min(n, len(b))]
}

func drop(b []byte, n int) []byte {
	if n < 0 {
		n = 0
	}
	return b[min(n, len(b)):]
}

// replaceAt is data with w written from start: data[:start] ++ w ++ data[start+len(w):].
func replaceAt(data []byte, start int, w []byte) []byte {
	return cat(take(data, start), w, drop(data, start+len(w)))
}

func readArea(m memory, code byte, index, start, count int) (byte, []byte) {
	a := m.lookup(code, index)
	if a == nil {
		return 0x0A, nil
	}
	if start+count > len(a.Data) {
		return 0x05, nil
	}
	return 0xFF, append([]byte{}, take(drop(a.Data, start), count)...)
}

func writeItem(m memory, code byte, index, start int, w []byte) byte {
	a := m.lookup(code, index)
	switch {
	case a == nil:
		return 0x0A
	case a.ReadOnly:
		return 0x03
	case start+len(w) > len(a.Data):
		return 0x05
	}
	m.update(code, index, func(d []byte) []byte { return replaceAt(d, start, w) })
	return 0xFF
}

func writeBit(m memory, code byte, index, start, bit int, w []byte) byte {
	a := m.lookup(code, index)
	switch {
	case a == nil:
		return 0x0A
	case a.ReadOnly:
		return 0x03
	case len(w) == 0:
		return 0x07
	case start >= len(a.Data):
		return 0x05
	}
	on := w[0]&1 == 1
	m.update(code, index, func(d []byte) []byte {
		if start < len(d) {
			d = append([]byte{}, d...)
			if on {
				d[start] |= 1 << bit
			} else {
				d[start] &^= 1 << bit
			}
		}
		return d
	})
	return 0xFF
}

// Access is one item a client read or wrote, or tried to: the wire area code, the DB
// number (0 for the other areas), the first byte, the bit of a BIT item, the size in bytes,
// the word length and the item's return code (0xFF: success).
type Access struct {
	Write   bool
	Area    byte
	Index   int
	Start   int
	Bit     int
	Size    int
	WordLen byte
	Result  byte
}

// hooks are the calls the job handling makes for each read or write item; any may be nil.
// before runs just before the area is looked up (the area locks wait there), and memory
// then gives the areas as they are now. rw, when set, serves items instead of the areas: a
// read fills data (for a BIT item, the whole byte at Start), a write gets the bytes (for a
// BIT item, one byte holding 0 or 1); false answers "object does not exist". after sees
// each answered item.
type hooks struct {
	before func(code byte, index int)
	memory func() memory
	rw     func(a Access, data []byte) bool
	after  func(a Access)
}

func (sp spec) access(write bool, size int, result byte) Access {
	return Access{Write: write, Area: sp.area, Index: sp.db, Start: sp.start, Bit: sp.bit, Size: size, WordLen: sp.wordLen, Result: result}
}

// prepare runs the before hook and gives the areas to use.
func (h *hooks) prepare(m memory, sp spec) memory {
	if h == nil {
		return m
	}
	if h.before != nil {
		h.before(sp.area, sp.db)
	}
	if h.memory != nil {
		return h.memory()
	}
	return m
}

func (h *hooks) done(sp spec, write bool, size int, rc byte) {
	if h != nil && h.after != nil {
		h.after(sp.access(write, size, rc))
	}
}

func readItem(m memory, h *hooks, sp spec) (byte, []byte) {
	m = h.prepare(m, sp)
	count := byteCount(sp.wordLen, sp.count)
	if h != nil && h.rw != nil {
		if count > 65535 {
			return 0x05, nil
		}
		data := make([]byte, count)
		if !h.rw(sp.access(false, count, 0xFF), data) {
			return 0x0A, nil
		}
		return 0xFF, data
	}
	return readArea(m, sp.area, sp.db, sp.start, count)
}

func writeAny(m memory, h *hooks, sp spec, w []byte) byte {
	m = h.prepare(m, sp)
	if h != nil && h.rw != nil {
		if sp.wordLen == 0x01 {
			if len(w) == 0 {
				return 0x07
			}
			w = []byte{w[0] & 1}
		}
		if !h.rw(sp.access(true, len(w), 0xFF), append([]byte(nil), w...)) {
			return 0x0A
		}
		return 0xFF
	}
	if sp.wordLen == 0x01 {
		return writeBit(m, sp.area, sp.db, sp.start, sp.bit, w)
	}
	return writeItem(m, sp.area, sp.db, sp.start, w)
}

type spec struct {
	wordLen byte
	count   int
	db      int
	area    byte
	start   int
	bit     int
}

var defaultSpec = spec{area: 0x84}

func validArea(code byte) bool {
	switch code {
	case 0x81, 0x82, 0x83, 0x84, 0x1C, 0x1D:
		return true
	}
	return false
}

func parseSpec(b []byte) (spec, bool) {
	if len(b) != 12 || !validArea(b[8]) {
		return spec{}, false
	}
	address := int(b[9])<<16 | int(b[10])<<8 | int(b[11])
	s := spec{wordLen: b[3], count: val16(b, 4), db: val16(b, 6), area: b[8], start: address / 8}
	if s.wordLen == 0x1C || s.wordLen == 0x1D {
		s.start = address * 2
	}
	if s.wordLen == 0x01 {
		s.bit = address % 8
	}
	return s, true
}

func byteCount(wordLen byte, count int) int {
	switch wordLen {
	case 0x1D, 0x1C, 0x04, 0x05:
		return count * 2
	case 0x06, 0x08, 0x07:
		return count * 4
	case 0x01:
		return 1
	}
	return count
}

func specChunks(n int, b []byte) [][]byte {
	var out [][]byte
	for ; n > 0 && len(b) >= 12; n-- {
		out = append(out, b[:12])
		b = b[12:]
	}
	return out
}

type request struct {
	pduType    byte
	sequence   int
	parameters []byte
	data       []byte
}

func parseRequest(b []byte) (request, bool) {
	if len(b) < 10 || b[0] != 0x32 {
		return request{}, false
	}
	pl, dl := val16(b, 6), val16(b, 8)
	rest := b[10:]
	if len(rest) != pl+dl {
		return request{}, false
	}
	return request{pduType: b[1], sequence: val16(b, 4), parameters: rest[:pl], data: rest[pl:]}, true
}

func sectionData(d []byte) []byte {
	if len(d) < 4 {
		return nil
	}
	n := val16(d, 2)
	switch d[1] {
	case 0x00, 0x03, 0x06, 0x07, 0x09:
	default:
		n /= 8
	}
	return take(d[4:], n)
}

func errorReply(sequence, code int) []byte {
	return cat([]byte{0x32, 0x02, 0, 0}, be16(sequence), []byte{0, 0, 0, 0, byte(code >> 8), byte(code)})
}

func ackData(sequence int, parameters, data []byte) []byte {
	return cat([]byte{0x32, 0x03, 0, 0}, be16(sequence), be16(len(parameters)), be16(len(data)), []byte{0, 0}, parameters, data)
}

func bitOf(b byte, bit int) byte { return b >> bit & 1 }

func readItemBytes(m memory, h *hooks, s spec, last bool) ([]byte, bool) {
	rc, data := readItem(m, h, s)
	h.done(s, false, byteCount(s.wordLen, s.count), rc)
	if rc != 0xFF {
		return []byte{rc, 0, 0, 0}, true
	}
	if s.wordLen == 0x01 {
		var v byte
		if len(data) > 0 {
			v = bitOf(data[0], s.bit)
		}
		out := []byte{0xFF, 0x03, 0x00, 0x01, v}
		if !last {
			out = append(out, 0)
		}
		return out, true
	}
	if len(data)*8 > 65535 {
		return nil, false
	}
	out := cat([]byte{0xFF, 0x04}, be16(len(data)*8), data)
	if !last && len(data)%2 == 1 {
		out = append(out, 0)
	}
	return out, true
}

func handleRead(m memory, h *hooks, r request) []byte {
	p := r.parameters
	if len(p) >= 14 && p[1] > 1 {
		var specs []spec
		for _, c := range specChunks(int(p[1]), p[2:]) {
			if s, ok := parseSpec(c); ok {
				specs = append(specs, s)
			}
		}
		var data []byte
		for i, s := range specs {
			item, ok := readItemBytes(m, h, s, i == len(specs)-1)
			if !ok {
				return errorReply(r.sequence, 0x8000)
			}
			data = append(data, item...)
		}
		if len(data) > 65535 {
			return errorReply(r.sequence, 0x8000)
		}
		return ackData(r.sequence, []byte{0x04, byte(len(specs))}, data)
	}
	if len(p) < 14 {
		return errorReply(r.sequence, 0x8001)
	}
	s, ok := parseSpec(p[2:14])
	if !ok {
		return errorReply(r.sequence, 0x8001)
	}
	rc, data := readItem(m, h, s)
	defer h.done(s, false, byteCount(s.wordLen, s.count), rc)
	isBit := s.wordLen == 0x01
	if isBit && rc == 0xFF {
		if len(data) > 0 {
			data = []byte{bitOf(data[0], s.bit)}
		} else {
			data = nil
		}
	}
	var ts byte
	switch {
	case rc != 0xFF:
		ts = 0
	case isBit:
		ts = 0x03
	default:
		ts = 0x04
	}
	n := len(data) * 8
	if isBit {
		n = len(data)
	}
	if n > 65535 {
		return errorReply(r.sequence, 0x8000)
	}
	return ackData(r.sequence, []byte{0x04, 0x01}, cat([]byte{rc, ts}, be16(n), data))
}

func writeItemAt(m memory, h *hooks, s spec, dataSec []byte, offset int, last bool) (byte, int) {
	if offset+4 > len(dataSec) {
		return 0x07, offset
	}
	ts := at(dataSec, offset+1)
	n := val16(dataSec, offset+2)
	switch ts {
	case 0x03, 0x07, 0x09:
	default:
		n /= 8
	}
	w := take(drop(dataSec, offset+4), n)
	next := offset + 4 + n
	if !last && n%2 == 1 {
		next++
	}
	if len(w) != n {
		return 0x07, next
	}
	rc := writeAny(m, h, s, w)
	h.done(s, true, len(w), rc)
	return rc, next
}

func handleWrite(m memory, h *hooks, r request) []byte {
	p := r.parameters
	if len(p) >= 14 && p[1] > 1 {
		chunks := specChunks(int(p[1]), p[2:])
		rcs := make([]byte, len(chunks))
		offset := 0
		for i, c := range chunks {
			s, ok := parseSpec(c)
			if !ok {
				s = defaultSpec
			}
			rcs[i], offset = writeItemAt(m, h, s, r.data, offset, i == len(chunks)-1)
		}
		return ackData(r.sequence, []byte{0x05, byte(len(chunks))}, rcs)
	}
	if len(p) < 14 {
		return errorReply(r.sequence, 0x8001)
	}
	s, ok := parseSpec(p[2:14])
	if !ok {
		return errorReply(r.sequence, 0x8001)
	}
	w := sectionData(r.data)
	if len(w) == 0 {
		return errorReply(r.sequence, 0x8001)
	}
	rc := writeAny(m, h, s, w)
	h.done(s, true, len(w), rc)
	return ackData(r.sequence, []byte{0x05, 0x01}, []byte{rc})
}

func handleSetup(r request) []byte {
	pdu := 480
	if len(r.parameters) >= 8 {
		pdu = val16(r.parameters, 6)
	}
	return ackData(r.sequence, cat([]byte{0xF0, 0, 0, 1, 0, 1}, be16(min(pdu, 480))), nil)
}

// ## USER_DATA

func toBcd(n int) byte { return byte(n/10*16 + n%10) }

func fromBcd(b byte) (int, bool) {
	if b>>4 > 9 || b&15 > 9 {
		return 0, false
	}
	return int(b>>4)*10 + int(b&15), true
}

func clockBytes(now Clock) []byte {
	century := byte(0x20)
	if now.Year < 2000 {
		century = 0x19
	}
	return []byte{0, century, toBcd(now.Year % 100), toBcd(now.Month), toBcd(now.Day), toBcd(now.Hour), toBcd(now.Minute),
		toBcd(now.Second), toBcd(now.Millisecond / 10), byte(now.Millisecond%10*16 + now.Weekday)}
}

func leapYear(y int) bool { return y%4 == 0 && (y%100 != 0 || y%400 == 0) }

func daysInMonth(y, m int) int {
	switch m {
	case 2:
		if leapYear(y) {
			return 29
		}
		return 28
	case 4, 6, 9, 11:
		return 30
	}
	return 31
}

func clockValid(b []byte) bool {
	if len(b) != 10 || b[0] != 0 || (b[1] != 0x19 && b[1] != 0x20) || b[9]>>4 > 9 || b[9]&15 < 1 || b[9]&15 > 7 {
		return false
	}
	var f [7]int
	for i, idx := range []int{8, 2, 3, 4, 5, 6, 7} {
		v, ok := fromBcd(b[idx])
		if !ok {
			return false
		}
		f[i] = v
	}
	y, mo, d, h, mi, s := f[1], f[2], f[3], f[4], f[5], f[6]
	year := 1900 + y
	if y < 90 {
		year = 2000 + y
	}
	return mo >= 1 && mo <= 12 && d >= 1 && d <= daysInMonth(year, mo) && h <= 23 && mi <= 59 && s <= 59
}

func isDigit(b byte) bool { return b >= 0x30 && b <= 0x39 }

// asciiInt reads ASCII digits only; false for anything else or nothing.
func asciiInt(raw []byte) (int, bool) {
	if len(raw) == 0 {
		return 0, false
	}
	n := 0
	for _, b := range raw {
		if !isDigit(b) {
			return 0, false
		}
		n = n*10 + int(b-0x30)
	}
	return n, true
}

func padTo(n int, pad byte, w []byte) []byte {
	out := make([]byte, n)
	for i := range out {
		out[i] = pad
	}
	copy(out, w)
	return out
}

func szlData(cpu byte, id int) ([]byte, bool) {
	switch id {
	case 0x001C:
		d := make([]byte, 210)
		d = replaceAt(d, 6, padTo(24, 0, []byte("SNAP7-SERVER")))
		d = replaceAt(d, 40, padTo(24, 0, []byte("CPU 315-2 PN/DP")))
		d = replaceAt(d, 108, padTo(26, 0, []byte("Original Siemens Equipment")))
		d = replaceAt(d, 142, padTo(24, 0, []byte("S C-C2UR28922012")))
		return replaceAt(d, 176, padTo(32, 0, []byte("CPU 315-2 PN/DP"))), true
	case 0x0011:
		mlfb := padTo(20, 0x20, []byte("6ES7 315-2EH14-0AB0"))
		return cat(be16(28), be16(3), be16(1), mlfb, []byte{0, 0, 0, 1, 0, 0}, be16(6), mlfb, []byte{0, 0, 0, 1, 0, 0},
			be16(7), padTo(20, 0x20, nil), []byte{0, 0, 0x56, 3, 3, 0}), true
	case 0x0131:
		record := padTo(40, 0, cat(be16(1), be16(480), be16(32), be32(12), be32(12)))
		return cat(be16(40), be16(1), record), true
	case 0x0232:
		return cat(be16(12), be16(1), be16(4), be16(1), make([]byte, 8)), true
	case 0x0424:
		event := 0
		switch cpu {
		case 8:
			event = 0x4302
		case 4:
			event = 0x4304
		}
		return cat(be16(20), be16(1), be16(event), []byte{0xFF, cpu}, make([]byte, 16)), true
	case 0x0000:
		// LENTHDR 2, N_DR 7, the IDs
		return cat(be16(2), be16(7), []byte{0x00, 0x00, 0x00, 0x11, 0x00, 0x1C, 0x00, 0xA0, 0x01, 0x31, 0x02, 0x32, 0x04, 0x24}), true
	case 0x00A0:
		// the diagnostic buffer: one record, event 0x4302 at 2024-01-01 00:00:00.000 (a Monday)
		return cat(be16(20), be16(1), be16(0x4302), make([]byte, 10), []byte{0x24, 0x01, 0x01, 0, 0, 0, 0, 0x02}), true
	}
	return nil, false
}

func userDataError(sequence int, group, sub, seq byte, code int) []byte {
	return cat([]byte{0x32, 0x07, 0, 0}, be16(sequence), be16(12), be16(4),
		[]byte{0x00, 0x01, 0x12, 0x08, 0x12, 0x80 | group, sub, seq, 0x00, 0x00}, be16(code), []byte{0x0A, 0, 0, 0})
}

// userDataReply answers with data, or with an empty data section (0A 00 00 00) when
// data is nil and present is false.
func userDataReply(sequence int, group, sub, seq byte, data []byte, present bool) []byte {
	part := []byte{0x0A, 0, 0, 0}
	if present {
		if len(data)+4 > 65535 {
			return userDataError(sequence, group, sub, seq, 0x8000)
		}
		part = cat([]byte{0xFF, 0x09}, be16(len(data)), data)
	}
	return cat([]byte{0x32, 0x07, 0, 0}, be16(sequence), be16(12), be16(len(part)),
		[]byte{0x00, 0x01, 0x12, 0x08, 0x12, 0x80 | group, sub, seq, 0, 0, 0, 0}, part)
}

func dbNumbers(m memory) []int {
	var out []int
	for _, a := range m {
		if a.Code == AreaDB {
			out = append(out, a.Index)
		}
	}
	return out
}

func listAll(m memory) ([]byte, bool) {
	n := len(dbNumbers(m))
	if n > 65535 {
		return nil, false
	}
	var out []byte
	for _, t := range []byte{0x38, 0x45, 0x43, 0x41, 0x42, 0x44, 0x46} {
		c := 0
		if t == 0x41 {
			c = n
		}
		out = append(out, cat([]byte{0x30, t}, be16(c))...)
	}
	return out, true
}

func listTarget(raw []byte) byte {
	switch {
	case len(raw) >= 2 && raw[0] == 0x30:
		return raw[1]
	case len(raw) >= 1:
		return raw[0]
	}
	return 0x41
}

func listOfType(m memory, raw []byte) ([]byte, bool) {
	if listTarget(raw) != 0x41 {
		return []byte{}, true
	}
	dbs := dbNumbers(m)
	// insertion sort, stable, as the model's sortNats
	for i := 1; i < len(dbs); i++ {
		for j := i; j > 0 && dbs[j-1] > dbs[j]; j-- {
			dbs[j-1], dbs[j] = dbs[j], dbs[j-1]
		}
	}
	out := []byte{}
	for _, n := range dbs {
		if n > 65535 {
			return nil, false
		}
		out = append(out, cat(be16(n), []byte{0, 0})...)
	}
	return out, true
}

func blockInfoTarget(raw []byte) (byte, int) {
	plain := func() (byte, int) {
		if len(raw) >= 3 {
			return raw[0], val16(raw, 1)
		}
		return 0x41, 1
	}
	if len(raw) >= 2 && raw[0] == 0x30 {
		if len(raw) >= 8 {
			n, ok := asciiInt(take(raw[2:], 5))
			if !ok {
				n = 1
			}
			return raw[1], n
		}
		return plain()
	}
	return plain()
}

func blockInfo(m memory, raw []byte) ([]byte, int) {
	t, num := blockInfoTarget(raw)
	if t != 0x41 {
		return nil, 0x8104
	}
	a := m.lookup(AreaDB, num)
	if a == nil {
		return nil, 0x8104
	}
	size := len(a.Data)
	if num > 65535 || size > 65535 {
		return nil, 0x8000
	}
	d := make([]byte, 78)
	d = replaceAt(d, 0, []byte{0x30, 0x41})
	d = replaceAt(d, 11, cat([]byte{0x41}, be16(num), be32(size)))
	d = replaceAt(d, 40, cat(be16(size), []byte("SNAP7EMU"), []byte("EMULATOR"), []byte("DB")))
	return replaceAt(d, 66, []byte{1}), 0
}

// userDataAnswer returns the reply data (present false: an empty data section) or an
// error code.
func userDataAnswer(now Clock, cpu byte, m memory, group, sub byte, data []byte) (out []byte, present bool, code int) {
	raw := sectionData(data)
	hasRaw := len(data) > 0
	switch group {
	case 3:
		switch sub {
		case 1:
			if d, ok := listAll(m); ok {
				return d, true, 0
			}
			return nil, false, 0x8000
		case 2:
			if !hasRaw {
				return nil, false, 0x8000
			}
			if d, ok := listOfType(m, raw); ok {
				return d, true, 0
			}
			return nil, false, 0x8000
		case 3:
			if !hasRaw {
				return nil, false, 0x8000
			}
			d, c := blockInfo(m, raw)
			if c != 0 {
				return nil, false, c
			}
			return d, true, 0
		}
		return nil, false, 0x8104
	case 4:
		if !hasRaw {
			return nil, false, 0x8000
		}
		id, index := 0, 0
		if len(raw) >= 4 {
			id, index = val16(raw, 0), val16(raw, 2)
		}
		d, ok := szlData(cpu, id)
		if !ok {
			return nil, false, 0x8104
		}
		return cat(be16(id), be16(index), d), true, 0
	case 7:
		switch sub {
		case 1:
			return clockBytes(now), true, 0
		case 2:
			if !hasRaw {
				return nil, false, 0x8000
			}
			if clockValid(raw) {
				return nil, false, 0
			}
			return nil, false, 0x8104
		}
		return nil, false, 0x8104
	case 5:
		return nil, false, 0
	}
	return nil, false, 0x8104
}

func handleUserData(now Clock, cpu byte, m memory, r request) []byte {
	p := r.parameters
	if len(p) < 8 {
		return userDataError(r.sequence, 0, 0, 0, 0x8104)
	}
	group, sub, seq := p[5]&0x0F, p[6], p[7]
	d, present, code := userDataAnswer(now, cpu, m, group, sub, r.data)
	if code != 0 {
		return userDataError(r.sequence, group, sub, seq, code)
	}
	return userDataReply(r.sequence, group, sub, seq, d, present)
}

// ## PLC control, upload and download

func controlStarts(params []byte) bool {
	return bytes.Contains(params, []byte("P_PROGRAM")) ||
		!(bytes.Contains(params, []byte("_MODU")) || bytes.Contains(params, []byte("_GARB")) || bytes.Contains(params, []byte("_DELE")))
}

func digits5(n int) []byte {
	s := strconv.Itoa(n)
	for len(s) < 5 {
		s = "0" + s
	}
	return []byte(s)
}

type uploadState struct {
	blockNum int
	offset   int
}

type phase int

const (
	phaseStartAck phase = iota
	phaseFragment
	phaseFinish
)

type downloadState struct {
	blockNum int
	data     []byte
	maxSize  int
	mc7      int // the MC7 size the request declared
	phase    phase
	sequence int
}

// session is one client's state: its upload and download.
type session struct {
	upload   *uploadState
	download *downloadState
}

// state is what one job sees: the shared CPU state and memory, and the client's session.
type state struct {
	cpu   *byte
	mem   memory
	ses   *session
	hooks *hooks
}

func startUpload(s state, sequence int, p []byte) []byte {
	if !(len(p) == 18 && p[0] == 0x1D && p[8] == 9 && p[9] == 0x5F && p[10] == 0x30 && p[17] == 0x41) {
		return errorReply(sequence, 0x8104)
	}
	num, ok := asciiInt(p[12:17])
	if !ok {
		return errorReply(sequence, 0x8104)
	}
	if p[11] != 0x41 {
		return errorReply(sequence, 0xD209)
	}
	a := s.mem.lookup(AreaDB, num)
	if a == nil {
		return errorReply(sequence, 0xD209)
	}
	s.ses.upload = &uploadState{blockNum: num}
	return ackData(sequence, cat([]byte{0x1D, 0, 0, 0, 0, 0, 0, 1, 0, 0, 0}, digits5(36+len(a.Data)+blockFooterSize)), nil)
}

// blockFooterSize is the footer an uploaded block ends with: Snap7's TS7BlockFooter (src/core/s7_types.h in
// davenardella/snap7).
const blockFooterSize = 56

// compactHeader is the 36-byte header of a block with size bytes of MC7 code and the footer.
func compactHeader(blockNum, size int) ([]byte, bool) {
	if blockNum > 65535 || size > 65535 {
		return nil, false
	}
	return cat([]byte{0, 0, 1, 0, 5, 0x0A}, be16(blockNum), be32(36+size+blockFooterSize), make([]byte, 22), be16(size)), true
}

func upload(s state, sequence int, p []byte) []byte {
	u := s.ses.upload
	if u == nil || !(len(p) == 8 && p[0] == 0x1E && p[7] == 1) {
		return errorReply(sequence, 0x8104)
	}
	var code []byte
	if a := s.mem.lookup(AreaDB, u.blockNum); a != nil {
		code = a.Data
	}
	block := cat(code, make([]byte, blockFooterSize))
	h := []byte{}
	if u.offset == 0 {
		var ok bool
		if h, ok = compactHeader(u.blockNum, len(code)); !ok {
			return errorReply(sequence, 0x8000)
		}
	}
	chunk := take(drop(block, u.offset), 462-len(h))
	u.offset += len(chunk)
	payload := cat(h, chunk)
	more := byte(1)
	if u.offset >= len(block) {
		more = 0
	}
	return ackData(sequence, []byte{0x1E, more}, cat(be16(len(payload)), []byte{0, 0xFB}, payload))
}

func endUpload(s state, sequence int, p []byte) []byte {
	u := s.ses.upload
	if u == nil || !(len(p) == 8 && p[0] == 0x1F && p[7] == 1) {
		return errorReply(sequence, 0x8104)
	}
	a := s.mem.lookup(AreaDB, u.blockNum)
	if a == nil {
		return errorReply(sequence, 0x8000)
	}
	if u.offset < len(a.Data)+blockFooterSize {
		return errorReply(sequence, 0x8104)
	}
	s.ses.upload = nil
	return ackData(sequence, []byte{0x1F}, nil)
}

func requestDownload(s state, sequence int, p, dataSec []byte) []byte {
	if !(len(p) == 32 && bytes.Equal(p[:8], []byte{0x1A, 0, 1, 0, 0, 0, 0, 0}) && bytes.Equal(p[8:11], []byte{0x09, 0x5F, 0x30}) &&
		bytes.Equal(p[17:20], []byte{0x50, 0x0D, 0x31}) && len(dataSec) == 0) {
		return errorReply(sequence, 0x8104)
	}
	num, ok1 := asciiInt(p[12:17])
	declared, ok2 := asciiInt(p[20:26])
	mc7, ok3 := asciiInt(p[26:32])
	if !ok1 || !ok2 || !ok3 || p[11] != 0x41 {
		return errorReply(sequence, 0x8104)
	}
	a := s.mem.lookup(AreaDB, num)
	// Bytes that fit the DB are stored as they are; a larger download must be a block whose MC7 code fits.
	if a == nil || mc7 > declared || !(declared <= len(a.Data) || (mc7 <= len(a.Data) && declared >= mc7+36)) {
		return errorReply(sequence, 0x8104)
	}
	s.ses.download = &downloadState{blockNum: num, maxSize: declared, mc7: mc7, phase: phaseStartAck, sequence: sequence}
	return ackData(sequence, []byte{0x1A}, nil)
}

// isBlock reports whether downloaded bytes are a DB block: a compact header (format 1, language DB) declaring mc7
// bytes of MC7 code, which the bytes hold after the header.
func isBlock(data []byte, mc7 int) bool {
	return len(data) >= 36+mc7 && data[2] == 1 && data[4] == 5 && val16(data, 34) == mc7
}

// downloadedBytes is what a download stores at the start of its DB: a block's MC7 code, other bytes as they are.
func downloadedBytes(d *downloadState) []byte {
	if isBlock(d.data, d.mc7) {
		return d.data[36 : 36+d.mc7]
	}
	return d.data
}

func serviceRequest(d *downloadState, function byte) []byte {
	d.sequence = (d.sequence + 1) % 65536
	params := cat([]byte{function, 0, 0, 0, 0, 0, 0, 0, 0x09, 0x5F, 0x30, 0x41}, digits5(d.blockNum), []byte{0x50})
	return cat([]byte{0x32, 0x01, 0, 0}, be16(d.sequence), be16(len(params)), be16(0), params)
}

func checkAck(d *downloadState, pdu []byte) ([]byte, []byte, bool) {
	if len(pdu) < 12 || pdu[0] != 0x32 || pdu[1] != 0x03 || val16(pdu, 4) != d.sequence || val16(pdu, 10) != 0 {
		return nil, nil, false
	}
	pl, dl := val16(pdu, 6), val16(pdu, 8)
	if len(pdu) != 12+pl+dl {
		return nil, nil, false
	}
	return pdu[12 : 12+pl], pdu[12+pl:], true
}

func downloadResponse(s state, pdu []byte) []byte {
	sequence := 0
	if len(pdu) >= 6 {
		sequence = val16(pdu, 4)
	}
	d := s.ses.download
	refuse := func() []byte {
		s.ses.download = nil
		return errorReply(sequence, 0x8104)
	}
	if d == nil {
		return refuse()
	}
	params, data, ok := checkAck(d, pdu)
	if !ok {
		return refuse()
	}
	switch d.phase {
	case phaseFinish:
		a := s.mem.lookup(AreaDB, d.blockNum)
		stored := downloadedBytes(d)
		if !bytes.Equal(params, []byte{0x1C}) || len(data) != 0 || a == nil || len(d.data) != d.maxSize || len(stored) > len(a.Data) {
			return refuse()
		}
		s.mem.update(AreaDB, d.blockNum, func(b []byte) []byte { return replaceAt(b, 0, stored) })
		s.ses.download = nil
		return nil
	case phaseFragment:
		if len(params) != 2 || params[0] != 0x1B || len(data) < 4 {
			return refuse()
		}
		more, payload := params[1], data[4:]
		size := len(d.data) + len(payload)
		if more > 1 || val16(data, 2) != 0xFB || val16(data, 0) != len(payload) || len(payload) > 462 || size > d.maxSize ||
			(more == 0) != (size == d.maxSize) || (len(payload) == 0 && more == 1) {
			return refuse()
		}
		d.data = cat(d.data, payload)
		function := byte(0x1B)
		if more == 0 {
			d.phase, function = phaseFinish, 0x1C
		} else {
			d.phase = phaseFragment
		}
		return serviceRequest(d, function)
	}
	return refuse()
}

// handle answers one PDU: the reply, or nil for none.
func handle(now Clock, s state, pdu []byte) []byte {
	if len(pdu) >= 2 && pdu[1] == 0x03 {
		return downloadResponse(s, pdu)
	}
	r, ok := parseRequest(pdu)
	if !ok {
		return nil
	}
	if s.ses.download != nil {
		return errorReply(r.sequence, 0x8104)
	}
	if r.pduType == 0x07 {
		return handleUserData(now, *s.cpu, s.mem, r)
	}
	if len(r.parameters) == 0 {
		return nil
	}
	switch f := r.parameters[0]; f {
	case 0xF0:
		return handleSetup(r)
	case 0x04:
		return handleRead(s.mem, s.hooks, r)
	case 0x05:
		return handleWrite(s.mem, s.hooks, r)
	case 0x28:
		if controlStarts(r.parameters) {
			*s.cpu = 8
		}
		return ackData(r.sequence, []byte{0x28}, nil)
	case 0x29:
		*s.cpu = 4
		return ackData(r.sequence, []byte{0x29}, nil)
	case 0x1D:
		return startUpload(s, r.sequence, r.parameters)
	case 0x1E:
		return upload(s, r.sequence, r.parameters)
	case 0x1F:
		return endUpload(s, r.sequence, r.parameters)
	case 0x1A:
		return requestDownload(s, r.sequence, r.parameters, r.data)
	case 0x1B, 0x1C:
		return errorReply(r.sequence, 0x8104)
	}
	return errorReply(r.sequence, 0x8001)
}

// serve answers one PDU with the frames to send: the reply, and when a download has just
// been accepted, the server's request for its first fragment.
func serve(now Clock, s state, pdu []byte) [][]byte {
	var sent [][]byte
	if reply := handle(now, s, pdu); reply != nil {
		sent = append(sent, reply)
	}
	if d := s.ses.download; d != nil && d.phase == phaseStartAck {
		d.phase = phaseFragment
		sent = append(sent, serviceRequest(d, 0x1B))
	}
	return sent
}
