package store

import (
	"context"
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func openTestStore(t *testing.T) *Store {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "pulsegrid_test.db")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func TestHostIngestDownsampleAndQueryRouting(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()

	h, err := st.CreateHost(ctx, Host{
		ID:        "host-1",
		Name:      "prod-node-01",
		TokenHash: "hash-abc",
		Tags:      []string{"prod", "eu"},
		Config:    DefaultHostConfig(),
	})
	if err != nil {
		t.Fatalf("CreateHost: %v", err)
	}
	if h.ConfigETag == "" {
		t.Fatalf("expected non-empty config_etag")
	}

	// Verify WAL mode is active
	var journalMode string
	if err := st.DB().QueryRowContext(ctx, `PRAGMA journal_mode;`).Scan(&journalMode); err != nil {
		t.Fatalf("PRAGMA journal_mode: %v", err)
	}
	if journalMode != "wal" {
		t.Fatalf("expected wal journal mode, got %q", journalMode)
	}

	baseTS := int64(1700000400) // divisible by 300 and 3600? 1700000400 / 300 = 5666668, /3600 = 472222.33 -> use 1700002800
	baseTS = (time.Now().Unix()/3600 - 2) * 3600

	var pts []HostMetricPoint
	for i := 0; i < 20; i++ {
		pts = append(pts, HostMetricPoint{
			TS:             baseTS + int64(i*15),
			CPUPct:         float64(10 + i*2), // 10 .. 48
			MemPct:         50.0 + float64(i)*0.5,
			MemUsedBytes:   4 * 1024 * 1024 * 1024,
			MemTotalBytes:  8 * 1024 * 1024 * 1024,
			DiskPct:        42.5,
			DiskUsedBytes:  100 * 1024 * 1024 * 1024,
			DiskTotalBytes: 256 * 1024 * 1024 * 1024,
			DiskReadBPS:    1024,
			DiskWriteBPS:   2048,
			NetRxBPS:       10000,
			NetTxBPS:       5000,
			Load1:          1.25,
			Load5:          1.10,
			Load15:         0.95,
			UptimeSec:      86400,
			ProcsTotal:     120,
			ProcsRunning:   3,
		})
	}

	containers := []ContainerMetric{
		{
			ContainerID:   "c1234567890",
			TS:            baseTS + 285,
			Name:          "nginx",
			Image:         "nginx:alpine",
			State:         "running",
			StatusText:    "Up 2 days",
			CPUPct:        1.5,
			MemUsedBytes:  32 * 1024 * 1024,
			MemLimitBytes: 512 * 1024 * 1024,
			MemPct:        6.25,
			NetRxBPS:      500,
			NetTxBPS:      800,
			PIDs:          4,
		},
	}

	meta := &HostMetaUpdate{
		Hostname:     "ubuntu-prod",
		OS:           "linux",
		Platform:     "ubuntu 22.04",
		Arch:         "amd64",
		CPUCores:     8,
		AgentVersion: "v0.1.0-phase1",
		IPAddrs:      []string{"192.0.2.10"},
	}

	if err := st.IngestHostBatch(ctx, h.ID, meta, pts, containers, true); err != nil {
		t.Fatalf("IngestHostBatch: %v", err)
	}

	// Verify overview
	ov, err := st.GetHostOverview(ctx, h.ID, time.Now(), 90*time.Second)
	if err != nil {
		t.Fatalf("GetHostOverview: %v", err)
	}
	if ov.Status != "online" {
		t.Fatalf("expected online status, got %s", ov.Status)
	}
	if ov.Latest == nil || ov.Latest.CPUPct != 48 {
		t.Fatalf("expected latest CPU 48, got %+v", ov.Latest)
	}
	if ov.ContainersTotal != 1 || ov.ContainersRunning != 1 {
		t.Fatalf("expected 1/1 containers, got %d/%d", ov.ContainersRunning, ov.ContainersTotal)
	}

	// Verify containers list & history
	cList, err := st.ListHostContainers(ctx, h.ID)
	if err != nil || len(cList) != 1 || cList[0].Name != "nginx" {
		t.Fatalf("ListHostContainers failed: len=%d err=%v", len(cList), err)
	}
	cHist, err := st.QueryContainerSeries(ctx, h.ID, "c1234567890", baseTS, baseTS+3600)
	if err != nil || len(cHist) != 1 {
		t.Fatalf("QueryContainerSeries failed: len=%d err=%v", len(cHist), err)
	}

	// Run downsampling
	b5, b1, err := st.RunDownsample(ctx, time.Now())
	if err != nil {
		t.Fatalf("RunDownsample: %v", err)
	}
	if b5 != 1 || b1 != 1 {
		t.Fatalf("expected 1 5m bucket and 1 1h bucket, got b5=%d b1=%d", b5, b1)
	}

	// Query raw (<= 6h)
	rawSeries, res, err := st.QueryHostSeries(ctx, h.ID, baseTS-60, baseTS+600, "auto")
	if err != nil || res != "raw" || len(rawSeries) != 20 {
		t.Fatalf("raw query failed: res=%s len=%d err=%v", res, len(rawSeries), err)
	}

	// Query 5m (24h span -> auto selects 5m)
	s5m, res5m, err := st.QueryHostSeries(ctx, h.ID, baseTS-3600, baseTS+23*3600, "auto")
	if err != nil || res5m != "5m" || len(s5m) != 1 {
		t.Fatalf("5m query failed: res=%s len=%d err=%v", res5m, len(s5m), err)
	}
	// avg of 10, 12, ..., 48 is 29.0; max is 48.0
	if math.Abs(s5m[0].CPUPct-29.0) > 0.01 || math.Abs(s5m[0].CPUMax-48.0) > 0.01 {
		t.Fatalf("unexpected 5m cpu stats: avg=%.2f max=%.2f p95=%.2f", s5m[0].CPUPct, s5m[0].CPUMax, s5m[0].CPUP95)
	}

	// Query 1h (14d span -> auto selects 1h)
	s1h, res1h, err := st.QueryHostSeries(ctx, h.ID, baseTS-86400, baseTS+13*86400, "auto")
	if err != nil || res1h != "1h" || len(s1h) != 1 {
		t.Fatalf("1h query failed: res=%s len=%d err=%v", res1h, len(s1h), err)
	}

	// Test retention cleanup: advance "now" 72h ahead, raw (48h) should be pruned while 5m (30d) survives.
	futureNow := time.Unix(baseTS+72*3600, 0)
	del, err := st.RunRetentionCleanup(ctx, futureNow, RetentionPolicy{
		RawHours:      48,
		FiveMinDays:   30,
		OneHourDays:   365,
		ContainerDays: 7,
	})
	if err != nil {
		t.Fatalf("RunRetentionCleanup: %v", err)
	}
	if del < 20 {
		t.Fatalf("expected >=20 raw rows deleted, got %d", del)
	}
	afterRaw, _, _ := st.QueryHostSeries(ctx, h.ID, baseTS-60, baseTS+600, "raw")
	if len(afterRaw) != 0 {
		t.Fatalf("expected 0 raw rows after retention cleanup, got %d", len(afterRaw))
	}
	after5m, _, _ := st.QueryHostSeries(ctx, h.ID, baseTS-60, baseTS+600, "5m")
	if len(after5m) != 1 {
		t.Fatalf("expected 5m bucket to survive 72h cleanup, got %d", len(after5m))
	}
}

func TestSettingsUpdateChangesETagAndDeleteCascades(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()

	h, err := st.CreateHost(ctx, Host{
		ID:        "host-2",
		Name:      "web-01",
		TokenHash: "hash-web-01",
		Config:    DefaultHostConfig(),
	})
	if err != nil {
		t.Fatalf("CreateHost: %v", err)
	}
	oldETag := h.ConfigETag

	updated, err := st.UpdateHostSettings(ctx, h.ID, "web-01-renamed", []string{"edge"}, HostConfig{
		IntervalSec:   10,
		DockerEnabled: false,
	})
	if err != nil {
		t.Fatalf("UpdateHostSettings: %v", err)
	}
	if updated.ConfigETag == oldETag {
		t.Fatalf("expected config_etag to change after config update")
	}
	if updated.Name != "web-01-renamed" || updated.Config.IntervalSec != 10 || updated.Config.DockerEnabled {
		t.Fatalf("unexpected updated host: %+v", updated)
	}

	if err := st.DeleteHost(ctx, h.ID); err != nil {
		t.Fatalf("DeleteHost: %v", err)
	}
	if _, err := st.GetHostByID(ctx, h.ID); err != ErrNotFound {
		t.Fatalf("expected ErrNotFound after delete, got %v", err)
	}
}

func TestComputeDownsampleFrom(t *testing.T) {
	now := int64(1700200800) // multiple of 3600 and 300
	min5m := now - downsampleRawWindowSec

	// First run (no watermark) -> falls back to retention lower bound.
	if got := computeDownsampleFrom(now, downsampleRawWindowSec, bucket5mSec, 0, false); got != min5m {
		t.Fatalf("first run: got %d, want %d", got, min5m)
	}

	// Normal watermark -> 1-bucket overlap before latest bucket.
	latest := now - 600
	if got := computeDownsampleFrom(now, downsampleRawWindowSec, bucket5mSec, latest, true); got != latest-bucket5mSec {
		t.Fatalf("normal overlap: got %d, want %d", got, latest-bucket5mSec)
	}

	// Stale watermark older than retention -> clamped to retention lower bound.
	stale := now - 10*86400
	if got := computeDownsampleFrom(now, downsampleRawWindowSec, bucket5mSec, stale, true); got != min5m {
		t.Fatalf("stale clamp: got %d, want %d", got, min5m)
	}

	// Future watermark -> clamped to (now bucket - 1 bucket) so current data is never skipped.
	future := now + 7200
	wantMax := now - bucket5mSec
	if got := computeDownsampleFrom(now, downsampleRawWindowSec, bucket5mSec, future, true); got != wantMax {
		t.Fatalf("future clamp: got %d, want %d", got, wantMax)
	}

	// Small nowUnix -> lower bound floored at 0.
	if got := computeDownsampleFrom(120, downsampleRawWindowSec, bucket5mSec, 0, false); got != 0 {
		t.Fatalf("small now clamp: got %d, want 0", got)
	}

	// Unaligned latestBucketTS -> aligned down to bucket boundary before 1-bucket overlap.
	unalignedLatest := now - 600 + 137
	if got := computeDownsampleFrom(now, downsampleRawWindowSec, bucket5mSec, unalignedLatest, true); got != now-900 {
		t.Fatalf("unaligned latest: got %d, want %d", got, now-900)
	}

	// Mid-bucket nowUnix -> minFrom rounds up (ceiling) to first intact bucket >= now-span.
	midNow := now + 150
	if got := computeDownsampleFrom(midNow, downsampleRawWindowSec, bucket5mSec, 0, false); got != min5m+bucket5mSec {
		t.Fatalf("mid-bucket retention ceiling: got %d, want %d", got, min5m+bucket5mSec)
	}
}

func TestIncrementalDownsampleAndIdempotency(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()

	h1, err := st.CreateHost(ctx, Host{
		ID:        "host-inc-1",
		Name:      "inc-node-1",
		TokenHash: "hash-inc-1",
		Config:    DefaultHostConfig(),
	})
	if err != nil {
		t.Fatalf("CreateHost h1: %v", err)
	}

	// Fixed aligned clock: 3 hours before now, aligned to 3600s.
	baseHour := int64(1700100000/3600) * 3600
	h0 := baseHour
	h1Hour := baseHour + 3600
	h2Hour := baseHour + 7200

	makePoint := func(ts int64, cpu, mem float64) HostMetricPoint {
		return HostMetricPoint{
			TS:             ts,
			CPUPct:         cpu,
			MemPct:         mem,
			MemUsedBytes:   2 * 1024 * 1024 * 1024,
			MemTotalBytes:  8 * 1024 * 1024 * 1024,
			DiskPct:        40,
			DiskUsedBytes:  50 * 1024 * 1024 * 1024,
			DiskTotalBytes: 200 * 1024 * 1024 * 1024,
			Load1:          1.0,
		}
	}

	// Seed 6 5m buckets across 2 hours for h1:
	// h0: +0, +300, +600, +900 (4 buckets)
	// h1Hour: +0, +300 (2 buckets)
	// Also seed 1 ancient point >48h old to verify retention clamping.
	initialPts := []HostMetricPoint{
		makePoint(h0-50*3600, 99, 99), // beyond 48h retention -> must NOT be downsampled
		makePoint(h0+10, 10, 40),
		makePoint(h0+310, 20, 42),
		makePoint(h0+610, 30, 44),
		makePoint(h0+910, 40, 46),
		makePoint(h1Hour+10, 50, 48),
		makePoint(h1Hour+310, 60, 50),
	}
	if err := st.IngestHostBatch(ctx, h1.ID, nil, initialPts, nil, false); err != nil {
		t.Fatalf("IngestHostBatch initial: %v", err)
	}

	now1 := time.Unix(h1Hour+400, 0)
	b5, b1, err := st.RunDownsample(ctx, now1)
	if err != nil {
		t.Fatalf("RunDownsample pass 1: %v", err)
	}
	if b5 != 6 || b1 != 2 {
		t.Fatalf("pass 1: expected b5=6 b1=2, got b5=%d b1=%d", b5, b1)
	}

	// Verify ancient point (>48h) was NOT downsampled into 5m.
	all5m, _, err := st.QueryHostSeries(ctx, h1.ID, h0-60*3600, h2Hour+3600, "5m")
	if err != nil {
		t.Fatalf("QueryHostSeries 5m pass 1: %v", err)
	}
	if len(all5m) != 6 {
		t.Fatalf("expected 6 5m buckets (ancient excluded), got %d", len(all5m))
	}

	// Pass 2: immediately re-run with no new data -> incremental watermark skips older buckets.
	// Latest 5m bucket is h1Hour+300, so 1-bucket overlap scans from h1Hour+0 -> only 2 5m buckets.
	// Latest 1h bucket is h1Hour, so 1-bucket overlap scans from h0 -> 2 1h buckets.
	b5, b1, err = st.RunDownsample(ctx, now1)
	if err != nil {
		t.Fatalf("RunDownsample pass 2: %v", err)
	}
	if b5 != 2 || b1 != 2 {
		t.Fatalf("pass 2 (incremental idempotent): expected b5=2 b1=2, got b5=%d b1=%d", b5, b1)
	}

	// Verify stored values remain identical after idempotent re-run.
	afterPass2, _, err := st.QueryHostSeries(ctx, h1.ID, h0-60, h2Hour+3600, "5m")
	if err != nil || len(afterPass2) != 6 {
		t.Fatalf("QueryHostSeries 5m pass 2: len=%d err=%v", len(afterPass2), err)
	}
	for i := range all5m {
		if math.Abs(all5m[i].CPUPct-afterPass2[i].CPUPct) > 0.001 || math.Abs(all5m[i].CPUMax-afterPass2[i].CPUMax) > 0.001 {
			t.Fatalf("idempotency mismatch at bucket %d: before=%+v after=%+v", i, all5m[i], afterPass2[i])
		}
	}

	// Pass 3: add an in-flight point into the previous overlap bucket (h1Hour+100),
	// an in-flight point into the latest bucket (h1Hour+350), and a new bucket in h2Hour.
	// Advance now to h2Hour+120.
	deltaPts := []HostMetricPoint{
		makePoint(h1Hour+100, 70, 52), // avg of [50, 70] = 60, max = 70
		makePoint(h1Hour+350, 80, 54), // avg of [60, 80] = 70, max = 80
		makePoint(h2Hour+15, 25, 35),  // new 5m & 1h bucket
	}
	if err := st.IngestHostBatch(ctx, h1.ID, nil, deltaPts, nil, false); err != nil {
		t.Fatalf("IngestHostBatch delta: %v", err)
	}
	now2 := time.Unix(h2Hour+120, 0)
	b5, b1, err = st.RunDownsample(ctx, now2)
	if err != nil {
		t.Fatalf("RunDownsample pass 3: %v", err)
	}
	// Only h1Hour+0, h1Hour+300, h2Hour+0 should be scanned/written for 5m (NOT h0 buckets).
	// For 1h, watermark was h1Hour -> overlap h0 -> scans h0, h1Hour, h2Hour (3 1h buckets).
	if b5 != 3 || b1 != 3 {
		t.Fatalf("pass 3 (in-flight + new): expected b5=3 b1=3, got b5=%d b1=%d", b5, b1)
	}

	// Verify in-flight updates were incorporated in both 5m and 1h tiers.
	s5m, _, err := st.QueryHostSeries(ctx, h1.ID, h1Hour, h2Hour+300, "5m")
	if err != nil || len(s5m) != 3 {
		t.Fatalf("QueryHostSeries 5m pass 3: len=%d err=%v", len(s5m), err)
	}
	if math.Abs(s5m[0].CPUPct-60.0) > 0.01 || math.Abs(s5m[0].CPUMax-70.0) > 0.01 {
		t.Fatalf("expected overlap bucket h1Hour+0 cpu avg=60 max=70, got avg=%.2f max=%.2f", s5m[0].CPUPct, s5m[0].CPUMax)
	}
	if math.Abs(s5m[1].CPUPct-70.0) > 0.01 || math.Abs(s5m[1].CPUMax-80.0) > 0.01 {
		t.Fatalf("expected latest bucket h1Hour+300 cpu avg=70 max=80, got avg=%.2f max=%.2f", s5m[1].CPUPct, s5m[1].CPUMax)
	}
	if math.Abs(s5m[2].CPUPct-25.0) > 0.01 {
		t.Fatalf("expected new bucket h2Hour+0 cpu avg=25, got avg=%.2f", s5m[2].CPUPct)
	}

	s1h, _, err := st.QueryHostSeries(ctx, h1.ID, h0, h2Hour+3600, "1h")
	if err != nil || len(s1h) != 3 {
		t.Fatalf("QueryHostSeries 1h pass 3: len=%d err=%v", len(s1h), err)
	}
	// h1Hour has 4 samples: 50, 70, 60, 80 -> avg=65, max=80
	if math.Abs(s1h[1].CPUPct-65.0) > 0.01 || math.Abs(s1h[1].CPUMax-80.0) > 0.01 {
		t.Fatalf("expected 1h h1Hour cpu avg=65 max=80, got avg=%.2f max=%.2f", s1h[1].CPUPct, s1h[1].CPUMax)
	}

	// Pass 4: verify 1h incremental skip on next run (h0 is now outside 1-bucket overlap of h2Hour).
	// Also add a second host with older backfilled points to ensure per-host watermarks don't starve new hosts.
	h2, err := st.CreateHost(ctx, Host{
		ID:        "host-inc-2",
		Name:      "inc-node-2",
		TokenHash: "hash-inc-2",
		Config:    DefaultHostConfig(),
	})
	if err != nil {
		t.Fatalf("CreateHost h2: %v", err)
	}
	backfillPts := []HostMetricPoint{
		makePoint(h0+20, 33, 55),
		makePoint(h0+320, 44, 56),
	}
	if err := st.IngestHostBatch(ctx, h2.ID, nil, backfillPts, nil, false); err != nil {
		t.Fatalf("IngestHostBatch h2: %v", err)
	}
	b5, b1, err = st.RunDownsample(ctx, now2)
	if err != nil {
		t.Fatalf("RunDownsample pass 4: %v", err)
	}
	// h1: latest 5m is h2Hour+0 -> overlap starts at h2Hour-300 -> only 1 5m bucket (h2Hour+0)
	// h2: no 5m watermark -> 2 5m buckets (h0+0, h0+300)
	// Total 5m = 3.
	// h1: latest 1h is h2Hour -> overlap starts at h1Hour -> 2 1h buckets (h1Hour, h2Hour; h0 skipped!)
	// h2: no 1h watermark -> 1 1h bucket (h0)
	// Total 1h = 3.
	if b5 != 3 || b1 != 3 {
		t.Fatalf("pass 4 (multi-host + 1h skip): expected b5=3 b1=3, got b5=%d b1=%d", b5, b1)
	}

	h2Series, _, err := st.QueryHostSeries(ctx, h2.ID, h0-60, h2Hour+3600, "5m")
	if err != nil || len(h2Series) != 2 {
		t.Fatalf("expected 2 backfilled 5m buckets for h2, got len=%d err=%v", len(h2Series), err)
	}
}

func TestDownsampleRetentionBoundaryNoPartialCorruption(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()

	h, err := st.CreateHost(ctx, Host{
		ID:        "host-ret-edge",
		Name:      "ret-edge-node",
		TokenHash: "hash-ret-edge",
		Config:    DefaultHostConfig(),
	})
	if err != nil {
		t.Fatalf("CreateHost: %v", err)
	}

	b0 := int64(1700100000/bucket5mSec) * bucket5mSec
	pts := []HostMetricPoint{
		{TS: b0 + 10, CPUPct: 10, MemPct: 40},
		{TS: b0 + 200, CPUPct: 90, MemPct: 60},
	}
	if err := st.IngestHostBatch(ctx, h.ID, nil, pts, nil, false); err != nil {
		t.Fatalf("IngestHostBatch: %v", err)
	}

	// Downsample while both raw points exist -> avg must be 50.
	if b5, _, err := st.RunDownsample(ctx, time.Unix(b0+350, 0)); err != nil || b5 != 1 {
		t.Fatalf("initial downsample: b5=%d err=%v", b5, err)
	}

	// Advance 48h + 150s (mid-bucket!) so retention deletes b0+10 but leaves b0+200.
	edgeNow := time.Unix(b0+48*3600+150, 0)
	policy := RetentionPolicy{RawHours: 48, FiveMinDays: 30, OneHourDays: 365, ContainerDays: 7}
	del, err := st.RunRetentionCleanup(ctx, edgeNow, policy)
	if err != nil || del != 1 {
		t.Fatalf("expected exactly 1 raw row pruned at mid-bucket cutoff, got del=%d err=%v", del, err)
	}

	// Re-run downsampling on the stale host at edgeNow -> must NOT overwrite b0 with only b0+200 (cpu=90).
	if _, _, err := st.RunDownsampleWithPolicy(ctx, edgeNow, policy); err != nil {
		t.Fatalf("RunDownsampleWithPolicy at edgeNow: %v", err)
	}

	s5m, _, err := st.QueryHostSeries(ctx, h.ID, b0-60, b0+600, "5m")
	if err != nil || len(s5m) != 1 {
		t.Fatalf("QueryHostSeries 5m: len=%d err=%v", len(s5m), err)
	}
	if math.Abs(s5m[0].CPUPct-50.0) > 0.01 {
		t.Fatalf("boundary bucket corrupted by partial raw retention: got cpu_avg=%.2f, want 50.00", s5m[0].CPUPct)
	}
}

func TestDownsampleOfflineBufferFlushAndCustomPolicy(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()

	h, err := st.CreateHost(ctx, Host{
		ID:        "host-buf",
		Name:      "buffered-node",
		TokenHash: "hash-buf",
		Config:    DefaultHostConfig(),
	})
	if err != nil {
		t.Fatalf("CreateHost: %v", err)
	}

	base := int64(1700100000/bucket1hSec) * bucket1hSec
	// Initial online sample at base+10.
	if err := st.IngestHostBatch(ctx, h.ID, nil, []HostMetricPoint{
		{TS: base + 10, CPUPct: 20, MemPct: 50},
	}, nil, false); err != nil {
		t.Fatalf("IngestHostBatch initial: %v", err)
	}
	if b5, _, err := st.RunDownsample(ctx, time.Unix(base+60, 0)); err != nil || b5 != 1 {
		t.Fatalf("initial downsample: b5=%d err=%v", b5, err)
	}

	// Simulate 20-minute disconnect followed by chronological ring-buffer flush (4 new 5m buckets).
	buffered := []HostMetricPoint{
		{TS: base + 310, CPUPct: 30, MemPct: 51},
		{TS: base + 610, CPUPct: 40, MemPct: 52},
		{TS: base + 910, CPUPct: 50, MemPct: 53},
		{TS: base + 1210, CPUPct: 60, MemPct: 54},
	}
	if err := st.IngestHostBatch(ctx, h.ID, nil, buffered, nil, false); err != nil {
		t.Fatalf("IngestHostBatch buffered: %v", err)
	}
	b5, _, err := st.RunDownsample(ctx, time.Unix(base+1300, 0))
	if err != nil {
		t.Fatalf("downsample after reconnect: %v", err)
	}
	// Watermark was base -> overlap scans base..base+1200 -> 5 buckets total (base + 4 buffered).
	if b5 != 5 {
		t.Fatalf("expected 5 5m buckets processed after reconnect flush, got %d", b5)
	}

	series, _, err := st.QueryHostSeries(ctx, h.ID, base-60, base+1800, "5m")
	if err != nil || len(series) != 5 {
		t.Fatalf("expected 5 5m buckets stored after reconnect flush, got len=%d err=%v", len(series), err)
	}

	// Custom RetentionPolicy (2h raw window) must exclude a 5h-old point on a fresh host.
	h2, err := st.CreateHost(ctx, Host{
		ID:        "host-custom-pol",
		Name:      "custom-policy-node",
		TokenHash: "hash-custom-pol",
		Config:    DefaultHostConfig(),
	})
	if err != nil {
		t.Fatalf("CreateHost h2: %v", err)
	}
	if err := st.IngestHostBatch(ctx, h2.ID, nil, []HostMetricPoint{
		{TS: base - 5*3600 + 10, CPUPct: 99, MemPct: 99}, // outside 2h custom raw policy
		{TS: base + 1210, CPUPct: 42, MemPct: 55},        // inside 2h custom raw policy
	}, nil, false); err != nil {
		t.Fatalf("IngestHostBatch h2: %v", err)
	}
	if _, _, err := st.RunDownsampleWithPolicy(ctx, time.Unix(base+1300, 0), RetentionPolicy{
		RawHours:    2,
		FiveMinDays: 1,
	}); err != nil {
		t.Fatalf("RunDownsampleWithPolicy: %v", err)
	}
	h2Series, _, err := st.QueryHostSeries(ctx, h2.ID, base-10*3600, base+1800, "5m")
	if err != nil || len(h2Series) != 1 || math.Abs(h2Series[0].CPUPct-42.0) > 0.01 {
		t.Fatalf("expected only 1 bucket within custom 2h policy (cpu=42), got %+v err=%v", h2Series, err)
	}
}

func TestDownsampleWatermarkUsesIndexSearch(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()

	queries := []string{
		`EXPLAIN QUERY PLAN SELECT bucket_ts FROM host_metrics_5m WHERE host_id = ? ORDER BY bucket_ts DESC LIMIT 1`,
		`EXPLAIN QUERY PLAN SELECT bucket_ts FROM host_metrics_1h WHERE host_id = ? ORDER BY bucket_ts DESC LIMIT 1`,
	}
	for _, q := range queries {
		rows, err := st.DB().QueryContext(ctx, q, "host-1")
		if err != nil {
			t.Fatalf("EXPLAIN QUERY PLAN failed: %v", err)
		}
		var details []string
		for rows.Next() {
			var id, parent, notused int
			var detail string
			if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
				rows.Close()
				t.Fatalf("scan plan: %v", err)
			}
			details = append(details, detail)
		}
		rows.Close()
		joined := strings.Join(details, " | ")
		if !strings.Contains(joined, "SEARCH") || strings.Contains(joined, "SCAN ") {
			t.Fatalf("expected index SEARCH without table/index SCAN for %q, got: %s", q, joined)
		}
	}
}
