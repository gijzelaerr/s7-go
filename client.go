package s7

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

// Options configures a connection. The zero value (or nil) is python-snap7's defaults.
type Options struct {
	// Port is the TCP port; 0 means 102.
	Port int
	// Timeout bounds the connection setup and each reply; 0 means 5 seconds.
	Timeout time.Duration
	// ConnectionType is the remote TSAP's connection type: 1 PG (the default), 2 OP,
	// 3 S7 basic.
	ConnectionType int
	// LocalTSAP is the calling TSAP; 0 means 0x0100.
	LocalTSAP uint16
	// PDULength is the PDU length asked for at setup; the PLC grants at most its own. 0 means 960.
	PDULength int
	// MaxParallel is how many read requests may be on their way at once. It is asked for at
	// setup and the PLC grants at most its own number (an S7-1215C and an S7-1512SP: 3).
	// 0 means 8; 1 sends one request at a time. Writes always go one at a time.
	MaxParallel int
	// TPDUSizeExponent is the COTP TPDU size asked for, as a power of two; 0 means 10 (1024 bytes).
	TPDUSizeExponent byte
}

func (o *Options) withDefaults() Options {
	var v Options
	if o != nil {
		v = *o
	}
	if v.Port == 0 {
		v.Port = 102
	}
	if v.Timeout == 0 {
		v.Timeout = 5 * time.Second
	}
	if v.ConnectionType == 0 {
		v.ConnectionType = 1
	}
	if v.LocalTSAP == 0 {
		v.LocalTSAP = 0x0100
	}
	if v.PDULength == 0 {
		v.PDULength = 960
	}
	if v.MaxParallel == 0 {
		v.MaxParallel = 8
	}
	if v.TPDUSizeExponent == 0 {
		v.TPDUSizeExponent = 0x0A
	}
	return v
}

// Client is a connection to a PLC. Its methods may be called from several goroutines;
// requests are sent one at a time.
type Client struct {
	mu        sync.Mutex
	conn      *isoConn
	reference uint16
	pdu       int
	parallel  int // read requests the PLC takes at once
	opts      Options
	execTime  atomic.Int64 // nanoseconds
	asMu      sync.Mutex
	onDone    func(op Op, err error)
}

// Connect connects to the PLC at host (a name or IP address) in the given rack and slot.
func Connect(ctx context.Context, host string, rack, slot int, opts *Options) (*Client, error) {
	o := opts.withDefaults()
	if rack < 0 || rack > 7 || slot < 0 || slot > 31 {
		return nil, invalidArgument("rack %d or slot %d out of range", rack, slot)
	}
	return ConnectTSAP(ctx, host, o.LocalTSAP, be16(TSAP(o.ConnectionType, rack, slot)), &o)
}

// ConnectTSAP connects with explicit TSAPs. remoteTSAP is two bytes, or a longer name.
func ConnectTSAP(ctx context.Context, host string, localTSAP uint16, remoteTSAP []byte, opts *Options) (*Client, error) {
	o := opts.withDefaults()
	cr, err := EncodeConnectionRequest(1, localTSAP, remoteTSAP, nil, o.TPDUSizeExponent)
	if err != nil {
		return nil, err
	}
	return dial(ctx, host, cr, o)
}

// ConnectRouted connects through the gateway at host (in rack and slot) to the PLC the
// route names. This is experimental: no routing CPU has been tried yet.
func ConnectRouted(ctx context.Context, host string, rack, slot int, route Route, opts *Options) (*Client, error) {
	o := opts.withDefaults()
	cr, err := EncodeConnectionRequest(1, o.LocalTSAP, be16(TSAP(o.ConnectionType, rack, slot)), &route, o.TPDUSizeExponent)
	if err != nil {
		return nil, err
	}
	return dial(ctx, host, cr, o)
}

func dial(ctx context.Context, host string, cr []byte, o Options) (*Client, error) {
	if o.PDULength < 240 || o.PDULength > 0xFFFF {
		return nil, invalidArgument("PDU length %d out of range", o.PDULength)
	}
	if o.MaxParallel < 1 || o.MaxParallel > 0xFFFF {
		return nil, invalidArgument("MaxParallel %d out of range", o.MaxParallel)
	}
	conn, err := dialISO(ctx, net.JoinHostPort(host, strconv.Itoa(o.Port)), cr, o.Timeout)
	if err != nil {
		return nil, err
	}
	c := &Client{conn: conn, opts: o}
	done := closeOnDone(ctx, conn.conn)
	if err := done(c.setup()); err != nil {
		_ = conn.conn.Close()
		return nil, err
	}
	return c, nil
}

// setup negotiates the PDU length.
func (c *Client) setup() error {
	ref := c.nextReference()
	jobs := uint16(c.opts.MaxParallel)
	req, err := EncodeSetupCommunication(ref, SetupCommunication{MaxAmqCaller: jobs, MaxAmqCallee: jobs, PDULength: uint16(c.opts.PDULength)})
	if err != nil {
		return err
	}
	resp, err := c.exchangeResponse(ref, req)
	if err != nil {
		return err
	}
	setup, err := DecodeSetupCommunication(ref, resp)
	if err != nil {
		return err
	}
	c.pdu = int(setup.PDULength)
	c.parallel = max(1, min(int(setup.MaxAmqCaller), int(setup.MaxAmqCallee), c.opts.MaxParallel))
	return nil
}

// Close closes the connection.
func (c *Client) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.conn == nil {
		return nil
	}
	err := c.conn.close()
	c.conn = nil
	return err
}

// Connected reports whether the connection is open.
func (c *Client) Connected() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.conn != nil
}

// ExecTime is how long the last Read, Write, ReadMulti or WriteMulti (and the functions
// built on them: ReadArea, DBRead, ...) or the last asynchronous job took, as Snap7's
// Cli_GetExecTime reports it.
func (c *Client) ExecTime() time.Duration { return time.Duration(c.execTime.Load()) }

func (c *Client) timed(start time.Time) { c.execTime.Store(int64(time.Since(start))) }

// PDULength is the PDU length the PLC agreed to.
func (c *Client) PDULength() int { return c.pdu }

func (c *Client) nextReference() uint16 {
	c.reference++
	return c.reference
}

// failed closes the connection after a transport error or timeout: a reply that arrives
// later would be read as the answer to another request.
func (c *Client) failed(err error) error {
	if (errors.Is(err, ErrConnection) || errors.Is(err, ErrTimeout)) && c.conn != nil {
		_ = c.conn.conn.Close()
		c.conn = nil
	}
	return err
}

// roundTrip sends a request and reads the reply carrying its reference, skipping up to
// three stale replies, as python-snap7 does.
func (c *Client) roundTrip(ref uint16, req []byte) ([]byte, error) {
	if c.conn == nil {
		return nil, connectionError("not connected")
	}
	if err := c.conn.send(req); err != nil {
		return nil, c.failed(err)
	}
	for attempt := 0; ; attempt++ {
		pdu, err := c.conn.receive()
		if err != nil {
			return nil, c.failed(err)
		}
		if len(pdu) >= 6 && pdu[0] == protocolID && binary.BigEndian.Uint16(pdu[4:6]) != ref && attempt < 3 {
			continue
		}
		return pdu, nil
	}
}

func (c *Client) exchangeResponse(ref uint16, req []byte) (Response, error) {
	pdu, err := c.roundTrip(ref, req)
	if err != nil {
		return Response{}, err
	}
	return DecodeResponse(pdu)
}

// job builds a request with a fresh reference, sends it and decodes the ACK/ACK_DATA.
func (c *Client) job(build func(ref uint16) ([]byte, error)) (uint16, Response, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	ref := c.nextReference()
	req, err := build(ref)
	if err != nil {
		return 0, Response{}, err
	}
	resp, err := c.exchangeResponse(ref, req)
	return ref, resp, err
}

// readJobs sends n read requests and hands each reply to handle, which may see them out of
// order. As many requests are on their way at once as the PLC agreed to. After a failure
// nothing more is sent, but the replies still on their way are read, so that the connection
// stays usable; the failure of the earliest request is returned.
func (c *Client) readJobs(n int, build func(i int, ref uint16) ([]byte, error), handle func(i int, ref uint16, resp Response) error) error {
	if n == 1 || c.parallel <= 1 {
		for i := range n {
			ref, resp, err := c.job(func(ref uint16) ([]byte, error) { return build(i, ref) })
			if err == nil {
				err = handle(i, ref, resp)
			}
			if err != nil {
				return err
			}
		}
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	pending := make(map[uint16]int, c.parallel)
	burst := make([][]byte, 0, c.parallel)
	var failure error
	failed := n // the request failure belongs to
	fail := func(i int, err error) {
		if i < failed {
			failed, failure = i, err
		}
	}
	for next, stale := 0, 0; ; {
		burst = burst[:0]
		for next < n && failure == nil && len(pending) < c.parallel {
			ref := c.nextReference()
			req, err := build(next, ref)
			if err != nil {
				fail(next, err)
				break
			}
			pending[ref] = next
			burst = append(burst, req)
			next++
		}
		if len(pending) == 0 {
			return failure
		}
		if c.conn == nil {
			return connectionError("not connected")
		}
		if len(burst) > 0 {
			if err := c.conn.send(burst...); err != nil {
				return c.failed(err)
			}
		}
		pdu, err := c.conn.receive()
		if err != nil {
			return c.failed(err)
		}
		i, ref, known := 0, uint16(0), false
		if len(pdu) >= 6 && pdu[0] == protocolID {
			ref = binary.BigEndian.Uint16(pdu[4:6])
			i, known = pending[ref]
		}
		if !known {
			if stale++; stale > 3 {
				return c.failed(connectionError("the replies do not answer the requests"))
			}
			continue
		}
		stale = 0
		delete(pending, ref)
		resp, err := DecodeResponse(pdu)
		if err == nil {
			err = handle(i, ref, resp)
		}
		if err != nil {
			fail(i, err)
		}
	}
}

// ExchangePDU sends a raw S7 PDU and returns the next PDU received, as python-snap7's
// iso_exchange_buffer does.
func (c *Client) ExchangePDU(pdu []byte) ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.conn == nil {
		return nil, connectionError("not connected")
	}
	if err := c.conn.send(pdu); err != nil {
		return nil, c.failed(err)
	}
	reply, err := c.conn.receive()
	if err != nil {
		return nil, c.failed(err)
	}
	return reply, nil
}

func (c *Client) readChunkCount(wl WordLen) (int, error) {
	n := min(c.pdu-18, 8191) / wl.Size()
	if c.pdu < 24 || n < 1 {
		return 0, protocolError("negotiated PDU cannot hold one read element")
	}
	if wl == WordLenBit {
		return 1, nil
	}
	return n, nil
}

func (c *Client) writeChunkBytes(wl WordLen) (int, error) {
	n := min(c.pdu-35, 8191) / wl.Size() * wl.Size()
	if n < wl.Size() {
		return 0, protocolError("negotiated PDU cannot hold one write element")
	}
	if wl == WordLenBit {
		return 1, nil
	}
	return n, nil
}

func addressStep(wl WordLen) int {
	if wl.elementAddressed() {
		return 1
	}
	return wl.Size()
}

// Read reads an item, in as many requests as the PDU length needs. BIT items are read
// one bit per request and returned one byte per bit.
func (c *Client) Read(item Item) ([]byte, error) {
	defer c.timed(time.Now())
	return c.readUntimed(item)
}

func (c *Client) readUntimed(item Item) ([]byte, error) {
	wl := item.wordLen()
	if err := checkAddressRange(item.Start, wl, item.Count); err != nil {
		return nil, err
	}
	if item.Count < 1 {
		return nil, invalidArgument("count must be positive")
	}
	chunk, err := c.readChunkCount(wl)
	if err != nil {
		return nil, err
	}
	part := func(i int) Item {
		p := item
		p.WordLen = wl
		p.Start = item.Start + i*chunk*addressStep(wl)
		p.Count = min(chunk, item.Count-i*chunk)
		return p
	}
	out := make([]byte, item.Bytes())
	err = c.readJobs((item.Count+chunk-1)/chunk,
		func(i int, ref uint16) ([]byte, error) { return EncodeReadRequest(ref, part(i)) },
		func(i int, ref uint16, resp Response) error {
			data, err := DecodeReadResponse(ref, part(i), resp)
			if err == nil {
				copy(out[i*chunk*wl.Size():], data)
			}
			return err
		})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// Write writes data to an item (its Count is taken from the data), in as many requests
// as the PDU length needs.
func (c *Client) Write(item Item, data []byte) error {
	defer c.timed(time.Now())
	return c.writeUntimed(item, data)
}

func (c *Client) writeUntimed(item Item, data []byte) error {
	wl := item.wordLen()
	if err := wl.check(); err != nil {
		return err
	}
	if len(data) == 0 || len(data)%wl.Size() != 0 {
		return invalidArgument("write data length %d is not a whole number of %d-byte elements", len(data), wl.Size())
	}
	if err := checkAddressRange(item.Start, wl, len(data)/wl.Size()); err != nil {
		return err
	}
	chunk, err := c.writeChunkBytes(wl)
	if err != nil {
		return err
	}
	for done := 0; done < len(data); {
		n := min(chunk, len(data)-done)
		part := WriteItem{Item: item, Data: data[done : done+n]}
		part.WordLen = wl
		part.Start = item.Start + done/wl.Size()*addressStep(wl)
		ref, resp, err := c.job(func(ref uint16) ([]byte, error) { return EncodeWriteRequest(ref, part) })
		if err != nil {
			return err
		}
		results, err := DecodeWriteResponse(ref, 1, resp)
		if err != nil {
			return err
		}
		if err := results[0].Err(); err != nil {
			return err
		}
		done += n
	}
	return nil
}

// ReadArea reads size elements of an area: bytes, or counters and timers (two bytes each).
func (c *Client) ReadArea(area Area, db, start, size int) ([]byte, error) {
	return c.Read(Item{Area: area, DB: db, Start: start, Count: size})
}

// WriteArea writes to an area: bytes, or counters and timers (two bytes each).
func (c *Client) WriteArea(area Area, db, start int, data []byte) error {
	return c.Write(Item{Area: area, DB: db, Start: start}, data)
}

// DBRead reads size bytes of a data block from start.
func (c *Client) DBRead(db, start, size int) ([]byte, error) {
	return c.ReadArea(AreaDB, db, start, size)
}

// DBWrite writes bytes to a data block from start.
func (c *Client) DBWrite(db, start int, data []byte) error {
	return c.WriteArea(AreaDB, db, start, data)
}

// ABRead reads process outputs.
func (c *Client) ABRead(start, size int) ([]byte, error) { return c.ReadArea(AreaPA, 0, start, size) }

// ABWrite writes process outputs.
func (c *Client) ABWrite(start int, data []byte) error { return c.WriteArea(AreaPA, 0, start, data) }

// EBRead reads process inputs.
func (c *Client) EBRead(start, size int) ([]byte, error) { return c.ReadArea(AreaPE, 0, start, size) }

// EBWrite writes process inputs.
func (c *Client) EBWrite(start int, data []byte) error { return c.WriteArea(AreaPE, 0, start, data) }

// MBRead reads markers.
func (c *Client) MBRead(start, size int) ([]byte, error) { return c.ReadArea(AreaMK, 0, start, size) }

// MBWrite writes markers.
func (c *Client) MBWrite(start int, data []byte) error { return c.WriteArea(AreaMK, 0, start, data) }

// TMRead reads size timers (two bytes each).
func (c *Client) TMRead(start, size int) ([]byte, error) { return c.ReadArea(AreaTM, 0, start, size) }

// TMWrite writes timers (two bytes each).
func (c *Client) TMWrite(start int, data []byte) error { return c.WriteArea(AreaTM, 0, start, data) }

// CTRead reads size counters (two bytes each).
func (c *Client) CTRead(start, size int) ([]byte, error) { return c.ReadArea(AreaCT, 0, start, size) }

// CTWrite writes counters (two bytes each).
func (c *Client) CTWrite(start int, data []byte) error { return c.WriteArea(AreaCT, 0, start, data) }

// DBGet reads a whole data block; size 0 asks the PLC for its MC7 size first.
func (c *Client) DBGet(db, size int) ([]byte, error) {
	if size <= 0 {
		info, err := c.BlockInfo(BlockDB, db)
		if err != nil {
			return nil, err
		}
		size = info.MC7Size
		if size <= 0 {
			size = 65536
		}
	}
	return c.DBRead(db, 0, size)
}

// DBFill writes filler to every byte of a data block; size 0 asks the PLC for its MC7
// size first.
func (c *Client) DBFill(db int, filler byte, size int) error {
	if size <= 0 {
		info, err := c.BlockInfo(BlockDB, db)
		if err != nil {
			return err
		}
		size = info.MC7Size
		if size <= 0 {
			size = 65536
		}
	}
	data := make([]byte, size)
	for i := range data {
		data[i] = filler
	}
	return c.DBWrite(db, 0, data)
}

// ReadMulti reads several items in as few requests as the PDU length allows, keeping
// their order. An item the PLC refuses carries its return code in its result; the others
// still have their data. Each item must fit one request on its own.
func (c *Client) ReadMulti(items []Item) ([]ItemResult, error) {
	defer c.timed(time.Now())
	return c.readMultiUntimed(items)
}

func (c *Client) readMultiUntimed(items []Item) ([]ItemResult, error) {
	for _, it := range items {
		if it.Count < 1 {
			return nil, invalidArgument("count must be positive")
		}
		if err := checkAddressRange(it.Start, it.wordLen(), it.Count); err != nil {
			return nil, err
		}
		if 14+4+it.Bytes() > c.pdu || 12+2+addressSpecSize > c.pdu {
			return nil, invalidArgument("item of %d bytes does not fit one PDU of %d bytes", it.Bytes(), c.pdu)
		}
	}
	var batches [][2]int
	for start := 0; start < len(items); {
		reqSize, respSize, end := 12, 14, start
		for end < len(items) && end-start < maxItems {
			it := items[end]
			n := 4 + it.Bytes()
			if n%2 != 0 {
				n++
			}
			if reqSize+addressSpecSize > c.pdu || respSize+n > c.pdu+1 {
				break
			}
			reqSize += addressSpecSize
			respSize += n
			end++
		}
		batches = append(batches, [2]int{start, end})
		start = end
	}
	results := make([]ItemResult, len(items))
	err := c.readJobs(len(batches),
		func(i int, ref uint16) ([]byte, error) {
			return EncodeReadRequest(ref, items[batches[i][0]:batches[i][1]]...)
		},
		func(i int, ref uint16, resp Response) error {
			rs, err := DecodeMultiReadResponse(ref, items[batches[i][0]:batches[i][1]], resp)
			copy(results[batches[i][0]:], rs)
			return err
		})
	if err != nil {
		return nil, err
	}
	return results, nil
}

// WriteMulti writes several items in as few requests as the PDU length allows, keeping
// their order, and returns each item's result.
func (c *Client) WriteMulti(items []WriteItem) ([]ItemResult, error) {
	defer c.timed(time.Now())
	return c.writeMultiUntimed(items)
}

func (c *Client) writeMultiUntimed(items []WriteItem) ([]ItemResult, error) {
	for _, it := range items {
		wl := it.wordLen()
		if err := wl.check(); err != nil {
			return nil, err
		}
		if len(it.Data) == 0 || len(it.Data)%wl.Size() != 0 {
			return nil, invalidArgument("write data length %d is not a whole number of %d-byte elements", len(it.Data), wl.Size())
		}
		if err := checkAddressRange(it.Start, wl, len(it.Data)/wl.Size()); err != nil {
			return nil, err
		}
		if 12+2+addressSpecSize+4+len(it.Data) > c.pdu {
			return nil, invalidArgument("item of %d bytes does not fit one PDU of %d bytes", len(it.Data), c.pdu)
		}
	}
	results := make([]ItemResult, 0, len(items))
	for start := 0; start < len(items); {
		size, end := 12, start
		for end < len(items) && end-start < maxItems {
			n := addressSpecSize + 4 + len(items[end].Data) + 1
			if size+n > c.pdu {
				break
			}
			size += n
			end++
		}
		batch := items[start:end]
		ref, resp, err := c.job(func(ref uint16) ([]byte, error) { return EncodeWriteRequest(ref, batch...) })
		if err != nil {
			return nil, err
		}
		rs, err := DecodeWriteResponse(ref, len(batch), resp)
		if err != nil {
			return nil, err
		}
		results = append(results, rs...)
		start = end
	}
	return results, nil
}

// userData sends a USER_DATA request and decodes its first response.
func (c *Client) userData(group, sub byte, build func(ref uint16) ([]byte, error)) (UserDataResponse, error) {
	ref := c.nextReference()
	req, err := build(ref)
	if err != nil {
		return UserDataResponse{}, err
	}
	pdu, err := c.roundTrip(ref, req)
	if err != nil {
		return UserDataResponse{}, err
	}
	return DecodeUserDataResponse(ref, group, sub, pdu)
}

// maxFragments bounds a fragmented USER_DATA answer, as python-snap7 does.
const maxFragments = 100

// userDataAll sends a USER_DATA request and gathers the payloads of all its fragments.
func (c *Client) userDataAll(group, sub byte, build func(ref uint16) ([]byte, error)) ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	resp, err := c.userData(group, sub, build)
	if err != nil {
		return nil, err
	}
	payload := append([]byte(nil), resp.Payload...)
	dur := resp.DataUnitReference
	for i := 0; resp.MoreData; i++ {
		if i == maxFragments {
			return nil, protocolError("USER_DATA answer exceeds %d fragments", maxFragments)
		}
		seq := resp.Sequence
		resp, err = c.userData(group, sub, func(ref uint16) ([]byte, error) {
			return EncodeUserDataContinuation(ref, group, sub, seq)
		})
		if err != nil {
			return nil, err
		}
		if resp.DataUnitReference != dur {
			return nil, protocolError("USER_DATA fragment changes the data-unit reference of the conversation")
		}
		payload = append(payload, resp.Payload...)
	}
	return payload, nil
}

func (c *Client) userDataSingle(group, sub byte, build func(ref uint16) ([]byte, error)) ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	resp, err := c.userData(group, sub, build)
	if err != nil {
		return nil, err
	}
	if resp.MoreData {
		return nil, protocolError("USER_DATA response announces more data for a service that is never fragmented")
	}
	return resp.Payload, nil
}

// ReadSZLRaw reads a system status list and returns what follows its id and index: the
// record length, the record count and the records, as python-snap7's read_szl does.
func (c *Client) ReadSZLRaw(id, index uint16) ([]byte, error) {
	payload, err := c.userDataAll(GroupSZL, SubReadSZL, func(ref uint16) ([]byte, error) { return EncodeReadSZL(ref, id, index) })
	if err != nil {
		return nil, err
	}
	if len(payload) < 4 {
		return nil, protocolError("SZL answer has no id and index")
	}
	return payload[4:], nil
}

// ReadSZL reads a system status list.
func (c *Client) ReadSZL(id, index uint16) (SZL, error) {
	raw, err := c.ReadSZLRaw(id, index)
	if err != nil {
		return SZL{}, err
	}
	return ParseSZL(id, index, raw)
}

// ParseSZL splits the payload ReadSZLRaw returns into its header and records.
func ParseSZL(id, index uint16, raw []byte) (SZL, error) {
	if len(raw) < 4 {
		return SZL{}, decodeError(0, "SZL payload has no header")
	}
	return SZL{ID: id, Index: index, RecordLength: binary.BigEndian.Uint16(raw), RecordCount: binary.BigEndian.Uint16(raw[2:]), Data: raw[4:]}, nil
}

// ReadSZLList lists the SZL ids the PLC supports (SZL 0x0000).
func (c *Client) ReadSZLList() ([]uint16, error) {
	szl, err := c.ReadSZL(0, 0)
	if err != nil {
		return nil, err
	}
	var ids []uint16
	for i := 0; i+2 <= len(szl.Data); i += 2 {
		ids = append(ids, binary.BigEndian.Uint16(szl.Data[i:]))
	}
	return ids, nil
}

// Clock reads the PLC clock.
func (c *Client) Clock() (Clock, error) {
	payload, err := c.userDataSingle(GroupClock, SubReadClock, EncodeReadClock)
	if err != nil {
		return Clock{}, err
	}
	return DecodeClock(payload)
}

// SetClock sets the PLC clock.
func (c *Client) SetClock(clock Clock) error {
	payload, err := EncodeClock(clock)
	if err != nil {
		return err
	}
	_, err = c.userDataSingle(GroupClock, SubSetClock, func(ref uint16) ([]byte, error) { return EncodeSetClock(ref, payload) })
	return err
}

// SetSessionPassword sends the session password (one to eight ASCII characters).
func (c *Client) SetSessionPassword(password string) error {
	encoded, err := EncodePassword(password)
	if err != nil {
		return err
	}
	_, err = c.userDataSingle(GroupSecurity, SubSetPassword, func(ref uint16) ([]byte, error) { return EncodeSetPassword(ref, encoded) })
	return err
}

// ClearSessionPassword clears the session password.
func (c *Client) ClearSessionPassword() error {
	_, err := c.userDataSingle(GroupSecurity, SubClearPassword, EncodeClearPassword)
	return err
}

// ListBlocks counts the blocks of each type.
func (c *Client) ListBlocks() (BlockCounts, error) {
	payload, err := c.userDataSingle(GroupBlockInfo, SubListAll, EncodeListBlocks)
	if err != nil {
		return BlockCounts{}, err
	}
	return DecodeBlockCounts(payload)
}

// ListBlocksOfType lists the blocks of one type.
func (c *Client) ListBlocksOfType(t BlockType) ([]BlockEntry, error) {
	payload, err := c.userDataAll(GroupBlockInfo, SubListBlocksOfType, func(ref uint16) ([]byte, error) { return EncodeListBlocksOfType(ref, t) })
	if err != nil {
		return nil, err
	}
	return DecodeBlockEntries(payload)
}

// BlockInfo reads one block's information.
func (c *Client) BlockInfo(t BlockType, number int) (BlockInfo, error) {
	payload, err := c.userDataSingle(GroupBlockInfo, SubBlockInfo, func(ref uint16) ([]byte, error) { return EncodeBlockInfo(ref, t, number) })
	if err != nil {
		return BlockInfo{}, err
	}
	return DecodeBlockInfo(payload)
}

// maxUploadFragments bounds an upload, as python-snap7 does.
const maxUploadFragments = 1000

// FullUpload uploads a whole block, its header and footer included.
func (c *Client) FullUpload(t BlockType, number int) ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	ref := c.nextReference()
	req, err := EncodeStartUpload(ref, t, number)
	if err != nil {
		return nil, err
	}
	resp, err := c.exchangeResponse(ref, req)
	if err != nil {
		return nil, err
	}
	start, err := DecodeStartUpload(ref, resp)
	if err != nil {
		return nil, err
	}
	var data []byte
	for i := 0; ; i++ {
		if i == maxUploadFragments {
			return nil, protocolError("upload exceeds %d fragments", maxUploadFragments)
		}
		ref = c.nextReference()
		req, _ := EncodeUpload(ref, start.UploadID)
		resp, err := c.exchangeResponse(ref, req)
		if err != nil {
			return nil, err
		}
		frag, err := DecodeUploadFragment(ref, resp)
		if err != nil {
			return nil, err
		}
		data = append(data, frag.Data...)
		if frag.Last {
			break
		}
	}
	ref = c.nextReference()
	req, _ = EncodeEndUpload(ref, start.UploadID)
	resp, err = c.exchangeResponse(ref, req)
	if err != nil {
		return nil, err
	}
	if err := DecodeEndUpload(ref, resp); err != nil {
		return nil, err
	}
	return data, nil
}

// Upload uploads a data block's MC7 code: as many bytes after the 36-byte compact header as
// the header declares (a footer follows them), as python-snap7's upload returns it.
func (c *Client) Upload(number int) ([]byte, error) {
	data, err := c.FullUpload(BlockDB, number)
	if err != nil {
		return nil, err
	}
	if len(data) < 36 {
		return nil, protocolError("first upload response is missing its compact block header")
	}
	size := int(binary.BigEndian.Uint16(data[34:36]))
	if 36+size > len(data) {
		return nil, protocolError("uploaded block declares %d bytes of MC7 code but holds %d", size, len(data)-36)
	}
	return data[36 : 36+size], nil
}

// Download downloads a data block. A negative number takes it from the block header
// (bytes 6 and 7). The PLC drives the transfer; a failure after it has started closes the
// connection.
func (c *Client) Download(data []byte, number int) error {
	if number < 0 {
		if len(data) >= 8 {
			number = int(binary.BigEndian.Uint16(data[6:8]))
		} else {
			number = 1
		}
	}
	mc7 := len(data)
	if len(data) >= 36 && data[2] == 1 && data[4] == 5 {
		mc7 = int(binary.BigEndian.Uint16(data[34:36]))
	} else if len(data) >= 36 {
		mc7 = len(data) - 36
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	ref := c.nextReference()
	req, err := EncodeRequestDownload(ref, BlockDB, number, len(data), mc7)
	if err != nil {
		return err
	}
	resp, err := c.exchangeResponse(ref, req)
	if err != nil {
		return err
	}
	if err := DecodeRequestDownload(ref, resp); err != nil {
		return err
	}
	abort := func(err error) error {
		if c.conn != nil {
			_ = c.conn.conn.Close()
			c.conn = nil
		}
		return err
	}
	slice := c.pdu - 18
	if slice <= 0 {
		return abort(protocolError("negotiated PDU is too small for a download"))
	}
	offset := 0
	for i := 0; ; i++ {
		if i == maxUploadFragments {
			return abort(protocolError("download exceeds %d fragments", maxUploadFragments))
		}
		job, err := c.receiveJob(FunctionDownloadBlock, number)
		if err != nil {
			return abort(err)
		}
		frag := data[offset:min(offset+slice, len(data))]
		offset += len(frag)
		last := offset == len(data)
		reply, err := EncodeDownloadFragment(job.Reference, last, frag)
		if err != nil {
			return abort(err)
		}
		if err := c.conn.send(reply); err != nil {
			return abort(err)
		}
		if last {
			break
		}
	}
	job, err := c.receiveJob(FunctionDownloadEnded, number)
	if err != nil {
		return abort(err)
	}
	reply, _ := EncodeDownloadEnded(job.Reference)
	if err := c.conn.send(reply); err != nil {
		return abort(err)
	}
	return nil
}

func (c *Client) receiveJob(function byte, number int) (Job, error) {
	pdu, err := c.conn.receive()
	if err != nil {
		return Job{}, err
	}
	job, err := DecodeJob(pdu)
	if err != nil {
		return Job{}, err
	}
	if err := ValidateDownloadServiceRequest(job, function, BlockDB, number); err != nil {
		return Job{}, err
	}
	return job, nil
}

func (c *Client) control(function byte, build func(ref uint16) ([]byte, error)) error {
	ref, resp, err := c.job(build)
	if err != nil {
		return err
	}
	return DecodePLCControl(ref, function, resp)
}

// Delete deletes a block.
func (c *Client) Delete(t BlockType, number int) error {
	return c.control(FunctionPLCControl, func(ref uint16) ([]byte, error) { return EncodeDeleteBlock(ref, t, number) })
}

// PLCStop stops the CPU.
func (c *Client) PLCStop() error { return c.control(FunctionPLCStop, EncodePLCStop) }

// PLCHotStart restarts the CPU (warm restart).
func (c *Client) PLCHotStart() error { return c.control(FunctionPLCControl, EncodePLCHotStart) }

// PLCColdStart starts the CPU from cold.
func (c *Client) PLCColdStart() error { return c.control(FunctionPLCControl, EncodePLCColdStart) }

// Compress compresses the PLC's memory.
func (c *Client) Compress() error { return c.control(FunctionPLCControl, EncodeCompress) }

// CopyRAMToROM copies the PLC's RAM to ROM.
func (c *Client) CopyRAMToROM() error { return c.control(FunctionPLCControl, EncodeCopyRAMToROM) }

func (c *Client) String() string { return fmt.Sprintf("s7.Client(pdu=%d)", c.pdu) }
