package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"strings"
	"time"
)

// MonitorType constants.
const (
	MonitorTypeHTTP = "http"
	MonitorTypeTCP  = "tcp"
	MonitorTypeTLS  = "tls"
)

// MonitorStatus constants.
const (
	MonitorStatusPending  = "pending"
	MonitorStatusUp       = "up"
	MonitorStatusDegraded = "degraded"
	MonitorStatusDown     = "down"
	MonitorStatusPaused   = "paused"
)

// MonitorConfig holds type-specific probe configuration persisted in monitors.config_json.
type MonitorConfig struct {
	Method             string `json:"method,omitempty"`               // GET | HEAD (http)
	ExpectedStatus     int    `json:"expected_status,omitempty"`      // 0 = any 2xx, or explicit status code
	Keyword            string `json:"keyword,omitempty"`              // optional body substring (http)
	FollowRedirects    *bool  `json:"follow_redirects,omitempty"`     // nil defaults to true (http)
	InsecureSkipVerify bool   `json:"insecure_skip_verify,omitempty"` // skip TLS chain verify while still reading cert
	TLSServerName      string `json:"tls_server_name,omitempty"`      // optional custom SNI (tls)
	CertWarnDays       int    `json:"cert_warn_days,omitempty"`       // warn when <= N days left (default 14)
}

// EffectiveFollowRedirects returns true unless explicitly disabled.
func (c MonitorConfig) EffectiveFollowRedirects() bool {
	if c.FollowRedirects == nil {
		return true
	}
	return *c.FollowRedirects
}

// EffectiveMethod returns the normalized HTTP method.
func (c MonitorConfig) EffectiveMethod() string {
	m := strings.ToUpper(strings.TrimSpace(c.Method))
	if m == "HEAD" {
		return "HEAD"
	}
	return "GET"
}

// EffectiveCertWarnDays returns the certificate expiry warning threshold in days.
func (c MonitorConfig) EffectiveCertWarnDays() int {
	if c.CertWarnDays <= 0 {
		return 14
	}
	return c.CertWarnDays
}

// Monitor represents a configured synthetic probe target and its latest runtime snapshot.
type Monitor struct {
	ID                   string        `json:"id"`
	Name                 string        `json:"name"`
	Type                 string        `json:"type"` // http | tcp | tls
	Target               string        `json:"target"`
	GroupName            string        `json:"group_name"`
	Tags                 []string      `json:"tags"`
	Enabled              bool          `json:"enabled"`
	IntervalSec          int           `json:"interval_sec"`
	TimeoutSec           int           `json:"timeout_sec"`
	RetryCount           int           `json:"retry_count"`
	FailureThreshold     int           `json:"failure_threshold"`
	RecoveryThreshold    int           `json:"recovery_threshold"`
	ProxyURL             string        `json:"-"` // never serialized directly to prevent credential leakage
	ProxyDisplay         string        `json:"proxy_display"`
	ProxyScheme          string        `json:"proxy_scheme"`
	HasProxy             bool          `json:"has_proxy"`
	HasProxyAuth         bool          `json:"has_proxy_auth"`
	UseDefaultProxy      bool          `json:"use_default_proxy"`
	Config               MonitorConfig `json:"config"`
	Status               string        `json:"status"` // pending | up | degraded | down | paused
	ConsecutiveFailures  int           `json:"consecutive_failures"`
	ConsecutiveSuccesses int           `json:"consecutive_successes"`
	LastCheckAt          int64         `json:"last_check_at"`
	LastStatusChangeAt   int64         `json:"last_status_change_at"`
	LastLatencyMS        int64         `json:"last_latency_ms"`
	LastStatusCode       int           `json:"last_status_code"`
	LastError            string        `json:"last_error"`
	TLSExpiryAt          int64         `json:"tls_expiry_at"`
	TLSDaysLeft          int           `json:"tls_days_left"`
	TLSIssuer            string        `json:"tls_issuer"`
	TLSSubject           string        `json:"tls_subject"`
	TLSVerified          bool          `json:"tls_verified"`
	CreatedAt            int64         `json:"created_at"`
	UpdatedAt            int64         `json:"updated_at"`
}

// PopulateProxyMetadata derives masked display fields from ProxyURL.
func (m *Monitor) PopulateProxyMetadata() {
	display, scheme, hasAuth := MaskProxyURL(m.ProxyURL)
	m.ProxyDisplay = display
	m.ProxyScheme = scheme
	m.HasProxy = strings.TrimSpace(m.ProxyURL) != ""
	m.HasProxyAuth = hasAuth
}

// MaskProxyURL strips any embedded credentials from a proxy URL for safe display/logging.
func MaskProxyURL(raw string) (display string, scheme string, hasAuth bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", "", false
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "***", "", false
	}
	scheme = strings.ToLower(u.Scheme)
	if u.User != nil {
		hasAuth = true
		host := u.Host
		return fmt.Sprintf("%s://***@%s", scheme, host), scheme, true
	}
	return fmt.Sprintf("%s://%s", scheme, u.Host), scheme, false
}

// MonitorUpdate specifies partial updates for PATCH /api/v1/monitors/{id}.
// A nil ProxyURL preserves the existing stored proxy URL (including credentials).
type MonitorUpdate struct {
	Name              *string
	Type              *string
	Target            *string
	GroupName         *string
	Tags              []string
	HasTags           bool
	Enabled           *bool
	IntervalSec       *int
	TimeoutSec        *int
	RetryCount        *int
	FailureThreshold  *int
	RecoveryThreshold *int
	ProxyURL          *string // nil = unchanged, "" = clear, non-empty = replace
	UseDefaultProxy   *bool
	Config            *MonitorConfig
}

// MonitorStateSnapshot captures the post-check state stored atomically onto monitors.
type MonitorStateSnapshot struct {
	Status               string
	ConsecutiveFailures  int
	ConsecutiveSuccesses int
	LastCheckAt          int64
	LastStatusChangeAt   int64
	LastLatencyMS        int64
	LastStatusCode       int
	LastError            string
	HasTLS               bool
	TLSExpiryAt          int64
	TLSDaysLeft          int
	TLSIssuer            string
	TLSSubject           string
	TLSVerified          bool
}

// MonitorResult is a single persisted probe check record.
type MonitorResult struct {
	ID          int64  `json:"id"`
	MonitorID   string `json:"monitor_id,omitempty"`
	TS          int64  `json:"ts"`
	OK          bool   `json:"ok"`
	Status      string `json:"status"`
	LatencyMS   int64  `json:"latency_ms"`
	StatusCode  int    `json:"status_code"`
	Error       string `json:"error,omitempty"`
	TLSDaysLeft int    `json:"tls_days_left,omitempty"`
	TLSExpiryAt int64  `json:"tls_expiry_at,omitempty"`
}

// MonitorHeartbeat is a compact tick item for the 60-capsule heartbeat bar.
type MonitorHeartbeat struct {
	TS         int64  `json:"ts"`
	OK         bool   `json:"ok"`
	Status     string `json:"status"`
	LatencyMS  int64  `json:"latency_ms"`
	StatusCode int    `json:"status_code,omitempty"`
	Error      string `json:"error,omitempty"`
}

// UptimeSummary holds aggregated 24h availability counts for a monitor.
type UptimeSummary struct {
	Total     int     `json:"total"`
	OK        int     `json:"ok"`
	UptimePct float64 `json:"uptime_pct"`
}

// MonitorStats holds multi-window availability and latency statistics for a monitor detail page.
type MonitorStats struct {
	Uptime24h      float64 `json:"uptime_24h"`
	Uptime7d       float64 `json:"uptime_7d"`
	Uptime30d      float64 `json:"uptime_30d"`
	AvgLatencyMS   float64 `json:"avg_latency_ms"`
	P95LatencyMS   float64 `json:"p95_latency_ms"`
	TotalChecks24h int     `json:"total_checks_24h"`
	OKChecks24h    int     `json:"ok_checks_24h"`
}

func normalizeMonitorDefaults(m *Monitor) {
	if m.Tags == nil {
		m.Tags = []string{}
	}
	if m.IntervalSec <= 0 {
		m.IntervalSec = 60
	}
	if m.TimeoutSec <= 0 {
		m.TimeoutSec = 10
	}
	if m.RetryCount < 0 {
		m.RetryCount = 0
	}
	if m.FailureThreshold <= 0 {
		m.FailureThreshold = 3
	}
	if m.RecoveryThreshold <= 0 {
		m.RecoveryThreshold = 1
	}
	if m.Status == "" {
		if m.Enabled {
			m.Status = MonitorStatusPending
		} else {
			m.Status = MonitorStatusPaused
		}
	}
	m.PopulateProxyMetadata()
}

// CreateMonitor inserts a new probe monitor into SQLite.
func (s *Store) CreateMonitor(ctx context.Context, m Monitor) (Monitor, error) {
	now := time.Now().Unix()
	if m.CreatedAt == 0 {
		m.CreatedAt = now
	}
	if m.UpdatedAt == 0 {
		m.UpdatedAt = now
	}
	normalizeMonitorDefaults(&m)

	tagsBytes, _ := json.Marshal(m.Tags)
	cfgBytes, _ := json.Marshal(m.Config)

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO monitors (
			id, name, type, target, group_name, tags_json, enabled,
			interval_sec, timeout_sec, retry_count, failure_threshold, recovery_threshold,
			proxy_url, use_default_proxy, config_json,
			status, consecutive_failures, consecutive_successes,
			last_check_at, last_status_change_at, last_latency_ms, last_status_code, last_error,
			tls_expiry_at, tls_days_left, tls_issuer, tls_subject, tls_verified,
			created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`,
		m.ID, m.Name, m.Type, m.Target, m.GroupName, string(tagsBytes), boolToInt(m.Enabled),
		m.IntervalSec, m.TimeoutSec, m.RetryCount, m.FailureThreshold, m.RecoveryThreshold,
		m.ProxyURL, boolToInt(m.UseDefaultProxy), string(cfgBytes),
		m.Status, m.ConsecutiveFailures, m.ConsecutiveSuccesses,
		m.LastCheckAt, m.LastStatusChangeAt, m.LastLatencyMS, m.LastStatusCode, m.LastError,
		m.TLSExpiryAt, m.TLSDaysLeft, m.TLSIssuer, m.TLSSubject, boolToInt(m.TLSVerified),
		m.CreatedAt, m.UpdatedAt,
	)
	if err != nil {
		return Monitor{}, err
	}
	return m, nil
}

const monitorSelectCols = `
	id, name, type, target, group_name, tags_json, enabled,
	interval_sec, timeout_sec, retry_count, failure_threshold, recovery_threshold,
	proxy_url, use_default_proxy, config_json,
	status, consecutive_failures, consecutive_successes,
	last_check_at, last_status_change_at, last_latency_ms, last_status_code, last_error,
	tls_expiry_at, tls_days_left, tls_issuer, tls_subject, tls_verified,
	created_at, updated_at
`

func scanMonitor(scanner interface{ Scan(dest ...any) error }) (Monitor, error) {
	var m Monitor
	var tagsJSON, cfgJSON string
	var enabledInt, useDefProxyInt, tlsVerifiedInt int
	err := scanner.Scan(
		&m.ID, &m.Name, &m.Type, &m.Target, &m.GroupName, &tagsJSON, &enabledInt,
		&m.IntervalSec, &m.TimeoutSec, &m.RetryCount, &m.FailureThreshold, &m.RecoveryThreshold,
		&m.ProxyURL, &useDefProxyInt, &cfgJSON,
		&m.Status, &m.ConsecutiveFailures, &m.ConsecutiveSuccesses,
		&m.LastCheckAt, &m.LastStatusChangeAt, &m.LastLatencyMS, &m.LastStatusCode, &m.LastError,
		&m.TLSExpiryAt, &m.TLSDaysLeft, &m.TLSIssuer, &m.TLSSubject, &tlsVerifiedInt,
		&m.CreatedAt, &m.UpdatedAt,
	)
	if err != nil {
		return Monitor{}, err
	}
	m.Enabled = enabledInt != 0
	m.UseDefaultProxy = useDefProxyInt != 0
	m.TLSVerified = tlsVerifiedInt != 0
	_ = json.Unmarshal([]byte(tagsJSON), &m.Tags)
	if m.Tags == nil {
		m.Tags = []string{}
	}
	_ = json.Unmarshal([]byte(cfgJSON), &m.Config)
	m.PopulateProxyMetadata()
	return m, nil
}

// GetMonitorByID fetches a single monitor by ID.
func (s *Store) GetMonitorByID(ctx context.Context, id string) (Monitor, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+monitorSelectCols+` FROM monitors WHERE id = ?`, id)
	m, err := scanMonitor(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Monitor{}, ErrNotFound
	}
	return m, err
}

// ListMonitors returns all configured monitors ordered by group and name.
func (s *Store) ListMonitors(ctx context.Context) ([]Monitor, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+monitorSelectCols+` FROM monitors ORDER BY group_name ASC, name ASC, created_at ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]Monitor, 0, 16)
	for rows.Next() {
		m, err := scanMonitor(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// UpdateMonitor applies partial updates to a monitor while preserving untouched fields (notably ProxyURL).
func (s *Store) UpdateMonitor(ctx context.Context, id string, upd MonitorUpdate) (Monitor, error) {
	cur, err := s.GetMonitorByID(ctx, id)
	if err != nil {
		return Monitor{}, err
	}

	if upd.Name != nil {
		cur.Name = *upd.Name
	}
	if upd.Type != nil {
		cur.Type = *upd.Type
	}
	if upd.Target != nil {
		cur.Target = *upd.Target
	}
	if upd.GroupName != nil {
		cur.GroupName = *upd.GroupName
	}
	if upd.HasTags {
		cur.Tags = upd.Tags
		if cur.Tags == nil {
			cur.Tags = []string{}
		}
	}
	if upd.IntervalSec != nil {
		cur.IntervalSec = *upd.IntervalSec
	}
	if upd.TimeoutSec != nil {
		cur.TimeoutSec = *upd.TimeoutSec
	}
	if upd.RetryCount != nil {
		cur.RetryCount = *upd.RetryCount
	}
	if upd.FailureThreshold != nil {
		cur.FailureThreshold = *upd.FailureThreshold
	}
	if upd.RecoveryThreshold != nil {
		cur.RecoveryThreshold = *upd.RecoveryThreshold
	}
	if upd.ProxyURL != nil {
		cur.ProxyURL = strings.TrimSpace(*upd.ProxyURL)
	}
	if upd.UseDefaultProxy != nil {
		cur.UseDefaultProxy = *upd.UseDefaultProxy
	}
	if upd.Config != nil {
		cur.Config = *upd.Config
	}
	if upd.Enabled != nil && *upd.Enabled != cur.Enabled {
		cur.Enabled = *upd.Enabled
		if !cur.Enabled {
			cur.Status = MonitorStatusPaused
		} else {
			cur.Status = MonitorStatusPending
			cur.ConsecutiveFailures = 0
			cur.ConsecutiveSuccesses = 0
		}
	}

	cur.UpdatedAt = time.Now().Unix()
	cur.PopulateProxyMetadata()

	tagsBytes, _ := json.Marshal(cur.Tags)
	cfgBytes, _ := json.Marshal(cur.Config)

	res, err := s.db.ExecContext(ctx, `
		UPDATE monitors
		SET name = ?, type = ?, target = ?, group_name = ?, tags_json = ?, enabled = ?,
		    interval_sec = ?, timeout_sec = ?, retry_count = ?, failure_threshold = ?, recovery_threshold = ?,
		    proxy_url = ?, use_default_proxy = ?, config_json = ?,
		    status = ?, consecutive_failures = ?, consecutive_successes = ?, updated_at = ?
		WHERE id = ?
	`,
		cur.Name, cur.Type, cur.Target, cur.GroupName, string(tagsBytes), boolToInt(cur.Enabled),
		cur.IntervalSec, cur.TimeoutSec, cur.RetryCount, cur.FailureThreshold, cur.RecoveryThreshold,
		cur.ProxyURL, boolToInt(cur.UseDefaultProxy), string(cfgBytes),
		cur.Status, cur.ConsecutiveFailures, cur.ConsecutiveSuccesses, cur.UpdatedAt,
		id,
	)
	if err != nil {
		return Monitor{}, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return Monitor{}, ErrNotFound
	}
	return cur, nil
}

// DeleteMonitor removes a monitor and cascades deletion of its check results.
func (s *Store) DeleteMonitor(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM monitors WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// RecordMonitorCheck atomically persists a probe result and updates the monitor's runtime snapshot.
func (s *Store) RecordMonitorCheck(ctx context.Context, monitorID string, snap MonitorStateSnapshot, res MonitorResult) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	var enabledInt int
	err = tx.QueryRowContext(ctx, `SELECT enabled FROM monitors WHERE id = ?`, monitorID).Scan(&enabledInt)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, err
	}

	ins, err := tx.ExecContext(ctx, `
		INSERT INTO monitor_results (
			monitor_id, ts, ok, status, latency_ms, status_code, error, tls_days_left, tls_expiry_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
	`,
		monitorID, res.TS, boolToInt(res.OK), res.Status, res.LatencyMS, res.StatusCode,
		res.Error, res.TLSDaysLeft, res.TLSExpiryAt,
	)
	if err != nil {
		return 0, err
	}
	resID, _ := ins.LastInsertId()

	// Preserve paused status if the monitor was paused while the check was in-flight.
	effectiveStatus := snap.Status
	if enabledInt == 0 {
		effectiveStatus = MonitorStatusPaused
	}

	if snap.HasTLS {
		_, err = tx.ExecContext(ctx, `
			UPDATE monitors
			SET status = ?, consecutive_failures = ?, consecutive_successes = ?,
			    last_check_at = ?, last_status_change_at = ?, last_latency_ms = ?,
			    last_status_code = ?, last_error = ?,
			    tls_expiry_at = ?, tls_days_left = ?, tls_issuer = ?, tls_subject = ?, tls_verified = ?,
			    updated_at = ?
			WHERE id = ?
		`,
			effectiveStatus, snap.ConsecutiveFailures, snap.ConsecutiveSuccesses,
			snap.LastCheckAt, snap.LastStatusChangeAt, snap.LastLatencyMS,
			snap.LastStatusCode, snap.LastError,
			snap.TLSExpiryAt, snap.TLSDaysLeft, snap.TLSIssuer, snap.TLSSubject, boolToInt(snap.TLSVerified),
			snap.LastCheckAt, monitorID,
		)
	} else {
		_, err = tx.ExecContext(ctx, `
			UPDATE monitors
			SET status = ?, consecutive_failures = ?, consecutive_successes = ?,
			    last_check_at = ?, last_status_change_at = ?, last_latency_ms = ?,
			    last_status_code = ?, last_error = ?, updated_at = ?
			WHERE id = ?
		`,
			effectiveStatus, snap.ConsecutiveFailures, snap.ConsecutiveSuccesses,
			snap.LastCheckAt, snap.LastStatusChangeAt, snap.LastLatencyMS,
			snap.LastStatusCode, snap.LastError, snap.LastCheckAt, monitorID,
		)
	}
	if err != nil {
		return 0, err
	}

	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return resID, nil
}

// GetRecentMonitorHeartbeats fetches up to limit most recent checks per monitor,
// returned in chronological (oldest -> newest) order for heartbeat capsule rendering.
func (s *Store) GetRecentMonitorHeartbeats(ctx context.Context, monitorIDs []string, limit int) (map[string][]MonitorHeartbeat, error) {
	if limit <= 0 {
		limit = 60
	}
	out := make(map[string][]MonitorHeartbeat, len(monitorIDs))
	for _, id := range monitorIDs {
		rows, err := s.db.QueryContext(ctx, `
			SELECT ts, ok, status, latency_ms, status_code, error
			FROM monitor_results
			WHERE monitor_id = ?
			ORDER BY ts DESC, id DESC
			LIMIT ?
		`, id, limit)
		if err != nil {
			return nil, err
		}
		list := make([]MonitorHeartbeat, 0, limit)
		for rows.Next() {
			var hb MonitorHeartbeat
			var okInt int
			if err := rows.Scan(&hb.TS, &okInt, &hb.Status, &hb.LatencyMS, &hb.StatusCode, &hb.Error); err != nil {
				_ = rows.Close()
				return nil, err
			}
			hb.OK = okInt != 0
			list = append(list, hb)
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		_ = rows.Close()

		// Reverse to oldest -> newest
		for i, j := 0, len(list)-1; i < j; i, j = i+1, j-1 {
			list[i], list[j] = list[j], list[i]
		}
		out[id] = list
	}
	return out, nil
}

// GetMonitorUptimeSinceBatch computes availability percentages across all monitors since sinceTS.
func (s *Store) GetMonitorUptimeSinceBatch(ctx context.Context, sinceTS int64) (map[string]UptimeSummary, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT monitor_id, COUNT(*) AS total, COALESCE(SUM(ok), 0) AS ok_cnt
		FROM monitor_results
		WHERE ts >= ?
		GROUP BY monitor_id
	`, sinceTS)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make(map[string]UptimeSummary)
	for rows.Next() {
		var id string
		var total, okCnt int
		if err := rows.Scan(&id, &total, &okCnt); err != nil {
			return nil, err
		}
		pct := 0.0
		if total > 0 {
			pct = math.Round((float64(okCnt)/float64(total))*10000) / 100
		}
		out[id] = UptimeSummary{
			Total:     total,
			OK:        okCnt,
			UptimePct: pct,
		}
	}
	return out, rows.Err()
}

// QueryMonitorResults returns chronological results for a monitor within [fromTS, toTS].
func (s *Store) QueryMonitorResults(ctx context.Context, monitorID string, fromTS, toTS int64, limit int) ([]MonitorResult, error) {
	if toTS <= 0 {
		toTS = time.Now().Unix()
	}
	if fromTS <= 0 || fromTS >= toTS {
		fromTS = toTS - 86400
	}
	if limit <= 0 || limit > 5000 {
		limit = 2000
	}

	rows, err := s.db.QueryContext(ctx, `
		SELECT id, monitor_id, ts, ok, status, latency_ms, status_code, error, tls_days_left, tls_expiry_at
		FROM monitor_results
		WHERE monitor_id = ? AND ts >= ? AND ts <= ?
		ORDER BY ts DESC, id DESC
		LIMIT ?
	`, monitorID, fromTS, toTS, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]MonitorResult, 0, 256)
	for rows.Next() {
		var r MonitorResult
		var okInt int
		if err := rows.Scan(
			&r.ID, &r.MonitorID, &r.TS, &okInt, &r.Status,
			&r.LatencyMS, &r.StatusCode, &r.Error, &r.TLSDaysLeft, &r.TLSExpiryAt,
		); err != nil {
			return nil, err
		}
		r.OK = okInt != 0
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Reverse to chronological order (oldest -> newest)
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, nil
}

// GetMonitorStats computes 24h/7d/30d uptime and 24h Avg/P95 latency for a monitor.
func (s *Store) GetMonitorStats(ctx context.Context, monitorID string, now time.Time) (MonitorStats, error) {
	nowUnix := now.Unix()
	since24h := nowUnix - 86400
	since7d := nowUnix - 7*86400
	since30d := nowUnix - 30*86400

	var stats MonitorStats
	var total24, ok24, total7, ok7, total30, ok30 int
	err := s.db.QueryRowContext(ctx, `
		SELECT
			COALESCE(SUM(CASE WHEN ts >= ? THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN ts >= ? AND ok = 1 THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN ts >= ? THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN ts >= ? AND ok = 1 THEN 1 ELSE 0 END), 0),
			COUNT(*),
			COALESCE(SUM(ok), 0)
		FROM monitor_results
		WHERE monitor_id = ? AND ts >= ?
	`, since24h, since24h, since7d, since7d, monitorID, since30d).Scan(
		&total24, &ok24, &total7, &ok7, &total30, &ok30,
	)
	if err != nil {
		return stats, err
	}

	stats.TotalChecks24h = total24
	stats.OKChecks24h = ok24
	if total24 > 0 {
		stats.Uptime24h = math.Round((float64(ok24)/float64(total24))*10000) / 100
	}
	if total7 > 0 {
		stats.Uptime7d = math.Round((float64(ok7)/float64(total7))*10000) / 100
	}
	if total30 > 0 {
		stats.Uptime30d = math.Round((float64(ok30)/float64(total30))*10000) / 100
	}

	rows, err := s.db.QueryContext(ctx, `
		SELECT latency_ms
		FROM monitor_results
		WHERE monitor_id = ? AND ts >= ? AND ok = 1
	`, monitorID, since24h)
	if err != nil {
		return stats, err
	}
	defer rows.Close()

	var latencies []float64
	var sum float64
	for rows.Next() {
		var l int64
		if err := rows.Scan(&l); err != nil {
			return stats, err
		}
		v := float64(l)
		latencies = append(latencies, v)
		sum += v
	}
	if err := rows.Err(); err != nil {
		return stats, err
	}
	if len(latencies) > 0 {
		stats.AvgLatencyMS = math.Round((sum/float64(len(latencies)))*10) / 10
		stats.P95LatencyMS = math.Round(percentile(latencies, 0.95)*10) / 10
	}
	return stats, nil
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
