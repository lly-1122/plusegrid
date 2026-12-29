package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	_ "modernc.org/sqlite"
)

var (
	// ErrNotFound is returned when a requested entity does not exist.
	ErrNotFound = errors.New("not found")
	// ErrConflict is returned on uniqueness violations.
	ErrConflict = errors.New("conflict")
)

// Store manages all SQLite WAL persistence for PulseGrid.
type Store struct {
	db *sql.DB
}

// Open initializes the SQLite WAL database and runs schema migrations.
func Open(dbPath string) (*Store, error) {
	if dbPath != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(dbPath), 0o750); err != nil {
			return nil, fmt.Errorf("create db directory: %w", err)
		}
	}

	dsn := dbPath
	if dbPath != ":memory:" {
		dsn = fmt.Sprintf("file:%s?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(ON)&_pragma=temp_store(MEMORY)", filepath.ToSlash(dbPath))
	} else {
		dsn = "file::memory:?cache=shared&_pragma=busy_timeout(5000)&_pragma=foreign_keys(ON)"
	}

	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	// Single open connection avoids SQLITE_BUSY write contention under concurrent ingest/downsample.
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ping sqlite: %w", err)
	}

	s := &Store{db: db}
	if err := s.migrate(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate sqlite: %w", err)
	}
	return s, nil
}

// Close closes the underlying database.
func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

// DB exposes the underlying *sql.DB for diagnostics/tests.
func (s *Store) DB() *sql.DB {
	return s.db
}

func (s *Store) migrate(ctx context.Context) error {
	pragmas := []string{
		`PRAGMA journal_mode=WAL;`,
		`PRAGMA synchronous=NORMAL;`,
		`PRAGMA busy_timeout=5000;`,
		`PRAGMA foreign_keys=ON;`,
	}
	for _, p := range pragmas {
		if _, err := s.db.ExecContext(ctx, p); err != nil {
			return fmt.Errorf("exec %q: %w", p, err)
		}
	}

	stmts := []string{
		`CREATE TABLE IF NOT EXISTS users (
			id TEXT PRIMARY KEY,
			username TEXT NOT NULL UNIQUE,
			password_hash TEXT NOT NULL,
			role TEXT NOT NULL DEFAULT 'admin',
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS sessions (
			id TEXT PRIMARY KEY,
			user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			token_hash TEXT NOT NULL UNIQUE,
			expires_at INTEGER NOT NULL,
			created_at INTEGER NOT NULL,
			ip TEXT NOT NULL DEFAULT '',
			user_agent TEXT NOT NULL DEFAULT ''
		);`,
		`CREATE INDEX IF NOT EXISTS idx_sessions_expires ON sessions(expires_at);`,

		`CREATE TABLE IF NOT EXISTS hosts (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			hostname TEXT NOT NULL DEFAULT '',
			os TEXT NOT NULL DEFAULT '',
			platform TEXT NOT NULL DEFAULT '',
			arch TEXT NOT NULL DEFAULT '',
			kernel TEXT NOT NULL DEFAULT '',
			cpu_model TEXT NOT NULL DEFAULT '',
			cpu_cores INTEGER NOT NULL DEFAULT 0,
			mem_total_bytes INTEGER NOT NULL DEFAULT 0,
			disk_total_bytes INTEGER NOT NULL DEFAULT 0,
			ip_addrs_json TEXT NOT NULL DEFAULT '[]',
			tags_json TEXT NOT NULL DEFAULT '[]',
			agent_version TEXT NOT NULL DEFAULT '',
			token_hash TEXT NOT NULL UNIQUE,
			config_json TEXT NOT NULL DEFAULT '{}',
			config_etag TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT 'pending',
			last_seen_at INTEGER NOT NULL DEFAULT 0,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		);`,
		`CREATE INDEX IF NOT EXISTS idx_hosts_token_hash ON hosts(token_hash);`,

		`CREATE TABLE IF NOT EXISTS host_latest_metrics (
			host_id TEXT PRIMARY KEY REFERENCES hosts(id) ON DELETE CASCADE,
			ts INTEGER NOT NULL,
			cpu_pct REAL NOT NULL,
			mem_pct REAL NOT NULL,
			mem_used_bytes INTEGER NOT NULL,
			mem_total_bytes INTEGER NOT NULL,
			swap_pct REAL NOT NULL,
			disk_pct REAL NOT NULL,
			disk_used_bytes INTEGER NOT NULL,
			disk_total_bytes INTEGER NOT NULL,
			disk_read_bps REAL NOT NULL,
			disk_write_bps REAL NOT NULL,
			net_rx_bps REAL NOT NULL,
			net_tx_bps REAL NOT NULL,
			load1 REAL NOT NULL,
			load5 REAL NOT NULL,
			load15 REAL NOT NULL,
			uptime_sec INTEGER NOT NULL,
			procs_total INTEGER NOT NULL,
			procs_running INTEGER NOT NULL,
			temp_c REAL NOT NULL DEFAULT 0
		);`,

		`CREATE TABLE IF NOT EXISTS host_metrics_raw (
			host_id TEXT NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
			ts INTEGER NOT NULL,
			cpu_pct REAL NOT NULL,
			mem_pct REAL NOT NULL,
			mem_used_bytes INTEGER NOT NULL,
			mem_total_bytes INTEGER NOT NULL,
			swap_pct REAL NOT NULL,
			disk_pct REAL NOT NULL,
			disk_used_bytes INTEGER NOT NULL,
			disk_total_bytes INTEGER NOT NULL,
			disk_read_bps REAL NOT NULL,
			disk_write_bps REAL NOT NULL,
			net_rx_bps REAL NOT NULL,
			net_tx_bps REAL NOT NULL,
			load1 REAL NOT NULL,
			load5 REAL NOT NULL,
			load15 REAL NOT NULL,
			uptime_sec INTEGER NOT NULL,
			procs_total INTEGER NOT NULL,
			procs_running INTEGER NOT NULL,
			temp_c REAL NOT NULL DEFAULT 0,
			PRIMARY KEY (host_id, ts)
		);`,
		`CREATE INDEX IF NOT EXISTS idx_host_metrics_raw_ts ON host_metrics_raw(ts);`,

		`CREATE TABLE IF NOT EXISTS host_metrics_5m (
			host_id TEXT NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
			bucket_ts INTEGER NOT NULL,
			samples INTEGER NOT NULL,
			cpu_avg REAL NOT NULL,
			cpu_max REAL NOT NULL,
			cpu_p95 REAL NOT NULL,
			mem_avg REAL NOT NULL,
			mem_max REAL NOT NULL,
			mem_p95 REAL NOT NULL,
			disk_avg REAL NOT NULL,
			disk_max REAL NOT NULL,
			disk_read_avg REAL NOT NULL,
			disk_write_avg REAL NOT NULL,
			net_rx_avg REAL NOT NULL,
			net_rx_max REAL NOT NULL,
			net_tx_avg REAL NOT NULL,
			net_tx_max REAL NOT NULL,
			load1_avg REAL NOT NULL,
			load1_max REAL NOT NULL,
			PRIMARY KEY (host_id, bucket_ts)
		);`,
		`CREATE INDEX IF NOT EXISTS idx_host_metrics_5m_ts ON host_metrics_5m(bucket_ts);`,

		`CREATE TABLE IF NOT EXISTS host_metrics_1h (
			host_id TEXT NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
			bucket_ts INTEGER NOT NULL,
			samples INTEGER NOT NULL,
			cpu_avg REAL NOT NULL,
			cpu_max REAL NOT NULL,
			cpu_p95 REAL NOT NULL,
			mem_avg REAL NOT NULL,
			mem_max REAL NOT NULL,
			mem_p95 REAL NOT NULL,
			disk_avg REAL NOT NULL,
			disk_max REAL NOT NULL,
			disk_read_avg REAL NOT NULL,
			disk_write_avg REAL NOT NULL,
			net_rx_avg REAL NOT NULL,
			net_rx_max REAL NOT NULL,
			net_tx_avg REAL NOT NULL,
			net_tx_max REAL NOT NULL,
			load1_avg REAL NOT NULL,
			load1_max REAL NOT NULL,
			PRIMARY KEY (host_id, bucket_ts)
		);`,
		`CREATE INDEX IF NOT EXISTS idx_host_metrics_1h_ts ON host_metrics_1h(bucket_ts);`,

		`CREATE TABLE IF NOT EXISTS container_latest (
			host_id TEXT NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
			container_id TEXT NOT NULL,
			ts INTEGER NOT NULL,
			name TEXT NOT NULL,
			image TEXT NOT NULL,
			state TEXT NOT NULL,
			status_text TEXT NOT NULL,
			cpu_pct REAL NOT NULL,
			mem_used_bytes INTEGER NOT NULL,
			mem_limit_bytes INTEGER NOT NULL,
			mem_pct REAL NOT NULL,
			net_rx_bps REAL NOT NULL,
			net_tx_bps REAL NOT NULL,
			block_read_bps REAL NOT NULL,
			block_write_bps REAL NOT NULL,
			pids INTEGER NOT NULL,
			PRIMARY KEY (host_id, container_id)
		);`,

		`CREATE TABLE IF NOT EXISTS container_metrics (
			host_id TEXT NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
			container_id TEXT NOT NULL,
			ts INTEGER NOT NULL,
			name TEXT NOT NULL,
			image TEXT NOT NULL,
			state TEXT NOT NULL,
			status_text TEXT NOT NULL,
			cpu_pct REAL NOT NULL,
			mem_used_bytes INTEGER NOT NULL,
			mem_limit_bytes INTEGER NOT NULL,
			mem_pct REAL NOT NULL,
			net_rx_bps REAL NOT NULL,
			net_tx_bps REAL NOT NULL,
			block_read_bps REAL NOT NULL,
			block_write_bps REAL NOT NULL,
			pids INTEGER NOT NULL,
			PRIMARY KEY (host_id, container_id, ts)
		);`,
		`CREATE INDEX IF NOT EXISTS idx_container_metrics_ts ON container_metrics(ts);`,

		`CREATE TABLE IF NOT EXISTS monitors (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			type TEXT NOT NULL,
			target TEXT NOT NULL,
			group_name TEXT NOT NULL DEFAULT '',
			tags_json TEXT NOT NULL DEFAULT '[]',
			enabled INTEGER NOT NULL DEFAULT 1,
			interval_sec INTEGER NOT NULL DEFAULT 60,
			timeout_sec INTEGER NOT NULL DEFAULT 10,
			retry_count INTEGER NOT NULL DEFAULT 1,
			failure_threshold INTEGER NOT NULL DEFAULT 3,
			recovery_threshold INTEGER NOT NULL DEFAULT 1,
			proxy_url TEXT NOT NULL DEFAULT '',
			use_default_proxy INTEGER NOT NULL DEFAULT 0,
			config_json TEXT NOT NULL DEFAULT '{}',
			status TEXT NOT NULL DEFAULT 'pending',
			consecutive_failures INTEGER NOT NULL DEFAULT 0,
			consecutive_successes INTEGER NOT NULL DEFAULT 0,
			last_check_at INTEGER NOT NULL DEFAULT 0,
			last_status_change_at INTEGER NOT NULL DEFAULT 0,
			last_latency_ms INTEGER NOT NULL DEFAULT 0,
			last_status_code INTEGER NOT NULL DEFAULT 0,
			last_error TEXT NOT NULL DEFAULT '',
			tls_expiry_at INTEGER NOT NULL DEFAULT 0,
			tls_days_left INTEGER NOT NULL DEFAULT 0,
			tls_issuer TEXT NOT NULL DEFAULT '',
			tls_subject TEXT NOT NULL DEFAULT '',
			tls_verified INTEGER NOT NULL DEFAULT 0,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		);`,
		`CREATE INDEX IF NOT EXISTS idx_monitors_enabled ON monitors(enabled);`,

		`CREATE TABLE IF NOT EXISTS monitor_results (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			monitor_id TEXT NOT NULL REFERENCES monitors(id) ON DELETE CASCADE,
			ts INTEGER NOT NULL,
			ok INTEGER NOT NULL,
			status TEXT NOT NULL,
			latency_ms INTEGER NOT NULL DEFAULT 0,
			status_code INTEGER NOT NULL DEFAULT 0,
			error TEXT NOT NULL DEFAULT '',
			tls_days_left INTEGER NOT NULL DEFAULT 0,
			tls_expiry_at INTEGER NOT NULL DEFAULT 0
		);`,
		`CREATE INDEX IF NOT EXISTS idx_monitor_results_mon_ts ON monitor_results(monitor_id, ts DESC, id DESC);`,
		`CREATE INDEX IF NOT EXISTS idx_monitor_results_ts ON monitor_results(ts);`,

		`CREATE TABLE IF NOT EXISTS alert_rules (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			enabled INTEGER NOT NULL DEFAULT 1,
			builtin INTEGER NOT NULL DEFAULT 0,
			rule_type TEXT NOT NULL,
			entity_type TEXT NOT NULL,
			scope_json TEXT NOT NULL DEFAULT '{}',
			severity TEXT NOT NULL DEFAULT 'warning',
			threshold REAL NOT NULL DEFAULT 0,
			duration_sec INTEGER NOT NULL DEFAULT 0,
			channel_ids_json TEXT NOT NULL DEFAULT '[]',
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		);`,
		`CREATE INDEX IF NOT EXISTS idx_alert_rules_enabled ON alert_rules(enabled);`,

		`CREATE TABLE IF NOT EXISTS incidents (
			id TEXT PRIMARY KEY,
			rule_id TEXT REFERENCES alert_rules(id) ON DELETE SET NULL,
			rule_name TEXT NOT NULL DEFAULT '',
			dedup_key TEXT NOT NULL,
			entity_type TEXT NOT NULL,
			entity_id TEXT NOT NULL,
			entity_name TEXT NOT NULL DEFAULT '',
			severity TEXT NOT NULL,
			status TEXT NOT NULL DEFAULT 'open',
			title TEXT NOT NULL,
			summary TEXT NOT NULL DEFAULT '',
			snapshot_json TEXT NOT NULL DEFAULT '{}',
			triggered_at INTEGER NOT NULL,
			acknowledged_at INTEGER NOT NULL DEFAULT 0,
			acknowledged_by TEXT NOT NULL DEFAULT '',
			resolved_at INTEGER NOT NULL DEFAULT 0,
			resolve_reason TEXT NOT NULL DEFAULT '',
			last_notified_at INTEGER NOT NULL DEFAULT 0,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		);`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_incidents_active_dedup ON incidents(dedup_key) WHERE status IN ('open', 'acknowledged');`,
		`CREATE INDEX IF NOT EXISTS idx_incidents_status_triggered ON incidents(status, triggered_at DESC);`,
		`CREATE INDEX IF NOT EXISTS idx_incidents_entity_status ON incidents(entity_type, entity_id, status);`,
		`CREATE INDEX IF NOT EXISTS idx_incidents_resolved_at ON incidents(resolved_at);`,

		`CREATE TABLE IF NOT EXISTS incident_events (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			incident_id TEXT NOT NULL REFERENCES incidents(id) ON DELETE CASCADE,
			type TEXT NOT NULL,
			actor TEXT NOT NULL DEFAULT '',
			message TEXT NOT NULL DEFAULT '',
			meta_json TEXT NOT NULL DEFAULT '{}',
			ts INTEGER NOT NULL
		);`,
		`CREATE INDEX IF NOT EXISTS idx_incident_events_inc_ts ON incident_events(incident_id, ts ASC, id ASC);`,

		`CREATE TABLE IF NOT EXISTS notification_channels (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			type TEXT NOT NULL,
			enabled INTEGER NOT NULL DEFAULT 1,
			notify_on_resolve INTEGER NOT NULL DEFAULT 1,
			min_severity TEXT NOT NULL DEFAULT 'warning',
			config_json TEXT NOT NULL DEFAULT '{}',
			proxy_url TEXT NOT NULL DEFAULT '',
			use_default_proxy INTEGER NOT NULL DEFAULT 0,
			last_status TEXT NOT NULL DEFAULT '',
			last_error TEXT NOT NULL DEFAULT '',
			last_sent_at INTEGER NOT NULL DEFAULT 0,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		);`,
		`CREATE INDEX IF NOT EXISTS idx_notification_channels_enabled ON notification_channels(enabled);`,

		`CREATE TABLE IF NOT EXISTS silences (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL DEFAULT '',
			entity_type TEXT NOT NULL DEFAULT '',
			entity_id TEXT NOT NULL DEFAULT '',
			rule_id TEXT NOT NULL DEFAULT '',
			starts_at INTEGER NOT NULL,
			ends_at INTEGER NOT NULL,
			created_by TEXT NOT NULL DEFAULT '',
			comment TEXT NOT NULL DEFAULT '',
			created_at INTEGER NOT NULL
		);`,
		`CREATE INDEX IF NOT EXISTS idx_silences_window ON silences(starts_at, ends_at);`,

		`CREATE TABLE IF NOT EXISTS app_settings (
			key TEXT PRIMARY KEY,
			value TEXT NOT NULL,
			updated_at INTEGER NOT NULL
		);`,

		`CREATE TABLE IF NOT EXISTS router_latest_snapshot (
			host_id TEXT PRIMARY KEY REFERENCES hosts(id) ON DELETE CASCADE,
			ts INTEGER NOT NULL,
			role TEXT NOT NULL DEFAULT '',
			scrape_ms INTEGER NOT NULL DEFAULT 0,
			scrape_error TEXT NOT NULL DEFAULT '',
			cpu_softirq_pct REAL NOT NULL DEFAULT 0,
			cpu0_softirq_pct REAL NOT NULL DEFAULT 0,
			cpu1_softirq_pct REAL NOT NULL DEFAULT 0,
			mem_avail_bytes INTEGER NOT NULL DEFAULT 0,
			conntrack_entries INTEGER NOT NULL DEFAULT 0,
			conntrack_limit INTEGER NOT NULL DEFAULT 0,
			has_campus_guards INTEGER NOT NULL DEFAULT 0,
			ua3f_up INTEGER NOT NULL DEFAULT -1,
			ua3f_tc_ebpf_up INTEGER NOT NULL DEFAULT -1,
			ttl_hl_128_ok INTEGER NOT NULL DEFAULT -1,
			wan6_keepalive_ok INTEGER NOT NULL DEFAULT -1,
			wan6_fail_count INTEGER NOT NULL DEFAULT 0,
			campus_auth_ok INTEGER NOT NULL DEFAULT -1,
			wifi_clients_count INTEGER NOT NULL DEFAULT 0,
			wifi_radio_up INTEGER NOT NULL DEFAULT -1,
			snapshot_json TEXT NOT NULL DEFAULT '{}'
		);`,

		`CREATE TABLE IF NOT EXISTS router_metrics_raw (
			host_id TEXT NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
			ts INTEGER NOT NULL,
			cpu0_pct REAL NOT NULL DEFAULT 0,
			cpu1_pct REAL NOT NULL DEFAULT 0,
			cpu0_softirq_pct REAL NOT NULL DEFAULT 0,
			cpu1_softirq_pct REAL NOT NULL DEFAULT 0,
			conntrack_entries INTEGER NOT NULL DEFAULT 0,
			conntrack_limit INTEGER NOT NULL DEFAULT 0,
			wifi_clients_count INTEGER NOT NULL DEFAULT 0,
			wifi_avg_signal_dbm REAL NOT NULL DEFAULT 0,
			wifi_min_signal_dbm REAL NOT NULL DEFAULT 0,
			temp_c REAL NOT NULL DEFAULT 0,
			mem_avail_bytes INTEGER NOT NULL DEFAULT 0,
			guards_ok INTEGER NOT NULL DEFAULT -1,
			wifi_radio_up INTEGER NOT NULL DEFAULT -1,
			PRIMARY KEY (host_id, ts)
		);`,
		`CREATE INDEX IF NOT EXISTS idx_router_metrics_raw_ts ON router_metrics_raw(ts);`,

		`CREATE TABLE IF NOT EXISTS router_metrics_1h (
			host_id TEXT NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
			bucket_ts INTEGER NOT NULL,
			samples INTEGER NOT NULL,
			cpu0_softirq_avg REAL NOT NULL DEFAULT 0,
			cpu0_softirq_max REAL NOT NULL DEFAULT 0,
			cpu1_softirq_avg REAL NOT NULL DEFAULT 0,
			cpu1_softirq_max REAL NOT NULL DEFAULT 0,
			conntrack_avg REAL NOT NULL DEFAULT 0,
			conntrack_p95 REAL NOT NULL DEFAULT 0,
			conntrack_max INTEGER NOT NULL DEFAULT 0,
			conntrack_limit INTEGER NOT NULL DEFAULT 0,
			mem_avail_min_bytes INTEGER NOT NULL DEFAULT 0,
			guards_samples INTEGER NOT NULL DEFAULT 0,
			guards_ok_samples INTEGER NOT NULL DEFAULT 0,
			wifi_radio_samples INTEGER NOT NULL DEFAULT 0,
			wifi_radio_up_samples INTEGER NOT NULL DEFAULT 0,
			wifi_clients_avg REAL NOT NULL DEFAULT 0,
			wifi_clients_max INTEGER NOT NULL DEFAULT 0,
			wifi_signal_median_dbm REAL NOT NULL DEFAULT 0,
			wifi_signal_min_dbm REAL NOT NULL DEFAULT 0,
			temp_avg REAL NOT NULL DEFAULT 0,
			temp_max REAL NOT NULL DEFAULT 0,
			PRIMARY KEY (host_id, bucket_ts)
		);`,
		`CREATE INDEX IF NOT EXISTS idx_router_metrics_1h_ts ON router_metrics_1h(bucket_ts);`,

		`CREATE TABLE IF NOT EXISTS db_latest_snapshot (
			host_id TEXT PRIMARY KEY REFERENCES hosts(id) ON DELETE CASCADE,
			ts INTEGER NOT NULL,
			status TEXT NOT NULL DEFAULT 'pending',
			engine TEXT NOT NULL DEFAULT '',
			version TEXT NOT NULL DEFAULT '',
			role TEXT NOT NULL DEFAULT '',
			read_only INTEGER NOT NULL DEFAULT 0,
			scrape_ms INTEGER NOT NULL DEFAULT 0,
			scrape_error TEXT NOT NULL DEFAULT '',
			param_total INTEGER NOT NULL DEFAULT 0,
			param_drift_count INTEGER NOT NULL DEFAULT 0,
			has_ograc INTEGER NOT NULL DEFAULT 0,
			cms_healthy INTEGER NOT NULL DEFAULT 1,
			point_json TEXT NOT NULL DEFAULT '{}',
			snapshot_json TEXT NOT NULL DEFAULT '{}'
		);`,

		`CREATE TABLE IF NOT EXISTS db_metrics_raw (
			host_id TEXT NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
			ts INTEGER NOT NULL,
			up INTEGER NOT NULL DEFAULT 0,
			ping_ms REAL NOT NULL DEFAULT 0,
			sessions_total INTEGER NOT NULL DEFAULT 0,
			sessions_active INTEGER NOT NULL DEFAULT 0,
			sessions_idle_in_tx INTEGER NOT NULL DEFAULT 0,
			sessions_waiting INTEGER NOT NULL DEFAULT 0,
			max_connections INTEGER NOT NULL DEFAULT 0,
			conn_usage_pct REAL NOT NULL DEFAULT 0,
			tps_commit REAL NOT NULL DEFAULT 0,
			tps_rollback REAL NOT NULL DEFAULT 0,
			qps REAL NOT NULL DEFAULT 0,
			cache_hit_pct REAL NOT NULL DEFAULT 0,
			slow_queries INTEGER NOT NULL DEFAULT 0,
			deadlocks_delta INTEGER NOT NULL DEFAULT 0,
			db_size_bytes INTEGER NOT NULL DEFAULT 0,
			dss_used_pct REAL NOT NULL DEFAULT 0,
			read_only INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (host_id, ts)
		);`,
		`CREATE INDEX IF NOT EXISTS idx_db_metrics_raw_ts ON db_metrics_raw(ts);`,

		`CREATE TABLE IF NOT EXISTS db_param_changes (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			host_id TEXT NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
			ts INTEGER NOT NULL,
			category TEXT NOT NULL DEFAULT '',
			source TEXT NOT NULL DEFAULT '',
			param_name TEXT NOT NULL,
			old_value TEXT NOT NULL DEFAULT '',
			new_value TEXT NOT NULL DEFAULT ''
		);`,
		`CREATE INDEX IF NOT EXISTS idx_db_param_changes_host_ts ON db_param_changes(host_id, ts DESC, id DESC);`,

		`CREATE TABLE IF NOT EXISTS router_conntrack_records (
			host_id TEXT NOT NULL,
			dev_key TEXT NOT NULL,
			mac TEXT NOT NULL DEFAULT '',
			ip TEXT NOT NULL DEFAULT '',
			name TEXT NOT NULL DEFAULT '',
			peak_entries INTEGER NOT NULL DEFAULT 0,
			peak_ts INTEGER NOT NULL DEFAULT 0,
			unreplied_at_peak INTEGER NOT NULL DEFAULT 0,
			updated_at INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (host_id, dev_key)
		);`,

		`CREATE TABLE IF NOT EXISTS prom_custom_metrics_raw (
			host_id TEXT NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
			ts INTEGER NOT NULL,
			metric_key TEXT NOT NULL,
			value REAL NOT NULL,
			PRIMARY KEY (host_id, metric_key, ts)
		);`,
		`CREATE INDEX IF NOT EXISTS idx_prom_custom_metrics_ts ON prom_custom_metrics_raw(ts);`,
	}

	for _, stmt := range stmts {
		if _, err := s.db.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("exec migration: %w", err)
		}
	}

	// Idempotent column upgrades for existing databases created prior to hourly router rollups.
	for _, col := range []struct {
		table string
		name  string
		ddl   string
	}{
		{"router_metrics_raw", "mem_avail_bytes", `ALTER TABLE router_metrics_raw ADD COLUMN mem_avail_bytes INTEGER NOT NULL DEFAULT 0`},
		{"router_metrics_raw", "guards_ok", `ALTER TABLE router_metrics_raw ADD COLUMN guards_ok INTEGER NOT NULL DEFAULT -1`},
		{"router_metrics_raw", "wifi_radio_up", `ALTER TABLE router_metrics_raw ADD COLUMN wifi_radio_up INTEGER NOT NULL DEFAULT -1`},
	} {
		if err := s.ensureColumn(ctx, col.table, col.name, col.ddl); err != nil {
			return fmt.Errorf("ensure column %s.%s: %w", col.table, col.name, err)
		}
	}

	if err := s.seedBuiltinAlertRulesOnce(ctx); err != nil {
		return fmt.Errorf("seed builtin alert rules: %w", err)
	}
	return nil
}

func (s *Store) ensureColumn(ctx context.Context, table, column, alterDDL string) error {
	rows, err := s.db.QueryContext(ctx, fmt.Sprintf("PRAGMA table_info(%s)", table))
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull int
		var dflt sql.NullString
		var pk int
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			return err
		}
		if name == column {
			return nil
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, alterDDL)
	return err
}

// ComputeConfigETag hashes a HostConfig deterministically.
func ComputeConfigETag(cfg HostConfig) string {
	b, _ := json.Marshal(cfg)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:8])
}

// ---- Users & Sessions ----

// GetAppSetting retrieves a persisted runtime setting by key (returns "", false, nil if unset).
func (s *Store) GetAppSetting(ctx context.Context, key string) (string, bool, error) {
	var val string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM app_settings WHERE key = ?`, key).Scan(&val)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return val, true, nil
}

// SetAppSetting upserts a persisted runtime setting.
func (s *Store) SetAppSetting(ctx context.Context, key, value string) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO app_settings (key, value, updated_at)
		VALUES (?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at
	`, key, value, time.Now().Unix())
	return err
}

func (s *Store) CountUsers(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&n)
	return n, err
}

func (s *Store) CreateUser(ctx context.Context, u User) error {
	now := time.Now().Unix()
	if u.CreatedAt == 0 {
		u.CreatedAt = now
	}
	if u.UpdatedAt == 0 {
		u.UpdatedAt = now
	}
	if u.Role == "" {
		u.Role = "admin"
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO users (id, username, password_hash, role, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)`,
		u.ID, u.Username, u.PasswordHash, u.Role, u.CreatedAt, u.UpdatedAt,
	)
	return err
}

func (s *Store) GetUserByUsername(ctx context.Context, username string) (User, error) {
	var u User
	err := s.db.QueryRowContext(ctx,
		`SELECT id, username, password_hash, role, created_at, updated_at FROM users WHERE username = ?`,
		username,
	).Scan(&u.ID, &u.Username, &u.PasswordHash, &u.Role, &u.CreatedAt, &u.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	return u, err
}

func (s *Store) GetUserByID(ctx context.Context, id string) (User, error) {
	var u User
	err := s.db.QueryRowContext(ctx,
		`SELECT id, username, password_hash, role, created_at, updated_at FROM users WHERE id = ?`,
		id,
	).Scan(&u.ID, &u.Username, &u.PasswordHash, &u.Role, &u.CreatedAt, &u.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	return u, err
}

func (s *Store) UpdateUserPassword(ctx context.Context, userID, passwordHash string) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE users SET password_hash = ?, updated_at = ? WHERE id = ?`,
		passwordHash, time.Now().Unix(), userID,
	)
	if err != nil {
		return err
	}
	aff, _ := res.RowsAffected()
	if aff == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) CreateSession(ctx context.Context, sess Session) error {
	if sess.CreatedAt == 0 {
		sess.CreatedAt = time.Now().Unix()
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO sessions (id, user_id, token_hash, expires_at, created_at, ip, user_agent) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		sess.ID, sess.UserID, sess.TokenHash, sess.ExpiresAt, sess.CreatedAt, sess.IP, sess.UserAgent,
	)
	return err
}

func (s *Store) GetSessionByTokenHash(ctx context.Context, tokenHash string) (Session, User, error) {
	var sess Session
	var u User
	err := s.db.QueryRowContext(ctx, `
		SELECT s.id, s.user_id, s.token_hash, s.expires_at, s.created_at, s.ip, s.user_agent,
		       u.id, u.username, u.password_hash, u.role, u.created_at, u.updated_at
		FROM sessions s
		JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = ?
	`, tokenHash).Scan(
		&sess.ID, &sess.UserID, &sess.TokenHash, &sess.ExpiresAt, &sess.CreatedAt, &sess.IP, &sess.UserAgent,
		&u.ID, &u.Username, &u.PasswordHash, &u.Role, &u.CreatedAt, &u.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, User{}, ErrNotFound
	}
	return sess, u, err
}

func (s *Store) DeleteSessionByTokenHash(ctx context.Context, tokenHash string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, tokenHash)
	return err
}

func (s *Store) DeleteUserSessionsExcept(ctx context.Context, userID, keepTokenHash string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ? AND token_hash != ?`, userID, keepTokenHash)
	return err
}

// ---- Hosts ----

func (s *Store) CreateHost(ctx context.Context, h Host) (Host, error) {
	now := time.Now().Unix()
	if h.CreatedAt == 0 {
		h.CreatedAt = now
	}
	if h.UpdatedAt == 0 {
		h.UpdatedAt = now
	}
	if h.Status == "" {
		h.Status = "pending"
	}
	if h.Config.IntervalSec < 5 {
		h.Config.IntervalSec = 15
	}
	if h.Tags == nil {
		h.Tags = []string{}
	}
	if h.IPAddrs == nil {
		h.IPAddrs = []string{}
	}
	h.Config = h.Config.ForStorage()
	h.ConfigETag = ComputeConfigETag(h.Config)

	tagsJSON, _ := json.Marshal(h.Tags)
	ipsJSON, _ := json.Marshal(h.IPAddrs)
	cfgJSON, _ := json.Marshal(h.Config)

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO hosts (
			id, name, hostname, os, platform, arch, kernel, cpu_model, cpu_cores,
			mem_total_bytes, disk_total_bytes, ip_addrs_json, tags_json, agent_version,
			token_hash, config_json, config_etag, status, last_seen_at, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`,
		h.ID, h.Name, h.Hostname, h.OS, h.Platform, h.Arch, h.Kernel, h.CPUModel, h.CPUCores,
		int64(h.MemTotalBytes), int64(h.DiskTotalBytes), string(ipsJSON), string(tagsJSON), h.AgentVersion,
		h.TokenHash, string(cfgJSON), h.ConfigETag, h.Status, h.LastSeenAt, h.CreatedAt, h.UpdatedAt,
	)
	if err != nil {
		return Host{}, err
	}
	h.Config.PopulateProxyMetadata()
	return h, nil
}

func scanHost(row interface{ Scan(dest ...any) error }) (Host, error) {
	var h Host
	var memTotal, diskTotal int64
	var ipsJSON, tagsJSON, cfgJSON string
	err := row.Scan(
		&h.ID, &h.Name, &h.Hostname, &h.OS, &h.Platform, &h.Arch, &h.Kernel, &h.CPUModel, &h.CPUCores,
		&memTotal, &diskTotal, &ipsJSON, &tagsJSON, &h.AgentVersion,
		&h.TokenHash, &cfgJSON, &h.ConfigETag, &h.Status, &h.LastSeenAt, &h.CreatedAt, &h.UpdatedAt,
	)
	if err != nil {
		return Host{}, err
	}
	if memTotal > 0 {
		h.MemTotalBytes = uint64(memTotal)
	}
	if diskTotal > 0 {
		h.DiskTotalBytes = uint64(diskTotal)
	}
	_ = json.Unmarshal([]byte(ipsJSON), &h.IPAddrs)
	_ = json.Unmarshal([]byte(tagsJSON), &h.Tags)
	h.Config = DefaultHostConfig()
	_ = json.Unmarshal([]byte(cfgJSON), &h.Config)
	h.Config.PopulateProxyMetadata()
	if h.IPAddrs == nil {
		h.IPAddrs = []string{}
	}
	if h.Tags == nil {
		h.Tags = []string{}
	}
	return h, nil
}

const hostSelectCols = `
	id, name, hostname, os, platform, arch, kernel, cpu_model, cpu_cores,
	mem_total_bytes, disk_total_bytes, ip_addrs_json, tags_json, agent_version,
	token_hash, config_json, config_etag, status, last_seen_at, created_at, updated_at
`

func (s *Store) GetHostByID(ctx context.Context, id string) (Host, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+hostSelectCols+` FROM hosts WHERE id = ?`, id)
	h, err := scanHost(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Host{}, ErrNotFound
	}
	return h, err
}

func (s *Store) GetHostByTokenHash(ctx context.Context, tokenHash string) (Host, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+hostSelectCols+` FROM hosts WHERE token_hash = ?`, tokenHash)
	h, err := scanHost(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Host{}, ErrNotFound
	}
	return h, err
}

func (s *Store) UpdateHostSettings(ctx context.Context, id, name string, tags []string, cfg HostConfig) (Host, error) {
	if tags == nil {
		tags = []string{}
	}
	if cfg.IntervalSec < 5 {
		cfg.IntervalSec = 5
	}
	if cfg.IntervalSec > 300 {
		cfg.IntervalSec = 300
	}
	cfg = cfg.ForStorage()
	etag := ComputeConfigETag(cfg)
	tagsJSON, _ := json.Marshal(tags)
	cfgJSON, _ := json.Marshal(cfg)
	now := time.Now().Unix()

	res, err := s.db.ExecContext(ctx, `
		UPDATE hosts
		SET name = ?, tags_json = ?, config_json = ?, config_etag = ?, updated_at = ?
		WHERE id = ?
	`, name, string(tagsJSON), string(cfgJSON), etag, now, id)
	if err != nil {
		return Host{}, err
	}
	if aff, _ := res.RowsAffected(); aff == 0 {
		return Host{}, ErrNotFound
	}
	return s.GetHostByID(ctx, id)
}

func (s *Store) RotateHostToken(ctx context.Context, id, newTokenHash string) error {
	res, err := s.db.ExecContext(ctx, `
		UPDATE hosts SET token_hash = ?, updated_at = ? WHERE id = ?
	`, newTokenHash, time.Now().Unix(), id)
	if err != nil {
		return err
	}
	if aff, _ := res.RowsAffected(); aff == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) DeleteHost(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM hosts WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if aff, _ := res.RowsAffected(); aff == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) TouchHostHeartbeat(ctx context.Context, hostID string, agentVersion string, meta *HostMetaUpdate, seenAt int64) error {
	if seenAt <= 0 {
		seenAt = time.Now().Unix()
	}
	if meta == nil {
		_, err := s.db.ExecContext(ctx, `
			UPDATE hosts
			SET status = 'online', last_seen_at = ?, updated_at = ?,
			    agent_version = CASE WHEN ? != '' THEN ? ELSE agent_version END
			WHERE id = ?
		`, seenAt, seenAt, agentVersion, agentVersion, hostID)
		return err
	}
	ipsJSON, _ := json.Marshal(meta.IPAddrs)
	ver := agentVersion
	if ver == "" {
		ver = meta.AgentVersion
	}
	_, err := s.db.ExecContext(ctx, `
		UPDATE hosts
		SET status = 'online',
		    last_seen_at = ?,
		    updated_at = ?,
		    hostname = CASE WHEN ? != '' THEN ? ELSE hostname END,
		    os = CASE WHEN ? != '' THEN ? ELSE os END,
		    platform = CASE WHEN ? != '' THEN ? ELSE platform END,
		    arch = CASE WHEN ? != '' THEN ? ELSE arch END,
		    kernel = CASE WHEN ? != '' THEN ? ELSE kernel END,
		    cpu_model = CASE WHEN ? != '' THEN ? ELSE cpu_model END,
		    cpu_cores = CASE WHEN ? > 0 THEN ? ELSE cpu_cores END,
		    mem_total_bytes = CASE WHEN ? > 0 THEN ? ELSE mem_total_bytes END,
		    disk_total_bytes = CASE WHEN ? > 0 THEN ? ELSE disk_total_bytes END,
		    ip_addrs_json = CASE WHEN ? != 'null' AND ? != '[]' THEN ? ELSE ip_addrs_json END,
		    agent_version = CASE WHEN ? != '' THEN ? ELSE agent_version END
		WHERE id = ?
	`,
		seenAt, seenAt,
		meta.Hostname, meta.Hostname,
		meta.OS, meta.OS,
		meta.Platform, meta.Platform,
		meta.Arch, meta.Arch,
		meta.Kernel, meta.Kernel,
		meta.CPUModel, meta.CPUModel,
		meta.CPUCores, meta.CPUCores,
		int64(meta.MemTotalBytes), int64(meta.MemTotalBytes),
		int64(meta.DiskTotalBytes), int64(meta.DiskTotalBytes),
		string(ipsJSON), string(ipsJSON), string(ipsJSON),
		ver, ver,
		hostID,
	)
	return err
}

// IngestHostBatch atomically writes host metrics, updates latest snapshot, refreshes containers, and updates host metadata.
func (s *Store) IngestHostBatch(ctx context.Context, hostID string, meta *HostMetaUpdate, points []HostMetricPoint, containers []ContainerMetric, hasContainers bool) error {
	now := time.Now().Unix()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var latestPoint *HostMetricPoint
	if len(points) > 0 {
		stmt, err := tx.PrepareContext(ctx, `
			INSERT OR REPLACE INTO host_metrics_raw (
				host_id, ts, cpu_pct, mem_pct, mem_used_bytes, mem_total_bytes, swap_pct,
				disk_pct, disk_used_bytes, disk_total_bytes, disk_read_bps, disk_write_bps,
				net_rx_bps, net_tx_bps, load1, load5, load15, uptime_sec, procs_total, procs_running, temp_c
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`)
		if err != nil {
			return err
		}
		defer stmt.Close()

		for i := range points {
			p := points[i]
			p.HostID = hostID
			if p.TS <= 0 {
				p.TS = now
			}
			if _, err := stmt.ExecContext(ctx,
				hostID, p.TS, p.CPUPct, p.MemPct, int64(p.MemUsedBytes), int64(p.MemTotalBytes), p.SwapPct,
				p.DiskPct, int64(p.DiskUsedBytes), int64(p.DiskTotalBytes), p.DiskReadBPS, p.DiskWriteBPS,
				p.NetRxBPS, p.NetTxBPS, p.Load1, p.Load5, p.Load15, int64(p.UptimeSec), p.ProcsTotal, p.ProcsRunning, p.TempC,
			); err != nil {
				return err
			}
			if latestPoint == nil || p.TS >= latestPoint.TS {
				cp := p
				latestPoint = &cp
			}
		}
	}

	if latestPoint != nil {
		_, err := tx.ExecContext(ctx, `
			INSERT INTO host_latest_metrics (
				host_id, ts, cpu_pct, mem_pct, mem_used_bytes, mem_total_bytes, swap_pct,
				disk_pct, disk_used_bytes, disk_total_bytes, disk_read_bps, disk_write_bps,
				net_rx_bps, net_tx_bps, load1, load5, load15, uptime_sec, procs_total, procs_running, temp_c
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(host_id) DO UPDATE SET
				ts = excluded.ts,
				cpu_pct = excluded.cpu_pct,
				mem_pct = excluded.mem_pct,
				mem_used_bytes = excluded.mem_used_bytes,
				mem_total_bytes = excluded.mem_total_bytes,
				swap_pct = excluded.swap_pct,
				disk_pct = excluded.disk_pct,
				disk_used_bytes = excluded.disk_used_bytes,
				disk_total_bytes = excluded.disk_total_bytes,
				disk_read_bps = excluded.disk_read_bps,
				disk_write_bps = excluded.disk_write_bps,
				net_rx_bps = excluded.net_rx_bps,
				net_tx_bps = excluded.net_tx_bps,
				load1 = excluded.load1,
				load5 = excluded.load5,
				load15 = excluded.load15,
				uptime_sec = excluded.uptime_sec,
				procs_total = excluded.procs_total,
				procs_running = excluded.procs_running,
				temp_c = excluded.temp_c
			WHERE excluded.ts >= host_latest_metrics.ts
		`,
			hostID, latestPoint.TS, latestPoint.CPUPct, latestPoint.MemPct,
			int64(latestPoint.MemUsedBytes), int64(latestPoint.MemTotalBytes), latestPoint.SwapPct,
			latestPoint.DiskPct, int64(latestPoint.DiskUsedBytes), int64(latestPoint.DiskTotalBytes),
			latestPoint.DiskReadBPS, latestPoint.DiskWriteBPS, latestPoint.NetRxBPS, latestPoint.NetTxBPS,
			latestPoint.Load1, latestPoint.Load5, latestPoint.Load15, int64(latestPoint.UptimeSec),
			latestPoint.ProcsTotal, latestPoint.ProcsRunning, latestPoint.TempC,
		)
		if err != nil {
			return err
		}
	}

	if hasContainers {
		// Replace current container snapshot table for this host with latest reported list
		if _, err := tx.ExecContext(ctx, `DELETE FROM container_latest WHERE host_id = ?`, hostID); err != nil {
			return err
		}
		if len(containers) > 0 {
			latStmt, err := tx.PrepareContext(ctx, `
				INSERT OR REPLACE INTO container_latest (
					host_id, container_id, ts, name, image, state, status_text,
					cpu_pct, mem_used_bytes, mem_limit_bytes, mem_pct,
					net_rx_bps, net_tx_bps, block_read_bps, block_write_bps, pids
				) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			`)
			if err != nil {
				return err
			}
			defer latStmt.Close()

			histStmt, err := tx.PrepareContext(ctx, `
				INSERT OR REPLACE INTO container_metrics (
					host_id, container_id, ts, name, image, state, status_text,
					cpu_pct, mem_used_bytes, mem_limit_bytes, mem_pct,
					net_rx_bps, net_tx_bps, block_read_bps, block_write_bps, pids
				) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			`)
			if err != nil {
				return err
			}
			defer histStmt.Close()

			// Track newest snapshot per container_id for container_latest
			newest := make(map[string]ContainerMetric, len(containers))
			for _, c := range containers {
				if c.ContainerID == "" {
					continue
				}
				if c.TS <= 0 {
					c.TS = now
				}
				if _, err := histStmt.ExecContext(ctx,
					hostID, c.ContainerID, c.TS, c.Name, c.Image, c.State, c.StatusText,
					c.CPUPct, int64(c.MemUsedBytes), int64(c.MemLimitBytes), c.MemPct,
					c.NetRxBPS, c.NetTxBPS, c.BlockReadBPS, c.BlockWriteBPS, c.PIDs,
				); err != nil {
					return err
				}
				if prev, ok := newest[c.ContainerID]; !ok || c.TS >= prev.TS {
					newest[c.ContainerID] = c
				}
			}
			for _, c := range newest {
				if _, err := latStmt.ExecContext(ctx,
					hostID, c.ContainerID, c.TS, c.Name, c.Image, c.State, c.StatusText,
					c.CPUPct, int64(c.MemUsedBytes), int64(c.MemLimitBytes), c.MemPct,
					c.NetRxBPS, c.NetTxBPS, c.BlockReadBPS, c.BlockWriteBPS, c.PIDs,
				); err != nil {
					return err
				}
			}
		}
	}

	// Update host last_seen_at and metadata
	seenAt := now
	if latestPoint != nil && latestPoint.TS > seenAt-300 && latestPoint.TS <= seenAt+60 {
		// Use server receive time for online detection, avoids clock skew issues
		seenAt = now
	}
	if meta != nil {
		ipsJSON, _ := json.Marshal(meta.IPAddrs)
		memTotal := meta.MemTotalBytes
		diskTotal := meta.DiskTotalBytes
		if memTotal == 0 && latestPoint != nil {
			memTotal = latestPoint.MemTotalBytes
		}
		if diskTotal == 0 && latestPoint != nil {
			diskTotal = latestPoint.DiskTotalBytes
		}
		_, err = tx.ExecContext(ctx, `
			UPDATE hosts
			SET status = 'online',
			    last_seen_at = ?,
			    updated_at = ?,
			    hostname = CASE WHEN ? != '' THEN ? ELSE hostname END,
			    os = CASE WHEN ? != '' THEN ? ELSE os END,
			    platform = CASE WHEN ? != '' THEN ? ELSE platform END,
			    arch = CASE WHEN ? != '' THEN ? ELSE arch END,
			    kernel = CASE WHEN ? != '' THEN ? ELSE kernel END,
			    cpu_model = CASE WHEN ? != '' THEN ? ELSE cpu_model END,
			    cpu_cores = CASE WHEN ? > 0 THEN ? ELSE cpu_cores END,
			    mem_total_bytes = CASE WHEN ? > 0 THEN ? ELSE mem_total_bytes END,
			    disk_total_bytes = CASE WHEN ? > 0 THEN ? ELSE disk_total_bytes END,
			    ip_addrs_json = CASE WHEN ? != 'null' AND ? != '[]' THEN ? ELSE ip_addrs_json END,
			    agent_version = CASE WHEN ? != '' THEN ? ELSE agent_version END
			WHERE id = ?
		`,
			seenAt, seenAt,
			meta.Hostname, meta.Hostname,
			meta.OS, meta.OS,
			meta.Platform, meta.Platform,
			meta.Arch, meta.Arch,
			meta.Kernel, meta.Kernel,
			meta.CPUModel, meta.CPUModel,
			meta.CPUCores, meta.CPUCores,
			int64(memTotal), int64(memTotal),
			int64(diskTotal), int64(diskTotal),
			string(ipsJSON), string(ipsJSON), string(ipsJSON),
			meta.AgentVersion, meta.AgentVersion,
			hostID,
		)
	} else {
		_, err = tx.ExecContext(ctx, `
			UPDATE hosts SET status = 'online', last_seen_at = ?, updated_at = ? WHERE id = ?
		`, seenAt, seenAt, hostID)
	}
	if err != nil {
		return err
	}

	return tx.Commit()
}

// ListHostOverviews returns all hosts enriched with latest metrics, container counts, and computed live status.
func (s *Store) ListHostOverviews(ctx context.Context, now time.Time, offlineAfter time.Duration) ([]HostOverview, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+hostSelectCols+` FROM hosts ORDER BY name ASC, created_at ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var hosts []Host
	for rows.Next() {
		h, err := scanHost(rows)
		if err != nil {
			return nil, err
		}
		hosts = append(hosts, h)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Load latest metrics map
	latestMap := make(map[string]*HostMetricPoint, len(hosts))
	mRows, err := s.db.QueryContext(ctx, `
		SELECT host_id, ts, cpu_pct, mem_pct, mem_used_bytes, mem_total_bytes, swap_pct,
		       disk_pct, disk_used_bytes, disk_total_bytes, disk_read_bps, disk_write_bps,
		       net_rx_bps, net_tx_bps, load1, load5, load15, uptime_sec, procs_total, procs_running, temp_c
		FROM host_latest_metrics
	`)
	if err != nil {
		return nil, err
	}
	defer mRows.Close()

	for mRows.Next() {
		var p HostMetricPoint
		var memU, memT, diskU, diskT, up int64
		if err := mRows.Scan(
			&p.HostID, &p.TS, &p.CPUPct, &p.MemPct, &memU, &memT, &p.SwapPct,
			&p.DiskPct, &diskU, &diskT, &p.DiskReadBPS, &p.DiskWriteBPS,
			&p.NetRxBPS, &p.NetTxBPS, &p.Load1, &p.Load5, &p.Load15, &up,
			&p.ProcsTotal, &p.ProcsRunning, &p.TempC,
		); err != nil {
			return nil, err
		}
		if memU > 0 {
			p.MemUsedBytes = uint64(memU)
		}
		if memT > 0 {
			p.MemTotalBytes = uint64(memT)
		}
		if diskU > 0 {
			p.DiskUsedBytes = uint64(diskU)
		}
		if diskT > 0 {
			p.DiskTotalBytes = uint64(diskT)
		}
		if up > 0 {
			p.UptimeSec = uint64(up)
		}
		cp := p
		latestMap[p.HostID] = &cp
	}
	if err := mRows.Err(); err != nil {
		return nil, err
	}

	// Load container counts per host
	type cCounts struct {
		total   int
		running int
	}
	cMap := make(map[string]cCounts, len(hosts))
	cRows, err := s.db.QueryContext(ctx, `
		SELECT host_id, COUNT(*), SUM(CASE WHEN LOWER(state) = 'running' THEN 1 ELSE 0 END)
		FROM container_latest
		GROUP BY host_id
	`)
	if err != nil {
		return nil, err
	}
	defer cRows.Close()
	for cRows.Next() {
		var hid string
		var tot int
		var run sql.NullInt64
		if err := cRows.Scan(&hid, &tot, &run); err != nil {
			return nil, err
		}
		cMap[hid] = cCounts{total: tot, running: int(run.Int64)}
	}

	rSnaps, err := s.ListAllRouterSnapshots(ctx)
	if err != nil {
		return nil, err
	}
	dbSnaps, err := s.ListAllDBSnapshots(ctx)
	if err != nil {
		return nil, err
	}

	out := make([]HostOverview, 0, len(hosts))
	for _, h := range hosts {
		h.Status = ComputeHostStatus(h.LastSeenAt, now, offlineAfter)
		latest := latestMap[h.ID]
		cc := cMap[h.ID]
		var rSum *RouterSummary
		if h.Config.IsPrometheusPull() {
			if rs, ok := rSnaps[h.ID]; ok {
				rSum = rs.ToSummary()
			}
		}
		var dbSum *DBSummary
		if ds, ok := dbSnaps[h.ID]; ok {
			dbSum = ds.ToSummary()
		}
		var routerForHealth *RouterSummary
		if h.Config.EffectivePromKind(rSum) == "router" {
			routerForHealth = rSum
		}
		out = append(out, HostOverview{
			Host:              h,
			Latest:            latest,
			Router:            rSum,
			Database:          dbSum,
			ContainersTotal:   cc.total,
			ContainersRunning: cc.running,
			Health:            ComputeHostHealthWithSubsystems(h.Status, latest, routerForHealth, dbSum),
		})
	}
	return out, nil
}

// GetHostOverview returns a single host overview.
func (s *Store) GetHostOverview(ctx context.Context, id string, now time.Time, offlineAfter time.Duration) (HostOverview, error) {
	h, err := s.GetHostByID(ctx, id)
	if err != nil {
		return HostOverview{}, err
	}
	h.Status = ComputeHostStatus(h.LastSeenAt, now, offlineAfter)

	var latest *HostMetricPoint
	var p HostMetricPoint
	var memU, memT, diskU, diskT, up int64
	err = s.db.QueryRowContext(ctx, `
		SELECT host_id, ts, cpu_pct, mem_pct, mem_used_bytes, mem_total_bytes, swap_pct,
		       disk_pct, disk_used_bytes, disk_total_bytes, disk_read_bps, disk_write_bps,
		       net_rx_bps, net_tx_bps, load1, load5, load15, uptime_sec, procs_total, procs_running, temp_c
		FROM host_latest_metrics WHERE host_id = ?
	`, id).Scan(
		&p.HostID, &p.TS, &p.CPUPct, &p.MemPct, &memU, &memT, &p.SwapPct,
		&p.DiskPct, &diskU, &diskT, &p.DiskReadBPS, &p.DiskWriteBPS,
		&p.NetRxBPS, &p.NetTxBPS, &p.Load1, &p.Load5, &p.Load15, &up,
		&p.ProcsTotal, &p.ProcsRunning, &p.TempC,
	)
	if err == nil {
		if memU > 0 {
			p.MemUsedBytes = uint64(memU)
		}
		if memT > 0 {
			p.MemTotalBytes = uint64(memT)
		}
		if diskU > 0 {
			p.DiskUsedBytes = uint64(diskU)
		}
		if diskT > 0 {
			p.DiskTotalBytes = uint64(diskT)
		}
		if up > 0 {
			p.UptimeSec = uint64(up)
		}
		latest = &p
	} else if !errors.Is(err, sql.ErrNoRows) {
		return HostOverview{}, err
	}

	var tot int
	var run sql.NullInt64
	_ = s.db.QueryRowContext(ctx, `
		SELECT COUNT(*), SUM(CASE WHEN LOWER(state) = 'running' THEN 1 ELSE 0 END)
		FROM container_latest WHERE host_id = ?
	`, id).Scan(&tot, &run)

	var rSum *RouterSummary
	if h.Config.IsPrometheusPull() {
		if rs, err := s.GetRouterSnapshot(ctx, id); err == nil {
			rSum = rs.ToSummary()
		}
	}
	var dbSum *DBSummary
	if ds, err := s.GetDBSnapshot(ctx, id); err == nil {
		dbSum = ds.ToSummary()
	}

	var routerForHealth *RouterSummary
	if h.Config.EffectivePromKind(rSum) == "router" {
		routerForHealth = rSum
	}

	return HostOverview{
		Host:              h,
		Latest:            latest,
		Router:            rSum,
		Database:          dbSum,
		ContainersTotal:   tot,
		ContainersRunning: int(run.Int64),
		Health:            ComputeHostHealthWithSubsystems(h.Status, latest, routerForHealth, dbSum),
	}, nil
}

// QueryHostSeries returns time-series points automatically routed across raw / 5m / 1h tables.
func (s *Store) QueryHostSeries(ctx context.Context, hostID string, fromTS, toTS int64, requestedResolution string) ([]SeriesPoint, string, error) {
	if toTS <= 0 {
		toTS = time.Now().Unix()
	}
	if fromTS <= 0 || fromTS >= toTS {
		fromTS = toTS - 3600
	}
	span := toTS - fromTS

	res := requestedResolution
	if res == "" || res == "auto" {
		switch {
		case span <= 6*3600:
			res = "raw"
		case span <= 7*86400:
			res = "5m"
		default:
			res = "1h"
		}
	}

	switch res {
	case "raw":
		pts, err := s.queryRawSeries(ctx, hostID, fromTS, toTS)
		return pts, "raw", err
	case "5m":
		pts, err := s.queryDownsampledSeries(ctx, "host_metrics_5m", hostID, fromTS, toTS)
		if err != nil {
			return nil, "5m", err
		}
		if len(pts) == 0 && requestedResolution == "auto" {
			// Freshly onboarded host: fall back to raw points so longer views aren't empty
			rawPts, err := s.queryRawSeries(ctx, hostID, fromTS, toTS)
			return rawPts, "raw", err
		}
		return pts, "5m", nil
	case "1h":
		pts, err := s.queryDownsampledSeries(ctx, "host_metrics_1h", hostID, fromTS, toTS)
		if err != nil {
			return nil, "1h", err
		}
		if len(pts) == 0 && requestedResolution == "auto" {
			pts5m, err := s.queryDownsampledSeries(ctx, "host_metrics_5m", hostID, fromTS, toTS)
			if err != nil {
				return nil, "5m", err
			}
			if len(pts5m) > 0 {
				return pts5m, "5m", nil
			}
			rawPts, err := s.queryRawSeries(ctx, hostID, fromTS, toTS)
			return rawPts, "raw", err
		}
		return pts, "1h", nil
	default:
		pts, err := s.queryRawSeries(ctx, hostID, fromTS, toTS)
		return pts, "raw", err
	}
}

func (s *Store) queryRawSeries(ctx context.Context, hostID string, fromTS, toTS int64) ([]SeriesPoint, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT ts, cpu_pct, mem_pct, swap_pct, disk_pct,
		       disk_read_bps, disk_write_bps, net_rx_bps, net_tx_bps,
		       load1, load5, load15, procs_total, procs_running
		FROM host_metrics_raw
		WHERE host_id = ? AND ts >= ? AND ts <= ?
		ORDER BY ts ASC
	`, hostID, fromTS, toTS)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	pts := make([]SeriesPoint, 0, 256)
	for rows.Next() {
		var p SeriesPoint
		if err := rows.Scan(
			&p.TS, &p.CPUPct, &p.MemPct, &p.SwapPct, &p.DiskPct,
			&p.DiskReadBPS, &p.DiskWriteBPS, &p.NetRxBPS, &p.NetTxBPS,
			&p.Load1, &p.Load5, &p.Load15, &p.ProcsTotal, &p.ProcsRunning,
		); err != nil {
			return nil, err
		}
		p.Samples = 1
		pts = append(pts, p)
	}
	return pts, rows.Err()
}

func (s *Store) queryDownsampledSeries(ctx context.Context, table, hostID string, fromTS, toTS int64) ([]SeriesPoint, error) {
	// table is strictly validated against known internal constants
	if table != "host_metrics_5m" && table != "host_metrics_1h" {
		return nil, fmt.Errorf("invalid resolution table")
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT bucket_ts, samples, cpu_avg, cpu_max, cpu_p95, mem_avg, mem_max, mem_p95,
		       disk_avg, disk_read_avg, disk_write_avg, net_rx_avg, net_tx_avg, load1_avg
		FROM `+table+`
		WHERE host_id = ? AND bucket_ts >= ? AND bucket_ts <= ?
		ORDER BY bucket_ts ASC
	`, hostID, fromTS, toTS)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	pts := make([]SeriesPoint, 0, 256)
	for rows.Next() {
		var p SeriesPoint
		if err := rows.Scan(
			&p.TS, &p.Samples, &p.CPUPct, &p.CPUMax, &p.CPUP95,
			&p.MemPct, &p.MemMax, &p.MemP95, &p.DiskPct,
			&p.DiskReadBPS, &p.DiskWriteBPS, &p.NetRxBPS, &p.NetTxBPS, &p.Load1,
		); err != nil {
			return nil, err
		}
		pts = append(pts, p)
	}
	return pts, rows.Err()
}

// ---- Containers ----

func (s *Store) ListHostContainers(ctx context.Context, hostID string) ([]ContainerMetric, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT host_id, container_id, ts, name, image, state, status_text,
		       cpu_pct, mem_used_bytes, mem_limit_bytes, mem_pct,
		       net_rx_bps, net_tx_bps, block_read_bps, block_write_bps, pids
		FROM container_latest
		WHERE host_id = ?
		ORDER BY CASE WHEN LOWER(state) = 'running' THEN 0 ELSE 1 END, name ASC
	`, hostID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]ContainerMetric, 0, 16)
	for rows.Next() {
		var c ContainerMetric
		var memU, memL int64
		if err := rows.Scan(
			&c.HostID, &c.ContainerID, &c.TS, &c.Name, &c.Image, &c.State, &c.StatusText,
			&c.CPUPct, &memU, &memL, &c.MemPct,
			&c.NetRxBPS, &c.NetTxBPS, &c.BlockReadBPS, &c.BlockWriteBPS, &c.PIDs,
		); err != nil {
			return nil, err
		}
		if memU > 0 {
			c.MemUsedBytes = uint64(memU)
		}
		if memL > 0 {
			c.MemLimitBytes = uint64(memL)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ListAllLatestContainers returns the newest container snapshot across all hosts in a single query.
func (s *Store) ListAllLatestContainers(ctx context.Context) ([]ContainerMetric, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT host_id, container_id, ts, name, image, state, status_text,
		       cpu_pct, mem_used_bytes, mem_limit_bytes, mem_pct,
		       net_rx_bps, net_tx_bps, block_read_bps, block_write_bps, pids
		FROM container_latest
		ORDER BY host_id ASC, name ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]ContainerMetric, 0, 32)
	for rows.Next() {
		var c ContainerMetric
		var memU, memL int64
		if err := rows.Scan(
			&c.HostID, &c.ContainerID, &c.TS, &c.Name, &c.Image, &c.State, &c.StatusText,
			&c.CPUPct, &memU, &memL, &c.MemPct,
			&c.NetRxBPS, &c.NetTxBPS, &c.BlockReadBPS, &c.BlockWriteBPS, &c.PIDs,
		); err != nil {
			return nil, err
		}
		if memU > 0 {
			c.MemUsedBytes = uint64(memU)
		}
		if memL > 0 {
			c.MemLimitBytes = uint64(memL)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) QueryContainerSeries(ctx context.Context, hostID, containerID string, fromTS, toTS int64) ([]ContainerMetric, error) {
	if toTS <= 0 {
		toTS = time.Now().Unix()
	}
	if fromTS <= 0 || fromTS >= toTS {
		fromTS = toTS - 3600
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT host_id, container_id, ts, name, image, state, status_text,
		       cpu_pct, mem_used_bytes, mem_limit_bytes, mem_pct,
		       net_rx_bps, net_tx_bps, block_read_bps, block_write_bps, pids
		FROM container_metrics
		WHERE host_id = ? AND container_id = ? AND ts >= ? AND ts <= ?
		ORDER BY ts ASC
	`, hostID, containerID, fromTS, toTS)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]ContainerMetric, 0, 128)
	for rows.Next() {
		var c ContainerMetric
		var memU, memL int64
		if err := rows.Scan(
			&c.HostID, &c.ContainerID, &c.TS, &c.Name, &c.Image, &c.State, &c.StatusText,
			&c.CPUPct, &memU, &memL, &c.MemPct,
			&c.NetRxBPS, &c.NetTxBPS, &c.BlockReadBPS, &c.BlockWriteBPS, &c.PIDs,
		); err != nil {
			return nil, err
		}
		if memU > 0 {
			c.MemUsedBytes = uint64(memU)
		}
		if memL > 0 {
			c.MemLimitBytes = uint64(memL)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// percentile computes p (0..1) on a copy of vals using nearest-rank interpolation.
func percentile(vals []float64, p float64) float64 {
	if len(vals) == 0 {
		return 0
	}
	cp := make([]float64, len(vals))
	copy(cp, vals)
	sort.Float64s(cp)
	if len(cp) == 1 {
		return cp[0]
	}
	idx := p * float64(len(cp)-1)
	lo := int(idx)
	hi := lo + 1
	if hi >= len(cp) {
		return cp[len(cp)-1]
	}
	frac := idx - float64(lo)
	return cp[lo]*(1-frac) + cp[hi]*frac
}
