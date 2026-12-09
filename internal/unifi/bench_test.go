// SPDX-License-Identifier: AGPL-3.0-or-later

package unifi

import (
	"testing"
	"time"
)

// benchCorpus is a representative mix of what UniFi gateways, APs and
// switches send; firewall logging usually dominates.
var benchCorpus = map[string]string{
	"firewall":    `<4>Oct 17 19:55:06 UDM-Pro kernel: [123456.789012] [WAN_LOCAL-D-2147483647] IN=eth8 OUT= MAC=74:ac:b9:11:22:33:00:31:46:aa:bb:cc:08:00 SRC=185.220.101.4 DST=84.1.2.3 LEN=44 TOS=0x00 PREC=0x00 TTL=243 ID=54321 PROTO=TCP SPT=48211 DPT=23 WINDOW=1024 RES=0x00 SYN URGP=0 MARK=1a0000`,
	"firewall2":   `<12>Oct 17 19:55:06 Gateway kernel: [CUSTOM1_LAN-B-30000] DESCR="Block IoT to LAN" IN=br20 OUT=br0 MAC=aa SRC=192.168.20.5 DST=192.168.1.10 LEN=60 PROTO=UDP SPT=5353 DPT=5353`,
	"cef":         `<14>Oct 17 19:55:06 UDM-Pro CEF:0|Ubiquiti|UniFi Network|9.0.114|201|Blocked by Firewall|4|proto=TCP src=192.168.1.20 spt=51234 dst=8.8.8.8 dpt=443 UNIFIcategory=Security UNIFIsubCategory=Firewall UNIFIclientMac=AA:BB:CC:DD:EE:FF UNIFIclientAlias=Laptop UNIFIpolicyName=Block\=DNS act=blocked msg=Traffic blocked`,
	"hostapd":     `<30>Oct 17 19:55:06 U7PG2,f09fc2aabbcc,v6.5.28.14491: hostapd: ath0: STA 11:22:33:44:55:66 IEEE 802.11: associated`,
	"stahtd":      `<14>Oct 17 19:55:06 U6-Pro,245a4c112233,v6.6.77: stahtd[2873]: [STA-TRACKER].stahtd_dump_event(): {"message_type":"STA_ASSOC_TRACKER","mac":"AA:BB:CC:DD:EE:FF","vap":"ra0","event_type":"soft failure","assoc_status":"0","auth_failures":"3","dns_resp_seen":"no"}`,
	"dhcp":        `<30>Oct 17 19:55:06 UCG-Ultra dnsmasq-dhcp[2345]: DHCPACK(br0) 192.168.1.20 aa:bb:cc:dd:ee:ff laptop`,
	"dns":         `<30>Oct 17 19:55:06 UCG-Ultra dnsmasq[2345]: query[A] example.com from 192.168.1.20`,
	"suricata":    `<4>Oct 17 19:55:06 UDM-Pro suricata[1234]: [Drop] [1:2400000:3] ET DROP Spamhaus DROP Listed Traffic Inbound [**] [Classification: Misc Attack] [Priority: 2] {TCP} 185.220.101.4:48211 -> 84.1.2.3:23`,
	"evt":         `<14>Oct 17 19:55:06 unifi EVT_WU_Connected: User[aa:bb:cc:dd:ee:ff] has connected to AP[f0:9f:c2:00:00:01] with SSID "Home" on "channel 36(na)"`,
	"switch":      `<14>Oct 17 19:55:06 USW-24,f09fc2001122,v6.6.61: switch: Port 12 link down`,
	"generic":     `<30>Oct 17 19:55:06 U6-Pro,245a4c112233,v6.6.77: mcad: mcad[1234]: ace_reporter.reporter_handle_response(): inform ok`,
	"rfc5424":     `<165>1 2026-10-17T19:55:06.003Z UDM-Pro sshd 4123 ID47 - Accepted publickey for root from 192.168.1.20 port 51234 ssh2`,
	"kernelplain": `<6>Oct 17 19:55:06 UDM-Pro kernel: [123456.789012] br0: port 2(eth1) entered forwarding state`,
}

func BenchmarkParse(b *testing.B) {
	for _, name := range []string{"firewall", "firewall2", "cef", "hostapd", "stahtd", "dhcp", "dns", "suricata", "evt", "switch", "generic", "rfc5424", "kernelplain"} {
		raw := []byte(benchCorpus[name])
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				Parse(raw, "10.0.0.1", recv, time.UTC)
			}
		})
	}
}

// BenchmarkParseMix parses the whole corpus with a firewall-heavy weighting.
func BenchmarkParseMix(b *testing.B) {
	var msgs [][]byte
	for name, raw := range benchCorpus {
		n := 1
		if name == "firewall" || name == "firewall2" {
			n = 5
		}
		for range n {
			msgs = append(msgs, []byte(raw))
		}
	}
	b.ReportAllocs()
	i := 0
	for b.Loop() {
		Parse(msgs[i%len(msgs)], "10.0.0.1", recv, time.UTC)
		i++
	}
}
