// Package oracle answers the requests of s7-lean's decoder oracle protocol
// (conformance/v1/decode.json): one request line in, one answer line out.
package oracle

import (
	"encoding/hex"
	"strconv"
	"strings"
)

// handler answers the words of a request after its kind.
type handler func(args []string) string

var handlers = map[string]handler{}

func register(kind string, h handler) { handlers[kind] = h }

// Answer answers one request line.
func Answer(line string) string {
	parts := strings.Fields(line)
	if len(parts) == 0 {
		return "reject"
	}
	h, ok := handlers[parts[0]]
	if !ok {
		return "reject"
	}
	return h(parts[1:])
}

const reject = "reject"

func accept(fields ...string) string {
	if len(fields) == 0 {
		return "accept"
	}
	return "accept " + strings.Join(fields, " ")
}

// unhex decodes lower- or upper-case hex; "-" is the empty string.
func unhex(s string) ([]byte, bool) {
	if s == "-" {
		return []byte{}, true
	}
	b, err := hex.DecodeString(s)
	return b, err == nil
}

func hx(b []byte) string { return hex.EncodeToString(b) }

// nat parses a decimal natural number.
func nat(s string) (int, bool) {
	if s == "" || strings.ContainsAny(s, "+-") {
		return 0, false
	}
	v, err := strconv.ParseUint(s, 10, 63)
	return int(v), err == nil
}

func itoa(v int) string { return strconv.Itoa(v) }

func bit(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

// nats parses every argument as a natural number.
func nats(args []string) ([]int, bool) {
	out := make([]int, len(args))
	for i, a := range args {
		v, ok := nat(a)
		if !ok {
			return nil, false
		}
		out[i] = v
	}
	return out, true
}
