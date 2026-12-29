package host

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/pulsegrid/pulsegrid/internal/config"
	"github.com/pulsegrid/pulsegrid/internal/promscrape"
	"github.com/pulsegrid/pulsegrid/internal/store"
)

func TestPromAuthSanitizationPatchProtectionAndCustomSeries(t *testing.T) {
	metricsHits := 0
	exporter := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer top-secret-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		metricsHits++
		_, _ = w.Write([]byte(`
# HELP service_queue_len Pending jobs
# TYPE service_queue_len gauge
service_queue_len 42
process_resident_memory_bytes 67108864
`))
	}))
	defer exporter.Close()

	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	h := NewHandler(st, config.Config{}, nil)
	sc := promscrape.NewScheduler(st, promscrape.Options{})
	h.SetPromScraper(sc)

	// 1. Create Prometheus app target with Bearer auth + custom metric
	createBody := `{
		"name": "worker-metrics",
		"source_type": "prometheus",
		"scrape_url": "` + exporter.URL + `/metrics",
		"prom_kind": "app",
		"prom_auth_type": "bearer",
		"prom_auth_token": "top-secret-token",
		"custom_metrics": [
			{"metric": "service_queue_len", "display_name": "Queue Length", "unit": "jobs", "kind": "gauge"}
		]
	}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/hosts", bytes.NewBufferString(createBody))
	rec := httptest.NewRecorder()
	h.HandleCreate(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "top-secret-token") {
		t.Fatalf("API response leaked raw prom_auth_token: %s", rec.Body.String())
	}

	var createResp struct {
		Host store.Host `json:"host"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &createResp); err != nil {
		t.Fatalf("decode create response: %v", err)
	}
	if !createResp.Host.Config.HasPromAuth || createResp.Host.Config.PromKind != "app" {
		t.Fatalf("unexpected created host config: %+v", createResp.Host.Config)
	}
	hostID := createResp.Host.ID

	// 2. PATCH editing name & echoing "***" placeholder must NOT clobber stored token
	patchBody := `{"name": "worker-metrics-renamed", "prom_auth_token": "***"}`
	pReq := httptest.NewRequest(http.MethodPatch, "/api/v1/hosts/"+hostID, bytes.NewBufferString(patchBody))
	pReq.SetPathValue("id", hostID)
	pRec := httptest.NewRecorder()
	h.HandleUpdate(pRec, pReq)
	if pRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on PATCH, got %d: %s", pRec.Code, pRec.Body.String())
	}
	stored, err := st.GetHostByID(context.Background(), hostID)
	if err != nil {
		t.Fatalf("get stored host: %v", err)
	}
	if stored.Config.PromAuthToken != "top-secret-token" {
		t.Fatalf("PATCH clobbered stored prom_auth_token: got %q", stored.Config.PromAuthToken)
	}

	// 3. TestScrape with host_id reuses stored Bearer token seamlessly
	tsBody := `{"host_id": "` + hostID + `", "scrape_url": "` + exporter.URL + `/metrics"}`
	tsReq := httptest.NewRequest(http.MethodPost, "/api/v1/hosts/test-scrape", bytes.NewBufferString(tsBody))
	tsRec := httptest.NewRecorder()
	h.HandleTestScrape(tsRec, tsReq)
	if tsRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on test-scrape, got %d: %s", tsRec.Code, tsRec.Body.String())
	}
	var tsResp promscrape.TestScrapeResult
	if err := json.Unmarshal(tsRec.Body.Bytes(), &tsResp); err != nil {
		t.Fatalf("decode test-scrape: %v", err)
	}
	if !tsResp.OK || tsResp.DetectedPromKind != "app" {
		t.Fatalf("expected OK app test-scrape using stored token, got %+v", tsResp)
	}

	// 4. Synchronous scrape writes custom metric and GET /metrics returns custom_series
	if _, err := sc.ScrapeHostNow(context.Background(), hostID); err != nil {
		t.Fatalf("ScrapeHostNow failed: %v", err)
	}
	mReq := httptest.NewRequest(http.MethodGet, "/api/v1/hosts/"+hostID+"/metrics?range=1h", nil)
	mReq.SetPathValue("id", hostID)
	mRec := httptest.NewRecorder()
	h.HandleMetrics(mRec, mReq)
	if mRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on metrics, got %d: %s", mRec.Code, mRec.Body.String())
	}
	var mResp struct {
		CustomSeries []store.PromCustomSeries `json:"custom_series"`
	}
	if err := json.Unmarshal(mRec.Body.Bytes(), &mResp); err != nil {
		t.Fatalf("decode metrics: %v", err)
	}
	if len(mResp.CustomSeries) != 1 || len(mResp.CustomSeries[0].Points) == 0 || mResp.CustomSeries[0].Points[0].Value != 42 {
		t.Fatalf("unexpected custom_series: %+v", mResp.CustomSeries)
	}
}
