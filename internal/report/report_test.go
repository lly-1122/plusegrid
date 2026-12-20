package report

import (
	"bytes"
	"context"
	"encoding/csv"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/pulsegrid/pulsegrid/internal/store"
)

func TestBuildEmptyDatabase(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	now := time.Date(2026, 12, 18, 21, 0, 0, 0, time.Local)
	d, err := Build(ctx, st, Request{Preset: "30d", Scope: "all", Lang: "zh-CN"}, now, 90*time.Second)
	if err != nil {
		t.Fatalf("Build empty db failed: %v", err)
	}
	if d.Summary.TotalNodes != 0 || d.Summary.TotalTrafficBytes != 0 || d.Summary.OverallSLAPct != 0 {
		t.Fatalf("expected clean zero summary on empty db, got %+v", d.Summary)
	}
	if len(d.DailyTraffic) == 0 {
		t.Fatalf("expected calendar days populated for 30d window")
	}

	// Verify all 3 renderers succeed cleanly on empty DB without panics or NaN
	htmlBytes, err := RenderHTML(d)
	if err != nil {
		t.Fatalf("RenderHTML empty failed: %v", err)
	}
	if !strings.Contains(string(htmlBytes), "@media print") || !strings.Contains(string(htmlBytes), "window.print()") {
		t.Fatalf("expected print CSS and print button in HTML report")
	}
	md := RenderMarkdown(d)
	if !strings.Contains(md, "# PulseGrid 运维与流量分析报告") {
		t.Fatalf("expected Chinese Markdown heading, got: %s", md[:min(120, len(md))])
	}
	csvBytes, err := RenderCSV(d, "summary")
	if err != nil {
		t.Fatalf("RenderCSV empty failed: %v", err)
	}
	if !bytes.HasPrefix(csvBytes, []byte{0xEF, 0xBB, 0xBF}) {
		t.Fatalf("expected UTF-8 BOM prefix on CSV export")
	}
}

func TestBuildTrafficIntegrationOfflineGapAndPartialCoverage(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	now := time.Date(2026, 12, 18, 20, 0, 0, 0, time.Local)
	nowUnix := now.Unix()

	// Host A: server onboarded 10 days ago, online for 2 hours, then offline for 4 hours, then online 2 hours
	// Inside a 30-day window: must NOT extrapolate across the 4-hour offline gap or the 20 empty leading days!
	srv, err := st.CreateHost(ctx, store.Host{
		ID:        "h-srv",
		Name:      "ubuntu-01",
		TokenHash: "tok-srv",
		Config:    store.HostConfig{IntervalSec: 15, DockerEnabled: true},
	})
	if err != nil {
		t.Fatalf("create server: %v", err)
	}
	// Backdate created_at to 10 days ago
	_, _ = st.DB().ExecContext(ctx, `UPDATE hosts SET created_at = ?, last_seen_at = ?, status = 'online', mem_total_bytes = ?, disk_total_bytes = ? WHERE id = ?`,
		nowUnix-10*86400, nowUnix-15, int64(16<<30), int64(256<<30), srv.ID)

	// Insert two 2-hour active blocks separated by a 4-hour offline gap (each 5m bucket = 20 samples @ 15s = 300s)
	// Rate: rx=10000 B/s, tx=5000 B/s -> each 300s bucket = 3,000,000 Rx + 1,500,000 Tx
	// Total 48 buckets (4 hours = 14400s) => exact 144,000,000 Rx, 72,000,000 Tx!
	insertBlock := func(startUnix int64, hours int) {
		for i := 0; i < hours*12; i++ {
			bts := ((startUnix + int64(i)*300) / 300) * 300
			_, err := st.DB().ExecContext(ctx, `
				INSERT INTO host_metrics_5m (
					host_id, bucket_ts, samples,
					cpu_avg, cpu_max, cpu_p95,
					mem_avg, mem_max, mem_p95,
					disk_avg, disk_max,
					disk_read_avg, disk_write_avg,
					net_rx_avg, net_rx_max, net_tx_avg, net_tx_max,
					load1_avg, load1_max
				) VALUES (?, ?, 20, 20, 45, 35, 50, 55, 52, 40, 41, 0, 0, 10000, 20000, 5000, 8000, 0.5, 1.2)
			`, srv.ID, bts)
			if err != nil {
				t.Fatalf("insert 5m bucket: %v", err)
			}
		}
	}
	insertBlock(nowUnix-8*3600, 2) // 8h..6h ago
	// 6h..2h ago: OFFLINE GAP (0 buckets!)
	insertBlock(nowUnix-2*3600, 2) // 2h..0h ago

	d, err := Build(ctx, st, Request{Preset: "30d", Scope: "hosts", Lang: "zh-CN"}, now, 90*time.Second)
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	if len(d.Nodes) != 1 {
		t.Fatalf("expected 1 node, got %d", len(d.Nodes))
	}
	n := d.Nodes[0]

	// Exact 4 hours = 14,400s covered (not 30 days = 2,592,000s!)
	if n.CoveredSec < 14000 || n.CoveredSec > 14700 {
		t.Fatalf("expected CoveredSec ~14400 (no gap extrapolation), got %d", n.CoveredSec)
	}
	expectedRx := uint64(144_000_000)
	expectedTx := uint64(72_000_000)
	if math.Abs(float64(n.RxBytes)-float64(expectedRx)) > 3_500_000 || math.Abs(float64(n.TxBytes)-float64(expectedTx)) > 2_000_000 {
		t.Fatalf("unexpected integrated traffic: rx=%d (want ~%d), tx=%d (want ~%d)", n.RxBytes, expectedRx, n.TxBytes, expectedTx)
	}
	// Coverage inside 30d window: 4h / 720h = 0.56% -> must be < 2% and HasPartialCoverage = true!
	if !d.Summary.HasPartialCoverage || n.DataCoveragePct <= 0 || n.DataCoveragePct > 2.0 {
		t.Fatalf("expected honest partial coverage (~0.6%%), got pct=%.1f partial=%v", n.DataCoveragePct, d.Summary.HasPartialCoverage)
	}
	// Average BW over covered seconds must be ~15000 B/s (NOT diluted by 29.8 empty days!)
	if math.Abs(n.AvgTotalBPS-15000) > 200 {
		t.Fatalf("expected active AvgTotalBPS ~15000 B/s, got %.1f", n.AvgTotalBPS)
	}
}

func TestRouterHourlyDownsampleAnd30DayReport(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	now := time.Date(2026, 12, 18, 20, 0, 0, 0, time.Local)
	nowUnix := now.Unix()

	gw, err := st.CreateHost(ctx, store.Host{
		ID:        "rtr-gw",
		Name:      "Router A (Main Gateway)",
		TokenHash: "tok-gw",
		Config: store.HostConfig{
			IntervalSec:  30,
			SourceType:   "prometheus",
			ScrapeURL:    "http://192.168.1.1:9100/metrics",
			WanInterface: "eth1",
			RouterRole:   "gateway",
		},
	})
	if err != nil {
		t.Fatalf("create gw: %v", err)
	}
	_, _ = st.DB().ExecContext(ctx, `UPDATE hosts SET status='online', last_seen_at=?, mem_total_bytes=? WHERE id=?`,
		nowUnix-10, int64(239284224), gw.ID)

	// Write 10 router_metrics_raw points across 2 hours (9 ok guards, 1 degraded guard => 90% compliance)
	baseHour := ((nowUnix - 2*3600) / 3600) * 3600
	for i := 0; i < 10; i++ {
		ts := baseHour + int64(i)*600
		gOK := 1
		if i == 4 {
			gOK = 0
		}
		memAvail := uint64(75_000_000)
		if i == 7 {
			memAvail = 58_000_000 // lowest available memory
		}
		err := st.UpsertRouterSnapshot(ctx, store.RouterSnapshot{
			HostID:           gw.ID,
			TS:               ts,
			Role:             "gateway",
			MemAvailBytes:    memAvail,
			ConntrackEntries: 1500 + i*200,
			ConntrackLimit:   65536,
			HasCampusGuards:  true,
			UA3FUp:           gOK,
			TTLHL128OK:       1,
			Wan6KeepaliveOK:  1,
			CampusAuthOK:     1,
			Payload:          store.RouterSnapshotPayload{WanInterface: "eth1"},
		}, &store.RouterMetricPoint{
			HostID:           gw.ID,
			TS:               ts,
			CPU0SoftIRQPct:   4.0 + float64(i),
			CPU1SoftIRQPct:   8.0 + float64(i),
			ConntrackEntries: 1500 + i*200,
			ConntrackLimit:   65536,
			TempC:            48.0 + float64(i)*0.2,
			MemAvailBytes:    memAvail,
			GuardsOK:         gOK,
			WifiRadioUp:      -1,
		})
		if err != nil {
			t.Fatalf("upsert router snap %d: %v", i, err)
		}
	}

	// Run downsampler -> populates router_metrics_1h!
	if _, _, err := st.RunDownsample(ctx, now); err != nil {
		t.Fatalf("RunDownsample failed: %v", err)
	}

	// Simulate 48h raw retention pruning (delete ALL router_metrics_raw) -> 30d report must STILL work via router_metrics_1h!
	_, err = st.DB().ExecContext(ctx, `DELETE FROM router_metrics_raw`)
	if err != nil {
		t.Fatalf("prune router_metrics_raw: %v", err)
	}

	d, err := Build(ctx, st, Request{Preset: "30d", Scope: "network", Lang: "en-US"}, now, 90*time.Second)
	if err != nil {
		t.Fatalf("Build network report failed: %v", err)
	}
	if len(d.RouterAudits) != 1 {
		t.Fatalf("expected 1 router audit, got %d", len(d.RouterAudits))
	}
	ra := d.RouterAudits[0]
	if math.Abs(ra.GuardCompliancePct-90.0) > 0.1 || ra.GuardComplianceSource != "samples" {
		t.Fatalf("expected 90%% guard compliance from hourly archive, got %.2f%% (%s)", ra.GuardCompliancePct, ra.GuardComplianceSource)
	}
	if ra.MinMemAvailBytes != 58_000_000 {
		t.Fatalf("expected exact MinMemAvailBytes=58000000 from hourly archive, got %d", ra.MinMemAvailBytes)
	}
	if ra.ConntrackMax != 3300 {
		t.Fatalf("expected ConntrackMax=3300, got %d", ra.ConntrackMax)
	}
	if ra.CPU1SoftIRQMax < 16.9 {
		t.Fatalf("expected CPU1SoftIRQMax=17.0, got %.1f", ra.CPU1SoftIRQMax)
	}

	// Also verify HTTP export handler for HTML, Markdown, and CSV (summary + daily)
	h := NewHandler(st, 90*time.Second, "zh-CN")
	for _, tc := range []struct {
		url      string
		wantCT   string
		wantBody string
	}{
		{"/api/v1/reports/export?preset=30d&scope=network&format=html&lang=zh-CN", "text/html", "Router A (Main Gateway)"},
		{"/api/v1/reports/export?preset=30d&scope=network&format=md&lang=zh-CN", "text/markdown", "90.00%"},
		{"/api/v1/reports/export?preset=30d&scope=network&format=csv&csv_mode=summary&lang=zh-CN", "text/csv", "58000000"},
	} {
		req := httptest.NewRequest(http.MethodGet, tc.url, nil)
		rec := httptest.NewRecorder()
		h.HandleExport(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s -> HTTP %d: %s", tc.url, rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Header().Get("Content-Type"), tc.wantCT) {
			t.Fatalf("%s -> unexpected Content-Type %q", tc.url, rec.Header().Get("Content-Type"))
		}
		if !strings.Contains(rec.Body.String(), tc.wantBody) {
			t.Fatalf("%s -> body missing %q", tc.url, tc.wantBody)
		}
		if tc.wantCT == "text/csv" {
			raw := rec.Body.Bytes()
			if !bytes.HasPrefix(raw, []byte{0xEF, 0xBB, 0xBF}) {
				t.Fatalf("CSV missing UTF-8 BOM")
			}
			recs, err := csv.NewReader(bytes.NewReader(raw[3:])).ReadAll()
			if err != nil || len(recs) != 2 {
				t.Fatalf("invalid CSV output: err=%v rows=%d", err, len(recs))
			}
		}
	}
}

func TestResolveTimeRangePresets(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	now := time.Date(2026, 12, 18, 15, 30, 0, 0, loc)

	f7, t7, p7 := ResolveTimeRange("7d", 0, 0, now, loc)
	if p7 != "7d" || t7-f7 != 7*86400 {
		t.Fatalf("unexpected 7d range: %d..%d (%s)", f7, t7, p7)
	}

	flm, tlm, plm := ResolveTimeRange("last_month", 0, 0, now, loc)
	if plm != "last_month" {
		t.Fatalf("unexpected preset %q", plm)
	}
	startLM := time.Unix(flm, 0).In(loc)
	endLM := time.Unix(tlm, 0).In(loc)
	if startLM.Year() != 2026 || startLM.Month() != 11 || startLM.Day() != 1 || endLM.Month() != 11 || endLM.Day() != 30 {
		t.Fatalf("expected full Nov 2026 for last_month, got %s..%s", startLM, endLM)
	}
}

func TestGatewayTrafficBasisNoDoubleCountingAndHTMLPolish(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	now := time.Date(2026, 12, 18, 22, 0, 0, 0, time.Local)
	nowUnix := now.Unix()
	bts := ((nowUnix - 600) / 300) * 300

	gw, _ := st.CreateHost(ctx, store.Host{
		ID: "rtr-gw", Name: "Router A (Main Gateway)", TokenHash: "tok-g",
		Config: store.HostConfig{IntervalSec: 30, SourceType: "prometheus", ScrapeURL: "http://192.168.1.1:9100/metrics", RouterRole: "gateway"},
	})
	ap, _ := st.CreateHost(ctx, store.Host{
		ID: "rtr-ap", Name: "360T7 (5G AP)", TokenHash: "tok-a",
		Config: store.HostConfig{IntervalSec: 30, SourceType: "prometheus", ScrapeURL: "http://192.168.1.2:9100/metrics", RouterRole: "ap"},
	})
	srv, _ := st.CreateHost(ctx, store.Host{
		ID: "h-srv", Name: "ubuntu-01", TokenHash: "tok-s",
		Config: store.HostConfig{IntervalSec: 15, DockerEnabled: true},
	})

	insert5m := func(hid string, samples int, rx, tx float64) {
		_, err := st.DB().ExecContext(ctx, `
			INSERT INTO host_metrics_5m (
				host_id, bucket_ts, samples,
				cpu_avg, cpu_max, cpu_p95, mem_avg, mem_max, mem_p95,
				disk_avg, disk_max, disk_read_avg, disk_write_avg,
				net_rx_avg, net_rx_max, net_tx_avg, net_tx_max, load1_avg, load1_max
			) VALUES (?, ?, ?, 5, 10, 8, 50, 55, 52, 0, 0, 0, 0, ?, ?, ?, ?, 0.2, 0.5)
		`, hid, bts, samples, rx, rx, tx, tx)
		if err != nil {
			t.Fatalf("insert 5m %s: %v", hid, err)
		}
	}
	// Gateway: 10000 B/s rx * 300s = 3,000,000 B; AP: 9000 B/s * 300s = 2,700,000 B; Server: 5000 B/s * 300s = 1,500,000 B
	insert5m(gw.ID, 10, 10000, 2000)
	insert5m(ap.ID, 10, 9000, 1800)
	insert5m(srv.ID, 20, 5000, 1000)

	// Attach latest gateway snapshot with Top LAN Devices
	_ = st.UpsertRouterSnapshot(ctx, store.RouterSnapshot{
		HostID: gw.ID, TS: nowUnix - 10, Role: "gateway", HasCampusGuards: true, UA3FUp: 1, TTLHL128OK: 1, Wan6KeepaliveOK: 1, CampusAuthOK: 1,
		Payload: store.RouterSnapshotPayload{
			Devices: []store.RouterDeviceTraffic{
				{Name: "desktop-01", IP: "192.168.1.101", MAC: "aa:bb:cc:dd:ee:01", RxBytesTotal: 15_000_000_000, TxBytesTotal: 1_000_000_000},
				{Name: "phone-02", IP: "192.168.1.102", MAC: "aa:bb:cc:dd:ee:02", RxBytesTotal: 5_000_000_000, TxBytesTotal: 500_000_000},
			},
		},
	}, nil)

	// 1) All assets (contains gateway) -> MUST use gateway basis (3,600,000 B, NOT 3.6M + 3.24M + 1.8M = 8.64M!)
	allRep, err := Build(ctx, st, Request{Preset: "7d", Scope: "all", Lang: "zh-CN"}, now, 90*time.Second)
	if err != nil {
		t.Fatalf("Build all: %v", err)
	}
	if allRep.Summary.TrafficBasis != "gateway" {
		t.Fatalf("expected TrafficBasis=gateway, got %q", allRep.Summary.TrafficBasis)
	}
	if allRep.Summary.TotalTrafficBytes != 3_600_000 {
		t.Fatalf("expected gateway-only TotalTrafficBytes=3600000 (no double-counting), got %d", allRep.Summary.TotalTrafficBytes)
	}
	var dailySum uint64
	for _, d := range allRep.DailyTraffic {
		dailySum += d.TotalBytes
	}
	if dailySum != 3_600_000 {
		t.Fatalf("expected daily trend sum=3600000 matching gateway basis, got %d", dailySum)
	}

	// Verify HTML polish: no "PulseGrid · PulseGrid", full "Router A (Main Gateway)" label in SVG, Top LAN devices table
	htmlOut, err := RenderHTML(allRep)
	if err != nil {
		t.Fatalf("RenderHTML: %v", err)
	}
	hs := string(htmlOut)
	if strings.Contains(hs, "PulseGrid</strong> · PulseGrid") {
		t.Fatalf("toolbar still contains duplicate PulseGrid branding")
	}
	if strings.Contains(hs, "Gatewa…") || !strings.Contains(hs, ">Router A (Main Gateway)</text>") {
		t.Fatalf("expected full non-truncated Router A (Main Gateway) label in SVG")
	}
	if !strings.Contains(hs, "出口总流量（主路由基准）") {
		t.Fatalf("expected gateway egress basis label in HTML")
	}
	if !strings.Contains(hs, "desktop-01") || !strings.Contains(hs, "局域网终端流量排行 Top 2") {
		t.Fatalf("expected Top LAN Devices table in Section 4 HTML")
	}

	// 2) Hosts-only scope (no gateway) -> MUST use selected_sum basis (1,800,000 B)
	hostRep, err := Build(ctx, st, Request{Preset: "7d", Scope: "hosts", Lang: "zh-CN"}, now, 90*time.Second)
	if err != nil {
		t.Fatalf("Build hosts: %v", err)
	}
	if hostRep.Summary.TrafficBasis != "selected_sum" || hostRep.Summary.TotalTrafficBytes != 1_800_000 {
		t.Fatalf("expected selected_sum=1800000 for hosts-only scope, got basis=%q total=%d", hostRep.Summary.TrafficBasis, hostRep.Summary.TotalTrafficBytes)
	}
}
