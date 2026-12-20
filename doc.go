// Package s7 is a pure-Go client for the classic Siemens S7 protocol: S7-300 and
// S7-400 PLCs, and PUT/GET access on S7-1200 and S7-1500. It is a port of
// python-snap7 (https://github.com/gijzelaerr/python-snap7), with no cgo and no
// dependencies outside the standard library.
//
// Connect to a PLC by rack and slot, then read and write its memory:
//
//	client, err := s7.Connect(ctx, "192.168.0.1", 0, 1, nil)
//	if err != nil {
//		return err
//	}
//	defer client.Close()
//	data, err := client.DBRead(1, 0, 4)      // four bytes of DB1
//	err = client.DBWrite(1, 0, []byte{1, 2}) // two bytes back
//
// Reads and writes larger than the negotiated PDU are split into several requests.
// [Client.ReadMulti] and [Client.WriteMulti] pack several items into each request.
// The client also reads system status lists ([Client.ReadSZL]), the clock, block lists
// and block information, uploads and downloads blocks, starts and stops the CPU and
// sends session passwords.
//
// The codecs (the Encode* and Decode* functions) are exported for tools and tests. They
// treat every byte from the network as untrusted and are checked against the
// conformance corpus of s7-lean (https://github.com/gijzelaerr/s7-lean), a Lean 4 model
// of the protocol with machine-checked properties.
//
// Errors can be tested with errors.Is against [ErrConnection], [ErrTimeout],
// [ErrProtocol], [ErrPLC] and [ErrInvalidArgument]. After a connection error or a
// timeout the connection is closed.
//
// This is an unofficial implementation, not a Siemens product. Use it only with
// controllers where a wrong write cannot hurt anyone.
package s7
