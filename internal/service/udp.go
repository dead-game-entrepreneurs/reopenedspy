package service

import (
	"context"
	"errors"
	"net"
	"net/netip"
)

// MaxDatagram bounds a received UDP datagram.
const MaxDatagram = 2048

// Datagram is one received UDP datagram.
type Datagram struct {
	// Conn is the socket it arrived on; replies go out the same socket.
	Conn *net.UDPConn
	From netip.AddrPort
	Data []byte
}

// Reply sends b back to the sender from the receiving socket.
func (d Datagram) Reply(b []byte) error {
	_, err := d.Conn.WriteToUDPAddrPort(b, d.From)
	return err
}

// UDPHandler handles one datagram with Runtime.Mu held. Errors are logged at
// debug and the datagram dropped.
type UDPHandler func(ctx context.Context, d Datagram) error

// ServeUDP reads datagrams until ctx ends, dropping those from addresses
// allowed rejects, and runs handle for each with Runtime.Mu held.
func (rt *Runtime) ServeUDP(ctx context.Context, conn *net.UDPConn, name string, allowed func(netip.Addr) bool,
	handle UDPHandler) error {
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	buf := make([]byte, MaxDatagram)
	for {
		n, from, err := conn.ReadFromUDPAddrPort(buf)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if errors.Is(err, net.ErrClosed) {
				return err
			}
			continue
		}
		from = netip.AddrPortFrom(from.Addr().Unmap(), from.Port())
		if allowed != nil && !allowed(from.Addr()) {
			continue
		}
		data := make([]byte, n)
		copy(data, buf[:n])
		rt.Mu.Lock()
		err = handle(ctx, Datagram{Conn: conn, From: from, Data: data})
		rt.Mu.Unlock()
		if err != nil {
			rt.Log.Debug("datagram dropped", "listener", name, "ip", from.Addr().String(), "port", int(from.Port()),
				"reason", err.Error())
		}
	}
}
