package reporter

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/pulsegrid/pulsegrid/internal/ingest"
	"github.com/pulsegrid/pulsegrid/internal/store"
	"github.com/pulsegrid/pulsegrid/internal/version"
)

// Client buffers host metrics locally and pushes Gzip-compressed batches & heartbeats to pulsegrid-server.
type Client struct {
	serverURL string
	token     string
	http      *http.Client

	mu      sync.Mutex
	maxBuf  int
	buf     []store.HostMetricPoint
	cfgETag string
}

// NewClient constructs a reporter client.
func NewClient(serverURL, token string, maxBuf int) *Client {
	if maxBuf <= 0 {
		maxBuf = 120
	}
	return &Client{
		serverURL: strings.TrimRight(strings.TrimSpace(serverURL), "/"),
		token:     strings.TrimSpace(token),
		http: &http.Client{
			Timeout: 15 * time.Second,
			Transport: &http.Transport{
				ForceAttemptHTTP2: true,
				MaxIdleConns:      4,
				IdleConnTimeout:   90 * time.Second,
			},
		},
		maxBuf: maxBuf,
		buf:    make([]store.HostMetricPoint, 0, maxBuf),
	}
}

// Enqueue adds a host metric point into the bounded ring buffer.
func (c *Client) Enqueue(pt store.HostMetricPoint) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.buf) >= c.maxBuf {
		copy(c.buf, c.buf[1:])
		c.buf[len(c.buf)-1] = pt
		return
	}
	c.buf = append(c.buf, pt)
}

// BufferedLen returns how many metric points are currently waiting to flush.
func (c *Client) BufferedLen() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.buf)
}

// FlushMetrics sends all buffered host metrics plus latest container snapshot using Gzip compression.
// If sending fails, buffered points remain queued for retry.
func (c *Client) FlushMetrics(ctx context.Context, meta *store.HostMetaUpdate, containers []store.ContainerMetric, hasContainers bool) error {
	return c.FlushMetricsWithDB(ctx, meta, containers, hasContainers, nil)
}

// FlushMetricsWithDB sends buffered host metrics, containers, and optional database telemetry using Gzip compression.
func (c *Client) FlushMetricsWithDB(ctx context.Context, meta *store.HostMetaUpdate, containers []store.ContainerMetric, hasContainers bool, dbSnap *store.DBSnapshot) error {
	c.mu.Lock()
	if len(c.buf) == 0 && !hasContainers && dbSnap == nil {
		c.mu.Unlock()
		return nil
	}
	batch := make([]store.HostMetricPoint, len(c.buf))
	copy(batch, c.buf)
	c.mu.Unlock()

	payload := ingest.MetricsPayload{
		Meta:          meta,
		Metrics:       batch,
		Containers:    containers,
		HasContainers: hasContainers,
		DBSnapshot:    dbSnap,
	}

	var respBody struct {
		OK         bool   `json:"ok"`
		ConfigETag string `json:"config_etag"`
	}
	if err := c.postGzipJSON(ctx, "/ingest/v1/metrics", payload, &respBody); err != nil {
		return err
	}

	// Remove the flushed prefix from buffer (keeping any newer samples enqueued concurrently)
	c.mu.Lock()
	if len(batch) >= len(c.buf) {
		c.buf = c.buf[:0]
	} else {
		remaining := len(c.buf) - len(batch)
		copy(c.buf, c.buf[len(batch):])
		c.buf = c.buf[:remaining]
	}
	c.mu.Unlock()
	return nil
}

// SendHeartbeat sends a heartbeat and returns an updated read-only HostConfig if server ETag changed.
func (c *Client) SendHeartbeat(ctx context.Context, meta *store.HostMetaUpdate) (*store.HostConfig, error) {
	c.mu.Lock()
	etag := c.cfgETag
	c.mu.Unlock()

	payload := ingest.HeartbeatPayload{
		AgentVersion: version.Version,
		ConfigETag:   etag,
		Meta:         meta,
	}
	var resp ingest.HeartbeatResponse
	if err := c.postGzipJSON(ctx, "/ingest/v1/heartbeat", payload, &resp); err != nil {
		return nil, err
	}
	if resp.ConfigETag != "" {
		c.mu.Lock()
		c.cfgETag = resp.ConfigETag
		c.mu.Unlock()
	}
	return resp.ConfigUpdate, nil
}

func (c *Client) postGzipJSON(ctx context.Context, path string, body any, out any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("marshal payload: %w", err)
	}
	var gzBuf bytes.Buffer
	gz := gzip.NewWriter(&gzBuf)
	if _, err := gz.Write(raw); err != nil {
		return fmt.Errorf("gzip write: %w", err)
	}
	if err := gz.Close(); err != nil {
		return fmt.Errorf("gzip close: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.serverURL+path, &gzBuf)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Content-Encoding", "gzip")
	req.Header.Set("User-Agent", "pulsegrid-agent/"+version.Version)

	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("server returned %d: %s", resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	if out != nil {
		_ = json.NewDecoder(io.LimitReader(resp.Body, 64*1024)).Decode(out)
	}
	return nil
}
