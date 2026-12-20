package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Config holds runtime settings for pulsegrid-server.
type Config struct {
	ListenAddr            string
	DataDir               string
	DBPath                string
	PublicURL             string
	AdminUser             string
	AdminPassword         string
	SessionTTL            time.Duration
	OfflineAfter          time.Duration
	RetentionRawHours     int
	Retention5mDays       int
	Retention1hDays       int
	TrustProxy            bool
	CookieSecure          bool
	IngestMaxBytes        int64
	IngestRatePerMin      int
	IngestIPPerMin        int
	DefaultProxyURL       string
	NotifyLang            string
	RetentionProbeDays    int
	RetentionIncidentDays int
	ProbeConcurrency      int
	VLogsURL              string
	AIAPIKey              string
}

// Load parses environment variables with safe defaults for single-binary operation.
func Load() (Config, error) {
	dataDir := envOr("PG_DATA_DIR", "./data")
	cfg := Config{
		ListenAddr:            envOr("PG_LISTEN_ADDR", ":8080"),
		DataDir:               dataDir,
		DBPath:                envOr("PG_DB_PATH", filepath.Join(dataDir, "pulsegrid.db")),
		PublicURL:             strings.TrimRight(strings.TrimSpace(os.Getenv("PG_PUBLIC_URL")), "/"),
		AdminUser:             envOr("PG_ADMIN_USER", "admin"),
		AdminPassword:         os.Getenv("PG_ADMIN_PASS"),
		SessionTTL:            envDuration("PG_SESSION_TTL", 24*time.Hour),
		OfflineAfter:          envDuration("PG_OFFLINE_AFTER", 90*time.Second),
		RetentionRawHours:     envInt("PG_RETENTION_RAW_HOURS", 48),
		Retention5mDays:       envInt("PG_RETENTION_5M_DAYS", 30),
		Retention1hDays:       envInt("PG_RETENTION_1H_DAYS", 365),
		TrustProxy:            envBool("PG_TRUST_PROXY", true),
		CookieSecure:          envBool("PG_COOKIE_SECURE", false),
		IngestMaxBytes:        int64(envInt("PG_INGEST_MAX_BYTES", 4*1024*1024)),
		IngestRatePerMin:      envInt("PG_INGEST_RATE_PER_MIN", 300),
		IngestIPPerMin:        envInt("PG_INGEST_IP_RATE_PER_MIN", 600),
		DefaultProxyURL:       strings.TrimSpace(os.Getenv("PG_DEFAULT_PROXY_URL")),
		NotifyLang:            normalizeLang(envOr("PG_NOTIFY_LANG", "zh-CN")),
		RetentionProbeDays:    envInt("PG_RETENTION_PROBE_DAYS", 30),
		RetentionIncidentDays: envInt("PG_RETENTION_INCIDENT_DAYS", 90),
		ProbeConcurrency:      envInt("PG_PROBE_CONCURRENCY", 16),
		VLogsURL:              strings.TrimRight(os.Getenv("PG_VLOGS_URL"), "/"),
		AIAPIKey:              os.Getenv("PG_AI_API_KEY"),
	}

	if cfg.ProbeConcurrency < 1 {
		cfg.ProbeConcurrency = 1
	} else if cfg.ProbeConcurrency > 128 {
		cfg.ProbeConcurrency = 128
	}
	if cfg.RetentionProbeDays < 1 {
		cfg.RetentionProbeDays = 30
	}
	if cfg.RetentionIncidentDays < 1 {
		cfg.RetentionIncidentDays = 90
	}

	if cfg.AdminUser == "" {
		return cfg, fmt.Errorf("PG_ADMIN_USER must not be empty")
	}
	if cfg.OfflineAfter < 15*time.Second {
		return cfg, fmt.Errorf("PG_OFFLINE_AFTER must be >= 15s")
	}
	if cfg.IngestMaxBytes < 64*1024 {
		return cfg, fmt.Errorf("PG_INGEST_MAX_BYTES must be >= 65536")
	}
	return cfg, nil
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func envInt(key string, fallback int) int {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		return fallback
	}
	return v
}

func envBool(key string, fallback bool) bool {
	raw := strings.TrimSpace(strings.ToLower(os.Getenv(key)))
	switch raw {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	default:
		return fallback
	}
}

func envDuration(key string, fallback time.Duration) time.Duration {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	d, err := time.ParseDuration(raw)
	if err != nil {
		return fallback
	}
	return d
}

func normalizeLang(raw string) string {
	v := strings.ToLower(strings.TrimSpace(raw))
	switch v {
	case "en", "en-us", "en_us":
		return "en-US"
	default:
		return "zh-CN"
	}
}
