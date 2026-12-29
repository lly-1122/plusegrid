import type {
  AlertRule,
  AlertRuleScope,
  AlertRuleType,
  AlertSeverity,
  AuthMeResponse,
  ChannelsListResponse,
  ChannelType,
  ContainerMetricsResponse,
  CreateHostResponse,
  HostDetailResponse,
  HostMetricsResponse,
  HostsListResponse,
  Incident,
  IncidentDetailResponse,
  IncidentEvent,
  IncidentsListResponse,
  IncidentSummary,
  Monitor,
  MonitorConfig,
  MonitorDetailResponse,
  MonitorResult,
  MonitorResultsResponse,
  MonitorsListResponse,
  MonitorTimeRange,
  MonitorType,
  NotificationChannel,
  ProbeOutcome,
  PromAuthType,
  PromCustomMetricSpec,
  PromKind,
  ReportCSVMode,
  ReportFormat,
  ReportPreset,
  ReportPreviewData,
  ReportScope,
  RouterSnapshot,
  Silence,
  TestPullResult,
  TestScrapeResult,
  TimeRangePreset,
} from '../types/monitor';

export class ApiError extends Error {
  status: number;
  retryAfter?: number;

  constructor(message: string, status: number, retryAfter?: number) {
    super(message);
    this.status = status;
    this.retryAfter = retryAfter;
  }
}

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await fetch(path, {
    credentials: 'include',
    headers: {
      'Content-Type': 'application/json',
      ...(init?.headers ?? {}),
    },
    ...init,
  });

  if (!res.ok) {
    let msg = `Request failed (${res.status})`;
    let retryAfter: number | undefined;
    try {
      const body = await res.json();
      if (typeof body?.error === 'string') msg = body.error;
      if (typeof body?.retry_after_seconds === 'number') retryAfter = body.retry_after_seconds;
    } catch {
      // ignore non-json error bodies
    }
    throw new ApiError(msg, res.status, retryAfter);
  }
  return res.json() as Promise<T>;
}

export const api = {
  me: () => request<AuthMeResponse>('/api/v1/auth/me'),

  login: (username: string, password: string) =>
    request<{ user: AuthMeResponse['user']; version: string }>('/api/v1/auth/login', {
      method: 'POST',
      body: JSON.stringify({ username, password }),
    }),

  logout: () =>
    request<{ ok: boolean }>('/api/v1/auth/logout', { method: 'POST' }),

  changePassword: (current_password: string, new_password: string) =>
    request<{ ok: boolean }>('/api/v1/auth/password', {
      method: 'POST',
      body: JSON.stringify({ current_password, new_password }),
    }),

  listHosts: () => request<HostsListResponse>('/api/v1/hosts'),

  createHost: (payload: {
    name: string;
    tags: string[];
    interval_sec: number;
    docker_enabled: boolean;
    source_type?: 'agent' | 'agent_pull' | 'prometheus';
    scrape_url?: string;
    pull_url?: string;
    scrape_timeout?: number;
    proxy_url?: string;
    use_default_proxy?: boolean;
    wan_interface?: string;
    router_role?: '' | 'gateway' | 'ap' | 'generic';
    prom_kind?: PromKind;
    prom_auth_type?: PromAuthType;
    prom_auth_token?: string;
    prom_auth_user?: string;
    prom_auth_pass?: string;
    prom_insecure_tls?: boolean;
    custom_metrics?: PromCustomMetricSpec[];
  }) =>
    request<CreateHostResponse>('/api/v1/hosts', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),

  getHost: (id: string) => request<HostDetailResponse>(`/api/v1/hosts/${encodeURIComponent(id)}`),

  updateHost: (
    id: string,
    payload: {
      name?: string;
      tags?: string[];
      interval_sec?: number;
      docker_enabled?: boolean;
      source_type?: 'agent' | 'agent_pull' | 'prometheus';
      scrape_url?: string;
      pull_url?: string;
      scrape_timeout?: number;
      proxy_url?: string;
      use_default_proxy?: boolean;
      wan_interface?: string;
      router_role?: '' | 'gateway' | 'ap' | 'generic';
      prom_kind?: PromKind;
      prom_auth_type?: PromAuthType;
      prom_auth_token?: string;
      prom_auth_user?: string;
      prom_auth_pass?: string;
      prom_insecure_tls?: boolean;
      custom_metrics?: PromCustomMetricSpec[];
    },
  ) =>
    request<{ host: HostDetailResponse['host'] }>(`/api/v1/hosts/${encodeURIComponent(id)}`, {
      method: 'PATCH',
      body: JSON.stringify(payload),
    }),

  testHostScrape: (payload: {
    host_id?: string;
    scrape_url: string;
    proxy_url?: string;
    use_default_proxy?: boolean;
    timeout_sec?: number;
    prom_auth_type?: PromAuthType;
    prom_auth_token?: string;
    prom_auth_user?: string;
    prom_auth_pass?: string;
    prom_insecure_tls?: boolean;
    router_role?: string;
  }) =>
    request<TestScrapeResult>('/api/v1/hosts/test-scrape', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),

  testHostPull: (payload: {
    host_id?: string;
    pull_url: string;
    token?: string;
    proxy_url?: string;
    use_default_proxy?: boolean;
    timeout_sec?: number;
  }) =>
    request<TestPullResult>('/api/v1/hosts/test-pull', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),

  scrapeHostNow: (id: string) =>
    request<{ ok: boolean; router_snapshot?: RouterSnapshot }>(
      `/api/v1/hosts/${encodeURIComponent(id)}/scrape`,
      { method: 'POST' },
    ),

  deleteHost: (id: string) =>
    request<{ ok: boolean }>(`/api/v1/hosts/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    }),

  rotateHostToken: (id: string) =>
    request<{
      token: string;
      install_command: string;
      binary_command: string;
      powershell_command: string;
      pull_command?: string;
    }>(`/api/v1/hosts/${encodeURIComponent(id)}/rotate-token`, {
      method: 'POST',
    }),

  getHostMetrics: (
    id: string,
    opts: { range?: TimeRangePreset; from?: number; to?: number; resolution?: string },
  ) => {
    const params = new URLSearchParams();
    if (opts.from && opts.to) {
      params.set('from', String(Math.floor(opts.from)));
      params.set('to', String(Math.floor(opts.to)));
    } else if (opts.range) {
      params.set('range', opts.range);
    }
    if (opts.resolution) {
      params.set('resolution', opts.resolution);
    }
    return request<HostMetricsResponse>(
      `/api/v1/hosts/${encodeURIComponent(id)}/metrics?${params.toString()}`,
    );
  },

  getContainerMetrics: (
    hostId: string,
    containerId: string,
    opts: { range?: TimeRangePreset; from?: number; to?: number },
  ) => {
    const params = new URLSearchParams();
    if (opts.from && opts.to) {
      params.set('from', String(Math.floor(opts.from)));
      params.set('to', String(Math.floor(opts.to)));
    } else if (opts.range) {
      params.set('range', opts.range);
    }
    return request<ContainerMetricsResponse>(
      `/api/v1/hosts/${encodeURIComponent(hostId)}/containers/${encodeURIComponent(containerId)}/metrics?${params.toString()}`,
    );
  },

  // ---- Phase 2: Uptime & SSL Monitors ----

  listMonitors: () => request<MonitorsListResponse>('/api/v1/monitors'),

  createMonitor: (payload: {
    name: string;
    type: MonitorType;
    target: string;
    group_name?: string;
    tags?: string[];
    enabled?: boolean;
    interval_sec?: number;
    timeout_sec?: number;
    retry_count?: number;
    failure_threshold?: number;
    recovery_threshold?: number;
    proxy_url?: string;
    use_default_proxy?: boolean;
    config?: MonitorConfig;
  }) =>
    request<{ monitor: Monitor }>('/api/v1/monitors', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),

  getMonitor: (id: string) =>
    request<MonitorDetailResponse>(`/api/v1/monitors/${encodeURIComponent(id)}`),

  updateMonitor: (
    id: string,
    payload: {
      name?: string;
      type?: MonitorType;
      target?: string;
      group_name?: string;
      tags?: string[];
      enabled?: boolean;
      interval_sec?: number;
      timeout_sec?: number;
      retry_count?: number;
      failure_threshold?: number;
      recovery_threshold?: number;
      proxy_url?: string;
      use_default_proxy?: boolean;
      config?: MonitorConfig;
    },
  ) =>
    request<{ monitor: Monitor }>(`/api/v1/monitors/${encodeURIComponent(id)}`, {
      method: 'PATCH',
      body: JSON.stringify(payload),
    }),

  deleteMonitor: (id: string) =>
    request<{ ok: boolean }>(`/api/v1/monitors/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    }),

  getMonitorResults: (id: string, range: MonitorTimeRange = '24h') =>
    request<MonitorResultsResponse>(
      `/api/v1/monitors/${encodeURIComponent(id)}/results?range=${encodeURIComponent(range)}`,
    ),

  checkMonitorNow: (id: string) =>
    request<{ monitor: Monitor; result: MonitorResult }>(
      `/api/v1/monitors/${encodeURIComponent(id)}/check`,
      { method: 'POST' },
    ),

  testMonitor: (payload: {
    monitor_id?: string;
    type: MonitorType;
    target: string;
    timeout_sec?: number;
    proxy_url?: string;
    use_default_proxy?: boolean;
    config?: MonitorConfig;
  }) =>
    request<{ outcome: ProbeOutcome }>('/api/v1/monitors/test', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),

  // ---- Phase 4: Incidents & Alerting ----

  getIncidentSummary: () => request<{ summary: IncidentSummary }>('/api/v1/incidents/summary'),

  listIncidents: (opts?: {
    status?: string;
    severity?: string;
    entity_type?: string;
    entity_id?: string;
    limit?: number;
  }) => {
    const params = new URLSearchParams();
    if (opts?.status) params.set('status', opts.status);
    if (opts?.severity) params.set('severity', opts.severity);
    if (opts?.entity_type) params.set('entity_type', opts.entity_type);
    if (opts?.entity_id) params.set('entity_id', opts.entity_id);
    if (opts?.limit) params.set('limit', String(opts.limit));
    const qs = params.toString();
    return request<IncidentsListResponse>(`/api/v1/incidents${qs ? `?${qs}` : ''}`);
  },

  getIncident: (id: string) =>
    request<IncidentDetailResponse>(`/api/v1/incidents/${encodeURIComponent(id)}`),

  ackIncident: (id: string, comment = '') =>
    request<{ incident: Incident; changed: boolean; events: IncidentEvent[] }>(
      `/api/v1/incidents/${encodeURIComponent(id)}/ack`,
      { method: 'POST', body: JSON.stringify({ comment }) },
    ),

  resolveIncident: (id: string, message = '') =>
    request<{ incident: Incident; events: IncidentEvent[] }>(
      `/api/v1/incidents/${encodeURIComponent(id)}/resolve`,
      { method: 'POST', body: JSON.stringify({ message }) },
    ),

  addIncidentComment: (id: string, message: string) =>
    request<{ event: IncidentEvent }>(
      `/api/v1/incidents/${encodeURIComponent(id)}/comments`,
      { method: 'POST', body: JSON.stringify({ message }) },
    ),

  listAlertRules: () => request<{ rules: AlertRule[] }>('/api/v1/alert-rules'),

  createAlertRule: (payload: {
    name: string;
    enabled?: boolean;
    rule_type: AlertRuleType;
    scope?: AlertRuleScope;
    severity: AlertSeverity;
    threshold?: number;
    duration_sec?: number;
    channel_ids?: string[];
  }) =>
    request<{ rule: AlertRule }>('/api/v1/alert-rules', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),

  updateAlertRule: (
    id: string,
    payload: {
      name?: string;
      enabled?: boolean;
      scope?: AlertRuleScope;
      severity?: AlertSeverity;
      threshold?: number;
      duration_sec?: number;
      channel_ids?: string[];
    },
  ) =>
    request<{ rule: AlertRule }>(`/api/v1/alert-rules/${encodeURIComponent(id)}`, {
      method: 'PATCH',
      body: JSON.stringify(payload),
    }),

  deleteAlertRule: (id: string) =>
    request<{ ok: boolean }>(`/api/v1/alert-rules/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    }),

  listAlertChannels: () => request<ChannelsListResponse>('/api/v1/alert-channels'),

  createAlertChannel: (payload: {
    name: string;
    type: ChannelType;
    enabled?: boolean;
    notify_on_resolve?: boolean;
    min_severity?: AlertSeverity;
    config: Record<string, unknown>;
    proxy_url?: string;
    use_default_proxy?: boolean;
  }) =>
    request<{ channel: NotificationChannel }>('/api/v1/alert-channels', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),

  updateAlertChannel: (
    id: string,
    payload: {
      name?: string;
      enabled?: boolean;
      notify_on_resolve?: boolean;
      min_severity?: AlertSeverity;
      config?: Record<string, unknown>;
      proxy_url?: string;
      use_default_proxy?: boolean;
    },
  ) =>
    request<{ channel: NotificationChannel }>(
      `/api/v1/alert-channels/${encodeURIComponent(id)}`,
      { method: 'PATCH', body: JSON.stringify(payload) },
    ),

  deleteAlertChannel: (id: string) =>
    request<{ ok: boolean }>(`/api/v1/alert-channels/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    }),

  testAlertChannel: (id: string) =>
    request<{ ok: boolean; error?: string; channel: NotificationChannel }>(
      `/api/v1/alert-channels/${encodeURIComponent(id)}/test`,
      { method: 'POST' },
    ),

  listSilences: (activeOnly = false) =>
    request<{ silences: Silence[] }>(`/api/v1/silences${activeOnly ? '?active=true' : ''}`),

  createSilence: (payload: {
    name?: string;
    entity_type?: string;
    entity_id?: string;
    rule_id?: string;
    duration_minutes?: number;
    starts_at?: number;
    ends_at?: number;
    comment?: string;
  }) =>
    request<{ silence: Silence }>('/api/v1/silences', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),

  deleteSilence: (id: string) =>
    request<{ ok: boolean }>(`/api/v1/silences/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    }),

  getSettings: () => request<{ notify_lang: 'zh-CN' | 'en-US' }>('/api/v1/settings'),

  updateSettings: (payload: { notify_lang: 'zh-CN' | 'en-US' }) =>
    request<{ notify_lang: 'zh-CN' | 'en-US' }>('/api/v1/settings', {
      method: 'PATCH',
      body: JSON.stringify(payload),
    }),

  // ---- Operations & Traffic Reports ----

  getReportPreview: (opts: {
    preset: ReportPreset;
    from?: number;
    to?: number;
    scope: ReportScope;
    hostIds?: string[];
    lang: 'zh-CN' | 'en-US';
  }) => {
    const params = new URLSearchParams();
    params.set('preset', opts.preset);
    if (opts.preset === 'custom' && opts.from && opts.to) {
      params.set('from', String(opts.from));
      params.set('to', String(opts.to));
    }
    params.set('scope', opts.scope);
    if (opts.scope === 'custom' && opts.hostIds && opts.hostIds.length > 0) {
      params.set('host_ids', opts.hostIds.join(','));
    }
    params.set('lang', opts.lang);
    return request<ReportPreviewData>(`/api/v1/reports/preview?${params.toString()}`);
  },

  buildReportExportURL: (opts: {
    preset: ReportPreset;
    from?: number;
    to?: number;
    scope: ReportScope;
    hostIds?: string[];
    lang: 'zh-CN' | 'en-US';
    format: ReportFormat;
    csvMode?: ReportCSVMode;
    inline?: boolean;
  }) => {
    const params = new URLSearchParams();
    params.set('preset', opts.preset);
    if (opts.preset === 'custom' && opts.from && opts.to) {
      params.set('from', String(opts.from));
      params.set('to', String(opts.to));
    }
    params.set('scope', opts.scope);
    if (opts.scope === 'custom' && opts.hostIds && opts.hostIds.length > 0) {
      params.set('host_ids', opts.hostIds.join(','));
    }
    params.set('lang', opts.lang);
    params.set('format', opts.format);
    if (opts.format === 'csv' && opts.csvMode) {
      params.set('csv_mode', opts.csvMode);
    }
    if (opts.inline) {
      params.set('inline', '1');
    }
    return `/api/v1/reports/export?${params.toString()}`;
  },
};

export function formatDurationSec(sec: number): string {
  if (!Number.isFinite(sec) || sec <= 0) return '0s';
  const s = Math.floor(sec);
  const d = Math.floor(s / 86400);
  const h = Math.floor((s % 86400) / 3600);
  const m = Math.floor((s % 3600) / 60);
  const rem = s % 60;
  if (d > 0) return `${d}d ${h}h`;
  if (h > 0) return `${h}h ${m}m`;
  if (m > 0) return `${m}m ${rem}s`;
  return `${rem}s`;
}

export function formatBytes(bytes: number, decimals = 1): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return '0 B';
  const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB', 'PiB'];
  const i = Math.min(Math.floor(Math.log(bytes) / Math.log(1024)), units.length - 1);
  const val = bytes / Math.pow(1024, i);
  return `${val.toFixed(i === 0 ? 0 : decimals)} ${units[i]}`;
}

export function formatBytesRate(bps: number): string {
  if (!Number.isFinite(bps) || bps <= 0) return '0 B/s';
  const units = ['B/s', 'KB/s', 'MB/s', 'GB/s'];
  const i = Math.min(Math.floor(Math.log(bps) / Math.log(1024)), units.length - 1);
  const val = bps / Math.pow(1024, i);
  return `${val.toFixed(i === 0 ? 0 : val >= 100 ? 0 : 1)} ${units[i]}`;
}

export function formatBitrate(bps: number): string {
  if (!Number.isFinite(bps) || bps <= 0) return '—';
  if (bps >= 1e9) return `${(bps / 1e9).toFixed(2)} Gbps`;
  if (bps >= 1e6) return `${(bps / 1e6).toFixed(1)} Mbps`;
  if (bps >= 1e3) return `${(bps / 1e3).toFixed(0)} Kbps`;
  return `${bps.toFixed(0)} bps`;
}

export function formatUptime(sec: number): string {
  if (!sec || sec <= 0) return '—';
  const days = Math.floor(sec / 86400);
  const hours = Math.floor((sec % 86400) / 3600);
  const mins = Math.floor((sec % 3600) / 60);
  if (days > 0) return `${days}d ${hours}h`;
  if (hours > 0) return `${hours}h ${mins}m`;
  return `${mins}m`;
}

export function formatRelativeTime(tsSec: number): string {
  if (!tsSec || tsSec <= 0) return 'Never';
  const diff = Math.max(0, Math.floor(Date.now() / 1000) - tsSec);
  if (diff < 5) return 'just now';
  if (diff < 60) return `${diff}s ago`;
  if (diff < 3600) return `${Math.floor(diff / 60)}m ago`;
  if (diff < 86400) return `${Math.floor(diff / 3600)}h ago`;
  return `${Math.floor(diff / 86400)}d ago`;
}

export function formatClock(tsSec: number, includeDate = false): string {
  const d = new Date(tsSec * 1000);
  const hh = String(d.getHours()).padStart(2, '0');
  const mm = String(d.getMinutes()).padStart(2, '0');
  const ss = String(d.getSeconds()).padStart(2, '0');
  if (!includeDate) return `${hh}:${mm}:${ss}`;
  const mo = String(d.getMonth() + 1).padStart(2, '0');
  const da = String(d.getDate()).padStart(2, '0');
  return `${mo}-${da} ${hh}:${mm}`;
}
