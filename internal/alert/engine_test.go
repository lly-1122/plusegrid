package alert

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pulsegrid/pulsegrid/internal/monitor"
	"github.com/pulsegrid/pulsegrid/internal/store"
)

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func newFakeClock(ts int64) *fakeClock {
	return &fakeClock{now: time.Unix(ts, 0)}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Set(ts int64) {
	c.mu.Lock()
	c.now = time.Unix(ts, 0)
	c.mu.Unlock()
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

type webhookRecorder struct {
	srv      *httptest.Server
	mu       sync.Mutex
	payloads []map[string]any
}

func newWebhookRecorder(t *testing.T) *webhookRecorder {
	t.Helper()
	rec := &webhookRecorder{}
	rec.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		rec.mu.Lock()
		rec.payloads = append(rec.payloads, body)
		rec.mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(rec.srv.Close)
	return rec
}

func (r *webhookRecorder) Count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.payloads)
}

func (r *webhookRecorder) Payloads() []map[string]any {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := make([]map[string]any, len(r.payloads))
	copy(cp, r.payloads)
	return cp
}

func registerWebhookChannel(t *testing.T, st *store.Store, id, url string) {
	t.Helper()
	if _, err := st.CreateNotificationChannel(context.Background(), store.NotificationChannel{
		ID:              id,
		Name:            "Test Webhook " + id,
		Type:            store.ChannelTypeWebhook,
		Enabled:         true,
		NotifyOnResolve: true,
		MinSeverity:     store.SeverityWarning,
		Config:          store.ChannelConfig{URL: url},
	}); err != nil {
		t.Fatalf("CreateNotificationChannel: %v", err)
	}
}

// Anti-noise #1: Server startup grace period prevents host_offline storms after >90s server restart,
// while also NOT prematurely auto-resolving a pre-existing offline incident before the agent reconnects.
func TestEngineHostOfflineStartupGracePeriod(t *testing.T) {
	st := openAlertTestStore(t)
	ctx := context.Background()

	// Host 1 was seen at t=100; server restarted after 400s downtime at t=500 (offlineAfter=90s).
	if _, err := st.CreateHost(ctx, store.Host{
		ID: "h1", Name: "node-1", TokenHash: "tok-h1", LastSeenAt: 100, Status: "online",
	}); err != nil {
		t.Fatalf("CreateHost h1: %v", err)
	}
	// Host 2 was already offline with an open incident BEFORE server restart.
	if _, err := st.CreateHost(ctx, store.Host{
		ID: "h2", Name: "node-2", TokenHash: "tok-h2", LastSeenAt: 50, Status: "offline",
	}); err != nil {
		t.Fatalf("CreateHost h2: %v", err)
	}
	if _, _, err := st.OpenOrGetActiveIncident(ctx, store.Incident{
		ID: "inc-preexisting-h2", RuleID: "builtin-host-offline", RuleName: "Host Offline",
		DedupKey:   makeDedupKey("builtin-host-offline", store.EntityTypeHost, "h2"),
		EntityType: store.EntityTypeHost, EntityID: "h2", EntityName: "node-2",
		Severity: store.SeverityCritical, Title: "Host offline: node-2", TriggeredAt: 200,
	}, store.IncidentEvent{Message: "pre-existing", TS: 200}); err != nil {
		t.Fatalf("open pre-existing incident: %v", err)
	}
	// Host 3 is pending (never connected, LastSeenAt == 0) -> must NEVER trigger offline.
	if _, err := st.CreateHost(ctx, store.Host{
		ID: "h3", Name: "pending-node", TokenHash: "tok-h3", LastSeenAt: 0, Status: "pending",
	}); err != nil {
		t.Fatalf("CreateHost h3: %v", err)
	}

	clk := newFakeClock(530) // 30s after server started at t=500 -> inside 90s grace window
	eng := NewEngine(st, EngineOptions{
		OfflineAfter:    90 * time.Second,
		ServerStartedAt: time.Unix(500, 0),
		NowFn:           clk.Now,
	})

	if err := eng.EvaluateOnce(ctx); err != nil {
		t.Fatalf("EvaluateOnce during grace: %v", err)
	}
	eng.WaitNotifications()

	// h1 must NOT trigger during startup grace; h3 must NOT trigger; h2's pre-existing incident must stay OPEN!
	if _, err := st.GetActiveIncidentByDedupKey(ctx, makeDedupKey("builtin-host-offline", store.EntityTypeHost, "h1")); err != store.ErrNotFound {
		t.Fatalf("expected NO offline incident for h1 during startup grace, got err=%v", err)
	}
	if _, err := st.GetActiveIncidentByDedupKey(ctx, makeDedupKey("builtin-host-offline", store.EntityTypeHost, "h3")); err != store.ErrNotFound {
		t.Fatalf("expected NO offline incident for pending host h3, got err=%v", err)
	}
	h2Inc, err := st.GetIncidentByID(ctx, "inc-preexisting-h2")
	if err != nil || h2Inc.Status != store.IncidentStatusOpen {
		t.Fatalf("expected pre-existing h2 offline incident to remain open during grace, got status=%s err=%v", h2Inc.Status, err)
	}

	// Host 2 reconnects at t=540 -> pre-existing incident auto-resolves!
	clk.Set(540)
	if err := st.TouchHostHeartbeat(ctx, "h2", "v1", nil, 540); err != nil {
		t.Fatalf("TouchHostHeartbeat h2: %v", err)
	}
	if err := eng.EvaluateOnce(ctx); err != nil {
		t.Fatalf("EvaluateOnce h2 reconnect: %v", err)
	}
	eng.WaitNotifications()
	h2Inc, _ = st.GetIncidentByID(ctx, "inc-preexisting-h2")
	if h2Inc.Status != store.IncidentStatusResolved || h2Inc.MTTRSec != 340 {
		t.Fatalf("expected h2 incident resolved with MTTR=340, got status=%s mttr=%d", h2Inc.Status, h2Inc.MTTRSec)
	}

	// Advance past startup grace period (t=591, 91s after serverStartedAt=500): h1 still silent -> NOW fires!
	clk.Set(591)
	if err := eng.EvaluateOnce(ctx); err != nil {
		t.Fatalf("EvaluateOnce after grace: %v", err)
	}
	eng.WaitNotifications()

	h1Inc, err := st.GetActiveIncidentByDedupKey(ctx, makeDedupKey("builtin-host-offline", store.EntityTypeHost, "h1"))
	if err != nil {
		t.Fatalf("expected h1 host_offline incident after grace expired, got err=%v", err)
	}
	if h1Inc.Severity != store.SeverityCritical || h1Inc.SnapshotJSON == "{}" {
		t.Fatalf("unexpected h1 offline incident: %+v", h1Inc)
	}
}

// Anti-noise #2: When a host is offline, skip host_cpu/host_mem/host_disk/container_abnormal
// so frozen pre-disconnect metrics and container states do NOT cause cascading alert storms.
func TestEngineOfflineSuppressesCascadingMetricAndContainerAlerts(t *testing.T) {
	st := openAlertTestStore(t)
	ctx := context.Background()

	if _, err := st.CreateHost(ctx, store.Host{
		ID: "h-cascade", Name: "frozen-node", TokenHash: "tok-cas",
	}); err != nil {
		t.Fatalf("CreateHost: %v", err)
	}
	// Ingest extreme frozen metrics + restarting container at t=1000
	if err := st.IngestHostBatch(ctx, "h-cascade", nil, []store.HostMetricPoint{
		{TS: 1000, CPUPct: 99.5, MemPct: 98.0, DiskPct: 97.5, Load1: 12.0},
	}, []store.ContainerMetric{
		{ContainerID: "c-crash", TS: 1000, Name: "api", Image: "app:v1", State: "restarting", StatusText: "Restarting (1)"},
	}, true); err != nil {
		t.Fatalf("IngestHostBatch: %v", err)
	}
	// Pin last_seen_at to 1000
	if err := st.TouchHostHeartbeat(ctx, "h-cascade", "v1", nil, 1000); err != nil {
		t.Fatalf("TouchHostHeartbeat: %v", err)
	}

	clk := newFakeClock(1000)
	eng := NewEngine(st, EngineOptions{
		OfflineAfter:    90 * time.Second,
		ServerStartedAt: time.Unix(0, 0),
		NowFn:           clk.Now,
	})

	// At t=1000 (online): starts pending timers for cpu/mem/disk/container.
	if err := eng.EvaluateOnce(ctx); err != nil {
		t.Fatalf("eval t=1000: %v", err)
	}

	// Host goes offline (no further heartbeats). Evaluate at t=1100, t=1200, t=1300 (> 180s).
	for _, ts := range []int64{1100, 1200, 1300} {
		clk.Set(ts)
		if err := eng.EvaluateOnce(ctx); err != nil {
			t.Fatalf("eval t=%d: %v", ts, err)
		}
	}
	eng.WaitNotifications()

	active, err := st.ListActiveIncidents(ctx)
	if err != nil {
		t.Fatalf("ListActiveIncidents: %v", err)
	}
	if len(active) != 1 {
		t.Fatalf("expected ONLY 1 active incident (host_offline) with cascading alerts suppressed, got %d: %+v", len(active), active)
	}
	if active[0].RuleID != "builtin-host-offline" {
		t.Fatalf("expected builtin-host-offline, got %s", active[0].RuleID)
	}
}

// Duration debounce + frozen fault snapshot + MTTR recovery notification.
func TestEngineDurationDebounceSnapshotAndMTTR(t *testing.T) {
	st := openAlertTestStore(t)
	ctx := context.Background()
	rec := newWebhookRecorder(t)
	registerWebhookChannel(t, st, "ch-wh", rec.srv.URL)

	if _, err := st.CreateHost(ctx, store.Host{
		ID: "h-cpu", Name: "compute-01", TokenHash: "tok-cpu",
	}); err != nil {
		t.Fatalf("CreateHost: %v", err)
	}

	clk := newFakeClock(2000)
	eng := NewEngine(st, EngineOptions{
		OfflineAfter:    90 * time.Second,
		PublicURL:       "https://monitor.example.com",
		ServerStartedAt: time.Unix(0, 0),
		NowFn:           clk.Now,
	})

	setCPU := func(ts int64, cpu float64) {
		clk.Set(ts)
		if err := st.IngestHostBatch(ctx, "h-cpu", nil, []store.HostMetricPoint{
			{TS: ts, CPUPct: cpu, MemPct: 40, DiskPct: 50, Load1: 8.5},
		}, nil, false); err != nil {
			t.Fatalf("IngestHostBatch: %v", err)
		}
		if err := st.TouchHostHeartbeat(ctx, "h-cpu", "v1", nil, ts); err != nil {
			t.Fatalf("TouchHostHeartbeat: %v", err)
		}
	}

	// Default builtin-host-cpu has threshold=90, duration_sec=180.
	setCPU(2000, 95.0)
	_ = eng.EvaluateOnce(ctx) // starts debounce at 2000
	setCPU(2120, 96.0)
	_ = eng.EvaluateOnce(ctx) // 120s < 180s -> still pending
	// Transient recovery resets debounce timer!
	setCPU(2140, 45.0)
	_ = eng.EvaluateOnce(ctx)
	// Spike again at 2160
	setCPU(2160, 94.0)
	_ = eng.EvaluateOnce(ctx) // new debounce starts at 2160
	setCPU(2280, 95.5)
	_ = eng.EvaluateOnce(ctx) // 120s < 180s -> must NOT fire yet

	if active, _ := st.ListActiveIncidents(ctx); len(active) != 0 {
		t.Fatalf("expected 0 incidents before 180s continuous breach, got %d", len(active))
	}

	// At t=2340 (2340 - 2160 == 180s) -> FIRES!
	setCPU(2340, 97.2)
	_ = eng.EvaluateOnce(ctx)
	eng.WaitNotifications()

	inc, err := st.GetActiveIncidentByDedupKey(ctx, makeDedupKey("builtin-host-cpu", store.EntityTypeHost, "h-cpu"))
	if err != nil {
		t.Fatalf("expected CPU incident triggered at t=2340: %v", err)
	}
	var snap map[string]any
	if err := json.Unmarshal([]byte(inc.SnapshotJSON), &snap); err != nil {
		t.Fatalf("unmarshal snapshot: %v", err)
	}
	if snap["cpu_pct"] != 97.2 || snap["load1"] != 8.5 {
		t.Fatalf("unexpected frozen snapshot: %v", snap)
	}
	if rec.Count() != 1 {
		t.Fatalf("expected 1 triggered webhook, got %d", rec.Count())
	}

	// Recover at t=2490 (MTTR = 150s = "2m 30s")
	setCPU(2490, 30.0)
	_ = eng.EvaluateOnce(ctx)
	eng.WaitNotifications()

	resolved, err := st.GetIncidentByID(ctx, inc.ID)
	if err != nil || resolved.Status != store.IncidentStatusResolved || resolved.MTTRSec != 150 {
		t.Fatalf("expected resolved incident with MTTR=150, got %+v err=%v", resolved, err)
	}
	if rec.Count() != 2 {
		t.Fatalf("expected 2 webhooks (triggered + resolved), got %d", rec.Count())
	}
	lastPayload := rec.Payloads()[1]
	if lastPayload["event"] != NotifyEventResolved || lastPayload["mttr_human"] != "2m 30s" ||
		lastPayload["detail_url"] != "https://monitor.example.com/incidents/"+inc.ID {
		t.Fatalf("unexpected resolved webhook payload: %+v", lastPayload)
	}
}

// Anti-noise #3a: Incident triggered during a silence window (last_notified_at == 0)
// MUST NOT send a recovery notification when it later auto-resolves (even AFTER silence expires!).
func TestEngineSilencedTriggerSuppressesRecoveryNotification(t *testing.T) {
	st := openAlertTestStore(t)
	ctx := context.Background()
	rec := newWebhookRecorder(t)
	registerWebhookChannel(t, st, "ch-wh", rec.srv.URL)

	if _, err := st.CreateHost(ctx, store.Host{
		ID: "h-sil", Name: "db-01", TokenHash: "tok-sil",
	}); err != nil {
		t.Fatalf("CreateHost: %v", err)
	}
	// Active silence for h-sil from t=3000 to t=3200
	if _, err := st.CreateSilence(ctx, store.Silence{
		ID: "sil-db", Name: "DB backup window",
		EntityType: store.EntityTypeHost, EntityID: "h-sil",
		StartsAt: 3000, EndsAt: 3200, CreatedBy: "admin",
	}); err != nil {
		t.Fatalf("CreateSilence: %v", err)
	}

	clk := newFakeClock(3000)
	eng := NewEngine(st, EngineOptions{
		OfflineAfter:    90 * time.Second,
		ServerStartedAt: time.Unix(0, 0),
		NowFn:           clk.Now,
	})

	setDisk := func(ts int64, disk float64) {
		clk.Set(ts)
		_ = st.IngestHostBatch(ctx, "h-sil", nil, []store.HostMetricPoint{
			{TS: ts, CPUPct: 20, MemPct: 30, DiskPct: disk},
		}, nil, false)
		_ = st.TouchHostHeartbeat(ctx, "h-sil", "v1", nil, ts)
	}

	// builtin-host-disk duration_sec=60 -> breach at 3010, triggers at 3070 (inside silence [3000, 3200)).
	setDisk(3010, 95.0)
	_ = eng.EvaluateOnce(ctx)
	setDisk(3070, 95.0)
	_ = eng.EvaluateOnce(ctx)
	eng.WaitNotifications()

	inc, err := st.GetActiveIncidentByDedupKey(ctx, makeDedupKey("builtin-host-disk", store.EntityTypeHost, "h-sil"))
	if err != nil {
		t.Fatalf("expected silenced disk incident created: %v", err)
	}
	if inc.LastNotifiedAt != 0 {
		t.Fatalf("expected last_notified_at=0 for silenced incident, got %d", inc.LastNotifiedAt)
	}
	if rec.Count() != 0 {
		t.Fatalf("expected 0 webhook calls while silenced, got %d", rec.Count())
	}
	events, _ := st.ListIncidentEvents(ctx, inc.ID)
	hasSilenced := false
	for _, ev := range events {
		if ev.Type == store.IncidentEventSilenced {
			hasSilenced = true
		}
	}
	if !hasSilenced {
		t.Fatalf("expected silenced timeline event recorded, got %+v", events)
	}

	// Advance PAST silence expiry (t=3500 > 3200) and recover disk -> MUST NOT send recovery webhook!
	setDisk(3500, 60.0)
	_ = eng.EvaluateOnce(ctx)
	eng.WaitNotifications()

	resolved, _ := st.GetIncidentByID(ctx, inc.ID)
	if resolved.Status != store.IncidentStatusResolved {
		t.Fatalf("expected auto-resolved status, got %s", resolved.Status)
	}
	if rec.Count() != 0 {
		t.Fatalf("expected 0 webhook calls on recovery of never-notified incident, got %d", rec.Count())
	}
}

// Anti-noise #3b: Manual Resolve suppresses re-creation while underlying fault persists,
// then re-arms the dedup_key once the entity recovers to healthy at least once.
func TestEngineManualResolveSuppressionAndRearm(t *testing.T) {
	st := openAlertTestStore(t)
	ctx := context.Background()
	rec := newWebhookRecorder(t)
	registerWebhookChannel(t, st, "ch-wh", rec.srv.URL)

	if _, err := st.CreateHost(ctx, store.Host{
		ID: "h-man", Name: "storage-01", TokenHash: "tok-man",
	}); err != nil {
		t.Fatalf("CreateHost: %v", err)
	}

	clk := newFakeClock(4000)
	eng := NewEngine(st, EngineOptions{
		OfflineAfter:    90 * time.Second,
		ServerStartedAt: time.Unix(0, 0),
		NowFn:           clk.Now,
	})

	setDisk := func(ts int64, disk float64) {
		clk.Set(ts)
		_ = st.IngestHostBatch(ctx, "h-man", nil, []store.HostMetricPoint{
			{TS: ts, CPUPct: 10, MemPct: 20, DiskPct: disk},
		}, nil, false)
		_ = st.TouchHostHeartbeat(ctx, "h-man", "v1", nil, ts)
	}

	// Trigger builtin-host-disk (duration=60s)
	setDisk(4000, 95.0)
	_ = eng.EvaluateOnce(ctx)
	setDisk(4060, 95.0)
	_ = eng.EvaluateOnce(ctx)
	eng.WaitNotifications()

	inc1, err := st.GetActiveIncidentByDedupKey(ctx, makeDedupKey("builtin-host-disk", store.EntityTypeHost, "h-man"))
	if err != nil {
		t.Fatalf("expected initial disk incident: %v", err)
	}

	// Operator manually resolves while disk is STILL 95%
	clk.Set(4080)
	resInc, err := eng.ManualResolve(ctx, inc1.ID, "admin", "expanding volume")
	if err != nil || resInc.Status != store.IncidentStatusResolved || resInc.ResolveReason != store.ResolveReasonManual {
		t.Fatalf("ManualResolve failed: %+v err=%v", resInc, err)
	}

	// Next 5 evaluation ticks over 150s with disk STILL 95%: MUST NOT re-open!
	for _, ts := range []int64{4095, 4110, 4140, 4180, 4240} {
		setDisk(ts, 95.0)
		_ = eng.EvaluateOnce(ctx)
	}
	eng.WaitNotifications()

	if active, _ := st.ListActiveIncidents(ctx); len(active) != 0 {
		t.Fatalf("expected 0 re-opened incidents after manual resolve while fault persists, got %d", len(active))
	}

	// Disk returns to healthy (70%) once -> re-arms dedup_key!
	setDisk(4260, 70.0)
	_ = eng.EvaluateOnce(ctx)

	// Disk spikes back to 95% and holds 60s -> MUST open a brand new incident!
	setDisk(4280, 95.0)
	_ = eng.EvaluateOnce(ctx)
	setDisk(4340, 95.0)
	_ = eng.EvaluateOnce(ctx)
	eng.WaitNotifications()

	inc2, err := st.GetActiveIncidentByDedupKey(ctx, makeDedupKey("builtin-host-disk", store.EntityTypeHost, "h-man"))
	if err != nil {
		t.Fatalf("expected re-armed dedup_key to open new incident: %v", err)
	}
	if inc2.ID == inc1.ID {
		t.Fatalf("expected new incident ID, got same %s", inc2.ID)
	}
}

// Container abnormal triggers after 60s, respects host silence, and auto-resolves if container disappears while host online.
func TestEngineContainerAbnormalAndDisappearedAutoResolve(t *testing.T) {
	st := openAlertTestStore(t)
	ctx := context.Background()

	if _, err := st.CreateHost(ctx, store.Host{
		ID: "h-doc", Name: "docker-01", TokenHash: "tok-doc",
	}); err != nil {
		t.Fatalf("CreateHost: %v", err)
	}

	clk := newFakeClock(5000)
	eng := NewEngine(st, EngineOptions{
		OfflineAfter:    90 * time.Second,
		ServerStartedAt: time.Unix(0, 0),
		NowFn:           clk.Now,
	})

	report := func(ts int64, containers []store.ContainerMetric) {
		clk.Set(ts)
		_ = st.IngestHostBatch(ctx, "h-doc", nil, []store.HostMetricPoint{
			{TS: ts, CPUPct: 20, MemPct: 30, DiskPct: 40},
		}, containers, true)
		_ = st.TouchHostHeartbeat(ctx, "h-doc", "v1", nil, ts)
	}

	report(5000, []store.ContainerMetric{
		{ContainerID: "cid-1", TS: 5000, Name: "/worker", Image: "worker:1", State: "restarting", StatusText: "Restarting (137)"},
	})
	_ = eng.EvaluateOnce(ctx)
	report(5060, []store.ContainerMetric{
		{ContainerID: "cid-1", TS: 5060, Name: "/worker", Image: "worker:1", State: "restarting", StatusText: "Restarting (137)"},
	})
	_ = eng.EvaluateOnce(ctx)
	eng.WaitNotifications()

	dedupKey := makeDedupKey("builtin-container-abnormal", store.EntityTypeContainer, "h-doc:cid-1")
	inc, err := st.GetActiveIncidentByDedupKey(ctx, dedupKey)
	if err != nil {
		t.Fatalf("expected container_abnormal incident: %v", err)
	}
	if inc.EntityName != "docker-01/worker" {
		t.Fatalf("unexpected container entity_name: %q", inc.EntityName)
	}

	// Container is removed from online host -> auto-resolves!
	report(5100, []store.ContainerMetric{})
	_ = eng.EvaluateOnce(ctx)
	eng.WaitNotifications()

	res, _ := st.GetIncidentByID(ctx, inc.ID)
	if res.Status != store.IncidentStatusResolved {
		t.Fatalf("expected removed container incident auto-resolved, got %s", res.Status)
	}
}

// P2 probe_down + probe_ssl (including expired self-signed cert) + dual concurrent trigger race test!
func TestEngineProbeDownSSLAndConcurrentDualDriverRace(t *testing.T) {
	st := openAlertTestStore(t)
	ctx := context.Background()
	rec := newWebhookRecorder(t)
	registerWebhookChannel(t, st, "ch-wh", rec.srv.URL)

	// 1. HTTPS monitor that will go DOWN and recover via P2 Scheduler + concurrent EvaluateOnce
	if _, err := st.CreateMonitor(ctx, store.Monitor{
		ID: "mon-api", Name: "Campus API", Type: store.MonitorTypeHTTP,
		Target: "https://api.campus.internal/health", Enabled: true,
		IntervalSec: 60, FailureThreshold: 2, RecoveryThreshold: 1,
	}); err != nil {
		t.Fatalf("CreateMonitor mon-api: %v", err)
	}
	// 2. HTTPS monitor with InsecureSkipVerify=true and EXPIRED self-signed cert (daysLeft=-3, status=degraded, OK=true)
	if _, err := st.CreateMonitor(ctx, store.Monitor{
		ID: "mon-selfsigned", Name: "Internal Self-Signed", Type: store.MonitorTypeHTTP,
		Target: "https://selfsigned.internal", Enabled: true,
		Config: store.MonitorConfig{InsecureSkipVerify: true, CertWarnDays: 14},
	}); err != nil {
		t.Fatalf("CreateMonitor mon-selfsigned: %v", err)
	}
	// 3. Plain TCP monitor (no TLS -> TLSExpiryAt==0, TLSDaysLeft==0) must NOT trigger probe_ssl!
	if _, err := st.CreateMonitor(ctx, store.Monitor{
		ID: "mon-tcp", Name: "Redis TCP", Type: store.MonitorTypeTCP,
		Target: "198.51.100.2:6379", Enabled: true,
	}); err != nil {
		t.Fatalf("CreateMonitor mon-tcp: %v", err)
	}

	now := time.Now().Unix()
	if _, err := st.RecordMonitorCheck(ctx, "mon-selfsigned", store.MonitorStateSnapshot{
		Status:               store.MonitorStatusDegraded,
		ConsecutiveFailures:  0,
		ConsecutiveSuccesses: 1,
		LastCheckAt:          now,
		HasTLS:               true,
		TLSExpiryAt:          now - 3*86400,
		TLSDaysLeft:          -3,
		TLSVerified:          false,
	}, store.MonitorResult{TS: now, OK: true, Status: store.MonitorStatusDegraded, TLSDaysLeft: -3, TLSExpiryAt: now - 3*86400}); err != nil {
		t.Fatalf("RecordMonitorCheck selfsigned: %v", err)
	}
	if _, err := st.RecordMonitorCheck(ctx, "mon-tcp", store.MonitorStateSnapshot{
		Status: store.MonitorStatusUp, ConsecutiveSuccesses: 1, LastCheckAt: now,
	}, store.MonitorResult{TS: now, OK: true, Status: store.MonitorStatusUp}); err != nil {
		t.Fatalf("RecordMonitorCheck tcp: %v", err)
	}

	eng := NewEngine(st, EngineOptions{
		OfflineAfter:    90 * time.Second,
		ServerStartedAt: time.Unix(0, 0),
	})

	// Evaluate SSL rule: mon-selfsigned triggers probe_ssl (NOT probe_down); mon-tcp triggers nothing!
	if err := eng.EvaluateOnce(ctx); err != nil {
		t.Fatalf("EvaluateOnce SSL: %v", err)
	}
	eng.WaitNotifications()

	if _, err := st.GetActiveIncidentByDedupKey(ctx, makeDedupKey("builtin-probe-ssl", store.EntityTypeProbe, "mon-selfsigned")); err != nil {
		t.Fatalf("expected probe_ssl incident for expired self-signed cert: %v", err)
	}
	if _, err := st.GetActiveIncidentByDedupKey(ctx, makeDedupKey("builtin-probe-down", store.EntityTypeProbe, "mon-selfsigned")); err != store.ErrNotFound {
		t.Fatalf("expected NO probe_down for reachable degraded self-signed cert, got err=%v", err)
	}
	if _, err := st.GetActiveIncidentByDedupKey(ctx, makeDedupKey("builtin-probe-ssl", store.EntityTypeProbe, "mon-tcp")); err != store.ErrNotFound {
		t.Fatalf("expected NO probe_ssl for plain TCP monitor, got err=%v", err)
	}

	// Now wire P2 Scheduler -> HandleMonitorTransition AND race it against concurrent EvaluateOnce goroutines!
	var step atomic.Int32
	sched := monitor.NewScheduler(st, monitor.SchedulerOptions{
		ProbeFn: func(ctx context.Context, m store.Monitor, defaultProxyURL string) monitor.ProbeOutcome {
			if step.Load() < 2 {
				return monitor.ProbeOutcome{OK: false, LatencyMS: 45, Error: "connection refused"}
			}
			return monitor.ProbeOutcome{OK: true, LatencyMS: 12, StatusCode: 200}
		},
		OnStateChange: func(tr monitor.StateTransition) {
			eng.HandleMonitorTransition(ctx, tr)
		},
	})

	// Fail 1/2 -> degraded (not down yet)
	step.Store(0)
	if _, _, err := sched.CheckNow(ctx, "mon-api"); err != nil {
		t.Fatalf("CheckNow fail 1: %v", err)
	}
	if _, err := st.GetActiveIncidentByDedupKey(ctx, makeDedupKey("builtin-probe-down", store.EntityTypeProbe, "mon-api")); err != store.ErrNotFound {
		t.Fatalf("expected NO probe_down on 1/2 failure, got err=%v", err)
	}

	// Fail 2/2 -> transitions to DOWN while 6 goroutines concurrently hammer EvaluateOnce + HandleMonitorTransition!
	step.Store(1)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		_, _, _ = sched.CheckNow(ctx, "mon-api")
	}()
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			if idx%2 == 0 {
				_ = eng.EvaluateOnce(ctx)
			} else {
				eng.HandleMonitorTransition(ctx, monitor.StateTransition{
					MonitorID:  "mon-api",
					Name:       "Campus API",
					PrevStatus: store.MonitorStatusDegraded,
					NewStatus:  store.MonitorStatusDown,
					Error:      "connection refused",
					TS:         time.Now().Unix(),
				})
			}
		}(i)
	}
	wg.Wait()
	eng.WaitNotifications()

	// Must have EXACTLY 1 active probe_down incident for mon-api!
	monDownIncs, err := st.ListIncidents(ctx, store.IncidentFilter{
		EntityType: store.EntityTypeProbe,
		EntityID:   "mon-api",
		RuleID:     "builtin-probe-down",
	})
	if err != nil || len(monDownIncs) != 1 || monDownIncs[0].Status != store.IncidentStatusOpen {
		t.Fatalf("expected exactly 1 open probe_down incident under concurrent dual triggers, got %d: %+v err=%v", len(monDownIncs), monDownIncs, err)
	}

	// Concurrent recovery via CheckNow + EvaluateOnce!
	step.Store(2)
	wg.Add(1)
	go func() {
		defer wg.Done()
		_, _, _ = sched.CheckNow(ctx, "mon-api")
	}()
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = eng.EvaluateOnce(ctx)
		}()
	}
	wg.Wait()
	eng.WaitNotifications()

	resolvedMonInc, err := st.GetIncidentByID(ctx, monDownIncs[0].ID)
	if err != nil || resolvedMonInc.Status != store.IncidentStatusResolved {
		t.Fatalf("expected mon-api incident resolved under concurrent recovery, got %+v err=%v", resolvedMonInc, err)
	}

	// Count webhooks for mon-api: MUST be exactly 1 triggered + 1 resolved (no duplicate notifications!).
	var trigCnt, resCnt int
	for _, p := range rec.Payloads() {
		if p["incident_id"] != monDownIncs[0].ID {
			continue
		}
		if p["event"] == NotifyEventTriggered {
			trigCnt++
		} else if p["event"] == NotifyEventResolved {
			resCnt++
		}
	}
	if trigCnt != 1 || resCnt != 1 {
		t.Fatalf("expected exactly 1 triggered & 1 resolved webhook for mon-api, got triggered=%d resolved=%d", trigCnt, resCnt)
	}

	// Bonus: Concurrent ManualResolve vs EvaluateOnce race stress check.
	if _, err := st.CreateHost(ctx, store.Host{
		ID: "h-race", Name: "race-host", TokenHash: "tok-race", LastSeenAt: 10, Status: "offline",
	}); err != nil {
		t.Fatalf("CreateHost h-race: %v", err)
	}
	_ = eng.EvaluateOnce(ctx)
	eng.WaitNotifications()
	raceInc, err := st.GetActiveIncidentByDedupKey(ctx, makeDedupKey("builtin-host-offline", store.EntityTypeHost, "h-race"))
	if err != nil {
		t.Fatalf("expected race-host offline incident: %v", err)
	}
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			if idx == 0 {
				_, _ = eng.ManualResolve(ctx, raceInc.ID, "admin", "planned maintenance")
			} else {
				_ = eng.EvaluateOnce(ctx)
			}
		}(i)
	}
	wg.Wait()
	eng.WaitNotifications()
	// After ManualResolve completes, no new incident should open while host remains offline.
	_ = eng.EvaluateOnce(ctx)
	eng.WaitNotifications()
	if activeRace, _ := st.ListActiveIncidentsByEntity(ctx, store.EntityTypeHost, "h-race"); len(activeRace) != 0 {
		t.Fatalf("expected 0 active incidents for h-race after concurrent ManualResolve, got %d (%s)", len(activeRace), fmt.Sprintf("%+v", activeRace))
	}
}

func TestEngineRuleScopeFiltering(t *testing.T) {
	st := openAlertTestStore(t)
	ctx := context.Background()

	// Disable builtin host_cpu so we test our custom scoped rule cleanly.
	disabled := false
	if _, err := st.UpdateAlertRule(ctx, "builtin-host-cpu", store.AlertRuleUpdate{Enabled: &disabled}); err != nil {
		t.Fatalf("disable builtin-host-cpu: %v", err)
	}
	if _, err := st.CreateAlertRule(ctx, store.AlertRule{
		ID:          "rule-prod-cpu",
		Name:        "Prod CPU > 80%",
		Enabled:     true,
		RuleType:    store.RuleTypeHostCPU,
		EntityType:  store.EntityTypeHost,
		Scope:       store.AlertRuleScope{Tags: []string{"prod"}},
		Severity:    store.SeverityCritical,
		Threshold:   80,
		DurationSec: 0,
	}); err != nil {
		t.Fatalf("CreateAlertRule: %v", err)
	}

	if _, err := st.CreateHost(ctx, store.Host{ID: "h-prod", Name: "prod-1", Tags: []string{"Prod", "web"}, TokenHash: "t1"}); err != nil {
		t.Fatalf("CreateHost prod: %v", err)
	}
	if _, err := st.CreateHost(ctx, store.Host{ID: "h-dev", Name: "dev-1", Tags: []string{"staging"}, TokenHash: "t2"}); err != nil {
		t.Fatalf("CreateHost dev: %v", err)
	}

	ts := int64(6000)
	for _, hid := range []string{"h-prod", "h-dev"} {
		_ = st.IngestHostBatch(ctx, hid, nil, []store.HostMetricPoint{{TS: ts, CPUPct: 88}}, nil, false)
		_ = st.TouchHostHeartbeat(ctx, hid, "v1", nil, ts)
	}

	eng := NewEngine(st, EngineOptions{
		OfflineAfter:    90 * time.Second,
		ServerStartedAt: time.Unix(0, 0),
		NowFn:           func() time.Time { return time.Unix(ts, 0) },
	})
	if err := eng.EvaluateOnce(ctx); err != nil {
		t.Fatalf("EvaluateOnce: %v", err)
	}
	eng.WaitNotifications()

	if _, err := st.GetActiveIncidentByDedupKey(ctx, makeDedupKey("rule-prod-cpu", store.EntityTypeHost, "h-prod")); err != nil {
		t.Fatalf("expected scoped rule to fire on prod-1: %v", err)
	}
	if _, err := st.GetActiveIncidentByDedupKey(ctx, makeDedupKey("rule-prod-cpu", store.EntityTypeHost, "h-dev")); err != store.ErrNotFound {
		t.Fatalf("expected scoped rule to skip dev-1, got err=%v", err)
	}
}

func TestEngineStartBackgroundLoopAndGracefulStop(t *testing.T) {
	st := openAlertTestStore(t)
	ctx, cancel := context.WithCancel(context.Background())

	if _, err := st.CreateHost(ctx, store.Host{
		ID: "h-bg", Name: "bg-host", TokenHash: "tok-bg", LastSeenAt: 10, Status: "offline",
	}); err != nil {
		t.Fatalf("CreateHost: %v", err)
	}

	var notified atomic.Int32
	eng := NewEngine(st, EngineOptions{
		OfflineAfter:    90 * time.Second,
		EvalInterval:    25 * time.Millisecond,
		ServerStartedAt: time.Unix(0, 0),
		OnIncidentChange: func(eventType string, inc store.Incident) {
			if eventType == NotifyEventTriggered && inc.EntityID == "h-bg" {
				notified.Add(1)
			}
		},
	})
	eng.Start(ctx)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if notified.Load() > 0 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	cancel()
	eng.Wait()

	if notified.Load() != 1 {
		t.Fatalf("expected background loop to trigger exactly 1 offline incident, got %d", notified.Load())
	}
}

func TestEngineConcurrentStartTransitionsAndWaitNotificationsNoRace(t *testing.T) {
	st := openAlertTestStore(t)
	ctx, cancel := context.WithCancel(context.Background())
	rec := newWebhookRecorder(t)
	registerWebhookChannel(t, st, "ch-race-wg", rec.srv.URL)

	if _, err := st.CreateMonitor(ctx, store.Monitor{
		ID: "mon-wg", Name: "WG Monitor", Type: store.MonitorTypeHTTP,
		Target: "https://wg.example.com", Enabled: true, FailureThreshold: 1, RecoveryThreshold: 1,
	}); err != nil {
		t.Fatalf("CreateMonitor: %v", err)
	}

	eng := NewEngine(st, EngineOptions{
		OfflineAfter:    90 * time.Second,
		EvalInterval:    10 * time.Millisecond,
		ServerStartedAt: time.Unix(0, 0),
	})
	eng.Start(ctx)

	var wg sync.WaitGroup
	// Repeatedly call WaitNotifications concurrently with Start + HandleMonitorTransition
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 20; i++ {
			eng.WaitNotifications()
			time.Sleep(2 * time.Millisecond)
		}
	}()
	for i := 0; i < 6; i++ {
		now := time.Now().Unix() + int64(i)
		if i%2 == 0 {
			_, _ = st.RecordMonitorCheck(ctx, "mon-wg", store.MonitorStateSnapshot{
				Status: store.MonitorStatusDown, ConsecutiveFailures: 1, LastCheckAt: now,
			}, store.MonitorResult{TS: now, OK: false, Status: store.MonitorStatusDown})
			eng.HandleMonitorTransition(ctx, monitor.StateTransition{
				MonitorID: "mon-wg", PrevStatus: store.MonitorStatusUp, NewStatus: store.MonitorStatusDown, TS: now,
			})
		} else {
			_, _ = st.RecordMonitorCheck(ctx, "mon-wg", store.MonitorStateSnapshot{
				Status: store.MonitorStatusUp, ConsecutiveSuccesses: 1, LastCheckAt: now,
			}, store.MonitorResult{TS: now, OK: true, Status: store.MonitorStatusUp})
			eng.HandleMonitorTransition(ctx, monitor.StateTransition{
				MonitorID: "mon-wg", PrevStatus: store.MonitorStatusDown, NewStatus: store.MonitorStatusUp, TS: now,
			})
		}
		time.Sleep(5 * time.Millisecond)
	}
	wg.Wait()
	cancel()
	eng.Wait()
}

// Regression test: Slow trigger webhook still in-flight when entity auto-resolves MUST still deliver
// the recovery notification (and deliver triggered BEFORE resolved), whereas a failed trigger webhook
// MUST NOT emit a recovery notification.
func TestEngineSlowTriggerNotifyFollowedByFastAutoResolve(t *testing.T) {
	t.Run("slow_trigger_succeeds_delivers_recovery_in_order", func(t *testing.T) {
		st := openAlertTestStore(t)
		ctx := context.Background()

		var mu sync.Mutex
		var events []string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			ev, _ := body["event"].(string)
			if ev == NotifyEventTriggered {
				time.Sleep(150 * time.Millisecond)
			}
			mu.Lock()
			events = append(events, ev)
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
		}))
		defer srv.Close()
		registerWebhookChannel(t, st, "ch-slow", srv.URL)

		if _, err := st.CreateMonitor(ctx, store.Monitor{
			ID: "mon-flap", Name: "Flap API", Type: store.MonitorTypeHTTP,
			Target: "https://flap.example.com", Enabled: true, FailureThreshold: 1, RecoveryThreshold: 1,
		}); err != nil {
			t.Fatalf("CreateMonitor: %v", err)
		}

		eng := NewEngine(st, EngineOptions{OfflineAfter: 90 * time.Second, ServerStartedAt: time.Unix(0, 0)})

		// Transition DOWN -> starts slow async trigger HTTP POST (150ms)
		now := time.Now().Unix()
		_, _ = st.RecordMonitorCheck(ctx, "mon-flap", store.MonitorStateSnapshot{
			Status: store.MonitorStatusDown, ConsecutiveFailures: 1, LastCheckAt: now, LastError: "timeout",
		}, store.MonitorResult{TS: now, OK: false, Status: store.MonitorStatusDown})
		eng.HandleMonitorTransition(ctx, monitor.StateTransition{
			MonitorID: "mon-flap", PrevStatus: store.MonitorStatusUp, NewStatus: store.MonitorStatusDown, TS: now,
		})

		// Recover UP 20ms later WHILE trigger webhook is still in-flight!
		time.Sleep(20 * time.Millisecond)
		_, _ = st.RecordMonitorCheck(ctx, "mon-flap", store.MonitorStateSnapshot{
			Status: store.MonitorStatusUp, ConsecutiveSuccesses: 1, LastCheckAt: now + 1,
		}, store.MonitorResult{TS: now + 1, OK: true, Status: store.MonitorStatusUp})
		eng.HandleMonitorTransition(ctx, monitor.StateTransition{
			MonitorID: "mon-flap", PrevStatus: store.MonitorStatusDown, NewStatus: store.MonitorStatusUp, TS: now + 1,
		})

		eng.WaitNotifications()

		mu.Lock()
		got := append([]string(nil), events...)
		mu.Unlock()
		if len(got) != 2 || got[0] != NotifyEventTriggered || got[1] != NotifyEventResolved {
			t.Fatalf("expected [triggered, resolved] in order, got %v", got)
		}
	})

	t.Run("slow_trigger_fails_suppresses_recovery", func(t *testing.T) {
		st := openAlertTestStore(t)
		ctx := context.Background()

		var mu sync.Mutex
		var events []string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			ev, _ := body["event"].(string)
			mu.Lock()
			events = append(events, ev)
			mu.Unlock()
			if ev == NotifyEventTriggered {
				time.Sleep(100 * time.Millisecond)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			w.WriteHeader(http.StatusOK)
		}))
		defer srv.Close()
		registerWebhookChannel(t, st, "ch-fail", srv.URL)

		if _, err := st.CreateMonitor(ctx, store.Monitor{
			ID: "mon-fail", Name: "Fail API", Type: store.MonitorTypeHTTP,
			Target: "https://fail.example.com", Enabled: true, FailureThreshold: 1, RecoveryThreshold: 1,
		}); err != nil {
			t.Fatalf("CreateMonitor: %v", err)
		}

		eng := NewEngine(st, EngineOptions{
			OfflineAfter:    90 * time.Second,
			ServerStartedAt: time.Unix(0, 0),
			Dispatcher: NewDispatcher(st, DispatcherOptions{
				RequestTimeout: 2 * time.Second,
				MaxRetries:     -1,
			}),
		})

		now := time.Now().Unix()
		_, _ = st.RecordMonitorCheck(ctx, "mon-fail", store.MonitorStateSnapshot{
			Status: store.MonitorStatusDown, ConsecutiveFailures: 1, LastCheckAt: now,
		}, store.MonitorResult{TS: now, OK: false, Status: store.MonitorStatusDown})
		eng.HandleMonitorTransition(ctx, monitor.StateTransition{
			MonitorID: "mon-fail", PrevStatus: store.MonitorStatusUp, NewStatus: store.MonitorStatusDown, TS: now,
		})

		time.Sleep(20 * time.Millisecond)
		_, _ = st.RecordMonitorCheck(ctx, "mon-fail", store.MonitorStateSnapshot{
			Status: store.MonitorStatusUp, ConsecutiveSuccesses: 1, LastCheckAt: now + 1,
		}, store.MonitorResult{TS: now + 1, OK: true, Status: store.MonitorStatusUp})
		eng.HandleMonitorTransition(ctx, monitor.StateTransition{
			MonitorID: "mon-fail", PrevStatus: store.MonitorStatusDown, NewStatus: store.MonitorStatusUp, TS: now + 1,
		})

		eng.WaitNotifications()

		mu.Lock()
		got := append([]string(nil), events...)
		mu.Unlock()
		if len(got) != 1 || got[0] != NotifyEventTriggered {
			t.Fatalf("expected only failed trigger attempt and NO recovery webhook, got %v", got)
		}
	})
}

// Regression test: Calling ManualResolve on an already-resolved historical incident MUST NOT
// suppress a brand-new fault for the same dedup_key.
func TestEngineManualResolveOnAlreadyResolvedDoesNotSuppressLiveFault(t *testing.T) {
	st := openAlertTestStore(t)
	ctx := context.Background()

	if _, err := st.CreateHost(ctx, store.Host{ID: "h-dup", Name: "disk-01", TokenHash: "tok-dup"}); err != nil {
		t.Fatalf("CreateHost: %v", err)
	}
	clk := newFakeClock(7000)
	eng := NewEngine(st, EngineOptions{
		OfflineAfter:    90 * time.Second,
		ServerStartedAt: time.Unix(0, 0),
		NowFn:           clk.Now,
	})
	setDisk := func(ts int64, disk float64) {
		clk.Set(ts)
		_ = st.IngestHostBatch(ctx, "h-dup", nil, []store.HostMetricPoint{{TS: ts, DiskPct: disk}}, nil, false)
		_ = st.TouchHostHeartbeat(ctx, "h-dup", "v1", nil, ts)
	}

	// Open & auto-resolve inc1
	setDisk(7000, 95)
	_ = eng.EvaluateOnce(ctx)
	setDisk(7060, 95)
	_ = eng.EvaluateOnce(ctx)
	inc1, err := st.GetActiveIncidentByDedupKey(ctx, makeDedupKey("builtin-host-disk", store.EntityTypeHost, "h-dup"))
	if err != nil {
		t.Fatalf("expected inc1: %v", err)
	}
	setDisk(7100, 50)
	_ = eng.EvaluateOnce(ctx)

	// New fault starts pending at 7200; stale UI clicks ManualResolve on already-resolved inc1!
	setDisk(7200, 96)
	_ = eng.EvaluateOnce(ctx)
	if _, err := eng.ManualResolve(ctx, inc1.ID, "admin", "stale click"); err != nil {
		t.Fatalf("ManualResolve stale: %v", err)
	}

	// At 7260 (60s continuous breach), inc2 MUST still open!
	setDisk(7260, 96)
	_ = eng.EvaluateOnce(ctx)
	eng.WaitNotifications()

	inc2, err := st.GetActiveIncidentByDedupKey(ctx, makeDedupKey("builtin-host-disk", store.EntityTypeHost, "h-dup"))
	if err != nil {
		t.Fatalf("expected new incident inc2 after stale ManualResolve on already-resolved inc1, got err=%v", err)
	}
	if inc2.ID == inc1.ID {
		t.Fatalf("expected brand-new incident ID, got %s", inc2.ID)
	}
}

// Regression test: Disabling and re-enabling a rule MUST reset its stale pendingSince debounce timer.
func TestEngineRuleDisableResetsPendingDebounceTimer(t *testing.T) {
	st := openAlertTestStore(t)
	ctx := context.Background()

	if _, err := st.CreateHost(ctx, store.Host{ID: "h-deb", Name: "cpu-01", TokenHash: "tok-deb"}); err != nil {
		t.Fatalf("CreateHost: %v", err)
	}
	clk := newFakeClock(8000)
	eng := NewEngine(st, EngineOptions{
		OfflineAfter:    90 * time.Second,
		ServerStartedAt: time.Unix(0, 0),
		NowFn:           clk.Now,
	})
	setCPU := func(ts int64, cpu float64) {
		clk.Set(ts)
		_ = st.IngestHostBatch(ctx, "h-deb", nil, []store.HostMetricPoint{{TS: ts, CPUPct: cpu}}, nil, false)
		_ = st.TouchHostHeartbeat(ctx, "h-deb", "v1", nil, ts)
	}

	// Start pending timer at t=8000 (duration_sec=180)
	setCPU(8000, 95)
	_ = eng.EvaluateOnce(ctx)

	// Disable rule, evaluate at t=8020
	disabled := false
	_, _ = st.UpdateAlertRule(ctx, "builtin-host-cpu", store.AlertRuleUpdate{Enabled: &disabled})
	setCPU(8020, 95)
	_ = eng.EvaluateOnce(ctx)

	// Re-enable rule at t=8500 -> must NOT immediately fire using stale t=8000 timer!
	enabled := true
	_, _ = st.UpdateAlertRule(ctx, "builtin-host-cpu", store.AlertRuleUpdate{Enabled: &enabled})
	setCPU(8500, 95)
	_ = eng.EvaluateOnce(ctx)
	if _, err := st.GetActiveIncidentByDedupKey(ctx, makeDedupKey("builtin-host-cpu", store.EntityTypeHost, "h-deb")); err != store.ErrNotFound {
		t.Fatalf("expected stale pending timer cleared on disable, got err=%v", err)
	}

	// Holds 180s from t=8500 -> fires at t=8680
	setCPU(8680, 95)
	_ = eng.EvaluateOnce(ctx)
	if _, err := st.GetActiveIncidentByDedupKey(ctx, makeDedupKey("builtin-host-cpu", store.EntityTypeHost, "h-deb")); err != nil {
		t.Fatalf("expected incident after fresh 180s breach at t=8680: %v", err)
	}
}

// Regression test: Repeated concurrent dual-driver down/up transitions MUST NEVER leave ghost incidents
// or falsely resolve an open incident due to stale EvaluateOnce snapshots.
func TestEngineConcurrentDualDriverNoStaleSnapshotGhostIncident(t *testing.T) {
	st := openAlertTestStore(t)
	ctx := context.Background()

	// Seed several hosts so EvaluateOnce does real work before reaching monitors.
	for i := 0; i < 8; i++ {
		hid := fmt.Sprintf("h-pad-%d", i)
		_, _ = st.CreateHost(ctx, store.Host{ID: hid, Name: hid, TokenHash: "tok-" + hid, LastSeenAt: time.Now().Unix(), Status: "online"})
	}
	if _, err := st.CreateMonitor(ctx, store.Monitor{
		ID: "mon-race", Name: "Race API", Type: store.MonitorTypeHTTP,
		Target: "https://race.example.com", Enabled: true, FailureThreshold: 1, RecoveryThreshold: 1,
	}); err != nil {
		t.Fatalf("CreateMonitor: %v", err)
	}

	eng := NewEngine(st, EngineOptions{OfflineAfter: 90 * time.Second, ServerStartedAt: time.Unix(0, 0)})

	var isUp atomic.Bool
	isUp.Store(true)
	sched := monitor.NewScheduler(st, monitor.SchedulerOptions{
		ProbeFn: func(ctx context.Context, m store.Monitor, defaultProxyURL string) monitor.ProbeOutcome {
			if isUp.Load() {
				return monitor.ProbeOutcome{OK: true, LatencyMS: 5, StatusCode: 200}
			}
			return monitor.ProbeOutcome{OK: false, LatencyMS: 5, Error: "down"}
		},
		OnStateChange: func(tr monitor.StateTransition) {
			eng.HandleMonitorTransition(ctx, tr)
		},
	})

	// Initial UP
	_, _, _ = sched.CheckNow(ctx, "mon-race")

	for round := 0; round < 20; round++ {
		// Transition DOWN while concurrent EvaluateOnce goroutines hammer the engine.
		isUp.Store(false)
		var wg sync.WaitGroup
		for i := 0; i < 4; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_ = eng.EvaluateOnce(ctx)
			}()
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _, _ = sched.CheckNow(ctx, "mon-race")
		}()
		wg.Wait()

		// After concurrent DOWN round settles, monitor is DOWN so there MUST be exactly 1 active incident!
		activeDown, err := st.ListActiveIncidentsByEntity(ctx, store.EntityTypeProbe, "mon-race")
		if err != nil || len(activeDown) != 1 {
			t.Fatalf("round %d (DOWN): expected 1 active incident (no stale false-resolve), got %d err=%v", round, len(activeDown), err)
		}

		// Transition UP while concurrent EvaluateOnce goroutines hammer the engine.
		isUp.Store(true)
		for i := 0; i < 4; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_ = eng.EvaluateOnce(ctx)
			}()
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _, _ = sched.CheckNow(ctx, "mon-race")
		}()
		wg.Wait()

		// After concurrent UP round settles, monitor is UP so there MUST be 0 active incidents (no stale ghost incident)!
		activeUp, err := st.ListActiveIncidentsByEntity(ctx, store.EntityTypeProbe, "mon-race")
		if err != nil || len(activeUp) != 0 {
			t.Fatalf("round %d (UP): expected 0 active incidents (no stale ghost re-open), got %d err=%v", round, len(activeUp), err)
		}
	}
	eng.WaitNotifications()
}

func TestEngineChineseIncidentTitlesAndSummaries(t *testing.T) {
	st := openAlertTestStore(t)
	ctx := context.Background()

	if _, err := st.CreateHost(ctx, store.Host{
		ID: "h-zh", Name: "ubuntu-01", TokenHash: "tok-zh", LastSeenAt: 100, Status: "online",
	}); err != nil {
		t.Fatalf("CreateHost: %v", err)
	}
	if _, err := st.CreateMonitor(ctx, store.Monitor{
		ID: "mon-zh", Name: "校内教务网", Type: store.MonitorTypeHTTP, Target: "https://jw.campus.local",
		Enabled: true, IntervalSec: 60, TimeoutSec: 5, FailureThreshold: 1, RecoveryThreshold: 1,
		Status: store.MonitorStatusDown, ConsecutiveFailures: 2, LastError: "connection refused",
	}); err != nil {
		t.Fatalf("CreateMonitor: %v", err)
	}

	clk := newFakeClock(500)
	eng := NewEngine(st, EngineOptions{
		OfflineAfter:    90 * time.Second,
		ServerStartedAt: time.Unix(0, 0),
		NotifyLang:      LangZhCN,
		NowFn:           clk.Now,
	})

	if err := eng.EvaluateOnce(ctx); err != nil {
		t.Fatalf("EvaluateOnce: %v", err)
	}
	eng.WaitNotifications()

	hostInc, err := st.GetActiveIncidentByDedupKey(ctx, makeDedupKey("builtin-host-offline", store.EntityTypeHost, "h-zh"))
	if err != nil {
		t.Fatalf("expected host offline incident: %v", err)
	}
	if hostInc.Title != "主机离线：ubuntu-01" || !strings.Contains(hostInc.Summary, "未上报心跳") {
		t.Fatalf("expected Chinese host offline text, got title=%q summary=%q", hostInc.Title, hostInc.Summary)
	}

	probeInc, err := st.GetActiveIncidentByDedupKey(ctx, makeDedupKey("builtin-probe-down", store.EntityTypeProbe, "mon-zh"))
	if err != nil {
		t.Fatalf("expected probe down incident: %v", err)
	}
	if probeInc.Title != "拨测不可达：校内教务网" || !strings.Contains(probeInc.Summary, "连续 2 次检测失败") {
		t.Fatalf("expected Chinese probe down text, got title=%q summary=%q", probeInc.Title, probeInc.Summary)
	}

	// Host reconnects -> auto-resolve timeline message should also be Chinese.
	clk.Set(560)
	if err := st.TouchHostHeartbeat(ctx, "h-zh", "v1", nil, 560); err != nil {
		t.Fatalf("TouchHostHeartbeat: %v", err)
	}
	if err := eng.EvaluateOnce(ctx); err != nil {
		t.Fatalf("EvaluateOnce recover: %v", err)
	}
	eng.WaitNotifications()

	events, err := st.ListIncidentEvents(ctx, hostInc.ID)
	if err != nil || len(events) < 2 {
		t.Fatalf("ListIncidentEvents: len=%d err=%v", len(events), err)
	}
	lastEvt := events[len(events)-1]
	if lastEvt.Type != store.IncidentEventResolved || !strings.Contains(lastEvt.Message, "已恢复在线") {
		t.Fatalf("expected Chinese recovery message, got type=%s msg=%q", lastEvt.Type, lastEvt.Message)
	}
}
