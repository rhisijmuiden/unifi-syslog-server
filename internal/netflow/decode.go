// SPDX-License-Identifier: AGPL-3.0-or-later

// Package netflow receives NetFlow v5, v9 and IPFIX (v10) flow records,
// such as those UniFi gateways export under Settings > CyberSecure >
// Traffic Logging, and stores them in ClickHouse.
package netflow

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
	"sync"
	"time"
)

// Flow is one decoded flow record. Bytes and Packets are already scaled by
// the sampling rate, so they estimate the real traffic.
type Flow struct {
	Start, End       time.Time
	SrcIP, DstIP     netip.Addr
	SrcPort, DstPort uint16
	Proto            uint8
	TCPFlags         uint8
	Bytes, Packets   uint64
	InIf, OutIf      uint32
	SrcMAC, DstMAC   [6]byte
	VLAN             uint16
	NATSrc, NATDst   netip.Addr
	NATSrcPort       uint16
	NATDstPort       uint16
	Sampling         uint32
	Version          uint16
}

// Limits against garbage or hostile packets: the collector listens on UDP,
// so anyone who can reach the port can send templates.
const (
	maxTemplates            = 4096 // per decoder, over all exporters
	maxTemplatesPerExporter = 256  // one noisy or hostile exporter cannot crowd out the rest
	maxTemplateFields       = 128
	maxRecordsPerSet        = 4096
	// MaxFlowsPerPacket caps how many flow rows one datagram can produce.
	// A 64 KiB packet with tiny records could otherwise expand into
	// thousands of rows.
	MaxFlowsPerPacket = 1024
)

var (
	ErrShort   = errors.New("packet too short")
	ErrVersion = errors.New("unsupported NetFlow version")
)

type tmplKey struct {
	exporter string
	version  uint16
	domain   uint32
	id       uint16
}

type field struct {
	id         uint16
	length     uint16 // 0xffff: variable length (IPFIX)
	enterprise bool
}

type template struct {
	fields  []field
	options bool
	minLen  int
	seen    time.Time
}

// Decoder keeps the templates and sampling rates of every exporter. It is
// safe for concurrent use.
type Decoder struct {
	mu        sync.Mutex
	templates map[tmplKey]*template
	sampling  map[tmplKey]uint32 // id 0: per exporter and observation domain
	// boot is the system init time an IPFIX exporter reported in options
	// data (IE 160), per exporter and domain.
	boot map[tmplKey]time.Time
	// perExporter counts the templates of each exporter.
	perExporter map[string]int
	// RejectedTemplates counts templates refused because a table was full.
	RejectedTemplates uint64
	// MissingTemplate counts data sets that arrived before their template.
	MissingTemplate uint64
}

func NewDecoder() *Decoder {
	return &Decoder{templates: map[tmplKey]*template{}, sampling: map[tmplKey]uint32{}, boot: map[tmplKey]time.Time{}, perExporter: map[string]int{}}
}

// Templates returns how many templates are known.
func (d *Decoder) Templates() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.templates)
}

// Decode decodes one export packet from exporter (its IP address).
func (d *Decoder) Decode(exporter string, b []byte, received time.Time) ([]Flow, uint16, error) {
	if len(b) < 4 {
		return nil, 0, ErrShort
	}
	v := binary.BigEndian.Uint16(b)
	var fl []Flow
	var err error
	switch v {
	case 5:
		fl, err = decodeV5(b)
	case 9:
		fl, err = d.decodeV9(exporter, b)
	case 10:
		fl, err = d.decodeIPFIX(exporter, b)
	default:
		return nil, v, fmt.Errorf("%w %d", ErrVersion, v)
	}
	if len(fl) > MaxFlowsPerPacket {
		fl = fl[:MaxFlowsPerPacket]
	}
	for i := range fl {
		fixTimes(&fl[i], received)
	}
	return fl, v, err
}

// fixTimes falls back to the receive time for missing or implausible flow
// times (exporters without NTP, or a misread uptime).
func fixTimes(f *Flow, received time.Time) {
	const skew = 2 * time.Hour
	if f.End.IsZero() || f.End.After(received.Add(skew)) || f.End.Before(received.Add(-24*time.Hour)) {
		f.End = received
	}
	if f.Start.IsZero() || f.Start.After(f.End) || f.End.Sub(f.Start) > 24*time.Hour {
		f.Start = f.End
	}
}

// ---------------------------------------------------------------- v5

func decodeV5(b []byte) ([]Flow, error) {
	const hdr, rec = 24, 48
	if len(b) < hdr {
		return nil, ErrShort
	}
	count := int(binary.BigEndian.Uint16(b[2:]))
	uptime := binary.BigEndian.Uint32(b[4:])
	secs := binary.BigEndian.Uint32(b[8:])
	nsecs := binary.BigEndian.Uint32(b[12:])
	sampling := uint32(binary.BigEndian.Uint16(b[22:]) & 0x3fff)
	if sampling == 0 {
		sampling = 1
	}
	boot := time.Unix(int64(secs), int64(nsecs)).Add(-time.Duration(uptime) * time.Millisecond)
	if len(b) < hdr+count*rec {
		count = (len(b) - hdr) / rec
	}
	out := make([]Flow, 0, count)
	for i := 0; i < count; i++ {
		r := b[hdr+i*rec:]
		f := Flow{
			SrcIP:    netip.AddrFrom4([4]byte(r[0:4])),
			DstIP:    netip.AddrFrom4([4]byte(r[4:8])),
			InIf:     uint32(binary.BigEndian.Uint16(r[12:])),
			OutIf:    uint32(binary.BigEndian.Uint16(r[14:])),
			Packets:  uint64(binary.BigEndian.Uint32(r[16:])) * uint64(sampling),
			Bytes:    uint64(binary.BigEndian.Uint32(r[20:])) * uint64(sampling),
			Start:    boot.Add(time.Duration(binary.BigEndian.Uint32(r[24:])) * time.Millisecond),
			End:      boot.Add(time.Duration(binary.BigEndian.Uint32(r[28:])) * time.Millisecond),
			SrcPort:  binary.BigEndian.Uint16(r[32:]),
			DstPort:  binary.BigEndian.Uint16(r[34:]),
			TCPFlags: r[37],
			Proto:    r[38],
			Sampling: sampling,
			Version:  5,
		}
		out = append(out, f)
	}
	return out, nil
}

// ---------------------------------------------------------------- v9

func (d *Decoder) decodeV9(exporter string, b []byte) ([]Flow, error) {
	const hdr = 20
	if len(b) < hdr {
		return nil, ErrShort
	}
	uptime := binary.BigEndian.Uint32(b[4:])
	secs := binary.BigEndian.Uint32(b[8:])
	domain := binary.BigEndian.Uint32(b[16:])
	ctx := recCtx{export: time.Unix(int64(secs), 0), boot: time.Unix(int64(secs), 0).Add(-time.Duration(uptime) * time.Millisecond), hasBoot: true, version: 9}
	var out []Flow
	p := b[hdr:]
	for len(p) >= 4 {
		id := binary.BigEndian.Uint16(p)
		l := int(binary.BigEndian.Uint16(p[2:]))
		if l < 4 || l > len(p) {
			return out, fmt.Errorf("v9 flowset length %d", l)
		}
		body := p[4:l]
		p = p[l:]
		switch {
		case id == 0:
			if err := d.v9Templates(exporter, domain, body); err != nil {
				return out, err
			}
		case id == 1:
			if err := d.v9OptionTemplates(exporter, domain, body); err != nil {
				return out, err
			}
		case id >= 256:
			out = d.dataSet(exporter, 9, domain, id, body, ctx, out)
		}
	}
	return out, nil
}

func (d *Decoder) v9Templates(exporter string, domain uint32, b []byte) error {
	for len(b) >= 4 {
		tid := binary.BigEndian.Uint16(b)
		n := int(binary.BigEndian.Uint16(b[2:]))
		b = b[4:]
		if n > maxTemplateFields || len(b) < n*4 {
			return fmt.Errorf("v9 template %d: bad field count %d", tid, n)
		}
		fs := make([]field, n)
		for i := range fs {
			fs[i] = field{id: binary.BigEndian.Uint16(b[i*4:]), length: binary.BigEndian.Uint16(b[i*4+2:])}
		}
		b = b[n*4:]
		if tid < 256 { // reserved for flowset IDs
			continue
		}
		d.putTemplate(tmplKey{exporter, 9, domain, tid}, fs, false)
	}
	return nil
}

func (d *Decoder) v9OptionTemplates(exporter string, domain uint32, b []byte) error {
	for len(b) >= 6 {
		tid := binary.BigEndian.Uint16(b)
		scopeLen := int(binary.BigEndian.Uint16(b[2:]))
		optLen := int(binary.BigEndian.Uint16(b[4:]))
		b = b[6:]
		if scopeLen%4 != 0 || optLen%4 != 0 || (scopeLen+optLen)/4 > maxTemplateFields || len(b) < scopeLen+optLen {
			return fmt.Errorf("v9 options template %d: bad lengths", tid)
		}
		n := (scopeLen + optLen) / 4
		fs := make([]field, n)
		for i := range fs {
			fs[i] = field{id: binary.BigEndian.Uint16(b[i*4:]), length: binary.BigEndian.Uint16(b[i*4+2:])}
		}
		// Scope fields have their own type space; keep them out of the way.
		for i := 0; i < scopeLen/4; i++ {
			fs[i].enterprise = true
		}
		b = b[scopeLen+optLen:]
		if tid >= 256 {
			d.putTemplate(tmplKey{exporter, 9, domain, tid}, fs, true)
		}
		// Padding up to a 4 byte boundary ends the flowset.
		if len(b) < 6 {
			break
		}
	}
	return nil
}

// ---------------------------------------------------------------- IPFIX

func (d *Decoder) decodeIPFIX(exporter string, b []byte) ([]Flow, error) {
	const hdr = 16
	if len(b) < hdr {
		return nil, ErrShort
	}
	total := int(binary.BigEndian.Uint16(b[2:]))
	if total < hdr || total > len(b) {
		return nil, fmt.Errorf("ipfix message length %d", total)
	}
	b = b[:total]
	export := time.Unix(int64(binary.BigEndian.Uint32(b[4:])), 0)
	domain := binary.BigEndian.Uint32(b[12:])
	ctx := recCtx{export: export, version: 10}
	d.mu.Lock()
	if bt, ok := d.boot[tmplKey{exporter, 10, domain, 0}]; ok {
		ctx.boot, ctx.hasBoot = bt, true
	}
	d.mu.Unlock()
	var out []Flow
	p := b[hdr:]
	for len(p) >= 4 {
		id := binary.BigEndian.Uint16(p)
		l := int(binary.BigEndian.Uint16(p[2:]))
		if l < 4 || l > len(p) {
			return out, fmt.Errorf("ipfix set length %d", l)
		}
		body := p[4:l]
		p = p[l:]
		switch {
		case id == 2:
			if err := d.ipfixTemplates(exporter, domain, body, false); err != nil {
				return out, err
			}
		case id == 3:
			if err := d.ipfixTemplates(exporter, domain, body, true); err != nil {
				return out, err
			}
		case id >= 256:
			out = d.dataSet(exporter, 10, domain, id, body, ctx, out)
		}
	}
	return out, nil
}

func (d *Decoder) ipfixTemplates(exporter string, domain uint32, b []byte, options bool) error {
	for len(b) >= 4 {
		tid := binary.BigEndian.Uint16(b)
		n := int(binary.BigEndian.Uint16(b[2:]))
		b = b[4:]
		if tid < 256 {
			return nil // padding
		}
		key := tmplKey{exporter, 10, domain, tid}
		if n == 0 { // template withdrawal
			d.mu.Lock()
			if _, ok := d.templates[key]; ok {
				delete(d.templates, key)
				d.perExporter[exporter]--
			}
			d.mu.Unlock()
			continue
		}
		scope := 0
		if options {
			if len(b) < 2 {
				return ErrShort
			}
			scope = int(binary.BigEndian.Uint16(b))
			b = b[2:]
		}
		if n > maxTemplateFields || scope > n {
			return fmt.Errorf("ipfix template %d: bad field count %d", tid, n)
		}
		fs := make([]field, 0, n)
		for i := 0; i < n; i++ {
			if len(b) < 4 {
				return ErrShort
			}
			id := binary.BigEndian.Uint16(b)
			f := field{id: id & 0x7fff, length: binary.BigEndian.Uint16(b[2:])}
			b = b[4:]
			if id&0x8000 != 0 {
				if len(b) < 4 {
					return ErrShort
				}
				f.enterprise = true
				b = b[4:]
			}
			fs = append(fs, f)
		}
		d.putTemplate(key, fs, options)
	}
	return nil
}

func (d *Decoder) putTemplate(k tmplKey, fs []field, options bool) {
	minLen := 0
	for _, f := range fs {
		if f.length == 0xffff {
			minLen++
		} else {
			minLen += int(f.length)
		}
	}
	if minLen == 0 {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if _, ok := d.templates[k]; ok {
		// Refresh: exporters resend their templates every few minutes.
		// Replace the pointer; data sets may still read the old one.
		d.templates[k] = &template{fields: fs, options: options, minLen: minLen, seen: time.Now()}
		return
	}
	// New templates are refused once a table is full instead of evicting:
	// eviction would let a flood of spoofed templates push out the real
	// ones, and finding the oldest costs a scan per packet.
	if len(d.templates) >= maxTemplates || d.perExporter[k.exporter] >= maxTemplatesPerExporter {
		d.RejectedTemplates++
		return
	}
	d.templates[k] = &template{fields: fs, options: options, minLen: minLen, seen: time.Now()}
	d.perExporter[k.exporter]++
}

// ---------------------------------------------------------------- data

type recCtx struct {
	export  time.Time
	boot    time.Time
	hasBoot bool
	version uint16
}

func (d *Decoder) dataSet(exporter string, version uint16, domain uint32, id uint16, b []byte, ctx recCtx, out []Flow) []Flow {
	d.mu.Lock()
	t := d.templates[tmplKey{exporter, version, domain, id}]
	rate := d.sampling[tmplKey{exporter, version, domain, 0}]
	if t == nil {
		d.MissingTemplate++
	}
	d.mu.Unlock()
	if t == nil {
		return out
	}
	for n := 0; len(b) >= t.minLen && n < maxRecordsPerSet && len(out) < MaxFlowsPerPacket; n++ {
		var used int
		var ok bool
		if t.options {
			used, ok = d.optionsRecord(exporter, version, domain, t, b)
		} else {
			var f Flow
			var isFlow bool
			f, used, ok, isFlow = flowRecord(t, b, ctx)
			if ok && isFlow {
				if f.Sampling == 0 {
					f.Sampling = rate
				}
				if f.Sampling > 1 {
					f.Bytes *= uint64(f.Sampling)
					f.Packets *= uint64(f.Sampling)
				} else {
					f.Sampling = 1
				}
				f.Version = version
				out = append(out, f)
			}
		}
		if !ok || used == 0 {
			break
		}
		b = b[used:]
	}
	return out
}

// walk calls fn for every field value of one record and returns the
// record length.
func walk(t *template, b []byte, fn func(f field, v []byte)) (int, bool) {
	off := 0
	for _, f := range t.fields {
		l := int(f.length)
		if f.length == 0xffff {
			if off >= len(b) {
				return 0, false
			}
			l = int(b[off])
			off++
			if l == 255 {
				if off+2 > len(b) {
					return 0, false
				}
				l = int(binary.BigEndian.Uint16(b[off:]))
				off += 2
			}
		}
		if off+l > len(b) {
			return 0, false
		}
		fn(f, b[off:off+l])
		off += l
	}
	return off, true
}

func uintN(v []byte) uint64 {
	if len(v) > 8 {
		v = v[len(v)-8:]
	}
	var n uint64
	for _, c := range v {
		n = n<<8 | uint64(c)
	}
	return n
}

func addr(v []byte) netip.Addr {
	switch len(v) {
	case 4:
		return netip.AddrFrom4([4]byte(v))
	case 16:
		return netip.AddrFrom16([16]byte(v)).Unmap()
	}
	return netip.Addr{}
}

// Information element numbers (IANA IPFIX; v9 uses the same numbers).
const (
	ieOctetDelta        = 1
	iePacketDelta       = 2
	ieProto             = 4
	ieTCPFlags          = 6
	ieSrcPort           = 7
	ieSrcIPv4           = 8
	ieInIf              = 10
	ieDstPort           = 11
	ieDstIPv4           = 12
	ieOutIf             = 14
	ieEndUptime         = 21
	ieStartUptime       = 22
	ieSrcIPv6           = 27
	ieDstIPv6           = 28
	ieSamplingInterval  = 34
	ieSamplerRandom     = 50
	ieSrcMAC            = 56
	iePostDstMAC        = 57
	ieVLAN              = 58
	ieDstMAC            = 80
	iePostSrcMAC        = 81
	ieOctetTotal        = 85
	iePacketTotal       = 86
	ieStartSeconds      = 150
	ieEndSeconds        = 151
	ieStartMillis       = 152
	ieEndMillis         = 153
	ieSystemInitMillis  = 160
	iePostNATSrcIPv4    = 225
	iePostNATDstIPv4    = 226
	iePostNAPTSrcPort   = 227
	iePostNAPTDstPort   = 228
	iePostNATSrcIPv6    = 281
	iePostNATDstIPv6    = 282
	ieSamplingPktInterv = 305
	ieSamplingPktSpace  = 306
)

func flowRecord(t *template, b []byte, ctx recCtx) (f Flow, used int, ok, isFlow bool) {
	var startUp, endUp uint64
	var hasStartUp, hasEndUp bool
	var octTotal, pktTotal uint64
	var sampInt, sampSpace uint64
	var srcMAC2, dstMAC2 []byte
	var boot time.Time
	n, ok := walk(t, b, func(fd field, v []byte) {
		if fd.enterprise {
			return
		}
		switch fd.id {
		case ieOctetDelta:
			f.Bytes = uintN(v)
		case iePacketDelta:
			f.Packets = uintN(v)
		case ieOctetTotal:
			octTotal = uintN(v)
		case iePacketTotal:
			pktTotal = uintN(v)
		case ieProto:
			f.Proto = uint8(uintN(v))
		case ieTCPFlags:
			f.TCPFlags = uint8(uintN(v))
		case ieSrcPort:
			f.SrcPort = uint16(uintN(v))
		case ieDstPort:
			f.DstPort = uint16(uintN(v))
		case ieSrcIPv4, ieSrcIPv6:
			f.SrcIP = addr(v)
		case ieDstIPv4, ieDstIPv6:
			f.DstIP = addr(v)
		case ieInIf:
			f.InIf = uint32(uintN(v))
		case ieOutIf:
			f.OutIf = uint32(uintN(v))
		case ieSrcMAC:
			if len(v) == 6 {
				f.SrcMAC = [6]byte(v)
			}
		case ieDstMAC:
			if len(v) == 6 {
				f.DstMAC = [6]byte(v)
			}
		case iePostSrcMAC:
			srcMAC2 = v
		case iePostDstMAC:
			dstMAC2 = v
		case ieVLAN:
			f.VLAN = uint16(uintN(v))
		case ieStartUptime:
			startUp, hasStartUp = uintN(v), true
		case ieEndUptime:
			endUp, hasEndUp = uintN(v), true
		case ieStartSeconds:
			f.Start = time.Unix(int64(uintN(v)), 0)
		case ieEndSeconds:
			f.End = time.Unix(int64(uintN(v)), 0)
		case ieStartMillis:
			f.Start = time.UnixMilli(int64(uintN(v)))
		case ieEndMillis:
			f.End = time.UnixMilli(int64(uintN(v)))
		case ieSystemInitMillis:
			boot = time.UnixMilli(int64(uintN(v)))
		case iePostNATSrcIPv4, iePostNATSrcIPv6:
			f.NATSrc = addr(v)
		case iePostNATDstIPv4, iePostNATDstIPv6:
			f.NATDst = addr(v)
		case iePostNAPTSrcPort:
			f.NATSrcPort = uint16(uintN(v))
		case iePostNAPTDstPort:
			f.NATDstPort = uint16(uintN(v))
		case ieSamplingInterval, ieSamplerRandom:
			f.Sampling = uint32(uintN(v))
		case ieSamplingPktInterv:
			sampInt = uintN(v)
		case ieSamplingPktSpace:
			sampSpace = uintN(v)
		}
	})
	if !ok {
		return f, 0, false, false
	}
	if f.Bytes == 0 {
		f.Bytes = octTotal
	}
	if f.Packets == 0 {
		f.Packets = pktTotal
	}
	if f.SrcMAC == ([6]byte{}) && len(srcMAC2) == 6 {
		f.SrcMAC = [6]byte(srcMAC2)
	}
	if f.DstMAC == ([6]byte{}) && len(dstMAC2) == 6 {
		f.DstMAC = [6]byte(dstMAC2)
	}
	if f.Sampling == 0 && sampInt > 0 {
		f.Sampling = uint32((sampInt + sampSpace) / sampInt)
	}
	if boot.IsZero() && ctx.hasBoot {
		boot = ctx.boot
	}
	if !boot.IsZero() {
		if f.Start.IsZero() && hasStartUp {
			f.Start = boot.Add(time.Duration(startUp) * time.Millisecond)
		}
		if f.End.IsZero() && hasEndUp {
			f.End = boot.Add(time.Duration(endUp) * time.Millisecond)
		}
	}
	if f.End.IsZero() {
		f.End = ctx.export
	}
	// Records without addresses (NAT or firewall events) are skipped.
	return f, n, true, f.SrcIP.IsValid() && f.DstIP.IsValid()
}

// optionsRecord reads sampling and system init time from options data.
func (d *Decoder) optionsRecord(exporter string, version uint16, domain uint32, t *template, b []byte) (int, bool) {
	var rate uint32
	var sampInt, sampSpace uint64
	var boot time.Time
	n, ok := walk(t, b, func(fd field, v []byte) {
		if fd.enterprise {
			return
		}
		switch fd.id {
		case ieSamplingInterval, ieSamplerRandom:
			rate = uint32(uintN(v))
		case ieSamplingPktInterv:
			sampInt = uintN(v)
		case ieSamplingPktSpace:
			sampSpace = uintN(v)
		case ieSystemInitMillis:
			boot = time.UnixMilli(int64(uintN(v)))
		}
	})
	if !ok {
		return 0, false
	}
	if rate == 0 && sampInt > 0 {
		rate = uint32((sampInt + sampSpace) / sampInt)
	}
	k := tmplKey{exporter, version, domain, 0}
	d.mu.Lock()
	defer d.mu.Unlock()
	if _, known := d.sampling[k]; !known && len(d.sampling) >= maxTemplates {
		return n, true
	}
	if _, known := d.boot[k]; !known && len(d.boot) >= maxTemplates {
		boot = time.Time{}
	}
	if rate > 0 {
		d.sampling[k] = rate
	}
	if !boot.IsZero() {
		d.boot[k] = boot
	}
	return n, true
}
