// Command server serves s7-go's emulator for integration/snap7_compat.py: it prints "PORT n" and serves on
// 127.0.0.1 until stdin closes, with the areas the native Snap7 client checks.
package main

import (
	"fmt"
	"io"
	"net"
	"os"

	"github.com/gijzelaerr/s7-go/server"
)

func main() {
	srv := server.New()
	db1 := make([]byte, 2048)
	for i := range db1 {
		db1[i] = byte(i)
	}
	srv.RegisterArea(server.AreaDB, 1, db1)
	srv.RegisterArea(server.AreaDB, 2, make([]byte, 64))
	srv.RegisterArea(server.AreaDB, 3, make([]byte, 16))
	srv.RegisterArea(server.AreaPE, 0, make([]byte, 64))
	srv.RegisterArea(server.AreaPA, 0, make([]byte, 64))
	srv.RegisterArea(server.AreaMK, 0, make([]byte, 256))
	srv.RegisterArea(server.AreaTM, 0, make([]byte, 128))
	srv.RegisterArea(server.AreaCT, 0, make([]byte, 128))
	addr, err := srv.Start("127.0.0.1:0")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("PORT %d\n", addr.(*net.TCPAddr).Port)
	_, _ = io.Copy(io.Discard, os.Stdin)
	_ = srv.Stop()
}
