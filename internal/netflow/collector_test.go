// SPDX-License-Identifier: AGPL-3.0-or-later

package netflow

import (
	"net/netip"
	"testing"
	"time"
)

func TestRowDirection(t *testing.T) {
	c := &Collector{}
	now := time.Now()
	cases := []struct {
		src, dst            string
		sport, dport        uint16
		dir, client, remote string
		rport               uint16
	}{
		{"192.168.1.20", "142.250.1.1", 51000, 443, "out", "192.168.1.20", "142.250.1.1", 443},
		{"142.250.1.1", "192.168.1.20", 443, 51000, "in", "192.168.1.20", "142.250.1.1", 443},
		{"192.168.1.20", "192.168.10.5", 40000, 22, "internal", "192.168.1.20", "192.168.10.5", 22},
		{"84.1.2.3", "1.1.1.1", 40000, 53, "external", "84.1.2.3", "1.1.1.1", 53},
		{"fd00::5", "2606:4700::1111", 40000, 443, "out", "fd00::5", "2606:4700::1111", 443},
	}
	for _, x := range cases {
		f := Flow{SrcIP: netip.MustParseAddr(x.src), DstIP: netip.MustParseAddr(x.dst), SrcPort: x.sport, DstPort: x.dport, Proto: 6, End: now, Start: now,
			SrcMAC: [6]byte{1, 2, 3, 4, 5, 6}, DstMAC: [6]byte{6, 5, 4, 3, 2, 1}}
		r := c.row("10.0.0.1", "home", &f)
		if r.Direction != x.dir || r.ClientIP != x.client || r.RemoteIP != x.remote || r.RemotePort != x.rport || r.Proto != "tcp" || r.Site != "home" {
			t.Errorf("%s -> %s: %+v", x.src, x.dst, r)
		}
	}
	f := Flow{SrcIP: netip.MustParseAddr("142.250.1.1"), DstIP: netip.MustParseAddr("192.168.1.20"), DstMAC: [6]byte{0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0xff}, End: now}
	if r := c.row("x", "", &f); r.ClientMAC != "aa:bb:cc:dd:ee:ff" {
		t.Errorf("inbound client mac %q", r.ClientMAC)
	}
}
