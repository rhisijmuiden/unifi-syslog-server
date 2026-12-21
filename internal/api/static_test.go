// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"crypto/sha256"
	"encoding/base64"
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

// TestFramingAndInlineScripts checks that only public attack map pages may be
// framed (signage players such as Samsung MagicINFO show a page in a frame),
// and that the inline loader of the legacy bundle is allowed by its hash.
func TestFramingAndInlineScripts(t *testing.T) {
	s, _, _ := testServer(t)
	loader := "System.import(document.getElementById('vite-legacy-entry').getAttribute('data-src'))"
	s.UI = fstest.MapFS{
		"index.html": {Data: []byte(`<!doctype html><script type="module" src="/assets/x.js"></script><script nomodule id="vite-legacy-entry">` + loader + `</script>`)},
	}
	h := s.Handler()
	sum := sha256.Sum256([]byte(loader))
	hash := "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
	for _, tc := range []struct {
		path    string
		framing bool
	}{
		{"/public/attack-map/AbC-12_x", true},
		{"/public/attack-map/AbC-12_x/", true},
		{"/", false},
		{"/attack-map", false},
		{"/public/attack-map/%2e%2e/users", false},
		{"/public/attack-map/a/b", false},
		{"/api/public/attack-map/AbC", false},
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", tc.path, nil))
		csp := w.Header().Get("Content-Security-Policy")
		framable := w.Header().Get("X-Frame-Options") == "" && !strings.Contains(csp, "frame-ancestors")
		if framable != tc.framing {
			t.Errorf("%s: framable %v, want %v (XFO %q, CSP %q)", tc.path, framable, tc.framing, w.Header().Get("X-Frame-Options"), csp)
		}
		if !strings.Contains(csp, "script-src 'self' "+hash) {
			t.Errorf("%s: CSP %q lacks the loader hash %s", tc.path, csp, hash)
		}
	}
}
