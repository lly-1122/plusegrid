package store

import (
	"strings"
	"time"
)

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

// PromCustomMetricSpec defines a user-selected custom Prometheus metric to collect and chart.
type PromCustomMetricSpec struct {
	Key         string            `json:"key"`
	Metric      string            `json:"metric"`
	LabelMatch  map[string]string `json:"label_match,omitempty"`
	DisplayName string            `json:"display_name,omitempty"`
	Unit        string            `json:"unit,omitempty"`
	Kind        string            `json:"kind,omitempty"` // "gauge" | "counter"
}

// MaxPromCustomMetrics caps per-host custom Prometheus series to keep SQLite writes lightweight.
const MaxPromCustomMetrics = 6

// PromCustomPoint stores a single timestamped custom Prometheus metric value.
type PromCustomPoint struct {
	TS    int64   `json:"ts"`
	Value float64 `json:"value"`
}

// PromCustomSeries groups a custom Prometheus metric definition with its queried time-series points.
type PromCustomSeries struct {
	Key         string            `json:"key"`
	Metric      string            `json:"metric"`
	DisplayName string            `json:"display_name"`
	Unit        string            `json:"unit"`
	Kind        string            `json:"kind"`
	Points      []PromCustomPoint `json:"points"`
}

// BuildCustomMetricKey produces a stable, canonical key for a custom metric specification.
func BuildCustomMetricKey(metric string, labels map[string]string) string {
	m := strings.TrimSpace(metric)
	if m == "" {
		return ""
	}
	if len(labels) == 0 {
		return m
	}
	keys := make([]string, 0, len(labels))
	for k, v := range labels {
		tk := strings.TrimSpace(k)
		if tk == "" || strings.TrimSpace(v) == "" {
			continue
		}
		keys = append(keys, tk)
	}
	if len(keys) == 0 {
		return m
	}
	// Simple insertion sort (labels map is tiny, avoids extra import in models.go)
	for i := 1; i < len(keys); i++ {
		for j := i; j > 0 && keys[j] < keys[j-1]; j-- {
			keys[j], keys[j-1] = keys[j-1], keys[j]
		}
	}
	var b strings.Builder
	b.WriteString(m)
	b.WriteByte('{')
	for i, k := range keys {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(k)
		b.WriteByte('=')
		b.WriteString(strings.TrimSpace(labels[k]))
	}
	b.WriteByte('}')
	return b.String()
}

// NormalizeCustomMetrics trims, deduplicates, and caps custom Prometheus metric specs.
func NormalizeCustomMetrics(specs []PromCustomMetricSpec) []PromCustomMetricSpec {
	if len(specs) == 0 {
		return nil
	}
	out := make([]PromCustomMetricSpec, 0, len(specs))
	seen := make(map[string]struct{}, len(specs))
	for _, s := range specs {
		metric := strings.TrimSpace(s.Metric)
		if metric == "" || len(metric) > 160 {
			continue
		}
		var cleanLabels map[string]string
		if len(s.LabelMatch) > 0 {
			cleanLabels = make(map[string]string, len(s.LabelMatch))
			for k, v := range s.LabelMatch {
				tk := strings.TrimSpace(k)
				tv := strings.TrimSpace(v)
				if tk != "" && tv != "" && len(tk) <= 64 && len(tv) <= 128 {
					cleanLabels[tk] = tv
				}
			}
			if len(cleanLabels) == 0 {
				cleanLabels = nil
			}
		}
		key := strings.TrimSpace(s.Key)
		if key == "" {
			key = BuildCustomMetricKey(metric, cleanLabels)
		}
		if len(key) > 220 {
			key = key[:220]
		}
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}

		kind := strings.ToLower(strings.TrimSpace(s.Kind))
		if kind != "counter" && kind != "gauge" {
			if strings.HasSuffix(metric, "_total") {
				kind = "counter"
			} else {
				kind = "gauge"
			}
		}
		disp := strings.TrimSpace(s.DisplayName)
		if disp == "" {
			disp = metric
		}
		if len(disp) > 80 {
			disp = disp[:80]
		}
		unit := strings.TrimSpace(s.Unit)
		if len(unit) > 24 {
			unit = unit[:24]
		}
		out = append(out, PromCustomMetricSpec{
			Key:         key,
			Metric:      metric,
			LabelMatch:  cleanLabels,
			DisplayName: disp,
			Unit:        unit,
			Kind:        kind,
		})
		if len(out) >= MaxPromCustomMetrics {
			break
		}
	}
	return out
}

// HostConfig holds read-only agent collection, passive agent pull, or Prometheus pull settings.
type HostConfig struct {
	IntervalSec   int      `json:"interval_sec"`
	DockerEnabled bool     `json:"docker_enabled"`
	LogPaths      []string `json:"log_paths,omitempty"`

	// Pull-mode settings (empty SourceType or "agent" = push agent; "agent_pull" = passive pull agent; "prometheus" = router/exporter pull).
	SourceType      string                 `json:"source_type,omitempty"`       // "" | "agent" | "agent_pull" | "prometheus"
	ScrapeURL       string                 `json:"scrape_url,omitempty"`        // e.g. http://192.168.1.1:9100/metrics
	PullURL         string                 `json:"pull_url,omitempty"`          // e.g. http://192.0.2.10:9109
	ScrapeTimeout   int                    `json:"scrape_timeout,omitempty"`    // seconds, default 8 (or 10 for agent_pull)
	ProxyURL        string                 `json:"proxy_url,omitempty"`         // persisted in DB; cleared by SanitizeForAPI() before HTTP JSON output
	ProxyDisplay    string                 `json:"proxy_display,omitempty"`     // redacted display URL (e.g. socks5://***@host:51080)
	ProxyScheme     string                 `json:"proxy_scheme,omitempty"`      // socks5 | socks5h | http
	HasProxy        bool                   `json:"has_proxy,omitempty"`         // true when ProxyURL is configured
	HasProxyAuth    bool                   `json:"has_proxy_auth,omitempty"`    // true when ProxyURL contains userinfo
	UseDefaultProxy bool                   `json:"use_default_proxy,omitempty"` // reuse PG_DEFAULT_PROXY_URL when ProxyURL is empty
	DBEnabled       bool                   `json:"db_enabled,omitempty"`        // marks this host as an expected database/oGRAC instance
	WanInterface    string                 `json:"wan_interface,omitempty"`     // optional interface override (e.g. eth1)
	RouterRole      string                 `json:"router_role,omitempty"`       // "" | "gateway" | "ap"
	PromKind        string                 `json:"prom_kind,omitempty"`         // "" | "auto" | "node" | "router" | "app"
	PromAuthType    string                 `json:"prom_auth_type,omitempty"`    // "" | "none" | "bearer" | "basic"
	PromAuthToken   string                 `json:"prom_auth_token,omitempty"`   // persisted in DB; cleared by SanitizedForAPI()
	PromAuthUser    string                 `json:"prom_auth_user,omitempty"`    // persisted & displayed for basic auth
	PromAuthPass    string                 `json:"prom_auth_pass,omitempty"`    // persisted in DB; cleared by SanitizedForAPI()
	HasPromAuth     bool                   `json:"has_prom_auth,omitempty"`     // derived API flag indicating stored auth credentials
	PromInsecureTLS bool                   `json:"prom_insecure_tls,omitempty"` // allow self-signed TLS certs on HTTPS /metrics
	CustomMetrics   []PromCustomMetricSpec `json:"custom_metrics,omitempty"`    // up to 6 user-selected custom Prometheus metrics
}

// IsPrometheusPull returns true when this host is scraped via Prometheus HTTP pull instead of push agent.
func (c HostConfig) IsPrometheusPull() bool {
	return c.SourceType == "prometheus"
}

// IsAgentPull returns true when pulsegrid-server actively pulls snapshots from a passive pulsegrid-agent (--listen).
func (c HostConfig) IsAgentPull() bool {
	return c.SourceType == "agent_pull"
}

// EffectivePromKind resolves the effective Prometheus target profile ("node", "router", or "app"),
// preserving 100% backward compatibility for legacy OpenWrt router targets whose PromKind is empty.
func (c HostConfig) EffectivePromKind(router *RouterSummary) string {
	if !c.IsPrometheusPull() {
		return ""
	}
	switch strings.ToLower(strings.TrimSpace(c.PromKind)) {
	case "node", "router", "app":
		return strings.ToLower(strings.TrimSpace(c.PromKind))
	case "auto":
		if c.RouterRole == "gateway" || c.RouterRole == "ap" {
			return "router"
		}
		if router != nil && (router.Role == "gateway" || router.Role == "ap" || router.HasCampusGuards || router.WifiRadioUp >= 0) {
			return "router"
		}
		if len(c.CustomMetrics) > 0 {
			return "app"
		}
		return "auto"
	default:
		// Legacy pre-v1.2 records had empty PromKind and were all OpenWrt routers.
		return "router"
	}
}

// PopulateProxyMetadata fills masked proxy and auth display fields without clearing raw secrets.
func (c *HostConfig) PopulateProxyMetadata() {
	display, scheme, hasAuth := MaskProxyURL(c.ProxyURL)
	c.ProxyDisplay = display
	c.ProxyScheme = scheme
	c.HasProxy = strings.TrimSpace(c.ProxyURL) != ""
	c.HasProxyAuth = hasAuth
	authType := strings.ToLower(strings.TrimSpace(c.PromAuthType))
	switch authType {
	case "bearer":
		c.HasPromAuth = strings.TrimSpace(c.PromAuthToken) != ""
	case "basic":
		c.HasPromAuth = strings.TrimSpace(c.PromAuthUser) != "" || strings.TrimSpace(c.PromAuthPass) != ""
	default:
		c.HasPromAuth = false
	}
}

// SanitizedForAPI returns a copy of HostConfig with masked display metadata populated and raw secrets stripped.
func (c HostConfig) SanitizedForAPI() HostConfig {
	cp := c
	cp.PopulateProxyMetadata()
	cp.ProxyURL = ""
	cp.PromAuthToken = ""
	cp.PromAuthPass = ""
	return cp
}

// ForStorage strips derived display-only fields before persisting config_json to SQLite.
func (c HostConfig) ForStorage() HostConfig {
	cp := c
	cp.ProxyDisplay = ""
	cp.ProxyScheme = ""
	cp.HasProxy = false
	cp.HasProxyAuth = false
	cp.HasPromAuth = false
	cp.CustomMetrics = NormalizeCustomMetrics(cp.CustomMetrics)
	return cp
}

// IsMaskedProxyPlaceholder reports whether raw contains a masked credential placeholder ("***")
// that should not overwrite an existing stored proxy URL on PATCH.
func IsMaskedProxyPlaceholder(raw string) bool {
	return strings.Contains(raw, "***")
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

// RouterConntrackHost holds per-LAN-host active conntrack counts scraped from the gateway.
type RouterConntrackHost struct {
	MAC       string `json:"mac"`
	IP        string `json:"ip"`
	Name      string `json:"name"`
	Entries   int    `json:"entries"`
	Unreplied int    `json:"unreplied"`
}

// RouterConntrackRecord tracks the all-time peak conntrack entries observed per LAN device.
type RouterConntrackRecord struct {
	HostID          string `json:"host_id"`
	DevKey          string `json:"dev_key"`
	MAC             string `json:"mac"`
	IP              string `json:"ip"`
	Name            string `json:"name"`
	PeakEntries     int    `json:"peak_entries"`
	PeakTS          int64  `json:"peak_ts"`
	UnrepliedAtPeak int    `json:"unreplied_at_peak"`
	UpdatedAt       int64  `json:"updated_at"`
}

// RouterSummary is a compact router telemetry summary embedded in HostOverview list payloads.
type RouterSummary struct {
	TS               int64                `json:"ts"`
	Role             string               `json:"role"` // gateway | ap | generic
	ScrapeMS         int64                `json:"scrape_ms"`
	ScrapeError      string               `json:"scrape_error,omitempty"`
	CPUSoftIRQPct    float64              `json:"cpu_softirq_pct"`
	CPU0SoftIRQPct   float64              `json:"cpu0_softirq_pct"`
	CPU1SoftIRQPct   float64              `json:"cpu1_softirq_pct"`
	MemAvailBytes    uint64               `json:"mem_avail_bytes"`
	ConntrackEntries int                  `json:"conntrack_entries"`
	ConntrackLimit   int                  `json:"conntrack_limit"`
	ConntrackTop     *RouterConntrackHost `json:"conntrack_top,omitempty"`
	HasCampusGuards  bool                 `json:"has_campus_guards"`
	GuardsOK         bool                 `json:"guards_ok"`
	UA3FUp           int                  `json:"ua3f_up"` // -1 N/A, 0 down, 1 ok
	TTLHL128OK       int                  `json:"ttl_hl_128_ok"`
	Wan6KeepaliveOK  int                  `json:"wan6_keepalive_ok"`
	CampusAuthOK     int                  `json:"campus_auth_ok"`
	WifiRadioUp      int                  `json:"wifi_radio_up"`
	WifiClientsCount int                  `json:"wifi_clients_count"`
}

// HostOverview combines host metadata with latest metric snapshot and container counts.
type HostOverview struct {
	Host
	Latest            *HostMetricPoint `json:"latest,omitempty"`
	Router            *RouterSummary   `json:"router,omitempty"`
	Database          *DBSummary       `json:"database,omitempty"`
	ContainersTotal   int              `json:"containers_total"`
	ContainersRunning int              `json:"containers_running"`
	Health            string           `json:"health"` // healthy | warning | offline | pending
}

// SanitizedForAPI strips raw ProxyURL secrets from Host while preserving masked proxy metadata.
func (h Host) SanitizedForAPI() Host {
	cp := h
	cp.Config = h.Config.SanitizedForAPI()
	return cp
}

// SanitizedForAPI strips raw ProxyURL secrets from HostOverview while preserving masked proxy metadata.
func (ov HostOverview) SanitizedForAPI() HostOverview {
	cp := ov
	cp.Host = ov.Host.SanitizedForAPI()
	return cp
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
	return ComputeHostHealthWithSubsystems(status, latest, nil, nil)
}

// ComputeHostHealthWithRouter classifies host health incorporating router guard & conntrack status.
func ComputeHostHealthWithRouter(status string, latest *HostMetricPoint, router *RouterSummary) string {
	return ComputeHostHealthWithSubsystems(status, latest, router, nil)
}

// ComputeHostHealthWithSubsystems classifies host health incorporating router and database status.
func ComputeHostHealthWithSubsystems(status string, latest *HostMetricPoint, router *RouterSummary, db *DBSummary) string {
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
	if db != nil {
		if db.Status == "down" || db.Status == "degraded" || db.ConnUsagePct >= 85 || (db.HasOGRAC && !db.CMSHealthy) {
			return "warning"
		}
	}
	return "healthy"
}
