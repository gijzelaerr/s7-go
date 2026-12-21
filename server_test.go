package s7

import (
	"bytes"
	"testing"

	"github.com/gijzelaerr/s7-go/server"
)

// startGoServer starts the Go server emulator with the areas integration/emulator.py gives
// python-snap7's emulator, so the emulator tests run against both.
func startGoServer(t *testing.T) string {
	t.Helper()
	srv := server.New()
	srv.RegisterArea(server.AreaDB, 1, bytes.Repeat(func() []byte {
		b := make([]byte, 256)
		for i := range b {
			b[i] = byte(i)
		}
		return b
	}(), 4))
	srv.RegisterArea(server.AreaDB, 2, make([]byte, 65536))
	srv.RegisterArea(server.AreaDB, 3, make([]byte, 100))
	for _, code := range []byte{server.AreaPE, server.AreaPA, server.AreaMK, server.AreaTM, server.AreaCT} {
		srv.RegisterArea(code, 0, make([]byte, 100))
	}
	addr, err := srv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Stop() })
	return addr.String()
}

// The client's emulator tests also pass against the Go server emulator.
func TestGoServer(t *testing.T) {
	for name, test := range map[string]func(*testing.T){
		"Connect": TestEmulatorConnect, "DB": TestEmulatorDB, "Chunked": TestEmulatorChunked,
		"Areas": TestEmulatorAreas, "Multi": TestEmulatorMulti, "UnknownDB": TestEmulatorUnknownDB,
		"SZL": TestEmulatorSZL, "Clock": TestEmulatorClock, "Blocks": TestEmulatorBlocks,
		"UploadDownload": TestEmulatorUploadDownload, "Control": TestEmulatorControl,
		"Tags": TestEmulatorTags, "SZLRecords": TestEmulatorSZLRecords, "Logo": TestEmulatorLogo,
		"Typed": TestEmulatorTyped, "Force": TestEmulatorForce,
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("S7_EMULATOR", startGoServer(t))
			test(t)
		})
	}
}
