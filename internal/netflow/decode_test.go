// SPDX-License-Identifier: AGPL-3.0-or-later

package netflow

import (
	"encoding/binary"
	"net/netip"
	"testing"
	"time"
)

func TestIPFIXRoundTrip(t *testing.T) {
	now := time.Now().Truncate(time.Millisecond)
	in := []Flow{
		{Start: now.Add(-30 * time.Second), End: now.Add(-time.Second), SrcIP: netip.MustParseAddr("192.168.1.20"), DstIP: netip.MustParseAddr("142.250.1.1"),
			SrcPort: 51000, DstPort: 443, Proto: 6, TCPFlags: 0x1b, Bytes: 123456, Packets: 99, InIf: 3, OutIf: 8, SrcMAC: [6]byte{0xaa, 0xbb, 0xcc, 0, 0, 1}},
		{Start: now.Add(-5 * time.Second), End: now, SrcIP: netip.MustParseAddr("2001:db8::1"), DstIP: netip.MustParseAddr("2606:4700::1111"),
			SrcPort: 5353, DstPort: 53, Proto: 17, Bytes: 80, Packets: 1},
	}
	d := NewDecoder()
	var got []Flow
	for _, m := range EncodeIPFIX(in, 1, now, 1) {
		fl, v, err := d.Decode("10.0.0.1", m, now)
		if err != nil || v != 10 {
			t.Fatalf("decode: %v v%d", err, v)
		}
		got = append(got, fl...)
	}
	if len(got) != 2 {
		t.Fatalf("got %d flows", len(got))
	}
	g := got[0]
	if g.SrcIP != in[0].SrcIP || g.DstIP != in[0].DstIP || g.SrcPort != 51000 || g.DstPort != 443 || g.Proto != 6 || g.Bytes != 123456 || g.Packets != 99 ||
		g.InIf != 3 || g.OutIf != 8 || g.SrcMAC != in[0].SrcMAC || g.TCPFlags != 0x1b || !g.Start.Equal(in[0].Start) || !g.End.Equal(in[0].End) || g.Sampling != 1 {
		t.Fatalf("flow 0: %+v", g)
	}
	if got[1].SrcIP != in[1].SrcIP || got[1].DstPort != 53 || got[1].Proto != 17 {
		t.Fatalf("flow 1: %+v", got[1])
	}
}

func TestManyFlowsSplitIntoMessages(t *testing.T) {
	now := time.Now()
	var in []Flow
	for i := 0; i < 200; i++ {
		in = append(in, Flow{SrcIP: netip.AddrFrom4([4]byte{10, 0, 0, byte(i)}), DstIP: netip.MustParseAddr("1.1.1.1"), End: now, Start: now, Bytes: uint64(i)})
	}
	msgs := EncodeIPFIX(in, 7, now, 1)
	if len(msgs) < 2 {
		t.Fatalf("expected several messages, got %d", len(msgs))
	}
	d := NewDecoder()
	n := 0
	for _, m := range msgs {
		if len(m) > 1500 {
			t.Fatalf("message of %d bytes", len(m))
		}
		fl, _, err := d.Decode("10.0.0.1", m, now)
		if err != nil {
			t.Fatal(err)
		}
		n += len(fl)
	}
	if n != 200 {
		t.Fatalf("decoded %d flows", n)
	}
}

func TestDataBeforeTemplateIsCounted(t *testing.T) {
	now := time.Now()
	m := EncodeIPFIX([]Flow{{SrcIP: netip.MustParseAddr("10.0.0.2"), DstIP: netip.MustParseAddr("1.1.1.1"), End: now}}, 1, now, 1)[0]
	// Drop the template set: header (16) + template set.
	tl := int(binary.BigEndian.Uint16(m[18:]))
	data := append(append([]byte{}, m[:16]...), m[16+tl:]...)
	binary.BigEndian.PutUint16(data[2:], uint16(len(data)))
	d := NewDecoder()
	fl, _, err := d.Decode("10.0.0.1", data, now)
	if err != nil || len(fl) != 0 || d.MissingTemplate != 1 {
		t.Fatalf("flows %d err %v missing %d", len(fl), err, d.MissingTemplate)
	}
}

func v9Packet(now time.Time, uptime uint32, sets ...[]byte) []byte {
	b := make([]byte, 20)
	binary.BigEndian.PutUint16(b, 9)
	binary.BigEndian.PutUint32(b[4:], uptime)
	binary.BigEndian.PutUint32(b[8:], uint32(now.Unix()))
	binary.BigEndian.PutUint32(b[16:], 0)
	for _, s := range sets {
		b = append(b, s...)
	}
	return b
}

func set(id uint16, body []byte) []byte {
	b := binary.BigEndian.AppendUint16(nil, id)
	b = binary.BigEndian.AppendUint16(b, uint16(len(body)+4))
	return append(b, body...)
}

func TestV9WithSamplingOptions(t *testing.T) {
	now := time.Unix(time.Now().Unix(), 0)
	// Template 300: src4, dst4, bytes(4), pkts(4), first, last, sport, dport, proto.
	var tb []byte
	tb = binary.BigEndian.AppendUint16(tb, 300)
	fs := [][2]uint16{{8, 4}, {12, 4}, {1, 4}, {2, 4}, {22, 4}, {21, 4}, {7, 2}, {11, 2}, {4, 1}}
	tb = binary.BigEndian.AppendUint16(tb, uint16(len(fs)))
	for _, f := range fs {
		tb = binary.BigEndian.AppendUint16(tb, f[0])
		tb = binary.BigEndian.AppendUint16(tb, f[1])
	}
	// Options template 301: scope system(1) len 4, option sampling interval(34) len 4.
	var ob []byte
	ob = binary.BigEndian.AppendUint16(ob, 301)
	ob = binary.BigEndian.AppendUint16(ob, 4)
	ob = binary.BigEndian.AppendUint16(ob, 4)
	ob = append(ob, 0, 1, 0, 4, 0, 34, 0, 4)
	ob = append(ob, 0, 0) // padding
	opt := binary.BigEndian.AppendUint32(nil, 0)
	opt = binary.BigEndian.AppendUint32(opt, 100)
	uptime := uint32(3_600_000)
	var rec []byte
	rec = append(rec, 192, 168, 1, 5, 8, 8, 8, 8)
	rec = binary.BigEndian.AppendUint32(rec, 1000)
	rec = binary.BigEndian.AppendUint32(rec, 10)
	rec = binary.BigEndian.AppendUint32(rec, uptime-60_000)
	rec = binary.BigEndian.AppendUint32(rec, uptime-1_000)
	rec = binary.BigEndian.AppendUint16(rec, 40000)
	rec = binary.BigEndian.AppendUint16(rec, 53)
	rec = append(rec, 17, 0, 0, 0) // proto + padding
	pkt := v9Packet(now, uptime, set(0, tb), set(1, ob), set(301, opt), set(300, rec))
	d := NewDecoder()
	fl, v, err := d.Decode("10.0.0.1", pkt, now)
	if err != nil || v != 9 || len(fl) != 1 {
		t.Fatalf("v%d err %v flows %d", v, err, len(fl))
	}
	f := fl[0]
	if f.Sampling != 100 || f.Bytes != 100000 || f.Packets != 1000 || f.DstPort != 53 || f.Proto != 17 {
		t.Fatalf("%+v", f)
	}
	if !f.End.Equal(now.Add(-time.Second)) || !f.Start.Equal(now.Add(-time.Minute)) {
		t.Fatalf("times %v %v", f.Start, f.End)
	}
}

func TestV5(t *testing.T) {
	now := time.Unix(time.Now().Unix(), 0)
	b := make([]byte, 24+48)
	binary.BigEndian.PutUint16(b, 5)
	binary.BigEndian.PutUint16(b[2:], 1)
	binary.BigEndian.PutUint32(b[4:], 10_000)
	binary.BigEndian.PutUint32(b[8:], uint32(now.Unix()))
	r := b[24:]
	copy(r, []byte{10, 0, 0, 9, 1, 2, 3, 4})
	binary.BigEndian.PutUint32(r[16:], 3)
	binary.BigEndian.PutUint32(r[20:], 180)
	binary.BigEndian.PutUint32(r[24:], 5_000)
	binary.BigEndian.PutUint32(r[28:], 9_000)
	binary.BigEndian.PutUint16(r[32:], 1234)
	binary.BigEndian.PutUint16(r[34:], 80)
	r[38] = 6
	fl, _, err := NewDecoder().Decode("10.0.0.1", b, now)
	if err != nil || len(fl) != 1 || fl[0].Bytes != 180 || fl[0].DstPort != 80 || !fl[0].End.Equal(now.Add(-time.Second)) {
		t.Fatalf("%v %+v", err, fl)
	}
}

func TestGarbageDoesNotPanic(t *testing.T) {
	d := NewDecoder()
	now := time.Now()
	for _, b := range [][]byte{nil, {0, 9}, {0, 10, 0, 3}, {0, 10, 0, 20, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 2, 0, 0}, make([]byte, 100)} {
		d.Decode("x", b, now)
	}
}

func FuzzDecode(f *testing.F) {
	now := time.Now()
	for _, m := range EncodeIPFIX([]Flow{{SrcIP: netip.MustParseAddr("10.0.0.2"), DstIP: netip.MustParseAddr("1.1.1.1"), End: now}}, 1, now, 1) {
		f.Add(m)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		NewDecoder().Decode("x", b, now)
	})
}

// ipfixTemplateMsg builds an IPFIX message holding one template per id.
func ipfixTemplateMsg(ids ...uint16) []byte {
	set := []byte{0, 2, 0, 0}
	for _, id := range ids {
		set = binary.BigEndian.AppendUint16(set, id)
		set = append(set, 0, 2, 0, 8, 0, 4, 0, 12, 0, 4) // sourceIPv4Address, destinationIPv4Address
	}
	binary.BigEndian.PutUint16(set[2:], uint16(len(set)))
	msg := make([]byte, 16, 16+len(set))
	binary.BigEndian.PutUint16(msg, 10)
	binary.BigEndian.PutUint16(msg[2:], uint16(16+len(set)))
	return append(msg, set...)
}

func TestTemplateLimits(t *testing.T) {
	d := NewDecoder()
	now := time.Now()
	// One exporter gets at most maxTemplatesPerExporter templates.
	for i := 0; i < 2*maxTemplatesPerExporter; i += 64 {
		ids := make([]uint16, 64)
		for j := range ids {
			ids[j] = uint16(256 + i + j)
		}
		if _, _, err := d.Decode("10.0.0.1", ipfixTemplateMsg(ids...), now); err != nil {
			t.Fatal(err)
		}
	}
	if n := d.Templates(); n != maxTemplatesPerExporter {
		t.Fatalf("templates %d, want %d", n, maxTemplatesPerExporter)
	}
	if d.RejectedTemplates != maxTemplatesPerExporter {
		t.Fatalf("rejected %d", d.RejectedTemplates)
	}
	// Refreshing a known template still works when the exporter is full,
	// and another exporter is not crowded out.
	d.Decode("10.0.0.1", ipfixTemplateMsg(256), now)
	d.Decode("10.0.0.2", ipfixTemplateMsg(256), now)
	if n := d.Templates(); n != maxTemplatesPerExporter+1 {
		t.Fatalf("templates %d", n)
	}
	// Withdrawal frees a slot.
	w := ipfixTemplateMsg(256)
	w[16+4+2], w[16+4+3] = 0, 0 // field count 0: withdrawal
	binary.BigEndian.PutUint16(w[16+2:], 8)
	binary.BigEndian.PutUint16(w[2:], 24)
	d.Decode("10.0.0.2", w[:24], now)
	if n := d.Templates(); n != maxTemplatesPerExporter {
		t.Fatalf("after withdrawal %d", n)
	}
}

func TestFlowsPerPacketCap(t *testing.T) {
	d := NewDecoder()
	now := time.Now()
	d.Decode("10.0.0.1", ipfixTemplateMsg(300), now)
	// A data set of 8-byte records: far more than MaxFlowsPerPacket.
	n := 3000
	set := []byte{1, 44, 0, 0} // set id 300
	for i := 0; i < n; i++ {
		set = append(set, 10, 0, byte(i>>8), byte(i), 8, 8, 8, 8)
	}
	binary.BigEndian.PutUint16(set[2:], uint16(len(set)))
	msg := make([]byte, 16, 16+len(set))
	binary.BigEndian.PutUint16(msg, 10)
	binary.BigEndian.PutUint16(msg[2:], uint16(16+len(set)))
	msg = append(msg, set...)
	fl, _, err := d.Decode("10.0.0.1", msg, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(fl) != MaxFlowsPerPacket {
		t.Fatalf("flows %d, want %d", len(fl), MaxFlowsPerPacket)
	}
}
