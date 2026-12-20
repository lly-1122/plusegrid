# PulseGrid

Lightweight, single-binary Go monitoring & observability platform for Linux, Windows, VPS, and Docker hosts.

## Phase 1 Features (Implemented)

- **Single-Binary Server (`pulsegrid-server`)**: Embeds the React 19 + Tailwind CSS v4 frontend via `go:embed`, backed by pure-Go SQLite WAL (`modernc.org/sqlite`, zero CGO).
- **Automatic Downsampling & Retention**: Raw 15s samples (48h) automatically roll up into 5m buckets (`avg / max / p95`, 30d) and 1h buckets (365d), with automatic query resolution routing.
- **Hardened Security Baseline**:
  - Admin auth with `scrypt` password hashing, progressive login lockout (`3 -> 30s`, `6 -> 5m`, `10+ -> 30m`), and revocable `HttpOnly` session cookies.
  - Host tokens stored strictly as SHA-256 hashes, verified in constant time, with server-side `host_id` override.
  - Dual-layer O(1) LRU rate limiting (IP + Token), Gzip bomb size caps, and 2000-item batch ceiling.
- **Cross-Platform Go Agent (`pulsegrid-agent`)**:
  - Collects CPU, Memory/Swap, Disk Usage & I/O, Network Rx/Tx, Load Average, Processes, and live Docker container stats directly via `/var/run/docker.sock` (zero Docker SDK bloat).
  - Bounded local ring buffer for offline resilience, Gzip HTTP/2 batching, and 30s heartbeat hot-config sync (strictly read-only; no shell execution channel).
  - One-line Linux `systemd` installer (`/install.sh?token=...`) and standalone Linux/Windows binary support.
- **Modern UI (Better Stack Dark + Beszel Light)**:
  - 5-second top fleet health summary, high-density Table / Card view toggle with inline CPU/Mem/Disk progress bars, live SSE updates.
  - Host detail dashboard with 6 native SVG charts featuring **synchronized crosshair** and **click-drag brush zoom**, plus expandable per-container historical charts.

## Quick Start

```bash
# Build frontend + single binaries
make all

# Run server (single binary, zero external DB)
PG_LISTEN_ADDR=:8090 PG_ADMIN_PASS='CHANGE_ME_ADMIN_PASSWORD' ./bin/pulsegrid-server

# Run agent on any host
./bin/pulsegrid-agent-linux-amd64 --server http://127.0.0.1:8090 --token <pg_host_token>
```

## Key Environment Variables

| Variable | Default | Description |
| :--- | :--- | :--- |
| `PG_LISTEN_ADDR` | `:8080` | HTTP listen address |
| `PG_DATA_DIR` | `./data` | Data directory (SQLite DB + optional `downloads/` agent binaries) |
| `PG_PUBLIC_URL` | *(inferred)* | External server URL for one-line install commands |
| `PG_ADMIN_USER` | `admin` | Initial admin username |
| `PG_ADMIN_PASS` | *(auto-generated)* | Initial admin password (logged once on first start if unset) |
| `PG_OFFLINE_AFTER` | `90s` | Duration without heartbeat/metrics before marking a host offline |
| `PG_COOKIE_SECURE` | `false` | Set `true` behind HTTPS |
