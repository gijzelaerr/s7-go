package oracle

import (
	"math"
	"math/big"
	"strconv"
	"strings"
	"unicode/utf16"

	s7 "github.com/gijzelaerr/s7-go"
	"github.com/gijzelaerr/s7-go/tag"
)

func u64(v uint64) string { return strconv.FormatUint(v, 10) }
func i64(v int64) string  { return strconv.FormatInt(v, 10) }

func dtFields(v tag.DT) []string {
	return []string{itoa(v.Year), itoa(v.Month), itoa(v.Day), itoa(v.Hour), itoa(v.Minute), itoa(v.Second),
		itoa(v.Millisecond), itoa(v.Weekday)}
}

func dtlFields(v tag.DTL) []string {
	return []string{itoa(v.Year), itoa(v.Month), itoa(v.Day), itoa(v.Weekday), itoa(v.Hour), itoa(v.Minute),
		itoa(v.Second), itoa(v.Nanosecond)}
}

func dashHex(b []byte) string {
	if len(b) == 0 {
		return "-"
	}
	return hx(b)
}

// scalarText writes a value as s7-lean's TagValue.Scalar.text does.
func scalarText(datatype string, v tag.Value) string {
	switch x := v.(type) {
	case bool:
		return bit(x)
	case uint64:
		return u64(x)
	case int64:
		return i64(x)
	case float32:
		return u64(uint64(math.Float32bits(x)))
	case float64:
		return u64(math.Float64bits(x))
	case tag.DT:
		return strings.Join(dtFields(x), ":")
	case tag.DTL:
		return strings.Join(dtlFields(x), ":")
	case string:
		if strings.HasPrefix(datatype, "WSTRING[") {
			var b []byte
			for _, u := range utf16.Encode([]rune(x)) {
				b = append(b, byte(u>>8), byte(u))
			}
			return dashHex(b)
		}
		var b []byte
		for _, r := range x {
			b = append(b, byte(r))
		}
		return dashHex(b)
	}
	return "?"
}

var signedTypes = map[string]bool{"SINT": true, "INT": true, "DINT": true, "LINT": true, "TIME": true, "LTIME": true}

func colonNats(text string, n int) ([]int, bool) {
	parts := strings.Split(text, ":")
	if len(parts) != n {
		return nil, false
	}
	return nats(parts)
}

// parseScalar reads a value as s7-lean's oracle does, into the Go type tag.Encode takes.
func parseScalar(datatype, text string) (tag.Value, bool) {
	switch {
	case datatype == "BOOL":
		switch text {
		case "0":
			return false, true
		case "1":
			return true, true
		}
		return nil, false
	case strings.HasPrefix(datatype, "STRING[") || strings.HasPrefix(datatype, "FSTRING["):
		b, ok := unhex(text)
		if !ok {
			return nil, false
		}
		r := make([]rune, len(b))
		for i, c := range b {
			r[i] = rune(c)
		}
		return string(r), true
	case strings.HasPrefix(datatype, "WSTRING["):
		b, ok := unhex(text)
		if !ok || len(b)%2 != 0 {
			return nil, false
		}
		units := make([]uint16, len(b)/2)
		for i := range units {
			units[i] = uint16(b[2*i])<<8 | uint16(b[2*i+1])
			if units[i] >= 0xD800 && units[i] <= 0xDFFF {
				return "\xff", true // a lone surrogate: a string Encode refuses
			}
		}
		return string(utf16.Decode(units)), true
	case signedTypes[datatype]:
		v, err := strconv.ParseInt(text, 10, 64)
		if err != nil {
			if _, ok := new(big.Int).SetString(text, 10); ok {
				return "out of range", true
			}
			return nil, false
		}
		return v, true
	case datatype == "DT":
		f, ok := colonNats(text, 8)
		if !ok {
			return nil, false
		}
		return tag.DT{Year: f[0], Month: f[1], Day: f[2], Hour: f[3], Minute: f[4], Second: f[5], Millisecond: f[6], Weekday: f[7]}, true
	case datatype == "DTL":
		f, ok := colonNats(text, 8)
		if !ok {
			return nil, false
		}
		return tag.DTL{Year: f[0], Month: f[1], Day: f[2], Weekday: f[3], Hour: f[4], Minute: f[5], Second: f[6], Nanosecond: f[7]}, true
	}
	if text == "" || strings.ContainsAny(text, "+-") {
		return nil, false
	}
	v, err := strconv.ParseUint(text, 10, 64)
	if err != nil {
		if _, ok := new(big.Int).SetString(text, 10); ok {
			return "out of range", true
		}
		return nil, false
	}
	switch datatype {
	case "REAL":
		if v >= 1<<32 {
			return "out of range", true
		}
		return math.Float32frombits(uint32(v)), true
	case "LREAL":
		return math.Float64frombits(v), true
	}
	return v, true
}

func decimal(s string) string {
	t := strings.TrimLeft(s, "0")
	if t == "" {
		return "0"
	}
	return t
}

func init() {
	register("tagvalue", func(a []string) string {
		if len(a) != 4 {
			return reject
		}
		count, ok1 := nat(a[1])
		bitN, ok2 := nat(a[2])
		data, ok3 := unhex(a[3])
		if !ok1 || !ok2 || !ok3 {
			return reject
		}
		vs, err := tag.Decode(tag.Tag{Area: tag.AreaDB, DB: 1, Bit: bitN, Datatype: a[0], Count: count}, data)
		if err != nil {
			return reject
		}
		out := make([]string, len(vs))
		for i, v := range vs {
			out[i] = scalarText(a[0], v)
		}
		return accept(out...)
	})
	register("tagencode", func(a []string) string {
		if len(a) != 5 {
			return reject
		}
		count, ok1 := nat(a[1])
		bitN, ok2 := nat(a[2])
		current, ok3 := unhex(a[3])
		if !ok1 || !ok2 || !ok3 {
			return reject
		}
		var values []tag.Value
		for _, text := range strings.Split(a[4], ",") {
			v, ok := parseScalar(a[0], text)
			if !ok {
				return reject
			}
			values = append(values, v)
		}
		b, err := tag.Encode(tag.Tag{Area: tag.AreaDB, DB: 1, Bit: bitN, Datatype: a[0], Count: count}, current, values)
		if err != nil {
			return reject
		}
		return accept(hx(b))
	})
	register("value", func(a []string) string {
		if len(a) != 2 {
			return reject
		}
		b, ok := unhex(a[1])
		if !ok {
			return reject
		}
		unsigned := map[string]func([]byte) (uint64, bool){
			"date": tag.DecodeDate, "tod": tag.DecodeTOD, "ltod": tag.DecodeLTOD, "ldt": tag.DecodeLDT,
			"char": tag.DecodeChar, "wchar": tag.DecodeWChar, "s5time": tag.DecodeS5Time,
		}
		if f, ok := unsigned[a[0]]; ok {
			if v, ok := f(b); ok {
				return accept(u64(v))
			}
			return reject
		}
		switch a[0] {
		case "time", "ltime":
			f := tag.DecodeTime
			if a[0] == "ltime" {
				f = tag.DecodeLTime
			}
			if v, ok := f(b); ok {
				return accept(i64(v))
			}
		case "dt":
			if v, ok := tag.DecodeDT(b); ok {
				return accept(dtFields(v)...)
			}
		case "dtl":
			if v, ok := tag.DecodeDTL(b); ok {
				return accept(dtlFields(v)...)
			}
		}
		return reject
	})
	register("dbspec", func(a []string) string {
		if len(a) != 1 {
			return reject
		}
		text, ok := utf8Text(a[0])
		if !ok {
			return reject
		}
		h := func(s string) string { return dashHex([]byte(s)) }
		var out []string
		for _, e := range tag.ParseSpecification(text) {
			off := "-"
			if isBoolASCII(e.Type) {
				if parts := strings.Split(e.Index, "."); len(parts) == 2 {
					off = decimal(parts[0]) + "." + decimal(parts[1])
				}
			} else {
				n := 0
				for n < len(e.Index) && e.Index[n] >= '0' && e.Index[n] <= '9' {
					n++
				}
				off = decimal(e.Index[:n])
			}
			out = append(out, h(e.Name)+":"+h(e.Index)+":"+h(e.Type)+":"+off)
		}
		return accept(out...)
	})
	register("optimize", func(a []string) string {
		if len(a) != 5 {
			return reject
		}
		p, ok := nats(a[:4])
		if !ok {
			return reject
		}
		var items []s7.ReadItem
		if a[4] != "-" {
			for n, spec := range strings.Split(a[4], ",") {
				f, ok := nats(strings.Split(spec, "."))
				if !ok || len(f) != 5 {
					return reject
				}
				items = append(items, s7.ReadItem{Area: s7.Area(f[0]), DB: f[1], Offset: f[2], Bit: f[3], Length: f[4], Index: n})
			}
		}
		var out []string
		for _, packet := range s7.PlanReads(p[0], p[1], p[2], p[3], items) {
			var blocks []string
			for _, b := range packet {
				idx := make([]string, len(b.Items))
				for i, it := range b.Items {
					idx[i] = itoa(it.Index)
				}
				blocks = append(blocks, itoa(int(b.Area))+"."+itoa(b.DB)+"."+itoa(b.Start)+"."+itoa(b.Length)+"."+strings.Join(idx, "+"))
			}
			out = append(out, strings.Join(blocks, "/"))
		}
		return accept(out...)
	})
	register("diagbuf", func(a []string) string {
		if len(a) != 1 {
			return reject
		}
		d, ok := unhex(a[0])
		if !ok || len(d) < 4 {
			return reject
		}
		es, err := s7.ParseDiagnosticBuffer(s7.SZL{ID: 0xA0, RecordLength: uint16(d[0])<<8 | uint16(d[1]),
			RecordCount: uint16(d[2])<<8 | uint16(d[3]), Data: d[4:]})
		if err != nil {
			return reject
		}
		out := make([]string, len(es))
		for i, e := range es {
			out[i] = itoa(int(e.EventID)) + ":" + hx(e.Info[:]) + ":" + hx(e.Timestamp[:])
		}
		return accept(out...)
	})
	register("szlrecord", func(a []string) string {
		if len(a) != 1 {
			return reject
		}
		d, ok := unhex(a[0])
		if !ok {
			return reject
		}
		h := func(s string) string { return dashHex([]byte(s)) }
		c := s7.ParseCPUInfo(d)
		state := "raise"
		if st, err := s7.ParseCPUState(d); err == nil {
			state = [...]string{"unknown", "run", "stop"}[st]
		}
		cp := s7.ParseCPInfo(d)
		o := s7.ParseOrderCode(d)
		p := s7.ParseProtection(d)
		return accept(strings.Join([]string{h(c.ModuleTypeName), h(c.SerialNumber), h(c.ASName), h(c.Copyright), h(c.ModuleName)}, ":"),
			state, itoa(cp.MaxPDULength)+":"+itoa(cp.MaxConnections)+":"+itoa(cp.MaxMPIRate)+":"+itoa(cp.MaxBusRate),
			h(o.Code)+":"+itoa(int(o.V1))+":"+itoa(int(o.V2))+":"+itoa(int(o.V3)),
			itoa(p.SchSchal)+":"+itoa(p.SchPar)+":"+itoa(p.SchRel)+":"+itoa(p.BartSch)+":"+itoa(p.AnlSch))
	})
}

func isBoolASCII(s string) bool {
	_, _, isBool, _ := tag.SpecEntry{Type: s, Index: "0.0"}.RowOffset()
	return isBool
}
