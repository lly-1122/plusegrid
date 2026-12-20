package alert

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pulsegrid/pulsegrid/internal/monitor"
	"github.com/pulsegrid/pulsegrid/internal/store"
)

// DispatcherOptions configures outbound HTTP alert notification delivery.
type DispatcherOptions struct {
	DefaultProxyURL string
	PublicURL       string
	NotifyLang      string // "zh-CN" | "en-US" (defaults to "en-US" when empty)
	RequestTimeout  time.Duration
	RetryDelay      time.Duration
	MaxRetries      int // retries after initial attempt (0 defaults to 1; negative disables retries)
	NowFn           func() time.Time
	Logger          *slog.Logger
}

// Dispatcher delivers notifications across all 5 pure-HTTP channels with proxy reuse, retry, and audit logging.
type Dispatcher struct {
	store           *store.Store
	defaultProxyURL string
	publicURL       string
	langMu          sync.RWMutex
	notifyLang      string
	requestTimeout  time.Duration
	retryDelay      time.Duration
	maxRetries      int
	nowFn           func() time.Time
	logger          *slog.Logger
}

// NewDispatcher creates a notification Dispatcher.
func NewDispatcher(st *store.Store, opts DispatcherOptions) *Dispatcher {
	timeout := opts.RequestTimeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	retryDelay := opts.RetryDelay
	if retryDelay <= 0 {
		retryDelay = 500 * time.Millisecond
	}
	maxRetries := opts.MaxRetries
	if maxRetries < 0 {
		maxRetries = 0
	} else if opts.MaxRetries == 0 {
		maxRetries = 1
	}
	nowFn := opts.NowFn
	if nowFn == nil {
		nowFn = time.Now
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return &Dispatcher{
		store:           st,
		defaultProxyURL: strings.TrimSpace(opts.DefaultProxyURL),
		publicURL:       strings.TrimRight(strings.TrimSpace(opts.PublicURL), "/"),
		notifyLang:      NormalizeNotifyLang(opts.NotifyLang, LangEnUS),
		requestTimeout:  timeout,
		retryDelay:      retryDelay,
		maxRetries:      maxRetries,
		nowFn:           nowFn,
		logger:          logger,
	}
}

// NotifyLang returns the current outbound notification template language ("zh-CN" or "en-US").
func (d *Dispatcher) NotifyLang() string {
	d.langMu.RLock()
	lang := d.notifyLang
	d.langMu.RUnlock()
	return lang
}

// SetNotifyLang updates the outbound notification template language dynamically at runtime.
func (d *Dispatcher) SetNotifyLang(lang string) string {
	norm := NormalizeNotifyLang(lang, LangEnUS)
	d.langMu.Lock()
	d.notifyLang = norm
	d.langMu.Unlock()
	return norm
}

// PublicURL returns the configured public base URL (empty if unset).
func (d *Dispatcher) PublicURL() string {
	return d.publicURL
}

// ValidateChannelConfig validates channel type, required config fields, and optional proxy URL.
func ValidateChannelConfig(chType string, cfg store.ChannelConfig, proxyURL string) error {
	if err := monitor.ValidateProxyURL(proxyURL); err != nil {
		return err
	}
	switch chType {
	case store.ChannelTypeWebhook:
		if err := validateHTTPURL(cfg.URL); err != nil {
			return fmt.Errorf("webhook url: %w", err)
		}
	case store.ChannelTypeTelegram:
		if strings.TrimSpace(cfg.BotToken) == "" {
			return errors.New("telegram bot_token is required")
		}
		if strings.TrimSpace(cfg.ChatID) == "" {
			return errors.New("telegram chat_id is required")
		}
		if strings.TrimSpace(cfg.APIBaseURL) != "" {
			if err := validateHTTPURL(cfg.APIBaseURL); err != nil {
				return fmt.Errorf("telegram api_base_url: %w", err)
			}
		}
	case store.ChannelTypeDingTalk:
		if err := validateHTTPURL(cfg.WebhookURL); err != nil {
			return fmt.Errorf("dingtalk webhook_url: %w", err)
		}
	case store.ChannelTypeWeCom:
		if err := validateHTTPURL(cfg.WebhookURL); err != nil {
			return fmt.Errorf("wecom webhook_url: %w", err)
		}
	case store.ChannelTypeFeishu:
		if err := validateHTTPURL(cfg.WebhookURL); err != nil {
			return fmt.Errorf("feishu webhook_url: %w", err)
		}
	default:
		return fmt.Errorf("unsupported channel type %q", chType)
	}
	return nil
}

func validateHTTPURL(raw string) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return errors.New("URL is required")
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return fmt.Errorf("invalid URL: %w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return fmt.Errorf("URL scheme must be http or https, got %q", u.Scheme)
	}
	if u.Hostname() == "" {
		return errors.New("URL missing host")
	}
	return nil
}

// EffectiveProxyURL resolves the proxy URL for a channel (channel proxy > default proxy > direct).
func (d *Dispatcher) EffectiveProxyURL(ch store.NotificationChannel) string {
	if p := strings.TrimSpace(ch.ProxyURL); p != "" {
		return p
	}
	if ch.UseDefaultProxy && d.defaultProxyURL != "" {
		return d.defaultProxyURL
	}
	return ""
}

// DispatchIncident routes an incident event ("triggered" or "resolved") to matching enabled channels
// and persists channel delivery status and incident timeline audit events.
func (d *Dispatcher) DispatchIncident(ctx context.Context, eventKind string, inc store.Incident, ruleChannelIDs []string) bool {
	if d.store == nil {
		return false
	}
	channels, err := d.store.ListEnabledNotificationChannels(ctx)
	if err != nil {
		d.logger.Warn("list enabled notification channels failed", "err", err)
		return false
	}
	matched := FilterChannelsForIncident(channels, eventKind, inc.Severity, ruleChannelIDs)
	if len(matched) == 0 {
		return false
	}

	now := d.nowFn()
	nowUnix := now.Unix()
	payload := d.buildPayload(eventKind, inc, nowUnix)

	notifiedAny := false
	for _, ch := range matched {
		sendErr := d.SendToChannel(ctx, ch, payload)
		sentAt := d.nowFn().Unix()
		if sendErr != nil {
			errMsg := truncateErr(sendErr.Error(), 300)
			_ = d.store.UpdateChannelDeliveryStatus(ctx, ch.ID, store.DeliveryStatusFailed, errMsg, sentAt)
			metaBytes, _ := json.Marshal(map[string]any{
				"channel_id":   ch.ID,
				"channel_name": ch.Name,
				"channel_type": ch.Type,
				"event":        eventKind,
				"error":        errMsg,
			})
			_, _ = d.store.AddIncidentEvent(ctx, store.IncidentEvent{
				IncidentID: inc.ID,
				Type:       store.IncidentEventNotifyFailed,
				Actor:      "system",
				Message:    fmt.Sprintf("Failed to send %s notification via %s (%s): %s", eventKind, ch.Name, ch.Type, errMsg),
				MetaJSON:   string(metaBytes),
				TS:         sentAt,
			})
			d.logger.Warn("notification delivery failed",
				"incident_id", inc.ID,
				"channel_id", ch.ID,
				"channel_type", ch.Type,
				"event", eventKind,
				"err", errMsg,
			)
			continue
		}

		notifiedAny = true
		_ = d.store.UpdateChannelDeliveryStatus(ctx, ch.ID, store.DeliveryStatusOK, "", sentAt)
		metaBytes, _ := json.Marshal(map[string]any{
			"channel_id":   ch.ID,
			"channel_name": ch.Name,
			"channel_type": ch.Type,
			"event":        eventKind,
		})
		_, _ = d.store.AddIncidentEvent(ctx, store.IncidentEvent{
			IncidentID: inc.ID,
			Type:       store.IncidentEventNotified,
			Actor:      "system",
			Message:    fmt.Sprintf("Sent %s notification via %s (%s)", eventKind, ch.Name, ch.Type),
			MetaJSON:   string(metaBytes),
			TS:         sentAt,
		})
	}

	if notifiedAny && (eventKind == NotifyEventTriggered || eventKind == NotifyEventResolved) {
		if err := d.store.MarkIncidentNotified(ctx, inc.ID, d.nowFn().Unix()); err != nil {
			d.logger.Warn("mark incident notified failed", "incident_id", inc.ID, "err", err)
		}
	}
	return notifiedAny
}

// SendTest sends a realistic test alert through a notification channel and updates its delivery audit if persisted.
func (d *Dispatcher) SendTest(ctx context.Context, ch store.NotificationChannel) error {
	nowUnix := d.nowFn().Unix()
	lang := d.NotifyLang()
	ruleName := "PulseGrid Test Rule"
	title := "PulseGrid Test Notification"
	summary := "This is a test notification verifying channel connectivity and formatting."
	if lang == LangZhCN {
		ruleName = "PulseGrid 测试规则"
		title = "PulseGrid 测试通知"
		summary = fmt.Sprintf("这是一条来自 PulseGrid 告警渠道「%s」的测试消息，收到即表示通知链路配置正常。", ch.Name)
	}
	inc := store.Incident{
		ID:           "inc-test-0000",
		RuleName:     ruleName,
		EntityType:   store.EntityTypeHost,
		EntityID:     "test-host",
		EntityName:   "pulsegrid-test-node",
		Severity:     store.SeverityWarning,
		Status:       store.IncidentStatusOpen,
		Title:        title,
		Summary:      summary,
		SnapshotJSON: `{"cpu_pct":42.5,"mem_pct":61.2,"disk_pct":55.0}`,
		TriggeredAt:  nowUnix,
	}
	payload := d.buildPayload(NotifyEventTest, inc, nowUnix)
	err := d.SendToChannel(ctx, ch, payload)

	if d.store != nil && strings.TrimSpace(ch.ID) != "" {
		sentAt := d.nowFn().Unix()
		if err != nil {
			_ = d.store.UpdateChannelDeliveryStatus(ctx, ch.ID, store.DeliveryStatusFailed, truncateErr(err.Error(), 300), sentAt)
		} else {
			_ = d.store.UpdateChannelDeliveryStatus(ctx, ch.ID, store.DeliveryStatusOK, "", sentAt)
		}
	}
	return err
}

// FilterChannelsForIncident selects enabled channels eligible for the rule, severity, and event kind.
func FilterChannelsForIncident(channels []store.NotificationChannel, eventKind, severity string, ruleChannelIDs []string) []store.NotificationChannel {
	var allowed map[string]struct{}
	if len(ruleChannelIDs) > 0 {
		allowed = make(map[string]struct{}, len(ruleChannelIDs))
		for _, id := range ruleChannelIDs {
			allowed[id] = struct{}{}
		}
	}

	incRank := SeverityRank(severity)
	out := make([]store.NotificationChannel, 0, len(channels))
	for _, ch := range channels {
		if !ch.Enabled {
			continue
		}
		if allowed != nil {
			if _, ok := allowed[ch.ID]; !ok {
				continue
			}
		}
		if eventKind == NotifyEventResolved && !ch.NotifyOnResolve {
			continue
		}
		if incRank < SeverityRank(ch.MinSeverity) {
			continue
		}
		out = append(out, ch)
	}
	return out
}

func (d *Dispatcher) buildPayload(eventKind string, inc store.Incident, nowUnix int64) NotificationPayload {
	lang := d.NotifyLang()
	mttrSec := inc.ComputeMTTR()
	var mttrHuman string
	if eventKind == NotifyEventResolved {
		mttrHuman = FormatDurationLang(mttrSec, lang)
	}
	return NotificationPayload{
		Event:      eventKind,
		Lang:       lang,
		Incident:   inc,
		DetailURL:  IncidentDetailURL(d.publicURL, inc.ID),
		MTTRSec:    mttrSec,
		MTTRHuman:  mttrHuman,
		SentAt:     nowUnix,
		SnapshotKV: extractSnapshotItemsLang(inc.SnapshotJSON, lang),
	}
}

// SendToChannel sends a NotificationPayload to a single channel using P2 ProxyDialer with retry.
func (d *Dispatcher) SendToChannel(ctx context.Context, ch store.NotificationChannel, payload NotificationPayload) error {
	effectiveProxy := d.EffectiveProxyURL(ch)
	if err := ValidateChannelConfig(ch.Type, ch.Config, effectiveProxy); err != nil {
		return errors.New(sanitizeDeliveryError(err.Error(), ch, effectiveProxy))
	}

	baseDialer := &net.Dialer{Timeout: d.requestTimeout}
	dialCtx, err := monitor.NewProxyDialer(effectiveProxy, baseDialer)
	if err != nil {
		return errors.New(sanitizeDeliveryError(fmt.Sprintf("build proxy dialer: %v", err), ch, effectiveProxy))
	}

	transport := &http.Transport{
		DialContext:         dialCtx,
		TLSHandshakeTimeout: d.requestTimeout,
		DisableKeepAlives:   true,
		Proxy:               nil,
	}
	defer transport.CloseIdleConnections()

	client := &http.Client{
		Transport: transport,
		Timeout:   d.requestTimeout,
	}

	var lastErr error
	for attempt := 0; attempt <= d.maxRetries; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(d.retryDelay):
			}
		}
		retryable, err := d.sendOnce(ctx, client, ch, payload)
		if err == nil {
			return nil
		}
		lastErr = err
		if !retryable || attempt == d.maxRetries {
			break
		}
	}
	if lastErr != nil {
		return errors.New(sanitizeDeliveryError(lastErr.Error(), ch, effectiveProxy))
	}
	return nil
}

// sanitizeDeliveryError redacts raw secrets, tokens, webhook URLs, sensitive headers, and proxy credentials
// from validation/network/HTTP error strings before persisting them in delivery audit logs or incident timelines.
func sanitizeDeliveryError(msg string, ch store.NotificationChannel, effectiveProxy string) string {
	out := msg
	redact := func(secret, replacement string) {
		s := strings.TrimSpace(secret)
		if s == "" {
			return
		}
		out = strings.ReplaceAll(out, s, replacement)
		if esc := url.QueryEscape(s); esc != s {
			out = strings.ReplaceAll(out, esc, replacement)
		}
	}

	redactURLSecrets := func(rawURL string, maskFull func(string) string) {
		trimmed := strings.TrimSpace(rawURL)
		if trimmed == "" {
			return
		}
		redact(trimmed, maskFull(trimmed))
		if u, err := url.Parse(trimmed); err == nil {
			if u.User != nil {
				if pass, ok := u.User.Password(); ok && pass != "" {
					redact(pass, "***")
				}
			}
			for _, vals := range u.Query() {
				for _, v := range vals {
					if len(v) >= 4 {
						redact(v, "***")
					}
				}
			}
			if trimmedPath := strings.Trim(u.Path, "/"); trimmedPath != "" {
				segs := strings.Split(trimmedPath, "/")
				if last := segs[len(segs)-1]; len(last) >= 6 {
					redact(last, "***")
				}
			}
		} else {
			// Malformed URL fallback (e.g. space in hostname): still scrub user:pass@ credentials.
			if idx := strings.Index(trimmed, "://"); idx >= 0 {
				rest := trimmed[idx+3:]
				if at := strings.Index(rest, "@"); at > 0 {
					userInfo := rest[:at]
					redact(userInfo, "***")
					if colon := strings.Index(userInfo, ":"); colon >= 0 && colon+1 < len(userInfo) {
						redact(userInfo[colon+1:], "***")
					}
				}
			}
		}
	}

	if ch.Config.BotToken != "" {
		redact(ch.Config.BotToken, "***")
	}
	if ch.Config.Secret != "" {
		redact(ch.Config.Secret, "***")
	}
	if ch.Config.URL != "" {
		redactURLSecrets(ch.Config.URL, store.MaskSecretURL)
	}
	if ch.Config.WebhookURL != "" {
		redactURLSecrets(ch.Config.WebhookURL, store.MaskSecretURL)
	}
	for k, v := range ch.Config.Headers {
		val := strings.TrimSpace(v)
		if val == "" {
			continue
		}
		lk := strings.ToLower(strings.TrimSpace(k))
		sensitiveKey := strings.Contains(lk, "auth") ||
			strings.Contains(lk, "token") ||
			strings.Contains(lk, "secret") ||
			strings.Contains(lk, "key") ||
			strings.Contains(lk, "cookie") ||
			strings.Contains(lk, "pass")
		if len(val) >= 8 || (sensitiveKey && len(val) >= 4) {
			redact(val, "***")
			if fields := strings.Fields(val); len(fields) >= 2 && len(fields[len(fields)-1]) >= 4 {
				redact(fields[len(fields)-1], "***")
			}
		}
	}
	if effectiveProxy != "" {
		redactURLSecrets(effectiveProxy, func(raw string) string {
			maskedProxy, _, _ := store.MaskProxyURL(raw)
			if maskedProxy == "" {
				return "***"
			}
			return maskedProxy
		})
	}
	// Strip all dynamically appended signed DingTalk query params (e.g. sign=...).
	searchFrom := 0
	for searchFrom < len(out) {
		rel := strings.Index(out[searchFrom:], "sign=")
		if rel < 0 {
			break
		}
		idx := searchFrom + rel
		end := idx + 5
		for end < len(out) && out[end] != '&' && out[end] != '"' && out[end] != ' ' {
			end++
		}
		out = out[:idx+5] + "***" + out[end:]
		searchFrom = idx + 8
	}
	return out
}

func (d *Dispatcher) sendOnce(ctx context.Context, client *http.Client, ch store.NotificationChannel, payload NotificationPayload) (retryable bool, err error) {
	switch ch.Type {
	case store.ChannelTypeWebhook:
		return d.sendWebhook(ctx, client, ch.Config, payload)
	case store.ChannelTypeTelegram:
		return d.sendTelegram(ctx, client, ch.Config, payload)
	case store.ChannelTypeDingTalk:
		return d.sendDingTalk(ctx, client, ch.Config, payload)
	case store.ChannelTypeWeCom:
		return d.sendWeCom(ctx, client, ch.Config, payload)
	case store.ChannelTypeFeishu:
		return d.sendFeishu(ctx, client, ch.Config, payload)
	default:
		return false, fmt.Errorf("unsupported channel type %q", ch.Type)
	}
}

func (d *Dispatcher) sendWebhook(ctx context.Context, client *http.Client, cfg store.ChannelConfig, p NotificationPayload) (bool, error) {
	bodyMap := map[string]any{
		"event":        p.Event,
		"incident_id":  p.Incident.ID,
		"title":        p.Incident.Title,
		"summary":      p.Incident.Summary,
		"severity":     p.Incident.Severity,
		"status":       p.Incident.Status,
		"rule_id":      p.Incident.RuleID,
		"rule_name":    p.Incident.RuleName,
		"entity_type":  p.Incident.EntityType,
		"entity_id":    p.Incident.EntityID,
		"entity_name":  p.Incident.EntityName,
		"triggered_at": p.Incident.TriggeredAt,
		"sent_at":      p.SentAt,
	}
	if p.Event == NotifyEventResolved {
		bodyMap["resolved_at"] = p.Incident.ResolvedAt
		bodyMap["resolve_reason"] = p.Incident.ResolveReason
		bodyMap["mttr_sec"] = p.MTTRSec
		bodyMap["mttr_human"] = p.MTTRHuman
	}
	if p.DetailURL != "" {
		bodyMap["detail_url"] = p.DetailURL
	}
	if snap := strings.TrimSpace(p.Incident.SnapshotJSON); snap != "" && snap != "{}" && json.Valid([]byte(snap)) {
		bodyMap["snapshot"] = json.RawMessage(snap)
	}

	rawBody, err := json.Marshal(bodyMap)
	if err != nil {
		return false, err
	}

	headers := map[string]string{
		"Content-Type": "application/json",
		"User-Agent":   "PulseGrid-Alert/1.0",
	}
	for k, v := range cfg.Headers {
		key := strings.TrimSpace(k)
		if key == "" {
			continue
		}
		if cfg.Secret != "" && strings.EqualFold(key, "X-PulseGrid-Signature") {
			continue
		}
		headers[key] = v
	}
	if cfg.Secret != "" {
		mac := hmac.New(sha256.New, []byte(cfg.Secret))
		mac.Write(rawBody)
		headers["X-PulseGrid-Signature"] = "sha256=" + hex.EncodeToString(mac.Sum(nil))
	}

	status, respBody, retryable, err := doJSONPost(ctx, client, cfg.URL, rawBody, headers)
	if err != nil {
		return retryable, err
	}
	if status < 200 || status >= 300 {
		return isRetryableStatus(status), fmt.Errorf("webhook returned HTTP %d: %s", status, truncateErr(string(respBody), 200))
	}
	return false, nil
}

func (d *Dispatcher) sendTelegram(ctx context.Context, client *http.Client, cfg store.ChannelConfig, p NotificationPayload) (bool, error) {
	base := strings.TrimRight(strings.TrimSpace(cfg.APIBaseURL), "/")
	if base == "" {
		base = "https://api.telegram.org"
	}
	endpoint := fmt.Sprintf("%s/bot%s/sendMessage", base, cfg.BotToken)

	bodyMap := map[string]any{
		"chat_id":                  cfg.ChatID,
		"text":                     buildTelegramMarkdown(p),
		"parse_mode":               "Markdown",
		"disable_web_page_preview": true,
	}
	rawBody, err := json.Marshal(bodyMap)
	if err != nil {
		return false, err
	}

	status, respBody, retryable, err := doJSONPost(ctx, client, endpoint, rawBody, nil)
	if err != nil {
		return retryable, err
	}
	if status < 200 || status >= 300 {
		return isRetryableStatus(status), fmt.Errorf("telegram returned HTTP %d: %s", status, truncateErr(string(respBody), 200))
	}
	var tgResp struct {
		OK          bool   `json:"ok"`
		Description string `json:"description"`
	}
	if len(respBody) > 0 && json.Unmarshal(respBody, &tgResp) == nil && !tgResp.OK {
		return false, fmt.Errorf("telegram API error: %s", tgResp.Description)
	}
	return false, nil
}

func (d *Dispatcher) sendDingTalk(ctx context.Context, client *http.Client, cfg store.ChannelConfig, p NotificationPayload) (bool, error) {
	endpoint := cfg.WebhookURL
	if cfg.Secret != "" {
		signedURL, err := signDingTalkURL(endpoint, cfg.Secret, d.nowFn().UnixMilli())
		if err != nil {
			return false, err
		}
		endpoint = signedURL
	}

	title := fmt.Sprintf("%s %s", eventBadgeLang(p.Event, p.Incident.Severity, p.Lang), p.Incident.Title)
	bodyMap := map[string]any{
		"msgtype": "markdown",
		"markdown": map[string]string{
			"title": title,
			"text":  buildMarkdownBody(p),
		},
	}
	rawBody, err := json.Marshal(bodyMap)
	if err != nil {
		return false, err
	}

	status, respBody, retryable, err := doJSONPost(ctx, client, endpoint, rawBody, nil)
	if err != nil {
		return retryable, err
	}
	if status < 200 || status >= 300 {
		return isRetryableStatus(status), fmt.Errorf("dingtalk returned HTTP %d: %s", status, truncateErr(string(respBody), 200))
	}
	var dtResp struct {
		ErrCode int    `json:"errcode"`
		ErrMsg  string `json:"errmsg"`
	}
	if len(respBody) > 0 && json.Unmarshal(respBody, &dtResp) == nil && dtResp.ErrCode != 0 {
		return false, fmt.Errorf("dingtalk API error %d: %s", dtResp.ErrCode, dtResp.ErrMsg)
	}
	return false, nil
}

func signDingTalkURL(rawURL, secret string, tsMs int64) (string, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", err
	}
	stringToSign := fmt.Sprintf("%d\n%s", tsMs, secret)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(stringToSign))
	sign := base64.StdEncoding.EncodeToString(mac.Sum(nil))

	q := u.Query()
	q.Set("timestamp", strconv.FormatInt(tsMs, 10))
	q.Set("sign", sign)
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func (d *Dispatcher) sendWeCom(ctx context.Context, client *http.Client, cfg store.ChannelConfig, p NotificationPayload) (bool, error) {
	bodyMap := map[string]any{
		"msgtype": "markdown",
		"markdown": map[string]string{
			"content": buildMarkdownBody(p),
		},
	}
	rawBody, err := json.Marshal(bodyMap)
	if err != nil {
		return false, err
	}

	status, respBody, retryable, err := doJSONPost(ctx, client, cfg.WebhookURL, rawBody, nil)
	if err != nil {
		return retryable, err
	}
	if status < 200 || status >= 300 {
		return isRetryableStatus(status), fmt.Errorf("wecom returned HTTP %d: %s", status, truncateErr(string(respBody), 200))
	}
	var wcResp struct {
		ErrCode int    `json:"errcode"`
		ErrMsg  string `json:"errmsg"`
	}
	if len(respBody) > 0 && json.Unmarshal(respBody, &wcResp) == nil && wcResp.ErrCode != 0 {
		return false, fmt.Errorf("wecom API error %d: %s", wcResp.ErrCode, wcResp.ErrMsg)
	}
	return false, nil
}

func (d *Dispatcher) sendFeishu(ctx context.Context, client *http.Client, cfg store.ChannelConfig, p NotificationPayload) (bool, error) {
	template := "orange"
	switch p.Event {
	case NotifyEventResolved, NotifyEventTest:
		template = "green"
	default:
		if strings.EqualFold(p.Incident.Severity, store.SeverityCritical) {
			template = "red"
		}
	}

	lang := NormalizeNotifyLang(p.Lang, LangEnUS)
	lbl := labelsForLang(lang)

	var mdLines []string
	if p.Incident.Summary != "" {
		mdLines = append(mdLines, fmt.Sprintf("**%s:** %s", lbl.summary, p.Incident.Summary))
	}
	if p.Incident.EntityName != "" || p.Incident.EntityID != "" {
		name := p.Incident.EntityName
		if name == "" {
			name = p.Incident.EntityID
		}
		mdLines = append(mdLines, fmt.Sprintf("**%s:** %s (%s)", lbl.entity, name, entityTypeLabel(p.Incident.EntityType, lang)))
	}
	if p.Incident.RuleName != "" {
		mdLines = append(mdLines, fmt.Sprintf("**%s:** %s", lbl.rule, p.Incident.RuleName))
	}
	mdLines = append(mdLines, fmt.Sprintf("**%s:** %s", lbl.severity, severityLabel(p.Incident.Severity, lang)))
	if p.Event == NotifyEventResolved && p.MTTRHuman != "" {
		mdLines = append(mdLines, fmt.Sprintf("**%s:** %s", lbl.mttr, p.MTTRHuman))
	}
	for _, item := range p.SnapshotKV {
		mdLines = append(mdLines, fmt.Sprintf("**%s:** %s", item.Label, item.Value))
	}

	elements := []any{
		map[string]any{
			"tag": "div",
			"text": map[string]string{
				"tag":     "lark_md",
				"content": strings.Join(mdLines, "\n"),
			},
		},
	}
	// Gracefully include detail button ONLY when PG_PUBLIC_URL is configured.
	if p.DetailURL != "" {
		elements = append(elements, map[string]any{
			"tag": "action",
			"actions": []any{
				map[string]any{
					"tag":  "button",
					"type": "primary",
					"text": map[string]string{
						"tag":     "plain_text",
						"content": lbl.viewDetails,
					},
					"url": p.DetailURL,
				},
			},
		})
	}

	bodyMap := map[string]any{
		"msg_type": "interactive",
		"card": map[string]any{
			"header": map[string]any{
				"template": template,
				"title": map[string]string{
					"tag":     "plain_text",
					"content": fmt.Sprintf("%s %s", eventBadgeLang(p.Event, p.Incident.Severity, lang), p.Incident.Title),
				},
			},
			"elements": elements,
		},
	}
	if cfg.Secret != "" {
		tsSec := d.nowFn().Unix()
		bodyMap["timestamp"] = strconv.FormatInt(tsSec, 10)
		bodyMap["sign"] = signFeishu(tsSec, cfg.Secret)
	}

	rawBody, err := json.Marshal(bodyMap)
	if err != nil {
		return false, err
	}

	status, respBody, retryable, err := doJSONPost(ctx, client, cfg.WebhookURL, rawBody, nil)
	if err != nil {
		return retryable, err
	}
	if status < 200 || status >= 300 {
		return isRetryableStatus(status), fmt.Errorf("feishu returned HTTP %d: %s", status, truncateErr(string(respBody), 200))
	}
	var fsResp struct {
		Code       int    `json:"code"`
		Msg        string `json:"msg"`
		StatusCode int    `json:"StatusCode"`
		StatusMsg  string `json:"StatusMessage"`
	}
	if len(respBody) > 0 && json.Unmarshal(respBody, &fsResp) == nil {
		if fsResp.Code != 0 {
			return false, fmt.Errorf("feishu API error %d: %s", fsResp.Code, fsResp.Msg)
		}
		if fsResp.StatusCode != 0 {
			return false, fmt.Errorf("feishu API error %d: %s", fsResp.StatusCode, fsResp.StatusMsg)
		}
	}
	return false, nil
}

func signFeishu(tsSec int64, secret string) string {
	stringToSign := fmt.Sprintf("%d\n%s", tsSec, secret)
	mac := hmac.New(sha256.New, []byte(stringToSign))
	mac.Write(nil)
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

func doJSONPost(ctx context.Context, client *http.Client, targetURL string, body []byte, headers map[string]string) (int, []byte, bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(body))
	if err != nil {
		return 0, nil, false, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "PulseGrid-Alert/1.0")
	for k, v := range headers {
		req.Header.Set(k, v)
	}

	resp, err := client.Do(req)
	if err != nil {
		// Retry network/transport errors unless caller context was already canceled.
		return 0, nil, ctx.Err() == nil, err
	}
	defer resp.Body.Close()

	respBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	return resp.StatusCode, respBytes, false, nil
}

func isRetryableStatus(code int) bool {
	return code == http.StatusTooManyRequests || code >= 500
}

func truncateErr(s string, maxLen int) string {
	s = strings.TrimSpace(s)
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}
