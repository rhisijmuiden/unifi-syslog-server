// SPDX-License-Identifier: AGPL-3.0-or-later

// Package syslogd receives syslog over UDP and TCP (RFC 6587 octet counting
// and newline framing).
package syslogd

import (
	"bufio"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"strconv"
	"sync/atomic"
	"time"

	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"
)

type Message struct {
	Data     []byte
	SourceIP string
	Received time.Time
	// Probe and Site are set for messages relayed by a remote probe.
	Probe string
	Site  string
	// Origin is OriginWebhook for messages the server built from an
	// authenticated webhook call; empty for syslog received on the wire.
	Origin string
}

// OriginWebhook marks a Message that came from the UniFi webhook endpoint.
const OriginWebhook = "webhook"

type Stats struct {
	UDPPackets atomic.Uint64
	TCPMsgs    atomic.Uint64
	TCPConns   atomic.Int64
	Dropped    atomic.Uint64
	// UDPBufRequested is the receive buffer the server asked for and
	// UDPBufEffective what the kernel granted (0 when unknown).
	UDPBufRequested atomic.Int64
	UDPBufEffective atomic.Int64
	// UDPBufForced is set when SO_RCVBUFFORCE bypassed net.core.rmem_max.
	UDPBufForced atomic.Bool
}

type Server struct {
	UDPAddr string
	TCPAddr string
	ReadBuf int
	Out     chan<- Message
	Stats   *Stats
	Log     *slog.Logger
	// Filter is the optional source allowlist.
	Filter *Filter
}

const maxMsg = 64 * 1024

// batchSize is how many datagrams one recvmmsg call can return.
const batchSize = 32

func (s *Server) Run(ctx context.Context) error {
	errc := make(chan error, 2)
	if s.UDPAddr != "" {
		pc, err := net.ListenPacket("udp", s.UDPAddr)
		if err != nil {
			return err
		}
		uc := pc.(*net.UDPConn)
		if s.ReadBuf > 0 {
			eff, forced := setRecvBuffer(uc, s.ReadBuf)
			s.Stats.UDPBufRequested.Store(int64(s.ReadBuf))
			s.Stats.UDPBufEffective.Store(int64(eff))
			s.Stats.UDPBufForced.Store(forced)
			if eff > 0 && eff < s.ReadBuf {
				s.Log.Warn("UDP receive buffer is smaller than configured; raise net.core.rmem_max on the host (the Proxmox host for an LXC container)",
					"requested", s.ReadBuf, "effective", eff, "rmem_max", RmemMax())
			}
		}
		s.Log.Info("syslog UDP listening", "addr", s.UDPAddr, "receive_buffer", s.Stats.UDPBufEffective.Load())
		go func() { <-ctx.Done(); pc.Close() }()
		go func() { errc <- s.serveUDP(uc) }()
	}
	if s.TCPAddr != "" {
		ln, err := net.Listen("tcp", s.TCPAddr)
		if err != nil {
			return err
		}
		s.Log.Info("syslog TCP listening", "addr", s.TCPAddr)
		go func() { <-ctx.Done(); ln.Close() }()
		go func() { errc <- s.serveTCP(ctx, ln) }()
	}
	select {
	case <-ctx.Done():
		return nil
	case err := <-errc:
		if ctx.Err() != nil {
			return nil
		}
		return err
	}
}

func (s *Server) emit(data []byte, ip string) {
	s.emitAt(data, ip, time.Now())
}

func (s *Server) emitAt(data []byte, ip string, now time.Time) {
	msg := Message{Data: data, SourceIP: ip, Received: now}
	select {
	case s.Out <- msg:
	default:
		s.Stats.Dropped.Add(1)
	}
}

// serveUDP drains the socket in batches (recvmmsg on Linux) so a burst
// costs one system call per batch instead of one per packet.
func (s *Server) serveUDP(uc *net.UDPConn) error {
	var br interface {
		ReadBatch([]ipv4.Message, int) (int, error)
	}
	if a, ok := uc.LocalAddr().(*net.UDPAddr); ok && a.IP.To4() != nil {
		br = ipv4.NewPacketConn(uc)
	} else {
		br = ipv6.NewPacketConn(uc)
	}
	ms := make([]ipv4.Message, batchSize)
	for i := range ms {
		ms[i].Buffers = [][]byte{make([]byte, maxMsg)}
	}
	var ips ipCache
	for {
		n, err := br.ReadBatch(ms, 0)
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return nil
			}
			s.Log.Warn("udp read", "err", err)
			time.Sleep(10 * time.Millisecond)
			continue
		}
		s.Stats.UDPPackets.Add(uint64(n))
		// One receive time per batch: the datagrams arrived together.
		now := time.Now()
		for i := range ms[:n] {
			m := &ms[i]
			if m.Addr == nil {
				continue
			}
			ip := ips.lookup(m.Addr)
			if !s.Filter.Allow(ip, "udp") {
				continue
			}
			data := make([]byte, m.N)
			copy(data, m.Buffers[0][:m.N])
			s.emitAt(data, ip, now)
		}
	}
}

// maxTCPConns caps concurrent syslog TCP connections, so a single host
// cannot exhaust memory or file descriptors by opening connections.
const maxTCPConns = 2048

func (s *Server) serveTCP(ctx context.Context, ln net.Listener) error {
	sem := make(chan struct{}, maxTCPConns)
	for {
		c, err := ln.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return nil
			}
			s.Log.Warn("tcp accept", "err", err)
			time.Sleep(100 * time.Millisecond)
			continue
		}
		if !s.Filter.Allow(addrIP(c.RemoteAddr()), "tcp") {
			c.Close()
			continue
		}
		select {
		case sem <- struct{}{}:
		default:
			s.Log.Warn("tcp connection limit reached, refusing", "peer", addrIP(c.RemoteAddr()), "limit", maxTCPConns)
			c.Close()
			continue
		}
		go func() {
			defer func() { <-sem }()
			s.handleTCP(ctx, c)
		}()
	}
}

func (s *Server) handleTCP(ctx context.Context, c net.Conn) {
	s.Stats.TCPConns.Add(1)
	defer s.Stats.TCPConns.Add(-1)
	defer c.Close()
	ip := addrIP(c.RemoteAddr())
	r := bufio.NewReaderSize(c, 64*1024)
	for ctx.Err() == nil {
		c.SetReadDeadline(time.Now().Add(15 * time.Minute))
		msg, err := readFrame(r)
		if len(msg) > 0 {
			s.Stats.TCPMsgs.Add(1)
			s.emit(msg, ip)
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				s.Log.Debug("tcp read", "peer", ip, "err", err)
			}
			return
		}
	}
}

// readFrame reads one message using octet counting ("123 <PRI>...") when
// the frame starts with a digit, else LF-terminated framing. A frame keeps
// at most maxMsg bytes: the rest of an oversized line is read and dropped,
// so a sender that never sends a delimiter cannot grow memory unbounded.
func readFrame(r *bufio.Reader) ([]byte, error) {
	b, err := r.Peek(1)
	if err != nil {
		return nil, err
	}
	if b[0] >= '1' && b[0] <= '9' {
		lenB, err := readUntil(r, ' ', maxMsg)
		if err != nil {
			return nil, err
		}
		n, err := strconv.Atoi(string(lenB[:len(lenB)-1]))
		if err != nil || n <= 0 || n > maxMsg {
			// Not octet counted after all: treat the digits as message start.
			rest, err2 := readUntil(r, '\n', maxMsg-min(len(lenB), maxMsg))
			return append(lenB, rest...), err2
		}
		buf := make([]byte, n)
		_, err = io.ReadFull(r, buf)
		return buf, err
	}
	return readUntil(r, '\n', maxMsg)
}

// readUntil reads through delim like ReadBytes, but keeps at most limit
// bytes; the remainder up to and including delim is discarded.
func readUntil(r *bufio.Reader, delim byte, limit int) ([]byte, error) {
	var out []byte
	for {
		chunk, err := r.ReadSlice(delim)
		if room := limit - len(out); room > 0 {
			if out == nil && err != bufio.ErrBufferFull && len(chunk) <= room {
				// The usual case: the whole frame was in the buffer.
				return append([]byte(nil), chunk...), err
			}
			out = append(out, chunk[:min(len(chunk), room)]...)
		}
		if err != bufio.ErrBufferFull {
			return out, err
		}
	}
}

// ipCache remembers the text form of sender addresses, so the UDP reader
// does not format the same few gateway addresses for every datagram. It is
// used by one goroutine only and starts over once it holds maxCachedIPs.
type ipCache struct {
	m map[ipKey]string
}

// ipKey keeps 4- and 16-byte forms apart; both format the same way.
type ipKey struct {
	a  netip.Addr
	v4 bool
}

const maxCachedIPs = 4096

func (c *ipCache) lookup(a net.Addr) string {
	u, ok := a.(*net.UDPAddr)
	if !ok {
		return addrIP(a)
	}
	ip, ok := netip.AddrFromSlice(u.IP)
	if !ok {
		return addrIP(a)
	}
	k := ipKey{ip, len(u.IP) == net.IPv4len}
	if s, ok := c.m[k]; ok {
		return s
	}
	if c.m == nil || len(c.m) >= maxCachedIPs {
		c.m = make(map[ipKey]string, 64)
	}
	s := u.IP.String()
	c.m[k] = s
	return s
}

func addrIP(a net.Addr) string {
	switch v := a.(type) {
	case *net.UDPAddr:
		return v.IP.String()
	case *net.TCPAddr:
		return v.IP.String()
	}
	h, _, _ := net.SplitHostPort(a.String())
	return h
}

// SetRecvBuffer asks for a UDP receive buffer of want bytes and returns the
// size granted; see setRecvBuffer.
func SetRecvBuffer(uc *net.UDPConn, want int) (effective int, forced bool) {
	return setRecvBuffer(uc, want)
}
