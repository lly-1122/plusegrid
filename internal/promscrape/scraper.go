package promscrape

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/pulsegrid/pulsegrid/internal/monitor"
	"github.com/pulsegrid/pulsegrid/internal/store"
)

const (
	maxMetricsBodyBytes = 2 * 1024 * 1024 // 2 MiB safety cap
	defaultScrapeSec    = 30
	defaultTimeoutSec   = 8
	warmupDelay         = 2500 * time.Millisecond
)

// ValidateScrapeURL validates a Prometheus exporter scrape URL.
func ValidateScrapeURL(raw string) (string, error) {
	uStr := strings.TrimSpace(raw)
	if uStr == "" {
		return "", errors.New("scrape_url is required for prometheus mode")
	}
	if len(uStr) > 512 {
		return "", errors.New("scrape_url is too long")
	}
	u, err := url.Parse(uStr)
	if err != nil {
		return "", fmt.Errorf("invalid scrape_url: %w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", errors.New("scrape_url must use http or https scheme")
	}
	if u.Hostname() == "" {
		return "", errors.New("scrape_url must include a host")
	}
	return u.String(), nil
}

// Options configures the Prometheus Pull Scraper Scheduler.
type Options struct {
	DefaultProxyURL string
	MaxConcurrency  int
	TickInterval    time.Duration
	OnHostUpdated   func(hostID string)
	Logger          *slog.Logger
	HTTPClient      *http.Client
}

// Scheduler periodically pulls /metrics from all Prometheus-mode hosts and persists telemetry into SQLite.
type Scheduler struct {
	store           *store.Store
	tracker         *StateTracker
	client          *http.Client
	defaultProxyURL string
	tickInterval    time.Duration
	sem             chan struct{}
	onHostUpdated   func(hostID string)
	logger          *slog.Logger

	mu             sync.Mutex
	proxyClients   map[string]*http.Client
	lastAttempt    map[string]time.Time
	inFlight       map[string]bool
	hostLocks      map[string]*sync.Mutex

	wg sync.WaitGroup
}

// NewScheduler constructs a Prometheus Pull Scheduler.
func NewScheduler(st *store.Store, opts Options) *Scheduler {
	conc := opts.MaxConcurrency
	if conc <= 0 {
		conc = 4
	}
	tick := opts.TickInterval
	if tick <= 0 {
		tick = 5 * time.Second
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	client := opts.HTTPClient
	if client == nil {
		// Explicitly disable proxy so LAN scrapes (192.168.1.x) are never hijacked by host HTTP_PROXY.
		client = &http.Client{
			Transport: &http.Transport{
				Proxy:               nil,
				MaxIdleConns:        16,
				MaxIdleConnsPerHost: 2,
				IdleConnTimeout:     60 * time.Second,
			},
		}
	}
	return &Scheduler{
		store:           st,
		tracker:         NewStateTracker(),
		client:          client,
		defaultProxyURL: strings.TrimSpace(opts.DefaultProxyURL),
		tickInterval:    tick,
		sem:             make(chan struct{}, conc),
		onHostUpdated:   opts.OnHostUpdated,
		logger:          logger,
		proxyClients:    make(map[string]*http.Client),
		lastAttempt:     make(map[string]time.Time),
		inFlight:        make(map[string]bool),
		hostLocks:       make(map[string]*sync.Mutex),
	}
}

func (s *Scheduler) clientForHost(cfg store.HostConfig) (*http.Client, error) {
	proxyURL := strings.TrimSpace(cfg.ProxyURL)
	if proxyURL == "" && cfg.UseDefaultProxy {
		proxyURL = s.defaultProxyURL
	}
	if proxyURL == "" {
		return s.client, nil
	}
	s.mu.Lock()
	if cl, ok := s.proxyClients[proxyURL]; ok {
		s.mu.Unlock()
		return cl, nil
	}
	s.mu.Unlock()

	dialFn, err := monitor.NewProxyDialer(proxyURL, &net.Dialer{Timeout: 10 * time.Second})
	if err != nil {
		return nil, err
	}
	cl := &http.Client{
		Transport: &http.Transport{
			Proxy:               nil,
			DialContext:         dialFn,
			MaxIdleConns:        8,
			MaxIdleConnsPerHost: 2,
			IdleConnTimeout:     60 * time.Second,
		},
	}
	s.mu.Lock()
	s.proxyClients[proxyURL] = cl
	s.mu.Unlock()
	return cl, nil
}

func (s *Scheduler) hostMutex(hostID string) *sync.Mutex {
	s.mu.Lock()
	m := s.hostLocks[hostID]
	if m == nil {
		m = &sync.Mutex{}
		s.hostLocks[hostID] = m
	}
	s.mu.Unlock()
	return m
}

// ResetHost clears counter baselines and scheduling timestamps for a host.
func (s *Scheduler) ResetHost(hostID string) {
	s.tracker.ResetHost(hostID)
	s.mu.Lock()
	delete(s.lastAttempt, hostID)
	s.mu.Unlock()
}

// Start launches the background scrape scheduler loop.
func (s *Scheduler) Start(ctx context.Context) {
	// Preload MAC -> friendly name cache from persisted gateway snapshots so AP stations
	// display device names immediately after server restart regardless of scrape order.
	if snaps, err := s.store.ListAllRouterSnapshots(ctx); err == nil {
		s.tracker.SeedMACNames(snaps)
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		// Immediate initial sweep on startup
		s.sweep(ctx)

		ticker := time.NewTicker(s.tickInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.sweep(ctx)
			}
		}
	}()
}

// Wait blocks until the background loop and any active scrapes complete.
func (s *Scheduler) Wait() {
	s.wg.Wait()
}

func (s *Scheduler) sweep(ctx context.Context) {
	hosts, err := s.store.ListPrometheusHosts(ctx)
	if err != nil {
		if ctx.Err() == nil {
			s.logger.Warn("promscrape list hosts failed", "err", err)
		}
		return
	}
	now := time.Now()
	for _, h := range hosts {
		interval := time.Duration(h.Config.IntervalSec) * time.Second
		if interval < 5*time.Second {
			interval = defaultScrapeSec * time.Second
		}

		s.mu.Lock()
		busy := s.inFlight[h.ID]
		last := s.lastAttempt[h.ID]
		due := !busy && (last.IsZero() || now.Sub(last) >= interval)
		if due {
			s.inFlight[h.ID] = true
			s.lastAttempt[h.ID] = now
		}
		s.mu.Unlock()

		if !due {
			continue
		}

		hostCopy := h
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			defer func() {
				s.mu.Lock()
				delete(s.inFlight, hostCopy.ID)
				s.mu.Unlock()
			}()

			select {
			case s.sem <- struct{}{}:
				defer func() { <-s.sem }()
			case <-ctx.Done():
				return
			}

			res, err := s.scrapeHost(ctx, hostCopy)
			if err != nil {
				if ctx.Err() == nil {
					s.logger.Warn("prometheus scrape failed", "host", hostCopy.Name, "url", hostCopy.Config.ScrapeURL, "err", err)
				}
				return
			}

			// If this was a fresh baseline (first scrape after boot/add), schedule one quick
			// warmup scrape so CPU% and WAN throughput populate cleanly without waiting a full interval.
			if !res.HasRateDelta && ctx.Err() == nil {
				timer := time.NewTimer(warmupDelay)
				select {
				case <-ctx.Done():
					timer.Stop()
					return
				case <-timer.C:
					_, _ = s.scrapeHost(ctx, hostCopy)
				}
			}
		}()
	}
}

// ScrapeHostNow performs an immediate on-demand scrape for a single Prometheus host.
func (s *Scheduler) ScrapeHostNow(ctx context.Context, hostID string) (store.RouterSnapshot, error) {
	res, err := s.scrapeHostByID(ctx, hostID)
	if err != nil {
		return store.RouterSnapshot{}, err
	}
	return res.Snapshot, nil
}

// ScrapeHostWithWarmup performs an immediate scrape and, if it only established a fresh counter
// baseline, follows up once after warmupDelay so rate-based metrics populate without waiting a full interval.
func (s *Scheduler) ScrapeHostWithWarmup(ctx context.Context, hostID string) {
	res, err := s.scrapeHostByID(ctx, hostID)
	if err != nil || res.HasRateDelta || ctx.Err() != nil {
		return
	}
	timer := time.NewTimer(warmupDelay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return
	case <-timer.C:
		_, _ = s.scrapeHostByID(ctx, hostID)
	}
}

func (s *Scheduler) scrapeHostByID(ctx context.Context, hostID string) (ConvertResult, error) {
	h, err := s.store.GetHostByID(ctx, hostID)
	if err != nil {
		return ConvertResult{}, err
	}
	if !h.Config.IsPrometheusPull() || h.Config.ScrapeURL == "" {
		return ConvertResult{}, errors.New("host is not configured for prometheus pull")
	}
	res, err := s.scrapeHost(ctx, h)
	if err != nil {
		return ConvertResult{}, err
	}
	s.mu.Lock()
	s.lastAttempt[hostID] = time.Now()
	s.mu.Unlock()
	return res, nil
}

func (s *Scheduler) scrapeHost(ctx context.Context, h store.Host) (ConvertResult, error) {
	hl := s.hostMutex(h.ID)
	hl.Lock()
	defer hl.Unlock()

	timeoutSec := h.Config.ScrapeTimeout
	if timeoutSec <= 0 {
		timeoutSec = defaultTimeoutSec
	}
	if timeoutSec > 30 {
		timeoutSec = 30
	}
	reqCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSec)*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, h.Config.ScrapeURL, nil)
	if err != nil {
		_ = s.store.UpdateRouterScrapeError(ctx, h.ID, err.Error())
		return ConvertResult{}, err
	}
	req.Header.Set("Accept", "text/plain; version=0.0.4; charset=utf-8, */*;q=0.1")
	req.Header.Set("User-Agent", "PulseGrid-PromScrape/1.0")

	httpClient, err := s.clientForHost(h.Config)
	if err != nil {
		_ = s.store.UpdateRouterScrapeError(ctx, h.ID, err.Error())
		return ConvertResult{}, err
	}
	start := time.Now()
	resp, err := httpClient.Do(req)
	if err != nil {
		_ = s.store.UpdateRouterScrapeError(ctx, h.ID, err.Error())
		return ConvertResult{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		err := fmt.Errorf("unexpected HTTP status %d", resp.StatusCode)
		_ = s.store.UpdateRouterScrapeError(ctx, h.ID, err.Error())
		return ConvertResult{}, err
	}

	ms, err := ParseText(io.LimitReader(resp.Body, maxMetricsBodyBytes))
	scrapeMS := time.Since(start).Milliseconds()
	if err != nil {
		_ = s.store.UpdateRouterScrapeError(ctx, h.ID, err.Error())
		return ConvertResult{}, err
	}
	if ms.Total == 0 {
		err := errors.New("empty metrics response")
		_ = s.store.UpdateRouterScrapeError(ctx, h.ID, err.Error())
		return ConvertResult{}, err
	}

	now := time.Now()
	nowUnix := now.Unix()
	res := s.tracker.ConvertAt(h, ms, now, scrapeMS)

	if res.HasRateDelta && res.HostPoint != nil {
		if err := s.store.IngestHostBatch(ctx, h.ID, res.Meta, []store.HostMetricPoint{*res.HostPoint}, nil, false); err != nil {
			return res, err
		}
	} else {
		// First scrape or post-reboot baseline: bring host online and update metadata without writing a rate spike.
		if err := s.store.TouchHostHeartbeat(ctx, h.ID, "prom-pull", res.Meta, nowUnix); err != nil {
			return res, err
		}
	}

	if err := s.store.UpsertRouterSnapshot(ctx, res.Snapshot, res.RouterPoint); err != nil {
		return res, err
	}

	if s.onHostUpdated != nil {
		s.onHostUpdated(h.ID)
	}
	return res, nil
}
