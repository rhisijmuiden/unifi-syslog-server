// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rhisijmuiden/unify-syslog-server/internal/syslogd"
	"github.com/rhisijmuiden/unify-syslog-server/internal/unifi"
)

func TestUniFiWebhook(t *testing.T) {
	s, h, tok := testServer(t)
	q := make(chan syslogd.Message, 4)
	s.Ingest = q

	// Disabled: unknown.
	if w := call(h, "", "POST", "/api/webhooks/unifi/x", "application/json", []byte(`{}`)); w.Code != 404 {
		t.Fatalf("disabled webhook: %d", w.Code)
	}
	w := call(h, tok, "PUT", "/api/settings/data-sources", "application/json",
		[]byte(`{"netflow":{"enabled":false,"port":2055,"retention_days":30},"device_stats":{"enabled":false,"interval_seconds":60,"retention_days":90},"webhook":{"enabled":true,"token":"chosen-by-browser"}}`))
	if w.Code != 200 {
		t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	var v dataSourcesView
	json.Unmarshal(w.Body.Bytes(), &v)
	if len(v.Webhook.Token) != 48 || v.Webhook.Token == "chosen-by-browser" || !strings.HasSuffix(v.WebhookURL, "/api/webhooks/unifi/"+v.Webhook.Token) {
		t.Fatalf("token %q url %q", v.Webhook.Token, v.WebhookURL)
	}

	// Wrong token.
	if w := call(h, "", "POST", "/api/webhooks/unifi/"+strings.Repeat("0", 48), "application/json", []byte(`{}`)); w.Code != 404 {
		t.Fatalf("wrong token: %d", w.Code)
	}
	// Alarm Manager sends no CSRF header and no cookie.
	r := httptest.NewRequest("POST", "/api/webhooks/unifi/"+v.Webhook.Token, strings.NewReader(`{"alarm":{"name":"Garage","triggers":[{"key":"vehicle","device":"F4E2C6AABBCC"}],"thumbnail":"data:image/jpeg;base64,AAAA"},"timestamp":1}`))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	if rec.Code != 200 {
		t.Fatalf("webhook: %d %s", rec.Code, rec.Body)
	}
	m := <-q
	if strings.Contains(string(m.Data), "thumbnail") {
		t.Fatalf("thumbnail kept: %s", m.Data)
	}
	if m.Origin != syslogd.OriginWebhook {
		t.Fatalf("origin %q", m.Origin)
	}
	e := unifi.ParseWebhook(m.Data, m.SourceIP, m.Received)
	if e.Category != unifi.CatProtect || e.EventType != "vehicle_detected" || e.Fields["alarm"] != "Garage" {
		t.Fatalf("%+v", e)
	}
	// GET with query parameters.
	if w := call(h, "", "GET", "/api/webhooks/unifi/"+v.Webhook.Token+"?name=Door+open", "", nil); w.Code != 200 {
		t.Fatalf("get webhook: %d", w.Code)
	}
	if e := unifi.ParseWebhook((<-q).Data, "1.2.3.4", m.Received); e.Fields["alarm"] != "Door open" {
		t.Fatalf("%+v", e.Fields)
	}

	// Rotating changes the token; the old one stops working.
	w = call(h, tok, "POST", "/api/settings/data-sources/webhook/rotate", "", nil)
	var v2 dataSourcesView
	json.Unmarshal(w.Body.Bytes(), &v2)
	if v2.Webhook.Token == v.Webhook.Token || v2.Webhook.Token == "" {
		t.Fatal("token not rotated")
	}
	if w := call(h, "", "POST", "/api/webhooks/unifi/"+v.Webhook.Token, "application/json", []byte(`{}`)); w.Code != 404 {
		t.Fatalf("old token accepted: %d", w.Code)
	}
}

func TestDataSourcesValidation(t *testing.T) {
	_, h, tok := testServer(t)
	for _, b := range []string{
		`{"netflow":{"port":514,"retention_days":30},"device_stats":{"interval_seconds":60,"retention_days":90}}`,
		`{"netflow":{"port":2055,"retention_days":0},"device_stats":{"interval_seconds":60,"retention_days":90}}`,
		`{"netflow":{"port":2055,"retention_days":30},"device_stats":{"interval_seconds":5,"retention_days":90}}`,
	} {
		if w := call(h, tok, "PUT", "/api/settings/data-sources", "application/json", []byte(b)); w.Code != 400 {
			t.Errorf("%s: %d", b, w.Code)
		}
	}
}
