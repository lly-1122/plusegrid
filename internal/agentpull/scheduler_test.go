package agentpull

import (
	"context"
	"encoding/binary"
	"io"
	"net"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pulsegrid/pulsegrid/agent/pullserver"
	"github.com/pulsegrid/pulsegrid/internal/security"
	"github.com/pulsegrid/pulsegrid/internal/store"
)

// startMockSOCKS5 starts a minimal RFC 1928 NoAuth SOCKS5 proxy forwarding TCP connections and counting tunneled dials.
func startMockSOCKS5(t *testing.T, hits *atomic.Int32) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen socks5: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(client net.Conn) {
				defer client.Close()
				var hdr [2]byte
				if _, err := io.ReadFull(client, hdr[:]); err != nil || hdr[0] != 0x05 {
					return
				}
				methods := make([]byte, int(hdr[1]))
				if _, err := io.ReadFull(client, methods); err != nil {
					return
				}
				_, _ = client.Write([]byte{0x05, 0x00}) // NoAuth

				var reqHdr [4]byte
				if _, err := io.ReadFull(client, reqHdr[:]); err != nil || reqHdr[1] != 0x01 {
					return
				}
				var host string
				switch reqHdr[3] {
				case 0x01:
					var ip4 [4]byte
					if _, err := io.ReadFull(client, ip4[:]); err != nil {
						return
					}
					host = net.IP(ip4[:]).String()
				case 0x03:
					var l [1]byte
					if _, err := io.ReadFull(client, l[:]); err != nil {
						return
					}
					d := make([]byte, int(l[0]))
					if _, err := io.ReadFull(client, d); err != nil {
						return
					}
					host = string(d)
				default:
					return
				}
				var portBuf [2]byte
				if _, err := io.ReadFull(client, portBuf[:]); err != nil {
					return
				}
				port := int(binary.BigEndian.Uint16(portBuf[:]))

				hits.Add(1)
				target, err := net.DialTimeout("tcp", net.JoinHostPort(host, strconv.Itoa(port)), 3*time.Second)
				if err != nil {
					_, _ = client.Write([]byte{0x05, 0x05, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
					return
				}
				defer target.Close()
				_, _ = client.Write([]byte{0x05, 0x00, 0x00, 0x01, 127, 0, 0, 1, 0, 0})

				done := make(chan struct{}, 2)
				go func() { _, _ = io.Copy(target, client); done <- struct{}{} }()
				go func() { _, _ = io.Copy(client, target); done <- struct{}{} }()
				<-done
			}(c)
		}
	}()
	return "socks5://" + ln.Addr().String()
}

func TestAgentPullOverSOCKS5WithBufferedMetricsAndDBSnapshot(t *testing.T) {
	var proxyHits atomic.Int32
	socksURL := startMockSOCKS5(t, &proxyHits)

	rawTok, tokHash, err := security.GenerateToken("pg_host_")
	if err != nil {
		t.Fatalf("GenerateToken: %v", err)
	}

	// Stand up a passive pullserver.Server simulating 192.0.2.10:9109
	agentPull := pullserver.New(rawTok, 120)
	now := time.Now().Unix()
	meta := &store.HostMetaUpdate{
		Hostname:      "opengauss-114",
		OS:            "linux",
		Platform:      "openEuler 22.03",
		Arch:          "arm64",
		CPUCores:      8,
		MemTotalBytes: 16 * 1024 * 1024 * 1024,
	}
	// Simulate 2 buffered samples + oGRAC DB snapshot
	agentPull.Update(meta, store.HostMetricPoint{TS: now - 15, CPUPct: 22.5, MemPct: 48.0}, nil, false, nil)
	agentPull.Update(meta, store.HostMetricPoint{TS: now, CPUPct: 28.0, MemPct: 49.5}, nil, false, &store.DBSnapshot{
		TS:      now,
		Status:  store.DBStatusUp,
		Engine:  "openGauss + oGRAC",
		Version: "7.0.0-RC3",
		Role:    "Reformer",
		Point: store.DBMetricPoint{
			TS:             now,
			Up:             true,
			PingMS:         1.8,
			SessionsTotal:  25,
			SessionsActive: 4,
			MaxConnections: 200,
			TPSCommit:      185.4,
			CacheHitPct:    99.4,
		},
		Payload: store.DBSnapshotPayload{
			Port: 1611,
			Params: []store.DBParamItem{
				{
					Name:         "SESSIONS",
					Category:     "ogracd",
					RuntimeValue: "200",
					FileValue:    "250",
					HasRuntime:   true,
					HasFile:      true,
				},
			},
		},
	})

	agentHTTP := httptest.NewServer(agentPull.Handler())
	defer agentHTTP.Close()

	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()
	ctx := context.Background()

	created, err := st.CreateHost(ctx, store.Host{
		ID:        "h-cloud-114",
		Name:      "cloud-ograc-114",
		TokenHash: tokHash,
		Config: store.HostConfig{
			SourceType:  "agent_pull",
			PullURL:     agentHTTP.URL,
			ProxyURL:    socksURL,
			IntervalSec: 15,
			DBEnabled:   true,
		},
	})
	if err != nil {
		t.Fatalf("CreateHost: %v", err)
	}

	var updatedCalls atomic.Int32
	sched := NewScheduler(st, Options{
		OnHostUpdated: func(_ string) { updatedCalls.Add(1) },
	})
	defer sched.Wait()

	// 1. Verify TestEndpoint works across SOCKS5 proxy
	testRes := sched.TestEndpoint(ctx, agentHTTP.URL, tokHash, socksURL, false, 5)
	if !testRes.OK || !testRes.DBDetected || testRes.DBEngine != "openGauss + oGRAC" {
		t.Fatalf("unexpected TestEndpoint result: %+v", testRes)
	}

	// 2. Verify PullHostNow ingests both buffered host metrics AND DB snapshot through SOCKS5 proxy
	snap, err := sched.PullHostNow(ctx, created.ID)
	if err != nil {
		t.Fatalf("PullHostNow failed: %v", err)
	}
	if len(snap.Metrics) != 2 {
		t.Fatalf("expected 2 buffered metrics on initial pull, got %d", len(snap.Metrics))
	}
	if proxyHits.Load() < 1 {
		t.Fatalf("expected traffic to traverse SOCKS5 proxy, got 0 proxy hits")
	}
	if updatedCalls.Load() != 1 {
		t.Fatalf("expected 1 OnHostUpdated event, got %d", updatedCalls.Load())
	}

	ov, err := st.GetHostOverview(ctx, created.ID, time.Now(), 90*time.Second)
	if err != nil {
		t.Fatalf("GetHostOverview: %v", err)
	}
	if ov.Status != "online" || ov.Hostname != "opengauss-114" || ov.Latest == nil || ov.Latest.CPUPct != 28.0 {
		t.Fatalf("unexpected pulled HostOverview: %+v (latest=%+v)", ov, ov.Latest)
	}
	if ov.Database == nil || ov.Database.ParamDriftCount != 1 {
		t.Fatalf("expected pulled Database summary with 1 drift, got %+v", ov.Database)
	}

	// 3. Second pull without new agent sample should pass ?since=now and receive 0 duplicate metrics
	snap2, err := sched.PullHostNow(ctx, created.ID)
	if err != nil {
		t.Fatalf("second PullHostNow failed: %v", err)
	}
	if len(snap2.Metrics) != 0 {
		t.Fatalf("expected 0 incremental metrics when no newer sample exists, got %d", len(snap2.Metrics))
	}
}
