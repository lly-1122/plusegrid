package monitor

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/pulsegrid/pulsegrid/internal/store"
)

// StateTransition represents a monitor state change emitted for logging and future P4 Incident engine hooks.
type StateTransition struct {
	MonitorID  string `json:"monitor_id"`
	Name       string `json:"name"`
	Type       string `json:"type"`
	Target     string `json:"target"`
	PrevStatus string `json:"prev_status"`
	NewStatus  string `json:"new_status"`
	Error      string `json:"error,omitempty"`
	TS         int64  `json:"ts"`
}

// EvaluateState applies the anti-flapping state machine and TLS expiry warning rules.
// It is a pure function so state transitions are deterministic and directly unit-testable.
func EvaluateState(m store.Monitor, out ProbeOutcome, now time.Time) (snap store.MonitorStateSnapshot, newStatus string, changed bool) {
	nowUnix := now.Unix()
	prevStatus := m.Status
	if prevStatus == "" {
		prevStatus = store.MonitorStatusPending
	}

	failThreshold := m.FailureThreshold
	if failThreshold <= 0 {
		failThreshold = 3
	}
	recoverThreshold := m.RecoveryThreshold
	if recoverThreshold <= 0 {
		recoverThreshold = 1
	}

	snap = store.MonitorStateSnapshot{
		LastCheckAt:        nowUnix,
		LastStatusChangeAt: m.LastStatusChangeAt,
		LastLatencyMS:      out.LatencyMS,
		LastStatusCode:     out.StatusCode,
		LastError:          out.Error,
		HasTLS:             out.HasTLS,
		TLSExpiryAt:        out.TLSExpiryAt,
		TLSDaysLeft:        out.TLSDaysLeft,
		TLSIssuer:          out.TLSIssuer,
		TLSSubject:         out.TLSSubject,
		TLSVerified:        out.TLSVerified,
	}

	if out.OK {
		snap.ConsecutiveFailures = 0
		snap.ConsecutiveSuccesses = m.ConsecutiveSuccesses + 1

		// Determine if TLS certificate state warrants a degraded warning.
		// When InsecureSkipVerify=true and the cert is already expired (daysLeft <= 0)
		// or expiring within cert_warn_days, classify as degraded rather than hard down.
		certDegraded := false
		if out.HasTLS {
			warnDays := m.Config.EffectiveCertWarnDays()
			if out.TLSDaysLeft <= 0 || out.TLSDaysLeft <= warnDays {
				certDegraded = true
			}
		}

		if prevStatus == store.MonitorStatusDown && snap.ConsecutiveSuccesses < recoverThreshold {
			newStatus = store.MonitorStatusDown
		} else if certDegraded {
			newStatus = store.MonitorStatusDegraded
		} else {
			newStatus = store.MonitorStatusUp
		}
	} else {
		snap.ConsecutiveSuccesses = 0
		snap.ConsecutiveFailures = m.ConsecutiveFailures + 1

		if snap.ConsecutiveFailures >= failThreshold {
			newStatus = store.MonitorStatusDown
		} else {
			newStatus = store.MonitorStatusDegraded
		}
	}

	snap.Status = newStatus
	if newStatus != prevStatus {
		changed = true
		snap.LastStatusChangeAt = nowUnix
	}
	return snap, newStatus, changed
}

// ProbeFunc allows injecting a deterministic prober in tests.
type ProbeFunc func(ctx context.Context, m store.Monitor, defaultProxyURL string) ProbeOutcome

// SchedulerOptions configures the synthetic probe scheduler.
type SchedulerOptions struct {
	DefaultProxyURL string
	MaxConcurrency  int
	TickInterval    time.Duration
	ProbeFn         ProbeFunc
	OnCheck         func(monitorID string)
	OnStateChange   func(StateTransition)
	Logger          *slog.Logger
}

// Scheduler executes enabled monitors on their configured intervals with bounded concurrency.
type Scheduler struct {
	store           *store.Store
	defaultProxyURL string
	tickInterval    time.Duration
	probeFn         ProbeFunc
	onCheck         func(monitorID string)
	onStateChange   func(StateTransition)
	logger          *slog.Logger

	sem      chan struct{}
	notifyCh chan struct{}

	mu       sync.Mutex
	monitors map[string]store.Monitor
	nextRun  map[string]time.Time
	inFlight map[string]bool
	wg       sync.WaitGroup
}

// NewScheduler constructs a probe Scheduler.
func NewScheduler(st *store.Store, opts SchedulerOptions) *Scheduler {
	conc := opts.MaxConcurrency
	if conc <= 0 {
		conc = 16
	}
	tick := opts.TickInterval
	if tick <= 0 {
		tick = time.Second
	}
	probeFn := opts.ProbeFn
	if probeFn == nil {
		probeFn = ProbeWithRetries
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return &Scheduler{
		store:           st,
		defaultProxyURL: opts.DefaultProxyURL,
		tickInterval:    tick,
		probeFn:         probeFn,
		onCheck:         opts.OnCheck,
		onStateChange:   opts.OnStateChange,
		logger:          logger,
		sem:             make(chan struct{}, conc),
		notifyCh:        make(chan struct{}, 1),
		monitors:        make(map[string]store.Monitor),
		nextRun:         make(map[string]time.Time),
		inFlight:        make(map[string]bool),
	}
}

// Start runs the background scheduling loop until ctx is canceled.
func (s *Scheduler) Start(ctx context.Context) {
	go func() {
		s.reload(ctx, time.Now())
		ticker := time.NewTicker(s.tickInterval)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				s.wg.Wait()
				return
			case <-s.notifyCh:
				s.reload(ctx, time.Now())
				s.dispatchDue(ctx, time.Now())
			case now := <-ticker.C:
				s.dispatchDue(ctx, now)
			}
		}
	}()
}

// NotifyChanged signals the scheduler to reload monitors immediately after CRUD changes.
func (s *Scheduler) NotifyChanged() {
	select {
	case s.notifyCh <- struct{}{}:
	default:
	}
}

// DefaultProxyURL returns the server-level fallback proxy URL (never exposed raw to clients).
func (s *Scheduler) DefaultProxyURL() string {
	return s.defaultProxyURL
}

// TestSpec dry-runs a probe configuration without persisting anything to SQLite.
func (s *Scheduler) TestSpec(ctx context.Context, m store.Monitor) ProbeOutcome {
	return s.probeFn(ctx, m, s.defaultProxyURL)
}

// CheckNow runs an immediate on-demand probe for an existing monitor, persists the result,
// updates schedule timing, and emits callbacks.
func (s *Scheduler) CheckNow(ctx context.Context, monitorID string) (store.Monitor, store.MonitorResult, error) {
	m, err := s.store.GetMonitorByID(ctx, monitorID)
	if err != nil {
		return store.Monitor{}, store.MonitorResult{}, err
	}
	updated, res, err := s.executeAndRecord(ctx, m)
	if err != nil {
		return store.Monitor{}, store.MonitorResult{}, err
	}

	s.mu.Lock()
	if updated.Enabled {
		s.monitors[updated.ID] = updated
		s.nextRun[updated.ID] = time.Now().Add(time.Duration(updated.IntervalSec) * time.Second)
	}
	s.mu.Unlock()

	return updated, res, nil
}

func (s *Scheduler) reload(ctx context.Context, now time.Time) {
	list, err := s.store.ListMonitors(ctx)
	if err != nil {
		if ctx.Err() == nil {
			s.logger.Warn("monitor scheduler reload failed", "err", err)
		}
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	seen := make(map[string]struct{}, len(list))
	for _, m := range list {
		if !m.Enabled {
			delete(s.monitors, m.ID)
			delete(s.nextRun, m.ID)
			continue
		}
		seen[m.ID] = struct{}{}
		prev, existed := s.monitors[m.ID]
		s.monitors[m.ID] = m
		if !existed {
			if m.LastCheckAt > 0 {
				due := time.Unix(m.LastCheckAt, 0).Add(time.Duration(m.IntervalSec) * time.Second)
				if due.Before(now) {
					due = now
				}
				s.nextRun[m.ID] = due
			} else {
				s.nextRun[m.ID] = now
			}
		} else if prev.IntervalSec != m.IntervalSec || prev.Target != m.Target || prev.ProxyURL != m.ProxyURL || prev.UseDefaultProxy != m.UseDefaultProxy {
			// Re-check promptly when core probe config changes
			s.nextRun[m.ID] = now
		}
	}

	for id := range s.monitors {
		if _, ok := seen[id]; !ok {
			delete(s.monitors, id)
			delete(s.nextRun, id)
		}
	}
}

func (s *Scheduler) dispatchDue(ctx context.Context, now time.Time) {
	if ctx.Err() != nil {
		return
	}

	s.mu.Lock()
	var due []store.Monitor
	for id, m := range s.monitors {
		if !m.Enabled || s.inFlight[id] {
			continue
		}
		if next, ok := s.nextRun[id]; !ok || !now.Before(next) {
			s.inFlight[id] = true
			due = append(due, m)
		}
	}
	s.mu.Unlock()

	for _, m := range due {
		mon := m
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			defer func() {
				s.mu.Lock()
				delete(s.inFlight, mon.ID)
				if cur, ok := s.monitors[mon.ID]; ok && cur.Enabled {
					s.nextRun[mon.ID] = time.Now().Add(time.Duration(cur.IntervalSec) * time.Second)
				}
				s.mu.Unlock()
			}()

			select {
			case s.sem <- struct{}{}:
				defer func() { <-s.sem }()
			case <-ctx.Done():
				return
			}

			// Re-read latest monitor state from store right before executing so consecutive counts stay accurate.
			fresh, err := s.store.GetMonitorByID(ctx, mon.ID)
			if err != nil || !fresh.Enabled {
				return
			}
			updated, _, err := s.executeAndRecord(ctx, fresh)
			if err != nil {
				if ctx.Err() == nil {
					s.logger.Warn("monitor check record failed", "monitor_id", mon.ID, "err", err)
				}
				return
			}
			s.mu.Lock()
			if cur, ok := s.monitors[mon.ID]; ok && cur.Enabled {
				s.monitors[mon.ID] = updated
			}
			s.mu.Unlock()
		}()
	}
}

func (s *Scheduler) executeAndRecord(ctx context.Context, m store.Monitor) (store.Monitor, store.MonitorResult, error) {
	out := s.probeFn(ctx, m, s.defaultProxyURL)
	now := time.Now()
	prevStatus := m.Status
	snap, newStatus, changed := EvaluateState(m, out, now)

	res := store.MonitorResult{
		MonitorID:   m.ID,
		TS:          now.Unix(),
		OK:          out.OK,
		Status:      newStatus,
		LatencyMS:   out.LatencyMS,
		StatusCode:  out.StatusCode,
		Error:       out.Error,
		TLSDaysLeft: out.TLSDaysLeft,
		TLSExpiryAt: out.TLSExpiryAt,
	}

	resID, err := s.store.RecordMonitorCheck(ctx, m.ID, snap, res)
	if err != nil {
		return store.Monitor{}, store.MonitorResult{}, err
	}
	res.ID = resID

	updated, err := s.store.GetMonitorByID(ctx, m.ID)
	if err != nil {
		return store.Monitor{}, store.MonitorResult{}, err
	}

	if changed {
		tr := StateTransition{
			MonitorID:  m.ID,
			Name:       m.Name,
			Type:       m.Type,
			Target:     m.Target,
			PrevStatus: prevStatus,
			NewStatus:  newStatus,
			Error:      out.Error,
			TS:         now.Unix(),
		}
		s.logger.Info("monitor status changed",
			"monitor_id", tr.MonitorID,
			"name", tr.Name,
			"from", tr.PrevStatus,
			"to", tr.NewStatus,
			"error", tr.Error,
		)
		if s.onStateChange != nil {
			s.onStateChange(tr)
		}
	}

	if s.onCheck != nil {
		s.onCheck(m.ID)
	}

	return updated, res, nil
}
