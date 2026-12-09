// SPDX-License-Identifier: AGPL-3.0-or-later

package geoip

import (
	"net/netip"
	"os"
	"path/filepath"
	"testing"
)

func BenchmarkManagerLookup(b *testing.B) {
	t := &testing.T{}
	dir := b.TempDir()
	os.WriteFile(filepath.Join(dir, CountryFile), writeDB(t, "country"), 0o600)
	os.WriteFile(filepath.Join(dir, ASNFile), writeDB(t, "asn"), 0o600)
	m := &Manager{Dir: dir}
	m.Load()
	if !m.Active() {
		b.Fatal("not loaded")
	}
	// A handful of busy peers, as on a WAN firewall log.
	ips := []netip.Addr{netip.MustParseAddr("1.1.1.1"), netip.MustParseAddr("1.1.1.2"), netip.MustParseAddr("8.8.8.8"), netip.MustParseAddr("84.1.2.3")}
	b.ReportAllocs()
	i := 0
	for b.Loop() {
		m.Lookup(ips[i%len(ips)])
		i++
	}
}
