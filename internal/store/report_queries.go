package store

import "context"

// QueryHostRawInRange loads all raw host_metrics_raw points for hostID in [fromTS, toTS].
func (s *Store) QueryHostRawInRange(ctx context.Context, hostID string, fromTS, toTS int64) ([]HostMetricPoint, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT ts, cpu_pct, mem_pct, mem_used_bytes, mem_total_bytes, swap_pct,
		       disk_pct, disk_used_bytes, disk_total_bytes,
		       disk_read_bps, disk_write_bps, net_rx_bps, net_tx_bps,
		       load1, load5, load15, uptime_sec, procs_total, procs_running, temp_c
		FROM host_metrics_raw
		WHERE host_id = ? AND ts >= ? AND ts <= ?
		ORDER BY ts ASC
	`, hostID, fromTS, toTS)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []HostMetricPoint
	for rows.Next() {
		var p HostMetricPoint
		var memUsed, memTot, diskUsed, diskTot, uptime int64
		if err := rows.Scan(
			&p.TS, &p.CPUPct, &p.MemPct, &memUsed, &memTot, &p.SwapPct,
			&p.DiskPct, &diskUsed, &diskTot,
			&p.DiskReadBPS, &p.DiskWriteBPS, &p.NetRxBPS, &p.NetTxBPS,
			&p.Load1, &p.Load5, &p.Load15, &uptime, &p.ProcsTotal, &p.ProcsRunning, &p.TempC,
		); err != nil {
			return nil, err
		}
		if memUsed > 0 {
			p.MemUsedBytes = uint64(memUsed)
		}
		if memTot > 0 {
			p.MemTotalBytes = uint64(memTot)
		}
		if diskUsed > 0 {
			p.DiskUsedBytes = uint64(diskUsed)
		}
		if diskTot > 0 {
			p.DiskTotalBytes = uint64(diskTot)
		}
		if uptime > 0 {
			p.UptimeSec = uint64(uptime)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// QueryHostDownsampledInRange loads all 5m or 1h buckets for hostID in [fromTS, toTS].
func (s *Store) QueryHostDownsampledInRange(ctx context.Context, table, hostID string, fromTS, toTS int64) ([]DownsampledMetricPoint, error) {
	var query string
	switch table {
	case "host_metrics_5m":
		query = `
			SELECT bucket_ts, samples,
			       cpu_avg, cpu_max, cpu_p95,
			       mem_avg, mem_max, mem_p95,
			       disk_avg, disk_max,
			       disk_read_avg, disk_write_avg,
			       net_rx_avg, net_rx_max,
			       net_tx_avg, net_tx_max,
			       load1_avg, load1_max
			FROM host_metrics_5m
			WHERE host_id = ? AND bucket_ts >= ? AND bucket_ts <= ?
			ORDER BY bucket_ts ASC`
	default:
		query = `
			SELECT bucket_ts, samples,
			       cpu_avg, cpu_max, cpu_p95,
			       mem_avg, mem_max, mem_p95,
			       disk_avg, disk_max,
			       disk_read_avg, disk_write_avg,
			       net_rx_avg, net_rx_max,
			       net_tx_avg, net_tx_max,
			       load1_avg, load1_max
			FROM host_metrics_1h
			WHERE host_id = ? AND bucket_ts >= ? AND bucket_ts <= ?
			ORDER BY bucket_ts ASC`
	}

	rows, err := s.db.QueryContext(ctx, query, hostID, fromTS, toTS)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []DownsampledMetricPoint
	for rows.Next() {
		var p DownsampledMetricPoint
		if err := rows.Scan(
			&p.BucketTS, &p.Samples,
			&p.CPUAvg, &p.CPUMax, &p.CPUP95,
			&p.MemAvg, &p.MemMax, &p.MemP95,
			&p.DiskAvg, &p.DiskMax,
			&p.DiskReadAvg, &p.DiskWriteAvg,
			&p.NetRxAvg, &p.NetRxMax,
			&p.NetTxAvg, &p.NetTxMax,
			&p.Load1Avg, &p.Load1Max,
		); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// MonitorCheckSample is a compact projection of monitor_results for report aggregation.
type MonitorCheckSample struct {
	TS          int64
	OK          bool
	Status      string
	LatencyMS   int64
	TLSDaysLeft int
}

// QueryMonitorResultsInRange loads probe results for a monitor within [fromTS, toTS].
func (s *Store) QueryMonitorResultsInRange(ctx context.Context, monitorID string, fromTS, toTS int64) ([]MonitorCheckSample, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT ts, ok, status, latency_ms, tls_days_left
		FROM monitor_results
		WHERE monitor_id = ? AND ts >= ? AND ts <= ?
		ORDER BY ts ASC
	`, monitorID, fromTS, toTS)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []MonitorCheckSample
	for rows.Next() {
		var r MonitorCheckSample
		var okInt int
		if err := rows.Scan(&r.TS, &okInt, &r.Status, &r.LatencyMS, &r.TLSDaysLeft); err != nil {
			return nil, err
		}
		r.OK = okInt != 0
		out = append(out, r)
	}
	return out, rows.Err()
}

// ListIncidentsInRange returns incidents triggered within [fromTS, toTS] OR still active during [fromTS, toTS].
func (s *Store) ListIncidentsInRange(ctx context.Context, fromTS, toTS int64) ([]Incident, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, COALESCE(rule_id, ''), rule_name, dedup_key,
		       entity_type, entity_id, entity_name,
		       severity, status, title, summary, snapshot_json,
		       triggered_at, acknowledged_at, acknowledged_by,
		       resolved_at, resolve_reason, last_notified_at,
		       created_at, updated_at
		FROM incidents
		WHERE triggered_at <= ?
		  AND (triggered_at >= ? OR resolved_at = 0 OR resolved_at >= ?)
		ORDER BY triggered_at DESC
	`, toTS, fromTS, fromTS)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Incident
	for rows.Next() {
		var inc Incident
		if err := rows.Scan(
			&inc.ID, &inc.RuleID, &inc.RuleName, &inc.DedupKey,
			&inc.EntityType, &inc.EntityID, &inc.EntityName,
			&inc.Severity, &inc.Status, &inc.Title, &inc.Summary, &inc.SnapshotJSON,
			&inc.TriggeredAt, &inc.AcknowledgedAt, &inc.AcknowledgedBy,
			&inc.ResolvedAt, &inc.ResolveReason, &inc.LastNotifiedAt,
			&inc.CreatedAt, &inc.UpdatedAt,
		); err != nil {
			return nil, err
		}
		if inc.ResolvedAt > 0 && inc.ResolvedAt >= inc.TriggeredAt {
			inc.MTTRSec = inc.ResolvedAt - inc.TriggeredAt
		}
		out = append(out, inc)
	}
	return out, rows.Err()
}
