package host

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"
)

var safeTokenPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{16,128}$`)

// InferPublicURL determines the external base URL of pulsegrid-server.
func InferPublicURL(configured string, r *http.Request, trustProxy bool) string {
	if configured != "" {
		return strings.TrimRight(configured, "/")
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	if trustProxy {
		if proto := strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")); proto == "http" || proto == "https" {
			scheme = proto
		}
	}
	host := r.Host
	if trustProxy {
		if fh := strings.TrimSpace(r.Header.Get("X-Forwarded-Host")); fh != "" {
			host = fh
		}
	}
	return fmt.Sprintf("%s://%s", scheme, host)
}

// BuildInstallCommands generates copy-pasteable install commands for Linux systemd, standalone binary, and Windows.
func BuildInstallCommands(serverURL, rawToken string) (linuxCurl, linuxDirect, windowsPS string) {
	safeURL := strings.ReplaceAll(strings.TrimRight(serverURL, "/"), "'", "")
	safeToken := strings.ReplaceAll(rawToken, "'", "")
	linuxCurl = fmt.Sprintf("curl -fsSL '%s/install.sh?token=%s' | sudo bash", safeURL, safeToken)
	linuxDirect = fmt.Sprintf("./pulsegrid-agent --server '%s' --token '%s'", safeURL, safeToken)
	windowsPS = fmt.Sprintf(
		"Invoke-WebRequest -UseBasicParsing -Uri '%s/downloads/pulsegrid-agent-windows-amd64.exe' -OutFile '.\\pulsegrid-agent-windows-amd64.exe'; if ($?) { .\\pulsegrid-agent-windows-amd64.exe --server '%s' --token '%s' }",
		safeURL, safeURL, safeToken,
	)
	return linuxCurl, linuxDirect, windowsPS
}

// BuildPullAgentCommand generates a copy-pasteable startup command for passive Pull Mode (--listen).
func BuildPullAgentCommand(listenPort, rawToken string) string {
	safeToken := strings.ReplaceAll(rawToken, "'", "")
	port := strings.TrimSpace(listenPort)
	if port == "" {
		port = "9109"
	}
	if !strings.HasPrefix(port, ":") && !strings.Contains(port, ":") {
		port = ":" + port
	}
	return fmt.Sprintf("chmod +x ./pulsegrid-agent && ./pulsegrid-agent --listen '%s' --token '%s' --db-mode auto", port, safeToken)
}

// RenderInstallScript returns a hardened Linux systemd installation script for pulsegrid-agent.
func RenderInstallScript(serverURL, token string) (string, error) {
	if token != "" && !safeTokenPattern.MatchString(token) {
		return "", fmt.Errorf("invalid token format")
	}
	// Escape single quotes defensively in serverURL
	safeURL := strings.ReplaceAll(serverURL, "'", "")

	return fmt.Sprintf(`#!/usr/bin/env bash
set -euo pipefail

# PulseGrid Agent One-Line Installer (Linux systemd)
SERVER_URL='%s'
AGENT_TOKEN='%s'
INSTALL_BIN='/usr/local/bin/pulsegrid-agent'
CONFIG_DIR='/etc/pulsegrid'
ENV_FILE="${CONFIG_DIR}/agent.env"
SERVICE_FILE='/etc/systemd/system/pulsegrid-agent.service'

if [[ "${1:-}" == "--uninstall" ]]; then
  echo "[PulseGrid] Uninstalling pulsegrid-agent..."
  systemctl stop pulsegrid-agent 2>/dev/null || true
  systemctl disable pulsegrid-agent 2>/dev/null || true
  rm -f "${SERVICE_FILE}" "${INSTALL_BIN}"
  rm -rf "${CONFIG_DIR}"
  systemctl daemon-reload 2>/dev/null || true
  echo "[PulseGrid] Uninstalled."
  exit 0
fi

if [[ $EUID -ne 0 ]]; then
  echo "[PulseGrid] Please run as root (e.g., via sudo bash)." >&2
  exit 1
fi

if [[ -z "${AGENT_TOKEN}" ]]; then
  echo "[PulseGrid] Missing agent token." >&2
  exit 1
fi

OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
RAW_ARCH="$(uname -m)"
case "${RAW_ARCH}" in
  x86_64|amd64) ARCH="amd64" ;;
  aarch64|arm64) ARCH="arm64" ;;
  *)
    echo "[PulseGrid] Unsupported architecture: ${RAW_ARCH}" >&2
    exit 1
    ;;
esac

if [[ "${OS}" != "linux" ]]; then
  echo "[PulseGrid] This installer supports Linux systemd hosts (detected: ${OS})." >&2
  exit 1
fi

BIN_NAME="pulsegrid-agent-${OS}-${ARCH}"
DOWNLOAD_URL="${SERVER_URL}/downloads/${BIN_NAME}"

echo "[PulseGrid] Downloading ${BIN_NAME} from ${DOWNLOAD_URL}..."
TMP_BIN="$(mktemp)"
trap 'rm -f "${TMP_BIN}"' EXIT
curl -fsSL "${DOWNLOAD_URL}" -o "${TMP_BIN}"
chmod 0755 "${TMP_BIN}"
mv "${TMP_BIN}" "${INSTALL_BIN}"

mkdir -p "${CONFIG_DIR}"
chmod 0700 "${CONFIG_DIR}"
cat > "${ENV_FILE}" <<EOF
PG_SERVER_URL=${SERVER_URL}
PG_AGENT_TOKEN=${AGENT_TOKEN}
EOF
chmod 0600 "${ENV_FILE}"

cat > "${SERVICE_FILE}" <<EOF
[Unit]
Description=PulseGrid Monitoring Agent
After=network-online.target docker.service
Wants=network-online.target

[Service]
Type=simple
EnvironmentFile=${ENV_FILE}
ExecStart=${INSTALL_BIN}
Restart=always
RestartSec=5
LimitNOFILE=65536
NoNewPrivileges=true
ProtectSystem=strict
ProtectHome=read-only
PrivateTmp=true

[Install]
WantedBy=multi-user.target
EOF

systemctl daemon-reload
systemctl enable --now pulsegrid-agent
systemctl restart pulsegrid-agent

echo "[PulseGrid] pulsegrid-agent installed and started!"
systemctl --no-pager --lines=5 status pulsegrid-agent || true
`, safeURL, token), nil
}
