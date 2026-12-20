package s7

import (
	"github.com/gijzelaerr/s7-go/tag"
)

// MultiReadMaxGap is the gap in bytes up to which ReadTags merges two tags into one read,
// as python-snap7's multi_read_max_gap.
const MultiReadMaxGap = 5

func tagArea(t tag.Tag) Area {
	switch t.Area {
	case tag.AreaMK:
		return AreaMK
	case tag.AreaPE:
		return AreaPE
	case tag.AreaPA:
		return AreaPA
	}
	return AreaDB
}

func tagRange(t tag.Tag) (Area, int, int, error) {
	size, ok := t.Size()
	if !ok {
		return 0, 0, 0, invalidArgument("tag %s has a datatype of unknown size", t)
	}
	db := t.DB
	if t.Area != tag.AreaDB {
		db = 0
	}
	return tagArea(t), db, size, nil
}

// ReadTag reads a tag's values (see package tag for their Go types). A tag of Count 1
// gives one value.
func (c *Client) ReadTag(t tag.Tag) ([]tag.Value, error) {
	area, db, size, err := tagRange(t)
	if err != nil {
		return nil, err
	}
	data, err := c.ReadArea(area, db, t.Offset, size)
	if err != nil {
		return nil, err
	}
	return tag.Decode(t, data)
}

// ReadTagString parses an address in either dialect (strictly, see tag.Parse) and reads it.
func (c *Client) ReadTagString(address string) ([]tag.Value, error) {
	t, err := tag.Parse(address)
	if err != nil {
		return nil, err
	}
	return c.ReadTag(t)
}

// WriteTag writes a tag's values. A BOOL tag is read first, so that the other bits of
// its bytes keep their values; as in python-snap7 that read and the write are two requests.
func (c *Client) WriteTag(t tag.Tag, values ...tag.Value) error {
	area, db, size, err := tagRange(t)
	if err != nil {
		return err
	}
	var current []byte
	if t.Datatype == "BOOL" {
		if current, err = c.ReadArea(area, db, t.Offset, size); err != nil {
			return err
		}
	}
	data, err := tag.Encode(t, current, values)
	if err != nil {
		return err
	}
	return c.WriteArea(area, db, t.Offset, data)
}

// ReadTags reads several tags in as few requests as python-snap7's read optimizer plans:
// tags close together in one area are read as one range, and ranges are packed into
// requests that fit the PDU. A tag the PLC refuses fails the whole call.
func (c *Client) ReadTags(tags []tag.Tag) ([][]tag.Value, error) {
	items := make([]ReadItem, len(tags))
	for i, t := range tags {
		area, db, size, err := tagRange(t)
		if err != nil {
			return nil, err
		}
		if err := checkAddressRange(t.Offset, WordLenByte, size); err != nil {
			return nil, err
		}
		items[i] = ReadItem{Area: area, DB: db, Offset: t.Offset, Length: size, Index: i}
	}
	data := make([][]byte, len(tags))
	if len(items) == 1 {
		d, err := c.ReadArea(items[0].Area, items[0].DB, items[0].Offset, items[0].Length)
		if err != nil {
			return nil, err
		}
		data[0] = d
	} else if len(items) > 1 {
		for _, packet := range PlanReads(MultiReadMaxGap, max(1, c.PDULength()-18), c.PDULength(), maxItems, items) {
			buffers := make([][]byte, len(packet))
			if len(packet) == 1 {
				b := packet[0]
				d, err := c.ReadArea(b.Area, b.DB, b.Start, b.Length)
				if err != nil {
					return nil, err
				}
				buffers[0] = d
			} else {
				req := make([]Item, len(packet))
				for i, b := range packet {
					req[i] = Item{Area: b.Area, DB: b.DB, Start: b.Start, WordLen: WordLenByte, Count: b.Length}
				}
				rs, err := c.ReadMulti(req)
				if err != nil {
					return nil, err
				}
				for i, r := range rs {
					if err := r.Err(); err != nil {
						return nil, err
					}
					buffers[i] = r.Data
				}
			}
			for i, b := range packet {
				for _, it := range b.Items {
					off := it.Offset - b.Start
					if off+it.Length > len(buffers[i]) {
						return nil, protocolError("the PLC answered %d bytes for a range of %d", len(buffers[i]), b.Length)
					}
					data[it.Index] = buffers[i][off : off+it.Length]
				}
			}
		}
	}
	out := make([][]tag.Value, len(tags))
	for i, t := range tags {
		vs, err := tag.Decode(t, data[i])
		if err != nil {
			return nil, err
		}
		out[i] = vs
	}
	return out, nil
}

// CPUInfo reads the CPU's identification (SZL 0x001C), as get_cpu_info.
func (c *Client) CPUInfo() (CPUInfo, error) {
	raw, err := c.ReadSZLRaw(0x001C, 0)
	if err != nil {
		return CPUInfo{}, err
	}
	return ParseCPUInfo(raw), nil
}

// CPUState reads the CPU's operating state (SZL 0x0424), as get_cpu_state.
func (c *Client) CPUState() (CPUStatus, error) {
	raw, err := c.ReadSZLRaw(0x0424, 0)
	if err != nil {
		return 0, err
	}
	return ParseCPUState(raw)
}

// CPInfo reads the communication limits (SZL 0x0131 index 1), as get_cp_info.
func (c *Client) CPInfo() (CPInfo, error) {
	raw, err := c.ReadSZLRaw(0x0131, 0x0001)
	if err != nil {
		return CPInfo{}, err
	}
	return ParseCPInfo(raw), nil
}

// OrderCode reads the order number and firmware version (SZL 0x0011), as get_order_code.
func (c *Client) OrderCode() (OrderCode, error) {
	raw, err := c.ReadSZLRaw(0x0011, 0)
	if err != nil {
		return OrderCode{}, err
	}
	return ParseOrderCode(raw), nil
}

// Protection reads the protection levels (SZL 0x0232 index 4), as get_protection.
func (c *Client) Protection() (Protection, error) {
	raw, err := c.ReadSZLRaw(0x0232, 0x0004)
	if err != nil {
		return Protection{}, err
	}
	return ParseProtection(raw), nil
}

// DiagnosticBuffer reads the diagnostic buffer (SZL 0x00A0), newest entry first.
func (c *Client) DiagnosticBuffer() ([]DiagnosticEntry, error) {
	szl, err := c.ReadSZL(0x00A0, 0)
	if err != nil {
		return nil, err
	}
	return ParseDiagnosticBuffer(szl)
}
