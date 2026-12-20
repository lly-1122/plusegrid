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
	"syscall"
	"time"

	"github.com/pulsegrid/pulsegrid/internal/auth"
	"github.com/pulsegrid/pulsegrid/internal/config"
	"github.com/pulsegrid/pulsegrid/internal/server"
	"github.com/pulsegrid/pulsegrid/internal/store"
	"github.com/pulsegrid/pulsegrid/internal/version"
)

func main() {
	showVersion := flag.Bool("version", false, "print version and exit")
	listenFlag := flag.String("listen", "", "override PG_LISTEN_ADDR (e.g. :8080)")
	dataDirFlag := flag.String("data-dir", "", "override PG_DATA_DIR")
	flag.Parse()

	if *showVersion {
		fmt.Printf("pulsegrid-server %s\n", version.Version)
		return
	}

	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))

	cfg, err := config.Load()
	if err != nil {
		logger.Error("invalid configuration", "err", err)
		os.Exit(1)
	}
	if *listenFlag != "" {
		cfg.ListenAddr = *listenFlag
	}
	if *dataDirFlag != "" {
		cfg.DataDir = *dataDirFlag
		if os.Getenv("PG_DB_PATH") == "" {
			cfg.DBPath = cfg.DataDir + "/pulsegrid.db"
		}
	}

	st, err := store.Open(cfg.DBPath)
	if err != nil {
		logger.Error("failed to open sqlite store", "db_path", cfg.DBPath, "err", err)
		os.Exit(1)
	}
	defer func() { _ = st.Close() }()

	authSvc := auth.NewService(st, cfg, logger)
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	genPass, err := authSvc.EnsureAdmin(ctx)
	if err != nil {
		logger.Error("failed to initialize admin user", "err", err)
		os.Exit(1)
	}
	if genPass != "" {
		logger.Warn("initialized default admin account with auto-generated password (save this now)",
			"username", cfg.AdminUser,
			"password", genPass,
		)
	}

	st.StartMaintenanceWorker(ctx, store.RetentionPolicy{
		RawHours:          cfg.RetentionRawHours,
		FiveMinDays:       cfg.Retention5mDays,
		OneHourDays:       cfg.Retention1hDays,
		ContainerDays:     7,
		MonitorResultDays: cfg.RetentionProbeDays,
		IncidentDays:      cfg.RetentionIncidentDays,
	}, logger)

	srv := server.New(cfg, st, authSvc, logger)
	srv.StartBackground(ctx)
	httpServer := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("pulsegrid-server listening",
			"version", version.Version,
			"addr", cfg.ListenAddr,
			"db", cfg.DBPath,
		)
		errCh <- httpServer.ListenAndServe()
	}()

	select {
	case <-ctx.Done():
		logger.Info("shutting down pulsegrid-server...")
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer shutdownCancel()
		if err := httpServer.Shutdown(shutdownCtx); err != nil {
			logger.Warn("graceful shutdown error", "err", err)
		}
		srv.WaitBackground()
	case err := <-errCh:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("http server error", "err", err)
			os.Exit(1)
		}
	}
}
