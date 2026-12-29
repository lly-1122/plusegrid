export interface User {
  id: string;
  username: string;
  role: string;
}

export interface AuthMeResponse {
  user: User;
  version: string;
  features: {
    vlogs_enabled: boolean;
    ai_enabled: boolean;
  };
}

export type HostSourceType = '' | 'agent' | 'agent_pull' | 'prometheus';
export type PromKind = '' | 'auto' | 'node' | 'router' | 'app';
export type PromAuthType = '' | 'none' | 'bearer' | 'basic';

export interface PromCustomMetricSpec {
  key?: string;
  metric: string;
  label_match?: Record<string, string>;
  display_name?: string;
  unit?: string;
  kind?: 'gauge' | 'counter';
}

export interface PromCustomPoint {
  ts: number;
  value: number;
}

export interface PromCustomSeries {
  key: string;
  metric: string;
  display_name: string;
  unit: string;
  kind: 'gauge' | 'counter' | string;
  points: PromCustomPoint[];
}

export interface DiscoveredPromMetric {
  name: string;
  help?: string;
  type?: string;
  suggested_kind: 'gauge' | 'counter';
  sample_count: number;
  sample_value: number;
  sample_labels?: Record<string, string>;
}

export interface TestScrapeResult {
  ok: boolean;
  status_code?: number;
  latency_ms: number;
  detected_prom_kind?: 'node' | 'router' | 'app' | string;
  detected_role?: 'gateway' | 'ap' | 'generic' | string;
  sample_count: number;
  metric_count: number;
  hostname?: string;
  platform?: string;
  metrics?: DiscoveredPromMetric[];
  error?: string;
}

export interface TestPullResult {
  ok: boolean;
  latency_ms: number;
  hostname?: string;
  os?: string;
  arch?: string;
  agent_version?: string;
  db_detected?: boolean;
  db_engine?: string;
  error?: string;
}

export interface HostConfig {
  interval_sec: number;
  docker_enabled: boolean;
  log_paths?: string[];
  source_type?: HostSourceType;
  scrape_url?: string;
  pull_url?: string;
  scrape_timeout?: number;
  proxy_display?: string;
  proxy_scheme?: string;
  has_proxy?: boolean;
  has_proxy_auth?: boolean;
  use_default_proxy?: boolean;
  wan_interface?: string;
  router_role?: '' | 'gateway' | 'ap' | 'generic';
  prom_kind?: PromKind;
  prom_auth_type?: PromAuthType;
  prom_auth_user?: string;
  has_prom_auth?: boolean;
  prom_insecure_tls?: boolean;
  custom_metrics?: PromCustomMetricSpec[];
}

export interface RouterConntrackHost {
  mac: string;
  ip: string;
  name: string;
  entries: number;
  unreplied: number;
}

export interface RouterConntrackRecord {
  host_id: string;
  dev_key: string;
  mac: string;
  ip: string;
  name: string;
  peak_entries: number;
  peak_ts: number;
  unreplied_at_peak: number;
  updated_at: number;
}

export interface RouterSummary {
  ts: number;
  role: 'gateway' | 'ap' | 'generic' | string;
  scrape_ms: number;
  scrape_error?: string;
  cpu_softirq_pct: number;
  cpu0_softirq_pct: number;
  cpu1_softirq_pct: number;
  mem_avail_bytes: number;
  conntrack_entries: number;
  conntrack_limit: number;
  conntrack_top?: RouterConntrackHost;
  has_campus_guards: boolean;
  guards_ok: boolean;
  ua3f_up: number;
  ttl_hl_128_ok: number;
  wan6_keepalive_ok: number;
  campus_auth_ok: number;
  wifi_radio_up: number;
  wifi_clients_count: number;
}

export interface RouterCoreCPU {
  cpu: string;
  usage_pct: number;
  user_pct: number;
  system_pct: number;
  irq_pct: number;
  softirq_pct: number;
}

export interface RouterCampusGuards {
  ua3f_up: boolean;
  ua3f_tc_ebpf_up: boolean;
  ttl_hl_128_ok: boolean;
  ttl_rewrite_packets?: number;
  hl_rewrite_packets?: number;
  wan6_keepalive_ok: boolean;
  wan6_fail_count: number;
  campus_auth_ok: boolean;
  devices_tracked_count: number;
}

export interface RouterDeviceTraffic {
  mac: string;
  ip: string;
  name: string;
  rx_bytes_total: number;
  tx_bytes_total: number;
  rx_bps: number;
  tx_bps: number;
}

export interface RouterWifiRadio {
  device: string;
  ssid: string;
  hwmode: string;
  htmode: string;
  up: boolean;
  channel: number;
  frequency_mhz: number;
  noise_dbm: number;
  txpower_dbm: number;
  clients_count: number;
}

export interface RouterWifiStation {
  device: string;
  mac: string;
  name?: string;
  signal_dbm: number;
  signal_avg_dbm: number;
  noise_dbm: number;
  tx_bitrate_bps: number;
  rx_bitrate_bps: number;
  rx_bytes_total: number;
  tx_bytes_total: number;
  rx_bps: number;
  tx_bps: number;
  connected_sec: number;
  inactive_ms: number;
}

export interface RouterSnapshotPayload {
  wan_interface?: string;
  temp_c?: number;
  cores?: RouterCoreCPU[];
  campus_guards?: RouterCampusGuards;
  devices?: RouterDeviceTraffic[];
  wifi_radios?: RouterWifiRadio[];
  wifi_stations?: RouterWifiStation[];
  conntrack_lan_total?: number;
  conntrack_hosts?: RouterConntrackHost[];
}

export interface RouterSnapshot {
  host_id: string;
  ts: number;
  role: 'gateway' | 'ap' | 'generic' | string;
  scrape_ms: number;
  scrape_error?: string;
  cpu_softirq_pct: number;
  cpu0_softirq_pct: number;
  cpu1_softirq_pct: number;
  mem_avail_bytes: number;
  conntrack_entries: number;
  conntrack_limit: number;
  has_campus_guards: boolean;
  ua3f_up: number;
  ua3f_tc_ebpf_up: number;
  ttl_hl_128_ok: number;
  wan6_keepalive_ok: number;
  wan6_fail_count: number;
  campus_auth_ok: number;
  wifi_clients_count: number;
  wifi_radio_up: number;
  payload: RouterSnapshotPayload;
}

export interface RouterMetricPoint {
  host_id?: string;
  ts: number;
  cpu0_pct: number;
  cpu1_pct: number;
  cpu0_softirq_pct: number;
  cpu1_softirq_pct: number;
  conntrack_entries: number;
  conntrack_limit: number;
  wifi_clients_count: number;
  wifi_avg_signal_dbm: number;
  wifi_min_signal_dbm: number;
  temp_c: number;
}

export interface HostMetricPoint {
  host_id?: string;
  ts: number;
  cpu_pct: number;
  mem_pct: number;
  mem_used_bytes: number;
  mem_total_bytes: number;
  swap_pct: number;
  disk_pct: number;
  disk_used_bytes: number;
  disk_total_bytes: number;
  disk_read_bps: number;
  disk_write_bps: number;
  net_rx_bps: number;
  net_tx_bps: number;
  load1: number;
  load5: number;
  load15: number;
  uptime_sec: number;
  procs_total: number;
  procs_running: number;
  temp_c: number;
}

export interface HostOverview {
  id: string;
  name: string;
  hostname: string;
  os: string;
  platform: string;
  arch: string;
  kernel: string;
  cpu_model: string;
  cpu_cores: number;
  mem_total_bytes: number;
  disk_total_bytes: number;
  ip_addrs: string[];
  tags: string[];
  agent_version: string;
  config: HostConfig;
  config_etag: string;
  status: 'online' | 'offline' | 'pending';
  last_seen_at: number;
  created_at: number;
  updated_at: number;
  latest?: HostMetricPoint;
  router?: RouterSummary;
  containers_total: number;
  containers_running: number;
  health: 'healthy' | 'warning' | 'offline' | 'pending';
}

export interface FleetSummary {
  total: number;
  online: number;
  offline: number;
  pending: number;
  healthy: number;
  warning: number;
  containers_total: number;
  containers_running: number;
  avg_cpu: number;
  avg_mem: number;
}

export interface HostsListResponse {
  summary: FleetSummary;
  hosts: HostOverview[];
  default_proxy_configured?: boolean;
  default_proxy_display?: string;
}

export interface CreateHostResponse {
  host: HostOverview;
  token: string;
  install_command: string;
  binary_command: string;
  powershell_command: string;
  pull_command?: string;
}

export interface SeriesPoint {
  ts: number;
  cpu_pct: number;
  cpu_max?: number;
  cpu_p95?: number;
  mem_pct: number;
  mem_max?: number;
  mem_p95?: number;
  swap_pct: number;
  disk_pct: number;
  disk_read_bps: number;
  disk_write_bps: number;
  net_rx_bps: number;
  net_tx_bps: number;
  load1: number;
  load5: number;
  load15: number;
  procs_total: number;
  procs_running: number;
  samples?: number;
}

export interface SeriesStats {
  cpu_avg: number;
  cpu_max: number;
  mem_avg: number;
  mem_max: number;
  net_max: number;
}

export interface HostMetricsResponse {
  host_id: string;
  from: number;
  to: number;
  resolution: 'raw' | '5m' | '1h';
  points: SeriesPoint[];
  stats: SeriesStats;
  router_points?: RouterMetricPoint[];
  custom_series?: PromCustomSeries[];
}

export interface ContainerMetric {
  host_id?: string;
  container_id: string;
  ts: number;
  name: string;
  image: string;
  state: string;
  status_text: string;
  cpu_pct: number;
  mem_used_bytes: number;
  mem_limit_bytes: number;
  mem_pct: number;
  net_rx_bps: number;
  net_tx_bps: number;
  block_read_bps: number;
  block_write_bps: number;
  pids: number;
}

export interface HostDetailResponse {
  host: HostOverview;
  containers: ContainerMetric[];
  router_snapshot?: RouterSnapshot;
  conntrack_records?: RouterConntrackRecord[];
}

export interface ContainerMetricsResponse {
  host_id: string;
  container_id: string;
  from: number;
  to: number;
  points: ContainerMetric[];
}

export type TimeRangePreset = '15m' | '1h' | '6h' | '24h' | '7d' | '30d';

// ---- Phase 2: Uptime & SSL Monitors ----

export type MonitorType = 'http' | 'tcp' | 'tls';
export type MonitorStatus = 'pending' | 'up' | 'degraded' | 'down' | 'paused';
export type MonitorTimeRange = '1h' | '6h' | '24h' | '7d' | '30d';

export interface MonitorConfig {
  method?: 'GET' | 'HEAD';
  expected_status?: number;
  keyword?: string;
  follow_redirects?: boolean;
  insecure_skip_verify?: boolean;
  tls_server_name?: string;
  cert_warn_days?: number;
}

export interface Monitor {
  id: string;
  name: string;
  type: MonitorType;
  target: string;
  group_name: string;
  tags: string[];
  enabled: boolean;
  interval_sec: number;
  timeout_sec: number;
  retry_count: number;
  failure_threshold: number;
  recovery_threshold: number;
  proxy_display: string;
  proxy_scheme: string;
  has_proxy: boolean;
  has_proxy_auth: boolean;
  use_default_proxy: boolean;
  config: MonitorConfig;
  status: MonitorStatus;
  consecutive_failures: number;
  consecutive_successes: number;
  last_check_at: number;
  last_status_change_at: number;
  last_latency_ms: number;
  last_status_code: number;
  last_error: string;
  tls_expiry_at: number;
  tls_days_left: number;
  tls_issuer: string;
  tls_subject: string;
  tls_verified: boolean;
  created_at: number;
  updated_at: number;
}

export interface MonitorHeartbeat {
  ts: number;
  ok: boolean;
  status: MonitorStatus;
  latency_ms: number;
  status_code?: number;
  error?: string;
}

export interface MonitorListItem extends Monitor {
  uptime_24h: number;
  checks_24h: number;
  recent_checks: MonitorHeartbeat[];
}

export interface MonitorsSummary {
  total: number;
  up: number;
  degraded: number;
  down: number;
  paused: number;
  pending: number;
  expiring_certs: number;
  avg_latency_ms: number;
  uptime_24h: number;
}

export interface MonitorsListResponse {
  default_proxy_configured: boolean;
  default_proxy_display: string;
  summary: MonitorsSummary;
  monitors: MonitorListItem[];
}

export interface MonitorStats {
  uptime_24h: number;
  uptime_7d: number;
  uptime_30d: number;
  avg_latency_ms: number;
  p95_latency_ms: number;
  total_checks_24h: number;
  ok_checks_24h: number;
}

export interface MonitorDetailResponse {
  default_proxy_configured: boolean;
  default_proxy_display: string;
  monitor: Monitor;
  stats: MonitorStats;
  recent_checks: MonitorHeartbeat[];
}

export interface MonitorResult {
  id: number;
  monitor_id?: string;
  ts: number;
  ok: boolean;
  status: MonitorStatus;
  latency_ms: number;
  status_code: number;
  error?: string;
  tls_days_left?: number;
  tls_expiry_at?: number;
}

export interface MonitorResultsResponse {
  monitor_id: string;
  from: number;
  to: number;
  results: MonitorResult[];
}

export interface ProbeOutcome {
  ok: boolean;
  latency_ms: number;
  status_code: number;
  error?: string;
  has_tls: boolean;
  tls_expiry_at?: number;
  tls_days_left?: number;
  tls_issuer?: string;
  tls_subject?: string;
  tls_verified: boolean;
}

// ---- Phase 4: Incidents & Alerting ----

export type AlertSeverity = 'warning' | 'critical';
export type AlertEntityType = 'host' | 'container' | 'probe';
export type AlertRuleType =
  | 'host_offline'
  | 'host_cpu'
  | 'host_mem'
  | 'host_disk'
  | 'container_abnormal'
  | 'probe_down'
  | 'probe_ssl'
  | 'router_conntrack'
  | 'router_softirq'
  | 'router_guard';

export interface AlertRuleScope {
  host_ids?: string[];
  tags?: string[];
  monitor_ids?: string[];
  groups?: string[];
  container_names?: string[];
}

export interface AlertRule {
  id: string;
  name: string;
  enabled: boolean;
  builtin: boolean;
  rule_type: AlertRuleType;
  entity_type: AlertEntityType;
  scope: AlertRuleScope;
  severity: AlertSeverity;
  threshold: number;
  duration_sec: number;
  channel_ids: string[];
  created_at: number;
  updated_at: number;
}

export type IncidentStatus = 'open' | 'acknowledged' | 'resolved';

export interface Incident {
  id: string;
  rule_id?: string;
  rule_name: string;
  dedup_key: string;
  entity_type: AlertEntityType;
  entity_id: string;
  entity_name: string;
  severity: AlertSeverity;
  status: IncidentStatus;
  title: string;
  summary: string;
  snapshot_json: string;
  triggered_at: number;
  acknowledged_at?: number;
  acknowledged_by?: string;
  resolved_at?: number;
  resolve_reason?: 'auto' | 'manual' | '';
  last_notified_at?: number;
  mttr_sec?: number;
  created_at: number;
  updated_at: number;
}

export interface IncidentEvent {
  id: number;
  incident_id: string;
  type: 'triggered' | 'notified' | 'notify_failed' | 'silenced' | 'acknowledged' | 'comment' | 'resolved';
  actor?: string;
  message: string;
  meta_json?: string;
  ts: number;
}

export interface IncidentSummary {
  open: number;
  acknowledged: number;
  active_total: number;
  critical: number;
  warning: number;
  triggered_24h: number;
  avg_mttr_24h_sec: number;
}

export interface IncidentsListResponse {
  summary: IncidentSummary;
  incidents: Incident[];
}

export interface IncidentDetailResponse {
  incident: Incident;
  events: IncidentEvent[];
}

export type ChannelType = 'webhook' | 'telegram' | 'dingtalk' | 'wecom' | 'feishu';

export interface MaskedChannelConfig {
  url_display?: string;
  has_url?: boolean;
  has_secret?: boolean;
  header_keys?: string[];
  has_headers?: boolean;
  has_bot_token?: boolean;
  bot_token_masked?: string;
  chat_id?: string;
  api_base_url?: string;
  webhook_url_display?: string;
  has_webhook_url?: boolean;
}

export interface NotificationChannel {
  id: string;
  name: string;
  type: ChannelType;
  enabled: boolean;
  notify_on_resolve: boolean;
  min_severity: AlertSeverity;
  config: MaskedChannelConfig;
  proxy_display: string;
  proxy_scheme: string;
  has_proxy: boolean;
  has_proxy_auth: boolean;
  use_default_proxy: boolean;
  last_status: string;
  last_error: string;
  last_sent_at: number;
  created_at: number;
  updated_at: number;
}

export interface ChannelsListResponse {
  default_proxy_configured: boolean;
  default_proxy_display: string;
  channels: NotificationChannel[];
}

export interface Silence {
  id: string;
  name: string;
  entity_type: string;
  entity_id: string;
  rule_id: string;
  starts_at: number;
  ends_at: number;
  created_by: string;
  comment: string;
  created_at: number;
}

// ---- Operations & Traffic Reports ----

export type ReportPreset = '30d' | '7d' | 'last_month' | 'custom';
export type ReportScope = 'all' | 'hosts' | 'network' | 'custom';
export type ReportFormat = 'html' | 'md' | 'csv';
export type ReportCSVMode = 'summary' | 'daily';

export interface ReportNodeSummary {
  host_id: string;
  name: string;
  primary_ip: string;
  is_network: boolean;
  role: string;
  status_now: string;
  samples: number;
  first_sample_ts: number;
  last_sample_ts: number;
  covered_sec: number;
  data_coverage_pct: number;
  online_sla_pct: number;
  rx_bytes: number;
  tx_bytes: number;
  total_bytes: number;
  avg_total_bps: number;
  p95_total_bps: number;
  peak_total_bps: number;
  peak_total_ts: number;
  cpu_avg: number;
  cpu_p95: number;
  cpu_max: number;
  mem_avg: number;
  mem_p95: number;
  mem_max: number;
  min_mem_avail_bytes?: number;
}

export interface ReportRouterAudit {
  host_id: string;
  name: string;
  role: string;
  has_campus_guards: boolean;
  guard_compliance_pct: number;
  cpu0_softirq_avg: number;
  cpu0_softirq_max: number;
  cpu1_softirq_avg: number;
  cpu1_softirq_max: number;
  conntrack_p95: number;
  conntrack_max: number;
  conntrack_limit: number;
  has_wifi_radio: boolean;
  wifi_ssid?: string;
  wifi_radio_online_pct: number;
  wifi_clients_avg: number;
  wifi_clients_max: number;
  wifi_signal_median_dbm: number;
  wifi_signal_min_dbm: number;
  min_mem_avail_bytes: number;
}

export interface ReportPreviewData {
  version: string;
  generated_at: number;
  preset: string;
  from_ts: number;
  to_ts: number;
  window_sec: number;
  scope: string;
  lang: string;
  timezone: string;
  summary: {
    total_nodes: number;
    host_nodes: number;
    network_nodes: number;
    online_nodes_now: number;
    overall_sla_pct: number;
    avg_data_coverage_pct: number;
    traffic_basis: 'gateway' | 'selected_sum' | string;
    traffic_basis_nodes: number;
    total_rx_bytes: number;
    total_tx_bytes: number;
    total_traffic_bytes: number;
    incidents_total: number;
    incidents_critical: number;
    incidents_warning: number;
    avg_mttr_sec: number;
    has_partial_coverage: boolean;
  };
  nodes: ReportNodeSummary[];
  router_audits: ReportRouterAudit[];
  probes: {
    monitor_id: string;
    name: string;
    uptime_sla_pct: number;
    p95_latency_ms: number;
    has_tls: boolean;
    tls_days_left: number;
    cert_expiring: boolean;
  }[];
}
