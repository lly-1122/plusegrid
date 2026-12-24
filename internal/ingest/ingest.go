package ingest

import (
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/pulsegrid/pulsegrid/internal/config"
	"github.com/pulsegrid/pulsegrid/internal/security"
	"github.com/pulsegrid/pulsegrid/internal/store"
)

const MaxBatchItems = 2000

// MetricsPayload is sent by pulsegrid-agent to POST /ingest/v1/metrics.
type MetricsPayload struct {
	HostID     string                  `json:"host_id,omitempty"` // ignored & force-overridden by server
	Meta       *store.HostMetaUpdate   `json:"meta,omitempty"`
	Metrics    []store.HostMetricPoint `json:"metrics"`
	Containers []store.ContainerMetric `json:"containers,omitempty"`
	// HasContainers tells the server whether container collection ran (even if 0 containers exist).
	HasContainers bool              `json:"has_containers"`
	DBSnapshot    *store.DBSnapshot `json:"db_snapshot,omitempty"`
}

// HeartbeatPayload is sent by pulsegrid-agent to POST /ingest/v1/heartbeat.
type HeartbeatPayload struct {
	AgentVersion string                `json:"agent_version"`
	ConfigETag   string                `json:"config_etag"`
	Meta         *store.HostMetaUpdate `json:"meta,omitempty"`
}

// HeartbeatResponse returns server time and optional updated read-only collection config.
type HeartbeatResponse struct {
	OK           bool              `json:"ok"`
	ServerTime   int64             `json:"server_time"`
	ConfigETag   string            `json:"config_etag"`
	ConfigUpdate *store.HostConfig `json:"config_update,omitempty"`
}

// Gateway serves /ingest/v1/* endpoints with strict security boundaries.
type Gateway struct {
	store        *store.Store
	cfg          config.Config
	tokenLimiter *security.LRURateLimiter
	ipLimiter    *security.LRURateLimiter
	onUpdate     func(hostID string)
	logger       *slog.Logger
}

// NewGateway constructs an ingest gateway.
func NewGateway(st *store.Store, cfg config.Config, onUpdate func(hostID string), logger *slog.Logger) *Gateway {
	if logger == nil {
		logger = slog.Default()
	}
	return &Gateway{
		store:        st,
		cfg:          cfg,
		tokenLimiter: security.NewLRURateLimiter(4096, cfg.IngestRatePerMin),
		ipLimiter:    security.NewLRURateLimiter(8192, cfg.IngestIPPerMin),
		onUpdate:     onUpdate,
		logger:       logger,
	}
}

// HandleMetrics handles POST /ingest/v1/metrics.
func (g *Gateway) HandleMetrics(w http.ResponseWriter, r *http.Request) {
	host, ok := g.authenticateAndLimit(w, r)
	if !ok {
		return
	}

	raw, status, errMsg := g.readBoundedBody(w, r)
	if status != 0 {
		writeJSON(w, status, map[string]any{"error": errMsg})
		return
	}

	var payload MetricsPayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json payload"})
		return
	}

	if len(payload.Metrics) == 0 && !payload.HasContainers {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "empty payload"})
		return
	}
	if len(payload.Metrics)+len(payload.Containers) > MaxBatchItems {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{
			"error": "batch exceeds maximum allowed items (2000)",
		})
		return
	}

	now := time.Now().Unix()
	for i := range payload.Metrics {
		// Force-override host_id from authenticated token record to prevent spoofing.
		payload.Metrics[i].HostID = host.ID
		payload.Metrics[i] = sanitizeHostMetric(payload.Metrics[i], now)
	}
	for i := range payload.Containers {
		payload.Containers[i].HostID = host.ID
		payload.Containers[i] = sanitizeContainerMetric(payload.Containers[i], now)
	}

	hasContainers := payload.HasContainers || len(payload.Containers) > 0
	if err := g.store.IngestHostBatch(r.Context(), host.ID, payload.Meta, payload.Metrics, payload.Containers, hasContainers); err != nil {
		g.logger.Error("ingest batch failed", "host_id", host.ID, "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to store metrics"})
		return
	}

	if payload.DBSnapshot != nil {
		dbSnap := *payload.DBSnapshot
		dbSnap.HostID = host.ID
		if dbSnap.TS <= 0 || dbSnap.TS > now+300 {
			dbSnap.TS = now
		}
		if _, err := g.store.SaveDBSnapshot(r.Context(), dbSnap); err != nil {
			g.logger.Warn("save pushed db snapshot failed", "host_id", host.ID, "err", err)
		} else {
			_ = g.store.EnsureDefaultDBAlertRules(r.Context())
		}
	}

	if g.onUpdate != nil {
		g.onUpdate(host.ID)
	}

	writeJSON(w, http.StatusAccepted, map[string]any{
		"ok":          true,
		"host_id":     host.ID,
		"accepted":    len(payload.Metrics),
		"containers":  len(payload.Containers),
		"config_etag": host.ConfigETag,
	})
}

// HandleHeartbeat handles POST /ingest/v1/heartbeat.
func (g *Gateway) HandleHeartbeat(w http.ResponseWriter, r *http.Request) {
	host, ok := g.authenticateAndLimit(w, r)
	if !ok {
		return
	}

	raw, status, errMsg := g.readBoundedBody(w, r)
	if status != 0 {
		writeJSON(w, status, map[string]any{"error": errMsg})
		return
	}

	var payload HeartbeatPayload
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &payload); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json payload"})
			return
		}
	}

	now := time.Now().Unix()
	if err := g.store.TouchHostHeartbeat(r.Context(), host.ID, payload.AgentVersion, payload.Meta, now); err != nil {
		g.logger.Error("heartbeat update failed", "host_id", host.ID, "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "heartbeat failed"})
		return
	}

	resp := HeartbeatResponse{
		OK:         true,
		ServerTime: now,
		ConfigETag: host.ConfigETag,
	}
	if payload.ConfigETag != host.ConfigETag {
		cfgCopy := host.Config
		resp.ConfigUpdate = &cfgCopy
	}

	if g.onUpdate != nil {
		g.onUpdate(host.ID)
	}

	writeJSON(w, http.StatusOK, resp)
}

func (g *Gateway) authenticateAndLimit(w http.ResponseWriter, r *http.Request) (store.Host, bool) {
	clientIP := security.ClientIP(r, g.cfg.TrustProxy)
	if !g.ipLimiter.Allow(clientIP) {
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": "ip rate limit exceeded"})
		return store.Host{}, false
	}

	token := extractBearerToken(r.Header.Get("Authorization"))
	if token == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "missing bearer token"})
		return store.Host{}, false
	}
	tokenHash := security.HashToken(token)
	if !g.tokenLimiter.Allow(tokenHash) {
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": "token rate limit exceeded"})
		return store.Host{}, false
	}

	host, err := g.store.GetHostByTokenHash(r.Context(), tokenHash)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "invalid host token"})
			return store.Host{}, false
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "auth lookup failed"})
		return store.Host{}, false
	}
	if !security.EqualTokenHash(host.TokenHash, tokenHash) {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "invalid host token"})
		return store.Host{}, false
	}
	return host, true
}

// readBoundedBody enforces hard size limits on both compressed and decompressed payloads (anti-gzip-bomb).
func (g *Gateway) readBoundedBody(w http.ResponseWriter, r *http.Request) ([]byte, int, string) {
	maxBytes := g.cfg.IngestMaxBytes
	if maxBytes <= 0 {
		maxBytes = 4 * 1024 * 1024
	}
	limitedWire := http.MaxBytesReader(w, r.Body, maxBytes)
	defer limitedWire.Close()

	var reader io.Reader = limitedWire
	enc := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Encoding")))
	if enc == "gzip" {
		gz, err := gzip.NewReader(limitedWire)
		if err != nil {
			return nil, http.StatusBadRequest, "invalid gzip stream"
		}
		defer gz.Close()
		reader = io.LimitReader(gz, maxBytes+1)
	} else if enc != "" && enc != "identity" {
		return nil, http.StatusUnsupportedMediaType, "unsupported content-encoding"
	} else {
		reader = io.LimitReader(limitedWire, maxBytes+1)
	}

	raw, err := io.ReadAll(reader)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return nil, http.StatusRequestEntityTooLarge, "request body exceeds maximum size"
		}
		return nil, http.StatusBadRequest, "failed to read request body"
	}
	if int64(len(raw)) > maxBytes {
		return nil, http.StatusRequestEntityTooLarge, "decompressed body exceeds maximum size"
	}
	return raw, 0, ""
}

func extractBearerToken(header string) string {
	header = strings.TrimSpace(header)
	if len(header) < 8 {
		return ""
	}
	if !strings.EqualFold(header[:7], "Bearer ") {
		return ""
	}
	return strings.TrimSpace(header[7:])
}

func sanitizeHostMetric(p store.HostMetricPoint, now int64) store.HostMetricPoint {
	if p.TS <= 0 || p.TS > now+300 {
		p.TS = now
	}
	p.CPUPct = clampPct(p.CPUPct)
	p.MemPct = clampPct(p.MemPct)
	p.SwapPct = clampPct(p.SwapPct)
	p.DiskPct = clampPct(p.DiskPct)
	p.DiskReadBPS = nonNegFinite(p.DiskReadBPS)
	p.DiskWriteBPS = nonNegFinite(p.DiskWriteBPS)
	p.NetRxBPS = nonNegFinite(p.NetRxBPS)
	p.NetTxBPS = nonNegFinite(p.NetTxBPS)
	p.Load1 = nonNegFinite(p.Load1)
	p.Load5 = nonNegFinite(p.Load5)
	p.Load15 = nonNegFinite(p.Load15)
	if p.ProcsTotal < 0 {
		p.ProcsTotal = 0
	}
	if p.ProcsRunning < 0 {
		p.ProcsRunning = 0
	}
	return p
}

func sanitizeContainerMetric(c store.ContainerMetric, now int64) store.ContainerMetric {
	if c.TS <= 0 || c.TS > now+300 {
		c.TS = now
	}
	c.CPUPct = nonNegFinite(c.CPUPct)
	c.MemPct = clampPct(c.MemPct)
	c.NetRxBPS = nonNegFinite(c.NetRxBPS)
	c.NetTxBPS = nonNegFinite(c.NetTxBPS)
	c.BlockReadBPS = nonNegFinite(c.BlockReadBPS)
	c.BlockWriteBPS = nonNegFinite(c.BlockWriteBPS)
	if c.PIDs < 0 {
		c.PIDs = 0
	}
	return c
}

func clampPct(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}

func nonNegFinite(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return 0
	}
	return v
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
