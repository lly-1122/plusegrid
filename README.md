# PulseGrid

Lightweight, single-binary Go infrastructure & observability platform for Linux, Windows, Docker hosts, network gateways/APs, and Uptime/TLS probes.

## Key Features (`v1.1.1`)

- **Single-Binary Server (`pulsegrid-server`)**: Embeds the React 19 + Tailwind CSS v4 frontend via `go:embed`, backed by pure-Go SQLite WAL (`modernc.org/sqlite`, zero CGO) and real-time Server-Sent Events (SSE).
- **Unified Overview & Request-Path Topology**:
  - Live interactive SVG topology linking **WAN → Gateway → AP / Hosts & Containers → Probes**, with click-through inspection.
  - Prioritized **Needs Attention** queue combining active alerts with proactive health risks (offline nodes, exited containers, high Conntrack/disk/memory, expiring certificates, paused probes).
  - Three-layer health cards (Network / Compute / Service) and a **24-hour correlated status timeline** to spot simultaneous router/host outages at a glance.
- **Hosts & Docker (`pulsegrid-agent`)**:
  - Cross-platform Go agent (Linux amd64/arm64, Windows amd64) collecting CPU, Memory/Swap, Disk Usage & I/O, Network Rx/Tx, Load Average, Processes, and live Docker container stats via `/var/run/docker.sock`.
  - Automatic downsampling & retention: 15s raw (48h) → 5m (`avg / max / p95`, 30d) → 1h (365d).
  - 6 synchronized SVG charts with crosshair sync and click-drag brush zoom, plus one-line Linux `systemd` (`/install.sh`) and Windows PowerShell deploy commands.
- **Database & oGRAC Monitoring (`pulsegrid-agent` + `/api/v1/databases`)**:
  - Read-only openGauss / oGRAC telemetry collection via `--db-mode auto|off|opengauss|ograc|both`, including runtime metrics, cluster/CMS/DSS state, and configuration/runtime parameter drift detection.
  - Built-in database health alert rules, snapshot history, and dedicated `/api/v1/databases` summary/detail/metrics APIs.
- **Passive Agent Pull Mode**:
  - `pulsegrid-agent --listen :9109 --token <pg_host_token>` exposes an authenticated `/pull/v1/snapshot` endpoint; `pulsegrid-server` pulls snapshots on a schedule directly or through SOCKS5/HTTP proxies.
  - Pull requests are signed with HMAC-SHA256 using the stored token hash, so the server does not need to keep plaintext agent tokens in SQLite.
- **Network Devices (Prometheus Pull)**:
  - Native Prometheus scraper for OpenWrt gateways and wireless APs: per-core SoftIRQ, Conntrack watermark, WAN/LAN throughput, Wi-Fi radio & station signal metrics, and optional campus/anti-detection guard health checks.
- **Uptime & SSL Probes**:
  - HTTP/HTTPS, TCP port, and TLS certificate expiry monitoring with per-target or default outbound **SOCKS5 / SOCKS5h / HTTP proxy** support and optional `insecure_skip_verify` for self-signed internal TLS services.
- **Incidents, Alerting & Reports**:
  - Built-in rules for hosts, containers, routers, and probes with duration debounce, deduplication, auto-resolve, MTTR tracking, frozen fault snapshots, and 1-click silences.
  - Pure-HTTP notification channels (**Webhook / Telegram / DingTalk / WeCom / Feishu**) with proxy reuse, credential masking, and bilingual Chinese/English alert templates.
  - Operations & traffic audit report generator with live preview and **HTML (print-to-PDF) / Markdown / CSV** export.
- **Console Experience & Security**:
  - Refreshed paper-ink console design system with command palette, responsive menus/modals, health gauges, trend charts, and shared UI primitives.
  - Harbor Blue Dark & Light dual themes, full **简体中文 / English** i18n, split-panel topology login page, and Cloudflare-style collapsible sidebar (`Ctrl+B` / `⌘B`).
  - `scrypt` password hashing, progressive login lockout, revocable `HttpOnly` session cookies, SHA-256 hashed host tokens, and IP/Token rate limiting.

## Quick Start

```bash
# Build frontend + single binaries
make all

# Run server (single binary, zero external DB)
PG_LISTEN_ADDR=:8090 PG_ADMIN_PASS='CHANGE_ME_ADMIN_PASSWORD' ./bin/pulsegrid-server

# Run agent on Linux / Windows
./bin/pulsegrid-agent-linux-amd64 --server http://127.0.0.1:8090 --token <pg_host_token>

# Run agent in passive pull mode (server pulls from agent)
./bin/pulsegrid-agent --listen :9109 --token <pg_host_token> --db-mode auto
```

Or build and run via Docker Compose (`deploy/docker-compose.yml`):

```bash
cd deploy && PG_ADMIN_PASS='CHANGE_ME_ADMIN_PASSWORD' docker compose up -d --build
```

## Key Environment Variables

| Variable | Default | Description |
| :--- | :--- | :--- |
| `PG_LISTEN_ADDR` | `:8080` | HTTP listen address |
| `PG_DATA_DIR` | `./data` | Data directory (SQLite DB + optional `downloads/` agent binaries) |
| `PG_PUBLIC_URL` | *(inferred)* | External URL for agent install scripts and alert card links |
| `PG_ADMIN_USER` | `admin` | Initial admin username |
| `PG_ADMIN_PASS` | *(auto-generated)* | Initial admin password (logged once on first start if unset) |
| `PG_DEFAULT_PROXY_URL` | *(empty)* | Optional default outbound proxy (`socks5://`, `socks5h://`, `http://`) for probes & notifications |
| `PG_NOTIFY_LANG` | `zh-CN` | Default outbound alert card language (`zh-CN` or `en-US`, also configurable in UI Settings) |
| `PG_OFFLINE_AFTER` | `90s` | Duration without heartbeat/metrics before marking a host offline |
| `PG_COOKIE_SECURE` | `false` | Set `true` when served behind HTTPS |

## Database Monitoring Variables (`pulsegrid-agent`)

| Variable | Default | Description |
| :--- | :--- | :--- |
| `PG_DB_MODE` | `auto` | Database collection mode: `auto`, `off`, `opengauss`, `ograc`, or `both` |
| `PG_DB_HOST` | *(local socket)* | openGauss socket directory or host |
| `PG_DB_PORT` | `0` | openGauss port (`0` = auto-detect or `5432`) |
| `PG_DB_USER` | *(empty)* | openGauss monitoring user |
| `PG_DB_PASSWORD` | *(empty)* | openGauss password, read from the environment |
| `PG_DB_NAME` | `postgres` | openGauss database name |
| `PG_OGRAC_CONN` | `/ as sysdba` | oGRAC `ogsql`/`ctsql` connection arguments |
