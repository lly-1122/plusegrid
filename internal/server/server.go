package server

import (
	"context"
	"encoding/json"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/pulsegrid/pulsegrid/internal/agentpull"
	"github.com/pulsegrid/pulsegrid/internal/alert"
	"github.com/pulsegrid/pulsegrid/internal/auth"
	"github.com/pulsegrid/pulsegrid/internal/config"
	"github.com/pulsegrid/pulsegrid/internal/host"
	"github.com/pulsegrid/pulsegrid/internal/ingest"
	"github.com/pulsegrid/pulsegrid/internal/monitor"
	"github.com/pulsegrid/pulsegrid/internal/promscrape"
	"github.com/pulsegrid/pulsegrid/internal/report"
	"github.com/pulsegrid/pulsegrid/internal/store"
	"github.com/pulsegrid/pulsegrid/internal/version"
	"github.com/pulsegrid/pulsegrid/internal/webui"
)

var allowedDownloadName = regexp.MustCompile(`^pulsegrid-agent-(linux|windows|darwin)-(amd64|arm64)(\.exe)?$`)

// Server bundles all HTTP routes and middleware for pulsegrid-server.
type Server struct {
	cfg         config.Config
	store       *store.Store
	auth        *auth.Service
	ingest      *ingest.Gateway
	hostAPI     *host.Handler
	monitorAPI  *monitor.Handler
	alertAPI    *alert.Handler
	reportAPI   *report.Handler
	scheduler   *monitor.Scheduler
	promScraper *promscrape.Scheduler
	agentPuller *agentpull.Scheduler
	alertEngine *alert.Engine
	broker      *EventBroker
	logger      *slog.Logger
	handler     http.Handler

	bgMu  sync.RWMutex
	bgCtx context.Context
}

// New constructs the HTTP server and wires all routes.
func New(cfg config.Config, st *store.Store, authSvc *auth.Service, logger *slog.Logger) *Server {
	if logger == nil {
		logger = slog.Default()
	}
	broker := NewEventBroker()
	gw := ingest.NewGateway(st, cfg, func(hostID string) {
		broker.Publish(SSEEvent{
			Type:   "host_update",
			HostID: hostID,
			TS:     time.Now().Unix(),
		})
	}, logger)
	hostHandler := host.NewHandler(st, cfg, logger)
	promScraper := promscrape.NewScheduler(st, promscrape.Options{
		DefaultProxyURL: cfg.DefaultProxyURL,
		MaxConcurrency:  4,
		TickInterval:   5 * time.Second,
		OnHostUpdated: func(hostID string) {
			broker.Publish(SSEEvent{
				Type:   "host_update",
				HostID: hostID,
				TS:     time.Now().Unix(),
			})
		},
		Logger: logger,
	})
	hostHandler.SetPromScraper(promScraper)
	agentPuller := agentpull.NewScheduler(st, agentpull.Options{
		DefaultProxyURL: cfg.DefaultProxyURL,
		MaxConcurrency:  6,
		TickInterval:    3 * time.Second,
		OnHostUpdated: func(hostID string) {
			broker.Publish(SSEEvent{
				Type:   "host_update",
				HostID: hostID,
				TS:     time.Now().Unix(),
			})
		},
		Logger: logger,
	})
	hostHandler.SetAgentPuller(agentPuller)

	notifyLang := cfg.NotifyLang
	if st != nil {
		if saved, ok, err := st.GetAppSetting(context.Background(), "notify_lang"); err == nil && ok && saved != "" {
			notifyLang = saved
		}
	}

	alertEngine := alert.NewEngine(st, alert.EngineOptions{
		OfflineAfter:    cfg.OfflineAfter,
		PublicURL:       cfg.PublicURL,
		DefaultProxyURL: cfg.DefaultProxyURL,
		NotifyLang:      notifyLang,
		ServerStartedAt: time.Now(),
		OnIncidentChange: func(eventType string, inc store.Incident) {
			broker.Publish(SSEEvent{
				Type:       "incident_update",
				IncidentID: inc.ID,
				EventKind:  eventType,
				TS:         time.Now().Unix(),
			})
		},
		Logger: logger,
	})

	s := &Server{
		cfg:         cfg,
		store:       st,
		auth:        authSvc,
		ingest:      gw,
		hostAPI:     hostHandler,
		reportAPI:   report.NewHandler(st, cfg.OfflineAfter, notifyLang),
		promScraper: promScraper,
		agentPuller: agentPuller,
		alertEngine: alertEngine,
		broker:      broker,
		logger:      logger,
		bgCtx:       context.Background(),
	}

	sched := monitor.NewScheduler(st, monitor.SchedulerOptions{
		DefaultProxyURL: cfg.DefaultProxyURL,
		MaxConcurrency:  cfg.ProbeConcurrency,
		OnCheck: func(monitorID string) {
			broker.Publish(SSEEvent{
				Type:      "monitor_update",
				MonitorID: monitorID,
				TS:        time.Now().Unix(),
			})
		},
		OnStateChange: func(tr monitor.StateTransition) {
			s.alertEngine.HandleMonitorTransition(s.backgroundContext(), tr)
		},
		Logger: logger,
	})
	s.scheduler = sched
	s.monitorAPI = monitor.NewHandler(st, sched, cfg, logger)
	s.alertAPI = alert.NewHandler(st, alertEngine, cfg, logger)
	s.handler = s.buildRouter()
	return s
}

func (s *Server) backgroundContext() context.Context {
	s.bgMu.RLock()
	ctx := s.bgCtx
	s.bgMu.RUnlock()
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

// StartBackground launches background server workers (synthetic probe scheduler and alert evaluation engine).
func (s *Server) StartBackground(ctx context.Context) {
	s.bgMu.Lock()
	s.bgCtx = ctx
	s.bgMu.Unlock()
	if s.scheduler != nil {
		s.scheduler.Start(ctx)
	}
	if s.promScraper != nil {
		s.promScraper.Start(ctx)
	}
	if s.agentPuller != nil {
		s.agentPuller.Start(ctx)
	}
	if s.alertEngine != nil {
		s.alertEngine.Start(ctx)
	}
}

// WaitBackground waits for background alert workers and in-flight notification dispatches to drain cleanly.
func (s *Server) WaitBackground() {
	if s.promScraper != nil {
		s.promScraper.Wait()
	}
	if s.agentPuller != nil {
		s.agentPuller.Wait()
	}
	if s.alertEngine != nil {
		s.alertEngine.Wait()
	}
}

// AlertEngine exposes the wired alert engine for diagnostics and integration tests.
func (s *Server) AlertEngine() *alert.Engine {
	return s.alertEngine
}

// Handler returns the root http.Handler.
func (s *Server) Handler() http.Handler {
	return s.handler
}

func (s *Server) buildRouter() http.Handler {
	mux := http.NewServeMux()

	// Health check (unauthenticated)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status":  "ok",
			"version": version.Version,
			"ts":      time.Now().Unix(),
		})
	})

	// Public agent one-line installer & binary downloads
	mux.HandleFunc("GET /install.sh", s.hostAPI.HandleInstallScript)
	mux.HandleFunc("GET /downloads/{filename}", s.handleAgentDownload)

	// Agent ingest endpoints (authenticated via Host Bearer Token)
	mux.HandleFunc("POST /ingest/v1/metrics", s.ingest.HandleMetrics)
	mux.HandleFunc("POST /ingest/v1/heartbeat", s.ingest.HandleHeartbeat)

	// Auth endpoints
	mux.HandleFunc("POST /api/v1/auth/login", s.auth.HandleLogin)
	mux.HandleFunc("POST /api/v1/auth/logout", s.auth.HandleLogout)
	mux.Handle("GET /api/v1/auth/me", s.auth.RequireAuth(http.HandlerFunc(s.auth.HandleMe)))
	mux.Handle("POST /api/v1/auth/password", s.auth.RequireAuth(http.HandlerFunc(s.auth.HandleChangePassword)))

	// Protected host & container query/management API
	protect := func(fn http.HandlerFunc) http.Handler {
		return s.auth.RequireAuth(fn)
	}
	mux.Handle("GET /api/v1/hosts", protect(s.hostAPI.HandleList))
	mux.Handle("POST /api/v1/hosts", protect(s.hostAPI.HandleCreate))
	mux.Handle("POST /api/v1/hosts/test-pull", protect(s.hostAPI.HandleTestPull))
	mux.Handle("POST /api/v1/hosts/test-scrape", protect(s.hostAPI.HandleTestScrape))
	mux.Handle("GET /api/v1/hosts/{id}", protect(s.hostAPI.HandleGet))
	mux.Handle("PATCH /api/v1/hosts/{id}", protect(s.hostAPI.HandleUpdate))
	mux.Handle("DELETE /api/v1/hosts/{id}", protect(s.hostAPI.HandleDelete))
	mux.Handle("POST /api/v1/hosts/{id}/rotate-token", protect(s.hostAPI.HandleRotateToken))
	mux.Handle("POST /api/v1/hosts/{id}/scrape", protect(s.hostAPI.HandleScrapeNow))
	mux.Handle("GET /api/v1/hosts/{id}/metrics", protect(s.hostAPI.HandleMetrics))
	mux.Handle("GET /api/v1/hosts/{id}/containers", protect(s.hostAPI.HandleContainers))
	mux.Handle("GET /api/v1/hosts/{id}/containers/{cid}/metrics", protect(s.hostAPI.HandleContainerMetrics))

	// Protected Database & openGauss / oGRAC endpoints
	mux.Handle("GET /api/v1/databases", protect(s.hostAPI.HandleListDatabases))
	mux.Handle("GET /api/v1/databases/{id}", protect(s.hostAPI.HandleGetDatabase))
	mux.Handle("GET /api/v1/databases/{id}/metrics", protect(s.hostAPI.HandleDatabaseMetrics))

	// Protected Uptime & SSL monitor endpoints (Phase 2)
	mux.Handle("GET /api/v1/monitors", protect(s.monitorAPI.HandleList))
	mux.Handle("POST /api/v1/monitors", protect(s.monitorAPI.HandleCreate))
	mux.Handle("POST /api/v1/monitors/test", protect(s.monitorAPI.HandleTest))
	mux.Handle("GET /api/v1/monitors/{id}", protect(s.monitorAPI.HandleGet))
	mux.Handle("PATCH /api/v1/monitors/{id}", protect(s.monitorAPI.HandleUpdate))
	mux.Handle("DELETE /api/v1/monitors/{id}", protect(s.monitorAPI.HandleDelete))
	mux.Handle("GET /api/v1/monitors/{id}/results", protect(s.monitorAPI.HandleResults))
	mux.Handle("POST /api/v1/monitors/{id}/check", protect(s.monitorAPI.HandleCheckNow))

	// Protected Incidents & Alerting endpoints (Phase 4)
	mux.Handle("GET /api/v1/incidents/summary", protect(s.alertAPI.HandleIncidentSummary))
	mux.Handle("GET /api/v1/incidents", protect(s.alertAPI.HandleListIncidents))
	mux.Handle("GET /api/v1/incidents/{id}", protect(s.alertAPI.HandleGetIncident))
	mux.Handle("POST /api/v1/incidents/{id}/ack", protect(s.alertAPI.HandleAckIncident))
	mux.Handle("POST /api/v1/incidents/{id}/resolve", protect(s.alertAPI.HandleResolveIncident))
	mux.Handle("POST /api/v1/incidents/{id}/comments", protect(s.alertAPI.HandleAddIncidentComment))

	mux.Handle("GET /api/v1/alert-rules", protect(s.alertAPI.HandleListRules))
	mux.Handle("POST /api/v1/alert-rules", protect(s.alertAPI.HandleCreateRule))
	mux.Handle("PATCH /api/v1/alert-rules/{id}", protect(s.alertAPI.HandleUpdateRule))
	mux.Handle("DELETE /api/v1/alert-rules/{id}", protect(s.alertAPI.HandleDeleteRule))

	mux.Handle("GET /api/v1/alert-channels", protect(s.alertAPI.HandleListChannels))
	mux.Handle("POST /api/v1/alert-channels", protect(s.alertAPI.HandleCreateChannel))
	mux.Handle("PATCH /api/v1/alert-channels/{id}", protect(s.alertAPI.HandleUpdateChannel))
	mux.Handle("DELETE /api/v1/alert-channels/{id}", protect(s.alertAPI.HandleDeleteChannel))
	mux.Handle("POST /api/v1/alert-channels/{id}/test", protect(s.alertAPI.HandleTestChannel))

	mux.Handle("GET /api/v1/silences", protect(s.alertAPI.HandleListSilences))
	mux.Handle("POST /api/v1/silences", protect(s.alertAPI.HandleCreateSilence))
	mux.Handle("DELETE /api/v1/silences/{id}", protect(s.alertAPI.HandleDeleteSilence))

	mux.Handle("GET /api/v1/settings", protect(s.alertAPI.HandleGetSettings))
	mux.Handle("PATCH /api/v1/settings", protect(s.alertAPI.HandleUpdateSettings))

	// Protected Operations & Traffic Reports (preview + HTML/Markdown/CSV export)
	mux.Handle("GET /api/v1/reports/preview", protect(s.reportAPI.HandlePreview))
	mux.Handle("GET /api/v1/reports/export", protect(s.reportAPI.HandleExport))

	mux.Handle("GET /api/v1/events", s.auth.RequireAuth(s.broker))

	// Embedded React SPA
	mux.Handle("/", s.spaHandler())

	return securityHeaders(mux)
}

func (s *Server) handleAgentDownload(w http.ResponseWriter, r *http.Request) {
	name := filepath.Base(r.PathValue("filename"))
	if !allowedDownloadName.MatchString(name) {
		http.NotFound(w, r)
		return
	}
	candidates := []string{
		filepath.Join(s.cfg.DataDir, "downloads", name),
		filepath.Join("downloads", name),
		filepath.Join("bin", name),
	}
	for _, p := range candidates {
		info, err := os.Stat(p)
		if err == nil && !info.IsDir() {
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
			http.ServeFile(w, r, p)
			return
		}
	}
	http.NotFound(w, r)
}

func (s *Server) spaHandler() http.Handler {
	distFS, err := webui.DistFS()
	if err != nil {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "embedded web UI unavailable", http.StatusInternalServerError)
		})
	}
	fileServer := http.FileServer(http.FS(distFS))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/ingest/") {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"not found"}`))
			return
		}

		clean := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if clean == "" {
			clean = "index.html"
		}

		if f, err := distFS.Open(clean); err == nil {
			info, statErr := f.Stat()
			_ = f.Close()
			if statErr == nil && !info.IsDir() {
				if strings.HasPrefix(clean, "assets/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				} else if clean == "index.html" {
					w.Header().Set("Cache-Control", "no-cache")
				}
				fileServer.ServeHTTP(w, r)
				return
			}
		}

		// SPA client-side route fallback -> serve index.html
		indexBytes, err := fs.ReadFile(distFS, "index.html")
		if err != nil {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("PulseGrid server is running. Build frontend with `make build-web` to embed UI."))
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(indexBytes)
	})
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "same-origin")
		next.ServeHTTP(w, r)
	})
}
