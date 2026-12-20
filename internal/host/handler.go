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

	"github.com/pulsegrid/pulsegrid/internal/config"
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

// Handler serves /api/v1/hosts* and /install.sh endpoints.
type Handler struct {
	store       *store.Store
	cfg         config.Config
	logger      *slog.Logger
	promScraper *promscrape.Scheduler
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

	writeJSON(w, http.StatusOK, map[string]any{
		"summary": summary,
		"hosts":   items,
	})
}

// HandleCreate serves POST /api/v1/hosts.
func (h *Handler) HandleCreate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name          string   `json:"name"`
		Tags          []string `json:"tags"`
		IntervalSec   int      `json:"interval_sec"`
		DockerEnabled *bool    `json:"docker_enabled"`
		SourceType    string   `json:"source_type"`
		ScrapeURL     string   `json:"scrape_url"`
		ScrapeTimeout int      `json:"scrape_timeout"`
		WanInterface  string   `json:"wan_interface"`
		RouterRole    string   `json:"router_role"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid request body"})
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || len(name) > 80 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "name must be between 1 and 80 characters"})
		return
	}

	sourceType := strings.ToLower(strings.TrimSpace(req.SourceType))
	if sourceType != "" && sourceType != "agent" && sourceType != "prometheus" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "source_type must be agent or prometheus"})
		return
	}

	cfg := store.DefaultHostConfig()
	if sourceType == "prometheus" {
		validURL, err := promscrape.ValidateScrapeURL(req.ScrapeURL)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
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
	} else {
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

	if cfg.IsPrometheusPull() {
		if err := h.store.EnsureDefaultRouterAlertRules(r.Context()); err != nil {
			h.logger.Warn("seed default router alert rules failed", "err", err)
		}
		if h.promScraper != nil {
			go func(id string) {
				bgCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				defer cancel()
				h.promScraper.ScrapeHostWithWarmup(bgCtx, id)
			}(created.ID)
		}
	}

	pubURL := InferPublicURL(h.cfg.PublicURL, r, h.cfg.TrustProxy)
	linuxCurl, linuxDirect, windowsPS := BuildInstallCommands(pubURL, rawTok)

	writeJSON(w, http.StatusCreated, map[string]any{
		"host":               created,
		"token":              rawTok,
		"install_command":    linuxCurl,
		"binary_command":     linuxDirect,
		"powershell_command": windowsPS,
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
		"host":       ov,
		"containers": containers,
	}
	if ov.Config.IsPrometheusPull() {
		if rs, err := h.store.GetRouterSnapshot(r.Context(), id); err == nil {
			resp["router_snapshot"] = rs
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
		Name          *string  `json:"name"`
		Tags          []string `json:"tags"`
		IntervalSec   *int     `json:"interval_sec"`
		DockerEnabled *bool    `json:"docker_enabled"`
		SourceType    *string  `json:"source_type"`
		ScrapeURL     *string  `json:"scrape_url"`
		ScrapeTimeout *int     `json:"scrape_timeout"`
		WanInterface  *string  `json:"wan_interface"`
		RouterRole    *string  `json:"router_role"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&req); err != nil {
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
	urlChanged := false
	if req.SourceType != nil {
		st := strings.ToLower(strings.TrimSpace(*req.SourceType))
		if st != "" && st != "agent" && st != "prometheus" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "source_type must be agent or prometheus"})
			return
		}
		if st == "agent" {
			st = ""
		}
		cfg.SourceType = st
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
	if cfg.IsPrometheusPull() {
		validURL, err := promscrape.ValidateScrapeURL(cfg.ScrapeURL)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		cfg.ScrapeURL = validURL
		cfg.DockerEnabled = false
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

	updated, err := h.store.UpdateHostSettings(r.Context(), id, name, tags, cfg)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to update host"})
		return
	}
	nowProm := cfg.IsPrometheusPull()
	if wasProm && !nowProm {
		if h.promScraper != nil {
			h.promScraper.ResetHost(id)
		}
		_ = h.store.DeleteRouterSnapshot(r.Context(), id)
	} else if nowProm {
		if !wasProm {
			if err := h.store.EnsureDefaultRouterAlertRules(r.Context()); err != nil {
				h.logger.Warn("seed default router alert rules failed", "err", err)
			}
		}
		if (urlChanged || !wasProm) && h.promScraper != nil {
			h.promScraper.ResetHost(id)
			go func(hid string) {
				bgCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				defer cancel()
				h.promScraper.ScrapeHostWithWarmup(bgCtx, hid)
			}(id)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"host": updated})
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
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// HandleScrapeNow serves POST /api/v1/hosts/{id}/scrape for immediate Prometheus pull refresh.
func (h *Handler) HandleScrapeNow(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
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

// HandleRotateToken serves POST /api/v1/hosts/{id}/rotate-token.
func (h *Handler) HandleRotateToken(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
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
	writeJSON(w, http.StatusOK, map[string]any{
		"token":              rawTok,
		"install_command":    linuxCurl,
		"binary_command":     linuxDirect,
		"powershell_command": windowsPS,
	})
}

// HandleMetrics serves GET /api/v1/hosts/{id}/metrics.
func (h *Handler) HandleMetrics(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := h.store.GetHostByID(r.Context(), id); err != nil {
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
