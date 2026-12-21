// Command s7-cli is the command-line contract of s7-lean's docs/CLI.md.
//
// It is read-only by default: every command that can change controller state needs
// --allow-write.
package main

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"math/big"
	"os"
	"strconv"
	"strings"
	"time"

	s7 "github.com/gijzelaerr/s7-go"
)

const usage = `usage: s7-cli --host HOST [--port N] [--rack N] [--slot N] [--timeout-ms N]
              [--allow-write] COMMAND

--slot defaults to 2, the CPU slot of an S7-300/400; S7-1200 and S7-1500 CPUs are in slot 1.

read-only commands:
  read db DB START (SIZE | --as TYPE)   read bytes or one typed value from a data block
  read (i|q|m) START (SIZE | --as TYPE) read inputs, outputs or markers
  read (c|t) START COUNT                read COUNT counters or timers from number START:
                                        raw word, counter value or timer milliseconds
  info                                  order code, CPU, CP and protection information
  state                                 CPU operating state
  clock                                 PLC date and time
  blocks list                           block counts by type
  blocks info TYPE NUMBER               block metadata

commands that need --allow-write (they can change controller state):
  write db DB START (HEXBYTES | --as TYPE VALUE)
  write (i|q|m) START (HEXBYTES | --as TYPE VALUE)
  cpu (stop | hot-start | cold-start)
  blocks delete TYPE NUMBER

TYPE: u8 i8 u16 i16 u32 i32 u64 i64 real lreal bit:N   (write: integer types only)
BLOCKTYPE: ob db sdb fc sfc fb sfb

WARNING: s7-go is experimental and has not been validated against any physical
controller. Do not use it on operating equipment without independent review.`

// usageError prints the usage text as the error.
type usageError struct{}

func (usageError) Error() string { return usage }

var errUsage error = usageError{}

func parseNat(text string) (uint64, bool) {
	if h, ok := strings.CutPrefix(text, "0x"); ok || strings.HasPrefix(text, "0X") {
		if !ok {
			h = text[2:]
		}
		if h == "" {
			return 0, false
		}
		v, err := strconv.ParseUint(h, 16, 64)
		return v, err == nil
	}
	if text == "" || strings.Trim(text, "0123456789") != "" {
		return 0, false
	}
	v, err := strconv.ParseUint(text, 10, 64)
	return v, err == nil
}

func nat(label, text string) (uint64, error) {
	v, ok := parseNat(text)
	if !ok {
		return 0, fmt.Errorf("%s must be a nonnegative integer, got '%s'", label, text)
	}
	return v, nil
}

func intArg(label, text string, limit uint64) (int, error) {
	v, err := nat(label, text)
	if err != nil {
		return 0, err
	}
	if v > limit {
		return 0, fmt.Errorf("%s must be at most %d", label, limit)
	}
	return int(v), nil
}

func fromHex(text string) ([]byte, error) {
	digits := strings.NewReplacer(" ", "", ":", "").Replace(text)
	if len(digits)%2 != 0 {
		return nil, errors.New("hex data must have an even number of digits")
	}
	for _, c := range digits {
		if !strings.ContainsRune("0123456789abcdefABCDEF", c) {
			return nil, fmt.Errorf("invalid hex digit '%c'", c)
		}
	}
	return hex.DecodeString(digits)
}

func areaOf(text string) (s7.Area, bool) {
	switch text {
	case "i":
		return s7.AreaPE, true
	case "q":
		return s7.AreaPA, true
	case "m":
		return s7.AreaMK, true
	case "db":
		return s7.AreaDB, true
	}
	return 0, false
}

func blockType(text string) (s7.BlockType, error) {
	types := map[string]s7.BlockType{"ob": s7.BlockOB, "db": s7.BlockDB, "sdb": s7.BlockSDB, "fc": s7.BlockFC,
		"sfc": s7.BlockSFC, "fb": s7.BlockFB, "sfb": s7.BlockSFB}
	if t, ok := types[text]; ok {
		return t, nil
	}
	return 0, fmt.Errorf("unknown block type '%s' (use ob db sdb fc sfc fb sfb)", text)
}

func bitIndex(t string) (uint, error) {
	b, err := strconv.ParseUint(t[len("bit:"):], 10, 8)
	if err != nil || b > 7 {
		return 0, errors.New("bit index must be 0-7")
	}
	return uint(b), nil
}

func typeSize(t string) (int, bool) {
	switch t {
	case "u8", "i8":
		return 1, true
	case "u16", "i16":
		return 2, true
	case "u32", "i32", "real":
		return 4, true
	case "u64", "i64", "lreal":
		return 8, true
	}
	return 1, strings.HasPrefix(t, "bit:")
}

func showValue(t string, d []byte) (string, error) {
	size, _ := typeSize(t)
	if len(d) < size {
		return "", errors.New("decode failed: short reply")
	}
	switch t {
	case "u8":
		return strconv.FormatUint(uint64(d[0]), 10), nil
	case "i8":
		return strconv.FormatInt(int64(int8(d[0])), 10), nil
	case "u16":
		return strconv.FormatUint(uint64(binary.BigEndian.Uint16(d)), 10), nil
	case "i16":
		return strconv.FormatInt(int64(int16(binary.BigEndian.Uint16(d))), 10), nil
	case "u32":
		return strconv.FormatUint(uint64(binary.BigEndian.Uint32(d)), 10), nil
	case "i32":
		return strconv.FormatInt(int64(int32(binary.BigEndian.Uint32(d))), 10), nil
	case "u64":
		return strconv.FormatUint(binary.BigEndian.Uint64(d), 10), nil
	case "i64":
		return strconv.FormatInt(int64(binary.BigEndian.Uint64(d)), 10), nil
	case "real":
		return fmt.Sprintf("%.6f", math.Float32frombits(binary.BigEndian.Uint32(d))), nil
	case "lreal":
		return fmt.Sprintf("%.6f", math.Float64frombits(binary.BigEndian.Uint64(d))), nil
	}
	bit, err := bitIndex(t)
	if err != nil {
		return "", err
	}
	return strconv.FormatBool(d[0]>>bit&1 == 1), nil
}

func encodeValue(t, text string) ([]byte, error) {
	value, ok := new(big.Int).SetString(text, 10)
	if !ok {
		return nil, fmt.Errorf("value must be an integer, got '%s'", text)
	}
	signed := strings.HasPrefix(t, "i")
	var size int
	switch t {
	case "u8", "i8":
		size = 1
	case "u16", "i16":
		size = 2
	case "u32", "i32":
		size = 4
	case "u64", "i64":
		size = 8
	default:
		return nil, fmt.Errorf("typed writes support integer types only, got '%s'", t)
	}
	bits := uint(8 * size)
	low, high := big.NewInt(0), new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), bits), big.NewInt(1))
	if signed {
		high = new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), bits-1), big.NewInt(1))
		low = new(big.Int).Neg(new(big.Int).Lsh(big.NewInt(1), bits-1))
	}
	if value.Cmp(low) < 0 || value.Cmp(high) > 0 {
		return nil, fmt.Errorf("%s is out of range for %s", text, t)
	}
	if value.Sign() < 0 {
		value.Add(value, new(big.Int).Lsh(big.NewInt(1), bits))
	}
	return value.FillBytes(make([]byte, size)), nil
}

func isMutating(cmd []string) bool {
	return cmd[0] == "write" || cmd[0] == "cpu" || (cmd[0] == "blocks" && len(cmd) > 1 && cmd[1] == "delete")
}

func bcd3(word uint16) (int, bool) {
	o, t, h := word&0xf, word>>4&0xf, word>>8&0xf
	if o > 9 || t > 9 || h > 9 {
		return 0, false
	}
	return int(h)*100 + int(t)*10 + int(o), true
}

func timerBaseMS(word uint16) int {
	return [...]int{10, 100, 1000, 10000}[word>>12&3]
}

func readCounterTimer(c *s7.Client, area s7.Area, startText, countText string) error {
	start, err := intArg("START", startText, 65535)
	if err != nil {
		return err
	}
	count, err := intArg("COUNT", countText, 65535)
	if err != nil {
		return err
	}
	data, err := c.ReadArea(area, 0, start, count)
	if err != nil {
		return err
	}
	prefix := "T"
	if area == s7.AreaCT {
		prefix = "C"
	}
	for i := 0; i+1 < len(data); i += 2 {
		word := binary.BigEndian.Uint16(data[i:])
		decoded := "not BCD"
		if v, ok := bcd3(word); ok {
			if area == s7.AreaCT {
				decoded = strconv.Itoa(v)
			} else {
				base := timerBaseMS(word)
				decoded = fmt.Sprintf("%d ms (%d x %d ms)", v*base, v, base)
			}
		}
		fmt.Printf("%s%d %04x %s\n", prefix, start+i/2, word, decoded)
	}
	return nil
}

func areaAndStart(areaText string, rest []string, write bool) (s7.Area, int, int, []string, error) {
	area, ok := areaOf(areaText)
	if !ok {
		if write {
			return 0, 0, 0, nil, fmt.Errorf("unknown area '%s' (use db i q m)", areaText)
		}
		return 0, 0, 0, nil, fmt.Errorf("unknown area '%s' (use db i q m, or c t START COUNT)", areaText)
	}
	db := 0
	if area == s7.AreaDB {
		if len(rest) == 0 {
			return 0, 0, 0, nil, errUsage
		}
		var err error
		if db, err = intArg("DB", rest[0], 65535); err != nil {
			return 0, 0, 0, nil, err
		}
		rest = rest[1:]
	}
	if len(rest) == 0 {
		return 0, 0, 0, nil, errUsage
	}
	start, err := intArg("START", rest[0], math.MaxInt32)
	if err != nil {
		return 0, 0, 0, nil, err
	}
	return area, db, start, rest[1:], nil
}

func info(c **s7.Client, connect func() (*s7.Client, error)) error {
	parts := []struct {
		label string
		get   func(*s7.Client) (string, error)
	}{
		{"order code", func(c *s7.Client) (string, error) {
			o, err := c.OrderCode()
			return fmt.Sprintf("order code: %s version %d.%d.%d", o.Code, o.V1, o.V2, o.V3), err
		}},
		{"CPU information", func(c *s7.Client) (string, error) {
			i, err := c.CPUInfo()
			return fmt.Sprintf("module type: %s\nserial number: %s\nAS name: %s\ncopyright: %s\nmodule name: %s",
				i.ModuleTypeName, i.SerialNumber, i.ASName, i.Copyright, i.ModuleName), err
		}},
		{"CP information", func(c *s7.Client) (string, error) {
			i, err := c.CPInfo()
			return fmt.Sprintf("max PDU length: %d\nmax connections: %d\nmax MPI rate: %d\nmax bus rate: %d",
				i.MaxPDULength, i.MaxConnections, i.MaxMPIRate, i.MaxBusRate), err
		}},
		{"protection", func(c *s7.Client) (string, error) {
			p, err := c.Protection()
			return fmt.Sprintf("protection: sch_schal %d sch_par %d sch_rel %d bart_sch %d anl_sch %d",
				p.SchSchal, p.SchPar, p.SchRel, p.BartSch, p.AnlSch), err
		}},
	}
	var refused []string
	for _, part := range parts {
		text, err := part.get(*c)
		if err == nil {
			fmt.Println(text)
			continue
		}
		fmt.Fprintf(os.Stderr, "error: %s: %v\n", part.label, err)
		refused = append(refused, part.label)
		if !(*c).Connected() {
			fresh, err := connect()
			if err != nil {
				return err
			}
			(*c).Close()
			*c = fresh
		}
	}
	if len(refused) > 0 {
		return fmt.Errorf("the controller refused: %s", strings.Join(refused, ", "))
	}
	return nil
}

func runCommand(c **s7.Client, connect func() (*s7.Client, error), cmd []string) error {
	client := *c
	switch {
	case len(cmd) == 4 && cmd[0] == "read" && (cmd[1] == "c" || cmd[1] == "t"):
		area := s7.AreaTM
		if cmd[1] == "c" {
			area = s7.AreaCT
		}
		return readCounterTimer(client, area, cmd[2], cmd[3])
	case len(cmd) >= 2 && cmd[0] == "read":
		area, db, start, spec, err := areaAndStart(cmd[1], cmd[2:], false)
		if err != nil {
			return err
		}
		switch {
		case len(spec) == 1:
			size, err := intArg("SIZE", spec[0], math.MaxInt32)
			if err != nil {
				return err
			}
			data, err := client.ReadArea(area, db, start, size)
			if err != nil {
				return err
			}
			fmt.Println(hex.EncodeToString(data))
		case len(spec) == 2 && spec[0] == "--as":
			t := spec[1]
			size, ok := typeSize(t)
			if !ok {
				return fmt.Errorf("unknown type '%s'", t)
			}
			if strings.HasPrefix(t, "bit:") {
				if _, err := bitIndex(t); err != nil {
					return err
				}
			}
			data, err := client.ReadArea(area, db, start, size)
			if err != nil {
				return err
			}
			text, err := showValue(t, data)
			if err != nil {
				return err
			}
			fmt.Println(text)
		default:
			return errUsage
		}
		return nil
	case len(cmd) >= 2 && cmd[0] == "write":
		area, db, start, spec, err := areaAndStart(cmd[1], cmd[2:], true)
		if err != nil {
			return err
		}
		var payload []byte
		switch {
		case len(spec) == 1:
			payload, err = fromHex(spec[0])
		case len(spec) == 3 && spec[0] == "--as":
			payload, err = encodeValue(spec[1], spec[2])
		default:
			return errUsage
		}
		if err != nil {
			return err
		}
		if err := client.WriteArea(area, db, start, payload); err != nil {
			return err
		}
		fmt.Printf("wrote %d byte(s); the controller acknowledged the write\n", len(payload))
		return nil
	case len(cmd) == 1 && cmd[0] == "info":
		return info(c, connect)
	case len(cmd) == 1 && cmd[0] == "state":
		state, err := client.CPUState()
		if err != nil {
			return err
		}
		fmt.Println(map[s7.CPUStatus]string{s7.CPUStatusRun: "CpuState.running", s7.CPUStatusStop: "CpuState.stopped",
			s7.CPUStatusUnknown: "CpuState.unknown"}[state])
		return nil
	case len(cmd) == 1 && cmd[0] == "clock":
		t, err := client.Clock()
		if err != nil {
			return err
		}
		fmt.Printf("%04d-%02d-%02d %02d:%02d:%02d.%03d weekday %d\n", t.Year, t.Month, t.Day, t.Hour, t.Minute, t.Second,
			t.Millisecond, t.Weekday)
		return nil
	case len(cmd) == 2 && cmd[0] == "blocks" && cmd[1] == "list":
		n, err := client.ListBlocks()
		if err != nil {
			return err
		}
		fmt.Printf("OB %d FB %d FC %d SFB %d SFC %d DB %d SDB %d\n", n.OB, n.FB, n.FC, n.SFB, n.SFC, n.DB, n.SDB)
		return nil
	case len(cmd) == 4 && cmd[0] == "blocks" && (cmd[1] == "info" || cmd[1] == "delete"):
		bt, err := blockType(cmd[2])
		if err != nil {
			return err
		}
		number, err := intArg("NUMBER", cmd[3], 65535)
		if err != nil {
			return err
		}
		if cmd[1] == "delete" {
			if err := client.Delete(bt, number); err != nil {
				return err
			}
			fmt.Println("block deleted")
			return nil
		}
		i, err := client.BlockInfo(bt, number)
		if err != nil {
			return err
		}
		fmt.Printf("number: %d\n", i.Number)
		fmt.Printf("block type (outer byte): %d\n", i.BlockType)
		fmt.Printf("sub block type: %d\n", i.SubBlockType)
		fmt.Printf("language: %d\n", i.Language)
		fmt.Printf("flags: %d\n", i.Flags)
		fmt.Printf("MC7 size: %d\n", i.MC7Size)
		fmt.Printf("load size: %d\n", i.LoadSize)
		fmt.Printf("local data size: %d\n", i.LocalData)
		fmt.Printf("SBB size: %d\n", i.SBBLength)
		fmt.Printf("checksum: %d\n", i.Checksum)
		fmt.Printf("version: %d\n", i.Version)
		fmt.Printf("code date (raw): %s\n", hex.EncodeToString(i.CodeDate))
		fmt.Printf("interface date (raw): %s\n", hex.EncodeToString(i.IntfDate))
		fmt.Printf("author: %s\n", i.Author)
		fmt.Printf("family: %s\n", i.Family)
		fmt.Printf("name: %s\n", i.Header)
		return nil
	case len(cmd) == 2 && cmd[0] == "cpu":
		actions := map[string]struct {
			run  func() error
			done string
		}{
			"stop":       {client.PLCStop, "stop acknowledged"},
			"hot-start":  {client.PLCHotStart, "hot start acknowledged"},
			"cold-start": {client.PLCColdStart, "cold start acknowledged"},
		}
		action, ok := actions[cmd[1]]
		if !ok {
			return errUsage
		}
		if err := action.run(); err != nil {
			return err
		}
		fmt.Println(action.done)
		return nil
	}
	return errUsage
}

func run(args []string) error {
	var host string
	port, rack, slot, timeoutMS := uint64(102), uint64(0), uint64(2), uint64(5000)
	allowWrite := false
	i := 0
options:
	for i < len(args) {
		var target *uint64
		switch args[i] {
		case "--allow-write":
			allowWrite = true
			i++
			continue
		case "--host":
			if i+1 < len(args) {
				host = args[i+1]
				i += 2
				continue
			}
		case "--port":
			target = &port
		case "--rack":
			target = &rack
		case "--slot":
			target = &slot
		case "--timeout-ms":
			target = &timeoutMS
		}
		if target == nil || i+1 >= len(args) {
			break options
		}
		v, err := nat(args[i], args[i+1])
		if err != nil {
			return err
		}
		*target = v
		i += 2
	}
	command := args[i:]
	if host == "" {
		return fmt.Errorf("--host is required\n\n%s", usage)
	}
	if port > 65535 {
		return errors.New("--port must be at most 65535")
	}
	if len(command) == 0 {
		return errUsage
	}
	if isMutating(command) && !allowWrite {
		return errors.New("this command can change controller state; repeat it with --allow-write")
	}
	if rack > 255 {
		return errors.New("--rack is too large")
	}
	if slot > 255 {
		return errors.New("--slot is too large")
	}
	if timeoutMS == 0 || timeoutMS > math.MaxInt32 {
		return errors.New("--timeout-ms must be between 1 and 2147483647")
	}
	fmt.Fprintln(os.Stderr, "s7-cli: experimental; not validated against any physical controller.")
	timeout := time.Duration(timeoutMS) * time.Millisecond
	connect := func() (*s7.Client, error) {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		c, err := s7.Connect(ctx, host, int(rack), int(slot), &s7.Options{Port: int(port), Timeout: timeout})
		if err != nil && slot != 1 {
			return nil, fmt.Errorf("%w\nhint: S7-1200 and S7-1500 CPUs are in slot 1; try --slot 1", err)
		}
		return c, err
	}
	client, err := connect()
	if err != nil {
		return err
	}
	defer func() { client.Close() }()
	return runCommand(&client, connect, command)
}

func main() {
	args := os.Args[1:]
	for _, a := range args {
		if a == "--help" || a == "-h" {
			args = nil
			break
		}
	}
	if len(args) == 0 {
		fmt.Println(usage)
		return
	}
	if err := run(args); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}
