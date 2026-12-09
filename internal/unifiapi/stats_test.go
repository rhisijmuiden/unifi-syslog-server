// SPDX-License-Identifier: AGPL-3.0-or-later

package unifiapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDeviceStatistics(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-API-KEY") != "k" {
			w.WriteHeader(401)
			return
		}
		p := strings.TrimPrefix(r.URL.Path, "/proxy/network/integration/v1/")
		switch p {
		case "sites":
			w.Write([]byte(`{"offset":0,"limit":200,"count":1,"totalCount":1,"data":[{"id":"s1","name":"Default"}]}`))
		case "sites/s1/devices":
			w.Write([]byte(`{"offset":0,"limit":200,"count":2,"totalCount":2,"data":[{"id":"d1","name":"AP","model":"U7PG2","macAddress":"AA:BB:CC:00:00:01","state":"ONLINE"},{"id":"d2","name":"Old","state":"OFFLINE"}]}`))
		case "sites/s1/devices/d1/statistics/latest":
			w.Write([]byte(`{"uptimeSec":3600,"cpuUtilizationPct":12.5,"memoryUtilizationPct":40,"loadAverage1Min":0.3,"uplink":{"txRateBps":1000,"rxRateBps":2000},"interfaces":{"radios":[{"frequencyGHz":"2.4","txRetriesPct":3.5},{"frequencyGHz":5,"txRetriesPct":1}]}}`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	got, err := New(srv.URL, "k", false).DeviceStatistics(context.Background())
	if err != nil || len(got) != 1 {
		t.Fatalf("%v %+v", err, got)
	}
	s := got[0].Stats
	if s.CPUUtilizationPct != 12.5 || s.Uplink.RxRateBps != 2000 || len(s.Interfaces.Radios) != 2 || s.Interfaces.Radios[1].FrequencyGHz != "5" {
		t.Fatalf("%+v", s)
	}
}
