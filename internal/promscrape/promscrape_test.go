package promscrape

import (
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/pulsegrid/pulsegrid/internal/store"
)

func TestParseTextEdgeCases(t *testing.T) {
	input := `
# HELP sample_metric help line
# TYPE sample_metric gauge
node_memory_MemTotal_bytes 239284224
node_cpu_seconds_total{cpu="cpu0",mode="softirq",} 3160.56
campus_device_rx_bytes_total{mac="aa:bb:cc:dd:ee:ff",name="foo\"bar\\baz",ip="192.168.1.10"} 1.5e+06
node_scrape_collector_duration_seconds{collector="time"} 1.2e-05 1700000000
bad_nan_metric NaN
bad_inf_metric +Inf
bad_line_no_value
123_invalid_name 42
unclosed_label{a="x" 10
`
	ms, err := ParseText(strings.NewReader(input))
	if err != nil {
		t.Fatalf("ParseText error: %v", err)
	}
	if ms.Total != 4 {
		t.Fatalf("expected 4 valid samples, got %d", ms.Total)
	}
	v, ok := ms.First("node_memory_MemTotal_bytes")
	if !ok || v != 239284224 {
		t.Fatalf("unexpected MemTotal: ok=%v v=%v", ok, v)
	}
	devs := ms.Samples("campus_device_rx_bytes_total")
	if len(devs) != 1 || devs[0].Labels["name"] != `foo"bar\baz` || devs[0].Value != 1500000 {
		t.Fatalf("unexpected escaped label sample: %+v", devs)
	}
}

func TestValidateScrapeURL(t *testing.T) {
	valid := []string{
		"http://192.168.1.1:9100/metrics",
		"https://router.local:9100/metrics",
	}
	for _, raw := range valid {
		if _, err := ValidateScrapeURL(raw); err != nil {
			t.Fatalf("expected %q to be valid, got %v", raw, err)
		}
	}
	invalid := []string{
		"",
		"ftp://192.168.1.1/metrics",
		"http:///metrics",
		"192.168.1.1:9100/metrics",
	}
	for _, raw := range invalid {
		if _, err := ValidateScrapeURL(raw); err == nil {
			t.Fatalf("expected %q to fail validation", raw)
		}
	}
}

const sampleNX30T1 = `
node_uname_info{nodename="OpenWrt-Node",release="6.6.122",machine="aarch64"} 1
node_boot_time_seconds 1797146999
node_time_seconds 1797574000
node_cpu_seconds_total{cpu="cpu0",mode="user"} 100
node_cpu_seconds_total{cpu="cpu0",mode="nice"} 0
node_cpu_seconds_total{cpu="cpu0",mode="system"} 50
node_cpu_seconds_total{cpu="cpu0",mode="idle"} 800
node_cpu_seconds_total{cpu="cpu0",mode="iowait"} 0
node_cpu_seconds_total{cpu="cpu0",mode="irq"} 10
node_cpu_seconds_total{cpu="cpu0",mode="softirq"} 40
node_cpu_seconds_total{cpu="cpu1",mode="user"} 100
node_cpu_seconds_total{cpu="cpu1",mode="nice"} 0
node_cpu_seconds_total{cpu="cpu1",mode="system"} 50
node_cpu_seconds_total{cpu="cpu1",mode="idle"} 820
node_cpu_seconds_total{cpu="cpu1",mode="iowait"} 0
node_cpu_seconds_total{cpu="cpu1",mode="irq"} 10
node_cpu_seconds_total{cpu="cpu1",mode="softirq"} 20
node_memory_MemTotal_bytes 239284224
node_memory_MemAvailable_bytes 79761408
node_memory_MemFree_bytes 40000000
node_load1 0.25
node_load5 0.15
node_load15 0.10
node_nf_conntrack_entries 1900
node_nf_conntrack_entries_limit 65536
node_network_receive_bytes_total{device="eth1"} 1000000
node_network_transmit_bytes_total{device="eth1"} 500000
router_temperature_celsius{zone="0"} 48.5
campus_ua3f_up 1
campus_ua3f_tc_ebpf_up 1
campus_ttl_hl_128_ok 1
campus_wan6_keepalive_ok 1
campus_wan6_fail_count 0
campus_auth_ok 1
campus_devices_tracked_count 1
campus_device_rx_bytes_total{mac="aa:bb:cc:dd:ee:ff",name="workstation-01",ip="192.0.2.150"} 200000
campus_device_tx_bytes_total{mac="aa:bb:cc:dd:ee:ff",name="workstation-01",ip="192.0.2.150"} 100000
`

// 30s later: cpu0 +30s total (idle +15, softirq +9 => usage=50%, softirq=30%), cpu1 +30s total (idle +24, softirq +3 => usage=20%, softirq=10%)
// eth1 rx +300000 bytes => 10000 B/s, tx +150000 bytes => 5000 B/s
const sampleNX30T2 = `
node_uname_info{nodename="OpenWrt-Node",release="6.6.122",machine="aarch64"} 1
node_boot_time_seconds 1797146999
node_time_seconds 1797574030
node_cpu_seconds_total{cpu="cpu0",mode="user"} 103
node_cpu_seconds_total{cpu="cpu0",mode="nice"} 0
node_cpu_seconds_total{cpu="cpu0",mode="system"} 53
node_cpu_seconds_total{cpu="cpu0",mode="idle"} 815
node_cpu_seconds_total{cpu="cpu0",mode="iowait"} 0
node_cpu_seconds_total{cpu="cpu0",mode="irq"} 10
node_cpu_seconds_total{cpu="cpu0",mode="softirq"} 49
node_cpu_seconds_total{cpu="cpu1",mode="user"} 102
node_cpu_seconds_total{cpu="cpu1",mode="nice"} 0
node_cpu_seconds_total{cpu="cpu1",mode="system"} 51
node_cpu_seconds_total{cpu="cpu1",mode="idle"} 844
node_cpu_seconds_total{cpu="cpu1",mode="iowait"} 0
node_cpu_seconds_total{cpu="cpu1",mode="irq"} 10
node_cpu_seconds_total{cpu="cpu1",mode="softirq"} 23
node_memory_MemTotal_bytes 239284224
node_memory_MemAvailable_bytes 79761408
node_load1 0.30
node_load5 0.18
node_load15 0.11
node_nf_conntrack_entries 2150
node_nf_conntrack_entries_limit 65536
node_network_receive_bytes_total{device="eth1"} 1300000
node_network_transmit_bytes_total{device="eth1"} 650000
router_temperature_celsius{zone="0"} 49.0
campus_ua3f_up 1
campus_ua3f_tc_ebpf_up 1
campus_ttl_hl_128_ok 1
campus_wan6_keepalive_ok 1
campus_wan6_fail_count 0
campus_auth_ok 1
campus_devices_tracked_count 1
campus_device_rx_bytes_total{mac="aa:bb:cc:dd:ee:ff",name="workstation-01",ip="192.0.2.150"} 260000
campus_device_tx_bytes_total{mac="aa:bb:cc:dd:ee:ff",name="workstation-01",ip="192.0.2.150"} 130000
`

// After router reboot (new boot time & lower counters)
const sampleNX30Rebooted = `
node_boot_time_seconds 1797574050
node_time_seconds 1797574060
node_cpu_seconds_total{cpu="cpu0",mode="user"} 2
node_cpu_seconds_total{cpu="cpu0",mode="idle"} 8
node_cpu_seconds_total{cpu="cpu0",mode="softirq"} 1
node_memory_MemTotal_bytes 239284224
node_memory_MemAvailable_bytes 120000000
node_nf_conntrack_entries 120
node_nf_conntrack_entries_limit 65536
node_network_receive_bytes_total{device="eth1"} 5000
node_network_transmit_bytes_total{device="eth1"} 2000
campus_ua3f_up 1
campus_ttl_hl_128_ok 1
campus_wan6_keepalive_ok 1
campus_auth_ok 1
`

// Single counter reset without reboot (eth1 wrapped/reset to smaller value)
const sampleNX30CounterReset = `
node_boot_time_seconds 1797574050
node_time_seconds 1797574090
node_cpu_seconds_total{cpu="cpu0",mode="user"} 5
node_cpu_seconds_total{cpu="cpu0",mode="idle"} 35
node_cpu_seconds_total{cpu="cpu0",mode="softirq"} 1
node_memory_MemTotal_bytes 239284224
node_memory_MemAvailable_bytes 120000000
node_nf_conntrack_entries 180
node_nf_conntrack_entries_limit 65536
node_network_receive_bytes_total{device="eth1"} 100
node_network_transmit_bytes_total{device="eth1"} 50
campus_ua3f_up 1
campus_ttl_hl_128_ok 1
campus_wan6_keepalive_ok 1
campus_auth_ok 1
`

const sample360T7 = `
node_boot_time_seconds 1797541214
node_uptime_seconds 33000
node_cpu_seconds_total{cpu="cpu0",mode="user"} 20
node_cpu_seconds_total{cpu="cpu0",mode="idle"} 900
node_cpu_seconds_total{cpu="cpu0",mode="softirq"} 10
node_memory_MemTotal_bytes 239022080
node_memory_MemAvailable_bytes 101531648
node_network_receive_bytes_total{device="phy1-ap0"} 1100000000
node_network_transmit_bytes_total{device="phy1-ap0"} 16500000000
wifi_radio_up{device="phy1-ap0",htmode="HE80",hwmode="ax",ssid="OpenWrt_5G"} 1
wifi_radio_channel{device="phy1-ap0",ssid="OpenWrt_5G"} 44
wifi_radio_frequency_mhz{device="phy1-ap0",ssid="OpenWrt_5G"} 5220
wifi_radio_clients_count{device="phy1-ap0",ssid="OpenWrt_5G"} 1
wifi_station_signal_dbm{device="phy1-ap0",mac="aa:bb:cc:dd:ee:ff"} -41
wifi_station_tx_bitrate_bps{device="phy1-ap0",mac="aa:bb:cc:dd:ee:ff"} 1200900000
wifi_station_rx_bitrate_bps{device="phy1-ap0",mac="aa:bb:cc:dd:ee:ff"} 1200900000
`

func TestStateTrackerFirstScrapeDeltaRebootAndWrap(t *testing.T) {
	tr := NewStateTracker()
	host := store.Host{
		ID:   "h-nx30",
		Name: "Router A",
		Config: store.HostConfig{
			SourceType: "prometheus",
			ScrapeURL:  "http://192.168.1.1:9100/metrics",
		},
	}

	// 1. First scrape: baseline established, no rate spike written
	ms1, _ := ParseText(strings.NewReader(sampleNX30T1))
	r1 := tr.Convert(host, ms1, 1797574000, 120)
	if r1.HasRateDelta {
		t.Fatalf("expected HasRateDelta=false on first scrape")
	}
	if r1.HostPoint != nil {
		t.Fatalf("expected nil HostPoint on first scrape to prevent spike")
	}
	if r1.Snapshot.Role != "gateway" || !r1.Snapshot.HasCampusGuards || r1.Snapshot.UA3FUp != 1 {
		t.Fatalf("unexpected gateway snapshot: %+v", r1.Snapshot)
	}
	if r1.Meta.Hostname != "OpenWrt-Node" || r1.Meta.CPUCores != 2 || r1.Meta.Arch != "aarch64" {
		t.Fatalf("unexpected meta: %+v", r1.Meta)
	}

	// 2. Second scrape (+30s): accurate deltas, real available memory
	ms2, _ := ParseText(strings.NewReader(sampleNX30T2))
	r2 := tr.Convert(host, ms2, 1797574030, 115)
	if !r2.HasRateDelta || r2.HostPoint == nil || r2.RouterPoint == nil {
		t.Fatalf("expected valid delta on second scrape")
	}
	if math.Abs(r2.HostPoint.CPUPct-35.0) > 0.2 {
		t.Fatalf("expected aggregate CPU ~35.0%%, got %.1f%%", r2.HostPoint.CPUPct)
	}
	if math.Abs(r2.Snapshot.CPU0SoftIRQPct-30.0) > 0.2 || math.Abs(r2.Snapshot.CPU1SoftIRQPct-10.0) > 0.2 {
		t.Fatalf("unexpected per-core softirq: cpu0=%.1f cpu1=%.1f", r2.Snapshot.CPU0SoftIRQPct, r2.Snapshot.CPU1SoftIRQPct)
	}
	// Real available memory: (239284224 - 79761408) / 239284224 = 66.7%
	if math.Abs(r2.HostPoint.MemPct-66.7) > 0.2 {
		t.Fatalf("expected real MemPct ~66.7%%, got %.1f%%", r2.HostPoint.MemPct)
	}
	if r2.HostPoint.NetRxBPS != 10000 || r2.HostPoint.NetTxBPS != 5000 {
		t.Fatalf("expected eth1 rx=10000 tx=5000, got rx=%.0f tx=%.0f", r2.HostPoint.NetRxBPS, r2.HostPoint.NetTxBPS)
	}
	if len(r2.Snapshot.Payload.Devices) != 1 || r2.Snapshot.Payload.Devices[0].RxBPS != 2000 || r2.Snapshot.Payload.Devices[0].TxBPS != 1000 {
		t.Fatalf("unexpected device rate: %+v", r2.Snapshot.Payload.Devices)
	}

	// 3. Router reboot: boot_time changed -> Rebooted=true, HasRateDelta=false, ZERO spike
	ms3, _ := ParseText(strings.NewReader(sampleNX30Rebooted))
	r3 := tr.Convert(host, ms3, 1797574060, 90)
	if !r3.Rebooted || r3.HasRateDelta || r3.HostPoint != nil {
		t.Fatalf("expected reboot reset with no spike, got rebooted=%v hasDelta=%v", r3.Rebooted, r3.HasRateDelta)
	}

	// 4. Counter wrap/reset on eth1 without reboot -> safe 0 B/s instead of negative/huge spike
	ms4, _ := ParseText(strings.NewReader(sampleNX30CounterReset))
	r4 := tr.Convert(host, ms4, 1797574090, 90)
	if !r4.HasRateDelta || r4.HostPoint == nil {
		t.Fatalf("expected valid delta after reboot baseline")
	}
	if r4.HostPoint.NetRxBPS != 0 || r4.HostPoint.NetTxBPS != 0 {
		t.Fatalf("expected 0 B/s on counter wrap/reset, got rx=%.0f tx=%.0f", r4.HostPoint.NetRxBPS, r4.HostPoint.NetTxBPS)
	}

	// 5. AP scrape reuses gateway MAC->name map so Wi-Fi stations get friendly device names!
	apHost := store.Host{
		ID:   "h-360t7",
		Name: "AP B",
		Config: store.HostConfig{
			SourceType: "prometheus",
			ScrapeURL:  "http://192.168.1.2:9100/metrics",
		},
	}
	msAP, _ := ParseText(strings.NewReader(sample360T7))
	rAP := tr.Convert(apHost, msAP, 1797574090, 45)
	if rAP.Snapshot.Role != "ap" || rAP.Snapshot.WifiClientsCount != 1 {
		t.Fatalf("unexpected AP snapshot: %+v", rAP.Snapshot)
	}
	if len(rAP.Snapshot.Payload.WifiStations) != 1 || rAP.Snapshot.Payload.WifiStations[0].Name != "workstation-01" {
		t.Fatalf("expected cross-router MAC name enrichment, got: %+v", rAP.Snapshot.Payload.WifiStations)
	}
}

func TestSchedulerEndToEndScrapeAndStore(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	calls := 0
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Content-Type", "text/plain; version=0.0.4")
		if calls == 1 {
			_, _ = w.Write([]byte(sampleNX30T1))
		} else {
			_, _ = w.Write([]byte(sampleNX30T2))
		}
	}))
	defer ts.Close()

	h, err := st.CreateHost(ctx, store.Host{
		ID:        "h-router-1",
		Name:      "Router A",
		TokenHash: "tok-router-1",
		Config: store.HostConfig{
			IntervalSec: 30,
			SourceType:  "prometheus",
			ScrapeURL:   ts.URL + "/metrics",
		},
	})
	if err != nil {
		t.Fatalf("create host: %v", err)
	}

	sc := NewScheduler(st, Options{
		HTTPClient: ts.Client(),
	})

	// Scrape 1 (baseline)
	snap1, err := sc.ScrapeHostNow(ctx, h.ID)
	if err != nil {
		t.Fatalf("scrape 1 failed: %v", err)
	}
	if snap1.ConntrackEntries != 1900 {
		t.Fatalf("expected 1900 conntrack on scrape 1, got %d", snap1.ConntrackEntries)
	}

	// Wait > 1s so dtSec >= minDeltaSec (0.5s)
	time.Sleep(1100 * time.Millisecond)

	// Scrape 2 (produces rate delta & writes host_metrics_raw + router_metrics_raw)
	snap2, err := sc.ScrapeHostNow(ctx, h.ID)
	if err != nil {
		t.Fatalf("scrape 2 failed: %v", err)
	}
	if snap2.ConntrackEntries != 2150 {
		t.Fatalf("expected 2150 conntrack on scrape 2, got %d", snap2.ConntrackEntries)
	}

	ov, err := st.GetHostOverview(ctx, h.ID, time.Now(), 90*time.Second)
	if err != nil {
		t.Fatalf("get host overview: %v", err)
	}
	if ov.Status != "online" || ov.Latest == nil || ov.Router == nil {
		t.Fatalf("expected online host with latest & router summary: %+v", ov)
	}
	if ov.Health != "healthy" {
		t.Fatalf("expected healthy router, got %q", ov.Health)
	}

	rPts, err := st.QueryRouterSeries(ctx, h.ID, 0, time.Now().Unix()+60)
	if err != nil || len(rPts) != 1 {
		t.Fatalf("expected 1 router series point, got len=%d err=%v", len(rPts), err)
	}
}

func TestConvertAtSubsecondRapidScrapeAndCollectorFailure(t *testing.T) {
	tr := NewStateTracker()
	host := store.Host{
		ID:   "h-nx30-sub",
		Name: "Router A",
		Config: store.HostConfig{
			SourceType: "prometheus",
			ScrapeURL:  "http://192.168.1.1:9100/metrics",
			RouterRole: "gateway",
		},
	}

	// 1. Sub-second 2.5s warmup accuracy: eth1 rx +300000 in 2.5s => 120000 B/s (NOT 150000 or 100000 from int truncation)
	t0 := time.Unix(1797574000, 100_000_000) // .1s
	t1 := t0.Add(2500 * time.Millisecond)    // 1797574002.6s (int diff would be 2s -> 25% error!)
	ms1, _ := ParseText(strings.NewReader(sampleNX30T1))
	ms2, _ := ParseText(strings.NewReader(sampleNX30T2))

	r0 := tr.ConvertAt(host, ms1, t0, 100)
	if r0.HasRateDelta {
		t.Fatalf("expected no delta on first scrape")
	}
	r1 := tr.ConvertAt(host, ms2, t1, 100)
	if !r1.HasRateDelta || r1.HostPoint == nil {
		t.Fatalf("expected valid delta at +2.5s")
	}
	if math.Abs(r1.HostPoint.NetRxBPS-120000) > 1.0 {
		t.Fatalf("expected exact sub-second NetRxBPS=120000, got %.1f", r1.HostPoint.NetRxBPS)
	}

	// 2. Rapid back-to-back scrape (+0.2s < 0.5s): must NOT zero SoftIRQ% or clobber baseline
	tRapid := t1.Add(200 * time.Millisecond)
	rRapid := tr.ConvertAt(host, ms2, tRapid, 80)
	if rRapid.HasRateDelta || rRapid.HostPoint != nil {
		t.Fatalf("expected rapid <0.5s scrape to skip raw point")
	}
	if math.Abs(rRapid.Snapshot.CPU0SoftIRQPct-30.0) > 0.2 {
		t.Fatalf("expected rapid scrape to preserve prior CPU0SoftIRQPct ~30.0%%, got %.1f%%", rRapid.Snapshot.CPU0SoftIRQPct)
	}
	if len(rRapid.Snapshot.Payload.Devices) != 1 || math.Abs(rRapid.Snapshot.Payload.Devices[0].RxBPS-24000) > 1.0 {
		t.Fatalf("expected rapid scrape to preserve prior device RxBPS ~24000, got %+v", rRapid.Snapshot.Payload.Devices)
	}

	// 3. campus_router collector failure must NOT silently clear HasCampusGuards!
	failedCollectorPayload := `
node_boot_time_seconds 1797146999
node_time_seconds 1797574060
node_cpu_seconds_total{cpu="cpu0",mode="idle"} 850
node_memory_MemTotal_bytes 239284224
node_memory_MemAvailable_bytes 80000000
node_scrape_collector_success{collector="campus_router"} 0
`
	msFail, _ := ParseText(strings.NewReader(failedCollectorPayload))
	rFail := tr.ConvertAt(host, msFail, t1.Add(30*time.Second), 90)
	if !rFail.Snapshot.HasCampusGuards || rFail.Snapshot.UA3FUp != 0 || rFail.Snapshot.ScrapeError == "" {
		t.Fatalf("expected failed campus_router collector to trigger degraded guard + error, got: %+v", rFail.Snapshot)
	}

	// 4. SeedMACNames preloads friendly device names for AP scrapes before first gateway scrape
	trRestart := NewStateTracker()
	trRestart.SeedMACNames(map[string]store.RouterSnapshot{
		host.ID: r1.Snapshot,
	})
	apHost := store.Host{
		ID:   "h-ap-restart",
		Name: "AP B",
		Config: store.HostConfig{
			SourceType: "prometheus",
			ScrapeURL:  "http://192.168.1.2:9100/metrics",
		},
	}
	msAP, _ := ParseText(strings.NewReader(sample360T7))
	rAP := trRestart.ConvertAt(apHost, msAP, t1.Add(35*time.Second), 40)
	if len(rAP.Snapshot.Payload.WifiStations) != 1 || rAP.Snapshot.Payload.WifiStations[0].Name != "workstation-01" {
		t.Fatalf("expected SeedMACNames to enrich AP station before gateway scrape, got: %+v", rAP.Snapshot.Payload.WifiStations)
	}
}

func TestUpdateRouterScrapeErrorOnFirstFailure(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	h, err := st.CreateHost(ctx, store.Host{
		ID:        "h-fail-first",
		Name:      "Unreachable Router",
		TokenHash: "tok-fail-first",
		Config: store.HostConfig{
			IntervalSec: 30,
			SourceType:  "prometheus",
			ScrapeURL:   "http://127.0.0.1:1/metrics",
		},
	})
	if err != nil {
		t.Fatalf("create host: %v", err)
	}

	sc := NewScheduler(st, Options{})
	if _, err := sc.ScrapeHostNow(ctx, h.ID); err == nil {
		t.Fatalf("expected first scrape to fail")
	}

	snap, err := st.GetRouterSnapshot(ctx, h.ID)
	if err != nil {
		t.Fatalf("expected error snapshot row to be persisted on first scrape failure, got err=%v", err)
	}
	if snap.ScrapeError == "" {
		t.Fatalf("expected non-empty scrape_error on first scrape failure")
	}
}

func TestAPDownstreamTrafficDirectionCalibration(t *testing.T) {
	apT1 := `
node_boot_time_seconds 1797541214
node_uptime_seconds 33000
node_cpu_seconds_total{cpu="cpu0",mode="idle"} 900
node_memory_MemTotal_bytes 239022080
node_memory_MemAvailable_bytes 101531648
node_network_receive_bytes_total{device="phy1-ap0"} 1000000
node_network_transmit_bytes_total{device="phy1-ap0"} 20000000
node_network_receive_bytes_total{device="lan3"} 20000000
node_network_transmit_bytes_total{device="lan3"} 1000000
wifi_radio_up{device="phy1-ap0",htmode="HE80",hwmode="ax",ssid="OpenWrt_5G"} 1
`
	// +10s: clients download 500 KB/s (phy1-ap0 TX +5,000,000; lan3 RX +5,000,000)
	//       clients upload    30 KB/s (phy1-ap0 RX +300,000;   lan3 TX +300,000)
	apT2 := `
node_boot_time_seconds 1797541214
node_uptime_seconds 33010
node_cpu_seconds_total{cpu="cpu0",mode="idle"} 910
node_memory_MemTotal_bytes 239022080
node_memory_MemAvailable_bytes 101531648
node_network_receive_bytes_total{device="phy1-ap0"} 1300000
node_network_transmit_bytes_total{device="phy1-ap0"} 25000000
node_network_receive_bytes_total{device="lan3"} 25000000
node_network_transmit_bytes_total{device="lan3"} 1300000
wifi_radio_up{device="phy1-ap0",htmode="HE80",hwmode="ax",ssid="OpenWrt_5G"} 1
`
	ms1, _ := ParseText(strings.NewReader(apT1))
	ms2, _ := ParseText(strings.NewReader(apT2))

	// Case 1: AP monitoring phy1-ap0 -> TX becomes NetRxBPS (downlink ↓), RX becomes NetTxBPS (uplink ↑)
	trRadio := NewStateTracker()
	apRadio := store.Host{
		ID: "ap-radio",
		Config: store.HostConfig{
			SourceType:   "prometheus",
			RouterRole:   "ap",
			WanInterface: "phy1-ap0",
		},
	}
	trRadio.Convert(apRadio, ms1, 1797574000, 40)
	resRadio := trRadio.Convert(apRadio, ms2, 1797574010, 40)
	if resRadio.HostPoint == nil {
		t.Fatalf("expected HostPoint on AP radio second scrape")
	}
	if resRadio.HostPoint.NetRxBPS != 500000 || resRadio.HostPoint.NetTxBPS != 30000 {
		t.Fatalf("expected calibrated AP radio downlink=500000 uplink=30000, got rx=%.0f tx=%.0f",
			resRadio.HostPoint.NetRxBPS, resRadio.HostPoint.NetTxBPS)
	}

	// Case 2: AP monitoring wired uplink lan3 -> NOT inverted, already matches downlink/uplink
	trUplink := NewStateTracker()
	apUplink := store.Host{
		ID: "ap-uplink",
		Config: store.HostConfig{
			SourceType:   "prometheus",
			RouterRole:   "ap",
			WanInterface: "lan3",
		},
	}
	trUplink.Convert(apUplink, ms1, 1797574000, 40)
	resUplink := trUplink.Convert(apUplink, ms2, 1797574010, 40)
	if resUplink.HostPoint == nil {
		t.Fatalf("expected HostPoint on AP uplink second scrape")
	}
	if resUplink.HostPoint.NetRxBPS != 500000 || resUplink.HostPoint.NetTxBPS != 30000 {
		t.Fatalf("expected AP wired uplink downlink=500000 uplink=30000, got rx=%.0f tx=%.0f",
			resUplink.HostPoint.NetRxBPS, resUplink.HostPoint.NetTxBPS)
	}
}
