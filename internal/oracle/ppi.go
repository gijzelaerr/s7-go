package oracle

import (
	"errors"
	"io"
	"strings"

	s7 "github.com/gijzelaerr/s7-go"
)

func ppiFields(f s7.PPIFrame) []string {
	switch f.Type {
	case s7.PPISC:
		return []string{"sc", "-", "-", "-", "-"}
	case s7.PPISD1:
		return []string{"sd1", itoa(int(f.Destination)), itoa(int(f.Source)), itoa(int(f.Control)), "-"}
	}
	kind := "sd2"
	if f.Type == s7.PPISD3 {
		kind = "sd3"
	}
	return []string{kind, itoa(int(f.Destination)), itoa(int(f.Source)), itoa(int(f.Control)), dashHex(f.Payload)}
}

// stream is a serial port with a fixed input that records every write.
type stream struct {
	in     []byte
	writes [][]byte
}

func (s *stream) Read(p []byte) (int, error) {
	if len(s.in) == 0 {
		return 0, io.EOF
	}
	n := copy(p, s.in)
	s.in = s.in[n:]
	return n, nil
}

func (s *stream) Write(p []byte) (int, error) {
	s.writes = append(s.writes, append([]byte{}, p...))
	return len(p), nil
}

var ppiAreas = map[string]s7.PPIArea{"s": s7.PPIAreaS, "sm": s7.PPIAreaSM, "ai": s7.PPIAreaAI, "aq": s7.PPIAreaAQ,
	"i": s7.PPIAreaI, "q": s7.PPIAreaQ, "m": s7.PPIAreaM, "v": s7.PPIAreaV, "c": s7.PPIAreaC, "t": s7.PPIAreaT}

func init() {
	register("ppiframe", func(a []string) string {
		if len(a) != 1 {
			return reject
		}
		d, ok := unhex(a[0])
		if !ok {
			return reject
		}
		f, err := s7.DecodePPIFrame(d)
		if err != nil {
			return reject
		}
		return accept(ppiFields(f)...)
	})
	register("ppiread", func(a []string) string {
		if len(a) != 1 {
			return reject
		}
		d, ok := unhex(a[0])
		if !ok {
			return reject
		}
		s := &stream{in: d}
		f, err := s7.ReadPPIFrame(s)
		if err != nil {
			kind := "protocol"
			if errors.Is(err, s7.ErrConnection) {
				kind = "timeout"
			}
			return accept("error", kind, dashHex(s.in))
		}
		return accept(append(ppiFields(f), dashHex(s.in))...)
	})
	register("ppiencode", func(a []string) string {
		if len(a) != 5 {
			return reject
		}
		d, ok := unhex(a[4])
		n, ok2 := nats(a[1:4])
		if !ok || !ok2 {
			return reject
		}
		var b []byte
		var err error
		switch a[0] {
		case "sd1":
			b, err = s7.EncodePPISD1(n[0], n[1], n[2])
		case "sd2":
			b, err = s7.EncodePPISD2(n[0], n[1], n[2], d)
		case "sd3":
			b, err = s7.EncodePPISD3(n[0], n[1], n[2], d)
		default:
			return reject
		}
		if err != nil {
			return reject
		}
		return accept(dashHex(b))
	})
	register("ppiexchange", func(a []string) string {
		if len(a) != 5 {
			return reject
		}
		n, ok := nats(a[:3])
		pdu, ok2 := unhex(a[3])
		in, ok3 := unhex(a[4])
		if !ok || !ok2 || !ok3 {
			return reject
		}
		s := &stream{in: in}
		t := &s7.PPITransport{Port: s, Station: n[0], LocalStation: n[1], Retries: n[2]}
		reply, err := t.Exchange(pdu)
		writes := "-"
		if len(s.writes) > 0 {
			parts := make([]string, len(s.writes))
			for i, w := range s.writes {
				parts[i] = dashHex(w)
			}
			writes = strings.Join(parts, ",")
		}
		result := "ok:" + dashHex(reply)
		switch {
		case errors.Is(err, s7.ErrInvalidArgument):
			result = "value"
		case errors.Is(err, s7.ErrProtocol):
			result = "protocol"
		case err != nil:
			result = "connection"
		}
		return accept(writes, result, dashHex(s.in))
	})
	register("ppireq", func(a []string) string {
		if len(a) != 6 {
			return reject
		}
		area, ok := ppiAreas[a[2]]
		ref, ok1 := nat(a[1])
		start, ok2 := nat(a[3])
		pdu, ok3 := nat(a[5])
		if !ok || !ok1 || !ok2 || !ok3 || ref > 0xFFFF {
			return reject
		}
		var b []byte
		var err error
		switch a[0] {
		case "read":
			count, ok := nat(a[4])
			if !ok {
				return reject
			}
			b, err = s7.EncodePPIReadRequest(uint16(ref), area, start, count, pdu)
		case "write":
			data, ok := unhex(a[4])
			if !ok {
				return reject
			}
			b, err = s7.EncodePPIWriteRequest(uint16(ref), area, start, data, pdu)
		default:
			return reject
		}
		if err != nil {
			return reject
		}
		return accept(dashHex(b))
	})
}
