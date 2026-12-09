// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/rhisijmuiden/unify-syslog-server/internal/devstats"
	"github.com/rhisijmuiden/unify-syslog-server/internal/netflow"
	"github.com/rhisijmuiden/unify-syslog-server/internal/store"
	"github.com/rhisijmuiden/unify-syslog-server/internal/syslogd"
	"github.com/rhisijmuiden/unify-syslog-server/internal/unifi"
)

// dataSourcesView is the settings page: the settings plus the state of
// every source.
type dataSourcesView struct {
	store.DataSources
	WebhookURL  string           `json:"webhook_url"`
	NetFlowStat *netflow.Status  `json:"netflow_status,omitempty"`
	StatsStat   *devstats.Status `json:"device_stats_status,omitempty"`
	Controllers int              `json:"controllers"`
	Webhooks    uint64           `json:"webhooks_received"`
}

func newWebhookToken() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func (s *Server) dataSourcesView(r *http.Request) dataSourcesView {
	d := s.Meta.DataSources()
	v := dataSourcesView{DataSources: d, Webhooks: s.webhooks.Load()}
	if d.Webhook.Token != "" {
		v.WebhookURL = s.baseURL(r) + "/api/webhooks/unifi/" + d.Webhook.Token
	}
	if s.NetFlow != nil {
		st := s.NetFlow.Status()
		v.NetFlowStat = &st
	}
	ctrls, _ := s.Meta.Controllers()
	for _, c := range ctrls {
		if c.Enabled {
			v.Controllers++
		}
	}
	if s.DevStats != nil {
		st := s.DevStats.Status(ctrls)
		v.StatsStat = &st
	}
	return v
}

func (s *Server) getDataSources(w http.ResponseWriter, r *http.Request) {
	jsonOut(w, s.dataSourcesView(r))
}

func (s *Server) putDataSources(w http.ResponseWriter, r *http.Request) {
	var b store.DataSources
	if err := decode(r, &b); err != nil {
		jerr(w, 400, "invalid request")
		return
	}
	if err := b.Validate(); err != nil {
		jerr(w, 400, err.Error())
		return
	}
	old := s.Meta.DataSources()
	// The token is never set from the browser; it is generated or rotated.
	b.Webhook.Token = old.Webhook.Token
	if b.Webhook.Enabled && b.Webhook.Token == "" {
		tok, err := newWebhookToken()
		if err != nil {
			jerr(w, 500, err.Error())
			return
		}
		b.Webhook.Token = tok
	}
	if b.NetFlow.RetentionDays != old.NetFlow.RetentionDays || b.DeviceStats.RetentionDays != old.DeviceStats.RetentionDays {
		if err := s.Logs.SetExtraRetention(r.Context(), b.NetFlow.RetentionDays, b.DeviceStats.RetentionDays); err != nil {
			jerr(w, 500, "retention: "+err.Error())
			return
		}
	}
	if err := s.Meta.SetSetting("data_sources", b); err != nil {
		jerr(w, 500, err.Error())
		return
	}
	if s.NetFlow != nil && (b.NetFlow.Enabled != old.NetFlow.Enabled || b.NetFlow.Port != old.NetFlow.Port) {
		s.NetFlow.Reload()
	}
	s.audit_(r, "data_sources_settings", fmt.Sprintf("netflow=%t device_stats=%t webhook=%t", b.NetFlow.Enabled, b.DeviceStats.Enabled, b.Webhook.Enabled))
	jsonOut(w, s.dataSourcesView(r))
}

func (s *Server) rotateWebhook(w http.ResponseWriter, r *http.Request) {
	d := s.Meta.DataSources()
	tok, err := newWebhookToken()
	if err != nil {
		jerr(w, 500, err.Error())
		return
	}
	d.Webhook.Token = tok
	if err := s.Meta.SetSetting("data_sources", d); err != nil {
		jerr(w, 500, err.Error())
		return
	}
	s.audit_(r, "webhook_token_rotated", "")
	jsonOut(w, s.dataSourcesView(r))
}

// unifiWebhook receives Alarm Manager webhooks (GET or POST). The secret
// token in the path authenticates the sender, since Alarm Manager cannot
// add headers. The cleaned body is queued as a syslog message, so it is
// parsed, enriched, stored, forwarded and alerted on like any other log.
func (s *Server) unifiWebhook(w http.ResponseWriter, r *http.Request) {
	d := s.Meta.DataSources().Webhook
	tok := chi.URLParam(r, "token")
	if !d.Enabled || d.Token == "" || subtle.ConstantTimeCompare([]byte(tok), []byte(d.Token)) != 1 {
		jerr(w, 404, "not found")
		return
	}
	var body any
	if r.Method == http.MethodPost {
		raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 8<<20))
		if err != nil {
			jerr(w, 413, "body too large")
			return
		}
		if err := json.Unmarshal(raw, &body); err != nil {
			// Not JSON: keep it as text.
			body = map[string]any{"message": strings.TrimSpace(string(raw[:min(len(raw), 4096)]))}
		}
	}
	if body == nil {
		q := map[string]any{}
		for k, v := range r.URL.Query() {
			q[k] = strings.Join(v, ",")
		}
		body = q
	}
	if _, ok := body.(map[string]any); !ok {
		body = map[string]any{"data": body}
	}
	b, err := json.Marshal(unifi.CleanAlarmJSON(body))
	if err != nil || len(b) > 60000 {
		jerr(w, 400, "the webhook body is too large")
		return
	}
	now := time.Now()
	line := "<12>1 " + now.UTC().Format(time.RFC3339Nano) + " - " + unifi.AlarmApp + " - - - " + string(b)
	select {
	case s.Ingest <- syslogd.Message{Data: []byte(line), SourceIP: clientIP(r), Received: now}:
		s.webhooks.Add(1)
		jsonOut(w, map[string]any{"ok": true})
	default:
		jerr(w, 503, "the ingest queue is full")
	}
}

// ---------------------------------------------------------------- flows

func (s *Server) flowQuery(r *http.Request) store.FlowQuery {
	v := r.URL.Query()
	q := store.FlowQuery{IP: strings.TrimSpace(v.Get("ip")), Proto: v.Get("proto"), Country: v.Get("country"),
		Direction: v.Get("direction"), Client: strings.TrimSpace(v.Get("client"))}
	q.Port, _ = strconv.Atoi(v.Get("port"))
	q.Limit, _ = strconv.Atoi(v.Get("limit"))
	q.To, _ = time.Parse(time.RFC3339, v.Get("to"))
	q.From, _ = time.Parse(time.RFC3339, v.Get("from"))
	if q.To.IsZero() {
		q.To = time.Now()
	}
	if q.From.IsZero() {
		q.From = q.To.Add(-24 * time.Hour)
	}
	switch q.Direction {
	case "", "in", "out", "internal", "external":
	default:
		q.Direction = ""
	}
	var sites []string
	if x := v.Get("site"); x != "" {
		sites = strings.Split(x, ",")
	}
	q.Sites = user(r).ScopeSites(sites)
	return q
}

func (s *Server) flowSummary(w http.ResponseWriter, r *http.Request) {
	q := s.flowQuery(r)
	top, _ := strconv.Atoi(r.URL.Query().Get("top"))
	sum, err := s.Logs.FlowSummary(r.Context(), q, top)
	if err != nil {
		jerr(w, 400, err.Error())
		return
	}
	s.auditView(r, "flows_viewed", strings.Join(q.Sites, ","))
	jsonOut(w, sum)
}

func (s *Server) listFlows(w http.ResponseWriter, r *http.Request) {
	rows, err := s.Logs.Flows(r.Context(), s.flowQuery(r))
	if err != nil {
		jerr(w, 400, err.Error())
		return
	}
	jsonOut(w, map[string]any{"rows": rows})
}

// ---------------------------------------------------------------- device statistics

func (s *Server) deviceStats(w http.ResponseWriter, r *http.Request) {
	st, err := s.Logs.LatestDeviceStats(r.Context(), user(r).ScopeSites(nil))
	if err != nil {
		jerr(w, 500, err.Error())
		return
	}
	jsonOut(w, map[string]any{"devices": st, "enabled": s.Meta.DataSources().DeviceStats.Enabled})
}

func (s *Server) deviceStatHistory(w http.ResponseWriter, r *http.Request) {
	// chi hands out the escaped path segment when the client encoded ':'.
	mac, err := url.PathUnescape(chi.URLParam(r, "mac"))
	if err != nil {
		jerr(w, 400, "invalid MAC address")
		return
	}
	mac = strings.ToLower(mac)
	v := r.URL.Query()
	to, _ := time.Parse(time.RFC3339, v.Get("to"))
	from, _ := time.Parse(time.RFC3339, v.Get("from"))
	if to.IsZero() {
		to = time.Now()
	}
	if from.IsZero() || from.After(to) {
		from = to.Add(-24 * time.Hour)
	}
	h, err := s.Logs.DeviceStatHistory(r.Context(), mac, from, to)
	if err != nil {
		jerr(w, 500, err.Error())
		return
	}
	u := user(r)
	out := h[:0]
	for _, x := range h {
		if u.SiteAllowed(x.Site) {
			out = append(out, x)
		}
	}
	jsonOut(w, map[string]any{"samples": out})
}

func (s *Server) latestDeviceStats(ctx context.Context) ([]store.DeviceStat, error) {
	if s.Logs == nil {
		return nil, nil
	}
	return s.Logs.LatestDeviceStats(ctx, nil)
}
