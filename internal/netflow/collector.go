// SPDX-License-Identifier: AGPL-3.0-or-later

package netflow

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"sort"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rhisijmuiden/unify-syslog-server/internal/enrich"
	"github.com/rhisijmuiden/unify-syslog-server/internal/store"
	"github.com/rhisijmuiden/unify-syslog-server/internal/syslogd"
)

// Stats are the collector counters shown on the status page.
type Stats struct {
	Packets    atomic.Uint64
	Flows      atomic.Uint64
	Inserted   atomic.Uint64
	Errors     atomic.Uint64
	Dropped    atomic.Uint64
	Rejected   atomic.Uint64
	InsertErrs atomic.Uint64
	LastError  atomic.Value // string
}

// Exporter is one device that sends flows.
type Exporter struct {
	IP       string    `json:"ip"`
	Site     string    `json:"site"`
	Version  uint16    `json:"version"`
	LastSeen time.Time `json:"last_seen"`
	Packets  uint64    `json:"packets"`
	Flows    uint64    `json:"flows"`
	Sampling uint32    `json:"sampling"`
}

// Status is what the API reports about the collector.
type Status struct {
	Enabled         bool   `json:"enabled"`
	Listening       bool   `json:"listening"`
	Port            int    `json:"port"`
	Error           string `json:"error,omitempty"`
	Packets         uint64 `json:"packets"`
	Flows           uint64 `json:"flows"`
	Inserted        uint64 `json:"inserted"`
	Errors          uint64 `json:"errors"`
	Dropped         uint64 `json:"dropped"`
	Rejected        uint64 `json:"rejected"`
	InsertErrors    uint64 `json:"insert_errors"`
	Templates       int    `json:"templates"`
	MissingTemplate uint64 `json:"missing_template"`
	// RejectedTemplates counts templates refused because the template
	// table (or one exporter's share of it) was full.
	RejectedTemplates uint64 `json:"rejected_templates"`
	// Allowlist tells whether the source allowlist is on; without it anyone
	// who can reach the port can send flows and templates.
	Allowlist bool       `json:"allowlist"`
	LastError string     `json:"last_error,omitempty"`
	Exporters []Exporter `json:"exporters"`
}

// Collector listens for flow exports when NetFlow is enabled in the
// settings, enriches the flows and writes them to ClickHouse in batches.
type Collector struct {
	Meta    *store.Meta
	Logs    *store.Logs
	Enrich  *enrich.Enricher
	Resolve func(ip string) string // site of a sender
	Filter  *syslogd.Filter
	Log     *slog.Logger
	ReadBuf int
	// Addr overrides the listen address (tests); otherwise ":<port>".
	Addr string

	Stats   Stats
	decoder *Decoder
	reload  chan struct{}
	out     chan store.FlowRow

	mu        sync.Mutex
	listening bool
	port      int
	err       string
	exporters map[string]*Exporter
}

func (c *Collector) init() {
	if c.decoder == nil {
		c.decoder = NewDecoder()
		c.reload = make(chan struct{}, 1)
		c.out = make(chan store.FlowRow, 100000)
		c.exporters = map[string]*Exporter{}
	}
}

// Reload restarts the listener with the current settings.
func (c *Collector) Reload() {
	c.init()
	select {
	case c.reload <- struct{}{}:
	default:
	}
}

func (c *Collector) Run(ctx context.Context) {
	c.init()
	go c.writer(ctx)
	for {
		s := c.Meta.DataSources().NetFlow
		lctx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		if s.Enabled {
			go func() { c.listen(lctx, s.Port); close(done) }()
		} else {
			close(done)
		}
		select {
		case <-ctx.Done():
			cancel()
			<-done
			return
		case <-c.reload:
			cancel()
			<-done
		}
	}
}

func (c *Collector) setState(listening bool, port int, err string) {
	c.mu.Lock()
	c.listening, c.port, c.err = listening, port, err
	c.mu.Unlock()
}

func (c *Collector) listen(ctx context.Context, port int) {
	addr := c.Addr
	if addr == "" {
		addr = ":" + strconv.Itoa(port)
	}
	var pc net.PacketConn
	var err error
	// The port may still be held by the previous listener for a moment.
	for i := 0; i < 10; i++ {
		if pc, err = net.ListenPacket("udp", addr); err == nil {
			break
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(200 * time.Millisecond):
		}
	}
	if err != nil {
		c.Log.Warn("netflow listen", "addr", addr, "err", err)
		c.setState(false, port, err.Error())
		return
	}
	if uc, ok := pc.(*net.UDPConn); ok && c.ReadBuf > 0 {
		syslogd.SetRecvBuffer(uc, c.ReadBuf)
	}
	c.Log.Info("netflow collector listening", "addr", addr)
	c.setState(true, port, "")
	go func() { <-ctx.Done(); pc.Close() }()
	buf := make([]byte, 65535)
	for {
		n, from, err := pc.ReadFrom(buf)
		if err != nil {
			if errors.Is(err, net.ErrClosed) || ctx.Err() != nil {
				c.setState(false, port, "")
				return
			}
			c.Log.Warn("netflow read", "err", err)
			time.Sleep(10 * time.Millisecond)
			continue
		}
		ua, ok := from.(*net.UDPAddr)
		if !ok {
			continue
		}
		ip := ua.AddrPort().Addr().Unmap().String()
		c.Handle(ip, buf[:n], time.Now())
	}
}

// Handle decodes one export packet from ip.
func (c *Collector) Handle(ip string, b []byte, now time.Time) {
	c.init()
	c.Stats.Packets.Add(1)
	if c.Filter != nil && !c.Filter.Allow(ip, "netflow") {
		c.Stats.Rejected.Add(1)
		return
	}
	flows, version, err := c.decoder.Decode(ip, b, now)
	if err != nil {
		c.Stats.Errors.Add(1)
		c.Stats.LastError.Store(fmt.Sprintf("%s: %v", ip, err))
	}
	site := ""
	if c.Resolve != nil {
		site = c.Resolve(ip)
	}
	c.touch(ip, site, version, len(flows), flows)
	for i := range flows {
		c.Stats.Flows.Add(1)
		r := c.row(ip, site, &flows[i])
		select {
		case c.out <- r:
		default:
			c.Stats.Dropped.Add(1)
		}
	}
}

func (c *Collector) touch(ip, site string, version uint16, n int, flows []Flow) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.exporters[ip]
	if e == nil {
		if len(c.exporters) >= 1000 {
			return
		}
		e = &Exporter{IP: ip}
		c.exporters[ip] = e
	}
	e.Site, e.LastSeen = site, time.Now()
	if version != 0 {
		e.Version = version
	}
	e.Packets++
	e.Flows += uint64(n)
	if len(flows) > 0 {
		e.Sampling = flows[0].Sampling
	}
}

var cgnat = netip.MustParsePrefix("100.64.0.0/10")

func isLocal(a netip.Addr) bool {
	return a.IsPrivate() || a.IsLoopback() || a.IsLinkLocalUnicast() || cgnat.Contains(a)
}

func protoName(p uint8) string {
	switch p {
	case 1:
		return "icmp"
	case 6:
		return "tcp"
	case 17:
		return "udp"
	case 47:
		return "gre"
	case 50:
		return "esp"
	case 58:
		return "icmpv6"
	case 132:
		return "sctp"
	}
	return strconv.Itoa(int(p))
}

func mac(m [6]byte) string {
	if m == ([6]byte{}) {
		return ""
	}
	return net.HardwareAddr(m[:]).String()
}

// row turns a flow into a stored row: which side is the local client,
// which the remote end, and their names and locations.
func (c *Collector) row(exporter, site string, f *Flow) store.FlowRow {
	r := store.FlowRow{TS: f.End.UTC(), Start: f.Start.UTC(), Exporter: exporter, Site: site,
		SrcIP: f.SrcIP.String(), DstIP: f.DstIP.String(), SrcPort: f.SrcPort, DstPort: f.DstPort,
		Proto: protoName(f.Proto), TCPFlags: f.TCPFlags, Bytes: f.Bytes, Packets: f.Packets, Sampling: f.Sampling,
		InIf: f.InIf, OutIf: f.OutIf, VLAN: f.VLAN}
	srcL, dstL := isLocal(f.SrcIP), isLocal(f.DstIP)
	client, remote, cmac := f.SrcIP, f.DstIP, f.SrcMAC
	r.RemotePort = f.DstPort
	switch {
	case srcL && !dstL:
		r.Direction = "out"
	case !srcL && dstL:
		r.Direction = "in"
		client, remote, cmac = f.DstIP, f.SrcIP, f.DstMAC
		r.RemotePort = f.SrcPort
	case srcL && dstL:
		r.Direction = "internal"
	default:
		r.Direction = "external"
	}
	r.ClientIP, r.RemoteIP = client.String(), remote.String()
	r.ClientMAC = mac(cmac)
	if f.NATSrc.IsValid() && r.Direction == "out" {
		r.NATIP = f.NATSrc.String()
	} else if f.NATDst.IsValid() && r.Direction == "in" {
		r.NATIP = f.NATDst.String()
	}
	if c.Enrich != nil {
		if r.ClientMAC != "" {
			r.ClientName = c.Enrich.ClientName(r.ClientMAC)
		}
		if r.ClientName == "" {
			m, n := c.Enrich.ClientByIP(site, r.ClientIP)
			r.ClientName = n
			if r.ClientMAC == "" {
				r.ClientMAC = m
			}
		}
		if !isLocal(remote) {
			r.RemoteCountry, r.RemoteASN, r.RemoteOrg = c.Enrich.GeoIP(remote)
		}
	}
	return r
}

func (c *Collector) writer(ctx context.Context) {
	const max = 20000
	batch := make([]store.FlowRow, 0, max)
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	flush := func() {
		if len(batch) == 0 {
			return
		}
		ictx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		err := c.Logs.InsertFlows(ictx, batch)
		cancel()
		if err != nil {
			c.Stats.InsertErrs.Add(1)
			c.Stats.LastError.Store("insert: " + err.Error())
			c.Log.Warn("insert flows", "rows", len(batch), "err", err)
		} else {
			c.Stats.Inserted.Add(uint64(len(batch)))
		}
		batch = batch[:0]
	}
	for {
		select {
		case <-ctx.Done():
			// Drain what is queued, then write it.
			for {
				select {
				case r := <-c.out:
					batch = append(batch, r)
					if len(batch) >= max {
						flush()
					}
					continue
				default:
				}
				break
			}
			flush()
			return
		case r := <-c.out:
			batch = append(batch, r)
			if len(batch) >= max {
				flush()
			}
		case <-t.C:
			flush()
		}
	}
}

// Status reports the collector state and the known exporters.
func (c *Collector) Status() Status {
	c.init()
	s := c.Meta.DataSources().NetFlow
	c.mu.Lock()
	st := Status{Enabled: s.Enabled, Listening: c.listening, Port: s.Port, Error: c.err, Exporters: []Exporter{}}
	for _, e := range c.exporters {
		st.Exporters = append(st.Exporters, *e)
	}
	c.mu.Unlock()
	sort.Slice(st.Exporters, func(i, j int) bool { return st.Exporters[i].IP < st.Exporters[j].IP })
	st.Packets, st.Flows, st.Inserted = c.Stats.Packets.Load(), c.Stats.Flows.Load(), c.Stats.Inserted.Load()
	st.Errors, st.Dropped, st.Rejected, st.InsertErrors = c.Stats.Errors.Load(), c.Stats.Dropped.Load(), c.Stats.Rejected.Load(), c.Stats.InsertErrs.Load()
	st.Templates = c.decoder.Templates()
	c.decoder.mu.Lock()
	st.MissingTemplate = c.decoder.MissingTemplate
	st.RejectedTemplates = c.decoder.RejectedTemplates
	c.decoder.mu.Unlock()
	st.Allowlist = c.Filter.Enabled()
	if v, ok := c.Stats.LastError.Load().(string); ok {
		st.LastError = v
	}
	return st
}
