package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"
)

// Open string enum constants for alert entity types (extensible for future P3 logs / P5 k8s).
const (
	EntityTypeHost      = "host"
	EntityTypeContainer = "container"
	EntityTypeProbe     = "probe"
)

// Built-in alert rule types.
const (
	RuleTypeHostOffline       = "host_offline"
	RuleTypeHostCPU           = "host_cpu"
	RuleTypeHostMem           = "host_mem"
	RuleTypeHostDisk          = "host_disk"
	RuleTypeContainerAbnormal = "container_abnormal"
	RuleTypeProbeDown         = "probe_down"
	RuleTypeProbeSSL          = "probe_ssl"
	RuleTypeRouterConntrack   = "router_conntrack"
	RuleTypeRouterSoftIRQ     = "router_softirq"
	RuleTypeRouterGuard       = "router_guard"
	RuleTypeDBDown            = "db_down"
	RuleTypeDBConnections     = "db_connections"
	RuleTypeDBOGRACCluster    = "db_ograc_cluster"
)

// Alert severity levels.
const (
	SeverityWarning  = "warning"
	SeverityCritical = "critical"
)

// Incident lifecycle states.
const (
	IncidentStatusOpen         = "open"
	IncidentStatusAcknowledged = "acknowledged"
	IncidentStatusResolved     = "resolved"
)

// Incident resolve reasons.
const (
	ResolveReasonAuto   = "auto"
	ResolveReasonManual = "manual"
)

// Incident timeline event types.
const (
	IncidentEventTriggered    = "triggered"
	IncidentEventNotified     = "notified"
	IncidentEventNotifyFailed = "notify_failed"
	IncidentEventSilenced     = "silenced"
	IncidentEventAcknowledged = "acknowledged"
	IncidentEventComment      = "comment"
	IncidentEventResolved     = "resolved"
)

// Notification channel types.
const (
	ChannelTypeWebhook  = "webhook"
	ChannelTypeTelegram = "telegram"
	ChannelTypeDingTalk = "dingtalk"
	ChannelTypeWeCom    = "wecom"
	ChannelTypeFeishu   = "feishu"
)

// Channel delivery statuses.
const (
	DeliveryStatusOK     = "ok"
	DeliveryStatusFailed = "failed"
)

// AlertRuleScope optionally restricts which entities an alert rule evaluates.
// Empty slices match all entities on that dimension.
type AlertRuleScope struct {
	HostIDs        []string `json:"host_ids,omitempty"`
	Tags           []string `json:"tags,omitempty"`
	MonitorIDs     []string `json:"monitor_ids,omitempty"`
	Groups         []string `json:"groups,omitempty"`
	ContainerNames []string `json:"container_names,omitempty"`
}

// AlertRule defines a configurable alerting condition.
type AlertRule struct {
	ID          string         `json:"id"`
	Name        string         `json:"name"`
	Enabled     bool           `json:"enabled"`
	Builtin     bool           `json:"builtin"`
	RuleType    string         `json:"rule_type"`
	EntityType  string         `json:"entity_type"`
	Scope       AlertRuleScope `json:"scope"`
	Severity    string         `json:"severity"` // critical | warning
	Threshold   float64        `json:"threshold"`
	DurationSec int            `json:"duration_sec"`
	ChannelIDs  []string       `json:"channel_ids"` // empty = all enabled channels
	CreatedAt   int64          `json:"created_at"`
	UpdatedAt   int64          `json:"updated_at"`
}

// AlertRuleUpdate specifies partial updates for PATCH /api/v1/alert-rules/{id}.
type AlertRuleUpdate struct {
	Name          *string
	Enabled       *bool
	Scope         *AlertRuleScope
	Severity      *string
	Threshold     *float64
	DurationSec   *int
	ChannelIDs    []string
	HasChannelIDs bool
}

// Incident represents a deduplicated active or historical alert incident.
type Incident struct {
	ID             string `json:"id"`
	RuleID         string `json:"rule_id,omitempty"`
	RuleName       string `json:"rule_name"`
	DedupKey       string `json:"dedup_key"`
	EntityType     string `json:"entity_type"`
	EntityID       string `json:"entity_id"`
	EntityName     string `json:"entity_name"`
	Severity       string `json:"severity"`
	Status         string `json:"status"` // open | acknowledged | resolved
	Title          string `json:"title"`
	Summary        string `json:"summary"`
	SnapshotJSON   string `json:"snapshot_json"`
	TriggeredAt    int64  `json:"triggered_at"`
	AcknowledgedAt int64  `json:"acknowledged_at,omitempty"`
	AcknowledgedBy string `json:"acknowledged_by,omitempty"`
	ResolvedAt     int64  `json:"resolved_at,omitempty"`
	ResolveReason  string `json:"resolve_reason,omitempty"`
	LastNotifiedAt int64  `json:"last_notified_at,omitempty"`
	MTTRSec        int64  `json:"mttr_sec,omitempty"`
	CreatedAt      int64  `json:"created_at"`
	UpdatedAt      int64  `json:"updated_at"`
}

// ComputeMTTR calculates the mean time to resolve in seconds for resolved incidents.
func (inc *Incident) ComputeMTTR() int64 {
	if inc.ResolvedAt > 0 && inc.TriggeredAt > 0 && inc.ResolvedAt >= inc.TriggeredAt {
		return inc.ResolvedAt - inc.TriggeredAt
	}
	return 0
}

// IncidentEvent represents a single entry in an incident's timeline.
type IncidentEvent struct {
	ID         int64  `json:"id"`
	IncidentID string `json:"incident_id"`
	Type       string `json:"type"` // triggered | notified | notify_failed | silenced | acknowledged | comment | resolved
	Actor      string `json:"actor,omitempty"`
	Message    string `json:"message"`
	MetaJSON   string `json:"meta_json,omitempty"`
	TS         int64  `json:"ts"`
}

// IncidentFilter restricts Incident list queries.
type IncidentFilter struct {
	Status     string // "", "active" (open+acknowledged), "open", "acknowledged", "resolved"
	Severity   string
	EntityType string
	EntityID   string
	RuleID     string
	Limit      int
	Offset     int
}

// IncidentSummary holds aggregate active incident counts and 24h KPIs for badges & dashboards.
type IncidentSummary struct {
	Open          int   `json:"open"`
	Acknowledged  int   `json:"acknowledged"`
	ActiveTotal   int   `json:"active_total"`
	Critical      int   `json:"critical"`
	Warning       int   `json:"warning"`
	Triggered24h  int   `json:"triggered_24h"`
	AvgMTTR24hSec int64 `json:"avg_mttr_24h_sec"`
}

// ChannelConfig stores raw credentials/endpoints in notification_channels.config_json.
// It is NEVER serialized directly in API JSON responses.
type ChannelConfig struct {
	// Webhook
	URL     string            `json:"url,omitempty"`
	Secret  string            `json:"secret,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
	// Telegram
	BotToken   string `json:"bot_token,omitempty"`
	ChatID     string `json:"chat_id,omitempty"`
	APIBaseURL string `json:"api_base_url,omitempty"`
	// DingTalk / WeCom / Feishu
	WebhookURL string `json:"webhook_url,omitempty"`
}

// MaskedChannelConfig is the API-safe representation of ChannelConfig with all secrets redacted.
type MaskedChannelConfig struct {
	URLDisplay        string   `json:"url_display,omitempty"`
	HasURL            bool     `json:"has_url,omitempty"`
	HasSecret         bool     `json:"has_secret,omitempty"`
	HeaderKeys        []string `json:"header_keys,omitempty"`
	HasHeaders        bool     `json:"has_headers,omitempty"`
	HasBotToken       bool     `json:"has_bot_token,omitempty"`
	BotTokenMasked    string   `json:"bot_token_masked,omitempty"`
	ChatID            string   `json:"chat_id,omitempty"`
	APIBaseURL        string   `json:"api_base_url,omitempty"`
	WebhookURLDisplay string   `json:"webhook_url_display,omitempty"`
	HasWebhookURL     bool     `json:"has_webhook_url,omitempty"`
}

// NotificationChannel represents a configured outbound alert notification destination.
type NotificationChannel struct {
	ID              string              `json:"id"`
	Name            string              `json:"name"`
	Type            string              `json:"type"` // webhook | telegram | dingtalk | wecom | feishu
	Enabled         bool                `json:"enabled"`
	NotifyOnResolve bool                `json:"notify_on_resolve"`
	MinSeverity     string              `json:"min_severity"` // warning | critical
	Config          ChannelConfig       `json:"-"`            // never serialized raw
	MaskedConfig    MaskedChannelConfig `json:"config"`
	ProxyURL        string              `json:"-"` // never serialized raw
	ProxyDisplay    string              `json:"proxy_display"`
	ProxyScheme     string              `json:"proxy_scheme"`
	HasProxy        bool                `json:"has_proxy"`
	HasProxyAuth    bool                `json:"has_proxy_auth"`
	UseDefaultProxy bool                `json:"use_default_proxy"`
	LastStatus      string              `json:"last_status"`
	LastError       string              `json:"last_error"`
	LastSentAt      int64               `json:"last_sent_at"`
	CreatedAt       int64               `json:"created_at"`
	UpdatedAt       int64               `json:"updated_at"`
}

// ChannelConfigPatch applies partial updates to ChannelConfig; nil pointers preserve existing secrets.
type ChannelConfigPatch struct {
	URL        *string
	Secret     *string
	Headers    map[string]string
	HasHeaders bool
	BotToken   *string
	ChatID     *string
	APIBaseURL *string
	WebhookURL *string
}

// NotificationChannelUpdate specifies partial updates for PATCH /api/v1/notification-channels/{id}.
// Nil ProxyURL and nil fields inside Config preserve stored credentials untouched.
type NotificationChannelUpdate struct {
	Name            *string
	Enabled         *bool
	NotifyOnResolve *bool
	MinSeverity     *string
	Config          *ChannelConfigPatch
	ProxyURL        *string // nil = unchanged, "" = clear, non-empty = replace
	UseDefaultProxy *bool
}

// Silence suppresses outbound notifications during a maintenance window.
type Silence struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	EntityType string `json:"entity_type"` // empty = any entity type
	EntityID   string `json:"entity_id"`   // empty = any entity id
	RuleID     string `json:"rule_id"`     // empty = any rule
	StartsAt   int64  `json:"starts_at"`
	EndsAt     int64  `json:"ends_at"`
	CreatedBy  string `json:"created_by"`
	Comment    string `json:"comment"`
	CreatedAt  int64  `json:"created_at"`
}

// PopulateMaskedFields computes API-safe redacted fields for both Config and ProxyURL.
func (ch *NotificationChannel) PopulateMaskedFields() {
	display, scheme, hasAuth := MaskProxyURL(ch.ProxyURL)
	ch.ProxyDisplay = display
	ch.ProxyScheme = scheme
	ch.HasProxy = strings.TrimSpace(ch.ProxyURL) != ""
	ch.HasProxyAuth = hasAuth

	mc := MaskedChannelConfig{
		HasURL:        strings.TrimSpace(ch.Config.URL) != "",
		HasSecret:     strings.TrimSpace(ch.Config.Secret) != "",
		HasHeaders:    len(ch.Config.Headers) > 0,
		HasBotToken:   strings.TrimSpace(ch.Config.BotToken) != "",
		ChatID:        ch.Config.ChatID,
		APIBaseURL:    ch.Config.APIBaseURL,
		HasWebhookURL: strings.TrimSpace(ch.Config.WebhookURL) != "",
	}
	if mc.HasURL {
		mc.URLDisplay = MaskSecretURL(ch.Config.URL)
	}
	if mc.HasWebhookURL {
		mc.WebhookURLDisplay = MaskSecretURL(ch.Config.WebhookURL)
	}
	if mc.HasBotToken {
		mc.BotTokenMasked = MaskSecretToken(ch.Config.BotToken)
	}
	if len(ch.Config.Headers) > 0 {
		keys := make([]string, 0, len(ch.Config.Headers))
		for k := range ch.Config.Headers {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		mc.HeaderKeys = keys
	}
	ch.MaskedConfig = mc
}

// MaskSecretToken masks a secret token such as a Telegram bot token.
func MaskSecretToken(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if len(s) <= 8 {
		return "***"
	}
	return s[:3] + "***" + s[len(s)-3:]
}

// MaskSecretURL redacts userinfo, query parameters, and secret path tokens from webhook URLs.
func MaskSecretURL(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "***"
	}
	var b strings.Builder
	b.WriteString(strings.ToLower(u.Scheme))
	b.WriteString("://")
	if u.User != nil {
		b.WriteString("***@")
	}
	b.WriteString(u.Host)

	path := u.Path
	trimmedPath := strings.Trim(path, "/")
	if trimmedPath != "" {
		segs := strings.Split(trimmedPath, "/")
		segs[len(segs)-1] = "***"
		b.WriteString("/")
		b.WriteString(strings.Join(segs, "/"))
	}
	if u.RawQuery != "" {
		b.WriteString("?***")
	}
	return b.String()
}

// BuiltinAlertRules returns the 7 built-in default alert rules seeded once on first initialization.
func BuiltinAlertRules(now int64) []AlertRule {
	if now <= 0 {
		now = time.Now().Unix()
	}
	return []AlertRule{
		{
			ID:          "builtin-host-offline",
			Name:        "Host Offline",
			Enabled:     true,
			Builtin:     true,
			RuleType:    RuleTypeHostOffline,
			EntityType:  EntityTypeHost,
			Severity:    SeverityCritical,
			Threshold:   0,
			DurationSec: 0,
			ChannelIDs:  []string{},
			CreatedAt:   now,
			UpdatedAt:   now,
		},
		{
			ID:          "builtin-host-cpu",
			Name:        "High Host CPU",
			Enabled:     true,
			Builtin:     true,
			RuleType:    RuleTypeHostCPU,
			EntityType:  EntityTypeHost,
			Severity:    SeverityWarning,
			Threshold:   90,
			DurationSec: 180,
			ChannelIDs:  []string{},
			CreatedAt:   now,
			UpdatedAt:   now,
		},
		{
			ID:          "builtin-host-mem",
			Name:        "High Host Memory",
			Enabled:     true,
			Builtin:     true,
			RuleType:    RuleTypeHostMem,
			EntityType:  EntityTypeHost,
			Severity:    SeverityWarning,
			Threshold:   90,
			DurationSec: 180,
			ChannelIDs:  []string{},
			CreatedAt:   now,
			UpdatedAt:   now,
		},
		{
			ID:          "builtin-host-disk",
			Name:        "High Host Disk Usage",
			Enabled:     true,
			Builtin:     true,
			RuleType:    RuleTypeHostDisk,
			EntityType:  EntityTypeHost,
			Severity:    SeverityCritical,
			Threshold:   90,
			DurationSec: 60,
			ChannelIDs:  []string{},
			CreatedAt:   now,
			UpdatedAt:   now,
		},
		{
			ID:          "builtin-container-abnormal",
			Name:        "Container Abnormal State",
			Enabled:     true,
			Builtin:     true,
			RuleType:    RuleTypeContainerAbnormal,
			EntityType:  EntityTypeContainer,
			Severity:    SeverityWarning,
			Threshold:   0,
			DurationSec: 60,
			ChannelIDs:  []string{},
			CreatedAt:   now,
			UpdatedAt:   now,
		},
		{
			ID:          "builtin-probe-down",
			Name:        "Probe Target Down",
			Enabled:     true,
			Builtin:     true,
			RuleType:    RuleTypeProbeDown,
			EntityType:  EntityTypeProbe,
			Severity:    SeverityCritical,
			Threshold:   0,
			DurationSec: 0,
			ChannelIDs:  []string{},
			CreatedAt:   now,
			UpdatedAt:   now,
		},
		{
			ID:          "builtin-probe-ssl",
			Name:        "TLS Certificate Expiring Soon",
			Enabled:     true,
			Builtin:     true,
			RuleType:    RuleTypeProbeSSL,
			EntityType:  EntityTypeProbe,
			Severity:    SeverityWarning,
			Threshold:   14,
			DurationSec: 0,
			ChannelIDs:  []string{},
			CreatedAt:   now,
			UpdatedAt:   now,
		},
	}
}

// seedBuiltinAlertRulesOnce uses SQLite's built-in PRAGMA user_version so default rules are
// seeded exactly once on first initialization. User edits or deletions are preserved across restarts.
func (s *Store) seedBuiltinAlertRulesOnce(ctx context.Context) error {
	var userVer int
	if err := s.db.QueryRowContext(ctx, `PRAGMA user_version;`).Scan(&userVer); err != nil {
		return err
	}
	if userVer >= 1 {
		return nil
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	now := time.Now().Unix()
	for _, r := range BuiltinAlertRules(now) {
		scopeBytes, _ := json.Marshal(r.Scope)
		chBytes, _ := json.Marshal(r.ChannelIDs)
		if _, err := tx.ExecContext(ctx, `
			INSERT OR IGNORE INTO alert_rules (
				id, name, enabled, builtin, rule_type, entity_type, scope_json,
				severity, threshold, duration_sec, channel_ids_json, created_at, updated_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`,
			r.ID, r.Name, boolToInt(r.Enabled), boolToInt(r.Builtin),
			r.RuleType, r.EntityType, string(scopeBytes),
			r.Severity, r.Threshold, r.DurationSec, string(chBytes),
			r.CreatedAt, r.UpdatedAt,
		); err != nil {
			return err
		}
	}

	if _, err := tx.ExecContext(ctx, `PRAGMA user_version = 1;`); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return nil
}

// ---- Alert Rules CRUD ----

const alertRuleSelectCols = `
	id, name, enabled, builtin, rule_type, entity_type, scope_json,
	severity, threshold, duration_sec, channel_ids_json, created_at, updated_at
`

func scanAlertRule(scanner interface{ Scan(dest ...any) error }) (AlertRule, error) {
	var r AlertRule
	var enabledInt, builtinInt int
	var scopeJSON, chJSON string
	err := scanner.Scan(
		&r.ID, &r.Name, &enabledInt, &builtinInt, &r.RuleType, &r.EntityType, &scopeJSON,
		&r.Severity, &r.Threshold, &r.DurationSec, &chJSON, &r.CreatedAt, &r.UpdatedAt,
	)
	if err != nil {
		return AlertRule{}, err
	}
	r.Enabled = enabledInt != 0
	r.Builtin = builtinInt != 0
	_ = json.Unmarshal([]byte(scopeJSON), &r.Scope)
	_ = json.Unmarshal([]byte(chJSON), &r.ChannelIDs)
	if r.ChannelIDs == nil {
		r.ChannelIDs = []string{}
	}
	return r, nil
}

// ListAlertRules returns all alert rules ordered by builtin first, then name.
func (s *Store) ListAlertRules(ctx context.Context) ([]AlertRule, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+alertRuleSelectCols+` FROM alert_rules ORDER BY builtin DESC, created_at ASC, name ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]AlertRule, 0, 16)
	for rows.Next() {
		r, err := scanAlertRule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ListEnabledAlertRules returns all currently enabled alert rules.
func (s *Store) ListEnabledAlertRules(ctx context.Context) ([]AlertRule, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+alertRuleSelectCols+` FROM alert_rules WHERE enabled = 1 ORDER BY builtin DESC, created_at ASC, name ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]AlertRule, 0, 16)
	for rows.Next() {
		r, err := scanAlertRule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// GetAlertRuleByID fetches a single alert rule by ID.
func (s *Store) GetAlertRuleByID(ctx context.Context, id string) (AlertRule, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+alertRuleSelectCols+` FROM alert_rules WHERE id = ?`, id)
	r, err := scanAlertRule(row)
	if errors.Is(err, sql.ErrNoRows) {
		return AlertRule{}, ErrNotFound
	}
	return r, err
}

// CreateAlertRule inserts a new alert rule.
func (s *Store) CreateAlertRule(ctx context.Context, r AlertRule) (AlertRule, error) {
	now := time.Now().Unix()
	if r.CreatedAt == 0 {
		r.CreatedAt = now
	}
	if r.UpdatedAt == 0 {
		r.UpdatedAt = now
	}
	if r.Severity == "" {
		r.Severity = SeverityWarning
	}
	if r.DurationSec < 0 {
		r.DurationSec = 0
	}
	if r.ChannelIDs == nil {
		r.ChannelIDs = []string{}
	}

	scopeBytes, _ := json.Marshal(r.Scope)
	chBytes, _ := json.Marshal(r.ChannelIDs)

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO alert_rules (
			id, name, enabled, builtin, rule_type, entity_type, scope_json,
			severity, threshold, duration_sec, channel_ids_json, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`,
		r.ID, r.Name, boolToInt(r.Enabled), boolToInt(r.Builtin),
		r.RuleType, r.EntityType, string(scopeBytes),
		r.Severity, r.Threshold, r.DurationSec, string(chBytes),
		r.CreatedAt, r.UpdatedAt,
	)
	if err != nil {
		if isUniqueConstraintErr(err) {
			return AlertRule{}, ErrConflict
		}
		return AlertRule{}, err
	}
	return r, nil
}

// UpdateAlertRule applies partial updates atomically to an existing alert rule.
func (s *Store) UpdateAlertRule(ctx context.Context, id string, upd AlertRuleUpdate) (AlertRule, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return AlertRule{}, err
	}
	defer func() { _ = tx.Rollback() }()

	row := tx.QueryRowContext(ctx, `SELECT `+alertRuleSelectCols+` FROM alert_rules WHERE id = ?`, id)
	cur, err := scanAlertRule(row)
	if errors.Is(err, sql.ErrNoRows) {
		return AlertRule{}, ErrNotFound
	}
	if err != nil {
		return AlertRule{}, err
	}

	if upd.Name != nil {
		cur.Name = strings.TrimSpace(*upd.Name)
	}
	if upd.Enabled != nil {
		cur.Enabled = *upd.Enabled
	}
	if upd.Scope != nil {
		cur.Scope = *upd.Scope
	}
	if upd.Severity != nil {
		cur.Severity = *upd.Severity
	}
	if upd.Threshold != nil {
		cur.Threshold = *upd.Threshold
	}
	if upd.DurationSec != nil {
		d := *upd.DurationSec
		if d < 0 {
			d = 0
		}
		cur.DurationSec = d
	}
	if upd.HasChannelIDs {
		cur.ChannelIDs = upd.ChannelIDs
		if cur.ChannelIDs == nil {
			cur.ChannelIDs = []string{}
		}
	}
	cur.UpdatedAt = time.Now().Unix()

	scopeBytes, _ := json.Marshal(cur.Scope)
	chBytes, _ := json.Marshal(cur.ChannelIDs)

	res, err := tx.ExecContext(ctx, `
		UPDATE alert_rules
		SET name = ?, enabled = ?, scope_json = ?, severity = ?,
		    threshold = ?, duration_sec = ?, channel_ids_json = ?, updated_at = ?
		WHERE id = ?
	`,
		cur.Name, boolToInt(cur.Enabled), string(scopeBytes), cur.Severity,
		cur.Threshold, cur.DurationSec, string(chBytes), cur.UpdatedAt,
		id,
	)
	if err != nil {
		return AlertRule{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return AlertRule{}, ErrNotFound
	}
	if err := tx.Commit(); err != nil {
		return AlertRule{}, err
	}
	return cur, nil
}

// DeleteAlertRule removes an alert rule (existing incidents preserve history with rule_id = NULL).
func (s *Store) DeleteAlertRule(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM alert_rules WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ---- Incidents & Incident Events ----

const incidentSelectCols = `
	id, rule_id, rule_name, dedup_key, entity_type, entity_id, entity_name,
	severity, status, title, summary, snapshot_json,
	triggered_at, acknowledged_at, acknowledged_by,
	resolved_at, resolve_reason, last_notified_at, created_at, updated_at
`

func scanIncident(scanner interface{ Scan(dest ...any) error }) (Incident, error) {
	var inc Incident
	var ruleID sql.NullString
	err := scanner.Scan(
		&inc.ID, &ruleID, &inc.RuleName, &inc.DedupKey, &inc.EntityType, &inc.EntityID, &inc.EntityName,
		&inc.Severity, &inc.Status, &inc.Title, &inc.Summary, &inc.SnapshotJSON,
		&inc.TriggeredAt, &inc.AcknowledgedAt, &inc.AcknowledgedBy,
		&inc.ResolvedAt, &inc.ResolveReason, &inc.LastNotifiedAt, &inc.CreatedAt, &inc.UpdatedAt,
	)
	if err != nil {
		return Incident{}, err
	}
	if ruleID.Valid {
		inc.RuleID = ruleID.String
	}
	inc.MTTRSec = inc.ComputeMTTR()
	return inc, nil
}

// OpenOrGetActiveIncident atomically inserts a new open incident (plus its initial triggered event)
// or returns the existing active (open/acknowledged) incident matching dedup_key via the partial unique index.
func (s *Store) OpenOrGetActiveIncident(ctx context.Context, inc Incident, triggerEvent IncidentEvent) (Incident, bool, error) {
	now := time.Now().Unix()
	if inc.TriggeredAt == 0 {
		inc.TriggeredAt = now
	}
	if inc.CreatedAt == 0 {
		inc.CreatedAt = inc.TriggeredAt
	}
	if inc.UpdatedAt == 0 {
		inc.UpdatedAt = inc.TriggeredAt
	}
	if inc.Status == "" {
		inc.Status = IncidentStatusOpen
	}
	if inc.SnapshotJSON == "" {
		inc.SnapshotJSON = "{}"
	}
	if triggerEvent.Type == "" {
		triggerEvent.Type = IncidentEventTriggered
	}
	if triggerEvent.Actor == "" {
		triggerEvent.Actor = "system"
	}
	if triggerEvent.TS == 0 {
		triggerEvent.TS = inc.TriggeredAt
	}
	if triggerEvent.MetaJSON == "" {
		triggerEvent.MetaJSON = "{}"
	}

	var ruleIDArg any
	if inc.RuleID != "" {
		ruleIDArg = inc.RuleID
	}

	for attempt := 0; attempt < 2; attempt++ {
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return Incident{}, false, err
		}

		_, err = tx.ExecContext(ctx, `
			INSERT INTO incidents (
				id, rule_id, rule_name, dedup_key, entity_type, entity_id, entity_name,
				severity, status, title, summary, snapshot_json,
				triggered_at, acknowledged_at, acknowledged_by,
				resolved_at, resolve_reason, last_notified_at, created_at, updated_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`,
			inc.ID, ruleIDArg, inc.RuleName, inc.DedupKey, inc.EntityType, inc.EntityID, inc.EntityName,
			inc.Severity, inc.Status, inc.Title, inc.Summary, inc.SnapshotJSON,
			inc.TriggeredAt, inc.AcknowledgedAt, inc.AcknowledgedBy,
			inc.ResolvedAt, inc.ResolveReason, inc.LastNotifiedAt, inc.CreatedAt, inc.UpdatedAt,
		)
		if err != nil {
			_ = tx.Rollback()
			if isUniqueConstraintErr(err) {
				existing, getErr := s.GetActiveIncidentByDedupKey(ctx, inc.DedupKey)
				if getErr == nil {
					return existing, false, nil
				}
				if errors.Is(getErr, ErrNotFound) {
					if attempt == 0 {
						// Concurrent resolve freed the dedup_key; retry insert once.
						continue
					}
					// Unique violation was not due to an active dedup_key (e.g. duplicate incident ID).
					return Incident{}, false, ErrConflict
				}
				return Incident{}, false, getErr
			}
			return Incident{}, false, err
		}

		if _, err := tx.ExecContext(ctx, `
			INSERT INTO incident_events (incident_id, type, actor, message, meta_json, ts)
			VALUES (?, ?, ?, ?, ?, ?)
		`, inc.ID, triggerEvent.Type, triggerEvent.Actor, triggerEvent.Message, triggerEvent.MetaJSON, triggerEvent.TS); err != nil {
			_ = tx.Rollback()
			return Incident{}, false, err
		}

		if err := tx.Commit(); err != nil {
			return Incident{}, false, err
		}
		inc.MTTRSec = inc.ComputeMTTR()
		return inc, true, nil
	}
	return Incident{}, false, ErrConflict
}

// GetIncidentByID fetches a single incident by ID.
func (s *Store) GetIncidentByID(ctx context.Context, id string) (Incident, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+incidentSelectCols+` FROM incidents WHERE id = ?`, id)
	inc, err := scanIncident(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Incident{}, ErrNotFound
	}
	return inc, err
}

// GetActiveIncidentByDedupKey returns the currently open or acknowledged incident for dedupKey.
func (s *Store) GetActiveIncidentByDedupKey(ctx context.Context, dedupKey string) (Incident, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT `+incidentSelectCols+` FROM incidents WHERE dedup_key = ? AND status IN ('open', 'acknowledged')`,
		dedupKey,
	)
	inc, err := scanIncident(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Incident{}, ErrNotFound
	}
	return inc, err
}

// ListActiveIncidents returns all currently open or acknowledged incidents.
func (s *Store) ListActiveIncidents(ctx context.Context) ([]Incident, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+incidentSelectCols+`
		FROM incidents
		WHERE status IN ('open', 'acknowledged')
		ORDER BY triggered_at DESC, id DESC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]Incident, 0, 16)
	for rows.Next() {
		inc, err := scanIncident(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, inc)
	}
	return out, rows.Err()
}

// ListIncidents returns filtered incidents ordered newest-first.
func (s *Store) ListIncidents(ctx context.Context, f IncidentFilter) ([]Incident, error) {
	var conds []string
	var args []any

	switch f.Status {
	case "":
	case "active":
		conds = append(conds, `status IN ('open', 'acknowledged')`)
	default:
		conds = append(conds, `status = ?`)
		args = append(args, f.Status)
	}
	if f.Severity != "" {
		conds = append(conds, `severity = ?`)
		args = append(args, f.Severity)
	}
	if f.EntityType != "" {
		conds = append(conds, `entity_type = ?`)
		args = append(args, f.EntityType)
	}
	if f.EntityID != "" {
		conds = append(conds, `entity_id = ?`)
		args = append(args, f.EntityID)
	}
	if f.RuleID != "" {
		conds = append(conds, `rule_id = ?`)
		args = append(args, f.RuleID)
	}

	limit := f.Limit
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	offset := f.Offset
	if offset < 0 {
		offset = 0
	}

	query := `SELECT ` + incidentSelectCols + ` FROM incidents`
	if len(conds) > 0 {
		query += ` WHERE ` + strings.Join(conds, ` AND `)
	}
	query += ` ORDER BY triggered_at DESC, id DESC LIMIT ? OFFSET ?`
	args = append(args, limit, offset)

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]Incident, 0, 32)
	for rows.Next() {
		inc, err := scanIncident(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, inc)
	}
	return out, rows.Err()
}

// CountActiveIncidentsByEntity returns a map of entity_id -> active incident count for a given entity_type.
// When entityType is empty, keys are formatted as "entity_type:entity_id".
func (s *Store) CountActiveIncidentsByEntity(ctx context.Context, entityType string) (map[string]int, error) {
	out := make(map[string]int)
	if entityType != "" {
		rows, err := s.db.QueryContext(ctx, `
			SELECT entity_id, COUNT(*)
			FROM incidents
			WHERE entity_type = ? AND status IN ('open', 'acknowledged')
			GROUP BY entity_id
		`, entityType)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var eid string
			var cnt int
			if err := rows.Scan(&eid, &cnt); err != nil {
				return nil, err
			}
			out[eid] = cnt
		}
		return out, rows.Err()
	}

	rows, err := s.db.QueryContext(ctx, `
		SELECT entity_type, entity_id, COUNT(*)
		FROM incidents
		WHERE status IN ('open', 'acknowledged')
		GROUP BY entity_type, entity_id
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var et, eid string
		var cnt int
		if err := rows.Scan(&et, &eid, &cnt); err != nil {
			return nil, err
		}
		out[et+":"+eid] = cnt
	}
	return out, rows.Err()
}

// ListActiveIncidentsByEntity lists all open/acknowledged incidents for a specific entity.
func (s *Store) ListActiveIncidentsByEntity(ctx context.Context, entityType, entityID string) ([]Incident, error) {
	return s.ListIncidents(ctx, IncidentFilter{
		Status:     "active",
		EntityType: entityType,
		EntityID:   entityID,
		Limit:      200,
	})
}

// GetIncidentSummary returns aggregate counts of currently active incidents and 24h stats.
func (s *Store) GetIncidentSummary(ctx context.Context) (IncidentSummary, error) {
	var sum IncidentSummary
	err := s.db.QueryRowContext(ctx, `
		SELECT
			COALESCE(SUM(CASE WHEN status = 'open' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN status = 'acknowledged' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN status IN ('open', 'acknowledged') AND severity = 'critical' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN status IN ('open', 'acknowledged') AND severity = 'warning' THEN 1 ELSE 0 END), 0)
		FROM incidents
		WHERE status IN ('open', 'acknowledged')
	`).Scan(&sum.Open, &sum.Acknowledged, &sum.Critical, &sum.Warning)
	if err != nil {
		return sum, err
	}
	sum.ActiveTotal = sum.Open + sum.Acknowledged

	since24h := time.Now().Unix() - 86400
	var avgMTTR float64
	err = s.db.QueryRowContext(ctx, `
		SELECT
			COALESCE(SUM(CASE WHEN triggered_at >= ? THEN 1 ELSE 0 END), 0),
			COALESCE(AVG(CASE WHEN status = 'resolved' AND resolved_at >= ? AND resolved_at >= triggered_at THEN (resolved_at - triggered_at) END), 0)
		FROM incidents
		WHERE triggered_at >= ? OR resolved_at >= ?
	`, since24h, since24h, since24h, since24h).Scan(&sum.Triggered24h, &avgMTTR)
	if err != nil {
		return sum, err
	}
	if avgMTTR > 0 {
		sum.AvgMTTR24hSec = int64(avgMTTR + 0.5)
	}
	return sum, nil
}

// AcknowledgeIncident transitions an open incident to acknowledged and appends an audit event.
func (s *Store) AcknowledgeIncident(ctx context.Context, id, actor, comment string, at int64) (Incident, bool, error) {
	if at <= 0 {
		at = time.Now().Unix()
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Incident{}, false, err
	}
	defer func() { _ = tx.Rollback() }()

	row := tx.QueryRowContext(ctx, `SELECT `+incidentSelectCols+` FROM incidents WHERE id = ?`, id)
	cur, err := scanIncident(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Incident{}, false, ErrNotFound
	}
	if err != nil {
		return Incident{}, false, err
	}
	if cur.Status == IncidentStatusResolved {
		return cur, false, ErrConflict
	}
	if cur.Status == IncidentStatusAcknowledged {
		return cur, false, nil
	}

	res, err := tx.ExecContext(ctx, `
		UPDATE incidents
		SET status = 'acknowledged', acknowledged_at = ?, acknowledged_by = ?, updated_at = ?
		WHERE id = ? AND status = 'open'
	`, at, actor, at, id)
	if err != nil {
		return Incident{}, false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return cur, false, nil
	}

	msg := strings.TrimSpace(comment)
	if msg == "" {
		msg = "Incident acknowledged"
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO incident_events (incident_id, type, actor, message, meta_json, ts)
		VALUES (?, ?, ?, ?, '{}', ?)
	`, id, IncidentEventAcknowledged, actor, msg, at); err != nil {
		return Incident{}, false, err
	}

	if err := tx.Commit(); err != nil {
		return Incident{}, false, err
	}

	cur.Status = IncidentStatusAcknowledged
	cur.AcknowledgedAt = at
	cur.AcknowledgedBy = actor
	cur.UpdatedAt = at
	return cur, true, nil
}

// ResolveIncident atomically transitions an active incident to resolved and records MTTR in the timeline event.
// Returns changed=false if the incident was already resolved.
func (s *Store) ResolveIncident(ctx context.Context, id, reason, actor, message string, at int64) (Incident, bool, error) {
	if at <= 0 {
		at = time.Now().Unix()
	}
	if reason == "" {
		reason = ResolveReasonAuto
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Incident{}, false, err
	}
	defer func() { _ = tx.Rollback() }()

	row := tx.QueryRowContext(ctx, `SELECT `+incidentSelectCols+` FROM incidents WHERE id = ?`, id)
	cur, err := scanIncident(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Incident{}, false, ErrNotFound
	}
	if err != nil {
		return Incident{}, false, err
	}
	if cur.Status == IncidentStatusResolved {
		return cur, false, nil
	}

	res, err := tx.ExecContext(ctx, `
		UPDATE incidents
		SET status = 'resolved', resolved_at = ?, resolve_reason = ?, updated_at = ?
		WHERE id = ? AND status IN ('open', 'acknowledged')
	`, at, reason, at, id)
	if err != nil {
		return Incident{}, false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return cur, false, nil
	}

	cur.Status = IncidentStatusResolved
	cur.ResolvedAt = at
	cur.ResolveReason = reason
	cur.UpdatedAt = at
	cur.MTTRSec = cur.ComputeMTTR()

	metaBytes, _ := json.Marshal(map[string]any{
		"reason":   reason,
		"mttr_sec": cur.MTTRSec,
	})
	msg := strings.TrimSpace(message)
	if msg == "" {
		if reason == ResolveReasonManual {
			msg = "Incident manually resolved"
		} else {
			msg = "Condition recovered; incident auto-resolved"
		}
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO incident_events (incident_id, type, actor, message, meta_json, ts)
		VALUES (?, ?, ?, ?, ?, ?)
	`, id, IncidentEventResolved, actor, msg, string(metaBytes), at); err != nil {
		return Incident{}, false, err
	}

	if err := tx.Commit(); err != nil {
		return Incident{}, false, err
	}
	return cur, true, nil
}

// MarkIncidentNotified records that at least one outbound trigger notification succeeded.
func (s *Store) MarkIncidentNotified(ctx context.Context, id string, notifiedAt int64) error {
	if notifiedAt <= 0 {
		notifiedAt = time.Now().Unix()
	}
	res, err := s.db.ExecContext(ctx, `
		UPDATE incidents
		SET last_notified_at = CASE WHEN ? > last_notified_at THEN ? ELSE last_notified_at END,
		    updated_at = ?
		WHERE id = ?
	`, notifiedAt, notifiedAt, notifiedAt, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// AddIncidentEvent appends a timeline event to an existing incident.
func (s *Store) AddIncidentEvent(ctx context.Context, ev IncidentEvent) (IncidentEvent, error) {
	if ev.TS <= 0 {
		ev.TS = time.Now().Unix()
	}
	if ev.MetaJSON == "" {
		ev.MetaJSON = "{}"
	}
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO incident_events (incident_id, type, actor, message, meta_json, ts)
		VALUES (?, ?, ?, ?, ?, ?)
	`, ev.IncidentID, ev.Type, ev.Actor, ev.Message, ev.MetaJSON, ev.TS)
	if err != nil {
		return IncidentEvent{}, err
	}
	ev.ID, _ = res.LastInsertId()
	return ev, nil
}

// ListIncidentEvents returns an incident's timeline events in chronological order.
func (s *Store) ListIncidentEvents(ctx context.Context, incidentID string) ([]IncidentEvent, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, incident_id, type, actor, message, meta_json, ts
		FROM incident_events
		WHERE incident_id = ?
		ORDER BY ts ASC, id ASC
	`, incidentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]IncidentEvent, 0, 16)
	for rows.Next() {
		var ev IncidentEvent
		if err := rows.Scan(&ev.ID, &ev.IncidentID, &ev.Type, &ev.Actor, &ev.Message, &ev.MetaJSON, &ev.TS); err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}

// ---- Notification Channels CRUD ----

const channelSelectCols = `
	id, name, type, enabled, notify_on_resolve, min_severity,
	config_json, proxy_url, use_default_proxy,
	last_status, last_error, last_sent_at, created_at, updated_at
`

func scanNotificationChannel(scanner interface{ Scan(dest ...any) error }) (NotificationChannel, error) {
	var ch NotificationChannel
	var enabledInt, notifyResolveInt, useDefProxyInt int
	var cfgJSON string
	err := scanner.Scan(
		&ch.ID, &ch.Name, &ch.Type, &enabledInt, &notifyResolveInt, &ch.MinSeverity,
		&cfgJSON, &ch.ProxyURL, &useDefProxyInt,
		&ch.LastStatus, &ch.LastError, &ch.LastSentAt, &ch.CreatedAt, &ch.UpdatedAt,
	)
	if err != nil {
		return NotificationChannel{}, err
	}
	ch.Enabled = enabledInt != 0
	ch.NotifyOnResolve = notifyResolveInt != 0
	ch.UseDefaultProxy = useDefProxyInt != 0
	_ = json.Unmarshal([]byte(cfgJSON), &ch.Config)
	ch.PopulateMaskedFields()
	return ch, nil
}

// CreateNotificationChannel inserts a new notification channel and populates masked fields.
func (s *Store) CreateNotificationChannel(ctx context.Context, ch NotificationChannel) (NotificationChannel, error) {
	now := time.Now().Unix()
	if ch.CreatedAt == 0 {
		ch.CreatedAt = now
	}
	if ch.UpdatedAt == 0 {
		ch.UpdatedAt = now
	}
	if ch.MinSeverity == "" {
		ch.MinSeverity = SeverityWarning
	}
	ch.Name = strings.TrimSpace(ch.Name)
	ch.ProxyURL = strings.TrimSpace(ch.ProxyURL)
	ch.Config.URL = strings.TrimSpace(ch.Config.URL)
	ch.Config.BotToken = strings.TrimSpace(ch.Config.BotToken)
	ch.Config.ChatID = strings.TrimSpace(ch.Config.ChatID)
	ch.Config.APIBaseURL = strings.TrimSpace(ch.Config.APIBaseURL)
	ch.Config.WebhookURL = strings.TrimSpace(ch.Config.WebhookURL)
	ch.PopulateMaskedFields()

	cfgBytes, _ := json.Marshal(ch.Config)
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO notification_channels (
			id, name, type, enabled, notify_on_resolve, min_severity,
			config_json, proxy_url, use_default_proxy,
			last_status, last_error, last_sent_at, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`,
		ch.ID, ch.Name, ch.Type, boolToInt(ch.Enabled), boolToInt(ch.NotifyOnResolve), ch.MinSeverity,
		string(cfgBytes), ch.ProxyURL, boolToInt(ch.UseDefaultProxy),
		ch.LastStatus, ch.LastError, ch.LastSentAt, ch.CreatedAt, ch.UpdatedAt,
	)
	if err != nil {
		if isUniqueConstraintErr(err) {
			return NotificationChannel{}, ErrConflict
		}
		return NotificationChannel{}, err
	}
	return ch, nil
}

// GetNotificationChannelByID fetches a notification channel by ID.
func (s *Store) GetNotificationChannelByID(ctx context.Context, id string) (NotificationChannel, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+channelSelectCols+` FROM notification_channels WHERE id = ?`, id)
	ch, err := scanNotificationChannel(row)
	if errors.Is(err, sql.ErrNoRows) {
		return NotificationChannel{}, ErrNotFound
	}
	return ch, err
}

// ListNotificationChannels returns all configured notification channels.
func (s *Store) ListNotificationChannels(ctx context.Context) ([]NotificationChannel, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+channelSelectCols+` FROM notification_channels ORDER BY created_at ASC, name ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]NotificationChannel, 0, 8)
	for rows.Next() {
		ch, err := scanNotificationChannel(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, ch)
	}
	return out, rows.Err()
}

// ListEnabledNotificationChannels returns all enabled notification channels.
func (s *Store) ListEnabledNotificationChannels(ctx context.Context) ([]NotificationChannel, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+channelSelectCols+` FROM notification_channels WHERE enabled = 1 ORDER BY created_at ASC, name ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]NotificationChannel, 0, 8)
	for rows.Next() {
		ch, err := scanNotificationChannel(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, ch)
	}
	return out, rows.Err()
}

// UpdateNotificationChannel applies partial updates atomically while preserving untouched secrets and proxy credentials.
func (s *Store) UpdateNotificationChannel(ctx context.Context, id string, upd NotificationChannelUpdate) (NotificationChannel, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return NotificationChannel{}, err
	}
	defer func() { _ = tx.Rollback() }()

	row := tx.QueryRowContext(ctx, `SELECT `+channelSelectCols+` FROM notification_channels WHERE id = ?`, id)
	cur, err := scanNotificationChannel(row)
	if errors.Is(err, sql.ErrNoRows) {
		return NotificationChannel{}, ErrNotFound
	}
	if err != nil {
		return NotificationChannel{}, err
	}

	if upd.Name != nil {
		cur.Name = strings.TrimSpace(*upd.Name)
	}
	if upd.Enabled != nil {
		cur.Enabled = *upd.Enabled
	}
	if upd.NotifyOnResolve != nil {
		cur.NotifyOnResolve = *upd.NotifyOnResolve
	}
	if upd.MinSeverity != nil {
		cur.MinSeverity = *upd.MinSeverity
	}
	if upd.ProxyURL != nil {
		cur.ProxyURL = strings.TrimSpace(*upd.ProxyURL)
	}
	if upd.UseDefaultProxy != nil {
		cur.UseDefaultProxy = *upd.UseDefaultProxy
	}
	if upd.Config != nil {
		p := upd.Config
		if p.URL != nil {
			cur.Config.URL = strings.TrimSpace(*p.URL)
		}
		if p.Secret != nil {
			cur.Config.Secret = *p.Secret
		}
		if p.HasHeaders {
			if len(p.Headers) == 0 {
				cur.Config.Headers = nil
			} else {
				cp := make(map[string]string, len(p.Headers))
				for k, v := range p.Headers {
					cp[k] = v
				}
				cur.Config.Headers = cp
			}
		}
		if p.BotToken != nil {
			cur.Config.BotToken = strings.TrimSpace(*p.BotToken)
		}
		if p.ChatID != nil {
			cur.Config.ChatID = strings.TrimSpace(*p.ChatID)
		}
		if p.APIBaseURL != nil {
			cur.Config.APIBaseURL = strings.TrimSpace(*p.APIBaseURL)
		}
		if p.WebhookURL != nil {
			cur.Config.WebhookURL = strings.TrimSpace(*p.WebhookURL)
		}
	}

	cur.UpdatedAt = time.Now().Unix()
	cur.PopulateMaskedFields()

	cfgBytes, _ := json.Marshal(cur.Config)
	res, err := tx.ExecContext(ctx, `
		UPDATE notification_channels
		SET name = ?, enabled = ?, notify_on_resolve = ?, min_severity = ?,
		    config_json = ?, proxy_url = ?, use_default_proxy = ?, updated_at = ?
		WHERE id = ?
	`,
		cur.Name, boolToInt(cur.Enabled), boolToInt(cur.NotifyOnResolve), cur.MinSeverity,
		string(cfgBytes), cur.ProxyURL, boolToInt(cur.UseDefaultProxy), cur.UpdatedAt,
		id,
	)
	if err != nil {
		return NotificationChannel{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return NotificationChannel{}, ErrNotFound
	}
	if err := tx.Commit(); err != nil {
		return NotificationChannel{}, err
	}
	return cur, nil
}

// UpdateChannelDeliveryStatus records the latest delivery audit outcome on a channel.
func (s *Store) UpdateChannelDeliveryStatus(ctx context.Context, id, status, lastErr string, sentAt int64) error {
	if sentAt <= 0 {
		sentAt = time.Now().Unix()
	}
	res, err := s.db.ExecContext(ctx, `
		UPDATE notification_channels
		SET last_status = ?, last_error = ?, last_sent_at = ?, updated_at = ?
		WHERE id = ?
	`, status, lastErr, sentAt, sentAt, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteNotificationChannel removes a notification channel.
func (s *Store) DeleteNotificationChannel(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM notification_channels WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ---- Silences CRUD & Matching ----

const silenceSelectCols = `
	id, name, entity_type, entity_id, rule_id, starts_at, ends_at, created_by, comment, created_at
`

func scanSilence(scanner interface{ Scan(dest ...any) error }) (Silence, error) {
	var sil Silence
	err := scanner.Scan(
		&sil.ID, &sil.Name, &sil.EntityType, &sil.EntityID, &sil.RuleID,
		&sil.StartsAt, &sil.EndsAt, &sil.CreatedBy, &sil.Comment, &sil.CreatedAt,
	)
	return sil, err
}

// CreateSilence inserts a new silence window.
func (s *Store) CreateSilence(ctx context.Context, sil Silence) (Silence, error) {
	now := time.Now().Unix()
	if sil.CreatedAt == 0 {
		sil.CreatedAt = now
	}
	if sil.StartsAt == 0 {
		sil.StartsAt = now
	}
	if sil.EndsAt <= sil.StartsAt {
		return Silence{}, fmt.Errorf("silence ends_at must be after starts_at")
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO silences (
			id, name, entity_type, entity_id, rule_id, starts_at, ends_at, created_by, comment, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`,
		sil.ID, sil.Name, sil.EntityType, sil.EntityID, sil.RuleID,
		sil.StartsAt, sil.EndsAt, sil.CreatedBy, sil.Comment, sil.CreatedAt,
	)
	if err != nil {
		if isUniqueConstraintErr(err) {
			return Silence{}, ErrConflict
		}
		return Silence{}, err
	}
	return sil, nil
}

// GetSilenceByID fetches a silence by ID.
func (s *Store) GetSilenceByID(ctx context.Context, id string) (Silence, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+silenceSelectCols+` FROM silences WHERE id = ?`, id)
	sil, err := scanSilence(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Silence{}, ErrNotFound
	}
	return sil, err
}

// ListSilences lists all silences (or only currently active ones when activeOnly is true).
func (s *Store) ListSilences(ctx context.Context, activeOnly bool, now int64) ([]Silence, error) {
	if now <= 0 {
		now = time.Now().Unix()
	}
	var (
		rows *sql.Rows
		err  error
	)
	if activeOnly {
		rows, err = s.db.QueryContext(ctx, `
			SELECT `+silenceSelectCols+`
			FROM silences
			WHERE starts_at <= ? AND ends_at > ?
			ORDER BY ends_at ASC, created_at DESC
		`, now, now)
	} else {
		rows, err = s.db.QueryContext(ctx, `
			SELECT `+silenceSelectCols+`
			FROM silences
			ORDER BY ends_at DESC, created_at DESC
		`)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]Silence, 0, 8)
	for rows.Next() {
		sil, err := scanSilence(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, sil)
	}
	return out, rows.Err()
}

// DeleteSilence removes a silence window.
func (s *Store) DeleteSilence(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM silences WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SilenceMatches reports whether silence sil covers the given entity/rule at timestamp now.
// When entityType is "container" and parentHostID is provided, a host-scoped silence for that
// parent host also suppresses the container's alerts during host maintenance.
func SilenceMatches(sil Silence, entityType, entityID, parentHostID, ruleID string, now int64) bool {
	if now < sil.StartsAt || now >= sil.EndsAt {
		return false
	}
	if sil.RuleID != "" && sil.RuleID != ruleID {
		return false
	}
	if sil.EntityType == "" && sil.EntityID == "" {
		return true
	}
	if sil.EntityType == entityType {
		if sil.EntityID == "" || sil.EntityID == entityID {
			return true
		}
	}
	if entityType == EntityTypeContainer && parentHostID != "" && sil.EntityType == EntityTypeHost {
		if sil.EntityID == "" || sil.EntityID == parentHostID {
			return true
		}
	}
	return false
}

// FindMatchingSilence returns the first active silence matching the target entity/rule at now, or nil.
func (s *Store) FindMatchingSilence(ctx context.Context, entityType, entityID, parentHostID, ruleID string, now int64) (*Silence, error) {
	if now <= 0 {
		now = time.Now().Unix()
	}
	active, err := s.ListSilences(ctx, true, now)
	if err != nil {
		return nil, err
	}
	for i := range active {
		if SilenceMatches(active[i], entityType, entityID, parentHostID, ruleID, now) {
			cp := active[i]
			return &cp, nil
		}
	}
	return nil, nil
}

func isUniqueConstraintErr(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "UNIQUE constraint failed") ||
		strings.Contains(msg, "constraint failed: UNIQUE")
}
