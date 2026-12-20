package oracle

import (
	s7 "github.com/gijzelaerr/s7-go"
)

func encoded(b []byte, err error) string {
	if err != nil {
		return reject
	}
	return accept(hx(b))
}

func init() {
	register("enc", encodeRequest)
	register("userdata", func(a []string) string {
		if len(a) != 4 {
			return reject
		}
		n, ok := nats(a[:3])
		pdu, ok2 := unhex(a[3])
		if !ok || !ok2 {
			return reject
		}
		r, err := s7.DecodeUserDataResponse(uint16(n[0]), byte(n[1]), byte(n[2]), pdu)
		if err != nil {
			return reject
		}
		return accept(itoa(int(r.Sequence)), bit(r.MoreData), hx(r.Payload))
	})
	register("dlreq", func(a []string) string {
		if len(a) != 4 {
			return reject
		}
		n, ok := nats(a[:3])
		pdu, ok2 := unhex(a[3])
		if !ok || !ok2 || !s7.BlockType(n[1]).Valid() || n[1] > 255 {
			return reject
		}
		job, err := s7.DecodeJob(pdu)
		if err != nil {
			return reject
		}
		if s7.ValidateDownloadServiceRequest(job, byte(n[0]), s7.BlockType(n[1]), n[2]) != nil {
			return reject
		}
		return accept()
	})
	register("startupresp", withResponse(func(ref int, r s7.Response) string {
		s, err := s7.DecodeStartUpload(uint16(ref), r)
		if err != nil {
			return reject
		}
		size := "-"
		if s.LoadSize >= 0 {
			size = itoa(s.LoadSize)
		}
		return accept(itoa(int(s.UploadID)), size)
	}))
	register("endupresp", withResponse(func(ref int, r s7.Response) string {
		if s7.DecodeEndUpload(uint16(ref), r) != nil {
			return reject
		}
		return accept()
	}))
	register("upload", withResponse(func(ref int, r s7.Response) string {
		f, err := s7.DecodeUploadFragment(uint16(ref), r)
		if err != nil {
			return reject
		}
		return accept(bit(f.Last), hx(f.Data))
	}))
	register("ctrlresp", func(a []string) string {
		if len(a) != 3 {
			return reject
		}
		n, ok := nats(a[:2])
		pdu, ok2 := unhex(a[2])
		if !ok || !ok2 {
			return reject
		}
		r, err := s7.DecodeResponse(pdu)
		if err != nil || s7.DecodePLCControl(uint16(n[0]), byte(n[1]), r) != nil {
			return reject
		}
		return accept()
	})
	register("read", func(a []string) string {
		if len(a) != 3 {
			return reject
		}
		n, ok := nats(a[:2])
		pdu, ok2 := unhex(a[2])
		if !ok || !ok2 {
			return reject
		}
		r, err := s7.DecodeResponse(pdu)
		if err != nil {
			return reject
		}
		data, err := s7.DecodeReadResponse(uint16(n[0]), s7.Item{Area: s7.AreaDB, DB: 1, Count: n[1]}, r)
		if err != nil {
			return reject
		}
		return accept(hx(data))
	})
	register("blockcounts", withBytes(func(b []byte) string {
		c, err := s7.DecodeBlockCounts(b)
		if err != nil {
			return reject
		}
		return accept(itoa(c.OB), itoa(c.FB), itoa(c.FC), itoa(c.SFB), itoa(c.SFC), itoa(c.DB), itoa(c.SDB))
	}))
	register("blocklist", withBytes(func(b []byte) string {
		es, err := s7.DecodeBlockEntries(b)
		if err != nil {
			return reject
		}
		fields := make([]string, len(es))
		for i, e := range es {
			fields[i] = itoa(e.Number)
		}
		return accept(fields...)
	}))
	register("blockinfo", withBytes(func(b []byte) string {
		i, err := s7.DecodeBlockInfo(b)
		if err != nil {
			return reject
		}
		return accept(itoa(i.Number), itoa(i.MC7Size), itoa(i.LoadSize), itoa(i.LocalData), itoa(i.SBBLength),
			itoa(i.Checksum), itoa(int(i.Version)), itoa(int(i.Flags)), itoa(int(i.Language)))
	}))
	register("clock", withBytes(func(b []byte) string {
		c, err := s7.DecodeClock(b)
		if err != nil {
			return reject
		}
		return accept(itoa(c.Year), itoa(c.Month), itoa(c.Day), itoa(c.Hour), itoa(c.Minute), itoa(c.Second),
			itoa(c.Millisecond), itoa(c.Weekday))
	}))
	register("routedtsap", withBytes(func(b []byte) string {
		r, err := s7.DecodeRoutedTSAP(b)
		if err != nil {
			return reject
		}
		return accept(itoa(int(r.SubnetFirst)), itoa(int(r.SubnetSecond)), hx(r.Address), itoa(int(r.TSAP)))
	}))
}

// withBytes is a handler for one hex argument.
func withBytes(f func([]byte) string) handler {
	return func(a []string) string {
		if len(a) != 1 {
			return reject
		}
		b, ok := unhex(a[0])
		if !ok {
			return reject
		}
		return f(b)
	}
}

// withResponse is a handler for REF HEX, HEX an ACK or ACK_DATA PDU.
func withResponse(f func(int, s7.Response) string) handler {
	return func(a []string) string {
		if len(a) != 2 {
			return reject
		}
		ref, ok := nat(a[0])
		pdu, ok2 := unhex(a[1])
		if !ok || !ok2 {
			return reject
		}
		r, err := s7.DecodeResponse(pdu)
		if err != nil {
			return reject
		}
		return f(ref, r)
	}
}

func blockType(code int) (s7.BlockType, bool) {
	t := s7.BlockType(code)
	return t, code <= 255 && t.Valid()
}

func encodeRequest(a []string) string {
	if len(a) == 0 {
		return reject
	}
	verb := a[0]
	if verb == "routedcr" {
		if len(a) != 8 {
			return reject
		}
		n, ok := nats([]string{a[1], a[2], a[3], a[4], a[6], a[7]})
		addr, ok2 := unhex(a[5])
		if !ok || !ok2 || n[2] > 0xFFFF || n[3] > 0xFFFF || n[4] > 0xFFFF {
			return reject
		}
		route := s7.Route{SubnetFirst: uint16(n[2]), SubnetSecond: uint16(n[3]), Address: addr, TSAP: uint16(n[4])}
		return encoded(s7.EncodeConnectionRequest(uint16(n[0]), uint16(n[1]), nil, &route, byte(n[5])))
	}
	if verb == "dlfrag" {
		if len(a) != 4 {
			return reject
		}
		n, ok := nats(a[1:3])
		data, ok2 := unhex(a[3])
		if !ok || !ok2 {
			return reject
		}
		return encoded(s7.EncodeDownloadFragment(uint16(n[0]), n[1] != 0, data))
	}
	n, ok := nats(a[1:])
	if !ok || len(n) == 0 {
		return reject
	}
	ref := uint16(n[0])
	args := n[1:]
	switch {
	case len(args) == 0:
		switch verb {
		case "readclock":
			return encoded(s7.EncodeReadClock(ref))
		case "listblocks":
			return encoded(s7.EncodeListBlocks(ref))
		case "compress":
			return encoded(s7.EncodeCompress(ref))
		case "copyramrom":
			return encoded(s7.EncodeCopyRAMToROM(ref))
		case "plcstop":
			return encoded(s7.EncodePLCStop(ref))
		case "plchot":
			return encoded(s7.EncodePLCHotStart(ref))
		case "plccold":
			return encoded(s7.EncodePLCColdStart(ref))
		case "dlended":
			return encoded(s7.EncodeDownloadEnded(ref))
		}
	case len(args) == 1:
		switch verb {
		case "listblocksoftype":
			t, ok := blockType(args[0])
			if !ok {
				return reject
			}
			return encoded(s7.EncodeListBlocksOfType(ref, t))
		case "szlnext":
			return encoded(s7.EncodeReadSZLContinuation(ref, byte(args[0])))
		case "upload":
			return encoded(s7.EncodeUpload(ref, byte(args[0])))
		case "endupload":
			return encoded(s7.EncodeEndUpload(ref, byte(args[0])))
		}
	case len(args) == 2:
		switch verb {
		case "szl":
			return encoded(s7.EncodeReadSZL(ref, uint16(args[0]), uint16(args[1])))
		case "blockinfo", "startupload", "insert":
			t, ok := blockType(args[0])
			if !ok {
				return reject
			}
			switch verb {
			case "blockinfo":
				return encoded(s7.EncodeBlockInfo(ref, t, args[1]))
			case "startupload":
				return encoded(s7.EncodeStartUpload(ref, t, args[1]))
			default:
				return encoded(s7.EncodeInsertBlock(ref, t, args[1]))
			}
		}
	case len(args) == 3 && verb == "dbread":
		return encoded(s7.EncodeReadRequest(ref, s7.Item{Area: s7.AreaDB, DB: args[0] & 0xFFFF, Start: args[1], Count: args[2]}))
	case len(args) == 4 && verb == "download":
		t, ok := blockType(args[0])
		if !ok {
			return reject
		}
		return encoded(s7.EncodeRequestDownload(ref, t, args[1], args[2], args[3]))
	}
	return reject
}
