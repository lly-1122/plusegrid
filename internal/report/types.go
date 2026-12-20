package report

import (
	"fmt"
	"math"
	"strings"
)

// Request configures which time window, assets, language, and format to generate.
type Request struct {
	Preset    string   // 30d | 7d | last_month | custom
	FromTS    int64    // unix seconds (used when Preset == "custom")
	ToTS      int64    // unix seconds (used when Preset == "custom")
	Scope     string   // all | hosts | network | custom
	HostIDs   []string // used when Scope == "custom"
	Lang      string   // zh-CN | en-US
	CSVMode   string   // summary | daily
	TZOffsetM int      // optional client timezone offset in minutes west/east; defaults to server local
}

// ReportData is the complete structured payload returned by /api/v1/reports/preview
// and consumed by the HTML, Markdown, and CSV renderers.
type ReportData struct {
	Version        string              `json:"version"`
	GeneratedAt    int64               `json:"generated_at"`
	Preset         string              `json:"preset"`
	FromTS         int64               `json:"from_ts"`
	ToTS           int64               `json:"to_ts"`
	WindowSec      int64               `json:"window_sec"`
	Scope          string              `json:"scope"`
	Lang           string              `json:"lang"`
	Timezone       string              `json:"timezone"`
	Summary        ExecutiveSummary    `json:"summary"`
	Nodes          []NodeReport        `json:"nodes"`
	DailyTraffic   []DailyTrafficPoint `json:"daily_traffic"`
	DailyNodeRows  []DailyNodeTraffic  `json:"daily_node_rows,omitempty"`
	RouterAudits   []RouterAudit       `json:"router_audits"`
	Probes         []ProbeAudit        `json:"probes"`
	IncidentAudit  IncidentAudit       `json:"incident_audit"`
}

// ExecutiveSummary holds high-level KPIs for the top of the report.
type ExecutiveSummary struct {
	TotalNodes          int     `json:"total_nodes"`
	HostNodes           int     `json:"host_nodes"`
	NetworkNodes        int     `json:"network_nodes"`
	OnlineNodesNow      int     `json:"online_nodes_now"`
	OverallSLAPct       float64 `json:"overall_sla_pct"`
	AvgDataCoveragePct  float64 `json:"avg_data_coverage_pct"`
	TrafficBasis        string  `json:"traffic_basis"` // gateway | selected_sum
	TrafficBasisNodes   int     `json:"traffic_basis_nodes"`
	TotalRxBytes        uint64  `json:"total_rx_bytes"`
	TotalTxBytes        uint64  `json:"total_tx_bytes"`
	TotalTrafficBytes   uint64  `json:"total_traffic_bytes"`
	HostTrafficBytes    uint64  `json:"host_traffic_bytes"`
	NetworkTrafficBytes uint64  `json:"network_traffic_bytes"`
	IncidentsTotal      int     `json:"incidents_total"`
	IncidentsCritical   int     `json:"incidents_critical"`
	IncidentsWarning    int     `json:"incidents_warning"`
	AvgMTTRSec          int64   `json:"avg_mttr_sec"`
	HasPartialCoverage  bool    `json:"has_partial_coverage"`
}

// NodeReport holds per-host / per-network-device traffic, compute, and coverage metrics.
type NodeReport struct {
	HostID           string  `json:"host_id"`
	Name             string  `json:"name"`
	Hostname         string  `json:"hostname"`
	Platform         string  `json:"platform"`
	Arch             string  `json:"arch"`
	PrimaryIP        string  `json:"primary_ip"`
	IsNetwork        bool    `json:"is_network"`
	Role             string  `json:"role"` // server | gateway | ap | generic
	StatusNow        string  `json:"status_now"`
	CPUCores         int     `json:"cpu_cores"`
	MemTotalBytes    uint64  `json:"mem_total_bytes"`
	DiskTotalBytes   uint64  `json:"disk_total_bytes"`
	WanInterface     string  `json:"wan_interface,omitempty"`
	Samples          int     `json:"samples"`
	FirstSampleTS    int64   `json:"first_sample_ts"`
	LastSampleTS     int64   `json:"last_sample_ts"`
	CoveredSec       int64   `json:"covered_sec"`
	DataCoveragePct  float64 `json:"data_coverage_pct"`
	OnlineSLAPct     float64 `json:"online_sla_pct"`

	// Traffic & Bandwidth (integrated strictly over covered intervals; never extrapolated over offline gaps)
	RxBytes      uint64  `json:"rx_bytes"`
	TxBytes      uint64  `json:"tx_bytes"`
	TotalBytes   uint64  `json:"total_bytes"`
	RxSharePct   float64 `json:"rx_share_pct"`
	TxSharePct   float64 `json:"tx_share_pct"`
	AvgRxBPS     float64 `json:"avg_rx_bps"`
	AvgTxBPS     float64 `json:"avg_tx_bps"`
	AvgTotalBPS  float64 `json:"avg_total_bps"`
	P95RxBPS     float64 `json:"p95_rx_bps"`
	P95TxBPS     float64 `json:"p95_tx_bps"`
	P95TotalBPS  float64 `json:"p95_total_bps"`
	PeakTotalBPS float64 `json:"peak_total_bps"`
	PeakRxBPS    float64 `json:"peak_rx_bps"`
	PeakTxBPS    float64 `json:"peak_tx_bps"`
	PeakTotalTS  int64   `json:"peak_total_ts"`

	// Compute & Capacity
	CPUAvg           float64 `json:"cpu_avg"`
	CPUP95           float64 `json:"cpu_p95"`
	CPUMax           float64 `json:"cpu_max"`
	MemAvg           float64 `json:"mem_avg"`
	MemP95           float64 `json:"mem_p95"`
	MemMax           float64 `json:"mem_max"`
	MinMemAvailBytes uint64  `json:"min_mem_avail_bytes,omitempty"`
	DiskAvg          float64 `json:"disk_avg"`
	DiskMax          float64 `json:"disk_max"`
	DiskStartPct     float64 `json:"disk_start_pct"`
	DiskEndPct       float64 `json:"disk_end_pct"`
	DiskDeltaPct     float64 `json:"disk_delta_pct"`
	Load1Avg         float64 `json:"load1_avg"`
	Load1Max         float64 `json:"load1_max"`
}

// DailyTrafficPoint aggregates traffic for one calendar day across selected assets.
type DailyTrafficPoint struct {
	Date            string `json:"date"` // YYYY-MM-DD
	RxBytes         uint64 `json:"rx_bytes"`
	TxBytes         uint64 `json:"tx_bytes"`
	TotalBytes      uint64 `json:"total_bytes"`
	HostBytes       uint64 `json:"host_bytes"`
	NetworkBytes    uint64 `json:"network_bytes"`
	ActiveNodeCount int    `json:"active_node_count"`
}

// DailyNodeTraffic holds one (date, node) traffic cell for detailed CSV export.
type DailyNodeTraffic struct {
	Date       string `json:"date"`
	HostID     string `json:"host_id"`
	NodeName   string `json:"node_name"`
	Role       string `json:"role"`
	RxBytes    uint64 `json:"rx_bytes"`
	TxBytes    uint64 `json:"tx_bytes"`
	TotalBytes uint64 `json:"total_bytes"`
	CoveredSec int64  `json:"covered_sec"`
}

// RouterAudit holds specialized campus gateway & 5G AP health telemetry over the period.
type RouterAudit struct {
	HostID                 string  `json:"host_id"`
	Name                   string  `json:"name"`
	Role                   string  `json:"role"` // gateway | ap | generic
	Samples                int     `json:"samples"`
	MinMemAvailBytes       uint64  `json:"min_mem_avail_bytes"`
	TempAvgC               float64 `json:"temp_avg_c"`
	TempMaxC               float64 `json:"temp_max_c"`

	// Gateway fields
	HasCampusGuards        bool    `json:"has_campus_guards"`
	GuardCompliancePct     float64 `json:"guard_compliance_pct"`
	GuardComplianceSource  string  `json:"guard_compliance_source,omitempty"` // samples | snapshot_fallback
	CPU0SoftIRQAvg         float64 `json:"cpu0_softirq_avg"`
	CPU0SoftIRQMax         float64 `json:"cpu0_softirq_max"`
	CPU1SoftIRQAvg         float64 `json:"cpu1_softirq_avg"`
	CPU1SoftIRQMax         float64 `json:"cpu1_softirq_max"`
	ConntrackAvg           float64 `json:"conntrack_avg"`
	ConntrackP95           float64 `json:"conntrack_p95"`
	ConntrackMax           int     `json:"conntrack_max"`
	ConntrackLimit         int     `json:"conntrack_limit"`

	// AP fields
	HasWifiRadio           bool    `json:"has_wifi_radio"`
	WifiSSID               string  `json:"wifi_ssid,omitempty"`
	WifiRadioOnlinePct     float64 `json:"wifi_radio_online_pct"`
	WifiRadioOnlineSource  string  `json:"wifi_radio_online_source,omitempty"` // samples | snapshot_fallback
	WifiClientsAvg         float64           `json:"wifi_clients_avg"`
	WifiClientsMax         int               `json:"wifi_clients_max"`
	WifiSignalMedianDBM    float64           `json:"wifi_signal_median_dbm"`
	WifiSignalMinDBM       float64           `json:"wifi_signal_min_dbm"`
	TopDevicesSnapshotTS   int64             `json:"top_devices_snapshot_ts,omitempty"`
	TopDevices             []RouterTopDevice `json:"top_devices,omitempty"`
}

// RouterTopDevice holds per-LAN-client cumulative traffic from the gateway's latest snapshot.
type RouterTopDevice struct {
	Name       string  `json:"name"`
	IP         string  `json:"ip"`
	MAC        string  `json:"mac"`
	RxBytes    uint64  `json:"rx_bytes"`
	TxBytes    uint64  `json:"tx_bytes"`
	TotalBytes uint64  `json:"total_bytes"`
	SharePct   float64 `json:"share_pct"`
}

// ProbeAudit summarizes one Uptime / SSL synthetic monitor over the period.
type ProbeAudit struct {
	MonitorID     string  `json:"monitor_id"`
	Name          string  `json:"name"`
	Type          string  `json:"type"`
	Target        string  `json:"target"`
	StatusNow     string  `json:"status_now"`
	ChecksTotal   int     `json:"checks_total"`
	ChecksOK      int     `json:"checks_ok"`
	UptimeSLAPct  float64 `json:"uptime_sla_pct"`
	AvgLatencyMS  float64 `json:"avg_latency_ms"`
	P95LatencyMS  float64 `json:"p95_latency_ms"`
	HasTLS        bool    `json:"has_tls"`
	TLSDaysLeft   int     `json:"tls_days_left"`
	CertWarnDays  int     `json:"cert_warn_days"`
	CertExpiring  bool    `json:"cert_expiring"`
}

// IncidentAudit summarizes alerts, MTTR, top noisy entities/rules, and key events.
type IncidentAudit struct {
	Total       int             `json:"total"`
	Critical    int             `json:"critical"`
	Warning     int             `json:"warning"`
	Resolved    int             `json:"resolved"`
	Open        int             `json:"open"`
	AvgMTTRSec  int64           `json:"avg_mttr_sec"`
	TopEntities []TopAlertItem  `json:"top_entities"`
	TopRules    []TopAlertItem  `json:"top_rules"`
	KeyEvents   []IncidentBrief `json:"key_events"`
}

// TopAlertItem counts alert occurrences by entity or rule.
type TopAlertItem struct {
	Name     string `json:"name"`
	Count    int    `json:"count"`
	Critical int    `json:"critical"`
	Warning  int    `json:"warning"`
}

// IncidentBrief is a compact row for the report's key fault table.
type IncidentBrief struct {
	ID            string `json:"id"`
	Severity      string `json:"severity"`
	Status        string `json:"status"`
	EntityType    string `json:"entity_type"`
	EntityName    string `json:"entity_name"`
	RuleName      string `json:"rule_name"`
	Title         string `json:"title"`
	TriggeredAt   int64  `json:"triggered_at"`
	ResolvedAt    int64  `json:"resolved_at"`
	MTTRSec       int64  `json:"mttr_sec"`
	ResolveReason string `json:"resolve_reason"`
}

// ---- Formatting Helpers shared across HTML / Markdown / CSV renderers ----

func IsZh(lang string) bool {
	l := strings.ToLower(strings.TrimSpace(lang))
	return l == "" || strings.HasPrefix(l, "zh")
}

func FormatBytes(b uint64) string {
	if b == 0 {
		return "0 B"
	}
	units := []string{"B", "KiB", "MiB", "GiB", "TiB"}
	v := float64(b)
	idx := 0
	for v >= 1024 && idx < len(units)-1 {
		v /= 1024
		idx++
	}
	if idx == 0 {
		return fmt.Sprintf("%d B", b)
	}
	if v >= 100 {
		return fmt.Sprintf("%.1f %s", v, units[idx])
	}
	return fmt.Sprintf("%.2f %s", v, units[idx])
}

// FormatBPS formats bytes/sec cleanly as B/s, KB/s, MB/s, GB/s (matching PulseGrid UI).
func FormatBPS(bps float64) string {
	if math.IsNaN(bps) || math.IsInf(bps, 0) || bps <= 0 {
		return "0 B/s"
	}
	units := []string{"B/s", "KB/s", "MB/s", "GB/s"}
	v := bps
	idx := 0
	for v >= 1024 && idx < len(units)-1 {
		v /= 1024
		idx++
	}
	if idx == 0 {
		return fmt.Sprintf("%.0f B/s", v)
	}
	if v >= 100 {
		return fmt.Sprintf("%.1f %s", v, units[idx])
	}
	return fmt.Sprintf("%.2f %s", v, units[idx])
}

// FormatMbps converts bytes/sec into Megabits/sec for executive bandwidth readability.
func FormatMbps(bps float64) string {
	if math.IsNaN(bps) || math.IsInf(bps, 0) || bps <= 0 {
		return "0 Mbps"
	}
	mbps := bps * 8 / 1_000_000
	if mbps < 0.01 {
		return fmt.Sprintf("%.1f Kbps", bps*8/1000)
	}
	if mbps < 10 {
		return fmt.Sprintf("%.2f Mbps", mbps)
	}
	return fmt.Sprintf("%.1f Mbps", mbps)
}

// FormatDuration formats seconds cleanly in zh-CN or en-US.
func FormatDuration(sec int64, zh bool) string {
	if sec <= 0 {
		if zh {
			return "—"
		}
		return "—"
	}
	d := sec / 86400
	h := (sec % 86400) / 3600
	m := (sec % 3600) / 60
	s := sec % 60
	if zh {
		if d > 0 {
			return fmt.Sprintf("%d天%d小时", d, h)
		}
		if h > 0 {
			return fmt.Sprintf("%d小时%d分", h, m)
		}
		if m > 0 {
			return fmt.Sprintf("%d分%d秒", m, s)
		}
		return fmt.Sprintf("%d秒", s)
	}
	if d > 0 {
		return fmt.Sprintf("%dd %dh", d, h)
	}
	if h > 0 {
		return fmt.Sprintf("%dh %dm", h, m)
	}
	if m > 0 {
		return fmt.Sprintf("%dm %ds", m, s)
	}
	return fmt.Sprintf("%ds", s)
}

func RoleLabel(role string, zh bool) string {
	switch role {
	case "gateway":
		if zh {
			return "主路由"
		}
		return "Gateway"
	case "ap":
		if zh {
			return "无线 AP"
		}
		return "5G AP"
	case "generic":
		if zh {
			return "网络节点"
		}
		return "Network Node"
	default:
		if zh {
			return "主机"
		}
		return "Host"
	}
}
