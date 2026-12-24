package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pulsegrid/pulsegrid/agent/pullserver"
	"github.com/pulsegrid/pulsegrid/internal/auth"
	"github.com/pulsegrid/pulsegrid/internal/config"
	"github.com/pulsegrid/pulsegrid/internal/ingest"
	"github.com/pulsegrid/pulsegrid/internal/store"
)

func TestFullServerE2EFlow(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "e2e.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	cfg := config.Config{
		DataDir:          dir,
		AdminUser:        "admin",
		AdminPassword:    "SuperSecretPass123!",
		SessionTTL:       time.Hour,
		OfflineAfter:     90 * time.Second,
		TrustProxy:       true,
		IngestMaxBytes:   4 * 1024 * 1024,
		IngestRatePerMin: 300,
		IngestIPPerMin:   600,
	}
	authSvc := auth.NewService(st, cfg, nil)
	if _, err := authSvc.EnsureAdmin(context.Background()); err != nil {
		t.Fatalf("EnsureAdmin: %v", err)
	}
	srv := New(cfg, st, authSvc, nil)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. Healthz
	resp, err := http.Get(ts.URL + "/healthz")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("healthz failed: status=%v err=%v", resp, err)
	}
	_ = resp.Body.Close()

	// 2. Unauthenticated /api/v1/hosts -> 401
	resp, _ = http.Get(ts.URL + "/api/v1/hosts")
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated /api/v1/hosts, got %d", resp.StatusCode)
	}
	_ = resp.Body.Close()

	// 3. Login
	loginBody, _ := json.Marshal(map[string]string{"username": "admin", "password": "SuperSecretPass123!"})
	resp, err = http.Post(ts.URL+"/api/v1/auth/login", "application/json", bytes.NewReader(loginBody))
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("login failed: %v", err)
	}
	cookies := resp.Cookies()
	_ = resp.Body.Close()
	if len(cookies) == 0 {
		t.Fatalf("expected session cookie")
	}

	authedDo := func(method, path string, body any) *http.Response {
		var rdr *bytes.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rdr = bytes.NewReader(b)
		} else {
			rdr = bytes.NewReader(nil)
		}
		req, _ := http.NewRequest(method, ts.URL+path, rdr)
		req.Header.Set("Content-Type", "application/json")
		for _, c := range cookies {
			req.AddCookie(c)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s %s failed: %v", method, path, err)
		}
		return res
	}

	// 4. Create host
	res := authedDo(http.MethodPost, "/api/v1/hosts", map[string]any{
		"name":         "lab-ubuntu-01",
		"tags":         []string{"lab", "docker"},
		"interval_sec": 10,
	})
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("create host expected 201, got %d", res.StatusCode)
	}
	var createResp struct {
		Host           store.Host `json:"host"`
		Token          string     `json:"token"`
		InstallCommand string     `json:"install_command"`
	}
	_ = json.NewDecoder(res.Body).Decode(&createResp)
	_ = res.Body.Close()
	if createResp.Host.ID == "" || !strings.HasPrefix(createResp.Token, "pg_host_") {
		t.Fatalf("unexpected create host response: %+v", createResp)
	}

	// 5. Install script endpoint & injection defense
	resp, _ = http.Get(ts.URL + "/install.sh?token=" + createResp.Token)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("install.sh expected 200, got %d", resp.StatusCode)
	}
	_ = resp.Body.Close()

	respBad, _ := http.Get(ts.URL + "/install.sh?token=bad';rm%20-rf")
	if respBad.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for malicious token in install.sh, got %d", respBad.StatusCode)
	}
	_ = respBad.Body.Close()

	// 6. Agent ingest metrics + container
	now := time.Now().Unix()
	ingestPayload := ingest.MetricsPayload{
		Meta: &store.HostMetaUpdate{
			Hostname:     "test-ubuntu",
			OS:           "linux",
			Platform:     "ubuntu 22.04",
			Arch:         "amd64",
			CPUCores:     16,
			AgentVersion: "v0.1.0-phase1",
		},
		Metrics: []store.HostMetricPoint{
			{TS: now - 15, CPUPct: 14.2, MemPct: 38.5, DiskPct: 55.1, NetRxBPS: 2048, NetTxBPS: 1024, Load1: 0.42},
			{TS: now, CPUPct: 18.8, MemPct: 39.0, DiskPct: 55.1, NetRxBPS: 4096, NetTxBPS: 2048, Load1: 0.55},
		},
		HasContainers: true,
		Containers: []store.ContainerMetric{
			{
				ContainerID:   "a09f307bacfe",
				TS:            now,
				Name:          "aegisops",
				Image:         "aegisops:local",
				State:         "running",
				StatusText:    "Up 3 days",
				CPUPct:        2.4,
				MemUsedBytes:  128 * 1024 * 1024,
				MemLimitBytes: 1024 * 1024 * 1024,
				MemPct:        12.5,
				PIDs:          12,
			},
		},
	}
	b, _ := json.Marshal(ingestPayload)
	ingReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/ingest/v1/metrics", bytes.NewReader(b))
	ingReq.Header.Set("Authorization", "Bearer "+createResp.Token)
	ingRes, err := http.DefaultClient.Do(ingReq)
	if err != nil || ingRes.StatusCode != http.StatusAccepted {
		t.Fatalf("ingest failed: %v", ingRes)
	}
	_ = ingRes.Body.Close()

	// 7. Query host list & verify summary
	listRes := authedDo(http.MethodGet, "/api/v1/hosts", nil)
	var listBody struct {
		Summary struct {
			Total             int     `json:"total"`
			Online            int     `json:"online"`
			ContainersRunning int     `json:"containers_running"`
			AvgCPU            float64 `json:"avg_cpu"`
		} `json:"summary"`
		Hosts []store.HostOverview `json:"hosts"`
	}
	_ = json.NewDecoder(listRes.Body).Decode(&listBody)
	_ = listRes.Body.Close()
	if listBody.Summary.Total != 1 || listBody.Summary.Online != 1 || listBody.Summary.ContainersRunning != 1 {
		t.Fatalf("unexpected fleet summary: %+v", listBody.Summary)
	}

	// 8. Query host metrics & container metrics
	mRes := authedDo(http.MethodGet, "/api/v1/hosts/"+createResp.Host.ID+"/metrics?range=1h", nil)
	var mBody struct {
		Resolution string              `json:"resolution"`
		Points     []store.SeriesPoint `json:"points"`
	}
	_ = json.NewDecoder(mRes.Body).Decode(&mBody)
	_ = mRes.Body.Close()
	if mBody.Resolution != "raw" || len(mBody.Points) != 2 {
		t.Fatalf("unexpected metrics response: res=%s len=%d", mBody.Resolution, len(mBody.Points))
	}

	cmRes := authedDo(http.MethodGet, "/api/v1/hosts/"+createResp.Host.ID+"/containers/a09f307bacfe/metrics?range=1h", nil)
	var cmBody struct {
		Points []store.ContainerMetric `json:"points"`
	}
	_ = json.NewDecoder(cmRes.Body).Decode(&cmBody)
	_ = cmRes.Body.Close()
	if len(cmBody.Points) != 1 {
		t.Fatalf("expected 1 container metric point, got %d", len(cmBody.Points))
	}

	// 9. Rotate token -> old token fails with 401
	rotRes := authedDo(http.MethodPost, "/api/v1/hosts/"+createResp.Host.ID+"/rotate-token", nil)
	if rotRes.StatusCode != http.StatusOK {
		t.Fatalf("rotate token expected 200, got %d", rotRes.StatusCode)
	}
	_ = rotRes.Body.Close()

	oldReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/ingest/v1/heartbeat", strings.NewReader(`{}`))
	oldReq.Header.Set("Authorization", "Bearer "+createResp.Token)
	oldRes, _ := http.DefaultClient.Do(oldReq)
	if oldRes.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for rotated old token, got %d", oldRes.StatusCode)
	}
	_ = oldRes.Body.Close()
}

func TestMonitorAPIE2EFlow(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "monitor_e2e.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	// Local self-signed HTTPS target for real probe checks
	targetSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("campus-service-ok"))
	}))
	defer targetSrv.Close()

	cfg := config.Config{
		DataDir:            dir,
		AdminUser:          "admin",
		AdminPassword:      "SuperSecretPass123!",
		SessionTTL:         time.Hour,
		OfflineAfter:       90 * time.Second,
		TrustProxy:         true,
		IngestMaxBytes:     4 * 1024 * 1024,
		IngestRatePerMin:   300,
		IngestIPPerMin:     600,
		DefaultProxyURL:    "socks5h://defuser:defpass@127.0.0.1:1080",
		ProbeConcurrency:   4,
		RetentionProbeDays: 30,
	}
	authSvc := auth.NewService(st, cfg, nil)
	if _, err := authSvc.EnsureAdmin(context.Background()); err != nil {
		t.Fatalf("EnsureAdmin: %v", err)
	}
	srv := New(cfg, st, authSvc, nil)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Unauthenticated access -> 401
	unauthRes, _ := http.Get(ts.URL + "/api/v1/monitors")
	if unauthRes.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated /api/v1/monitors, got %d", unauthRes.StatusCode)
	}
	_ = unauthRes.Body.Close()

	// Login
	loginBody, _ := json.Marshal(map[string]string{"username": "admin", "password": "SuperSecretPass123!"})
	loginRes, err := http.Post(ts.URL+"/api/v1/auth/login", "application/json", bytes.NewReader(loginBody))
	if err != nil || loginRes.StatusCode != http.StatusOK {
		t.Fatalf("login failed: %v", err)
	}
	cookies := loginRes.Cookies()
	_ = loginRes.Body.Close()

	authedDo := func(method, path string, body any) *http.Response {
		var rdr *bytes.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rdr = bytes.NewReader(b)
		} else {
			rdr = bytes.NewReader(nil)
		}
		req, _ := http.NewRequest(method, ts.URL+path, rdr)
		req.Header.Set("Content-Type", "application/json")
		for _, c := range cookies {
			req.AddCookie(c)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s %s failed: %v", method, path, err)
		}
		return res
	}

	// 1. Dry-run POST /api/v1/monitors/test
	testRes := authedDo(http.MethodPost, "/api/v1/monitors/test", map[string]any{
		"type":        "http",
		"target":      targetSrv.URL,
		"timeout_sec": 5,
		"config": map[string]any{
			"insecure_skip_verify": true,
			"keyword":              "campus-service-ok",
		},
	})
	if testRes.StatusCode != http.StatusOK {
		t.Fatalf("test monitor expected 200, got %d", testRes.StatusCode)
	}
	var testPayload struct {
		Outcome struct {
			OK          bool `json:"ok"`
			StatusCode  int  `json:"status_code"`
			HasTLS      bool `json:"has_tls"`
			TLSVerified bool `json:"tls_verified"`
		} `json:"outcome"`
	}
	_ = json.NewDecoder(testRes.Body).Decode(&testPayload)
	_ = testRes.Body.Close()
	if !testPayload.Outcome.OK || testPayload.Outcome.StatusCode != 200 || !testPayload.Outcome.HasTLS || testPayload.Outcome.TLSVerified {
		t.Fatalf("unexpected test outcome: %+v", testPayload.Outcome)
	}

	// 2. Create monitor with authenticated proxy URL, verify response masks credentials
	createRes := authedDo(http.MethodPost, "/api/v1/monitors", map[string]any{
		"name":              "Campus HTTPS",
		"type":              "http",
		"target":            targetSrv.URL,
		"group_name":        "Campus Cloud",
		"interval_sec":      30,
		"timeout_sec":       5,
		"retry_count":       0,
		"failure_threshold": 3,
		"proxy_url":         "socks5h://bob:mySecretPW@127.0.0.1:1080",
		"config": map[string]any{
			"insecure_skip_verify": true,
			"cert_warn_days":       14,
		},
	})
	if createRes.StatusCode != http.StatusCreated {
		t.Fatalf("create monitor expected 201, got %d", createRes.StatusCode)
	}
	var createRaw bytes.Buffer
	_, _ = createRaw.ReadFrom(createRes.Body)
	_ = createRes.Body.Close()
	if strings.Contains(createRaw.String(), "mySecretPW") || strings.Contains(createRaw.String(), "bob") {
		t.Fatalf("raw proxy credentials leaked in create response: %s", createRaw.String())
	}
	var createdBody struct {
		Monitor store.Monitor `json:"monitor"`
	}
	_ = json.Unmarshal(createRaw.Bytes(), &createdBody)
	monID := createdBody.Monitor.ID
	if monID == "" || createdBody.Monitor.ProxyDisplay != "socks5h://***@127.0.0.1:1080" || !createdBody.Monitor.HasProxyAuth {
		t.Fatalf("unexpected created monitor: %+v", createdBody.Monitor)
	}

	// 3. PATCH editing name & echoing masked proxy_display MUST NOT overwrite stored credentials
	patchRes := authedDo(http.MethodPatch, "/api/v1/monitors/"+monID, map[string]any{
		"name":      "Campus HTTPS Renamed",
		"proxy_url": createdBody.Monitor.ProxyDisplay,
	})
	if patchRes.StatusCode != http.StatusOK {
		t.Fatalf("patch monitor expected 200, got %d", patchRes.StatusCode)
	}
	_ = patchRes.Body.Close()

	stored, err := st.GetMonitorByID(context.Background(), monID)
	if err != nil {
		t.Fatalf("GetMonitorByID: %v", err)
	}
	if stored.Name != "Campus HTTPS Renamed" || stored.ProxyURL != "socks5h://bob:mySecretPW@127.0.0.1:1080" {
		t.Fatalf("PATCH clobbered proxy credentials: name=%q proxy=%q", stored.Name, stored.ProxyURL)
	}

	// 4. Explicitly clear proxy_url so manual check runs directly against targetSrv
	clearRes := authedDo(http.MethodPatch, "/api/v1/monitors/"+monID, map[string]any{
		"proxy_url": "",
	})
	if clearRes.StatusCode != http.StatusOK {
		t.Fatalf("clear proxy expected 200, got %d", clearRes.StatusCode)
	}
	_ = clearRes.Body.Close()

	// 5. Manual check -> status becomes up + TLS info persisted
	chkRes := authedDo(http.MethodPost, "/api/v1/monitors/"+monID+"/check", nil)
	if chkRes.StatusCode != http.StatusOK {
		t.Fatalf("check monitor expected 200, got %d", chkRes.StatusCode)
	}
	var chkBody struct {
		Monitor store.Monitor       `json:"monitor"`
		Result  store.MonitorResult `json:"result"`
	}
	_ = json.NewDecoder(chkRes.Body).Decode(&chkBody)
	_ = chkRes.Body.Close()
	if !chkBody.Result.OK || chkBody.Monitor.Status != store.MonitorStatusUp || chkBody.Monitor.TLSExpiryAt == 0 {
		t.Fatalf("unexpected manual check result: mon=%+v res=%+v", chkBody.Monitor, chkBody.Result)
	}

	// 6. List monitors -> check summary, masked default proxy, recent_checks
	listRes := authedDo(http.MethodGet, "/api/v1/monitors", nil)
	if listRes.StatusCode != http.StatusOK {
		t.Fatalf("list monitors expected 200, got %d", listRes.StatusCode)
	}
	var listRaw bytes.Buffer
	_, _ = listRaw.ReadFrom(listRes.Body)
	_ = listRes.Body.Close()
	if strings.Contains(listRaw.String(), "defpass") {
		t.Fatalf("default proxy password leaked in list response: %s", listRaw.String())
	}
	var listBody struct {
		DefaultProxyConfigured bool   `json:"default_proxy_configured"`
		DefaultProxyDisplay    string `json:"default_proxy_display"`
		Summary                struct {
			Total     int     `json:"total"`
			Up        int     `json:"up"`
			Uptime24h float64 `json:"uptime_24h"`
		} `json:"summary"`
		Monitors []struct {
			ID           string                   `json:"id"`
			RecentChecks []store.MonitorHeartbeat `json:"recent_checks"`
		} `json:"monitors"`
	}
	_ = json.Unmarshal(listRaw.Bytes(), &listBody)
	if !listBody.DefaultProxyConfigured || listBody.DefaultProxyDisplay != "socks5h://***@127.0.0.1:1080" {
		t.Fatalf("unexpected default proxy display: %+v", listBody)
	}
	if listBody.Summary.Total != 1 || listBody.Summary.Up != 1 || listBody.Summary.Uptime24h != 100 || len(listBody.Monitors[0].RecentChecks) != 1 {
		t.Fatalf("unexpected list response: %+v", listBody)
	}

	// 7. Get monitor detail + results
	getRes := authedDo(http.MethodGet, "/api/v1/monitors/"+monID, nil)
	if getRes.StatusCode != http.StatusOK {
		t.Fatalf("get monitor expected 200, got %d", getRes.StatusCode)
	}
	_ = getRes.Body.Close()

	resList := authedDo(http.MethodGet, "/api/v1/monitors/"+monID+"/results?range=24h", nil)
	if resList.StatusCode != http.StatusOK {
		t.Fatalf("get results expected 200, got %d", resList.StatusCode)
	}
	_ = resList.Body.Close()

	// 8. Delete monitor
	delRes := authedDo(http.MethodDelete, "/api/v1/monitors/"+monID, nil)
	if delRes.StatusCode != http.StatusOK {
		t.Fatalf("delete monitor expected 200, got %d", delRes.StatusCode)
	}
	_ = delRes.Body.Close()
}

func TestIncidentAlertAPIE2EFlow(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "alert_e2e.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	// Controllable target service (starts failing with 503)
	var targetHealthy atomic.Bool
	targetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if targetHealthy.Load() {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("ok"))
			return
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer targetSrv.Close()

	// Local mock webhook receiver capturing delivered payloads & signatures
	var hookMu sync.Mutex
	var hookEvents []string
	var hookPayloads []string
	hookSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body struct {
			Event string `json:"event"`
		}
		_ = json.Unmarshal(raw, &body)
		hookMu.Lock()
		hookEvents = append(hookEvents, body.Event)
		hookPayloads = append(hookPayloads, string(raw))
		hookMu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer hookSrv.Close()

	cfg := config.Config{
		DataDir:               dir,
		PublicURL:             "https://pulsegrid.example.com",
		AdminUser:             "admin",
		AdminPassword:         "SuperSecretPass123!",
		SessionTTL:            time.Hour,
		OfflineAfter:          90 * time.Second,
		TrustProxy:            true,
		IngestMaxBytes:        4 * 1024 * 1024,
		IngestRatePerMin:      300,
		IngestIPPerMin:        600,
		ProbeConcurrency:      4,
		RetentionProbeDays:    30,
		RetentionIncidentDays: 90,
	}
	authSvc := auth.NewService(st, cfg, nil)
	if _, err := authSvc.EnsureAdmin(context.Background()); err != nil {
		t.Fatalf("EnsureAdmin: %v", err)
	}
	srv := New(cfg, st, authSvc, nil)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	t.Cleanup(func() { srv.WaitBackground() })

	// 1. Unauthenticated guards -> 401
	for _, p := range []string{"/api/v1/incidents", "/api/v1/alert-rules", "/api/v1/alert-channels", "/api/v1/silences"} {
		resp, _ := http.Get(ts.URL + p)
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("expected 401 for unauthenticated %s, got %d", p, resp.StatusCode)
		}
		_ = resp.Body.Close()
	}

	// Login
	loginBody, _ := json.Marshal(map[string]string{"username": "admin", "password": "SuperSecretPass123!"})
	loginRes, err := http.Post(ts.URL+"/api/v1/auth/login", "application/json", bytes.NewReader(loginBody))
	if err != nil || loginRes.StatusCode != http.StatusOK {
		t.Fatalf("login failed: %v", err)
	}
	cookies := loginRes.Cookies()
	_ = loginRes.Body.Close()

	authedDo := func(method, path string, body any) *http.Response {
		var rdr *bytes.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rdr = bytes.NewReader(b)
		} else {
			rdr = bytes.NewReader(nil)
		}
		req, _ := http.NewRequest(method, ts.URL+path, rdr)
		req.Header.Set("Content-Type", "application/json")
		for _, c := range cookies {
			req.AddCookie(c)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s %s failed: %v", method, path, err)
		}
		return res
	}

	// 2. Verify 7 built-in alert rules are seeded
	rulesRes := authedDo(http.MethodGet, "/api/v1/alert-rules", nil)
	if rulesRes.StatusCode != http.StatusOK {
		t.Fatalf("list rules expected 200, got %d", rulesRes.StatusCode)
	}
	var rulesBody struct {
		Rules []store.AlertRule `json:"rules"`
	}
	_ = json.NewDecoder(rulesRes.Body).Decode(&rulesBody)
	_ = rulesRes.Body.Close()
	if len(rulesBody.Rules) != 7 {
		t.Fatalf("expected 7 builtin alert rules, got %d", len(rulesBody.Rules))
	}

	// 3. Create webhook notification channel with secret & proxy creds -> verify strict masking
	chRes := authedDo(http.MethodPost, "/api/v1/alert-channels", map[string]any{
		"name":              "Ops Webhook",
		"type":              "webhook",
		"enabled":           true,
		"notify_on_resolve": true,
		"min_severity":      "warning",
		"proxy_url":         "socks5h://u1:superProxySecret@127.0.0.1:1080",
		"config": map[string]any{
			"url":    hookSrv.URL + "/hook/secretTokenPath?api_key=leakQueryKey",
			"secret": "myHmacSecret99",
		},
	})
	if chRes.StatusCode != http.StatusCreated {
		t.Fatalf("create channel expected 201, got %d", chRes.StatusCode)
	}
	rawChBytes, _ := io.ReadAll(chRes.Body)
	_ = chRes.Body.Close()
	for _, secret := range []string{"superProxySecret", "secretTokenPath", "leakQueryKey", "myHmacSecret99"} {
		if strings.Contains(string(rawChBytes), secret) {
			t.Fatalf("secret %q leaked in channel response: %s", secret, string(rawChBytes))
		}
	}
	var chBody struct {
		Channel store.NotificationChannel `json:"channel"`
	}
	_ = json.Unmarshal(rawChBytes, &chBody)
	chID := chBody.Channel.ID

	// 4. PATCH channel echoing masked URL & proxy_display MUST NOT overwrite secrets
	patchChRes := authedDo(http.MethodPatch, "/api/v1/alert-channels/"+chID, map[string]any{
		"name":      "Ops Webhook v2",
		"proxy_url": chBody.Channel.ProxyDisplay,
		"config": map[string]any{
			"url":    chBody.Channel.MaskedConfig.URLDisplay,
			"secret": "***",
		},
	})
	if patchChRes.StatusCode != http.StatusOK {
		t.Fatalf("patch channel expected 200, got %d", patchChRes.StatusCode)
	}
	_ = patchChRes.Body.Close()

	storedCh, err := st.GetNotificationChannelByID(context.Background(), chID)
	if err != nil {
		t.Fatalf("GetNotificationChannelByID: %v", err)
	}
	if storedCh.Config.Secret != "myHmacSecret99" || !strings.Contains(storedCh.Config.URL, "secretTokenPath") || storedCh.ProxyURL != "socks5h://u1:superProxySecret@127.0.0.1:1080" {
		t.Fatalf("PATCH overwrote channel secrets: %+v proxy=%q", storedCh.Config, storedCh.ProxyURL)
	}

	// Clear proxy so mock webhook can be reached directly, then run SendTest (must NOT create incident)
	clearProxyRes := authedDo(http.MethodPatch, "/api/v1/alert-channels/"+chID, map[string]any{"proxy_url": ""})
	if clearProxyRes.StatusCode != http.StatusOK {
		t.Fatalf("clear channel proxy expected 200, got %d", clearProxyRes.StatusCode)
	}
	_ = clearProxyRes.Body.Close()

	testChRes := authedDo(http.MethodPost, "/api/v1/alert-channels/"+chID+"/test", nil)
	if testChRes.StatusCode != http.StatusOK {
		t.Fatalf("test channel expected 200, got %d", testChRes.StatusCode)
	}
	var testChBody struct {
		OK bool `json:"ok"`
	}
	_ = json.NewDecoder(testChRes.Body).Decode(&testChBody)
	_ = testChRes.Body.Close()
	if !testChBody.OK {
		t.Fatalf("expected test notification ok=true")
	}
	activeAfterTest, _ := st.ListActiveIncidents(context.Background())
	if len(activeAfterTest) != 0 {
		t.Fatalf("test notification polluted incidents table: %+v", activeAfterTest)
	}

	// 5. Create failing monitor (failure_threshold=1) and trigger CheckNow -> opens Incident via OnStateChange!
	monRes := authedDo(http.MethodPost, "/api/v1/monitors", map[string]any{
		"name":              "Campus Gateway",
		"type":              "http",
		"target":            targetSrv.URL,
		"interval_sec":      60,
		"timeout_sec":       5,
		"retry_count":       0,
		"failure_threshold": 1,
	})
	if monRes.StatusCode != http.StatusCreated {
		t.Fatalf("create monitor expected 201, got %d", monRes.StatusCode)
	}
	var monBody struct {
		Monitor store.Monitor `json:"monitor"`
	}
	_ = json.NewDecoder(monRes.Body).Decode(&monBody)
	_ = monRes.Body.Close()

	chkRes := authedDo(http.MethodPost, "/api/v1/monitors/"+monBody.Monitor.ID+"/check", nil)
	if chkRes.StatusCode != http.StatusOK {
		t.Fatalf("check monitor expected 200, got %d", chkRes.StatusCode)
	}
	_ = chkRes.Body.Close()
	srv.AlertEngine().WaitNotifications()

	// Verify incident opened, webhook delivered with PG_PUBLIC_URL link, and summary reports 1 active
	incListRes := authedDo(http.MethodGet, "/api/v1/incidents?status=active", nil)
	if incListRes.StatusCode != http.StatusOK {
		t.Fatalf("list incidents expected 200, got %d", incListRes.StatusCode)
	}
	var incListBody struct {
		Summary   store.IncidentSummary `json:"summary"`
		Incidents []store.Incident      `json:"incidents"`
	}
	_ = json.NewDecoder(incListRes.Body).Decode(&incListBody)
	_ = incListRes.Body.Close()
	if incListBody.Summary.ActiveTotal != 1 || len(incListBody.Incidents) != 1 {
		t.Fatalf("expected 1 active incident, got summary=%+v len=%d", incListBody.Summary, len(incListBody.Incidents))
	}
	incID := incListBody.Incidents[0].ID

	hookMu.Lock()
	gotEvents := append([]string(nil), hookEvents...)
	gotPayloads := append([]string(nil), hookPayloads...)
	hookMu.Unlock()
	if len(gotEvents) < 2 || gotEvents[len(gotEvents)-1] != "triggered" {
		t.Fatalf("expected test + triggered webhook events, got %v", gotEvents)
	}
	if !strings.Contains(gotPayloads[len(gotPayloads)-1], "https://pulsegrid.example.com/incidents/"+incID) {
		t.Fatalf("expected PG_PUBLIC_URL detail link in webhook payload, got %s", gotPayloads[len(gotPayloads)-1])
	}

	// 6. Ack + Comment + Manual Resolve via HTTP API -> must arm manualSuppressed so EvaluateOnce does NOT re-open!
	ackRes := authedDo(http.MethodPost, "/api/v1/incidents/"+incID+"/ack", map[string]any{"comment": "investigating"})
	if ackRes.StatusCode != http.StatusOK {
		t.Fatalf("ack expected 200, got %d", ackRes.StatusCode)
	}
	_ = ackRes.Body.Close()

	cmtRes := authedDo(http.MethodPost, "/api/v1/incidents/"+incID+"/comments", map[string]any{"message": "restarting gateway"})
	if cmtRes.StatusCode != http.StatusCreated {
		t.Fatalf("comment expected 201, got %d", cmtRes.StatusCode)
	}
	_ = cmtRes.Body.Close()

	resRes := authedDo(http.MethodPost, "/api/v1/incidents/"+incID+"/resolve", map[string]any{"message": "acknowledged maintenance"})
	if resRes.StatusCode != http.StatusOK {
		t.Fatalf("manual resolve expected 200, got %d", resRes.StatusCode)
	}
	_ = resRes.Body.Close()

	// Run EvaluateOnce while monitor is STILL down -> manualSuppressed must prevent re-opening!
	if err := srv.AlertEngine().EvaluateOnce(context.Background()); err != nil {
		t.Fatalf("EvaluateOnce after manual resolve: %v", err)
	}
	activeAfterResolve, _ := st.ListActiveIncidents(context.Background())
	if len(activeAfterResolve) != 0 {
		t.Fatalf("expected manual resolve suppression to prevent immediate re-open, got %d active", len(activeAfterResolve))
	}

	// 7. Create & delete 1-click silence (duration_minutes=60)
	silRes := authedDo(http.MethodPost, "/api/v1/silences", map[string]any{
		"name":             "Mute Campus Gateway",
		"entity_type":      "probe",
		"entity_id":        monBody.Monitor.ID,
		"duration_minutes": 60,
		"comment":          "patching",
	})
	if silRes.StatusCode != http.StatusCreated {
		t.Fatalf("create silence expected 201, got %d", silRes.StatusCode)
	}
	var silBody struct {
		Silence store.Silence `json:"silence"`
	}
	_ = json.NewDecoder(silRes.Body).Decode(&silBody)
	_ = silRes.Body.Close()
	if silBody.Silence.ID == "" || silBody.Silence.CreatedBy != "admin" {
		t.Fatalf("unexpected silence: %+v", silBody.Silence)
	}

	delSilRes := authedDo(http.MethodDelete, "/api/v1/silences/"+silBody.Silence.ID, nil)
	if delSilRes.StatusCode != http.StatusOK {
		t.Fatalf("delete silence expected 200, got %d", delSilRes.StatusCode)
	}
	_ = delSilRes.Body.Close()

	// 8. Runtime settings GET/PATCH notify_lang persists to SQLite & updates Dispatcher live
	setRes := authedDo(http.MethodPatch, "/api/v1/settings", map[string]any{"notify_lang": "zh-CN"})
	if setRes.StatusCode != http.StatusOK {
		t.Fatalf("patch settings expected 200, got %d", setRes.StatusCode)
	}
	var setBody struct {
		NotifyLang string `json:"notify_lang"`
	}
	_ = json.NewDecoder(setRes.Body).Decode(&setBody)
	_ = setRes.Body.Close()
	if setBody.NotifyLang != "zh-CN" || srv.AlertEngine().Dispatcher().NotifyLang() != "zh-CN" {
		t.Fatalf("expected notify_lang zh-CN persisted, got body=%+v disp=%s", setBody, srv.AlertEngine().Dispatcher().NotifyLang())
	}
}

func TestPrometheusHostAPIE2EFlow(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "prom_api_e2e.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	var scrapeCount atomic.Int32
	mockProm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := scrapeCount.Add(1)
		w.Header().Set("Content-Type", "text/plain; version=0.0.4")
		rx := 1000000 + int(n)*50000
		tx := 500000 + int(n)*25000
		idle := 800 + int(n)*20
		soft := 40 + int(n)*5
		_, _ = io.WriteString(w, strings.Join([]string{
			`node_uname_info{nodename="OpenWrt-Node",release="6.6.122",machine="aarch64"} 1`,
			`node_boot_time_seconds 1797146999`,
			`node_time_seconds 1797574000`,
			`node_cpu_seconds_total{cpu="cpu0",mode="user"} 100`,
			`node_cpu_seconds_total{cpu="cpu0",mode="system"} 50`,
			`node_cpu_seconds_total{cpu="cpu0",mode="idle"} ` + strconv.Itoa(idle),
			`node_cpu_seconds_total{cpu="cpu0",mode="softirq"} ` + strconv.Itoa(soft),
			`node_memory_MemTotal_bytes 239284224`,
			`node_memory_MemAvailable_bytes 80000000`,
			`node_nf_conntrack_entries 1800`,
			`node_nf_conntrack_entries_limit 65536`,
			`node_network_receive_bytes_total{device="eth1"} ` + strconv.Itoa(rx),
			`node_network_transmit_bytes_total{device="eth1"} ` + strconv.Itoa(tx),
			`campus_ua3f_up 1`,
			`campus_ua3f_tc_ebpf_up 1`,
			`campus_ttl_hl_128_ok 1`,
			`campus_wan6_keepalive_ok 1`,
			`campus_auth_ok 1`,
		}, "\n")+"\n")
	}))
	defer mockProm.Close()

	cfg := config.Config{
		DataDir:          dir,
		AdminUser:        "admin",
		AdminPassword:    "SuperSecretPass123!",
		SessionTTL:       time.Hour,
		OfflineAfter:     90 * time.Second,
		IngestMaxBytes:   4 * 1024 * 1024,
		IngestRatePerMin: 300,
		IngestIPPerMin:   600,
	}
	authSvc := auth.NewService(st, cfg, nil)
	if _, err := authSvc.EnsureAdmin(context.Background()); err != nil {
		t.Fatalf("EnsureAdmin: %v", err)
	}
	srv := New(cfg, st, authSvc, nil)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Login as admin
	loginBody, _ := json.Marshal(map[string]string{"username": "admin", "password": "SuperSecretPass123!"})
	loginRes, err := http.Post(ts.URL+"/api/v1/auth/login", "application/json", bytes.NewReader(loginBody))
	if err != nil || loginRes.StatusCode != http.StatusOK {
		t.Fatalf("login failed: %v", err)
	}
	cookies := loginRes.Cookies()
	_ = loginRes.Body.Close()

	authedDo := func(method, path string, body any) *http.Response {
		var rdr *bytes.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rdr = bytes.NewReader(b)
		} else {
			rdr = bytes.NewReader(nil)
		}
		req, _ := http.NewRequest(method, ts.URL+path, rdr)
		req.Header.Set("Content-Type", "application/json")
		for _, c := range cookies {
			req.AddCookie(c)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s %s failed: %v", method, path, err)
		}
		return res
	}

	// 1. Reject malformed scrape_url on POST /api/v1/hosts
	badRes := authedDo(http.MethodPost, "/api/v1/hosts", map[string]any{
		"name":        "Bad Router",
		"source_type": "prometheus",
		"scrape_url":  "ftp://192.168.1.1/metrics",
	})
	if badRes.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for malformed scrape_url, got %d", badRes.StatusCode)
	}
	_ = badRes.Body.Close()

	// 2. Create valid Prometheus host -> 201, seeds router alert rules
	createRes := authedDo(http.MethodPost, "/api/v1/hosts", map[string]any{
		"name":          "NX30 Test",
		"source_type":   "prometheus",
		"scrape_url":    mockProm.URL + "/metrics",
		"interval_sec":  30,
		"router_role":   "gateway",
		"wan_interface": "eth1",
		"tags":          []string{"router", "campus"},
	})
	if createRes.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 creating prom host, got %d", createRes.StatusCode)
	}
	var created struct {
		Host store.Host `json:"host"`
	}
	_ = json.NewDecoder(createRes.Body).Decode(&created)
	_ = createRes.Body.Close()
	hostID := created.Host.ID
	if !created.Host.Config.IsPrometheusPull() || created.Host.Config.DockerEnabled {
		t.Fatalf("unexpected created prom host config: %+v", created.Host.Config)
	}

	// Verify 3 router alert rules were seeded
	rules, _ := st.ListAlertRules(context.Background())
	foundRouterRules := 0
	for _, r := range rules {
		if r.RuleType == store.RuleTypeRouterConntrack || r.RuleType == store.RuleTypeRouterSoftIRQ || r.RuleType == store.RuleTypeRouterGuard {
			foundRouterRules++
		}
	}
	if foundRouterRules != 3 {
		t.Fatalf("expected 3 default router alert rules seeded, got %d", foundRouterRules)
	}

	// 3. On-demand POST /api/v1/hosts/{id}/scrape (two scrapes separated by 600ms -> writes router_points!)
	s1 := authedDo(http.MethodPost, "/api/v1/hosts/"+hostID+"/scrape", nil)
	if s1.StatusCode != http.StatusOK {
		t.Fatalf("scrape 1 expected 200, got %d", s1.StatusCode)
	}
	_ = s1.Body.Close()

	time.Sleep(650 * time.Millisecond)

	s2 := authedDo(http.MethodPost, "/api/v1/hosts/"+hostID+"/scrape", nil)
	if s2.StatusCode != http.StatusOK {
		t.Fatalf("scrape 2 expected 200, got %d", s2.StatusCode)
	}
	_ = s2.Body.Close()

	// 4. Verify GET /api/v1/hosts/{id} returns router_snapshot & GET /metrics returns router_points
	getRes := authedDo(http.MethodGet, "/api/v1/hosts/"+hostID, nil)
	if getRes.StatusCode != http.StatusOK {
		t.Fatalf("GET host expected 200, got %d", getRes.StatusCode)
	}
	var detail struct {
		Host           store.HostOverview    `json:"host"`
		RouterSnapshot *store.RouterSnapshot `json:"router_snapshot"`
	}
	_ = json.NewDecoder(getRes.Body).Decode(&detail)
	_ = getRes.Body.Close()
	if detail.RouterSnapshot == nil || detail.RouterSnapshot.ConntrackEntries != 1800 || detail.Host.Router == nil {
		t.Fatalf("expected populated router_snapshot and host.router, got %+v", detail)
	}

	metRes := authedDo(http.MethodGet, "/api/v1/hosts/"+hostID+"/metrics?range=1h", nil)
	if metRes.StatusCode != http.StatusOK {
		t.Fatalf("GET metrics expected 200, got %d", metRes.StatusCode)
	}
	var metBody struct {
		Points       []store.SeriesPoint       `json:"points"`
		RouterPoints []store.RouterMetricPoint `json:"router_points"`
	}
	_ = json.NewDecoder(metRes.Body).Decode(&metBody)
	_ = metRes.Body.Close()
	if len(metBody.Points) == 0 || len(metBody.RouterPoints) == 0 {
		t.Fatalf("expected non-empty points & router_points, got pts=%d rpts=%d", len(metBody.Points), len(metBody.RouterPoints))
	}

	// 5. PATCH with malformed scrape_url -> 400
	badPatch := authedDo(http.MethodPatch, "/api/v1/hosts/"+hostID, map[string]any{
		"scrape_url": "not-a-valid-url",
	})
	if badPatch.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 on malformed PATCH scrape_url, got %d", badPatch.StatusCode)
	}
	_ = badPatch.Body.Close()

	// 6. PATCH switching prometheus -> agent clears router_snapshot!
	switchAgent := authedDo(http.MethodPatch, "/api/v1/hosts/"+hostID, map[string]any{
		"source_type": "agent",
	})
	if switchAgent.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 switching to agent, got %d", switchAgent.StatusCode)
	}
	_ = switchAgent.Body.Close()

	getAfterAgent := authedDo(http.MethodGet, "/api/v1/hosts/"+hostID, nil)
	var detailAfter struct {
		Host           store.HostOverview    `json:"host"`
		RouterSnapshot *store.RouterSnapshot `json:"router_snapshot"`
	}
	_ = json.NewDecoder(getAfterAgent.Body).Decode(&detailAfter)
	_ = getAfterAgent.Body.Close()
	if detailAfter.RouterSnapshot != nil || detailAfter.Host.Router != nil {
		t.Fatalf("expected router snapshot cleared after switching to agent, got %+v", detailAfter)
	}

	// 7. DELETE cleans up host cleanly
	delRes := authedDo(http.MethodDelete, "/api/v1/hosts/"+hostID, nil)
	if delRes.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 deleting host, got %d", delRes.StatusCode)
	}
	_ = delRes.Body.Close()
}

func TestAgentPullAndDatabaseAPIE2E(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "db_e2e.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	cfg := config.Config{
		DataDir:          dir,
		AdminUser:        "admin",
		AdminPassword:    "SuperSecretPass123!",
		SessionTTL:       time.Hour,
		OfflineAfter:     90 * time.Second,
		IngestMaxBytes:   4 * 1024 * 1024,
		IngestRatePerMin: 300,
		IngestIPPerMin:   600,
	}
	authSvc := auth.NewService(st, cfg, nil)
	if _, err := authSvc.EnsureAdmin(context.Background()); err != nil {
		t.Fatalf("EnsureAdmin: %v", err)
	}

	srv := New(cfg, st, authSvc, nil)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	t.Cleanup(srv.WaitBackground)

	loginBody, _ := json.Marshal(map[string]string{"username": "admin", "password": cfg.AdminPassword})
	loginRes, err := http.Post(ts.URL+"/api/v1/auth/login", "application/json", bytes.NewReader(loginBody))
	if err != nil || loginRes.StatusCode != http.StatusOK {
		t.Fatalf("login failed: %v", err)
	}
	cookies := loginRes.Cookies()
	_ = loginRes.Body.Close()

	authedDo := func(method, path string, body any) *http.Response {
		var rdr *bytes.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rdr = bytes.NewReader(b)
		} else {
			rdr = bytes.NewReader(nil)
		}
		req, _ := http.NewRequest(method, ts.URL+path, rdr)
		req.Header.Set("Content-Type", "application/json")
		for _, c := range cookies {
			req.AddCookie(c)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s %s failed: %v", method, path, err)
		}
		return res
	}

	// 1. Create passive agent_pull host with DB monitoring and authenticated proxy URL; verify proxy secret redaction
	createRes := authedDo(http.MethodPost, "/api/v1/hosts", map[string]any{
		"name":        "cloud-ograc-114",
		"source_type": "agent_pull",
		"pull_url":    "http://127.0.0.1:9109",
		"proxy_url":   "socks5://student:secretpass@127.0.0.1:51080",
		"db_enabled":  true,
		"tags":        []string{"opengauss", "ograc"},
	})
	if createRes.StatusCode != http.StatusCreated {
		b, _ := io.ReadAll(createRes.Body)
		t.Fatalf("expected 201 creating agent_pull host, got %d: %s", createRes.StatusCode, string(b))
	}
	var created struct {
		Host        store.Host `json:"host"`
		Token       string     `json:"token"`
		PullCommand string     `json:"pull_command"`
	}
	_ = json.NewDecoder(createRes.Body).Decode(&created)
	_ = createRes.Body.Close()

	if created.Host.Config.ProxyURL != "" || created.Host.Config.ProxyDisplay != "socks5://***@127.0.0.1:51080" {
		t.Fatalf("expected proxy credentials redacted in API response, got %+v", created.Host.Config)
	}
	if !strings.Contains(created.PullCommand, "--listen") {
		t.Fatalf("expected --listen in pull_command, got %q", created.PullCommand)
	}

	// Verify PATCH with masked placeholder "***" does NOT overwrite stored proxy secret
	patchMasked := authedDo(http.MethodPatch, "/api/v1/hosts/"+created.Host.ID, map[string]any{
		"proxy_url": "socks5://***@127.0.0.1:51080",
	})
	if patchMasked.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on masked PATCH, got %d", patchMasked.StatusCode)
	}
	_ = patchMasked.Body.Close()
	rawStored, err := st.GetHostByID(context.Background(), created.Host.ID)
	if err != nil || rawStored.Config.ProxyURL != "socks5://student:secretpass@127.0.0.1:51080" {
		t.Fatalf("stored proxy secret was overwritten: %+v (err=%v)", rawStored.Config.ProxyURL, err)
	}

	// 2. Start live passive pullserver.Server with the issued token, clear proxy to direct localhost, test & pull!
	pullAgent := pullserver.New(created.Token, 60)
	now := time.Now().Unix()
	pullAgent.Update(
		&store.HostMetaUpdate{Hostname: "ograc-node0", OS: "linux", Arch: "arm64", CPUCores: 8},
		store.HostMetricPoint{TS: now, CPUPct: 31.2, MemPct: 54.0},
		nil,
		false,
		&store.DBSnapshot{
			TS:       now,
			Status:   store.DBStatusDegraded,
			Engine:   "openGauss + oGRAC",
			Version:  "7.0.0-RC3",
			Role:     "Reformer",
			ReadOnly: true,
			Point: store.DBMetricPoint{
				TS:             now,
				Up:             true,
				PingMS:         1.5,
				SessionsTotal:  18,
				SessionsActive: 3,
				MaxConnections: 200,
				TPSCommit:      210.5,
				CacheHitPct:    99.1,
				ReadOnly:       true,
			},
			Payload: store.DBSnapshotPayload{
				Port: 1611,
				OGRAC: &store.OGRACClusterInfo{
					Detected:              true,
					CMSOnline:             true,
					DSSOnline:             true,
					OGRACDOnline:          true,
					NodeCount:             1,
					OnlineNodes:           1,
					ReformerNodeID:        0,
					DiskReadOnlyTriggered: true,
				},
				Params: []store.DBParamItem{
					{
						Name:         "ENABLE_DUAL_CLUSTER",
						Category:     "ogracd",
						RuntimeValue: "FALSE",
						FileValue:    "TRUE",
						HasRuntime:   true,
						HasFile:      true,
					},
				},
			},
		},
	)
	agentTS := httptest.NewServer(pullAgent.Handler())
	defer agentTS.Close()

	patchDirect := authedDo(http.MethodPatch, "/api/v1/hosts/"+created.Host.ID, map[string]any{
		"pull_url":  agentTS.URL,
		"proxy_url": "",
	})
	if patchDirect.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 updating pull_url, got %d", patchDirect.StatusCode)
	}
	_ = patchDirect.Body.Close()

	testPullRes := authedDo(http.MethodPost, "/api/v1/hosts/test-pull", map[string]any{
		"host_id":  created.Host.ID,
		"pull_url": agentTS.URL,
	})
	if testPullRes.StatusCode != http.StatusOK {
		t.Fatalf("test-pull expected 200, got %d", testPullRes.StatusCode)
	}
	var testBody struct {
		OK         bool   `json:"ok"`
		DBDetected bool   `json:"db_detected"`
		DBEngine   string `json:"db_engine"`
	}
	_ = json.NewDecoder(testPullRes.Body).Decode(&testBody)
	_ = testPullRes.Body.Close()
	if !testBody.OK || !testBody.DBDetected || testBody.DBEngine != "openGauss + oGRAC" {
		t.Fatalf("unexpected test-pull body: %+v", testBody)
	}

	scrapeRes := authedDo(http.MethodPost, "/api/v1/hosts/"+created.Host.ID+"/scrape", nil)
	if scrapeRes.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(scrapeRes.Body)
		t.Fatalf("scrape expected 200, got %d: %s", scrapeRes.StatusCode, string(b))
	}
	_ = scrapeRes.Body.Close()

	// 3. Verify GET /api/v1/databases and GET /api/v1/databases/{id}
	dbListRes := authedDo(http.MethodGet, "/api/v1/databases", nil)
	if dbListRes.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/databases expected 200, got %d", dbListRes.StatusCode)
	}
	var dbList struct {
		Summary struct {
			Total           int `json:"total"`
			ParamDriftTotal int `json:"param_drift_total"`
			ReadOnlyCount   int `json:"read_only_count"`
		} `json:"summary"`
	}
	_ = json.NewDecoder(dbListRes.Body).Decode(&dbList)
	_ = dbListRes.Body.Close()
	if dbList.Summary.Total != 1 || dbList.Summary.ParamDriftTotal != 1 || dbList.Summary.ReadOnlyCount != 1 {
		t.Fatalf("unexpected databases summary: %+v", dbList.Summary)
	}

	// 4. Verify oGRAC alert rule evaluates and fires cleanly when duration=0
	_, _ = st.DB().Exec(`UPDATE alert_rules SET duration_sec = 0 WHERE id = 'builtin-db-ograc-cluster'`)
	if err := srv.AlertEngine().EvaluateOnce(context.Background()); err != nil {
		t.Fatalf("EvaluateOnce: %v", err)
	}
	srv.AlertEngine().WaitNotifications()
	activeIncs, err := st.ListActiveIncidents(context.Background())
	if err != nil || len(activeIncs) == 0 {
		t.Fatalf("expected active oGRAC cluster incident, got %d (err=%v)", len(activeIncs), err)
	}
}
