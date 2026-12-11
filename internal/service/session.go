package service

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

// Protocol is one TCP service: its framing and dispatch. Serve calls Open,
// then Read and Handle in turn for each message, then Close.
type Protocol interface {
	// Name is the listener's name in logs ("gp", "sb2", ...).
	Name() string
	// Open runs with Runtime.Mu held when a connection starts; it typically
	// queues the server's greeting or challenge.
	Open(ctx context.Context, s *Session)
	// Read reads one message without Runtime.Mu. It may use only s.Local and
	// the reader; other sessions never touch s.Local.
	Read(s *Session, r *bufio.Reader) (any, error)
	// Handle handles one message with Runtime.Mu held. An error closes the
	// connection and is logged as the reason.
	Handle(ctx context.Context, s *Session, msg any) (Outcome, error)
	// Close runs with Runtime.Mu held once the connection has ended.
	Close(s *Session)
}

// IdleTimeouter is an optional Protocol override of Runtime.Timeout.
type IdleTimeouter interface {
	IdleTimeout() time.Duration
}

// BacklogLimiter is an optional Protocol override of BacklogLimit, for
// services whose single replies are large (server lists).
type BacklogLimiter interface {
	BacklogLimit() int
}

// ErrSkip from Read drops the bytes read and reads the next message.
var ErrSkip = errors.New("service: skip message")

// Session is one TCP connection. Its fields and every service's per-session
// state are guarded by Runtime.Mu, except Local (the connection goroutine's).
type Session struct {
	RT *Runtime
	// ID is a short connection identifier, logged as conn on every line.
	ID string
	// Log carries conn, ip and port, and user once the client identifies
	// itself (Identify). See docs/logging.md.
	Log      *slog.Logger
	Peer     netip.Addr
	PeerAddr netip.AddrPort
	// Local is the local address the client connected to.
	Local netip.AddrPort
	// Listener is the Protocol's name.
	Listener string
	// LocalState is owned by the connection goroutine (Read, and Handle on
	// the same goroutine): stream cipher state and the like.
	LocalState any

	values  map[any]any
	out     *outbox
	conn    net.Conn
	closed  bool
	closing bool
	baseLog *slog.Logger
	opened  time.Time
}

var connections atomic.Uint64

// NextConnID allocates a process-wide connection ID for logs (conn).
func NextConnID() string { return strconv.FormatUint(connections.Add(1), 36) }

// Identify attaches the account or profile name to every later log line.
func (s *Session) Identify(name string) {
	if name != "" {
		s.Log = s.baseLog.With("user", name)
	}
}

// Key identifies one service's per-session state of type T.
type Key[T any] struct{ name string }

// NewKey returns a key; name is for debugging only.
func NewKey[T any](name string) *Key[T] { return &Key[T]{name} }

// State returns the session's value for key, creating a zero value first.
func State[T any](s *Session, key *Key[T]) *T {
	if v, ok := s.values[key]; ok {
		return v.(*T)
	}
	v := new(T)
	s.values[key] = v
	return v
}

// Send queues bytes exactly as given (already framed and encrypted). It
// reports false when the connection is closed or was dropped for not
// reading its replies.
func (s *Session) Send(b []byte) bool {
	if len(b) == 0 {
		return !s.Closed()
	}
	ok, overflow := s.out.push(b)
	if overflow {
		s.Log.Warn("send backlog exceeded; disconnecting", "limit", s.out.limit)
	}
	return ok
}

// Close ends the connection once queued messages are sent; the protocol's
// Close runs as for any other end.
func (s *Session) Close() {
	if s.closing || s.closed {
		return
	}
	s.closing = true
	out, conn := s.out, s.conn
	go func() {
		out.close()
		conn.Close()
	}()
}

// Closed reports a session whose connection has ended or is ending.
func (s *Session) Closed() bool { return s.closed || s.closing }

// Unlocked runs op with Runtime.Mu released.
func (s *Session) Unlocked(ctx context.Context, op func(context.Context) error) error {
	return s.RT.Unlocked(ctx, op)
}

// Storage runs a storage operation unlocked and within the access policy's
// password-check slots.
func (s *Session) Storage(ctx context.Context, op func(context.Context) error) error {
	return s.Unlocked(ctx, func(ctx context.Context) error {
		if s.RT.Access != nil {
			release, err := s.RT.Access.HashSlot(ctx)
			if err != nil {
				return err
			}
			defer release()
		}
		return op(ctx)
	})
}

// AllowAuthentication applies the per-IP authentication rate limit.
func (s *Session) AllowAuthentication() bool {
	return s.RT.Access == nil || s.RT.Access.AllowAuthentication(s.Peer.String())
}

// Admit gates a new connection by source IP and returns its release.
type Admit func(ip string) (release func(), ok bool)

// Serve accepts connections on one listener until ctx ends or Accept fails,
// then closes the listener and its sessions and waits for them.
func (rt *Runtime) Serve(ctx context.Context, listener net.Listener, p Protocol, admit Admit) error {
	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(ctx, func() { listener.Close() })
	var wg sync.WaitGroup
	defer func() {
		stop()
		cancel()
		listener.Close()
		wg.Wait()
	}()
	for {
		conn, err := listener.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				continue
			}
			return err
		}
		release := func() {}
		if admit != nil {
			r, ok := admit(AddrOf(conn.RemoteAddr()).Addr().String())
			if !ok {
				conn.Close()
				continue
			}
			release = r
		}
		wg.Go(func() {
			defer release()
			rt.ServeConn(ctx, conn, p)
		})
	}
}

// AddrOf converts a TCP or UDP address to an unmapped AddrPort.
func AddrOf(addr net.Addr) netip.AddrPort {
	switch a := addr.(type) {
	case *net.TCPAddr:
		ap := a.AddrPort()
		return netip.AddrPortFrom(ap.Addr().Unmap(), ap.Port())
	case *net.UDPAddr:
		ap := a.AddrPort()
		return netip.AddrPortFrom(ap.Addr().Unmap(), ap.Port())
	}
	ap, _ := netip.ParseAddrPort(addr.String())
	return ap
}

// ServeConn handles one connection until it closes.
func (rt *Runtime) ServeConn(ctx context.Context, conn net.Conn, p Protocol) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	limit := BacklogLimit
	if l, ok := p.(BacklogLimiter); ok {
		limit = l.BacklogLimit()
	}
	out := newOutbox(conn, limit)
	go out.run()
	remote := AddrOf(conn.RemoteAddr())
	s := &Session{
		RT: rt, ID: NextConnID(), Peer: remote.Addr(), PeerAddr: remote, Local: AddrOf(conn.LocalAddr()),
		Listener: p.Name(), values: map[any]any{}, out: out, conn: conn, opened: time.Now(),
	}
	s.baseLog = rt.Log.With("conn", s.ID, "ip", s.Peer.String(), "port", int(remote.Port()))
	s.Log = s.baseLog
	timeout := rt.Timeout
	if t, ok := p.(IdleTimeouter); ok {
		timeout = t.IdleTimeout()
	}
	rt.Mu.Lock()
	s.Log.Info("connection opened", "listener", s.Listener, "local_port", int(s.Local.Port()))
	p.Open(ctx, s)
	rt.Mu.Unlock()
	reason := "closed"
	reader := bufio.NewReaderSize(conn, 4096)
	for !s.closedLocked() {
		conn.SetReadDeadline(time.Now().Add(timeout))
		msg, err := p.Read(s, reader)
		if errors.Is(err, ErrSkip) {
			continue
		}
		if err != nil {
			reason = errorKind(err)
			break
		}
		rt.Mu.Lock()
		outcome, err := p.Handle(ctx, s, msg)
		closing := s.closing
		rt.Mu.Unlock()
		if err != nil {
			reason = err.Error()
			s.Log.Info("message rejected", "reason", reason)
			break
		}
		if outcome == Close || closing {
			reason = "server closed"
			break
		}
	}
	rt.Mu.Lock()
	s.Log.Info("connection closed", "reason", reason, "duration_ms", time.Since(s.opened).Milliseconds())
	s.closed = true
	p.Close(s)
	rt.Mu.Unlock()
	out.close()
	conn.Close()
}

func (s *Session) closedLocked() bool {
	s.RT.Mu.Lock()
	defer s.RT.Mu.Unlock()
	return s.closing || s.closed
}

func errorKind(err error) string {
	var ne net.Error
	switch {
	case errors.As(err, &ne) && ne.Timeout():
		return "timeout"
	case errors.Is(err, net.ErrClosed), errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return "closed"
	default:
		return err.Error()
	}
}

// Errorf is fmt.Errorf; handlers return it to close a connection with a reason.
func Errorf(format string, args ...any) error { return fmt.Errorf(format, args...) }
