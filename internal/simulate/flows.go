// SPDX-License-Identifier: AGPL-3.0-or-later

package simulate

import (
	"fmt"
	"math/rand"
	"net"
	"net/netip"
	"time"

	"github.com/rhisijmuiden/unify-syslog-server/internal/netflow"
)

var remotes = []string{"142.250.179.174", "157.240.201.35", "20.190.159.0", "104.16.132.229", "17.253.144.10", "52.85.12.4", "151.101.1.140", "185.199.108.133", "1.1.1.1", "8.8.8.8", "2606:4700::6810:84e5"}
var services = []struct {
	port  uint16
	proto uint8
}{{443, 6}, {443, 6}, {443, 17}, {80, 6}, {53, 17}, {123, 17}, {993, 6}, {22, 6}, {5223, 6}}

// Flows returns n flows that look like traffic of site's LAN clients.
func Flows(r *rand.Rand, site, n int, now time.Time) []netflow.Flow {
	out := make([]netflow.Flow, 0, n)
	for i := 0; i < n; i++ {
		c := pick(r, clients)
		mac, _ := net.ParseMAC(c.mac)
		lan := netip.AddrFrom4([4]byte{192, 168, byte(10 + site), byte(20 + r.Intn(12))})
		remote := netip.MustParseAddr(pick(r, remotes))
		if remote.Is6() {
			lan = netip.MustParseAddr(fmt.Sprintf("fd00:%x::%x", 10+site, 20+r.Intn(12)))
		}
		svc := pick(r, services)
		size := uint64(r.ExpFloat64() * 400_000)
		start := now.Add(-time.Duration(r.Intn(120)) * time.Second)
		up := netflow.Flow{Start: start, End: now, SrcIP: lan, DstIP: remote, SrcPort: uint16(32768 + r.Intn(28000)), DstPort: svc.port, Proto: svc.proto,
			Bytes: size/8 + 200, Packets: size/8/1200 + 2, InIf: 3, OutIf: 8, SrcMAC: [6]byte(mac)}
		down := up
		down.SrcIP, down.DstIP, down.SrcPort, down.DstPort, down.Bytes, down.Packets = remote, lan, up.DstPort, up.SrcPort, size+1500, size/1200+3
		down.InIf, down.OutIf, down.SrcMAC, down.DstMAC = 8, 3, [6]byte{}, [6]byte(mac)
		out = append(out, up, down)
	}
	return out
}

// RunFlows sends simulated IPFIX exports to target for duration, about
// perSecond flows per second per site.
func RunFlows(target string, perSecond int, duration time.Duration, sites int, out func(string)) error {
	conn, err := net.Dial("udp", target)
	if err != nil {
		return err
	}
	defer conn.Close()
	r := rand.New(rand.NewSource(time.Now().UnixNano()))
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	end := time.Now().Add(duration)
	var seq uint32
	sent := 0
	for time.Now().Before(end) {
		now := <-tick.C
		for s := 0; s < max(1, sites); s++ {
			fl := Flows(r, s, max(1, perSecond/2), now)
			for _, m := range netflow.EncodeIPFIX(fl, uint32(s+1), now, seq) {
				conn.Write(m)
			}
			seq += uint32(len(fl))
			sent += len(fl)
		}
	}
	out(fmt.Sprintf("%d flows sent to %s", sent, target))
	return nil
}
