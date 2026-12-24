package pullserver

import (
	"compress/gzip"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pulsegrid/pulsegrid/internal/security"
	"github.com/pulsegrid/pulsegrid/internal/store"
	"github.com/pulsegrid/pulsegrid/internal/version"
)

// SnapshotResponse is the Gzip-compressible JSON payload served by pulsegrid-agent in passive Pull Mode.
type SnapshotResponse struct {
	OK            bool                    `json:"ok"`
	AgentVersion  string                  `json:"agent_version"`
	ServerTime    int64                   `json:"server_time"`
	Meta          *store.HostMetaUpdate   `json:"meta,omitempty"`
	Metrics       []store.HostMetricPoint `json:"metrics"`
	Containers    []store.ContainerMetric `json:"containers,omitempty"`
	HasContainers bool                    `json:"has_containers"`
	DBSnapshot    *store.DBSnapshot       `json:"db_snapshot,omitempty"`
}

// Server buffers local read-only telemetry in memory and serves authenticated GET /pull/v1/snapshot requests.
type Server struct {
	tokenHash string
	limiter   *security.LRURateLimiter
	nowFn     func() time.Time

	mu            sync.RWMutex
	maxBuf        int
	metricsBuf    []store.HostMetricPoint
	latestMeta    *store.HostMetaUpdate
	containers    []store.ContainerMetric
	hasContainers bool
	latestDB      *store.DBSnapshot
}

// New constructs a passive Pull Mode telemetry server authenticating requests against rawToken's SHA-256 hash.
func New(rawToken string, maxBuf int) *Server {
	if maxBuf <= 0 {
		maxBuf = 120
	}
	return &Server{
		tokenHash:  security.HashToken(strings.TrimSpace(rawToken)),
		limiter:    security.NewLRURateLimiter(1024, 120),
		nowFn:      time.Now,
		maxBuf:     maxBuf,
		metricsBuf: make([]store.HostMetricPoint, 0, maxBuf),
	}
}

// Update records a new sampled point and latest metadata/container/database snapshots into the ring buffer.
func (s *Server) Update(
	meta *store.HostMetaUpdate,
	pt store.HostMetricPoint,
	containers []store.ContainerMetric,
	hasContainers bool,
	dbSnap *store.DBSnapshot,
) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if meta != nil {
		cp := *meta
		s.latestMeta = &cp
	}
	if len(s.metricsBuf) >= s.maxBuf {
		copy(s.metricsBuf, s.metricsBuf[1:])
		s.metricsBuf[s.maxBuf-1] = pt
	} else {
		s.metricsBuf = append(s.metricsBuf, pt)
	}
	if hasContainers {
		cpList := make([]store.ContainerMetric, len(containers))
		copy(cpList, containers)
		s.containers = cpList
		s.hasContainers = true
	} else {
		s.containers = nil
		s.hasContainers = false
	}
	if dbSnap != nil {
		cpDB := *dbSnap
		s.latestDB = &cpDB
	}
}

// Handler returns an http.Handler exposing /healthz and authenticated /pull/v1/snapshot.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status": "ok",
			"mode":   "pull",
		})
	})
	mux.HandleFunc("GET /pull/v1/snapshot", s.handleSnapshot)
	return mux
}

func (s *Server) handleSnapshot(w http.ResponseWriter, r *http.Request) {
	ip := security.ClientIP(r, false)
	if !s.limiter.Allow(ip) {
		writeErr(w, http.StatusTooManyRequests, "rate limit exceeded")
		return
	}
	now := s.nowFn()
	if err := security.VerifyPullHTTPRequest(r, s.tokenHash, now, security.DefaultPullSkew); err != nil {
		code := http.StatusUnauthorized
		msg := "unauthorized"
		if errors.Is(err, security.ErrExpiredPullAuth) {
			msg = "pull signature timestamp expired (check server/agent clock sync)"
		}
		writeErr(w, code, msg)
		return
	}

	var sinceTS int64
	if rawSince := strings.TrimSpace(r.URL.Query().Get("since")); rawSince != "" {
		if v, err := strconv.ParseInt(rawSince, 10, 64); err == nil && v > 0 {
			sinceTS = v
		}
	}

	s.mu.RLock()
	var metaCopy *store.HostMetaUpdate
	if s.latestMeta != nil {
		cp := *s.latestMeta
		metaCopy = &cp
	}
	pts := make([]store.HostMetricPoint, 0, len(s.metricsBuf))
	for _, p := range s.metricsBuf {
		if p.TS > sinceTS {
			pts = append(pts, p)
		}
	}
	// Always return at least the newest point if ring buffer is non-empty and caller asked for current snapshot.
	if len(pts) == 0 && len(s.metricsBuf) > 0 && sinceTS == 0 {
		pts = append(pts, s.metricsBuf[len(s.metricsBuf)-1])
	}
	var ctrsCopy []store.ContainerMetric
	if len(s.containers) > 0 {
		ctrsCopy = make([]store.ContainerMetric, len(s.containers))
		copy(ctrsCopy, s.containers)
	}
	hasCtrs := s.hasContainers
	var dbCopy *store.DBSnapshot
	if s.latestDB != nil {
		cp := *s.latestDB
		dbCopy = &cp
	}
	s.mu.RUnlock()

	resp := SnapshotResponse{
		OK:            true,
		AgentVersion:  version.Version,
		ServerTime:    now.Unix(),
		Meta:          metaCopy,
		Metrics:       pts,
		Containers:    ctrsCopy,
		HasContainers: hasCtrs,
		DBSnapshot:    dbCopy,
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		w.Header().Set("Content-Encoding", "gzip")
		gz := gzip.NewWriter(w)
		_ = json.NewEncoder(gz).Encode(resp)
		_ = gz.Close()
		return
	}
	_ = json.NewEncoder(w).Encode(resp)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": msg})
}
