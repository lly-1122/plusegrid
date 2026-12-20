package alert

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/pulsegrid/pulsegrid/internal/store"
)

// Notification event kinds.
const (
	NotifyEventTriggered = "triggered"
	NotifyEventResolved  = "resolved"
	NotifyEventTest      = "test"
)

// Supported notification template languages.
const (
	LangEnUS = "en-US"
	LangZhCN = "zh-CN"
)

// NormalizeNotifyLang normalizes language tags to "zh-CN" or "en-US".
// An empty string falls back to fallback (or "en-US" if fallback is empty).
func NormalizeNotifyLang(raw, fallback string) string {
	v := strings.ToLower(strings.TrimSpace(raw))
	switch v {
	case "zh", "zh-cn", "zh_cn", "zh-hans":
		return LangZhCN
	case "en", "en-us", "en_us":
		return LangEnUS
	case "":
		if strings.EqualFold(strings.TrimSpace(fallback), LangZhCN) {
			return LangZhCN
		}
		return LangEnUS
	default:
		if strings.HasPrefix(v, "zh") {
			return LangZhCN
		}
		return LangEnUS
	}
}

// NotificationPayload is the unified data model rendered by all 5 HTTP notification channels.
type NotificationPayload struct {
	Event      string         `json:"event"` // triggered | resolved | test
	Lang       string         `json:"-"`     // en-US | zh-CN
	Incident   store.Incident `json:"incident"`
	DetailURL  string         `json:"detail_url,omitempty"`
	MTTRSec    int64          `json:"mttr_sec,omitempty"`
	MTTRHuman  string         `json:"mttr_human,omitempty"`
	SentAt     int64          `json:"sent_at"`
	SnapshotKV []SnapshotItem `json:"-"`
}

// SnapshotItem is a human-readable key/value line extracted from snapshot_json for message cards.
type SnapshotItem struct {
	Label string
	Value string
}

// IncidentDetailURL builds the full Incident detail URL from PG_PUBLIC_URL.
// Returns "" when publicURL is empty so channels gracefully omit the link without hardcoding.
func IncidentDetailURL(publicURL, incidentID string) string {
	base := strings.TrimRight(strings.TrimSpace(publicURL), "/")
	if base == "" || strings.TrimSpace(incidentID) == "" {
		return ""
	}
	return base + "/incidents/" + strings.TrimSpace(incidentID)
}

// SeverityRank converts a severity string into a comparable numeric level.
func SeverityRank(sev string) int {
	switch strings.ToLower(strings.TrimSpace(sev)) {
	case store.SeverityCritical:
		return 2
	case store.SeverityWarning:
		return 1
	default:
		return 0
	}
}

// FormatDuration formats an elapsed duration in seconds into a compact English MTTR string.
func FormatDuration(sec int64) string {
	return FormatDurationLang(sec, LangEnUS)
}

// FormatDurationLang formats an elapsed duration in seconds into English or Chinese.
func FormatDurationLang(sec int64, lang string) string {
	if sec < 0 {
		sec = 0
	}
	isZh := NormalizeNotifyLang(lang, LangEnUS) == LangZhCN
	if sec < 60 {
		if isZh {
			return fmt.Sprintf("%d秒", sec)
		}
		return fmt.Sprintf("%ds", sec)
	}
	days := sec / 86400
	rem := sec % 86400
	hours := rem / 3600
	rem %= 3600
	mins := rem / 60
	secs := rem % 60

	var parts []string
	if days > 0 {
		if isZh {
			parts = append(parts, fmt.Sprintf("%d天", days))
		} else {
			parts = append(parts, fmt.Sprintf("%dd", days))
		}
	}
	if hours > 0 {
		if isZh {
			parts = append(parts, fmt.Sprintf("%d小时", hours))
		} else {
			parts = append(parts, fmt.Sprintf("%dh", hours))
		}
	}
	if mins > 0 {
		if isZh {
			parts = append(parts, fmt.Sprintf("%d分", mins))
		} else {
			parts = append(parts, fmt.Sprintf("%dm", mins))
		}
	}
	if secs > 0 && days == 0 && hours == 0 {
		if isZh {
			parts = append(parts, fmt.Sprintf("%d秒", secs))
		} else {
			parts = append(parts, fmt.Sprintf("%ds", secs))
		}
	}
	if len(parts) == 0 {
		if isZh {
			return "0秒"
		}
		return "0s"
	}
	if isZh {
		return strings.Join(parts, "")
	}
	return strings.Join(parts, " ")
}

func formatTimestampLang(ts int64, lang string) string {
	if ts <= 0 {
		return "-"
	}
	if NormalizeNotifyLang(lang, LangEnUS) == LangZhCN {
		return time.Unix(ts, 0).Local().Format("2006-01-02 15:04:05")
	}
	return time.Unix(ts, 0).UTC().Format("2006-01-02 15:04:05 UTC")
}

func eventBadge(event, severity string) string {
	return eventBadgeLang(event, severity, LangEnUS)
}

func eventBadgeLang(event, severity, lang string) string {
	isZh := NormalizeNotifyLang(lang, LangEnUS) == LangZhCN
	switch event {
	case NotifyEventResolved:
		if isZh {
			return "[已恢复]"
		}
		return "[RESOLVED]"
	case NotifyEventTest:
		if isZh {
			return "[测试通知]"
		}
		return "[TEST]"
	default:
		if strings.EqualFold(severity, store.SeverityCritical) {
			if isZh {
				return "[严重告警]"
			}
			return "[CRITICAL]"
		}
		if isZh {
			return "[警告告警]"
		}
		return "[WARNING]"
	}
}

func entityTypeLabel(entityType, lang string) string {
	if NormalizeNotifyLang(lang, LangEnUS) != LangZhCN {
		return entityType
	}
	switch strings.ToLower(strings.TrimSpace(entityType)) {
	case store.EntityTypeHost:
		return "主机"
	case store.EntityTypeContainer:
		return "容器"
	case store.EntityTypeProbe:
		return "拨测站点"
	default:
		return entityType
	}
}

func severityLabel(severity, lang string) string {
	if NormalizeNotifyLang(lang, LangEnUS) != LangZhCN {
		return strings.ToUpper(severity)
	}
	switch strings.ToLower(strings.TrimSpace(severity)) {
	case store.SeverityCritical:
		return "严重"
	case store.SeverityWarning:
		return "警告"
	default:
		return severity
	}
}

type cardLabels struct {
	summary     string
	entity      string
	rule        string
	severity    string
	triggeredAt string
	resolvedAt  string
	mttr        string
	viewDetails string
}

func labelsForLang(lang string) cardLabels {
	if NormalizeNotifyLang(lang, LangEnUS) == LangZhCN {
		return cardLabels{
			summary:     "告警摘要",
			entity:      "告警对象",
			rule:        "触发规则",
			severity:    "告警级别",
			triggeredAt: "触发时间",
			resolvedAt:  "恢复时间",
			mttr:        "持续时长",
			viewDetails: "查看故障详情",
		}
	}
	return cardLabels{
		summary:     "Summary",
		entity:      "Entity",
		rule:        "Rule",
		severity:    "Severity",
		triggeredAt: "Triggered At",
		resolvedAt:  "Resolved At",
		mttr:        "MTTR",
		viewDetails: "View Incident Details",
	}
}

// escapeTelegramMarkdown escapes special characters in Telegram legacy Markdown mode
// so dynamic hostnames, container names, or errors (e.g. "web_prod_01") do not trigger 400 parse errors.
func escapeTelegramMarkdown(s string) string {
	replacer := strings.NewReplacer(
		"_", "\\_",
		"*", "\\*",
		"`", "\\`",
		"[", "\\[",
	)
	return replacer.Replace(s)
}

// buildMarkdownBody produces a crisp Markdown summary suitable for DingTalk and WeCom.
func buildMarkdownBody(p NotificationPayload) string {
	lang := NormalizeNotifyLang(p.Lang, LangEnUS)
	lbl := labelsForLang(lang)

	var b strings.Builder
	badge := eventBadgeLang(p.Event, p.Incident.Severity, lang)
	fmt.Fprintf(&b, "### %s %s\n\n", badge, p.Incident.Title)
	if p.Incident.Summary != "" {
		fmt.Fprintf(&b, "- **%s**: %s\n", lbl.summary, p.Incident.Summary)
	}
	if p.Incident.EntityName != "" || p.Incident.EntityID != "" {
		name := p.Incident.EntityName
		if name == "" {
			name = p.Incident.EntityID
		}
		fmt.Fprintf(&b, "- **%s**: `%s` (%s)\n", lbl.entity, name, entityTypeLabel(p.Incident.EntityType, lang))
	}
	if p.Incident.RuleName != "" {
		fmt.Fprintf(&b, "- **%s**: %s\n", lbl.rule, p.Incident.RuleName)
	}
	fmt.Fprintf(&b, "- **%s**: %s\n", lbl.severity, severityLabel(p.Incident.Severity, lang))
	if p.Incident.TriggeredAt > 0 {
		fmt.Fprintf(&b, "- **%s**: %s\n", lbl.triggeredAt, formatTimestampLang(p.Incident.TriggeredAt, lang))
	}
	if p.Event == NotifyEventResolved {
		if p.Incident.ResolvedAt > 0 {
			fmt.Fprintf(&b, "- **%s**: %s\n", lbl.resolvedAt, formatTimestampLang(p.Incident.ResolvedAt, lang))
		}
		if p.MTTRHuman != "" {
			fmt.Fprintf(&b, "- **%s**: %s\n", lbl.mttr, p.MTTRHuman)
		}
	}
	for _, item := range p.SnapshotKV {
		fmt.Fprintf(&b, "- **%s**: %s\n", item.Label, item.Value)
	}
	if p.DetailURL != "" {
		fmt.Fprintf(&b, "\n[%s](%s)", lbl.viewDetails, p.DetailURL)
	}
	return b.String()
}

// buildTelegramMarkdown formats a safe Telegram Markdown message.
func buildTelegramMarkdown(p NotificationPayload) string {
	lang := NormalizeNotifyLang(p.Lang, LangEnUS)
	lbl := labelsForLang(lang)

	var b strings.Builder
	badge := eventBadgeLang(p.Event, p.Incident.Severity, lang)
	fmt.Fprintf(&b, "*%s %s*\n", escapeTelegramMarkdown(badge), escapeTelegramMarkdown(p.Incident.Title))
	if p.Incident.Summary != "" {
		fmt.Fprintf(&b, "*%s:* %s\n", escapeTelegramMarkdown(lbl.summary), escapeTelegramMarkdown(p.Incident.Summary))
	}
	if p.Incident.EntityName != "" || p.Incident.EntityID != "" {
		name := p.Incident.EntityName
		if name == "" {
			name = p.Incident.EntityID
		}
		fmt.Fprintf(&b, "*%s:* %s (%s)\n", escapeTelegramMarkdown(lbl.entity), escapeTelegramMarkdown(name), escapeTelegramMarkdown(entityTypeLabel(p.Incident.EntityType, lang)))
	}
	if p.Incident.RuleName != "" {
		fmt.Fprintf(&b, "*%s:* %s\n", escapeTelegramMarkdown(lbl.rule), escapeTelegramMarkdown(p.Incident.RuleName))
	}
	fmt.Fprintf(&b, "*%s:* %s\n", escapeTelegramMarkdown(lbl.severity), escapeTelegramMarkdown(severityLabel(p.Incident.Severity, lang)))
	if p.Event == NotifyEventResolved && p.MTTRHuman != "" {
		fmt.Fprintf(&b, "*%s:* %s\n", escapeTelegramMarkdown(lbl.mttr), escapeTelegramMarkdown(p.MTTRHuman))
	}
	for _, item := range p.SnapshotKV {
		fmt.Fprintf(&b, "*%s:* %s\n", escapeTelegramMarkdown(item.Label), escapeTelegramMarkdown(item.Value))
	}
	if p.DetailURL != "" {
		fmt.Fprintf(&b, "\n[%s](%s)", lbl.viewDetails, p.DetailURL)
	}
	return b.String()
}

// extractSnapshotItems pulls compact English display metrics from frozen snapshot_json.
func extractSnapshotItems(snapshotJSON string) []SnapshotItem {
	return extractSnapshotItemsLang(snapshotJSON, LangEnUS)
}

// extractSnapshotItemsLang pulls compact localized display metrics from frozen snapshot_json.
func extractSnapshotItemsLang(snapshotJSON, lang string) []SnapshotItem {
	if strings.TrimSpace(snapshotJSON) == "" || snapshotJSON == "{}" {
		return nil
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(snapshotJSON), &m); err != nil {
		return nil
	}
	isZh := NormalizeNotifyLang(lang, LangEnUS) == LangZhCN

	lblCPU, lblMem, lblDisk, lblState, lblTarget, lblTLS, lblErr := "CPU", "Memory", "Disk", "Container State", "Target", "TLS Days Left", "Error"
	lblCT, lblSoftIRQ, lblGuards := "Conntrack", "Peak SoftIRQ", "Degraded Guards"
	if isZh {
		lblCPU, lblMem, lblDisk, lblState, lblTarget, lblTLS, lblErr = "CPU 使用率", "内存使用率", "磁盘使用率", "容器状态", "目标地址", "证书剩余", "错误信息"
		lblCT, lblSoftIRQ, lblGuards = "连接跟踪 (Conntrack)", "软中断峰值 (SoftIRQ)", "异常防封/业务项"
	}

	var items []SnapshotItem
	if v, ok := m["failed_guards"].(string); ok && v != "" {
		items = append(items, SnapshotItem{Label: lblGuards, Value: v})
	}
	if v, ok := m["conntrack_entries"].(float64); ok && v > 0 {
		if lim, okL := m["conntrack_limit"].(float64); okL && lim > 0 {
			items = append(items, SnapshotItem{Label: lblCT, Value: fmt.Sprintf("%.0f / %.0f", v, lim)})
		} else {
			items = append(items, SnapshotItem{Label: lblCT, Value: fmt.Sprintf("%.0f", v)})
		}
	}
	if v, ok := m["cpu_softirq_pct"].(float64); ok && v > 0 {
		items = append(items, SnapshotItem{Label: lblSoftIRQ, Value: fmt.Sprintf("%.1f%%", v)})
	}
	if v, ok := m["cpu_pct"].(float64); ok {
		items = append(items, SnapshotItem{Label: lblCPU, Value: fmt.Sprintf("%.1f%%", v)})
	}
	if v, ok := m["mem_pct"].(float64); ok {
		items = append(items, SnapshotItem{Label: lblMem, Value: fmt.Sprintf("%.1f%%", v)})
	}
	if v, ok := m["disk_pct"].(float64); ok {
		items = append(items, SnapshotItem{Label: lblDisk, Value: fmt.Sprintf("%.1f%%", v)})
	}
	if v, ok := m["container_state"].(string); ok && v != "" {
		items = append(items, SnapshotItem{Label: lblState, Value: v})
	}
	if v, ok := m["target"].(string); ok && v != "" {
		items = append(items, SnapshotItem{Label: lblTarget, Value: v})
	}
	if v, ok := m["tls_days_left"].(float64); ok {
		if _, hasExp := m["tls_expiry_at"]; hasExp {
			if isZh {
				items = append(items, SnapshotItem{Label: lblTLS, Value: fmt.Sprintf("%.0f天", v)})
			} else {
				items = append(items, SnapshotItem{Label: lblTLS, Value: fmt.Sprintf("%.0fd", v)})
			}
		}
	}
	if v, ok := m["last_error"].(string); ok && v != "" {
		items = append(items, SnapshotItem{Label: lblErr, Value: v})
	}
	return items
}
