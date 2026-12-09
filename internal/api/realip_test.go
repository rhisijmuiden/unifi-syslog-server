// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRealIPOnlyFromTrustedProxies(t *testing.T) {
	proxies := parseProxies([]string{"10.0.0.0/8", "192.168.1.5"})
	cases := []struct {
		peer, xff, xri, want string
	}{
		{"203.0.113.9:5000", "1.2.3.4", "", "203.0.113.9"},    // untrusted peer: headers ignored
		{"127.0.0.1:5000", "1.2.3.4", "", "1.2.3.4"},          // loopback proxy
		{"10.1.1.1:5000", "6.6.6.6, 1.2.3.4", "", "1.2.3.4"},  // right-most hop wins
		{"10.1.1.1:5000", "1.2.3.4, 10.2.2.2", "", "1.2.3.4"}, // skip trusted hops
		{"192.168.1.5:5000", "", "5.5.5.5", "5.5.5.5"},        // X-Real-IP
		{"192.168.1.6:5000", "", "5.5.5.5", "192.168.1.6"},    // not in the list
		{"10.1.1.1:5000", "garbage", "", "10.1.1.1"},          // unparsable
	}
	for _, c := range cases {
		var got string
		h := realIP(proxies)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { got = clientIP(r) }))
		req := httptest.NewRequest("GET", "/", nil)
		req.RemoteAddr = c.peer
		if c.xff != "" {
			req.Header.Set("X-Forwarded-For", c.xff)
		}
		if c.xri != "" {
			req.Header.Set("X-Real-IP", c.xri)
		}
		h.ServeHTTP(httptest.NewRecorder(), req)
		if got != c.want {
			t.Errorf("peer %s xff %q xri %q: got %s, want %s", c.peer, c.xff, c.xri, got, c.want)
		}
	}
}
