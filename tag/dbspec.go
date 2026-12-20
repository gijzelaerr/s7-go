package tag

import "strings"

// SpecEntry is one member of a data block specification, as python-snap7's
// snap7.util.db.parse_specification reads it.
type SpecEntry struct {
	Name  string
	Index string // "4", "4.0", "0.3"
	Type  string // as written: "BOOL", "String[4]"
}

// ParseSpecification reads a data block layout from text, one member a line: the byte
// index, the name and the type, as TIA Portal's data block view lists them:
//
//	0.0    running     BOOL
//	2      speed       INT
//	4.0    name        STRING[20]
//
// Empty lines, lines starting with '#' and lines that do not fit are skipped. A later line
// with the same name replaces the earlier one in place, as a Python dict does.
func ParseSpecification(text string) []SpecEntry {
	var out []SpecEntry
	for _, line := range strings.Split(text, "\n") {
		e, ok := parseSpecLine(line)
		if !ok {
			continue
		}
		replaced := false
		for i := range out {
			if out[i].Name == e.Name {
				out[i] = e
				replaced = true
				break
			}
		}
		if !replaced {
			out = append(out, e)
		}
	}
	return out
}

func digitRun(s string) int {
	i := 0
	for i < len(s) && isDigit(s[i]) {
		i++
	}
	return i
}

func parseSpecLine(line string) (SpecEntry, bool) {
	trimmed := strings.TrimLeftFunc(line, func(r rune) bool { return r < 0x80 && isSpace(byte(r)) })
	if line == "" || strings.HasPrefix(trimmed, "#") {
		return SpecEntry{}, false
	}
	s := strip(line)
	a := digitRun(s)
	if a == 0 {
		return SpecEntry{}, false
	}
	index, r := s[:a], s[a:]
	if strings.HasPrefix(r, ".") {
		b := digitRun(r[1:])
		if b == 0 {
			return SpecEntry{}, false
		}
		index, r = s[:a+1+b], r[1+b:]
	}
	if r == "" || !isSpace(r[0]) {
		return SpecEntry{}, false
	}
	t := len(r)
	for t > 0 && !isSpace(r[t-1]) {
		t--
	}
	typ, before := r[t:], r[:t]
	if typ == "" {
		return SpecEntry{}, false
	}
	if strip(before) == "" {
		if len(before) < 2 {
			return SpecEntry{}, false
		}
		return SpecEntry{Index: index, Type: typ}, true
	}
	return SpecEntry{Name: strip(before), Index: index, Type: typ}, true
}

func digitsValue(s string) uint64 {
	var v uint64
	for i := 0; i < len(s); i++ {
		v = v*10 + uint64(s[i]-'0')
	}
	return v
}

// RowOffset is where python-snap7's Row.get_value reads the entry: the byte and, for a BOOL,
// the bit of its byte.bit index. It is false for a BOOL whose index has no bit.
func (e SpecEntry) RowOffset() (byteOffset uint64, bit uint64, isBool bool, ok bool) {
	if asciiUpper(e.Type) == boolType {
		parts := strings.Split(e.Index, ".")
		if len(parts) != 2 {
			return 0, 0, true, false
		}
		return digitsValue(parts[0]), digitsValue(parts[1]), true, true
	}
	return digitsValue(e.Index[:digitRun(e.Index)]), 0, false, true
}

func asciiUpper(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'a' && c <= 'z' {
			b[i] = c - 32
		}
	}
	return string(b)
}
