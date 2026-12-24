package server

import (
	"errors"
	"io"
	"log/slog"
	"net"
	"sync"
	"time"
)

// CPU states as SZL 0x0424 reports them.
const (
	CPURun  byte = 8
	CPUStop byte = 4
)

// Server is an S7 server emulator on TCP. Register memory areas, then Start it.
// Every client shares the areas and the CPU state; uploads and downloads are per client.
type Server struct {
	startMu  sync.Mutex // Start and Stop take turns; taken before mu
	mu       sync.Mutex
	mem      memory
	cpu      byte
	ln       net.Listener
	conns    map[net.Conn]struct{}
	wg       sync.WaitGroup
	closing  bool
	locked   map[areaKey]bool
	areaFree *sync.Cond // on mu: an area was unlocked, or the server is stopping

	eventMu    sync.Mutex // the queue, the masks and the callbacks
	queue      []Event
	eventMask  uint32
	logMask    uint32
	onEvent    func(Event)
	onRead     func(Event)
	callbackMu sync.Mutex // one event callback at a time; taken before eventMu
	rwMu       sync.Mutex // one rw callback at a time; taken before mu
	onRW       RWAreaCallback

	maxClients int

	// Now gives the clock the server reports; time.Now by default.
	Now func() time.Time
	// Timeout closes a connection that sends nothing for this long (0: never).
	Timeout time.Duration
	// Logger receives connection errors; nil discards them.
	Logger *slog.Logger
}

// New makes a server in RUN with no areas.
func New() *Server {
	s := &Server{cpu: CPURun, conns: map[net.Conn]struct{}{}, locked: map[areaKey]bool{},
		maxClients: DefaultMaxClients, eventMask: 0xFFFFFFFF, logMask: 0xFFFFFFFF}
	s.areaFree = sync.NewCond(&s.mu)
	return s
}

// RegisterArea registers a memory area: code is AreaDB, AreaMK, AreaPE, AreaPA, AreaCT or
// AreaTM, index the DB number (0 for the other areas). The server keeps its own copy.
func (s *Server) RegisterArea(code byte, index int, data []byte) {
	s.register(code, index, data, false)
}

// RegisterReadOnlyArea registers an area that clients cannot write.
func (s *Server) RegisterReadOnlyArea(code byte, index int, data []byte) {
	s.register(code, index, data, true)
}

func (s *Server) register(code byte, index int, data []byte, ro bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.mem = append(s.mem, &Area{Code: code, Index: index, Data: append([]byte{}, data...), ReadOnly: ro})
}

// UnregisterArea removes every area with this code and index.
func (s *Server) UnregisterArea(code byte, index int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	kept := s.mem[:0]
	for _, a := range s.mem {
		if a.Code != code || a.Index != index {
			kept = append(kept, a)
		}
	}
	s.mem = kept
}

// Area returns a copy of an area's bytes, or false if it is not registered.
func (s *Server) Area(code byte, index int) ([]byte, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.mem.lookup(code, index)
	if a == nil {
		return nil, false
	}
	return append([]byte{}, a.Data...), true
}

// SetArea writes data into a registered area from start, as the PLC program would.
func (s *Server) SetArea(code byte, index, start int, data []byte) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.mem.lookup(code, index)
	if a == nil || start < 0 || start+len(data) > len(a.Data) {
		return false
	}
	s.mem.update(code, index, func(d []byte) []byte { return replaceAt(d, start, data) })
	return true
}

// SetMaxClients sets the most clients served at once (DefaultMaxClients at first); one
// more is refused with an EvcClientNoRoom event. n must be at least 1.
func (s *Server) SetMaxClients(n int) error {
	if n < 1 {
		return errors.New("server: max clients must be at least 1")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.maxClients = n
	return nil
}

// CPUState is CPURun or CPUStop.
func (s *Server) CPUState() byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cpu
}

// SetCPUState sets the CPU state clients read.
func (s *Server) SetCPUState(state byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cpu = state
}

// Start listens on address ("127.0.0.1:0" for a free port, ":102" as a PLC) and serves
// clients until Stop. It returns the address it listens on. A server that is already started
// is refused with ErrStarted.
func (s *Server) Start(address string) (net.Addr, error) {
	s.startMu.Lock()
	defer s.startMu.Unlock()
	s.mu.Lock()
	started := s.ln != nil
	s.mu.Unlock()
	if started {
		return nil, ErrStarted
	}
	ln, err := net.Listen("tcp", address)
	if err != nil {
		s.emitCode(EvcListenerCannotStart, 0)
		return nil, err
	}
	s.mu.Lock()
	s.ln, s.closing = ln, false
	s.mu.Unlock()
	s.wg.Add(1)
	go s.accept(ln)
	s.emitCode(EvcServerStarted, 0)
	return ln.Addr(), nil
}

// ErrStarted is returned by Start for a server that is already started.
var ErrStarted = errors.New("server: already started")

// Stop closes the listener and every connection and waits for them to end.
func (s *Server) Stop() error {
	s.startMu.Lock()
	defer s.startMu.Unlock()
	s.mu.Lock()
	s.closing = true
	ln := s.ln
	s.ln = nil
	s.areaFree.Broadcast() // a client waiting for a locked area gives up
	for c := range s.conns {
		_ = c.Close()
	}
	s.mu.Unlock()
	var err error
	if ln != nil {
		err = ln.Close()
	}
	s.wg.Wait()
	if ln != nil {
		s.emitCode(EvcServerStopped, 0)
	}
	return err
}

func (s *Server) accept(ln net.Listener) {
	defer s.wg.Done()
	for {
		conn, err := ln.Accept()
		if err != nil {
			s.mu.Lock()
			closing := s.closing
			s.mu.Unlock()
			if closing || errors.Is(err, net.ErrClosed) {
				return
			}
			// out of file descriptors, or a client that has gone already: keep serving
			if s.Logger != nil {
				s.Logger.Warn("S7 server accept failed", "error", err)
			}
			time.Sleep(10 * time.Millisecond)
			continue
		}
		sender := senderOf(conn.RemoteAddr())
		s.mu.Lock()
		if s.closing {
			s.mu.Unlock()
			_ = conn.Close()
			return
		}
		if len(s.conns) >= s.maxClients {
			s.mu.Unlock()
			s.emitCode(EvcClientNoRoom, sender)
			_ = conn.Close()
			continue
		}
		s.conns[conn] = struct{}{}
		s.mu.Unlock()
		s.emitCode(EvcClientAdded, sender)
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.handleClient(conn, sender)
			s.mu.Lock()
			delete(s.conns, conn)
			s.mu.Unlock()
			_ = conn.Close()
			s.emitCode(EvcClientDisconnected, sender)
		}()
	}
}

type connStream struct {
	conn    net.Conn
	timeout time.Duration
	err     error
}

func (c *connStream) next(n int) ([]byte, bool) {
	if c.timeout > 0 {
		_ = c.conn.SetReadDeadline(time.Now().Add(c.timeout))
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(c.conn, b); err != nil {
		c.err = err
		return nil, false
	}
	return b, true
}

func (s *Server) clock() Clock {
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	t := now()
	return Clock{t.Year(), int(t.Month()), t.Day(), t.Hour(), t.Minute(), t.Second(), t.Nanosecond() / 1e6, int(t.Weekday()) + 1}
}

func (s *Server) handleClient(conn net.Conn, sender uint32) {
	src := &connStream{conn: conn, timeout: s.Timeout}
	payload, ok := readTPKT(src, false)
	if !ok {
		return
	}
	c, ok := parseCR(payload)
	if !ok {
		return
	}
	cc, ok := c.ccBytes()
	if !ok {
		return
	}
	if _, err := conn.Write(cc); err != nil {
		return
	}
	ses := &session{}
	for {
		pdu, dc, ok := c.receivePDU(src)
		if !ok {
			if dc != nil {
				_, _ = conn.Write(dc)
			}
			if src.err != nil && !errors.Is(src.err, io.EOF) && !errors.Is(src.err, net.ErrClosed) {
				if s.Logger != nil {
					s.Logger.Debug("S7 client connection ended", "remote", conn.RemoteAddr(), "error", src.err)
				}
				s.emitCode(EvcClientException, sender)
			}
			return
		}
		now := s.clock()
		var pending []Event
		s.mu.Lock()
		frames := serve(now, state{cpu: &s.cpu, mem: s.mem, ses: ses, hooks: s.clientHooks(sender, &pending)}, pdu)
		s.mu.Unlock()
		// the events first, as python-snap7 sends them: a client that has its reply finds them delivered
		for _, e := range pending {
			s.emit(e)
		}
		for _, f := range frames {
			b, ok := sendFrame(f)
			if !ok {
				return
			}
			if _, err := conn.Write(b); err != nil {
				return
			}
		}
	}
}
