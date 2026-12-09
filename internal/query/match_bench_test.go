// SPDX-License-Identifier: AGPL-3.0-or-later

package query

import (
	"strings"
	"testing"
	"time"

	"github.com/rhisijmuiden/unify-syslog-server/internal/unifi"
)

func BenchmarkMatcher(b *testing.B) {
	raw := []byte(`<4>Oct 17 19:55:06 UDM-Pro kernel: [WAN_LOCAL-D-2147483647] IN=eth8 OUT= MAC=74:ac:b9:11:22:33:00:31:46:aa:bb:cc:08:00 SRC=185.220.101.4 DST=84.1.2.3 LEN=44 TOS=0x00 PREC=0x00 TTL=243 ID=54321 PROTO=TCP SPT=48211 DPT=23 WINDOW=1024 RES=0x00 SYN URGP=0`)
	e := unifi.Parse(raw, "10.0.0.1", time.Now(), time.UTC)
	for _, q := range []string{`telnet`, `category:firewall action:block`, `rule:wan_local* OR message:"ssh"`, `ip:185.220.0.0/16`} {
		m, err := CompileMatcher(q)
		if err != nil {
			b.Fatal(err)
		}
		b.Run(q, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				m(e)
			}
		})
	}
}

func TestContainsLower(t *testing.T) {
	hay := []string{"", "a", "Hello World", "HELLO", "xx Telnet yy", "tElNeT", "Ünïcödé TELNET", "İstanbul", "KKelvin", "abcABCabc", "aaab"}
	needles := []string{"", "a", "hello", "telnet", "world", "abca", "ab", "aab", "ünï", "i̇stanbul", "k", "Hello", "kk"}
	for _, h := range hay {
		for _, n := range needles {
			if got, want := containsLower(h, n), strings.Contains(strings.ToLower(h), n); got != want {
				t.Errorf("containsLower(%q, %q) = %v, want %v", h, n, got, want)
			}
		}
	}
}
