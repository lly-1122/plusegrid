package host

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/pulsegrid/pulsegrid/internal/store"
)

func TestRenderInstallScriptSecurityAndContent(t *testing.T) {
	script, err := RenderInstallScript("https://pg.example.com", "pg_host_abcdef1234567890")
	if err != nil {
		t.Fatalf("RenderInstallScript valid token: %v", err)
	}
	if !strings.Contains(script, "SERVER_URL='https://pg.example.com'") {
		t.Fatalf("missing server url in script")
	}
	if !strings.Contains(script, "AGENT_TOKEN='pg_host_abcdef1234567890'") {
		t.Fatalf("missing token in script")
	}
	if !strings.Contains(script, "systemctl enable --now pulsegrid-agent") {
		t.Fatalf("missing systemd setup in script")
	}

	// Reject shell metacharacters in token
	badTokens := []string{
		"short",
		"pg_host_abc';rm -rf /",
		"pg_host_abc$(whoami)",
		"pg_host_abc\necho pwn",
	}
	for _, tok := range badTokens {
		if _, err := RenderInstallScript("https://pg.example.com", tok); err == nil {
			t.Fatalf("expected error for unsafe token %q", tok)
		}
	}
}

func TestBuildInstallCommands(t *testing.T) {
	linuxCurl, linuxDirect, windowsPS := BuildInstallCommands("http://192.0.2.10:8090/", "pg_host_abcdef1234567890")
	if linuxCurl != "curl -fsSL 'http://192.0.2.10:8090/install.sh?token=pg_host_abcdef1234567890' | sudo bash" {
		t.Fatalf("unexpected linuxCurl: %s", linuxCurl)
	}
	if linuxDirect != "./pulsegrid-agent --server 'http://192.0.2.10:8090' --token 'pg_host_abcdef1234567890'" {
		t.Fatalf("unexpected linuxDirect: %s", linuxDirect)
	}
	wantWin := "Invoke-WebRequest -UseBasicParsing -Uri 'http://192.0.2.10:8090/downloads/pulsegrid-agent-windows-amd64.exe' -OutFile '.\\pulsegrid-agent-windows-amd64.exe'; if ($?) { .\\pulsegrid-agent-windows-amd64.exe --server 'http://192.0.2.10:8090' --token 'pg_host_abcdef1234567890' }"
	if windowsPS != wantWin {
		t.Fatalf("unexpected windowsPS:\n got: %s\nwant: %s", windowsPS, wantWin)
	}
}

func TestInferPublicURL(t *testing.T) {
	req := httptest.NewRequest("GET", "http://internal:8080/install.sh", nil)
	req.Host = "192.0.2.10:8090"
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set("X-Forwarded-Host", "monitor.example.com")

	if got := InferPublicURL("https://explicit.example.com/", req, true); got != "https://explicit.example.com" {
		t.Fatalf("expected explicit URL, got %s", got)
	}
	if got := InferPublicURL("", req, true); got != "https://monitor.example.com" {
		t.Fatalf("expected forwarded URL, got %s", got)
	}
	if got := InferPublicURL("", req, false); got != "http://192.0.2.10:8090" {
		t.Fatalf("expected direct host when untrusted, got %s", got)
	}
}

func TestParseTimeRangeAndStats(t *testing.T) {
	req := httptest.NewRequest("GET", "/api/v1/hosts/h1/metrics?range=6h", nil)
	from, to := parseTimeRange(req)
	if to-from != 6*3600 {
		t.Fatalf("expected 6h span, got %d", to-from)
	}

	reqExplicit := httptest.NewRequest("GET", "/api/v1/hosts/h1/metrics?from=1700000000&to=1700001800", nil)
	from2, to2 := parseTimeRange(reqExplicit)
	if from2 != 1700000000 || to2 != 1700001800 {
		t.Fatalf("expected explicit window, got %d..%d", from2, to2)
	}

	stats := computeSeriesStats([]store.SeriesPoint{
		{CPUPct: 20, MemPct: 40, NetRxBPS: 100, NetTxBPS: 50},
		{CPUPct: 40, CPUMax: 65, MemPct: 60, NetRxBPS: 300, NetTxBPS: 200},
	})
	if stats.CPUAvg != 30 || stats.CPUMax != 65 || stats.MemAvg != 50 || stats.MemMax != 60 || stats.NetMax != 500 {
		t.Fatalf("unexpected stats: %+v", stats)
	}
}
