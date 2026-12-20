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
// sends session passwords. It reads the typed SZL records python-snap7 reads
// ([Client.CPUInfo], [Client.CPUState], [Client.CPInfo], [Client.OrderCode],
// [Client.Protection]) and the diagnostic buffer.
//
// [ConnectLogo], [Client.LogoRead] and [Client.LogoWrite] read and write a LOGO!'s
// variable memory by its VM addresses (V10.3, V10, VW20, VD30). A [Partner] exchanges
// BSEND/BRCV blocks and USEND frames with another station, actively ([ConnectPartner])
// or passively ([AcceptPartner]).
//
// [ConnectPPI] talks to an S7-200 over the PPI serial bus through a [PPITransport] on any
// serial port the caller opens. [Discover] and [Identify] find PROFINET devices with DCP
// Identify; [OpenDCP] opens the raw Ethernet socket they need on Linux.
//
// Package server is an S7 server emulator, a port of python-snap7's: it serves registered
// memory areas, SZL lists, the clock, block lists, uploads, downloads and CPU control to
// any S7 client, for tests without a PLC.
//
// Package tag parses tag addresses in PLC4X ("DB1:10:REAL", "DB1.DBX0.3:BOOL") and nodeS7
// ("DB1,R10", "M10.5") syntax and reads and writes their values. [Client.ReadTag],
// [Client.WriteTag] and [Client.ReadTags] use it; ReadTags plans its requests with
// python-snap7's read optimizer ([PlanReads]).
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
