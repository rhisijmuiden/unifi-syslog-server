// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"context"
	"fmt"
	"net/netip"
	"strings"
	"time"
)

// DataSources are the extra UniFi data sources next to syslog: NetFlow /
// IPFIX, device statistics from the UniFi API and Alarm Manager webhooks.
type DataSources struct {
	NetFlow     NetFlowSettings     `json:"netflow"`
	DeviceStats DeviceStatsSettings `json:"device_stats"`
	Webhook     WebhookSettings     `json:"webhook"`
}

type NetFlowSettings struct {
	Enabled bool `json:"enabled"`
	// Port is the UDP port of the collector (2055 by default).
	Port          int `json:"port"`
	RetentionDays int `json:"retention_days"`
}

type DeviceStatsSettings struct {
	Enabled         bool `json:"enabled"`
	IntervalSeconds int  `json:"interval_seconds"`
	RetentionDays   int  `json:"retention_days"`
}

type WebhookSettings struct {
	Enabled bool `json:"enabled"`
	// Token is the secret part of the webhook URL.
	Token string `json:"token"`
}

const (
	DefaultFlowPort      = 2055
	DefaultFlowRetention = 30
	DefaultStatsInterval = 60
	DefaultStatsRetain   = 90
)

func (m *Meta) DataSources() DataSources {
	var d DataSources
	m.GetSetting("data_sources", &d)
	if d.NetFlow.Port == 0 {
		d.NetFlow.Port = DefaultFlowPort
	}
	if d.NetFlow.RetentionDays == 0 {
		d.NetFlow.RetentionDays = DefaultFlowRetention
	}
	if d.DeviceStats.IntervalSeconds == 0 {
		d.DeviceStats.IntervalSeconds = DefaultStatsInterval
	}
	if d.DeviceStats.RetentionDays == 0 {
		d.DeviceStats.RetentionDays = DefaultStatsRetain
	}
	return d
}

func (d *DataSources) Validate() error {
	if d.NetFlow.Port < 1 || d.NetFlow.Port > 65535 {
		return fmt.Errorf("the NetFlow port must be between 1 and 65535")
	}
	if d.NetFlow.Port == 514 {
		return fmt.Errorf("port 514 is the syslog port")
	}
	if d.NetFlow.RetentionDays < 1 || d.NetFlow.RetentionDays > 3650 || d.DeviceStats.RetentionDays < 1 || d.DeviceStats.RetentionDays > 3650 {
		return fmt.Errorf("retention must be between 1 and 3650 days")
	}
	if d.DeviceStats.IntervalSeconds < 30 || d.DeviceStats.IntervalSeconds > 3600 {
		return fmt.Errorf("the statistics interval must be between 30 seconds and 1 hour")
	}
	return nil
}

// ---------------------------------------------------------------- flows

const flowColumns = `ts DateTime64(3, 'UTC') CODEC(Delta, ZSTD(1)),
			start DateTime64(3, 'UTC') CODEC(Delta, ZSTD(1)),
			exporter LowCardinality(String),
			site LowCardinality(String),
			src_ip String CODEC(ZSTD(1)),
			dst_ip String CODEC(ZSTD(1)),
			src_port UInt16,
			dst_port UInt16,
			proto LowCardinality(String),
			tcp_flags UInt8,
			bytes UInt64 CODEC(T64, ZSTD(1)),
			packets UInt64 CODEC(T64, ZSTD(1)),
			sampling UInt32,
			in_if UInt32,
			out_if UInt32,
			vlan UInt16,
			direction LowCardinality(String),
			client_ip String CODEC(ZSTD(1)),
			client_mac String CODEC(ZSTD(1)),
			client_name String CODEC(ZSTD(1)),
			remote_ip String CODEC(ZSTD(1)),
			remote_port UInt16,
			remote_country LowCardinality(String),
			remote_asn UInt32,
			remote_org LowCardinality(String),
			nat_ip String CODEC(ZSTD(1)),
			INDEX idx_client client_ip TYPE bloom_filter(0.01) GRANULARITY 4,
			INDEX idx_remote remote_ip TYPE bloom_filter(0.01) GRANULARITY 4,
			INDEX idx_rport remote_port TYPE set(1000) GRANULARITY 4`

const deviceStatColumns = `ts DateTime('UTC') CODEC(Delta, ZSTD(1)),
			site LowCardinality(String),
			device_mac LowCardinality(String),
			device_name LowCardinality(String),
			model LowCardinality(String),
			uptime UInt64,
			cpu Float32,
			mem Float32,
			load1 Float32,
			load5 Float32,
			load15 Float32,
			tx_bps UInt64,
			rx_bps UInt64,
			radio_retries Map(LowCardinality(String), Float32)`

// extraSchema creates the flow and device statistics tables; see schema.
func (l *Logs) extraSchema(on, engine string) []string {
	out := []string{
		`CREATE TABLE IF NOT EXISTS ` + l.local("flows") + on + ` (
			` + flowColumns + `
		) ENGINE = ` + engine + `
		PARTITION BY toYYYYMMDD(ts)
		ORDER BY (site, ts)
		TTL toDateTime(ts) + INTERVAL ` + fmt.Sprint(DefaultFlowRetention) + ` DAY DELETE
		SETTINGS index_granularity = 8192, ttl_only_drop_parts = 1`,
		`CREATE TABLE IF NOT EXISTS ` + l.local("device_stats") + on + ` (
			` + deviceStatColumns + `
		) ENGINE = ` + engine + `
		PARTITION BY toYYYYMM(ts)
		ORDER BY (site, device_mac, ts)
		TTL ts + INTERVAL ` + fmt.Sprint(DefaultStatsRetain) + ` DAY DELETE
		SETTINGS ttl_only_drop_parts = 1`,
	}
	if l.cluster != "" {
		for _, t := range []string{"flows", "device_stats"} {
			out = append(out, `CREATE TABLE IF NOT EXISTS `+l.t(t)+on+` AS `+l.local(t)+
				` ENGINE = Distributed('`+l.cluster+`', '`+l.db+`', '`+t+`_local', rand())`)
		}
	}
	return out
}

// SetExtraRetention changes how long flows and device statistics are kept.
func (l *Logs) SetExtraRetention(ctx context.Context, flowDays, statDays int) error {
	if flowDays < 1 || flowDays > 3650 || statDays < 1 || statDays > 3650 {
		return fmt.Errorf("retention must be between 1 and 3650 days")
	}
	if err := l.Conn.Exec(ctx, fmt.Sprintf("ALTER TABLE %s%s MODIFY TTL toDateTime(ts) + INTERVAL %d DAY DELETE", l.local("flows"), l.onCluster(), flowDays)); err != nil {
		return err
	}
	return l.Conn.Exec(ctx, fmt.Sprintf("ALTER TABLE %s%s MODIFY TTL ts + INTERVAL %d DAY DELETE", l.local("device_stats"), l.onCluster(), statDays))
}

// FlowRow is one stored flow.
type FlowRow struct {
	TS            time.Time `json:"ts"`
	Start         time.Time `json:"start"`
	Exporter      string    `json:"exporter"`
	Site          string    `json:"site"`
	SrcIP         string    `json:"src_ip"`
	DstIP         string    `json:"dst_ip"`
	SrcPort       uint16    `json:"src_port"`
	DstPort       uint16    `json:"dst_port"`
	Proto         string    `json:"proto"`
	TCPFlags      uint8     `json:"tcp_flags"`
	Bytes         uint64    `json:"bytes"`
	Packets       uint64    `json:"packets"`
	Sampling      uint32    `json:"sampling"`
	InIf          uint32    `json:"in_if"`
	OutIf         uint32    `json:"out_if"`
	VLAN          uint16    `json:"vlan"`
	Direction     string    `json:"direction"`
	ClientIP      string    `json:"client_ip"`
	ClientMAC     string    `json:"client_mac"`
	ClientName    string    `json:"client_name"`
	RemoteIP      string    `json:"remote_ip"`
	RemotePort    uint16    `json:"remote_port"`
	RemoteCountry string    `json:"remote_country"`
	RemoteASN     uint32    `json:"remote_asn"`
	RemoteOrg     string    `json:"remote_org"`
	NATIP         string    `json:"nat_ip"`
}

const flowCols = `ts, start, exporter, site, src_ip, dst_ip, src_port, dst_port, proto, tcp_flags, bytes, packets, sampling,
	in_if, out_if, vlan, direction, client_ip, client_mac, client_name, remote_ip, remote_port, remote_country, remote_asn, remote_org, nat_ip`

func (l *Logs) InsertFlows(ctx context.Context, rows []FlowRow) error {
	b, err := l.Conn.PrepareBatch(ctx, "INSERT INTO "+l.t("flows")+" ("+flowCols+")")
	if err != nil {
		return err
	}
	for _, r := range rows {
		if err := b.Append(r.TS, r.Start, r.Exporter, r.Site, r.SrcIP, r.DstIP, r.SrcPort, r.DstPort, r.Proto, r.TCPFlags, r.Bytes, r.Packets, r.Sampling,
			r.InIf, r.OutIf, r.VLAN, r.Direction, r.ClientIP, r.ClientMAC, r.ClientName, r.RemoteIP, r.RemotePort, r.RemoteCountry, r.RemoteASN, r.RemoteOrg, r.NATIP); err != nil {
			b.Abort()
			return err
		}
	}
	return b.Send()
}

// FlowQuery filters flows. Empty fields match everything.
type FlowQuery struct {
	From, To  time.Time
	Sites     []string
	IP        string // client or remote address
	Port      int    // remote port
	Proto     string
	Country   string
	Direction string
	Client    string // client name, IP or MAC
	Limit     int
}

func (q FlowQuery) where() (string, []any, error) {
	w := []string{"ts >= ?", "ts <= ?"}
	args := []any{q.From, q.To}
	if len(q.Sites) > 0 {
		w = append(w, "site IN ?")
		args = append(args, q.Sites)
	}
	if q.IP != "" {
		if _, err := netip.ParseAddr(q.IP); err != nil {
			return "", nil, fmt.Errorf("invalid IP address %q", q.IP)
		}
		w = append(w, "(client_ip = ? OR remote_ip = ?)")
		args = append(args, q.IP, q.IP)
	}
	if q.Port > 0 {
		w = append(w, "remote_port = ?")
		args = append(args, uint16(q.Port))
	}
	if q.Proto != "" {
		w = append(w, "proto = ?")
		args = append(args, strings.ToLower(q.Proto))
	}
	if q.Country != "" {
		w = append(w, "remote_country = ?")
		args = append(args, strings.ToUpper(q.Country))
	}
	if q.Direction != "" {
		w = append(w, "direction = ?")
		args = append(args, q.Direction)
	}
	if q.Client != "" {
		w = append(w, "(client_ip = ? OR client_mac = ? OR positionCaseInsensitive(client_name, ?) > 0)")
		args = append(args, q.Client, strings.ToLower(q.Client), q.Client)
	}
	return strings.Join(w, " AND "), args, nil
}

func (l *Logs) Flows(ctx context.Context, q FlowQuery) ([]FlowRow, error) {
	if q.Limit <= 0 || q.Limit > 2000 {
		q.Limit = 200
	}
	w, args, err := q.where()
	if err != nil {
		return nil, err
	}
	rows, err := l.Conn.Query(ctx, fmt.Sprintf("SELECT %s FROM %s WHERE %s ORDER BY ts DESC LIMIT %d", flowCols, l.t("flows"), w, q.Limit), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []FlowRow{}
	for rows.Next() {
		var r FlowRow
		if err := rows.Scan(&r.TS, &r.Start, &r.Exporter, &r.Site, &r.SrcIP, &r.DstIP, &r.SrcPort, &r.DstPort, &r.Proto, &r.TCPFlags, &r.Bytes, &r.Packets, &r.Sampling,
			&r.InIf, &r.OutIf, &r.VLAN, &r.Direction, &r.ClientIP, &r.ClientMAC, &r.ClientName, &r.RemoteIP, &r.RemotePort, &r.RemoteCountry, &r.RemoteASN, &r.RemoteOrg, &r.NATIP); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

type FlowTop struct {
	Key     string `json:"key"`
	Label   string `json:"label,omitempty"`
	Extra   string `json:"extra,omitempty"`
	Bytes   uint64 `json:"bytes"`
	Packets uint64 `json:"packets"`
	Flows   uint64 `json:"flows"`
}

type FlowPoint struct {
	T   time.Time `json:"t"`
	In  uint64    `json:"in"`
	Out uint64    `json:"out"`
}

type FlowSummary struct {
	Bytes     uint64      `json:"bytes"`
	Packets   uint64      `json:"packets"`
	Flows     uint64      `json:"flows"`
	Step      int         `json:"step"`
	Series    []FlowPoint `json:"series"`
	Clients   []FlowTop   `json:"clients"`
	Remotes   []FlowTop   `json:"remotes"`
	Ports     []FlowTop   `json:"ports"`
	Countries []FlowTop   `json:"countries"`
	Orgs      []FlowTop   `json:"orgs"`
}

// FlowSummary returns totals, traffic over time and the top lists.
func (l *Logs) FlowSummary(ctx context.Context, q FlowQuery, top int) (*FlowSummary, error) {
	if top <= 0 || top > 100 {
		top = 10
	}
	w, args, err := q.where()
	if err != nil {
		return nil, err
	}
	s := &FlowSummary{Series: []FlowPoint{}}
	t := l.t("flows")
	if err := l.Conn.QueryRow(ctx, "SELECT sum(bytes), sum(packets), count() FROM "+t+" WHERE "+w, args...).Scan(&s.Bytes, &s.Packets, &s.Flows); err != nil {
		return nil, err
	}
	s.Step = BucketSeconds(q.From, q.To)
	rows, err := l.Conn.Query(ctx, fmt.Sprintf(`SELECT toStartOfInterval(ts, INTERVAL %d SECOND) AS b,
		sumIf(bytes, direction = 'in'), sumIf(bytes, direction != 'in') FROM %s WHERE %s GROUP BY b ORDER BY b`, s.Step, t, w), args...)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var p FlowPoint
		if err := rows.Scan(&p.T, &p.In, &p.Out); err != nil {
			rows.Close()
			return nil, err
		}
		s.Series = append(s.Series, p)
	}
	rows.Close()
	tops := []struct {
		dst   *[]FlowTop
		key   string
		label string
		extra string
		cond  string
	}{
		{&s.Clients, "client_ip", "anyIf(client_name, client_name != '')", "anyIf(client_mac, client_mac != '')", "client_ip != ''"},
		{&s.Remotes, "remote_ip", "anyIf(remote_org, remote_org != '')", "anyIf(remote_country, remote_country != '')", "remote_ip != ''"},
		{&s.Ports, "concat(toString(remote_port), '/', toString(proto))", "''", "''", "remote_port != 0"},
		{&s.Countries, "remote_country", "''", "''", "remote_country != ''"},
		{&s.Orgs, "remote_org", "''", "''", "remote_org != ''"},
	}
	for _, x := range tops {
		q := fmt.Sprintf("SELECT %s AS k, %s, %s, sum(bytes) AS tb, sum(packets), count() FROM %s WHERE %s AND %s GROUP BY k ORDER BY tb DESC LIMIT %d",
			x.key, x.label, x.extra, t, w, x.cond, top)
		rows, err := l.Conn.Query(ctx, q, args...)
		if err != nil {
			return nil, err
		}
		*x.dst = []FlowTop{}
		for rows.Next() {
			var r FlowTop
			if err := rows.Scan(&r.Key, &r.Label, &r.Extra, &r.Bytes, &r.Packets, &r.Flows); err != nil {
				rows.Close()
				return nil, err
			}
			*x.dst = append(*x.dst, r)
		}
		rows.Close()
	}
	return s, nil
}

// FlowsLastReceived is the time of the newest stored flow.
func (l *Logs) FlowsLastReceived(ctx context.Context) (time.Time, uint64, error) {
	var t time.Time
	var n uint64
	err := l.Conn.QueryRow(ctx, "SELECT max(ts), countIf(ts > now() - INTERVAL 1 HOUR) FROM "+l.t("flows")+" WHERE ts > now() - INTERVAL 1 DAY").Scan(&t, &n)
	return t, n, err
}

// ---------------------------------------------------------------- device statistics

type DeviceStat struct {
	TS           time.Time          `json:"ts"`
	Site         string             `json:"site"`
	DeviceMAC    string             `json:"device_mac"`
	DeviceName   string             `json:"device_name"`
	Model        string             `json:"model"`
	Uptime       uint64             `json:"uptime"`
	CPU          float32            `json:"cpu"`
	Mem          float32            `json:"mem"`
	Load1        float32            `json:"load1"`
	Load5        float32            `json:"load5"`
	Load15       float32            `json:"load15"`
	TxBps        uint64             `json:"tx_bps"`
	RxBps        uint64             `json:"rx_bps"`
	RadioRetries map[string]float32 `json:"radio_retries"`
}

const statCols = `ts, site, device_mac, device_name, model, uptime, cpu, mem, load1, load5, load15, tx_bps, rx_bps, radio_retries`

func (l *Logs) InsertDeviceStats(ctx context.Context, st []DeviceStat) error {
	if len(st) == 0 {
		return nil
	}
	b, err := l.Conn.PrepareBatch(ctx, "INSERT INTO "+l.t("device_stats")+" ("+statCols+")")
	if err != nil {
		return err
	}
	for _, s := range st {
		rr := s.RadioRetries
		if rr == nil {
			rr = map[string]float32{}
		}
		if err := b.Append(s.TS, s.Site, s.DeviceMAC, s.DeviceName, s.Model, s.Uptime, s.CPU, s.Mem, s.Load1, s.Load5, s.Load15, s.TxBps, s.RxBps, rr); err != nil {
			b.Abort()
			return err
		}
	}
	return b.Send()
}

func scanStats(rows interface {
	Next() bool
	Scan(...any) error
}) ([]DeviceStat, error) {
	out := []DeviceStat{}
	for rows.Next() {
		var s DeviceStat
		if err := rows.Scan(&s.TS, &s.Site, &s.DeviceMAC, &s.DeviceName, &s.Model, &s.Uptime, &s.CPU, &s.Mem, &s.Load1, &s.Load5, &s.Load15, &s.TxBps, &s.RxBps, &s.RadioRetries); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, nil
}

// LatestDeviceStats returns the newest sample of every device seen in the
// last hour.
func (l *Logs) LatestDeviceStats(ctx context.Context, sites []string) ([]DeviceStat, error) {
	w, args := "ts > now() - INTERVAL 1 HOUR", []any{}
	if len(sites) > 0 {
		w += " AND site IN ?"
		args = append(args, sites)
	}
	rows, err := l.Conn.Query(ctx, fmt.Sprintf(`SELECT max(ts), argMax(site, ts), device_mac, argMax(device_name, ts), argMax(model, ts), argMax(uptime, ts),
		argMax(cpu, ts), argMax(mem, ts), argMax(load1, ts), argMax(load5, ts), argMax(load15, ts), argMax(tx_bps, ts), argMax(rx_bps, ts), argMax(radio_retries, ts)
		FROM %s WHERE %s GROUP BY device_mac ORDER BY device_mac`, l.t("device_stats"), w), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanStats(rows)
}

// DeviceStatHistory returns the samples of one device, averaged per step.
// DeviceStatHistory returns averaged samples of one device. sites limits
// the result to those sites; empty means all.
func (l *Logs) DeviceStatHistory(ctx context.Context, mac string, sites []string, from, to time.Time) ([]DeviceStat, error) {
	step := max(60, BucketSeconds(from, to))
	w, args := "device_mac = ? AND ts >= ? AND ts <= ?", []any{strings.ToLower(mac), from, to}
	if len(sites) > 0 {
		w += " AND site IN ?"
		args = append(args, sites)
	}
	rows, err := l.Conn.Query(ctx, fmt.Sprintf(`SELECT toStartOfInterval(ts, INTERVAL %d SECOND) AS b, any(site), device_mac, any(device_name), any(model), max(uptime),
		toFloat32(avg(cpu)), toFloat32(avg(mem)), toFloat32(avg(load1)), toFloat32(avg(load5)), toFloat32(avg(load15)), toUInt64(avg(tx_bps)), toUInt64(avg(rx_bps)), CAST(map(), 'Map(LowCardinality(String), Float32)')
		FROM %s WHERE %s GROUP BY b, device_mac ORDER BY b`, step, l.t("device_stats"), w), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out, err := scanStats(rows)
	if err != nil {
		return nil, err
	}
	for i := range out {
		out[i].RadioRetries = nil
	}
	return out, nil
}
