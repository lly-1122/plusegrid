package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"strconv"
	"strings"
	"time"
)

// Database engine status constants.
const (
	DBStatusPending  = "pending"
	DBStatusUp       = "up"
	DBStatusDegraded = "degraded"
	DBStatusDown     = "down"
)

// DBMetricPoint stores a single time-series sample for an openGauss / oGRAC / PostgreSQL database instance.
type DBMetricPoint struct {
	HostID           string  `json:"host_id,omitempty"`
	TS               int64   `json:"ts"`
	Up               bool    `json:"up"`
	PingMS           float64 `json:"ping_ms"`
	SessionsTotal    int     `json:"sessions_total"`
	SessionsActive   int     `json:"sessions_active"`
	SessionsIdleInTx int     `json:"sessions_idle_in_tx"`
	SessionsWaiting  int     `json:"sessions_waiting"`
	MaxConnections   int     `json:"max_connections"`
	ConnUsagePct     float64 `json:"conn_usage_pct"`
	TPSCommit        float64 `json:"tps_commit"`
	TPSRollback      float64 `json:"tps_rollback"`
	QPS              float64 `json:"qps"`
	CacheHitPct      float64 `json:"cache_hit_pct"`
	SlowQueries      int     `json:"slow_queries"`
	DeadlocksDelta   int     `json:"deadlocks_delta"`
	DBSizeBytes      uint64  `json:"db_size_bytes"`
	DSSUsedPct       float64 `json:"dss_used_pct"`
	ReadOnly         bool    `json:"read_only"`
}

// OGRACCMSResource represents a single row from oGRAC `cms stat` (e.g. NODE_ID=0, NAME=db|dss).
type OGRACCMSResource struct {
	NodeID     int    `json:"node_id"`
	Name       string `json:"name"`        // db | dss
	Stat       string `json:"stat"`        // ONLINE | OFFLINE | UNKNOWN
	PreStat    string `json:"pre_stat"`    // ONLINE | OFFLINE | UNKNOWN
	TargetStat string `json:"target_stat"` // ONLINE | OFFLINE
	WorkStat   string `json:"work_stat"`   // RC_JOINED | 1 | ...
	SessionID  int    `json:"session_id"`
	InstanceID int    `json:"instance_id"`
	Role       string `json:"role,omitempty"` // REFORMER or ""
}

// OGRACClusterInfo holds oGRAC shared-storage multi-primary cluster state (CMS + DSS + ogracd).
type OGRACClusterInfo struct {
	Detected              bool               `json:"detected"`
	CMSOnline             bool               `json:"cms_online"`
	DSSOnline             bool               `json:"dss_online"`
	OGRACDOnline          bool               `json:"ogracd_online"`
	NodeCount             int                `json:"node_count"`
	OnlineNodes           int                `json:"online_nodes"`
	ReformerNodeID        int                `json:"reformer_node_id"` // -1 if unknown
	DiskProtectEnabled    bool               `json:"disk_protect_enabled"`
	DiskThresholdPct      float64            `json:"disk_threshold_pct"`
	DiskUsagePct          float64            `json:"disk_usage_pct"`
	DiskReadOnlyTriggered bool               `json:"disk_readonly_triggered"`
	DataDir               string             `json:"data_dir,omitempty"`
	CMSHome               string             `json:"cms_home,omitempty"`
	DSSHome               string             `json:"dss_home,omitempty"`
	Resources             []OGRACCMSResource `json:"resources,omitempty"`
}

// DBParamItem reconciles a parameter's runtime value (DV_PARAMETERS / pg_settings) against its config file value (ogracd.ini / cms.ini / postgresql.conf).
type DBParamItem struct {
	Name         string `json:"name"`
	Category     string `json:"category"` // ogracd | cms | dss | guc
	RuntimeValue string `json:"runtime_value,omitempty"`
	FileValue    string `json:"file_value,omitempty"`
	DefaultValue string `json:"default_value,omitempty"`
	Unit         string `json:"unit,omitempty"`
	Effective    string `json:"effective,omitempty"`   // immediate | reboot | unknown
	SourceFile   string `json:"source_file,omitempty"` // e.g. ogracd.ini, cms.ini, postgresql.conf
	HasRuntime   bool   `json:"has_runtime"`
	HasFile      bool   `json:"has_file"`
	InSync       bool   `json:"in_sync"`
	Drift        bool   `json:"drift"` // true when both file & runtime exist and differ (or pg_settings pending_restart=true)
}

// DBParamChange logs an observed parameter change across consecutive snapshots.
type DBParamChange struct {
	ID        int64  `json:"id"`
	HostID    string `json:"host_id"`
	TS        int64  `json:"ts"`
	Category  string `json:"category"` // ogracd | cms | dss | guc
	Source    string `json:"source"`   // runtime | file
	ParamName string `json:"param_name"`
	OldValue  string `json:"old_value"`
	NewValue  string `json:"new_value"`
}

// DBSnapshotPayload is persisted inside db_latest_snapshot.snapshot_json.
type DBSnapshotPayload struct {
	Port              int               `json:"port,omitempty"`
	UptimeSec         uint64            `json:"uptime_sec,omitempty"`
	XactCommitTotal   uint64            `json:"xact_commit_total,omitempty"`
	XactRollbackTotal uint64            `json:"xact_rollback_total,omitempty"`
	BlksReadTotal     uint64            `json:"blks_read_total,omitempty"`
	BlksHitTotal      uint64            `json:"blks_hit_total,omitempty"`
	DeadlocksTotal    uint64            `json:"deadlocks_total,omitempty"`
	OGRAC             *OGRACClusterInfo `json:"ograc,omitempty"`
	Params            []DBParamItem     `json:"params,omitempty"`
}

// DBSnapshot represents the latest database & oGRAC telemetry snapshot for a host.
type DBSnapshot struct {
	HostID          string            `json:"host_id"`
	TS              int64             `json:"ts"`
	Status          string            `json:"status"` // up | degraded | down
	Engine          string            `json:"engine"` // openGauss | oGRAC | openGauss + oGRAC
	Version         string            `json:"version"`
	Role            string            `json:"role"` // Primary | Standby | Reformer | Member | Standalone
	ReadOnly        bool              `json:"read_only"`
	ScrapeMS        int64             `json:"scrape_ms"`
	ScrapeError     string            `json:"scrape_error,omitempty"`
	ParamTotal      int               `json:"param_total"`
	ParamDriftCount int               `json:"param_drift_count"`
	HasOGRAC        bool              `json:"has_ograc"`
	CMSHealthy      bool              `json:"cms_healthy"`
	Point           DBMetricPoint     `json:"point"`
	Payload         DBSnapshotPayload `json:"payload"`
}

// DBSummary is the compact database health summary embedded in HostOverview and Databases list views.
type DBSummary struct {
	TS               int64   `json:"ts"`
	Status           string  `json:"status"` // up | degraded | down
	Engine           string  `json:"engine"`
	Version          string  `json:"version"`
	Role             string  `json:"role"`
	Port             int     `json:"port,omitempty"`
	UptimeSec        uint64  `json:"uptime_sec,omitempty"`
	ReadOnly         bool    `json:"read_only"`
	PingMS           float64 `json:"ping_ms"`
	SessionsTotal    int     `json:"sessions_total"`
	SessionsActive   int     `json:"sessions_active"`
	SessionsIdleInTx int     `json:"sessions_idle_in_tx"`
	SessionsWaiting  int     `json:"sessions_waiting"`
	MaxConnections   int     `json:"max_connections"`
	ConnUsagePct     float64 `json:"conn_usage_pct"`
	TPSCommit        float64 `json:"tps_commit"`
	TPSRollback      float64 `json:"tps_rollback"`
	CacheHitPct      float64 `json:"cache_hit_pct"`
	SlowQueries      int     `json:"slow_queries"`
	DBSizeBytes      uint64  `json:"db_size_bytes"`
	DSSUsedPct       float64 `json:"dss_used_pct"`
	HasOGRAC         bool    `json:"has_ograc"`
	CMSHealthy       bool    `json:"cms_healthy"`
	OnlineNodes      int     `json:"online_nodes"`
	NodeCount        int     `json:"node_count"`
	DiskReadOnlyTrig bool    `json:"disk_readonly_triggered"`
	ParamTotal       int     `json:"param_total"`
	ParamDriftCount  int     `json:"param_drift_count"`
	LastError        string  `json:"last_error,omitempty"`
}

// ToSummary extracts a compact DBSummary from DBSnapshot.
func (ds *DBSnapshot) ToSummary() *DBSummary {
	if ds == nil {
		return nil
	}
	var onlineNodes, nodeCount int
	var diskRO bool
	if ds.Payload.OGRAC != nil {
		onlineNodes = ds.Payload.OGRAC.OnlineNodes
		nodeCount = ds.Payload.OGRAC.NodeCount
		diskRO = ds.Payload.OGRAC.DiskReadOnlyTriggered
	}
	return &DBSummary{
		TS:               ds.TS,
		Status:           ds.Status,
		Engine:           ds.Engine,
		Version:          ds.Version,
		Role:             ds.Role,
		Port:             ds.Payload.Port,
		UptimeSec:        ds.Payload.UptimeSec,
		ReadOnly:         ds.ReadOnly,
		PingMS:           ds.Point.PingMS,
		SessionsTotal:    ds.Point.SessionsTotal,
		SessionsActive:   ds.Point.SessionsActive,
		SessionsIdleInTx: ds.Point.SessionsIdleInTx,
		SessionsWaiting:  ds.Point.SessionsWaiting,
		MaxConnections:   ds.Point.MaxConnections,
		ConnUsagePct:     ds.Point.ConnUsagePct,
		TPSCommit:        ds.Point.TPSCommit,
		TPSRollback:      ds.Point.TPSRollback,
		CacheHitPct:      ds.Point.CacheHitPct,
		SlowQueries:      ds.Point.SlowQueries,
		DBSizeBytes:      ds.Point.DBSizeBytes,
		DSSUsedPct:       ds.Point.DSSUsedPct,
		HasOGRAC:         ds.HasOGRAC,
		CMSHealthy:       ds.CMSHealthy,
		OnlineNodes:      onlineNodes,
		NodeCount:        nodeCount,
		DiskReadOnlyTrig: diskRO,
		ParamTotal:       ds.ParamTotal,
		ParamDriftCount:  ds.ParamDriftCount,
		LastError:        ds.ScrapeError,
	}
}

// NormalizeParamComparableValue canonicalizes booleans, quotes, and byte-size units (e.g. 1G == 1024M == 1048576kB == 1073741824)
// so formatting differences between ogracd.ini / postgresql.conf and DV_PARAMETERS / pg_settings do not trigger false drift.
func NormalizeParamComparableValue(raw string) string {
	s := strings.TrimSpace(raw)
	if len(s) >= 2 && ((s[0] == '\'' && s[len(s)-1] == '\'') || (s[0] == '"' && s[len(s)-1] == '"')) {
		s = strings.TrimSpace(s[1 : len(s)-1])
	}
	lower := strings.ToLower(s)
	switch lower {
	case "true", "on", "yes":
		return "true"
	case "false", "off", "no":
		return "false"
	}
	if bytesVal, ok := parseByteUnitString(lower); ok {
		return "bytes:" + strconv.FormatUint(bytesVal, 10)
	}
	// Canonicalize plain integers / floats (e.g. "85.0" == "85")
	if f, err := strconv.ParseFloat(lower, 64); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
		if f == math.Trunc(f) && math.Abs(f) < 1e16 {
			return strconv.FormatInt(int64(f), 10)
		}
	}
	return lower
}

func parseByteUnitString(lower string) (uint64, bool) {
	if lower == "" {
		return 0, false
	}
	units := []struct {
		suffix string
		mult   uint64
	}{
		{"tb", 1024 * 1024 * 1024 * 1024},
		{"t", 1024 * 1024 * 1024 * 1024},
		{"gb", 1024 * 1024 * 1024},
		{"g", 1024 * 1024 * 1024},
		{"mb", 1024 * 1024},
		{"m", 1024 * 1024},
		{"kb", 1024},
		{"k", 1024},
		{"b", 1},
	}
	for _, u := range units {
		if strings.HasSuffix(lower, u.suffix) {
			numPart := strings.TrimSpace(strings.TrimSuffix(lower, u.suffix))
			if numPart == "" {
				continue
			}
			// Require at least one digit and only valid number characters
			if v, err := strconv.ParseUint(numPart, 10, 64); err == nil {
				return v * u.mult, true
			}
			if f, err := strconv.ParseFloat(numPart, 64); err == nil && f >= 0 {
				return uint64(math.Round(f * float64(u.mult))), true
			}
		}
	}
	// Also normalize raw large byte integers (>= 4096 and exact multiple of 1024) so 1073741824 matches 1G!
	if v, err := strconv.ParseUint(lower, 10, 64); err == nil && v >= 4096 && v%1024 == 0 {
		return v, true
	}
	return 0, false
}

// ReconcileParamDrift recomputes ParamTotal and ParamDriftCount on a DBSnapshot in-place.
func (ds *DBSnapshot) ReconcileParamDrift() {
	total := len(ds.Payload.Params)
	drifts := 0
	for i := range ds.Payload.Params {
		p := &ds.Payload.Params[i]
		if p.HasRuntime && p.HasFile {
			eq := NormalizeParamComparableValue(p.RuntimeValue) == NormalizeParamComparableValue(p.FileValue)
			if !p.Drift {
				p.InSync = eq
				p.Drift = !eq
			} else {
				p.InSync = false
			}
		} else if !p.Drift {
			p.InSync = true
		}
		if p.Drift {
			drifts++
		}
	}
	ds.ParamTotal = total
	ds.ParamDriftCount = drifts
}

// SaveDBSnapshot atomically persists the latest DB snapshot, inserts the time-series point,
// and records any parameter changes compared against the previous snapshot.
func (s *Store) SaveDBSnapshot(ctx context.Context, snap DBSnapshot) ([]DBParamChange, error) {
	if snap.HostID == "" {
		return nil, errors.New("host_id is required")
	}
	now := time.Now().Unix()
	if snap.TS <= 0 {
		snap.TS = now
	}
	snap.Point.HostID = snap.HostID
	if snap.Point.TS <= 0 {
		snap.Point.TS = snap.TS
	}
	snap.Point = sanitizeDBPoint(snap.Point)
	if snap.Status == "" {
		if snap.Point.Up {
			snap.Status = DBStatusUp
		} else {
			snap.Status = DBStatusDown
		}
	}
	snap.ReconcileParamDrift()
	if snap.Payload.OGRAC != nil && snap.Payload.OGRAC.Detected {
		snap.HasOGRAC = true
		snap.CMSHealthy = snap.Payload.OGRAC.CMSOnline && snap.Payload.OGRAC.DSSOnline && snap.Payload.OGRAC.OGRACDOnline && !snap.Payload.OGRAC.DiskReadOnlyTriggered
		for _, res := range snap.Payload.OGRAC.Resources {
			if !strings.EqualFold(res.Stat, "ONLINE") {
				snap.CMSHealthy = false
				break
			}
		}
		if !snap.CMSHealthy && snap.Status == DBStatusUp {
			snap.Status = DBStatusDegraded
		}
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	// 1. Read previous snapshot params (if any) to compute parameter change events.
	var prevPayloadJSON string
	prevErr := tx.QueryRowContext(ctx, `SELECT snapshot_json FROM db_latest_snapshot WHERE host_id = ?`, snap.HostID).Scan(&prevPayloadJSON)
	var detectedChanges []DBParamChange
	if prevErr == nil && prevPayloadJSON != "" && len(snap.Payload.Params) > 0 {
		var prevPayload DBSnapshotPayload
		if json.Unmarshal([]byte(prevPayloadJSON), &prevPayload) == nil && len(prevPayload.Params) > 0 {
			detectedChanges = diffDBParams(snap.HostID, snap.TS, prevPayload.Params, snap.Payload.Params)
		}
	}

	// 2. Upsert db_latest_snapshot.
	ptBytes, _ := json.Marshal(snap.Point)
	payloadBytes, _ := json.Marshal(snap.Payload)
	_, err = tx.ExecContext(ctx, `
		INSERT INTO db_latest_snapshot (
			host_id, ts, status, engine, version, role, read_only,
			scrape_ms, scrape_error, param_total, param_drift_count,
			has_ograc, cms_healthy, point_json, snapshot_json
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(host_id) DO UPDATE SET
			ts = excluded.ts,
			status = excluded.status,
			engine = CASE WHEN excluded.engine != '' THEN excluded.engine ELSE db_latest_snapshot.engine END,
			version = CASE WHEN excluded.version != '' THEN excluded.version ELSE db_latest_snapshot.version END,
			role = CASE WHEN excluded.role != '' THEN excluded.role ELSE db_latest_snapshot.role END,
			read_only = excluded.read_only,
			scrape_ms = excluded.scrape_ms,
			scrape_error = excluded.scrape_error,
			param_total = excluded.param_total,
			param_drift_count = excluded.param_drift_count,
			has_ograc = excluded.has_ograc,
			cms_healthy = excluded.cms_healthy,
			point_json = excluded.point_json,
			snapshot_json = excluded.snapshot_json
	`,
		snap.HostID, snap.TS, snap.Status, snap.Engine, snap.Version, snap.Role, boolToInt(snap.ReadOnly),
		snap.ScrapeMS, snap.ScrapeError, snap.ParamTotal, snap.ParamDriftCount,
		boolToInt(snap.HasOGRAC), boolToInt(snap.CMSHealthy), string(ptBytes), string(payloadBytes),
	)
	if err != nil {
		return nil, err
	}

	// 3. Insert time-series sample into db_metrics_raw.
	p := snap.Point
	_, err = tx.ExecContext(ctx, `
		INSERT OR REPLACE INTO db_metrics_raw (
			host_id, ts, up, ping_ms,
			sessions_total, sessions_active, sessions_idle_in_tx, sessions_waiting, max_connections, conn_usage_pct,
			tps_commit, tps_rollback, qps, cache_hit_pct,
			slow_queries, deadlocks_delta, db_size_bytes, dss_used_pct, read_only
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`,
		snap.HostID, p.TS, boolToInt(p.Up), p.PingMS,
		p.SessionsTotal, p.SessionsActive, p.SessionsIdleInTx, p.SessionsWaiting, p.MaxConnections, p.ConnUsagePct,
		p.TPSCommit, p.TPSRollback, p.QPS, p.CacheHitPct,
		p.SlowQueries, p.DeadlocksDelta, int64(p.DBSizeBytes), p.DSSUsedPct, boolToInt(p.ReadOnly),
	)
	if err != nil {
		return nil, err
	}

	// 4. Persist detected parameter changes.
	for i := range detectedChanges {
		ch := &detectedChanges[i]
		res, err := tx.ExecContext(ctx, `
			INSERT INTO db_param_changes (host_id, ts, category, source, param_name, old_value, new_value)
			VALUES (?, ?, ?, ?, ?, ?, ?)
		`, ch.HostID, ch.TS, ch.Category, ch.Source, ch.ParamName, ch.OldValue, ch.NewValue)
		if err != nil {
			return nil, err
		}
		if id, err := res.LastInsertId(); err == nil {
			ch.ID = id
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return detectedChanges, nil
}

func diffDBParams(hostID string, ts int64, prevList, currList []DBParamItem) []DBParamChange {
	type key struct {
		cat  string
		name string
	}
	prevMap := make(map[key]DBParamItem, len(prevList))
	for _, p := range prevList {
		prevMap[key{cat: strings.ToLower(p.Category), name: strings.ToUpper(p.Name)}] = p
	}
	var out []DBParamChange
	for _, cur := range currList {
		k := key{cat: strings.ToLower(cur.Category), name: strings.ToUpper(cur.Name)}
		old, ok := prevMap[k]
		if !ok {
			continue
		}
		if old.HasRuntime && cur.HasRuntime && strings.TrimSpace(old.RuntimeValue) != strings.TrimSpace(cur.RuntimeValue) {
			out = append(out, DBParamChange{
				HostID:    hostID,
				TS:        ts,
				Category:  cur.Category,
				Source:    "runtime",
				ParamName: cur.Name,
				OldValue:  old.RuntimeValue,
				NewValue:  cur.RuntimeValue,
			})
		}
		if old.HasFile && cur.HasFile && strings.TrimSpace(old.FileValue) != strings.TrimSpace(cur.FileValue) {
			out = append(out, DBParamChange{
				HostID:    hostID,
				TS:        ts,
				Category:  cur.Category,
				Source:    "file",
				ParamName: cur.Name,
				OldValue:  old.FileValue,
				NewValue:  cur.FileValue,
			})
		}
	}
	return out
}

func sanitizeDBPoint(p DBMetricPoint) DBMetricPoint {
	p.PingMS = clampNonNeg(p.PingMS)
	if p.SessionsTotal < 0 {
		p.SessionsTotal = 0
	}
	if p.SessionsActive < 0 {
		p.SessionsActive = 0
	}
	if p.SessionsIdleInTx < 0 {
		p.SessionsIdleInTx = 0
	}
	if p.SessionsWaiting < 0 {
		p.SessionsWaiting = 0
	}
	if p.MaxConnections < 0 {
		p.MaxConnections = 0
	}
	if p.MaxConnections > 0 && p.ConnUsagePct <= 0 && p.SessionsTotal > 0 {
		p.ConnUsagePct = (float64(p.SessionsTotal) / float64(p.MaxConnections)) * 100
	}
	p.ConnUsagePct = clampPctVal(p.ConnUsagePct)
	p.TPSCommit = clampNonNeg(p.TPSCommit)
	p.TPSRollback = clampNonNeg(p.TPSRollback)
	p.QPS = clampNonNeg(p.QPS)
	p.CacheHitPct = clampPctVal(p.CacheHitPct)
	p.DSSUsedPct = clampPctVal(p.DSSUsedPct)
	if p.SlowQueries < 0 {
		p.SlowQueries = 0
	}
	if p.DeadlocksDelta < 0 {
		p.DeadlocksDelta = 0
	}
	return p
}

func clampNonNeg(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return 0
	}
	return v
}

func clampPctVal(v float64) float64 {
	v = clampNonNeg(v)
	if v > 100 {
		return 100
	}
	return v
}

const dbSnapshotCols = `
	host_id, ts, status, engine, version, role, read_only,
	scrape_ms, scrape_error, param_total, param_drift_count,
	has_ograc, cms_healthy, point_json, snapshot_json
`

func scanDBSnapshot(scanner interface{ Scan(dest ...any) error }) (DBSnapshot, error) {
	var ds DBSnapshot
	var roInt, ogracInt, cmsInt int
	var ptJSON, snapJSON string
	err := scanner.Scan(
		&ds.HostID, &ds.TS, &ds.Status, &ds.Engine, &ds.Version, &ds.Role, &roInt,
		&ds.ScrapeMS, &ds.ScrapeError, &ds.ParamTotal, &ds.ParamDriftCount,
		&ogracInt, &cmsInt, &ptJSON, &snapJSON,
	)
	if err != nil {
		return DBSnapshot{}, err
	}
	ds.ReadOnly = roInt != 0
	ds.HasOGRAC = ogracInt != 0
	ds.CMSHealthy = cmsInt != 0
	_ = json.Unmarshal([]byte(ptJSON), &ds.Point)
	_ = json.Unmarshal([]byte(snapJSON), &ds.Payload)
	return ds, nil
}

// GetDBSnapshot fetches the latest database snapshot for a host.
func (s *Store) GetDBSnapshot(ctx context.Context, hostID string) (*DBSnapshot, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+dbSnapshotCols+` FROM db_latest_snapshot WHERE host_id = ?`, hostID)
	ds, err := scanDBSnapshot(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &ds, nil
}

// ListAllDBSnapshots returns a map of host_id -> *DBSnapshot across all hosts.
func (s *Store) ListAllDBSnapshots(ctx context.Context) (map[string]*DBSnapshot, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+dbSnapshotCols+` FROM db_latest_snapshot`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make(map[string]*DBSnapshot)
	for rows.Next() {
		ds, err := scanDBSnapshot(rows)
		if err != nil {
			return nil, err
		}
		cp := ds
		out[ds.HostID] = &cp
	}
	return out, rows.Err()
}

// DeleteDBSnapshot removes stored DB snapshot data for a host.
func (s *Store) DeleteDBSnapshot(ctx context.Context, hostID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM db_latest_snapshot WHERE host_id = ?`, hostID)
	return err
}

// QueryDBMetricsSeries queries database time-series metrics within [fromTS, toTS].
func (s *Store) QueryDBMetricsSeries(ctx context.Context, hostID string, fromTS, toTS int64) ([]DBMetricPoint, error) {
	if toTS <= 0 {
		toTS = time.Now().Unix()
	}
	if fromTS <= 0 || fromTS >= toTS {
		fromTS = toTS - 3600
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT host_id, ts, up, ping_ms,
		       sessions_total, sessions_active, sessions_idle_in_tx, sessions_waiting, max_connections, conn_usage_pct,
		       tps_commit, tps_rollback, qps, cache_hit_pct,
		       slow_queries, deadlocks_delta, db_size_bytes, dss_used_pct, read_only
		FROM db_metrics_raw
		WHERE host_id = ? AND ts >= ? AND ts <= ?
		ORDER BY ts ASC
	`, hostID, fromTS, toTS)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]DBMetricPoint, 0, 128)
	for rows.Next() {
		var p DBMetricPoint
		var upInt, roInt int
		var dbSize int64
		if err := rows.Scan(
			&p.HostID, &p.TS, &upInt, &p.PingMS,
			&p.SessionsTotal, &p.SessionsActive, &p.SessionsIdleInTx, &p.SessionsWaiting, &p.MaxConnections, &p.ConnUsagePct,
			&p.TPSCommit, &p.TPSRollback, &p.QPS, &p.CacheHitPct,
			&p.SlowQueries, &p.DeadlocksDelta, &dbSize, &p.DSSUsedPct, &roInt,
		); err != nil {
			return nil, err
		}
		p.Up = upInt != 0
		p.ReadOnly = roInt != 0
		if dbSize > 0 {
			p.DBSizeBytes = uint64(dbSize)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// ListDBParamChanges returns the most recent parameter change events for a host (or all hosts if hostID == "").
func (s *Store) ListDBParamChanges(ctx context.Context, hostID string, limit int) ([]DBParamChange, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	var (
		rows *sql.Rows
		err  error
	)
	if hostID != "" {
		rows, err = s.db.QueryContext(ctx, `
			SELECT id, host_id, ts, category, source, param_name, old_value, new_value
			FROM db_param_changes
			WHERE host_id = ?
			ORDER BY ts DESC, id DESC
			LIMIT ?
		`, hostID, limit)
	} else {
		rows, err = s.db.QueryContext(ctx, `
			SELECT id, host_id, ts, category, source, param_name, old_value, new_value
			FROM db_param_changes
			ORDER BY ts DESC, id DESC
			LIMIT ?
		`, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]DBParamChange, 0, 16)
	for rows.Next() {
		var ch DBParamChange
		if err := rows.Scan(&ch.ID, &ch.HostID, &ch.TS, &ch.Category, &ch.Source, &ch.ParamName, &ch.OldValue, &ch.NewValue); err != nil {
			return nil, err
		}
		out = append(out, ch)
	}
	return out, rows.Err()
}

// DefaultDBAlertRules returns the 3 built-in openGauss / oGRAC alert rules.
func DefaultDBAlertRules(now int64) []AlertRule {
	if now <= 0 {
		now = time.Now().Unix()
	}
	return []AlertRule{
		{
			ID:          "builtin-db-down",
			Name:        "Database Instance Down",
			Enabled:     true,
			Builtin:     true,
			RuleType:    RuleTypeDBDown,
			EntityType:  EntityTypeHost,
			Severity:    SeverityCritical,
			Threshold:   0,
			DurationSec: 30,
			ChannelIDs:  []string{},
			CreatedAt:   now,
			UpdatedAt:   now,
		},
		{
			ID:          "builtin-db-connections",
			Name:        "Database Connection Pool High",
			Enabled:     true,
			Builtin:     true,
			RuleType:    RuleTypeDBConnections,
			EntityType:  EntityTypeHost,
			Severity:    SeverityWarning,
			Threshold:   85,
			DurationSec: 60,
			ChannelIDs:  []string{},
			CreatedAt:   now,
			UpdatedAt:   now,
		},
		{
			ID:          "builtin-db-ograc-cluster",
			Name:        "oGRAC Cluster / CMS Disk ReadOnly Degraded",
			Enabled:     true,
			Builtin:     true,
			RuleType:    RuleTypeDBOGRACCluster,
			EntityType:  EntityTypeHost,
			Severity:    SeverityCritical,
			Threshold:   0,
			DurationSec: 30,
			ChannelIDs:  []string{},
			CreatedAt:   now,
			UpdatedAt:   now,
		},
	}
}

// EnsureDefaultDBAlertRules seeds the 3 database / oGRAC alert rules once when a DB host first reports or is added.
func (s *Store) EnsureDefaultDBAlertRules(ctx context.Context) error {
	if val, ok, err := s.GetAppSetting(ctx, "db_rules_seeded"); err == nil && ok && val == "1" {
		return nil
	}
	now := time.Now().Unix()
	for _, r := range DefaultDBAlertRules(now) {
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
	return s.SetAppSetting(ctx, "db_rules_seeded", "1")
}
