package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/pulsegrid/pulsegrid/agent/collector"
	"github.com/pulsegrid/pulsegrid/agent/reporter"
	"github.com/pulsegrid/pulsegrid/internal/store"
	"github.com/pulsegrid/pulsegrid/internal/version"
)

func main() {
	showVersion := flag.Bool("version", false, "print version and exit")
	serverFlag := flag.String("server", envOr("PG_SERVER_URL", ""), "pulsegrid-server base URL (e.g. http://192.0.2.10:8090)")
	tokenFlag := flag.String("token", envOr("PG_AGENT_TOKEN", ""), "host bearer token")
	intervalFlag := flag.Int("interval", envInt("PG_INTERVAL_SEC", 15), "metric collection interval in seconds")
	dockerSocket := flag.String("docker-socket", envOr("PG_DOCKER_SOCKET", "/var/run/docker.sock"), "path to docker unix socket")
	noDocker := flag.Bool("no-docker", false, "disable docker container collection")
	flag.Parse()

	if *showVersion {
		fmt.Printf("pulsegrid-agent %s\n", version.Version)
		return
	}

	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))

	serverURL := strings.TrimRight(strings.TrimSpace(*serverFlag), "/")
	token := strings.TrimSpace(*tokenFlag)
	if serverURL == "" || token == "" {
		logger.Error("both --server (PG_SERVER_URL) and --token (PG_AGENT_TOKEN) are required")
		os.Exit(1)
	}

	intervalSec := *intervalFlag
	if intervalSec < 5 {
		intervalSec = 5
	}
	dockerEnabled := !*noDocker

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	sysCol := collector.NewSystemCollector()
	dockerCol := collector.NewDockerCollector(*dockerSocket)
	rep := reporter.NewClient(serverURL, token, 120)

	meta := sysCol.CollectMeta(ctx)
	logger.Info("pulsegrid-agent starting",
		"version", version.Version,
		"server", serverURL,
		"hostname", meta.Hostname,
		"os_arch", meta.OS+"/"+meta.Arch,
		"docker_socket_available", dockerCol.Available(),
		"interval_sec", intervalSec,
	)

	// Immediate heartbeat to come online and pull any server-side hot config
	if cfgUpd, err := rep.SendHeartbeat(ctx, meta); err != nil {
		logger.Warn("initial heartbeat failed (will retry)", "err", err)
	} else if cfgUpd != nil {
		applyHotConfig(cfgUpd, &intervalSec, &dockerEnabled, logger)
	}

	// Short warmup so CPU delta over 1s is accurate on first push (fast 5-second onboarding!)
	select {
	case <-ctx.Done():
		return
	case <-time.After(1200 * time.Millisecond):
	}

	collectAndPush := func(sendMeta bool) {
		// 30s: docker stats for many containers on a busy node can exceed 10s, which
		// previously starved the subsequent metrics flush (context deadline exceeded).
		sampleCtx, sampleCancel := context.WithTimeout(ctx, 30*time.Second)
		defer sampleCancel()

		pt := sysCol.CollectSample(sampleCtx)
		rep.Enqueue(pt)

		var containers []store.ContainerMetric
		var hasContainers bool
		if dockerEnabled && dockerCol.Available() {
			cList, avail, err := dockerCol.Collect(sampleCtx)
			if err != nil {
				logger.Warn("docker collect error", "err", err)
			} else if avail {
				containers = cList
				hasContainers = true
			}
		}

		var m *store.HostMetaUpdate
		if sendMeta {
			meta = sysCol.CollectMeta(sampleCtx)
			m = meta
		}
		if err := rep.FlushMetrics(sampleCtx, m, containers, hasContainers); err != nil {
			logger.Warn("metric flush failed (buffered for retry)", "buffered", rep.BufferedLen(), "err", err)
		}
	}

	// Push initial sample immediately
	collectAndPush(true)

	metricTicker := time.NewTicker(time.Duration(intervalSec) * time.Second)
	defer metricTicker.Stop()
	hbTicker := time.NewTicker(30 * time.Second)
	defer hbTicker.Stop()

	ticks := 0
	for {
		select {
		case <-ctx.Done():
			logger.Info("pulsegrid-agent shutting down...")
			return
		case <-metricTicker.C:
			ticks++
			// Refresh full metadata periodically (~every 20 ticks)
			collectAndPush(ticks%20 == 0)
		case <-hbTicker.C:
			hbCtx, hbCancel := context.WithTimeout(ctx, 10*time.Second)
			cfgUpd, err := rep.SendHeartbeat(hbCtx, meta)
			hbCancel()
			if err != nil {
				logger.Warn("heartbeat failed", "err", err)
				continue
			}
			if cfgUpd != nil {
				oldInterval := intervalSec
				applyHotConfig(cfgUpd, &intervalSec, &dockerEnabled, logger)
				if intervalSec != oldInterval {
					metricTicker.Reset(time.Duration(intervalSec) * time.Second)
				}
			}
		}
	}
}

func applyHotConfig(upd *store.HostConfig, intervalSec *int, dockerEnabled *bool, logger *slog.Logger) {
	if upd == nil {
		return
	}
	if upd.IntervalSec >= 5 && upd.IntervalSec <= 300 && upd.IntervalSec != *intervalSec {
		logger.Info("applying hot config interval update", "old_sec", *intervalSec, "new_sec", upd.IntervalSec)
		*intervalSec = upd.IntervalSec
	}
	if upd.DockerEnabled != *dockerEnabled {
		logger.Info("applying hot config docker toggle", "docker_enabled", upd.DockerEnabled)
		*dockerEnabled = upd.DockerEnabled
	}
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func envInt(key string, fallback int) int {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		return fallback
	}
	return v
}
