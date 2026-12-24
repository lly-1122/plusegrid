package alert

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/pulsegrid/pulsegrid/internal/auth"
	"github.com/pulsegrid/pulsegrid/internal/config"
	"github.com/pulsegrid/pulsegrid/internal/security"
	"github.com/pulsegrid/pulsegrid/internal/store"
)

// Handler serves authenticated /api/v1/incidents, /alert-rules, /alert-channels, and /silences endpoints.
type Handler struct {
	store  *store.Store
	engine *Engine
	cfg    config.Config
	logger *slog.Logger
}

// NewHandler constructs the Phase 4 Incidents & Alerting HTTP API handler.
func NewHandler(st *store.Store, engine *Engine, cfg config.Config, logger *slog.Logger) *Handler {
	if logger == nil {
		logger = slog.Default()
	}
	return &Handler{
		store:  st,
		engine: engine,
		cfg:    cfg,
		logger: logger,
	}
}

// ---- Incidents ----

// HandleIncidentSummary serves GET /api/v1/incidents/summary.
func (h *Handler) HandleIncidentSummary(w http.ResponseWriter, r *http.Request) {
	sum, err := h.store.GetIncidentSummary(r.Context())
	if err != nil {
		h.logger.Error("load incident summary failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to load incident summary"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"summary": sum})
}

// HandleListIncidents serves GET /api/v1/incidents.
func (h *Handler) HandleListIncidents(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := r.URL.Query()
	filter := store.IncidentFilter{
		Status:     strings.TrimSpace(q.Get("status")),
		Severity:   strings.TrimSpace(q.Get("severity")),
		EntityType: strings.TrimSpace(q.Get("entity_type")),
		EntityID:   strings.TrimSpace(q.Get("entity_id")),
		RuleID:     strings.TrimSpace(q.Get("rule_id")),
	}
	if rawLimit := strings.TrimSpace(q.Get("limit")); rawLimit != "" {
		if n, err := strconv.Atoi(rawLimit); err == nil && n > 0 {
			filter.Limit = n
		}
	}
	if rawOffset := strings.TrimSpace(q.Get("offset")); rawOffset != "" {
		if n, err := strconv.Atoi(rawOffset); err == nil && n >= 0 {
			filter.Offset = n
		}
	}

	sum, err := h.store.GetIncidentSummary(ctx)
	if err != nil {
		h.logger.Error("load incident summary failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to load incident summary"})
		return
	}
	list, err := h.store.ListIncidents(ctx, filter)
	if err != nil {
		h.logger.Error("list incidents failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to list incidents"})
		return
	}
	if list == nil {
		list = []store.Incident{}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"summary":   sum,
		"incidents": list,
	})
}

// HandleGetIncident serves GET /api/v1/incidents/{id}.
func (h *Handler) HandleGetIncident(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := r.PathValue("id")
	inc, err := h.store.GetIncidentByID(ctx, id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "incident not found"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "database error"})
		return
	}
	events, err := h.store.ListIncidentEvents(ctx, id)
	if err != nil {
		h.logger.Error("list incident events failed", "incident_id", id, "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to load incident timeline"})
		return
	}
	if events == nil {
		events = []store.IncidentEvent{}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"incident": inc,
		"events":   events,
	})
}

// HandleAckIncident serves POST /api/v1/incidents/{id}/ack.
func (h *Handler) HandleAckIncident(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		Comment string `json:"comment"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&req)
	}
	actor := currentActor(r)

	inc, changed, err := h.engine.Acknowledge(r.Context(), id, actor, strings.TrimSpace(req.Comment))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "incident not found"})
			return
		}
		h.logger.Error("acknowledge incident failed", "incident_id", id, "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to acknowledge incident"})
		return
	}
	events, _ := h.store.ListIncidentEvents(r.Context(), id)
	writeJSON(w, http.StatusOK, map[string]any{
		"incident": inc,
		"changed":  changed,
		"events":   events,
	})
}

// HandleResolveIncident serves POST /api/v1/incidents/{id}/resolve.
// Always routes through alert.Engine.ManualResolve so manualSuppressed[dedupKey] arms properly.
func (h *Handler) HandleResolveIncident(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		Message string `json:"message"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&req)
	}
	actor := currentActor(r)

	inc, err := h.engine.ManualResolve(r.Context(), id, actor, strings.TrimSpace(req.Message))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "incident not found"})
			return
		}
		h.logger.Error("manual resolve incident failed", "incident_id", id, "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to resolve incident"})
		return
	}
	events, _ := h.store.ListIncidentEvents(r.Context(), id)
	writeJSON(w, http.StatusOK, map[string]any{
		"incident": inc,
		"events":   events,
	})
}

// HandleAddIncidentComment serves POST /api/v1/incidents/{id}/comments.
func (h *Handler) HandleAddIncidentComment(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := r.PathValue("id")
	if _, err := h.store.GetIncidentByID(ctx, id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "incident not found"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "database error"})
		return
	}

	var req struct {
		Message string `json:"message"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid request body"})
		return
	}
	msg := strings.TrimSpace(req.Message)
	if msg == "" || len(msg) > 2000 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "message must be between 1 and 2000 characters"})
		return
	}

	ev, err := h.store.AddIncidentEvent(ctx, store.IncidentEvent{
		IncidentID: id,
		Type:       store.IncidentEventComment,
		Actor:      currentActor(r),
		Message:    msg,
		TS:         time.Now().Unix(),
	})
	if err != nil {
		h.logger.Error("add incident comment failed", "incident_id", id, "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to add comment"})
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"event": ev})
}

// ---- Alert Rules ----

// HandleListRules serves GET /api/v1/alert-rules.
func (h *Handler) HandleListRules(w http.ResponseWriter, r *http.Request) {
	rules, err := h.store.ListAlertRules(r.Context())
	if err != nil {
		h.logger.Error("list alert rules failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to list alert rules"})
		return
	}
	if rules == nil {
		rules = []store.AlertRule{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"rules": rules})
}

type createRuleRequest struct {
	Name        string               `json:"name"`
	Enabled     *bool                `json:"enabled"`
	RuleType    string               `json:"rule_type"`
	Scope       store.AlertRuleScope `json:"scope"`
	Severity    string               `json:"severity"`
	Threshold   float64              `json:"threshold"`
	DurationSec int                  `json:"duration_sec"`
	ChannelIDs  []string             `json:"channel_ids"`
}

// HandleCreateRule serves POST /api/v1/alert-rules.
func (h *Handler) HandleCreateRule(w http.ResponseWriter, r *http.Request) {
	var req createRuleRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32*1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid request body"})
		return
	}

	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	ruleType := strings.ToLower(strings.TrimSpace(req.RuleType))
	entityType, err := entityTypeForRuleType(ruleType)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	sev := strings.ToLower(strings.TrimSpace(req.Severity))
	if sev == "" {
		sev = store.SeverityWarning
	}

	rule := store.AlertRule{
		Name:        strings.TrimSpace(req.Name),
		Enabled:     enabled,
		Builtin:     false,
		RuleType:    ruleType,
		EntityType:  entityType,
		Scope:       cleanRuleScope(req.Scope),
		Severity:    sev,
		Threshold:   req.Threshold,
		DurationSec: req.DurationSec,
		ChannelIDs:  cleanStringSlice(req.ChannelIDs, 64),
	}
	if err := validateAlertRule(rule); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}

	id, err := security.GenerateRandomID(8)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to generate rule id"})
		return
	}
	rule.ID = "rule-" + id

	created, err := h.store.CreateAlertRule(r.Context(), rule)
	if err != nil {
		h.logger.Error("create alert rule failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to create alert rule"})
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"rule": created})
}

type updateRuleRequest struct {
	Name        *string               `json:"name"`
	Enabled     *bool                 `json:"enabled"`
	Scope       *store.AlertRuleScope `json:"scope"`
	Severity    *string               `json:"severity"`
	Threshold   *float64              `json:"threshold"`
	DurationSec *int                  `json:"duration_sec"`
	ChannelIDs  *[]string             `json:"channel_ids"`
}

// HandleUpdateRule serves PATCH /api/v1/alert-rules/{id}.
func (h *Handler) HandleUpdateRule(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := r.PathValue("id")
	cur, err := h.store.GetAlertRuleByID(ctx, id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "alert rule not found"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "database error"})
		return
	}

	var req updateRuleRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32*1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid request body"})
		return
	}

	merged := cur
	var upd store.AlertRuleUpdate
	if req.Name != nil {
		v := strings.TrimSpace(*req.Name)
		upd.Name = &v
		merged.Name = v
	}
	if req.Enabled != nil {
		upd.Enabled = req.Enabled
		merged.Enabled = *req.Enabled
	}
	if req.Scope != nil {
		cleaned := cleanRuleScope(*req.Scope)
		upd.Scope = &cleaned
		merged.Scope = cleaned
	}
	if req.Severity != nil {
		v := strings.ToLower(strings.TrimSpace(*req.Severity))
		upd.Severity = &v
		merged.Severity = v
	}
	if req.Threshold != nil {
		upd.Threshold = req.Threshold
		merged.Threshold = *req.Threshold
	}
	if req.DurationSec != nil {
		upd.DurationSec = req.DurationSec
		merged.DurationSec = *req.DurationSec
	}
	if req.ChannelIDs != nil {
		cleaned := cleanStringSlice(*req.ChannelIDs, 64)
		upd.ChannelIDs = cleaned
		upd.HasChannelIDs = true
		merged.ChannelIDs = cleaned
	}

	if err := validateAlertRule(merged); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}

	updated, err := h.store.UpdateAlertRule(ctx, id, upd)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "alert rule not found"})
			return
		}
		h.logger.Error("update alert rule failed", "rule_id", id, "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to update alert rule"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"rule": updated})
}

// HandleDeleteRule serves DELETE /api/v1/alert-rules/{id}.
func (h *Handler) HandleDeleteRule(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := h.store.DeleteAlertRule(r.Context(), id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "alert rule not found"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to delete alert rule"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ---- Notification Channels ----

// HandleListChannels serves GET /api/v1/alert-channels.
func (h *Handler) HandleListChannels(w http.ResponseWriter, r *http.Request) {
	channels, err := h.store.ListNotificationChannels(r.Context())
	if err != nil {
		h.logger.Error("list notification channels failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to list notification channels"})
		return
	}
	if channels == nil {
		channels = []store.NotificationChannel{}
	}
	defDisplay, _, _ := store.MaskProxyURL(h.cfg.DefaultProxyURL)
	writeJSON(w, http.StatusOK, map[string]any{
		"default_proxy_configured": strings.TrimSpace(h.cfg.DefaultProxyURL) != "",
		"default_proxy_display":    defDisplay,
		"channels":                 channels,
	})
}

type createChannelRequest struct {
	Name            string              `json:"name"`
	Type            string              `json:"type"`
	Enabled         *bool               `json:"enabled"`
	NotifyOnResolve *bool               `json:"notify_on_resolve"`
	MinSeverity     string              `json:"min_severity"`
	Config          store.ChannelConfig `json:"config"`
	ProxyURL        string              `json:"proxy_url"`
	UseDefaultProxy bool                `json:"use_default_proxy"`
}

// HandleCreateChannel serves POST /api/v1/alert-channels.
func (h *Handler) HandleCreateChannel(w http.ResponseWriter, r *http.Request) {
	var req createChannelRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32*1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid request body"})
		return
	}

	name := strings.TrimSpace(req.Name)
	if name == "" || len(name) > 80 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "name must be between 1 and 80 characters"})
		return
	}
	chType := strings.ToLower(strings.TrimSpace(req.Type))
	minSev := strings.ToLower(strings.TrimSpace(req.MinSeverity))
	if minSev == "" {
		minSev = store.SeverityWarning
	}
	if minSev != store.SeverityWarning && minSev != store.SeverityCritical {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "min_severity must be warning or critical"})
		return
	}

	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	notifyResolve := true
	if req.NotifyOnResolve != nil {
		notifyResolve = *req.NotifyOnResolve
	}
	proxyURL := strings.TrimSpace(req.ProxyURL)

	if err := ValidateChannelConfig(chType, req.Config, proxyURL); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}

	id, err := security.GenerateRandomID(8)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to generate channel id"})
		return
	}

	created, err := h.store.CreateNotificationChannel(r.Context(), store.NotificationChannel{
		ID:              "ch-" + id,
		Name:            name,
		Type:            chType,
		Enabled:         enabled,
		NotifyOnResolve: notifyResolve,
		MinSeverity:     minSev,
		Config:          req.Config,
		ProxyURL:        proxyURL,
		UseDefaultProxy: req.UseDefaultProxy,
	})
	if err != nil {
		h.logger.Error("create notification channel failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to create notification channel"})
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"channel": created})
}

type channelConfigPatchJSON struct {
	URL        *string            `json:"url"`
	Secret     *string            `json:"secret"`
	Headers    *map[string]string `json:"headers"`
	BotToken   *string            `json:"bot_token"`
	ChatID     *string            `json:"chat_id"`
	APIBaseURL *string            `json:"api_base_url"`
	WebhookURL *string            `json:"webhook_url"`
}

type updateChannelRequest struct {
	Name            *string                 `json:"name"`
	Enabled         *bool                   `json:"enabled"`
	NotifyOnResolve *bool                   `json:"notify_on_resolve"`
	MinSeverity     *string                 `json:"min_severity"`
	Config          *channelConfigPatchJSON `json:"config"`
	ProxyURL        *string                 `json:"proxy_url"` // nil = unchanged, "" = clear, masked echo ignored
	UseDefaultProxy *bool                   `json:"use_default_proxy"`
}

// HandleUpdateChannel serves PATCH /api/v1/alert-channels/{id}.
// Preserves stored secrets and proxy credentials whenever fields are omitted or echoed masked.
func (h *Handler) HandleUpdateChannel(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := r.PathValue("id")
	cur, err := h.store.GetNotificationChannelByID(ctx, id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "notification channel not found"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "database error"})
		return
	}

	var req updateChannelRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32*1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid request body"})
		return
	}

	merged := cur
	var upd store.NotificationChannelUpdate

	if req.Name != nil {
		v := strings.TrimSpace(*req.Name)
		if v == "" || len(v) > 80 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "name must be between 1 and 80 characters"})
			return
		}
		upd.Name = &v
		merged.Name = v
	}
	if req.Enabled != nil {
		upd.Enabled = req.Enabled
		merged.Enabled = *req.Enabled
	}
	if req.NotifyOnResolve != nil {
		upd.NotifyOnResolve = req.NotifyOnResolve
		merged.NotifyOnResolve = *req.NotifyOnResolve
	}
	if req.MinSeverity != nil {
		v := strings.ToLower(strings.TrimSpace(*req.MinSeverity))
		if v != store.SeverityWarning && v != store.SeverityCritical {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "min_severity must be warning or critical"})
			return
		}
		upd.MinSeverity = &v
		merged.MinSeverity = v
	}
	if req.UseDefaultProxy != nil {
		upd.UseDefaultProxy = req.UseDefaultProxy
		merged.UseDefaultProxy = *req.UseDefaultProxy
	}
	if req.ProxyURL != nil {
		trimmed := strings.TrimSpace(*req.ProxyURL)
		if cur.HasProxyAuth && trimmed != "" && trimmed == cur.ProxyDisplay {
			// Guard against masked proxy display echo overwriting saved credentials.
		} else {
			upd.ProxyURL = &trimmed
			merged.ProxyURL = trimmed
		}
	}
	if req.Config != nil {
		var patch store.ChannelConfigPatch
		if req.Config.URL != nil {
			v := strings.TrimSpace(*req.Config.URL)
			if !(cur.MaskedConfig.HasURL && v != "" && v == cur.MaskedConfig.URLDisplay) {
				patch.URL = &v
				merged.Config.URL = v
			}
		}
		if req.Config.Secret != nil {
			v := strings.TrimSpace(*req.Config.Secret)
			if !(cur.MaskedConfig.HasSecret && v == "***") {
				patch.Secret = &v
				merged.Config.Secret = v
			}
		}
		if req.Config.Headers != nil {
			patch.Headers = *req.Config.Headers
			patch.HasHeaders = true
			merged.Config.Headers = *req.Config.Headers
		}
		if req.Config.BotToken != nil {
			v := strings.TrimSpace(*req.Config.BotToken)
			if !(cur.MaskedConfig.HasBotToken && v != "" && v == cur.MaskedConfig.BotTokenMasked) {
				patch.BotToken = &v
				merged.Config.BotToken = v
			}
		}
		if req.Config.ChatID != nil {
			v := strings.TrimSpace(*req.Config.ChatID)
			patch.ChatID = &v
			merged.Config.ChatID = v
		}
		if req.Config.APIBaseURL != nil {
			v := strings.TrimSpace(*req.Config.APIBaseURL)
			patch.APIBaseURL = &v
			merged.Config.APIBaseURL = v
		}
		if req.Config.WebhookURL != nil {
			v := strings.TrimSpace(*req.Config.WebhookURL)
			if !(cur.MaskedConfig.HasWebhookURL && v != "" && v == cur.MaskedConfig.WebhookURLDisplay) {
				patch.WebhookURL = &v
				merged.Config.WebhookURL = v
			}
		}
		upd.Config = &patch
	}

	if err := ValidateChannelConfig(merged.Type, merged.Config, merged.ProxyURL); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}

	updated, err := h.store.UpdateNotificationChannel(ctx, id, upd)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "notification channel not found"})
			return
		}
		h.logger.Error("update notification channel failed", "channel_id", id, "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to update notification channel"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"channel": updated})
}

// HandleDeleteChannel serves DELETE /api/v1/alert-channels/{id}.
func (h *Handler) HandleDeleteChannel(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := h.store.DeleteNotificationChannel(r.Context(), id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "notification channel not found"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to delete notification channel"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// HandleTestChannel serves POST /api/v1/alert-channels/{id}/test.
// Sends a synthetic test notification using the real proxy dialer without touching the incidents table.
func (h *Handler) HandleTestChannel(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := r.PathValue("id")
	ch, err := h.store.GetNotificationChannelByID(ctx, id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "notification channel not found"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "database error"})
		return
	}

	sendErr := h.engine.Dispatcher().SendTest(ctx, ch)
	refreshed, getErr := h.store.GetNotificationChannelByID(ctx, id)
	if getErr != nil {
		refreshed = ch
	}

	if sendErr != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":      false,
			"error":   sendErr.Error(),
			"channel": refreshed,
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"channel": refreshed,
	})
}

// ---- Silences ----

// HandleListSilences serves GET /api/v1/silences.
func (h *Handler) HandleListSilences(w http.ResponseWriter, r *http.Request) {
	activeOnly := strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("active")), "true") ||
		strings.TrimSpace(r.URL.Query().Get("active")) == "1"
	list, err := h.store.ListSilences(r.Context(), activeOnly, time.Now().Unix())
	if err != nil {
		h.logger.Error("list silences failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to list silences"})
		return
	}
	if list == nil {
		list = []store.Silence{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"silences": list})
}

type createSilenceRequest struct {
	Name            string `json:"name"`
	EntityType      string `json:"entity_type"`
	EntityID        string `json:"entity_id"`
	RuleID          string `json:"rule_id"`
	StartsAt        int64  `json:"starts_at"`
	EndsAt          int64  `json:"ends_at"`
	DurationMinutes int    `json:"duration_minutes"` // ergonomic shortcut for 1-click Mute 1h/4h/24h
	Comment         string `json:"comment"`
}

// HandleCreateSilence serves POST /api/v1/silences.
func (h *Handler) HandleCreateSilence(w http.ResponseWriter, r *http.Request) {
	var req createSilenceRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid request body"})
		return
	}

	now := time.Now().Unix()
	startsAt := req.StartsAt
	if startsAt <= 0 {
		startsAt = now
	}
	endsAt := req.EndsAt
	if endsAt <= 0 && req.DurationMinutes > 0 {
		if req.DurationMinutes > 60*24*30 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "duration_minutes must be <= 43200 (30 days)"})
			return
		}
		endsAt = startsAt + int64(req.DurationMinutes)*60
	}
	if endsAt <= startsAt {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "ends_at must be after starts_at (or provide duration_minutes)"})
		return
	}

	entityType := strings.ToLower(strings.TrimSpace(req.EntityType))
	switch entityType {
	case "", store.EntityTypeHost, store.EntityTypeContainer, store.EntityTypeProbe:
	default:
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid entity_type"})
		return
	}

	name := strings.TrimSpace(req.Name)
	if name == "" {
		if entityType != "" {
			name = fmt.Sprintf("Mute %s", entityType)
		} else {
			name = "Global maintenance window"
		}
	}
	if len(name) > 100 {
		name = name[:100]
	}

	id, err := security.GenerateRandomID(8)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to generate silence id"})
		return
	}

	created, err := h.store.CreateSilence(r.Context(), store.Silence{
		ID:         "sil-" + id,
		Name:       name,
		EntityType: entityType,
		EntityID:   strings.TrimSpace(req.EntityID),
		RuleID:     strings.TrimSpace(req.RuleID),
		StartsAt:   startsAt,
		EndsAt:     endsAt,
		CreatedBy:  currentActor(r),
		Comment:    strings.TrimSpace(req.Comment),
	})
	if err != nil {
		h.logger.Error("create silence failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to create silence"})
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"silence": created})
}

// HandleDeleteSilence serves DELETE /api/v1/silences/{id}.
func (h *Handler) HandleDeleteSilence(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := h.store.DeleteSilence(r.Context(), id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "silence not found"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to delete silence"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ---- Runtime Settings ----

// HandleGetSettings serves GET /api/v1/settings.
func (h *Handler) HandleGetSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"notify_lang": h.engine.Dispatcher().NotifyLang(),
	})
}

// HandleUpdateSettings serves PATCH /api/v1/settings.
func (h *Handler) HandleUpdateSettings(w http.ResponseWriter, r *http.Request) {
	var req struct {
		NotifyLang *string `json:"notify_lang"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8*1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid request body"})
		return
	}
	if req.NotifyLang != nil {
		raw := strings.TrimSpace(*req.NotifyLang)
		lower := strings.ToLower(raw)
		if lower != "zh-cn" && lower != "zh" && lower != "en-us" && lower != "en" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "notify_lang must be zh-CN or en-US"})
			return
		}
		norm := NormalizeNotifyLang(raw, LangZhCN)
		if err := h.store.SetAppSetting(r.Context(), "notify_lang", norm); err != nil {
			h.logger.Error("save notify_lang setting failed", "err", err)
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to save settings"})
			return
		}
		h.engine.Dispatcher().SetNotifyLang(norm)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"notify_lang": h.engine.Dispatcher().NotifyLang(),
	})
}

// ---- Validation & Helpers ----

func currentActor(r *http.Request) string {
	if u, ok := auth.CurrentUser(r.Context()); ok && strings.TrimSpace(u.Username) != "" {
		return u.Username
	}
	return "admin"
}

func entityTypeForRuleType(ruleType string) (string, error) {
	switch ruleType {
	case store.RuleTypeHostOffline, store.RuleTypeHostCPU, store.RuleTypeHostMem, store.RuleTypeHostDisk,
		store.RuleTypeRouterConntrack, store.RuleTypeRouterSoftIRQ, store.RuleTypeRouterGuard,
		store.RuleTypeDBDown, store.RuleTypeDBConnections, store.RuleTypeDBOGRACCluster:
		return store.EntityTypeHost, nil
	case store.RuleTypeContainerAbnormal:
		return store.EntityTypeContainer, nil
	case store.RuleTypeProbeDown, store.RuleTypeProbeSSL:
		return store.EntityTypeProbe, nil
	default:
		return "", fmt.Errorf("unsupported rule_type %q", ruleType)
	}
}

func validateAlertRule(r store.AlertRule) error {
	if r.Name == "" || len(r.Name) > 80 {
		return errors.New("name must be between 1 and 80 characters")
	}
	if _, err := entityTypeForRuleType(r.RuleType); err != nil {
		return err
	}
	if r.Severity != store.SeverityWarning && r.Severity != store.SeverityCritical {
		return errors.New("severity must be warning or critical")
	}
	if r.DurationSec < 0 || r.DurationSec > 86400 {
		return errors.New("duration_sec must be between 0 and 86400")
	}
	switch r.RuleType {
	case store.RuleTypeHostCPU, store.RuleTypeHostMem, store.RuleTypeHostDisk, store.RuleTypeRouterSoftIRQ, store.RuleTypeDBConnections:
		if r.Threshold <= 0 || r.Threshold > 100 {
			return errors.New("threshold for percentage rule must be between 1 and 100")
		}
	case store.RuleTypeRouterConntrack:
		if r.Threshold < 100 || r.Threshold > 1000000 {
			return errors.New("threshold for conntrack rule must be between 100 and 1000000")
		}
	case store.RuleTypeProbeSSL:
		if r.Threshold < 0 || r.Threshold > 365 {
			return errors.New("threshold for SSL expiry rule must be between 0 and 365 days")
		}
	}
	return nil
}

func cleanRuleScope(s store.AlertRuleScope) store.AlertRuleScope {
	return store.AlertRuleScope{
		HostIDs:        cleanStringSlice(s.HostIDs, 64),
		Tags:           cleanStringSlice(s.Tags, 32),
		MonitorIDs:     cleanStringSlice(s.MonitorIDs, 64),
		Groups:         cleanStringSlice(s.Groups, 32),
		ContainerNames: cleanStringSlice(s.ContainerNames, 64),
	}
}

func cleanStringSlice(in []string, maxLen int) []string {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, raw := range in {
		v := strings.TrimSpace(raw)
		if v == "" || len(v) > maxLen {
			continue
		}
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
		if len(out) >= 32 {
			break
		}
	}
	return out
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
