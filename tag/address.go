// Package tag parses, renders, reads and writes tag addresses as python-snap7's
// snap7.tags does: the PLC4X/STEP 7 dialect (DB1.DBX0.0:BOOL, DB1:10:REAL[5], MW20:WORD)
// and the nodeS7 dialect (DB1,X0.0, DB1,R4, DB1,S10.20, M10.5, IW22).
//
// The parsers follow s7-lean's TagAddress model of python-snap7 and accept ASCII only.
package tag

import (
	"errors"
	"strconv"
	"strings"
)

// Area is the memory area of a tag.
type Area int

// The areas a tag can name.
const (
	AreaDB Area = iota
	AreaMK
	AreaPE
	AreaPA
)

// String is the area's name as python-snap7 writes it: DB, MK, PE or PA.
func (a Area) String() string {
	return [...]string{"DB", "MK", "PE", "PA"}[a]
}

// Dialect is the address syntax a tag was written in.
type Dialect int

// The dialects.
const (
	PLC4X Dialect = iota
	NodeS7
)

func (d Dialect) String() string {
	if d == NodeS7 {
		return "nodes7"
	}
	return "plc4x"
}

// Tag is a parsed tag address.
type Tag struct {
	Area     Area
	DB       int
	Offset   int
	Bit      int
	Datatype string // upper case: "BOOL", "REAL", "STRING[10]"
	Count    int
}

// ErrSyntax is the error for an address neither dialect accepts.
var ErrSyntax = errors.New("tag: invalid address")

func fail(reason string) error { return errors.Join(ErrSyntax, errors.New(reason)) }

func isSpace(c byte) bool {
	switch c {
	case ' ', '\t', '\n', '\r', 0x0b, 0x0c, 0x1c, 0x1d, 0x1e, 0x1f:
		return true
	}
	return false
}

func strip(s string) string {
	i, j := 0, len(s)
	for i < j && isSpace(s[i]) {
		i++
	}
	for j > i && isSpace(s[j-1]) {
		j--
	}
	return s[i:j]
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }
func isUpper(c byte) bool { return c >= 'A' && c <= 'Z' }

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !isDigit(s[i]) {
			return false
		}
	}
	return true
}

// number parses a nonempty run of decimal digits.
func number(s string) (int, error) {
	if !allDigits(s) {
		return 0, fail("invalid number")
	}
	v, err := strconv.ParseUint(s, 10, 62)
	if err != nil {
		return 0, fail("number too large")
	}
	return int(v), nil
}

const (
	boolType    = "BOOL"
	stringType  = "STRING"
	wstringType = "WSTRING"
	fstringType = "FSTRING"
)

func isTextKind(s string) bool { return s == stringType || s == wstringType || s == fstringType }

var fixedSizes = map[string]int{
	"BOOL": 1, "BYTE": 1, "SINT": 1, "USINT": 1, "CHAR": 1, "INT": 2, "UINT": 2, "WORD": 2, "WCHAR": 2,
	"DATE": 2, "S5TIME": 2, "DINT": 4, "UDINT": 4, "DWORD": 4, "REAL": 4, "TIME": 4, "TOD": 4,
	"LINT": 8, "ULINT": 8, "LWORD": 8, "LREAL": 8, "LTIME": 8, "LTOD": 8, "LDT": 8, "DT": 8, "DTL": 12,
}

// textType splits STRING[n], WSTRING[n] or FSTRING[n] into its kind and length.
func textType(datatype string) (string, int, bool) {
	kind, rest, ok := strings.Cut(datatype, "[")
	if !ok || !isTextKind(kind) || !strings.HasSuffix(rest, "]") {
		return "", 0, false
	}
	n, err := number(rest[:len(rest)-1])
	if err != nil {
		return "", 0, false
	}
	return kind, n, true
}

// Size is the number of bytes the tag covers, or false for a datatype of unknown size.
func (t Tag) Size() (int, bool) {
	if kind, n, ok := textType(t.Datatype); ok {
		switch kind {
		case fstringType:
			return n * t.Count, true
		case stringType:
			return (2 + n) * t.Count, true
		}
		return (4 + 2*n) * t.Count, true
	}
	if t.Datatype == boolType {
		return (t.Bit + t.Count + 7) / 8, true
	}
	if s, ok := fixedSizes[t.Datatype]; ok {
		return s * t.Count, true
	}
	return 0, false
}

func parseType(part string) (string, int, error) {
	t := strip(part)
	if strings.Contains(t, "[") && strings.HasSuffix(t, "]") {
		base, rest, _ := strings.Cut(t, "[")
		n, err := number(rest[:len(rest)-1])
		if err != nil {
			return "", 0, err
		}
		if isTextKind(base) {
			return t, 1, nil
		}
		if n < 1 {
			return "", 0, fail("array count must be at least 1")
		}
		return base, n, nil
	}
	return t, 1, nil
}

func parseOffset(s string) (int, int, error) {
	if strings.Contains(s, ".") {
		parts := strings.Split(s, ".")
		if len(parts) != 2 {
			return 0, 0, fail("invalid offset")
		}
		b, err := number(parts[0])
		if err != nil {
			return 0, 0, err
		}
		bit, err := number(parts[1])
		if err != nil {
			return 0, 0, err
		}
		return b, bit, nil
	}
	b, err := number(s)
	return b, 0, err
}

func parseDBAddress(s string) (int, int, error) {
	switch {
	case strings.HasPrefix(s, "DBX"):
		return parseOffset(s[3:])
	case strings.HasPrefix(s, "DBB"), strings.HasPrefix(s, "DBW"), strings.HasPrefix(s, "DBD"):
		n, err := number(s[3:])
		return n, 0, err
	}
	return 0, 0, fail("invalid DB address")
}

func parseSimpleAddress(s string) (int, int, error) {
	if s != "" && (s[0] == 'B' || s[0] == 'W' || s[0] == 'D') {
		n, err := number(s[1:])
		return n, 0, err
	}
	return parseOffset(s)
}

func checkBit(datatype, part string) error {
	if strings.Contains(part, ".") && datatype != boolType {
		return fail("only a BOOL tag takes a bit index")
	}
	return nil
}

func checked(t Tag) (Tag, error) {
	if t.Datatype == boolType && t.Bit > 7 {
		return Tag{}, fail("bit index must be 0-7")
	}
	return t, nil
}

func simpleArea(c byte) (Area, bool) {
	switch c {
	case 'M':
		return AreaMK, true
	case 'I':
		return AreaPE, true
	case 'Q':
		return AreaPA, true
	}
	return 0, false
}

func ascii(s string) error {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return fail("not ASCII")
		}
	}
	return nil
}

// ParsePLC4X parses a PLC4X/STEP 7 address: DB1.DBX0.0:BOOL, DB1:10:REAL[5], %MW20:WORD.
func ParsePLC4X(address string) (Tag, error) {
	if err := ascii(address); err != nil {
		return Tag{}, err
	}
	s := strings.ToUpper(strip(address))
	if !strings.Contains(s, ":") {
		return Tag{}, fail("a PLC4X address needs a type")
	}
	parts := strings.Split(s, ":")
	switch {
	case len(parts) == 3 && strings.HasPrefix(parts[0], "DB"):
		db, err := number(parts[0][2:])
		if err != nil {
			return Tag{}, err
		}
		offset, bit, err := parseOffset(parts[1])
		if err != nil {
			return Tag{}, err
		}
		datatype, count, err := parseType(parts[2])
		if err != nil {
			return Tag{}, err
		}
		if err := checkBit(datatype, parts[1]); err != nil {
			return Tag{}, err
		}
		return checked(Tag{Area: AreaDB, DB: db, Offset: offset, Bit: bit, Datatype: datatype, Count: count})
	case len(parts) == 2:
		datatype, count, err := parseType(parts[1])
		if err != nil {
			return Tag{}, err
		}
		addr := strings.TrimPrefix(parts[0], "%")
		if strings.HasPrefix(addr, "DB") {
			if !strings.Contains(addr[2:], ".") {
				return Tag{}, fail("unsupported PLC4X address")
			}
			dbPart, addrPart, _ := strings.Cut(addr, ".")
			db, err := number(dbPart[2:])
			if err != nil {
				return Tag{}, err
			}
			offset, bit, err := parseDBAddress(addrPart)
			if err != nil {
				return Tag{}, err
			}
			if err := checkBit(datatype, addrPart); err != nil {
				return Tag{}, err
			}
			return checked(Tag{Area: AreaDB, DB: db, Offset: offset, Bit: bit, Datatype: datatype, Count: count})
		}
		if addr == "" {
			return Tag{}, fail("unsupported PLC4X address")
		}
		area, ok := simpleArea(addr[0])
		if !ok {
			return Tag{}, fail("unsupported PLC4X address")
		}
		offset, bit, err := parseSimpleAddress(addr[1:])
		if err != nil {
			return Tag{}, err
		}
		if err := checkBit(datatype, addr); err != nil {
			return Tag{}, err
		}
		return checked(Tag{Area: area, Offset: offset, Bit: bit, Datatype: datatype, Count: count})
	}
	return Tag{}, fail("invalid PLC4X address")
}

var nodeS7Types = map[string]string{
	"USINT": "USINT", "SINT": "SINT", "ULI": "ULINT", "LI": "LINT", "LW": "LWORD", "LR": "LREAL",
	"WS": "WSTRING", "DI": "DINT", "DW": "DWORD", "X": "BOOL", "B": "BYTE", "C": "CHAR", "I": "INT",
	"W": "WORD", "D": "DWORD", "R": "REAL", "S": "STRING",
}

func nodeS7Type(code string, trailing *string) (string, int, error) {
	datatype, ok := nodeS7Types[code]
	if !ok {
		return "", 0, fail("unknown nodeS7 typecode")
	}
	switch datatype {
	case boolType:
		if trailing == nil {
			return "", 0, fail("a nodeS7 BOOL needs a bit")
		}
		bit, err := number(*trailing)
		return boolType, bit, err
	case stringType, wstringType:
		if trailing == nil {
			return "", 0, fail("a nodeS7 string needs a length")
		}
		n, err := number(*trailing)
		if err != nil {
			return "", 0, err
		}
		return datatype + "[" + strconv.Itoa(n) + "]", 0, nil
	}
	if trailing != nil {
		return "", 0, fail("this nodeS7 type takes no suffix")
	}
	return datatype, 0, nil
}

// offsetAndSuffix splits "10" or "10.3" into the offset and the optional suffix.
func offsetAndSuffix(s string) (string, *string, bool) {
	parts := strings.Split(s, ".")
	switch len(parts) {
	case 1:
		return parts[0], nil, allDigits(parts[0])
	case 2:
		return parts[0], &parts[1], allDigits(parts[0]) && allDigits(parts[1])
	}
	return "", nil, false
}

func upperRun(s string) int {
	i := 0
	for i < len(s) && isUpper(s[i]) {
		i++
	}
	return i
}

func nodeS7Area(c byte) (Area, bool) {
	switch c {
	case 'M':
		return AreaMK, true
	case 'I', 'E':
		return AreaPE, true
	case 'Q', 'A':
		return AreaPA, true
	}
	return 0, false
}

// ParseNodeS7 parses a nodeS7 address: DB1,X0.0, DB1,R4, DB1,S10.20, M10.5, IW22.
func ParseNodeS7(address string) (Tag, error) {
	if err := ascii(address); err != nil {
		return Tag{}, err
	}
	s := strings.TrimPrefix(strings.ToUpper(strip(address)), "%")
	if strings.HasPrefix(s, "DB") && strings.Contains(s[2:], ",") {
		db, tail, _ := strings.Cut(s[2:], ",")
		n := upperRun(tail)
		code := tail[:n]
		if !allDigits(db) || code == "" {
			return Tag{}, fail("invalid nodeS7 DB address")
		}
		offset, trailing, ok := offsetAndSuffix(tail[n:])
		if !ok {
			return Tag{}, fail("invalid nodeS7 DB address")
		}
		datatype, bit, err := nodeS7Type(code, trailing)
		if err != nil {
			return Tag{}, err
		}
		dbn, err := number(db)
		if err != nil {
			return Tag{}, err
		}
		off, err := number(offset)
		if err != nil {
			return Tag{}, err
		}
		return checked(Tag{Area: AreaDB, DB: dbn, Offset: off, Bit: bit, Datatype: datatype, Count: 1})
	}
	if s == "" {
		return Tag{}, fail("invalid nodeS7 address")
	}
	area, ok := nodeS7Area(s[0])
	tail := s[1:]
	n := upperRun(tail)
	offset, trailing, ok2 := offsetAndSuffix(tail[n:])
	if !ok || !ok2 {
		return Tag{}, fail("invalid nodeS7 address")
	}
	off, err := number(offset)
	if err != nil {
		return Tag{}, err
	}
	if n == 0 {
		if trailing == nil {
			return Tag{}, fail("a bare nodeS7 address needs a bit")
		}
		bit, err := number(*trailing)
		if err != nil {
			return Tag{}, err
		}
		return checked(Tag{Area: area, Offset: off, Bit: bit, Datatype: boolType, Count: 1})
	}
	datatype, bit, err := nodeS7Type(tail[:n], trailing)
	if err != nil {
		return Tag{}, err
	}
	return checked(Tag{Area: area, Offset: off, Bit: bit, Datatype: datatype, Count: 1})
}

// ParseDialect parses an address in either dialect, as python-snap7's parse_tag: a comma
// means nodeS7, a colon PLC4X; anything else is nodeS7 unless strict refuses it. A strict
// parse also refuses a datatype of unknown size.
func ParseDialect(address string, strict bool) (Dialect, Tag, error) {
	t := strip(address)
	var (
		d   Dialect
		tag Tag
		err error
	)
	switch {
	case strings.Contains(t, ","):
		d = NodeS7
		tag, err = ParseNodeS7(t)
	case strings.Contains(t, ":"):
		d = PLC4X
		tag, err = ParsePLC4X(t)
	case strict:
		return 0, Tag{}, fail("ambiguous tag syntax")
	default:
		d = NodeS7
		tag, err = ParseNodeS7(t)
	}
	if err != nil {
		return 0, Tag{}, err
	}
	if _, ok := tag.Size(); strict && !ok {
		return 0, Tag{}, fail("type with no known size")
	}
	return d, tag, nil
}

// Parse parses an address in either dialect, strictly.
func Parse(address string) (Tag, error) {
	_, t, err := ParseDialect(address, true)
	return t, err
}

func areaPrefix(a Area) string {
	return [...]string{"DB", "M", "I", "Q"}[a]
}

// String is the tag's PLC4X address.
func (t Tag) String() string {
	typePart := t.Datatype
	if _, _, ok := textType(t.Datatype); !ok && t.Count > 1 {
		typePart += "[" + strconv.Itoa(t.Count) + "]"
	}
	off := strconv.Itoa(t.Offset)
	if t.Area == AreaDB {
		if t.Datatype == boolType {
			return "DB" + strconv.Itoa(t.DB) + ".DBX" + off + "." + strconv.Itoa(t.Bit) + ":" + typePart
		}
		return "DB" + strconv.Itoa(t.DB) + ":" + off + ":" + typePart
	}
	if t.Datatype == boolType {
		return areaPrefix(t.Area) + off + "." + strconv.Itoa(t.Bit) + ":" + typePart
	}
	return areaPrefix(t.Area) + off + ":" + typePart
}

var nodeS7Codes = map[string]string{
	"BYTE": "B", "CHAR": "C", "SINT": "SINT", "USINT": "USINT", "INT": "I", "WORD": "W", "DINT": "DI",
	"DWORD": "DW", "REAL": "R", "LREAL": "LR", "LINT": "LI", "ULINT": "ULI", "LWORD": "LW",
}

// NodeS7 is the tag's nodeS7 address, or false for a tag nodeS7 cannot name (an array,
// an FSTRING, or a type without a typecode), as python-snap7's _render_nodes7.
func (t Tag) NodeS7() (string, bool) {
	if t.Count != 1 || (t.Area != AreaDB && t.DB != 0) {
		return "", false
	}
	var body string
	off := strconv.Itoa(t.Offset)
	switch {
	case t.Datatype == boolType:
		if t.Bit > 7 {
			return "", false
		}
		if t.Area == AreaDB {
			body = "X"
		}
		body += off + "." + strconv.Itoa(t.Bit)
	case t.Bit != 0:
		return "", false
	default:
		if code, ok := nodeS7Codes[t.Datatype]; ok {
			body = code + off
			break
		}
		kind, n, ok := textType(t.Datatype)
		if !ok || (kind != stringType && kind != wstringType) || t.Datatype != kind+"["+strconv.Itoa(n)+"]" {
			return "", false
		}
		if kind == stringType {
			body = "S"
		} else {
			body = "WS"
		}
		body += off + "." + strconv.Itoa(n)
	}
	if t.Area == AreaDB {
		return "DB" + strconv.Itoa(t.DB) + "," + body, true
	}
	return areaPrefix(t.Area) + body, true
}
