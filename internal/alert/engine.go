package alert

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/pulsegrid/pulsegrid/internal/monitor"
	"github.com/pulsegrid/pulsegrid/internal/security"
	"github.com/pulsegrid/pulsegrid/internal/store"
)

// EngineOptions configures the concurrent alert evaluation engine.
type EngineOptions struct {
	OfflineAfter     time.Duration
	EvalInterval     time.Duration
	PublicURL        string
	DefaultProxyURL  string
	NotifyLang       string
	ServerStartedAt  time.Time
	NowFn            func() time.Time
	Dispatcher       *Dispatcher
	OnIncidentChange func(eventType string, inc store.Incident)
	Logger           *slog.Logger
}

// Engine evaluates alert rules periodically and reactively on P2 monitor state transitions.
type Engine struct {
	store            *store.Store
	dispatcher       *Dispatcher
	offlineAfter     time.Duration
	evalInterval     time.Duration
	serverStartedAt  time.Time
	nowFn            func() time.Time
	onIncidentChange func(eventType string, inc store.Incident)
	logger           *slog.Logger

	// Lock hierarchy: evalMu -> mu -> notifyMu.
	// evalMu serializes DB state reads + candidate transitions across EvaluateOnce,
	// HandleMonitorTransition, and ManualResolve so stale snapshots cannot race.
	// evalMu is NEVER held across callbacks or outbound HTTP delivery.
	evalMu sync.Mutex

	mu               sync.Mutex
	pendingSince     map[string]int64         // dedup_key -> unix ts when breach began
	manualSuppressed map[string]bool          // dedup_key -> suppressed until observed healthy once
	inFlightTrigger  map[string]chan struct{} // incident_id -> closed when async trigger dispatch finishes

	notifyMu       sync.Mutex
	notifyCond     *sync.Cond
	notifyInFlight int

	loopWg sync.WaitGroup
}

// NewEngine creates a new alert evaluation Engine.
func NewEngine(st *store.Store, opts EngineOptions) *Engine {
	offlineAfter := opts.OfflineAfter
	if offlineAfter <= 0 {
		offlineAfter = 90 * time.Second
	}
	evalInterval := opts.EvalInterval
	if evalInterval <= 0 {
		evalInterval = 15 * time.Second
	}
	nowFn := opts.NowFn
	if nowFn == nil {
		nowFn = time.Now
	}
	startedAt := opts.ServerStartedAt
	if startedAt.IsZero() {
		startedAt = nowFn()
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	dispatcher := opts.Dispatcher
	if dispatcher == nil {
		dispatcher = NewDispatcher(st, DispatcherOptions{
			DefaultProxyURL: opts.DefaultProxyURL,
			PublicURL:       opts.PublicURL,
			NotifyLang:      opts.NotifyLang,
			NowFn:           nowFn,
			Logger:          logger,
		})
	}
	e := &Engine{
		store:            st,
		dispatcher:       dispatcher,
		offlineAfter:     offlineAfter,
		evalInterval:     evalInterval,
		serverStartedAt:  startedAt,
		nowFn:            nowFn,
		onIncidentChange: opts.OnIncidentChange,
		logger:           logger,
		pendingSince:     make(map[string]int64),
		manualSuppressed: make(map[string]bool),
		inFlightTrigger:  make(map[string]chan struct{}),
	}
	e.notifyCond = sync.NewCond(&e.notifyMu)
	return e
}

// Dispatcher returns the underlying notification Dispatcher (e.g. for Test Send).
func (e *Engine) Dispatcher() *Dispatcher {
	return e.dispatcher
}

func (e *Engine) isZh() bool {
	return e.dispatcher != nil && e.dispatcher.NotifyLang() == LangZhCN
}

// Start runs the periodic evaluation loop until ctx is canceled, then waits for in-flight dispatches.
func (e *Engine) Start(ctx context.Context) {
	e.loopWg.Add(1)
	go func() {
		defer e.loopWg.Done()
		ticker := time.NewTicker(e.evalInterval)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				e.WaitNotifications()
				return
			case <-ticker.C:
				if err := e.EvaluateOnce(ctx); err != nil && ctx.Err() == nil {
					e.logger.Warn("alert evaluation cycle failed", "err", err)
				}
			}
		}
	}()
}

// Wait blocks until any Start background loop and all in-flight notification dispatches have finished.
func (e *Engine) Wait() {
	e.loopWg.Wait()
	e.WaitNotifications()
}

// WaitNotifications blocks until all in-flight asynchronous notification dispatches complete.
// Safe to call concurrently with Start and HandleMonitorTransition without WaitGroup reuse races.
func (e *Engine) WaitNotifications() {
	e.notifyMu.Lock()
	for e.notifyInFlight > 0 {
		e.notifyCond.Wait()
	}
	e.notifyMu.Unlock()
}

func (e *Engine) trackNotifyStart() {
	e.notifyMu.Lock()
	e.notifyInFlight++
	e.notifyMu.Unlock()
}

func (e *Engine) trackNotifyDone() {
	e.notifyMu.Lock()
	e.notifyInFlight--
	if e.notifyInFlight == 0 {
		e.notifyCond.Broadcast()
	}
	e.notifyMu.Unlock()
}

// Acknowledge transitions an open incident to acknowledged and emits OnIncidentChange if changed.
func (e *Engine) Acknowledge(ctx context.Context, incidentID, actor, comment string) (store.Incident, bool, error) {
	inc, changed, err := e.store.AcknowledgeIncident(ctx, incidentID, actor, comment, e.nowFn().Unix())
	if err != nil {
		return store.Incident{}, false, err
	}
	if changed && e.onIncidentChange != nil {
		e.onIncidentChange(store.IncidentEventAcknowledged, inc)
	}
	return inc, changed, nil
}

// ManualResolve manually closes an active incident and suppresses re-opening for the same dedup_key
// until the underlying entity is observed healthy at least once (re-arming the dedup_key).
func (e *Engine) ManualResolve(ctx context.Context, incidentID, actor, message string) (store.Incident, error) {
	nowUnix := e.nowFn().Unix()

	e.evalMu.Lock()
	e.mu.Lock()
	inc, changed, err := e.store.ResolveIncident(ctx, incidentID, store.ResolveReasonManual, actor, message, nowUnix)
	if err != nil {
		e.mu.Unlock()
		e.evalMu.Unlock()
		return store.Incident{}, err
	}
	// Only suppress re-creation when this call actually resolved an active incident.
	// Clicking ManualResolve on an already-resolved historical incident must be a no-op.
	if changed && inc.DedupKey != "" {
		e.manualSuppressed[inc.DedupKey] = true
		delete(e.pendingSince, inc.DedupKey)
	}
	e.mu.Unlock()
	e.evalMu.Unlock()

	if changed && e.onIncidentChange != nil {
		e.onIncidentChange(store.IncidentEventResolved, inc)
	}
	return inc, nil
}

// HandleMonitorTransition is the event-driven hook wired to P2 monitor.SchedulerOptions.OnStateChange.
// It serializes state reads and candidate application with EvaluateOnce via evalMu while dispatching
// notifications asynchronously outside the lock.
func (e *Engine) HandleMonitorTransition(ctx context.Context, tr monitor.StateTransition) {
	if ctx.Err() != nil || tr.MonitorID == "" {
		return
	}

	e.evalMu.Lock()
	actions := e.handleMonitorTransitionLocked(ctx, tr)
	e.evalMu.Unlock()

	e.executePostActions(ctx, actions)
}

func (e *Engine) handleMonitorTransitionLocked(ctx context.Context, tr monitor.StateTransition) []postEvalAction {
	mon, err := e.store.GetMonitorByID(ctx, tr.MonitorID)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) && ctx.Err() == nil {
			e.logger.Warn("alert monitor transition lookup failed", "monitor_id", tr.MonitorID, "err", err)
		}
		return nil
	}
	rules, err := e.store.ListEnabledAlertRules(ctx)
	if err != nil {
		if ctx.Err() == nil {
			e.logger.Warn("alert monitor transition load rules failed", "err", err)
		}
		return nil
	}
	now := e.nowFn()
	nowUnix := now.Unix()
	silences, err := e.store.ListSilences(ctx, true, nowUnix)
	if err != nil && ctx.Err() == nil {
		e.logger.Warn("alert monitor transition load silences failed", "err", err)
	}

	isZh := e.isZh()
	var actions []postEvalAction
	for _, rule := range rules {
		switch rule.RuleType {
		case store.RuleTypeProbeDown:
			if !matchProbeScope(rule.Scope, mon) {
				continue
			}
			if !mon.Enabled || mon.Status == store.MonitorStatusPaused {
				e.clearPendingKey(makeDedupKey(rule.ID, store.EntityTypeProbe, mon.ID))
				continue
			}
			cand := buildProbeDownCandidate(rule, mon, isZh)
			if act, ok := e.applyCandidate(ctx, cand, silences, nowUnix); ok {
				actions = append(actions, act)
			}
		case store.RuleTypeProbeSSL:
			if !matchProbeScope(rule.Scope, mon) {
				continue
			}
			if !mon.Enabled || mon.Status == store.MonitorStatusPaused {
				e.clearPendingKey(makeDedupKey(rule.ID, store.EntityTypeProbe, mon.ID))
				continue
			}
			cand := buildProbeSSLCandidate(rule, mon, isZh)
			if act, ok := e.applyCandidate(ctx, cand, silences, nowUnix); ok {
				actions = append(actions, act)
			}
		}
	}
	return actions
}

// EvaluateOnce performs a full evaluation pass over all enabled rules, hosts, containers, and monitors.
func (e *Engine) EvaluateOnce(ctx context.Context) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}

	e.evalMu.Lock()
	actions, err := e.evaluateOnceLocked(ctx)
	e.evalMu.Unlock()
	if err != nil {
		return err
	}

	e.executePostActions(ctx, actions)
	return nil
}

func (e *Engine) evaluateOnceLocked(ctx context.Context) ([]postEvalAction, error) {
	now := e.nowFn()
	nowUnix := now.Unix()

	rules, err := e.store.ListEnabledAlertRules(ctx)
	if err != nil {
		return nil, fmt.Errorf("list enabled alert rules: %w", err)
	}
	if len(rules) == 0 {
		e.clearAllPending()
		return nil, nil
	}
	e.pruneDisabledRulePending(rules)

	hosts, err := e.store.ListHostOverviews(ctx, now, e.offlineAfter)
	if err != nil {
		return nil, fmt.Errorf("list host overviews: %w", err)
	}
	containers, err := e.store.ListAllLatestContainers(ctx)
	if err != nil {
		return nil, fmt.Errorf("list latest containers: %w", err)
	}
	monitors, err := e.store.ListMonitors(ctx)
	if err != nil {
		return nil, fmt.Errorf("list monitors: %w", err)
	}
	activeSilences, err := e.store.ListSilences(ctx, true, nowUnix)
	if err != nil {
		return nil, fmt.Errorf("list active silences: %w", err)
	}
	activeIncidents, err := e.store.ListActiveIncidents(ctx)
	if err != nil {
		return nil, fmt.Errorf("list active incidents: %w", err)
	}
	routerSnaps, err := e.store.ListAllRouterSnapshots(ctx)
	if err != nil {
		return nil, fmt.Errorf("list router snapshots: %w", err)
	}
	dbSnaps, err := e.store.ListAllDBSnapshots(ctx)
	if err != nil {
		return nil, fmt.Errorf("list db snapshots: %w", err)
	}

	containersByHost := make(map[string][]store.ContainerMetric, len(hosts))
	for _, c := range containers {
		containersByHost[c.HostID] = append(containersByHost[c.HostID], c)
	}

	offlineAfterSec := int64(e.offlineAfter.Seconds())
	startedAtUnix := e.serverStartedAt.Unix()

	// Pre-classify each host's raw offline vs grace-adjusted offline status.
	type hostOfflineInfo struct {
		neverSeen    bool
		rawOffline   bool // last_seen_at > offlineAfter ago (metrics are stale/frozen)
		graceOffline bool // max(last_seen_at, serverStartedAt) > offlineAfter ago (eligible to fire host_offline)
	}
	hostStates := make(map[string]hostOfflineInfo, len(hosts))
	for _, h := range hosts {
		if h.LastSeenAt <= 0 {
			hostStates[h.ID] = hostOfflineInfo{neverSeen: true}
			continue
		}
		rawOff := nowUnix-h.LastSeenAt > offlineAfterSec
		effLastSeen := h.LastSeenAt
		if startedAtUnix > effLastSeen {
			effLastSeen = startedAtUnix
		}
		graceOff := nowUnix-effLastSeen > offlineAfterSec
		hostStates[h.ID] = hostOfflineInfo{
			rawOffline:   rawOff,
			graceOffline: graceOff,
		}
	}

	isZh := e.isZh()
	var actions []postEvalAction

	for _, rule := range rules {
		switch rule.RuleType {
		case store.RuleTypeHostOffline:
			for _, h := range hosts {
				if !matchHostScope(rule.Scope, h.Host) {
					continue
				}
				hs := hostStates[h.ID]
				cand := buildHostOfflineCandidate(rule, h, hs.neverSeen, hs.rawOffline, hs.graceOffline, nowUnix, offlineAfterSec, isZh)
				if act, ok := e.applyCandidate(ctx, cand, activeSilences, nowUnix); ok {
					actions = append(actions, act)
				}
			}

		case store.RuleTypeHostCPU, store.RuleTypeHostMem, store.RuleTypeHostDisk:
			for _, h := range hosts {
				if !matchHostScope(rule.Scope, h.Host) {
					continue
				}
				hs := hostStates[h.ID]
				dedupKey := makeDedupKey(rule.ID, store.EntityTypeHost, h.ID)
				// Anti-noise #2: When host is offline (or pending), skip CPU/Mem/Disk evaluation
				// so frozen pre-disconnect snapshots do not trigger cascading alerts.
				if hs.neverSeen || hs.rawOffline || h.Latest == nil {
					e.clearPendingKey(dedupKey)
					continue
				}
				cand := buildHostMetricCandidate(rule, h, isZh)
				if act, ok := e.applyCandidate(ctx, cand, activeSilences, nowUnix); ok {
					actions = append(actions, act)
				}
			}

		case store.RuleTypeRouterConntrack, store.RuleTypeRouterSoftIRQ, store.RuleTypeRouterGuard:
			for _, h := range hosts {
				if !matchHostScope(rule.Scope, h.Host) {
					continue
				}
				hs := hostStates[h.ID]
				dedupKey := makeDedupKey(rule.ID, store.EntityTypeHost, h.ID)
				snap, hasSnap := routerSnaps[h.ID]
				if hs.neverSeen || hs.rawOffline || !hasSnap || h.Config.EffectivePromKind(h.Router) != "router" {
					e.clearPendingKey(dedupKey)
					continue
				}
				cand := buildRouterCandidate(rule, h, snap, isZh)
				if act, ok := e.applyCandidate(ctx, cand, activeSilences, nowUnix); ok {
					actions = append(actions, act)
				}
			}

		case store.RuleTypeDBDown, store.RuleTypeDBConnections, store.RuleTypeDBOGRACCluster:
			for _, h := range hosts {
				if !matchHostScope(rule.Scope, h.Host) {
					continue
				}
				hs := hostStates[h.ID]
				dedupKey := makeDedupKey(rule.ID, store.EntityTypeHost, h.ID)
				snap, hasSnap := dbSnaps[h.ID]
				// Anti-noise #2: When host itself is offline/pending, suppress DB cascade alerts.
				if hs.neverSeen || hs.rawOffline || !hasSnap || snap == nil {
					e.clearPendingKey(dedupKey)
					continue
				}
				cand := buildDBCandidate(rule, h, *snap, isZh)
				if act, ok := e.applyCandidate(ctx, cand, activeSilences, nowUnix); ok {
					actions = append(actions, act)
				}
			}

		case store.RuleTypeContainerAbnormal:
			for _, h := range hosts {
				if !matchHostScope(rule.Scope, h.Host) {
					continue
				}
				hs := hostStates[h.ID]
				hostPrefix := fmt.Sprintf("rule:%s:%s:%s:", rule.ID, store.EntityTypeContainer, h.ID)
				// Anti-noise #2: Skip container_abnormal on offline/pending hosts.
				if hs.neverSeen || hs.rawOffline {
					e.clearPendingPrefix(hostPrefix)
					continue
				}

				present := make(map[string]struct{})
				for _, c := range containersByHost[h.ID] {
					if !matchContainerNameScope(rule.Scope, c.Name) {
						continue
					}
					present[c.ContainerID] = struct{}{}
					cand := buildContainerAbnormalCandidate(rule, h.Host, c, isZh)
					if act, ok := e.applyCandidate(ctx, cand, activeSilences, nowUnix); ok {
						actions = append(actions, act)
					}
				}

				// If an active container incident exists for a container that was removed from an online host,
				// treat it as recovered so orphaned incidents auto-resolve cleanly.
				for _, actInc := range activeIncidents {
					if actInc.EntityType != store.EntityTypeContainer || !strings.HasPrefix(actInc.DedupKey, hostPrefix) {
						continue
					}
					cid := strings.TrimPrefix(actInc.DedupKey, hostPrefix)
					if _, exists := present[cid]; exists {
						continue
					}
					goneMsg := "Container is no longer present on online host; auto-resolved"
					if isZh {
						goneMsg = "在线主机上该容器已移除，系统自动关闭告警"
					}
					goneCand := evalCandidate{
						rule:         rule,
						dedupKey:     actInc.DedupKey,
						entityType:   store.EntityTypeContainer,
						entityID:     actInc.EntityID,
						entityName:   actInc.EntityName,
						parentHostID: h.ID,
						state:        stateHealthy,
						recoverMsg:   goneMsg,
					}
					if act, ok := e.applyCandidate(ctx, goneCand, activeSilences, nowUnix); ok {
						actions = append(actions, act)
					}
				}
				// Re-arm any manually suppressed keys for removed containers on this online host.
				e.clearSuppressedMissingContainers(hostPrefix, present)
			}

		case store.RuleTypeProbeDown:
			for _, m := range monitors {
				if !matchProbeScope(rule.Scope, m) {
					continue
				}
				if !m.Enabled || m.Status == store.MonitorStatusPaused {
					e.clearPendingKey(makeDedupKey(rule.ID, store.EntityTypeProbe, m.ID))
					continue
				}
				cand := buildProbeDownCandidate(rule, m, isZh)
				if act, ok := e.applyCandidate(ctx, cand, activeSilences, nowUnix); ok {
					actions = append(actions, act)
				}
			}

		case store.RuleTypeProbeSSL:
			for _, m := range monitors {
				if !matchProbeScope(rule.Scope, m) {
					continue
				}
				if !m.Enabled || m.Status == store.MonitorStatusPaused {
					e.clearPendingKey(makeDedupKey(rule.ID, store.EntityTypeProbe, m.ID))
					continue
				}
				cand := buildProbeSSLCandidate(rule, m, isZh)
				if act, ok := e.applyCandidate(ctx, cand, activeSilences, nowUnix); ok {
					actions = append(actions, act)
				}
			}
		}
	}

	return actions, nil
}

type candidateState int

const (
	stateSkip candidateState = iota
	stateHealthy
	stateBreached
)

type evalCandidate struct {
	rule         store.AlertRule
	dedupKey     string
	entityType   string
	entityID     string
	entityName   string
	parentHostID string
	state        candidateState
	title        string
	summary      string
	snapshotJSON string
	recoverMsg   string
}

type postEvalAction struct {
	eventKind       string // triggered | resolved
	incident        store.Incident
	ruleChannelIDs  []string
	dispatchNotify  bool
	triggerDone     chan struct{} // closed when trigger dispatch completes
	waitFor         chan struct{} // for resolved: wait for in-flight trigger dispatch first
	recheckNotified bool          // for resolved: re-read LastNotifiedAt after waitFor completes
}

func (e *Engine) applyCandidate(ctx context.Context, cand evalCandidate, activeSilences []store.Silence, nowUnix int64) (postEvalAction, bool) {
	if cand.state == stateSkip {
		return postEvalAction{}, false
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	switch cand.state {
	case stateHealthy:
		delete(e.pendingSince, cand.dedupKey)
		// Anti-noise #3b: Once healthy, re-arm any manually suppressed dedup_key.
		delete(e.manualSuppressed, cand.dedupKey)

		active, err := e.store.GetActiveIncidentByDedupKey(ctx, cand.dedupKey)
		if err != nil {
			if !errors.Is(err, store.ErrNotFound) && ctx.Err() == nil {
				e.logger.Warn("lookup active incident failed", "dedup_key", cand.dedupKey, "err", err)
			}
			return postEvalAction{}, false
		}
		resolved, changed, err := e.store.ResolveIncident(ctx, active.ID, store.ResolveReasonAuto, "system", cand.recoverMsg, nowUnix)
		if err != nil {
			if ctx.Err() == nil {
				e.logger.Warn("auto-resolve incident failed", "incident_id", active.ID, "err", err)
			}
			return postEvalAction{}, false
		}
		if !changed {
			return postEvalAction{}, false
		}

		// Anti-noise #3a: If trigger notification was never sent (e.g., silenced at trigger time,
		// so last_notified_at == 0) AND no trigger notification is currently in flight, do NOT send
		// a recovery notification. If a trigger dispatch is still in flight, wait for it to finish
		// and re-check last_notified_at so slow webhooks never lose recovery alerts or arrive out of order.
		waitCh := e.inFlightTrigger[resolved.ID]
		shouldNotify := resolved.LastNotifiedAt > 0 || waitCh != nil
		return postEvalAction{
			eventKind:       NotifyEventResolved,
			incident:        resolved,
			ruleChannelIDs:  append([]string(nil), cand.rule.ChannelIDs...),
			dispatchNotify:  shouldNotify,
			waitFor:         waitCh,
			recheckNotified: resolved.LastNotifiedAt == 0 && waitCh != nil,
		}, true

	case stateBreached:
		// Anti-noise #3b: Suppress re-creation after Manual Resolve until entity recovers once.
		if e.manualSuppressed[cand.dedupKey] {
			return postEvalAction{}, false
		}

		// Duration debounce check.
		if cand.rule.DurationSec > 0 {
			since, ok := e.pendingSince[cand.dedupKey]
			if !ok {
				e.pendingSince[cand.dedupKey] = nowUnix
				return postEvalAction{}, false
			}
			if nowUnix-since < int64(cand.rule.DurationSec) {
				return postEvalAction{}, false
			}
		}

		idSuffix, err := security.GenerateRandomID(10)
		if err != nil {
			e.logger.Warn("generate incident id failed", "err", err)
			return postEvalAction{}, false
		}

		inc := store.Incident{
			ID:           "inc-" + idSuffix,
			RuleID:       cand.rule.ID,
			RuleName:     cand.rule.Name,
			DedupKey:     cand.dedupKey,
			EntityType:   cand.entityType,
			EntityID:     cand.entityID,
			EntityName:   cand.entityName,
			Severity:     cand.rule.Severity,
			Status:       store.IncidentStatusOpen,
			Title:        cand.title,
			Summary:      cand.summary,
			SnapshotJSON: cand.snapshotJSON,
			TriggeredAt:  nowUnix,
			CreatedAt:    nowUnix,
			UpdatedAt:    nowUnix,
		}
		createdInc, created, err := e.store.OpenOrGetActiveIncident(ctx, inc, store.IncidentEvent{
			Type:    store.IncidentEventTriggered,
			Actor:   "system",
			Message: cand.summary,
			TS:      nowUnix,
		})
		if err != nil {
			if ctx.Err() == nil {
				e.logger.Warn("open incident failed", "dedup_key", cand.dedupKey, "err", err)
			}
			return postEvalAction{}, false
		}
		delete(e.pendingSince, cand.dedupKey)
		if !created {
			return postEvalAction{}, false
		}

		// Check active silences for outbound notification suppression.
		var matchedSilence *store.Silence
		for i := range activeSilences {
			if store.SilenceMatches(activeSilences[i], cand.entityType, cand.entityID, cand.parentHostID, cand.rule.ID, nowUnix) {
				cp := activeSilences[i]
				matchedSilence = &cp
				break
			}
		}
		if matchedSilence != nil {
			metaBytes, _ := json.Marshal(map[string]any{
				"silence_id":   matchedSilence.ID,
				"silence_name": matchedSilence.Name,
				"ends_at":      matchedSilence.EndsAt,
			})
			silMsg := "Notification suppressed by active silence"
			if e.isZh() {
				silMsg = "命中生效中的静音窗口，已抑制本次通知发送"
				if matchedSilence.Name != "" {
					silMsg = fmt.Sprintf("命中静音窗口「%s」，已抑制本次通知发送", matchedSilence.Name)
				}
			} else if matchedSilence.Name != "" {
				silMsg = fmt.Sprintf("Notification suppressed by silence %q", matchedSilence.Name)
			}
			_, _ = e.store.AddIncidentEvent(ctx, store.IncidentEvent{
				IncidentID: createdInc.ID,
				Type:       store.IncidentEventSilenced,
				Actor:      "system",
				Message:    silMsg,
				MetaJSON:   string(metaBytes),
				TS:         nowUnix,
			})
			return postEvalAction{
				eventKind:      NotifyEventTriggered,
				incident:       createdInc,
				dispatchNotify: false,
			}, true
		}

		var trigDone chan struct{}
		if e.dispatcher != nil {
			trigDone = make(chan struct{})
			e.inFlightTrigger[createdInc.ID] = trigDone
		}
		return postEvalAction{
			eventKind:      NotifyEventTriggered,
			incident:       createdInc,
			ruleChannelIDs: append([]string(nil), cand.rule.ChannelIDs...),
			dispatchNotify: true,
			triggerDone:    trigDone,
		}, true
	}

	return postEvalAction{}, false
}

func (e *Engine) executePostActions(ctx context.Context, actions []postEvalAction) {
	for _, act := range actions {
		if e.onIncidentChange != nil {
			e.onIncidentChange(act.eventKind, act.incident)
		}
		if !act.dispatchNotify || e.dispatcher == nil {
			if act.triggerDone != nil {
				e.finishInFlightTrigger(act.incident.ID, act.triggerDone)
			}
			continue
		}
		a := act
		e.trackNotifyStart()
		go func() {
			defer e.trackNotifyDone()
			if a.triggerDone != nil {
				defer e.finishInFlightTrigger(a.incident.ID, a.triggerDone)
			}
			dispatchCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
			defer cancel()

			if a.waitFor != nil {
				select {
				case <-a.waitFor:
				case <-dispatchCtx.Done():
					return
				}
				if a.recheckNotified {
					fresh, err := e.store.GetIncidentByID(dispatchCtx, a.incident.ID)
					if err != nil || fresh.LastNotifiedAt <= 0 {
						return
					}
				}
			}

			e.dispatcher.DispatchIncident(dispatchCtx, a.eventKind, a.incident, a.ruleChannelIDs)
		}()
	}
}

func (e *Engine) finishInFlightTrigger(incidentID string, done chan struct{}) {
	e.mu.Lock()
	if cur, ok := e.inFlightTrigger[incidentID]; ok && cur == done {
		delete(e.inFlightTrigger, incidentID)
	}
	e.mu.Unlock()
	close(done)
}

func (e *Engine) clearAllPending() {
	e.mu.Lock()
	clear(e.pendingSince)
	e.mu.Unlock()
}

func (e *Engine) pruneDisabledRulePending(enabledRules []store.AlertRule) {
	prefixes := make([]string, 0, len(enabledRules))
	for _, r := range enabledRules {
		prefixes = append(prefixes, "rule:"+r.ID+":")
	}
	e.mu.Lock()
	for k := range e.pendingSince {
		keep := false
		for _, p := range prefixes {
			if strings.HasPrefix(k, p) {
				keep = true
				break
			}
		}
		if !keep {
			delete(e.pendingSince, k)
		}
	}
	e.mu.Unlock()
}

func (e *Engine) clearPendingKey(dedupKey string) {
	e.mu.Lock()
	delete(e.pendingSince, dedupKey)
	e.mu.Unlock()
}

func (e *Engine) clearPendingPrefix(prefix string) {
	e.mu.Lock()
	for k := range e.pendingSince {
		if strings.HasPrefix(k, prefix) {
			delete(e.pendingSince, k)
		}
	}
	e.mu.Unlock()
}

func (e *Engine) clearSuppressedMissingContainers(hostPrefix string, present map[string]struct{}) {
	e.mu.Lock()
	for k := range e.manualSuppressed {
		if !strings.HasPrefix(k, hostPrefix) {
			continue
		}
		cid := strings.TrimPrefix(k, hostPrefix)
		if _, ok := present[cid]; !ok {
			delete(e.manualSuppressed, k)
			delete(e.pendingSince, k)
		}
	}
	e.mu.Unlock()
}

// ---- Candidate Builders & Snapshot Freezing ----

func makeDedupKey(ruleID, entityType, entityID string) string {
	return fmt.Sprintf("rule:%s:%s:%s", ruleID, entityType, entityID)
}

func buildHostOfflineCandidate(rule store.AlertRule, h store.HostOverview, neverSeen, rawOffline, graceOffline bool, nowUnix, offlineAfterSec int64, isZh bool) evalCandidate {
	dedupKey := makeDedupKey(rule.ID, store.EntityTypeHost, h.ID)
	cand := evalCandidate{
		rule:       rule,
		dedupKey:   dedupKey,
		entityType: store.EntityTypeHost,
		entityID:   h.ID,
		entityName: hostDisplayName(h.Host),
	}
	if neverSeen {
		cand.state = stateSkip
		return cand
	}
	if graceOffline {
		gapSec := nowUnix - h.LastSeenAt
		cand.state = stateBreached
		if isZh {
			cand.title = fmt.Sprintf("主机离线：%s", cand.entityName)
			cand.summary = fmt.Sprintf("主机 %s 已超过 %s 未上报心跳（离线阈值 %d 秒）", cand.entityName, FormatDurationLang(gapSec, LangZhCN), offlineAfterSec)
		} else {
			cand.title = fmt.Sprintf("Host offline: %s", cand.entityName)
			cand.summary = fmt.Sprintf("Host %s has not reported for %s (threshold %ds)", cand.entityName, FormatDuration(gapSec), offlineAfterSec)
		}
		cand.snapshotJSON = buildHostSnapshotJSON(h, "offline", float64(gapSec), float64(offlineAfterSec))
		return cand
	}
	if rawOffline {
		// Inside server startup grace window: do not trigger a false offline storm AND
		// do not prematurely resolve a pre-existing offline incident before the agent reconnects.
		cand.state = stateSkip
		return cand
	}
	cand.state = stateHealthy
	if isZh {
		cand.recoverMsg = fmt.Sprintf("主机 %s 已恢复在线并重新上报", cand.entityName)
	} else {
		cand.recoverMsg = fmt.Sprintf("Host %s reconnected and is online", cand.entityName)
	}
	return cand
}

func buildHostMetricCandidate(rule store.AlertRule, h store.HostOverview, isZh bool) evalCandidate {
	dedupKey := makeDedupKey(rule.ID, store.EntityTypeHost, h.ID)
	name := hostDisplayName(h.Host)
	cand := evalCandidate{
		rule:       rule,
		dedupKey:   dedupKey,
		entityType: store.EntityTypeHost,
		entityID:   h.ID,
		entityName: name,
	}
	if h.Latest == nil {
		cand.state = stateSkip
		return cand
	}

	var metricLabel, metricLabelZh, metricKey string
	var observed float64
	switch rule.RuleType {
	case store.RuleTypeHostCPU:
		metricLabel = "CPU"
		metricLabelZh = "CPU"
		metricKey = "cpu"
		observed = h.Latest.CPUPct
	case store.RuleTypeHostMem:
		metricLabel = "Memory"
		metricLabelZh = "内存"
		metricKey = "memory"
		observed = h.Latest.MemPct
	case store.RuleTypeHostDisk:
		metricLabel = "Disk"
		metricLabelZh = "磁盘"
		metricKey = "disk"
		observed = h.Latest.DiskPct
	default:
		cand.state = stateSkip
		return cand
	}

	if observed >= rule.Threshold {
		cand.state = stateBreached
		if isZh {
			cand.title = fmt.Sprintf("%s 使用率过高：%s（%.1f%%）", metricLabelZh, name, observed)
			cand.summary = fmt.Sprintf("主机 %s 的 %s 使用率达到 %.1f%%（阈值 ≥ %.1f%%）", name, metricLabelZh, observed, rule.Threshold)
		} else {
			cand.title = fmt.Sprintf("High %s usage on %s (%.1f%%)", metricLabel, name, observed)
			cand.summary = fmt.Sprintf("%s usage on %s reached %.1f%% (threshold >= %.1f%%)", metricLabel, name, observed, rule.Threshold)
		}
		cand.snapshotJSON = buildHostSnapshotJSON(h, metricKey, observed, rule.Threshold)
		return cand
	}
	cand.state = stateHealthy
	if isZh {
		cand.recoverMsg = fmt.Sprintf("主机 %s 的 %s 使用率已回落至 %.1f%%（低于 %.1f%%）", name, metricLabelZh, observed, rule.Threshold)
	} else {
		cand.recoverMsg = fmt.Sprintf("%s usage on %s recovered to %.1f%% (below %.1f%%)", metricLabel, name, observed, rule.Threshold)
	}
	return cand
}

func buildRouterCandidate(rule store.AlertRule, h store.HostOverview, rs store.RouterSnapshot, isZh bool) evalCandidate {
	dedupKey := makeDedupKey(rule.ID, store.EntityTypeHost, h.ID)
	name := hostDisplayName(h.Host)
	cand := evalCandidate{
		rule:       rule,
		dedupKey:   dedupKey,
		entityType: store.EntityTypeHost,
		entityID:   h.ID,
		entityName: name,
	}

	switch rule.RuleType {
	case store.RuleTypeRouterConntrack:
		if rs.ConntrackLimit <= 0 && rs.ConntrackEntries <= 0 {
			cand.state = stateSkip
			return cand
		}
		if float64(rs.ConntrackEntries) >= rule.Threshold {
			cand.state = stateBreached
			if isZh {
				cand.title = fmt.Sprintf("连接跟踪水位过高：%s（%d）", name, rs.ConntrackEntries)
				cand.summary = fmt.Sprintf("路由器 %s 的 Conntrack 连接数达到 %d / %d（阈值 ≥ %.0f）", name, rs.ConntrackEntries, rs.ConntrackLimit, rule.Threshold)
			} else {
				cand.title = fmt.Sprintf("High conntrack on %s (%d)", name, rs.ConntrackEntries)
				cand.summary = fmt.Sprintf("Conntrack entries on %s reached %d / %d (threshold >= %.0f)", name, rs.ConntrackEntries, rs.ConntrackLimit, rule.Threshold)
			}
			cand.snapshotJSON = buildRouterSnapshotJSON(h, rs, "conntrack", float64(rs.ConntrackEntries), rule.Threshold, nil)
			return cand
		}
		cand.state = stateHealthy
		if isZh {
			cand.recoverMsg = fmt.Sprintf("路由器 %s 的 Conntrack 连接数已回落至 %d（低于 %.0f）", name, rs.ConntrackEntries, rule.Threshold)
		} else {
			cand.recoverMsg = fmt.Sprintf("Conntrack entries on %s recovered to %d (below %.0f)", name, rs.ConntrackEntries, rule.Threshold)
		}
		return cand

	case store.RuleTypeRouterSoftIRQ:
		if len(rs.Payload.Cores) == 0 && rs.CPUSoftIRQPct == 0 {
			cand.state = stateSkip
			return cand
		}
		if rs.CPUSoftIRQPct >= rule.Threshold {
			cand.state = stateBreached
			if isZh {
				cand.title = fmt.Sprintf("软中断负载过高：%s（%.1f%%）", name, rs.CPUSoftIRQPct)
				cand.summary = fmt.Sprintf("路由器 %s 单核 SoftIRQ 峰值达到 %.1f%%（CPU0 %.1f%% / CPU1 %.1f%%，阈值 ≥ %.1f%%）", name, rs.CPUSoftIRQPct, rs.CPU0SoftIRQPct, rs.CPU1SoftIRQPct, rule.Threshold)
			} else {
				cand.title = fmt.Sprintf("High SoftIRQ on %s (%.1f%%)", name, rs.CPUSoftIRQPct)
				cand.summary = fmt.Sprintf("Peak core SoftIRQ on %s reached %.1f%% (CPU0 %.1f%% / CPU1 %.1f%%, threshold >= %.1f%%)", name, rs.CPUSoftIRQPct, rs.CPU0SoftIRQPct, rs.CPU1SoftIRQPct, rule.Threshold)
			}
			cand.snapshotJSON = buildRouterSnapshotJSON(h, rs, "softirq", rs.CPUSoftIRQPct, rule.Threshold, nil)
			return cand
		}
		cand.state = stateHealthy
		if isZh {
			cand.recoverMsg = fmt.Sprintf("路由器 %s 单核 SoftIRQ 峰值已回落至 %.1f%%（低于 %.1f%%）", name, rs.CPUSoftIRQPct, rule.Threshold)
		} else {
			cand.recoverMsg = fmt.Sprintf("Peak core SoftIRQ on %s recovered to %.1f%% (below %.1f%%)", name, rs.CPUSoftIRQPct, rule.Threshold)
		}
		return cand

	case store.RuleTypeRouterGuard:
		if !rs.HasCampusGuards {
			cand.state = stateSkip
			return cand
		}
		var failed []string
		if rs.UA3FUp == 0 {
			failed = append(failed, "UA3F")
		}
		if rs.TTLHL128OK == 0 {
			failed = append(failed, "TTL/HL=128")
		}
		if rs.Wan6KeepaliveOK == 0 {
			failed = append(failed, "WAN6 Keepalive")
		}
		if rs.CampusAuthOK == 0 {
			failed = append(failed, "Campus Auth")
		}
		if len(failed) > 0 {
			cand.state = stateBreached
			joined := strings.Join(failed, ", ")
			if isZh {
				cand.title = fmt.Sprintf("路由防封护盾异常：%s（%s）", name, joined)
				cand.summary = fmt.Sprintf("路由器 %s 检测到校园网 / 防封护盾异常：%s", name, joined)
			} else {
				cand.title = fmt.Sprintf("Router guard degraded on %s: %s", name, joined)
				cand.summary = fmt.Sprintf("Anti-detection / campus guard failed on %s: %s", name, joined)
			}
			cand.snapshotJSON = buildRouterSnapshotJSON(h, rs, "router_guard", float64(len(failed)), 0, failed)
			return cand
		}
		cand.state = stateHealthy
		if isZh {
			cand.recoverMsg = fmt.Sprintf("路由器 %s 的全部校园网与防封护盾已恢复正常", name)
		} else {
			cand.recoverMsg = fmt.Sprintf("All campus & anti-detection guards on %s recovered", name)
		}
		return cand
	}

	cand.state = stateSkip
	return cand
}

func buildRouterSnapshotJSON(h store.HostOverview, rs store.RouterSnapshot, metric string, observed, threshold float64, failedGuards []string) string {
	m := map[string]any{
		"host_id":           h.ID,
		"host_name":         hostDisplayName(h.Host),
		"metric":            metric,
		"observed_value":    observed,
		"threshold":         threshold,
		"conntrack_entries": rs.ConntrackEntries,
		"conntrack_limit":   rs.ConntrackLimit,
		"cpu_softirq_pct":   rs.CPUSoftIRQPct,
		"cpu0_softirq_pct":  rs.CPU0SoftIRQPct,
		"cpu1_softirq_pct":  rs.CPU1SoftIRQPct,
		"mem_avail_bytes":   rs.MemAvailBytes,
		"ts":                rs.TS,
	}
	if len(failedGuards) > 0 {
		m["failed_guards"] = strings.Join(failedGuards, ", ")
	}
	if h.Latest != nil {
		m["cpu_pct"] = h.Latest.CPUPct
		m["mem_pct"] = h.Latest.MemPct
	}
	b, _ := json.Marshal(m)
	return string(b)
}

func buildDBCandidate(rule store.AlertRule, h store.HostOverview, ds store.DBSnapshot, isZh bool) evalCandidate {
	dedupKey := makeDedupKey(rule.ID, store.EntityTypeHost, h.ID)
	name := hostDisplayName(h.Host)
	engineLabel := ds.Engine
	if engineLabel == "" {
		engineLabel = "Database"
	}
	cand := evalCandidate{
		rule:       rule,
		dedupKey:   dedupKey,
		entityType: store.EntityTypeHost,
		entityID:   h.ID,
		entityName: name,
	}

	switch rule.RuleType {
	case store.RuleTypeDBDown:
		if ds.Status == store.DBStatusDown || !ds.Point.Up {
			cand.state = stateBreached
			errDetail := ds.ScrapeError
			if errDetail == "" {
				errDetail = "instance unreachable"
			}
			if isZh {
				cand.title = fmt.Sprintf("数据库实例异常：%s（%s）", name, engineLabel)
				cand.summary = fmt.Sprintf("主机 %s 上的 %s 实例不可用：%s", name, engineLabel, errDetail)
			} else {
				cand.title = fmt.Sprintf("Database down on %s (%s)", name, engineLabel)
				cand.summary = fmt.Sprintf("%s instance on %s is down: %s", engineLabel, name, errDetail)
			}
			cand.snapshotJSON = buildDBSnapshotJSON(h, ds, "db_down", 0, 0)
			return cand
		}
		cand.state = stateHealthy
		if isZh {
			cand.recoverMsg = fmt.Sprintf("主机 %s 上的 %s 数据库实例已恢复在线", name, engineLabel)
		} else {
			cand.recoverMsg = fmt.Sprintf("%s instance on %s is back online", engineLabel, name)
		}
		return cand

	case store.RuleTypeDBConnections:
		if ds.Point.MaxConnections <= 0 {
			cand.state = stateSkip
			return cand
		}
		observed := ds.Point.ConnUsagePct
		if observed >= rule.Threshold {
			cand.state = stateBreached
			if isZh {
				cand.title = fmt.Sprintf("数据库连接池水位过高：%s（%.1f%%）", name, observed)
				cand.summary = fmt.Sprintf("%s (%s) 当前会话 %d / %d（%.1f%%，阈值 ≥ %.1f%%）", name, engineLabel, ds.Point.SessionsTotal, ds.Point.MaxConnections, observed, rule.Threshold)
			} else {
				cand.title = fmt.Sprintf("High DB connections on %s (%.1f%%)", name, observed)
				cand.summary = fmt.Sprintf("%s (%s) sessions at %d / %d (%.1f%%, threshold >= %.1f%%)", name, engineLabel, ds.Point.SessionsTotal, ds.Point.MaxConnections, observed, rule.Threshold)
			}
			cand.snapshotJSON = buildDBSnapshotJSON(h, ds, "db_connections", observed, rule.Threshold)
			return cand
		}
		cand.state = stateHealthy
		if isZh {
			cand.recoverMsg = fmt.Sprintf("%s 数据库连接使用率已回落至 %.1f%%（%d / %d）", name, observed, ds.Point.SessionsTotal, ds.Point.MaxConnections)
		} else {
			cand.recoverMsg = fmt.Sprintf("DB connection usage on %s recovered to %.1f%% (%d / %d)", name, observed, ds.Point.SessionsTotal, ds.Point.MaxConnections)
		}
		return cand

	case store.RuleTypeDBOGRACCluster:
		if !ds.HasOGRAC || ds.Payload.OGRAC == nil {
			cand.state = stateSkip
			return cand
		}
		og := ds.Payload.OGRAC
		var issues []string
		if og.DiskReadOnlyTriggered {
			issues = append(issues, "CMS Disk ReadOnly Triggered")
		}
		if !og.OGRACDOnline {
			issues = append(issues, "db OFFLINE")
		}
		if !og.DSSOnline {
			issues = append(issues, "dss OFFLINE")
		}
		for _, res := range og.Resources {
			if !strings.EqualFold(res.Stat, "ONLINE") {
				issues = append(issues, fmt.Sprintf("node%d:%s=%s", res.NodeID, res.Name, res.Stat))
			}
		}
		if len(issues) > 0 {
			cand.state = stateBreached
			joined := strings.Join(issues, ", ")
			if isZh {
				cand.title = fmt.Sprintf("oGRAC 集群/存储降级：%s", name)
				cand.summary = fmt.Sprintf("节点 %s 检测到 oGRAC (CMS/DSS) 异常：%s", name, joined)
			} else {
				cand.title = fmt.Sprintf("oGRAC cluster degraded on %s", name)
				cand.summary = fmt.Sprintf("oGRAC (CMS/DSS) issue on %s: %s", name, joined)
			}
			cand.snapshotJSON = buildDBSnapshotJSON(h, ds, "db_ograc_cluster", float64(len(issues)), 0)
			return cand
		}
		cand.state = stateHealthy
		if isZh {
			cand.recoverMsg = fmt.Sprintf("节点 %s 的 oGRAC 集群（CMS / DSS / 数据库）均已恢复正常", name)
		} else {
			cand.recoverMsg = fmt.Sprintf("oGRAC cluster (CMS / DSS / DB) on %s recovered", name)
		}
		return cand
	}

	cand.state = stateSkip
	return cand
}

func buildDBSnapshotJSON(h store.HostOverview, ds store.DBSnapshot, metric string, observed, threshold float64) string {
	m := map[string]any{
		"host_id":         h.ID,
		"host_name":       hostDisplayName(h.Host),
		"engine":          ds.Engine,
		"metric":          metric,
		"observed_value":  observed,
		"threshold":       threshold,
		"sessions_total":  ds.Point.SessionsTotal,
		"sessions_active": ds.Point.SessionsActive,
		"max_connections": ds.Point.MaxConnections,
		"tps_commit":      ds.Point.TPSCommit,
		"cache_hit_pct":   ds.Point.CacheHitPct,
		"ts":              ds.TS,
	}
	if h.Latest != nil {
		m["cpu_pct"] = h.Latest.CPUPct
		m["mem_pct"] = h.Latest.MemPct
	}
	b, _ := json.Marshal(m)
	return string(b)
}

func buildContainerAbnormalCandidate(rule store.AlertRule, h store.Host, c store.ContainerMetric, isZh bool) evalCandidate {
	entityID := h.ID + ":" + c.ContainerID
	dedupKey := makeDedupKey(rule.ID, store.EntityTypeContainer, entityID)
	cName := strings.TrimPrefix(c.Name, "/")
	if cName == "" {
		cName = c.ContainerID
	}
	displayName := hostDisplayName(h) + "/" + cName
	stateLower := strings.ToLower(strings.TrimSpace(c.State))

	cand := evalCandidate{
		rule:         rule,
		dedupKey:     dedupKey,
		entityType:   store.EntityTypeContainer,
		entityID:     entityID,
		entityName:   displayName,
		parentHostID: h.ID,
	}
	if stateLower == "restarting" || stateLower == "dead" {
		cand.state = stateBreached
		if isZh {
			stateZh := stateLower
			if stateLower == "restarting" {
				stateZh = "重启中"
			} else if stateLower == "dead" {
				stateZh = "已死亡"
			}
			cand.title = fmt.Sprintf("容器状态异常：%s（%s）", displayName, stateZh)
			if strings.TrimSpace(c.StatusText) != "" {
				cand.summary = fmt.Sprintf("主机 %s 上的容器 %s 进入异常状态「%s」（%s）", hostDisplayName(h), cName, stateZh, c.StatusText)
			} else {
				cand.summary = fmt.Sprintf("主机 %s 上的容器 %s 进入异常状态「%s」", hostDisplayName(h), cName, stateZh)
			}
		} else {
			cand.title = fmt.Sprintf("Container %s is %s", displayName, stateLower)
			cand.summary = fmt.Sprintf("Container %s on %s entered abnormal state %q (%s)", cName, hostDisplayName(h), stateLower, c.StatusText)
		}
		snap, _ := json.Marshal(map[string]any{
			"host_id":         h.ID,
			"host_name":       hostDisplayName(h),
			"container_id":    c.ContainerID,
			"container_name":  cName,
			"image":           c.Image,
			"container_state": c.State,
			"status_text":     c.StatusText,
			"cpu_pct":         c.CPUPct,
			"mem_pct":         c.MemPct,
			"mem_used_bytes":  c.MemUsedBytes,
			"pids":            c.PIDs,
			"ts":              c.TS,
		})
		cand.snapshotJSON = string(snap)
		return cand
	}

	cand.state = stateHealthy
	if isZh {
		cand.recoverMsg = fmt.Sprintf("容器 %s 已恢复正常状态（%s）", displayName, c.State)
	} else {
		cand.recoverMsg = fmt.Sprintf("Container %s returned to normal state %q", displayName, c.State)
	}
	return cand
}

func buildProbeDownCandidate(rule store.AlertRule, m store.Monitor, isZh bool) evalCandidate {
	dedupKey := makeDedupKey(rule.ID, store.EntityTypeProbe, m.ID)
	cand := evalCandidate{
		rule:       rule,
		dedupKey:   dedupKey,
		entityType: store.EntityTypeProbe,
		entityID:   m.ID,
		entityName: m.Name,
	}
	if !m.Enabled || m.Status == store.MonitorStatusPaused || m.Status == store.MonitorStatusPending {
		cand.state = stateSkip
		return cand
	}
	if m.Status == store.MonitorStatusDown {
		cand.state = stateBreached
		errDetail := strings.TrimSpace(m.LastError)
		if isZh {
			cand.title = fmt.Sprintf("拨测不可达：%s", m.Name)
			if errDetail != "" {
				cand.summary = fmt.Sprintf("%s（%s）连续 %d 次检测失败：%s", m.Name, m.Target, m.ConsecutiveFailures, errDetail)
			} else {
				cand.summary = fmt.Sprintf("%s（%s）连续 %d 次检测失败", m.Name, m.Target, m.ConsecutiveFailures)
			}
		} else {
			cand.title = fmt.Sprintf("Probe down: %s", m.Name)
			if errDetail != "" {
				cand.summary = fmt.Sprintf("%s (%s) is DOWN after %d consecutive failures: %s", m.Name, m.Target, m.ConsecutiveFailures, errDetail)
			} else {
				cand.summary = fmt.Sprintf("%s (%s) is DOWN after %d consecutive failures", m.Name, m.Target, m.ConsecutiveFailures)
			}
		}
		cand.snapshotJSON = buildProbeSnapshotJSON(m, rule.Threshold)
		return cand
	}
	// Up, or Degraded solely due to expiring cert (ConsecutiveFailures == 0) means target is reachable again.
	if m.Status == store.MonitorStatusUp || (m.Status == store.MonitorStatusDegraded && m.ConsecutiveFailures == 0) {
		cand.state = stateHealthy
		if isZh {
			cand.recoverMsg = fmt.Sprintf("拨测目标 %s（%s）已恢复连通（耗时 %dms）", m.Name, m.Target, m.LastLatencyMS)
		} else {
			cand.recoverMsg = fmt.Sprintf("Probe %s (%s) recovered (status: %s, latency: %dms)", m.Name, m.Target, m.Status, m.LastLatencyMS)
		}
		return cand
	}
	// Degraded with consecutive failures < failure_threshold: do not trigger down, do not resolve yet.
	cand.state = stateSkip
	return cand
}

func buildProbeSSLCandidate(rule store.AlertRule, m store.Monitor, isZh bool) evalCandidate {
	dedupKey := makeDedupKey(rule.ID, store.EntityTypeProbe, m.ID)
	cand := evalCandidate{
		rule:       rule,
		dedupKey:   dedupKey,
		entityType: store.EntityTypeProbe,
		entityID:   m.ID,
		entityName: m.Name,
	}
	if !m.Enabled || m.Status == store.MonitorStatusPaused || m.TLSExpiryAt <= 0 {
		cand.state = stateSkip
		return cand
	}
	if float64(m.TLSDaysLeft) <= rule.Threshold {
		cand.state = stateBreached
		if isZh {
			if m.TLSDaysLeft <= 0 {
				cand.title = fmt.Sprintf("TLS 证书已过期：%s（%d 天）", m.Name, m.TLSDaysLeft)
				cand.summary = fmt.Sprintf("%s（%s）的 TLS 证书已过期（剩余 %d 天，阈值 ≤ %.0f 天）", m.Name, m.Target, m.TLSDaysLeft, rule.Threshold)
			} else {
				cand.title = fmt.Sprintf("TLS 证书即将到期：%s（剩余 %d 天）", m.Name, m.TLSDaysLeft)
				cand.summary = fmt.Sprintf("%s（%s）的 TLS 证书将在 %d 天后到期（阈值 ≤ %.0f 天）", m.Name, m.Target, m.TLSDaysLeft, rule.Threshold)
			}
		} else {
			if m.TLSDaysLeft <= 0 {
				cand.title = fmt.Sprintf("TLS certificate expired: %s (%dd)", m.Name, m.TLSDaysLeft)
				cand.summary = fmt.Sprintf("TLS certificate for %s (%s) is expired (%d days left; threshold <= %.0fd)", m.Name, m.Target, m.TLSDaysLeft, rule.Threshold)
			} else {
				cand.title = fmt.Sprintf("TLS certificate expiring soon: %s (%dd left)", m.Name, m.TLSDaysLeft)
				cand.summary = fmt.Sprintf("TLS certificate for %s (%s) expires in %d days (threshold <= %.0fd)", m.Name, m.Target, m.TLSDaysLeft, rule.Threshold)
			}
		}
		cand.snapshotJSON = buildProbeSnapshotJSON(m, rule.Threshold)
		return cand
	}
	cand.state = stateHealthy
	if isZh {
		cand.recoverMsg = fmt.Sprintf("%s（%s）的 TLS 证书已更新（剩余 %d 天）", m.Name, m.Target, m.TLSDaysLeft)
	} else {
		cand.recoverMsg = fmt.Sprintf("TLS certificate for %s (%s) renewed (%d days left)", m.Name, m.Target, m.TLSDaysLeft)
	}
	return cand
}

func buildHostSnapshotJSON(h store.HostOverview, metric string, observed, threshold float64) string {
	m := map[string]any{
		"host_id":        h.ID,
		"host_name":      hostDisplayName(h.Host),
		"hostname":       h.Hostname,
		"ip_addrs":       h.IPAddrs,
		"status":         h.Status,
		"last_seen_at":   h.LastSeenAt,
		"metric":         metric,
		"observed_value": observed,
		"threshold":      threshold,
	}
	if h.Latest != nil {
		m["cpu_pct"] = h.Latest.CPUPct
		m["mem_pct"] = h.Latest.MemPct
		m["disk_pct"] = h.Latest.DiskPct
		m["load1"] = h.Latest.Load1
		m["load5"] = h.Latest.Load5
		m["load15"] = h.Latest.Load15
		m["uptime_sec"] = h.Latest.UptimeSec
		m["metrics_ts"] = h.Latest.TS
	}
	b, _ := json.Marshal(m)
	return string(b)
}

func buildProbeSnapshotJSON(m store.Monitor, threshold float64) string {
	snap := map[string]any{
		"monitor_id":           m.ID,
		"monitor_name":         m.Name,
		"monitor_type":         m.Type,
		"target":               m.Target,
		"status":               m.Status,
		"last_error":           m.LastError,
		"last_latency_ms":      m.LastLatencyMS,
		"last_status_code":     m.LastStatusCode,
		"consecutive_failures": m.ConsecutiveFailures,
		"last_check_at":        m.LastCheckAt,
		"threshold":            threshold,
	}
	if m.TLSExpiryAt > 0 {
		snap["tls_expiry_at"] = m.TLSExpiryAt
		snap["tls_days_left"] = m.TLSDaysLeft
		snap["tls_issuer"] = m.TLSIssuer
		snap["tls_subject"] = m.TLSSubject
		snap["tls_verified"] = m.TLSVerified
	}
	b, _ := json.Marshal(snap)
	return string(b)
}

func hostDisplayName(h store.Host) string {
	if strings.TrimSpace(h.Name) != "" {
		return h.Name
	}
	if strings.TrimSpace(h.Hostname) != "" {
		return h.Hostname
	}
	return h.ID
}

// ---- Scope Filtering Helpers ----

func matchHostScope(scope store.AlertRuleScope, h store.Host) bool {
	if len(scope.HostIDs) > 0 && !containsExact(scope.HostIDs, h.ID) {
		return false
	}
	if len(scope.Tags) > 0 && !intersectsFold(scope.Tags, h.Tags) {
		return false
	}
	return true
}

func matchContainerNameScope(scope store.AlertRuleScope, name string) bool {
	if len(scope.ContainerNames) == 0 {
		return true
	}
	clean := strings.TrimPrefix(strings.TrimSpace(name), "/")
	for _, want := range scope.ContainerNames {
		if strings.EqualFold(strings.TrimPrefix(strings.TrimSpace(want), "/"), clean) {
			return true
		}
	}
	return false
}

func matchProbeScope(scope store.AlertRuleScope, m store.Monitor) bool {
	if len(scope.MonitorIDs) > 0 && !containsExact(scope.MonitorIDs, m.ID) {
		return false
	}
	if len(scope.Groups) > 0 && !containsFold(scope.Groups, m.GroupName) {
		return false
	}
	if len(scope.Tags) > 0 && !intersectsFold(scope.Tags, m.Tags) {
		return false
	}
	return true
}

func containsExact(list []string, target string) bool {
	for _, v := range list {
		if v == target {
			return true
		}
	}
	return false
}

func containsFold(list []string, target string) bool {
	for _, v := range list {
		if strings.EqualFold(strings.TrimSpace(v), strings.TrimSpace(target)) {
			return true
		}
	}
	return false
}

func intersectsFold(want, have []string) bool {
	for _, w := range want {
		if containsFold(have, w) {
			return true
		}
	}
	return false
}
