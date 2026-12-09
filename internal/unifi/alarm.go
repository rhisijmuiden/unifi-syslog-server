// SPDX-License-Identifier: AGPL-3.0-or-later

package unifi

import (
	"encoding/json"
	"sort"
	"strconv"
	"strings"
	"time"
)

// AlarmApp is the syslog app name under which Alarm Manager webhooks are
// queued; the message is the (cleaned) JSON body.
const AlarmApp = "unifi-alarm-manager"

// protectTriggers are Alarm Manager trigger keys of Protect detections.
var protectTriggers = map[string]bool{
	"person": true, "vehicle": true, "animal": true, "package": true, "licenseplate": true, "license_plate": true, "face": true,
	"motion": true, "ring": true, "doorbell": true, "audio": true, "smoke": true, "co": true, "glass_break": true, "baby_cry": true,
	"speak": true, "bark": true, "car_alarm": true, "car_horn": true, "siren": true, "line_crossed": true, "loiter": true, "tamper": true,
}

// parseAlarmWebhook reads the JSON an Alarm Manager webhook sends, e.g.
//
//	{"alarm":{"name":"Front door person","sources":[{"device":"F4E2C6...","type":"include"}],
//	  "triggers":[{"key":"person","device":"F4E2C6...","eventId":"..."}],"eventPath":"/protect/..."},"timestamp":1733770000000}
//
// The format differs between Protect, Network and Access and between
// versions, so every field is optional.
func parseAlarmWebhook(e *Event, msg string) {
	e.App = AlarmApp
	e.Action = "alert"
	e.Severity = min(e.Severity, 4)
	var body map[string]any
	if err := json.Unmarshal([]byte(msg), &body); err != nil {
		e.Category = CatSystem
		e.EventType = "alarm"
		return
	}
	alarm, _ := body["alarm"].(map[string]any)
	if alarm == nil {
		alarm = body
	}
	name := firstStr(alarm, "name", "title", "alarmName", "alarm_name", "event", "message", "text")
	if name == "" {
		name = firstStr(body, "name", "title", "event", "message")
	}
	var keys, devices []string
	seen := map[string]bool{}
	add := func(l *[]string, v string) {
		if v != "" && !seen[v] {
			seen[v] = true
			*l = append(*l, v)
		}
	}
	for _, t := range list(alarm["triggers"]) {
		add(&keys, firstStr(t, "key", "type", "trigger"))
		add(&devices, firstStr(t, "device", "deviceId", "mac"))
		if id := firstStr(t, "eventId", "event_id"); id != "" {
			e.set("event_id", id)
		}
		if z := firstStr(t, "zones", "zone"); z != "" {
			e.set("zone", z)
		}
	}
	for _, s := range list(alarm["sources"]) {
		add(&devices, firstStr(s, "device", "deviceId", "mac"))
	}
	for _, c := range list(alarm["conditions"]) {
		if cond, ok := c["condition"].(map[string]any); ok {
			add(&keys, firstStr(cond, "source", "type"))
		}
	}
	sort.Strings(keys)
	e.set("alarm", name)
	e.set("triggers", strings.Join(keys, ","))
	e.set("devices", strings.Join(devices, ","))
	e.set("link", firstStr(alarm, "eventLocalLink", "eventPath", "link", "url"))
	// The device of an alarm is usually a camera or reader; it stays a field,
	// so it does not appear as a syslog sender in the device inventory.
	if len(devices) == 1 && len(devices[0]) == 12 {
		e.set("device_mac", macColons(devices[0]))
	}
	if ts := firstNum(body, "timestamp", "ts", "time"); ts > 1e12 {
		t := time.UnixMilli(int64(ts))
		if d := t.Sub(e.Received); d < MaxClockSkew && d > -MaxClockSkew {
			e.TS = t.UTC()
		}
	}

	e.Category = ""
	for _, k := range keys {
		if protectTriggers[strings.ToLower(k)] {
			e.Category = CatProtect
			e.EventType = slug(k) + "_detected"
			if k == "ring" || k == "doorbell" {
				e.EventType = "doorbell_ring"
			} else if k == "motion" {
				e.EventType = "motion"
			}
			break
		}
	}
	l := strings.ToLower(name + " " + strings.Join(keys, " "))
	if e.Category == "" {
		switch {
		case strings.Contains(l, "door") && (strings.Contains(l, "unlock") || strings.Contains(l, "access") || strings.Contains(l, "open")),
			strings.Contains(l, "nfc") || strings.Contains(l, "reader") || strings.Contains(l, "badge"):
			e.Category = CatAccess
		default:
			e.Category = cefCategory("", l, name)
			if e.Category == CatSystem {
				e.Category = CatDevice
			}
		}
		e.EventType = first(slug(name), "alarm")
	}
	parts := []string{"Alarm"}
	if name != "" {
		parts = append(parts, name)
	}
	m := strings.Join(parts, ": ")
	if len(keys) > 0 {
		m += " (" + strings.Join(keys, ", ") + ")"
	}
	e.Message = m
}

func list(v any) []map[string]any {
	a, _ := v.([]any)
	var out []map[string]any
	for _, x := range a {
		if m, ok := x.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func firstStr(m map[string]any, keys ...string) string {
	for _, k := range keys {
		switch v := m[k].(type) {
		case string:
			if v = strings.TrimSpace(v); v != "" {
				return v
			}
		case []any:
			var s []string
			for _, x := range v {
				if str, ok := x.(string); ok && str != "" {
					s = append(s, str)
				}
			}
			if len(s) > 0 {
				return strings.Join(s, ",")
			}
		}
	}
	return ""
}

func firstNum(m map[string]any, keys ...string) float64 {
	for _, k := range keys {
		switch v := m[k].(type) {
		case float64:
			return v
		case string:
			if f, err := strconv.ParseFloat(v, 64); err == nil {
				return f
			}
		}
	}
	return 0
}

func macColons(s string) string {
	s = strings.ToLower(s)
	for _, c := range s {
		if !strings.ContainsRune("0123456789abcdef", c) {
			return ""
		}
	}
	var b strings.Builder
	for i := 0; i < 12; i += 2 {
		if i > 0 {
			b.WriteByte(':')
		}
		b.WriteString(s[i : i+2])
	}
	return b.String()
}

// CleanAlarmJSON drops inline images (thumbnails as data: URIs) and other
// very long strings from a webhook body, so a log line stays small.
func CleanAlarmJSON(v any) any {
	switch x := v.(type) {
	case map[string]any:
		for k, val := range x {
			if s, ok := val.(string); ok && (strings.HasPrefix(s, "data:") || len(s) > 2048) {
				delete(x, k)
				continue
			}
			x[k] = CleanAlarmJSON(val)
		}
	case []any:
		for i := range x {
			x[i] = CleanAlarmJSON(x[i])
		}
	}
	return v
}
