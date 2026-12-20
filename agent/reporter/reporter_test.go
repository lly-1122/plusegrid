package reporter

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/pulsegrid/pulsegrid/internal/ingest"
	"github.com/pulsegrid/pulsegrid/internal/store"
)

func TestReporterRingBufferAndRetry(t *testing.T) {
	var failFirst atomic.Bool
	failFirst.Store(true)
	var receivedCount atomic.Int32

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ingest/v1/metrics" {
			if failFirst.Load() {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			if r.Header.Get("Content-Encoding") != "gzip" {
				t.Errorf("expected gzip encoding")
			}
			gz, err := gzip.NewReader(r.Body)
			if err != nil {
				t.Errorf("gzip reader: %v", err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			defer gz.Close()
			var p ingest.MetricsPayload
			if err := json.NewDecoder(gz).Decode(&p); err != nil {
				t.Errorf("decode payload: %v", err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			receivedCount.Add(int32(len(p.Metrics)))
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(`{"ok":true}`))
			return
		}
		if r.URL.Path == "/ingest/v1/heartbeat" {
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(ingest.HeartbeatResponse{
				OK:         true,
				ConfigETag: "etag-v2",
				ConfigUpdate: &store.HostConfig{
					IntervalSec:   10,
					DockerEnabled: false,
				},
			})
		}
	}))
	defer ts.Close()

	// Capacity 3 -> adding 4 points keeps latest 3
	c := NewClient(ts.URL, "pg_host_test", 3)
	for i := 1; i <= 4; i++ {
		c.Enqueue(store.HostMetricPoint{TS: int64(i * 10), CPUPct: float64(i * 10)})
	}
	if c.BufferedLen() != 3 {
		t.Fatalf("expected ring buffer capped at 3, got %d", c.BufferedLen())
	}

	// First flush fails -> buffer retains all 3 points
	if err := c.FlushMetrics(context.Background(), nil, nil, false); err == nil {
		t.Fatalf("expected error while server returns 503")
	}
	if c.BufferedLen() != 3 {
		t.Fatalf("expected buffer to retain 3 points after failure, got %d", c.BufferedLen())
	}

	// Server recovers -> second flush delivers all 3 and empties buffer
	failFirst.Store(false)
	if err := c.FlushMetrics(context.Background(), nil, nil, false); err != nil {
		t.Fatalf("FlushMetrics retry failed: %v", err)
	}
	if c.BufferedLen() != 0 || receivedCount.Load() != 3 {
		t.Fatalf("expected 0 buffered & 3 received, got buf=%d rx=%d", c.BufferedLen(), receivedCount.Load())
	}

	// Heartbeat receives config update
	upd, err := c.SendHeartbeat(context.Background(), nil)
	if err != nil || upd == nil || upd.IntervalSec != 10 || upd.DockerEnabled {
		t.Fatalf("unexpected heartbeat config update: upd=%+v err=%v", upd, err)
	}
}
