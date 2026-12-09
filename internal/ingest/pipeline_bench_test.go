// SPDX-License-Identifier: AGPL-3.0-or-later

package ingest

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/rhisijmuiden/unify-syslog-server/internal/enrich"
	"github.com/rhisijmuiden/unify-syslog-server/internal/store"
	"github.com/rhisijmuiden/unify-syslog-server/internal/syslogd"
)

var benchMsgs = []string{
	`<4>Oct 17 19:55:06 UDM-Pro kernel: [WAN_LOCAL-D-2147483647] IN=eth8 OUT= MAC=74:ac:b9:11:22:33:00:31:46:aa:bb:cc:08:00 SRC=185.220.101.4 DST=84.1.2.3 LEN=44 TOS=0x00 PREC=0x00 TTL=243 ID=54321 PROTO=TCP SPT=48211 DPT=23 WINDOW=1024 RES=0x00 SYN URGP=0`,
	`<12>Oct 17 19:55:06 UDM-Pro kernel: [LAN_IN-A-3001] DESCR="Allow LAN" IN=br0 OUT=eth8 MAC=aa SRC=192.168.1.20 DST=8.8.8.8 LEN=60 PROTO=UDP SPT=5353 DPT=53`,
	`<14>Oct 17 19:55:06 UDM-Pro CEF:0|Ubiquiti|UniFi Network|9.0.114|201|Blocked by Firewall|4|proto=TCP src=192.168.1.20 spt=51234 dst=8.8.8.8 dpt=443 UNIFIcategory=Security UNIFIsubCategory=Firewall UNIFIclientMac=AA:BB:CC:DD:EE:FF act=blocked msg=Traffic blocked`,
	`<30>Oct 17 19:55:06 U7PG2,f09fc2aabbcc,v6.5.28.14491: hostapd: ath0: STA 11:22:33:44:55:66 IEEE 802.11: associated`,
	`<30>Oct 17 19:55:06 UDM-Pro dnsmasq-dhcp[2345]: DHCPACK(br0) 192.168.1.20 aa:bb:cc:dd:ee:ff laptop`,
	`<30>Oct 17 19:55:06 U6-Pro,245a4c112233,v6.6.77: mcad: mcad[1234]: ace_reporter.reporter_handle_response(): inform ok`,
}

func benchPipeline(b *testing.B) *Pipeline {
	dir := b.TempDir()
	m, err := store.OpenMeta(filepath.Join(dir, "meta.db"), filepath.Join(dir, "key"))
	if err != nil {
		b.Fatal(err)
	}
	p := &Pipeline{Meta: m, Location: func() *time.Location { return time.UTC }, Stats: &Stats{}, Enrich: enrich.New(m, nil)}
	p.ReloadRanges()
	return p
}

// BenchmarkProcess is the per-message work of an ingest worker: parse,
// attribute to a source and site, and enrich.
func BenchmarkProcess(b *testing.B) {
	p := benchPipeline(b)
	msgs := make([]syslogd.Message, len(benchMsgs))
	for i, s := range benchMsgs {
		msgs[i] = syslogd.Message{Data: []byte(s), SourceIP: "10.0.0.1", Received: time.Now()}
	}
	b.Run("serial", func(b *testing.B) {
		b.ReportAllocs()
		i := 0
		for b.Loop() {
			p.process(msgs[i%len(msgs)])
			i++
		}
	})
	b.Run("parallel", func(b *testing.B) {
		b.ReportAllocs()
		b.RunParallel(func(pb *testing.PB) {
			i := 0
			for pb.Next() {
				p.process(msgs[i%len(msgs)])
				i++
			}
		})
	})
}
