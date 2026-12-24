package s7

import (
	"context"
	"errors"
	"net"
	"sync"
	"time"
)

// Partner is one end of a peer-to-peer (BSEND/BRCV, USEND/URCV) connection, as
// python-snap7's snap7.Partner. The active end connects (ConnectPartner); the passive end
// accepts (AcceptPartner). Either end can send and receive. A Partner's methods take turns:
// a send waits for its acknowledgements, so do not receive on another goroutine meanwhile.
type Partner struct {
	mu      sync.Mutex
	conn    *isoConn
	pdu     int
	ref     uint16
	duRef   byte
	recv    bsendReceiver
	timeout time.Duration
}

// ConnectPartner connects to a passive partner as the active end: a COTP connection with
// the given TSAPs, then a communication setup that negotiates the PDU length.
func ConnectPartner(ctx context.Context, host string, localTSAP, remoteTSAP uint16, opts *Options) (*Partner, error) {
	c, err := ConnectTSAP(ctx, host, localTSAP, be16(remoteTSAP), opts)
	if err != nil {
		return nil, err
	}
	return &Partner{conn: c.conn, pdu: c.pdu, ref: c.reference, duRef: 1, recv: bsendReceiver{counter: 1}, timeout: c.opts.Timeout}, nil
}

// AcceptPartner accepts one active partner on ln as the passive end: it confirms the
// partner's COTP connection request and answers its communication setup, offering at most
// opts.PDULength. When ctx ends first, ln stays open and can be used again; its deadline, if
// it has one, is cleared.
func AcceptPartner(ctx context.Context, ln net.Listener, opts *Options) (*Partner, error) {
	o := opts.withDefaults()
	type accepted struct {
		conn net.Conn
		err  error
	}
	ch := make(chan accepted, 1)
	go func() {
		conn, err := ln.Accept()
		ch <- accepted{conn, err}
	}()
	var a accepted
	select {
	case a = <-ch:
	case <-ctx.Done():
		drop := func() {
			if a := <-ch; a.conn != nil {
				_ = a.conn.Close()
			}
		}
		// end the pending Accept, or it would take the next partner that connects
		if d, ok := ln.(interface{ SetDeadline(time.Time) error }); ok && d.SetDeadline(time.Unix(1, 0)) == nil {
			drop()
			_ = d.SetDeadline(time.Time{})
		} else {
			go drop()
		}
		return nil, connectionError("accept: %w", ctx.Err())
	}
	if a.err != nil {
		return nil, connectionError("accept: %w", a.err)
	}
	if tcp, ok := a.conn.(*net.TCPConn); ok {
		_ = tcp.SetNoDelay(true)
		_ = tcp.SetKeepAlive(true)
	}
	ic := &isoConn{conn: a.conn, timeout: o.Timeout}
	p := &Partner{conn: ic, pdu: o.PDULength, duRef: 1, recv: bsendReceiver{counter: 1}, timeout: o.Timeout}
	done := closeOnDone(ctx, a.conn)
	if err := done(p.answerConnection()); err != nil {
		_ = a.conn.Close()
		return nil, err
	}
	return p, nil
}

func (p *Partner) answerConnection() error {
	cr, err := p.conn.readFrame()
	if err != nil {
		return err
	}
	if len(cr) < 7 || cr[1] != cotpCR {
		return connectionError("expected a COTP connection request")
	}
	peerRef := uint16(cr[4])<<8 | uint16(cr[5])
	cc := concat([]byte{9, cotpCC}, be16(peerRef), be16(1), []byte{0, cotpParamTPDUSize, 1, 0x0A})
	if err := p.conn.writeFrame(cc); err != nil {
		return err
	}
	req, err := p.conn.receive()
	if err != nil {
		return err
	}
	if len(req) < 10 || req[0] != 0x32 || req[1] != pduJob {
		return connectionError("expected a communication setup request")
	}
	ref := be16val(req[4:])
	paramLen := int(be16val(req[6:]))
	requested := p.pdu
	if paramLen >= 8 && len(req) >= 18 {
		requested = int(be16val(req[16:]))
	}
	p.pdu = min(requested, p.pdu)
	return p.conn.send(concat([]byte{0x32, pduAckData, 0, 0}, be16(ref), []byte{0, 8, 0, 0, 0, 0, 0xF0, 0, 0, 1, 0, 1},
		be16(uint16(p.pdu))))
}

func be16val(b []byte) uint16 { return uint16(b[0])<<8 | uint16(b[1]) }

// PDULength is the negotiated PDU length.
func (p *Partner) PDULength() int { return p.pdu }

// Close closes the connection.
func (p *Partner) Close() error { return p.conn.close() }

func (p *Partner) nextRef() uint16 {
	p.ref++
	return p.ref
}

// BSend sends a block of up to 65534 bytes to the partner's BRCV with the given R-ID,
// split into data units that each wait for their acknowledgement.
func (p *Partner) BSend(rid uint32, data []byte) error {
	if len(data) > 65534 {
		return invalidArgument("B_send data too long (>65534 bytes)")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.duRef = byte(nextPartnerSequence(int(p.duRef)))
	chunks := bsendChunks(max(p.pdu-36, 1), max(p.pdu-34, 1), data)
	var seq byte
	for i, chunk := range chunks {
		u := BsendUnit{PDURef: p.nextRef(), Sequence: seq, DURef: p.duRef, Last: i == len(chunks)-1, RID: rid, BlockLength: -1, Payload: chunk}
		if i == 0 {
			u.Sequence, u.BlockLength = 0, len(data)
		}
		frame, err := EncodeBsend(u)
		if err != nil {
			return err
		}
		if err := p.conn.send(frame); err != nil {
			return p.failed(err)
		}
		reply, err := p.conn.receive()
		if err != nil {
			return p.failed(err)
		}
		ack, err := DecodePartnerAck(reply)
		if err != nil {
			return err
		}
		if ack.PDURef != u.PDURef {
			return protocolError("Send failed: received wrong pdu-referenze-number")
		}
		if ack.ErrorCode != 0 {
			return &PLCError{Operation: "bsend", Code: ack.ErrorCode}
		}
		seq = ack.Sequence
	}
	return nil
}

// USend sends one to four data blocks to the partner in one unacknowledged frame.
func (p *Partner) USend(rid uint32, items ...[]byte) error {
	size := 0
	for i, x := range items {
		n := len(x)
		if i > 0 {
			n += 4
		}
		size += n + n%2
	}
	if size > p.pdu-28 {
		return invalidArgument("U_send data too long, does not fit into one PDU")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	frame, err := EncodeUsend(UsendFrame{PDURef: p.nextRef(), RID: rid, Items: items})
	if err != nil {
		return err
	}
	return p.failed(p.conn.send(frame))
}

// Receive waits up to timeout (0: the connection's timeout) for the next BSEND block or
// USEND frame, acknowledging every BSEND data unit.
func (p *Partner) Receive(timeout time.Duration) (PartnerReceived, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if timeout > 0 {
		p.conn.timeout = timeout
		defer func() { p.conn.timeout = p.timeout }()
	}
	p.recv.acc, p.recv.fragmented, p.recv.total = nil, false, 0
	for {
		frame, err := p.conn.receive()
		var partial *partialFrameError
		if errors.Is(err, ErrTimeout) && !errors.As(err, &partial) && len(p.recv.acc) == 0 && !p.recv.fragmented {
			return PartnerReceived{}, err // nothing arrived: the connection stays usable
		}
		if err != nil {
			return PartnerReceived{}, p.failed(err)
		}
		seq, ack, done, err := p.recv.step(frame)
		if err != nil {
			return PartnerReceived{}, err
		}
		if ack {
			if err := p.conn.send(EncodePartnerAck(PartnerAck{PDURef: be16val(frame[4:]), Sequence: seq})); err != nil {
				return PartnerReceived{}, p.failed(err)
			}
		}
		if done != nil {
			return *done, nil
		}
	}
}

func (p *Partner) failed(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, ErrConnection) || errors.Is(err, ErrTimeout) {
		_ = p.conn.close()
	}
	return err
}
