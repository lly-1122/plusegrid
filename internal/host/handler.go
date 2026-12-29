package host

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/pulsegrid/pulsegrid/internal/agentpull"
	"github.com/pulsegrid/pulsegrid/internal/config"
	"github.com/pulsegrid/pulsegrid/internal/monitor"
	"github.com/pulsegrid/pulsegrid/internal/promscrape"
	"github.com/pulsegrid/pulsegrid/internal/security"
	"github.com/pulsegrid/pulsegrid/internal/store"
)

// FleetSummary provides the 5-second top health summary metrics.
type FleetSummary struct {
	Total             int     `json:"total"`
	Online            int     `json:"online"`
	Offline           int     `json:"offline"`
	Pending           int     `json:"pending"`
	Healthy           int     `json:"healthy"`
	Warning           int     `json:"warning"`
	ContainersTotal   int     `json:"containers_total"`
	ContainersRunning int     `json:"containers_running"`
	AvgCPU            float64 `json:"avg_cpu"`
	AvgMem            float64 `json:"avg_mem"`
}

// SeriesStats summarizes min/avg/max for key charts over the queried range.
type SeriesStats struct {
	CPUAvg float64 `json:"cpu_avg"`
	CPUMax float64 `json:"cpu_max"`
	MemAvg float64 `json:"mem_avg"`
	MemMax float64 `json:"mem_max"`
	NetMax float64 `json:"net_max"`
}

// Handler serves /api/v1/hosts*, /api/v1/databases*, and /install.sh endpoints.
type Handler struct {
	store       *store.Store
	cfg         config.Config
	logger      *slog.Logger
	promScraper *promscrape.Scheduler
	agentPuller *agentpull.Scheduler
}

// NewHandler creates a new host API handler.
func NewHandler(st *store.Store, cfg config.Config, logger *slog.Logger) *Handler {
	if logger == nil {
		logger = slog.Default()
	}
	return &Handler{
		store:  st,
		cfg:    cfg,
		logger: logger,
	}
}

// SetPromScraper attaches the Prometheus Pull scheduler for immediate scrapes and cache resets.
func (h *Handler) SetPromScraper(sc *promscrape.Scheduler) {
	h.promScraper = sc
}

// SetAgentPuller attaches the passive Agent Pull scheduler for immediate pulls and connectivity tests.
func (h *Handler) SetAgentPuller(ap *agentpull.Scheduler) {
	h.agentPuller = ap
}

// HandleList serves GET /api/v1/hosts.
func (h *Handler) HandleList(w http.ResponseWriter, r *http.Request) {
	items, err := h.store.ListHostOverviews(r.Context(), time.Now(), h.cfg.OfflineAfter)
	if err != nil {
		h.logger.Error("list hosts failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to list hosts"})
		return
	}

	var summary FleetSummary
	summary.Total = len(items)
	var cpuSum, memSum float64
	var activeSamples int

	for _, item := range items {
		switch item.Status {
		case "online":
			summary.Online++
		case "offline":
			summary.Offline++
		default:
			summary.Pending++
		}
		switch item.Health {
		case "healthy":
			summary.Healthy++
		case "warning":
			summary.Warning++
		}
		summary.ContainersTotal += item.ContainersTotal
		summary.ContainersRunning += item.ContainersRunning
		if item.Status == "online" && item.Latest != nil {
			cpuSum += item.Latest.CPUPct
			memSum += item.Latest.MemPct
			activeSamples++
		}
	}
	if activeSamples > 0 {
		summary.AvgCPU = round1(cpuSum / float64(activeSamples))
		summary.AvgMem = round1(memSum / float64(activeSamples))
	}

	sanitized := make([]store.HostOverview, len(items))
	for i := range items {
		sanitized[i] = items[i].SanitizedForAPI()
	}
	defProxyDisp, _, _ := store.MaskProxyURL(h.cfg.DefaultProxyURL)

	writeJSON(w, http.StatusOK, map[string]any{
		"summary":                  summary,
		"hosts":                    sanitized,
		"default_proxy_configured": strings.TrimSpace(h.cfg.DefaultProxyURL) != "",
		"default_proxy_display":    defProxyDisp,
	})
}

// HandleCreate serves POST /api/v1/hosts.
func (h *Handler) HandleCreate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name            string                       `json:"name"`
		Tags            []string                     `json:"tags"`
		IntervalSec     int                          `json:"interval_sec"`
		DockerEnabled   *bool                        `json:"docker_enabled"`
		SourceType      string                       `json:"source_type"`
		ScrapeURL       string                       `json:"scrape_url"`
		PullURL         string                       `json:"pull_url"`
		ScrapeTimeout   int                          `json:"scrape_timeout"`
		ProxyURL        string                       `json:"proxy_url"`
		UseDefaultProxy bool                         `json:"use_default_proxy"`
		DBEnabled       bool                         `json:"db_enabled"`
		WanInterface    string                       `json:"wan_interface"`
		RouterRole      string                       `json:"router_role"`
		PromKind        string                       `json:"prom_kind"`
		PromAuthType    string                       `json:"prom_auth_type"`
		PromAuthToken   string                       `json:"prom_auth_token"`
		PromAuthUser    string                       `json:"prom_auth_user"`
		PromAuthPass    string                       `json:"prom_auth_pass"`
		PromInsecureTLS bool                         `json:"prom_insecure_tls"`
		CustomMetrics   []store.PromCustomMetricSpec `json:"custom_metrics"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32*1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid request body"})
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || len(name) > 80 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "name must be between 1 and 80 characters"})
		return
	}

	sourceType := strings.ToLower(strings.TrimSpace(req.SourceType))
	if sourceType != "" && sourceType != "agent" && sourceType != "agent_pull" && sourceType != "prometheus" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "source_type must be agent, agent_pull, or prometheus"})
		return
	}
	rawProxy := strings.TrimSpace(req.ProxyURL)
	if err := monitor.ValidateProxyURL(rawProxy); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}

	cfg := store.DefaultHostConfig()
	cfg.ProxyURL = rawProxy
	cfg.UseDefaultProxy = req.UseDefaultProxy
	cfg.DBEnabled = req.DBEnabled

	switch sourceType {
	case "prometheus":
		validURL, err := promscrape.ValidateScrapeURL(req.ScrapeURL)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		promKind := strings.ToLower(strings.TrimSpace(req.PromKind))
		if promKind != "" && promKind != "auto" && promKind != "node" && promKind != "router" && promKind != "app" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "prom_kind must be auto, node, router, or app"})
			return
		}
		authType := strings.ToLower(strings.TrimSpace(req.PromAuthType))
		if authType != "" && authType != "none" && authType != "bearer" && authType != "basic" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "prom_auth_type must be none, bearer, or basic"})
			return
		}
		if len(req.CustomMetrics) > store.MaxPromCustomMetrics {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "at most 6 custom_metrics are supported per host"})
			return
		}
		cfg.SourceType = "prometheus"
		cfg.ScrapeURL = validURL
		cfg.DockerEnabled = false
		cfg.IntervalSec = 30
		if req.IntervalSec >= 5 && req.IntervalSec <= 300 {
			cfg.IntervalSec = req.IntervalSec
		}
		if req.ScrapeTimeout >= 2 && req.ScrapeTimeout <= 30 {
			cfg.ScrapeTimeout = req.ScrapeTimeout
		}
		cfg.WanInterface = strings.TrimSpace(req.WanInterface)
		role := strings.ToLower(strings.TrimSpace(req.RouterRole))
		if role == "gateway" || role == "ap" || role == "generic" {
			cfg.RouterRole = role
		}
		if promKind == "" {
			// Default newly created Prometheus targets cleanly: explicit router role -> router, else auto-detect.
			if role == "gateway" || role == "ap" {
				promKind = "router"
			} else if len(req.CustomMetrics) > 0 {
				promKind = "app"
			} else {
				promKind = "auto"
			}
		}
		cfg.PromKind = promKind
		cfg.PromInsecureTLS = req.PromInsecureTLS
		switch authType {
		case "bearer":
			cfg.PromAuthType = "bearer"
			cfg.PromAuthToken = strings.TrimSpace(req.PromAuthToken)
		case "basic":
			cfg.PromAuthType = "basic"
			cfg.PromAuthUser = strings.TrimSpace(req.PromAuthUser)
			cfg.PromAuthPass = req.PromAuthPass
		}
		cfg.CustomMetrics = store.NormalizeCustomMetrics(req.CustomMetrics)

	case "agent_pull":
		validPullURL, err := agentpull.ValidatePullURL(req.PullURL)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		cfg.SourceType = "agent_pull"
		cfg.PullURL = validPullURL
		if req.IntervalSec >= 5 && req.IntervalSec <= 300 {
			cfg.IntervalSec = req.IntervalSec
		}
		if req.ScrapeTimeout >= 2 && req.ScrapeTimeout <= 30 {
			cfg.ScrapeTimeout = req.ScrapeTimeout
		}
		if req.DockerEnabled != nil {
			cfg.DockerEnabled = *req.DockerEnabled
		}

	default:
		if req.IntervalSec >= 5 && req.IntervalSec <= 300 {
			cfg.IntervalSec = req.IntervalSec
		}
		if req.DockerEnabled != nil {
			cfg.DockerEnabled = *req.DockerEnabled
		}
	}

	hostID, err := security.GenerateRandomID(8)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to generate host id"})
		return
	}
	rawTok, tokHash, err := security.GenerateToken("pg_host_")
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to generate token"})
		return
	}

	created, err := h.store.CreateHost(r.Context(), store.Host{
		ID:        hostID,
		Name:      name,
		Tags:      cleanTags(req.Tags),
		TokenHash: tokHash,
		Config:    cfg,
	})
	if err != nil {
		h.logger.Error("create host failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to create host"})
		return
	}

	if cfg.DBEnabled {
		if err := h.store.EnsureDefaultDBAlertRules(r.Context()); err != nil {
			h.logger.Warn("seed default db alert rules failed", "err", err)
		}
	}

	if cfg.IsPrometheusPull() {
		if cfg.PromKind == "" || cfg.PromKind == "router" {
			if err := h.store.EnsureDefaultRouterAlertRules(r.Context()); err != nil {
				h.logger.Warn("seed default router alert rules failed", "err", err)
			}
		}
		if h.promScraper != nil {
			go func(id string) {
				bgCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				defer cancel()
				h.promScraper.ScrapeHostWithWarmup(bgCtx, id)
			}(created.ID)
		}
	} else if cfg.IsAgentPull() && h.agentPuller != nil {
		go func(id string) {
			bgCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			_, _ = h.agentPuller.PullHostNow(bgCtx, id)
		}(created.ID)
	}

	pubURL := InferPublicURL(h.cfg.PublicURL, r, h.cfg.TrustProxy)
	linuxCurl, linuxDirect, windowsPS := BuildInstallCommands(pubURL, rawTok)
	pullCmd := BuildPullAgentCommand(extractPortFromURL(cfg.PullURL), rawTok)

	writeJSON(w, http.StatusCreated, map[string]any{
		"host":               created.SanitizedForAPI(),
		"token":              rawTok,
		"install_command":    linuxCurl,
		"binary_command":     linuxDirect,
		"powershell_command": windowsPS,
		"pull_command":       pullCmd,
	})
}

// HandleGet serves GET /api/v1/hosts/{id}.
func (h *Handler) HandleGet(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	ov, err := h.store.GetHostOverview(r.Context(), id, time.Now(), h.cfg.OfflineAfter)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "host not found"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to fetch host"})
		return
	}
	containers, err := h.store.ListHostContainers(r.Context(), id)
	if err != nil {
		containers = []store.ContainerMetric{}
	}
	resp := map[string]any{
		"host":       ov.SanitizedForAPI(),
		"containers": containers,
	}
	if ov.Config.IsPrometheusPull() {
		if rs, err := h.store.GetRouterSnapshot(r.Context(), id); err == nil {
			resp["router_snapshot"] = rs
		}
		if recs, err := h.store.ListRouterConntrackRecords(r.Context(), id); err == nil {
			resp["conntrack_records"] = recs
		}
	}
	if ov.Config.DBEnabled || ov.Database != nil {
		if ds, err := h.store.GetDBSnapshot(r.Context(), id); err == nil {
			resp["db_snapshot"] = ds
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

// HandleUpdate serves PATCH /api/v1/hosts/{id}.
func (h *Handler) HandleUpdate(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	existing, err := h.store.GetHostByID(r.Context(), id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "host not found"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "database error"})
		return
	}

	var req struct {
		Name            *string                       `json:"name"`
		Tags            []string                      `json:"tags"`
		IntervalSec     *int                          `json:"interval_sec"`
		DockerEnabled   *bool                         `json:"docker_enabled"`
		SourceType      *string                       `json:"source_type"`
		ScrapeURL       *string                       `json:"scrape_url"`
		PullURL         *string                       `json:"pull_url"`
		ScrapeTimeout   *int                          `json:"scrape_timeout"`
		ProxyURL        *string                       `json:"proxy_url"`
		UseDefaultProxy *bool                         `json:"use_default_proxy"`
		DBEnabled       *bool                         `json:"db_enabled"`
		WanInterface    *string                       `json:"wan_interface"`
		RouterRole      *string                       `json:"router_role"`
		PromKind        *string                       `json:"prom_kind"`
		PromAuthType    *string                       `json:"prom_auth_type"`
		PromAuthToken   *string                       `json:"prom_auth_token"`
		PromAuthUser    *string                       `json:"prom_auth_user"`
		PromAuthPass    *string                       `json:"prom_auth_pass"`
		PromInsecureTLS *bool                         `json:"prom_insecure_tls"`
		CustomMetrics   *[]store.PromCustomMetricSpec `json:"custom_metrics"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32*1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid request body"})
		return
	}

	name := existing.Name
	if req.Name != nil {
		trimmed := strings.TrimSpace(*req.Name)
		if trimmed == "" || len(trimmed) > 80 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "name must be between 1 and 80 characters"})
			return
		}
		name = trimmed
	}
	tags := existing.Tags
	if req.Tags != nil {
		tags = cleanTags(req.Tags)
	}
	cfg := existing.Config
	if req.IntervalSec != nil {
		cfg.IntervalSec = *req.IntervalSec
	}
	if req.DockerEnabled != nil {
		cfg.DockerEnabled = *req.DockerEnabled
	}
	wasProm := existing.Config.IsPrometheusPull()
	wasPull := existing.Config.IsAgentPull()
	urlChanged := false
	proxyChanged := false

	if req.SourceType != nil {
		st := strings.ToLower(strings.TrimSpace(*req.SourceType))
		if st != "" && st != "agent" && st != "agent_pull" && st != "prometheus" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "source_type must be agent, agent_pull, or prometheus"})
			return
		}
		if st == "agent" {
			st = ""
		}
		cfg.SourceType = st
	}
	if req.ProxyURL != nil {
		rawProxy := strings.TrimSpace(*req.ProxyURL)
		// Anti-overwrite guard: if client echoed masked placeholder "***", keep stored credentials intact.
		if !store.IsMaskedProxyPlaceholder(rawProxy) {
			if err := monitor.ValidateProxyURL(rawProxy); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
			if rawProxy != cfg.ProxyURL {
				proxyChanged = true
			}
			cfg.ProxyURL = rawProxy
		}
	}
	if req.UseDefaultProxy != nil {
		if *req.UseDefaultProxy != cfg.UseDefaultProxy {
			proxyChanged = true
		}
		cfg.UseDefaultProxy = *req.UseDefaultProxy
	}
	if req.DBEnabled != nil {
		cfg.DBEnabled = *req.DBEnabled
	}
	if req.ScrapeURL != nil {
		if cfg.IsPrometheusPull() {
			validURL, err := promscrape.ValidateScrapeURL(*req.ScrapeURL)
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
			if validURL != cfg.ScrapeURL {
				urlChanged = true
			}
			cfg.ScrapeURL = validURL
		} else {
			cfg.ScrapeURL = strings.TrimSpace(*req.ScrapeURL)
		}
	}
	if req.PullURL != nil {
		if cfg.IsAgentPull() {
			validPull, err := agentpull.ValidatePullURL(*req.PullURL)
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
			if validPull != cfg.PullURL {
				urlChanged = true
			}
			cfg.PullURL = validPull
		} else {
			cfg.PullURL = strings.TrimSpace(*req.PullURL)
		}
	}
	if cfg.IsPrometheusPull() {
		validURL, err := promscrape.ValidateScrapeURL(cfg.ScrapeURL)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		cfg.ScrapeURL = validURL
		cfg.DockerEnabled = false
	} else if cfg.IsAgentPull() {
		validPull, err := agentpull.ValidatePullURL(cfg.PullURL)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		cfg.PullURL = validPull
	}
	if req.ScrapeTimeout != nil && *req.ScrapeTimeout >= 2 && *req.ScrapeTimeout <= 30 {
		cfg.ScrapeTimeout = *req.ScrapeTimeout
	}
	if req.WanInterface != nil {
		cfg.WanInterface = strings.TrimSpace(*req.WanInterface)
	}
	if req.RouterRole != nil {
		role := strings.ToLower(strings.TrimSpace(*req.RouterRole))
		if role == "" || role == "gateway" || role == "ap" || role == "generic" {
			cfg.RouterRole = role
		}
	}
	promConfigChanged := false
	if req.PromKind != nil {
		pk := strings.ToLower(strings.TrimSpace(*req.PromKind))
		if pk != "" && pk != "auto" && pk != "node" && pk != "router" && pk != "app" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "prom_kind must be auto, node, router, or app"})
			return
		}
		if pk != cfg.PromKind {
			promConfigChanged = true
		}
		cfg.PromKind = pk
	}
	if req.PromInsecureTLS != nil {
		if *req.PromInsecureTLS != cfg.PromInsecureTLS {
			promConfigChanged = true
		}
		cfg.PromInsecureTLS = *req.PromInsecureTLS
	}
	if req.PromAuthType != nil {
		at := strings.ToLower(strings.TrimSpace(*req.PromAuthType))
		if at != "" && at != "none" && at != "bearer" && at != "basic" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "prom_auth_type must be none, bearer, or basic"})
			return
		}
		if at == "none" {
			at = ""
		}
		if at != cfg.PromAuthType {
			promConfigChanged = true
		}
		cfg.PromAuthType = at
		if at == "" {
			cfg.PromAuthToken = ""
			cfg.PromAuthUser = ""
			cfg.PromAuthPass = ""
		}
	}
	if req.PromAuthToken != nil {
		tok := strings.TrimSpace(*req.PromAuthToken)
		// Anti-overwrite guard: keep existing secret when empty or masked placeholder ("***") on PATCH.
		if tok != "" && !store.IsMaskedProxyPlaceholder(tok) {
			if tok != cfg.PromAuthToken {
				promConfigChanged = true
			}
			cfg.PromAuthToken = tok
		}
	}
	if req.PromAuthUser != nil {
		u := strings.TrimSpace(*req.PromAuthUser)
		if u != cfg.PromAuthUser {
			promConfigChanged = true
		}
		cfg.PromAuthUser = u
	}
	if req.PromAuthPass != nil {
		pass := *req.PromAuthPass
		if pass != "" && !store.IsMaskedProxyPlaceholder(pass) {
			if pass != cfg.PromAuthPass {
				promConfigChanged = true
			}
			cfg.PromAuthPass = pass
		}
	}
	if req.CustomMetrics != nil {
		if len(*req.CustomMetrics) > store.MaxPromCustomMetrics {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "at most 6 custom_metrics are supported per host"})
			return
		}
		cfg.CustomMetrics = store.NormalizeCustomMetrics(*req.CustomMetrics)
		promConfigChanged = true
	}

	updated, err := h.store.UpdateHostSettings(r.Context(), id, name, tags, cfg)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to update host"})
		return
	}
	if cfg.DBEnabled {
		_ = h.store.EnsureDefaultDBAlertRules(r.Context())
	}

	nowProm := cfg.IsPrometheusPull()
	if wasProm && !nowProm {
		if h.promScraper != nil {
			h.promScraper.ResetHost(id)
		}
		_ = h.store.DeleteRouterSnapshot(r.Context(), id)
	} else if nowProm {
		if !wasProm && (cfg.PromKind == "" || cfg.PromKind == "router") {
			if err := h.store.EnsureDefaultRouterAlertRules(r.Context()); err != nil {
				h.logger.Warn("seed default router alert rules failed", "err", err)
			}
		}
		if (urlChanged || proxyChanged || promConfigChanged || !wasProm) && h.promScraper != nil {
			h.promScraper.ResetHost(id)
			go func(hid string) {
				bgCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				defer cancel()
				h.promScraper.ScrapeHostWithWarmup(bgCtx, hid)
			}(id)
		}
	}

	nowPull := cfg.IsAgentPull()
	if wasPull && !nowPull && h.agentPuller != nil {
		h.agentPuller.ResetHost(id)
	} else if nowPull && (urlChanged || proxyChanged || !wasPull) && h.agentPuller != nil {
		h.agentPuller.ResetHost(id)
		go func(hid string) {
			bgCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			_, _ = h.agentPuller.PullHostNow(bgCtx, hid)
		}(id)
	}

	writeJSON(w, http.StatusOK, map[string]any{"host": updated.SanitizedForAPI()})
}

// HandleDelete serves DELETE /api/v1/hosts/{id}.
func (h *Handler) HandleDelete(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := h.store.DeleteHost(r.Context(), id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "host not found"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to delete host"})
		return
	}
	if h.promScraper != nil {
		h.promScraper.ResetHost(id)
	}
	if h.agentPuller != nil {
		h.agentPuller.ResetHost(id)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// HandleScrapeNow serves POST /api/v1/hosts/{id}/scrape for immediate passive agent_pull or Prometheus pull refresh.
func (h *Handler) HandleScrapeNow(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	target, err := h.store.GetHostByID(r.Context(), id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "host not found"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "database error"})
		return
	}

	if target.Config.IsAgentPull() {
		if h.agentPuller == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "agent pull scheduler not initialized"})
			return
		}
		snap, err := h.agentPuller.PullHostNow(r.Context(), id)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":          true,
			"db_snapshot": snap.DBSnapshot,
		})
		return
	}

	if h.promScraper == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "prometheus scraper not initialized"})
		return
	}
	snap, err := h.promScraper.ScrapeHostNow(r.Context(), id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "host not found"})
			return
		}
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":              true,
		"router_snapshot": snap,
	})
}

// HandleTestPull serves POST /api/v1/hosts/test-pull for interactive pull-agent connectivity verification.
func (h *Handler) HandleTestPull(w http.ResponseWriter, r *http.Request) {
	if h.agentPuller == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "agent pull scheduler not initialized"})
		return
	}
	var req struct {
		HostID          string `json:"host_id"`
		PullURL         string `json:"pull_url"`
		Token           string `json:"token"`
		ProxyURL        string `json:"proxy_url"`
		UseDefaultProxy bool   `json:"use_default_proxy"`
		TimeoutSec      int    `json:"timeout_sec"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid request body"})
		return
	}

	var tokenHash string
	proxyURL := strings.TrimSpace(req.ProxyURL)
	if strings.TrimSpace(req.Token) != "" {
		tokenHash = security.HashToken(strings.TrimSpace(req.Token))
	} else if strings.TrimSpace(req.HostID) != "" {
		existing, err := h.store.GetHostByID(r.Context(), strings.TrimSpace(req.HostID))
		if err != nil {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "host not found"})
			return
		}
		tokenHash = existing.TokenHash
		if proxyURL == "" || store.IsMaskedProxyPlaceholder(proxyURL) {
			proxyURL = existing.Config.ProxyURL
		}
	} else {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "token or host_id is required to test pull authentication"})
		return
	}

	res := h.agentPuller.TestEndpoint(r.Context(), req.PullURL, tokenHash, proxyURL, req.UseDefaultProxy, req.TimeoutSec)
	writeJSON(w, http.StatusOK, res)
}

// HandleTestScrape serves POST /api/v1/hosts/test-scrape for live Prometheus connectivity & auto-detection preview.
func (h *Handler) HandleTestScrape(w http.ResponseWriter, r *http.Request) {
	if h.promScraper == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "prometheus scraper not initialized"})
		return
	}
	var req struct {
		HostID          string `json:"host_id"`
		ScrapeURL       string `json:"scrape_url"`
		ProxyURL        string `json:"proxy_url"`
		UseDefaultProxy bool   `json:"use_default_proxy"`
		TimeoutSec      int    `json:"timeout_sec"`
		PromAuthType    string `json:"prom_auth_type"`
		PromAuthToken   string `json:"prom_auth_token"`
		PromAuthUser    string `json:"prom_auth_user"`
		PromAuthPass    string `json:"prom_auth_pass"`
		PromInsecureTLS bool   `json:"prom_insecure_tls"`
		RouterRole      string `json:"router_role"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid request body"})
		return
	}

	proxyURL := strings.TrimSpace(req.ProxyURL)
	authType := strings.ToLower(strings.TrimSpace(req.PromAuthType))
	authToken := strings.TrimSpace(req.PromAuthToken)
	authUser := strings.TrimSpace(req.PromAuthUser)
	authPass := req.PromAuthPass

	if hid := strings.TrimSpace(req.HostID); hid != "" {
		existing, err := h.store.GetHostByID(r.Context(), hid)
		if err != nil {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "host not found"})
			return
		}
		if proxyURL == "" || store.IsMaskedProxyPlaceholder(proxyURL) {
			proxyURL = existing.Config.ProxyURL
		}
		if authType == "" {
			authType = existing.Config.PromAuthType
		}
		if authType == "bearer" && (authToken == "" || store.IsMaskedProxyPlaceholder(authToken)) {
			authToken = existing.Config.PromAuthToken
		}
		if authType == "basic" {
			if authUser == "" {
				authUser = existing.Config.PromAuthUser
			}
			if authPass == "" || store.IsMaskedProxyPlaceholder(authPass) {
				authPass = existing.Config.PromAuthPass
			}
		}
	}

	res := h.promScraper.TestScrape(r.Context(), promscrape.TestScrapeRequest{
		ScrapeURL:       req.ScrapeURL,
		ProxyURL:        proxyURL,
		UseDefaultProxy: req.UseDefaultProxy,
		TimeoutSec:      req.TimeoutSec,
		PromAuthType:    authType,
		PromAuthToken:   authToken,
		PromAuthUser:    authUser,
		PromAuthPass:    authPass,
		PromInsecureTLS: req.PromInsecureTLS,
		RouterRole:      req.RouterRole,
	})
	writeJSON(w, http.StatusOK, res)
}

// HandleRotateToken serves POST /api/v1/hosts/{id}/rotate-token.
func (h *Handler) HandleRotateToken(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	existing, err := h.store.GetHostByID(r.Context(), id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "host not found"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "database error"})
		return
	}
	rawTok, tokHash, err := security.GenerateToken("pg_host_")
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to generate token"})
		return
	}
	if err := h.store.RotateHostToken(r.Context(), id, tokHash); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "host not found"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to rotate token"})
		return
	}
	pubURL := InferPublicURL(h.cfg.PublicURL, r, h.cfg.TrustProxy)
	linuxCurl, linuxDirect, windowsPS := BuildInstallCommands(pubURL, rawTok)
	pullCmd := BuildPullAgentCommand(extractPortFromURL(existing.Config.PullURL), rawTok)
	writeJSON(w, http.StatusOK, map[string]any{
		"token":              rawTok,
		"install_command":    linuxCurl,
		"binary_command":     linuxDirect,
		"powershell_command": windowsPS,
		"pull_command":       pullCmd,
	})
}

func extractPortFromURL(raw string) string {
	if raw == "" {
		return "9109"
	}
	if u, err := url.Parse(raw); err == nil && u.Port() != "" {
		return u.Port()
	}
	return "9109"
}

// HandleMetrics serves GET /api/v1/hosts/{id}/metrics.
func (h *Handler) HandleMetrics(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	hostObj, err := h.store.GetHostByID(r.Context(), id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "host not found"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "database error"})
		return
	}

	fromTS, toTS := parseTimeRange(r)
	reqRes := strings.TrimSpace(r.URL.Query().Get("resolution"))
	if reqRes == "" {
		reqRes = "auto"
	}

	points, usedRes, err := h.store.QueryHostSeries(r.Context(), id, fromTS, toTS, reqRes)
	if err != nil {
		h.logger.Error("query host series failed", "host_id", id, "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to query metrics"})
		return
	}

	stats := computeSeriesStats(points)
	resp := map[string]any{
		"host_id":    id,
		"from":       fromTS,
		"to":         toTS,
		"resolution": usedRes,
		"points":     points,
		"stats":      stats,
	}
	if rPts, err := h.store.QueryRouterSeries(r.Context(), id, fromTS, toTS); err == nil && len(rPts) > 0 {
		resp["router_points"] = rPts
	}
	if hostObj.Config.IsPrometheusPull() && len(hostObj.Config.CustomMetrics) > 0 {
		if cSeries, err := h.store.QueryPromCustomSeries(r.Context(), id, hostObj.Config.CustomMetrics, fromTS, toTS); err == nil {
			resp["custom_series"] = cSeries
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

// HandleContainers serves GET /api/v1/hosts/{id}/containers.
func (h *Handler) HandleContainers(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	containers, err := h.store.ListHostContainers(r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to list containers"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"containers": containers})
}

// HandleContainerMetrics serves GET /api/v1/hosts/{id}/containers/{cid}/metrics.
func (h *Handler) HandleContainerMetrics(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	cid := r.PathValue("cid")
	fromTS, toTS := parseTimeRange(r)

	points, err := h.store.QueryContainerSeries(r.Context(), id, cid, fromTS, toTS)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to query container metrics"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"host_id":      id,
		"container_id": cid,
		"from":         fromTS,
		"to":           toTS,
		"points":       points,
	})
}

// HandleInstallScript serves GET /install.sh (public one-line installer).
func (h *Handler) HandleInstallScript(w http.ResponseWriter, r *http.Request) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		http.Error(w, "invalid query parameters", http.StatusBadRequest)
		return
	}
	token := strings.TrimSpace(q.Get("token"))
	pubURL := InferPublicURL(h.cfg.PublicURL, r, h.cfg.TrustProxy)
	script, err := RenderInstallScript(pubURL, token)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(script))
}

func parseTimeRange(r *http.Request) (fromTS, toTS int64) {
	now := time.Now().Unix()
	q := r.URL.Query()
	toTS = now
	if rawTo := strings.TrimSpace(q.Get("to")); rawTo != "" {
		if v, err := strconv.ParseInt(rawTo, 10, 64); err == nil && v > 0 {
			toTS = v
		}
	}
	if rawFrom := strings.TrimSpace(q.Get("from")); rawFrom != "" {
		if v, err := strconv.ParseInt(rawFrom, 10, 64); err == nil && v > 0 && v < toTS {
			return v, toTS
		}
	}

	dur := time.Hour
	switch strings.ToLower(strings.TrimSpace(q.Get("range"))) {
	case "15m":
		dur = 15 * time.Minute
	case "1h":
		dur = time.Hour
	case "6h":
		dur = 6 * time.Hour
	case "24h", "1d":
		dur = 24 * time.Hour
	case "7d":
		dur = 7 * 24 * time.Hour
	case "30d":
		dur = 30 * 24 * time.Hour
	}
	return toTS - int64(dur.Seconds()), toTS
}

func computeSeriesStats(pts []store.SeriesPoint) SeriesStats {
	if len(pts) == 0 {
		return SeriesStats{}
	}
	var st SeriesStats
	var cpuSum, memSum float64
	for _, p := range pts {
		cpuSum += p.CPUPct
		memSum += p.MemPct
		cPeak := p.CPUPct
		if p.CPUMax > cPeak {
			cPeak = p.CPUMax
		}
		if cPeak > st.CPUMax {
			st.CPUMax = cPeak
		}
		mPeak := p.MemPct
		if p.MemMax > mPeak {
			mPeak = p.MemMax
		}
		if mPeak > st.MemMax {
			st.MemMax = mPeak
		}
		netTotal := p.NetRxBPS + p.NetTxBPS
		if netTotal > st.NetMax {
			st.NetMax = netTotal
		}
	}
	n := float64(len(pts))
	st.CPUAvg = round1(cpuSum / n)
	st.CPUMax = round1(st.CPUMax)
	st.MemAvg = round1(memSum / n)
	st.MemMax = round1(st.MemMax)
	return st
}

func cleanTags(in []string) []string {
	out := make([]string, 0, len(in))
	seen := make(map[string]struct{}, len(in))
	for _, t := range in {
		t = strings.TrimSpace(t)
		if t == "" || len(t) > 32 {
			continue
		}
		key := strings.ToLower(t)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, t)
		if len(out) >= 12 {
			break
		}
	}
	return out
}

func round1(v float64) float64 {
	return math.Round(v*10) / 10
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
