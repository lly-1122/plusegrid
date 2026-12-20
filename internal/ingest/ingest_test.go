package ingest

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pulsegrid/pulsegrid/internal/config"
	"github.com/pulsegrid/pulsegrid/internal/security"
	"github.com/pulsegrid/pulsegrid/internal/store"
)

func setupIngestTest(t *testing.T) (*store.Store, *Gateway, store.Host, string) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "ingest.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	rawTok, tokHash, err := security.GenerateToken("pg_host_")
	if err != nil {
		t.Fatalf("GenerateToken: %v", err)
	}
	h, err := st.CreateHost(context.Background(), store.Host{
		ID:        "real-host-id",
		Name:      "node-1",
		TokenHash: tokHash,
		Config:    store.DefaultHostConfig(),
	})
	if err != nil {
		t.Fatalf("CreateHost: %v", err)
	}

	cfg := config.Config{
		TrustProxy:       true,
		IngestMaxBytes:   64 * 1024, // 64 KiB for gzip bomb test
		IngestRatePerMin: 300,
		IngestIPPerMin:   600,
	}
	gw := NewGateway(st, cfg, nil, nil)
	return st, gw, h, rawTok
}

func gzipBytes(t *testing.T, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	if _, err := gz.Write(data); err != nil {
		t.Fatalf("gzip write: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}
	return buf.Bytes()
}

func TestIngestGzipAndForceHostIDOverride(t *testing.T) {
	st, gw, h, rawTok := setupIngestTest(t)

	payload := MetricsPayload{
		HostID: "spoofed-host-id", // must be ignored & overridden
		Meta: &store.HostMetaUpdate{
			Hostname:     "real-box",
			OS:           "linux",
			Arch:         "amd64",
			AgentVersion: "v0.1.0-phase1",
		},
		Metrics: []store.HostMetricPoint{
			{
				HostID: "spoofed-host-id",
				TS:     time.Now().Unix(),
				CPUPct: 22.5,
				MemPct: 45.0,
			},
		},
	}
	raw, _ := json.Marshal(payload)
	gzBody := gzipBytes(t, raw)

	req := httptest.NewRequest(http.MethodPost, "/ingest/v1/metrics", bytes.NewReader(gzBody))
	req.Header.Set("Authorization", "Bearer "+rawTok)
	req.Header.Set("Content-Encoding", "gzip")
	req.RemoteAddr = "192.168.1.50:4321"
	rec := httptest.NewRecorder()

	gw.HandleMetrics(rec, req)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("expected 202, got %d: %s", rec.Code, rec.Body.String())
	}

	ov, err := st.GetHostOverview(context.Background(), h.ID, time.Now(), 90*time.Second)
	if err != nil {
		t.Fatalf("GetHostOverview: %v", err)
	}
	if ov.Latest == nil || ov.Latest.CPUPct != 22.5 {
		t.Fatalf("expected metric stored under real host id, got %+v", ov.Latest)
	}
	if ov.Hostname != "real-box" {
		t.Fatalf("expected hostname real-box, got %q", ov.Hostname)
	}
}

func TestIngestGzipBombRejected(t *testing.T) {
	_, gw, _, rawTok := setupIngestTest(t)

	// Highly compressible payload: 200 KiB of spaces compresses to < 1 KiB, exceeds 64 KiB decompressed limit
	huge := []byte(`{"metrics":[{"cpu_pct":1}],"pad":"` + strings.Repeat("A", 200*1024) + `"}`)
	gzBody := gzipBytes(t, huge)
	if len(gzBody) >= 64*1024 {
		t.Fatalf("expected compressed size < 64KiB, got %d", len(gzBody))
	}

	req := httptest.NewRequest(http.MethodPost, "/ingest/v1/metrics", bytes.NewReader(gzBody))
	req.Header.Set("Authorization", "Bearer "+rawTok)
	req.Header.Set("Content-Encoding", "gzip")
	req.RemoteAddr = "192.168.1.51:4321"
	rec := httptest.NewRecorder()

	gw.HandleMetrics(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 for gzip bomb, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestIngestAuthAndBatchCap(t *testing.T) {
	_, gw, _, rawTok := setupIngestTest(t)

	// Missing auth -> 401
	reqNoAuth := httptest.NewRequest(http.MethodPost, "/ingest/v1/metrics", strings.NewReader(`{"metrics":[]}`))
	recNoAuth := httptest.NewRecorder()
	gw.HandleMetrics(recNoAuth, reqNoAuth)
	if recNoAuth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", recNoAuth.Code)
	}

	// > 2000 items -> 413
	pts := make([]store.HostMetricPoint, MaxBatchItems+1)
	raw, _ := json.Marshal(MetricsPayload{Metrics: pts})
	// Compress so wire size < 64 KiB while item count > 2000
	gzBody := gzipBytes(t, raw)
	// Note: decompressed size of 2001 items will also exceed 64KiB here; raise limit to isolate batch cap check
	gw.cfg.IngestMaxBytes = 4 * 1024 * 1024
	reqCap := httptest.NewRequest(http.MethodPost, "/ingest/v1/metrics", bytes.NewReader(gzBody))
	reqCap.Header.Set("Authorization", "Bearer "+rawTok)
	reqCap.Header.Set("Content-Encoding", "gzip")
	recCap := httptest.NewRecorder()
	gw.HandleMetrics(recCap, reqCap)
	if recCap.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 for >2000 batch items, got %d: %s", recCap.Code, recCap.Body.String())
	}
}

func TestHeartbeatHotConfigSync(t *testing.T) {
	_, gw, h, rawTok := setupIngestTest(t)

	// Stale etag -> returns ConfigUpdate
	body1, _ := json.Marshal(HeartbeatPayload{AgentVersion: "v0.1.0", ConfigETag: "old-etag"})
	req1 := httptest.NewRequest(http.MethodPost, "/ingest/v1/heartbeat", bytes.NewReader(body1))
	req1.Header.Set("Authorization", "Bearer "+rawTok)
	rec1 := httptest.NewRecorder()
	gw.HandleHeartbeat(rec1, req1)
	if rec1.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec1.Code)
	}
	var resp1 HeartbeatResponse
	if err := json.Unmarshal(rec1.Body.Bytes(), &resp1); err != nil {
		t.Fatalf("decode resp1: %v", err)
	}
	if resp1.ConfigUpdate == nil || resp1.ConfigETag != h.ConfigETag {
		t.Fatalf("expected ConfigUpdate with etag %q, got %+v", h.ConfigETag, resp1)
	}

	// Matching etag -> omits ConfigUpdate
	body2, _ := json.Marshal(HeartbeatPayload{AgentVersion: "v0.1.0", ConfigETag: h.ConfigETag})
	req2 := httptest.NewRequest(http.MethodPost, "/ingest/v1/heartbeat", bytes.NewReader(body2))
	req2.Header.Set("Authorization", "Bearer "+rawTok)
	rec2 := httptest.NewRecorder()
	gw.HandleHeartbeat(rec2, req2)
	var resp2 HeartbeatResponse
	_ = json.Unmarshal(rec2.Body.Bytes(), &resp2)
	if resp2.ConfigUpdate != nil {
		t.Fatalf("expected nil ConfigUpdate when etag matches")
	}
}
