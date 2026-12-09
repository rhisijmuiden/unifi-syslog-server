// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"context"
	"testing"
	"time"
)

func TestFlowsAndDeviceStatsClickHouse(t *testing.T) {
	l := testCH(t, "uss_test_flows", "")
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Millisecond)
	rows := []FlowRow{
		{TS: now, Start: now.Add(-time.Minute), Site: "hq", SrcIP: "192.168.1.5", DstIP: "1.1.1.1", Proto: "udp", Bytes: 1000, Packets: 10, Direction: "out",
			ClientIP: "192.168.1.5", ClientName: "laptop", RemoteIP: "1.1.1.1", RemotePort: 53, RemoteCountry: "AU", RemoteOrg: "Cloudflare"},
		{TS: now, Start: now, Site: "hq", SrcIP: "1.1.1.1", DstIP: "192.168.1.5", Proto: "udp", Bytes: 5000, Packets: 10, Direction: "in",
			ClientIP: "192.168.1.5", RemoteIP: "1.1.1.1", RemotePort: 53, RemoteCountry: "AU"},
		{TS: now, Start: now, Site: "branch", SrcIP: "10.0.0.9", DstIP: "8.8.8.8", Proto: "tcp", Bytes: 70, Packets: 1, Direction: "out",
			ClientIP: "10.0.0.9", RemoteIP: "8.8.8.8", RemotePort: 443},
	}
	if err := l.InsertFlows(ctx, rows); err != nil {
		t.Fatal(err)
	}
	q := FlowQuery{From: now.Add(-time.Hour), To: now.Add(time.Minute)}
	s, err := l.FlowSummary(ctx, q, 10)
	if err != nil {
		t.Fatal(err)
	}
	if s.Bytes != 6070 || s.Flows != 3 || len(s.Clients) != 2 || s.Clients[0].Label != "laptop" || s.Remotes[0].Label != "Cloudflare" || s.Ports[0].Key != "53/udp" {
		t.Fatalf("%+v", s)
	}
	q.Sites = []string{"branch"}
	if f, err := l.Flows(ctx, q); err != nil || len(f) != 1 || f[0].RemotePort != 443 {
		t.Fatalf("%v %+v", err, f)
	}
	q.Sites, q.Client, q.Direction = nil, "laptop", "out"
	if f, err := l.Flows(ctx, q); err != nil || len(f) != 1 {
		t.Fatalf("client filter: %v %+v", err, f)
	}
	if err := l.SetExtraRetention(ctx, 7, 30); err != nil {
		t.Fatal(err)
	}

	st := []DeviceStat{
		{TS: now.Add(-2 * time.Minute), Site: "hq", DeviceMAC: "aa:bb:cc:00:00:01", DeviceName: "AP", Model: "U7PG2", CPU: 10, Mem: 40, RadioRetries: map[string]float32{"2.4": 3}},
		{TS: now.Add(-time.Minute), Site: "hq", DeviceMAC: "aa:bb:cc:00:00:01", DeviceName: "AP", Model: "U7PG2", CPU: 20, Mem: 41, TxBps: 1000},
	}
	if err := l.InsertDeviceStats(ctx, st); err != nil {
		t.Fatal(err)
	}
	latest, err := l.LatestDeviceStats(ctx, []string{"hq"})
	if err != nil || len(latest) != 1 || latest[0].CPU != 20 || latest[0].TxBps != 1000 {
		t.Fatalf("%v %+v", err, latest)
	}
	h, err := l.DeviceStatHistory(ctx, "AA:BB:CC:00:00:01", nil, now.Add(-time.Hour), now)
	if err != nil || len(h) == 0 {
		t.Fatalf("%v %+v", err, h)
	}
}
