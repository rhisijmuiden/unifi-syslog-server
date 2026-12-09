// SPDX-License-Identifier: AGPL-3.0-or-later

// Package devstats polls CPU, memory, load, uptime and uplink throughput
// of every UniFi device from the Network integration API and stores the
// samples in ClickHouse.
package devstats

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/rhisijmuiden/unify-syslog-server/internal/store"
	"github.com/rhisijmuiden/unify-syslog-server/internal/unifiapi"
)

type Poller struct {
	Meta *store.Meta
	Logs *store.Logs
	Log  *slog.Logger
	// Fetch reads the statistics of one controller; tests replace it.
	Fetch func(ctx context.Context, c store.Controller) ([]unifiapi.DeviceSample, error)

	mu       sync.Mutex
	lastRun  time.Time
	lastErr  map[int64]string
	samples  int
	inserted uint64
}

type Status struct {
	Enabled  bool              `json:"enabled"`
	LastRun  time.Time         `json:"last_run"`
	Devices  int               `json:"devices"`
	Inserted uint64            `json:"inserted"`
	Errors   map[string]string `json:"errors"`
}

func (p *Poller) fetch(ctx context.Context, c store.Controller) ([]unifiapi.DeviceSample, error) {
	if p.Fetch != nil {
		return p.Fetch(ctx, c)
	}
	return unifiapi.New(c.URL, c.APIKey, c.VerifyTLS).DeviceStatistics(ctx)
}

func (p *Poller) Run(ctx context.Context) {
	for {
		s := p.Meta.DataSources().DeviceStats
		wait := time.Duration(s.IntervalSeconds) * time.Second
		if s.Enabled {
			p.Poll(ctx)
		} else {
			wait = 30 * time.Second // look at the settings again
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

// Poll reads every enabled controller once and stores the samples.
func (p *Poller) Poll(ctx context.Context) {
	ctrls, err := p.Meta.Controllers()
	if err != nil {
		return
	}
	errs := map[int64]string{}
	var all []store.DeviceStat
	for _, c := range ctrls {
		if !c.Enabled {
			continue
		}
		cctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		samples, err := p.fetch(cctx, c)
		cancel()
		if err != nil {
			errs[c.ID] = err.Error()
			if p.Log != nil {
				p.Log.Warn("unifi device statistics", "controller", c.Name, "err", err)
			}
			continue
		}
		all = append(all, Convert(c, samples)...)
	}
	var inserted int
	if len(all) > 0 {
		ictx, cancel := context.WithTimeout(ctx, 30*time.Second)
		if err := p.Logs.InsertDeviceStats(ictx, all); err != nil {
			errs[0] = "insert: " + err.Error()
		} else {
			inserted = len(all)
		}
		cancel()
	}
	p.mu.Lock()
	p.lastRun, p.lastErr, p.samples = time.Now(), errs, len(all)
	p.inserted += uint64(inserted)
	p.mu.Unlock()
}

// Convert turns API samples into stored rows for the controller's site.
func Convert(c store.Controller, samples []unifiapi.DeviceSample) []store.DeviceStat {
	site := c.Site
	if site == "" {
		site = store.DefaultSite
	}
	out := make([]store.DeviceStat, 0, len(samples))
	for _, s := range samples {
		mac := strings.ToLower(s.Device.MACAddress)
		if mac == "" {
			continue
		}
		st := store.DeviceStat{TS: s.At.UTC().Truncate(time.Second), Site: site, DeviceMAC: mac, DeviceName: strings.TrimSpace(s.Device.Name), Model: s.Device.Model,
			Uptime: uint64(max(0, s.Stats.UptimeSec)), CPU: float32(s.Stats.CPUUtilizationPct), Mem: float32(s.Stats.MemoryUtilizationPct),
			Load1: float32(s.Stats.LoadAverage1Min), Load5: float32(s.Stats.LoadAverage5Min), Load15: float32(s.Stats.LoadAverage15Min),
			RadioRetries: map[string]float32{}}
		if u := s.Stats.Uplink; u != nil {
			st.TxBps, st.RxBps = uint64(max(0, u.TxRateBps)), uint64(max(0, u.RxRateBps))
		}
		for _, r := range s.Stats.Interfaces.Radios {
			if f := r.FrequencyGHz.String(); f != "" {
				st.RadioRetries[f] = float32(r.TxRetriesPct)
			}
		}
		out = append(out, st)
	}
	return out
}

func (p *Poller) Status(ctrls []store.Controller) Status {
	p.mu.Lock()
	defer p.mu.Unlock()
	st := Status{Enabled: p.Meta.DataSources().DeviceStats.Enabled, LastRun: p.lastRun, Devices: p.samples, Inserted: p.inserted, Errors: map[string]string{}}
	for _, c := range ctrls {
		if e := p.lastErr[c.ID]; e != "" {
			st.Errors[c.Name] = e
		}
	}
	if e := p.lastErr[0]; e != "" {
		st.Errors["ClickHouse"] = e
	}
	return st
}
