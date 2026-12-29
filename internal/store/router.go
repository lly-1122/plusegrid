package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// RouterCoreCPU holds per-core utilization and softirq percentage.
type RouterCoreCPU struct {
	CPU        string  `json:"cpu"`
	UsagePct   float64 `json:"usage_pct"`
	UserPct    float64 `json:"user_pct"`
	SystemPct  float64 `json:"system_pct"`
	IRQpct     float64 `json:"irq_pct"`
	SoftIRQPct float64 `json:"softirq_pct"`
}

// RouterCampusGuards holds campus anti-detection & dual-layer auth booleans on the main gateway.
type RouterCampusGuards struct {
	UA3FUp              bool   `json:"ua3f_up"`
	UA3FTCEBPFUp        bool   `json:"ua3f_tc_ebpf_up"`
	TTLHL128OK          bool   `json:"ttl_hl_128_ok"`
	TTLRewritePackets   uint64 `json:"ttl_rewrite_packets,omitempty"`
	HLRewritePackets    uint64 `json:"hl_rewrite_packets,omitempty"`
	Wan6KeepaliveOK     bool   `json:"wan6_keepalive_ok"`
	Wan6FailCount       int    `json:"wan6_fail_count"`
	CampusAuthOK        bool   `json:"campus_auth_ok"`
	DevicesTrackedCount int    `json:"devices_tracked_count"`
}

// RouterDeviceTraffic holds per-LAN-device cumulative & instantaneous throughput counters.
type RouterDeviceTraffic struct {
	MAC          string  `json:"mac"`
	IP           string  `json:"ip"`
	Name         string  `json:"name"`
	RxBytesTotal uint64  `json:"rx_bytes_total"`
	TxBytesTotal uint64  `json:"tx_bytes_total"`
	RxBPS        float64 `json:"rx_bps"`
	TxBPS        float64 `json:"tx_bps"`
}

// RouterWifiRadio holds 5G Wi-Fi AP radio state.
type RouterWifiRadio struct {
	Device       string `json:"device"`
	SSID         string `json:"ssid"`
	HWMode       string `json:"hwmode"`
	HTMode       string `json:"htmode"`
	Up           bool   `json:"up"`
	Channel      int    `json:"channel"`
	FrequencyMHz int    `json:"frequency_mhz"`
	NoiseDBM     int    `json:"noise_dbm"`
	TxPowerDBM   int    `json:"txpower_dbm"`
	ClientsCount int    `json:"clients_count"`
}

// RouterWifiStation holds per-client 5G Wi-Fi signal and link-rate telemetry.
type RouterWifiStation struct {
	Device       string  `json:"device"`
	MAC          string  `json:"mac"`
	Name         string  `json:"name,omitempty"`
	SignalDBM    int     `json:"signal_dbm"`
	SignalAvgDBM int     `json:"signal_avg_dbm"`
	NoiseDBM     int     `json:"noise_dbm"`
	TxBitrateBPS float64 `json:"tx_bitrate_bps"`
	RxBitrateBPS float64 `json:"rx_bitrate_bps"`
	RxBytesTotal uint64  `json:"rx_bytes_total"`
	TxBytesTotal uint64  `json:"tx_bytes_total"`
	RxBPS        float64 `json:"rx_bps"`
	TxBPS        float64 `json:"tx_bps"`
	ConnectedSec int64   `json:"connected_sec"`
	InactiveMS   int64   `json:"inactive_ms"`
}

// RouterSnapshotPayload is persisted inside router_latest_snapshot.snapshot_json.
type RouterSnapshotPayload struct {
	WanInterface      string                `json:"wan_interface,omitempty"`
	TempC             float64               `json:"temp_c,omitempty"`
	Cores             []RouterCoreCPU       `json:"cores,omitempty"`
	CampusGuards      *RouterCampusGuards   `json:"campus_guards,omitempty"`
	Devices           []RouterDeviceTraffic `json:"devices,omitempty"`
	WifiRadios        []RouterWifiRadio     `json:"wifi_radios,omitempty"`
	WifiStations      []RouterWifiStation   `json:"wifi_stations,omitempty"`
	ConntrackLANTotal int                   `json:"conntrack_lan_total,omitempty"`
	ConntrackHosts    []RouterConntrackHost `json:"conntrack_hosts,omitempty"`
}

// RouterSnapshot represents the latest scraped Prometheus/router snapshot for a host.
type RouterSnapshot struct {
	HostID           string                `json:"host_id"`
	TS               int64                 `json:"ts"`
	Role             string                `json:"role"` // gateway | ap | generic
	ScrapeMS         int64                 `json:"scrape_ms"`
	ScrapeError      string                `json:"scrape_error,omitempty"`
	CPUSoftIRQPct    float64               `json:"cpu_softirq_pct"`
	CPU0SoftIRQPct   float64               `json:"cpu0_softirq_pct"`
	CPU1SoftIRQPct   float64               `json:"cpu1_softirq_pct"`
	MemAvailBytes    uint64                `json:"mem_avail_bytes"`
	ConntrackEntries int                   `json:"conntrack_entries"`
	ConntrackLimit   int                   `json:"conntrack_limit"`
	HasCampusGuards  bool                  `json:"has_campus_guards"`
	UA3FUp           int                   `json:"ua3f_up"` // -1 N/A, 0 down, 1 ok
	UA3FTCEBPFUp     int                   `json:"ua3f_tc_ebpf_up"`
	TTLHL128OK       int                   `json:"ttl_hl_128_ok"`
	Wan6KeepaliveOK  int                   `json:"wan6_keepalive_ok"`
	Wan6FailCount    int                   `json:"wan6_fail_count"`
	CampusAuthOK     int                   `json:"campus_auth_ok"`
	WifiClientsCount int                   `json:"wifi_clients_count"`
	WifiRadioUp      int                   `json:"wifi_radio_up"`
	Payload          RouterSnapshotPayload `json:"payload"`
}

// ToSummary extracts a compact RouterSummary for list endpoints and health classification.
func (rs *RouterSnapshot) ToSummary() *RouterSummary {
	if rs == nil {
		return nil
	}
	guardsOK := true
	if rs.HasCampusGuards {
		if rs.UA3FUp == 0 || rs.TTLHL128OK == 0 || rs.Wan6KeepaliveOK == 0 || rs.CampusAuthOK == 0 {
			guardsOK = false
		}
	}
	var ctTop *RouterConntrackHost
	for i := range rs.Payload.ConntrackHosts {
		h := rs.Payload.ConntrackHosts[i]
		if h.MAC == "_other" || h.Entries <= 0 {
			continue
		}
		if ctTop == nil || h.Entries > ctTop.Entries {
			cp := h
			ctTop = &cp
		}
	}
	return &RouterSummary{
		TS:               rs.TS,
		Role:             rs.Role,
		ScrapeMS:         rs.ScrapeMS,
		ScrapeError:      rs.ScrapeError,
		CPUSoftIRQPct:    rs.CPUSoftIRQPct,
		CPU0SoftIRQPct:   rs.CPU0SoftIRQPct,
		CPU1SoftIRQPct:   rs.CPU1SoftIRQPct,
		MemAvailBytes:    rs.MemAvailBytes,
		ConntrackEntries: rs.ConntrackEntries,
		ConntrackLimit:   rs.ConntrackLimit,
		ConntrackTop:     ctTop,
		HasCampusGuards:  rs.HasCampusGuards,
		GuardsOK:         guardsOK,
		UA3FUp:           rs.UA3FUp,
		TTLHL128OK:       rs.TTLHL128OK,
		Wan6KeepaliveOK:  rs.Wan6KeepaliveOK,
		CampusAuthOK:     rs.CampusAuthOK,
		WifiRadioUp:      rs.WifiRadioUp,
		WifiClientsCount: rs.WifiClientsCount,
	}
}

// RouterMetricPoint represents one historical router telemetry sample in router_metrics_raw.
type RouterMetricPoint struct {
	HostID           string  `json:"host_id,omitempty"`
	TS               int64   `json:"ts"`
	CPU0Pct          float64 `json:"cpu0_pct"`
	CPU1Pct          float64 `json:"cpu1_pct"`
	CPU0SoftIRQPct   float64 `json:"cpu0_softirq_pct"`
	CPU1SoftIRQPct   float64 `json:"cpu1_softirq_pct"`
	ConntrackEntries int     `json:"conntrack_entries"`
	ConntrackLimit   int     `json:"conntrack_limit"`
	WifiClientsCount int     `json:"wifi_clients_count"`
	WifiAvgSignalDBM float64 `json:"wifi_avg_signal_dbm"`
	WifiMinSignalDBM float64 `json:"wifi_min_signal_dbm"`
	TempC            float64 `json:"temp_c"`
	MemAvailBytes    uint64  `json:"mem_avail_bytes,omitempty"`
	GuardsOK         int     `json:"guards_ok,omitempty"`     // -1 N/A, 0 degraded, 1 all ok
	WifiRadioUp      int     `json:"wifi_radio_up,omitempty"` // -1 N/A, 0 down, 1 up
}

// RouterHourlyPoint represents one 1-hour aggregated bucket in router_metrics_1h (retained for 365d).
type RouterHourlyPoint struct {
	HostID              string  `json:"host_id,omitempty"`
	BucketTS            int64   `json:"bucket_ts"`
	Samples             int     `json:"samples"`
	CPU0SoftIRQAvg      float64 `json:"cpu0_softirq_avg"`
	CPU0SoftIRQMax      float64 `json:"cpu0_softirq_max"`
	CPU1SoftIRQAvg      float64 `json:"cpu1_softirq_avg"`
	CPU1SoftIRQMax      float64 `json:"cpu1_softirq_max"`
	ConntrackAvg        float64 `json:"conntrack_avg"`
	ConntrackP95        float64 `json:"conntrack_p95"`
	ConntrackMax        int     `json:"conntrack_max"`
	ConntrackLimit      int     `json:"conntrack_limit"`
	MemAvailMinBytes    uint64  `json:"mem_avail_min_bytes"`
	GuardsSamples       int     `json:"guards_samples"`
	GuardsOKSamples     int     `json:"guards_ok_samples"`
	WifiRadioSamples    int     `json:"wifi_radio_samples"`
	WifiRadioUpSamples  int     `json:"wifi_radio_up_samples"`
	WifiClientsAvg      float64 `json:"wifi_clients_avg"`
	WifiClientsMax      int     `json:"wifi_clients_max"`
	WifiSignalMedianDBM float64 `json:"wifi_signal_median_dbm"`
	WifiSignalMinDBM    float64 `json:"wifi_signal_min_dbm"`
	TempAvg             float64 `json:"temp_avg"`
	TempMax             float64 `json:"temp_max"`
}

// UpsertRouterSnapshot atomically updates router_latest_snapshot and optionally inserts a historical router_metrics_raw row.
func (s *Store) UpsertRouterSnapshot(ctx context.Context, snap RouterSnapshot, point *RouterMetricPoint) error {
	payloadBytes, err := json.Marshal(snap.Payload)
	if err != nil {
		return err
	}
	if snap.TS <= 0 {
		snap.TS = time.Now().Unix()
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	_, err = tx.ExecContext(ctx, `
		INSERT INTO router_latest_snapshot (
			host_id, ts, role, scrape_ms, scrape_error,
			cpu_softirq_pct, cpu0_softirq_pct, cpu1_softirq_pct, mem_avail_bytes,
			conntrack_entries, conntrack_limit, has_campus_guards,
			ua3f_up, ua3f_tc_ebpf_up, ttl_hl_128_ok, wan6_keepalive_ok, wan6_fail_count, campus_auth_ok,
			wifi_clients_count, wifi_radio_up, snapshot_json
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(host_id) DO UPDATE SET
			ts = excluded.ts,
			role = excluded.role,
			scrape_ms = excluded.scrape_ms,
			scrape_error = excluded.scrape_error,
			cpu_softirq_pct = excluded.cpu_softirq_pct,
			cpu0_softirq_pct = excluded.cpu0_softirq_pct,
			cpu1_softirq_pct = excluded.cpu1_softirq_pct,
			mem_avail_bytes = excluded.mem_avail_bytes,
			conntrack_entries = excluded.conntrack_entries,
			conntrack_limit = excluded.conntrack_limit,
			has_campus_guards = excluded.has_campus_guards,
			ua3f_up = excluded.ua3f_up,
			ua3f_tc_ebpf_up = excluded.ua3f_tc_ebpf_up,
			ttl_hl_128_ok = excluded.ttl_hl_128_ok,
			wan6_keepalive_ok = excluded.wan6_keepalive_ok,
			wan6_fail_count = excluded.wan6_fail_count,
			campus_auth_ok = excluded.campus_auth_ok,
			wifi_clients_count = excluded.wifi_clients_count,
			wifi_radio_up = excluded.wifi_radio_up,
			snapshot_json = excluded.snapshot_json
		WHERE excluded.ts >= router_latest_snapshot.ts
	`,
		snap.HostID, snap.TS, snap.Role, snap.ScrapeMS, snap.ScrapeError,
		snap.CPUSoftIRQPct, snap.CPU0SoftIRQPct, snap.CPU1SoftIRQPct, int64(snap.MemAvailBytes),
		snap.ConntrackEntries, snap.ConntrackLimit, boolToInt(snap.HasCampusGuards),
		snap.UA3FUp, snap.UA3FTCEBPFUp, snap.TTLHL128OK, snap.Wan6KeepaliveOK, snap.Wan6FailCount, snap.CampusAuthOK,
		snap.WifiClientsCount, snap.WifiRadioUp, string(payloadBytes),
	)
	if err != nil {
		return err
	}

	if point != nil {
		pts := point.TS
		if pts <= 0 {
			pts = snap.TS
		}
		_, err = tx.ExecContext(ctx, `
			INSERT OR REPLACE INTO router_metrics_raw (
				host_id, ts, cpu0_pct, cpu1_pct, cpu0_softirq_pct, cpu1_softirq_pct,
				conntrack_entries, conntrack_limit, wifi_clients_count,
				wifi_avg_signal_dbm, wifi_min_signal_dbm, temp_c,
				mem_avail_bytes, guards_ok, wifi_radio_up
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`,
			snap.HostID, pts, point.CPU0Pct, point.CPU1Pct, point.CPU0SoftIRQPct, point.CPU1SoftIRQPct,
			point.ConntrackEntries, point.ConntrackLimit, point.WifiClientsCount,
			point.WifiAvgSignalDBM, point.WifiMinSignalDBM, point.TempC,
			int64(point.MemAvailBytes), point.GuardsOK, point.WifiRadioUp,
		)
		if err != nil {
			return err
		}
	}

	if len(snap.Payload.ConntrackHosts) > 0 {
		for _, ch := range snap.Payload.ConntrackHosts {
			if ch.MAC == "_other" || ch.Entries <= 0 {
				continue
			}
			devKey := strings.ToLower(strings.TrimSpace(ch.MAC))
			if devKey == "" {
				devKey = strings.ToLower(strings.TrimSpace(ch.IP))
			}
			if devKey == "" {
				continue
			}
			if _, err = tx.ExecContext(ctx, `
				INSERT INTO router_conntrack_records (
					host_id, dev_key, mac, ip, name, peak_entries, peak_ts, unreplied_at_peak, updated_at
				) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
				ON CONFLICT(host_id, dev_key) DO UPDATE SET
					mac = excluded.mac,
					ip = excluded.ip,
					name = excluded.name,
					peak_entries = excluded.peak_entries,
					peak_ts = excluded.peak_ts,
					unreplied_at_peak = excluded.unreplied_at_peak,
					updated_at = excluded.updated_at
				WHERE excluded.peak_entries > router_conntrack_records.peak_entries
			`, snap.HostID, devKey, ch.MAC, ch.IP, ch.Name, ch.Entries, snap.TS, ch.Unreplied, snap.TS); err != nil {
				return err
			}
		}
	}

	return tx.Commit()
}

// ListRouterConntrackRecords returns all-time peak conntrack records per LAN device for a host, sorted descending.
func (s *Store) ListRouterConntrackRecords(ctx context.Context, hostID string) ([]RouterConntrackRecord, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT host_id, dev_key, mac, ip, name, peak_entries, peak_ts, unreplied_at_peak, updated_at
		FROM router_conntrack_records
		WHERE host_id = ?
		ORDER BY peak_entries DESC, peak_ts DESC
	`, hostID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]RouterConntrackRecord, 0, 16)
	for rows.Next() {
		var r RouterConntrackRecord
		if err := rows.Scan(
			&r.HostID, &r.DevKey, &r.MAC, &r.IP, &r.Name,
			&r.PeakEntries, &r.PeakTS, &r.UnrepliedAtPeak, &r.UpdatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// UpdateRouterScrapeError records the latest scrape failure message without clobbering prior telemetry gauges.
// If no snapshot row exists yet (e.g. first scrape failed on a newly added host), it inserts a minimal row
// carrying the error so the UI and API immediately surface why the host is failing.
func (s *Store) UpdateRouterScrapeError(ctx context.Context, hostID, errMsg string) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO router_latest_snapshot (host_id, ts, role, scrape_error, snapshot_json)
		VALUES (?, 0, 'generic', ?, '{}')
		ON CONFLICT(host_id) DO UPDATE SET scrape_error = excluded.scrape_error
	`, hostID, errMsg)
	return err
}

// DeleteRouterSnapshot removes the latest router snapshot row for a host (e.g. when switched back to agent mode).
func (s *Store) DeleteRouterSnapshot(ctx context.Context, hostID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM router_latest_snapshot WHERE host_id = ?`, hostID)
	return err
}

func scanRouterSnapshot(row interface{ Scan(dest ...any) error }) (RouterSnapshot, error) {
	var rs RouterSnapshot
	var memAvail int64
	var hasGuards int
	var snapJSON string
	err := row.Scan(
		&rs.HostID, &rs.TS, &rs.Role, &rs.ScrapeMS, &rs.ScrapeError,
		&rs.CPUSoftIRQPct, &rs.CPU0SoftIRQPct, &rs.CPU1SoftIRQPct, &memAvail,
		&rs.ConntrackEntries, &rs.ConntrackLimit, &hasGuards,
		&rs.UA3FUp, &rs.UA3FTCEBPFUp, &rs.TTLHL128OK, &rs.Wan6KeepaliveOK, &rs.Wan6FailCount, &rs.CampusAuthOK,
		&rs.WifiClientsCount, &rs.WifiRadioUp, &snapJSON,
	)
	if err != nil {
		return RouterSnapshot{}, err
	}
	if memAvail > 0 {
		rs.MemAvailBytes = uint64(memAvail)
	}
	rs.HasCampusGuards = hasGuards != 0
	if snapJSON != "" && snapJSON != "{}" {
		_ = json.Unmarshal([]byte(snapJSON), &rs.Payload)
	}
	return rs, nil
}

const routerSnapSelectCols = `
	host_id, ts, role, scrape_ms, scrape_error,
	cpu_softirq_pct, cpu0_softirq_pct, cpu1_softirq_pct, mem_avail_bytes,
	conntrack_entries, conntrack_limit, has_campus_guards,
	ua3f_up, ua3f_tc_ebpf_up, ttl_hl_128_ok, wan6_keepalive_ok, wan6_fail_count, campus_auth_ok,
	wifi_clients_count, wifi_radio_up, snapshot_json
`

// GetRouterSnapshot loads the latest router snapshot for a host (ErrNotFound if none).
func (s *Store) GetRouterSnapshot(ctx context.Context, hostID string) (RouterSnapshot, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+routerSnapSelectCols+` FROM router_latest_snapshot WHERE host_id = ?`, hostID)
	rs, err := scanRouterSnapshot(row)
	if errors.Is(err, sql.ErrNoRows) {
		return RouterSnapshot{}, ErrNotFound
	}
	return rs, err
}

// ListAllRouterSnapshots loads all latest router snapshots keyed by host_id.
func (s *Store) ListAllRouterSnapshots(ctx context.Context) (map[string]RouterSnapshot, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+routerSnapSelectCols+` FROM router_latest_snapshot`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make(map[string]RouterSnapshot)
	for rows.Next() {
		rs, err := scanRouterSnapshot(rows)
		if err != nil {
			return nil, err
		}
		out[rs.HostID] = rs
	}
	return out, rows.Err()
}

// QueryRouterSeries returns historical router-specific metric points within [fromTS, toTS].
// For ranges > 48h, it seamlessly uses router_metrics_1h (with raw fallback) so 7d/30d charts work cleanly.
func (s *Store) QueryRouterSeries(ctx context.Context, hostID string, fromTS, toTS int64) ([]RouterMetricPoint, error) {
	if toTS-fromTS > 48*3600 {
		hourly, err := s.QueryRouterHourly(ctx, hostID, fromTS, toTS)
		if err != nil {
			return nil, err
		}
		if len(hourly) > 0 {
			pts := make([]RouterMetricPoint, 0, len(hourly))
			for _, h := range hourly {
				pts = append(pts, RouterMetricPoint{
					TS:               h.BucketTS,
					CPU0SoftIRQPct:   h.CPU0SoftIRQAvg,
					CPU1SoftIRQPct:   h.CPU1SoftIRQAvg,
					ConntrackEntries: int(h.ConntrackAvg),
					ConntrackLimit:   h.ConntrackLimit,
					WifiClientsCount: int(h.WifiClientsAvg + 0.5),
					WifiAvgSignalDBM: h.WifiSignalMedianDBM,
					WifiMinSignalDBM: h.WifiSignalMinDBM,
					TempC:            h.TempAvg,
					MemAvailBytes:    h.MemAvailMinBytes,
				})
			}
			return downsampleRouterPointsForChart(pts, 300), nil
		}
	}

	pts, err := s.QueryRouterRaw(ctx, hostID, fromTS, toTS)
	if err != nil {
		return nil, err
	}
	return downsampleRouterPointsForChart(pts, 300), nil
}

func downsampleRouterPointsForChart(pts []RouterMetricPoint, maxPoints int) []RouterMetricPoint {
	if pts == nil {
		return []RouterMetricPoint{}
	}
	if len(pts) <= maxPoints {
		return pts
	}
	step := float64(len(pts)) / float64(maxPoints)
	sampled := make([]RouterMetricPoint, 0, maxPoints)
	for i := 0; i < maxPoints; i++ {
		idx := int(float64(i) * step)
		if idx >= len(pts) {
			idx = len(pts) - 1
		}
		sampled = append(sampled, pts[idx])
	}
	return sampled
}

// QueryRouterRaw returns all raw router_metrics_raw samples for a host within [fromTS, toTS].
func (s *Store) QueryRouterRaw(ctx context.Context, hostID string, fromTS, toTS int64) ([]RouterMetricPoint, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT ts, cpu0_pct, cpu1_pct, cpu0_softirq_pct, cpu1_softirq_pct,
		       conntrack_entries, conntrack_limit, wifi_clients_count,
		       wifi_avg_signal_dbm, wifi_min_signal_dbm, temp_c,
		       mem_avail_bytes, guards_ok, wifi_radio_up
		FROM router_metrics_raw
		WHERE host_id = ? AND ts >= ? AND ts <= ?
		ORDER BY ts ASC
	`, hostID, fromTS, toTS)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var pts []RouterMetricPoint
	for rows.Next() {
		var p RouterMetricPoint
		var memAvail int64
		if err := rows.Scan(
			&p.TS, &p.CPU0Pct, &p.CPU1Pct, &p.CPU0SoftIRQPct, &p.CPU1SoftIRQPct,
			&p.ConntrackEntries, &p.ConntrackLimit, &p.WifiClientsCount,
			&p.WifiAvgSignalDBM, &p.WifiMinSignalDBM, &p.TempC,
			&memAvail, &p.GuardsOK, &p.WifiRadioUp,
		); err != nil {
			return nil, err
		}
		if memAvail > 0 {
			p.MemAvailBytes = uint64(memAvail)
		}
		pts = append(pts, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if pts == nil {
		return []RouterMetricPoint{}, nil
	}
	return pts, nil
}

// QueryRouterHourly returns hourly aggregated router buckets within [fromTS, toTS].
func (s *Store) QueryRouterHourly(ctx context.Context, hostID string, fromTS, toTS int64) ([]RouterHourlyPoint, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT bucket_ts, samples,
		       cpu0_softirq_avg, cpu0_softirq_max,
		       cpu1_softirq_avg, cpu1_softirq_max,
		       conntrack_avg, conntrack_p95, conntrack_max, conntrack_limit,
		       mem_avail_min_bytes, guards_samples, guards_ok_samples,
		       wifi_radio_samples, wifi_radio_up_samples,
		       wifi_clients_avg, wifi_clients_max,
		       wifi_signal_median_dbm, wifi_signal_min_dbm,
		       temp_avg, temp_max
		FROM router_metrics_1h
		WHERE host_id = ? AND bucket_ts >= ? AND bucket_ts <= ?
		ORDER BY bucket_ts ASC
	`, hostID, fromTS, toTS)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var pts []RouterHourlyPoint
	for rows.Next() {
		var p RouterHourlyPoint
		var memMin int64
		if err := rows.Scan(
			&p.BucketTS, &p.Samples,
			&p.CPU0SoftIRQAvg, &p.CPU0SoftIRQMax,
			&p.CPU1SoftIRQAvg, &p.CPU1SoftIRQMax,
			&p.ConntrackAvg, &p.ConntrackP95, &p.ConntrackMax, &p.ConntrackLimit,
			&memMin, &p.GuardsSamples, &p.GuardsOKSamples,
			&p.WifiRadioSamples, &p.WifiRadioUpSamples,
			&p.WifiClientsAvg, &p.WifiClientsMax,
			&p.WifiSignalMedianDBM, &p.WifiSignalMinDBM,
			&p.TempAvg, &p.TempMax,
		); err != nil {
			return nil, err
		}
		if memMin > 0 {
			p.MemAvailMinBytes = uint64(memMin)
		}
		pts = append(pts, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if pts == nil {
		return []RouterHourlyPoint{}, nil
	}
	return pts, nil
}

// ListPrometheusHosts returns all hosts configured with SourceType == "prometheus".
func (s *Store) ListPrometheusHosts(ctx context.Context) ([]Host, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+hostSelectCols+` FROM hosts ORDER BY created_at ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Host
	for rows.Next() {
		h, err := scanHost(rows)
		if err != nil {
			return nil, err
		}
		if h.Config.IsPrometheusPull() && h.Config.ScrapeURL != "" {
			out = append(out, h)
		}
	}
	return out, rows.Err()
}

// DefaultRouterAlertRules returns the 3 high-SNR router alert rules tailored for 228 MB OpenWrt gateways.
func DefaultRouterAlertRules(now int64) []AlertRule {
	if now <= 0 {
		now = time.Now().Unix()
	}
	return []AlertRule{
		{
			ID:          "builtin-router-conntrack",
			Name:        "Router High Conntrack Entries",
			Enabled:     true,
			Builtin:     true,
			RuleType:    RuleTypeRouterConntrack,
			EntityType:  EntityTypeHost,
			Severity:    SeverityWarning,
			Threshold:   4000, // Tailored for 228 MB router RAM (NOT 80% of 65536)
			DurationSec: 120,
			ChannelIDs:  []string{},
			CreatedAt:   now,
			UpdatedAt:   now,
		},
		{
			ID:          "builtin-router-softirq",
			Name:        "Router High Core SoftIRQ",
			Enabled:     true,
			Builtin:     true,
			RuleType:    RuleTypeRouterSoftIRQ,
			EntityType:  EntityTypeHost,
			Severity:    SeverityWarning,
			Threshold:   50,
			DurationSec: 120,
			ChannelIDs:  []string{},
			CreatedAt:   now,
			UpdatedAt:   now,
		},
		{
			ID:          "builtin-router-guard",
			Name:        "Router Anti-Detection / Campus Guard Degraded",
			Enabled:     true,
			Builtin:     true,
			RuleType:    RuleTypeRouterGuard,
			EntityType:  EntityTypeHost,
			Severity:    SeverityCritical,
			Threshold:   0,
			DurationSec: 60,
			ChannelIDs:  []string{},
			CreatedAt:   now,
			UpdatedAt:   now,
		},
	}
}

// EnsureDefaultRouterAlertRules seeds the 3 router alert rules once when a Prometheus/router host is first added.
// User edits or deletions are preserved across restarts via the app_settings flag.
func (s *Store) EnsureDefaultRouterAlertRules(ctx context.Context) error {
	if val, ok, err := s.GetAppSetting(ctx, "router_rules_seeded"); err == nil && ok && val == "1" {
		return nil
	}
	now := time.Now().Unix()
	for _, r := range DefaultRouterAlertRules(now) {
		scopeJSON, _ := json.Marshal(r.Scope)
		chJSON, _ := json.Marshal(r.ChannelIDs)
		_, err := s.db.ExecContext(ctx, `
			INSERT OR IGNORE INTO alert_rules (
				id, name, enabled, builtin, rule_type, entity_type, scope_json,
				severity, threshold, duration_sec, channel_ids_json, created_at, updated_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`,
			r.ID, r.Name, boolToInt(r.Enabled), boolToInt(r.Builtin), r.RuleType, r.EntityType, string(scopeJSON),
			r.Severity, r.Threshold, r.DurationSec, string(chJSON), r.CreatedAt, r.UpdatedAt,
		)
		if err != nil {
			return err
		}
	}
	return s.SetAppSetting(ctx, "router_rules_seeded", "1")
}
