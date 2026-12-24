package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/pulsegrid/pulsegrid/agent/collector"
	"github.com/pulsegrid/pulsegrid/agent/pullserver"
	"github.com/pulsegrid/pulsegrid/agent/reporter"
	"github.com/pulsegrid/pulsegrid/internal/store"
	"github.com/pulsegrid/pulsegrid/internal/version"
)

func main() {
	showVersion := flag.Bool("version", false, "print version and exit")
	serverFlag := flag.String("server", envOr("PG_SERVER_URL", ""), "pulsegrid-server base URL for active push mode (e.g. http://192.0.2.10:8090)")
	listenFlag := flag.String("listen", envOr("PG_LISTEN_ADDR", ""), "passive pull listen address (e.g. :9109 or 0.0.0.0:9109)")
	tokenFlag := flag.String("token", envOr("PG_AGENT_TOKEN", ""), "host bearer token (required)")
	intervalFlag := flag.Int("interval", envInt("PG_INTERVAL_SEC", 15), "metric collection interval in seconds")
	dockerSocket := flag.String("docker-socket", envOr("PG_DOCKER_SOCKET", "/var/run/docker.sock"), "path to docker unix socket")
	noDocker := flag.Bool("no-docker", false, "disable docker container collection")

	// Database & openGauss / oGRAC inspection flags (100% read-only)
	dbMode := flag.String("db-mode", envOr("PG_DB_MODE", "auto"), "database collection mode: auto | off | opengauss | ograc | both")
	dbHost := flag.String("db-host", envOr("PG_DB_HOST", ""), "openGauss socket directory or host (default local unix socket)")
	dbPort := flag.Int("db-port", envInt("PG_DB_PORT", 0), "openGauss port (0 = auto-detect or 5432)")
	dbUser := flag.String("db-user", envOr("PG_DB_USER", ""), "openGauss monitoring user")
	dbName := flag.String("db-name", envOr("PG_DB_NAME", "postgres"), "openGauss database name")
	ogracConn := flag.String("ograc-conn", envOr("PG_OGRAC_CONN", "/ as sysdba"), "oGRAC ogsql/ctsql connection args")
	ogracIni := flag.String("ograc-ini", envOr("PG_OGRAC_INI", ""), "explicit path to ogracd.ini")
	cmsIni := flag.String("cms-ini", envOr("PG_CMS_INI", ""), "explicit path to cms.ini")
	dssIni := flag.String("dss-ini", envOr("PG_DSS_INI", ""), "explicit path to dss_inst.ini")
	pgConf := flag.String("pg-conf", envOr("PG_CONF_PATH", ""), "explicit path to postgresql.conf")
	gsqlBin := flag.String("gsql-bin", envOr("PG_GSQL_BIN", ""), "explicit path to gsql binary")
	ogsqlBin := flag.String("ogsql-bin", envOr("PG_OGSQL_BIN", ""), "explicit path to ogsql/ctsql binary")
	cmsBin := flag.String("cms-bin", envOr("PG_CMS_BIN", ""), "explicit path to oGRAC cms binary")
	flag.Parse()

	if *showVersion {
		fmt.Printf("pulsegrid-agent %s\n", version.Version)
		return
	}

	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))

	serverURL := strings.TrimRight(strings.TrimSpace(*serverFlag), "/")
	listenAddr := strings.TrimSpace(*listenFlag)
	token := strings.TrimSpace(*tokenFlag)
	if token == "" {
		logger.Error("--token (or PG_AGENT_TOKEN) is required")
		os.Exit(1)
	}
	if serverURL == "" && listenAddr == "" {
		logger.Error("at least one of --server (active push) or --listen (passive pull, e.g. :9109) must be provided")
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
	dbCol := collector.NewDBCollector(collector.DBCollectorConfig{
		Mode:         *dbMode,
		GsqlBin:      *gsqlBin,
		OgsqlBin:     *ogsqlBin,
		CMSBin:       *cmsBin,
		DBHost:       *dbHost,
		DBPort:       *dbPort,
		DBUser:       *dbUser,
		DBName:       *dbName,
		DBPassword:   os.Getenv("PG_DB_PASSWORD"),
		OgracConn:    *ogracConn,
		OgracIniPath: *ogracIni,
		CMSIniPath:   *cmsIni,
		DSSIniPath:   *dssIni,
		PGConfPath:   *pgConf,
	})

	var rep *reporter.Client
	if serverURL != "" {
		rep = reporter.NewClient(serverURL, token, 120)
	}

	var pullSrv *pullserver.Server
	var httpServer *http.Server
	if listenAddr != "" {
		pullSrv = pullserver.New(token, 120)
		httpServer = &http.Server{
			Addr:              listenAddr,
			Handler:           pullSrv.Handler(),
			ReadHeaderTimeout: 10 * time.Second,
			IdleTimeout:       60 * time.Second,
		}
		go func() {
			logger.Info("pulsegrid-agent passive pull listener ready", "listen", listenAddr)
			if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				logger.Error("passive pull listener error", "err", err)
				os.Exit(1)
			}
		}()
	}

	meta := sysCol.CollectMeta(ctx)
	logger.Info("pulsegrid-agent starting",
		"version", version.Version,
		"push_server", serverURL,
		"pull_listen", listenAddr,
		"db_mode", *dbMode,
		"hostname", meta.Hostname,
		"os_arch", meta.OS+"/"+meta.Arch,
		"docker_socket_available", dockerCol.Available(),
		"interval_sec", intervalSec,
	)

	if rep != nil {
		if cfgUpd, err := rep.SendHeartbeat(ctx, meta); err != nil {
			logger.Warn("initial heartbeat failed (will retry)", "err", err)
		} else if cfgUpd != nil {
			applyHotConfig(cfgUpd, &intervalSec, &dockerEnabled, logger)
		}
	}

	// Short warmup so CPU delta over 1s is accurate on first sample
	select {
	case <-ctx.Done():
		return
	case <-time.After(1200 * time.Millisecond):
	}

	collectOnce := func(refreshMeta bool) {
		sampleCtx, sampleCancel := context.WithTimeout(ctx, 30*time.Second)
		defer sampleCancel()

		pt := sysCol.CollectSample(sampleCtx)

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

		dbSnap := dbCol.Collect(sampleCtx)

		var m *store.HostMetaUpdate
		if refreshMeta {
			meta = sysCol.CollectMeta(sampleCtx)
			m = meta
		}

		if pullSrv != nil {
			pullSrv.Update(meta, pt, containers, hasContainers, dbSnap)
		}

		if rep != nil {
			rep.Enqueue(pt)
			if err := rep.FlushMetricsWithDB(sampleCtx, m, containers, hasContainers, dbSnap); err != nil {
				logger.Warn("metric flush failed (buffered for retry)", "buffered", rep.BufferedLen(), "err", err)
			}
		}
	}

	// Sample immediately so the very first pull or push has fresh CPU/RAM/DB data
	collectOnce(true)

	metricTicker := time.NewTicker(time.Duration(intervalSec) * time.Second)
	defer metricTicker.Stop()

	var hbCh <-chan time.Time
	var hbTicker *time.Ticker
	if rep != nil {
		hbTicker = time.NewTicker(30 * time.Second)
		defer hbTicker.Stop()
		hbCh = hbTicker.C
	}

	ticks := 0
	for {
		select {
		case <-ctx.Done():
			logger.Info("pulsegrid-agent shutting down...")
			if httpServer != nil {
				shCtx, shCancel := context.WithTimeout(context.Background(), 5*time.Second)
				_ = httpServer.Shutdown(shCtx)
				shCancel()
			}
			return
		case <-metricTicker.C:
			ticks++
			collectOnce(ticks%20 == 0)
		case <-hbCh:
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
