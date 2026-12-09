// SPDX-License-Identifier: AGPL-3.0-or-later

package unifiapi

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"sync"
	"time"
)

// LatestStatistics is GET sites/{site}/devices/{device}/statistics/latest
// (Network 9.0+).
type LatestStatistics struct {
	UptimeSec            int64   `json:"uptimeSec"`
	LoadAverage1Min      float64 `json:"loadAverage1Min"`
	LoadAverage5Min      float64 `json:"loadAverage5Min"`
	LoadAverage15Min     float64 `json:"loadAverage15Min"`
	CPUUtilizationPct    float64 `json:"cpuUtilizationPct"`
	MemoryUtilizationPct float64 `json:"memoryUtilizationPct"`
	Uplink               *struct {
		TxRateBps float64 `json:"txRateBps"`
		RxRateBps float64 `json:"rxRateBps"`
	} `json:"uplink"`
	Interfaces struct {
		Radios []struct {
			FrequencyGHz flexString `json:"frequencyGHz"`
			TxRetriesPct float64    `json:"txRetriesPct"`
		} `json:"radios"`
	} `json:"interfaces"`
}

// flexString accepts a JSON string or number (frequencyGHz is "2.4" in the
// documentation and a number on some versions).
type flexString string

func (f *flexString) UnmarshalJSON(b []byte) error {
	*f = flexString(strings.Trim(string(b), `"`))
	return nil
}

func (f flexString) String() string { return string(f) }

// DeviceSample is the latest statistics of one device.
type DeviceSample struct {
	Device Device
	Stats  LatestStatistics
	At     time.Time
}

// prefix finds where the integration API lives and lists the sites.
func (c *Client) prefix(ctx context.Context) (string, []Site, error) {
	var err error
	for _, p := range apiPrefixes {
		var sites []Site
		sites, err = list[Site](ctx, c, p, "sites")
		if err == nil {
			return p, sites, nil
		}
		if !errors.Is(err, errNotFound) {
			return "", nil, err
		}
	}
	return "", nil, errors.New("no UniFi Network integration API found at this address (Network 9.0 or later is required)")
}

// DeviceStatistics reads the latest statistics of every online device.
func (c *Client) DeviceStatistics(ctx context.Context) ([]DeviceSample, error) {
	prefix, sites, err := c.prefix(ctx)
	if err != nil {
		return nil, err
	}
	var out []DeviceSample
	var mu sync.Mutex
	var firstErr error
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for _, site := range sites {
		devs, err := list[Device](ctx, c, prefix, "sites/"+url.PathEscape(site.ID)+"/devices")
		if err != nil {
			// Let the requests already started finish before returning.
			wg.Wait()
			return nil, err
		}
		for _, d := range devs {
			if d.State != "" && !strings.EqualFold(d.State, "ONLINE") {
				continue
			}
			wg.Add(1)
			sem <- struct{}{}
			go func(siteID string, d Device) {
				defer wg.Done()
				defer func() { <-sem }()
				var st LatestStatistics
				err := c.get(ctx, prefix, "sites/"+url.PathEscape(siteID)+"/devices/"+url.PathEscape(d.ID)+"/statistics/latest", nil, &st)
				mu.Lock()
				defer mu.Unlock()
				if err != nil {
					if firstErr == nil && !errors.Is(err, errNotFound) {
						firstErr = err
					}
					return
				}
				out = append(out, DeviceSample{Device: d, Stats: st, At: time.Now()})
			}(site.ID, d)
		}
	}
	wg.Wait()
	if len(out) == 0 && firstErr != nil {
		return nil, firstErr
	}
	return out, nil
}
