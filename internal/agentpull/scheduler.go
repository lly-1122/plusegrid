package agentpull

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pulsegrid/pulsegrid/agent/pullserver"
	"github.com/pulsegrid/pulsegrid/internal/monitor"
	"github.com/pulsegrid/pulsegrid/internal/security"
	"github.com/pulsegrid/pulsegrid/internal/store"
)

const (
	maxPullSnapshotBytes = 4 * 1024 * 1024 // 4 MiB decompressed cap
	defaultIntervalSec   = 15
	defaultTimeoutSec    = 10
)

// ValidatePullURL validates and normalizes a passive pulsegrid-agent base URL (e.g. http://192.0.2.10:9109).
func ValidatePullURL(raw string) (string, error) {
	uStr := strings.TrimSpace(raw)
	if uStr == "" {
		return "", errors.New("pull_url is required for passive pull mode")
	}
	if len(uStr) > 512 {
		return "", errors.New("pull_url is too long")
	}
	u, err := url.Parse(uStr)
	if err != nil {
		return "", fmt.Errorf("invalid pull_url: %w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", errors.New("pull_url must use http or https scheme")
	}
	if u.Hostname() == "" {
		return "", errors.New("pull_url must include a host")
	}
	u.RawQuery = ""
	u.Fragment = ""
	cleanPath := strings.TrimRight(u.Path, "/")
	cleanPath = strings.TrimSuffix(cleanPath, "/pull/v1/snapshot")
	u.Path = cleanPath
	return strings.TrimRight(u.String(), "/"), nil
}

// Options configures the passive Agent Pull Scheduler.
type Options struct {
	DefaultProxyURL string
	MaxConcurrency  int
	TickInterval    time.Duration
	OnHostUpdated   func(hostID string)
	Logger          *slog.Logger
}

// PullTestResult summarizes an interactive connectivity & auth test from AddHostModal.
type PullTestResult struct {
	OK           bool   `json:"ok"`
	LatencyMS    int64  `json:"latency_ms"`
	AgentVersion string `json:"agent_version,omitempty"`
	Hostname     string `json:"hostname,omitempty"`
	OSArch       string `json:"os_arch,omitempty"`
	DBDetected   bool   `json:"db_detected"`
	DBEngine     string `json:"db_engine,omitempty"`
	DBStatus     string `json:"db_status,omitempty"`
	Error        string `json:"error,omitempty"`
}

// Scheduler periodically pulls snapshots from all passive Pull-Mode pulsegrid-agents (directly or via SOCKS5/HTTP proxy).
type Scheduler struct {
	store           *store.Store
	defaultProxyURL string
	tickInterval    time.Duration
	sem             chan struct{}
	onHostUpdated   func(hostID string)
	logger          *slog.Logger

	mu           sync.Mutex
	transports   map[string]*http.Transport
	lastAttempt  map[string]time.Time
	lastPulledTS map[string]int64
	inFlight     map[string]bool
	hostLocks    map[string]*sync.Mutex

	wg sync.WaitGroup
}

// NewScheduler constructs an Agent Pull Scheduler.
func NewScheduler(st *store.Store, opts Options) *Scheduler {
	conc := opts.MaxConcurrency
	if conc <= 0 {
		conc = 6
	}
	tick := opts.TickInterval
	if tick <= 0 {
		tick = 3 * time.Second
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return &Scheduler{
		store:           st,
		defaultProxyURL: strings.TrimSpace(opts.DefaultProxyURL),
		tickInterval:    tick,
		sem:             make(chan struct{}, conc),
		onHostUpdated:   opts.OnHostUpdated,
		logger:          logger,
		transports:      make(map[string]*http.Transport),
		lastAttempt:     make(map[string]time.Time),
		lastPulledTS:    make(map[string]int64),
		inFlight:        make(map[string]bool),
		hostLocks:       make(map[string]*sync.Mutex),
	}
}

// Start runs the periodic pull loop until ctx is canceled.
func (s *Scheduler) Start(ctx context.Context) {
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.evaluateDueHosts(ctx)

		ticker := time.NewTicker(s.tickInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.evaluateDueHosts(ctx)
			}
		}
	}()
}

// Wait blocks until the scheduler loop and all in-flight pulls finish.
func (s *Scheduler) Wait() {
	s.wg.Wait()
	s.mu.Lock()
	for _, tr := range s.transports {
		tr.CloseIdleConnections()
	}
	s.mu.Unlock()
}

// ResetHost clears cached pull timestamps and attempt markers for a deleted or updated host.
func (s *Scheduler) ResetHost(hostID string) {
	s.mu.Lock()
	delete(s.lastAttempt, hostID)
	delete(s.lastPulledTS, hostID)
	s.mu.Unlock()
}

func (s *Scheduler) hostMutex(hostID string) *sync.Mutex {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, ok := s.hostLocks[hostID]
	if !ok {
		m = &sync.Mutex{}
		s.hostLocks[hostID] = m
	}
	return m
}

func (s *Scheduler) effectiveProxyURL(cfg store.HostConfig) string {
	if p := strings.TrimSpace(cfg.ProxyURL); p != "" {
		return p
	}
	if cfg.UseDefaultProxy {
		return s.defaultProxyURL
	}
	return ""
}

func (s *Scheduler) transportForProxy(proxyURL string) (*http.Transport, error) {
	key := strings.TrimSpace(proxyURL)
	s.mu.Lock()
	if tr, ok := s.transports[key]; ok {
		s.mu.Unlock()
		return tr, nil
	}
	s.mu.Unlock()

	baseDialer := &net.Dialer{
		Timeout:   10 * time.Second,
		KeepAlive: 30 * time.Second,
	}
	dialFn, err := monitor.NewProxyDialer(key, baseDialer)
	if err != nil {
		return nil, err
	}
	tr := &http.Transport{
		DialContext:           dialFn,
		MaxIdleConns:          16,
		MaxIdleConnsPerHost:   2,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   8 * time.Second,
		ResponseHeaderTimeout: 12 * time.Second,
		DisableCompression:    true, // handled explicitly with bounded gzip reader
	}

	s.mu.Lock()
	if existing, ok := s.transports[key]; ok {
		s.mu.Unlock()
		return existing, nil
	}
	s.transports[key] = tr
	s.mu.Unlock()
	return tr, nil
}

func (s *Scheduler) evaluateDueHosts(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	hosts, err := s.store.ListHostOverviews(ctx, time.Now(), 90*time.Second)
	if err != nil {
		if ctx.Err() == nil {
			s.logger.Warn("agentpull: list hosts failed", "err", err)
		}
		return
	}

	now := time.Now()
	for _, ov := range hosts {
		h := ov.Host
		if !h.Config.IsAgentPull() || strings.TrimSpace(h.Config.PullURL) == "" {
			continue
		}
		intervalSec := h.Config.IntervalSec
		if intervalSec < 5 {
			intervalSec = defaultIntervalSec
		}

		s.mu.Lock()
		if s.inFlight[h.ID] {
			s.mu.Unlock()
			continue
		}
		last := s.lastAttempt[h.ID]
		if !last.IsZero() && now.Sub(last) < time.Duration(intervalSec)*time.Second {
			s.mu.Unlock()
			continue
		}
		s.inFlight[h.ID] = true
		s.lastAttempt[h.ID] = now
		s.mu.Unlock()

		s.wg.Add(1)
		go func(hostItem store.Host) {
			defer s.wg.Done()
			defer func() {
				s.mu.Lock()
				delete(s.inFlight, hostItem.ID)
				s.mu.Unlock()
			}()

			select {
			case s.sem <- struct{}{}:
				defer func() { <-s.sem }()
			case <-ctx.Done():
				return
			}

			if _, err := s.pullAndPersist(ctx, hostItem); err != nil && ctx.Err() == nil {
				s.logger.Debug("agentpull: pull failed", "host_id", hostItem.ID, "name", hostItem.Name, "err", err)
			}
		}(h)
	}
}

// PullHostNow performs an immediate synchronous pull for an agent_pull host.
func (s *Scheduler) PullHostNow(ctx context.Context, hostID string) (*pullserver.SnapshotResponse, error) {
	h, err := s.store.GetHostByID(ctx, hostID)
	if err != nil {
		return nil, err
	}
	if !h.Config.IsAgentPull() {
		return nil, errors.New("host is not configured for passive agent_pull mode")
	}
	s.mu.Lock()
	s.lastAttempt[h.ID] = time.Now()
	s.mu.Unlock()
	return s.pullAndPersist(ctx, h)
}

// TestEndpoint probes a passive pulsegrid-agent endpoint without modifying SQLite state.
func (s *Scheduler) TestEndpoint(ctx context.Context, pullURL, tokenHash, proxyURL string, useDefaultProxy bool, timeoutSec int) PullTestResult {
	started := time.Now()
	baseURL, err := ValidatePullURL(pullURL)
	if err != nil {
		return PullTestResult{OK: false, Error: err.Error()}
	}
	effProxy := strings.TrimSpace(proxyURL)
	if effProxy == "" && useDefaultProxy {
		effProxy = s.defaultProxyURL
	}
	if err := monitor.ValidateProxyURL(effProxy); err != nil {
		return PullTestResult{OK: false, Error: err.Error()}
	}
	if timeoutSec < 2 || timeoutSec > 30 {
		timeoutSec = defaultTimeoutSec
	}

	snap, err := s.fetchSnapshot(ctx, baseURL, tokenHash, effProxy, 0, time.Duration(timeoutSec)*time.Second)
	latMS := time.Since(started).Milliseconds()
	if err != nil {
		return PullTestResult{
			OK:        false,
			LatencyMS: latMS,
			Error:     err.Error(),
		}
	}

	res := PullTestResult{
		OK:           true,
		LatencyMS:    latMS,
		AgentVersion: snap.AgentVersion,
	}
	if snap.Meta != nil {
		res.Hostname = snap.Meta.Hostname
		if snap.Meta.OS != "" {
			res.OSArch = snap.Meta.OS + "/" + snap.Meta.Arch
		}
	}
	if snap.DBSnapshot != nil {
		res.DBDetected = true
		res.DBEngine = snap.DBSnapshot.Engine
		res.DBStatus = snap.DBSnapshot.Status
	}
	return res
}

func (s *Scheduler) pullAndPersist(ctx context.Context, h store.Host) (*pullserver.SnapshotResponse, error) {
	hLock := s.hostMutex(h.ID)
	hLock.Lock()
	defer hLock.Unlock()

	baseURL, err := ValidatePullURL(h.Config.PullURL)
	if err != nil {
		return nil, err
	}
	timeoutSec := h.Config.ScrapeTimeout
	if timeoutSec < 2 || timeoutSec > 30 {
		timeoutSec = defaultTimeoutSec
	}

	s.mu.Lock()
	sinceTS := s.lastPulledTS[h.ID]
	s.mu.Unlock()
	if sinceTS == 0 && h.LastSeenAt > 0 {
		sinceTS = h.LastSeenAt
	}

	effProxy := s.effectiveProxyURL(h.Config)
	snap, err := s.fetchSnapshot(ctx, baseURL, h.TokenHash, effProxy, sinceTS, time.Duration(timeoutSec)*time.Second)
	if err != nil {
		// If DB monitoring is active on this host and the DB snapshot already exists, keep host last_seen_at untouched so normal offline detection handles dead hosts cleanly.
		return nil, err
	}

	now := time.Now().Unix()
	var maxTS int64
	pts := make([]store.HostMetricPoint, 0, len(snap.Metrics))
	for _, p := range snap.Metrics {
		p.HostID = h.ID
		p = sanitizeHostMetric(p, now)
		if p.TS > maxTS {
			maxTS = p.TS
		}
		pts = append(pts, p)
	}
	ctrs := make([]store.ContainerMetric, 0, len(snap.Containers))
	for _, c := range snap.Containers {
		c.HostID = h.ID
		c = sanitizeContainerMetric(c, now)
		ctrs = append(ctrs, c)
	}

	hasCtrs := snap.HasContainers || len(ctrs) > 0
	if len(pts) > 0 || hasCtrs {
		if err := s.store.IngestHostBatch(ctx, h.ID, snap.Meta, pts, ctrs, hasCtrs); err != nil {
			return nil, fmt.Errorf("ingest pulled batch: %w", err)
		}
	}
	if err := s.store.TouchHostHeartbeat(ctx, h.ID, snap.AgentVersion, snap.Meta, now); err != nil {
		return nil, fmt.Errorf("touch pulled host heartbeat: %w", err)
	}

	if snap.DBSnapshot != nil {
		dbSnap := *snap.DBSnapshot
		dbSnap.HostID = h.ID
		if dbSnap.TS <= 0 || dbSnap.TS > now+300 {
			dbSnap.TS = now
		}
		if _, err := s.store.SaveDBSnapshot(ctx, dbSnap); err != nil {
			s.logger.Warn("agentpull: save db snapshot failed", "host_id", h.ID, "err", err)
		} else {
			_ = s.store.EnsureDefaultDBAlertRules(ctx)
		}
	}

	if maxTS > 0 {
		s.mu.Lock()
		if maxTS > s.lastPulledTS[h.ID] {
			s.lastPulledTS[h.ID] = maxTS
		}
		s.mu.Unlock()
	}

	if s.onHostUpdated != nil {
		s.onHostUpdated(h.ID)
	}
	return snap, nil
}

func (s *Scheduler) fetchSnapshot(
	ctx context.Context,
	baseURL, tokenHash, proxyURL string,
	sinceTS int64,
	timeout time.Duration,
) (*pullserver.SnapshotResponse, error) {
	tr, err := s.transportForProxy(proxyURL)
	if err != nil {
		return nil, err
	}
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	endpoint := baseURL + "/pull/v1/snapshot"
	if sinceTS > 0 {
		endpoint += "?since=" + strconv.FormatInt(sinceTS, 10)
	}
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Accept-Encoding", "gzip")
	req.Header.Set("User-Agent", "PulseGrid-Puller/1.0")
	security.ApplyPullAuth(req, tokenHash, time.Now())

	resp, err := tr.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	var reader io.Reader = io.LimitReader(resp.Body, maxPullSnapshotBytes+1)
	if strings.EqualFold(strings.TrimSpace(resp.Header.Get("Content-Encoding")), "gzip") {
		gz, err := gzip.NewReader(io.LimitReader(resp.Body, maxPullSnapshotBytes))
		if err != nil {
			return nil, fmt.Errorf("invalid gzip response: %w", err)
		}
		defer gz.Close()
		reader = io.LimitReader(gz, maxPullSnapshotBytes+1)
	}

	body, err := io.ReadAll(reader)
	if err != nil {
		return nil, fmt.Errorf("read pull body: %w", err)
	}
	if len(body) > maxPullSnapshotBytes {
		return nil, errors.New("pull snapshot exceeds 4 MiB safety limit")
	}

	if resp.StatusCode != http.StatusOK {
		var errPayload struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(body, &errPayload)
		if errPayload.Error != "" {
			return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, errPayload.Error)
		}
		return nil, fmt.Errorf("HTTP %d from pull agent", resp.StatusCode)
	}

	var parsed pullserver.SnapshotResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("invalid snapshot json: %w", err)
	}
	return &parsed, nil
}

func sanitizeHostMetric(p store.HostMetricPoint, now int64) store.HostMetricPoint {
	if p.TS <= 0 || p.TS > now+300 {
		p.TS = now
	}
	p.CPUPct = clampPct(p.CPUPct)
	p.MemPct = clampPct(p.MemPct)
	p.SwapPct = clampPct(p.SwapPct)
	p.DiskPct = clampPct(p.DiskPct)
	p.DiskReadBPS = nonNeg(p.DiskReadBPS)
	p.DiskWriteBPS = nonNeg(p.DiskWriteBPS)
	p.NetRxBPS = nonNeg(p.NetRxBPS)
	p.NetTxBPS = nonNeg(p.NetTxBPS)
	p.Load1 = nonNeg(p.Load1)
	p.Load5 = nonNeg(p.Load5)
	p.Load15 = nonNeg(p.Load15)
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
	c.CPUPct = nonNeg(c.CPUPct)
	c.MemPct = clampPct(c.MemPct)
	c.NetRxBPS = nonNeg(c.NetRxBPS)
	c.NetTxBPS = nonNeg(c.NetTxBPS)
	c.BlockReadBPS = nonNeg(c.BlockReadBPS)
	c.BlockWriteBPS = nonNeg(c.BlockWriteBPS)
	if c.PIDs < 0 {
		c.PIDs = 0
	}
	return c
}

func clampPct(v float64) float64 {
	v = nonNeg(v)
	if v > 100 {
		return 100
	}
	return v
}

func nonNeg(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return 0
	}
	return v
}
