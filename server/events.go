package server

import (
	"errors"
	"fmt"
	"net"
	"time"
)

// Event codes, as python-snap7's server reports them (native Snap7's evc* values).
const (
	EvcServerStarted       uint32 = 0x00000001
	EvcServerStopped       uint32 = 0x00000002
	EvcListenerCannotStart uint32 = 0x00000004
	EvcClientAdded         uint32 = 0x00000008
	EvcClientNoRoom        uint32 = 0x00000020
	EvcClientException     uint32 = 0x00000040
	EvcClientDisconnected  uint32 = 0x00000080
	EvcDataRead            uint32 = 0x00020000
	EvcDataWrite           uint32 = 0x00040000
)

// python-snap7's SrvArea codes, which data events carry in Param1. They differ from the
// wire area codes (AreaDB and the others).
const (
	SrvAreaPE uint16 = 0
	SrvAreaPA uint16 = 1
	SrvAreaMK uint16 = 2
	SrvAreaCT uint16 = 3
	SrvAreaTM uint16 = 4
	SrvAreaDB uint16 = 5
)

// Mask kinds (Srv_GetMask, Srv_SetMask): the event mask filters the events callback, the
// log mask the event queue. An event passes when its code and the mask share a bit.
const (
	MaskEvent = 0
	MaskLog   = 1
)

// DefaultMaxClients is the client limit a new server starts with, python-snap7's default.
const DefaultMaxClients = 64

const eventQueueCapacity = 1024

// Event is one server event (Snap7's TSrvEvent). Sender is the client's IPv4 address as a
// number (0 for the server's own events). A data event (EvcDataRead, EvcDataWrite: an item
// a client read or wrote successfully) has Param1 the SrvArea code, Param2 the DB number,
// Param3 the first byte and Param4 the size in bytes.
type Event struct {
	Time    time.Time
	Sender  uint32
	Code    uint32
	RetCode uint16
	Param1  uint16
	Param2  uint16
	Param3  uint16
	Param4  uint16
}

var eventTexts = map[uint32]string{
	EvcServerStarted:       "Server started",
	EvcServerStopped:       "Server stopped",
	EvcListenerCannotStart: "Listener cannot start",
	EvcClientAdded:         "Client connected",
	EvcClientNoRoom:        "Client rejected: no room",
	EvcClientException:     "Client exception",
	EvcClientDisconnected:  "Client disconnected",
	EvcDataRead:            "Read operation completed",
	EvcDataWrite:           "Write operation completed",
}

// Text is python-snap7's text for the event (Srv_EventText).
func (e Event) Text() string {
	if t, ok := eventTexts[e.Code]; ok {
		return t
	}
	return fmt.Sprintf("Event code: 0x%06x", e.Code)
}

func srvArea(code byte) uint16 {
	switch code {
	case AreaPE:
		return SrvAreaPE
	case AreaPA:
		return SrvAreaPA
	case AreaMK:
		return SrvAreaMK
	case AreaCT:
		return SrvAreaCT
	case AreaTM:
		return SrvAreaTM
	}
	return SrvAreaDB
}

func dataEvent(sender uint32, a Access) Event {
	code := EvcDataRead
	if a.Write {
		code = EvcDataWrite
	}
	return Event{Time: time.Now(), Sender: sender, Code: code, Param1: srvArea(a.Area), Param2: uint16(a.Index),
		Param3: uint16(a.Start), Param4: uint16(a.Size)}
}

func senderOf(addr net.Addr) uint32 {
	tcp, ok := addr.(*net.TCPAddr)
	if !ok {
		return 0
	}
	ip := tcp.IP.To4()
	if ip == nil {
		return 0
	}
	return uint32(ip[0])<<24 | uint32(ip[1])<<16 | uint32(ip[2])<<8 | uint32(ip[3])
}

// emit queues an event and calls the callbacks, one event at a time. Call it without s.mu.
func (s *Server) emit(e Event) {
	s.callbackMu.Lock()
	defer s.callbackMu.Unlock()
	s.eventMu.Lock()
	if e.Code&s.logMask != 0 {
		if len(s.queue) == eventQueueCapacity {
			s.queue = s.queue[1:]
		}
		s.queue = append(s.queue, e)
	}
	var onEvent, onRead func(Event)
	if e.Code&s.eventMask != 0 {
		onEvent = s.onEvent
	}
	if e.Code == EvcDataRead {
		onRead = s.onRead
	}
	s.eventMu.Unlock()
	if onRead != nil {
		onRead(e)
	}
	if onEvent != nil {
		onEvent(e)
	}
}

func (s *Server) emitCode(code, sender uint32) {
	s.emit(Event{Time: time.Now(), Sender: sender, Code: code})
}

// SetEventsCallback sets the function every event that passes the event mask is given to
// (Srv_SetEventsCallback); nil clears it. It runs on a server goroutine, one event at a
// time, and may call the server's other methods but not set a callback. Once this returns,
// the callback it replaced is not running.
func (s *Server) SetEventsCallback(callback func(Event)) {
	s.callbackMu.Lock()
	defer s.callbackMu.Unlock()
	s.eventMu.Lock()
	defer s.eventMu.Unlock()
	s.onEvent = callback
}

// SetReadEventsCallback sets the function every data read event is given to, whatever the
// masks (Srv_SetReadEventsCallback); nil clears it.
func (s *Server) SetReadEventsCallback(callback func(Event)) {
	s.callbackMu.Lock()
	defer s.callbackMu.Unlock()
	s.eventMu.Lock()
	defer s.eventMu.Unlock()
	s.onRead = callback
}

// PickEvent takes the oldest event of the queue (Srv_PickEvent). The queue keeps the last
// 1024 events that passed the log mask.
func (s *Server) PickEvent() (Event, bool) {
	s.eventMu.Lock()
	defer s.eventMu.Unlock()
	if len(s.queue) == 0 {
		return Event{}, false
	}
	e := s.queue[0]
	s.queue = s.queue[1:]
	return e, true
}

// ClearEvents empties the event queue (Srv_ClearEvents).
func (s *Server) ClearEvents() {
	s.eventMu.Lock()
	defer s.eventMu.Unlock()
	s.queue = nil
}

// Mask is the event mask (MaskEvent) or the log mask (MaskLog); both start as 0xFFFFFFFF.
func (s *Server) Mask(kind int) (uint32, error) {
	s.eventMu.Lock()
	defer s.eventMu.Unlock()
	switch kind {
	case MaskEvent:
		return s.eventMask, nil
	case MaskLog:
		return s.logMask, nil
	}
	return 0, fmt.Errorf("server: invalid mask kind %d", kind)
}

// SetMask sets the event mask (MaskEvent) or the log mask (MaskLog).
func (s *Server) SetMask(kind int, mask uint32) error {
	s.eventMu.Lock()
	defer s.eventMu.Unlock()
	switch kind {
	case MaskEvent:
		s.eventMask = mask
	case MaskLog:
		s.logMask = mask
	default:
		return fmt.Errorf("server: invalid mask kind %d", kind)
	}
	return nil
}

type areaKey struct {
	code  byte
	index int
}

// ErrAreaNotRegistered is returned for an area lock on an area that is not registered.
var ErrAreaNotRegistered = errors.New("server: area not registered")

// ErrAreaNotLocked is returned by UnlockArea for an area that is not locked.
var ErrAreaNotLocked = errors.New("server: area not locked")

// LockArea holds off client reads and writes of a registered area until UnlockArea
// (Srv_LockArea), for example to change several values with SetArea at once. It waits
// while another goroutine holds the area.
func (s *Server) LockArea(code byte, index int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := areaKey{code, index}
	for s.locked[k] {
		s.areaFree.Wait()
	}
	if s.mem.lookup(code, index) == nil {
		return ErrAreaNotRegistered
	}
	s.locked[k] = true
	return nil
}

// UnlockArea releases an area LockArea locked (Srv_UnlockArea).
func (s *Server) UnlockArea(code byte, index int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := areaKey{code, index}
	if !s.locked[k] {
		return ErrAreaNotLocked
	}
	delete(s.locked, k)
	s.areaFree.Broadcast()
	return nil
}

// RWAreaCallback serves a client's read or write item instead of the registered areas: a
// read fills data (for a BIT item, the whole byte at a.Start; the server takes the bit), a
// write gets the bytes written (for a BIT item, one byte holding 0 or 1). It returns true
// when it served the item, false to answer "object does not exist".
type RWAreaCallback func(sender uint32, a Access, data []byte) bool

// SetRWAreaCallback serves every read and write item with callback instead of the
// registered areas (Srv_SetRWAreaCallback); nil goes back to the areas. The callback runs
// on a server goroutine, one call at a time, and may call the server's other methods but
// not SetRWAreaCallback.
func (s *Server) SetRWAreaCallback(callback RWAreaCallback) {
	s.rwMu.Lock()
	defer s.rwMu.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onRW = callback
}

// clientHooks are the job hooks for one client's PDU; the server holds s.mu while it runs
// them, and pending collects its data events.
func (s *Server) clientHooks(sender uint32, pending *[]Event) *hooks {
	h := &hooks{
		before: func(code byte, index int) {
			for s.locked[areaKey{code, index}] && !s.closing {
				s.areaFree.Wait()
			}
		},
		memory: func() memory {
			if s.closing {
				return nil // a request that was waiting for a locked area must not touch it
			}
			return s.mem
		},
		after: func(a Access) {
			if a.Result == 0xFF {
				*pending = append(*pending, dataEvent(sender, a))
			}
		},
	}
	if s.onRW != nil {
		h.rw = func(a Access, data []byte) bool {
			// without s.mu, so that the callback may use the server (lock order: rwMu, then mu)
			s.mu.Unlock()
			defer s.mu.Lock()
			s.rwMu.Lock()
			defer s.rwMu.Unlock()
			return s.onRW != nil && s.onRW(sender, a, data)
		}
	}
	return h
}
