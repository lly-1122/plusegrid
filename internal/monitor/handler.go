package monitor

import (
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/pulsegrid/pulsegrid/internal/config"
	"github.com/pulsegrid/pulsegrid/internal/security"
	"github.com/pulsegrid/pulsegrid/internal/store"
)

// Handler serves authenticated /api/v1/monitors endpoints.
type Handler struct {
	store  *store.Store
	sched  *Scheduler
	cfg    config.Config
	logger *slog.Logger
}

// NewHandler constructs the monitor HTTP API handler.
func NewHandler(st *store.Store, sched *Scheduler, cfg config.Config, logger *slog.Logger) *Handler {
	if logger == nil {
		logger = slog.Default()
	}
	return &Handler{
		store:  st,
		sched:  sched,
		cfg:    cfg,
		logger: logger,
	}
}

type monitorListItem struct {
	store.Monitor
	Uptime24h    float64                  `json:"uptime_24h"`
	Checks24h    int                      `json:"checks_24h"`
	RecentChecks []store.MonitorHeartbeat `json:"recent_checks"`
}

type monitorsSummary struct {
	Total         int     `json:"total"`
	Up            int     `json:"up"`
	Degraded      int     `json:"degraded"`
	Down          int     `json:"down"`
	Paused        int     `json:"paused"`
	Pending       int     `json:"pending"`
	ExpiringCerts int     `json:"expiring_certs"`
	AvgLatencyMS  float64 `json:"avg_latency_ms"`
	Uptime24h     float64 `json:"uptime_24h"`
}

// HandleList serves GET /api/v1/monitors.
func (h *Handler) HandleList(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	list, err := h.store.ListMonitors(ctx)
	if err != nil {
		h.logger.Error("list monitors failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to list monitors"})
		return
	}

	ids := make([]string, 0, len(list))
	for _, m := range list {
		ids = append(ids, m.ID)
	}

	hbs, err := h.store.GetRecentMonitorHeartbeats(ctx, ids, 60)
	if err != nil {
		h.logger.Error("load monitor heartbeats failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to load monitor heartbeats"})
		return
	}

	since24h := time.Now().Add(-24 * time.Hour).Unix()
	uptimeMap, err := h.store.GetMonitorUptimeSinceBatch(ctx, since24h)
	if err != nil {
		h.logger.Error("load monitor 24h uptime failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to load monitor uptime"})
		return
	}

	var summary monitorsSummary
	summary.Total = len(list)
	var latSum float64
	var latCount int
	var totalChecks24h int
	var okChecks24h int

	items := make([]monitorListItem, 0, len(list))
	for _, m := range list {
		switch m.Status {
		case store.MonitorStatusUp:
			summary.Up++
		case store.MonitorStatusDegraded:
			summary.Degraded++
		case store.MonitorStatusDown:
			summary.Down++
		case store.MonitorStatusPaused:
			summary.Paused++
		default:
			summary.Pending++
		}

		if m.Enabled && m.TLSExpiryAt > 0 {
			warnDays := m.Config.EffectiveCertWarnDays()
			if m.TLSDaysLeft <= warnDays {
				summary.ExpiringCerts++
			}
		}

		if m.Enabled && m.LastCheckAt > 0 && m.Status != store.MonitorStatusDown && m.LastLatencyMS >= 0 {
			latSum += float64(m.LastLatencyMS)
			latCount++
		}

		up := uptimeMap[m.ID]
		totalChecks24h += up.Total
		okChecks24h += up.OK

		recent := hbs[m.ID]
		if recent == nil {
			recent = []store.MonitorHeartbeat{}
		}

		items = append(items, monitorListItem{
			Monitor:      m,
			Uptime24h:    up.UptimePct,
			Checks24h:    up.Total,
			RecentChecks: recent,
		})
	}

	if latCount > 0 {
		summary.AvgLatencyMS = math.Round((latSum/float64(latCount))*10) / 10
	}
	if totalChecks24h > 0 {
		summary.Uptime24h = math.Round((float64(okChecks24h)/float64(totalChecks24h))*10000) / 100
	}

	defDisplay, _, _ := store.MaskProxyURL(h.cfg.DefaultProxyURL)
	writeJSON(w, http.StatusOK, map[string]any{
		"default_proxy_configured": strings.TrimSpace(h.cfg.DefaultProxyURL) != "",
		"default_proxy_display":    defDisplay,
		"summary":                  summary,
		"monitors":                 items,
	})
}

type createMonitorRequest struct {
	Name              string              `json:"name"`
	Type              string              `json:"type"`
	Target            string              `json:"target"`
	GroupName         string              `json:"group_name"`
	Tags              []string            `json:"tags"`
	Enabled           *bool               `json:"enabled"`
	IntervalSec       int                 `json:"interval_sec"`
	TimeoutSec        int                 `json:"timeout_sec"`
	RetryCount        *int                `json:"retry_count"`
	FailureThreshold  int                 `json:"failure_threshold"`
	RecoveryThreshold int                 `json:"recovery_threshold"`
	ProxyURL          string              `json:"proxy_url"`
	UseDefaultProxy   bool                `json:"use_default_proxy"`
	Config            store.MonitorConfig `json:"config"`
}

// HandleCreate serves POST /api/v1/monitors.
func (h *Handler) HandleCreate(w http.ResponseWriter, r *http.Request) {
	var req createMonitorRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32*1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid request body"})
		return
	}

	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	intervalSec := req.IntervalSec
	if intervalSec == 0 {
		intervalSec = 60
	}
	timeoutSec := req.TimeoutSec
	if timeoutSec == 0 {
		timeoutSec = 10
	}
	retryCount := 1
	if req.RetryCount != nil {
		retryCount = *req.RetryCount
	}
	failThreshold := req.FailureThreshold
	if failThreshold == 0 {
		failThreshold = 3
	}
	recoverThreshold := req.RecoveryThreshold
	if recoverThreshold == 0 {
		recoverThreshold = 1
	}

	m := store.Monitor{
		Name:              strings.TrimSpace(req.Name),
		Type:              strings.ToLower(strings.TrimSpace(req.Type)),
		Target:            strings.TrimSpace(req.Target),
		GroupName:         strings.TrimSpace(req.GroupName),
		Tags:              cleanTags(req.Tags),
		Enabled:           enabled,
		IntervalSec:       intervalSec,
		TimeoutSec:        timeoutSec,
		RetryCount:        retryCount,
		FailureThreshold:  failThreshold,
		RecoveryThreshold: recoverThreshold,
		ProxyURL:          strings.TrimSpace(req.ProxyURL),
		UseDefaultProxy:   req.UseDefaultProxy,
		Config:            normalizeMonitorConfig(req.Config),
	}

	if err := ValidateMonitorSpec(m); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}

	id, err := security.GenerateRandomID(8)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to generate monitor id"})
		return
	}
	m.ID = id

	created, err := h.store.CreateMonitor(r.Context(), m)
	if err != nil {
		h.logger.Error("create monitor failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to create monitor"})
		return
	}

	if h.sched != nil {
		h.sched.NotifyChanged()
	}

	writeJSON(w, http.StatusCreated, map[string]any{
		"monitor": created,
	})
}

// HandleGet serves GET /api/v1/monitors/{id}.
func (h *Handler) HandleGet(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := r.PathValue("id")
	m, err := h.store.GetMonitorByID(ctx, id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "monitor not found"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "database error"})
		return
	}

	stats, err := h.store.GetMonitorStats(ctx, id, time.Now())
	if err != nil {
		h.logger.Warn("load monitor stats failed", "monitor_id", id, "err", err)
	}
	hbs, err := h.store.GetRecentMonitorHeartbeats(ctx, []string{id}, 60)
	if err != nil {
		h.logger.Warn("load monitor heartbeats failed", "monitor_id", id, "err", err)
	}
	recent := hbs[id]
	if recent == nil {
		recent = []store.MonitorHeartbeat{}
	}

	defDisplay, _, _ := store.MaskProxyURL(h.cfg.DefaultProxyURL)
	writeJSON(w, http.StatusOK, map[string]any{
		"default_proxy_configured": strings.TrimSpace(h.cfg.DefaultProxyURL) != "",
		"default_proxy_display":    defDisplay,
		"monitor":                  m,
		"stats":                    stats,
		"recent_checks":            recent,
	})
}

type updateMonitorRequest struct {
	Name              *string              `json:"name"`
	Type              *string              `json:"type"`
	Target            *string              `json:"target"`
	GroupName         *string              `json:"group_name"`
	Tags              *[]string            `json:"tags"`
	Enabled           *bool                `json:"enabled"`
	IntervalSec       *int                 `json:"interval_sec"`
	TimeoutSec        *int                 `json:"timeout_sec"`
	RetryCount        *int                 `json:"retry_count"`
	FailureThreshold  *int                 `json:"failure_threshold"`
	RecoveryThreshold *int                 `json:"recovery_threshold"`
	ProxyURL          *string              `json:"proxy_url"` // nil = unchanged, "" = clear, non-empty = update (masked echo ignored)
	UseDefaultProxy   *bool                `json:"use_default_proxy"`
	Config            *store.MonitorConfig `json:"config"`
}

// HandleUpdate serves PATCH /api/v1/monitors/{id}.
func (h *Handler) HandleUpdate(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := r.PathValue("id")
	cur, err := h.store.GetMonitorByID(ctx, id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "monitor not found"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "database error"})
		return
	}

	var req updateMonitorRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32*1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid request body"})
		return
	}

	merged := cur
	var upd store.MonitorUpdate

	if req.Name != nil {
		v := strings.TrimSpace(*req.Name)
		upd.Name = &v
		merged.Name = v
	}
	if req.Type != nil {
		v := strings.ToLower(strings.TrimSpace(*req.Type))
		upd.Type = &v
		merged.Type = v
	}
	if req.Target != nil {
		v := strings.TrimSpace(*req.Target)
		upd.Target = &v
		merged.Target = v
	}
	if req.GroupName != nil {
		v := strings.TrimSpace(*req.GroupName)
		upd.GroupName = &v
		merged.GroupName = v
	}
	if req.Tags != nil {
		cleaned := cleanTags(*req.Tags)
		upd.Tags = cleaned
		upd.HasTags = true
		merged.Tags = cleaned
	}
	if req.Enabled != nil {
		upd.Enabled = req.Enabled
		merged.Enabled = *req.Enabled
	}
	if req.IntervalSec != nil {
		upd.IntervalSec = req.IntervalSec
		merged.IntervalSec = *req.IntervalSec
	}
	if req.TimeoutSec != nil {
		upd.TimeoutSec = req.TimeoutSec
		merged.TimeoutSec = *req.TimeoutSec
	}
	if req.RetryCount != nil {
		upd.RetryCount = req.RetryCount
		merged.RetryCount = *req.RetryCount
	}
	if req.FailureThreshold != nil {
		upd.FailureThreshold = req.FailureThreshold
		merged.FailureThreshold = *req.FailureThreshold
	}
	if req.RecoveryThreshold != nil {
		upd.RecoveryThreshold = req.RecoveryThreshold
		merged.RecoveryThreshold = *req.RecoveryThreshold
	}
	if req.ProxyURL != nil {
		trimmed := strings.TrimSpace(*req.ProxyURL)
		// Guard against accidentally overwriting stored credentials with a masked display echo (e.g., socks5h://***@host:1080).
		if cur.HasProxyAuth && trimmed != "" && trimmed == cur.ProxyDisplay {
			// Leave upd.ProxyURL nil so existing credentials stay intact.
		} else {
			upd.ProxyURL = &trimmed
			merged.ProxyURL = trimmed
		}
	}
	if req.UseDefaultProxy != nil {
		upd.UseDefaultProxy = req.UseDefaultProxy
		merged.UseDefaultProxy = *req.UseDefaultProxy
	}
	if req.Config != nil {
		norm := normalizeMonitorConfig(*req.Config)
		upd.Config = &norm
		merged.Config = norm
	}

	if err := ValidateMonitorSpec(merged); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}

	updated, err := h.store.UpdateMonitor(ctx, id, upd)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "monitor not found"})
			return
		}
		h.logger.Error("update monitor failed", "monitor_id", id, "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to update monitor"})
		return
	}

	if h.sched != nil {
		h.sched.NotifyChanged()
	}

	writeJSON(w, http.StatusOK, map[string]any{"monitor": updated})
}

// HandleDelete serves DELETE /api/v1/monitors/{id}.
func (h *Handler) HandleDelete(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := h.store.DeleteMonitor(r.Context(), id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "monitor not found"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to delete monitor"})
		return
	}
	if h.sched != nil {
		h.sched.NotifyChanged()
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// HandleResults serves GET /api/v1/monitors/{id}/results.
func (h *Handler) HandleResults(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := r.PathValue("id")
	if _, err := h.store.GetMonitorByID(ctx, id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "monitor not found"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "database error"})
		return
	}

	fromTS, toTS := parseMonitorTimeRange(r)
	limit := 2000
	if rawLimit := strings.TrimSpace(r.URL.Query().Get("limit")); rawLimit != "" {
		if n, err := strconv.Atoi(rawLimit); err == nil && n > 0 && n <= 5000 {
			limit = n
		}
	}

	results, err := h.store.QueryMonitorResults(ctx, id, fromTS, toTS, limit)
	if err != nil {
		h.logger.Error("query monitor results failed", "monitor_id", id, "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to query results"})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"monitor_id": id,
		"from":       fromTS,
		"to":         toTS,
		"results":    results,
	})
}

// HandleCheckNow serves POST /api/v1/monitors/{id}/check.
func (h *Handler) HandleCheckNow(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if h.sched == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "scheduler unavailable"})
		return
	}
	updated, res, err := h.sched.CheckNow(r.Context(), id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "monitor not found"})
			return
		}
		h.logger.Error("manual monitor check failed", "monitor_id", id, "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "check failed"})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"monitor": updated,
		"result":  res,
	})
}

type testMonitorRequest struct {
	MonitorID       string              `json:"monitor_id,omitempty"` // optional: reuse stored proxy credentials when editing
	Type            string              `json:"type"`
	Target          string              `json:"target"`
	TimeoutSec      int                 `json:"timeout_sec"`
	ProxyURL        *string             `json:"proxy_url"` // nil when editing reuses stored proxy if monitor_id set
	UseDefaultProxy bool                `json:"use_default_proxy"`
	Config          store.MonitorConfig `json:"config"`
}

// HandleTest serves POST /api/v1/monitors/test (dry-run without persisting to SQLite).
func (h *Handler) HandleTest(w http.ResponseWriter, r *http.Request) {
	var req testMonitorRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32*1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid request body"})
		return
	}

	timeoutSec := req.TimeoutSec
	if timeoutSec <= 0 {
		timeoutSec = 10
	}

	var proxyURL string
	if req.ProxyURL != nil {
		proxyURL = strings.TrimSpace(*req.ProxyURL)
	}
	if req.MonitorID != "" {
		if existing, err := h.store.GetMonitorByID(r.Context(), req.MonitorID); err == nil {
			if req.ProxyURL == nil || (existing.HasProxyAuth && proxyURL != "" && proxyURL == existing.ProxyDisplay) {
				proxyURL = existing.ProxyURL
			}
		}
	}

	spec := store.Monitor{
		Name:              "test-probe",
		Type:              strings.ToLower(strings.TrimSpace(req.Type)),
		Target:            strings.TrimSpace(req.Target),
		IntervalSec:       60,
		TimeoutSec:        timeoutSec,
		RetryCount:        0,
		FailureThreshold:  1,
		RecoveryThreshold: 1,
		ProxyURL:          proxyURL,
		UseDefaultProxy:   req.UseDefaultProxy,
		Config:            normalizeMonitorConfig(req.Config),
	}

	if err := ValidateMonitorSpec(spec); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}

	var out ProbeOutcome
	if h.sched != nil {
		out = h.sched.TestSpec(r.Context(), spec)
	} else {
		out = ProbeOnce(r.Context(), spec, h.cfg.DefaultProxyURL)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"outcome": out,
	})
}

func normalizeMonitorConfig(c store.MonitorConfig) store.MonitorConfig {
	c.Method = c.EffectiveMethod()
	c.Keyword = strings.TrimSpace(c.Keyword)
	c.TLSServerName = strings.TrimSpace(c.TLSServerName)
	if c.CertWarnDays == 0 {
		c.CertWarnDays = 14
	}
	return c
}

func cleanTags(tags []string) []string {
	seen := make(map[string]struct{}, len(tags))
	out := make([]string, 0, len(tags))
	for _, raw := range tags {
		t := strings.TrimSpace(raw)
		if t == "" || len(t) > 32 {
			continue
		}
		if _, ok := seen[t]; ok {
			continue
		}
		seen[t] = struct{}{}
		out = append(out, t)
		if len(out) >= 12 {
			break
		}
	}
	return out
}

func parseMonitorTimeRange(r *http.Request) (int64, int64) {
	now := time.Now().Unix()
	q := r.URL.Query()
	from, _ := strconv.ParseInt(q.Get("from"), 10, 64)
	to, _ := strconv.ParseInt(q.Get("to"), 10, 64)
	if from > 0 && to > from {
		return from, to
	}
	var span int64 = 86400
	switch q.Get("range") {
	case "1h":
		span = 3600
	case "6h":
		span = 6 * 3600
	case "24h", "1d":
		span = 86400
	case "7d":
		span = 7 * 86400
	case "30d":
		span = 30 * 86400
	}
	return now - span, now
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
