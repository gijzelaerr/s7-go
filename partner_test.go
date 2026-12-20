package s7

import (
	"bufio"
	"bytes"
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestPartnerFrames(t *testing.T) {
	data := make([]byte, 1000)
	for i := range data {
		data[i] = byte(i)
	}
	units := bsendChunks(480-36, 480-34, data)
	if len(units) != 3 || len(units[0]) != 444 || len(units[1]) != 446 || len(units[2]) != 110 {
		t.Fatalf("chunks %d", len(units))
	}
	r := bsendReceiver{counter: 255}
	var got *PartnerReceived
	for i, chunk := range units {
		u := BsendUnit{PDURef: uint16(10 + i), Sequence: 1, DURef: 2, Last: i == 2, RID: 0x01020304, BlockLength: -1, Payload: chunk}
		if i == 0 {
			u.Sequence, u.BlockLength = 0, len(data)
		}
		frame, err := EncodeBsend(u)
		if err != nil {
			t.Fatal(err)
		}
		back, err := DecodeBsend(frame)
		if err != nil || !reflect.DeepEqual(back, u) {
			t.Fatalf("unit %d decodes as %+v, %v", i, back, err)
		}
		seq, ack, done, err := r.step(frame)
		if err != nil || !ack || seq != 1 {
			t.Fatalf("unit %d: seq %d ack %v err %v", i, seq, ack, err)
		}
		got = done
	}
	if got == nil || got.RID != 0x01020304 || !bytes.Equal(got.Items[0], data) {
		t.Fatal("block not reassembled")
	}
	ack := PartnerAck{PDURef: 0x1234, Sequence: 9, ErrorCode: 0}
	if back, err := DecodePartnerAck(EncodePartnerAck(ack)); err != nil || back != ack {
		t.Fatalf("ack %+v, %v", back, err)
	}
	f := UsendFrame{PDURef: 3, RID: 5, Items: [][]byte{{1}, {2, 3}, {}}}
	frame, err := EncodeUsend(f)
	if err != nil {
		t.Fatal(err)
	}
	if back, err := DecodeUsend(frame); err != nil || !reflect.DeepEqual(back, f) {
		t.Fatalf("usend %+v, %v", back, err)
	}
	if _, err := DecodeUsend(append(frame, 0)); err == nil {
		t.Fatal("trailing byte accepted")
	}
}

func TestLogoAddresses(t *testing.T) {
	for in, want := range map[string]VMAddress{"V10.3": {VMBit, 83}, "V10": {VMByte, 10}, "VW20": {VMWord, 20}, "VD30": {VMDWord, 30}} {
		got, err := ParseVM(in)
		if err != nil || got != want || got.String() != in {
			t.Errorf("ParseVM(%q) = %+v, %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "V", "V10.8", "V12345.1", "VW", "M10", "V1.2.3", "VW-1"} {
		if _, err := ParseVM(bad); err == nil {
			t.Errorf("ParseVM(%q) accepted", bad)
		}
	}
	w, _ := ParseVM("VW0")
	if b, err := EncodeVM(w, -2, 0); err != nil || !bytes.Equal(b, []byte{0xFF, 0xFE}) {
		t.Errorf("EncodeVM word = %x, %v", b, err)
	}
	if v, ok := DecodeVM(w, []byte{0xFF, 0xFE}); !ok || v != -2 {
		t.Errorf("DecodeVM word = %d", v)
	}
	if _, err := EncodeVM(w, 40000, 0); err == nil {
		t.Error("EncodeVM accepted a word out of range")
	}
}

func TestEmulatorLogo(t *testing.T) {
	c := emulator(t)
	for _, w := range []struct {
		address string
		value   int64
	}{{"V200", 171}, {"VW202", -1234}, {"VD204", -123456789}, {"V208.5", 1}} {
		if err := c.LogoWrite(w.address, w.value); err != nil {
			t.Fatalf("LogoWrite %s: %v", w.address, err)
		}
		got, err := c.LogoRead(w.address)
		if err != nil || got != w.value {
			t.Errorf("LogoRead %s = %d, %v", w.address, got, err)
		}
	}
	if b, _ := c.DBRead(1, 208, 1); b[0] != 208|0x20 {
		t.Errorf("V208 = %x: setting bit 5 changed other bits", b)
	}
}

// partnerPeer starts integration/partner_peer.py with python-snap7; the test is skipped
// unless S7_PYTHON names the interpreter that has it (integration/run.py sets it).
func partnerPeer(t *testing.T, args ...string) *exec.Cmd {
	t.Helper()
	python := os.Getenv("S7_PYTHON")
	if python == "" {
		t.Skip("S7_PYTHON is not set; integration/run.py sets it")
	}
	return exec.Command(python, append([]string{filepath.Join("integration", "partner_peer.py")}, args...)...)
}

func TestEmulatorPartnerActive(t *testing.T) {
	cmd := partnerPeer(t, "passive")
	stdin, _ := cmd.StdinPipe()
	stdout, _ := cmd.StdoutPipe()
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stdin.Close(); _ = cmd.Wait() }()
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil || !strings.HasPrefix(line, "PORT ") {
		t.Fatalf("peer said %q, %v", line, err)
	}
	port, _ := strconv.Atoi(strings.TrimSpace(line[5:]))
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	p, err := ConnectPartner(ctx, "127.0.0.1", 0x0102, 0x0100, &Options{Port: port})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for _, size := range []int{10, 440, 445, 2000, 65534} {
		block := make([]byte, size)
		for i := range block {
			block[i] = byte(i * 13)
		}
		if err := p.BSend(41, block); err != nil {
			t.Fatalf("BSend %d: %v", size, err)
		}
		got, err := p.Receive(10 * time.Second)
		if err != nil {
			t.Fatalf("Receive after %d: %v", size, err)
		}
		want := make([]byte, size)
		for i := range block {
			want[size-1-i] = block[i]
		}
		if got.USend || got.RID != 42 || !bytes.Equal(got.Items[0], want) {
			t.Fatalf("echo of %d bytes: usend %v rid %d, %d bytes", size, got.USend, got.RID, len(got.Items[0]))
		}
	}
	if err := p.USend(5, []byte{1, 2, 3}, []byte{4}, []byte{5, 6}); err != nil {
		t.Fatal(err)
	}
	got, err := p.Receive(10 * time.Second)
	if err != nil || !got.USend || got.RID != 6 || !reflect.DeepEqual(got.Items, [][]byte{{5, 6}, {4}, {1, 2, 3}}) {
		t.Fatalf("USEND echo %+v, %v", got, err)
	}
}

func TestEmulatorPartnerPassive(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	cmd := partnerPeer(t, "active", strconv.Itoa(ln.Addr().(*net.TCPAddr).Port))
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	p, err := AcceptPartner(ctx, ln, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	got, err := p.Receive(10 * time.Second)
	if err != nil || got.USend || got.RID != 7 || len(got.Items[0]) != 3000 {
		t.Fatalf("Receive %+v, %v", got.RID, err)
	}
	block := got.Items[0]
	for i := range block {
		if block[i] != byte(i*7) {
			t.Fatalf("byte %d = %d", i, block[i])
		}
	}
	reversed := make([]byte, len(block))
	for i := range block {
		reversed[len(block)-1-i] = block[i]
	}
	if err := p.BSend(8, reversed); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil || !strings.Contains(out.String(), "OK") {
		t.Fatalf("peer: %v\n%s", err, out.String())
	}
}
