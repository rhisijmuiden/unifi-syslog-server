// SPDX-License-Identifier: AGPL-3.0-or-later

package enrich

import (
	"bytes"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/maxmind/mmdbwriter"
	"github.com/maxmind/mmdbwriter/mmdbtype"

	"github.com/rhisijmuiden/unify-syslog-server/internal/geoip"
	"github.com/rhisijmuiden/unify-syslog-server/internal/store"
	"github.com/rhisijmuiden/unify-syslog-server/internal/unifi"
)

func benchGeo(b *testing.B) *geoip.Manager {
	dir := b.TempDir()
	for file, v := range map[string]mmdbtype.Map{
		geoip.CountryFile: {"country": mmdbtype.Map{"iso_code": mmdbtype.String("DE")}},
		geoip.ASNFile:     {"autonomous_system_number": mmdbtype.Uint32(60729), "autonomous_system_organization": mmdbtype.String("Example AS")},
	} {
		tree, err := mmdbwriter.New(mmdbwriter.Options{DatabaseType: "bench", RecordSize: 24})
		if err != nil {
			b.Fatal(err)
		}
		_, n, _ := net.ParseCIDR("185.220.0.0/16")
		if err := tree.Insert(n, v); err != nil {
			b.Fatal(err)
		}
		var buf bytes.Buffer
		tree.WriteTo(&buf)
		os.WriteFile(filepath.Join(dir, file), buf.Bytes(), 0o600)
	}
	g := &geoip.Manager{Dir: dir}
	g.Load()
	return g
}

// BenchmarkApply enriches a WAN firewall event (public source address,
// known internal client) as the ingest workers do for every message.
func BenchmarkApply(b *testing.B) {
	dir := b.TempDir()
	m, err := store.OpenMeta(filepath.Join(dir, "meta.db"), filepath.Join(dir, "key"))
	if err != nil {
		b.Fatal(err)
	}
	x := New(m, benchGeo(b))
	x.mu.Lock()
	x.putLocked(store.ClientName{MAC: "00:31:46:aa:bb:cc", Name: "NAS", IP: "192.168.1.10", Source: store.NameUniFi})
	x.mu.Unlock()
	raw := []byte(`<4>Oct 17 19:55:06 UDM-Pro kernel: [WAN_IN-D-2147483647] IN=eth8 OUT=br0 MAC=74:ac:b9:11:22:33:00:31:46:aa:bb:cc:08:00 SRC=185.220.101.4 DST=192.168.1.10 LEN=44 PROTO=TCP SPT=48211 DPT=445`)
	b.ReportAllocs()
	for b.Loop() {
		b.StopTimer()
		e := unifi.Parse(raw, "10.0.0.1", time.Now(), time.UTC)
		b.StartTimer()
		x.Apply(e)
	}
}
