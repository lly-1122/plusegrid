package alert

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/pulsegrid/pulsegrid/internal/store"
)

func TestRouterAlertRulesHighSNR(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	if err := st.EnsureDefaultRouterAlertRules(ctx); err != nil {
		t.Fatalf("seed router alert rules: %v", err)
	}
	// Idempotent re-call should not fail or duplicate
	if err := st.EnsureDefaultRouterAlertRules(ctx); err != nil {
		t.Fatalf("re-seed router alert rules: %v", err)
	}

	baseNow := time.Unix(1800000000, 0)
	now := baseNow
	eng := NewEngine(st, EngineOptions{
		OfflineAfter:    90 * time.Second,
		ServerStartedAt: baseNow,
		NowFn:           func() time.Time { return now },
	})

	// Create Gateway + AP hosts
	gw, err := st.CreateHost(ctx, store.Host{
		ID:        "h-gw",
		Name:      "Router A",
		TokenHash: "tok-gw",
		Config:    store.HostConfig{SourceType: "prometheus", ScrapeURL: "http://192.168.1.1:9100/metrics", IntervalSec: 30},
	})
	if err != nil {
		t.Fatalf("create gw: %v", err)
	}
	ap, err := st.CreateHost(ctx, store.Host{
		ID:        "h-ap",
		Name:      "AP B",
		TokenHash: "tok-ap",
		Config:    store.HostConfig{SourceType: "prometheus", ScrapeURL: "http://192.168.1.2:9100/metrics", IntervalSec: 30},
	})
	if err != nil {
		t.Fatalf("create ap: %v", err)
	}

	// Bring both online with healthy initial metrics and align last_seen_at to synthetic clock
	for _, hid := range []string{gw.ID, ap.ID} {
		_ = st.IngestHostBatch(ctx, hid, nil, []store.HostMetricPoint{{
			TS: now.Unix(), CPUPct: 15, MemPct: 60, MemUsedBytes: 140000000, MemTotalBytes: 239000000,
		}}, nil, false)
		_ = st.TouchHostHeartbeat(ctx, hid, "prom-pull", nil, now.Unix())
	}

	// Gateway has high conntrack (4500 >= 4000, even though 4500/65536 is only 6.8%),
	// high softirq (62% >= 50%), and degraded UA3F + WAN6 guard
	_ = st.UpsertRouterSnapshot(ctx, store.RouterSnapshot{
		HostID:           gw.ID,
		TS:               now.Unix(),
		Role:             "gateway",
		CPUSoftIRQPct:    62.5,
		CPU0SoftIRQPct:   20.0,
		CPU1SoftIRQPct:   62.5,
		ConntrackEntries: 4500,
		ConntrackLimit:   65536,
		HasCampusGuards:  true,
		UA3FUp:           0,
		TTLHL128OK:       1,
		Wan6KeepaliveOK:  0,
		CampusAuthOK:     1,
		Payload: store.RouterSnapshotPayload{
			Cores: []store.RouterCoreCPU{{CPU: "cpu0", SoftIRQPct: 20}, {CPU: "cpu1", SoftIRQPct: 62.5}},
		},
	}, nil)

	// AP has NO campus guards (must NOT trigger router_guard) and normal metrics
	_ = st.UpsertRouterSnapshot(ctx, store.RouterSnapshot{
		HostID:           ap.ID,
		TS:               now.Unix(),
		Role:             "ap",
		CPUSoftIRQPct:    5.0,
		HasCampusGuards:  false,
		UA3FUp:           -1,
		TTLHL128OK:       -1,
		Wan6KeepaliveOK:  -1,
		CampusAuthOK:     -1,
		WifiRadioUp:      1,
		WifiClientsCount: 8,
	}, nil)

	// Evaluation 1 (t=0): starts debounce timers (guard=60s, conntrack=120s, softirq=120s) -> 0 incidents yet
	if err := eng.EvaluateOnce(ctx); err != nil {
		t.Fatalf("eval 1: %v", err)
	}
	active, _ := st.ListActiveIncidents(ctx)
	if len(active) != 0 {
		t.Fatalf("expected 0 incidents during debounce, got %d", len(active))
	}

	// Advance +65s (keep hosts fresh): router_guard should trigger now!
	now = baseNow.Add(65 * time.Second)
	_ = st.TouchHostHeartbeat(ctx, gw.ID, "prom-pull", nil, now.Unix())
	_ = st.TouchHostHeartbeat(ctx, ap.ID, "prom-pull", nil, now.Unix())
	if err := eng.EvaluateOnce(ctx); err != nil {
		t.Fatalf("eval 2: %v", err)
	}
	guardInc, err := st.GetActiveIncidentByDedupKey(ctx, makeDedupKey("builtin-router-guard", store.EntityTypeHost, gw.ID))
	if err != nil {
		t.Fatalf("expected router_guard incident on gw: %v", err)
	}
	if !strings.Contains(guardInc.Summary, "UA3F") || !strings.Contains(guardInc.Summary, "WAN6 Keepalive") {
		t.Fatalf("expected exact failed guards in summary, got %q", guardInc.Summary)
	}
	// Verify AP never triggered router_guard
	if _, err := st.GetActiveIncidentByDedupKey(ctx, makeDedupKey("builtin-router-guard", store.EntityTypeHost, ap.ID)); err == nil {
		t.Fatalf("AP must NOT trigger router_guard")
	}

	// Advance +125s: router_conntrack (4000) & router_softirq (50%) should trigger now!
	now = baseNow.Add(125 * time.Second)
	_ = st.TouchHostHeartbeat(ctx, gw.ID, "prom-pull", nil, now.Unix())
	_ = st.TouchHostHeartbeat(ctx, ap.ID, "prom-pull", nil, now.Unix())
	if err := eng.EvaluateOnce(ctx); err != nil {
		t.Fatalf("eval 3: %v", err)
	}
	if _, err := st.GetActiveIncidentByDedupKey(ctx, makeDedupKey("builtin-router-conntrack", store.EntityTypeHost, gw.ID)); err != nil {
		t.Fatalf("expected router_conntrack incident on gw: %v", err)
	}
	if _, err := st.GetActiveIncidentByDedupKey(ctx, makeDedupKey("builtin-router-softirq", store.EntityTypeHost, gw.ID)); err != nil {
		t.Fatalf("expected router_softirq incident on gw: %v", err)
	}

	// Recover all gateway metrics -> all 3 incidents auto-resolve!
	now = baseNow.Add(155 * time.Second)
	_ = st.TouchHostHeartbeat(ctx, gw.ID, "prom-pull", nil, now.Unix())
	_ = st.UpsertRouterSnapshot(ctx, store.RouterSnapshot{
		HostID:           gw.ID,
		TS:               now.Unix(),
		Role:             "gateway",
		CPUSoftIRQPct:    8.0,
		CPU0SoftIRQPct:   4.0,
		CPU1SoftIRQPct:   8.0,
		ConntrackEntries: 1850,
		ConntrackLimit:   65536,
		HasCampusGuards:  true,
		UA3FUp:           1,
		TTLHL128OK:       1,
		Wan6KeepaliveOK:  1,
		CampusAuthOK:     1,
		Payload: store.RouterSnapshotPayload{
			Cores: []store.RouterCoreCPU{{CPU: "cpu0", SoftIRQPct: 4}, {CPU: "cpu1", SoftIRQPct: 8}},
		},
	}, nil)
	if err := eng.EvaluateOnce(ctx); err != nil {
		t.Fatalf("eval 4: %v", err)
	}
	active, _ = st.ListActiveIncidents(ctx)
	if len(active) != 0 {
		t.Fatalf("expected all router incidents to auto-resolve, got %d active", len(active))
	}
}
