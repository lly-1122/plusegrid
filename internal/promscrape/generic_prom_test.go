package promscrape

import (
	"context"
	"encoding/base64"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/pulsegrid/pulsegrid/internal/store"
)

func TestNodeExporterLinuxMetrics(t *testing.T) {
	sample1 := `
# HELP node_cpu_seconds_total Seconds the CPUs spent in each mode.
# TYPE node_cpu_seconds_total counter
node_uname_info{sysname="Linux",nodename="prod-app-01",release="6.8.0-49-generic",machine="x86_64"} 1
node_os_info{name="Ubuntu",pretty_name="Ubuntu 24.04.1 LTS"} 1
node_boot_time_seconds 1700000000
node_time_seconds 1700010000
node_cpu_seconds_total{cpu="0",mode="user"} 100
node_cpu_seconds_total{cpu="0",mode="system"} 20
node_cpu_seconds_total{cpu="0",mode="idle"} 880
node_cpu_seconds_total{cpu="1",mode="user"} 100
node_cpu_seconds_total{cpu="1",mode="system"} 20
node_cpu_seconds_total{cpu="1",mode="idle"} 880
node_memory_MemTotal_bytes 8589934592
node_memory_MemAvailable_bytes 4294967296
node_filesystem_size_bytes{mountpoint="/",fstype="ext4"} 107374182400
node_filesystem_avail_bytes{mountpoint="/",fstype="ext4"} 53687091200
node_filesystem_size_bytes{mountpoint="/var/lib/docker/overlay2/abc",fstype="overlay"} 999999999999
node_filesystem_avail_bytes{mountpoint="/var/lib/docker/overlay2/abc",fstype="overlay"} 100
node_filesystem_size_bytes{mountpoint="/run",fstype="tmpfs"} 104857600
node_filesystem_avail_bytes{mountpoint="/run",fstype="tmpfs"} 104857600
node_disk_read_bytes_total{device="sda"} 1000000
node_disk_read_bytes_total{device="sda1"} 1000000
node_disk_read_bytes_total{device="loop0"} 500000
node_disk_written_bytes_total{device="sda"} 2000000
node_disk_written_bytes_total{device="sda1"} 2000000
node_network_receive_bytes_total{device="eth0"} 10000
node_network_transmit_bytes_total{device="eth0"} 5000
node_load1 0.42
`
	sample2 := `
node_uname_info{sysname="Linux",nodename="prod-app-01",release="6.8.0-49-generic",machine="x86_64"} 1
node_os_info{name="Ubuntu",pretty_name="Ubuntu 24.04.1 LTS"} 1
node_boot_time_seconds 1700000000
node_time_seconds 1700010010
node_cpu_seconds_total{cpu="0",mode="user"} 104
node_cpu_seconds_total{cpu="0",mode="system"} 21
node_cpu_seconds_total{cpu="0",mode="idle"} 885
node_cpu_seconds_total{cpu="1",mode="user"} 104
node_cpu_seconds_total{cpu="1",mode="system"} 21
node_cpu_seconds_total{cpu="1",mode="idle"} 885
node_memory_MemTotal_bytes 8589934592
node_memory_MemAvailable_bytes 4294967296
node_filesystem_size_bytes{mountpoint="/",fstype="ext4"} 107374182400
node_filesystem_avail_bytes{mountpoint="/",fstype="ext4"} 53687091200
node_filesystem_size_bytes{mountpoint="/var/lib/docker/overlay2/abc",fstype="overlay"} 999999999999
node_filesystem_avail_bytes{mountpoint="/var/lib/docker/overlay2/abc",fstype="overlay"} 100
node_disk_read_bytes_total{device="sda"} 1500000
node_disk_read_bytes_total{device="sda1"} 1500000
node_disk_read_bytes_total{device="loop0"} 900000
node_disk_written_bytes_total{device="sda"} 3000000
node_disk_written_bytes_total{device="sda1"} 3000000
node_network_receive_bytes_total{device="eth0"} 20000
node_network_transmit_bytes_total{device="eth0"} 10000
node_load1 0.45
`
	ms1, err := ParseText(strings.NewReader(sample1))
	if err != nil {
		t.Fatalf("parse sample1: %v", err)
	}
	if ms1.Type["node_cpu_seconds_total"] != "counter" {
		t.Fatalf("expected counter type metadata, got %q", ms1.Type["node_cpu_seconds_total"])
	}
	if got := DetectPromKind(ms1, ""); got != "node" {
		t.Fatalf("expected detected kind 'node', got %q", got)
	}

	host := store.Host{
		ID:   "h-linux-prom",
		Name: "prod-app-01",
		Config: store.HostConfig{
			SourceType: "prometheus",
			ScrapeURL:  "http://198.51.100.10:9100/metrics",
			PromKind:   "node",
		},
	}
	tracker := NewStateTracker()
	t1 := time.Unix(1700010000, 0)
	res1 := tracker.ConvertAt(host, ms1, t1, 12)
	if res1.HasRateDelta || res1.HostPoint != nil {
		t.Fatalf("expected first node_exporter scrape to establish baseline without emitting rate spike")
	}
	if res1.Meta.Hostname != "prod-app-01" || res1.Meta.Platform != "Ubuntu 24.04.1 LTS" || res1.Meta.Arch != "x86_64" || res1.Meta.OS != "linux" {
		t.Fatalf("unexpected meta: %+v", res1.Meta)
	}
	if res1.Meta.DiskTotalBytes != 107374182400 {
		t.Fatalf("expected ext4 / disk total 107374182400 (ignoring overlay), got %d", res1.Meta.DiskTotalBytes)
	}

	ms2, err := ParseText(strings.NewReader(sample2))
	if err != nil {
		t.Fatalf("parse sample2: %v", err)
	}
	res2 := tracker.ConvertAt(host, ms2, t1.Add(10*time.Second), 10)
	if !res2.HasRateDelta || res2.HostPoint == nil {
		t.Fatalf("expected second scrape to emit HostPoint")
	}
	if res2.RouterPoint != nil {
		t.Fatalf("node profile must not emit RouterPoint")
	}
	// Disk read: (1500000 - 1000000)/10 = 50000 B/s (sda1 & loop0 excluded)
	if math.Abs(res2.HostPoint.DiskReadBPS-50000) > 1 {
		t.Fatalf("expected DiskReadBPS=50000, got %v", res2.HostPoint.DiskReadBPS)
	}
	// Disk write: (3000000 - 2000000)/10 = 100000 B/s
	if math.Abs(res2.HostPoint.DiskWriteBPS-100000) > 1 {
		t.Fatalf("expected DiskWriteBPS=100000, got %v", res2.HostPoint.DiskWriteBPS)
	}
	if math.Abs(res2.HostPoint.DiskPct-50.0) > 0.2 {
		t.Fatalf("expected DiskPct=50.0, got %v", res2.HostPoint.DiskPct)
	}
	if math.Abs(res2.HostPoint.CPUPct-50.0) > 0.2 {
		t.Fatalf("expected CPUPct=50.0, got %v", res2.HostPoint.CPUPct)
	}
}

func TestAppExporterProcessAndCustomMetrics(t *testing.T) {
	app1 := `
# HELP http_requests_total Total HTTP requests handled
# TYPE http_requests_total counter
http_requests_total{method="GET",code="200"} 1000
http_requests_total{method="POST",code="200"} 200
# HELP active_jobs Current active background jobs
# TYPE active_jobs gauge
active_jobs 7
process_resident_memory_bytes 134217728
process_cpu_seconds_total 10.0
process_open_fds 42
go_goroutines 64
process_start_time_seconds 1700000000
`
	app2 := `
http_requests_total{method="GET",code="200"} 1250
http_requests_total{method="POST",code="200"} 250
active_jobs 12
process_resident_memory_bytes 140000000
process_cpu_seconds_total 12.5
process_open_fds 45
go_goroutines 70
process_start_time_seconds 1700000000
`
	// Counter reset (app restarted)
	app3 := `
http_requests_total{method="GET",code="200"} 50
http_requests_total{method="POST",code="200"} 10
active_jobs 3
process_resident_memory_bytes 90000000
process_cpu_seconds_total 1.0
process_open_fds 20
go_goroutines 30
process_start_time_seconds 1700010015
`
	host := store.Host{
		ID:   "h-app-1",
		Name: "api-service",
		Config: store.HostConfig{
			SourceType: "prometheus",
			ScrapeURL:  "http://198.51.100.20:8080/metrics",
			PromKind:   "app",
			CustomMetrics: []store.PromCustomMetricSpec{
				{Key: "req_get", Metric: "http_requests_total", LabelMatch: map[string]string{"method": "GET"}, DisplayName: "GET QPS", Unit: "req/s", Kind: "counter"},
				{Key: "active_jobs", Metric: "active_jobs", DisplayName: "Active Jobs", Unit: "jobs", Kind: "gauge"},
			},
		},
	}

	ms1, _ := ParseText(strings.NewReader(app1))
	if got := DetectPromKind(ms1, ""); got != "app" {
		t.Fatalf("expected detected kind 'app', got %q", got)
	}
	tracker := NewStateTracker()
	t1 := time.Unix(1700010000, 0)
	res1 := tracker.ConvertAt(host, ms1, t1, 8)
	// Gauge custom metric is emitted immediately on first scrape; counter custom metric waits for baseline.
	if v, ok := res1.CustomValues["active_jobs"]; !ok || v != 7 {
		t.Fatalf("expected active_jobs=7 on first scrape, got %+v", res1.CustomValues)
	}
	if _, exists := res1.CustomValues["req_get"]; exists {
		t.Fatalf("counter custom metric should not emit spike on first scrape")
	}

	ms2, _ := ParseText(strings.NewReader(app2))
	res2 := tracker.ConvertAt(host, ms2, t1.Add(10*time.Second), 9)
	if res2.HostPoint == nil {
		t.Fatalf("expected HostPoint on second scrape")
	}
	// GET requests: (1250-1000)/10 = 25 req/s
	if math.Abs(res2.CustomValues["req_get"]-25.0) > 0.01 {
		t.Fatalf("expected req_get=25, got %v", res2.CustomValues["req_get"])
	}
	if res2.CustomValues["active_jobs"] != 12 {
		t.Fatalf("expected active_jobs=12, got %v", res2.CustomValues["active_jobs"])
	}
	// Process CPU: (12.5-10.0)/10 * 100 = 25%
	if math.Abs(res2.HostPoint.CPUPct-25.0) > 0.2 {
		t.Fatalf("expected process CPU 25%%, got %v", res2.HostPoint.CPUPct)
	}
	if res2.HostPoint.MemUsedBytes != 140000000 || res2.HostPoint.ProcsTotal != 45 || res2.HostPoint.ProcsRunning != 70 {
		t.Fatalf("unexpected app process fields: %+v", res2.HostPoint)
	}

	// Counter reset must produce 0 rather than negative rate
	ms3, _ := ParseText(strings.NewReader(app3))
	res3 := tracker.ConvertAt(host, ms3, t1.Add(20*time.Second), 7)
	if res3.CustomValues["req_get"] != 0 {
		t.Fatalf("expected counter reset rate to clamp to 0, got %v", res3.CustomValues["req_get"])
	}
}

func TestTestScrapeAuthAndDiscovery(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/bearer":
			if r.Header.Get("Authorization") != "Bearer tok-xyz-123" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`
# HELP my_queue_depth Queue depth
# TYPE my_queue_depth gauge
my_queue_depth{queue="main"} 14
# HELP my_latency_seconds_bucket Latency histogram
# TYPE my_latency_seconds histogram
my_latency_seconds_bucket{le="0.1"} 5
my_latency_seconds_count 10
my_jobs_processed_total 321
`))
		case "/basic":
			want := "Basic " + base64.StdEncoding.EncodeToString([]byte("ops:s3cr3t"))
			if r.Header.Get("Authorization") != want {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`
node_cpu_seconds_total{cpu="0",mode="idle"} 100
node_memory_MemTotal_bytes 1024
node_uname_info{nodename="edge-box",machine="arm64",release="6.6.1"} 1
`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	sc := NewScheduler(st, Options{})

	// 1. Missing bearer token fails with 401
	failRes := sc.TestScrape(context.Background(), TestScrapeRequest{
		ScrapeURL: srv.URL + "/bearer",
	})
	if failRes.OK || failRes.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 failure, got %+v", failRes)
	}

	// 2. Valid bearer token discovers app metrics and filters _bucket
	okRes := sc.TestScrape(context.Background(), TestScrapeRequest{
		ScrapeURL:     srv.URL + "/bearer",
		PromAuthType:  "bearer",
		PromAuthToken: "tok-xyz-123",
	})
	if !okRes.OK || okRes.DetectedPromKind != "app" {
		t.Fatalf("expected OK app detection, got %+v", okRes)
	}
	foundQueue := false
	foundJobs := false
	for _, m := range okRes.Metrics {
		if strings.HasSuffix(m.Name, "_bucket") {
			t.Fatalf("_bucket metric should be filtered from discovery list: %+v", m)
		}
		if m.Name == "my_queue_depth" && m.SuggestedKind == "gauge" && m.Help == "Queue depth" {
			foundQueue = true
		}
		if m.Name == "my_jobs_processed_total" && m.SuggestedKind == "counter" {
			foundJobs = true
		}
	}
	if !foundQueue || !foundJobs {
		t.Fatalf("missing expected discovered metrics: %+v", okRes.Metrics)
	}

	// 3. Valid Basic auth detects node profile + hostname
	basicRes := sc.TestScrape(context.Background(), TestScrapeRequest{
		ScrapeURL:    srv.URL + "/basic",
		PromAuthType: "basic",
		PromAuthUser: "ops",
		PromAuthPass: "s3cr3t",
	})
	if !basicRes.OK || basicRes.DetectedPromKind != "node" || basicRes.Hostname != "edge-box" {
		t.Fatalf("expected OK node detection with hostname edge-box, got %+v", basicRes)
	}
}

func TestLegacyRouterPromKindBackwardCompat(t *testing.T) {
	legacyCfg := store.HostConfig{
		SourceType: "prometheus",
		ScrapeURL:  "http://192.0.2.1:9100/metrics",
		RouterRole: "gateway",
		// PromKind intentionally empty (pre-v1.2 stored record)
	}
	if got := legacyCfg.EffectivePromKind(nil); got != "router" {
		t.Fatalf("legacy empty prom_kind must remain router, got %q", got)
	}
	nodeCfg := store.HostConfig{
		SourceType: "prometheus",
		ScrapeURL:  "http://198.51.100.5:9100/metrics",
		PromKind:   "node",
	}
	if got := nodeCfg.EffectivePromKind(nil); got != "node" {
		t.Fatalf("expected node, got %q", got)
	}
}

func TestConntrackHostsRankingAndPeakRecords(t *testing.T) {
	raw1 := `
campus_ua3f_up 1
campus_ttl_hl_128_ok 1
campus_wan6_keepalive_ok 1
campus_auth_ok 1
campus_conntrack_lan_total 520
campus_conntrack_host_entries{mac="02:00:00:00:00:01",ip="192.0.2.219",name="device-a"} 300
campus_conntrack_host_unreplied{mac="02:00:00:00:00:01",ip="192.0.2.219",name="device-a"} 42
campus_conntrack_host_entries{mac="02:00:00:00:00:02",ip="192.0.2.213",name="device-b"} 220
campus_conntrack_host_unreplied{mac="02:00:00:00:00:02",ip="192.0.2.213",name="device-b"} 5
`
	raw2 := `
campus_ua3f_up 1
campus_conntrack_lan_total 310
campus_conntrack_host_entries{mac="02:00:00:00:00:01",ip="192.0.2.219",name="device-a"} 110
campus_conntrack_host_unreplied{mac="02:00:00:00:00:01",ip="192.0.2.219",name="device-a"} 2
campus_conntrack_host_entries{mac="02:00:00:00:00:02",ip="192.0.2.213",name="device-b"} 250
campus_conntrack_host_unreplied{mac="02:00:00:00:00:02",ip="192.0.2.213",name="device-b"} 7
`
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	host, err := st.CreateHost(context.Background(), store.Host{
		ID:        "rtr-test",
		Name:      "NX30",
		TokenHash: "tokhash-ct",
		Config:    store.HostConfig{SourceType: "prometheus", ScrapeURL: "http://192.0.2.1:9100/metrics", RouterRole: "gateway"},
	})
	if err != nil {
		t.Fatalf("create host: %v", err)
	}

	tracker := NewStateTracker()
	ms1, _ := ParseText(strings.NewReader(raw1))
	res1 := tracker.ConvertAt(host, ms1, time.Unix(1798550000, 0), 10)
	if res1.Snapshot.Payload.ConntrackLANTotal != 520 || len(res1.Snapshot.Payload.ConntrackHosts) != 2 {
		t.Fatalf("unexpected conntrack hosts: total=%d hosts=%+v", res1.Snapshot.Payload.ConntrackLANTotal, res1.Snapshot.Payload.ConntrackHosts)
	}
	if sum := res1.Snapshot.ToSummary(); sum.ConntrackTop == nil || sum.ConntrackTop.Name != "device-a" || sum.ConntrackTop.Entries != 300 {
		t.Fatalf("unexpected ConntrackTop: %+v", sum.ConntrackTop)
	}
	if err := st.UpsertRouterSnapshot(context.Background(), res1.Snapshot, nil); err != nil {
		t.Fatalf("upsert snap1: %v", err)
	}

	ms2, _ := ParseText(strings.NewReader(raw2))
	res2 := tracker.ConvertAt(host, ms2, time.Unix(1798550030, 0), 10)
	if err := st.UpsertRouterSnapshot(context.Background(), res2.Snapshot, nil); err != nil {
		t.Fatalf("upsert snap2: %v", err)
	}

	recs, err := st.ListRouterConntrackRecords(context.Background(), host.ID)
	if err != nil || len(recs) != 2 {
		t.Fatalf("expected 2 peak records, got err=%v recs=%+v", err, recs)
	}
	// device-a peak stays 300 (never overwritten by lower 110); device-b peak updates from 220 -> 250
	if recs[0].Name != "device-a" || recs[0].PeakEntries != 300 || recs[0].UnrepliedAtPeak != 42 {
		t.Fatalf("unexpected top peak record: %+v", recs[0])
	}
	if recs[1].Name != "device-b" || recs[1].PeakEntries != 250 || recs[1].UnrepliedAtPeak != 7 {
		t.Fatalf("unexpected second peak record: %+v", recs[1])
	}
}
