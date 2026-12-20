package store

import "time"

// User represents an administrator account.
type User struct {
	ID           string `json:"id"`
	Username     string `json:"username"`
	PasswordHash string `json:"-"`
	Role         string `json:"role"`
	CreatedAt    int64  `json:"created_at"`
	UpdatedAt    int64  `json:"updated_at"`
}

// Session represents an authenticated web session.
type Session struct {
	ID        string `json:"id"`
	UserID    string `json:"user_id"`
	TokenHash string `json:"-"`
	ExpiresAt int64  `json:"expires_at"`
	CreatedAt int64  `json:"created_at"`
	IP        string `json:"ip"`
	UserAgent string `json:"user_agent"`
}

// HostConfig holds read-only agent collection or Prometheus pull settings.
type HostConfig struct {
	IntervalSec   int      `json:"interval_sec"`
	DockerEnabled bool     `json:"docker_enabled"`
	LogPaths      []string `json:"log_paths,omitempty"`

	// Pull-mode Prometheus exporter settings (empty SourceType or "agent" = push agent mode).
	SourceType    string `json:"source_type,omitempty"`    // "" | "agent" | "prometheus"
	ScrapeURL     string `json:"scrape_url,omitempty"`     // e.g. http://192.168.1.1:9100/metrics
	ScrapeTimeout int    `json:"scrape_timeout,omitempty"` // seconds, default 8
	WanInterface  string `json:"wan_interface,omitempty"`  // optional interface override (e.g. eth1)
	RouterRole    string `json:"router_role,omitempty"`    // "" | "gateway" | "ap"
}

// IsPrometheusPull returns true when this host is scraped via Prometheus HTTP pull instead of push agent.
func (c HostConfig) IsPrometheusPull() bool {
	return c.SourceType == "prometheus"
}

// DefaultHostConfig returns safe defaults for newly registered hosts.
func DefaultHostConfig() HostConfig {
	return HostConfig{
		IntervalSec:   15,
		DockerEnabled: true,
	}
}

// Host represents a monitored server / VPS / workstation.
type Host struct {
	ID             string     `json:"id"`
	Name           string     `json:"name"`
	Hostname       string     `json:"hostname"`
	OS             string     `json:"os"`
	Platform       string     `json:"platform"`
	Arch           string     `json:"arch"`
	Kernel         string     `json:"kernel"`
	CPUModel       string     `json:"cpu_model"`
	CPUCores       int        `json:"cpu_cores"`
	MemTotalBytes  uint64     `json:"mem_total_bytes"`
	DiskTotalBytes uint64     `json:"disk_total_bytes"`
	IPAddrs        []string   `json:"ip_addrs"`
	Tags           []string   `json:"tags"`
	AgentVersion   string     `json:"agent_version"`
	TokenHash      string     `json:"-"`
	Config         HostConfig `json:"config"`
	ConfigETag     string     `json:"config_etag"`
	Status         string     `json:"status"` // online | offline | pending
	LastSeenAt     int64      `json:"last_seen_at"`
	CreatedAt      int64      `json:"created_at"`
	UpdatedAt      int64      `json:"updated_at"`
}

// HostMetricPoint represents a raw 10-15s host metric sample.
type HostMetricPoint struct {
	HostID         string  `json:"host_id,omitempty"`
	TS             int64   `json:"ts"`
	CPUPct         float64 `json:"cpu_pct"`
	MemPct         float64 `json:"mem_pct"`
	MemUsedBytes   uint64  `json:"mem_used_bytes"`
	MemTotalBytes  uint64  `json:"mem_total_bytes"`
	SwapPct        float64 `json:"swap_pct"`
	DiskPct        float64 `json:"disk_pct"`
	DiskUsedBytes  uint64  `json:"disk_used_bytes"`
	DiskTotalBytes uint64  `json:"disk_total_bytes"`
	DiskReadBPS    float64 `json:"disk_read_bps"`
	DiskWriteBPS   float64 `json:"disk_write_bps"`
	NetRxBPS       float64 `json:"net_rx_bps"`
	NetTxBPS       float64 `json:"net_tx_bps"`
	Load1          float64 `json:"load1"`
	Load5          float64 `json:"load5"`
	Load15         float64 `json:"load15"`
	UptimeSec      uint64  `json:"uptime_sec"`
	ProcsTotal     int     `json:"procs_total"`
	ProcsRunning   int     `json:"procs_running"`
	TempC          float64 `json:"temp_c"`
}

// DownsampledMetricPoint represents a 5m or 1h aggregated bucket.
type DownsampledMetricPoint struct {
	HostID       string  `json:"host_id,omitempty"`
	BucketTS     int64   `json:"ts"`
	Samples      int     `json:"samples"`
	CPUAvg       float64 `json:"cpu_avg"`
	CPUMax       float64 `json:"cpu_max"`
	CPUP95       float64 `json:"cpu_p95"`
	MemAvg       float64 `json:"mem_avg"`
	MemMax       float64 `json:"mem_max"`
	MemP95       float64 `json:"mem_p95"`
	DiskAvg      float64 `json:"disk_avg"`
	DiskMax      float64 `json:"disk_max"`
	DiskReadAvg  float64 `json:"disk_read_avg"`
	DiskWriteAvg float64 `json:"disk_write_avg"`
	NetRxAvg     float64 `json:"net_rx_avg"`
	NetRxMax     float64 `json:"net_rx_max"`
	NetTxAvg     float64 `json:"net_tx_avg"`
	NetTxMax     float64 `json:"net_tx_max"`
	Load1Avg     float64 `json:"load1_avg"`
	Load1Max     float64 `json:"load1_max"`
}

// SeriesPoint is the unified chart series payload returned to the UI across raw / 5m / 1h.
type SeriesPoint struct {
	TS           int64   `json:"ts"`
	CPUPct       float64 `json:"cpu_pct"`
	CPUMax       float64 `json:"cpu_max,omitempty"`
	CPUP95       float64 `json:"cpu_p95,omitempty"`
	MemPct       float64 `json:"mem_pct"`
	MemMax       float64 `json:"mem_max,omitempty"`
	MemP95       float64 `json:"mem_p95,omitempty"`
	SwapPct      float64 `json:"swap_pct"`
	DiskPct      float64 `json:"disk_pct"`
	DiskReadBPS  float64 `json:"disk_read_bps"`
	DiskWriteBPS float64 `json:"disk_write_bps"`
	NetRxBPS     float64 `json:"net_rx_bps"`
	NetTxBPS     float64 `json:"net_tx_bps"`
	Load1        float64 `json:"load1"`
	Load5        float64 `json:"load5"`
	Load15       float64 `json:"load15"`
	ProcsTotal   int     `json:"procs_total"`
	ProcsRunning int     `json:"procs_running"`
	Samples      int     `json:"samples,omitempty"`
}

// ContainerMetric represents a Docker container snapshot.
type ContainerMetric struct {
	HostID        string  `json:"host_id,omitempty"`
	ContainerID   string  `json:"container_id"`
	TS            int64   `json:"ts"`
	Name          string  `json:"name"`
	Image         string  `json:"image"`
	State         string  `json:"state"`
	StatusText    string  `json:"status_text"`
	CPUPct        float64 `json:"cpu_pct"`
	MemUsedBytes  uint64  `json:"mem_used_bytes"`
	MemLimitBytes uint64  `json:"mem_limit_bytes"`
	MemPct        float64 `json:"mem_pct"`
	NetRxBPS      float64 `json:"net_rx_bps"`
	NetTxBPS      float64 `json:"net_tx_bps"`
	BlockReadBPS  float64 `json:"block_read_bps"`
	BlockWriteBPS float64 `json:"block_write_bps"`
	PIDs          int     `json:"pids"`
}

// RouterSummary is a compact router telemetry summary embedded in HostOverview list payloads.
type RouterSummary struct {
	TS               int64   `json:"ts"`
	Role             string  `json:"role"` // gateway | ap | generic
	ScrapeMS         int64   `json:"scrape_ms"`
	ScrapeError      string  `json:"scrape_error,omitempty"`
	CPUSoftIRQPct    float64 `json:"cpu_softirq_pct"`
	CPU0SoftIRQPct   float64 `json:"cpu0_softirq_pct"`
	CPU1SoftIRQPct   float64 `json:"cpu1_softirq_pct"`
	MemAvailBytes    uint64  `json:"mem_avail_bytes"`
	ConntrackEntries int     `json:"conntrack_entries"`
	ConntrackLimit   int     `json:"conntrack_limit"`
	HasCampusGuards  bool    `json:"has_campus_guards"`
	GuardsOK         bool    `json:"guards_ok"`
	UA3FUp           int     `json:"ua3f_up"` // -1 N/A, 0 down, 1 ok
	TTLHL128OK       int     `json:"ttl_hl_128_ok"`
	Wan6KeepaliveOK  int     `json:"wan6_keepalive_ok"`
	CampusAuthOK     int     `json:"campus_auth_ok"`
	WifiRadioUp      int     `json:"wifi_radio_up"`
	WifiClientsCount int     `json:"wifi_clients_count"`
}

// HostOverview combines host metadata with latest metric snapshot and container counts.
type HostOverview struct {
	Host
	Latest            *HostMetricPoint `json:"latest,omitempty"`
	Router            *RouterSummary   `json:"router,omitempty"`
	ContainersTotal   int              `json:"containers_total"`
	ContainersRunning int              `json:"containers_running"`
	Health            string           `json:"health"` // healthy | warning | offline | pending
}

// HostMetaUpdate holds host hardware/OS metadata sent by the agent.
type HostMetaUpdate struct {
	Hostname       string   `json:"hostname"`
	OS             string   `json:"os"`
	Platform       string   `json:"platform"`
	Arch           string   `json:"arch"`
	Kernel         string   `json:"kernel"`
	CPUModel       string   `json:"cpu_model"`
	CPUCores       int      `json:"cpu_cores"`
	MemTotalBytes  uint64   `json:"mem_total_bytes"`
	DiskTotalBytes uint64   `json:"disk_total_bytes"`
	IPAddrs        []string `json:"ip_addrs"`
	AgentVersion   string   `json:"agent_version"`
}

// ComputeHostStatus derives live status from last_seen_at and offline threshold.
func ComputeHostStatus(lastSeenAt int64, now time.Time, offlineAfter time.Duration) string {
	if lastSeenAt <= 0 {
		return "pending"
	}
	if now.Unix()-lastSeenAt <= int64(offlineAfter.Seconds()) {
		return "online"
	}
	return "offline"
}

// ComputeHostHealth classifies a host for the 5-second summary banner.
func ComputeHostHealth(status string, latest *HostMetricPoint) string {
	return ComputeHostHealthWithRouter(status, latest, nil)
}

// ComputeHostHealthWithRouter classifies host health incorporating router guard & conntrack status.
func ComputeHostHealthWithRouter(status string, latest *HostMetricPoint, router *RouterSummary) string {
	switch status {
	case "pending":
		return "pending"
	case "offline":
		return "offline"
	}
	if latest != nil {
		if latest.CPUPct >= 85 || latest.MemPct >= 90 || (latest.DiskTotalBytes > 0 && latest.DiskPct >= 90) {
			return "warning"
		}
	}
	if router != nil {
		if router.HasCampusGuards && !router.GuardsOK {
			return "warning"
		}
		if router.ConntrackEntries >= 4000 || router.CPUSoftIRQPct >= 50 {
			return "warning"
		}
		if router.Role == "ap" && router.WifiRadioUp == 0 {
			return "warning"
		}
	}
	return "healthy"
}
