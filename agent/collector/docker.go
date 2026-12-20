package collector

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/pulsegrid/pulsegrid/internal/store"
)

type containerPrevIO struct {
	at         time.Time
	netRx      uint64
	netTx      uint64
	blockRead  uint64
	blockWrite uint64
}

// DockerCollector polls the local Docker Engine HTTP API directly over Unix socket.
type DockerCollector struct {
	socketPath string
	client     *http.Client
	mu         sync.Mutex
	prevIO     map[string]containerPrevIO
}

// NewDockerCollector creates a Docker collector for the given Unix socket (default /var/run/docker.sock).
func NewDockerCollector(socketPath string) *DockerCollector {
	if socketPath == "" {
		socketPath = "/var/run/docker.sock"
	}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socketPath)
		},
		MaxIdleConns:    8,
		IdleConnTimeout: 30 * time.Second,
	}
	return &DockerCollector{
		socketPath: socketPath,
		client: &http.Client{
			Transport: transport,
			Timeout:   6 * time.Second,
		},
		prevIO: make(map[string]containerPrevIO),
	}
}

// Available returns true if the Docker socket exists and is accessible.
func (d *DockerCollector) Available() bool {
	if runtime.GOOS == "windows" {
		return false
	}
	_, err := os.Stat(d.socketPath)
	return err == nil
}

type dockerContainerSummary struct {
	ID     string   `json:"Id"`
	Names  []string `json:"Names"`
	Image  string   `json:"Image"`
	State  string   `json:"State"`
	Status string   `json:"Status"`
}

type dockerStatsResponse struct {
	PidsStats struct {
		Current int `json:"current"`
	} `json:"pids_stats"`
	CPUStats struct {
		CPUUsage struct {
			TotalUsage  uint64   `json:"total_usage"`
			PercpuUsage []uint64 `json:"percpu_usage"`
		} `json:"cpu_usage"`
		SystemCPUUsage uint64 `json:"system_cpu_usage"`
		OnlineCPUs     uint32 `json:"online_cpus"`
	} `json:"cpu_stats"`
	PreCPUStats struct {
		CPUUsage struct {
			TotalUsage uint64 `json:"total_usage"`
		} `json:"cpu_usage"`
		SystemCPUUsage uint64 `json:"system_cpu_usage"`
	} `json:"precpu_stats"`
	MemoryStats struct {
		Usage uint64            `json:"usage"`
		Limit uint64            `json:"limit"`
		Stats map[string]uint64 `json:"stats"`
	} `json:"memory_stats"`
	Networks map[string]struct {
		RxBytes uint64 `json:"rx_bytes"`
		TxBytes uint64 `json:"tx_bytes"`
	} `json:"networks"`
	BlkioStats struct {
		IoServiceBytesRecursive []struct {
			Op    string `json:"op"`
			Value uint64 `json:"value"`
		} `json:"io_service_bytes_recursive"`
	} `json:"blkio_stats"`
}

// Collect lists containers and gathers live stats for running ones.
// Returns (metrics, available, err). If Docker is not installed, returns (nil, false, nil).
func (d *DockerCollector) Collect(ctx context.Context) ([]store.ContainerMetric, bool, error) {
	if !d.Available() {
		return nil, false, nil
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://docker/containers/json?all=1", nil)
	if err != nil {
		return nil, false, err
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return nil, false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, true, fmt.Errorf("docker list containers status %d", resp.StatusCode)
	}

	var list []dockerContainerSummary
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
		return nil, true, err
	}

	now := time.Now()
	results := make([]store.ContainerMetric, len(list))
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup

	for i, c := range list {
		shortID := c.ID
		if len(shortID) > 12 {
			shortID = shortID[:12]
		}
		name := shortID
		if len(c.Names) > 0 {
			name = strings.TrimPrefix(c.Names[0], "/")
		}
		results[i] = store.ContainerMetric{
			ContainerID: shortID,
			TS:          now.Unix(),
			Name:        name,
			Image:       c.Image,
			State:       strings.ToLower(c.State),
			StatusText:  c.Status,
		}

		if strings.ToLower(c.State) != "running" {
			continue
		}

		wg.Add(1)
		go func(idx int, fullID, cid string) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}
			st, err := d.fetchContainerStats(ctx, fullID)
			if err != nil {
				return
			}
			d.applyStats(&results[idx], cid, st, now)
		}(i, c.ID, shortID)
	}
	wg.Wait()

	// Prune stale prevIO entries for removed containers
	active := make(map[string]struct{}, len(results))
	for _, r := range results {
		active[r.ContainerID] = struct{}{}
	}
	d.mu.Lock()
	for k := range d.prevIO {
		if _, ok := active[k]; !ok {
			delete(d.prevIO, k)
		}
	}
	d.mu.Unlock()

	return results, true, nil
}

func (d *DockerCollector) fetchContainerStats(ctx context.Context, fullID string) (dockerStatsResponse, error) {
	reqCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	url := fmt.Sprintf("http://docker/containers/%s/stats?stream=false", fullID)
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, url, nil)
	if err != nil {
		return dockerStatsResponse{}, err
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return dockerStatsResponse{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return dockerStatsResponse{}, fmt.Errorf("docker stats status %d", resp.StatusCode)
	}
	var st dockerStatsResponse
	if err := json.NewDecoder(resp.Body).Decode(&st); err != nil {
		return dockerStatsResponse{}, err
	}
	return st, nil
}

func (d *DockerCollector) applyStats(out *store.ContainerMetric, cid string, st dockerStatsResponse, now time.Time) {
	out.CPUPct = calcDockerCPUPercent(st)
	memUsed, memLimit, memPct := calcDockerMemory(st)
	out.MemUsedBytes = memUsed
	out.MemLimitBytes = memLimit
	out.MemPct = memPct
	out.PIDs = st.PidsStats.Current

	var netRx, netTx uint64
	for _, n := range st.Networks {
		netRx += n.RxBytes
		netTx += n.TxBytes
	}
	var blkRead, blkWrite uint64
	for _, entry := range st.BlkioStats.IoServiceBytesRecursive {
		switch strings.ToLower(entry.Op) {
		case "read":
			blkRead += entry.Value
		case "write":
			blkWrite += entry.Value
		}
	}

	d.mu.Lock()
	if prev, ok := d.prevIO[cid]; ok {
		elapsed := now.Sub(prev.at).Seconds()
		if elapsed >= 0.5 {
			if netRx >= prev.netRx {
				out.NetRxBPS = float64(netRx-prev.netRx) / elapsed
			}
			if netTx >= prev.netTx {
				out.NetTxBPS = float64(netTx-prev.netTx) / elapsed
			}
			if blkRead >= prev.blockRead {
				out.BlockReadBPS = float64(blkRead-prev.blockRead) / elapsed
			}
			if blkWrite >= prev.blockWrite {
				out.BlockWriteBPS = float64(blkWrite-prev.blockWrite) / elapsed
			}
		}
	}
	d.prevIO[cid] = containerPrevIO{
		at:         now,
		netRx:      netRx,
		netTx:      netTx,
		blockRead:  blkRead,
		blockWrite: blkWrite,
	}
	d.mu.Unlock()
}

func calcDockerCPUPercent(st dockerStatsResponse) float64 {
	if st.CPUStats.CPUUsage.TotalUsage <= st.PreCPUStats.CPUUsage.TotalUsage {
		return 0
	}
	if st.CPUStats.SystemCPUUsage <= st.PreCPUStats.SystemCPUUsage {
		return 0
	}
	cpuDelta := float64(st.CPUStats.CPUUsage.TotalUsage - st.PreCPUStats.CPUUsage.TotalUsage)
	sysDelta := float64(st.CPUStats.SystemCPUUsage - st.PreCPUStats.SystemCPUUsage)
	onlineCPUs := float64(st.CPUStats.OnlineCPUs)
	if onlineCPUs == 0 {
		onlineCPUs = float64(len(st.CPUStats.CPUUsage.PercpuUsage))
	}
	if onlineCPUs == 0 {
		onlineCPUs = 1
	}
	return (cpuDelta / sysDelta) * onlineCPUs * 100.0
}

func calcDockerMemory(st dockerStatsResponse) (used, limit uint64, pct float64) {
	usage := st.MemoryStats.Usage
	limit = st.MemoryStats.Limit
	// Match Docker CLI memory calculation (subtract inactive file cache for cgroup v2 or v1)
	var cache uint64
	if st.MemoryStats.Stats != nil {
		if v, ok := st.MemoryStats.Stats["inactive_file"]; ok {
			cache = v
		} else if v, ok := st.MemoryStats.Stats["total_inactive_file"]; ok {
			cache = v
		} else if v, ok := st.MemoryStats.Stats["cache"]; ok {
			cache = v
		}
	}
	if usage > cache {
		used = usage - cache
	} else {
		used = usage
	}
	if limit > 0 {
		pct = (float64(used) / float64(limit)) * 100.0
	}
	return used, limit, pct
}
