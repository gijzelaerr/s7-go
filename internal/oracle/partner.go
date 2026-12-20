package oracle

import (
	"strconv"
	"strings"

	s7 "github.com/gijzelaerr/s7-go"
)

func init() {
	register("logo", func(a []string) string {
		if len(a) != 2 {
			return reject
		}
		address, ok1 := utf8Text(a[0])
		data, ok2 := unhex(a[1])
		if !ok1 || !ok2 {
			return reject
		}
		v, err := s7.ParseVM(address)
		if err != nil {
			return reject
		}
		offset, size := v.Access()
		value := "-"
		if n, ok := s7.DecodeVM(v, data); ok {
			value = i64(n)
		}
		return accept(v.Kind.String(), u64(v.Start), u64(offset), itoa(size), hx([]byte(v.String())), value)
	})
	register("logowrite", func(a []string) string {
		if len(a) != 3 {
			return reject
		}
		address, ok1 := utf8Text(a[0])
		value, err := strconv.ParseInt(a[1], 10, 64)
		cur, ok3 := unhex(a[2])
		if !ok1 || err != nil || !ok3 || len(cur) != 1 {
			return reject
		}
		v, perr := s7.ParseVM(address)
		if perr != nil {
			return reject
		}
		data, eerr := s7.EncodeVM(v, value, cur[0])
		if eerr != nil {
			return reject
		}
		offset, _ := v.Access()
		return accept(u64(offset), hx(data))
	})
	register("partner", func(a []string) string {
		if len(a) != 1 {
			return reject
		}
		d, ok := unhex(a[0])
		if !ok {
			return reject
		}
		u, err := s7.DecodeBsend(d)
		if err != nil {
			return reject
		}
		length := "-"
		if u.BlockLength >= 0 {
			length = itoa(u.BlockLength)
		}
		return accept(itoa(int(u.PDURef)), itoa(int(u.Sequence)), itoa(int(u.DURef)), bit(u.Last), u64(uint64(u.RID)), length, hx(u.Payload))
	})
	register("partnerack", func(a []string) string {
		if len(a) != 1 {
			return reject
		}
		d, ok := unhex(a[0])
		if !ok {
			return reject
		}
		ack, err := s7.DecodePartnerAck(d)
		if err != nil {
			return reject
		}
		return accept(itoa(int(ack.PDURef)), itoa(int(ack.Sequence)), itoa(int(ack.ErrorCode)))
	})
	register("usend", func(a []string) string {
		if len(a) != 1 {
			return reject
		}
		d, ok := unhex(a[0])
		if !ok {
			return reject
		}
		f, err := s7.DecodeUsend(d)
		if err != nil {
			return reject
		}
		out := []string{itoa(int(f.PDURef)), u64(uint64(f.RID))}
		for _, x := range f.Items {
			out = append(out, dashHex(x))
		}
		return accept(out...)
	})
	register("bsendrecv", func(a []string) string {
		if len(a) != 2 {
			return reject
		}
		counter, ok := nat(a[0])
		if !ok {
			return reject
		}
		var frames [][]byte
		if a[1] != "-" {
			for _, h := range strings.Split(a[1], ",") {
				d, ok := unhex(h)
				if !ok {
					return reject
				}
				if _, err := s7.DecodeBsend(d); err != nil {
					if _, err := s7.DecodeUsend(d); err != nil {
						return reject
					}
				}
				frames = append(frames, d)
			}
		}
		outcome, acks, final, err := s7.PartnerReceiveTrace(counter, frames)
		if err != nil {
			return "accept error"
		}
		ackText := "-"
		if len(acks) > 0 {
			parts := make([]string, len(acks))
			for i, ak := range acks {
				parts[i] = itoa(int(ak.PDURef)) + "." + itoa(int(ak.Sequence))
			}
			ackText = strings.Join(parts, ",")
		}
		o := "incomplete"
		if outcome != nil {
			if outcome.USend {
				o = "usend"
			} else {
				o = "block:" + dashHex(outcome.Items[0])
			}
		}
		return accept(o, ackText, itoa(final))
	})
}
