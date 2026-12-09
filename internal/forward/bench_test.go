// SPDX-License-Identifier: AGPL-3.0-or-later

package forward

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/rhisijmuiden/unify-syslog-server/internal/unifi"
)

// BenchmarkEncodeRecord is the per-event, per-destination cost of queueing.
func BenchmarkEncodeRecord(b *testing.B) {
	raw := []byte(`<4>Oct 17 19:55:06 UDM-Pro kernel: [WAN_LOCAL-D-2147483647] IN=eth8 OUT= MAC=74:ac:b9:11:22:33:00:31:46:aa:bb:cc:08:00 SRC=185.220.101.4 DST=84.1.2.3 LEN=44 TOS=0x00 PREC=0x00 TTL=243 ID=54321 PROTO=TCP SPT=48211 DPT=23 WINDOW=1024 RES=0x00 SYN URGP=0`)
	e := unifi.Parse(raw, "10.0.0.1", time.Now(), time.UTC)
	b.ReportAllocs()
	for b.Loop() {
		rec := FromEvent(e)
		if _, err := json.Marshal(&rec); err != nil {
			b.Fatal(err)
		}
	}
}
