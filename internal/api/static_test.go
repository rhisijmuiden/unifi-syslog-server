// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

// TestStaticAssets checks that the UI is compressed and that only hashed
// assets are cached for good.
func TestStaticAssets(t *testing.T) {
	s, _, _ := testServer(t)
	js := strings.Repeat("console.log('unifi');\n", 200)
	s.UI = fstest.MapFS{
		"index.html":           {Data: []byte("<!doctype html><title>x</title>" + strings.Repeat(" ", 2000))},
		"assets/index-abc1.js": {Data: []byte(js)},
	}
	h := s.Handler()
	for _, tc := range []struct{ path, cache string }{
		{"/assets/index-abc1.js", "public, max-age=31536000, immutable"},
		{"/", "no-cache"},
		{"/logs", "no-cache"},
	} {
		r := httptest.NewRequest("GET", tc.path, nil)
		r.Header.Set("Accept-Encoding", "gzip")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("%s: %d", tc.path, w.Code)
		}
		if got := w.Header().Get("Cache-Control"); got != tc.cache {
			t.Errorf("%s: Cache-Control %q, want %q", tc.path, got, tc.cache)
		}
		if got := w.Header().Get("Content-Encoding"); got != "gzip" {
			t.Errorf("%s (%s): Content-Encoding %q, want gzip", tc.path, w.Header().Get("Content-Type"), got)
		}
	}
}
