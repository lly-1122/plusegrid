package alert

import (
	"bufio"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pulsegrid/pulsegrid/internal/store"
)

func openAlertTestStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "alert.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func TestAllFiveChannelsPayloadsSignaturesAndPublicURL(t *testing.T) {
	now := time.Unix(1700000500, 0)
	inc := store.Incident{
		ID:            "inc-42",
		RuleID:        "builtin-host-cpu",
		RuleName:      "High Host CPU",
		DedupKey:      "rule:builtin-host-cpu:host:h1",
		EntityType:    store.EntityTypeHost,
		EntityID:      "h1",
		EntityName:    "web_prod_01",
		Severity:      store.SeverityCritical,
		Status:        store.IncidentStatusResolved,
		Title:         "High CPU usage on web_prod_01 (96.5%)",
		Summary:       "CPU usage on web_prod_01 reached 96.5%",
		SnapshotJSON:  `{"cpu_pct":96.5,"mem_pct":70.0}`,
		TriggeredAt:   1700000200,
		ResolvedAt:    1700000500,
		ResolveReason: store.ResolveReasonAuto,
	}

	// 1. Webhook with custom header + HMAC-SHA256 signature + PublicURL
	t.Run("webhook_with_hmac_and_public_url", func(t *testing.T) {
		var gotBody []byte
		var gotSig, gotCustomHdr string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotSig = r.Header.Get("X-PulseGrid-Signature")
			gotCustomHdr = r.Header.Get("X-Custom-Auth")
			gotBody, _ = io.ReadAll(r.Body)
			w.WriteHeader(http.StatusOK)
		}))
		defer srv.Close()

		d := NewDispatcher(nil, DispatcherOptions{
			PublicURL:      "https://pulse.example.com/",
			RequestTimeout: 3 * time.Second,
			RetryDelay:     10 * time.Millisecond,
			NowFn:          func() time.Time { return now },
		})
		ch := store.NotificationChannel{
			Type: store.ChannelTypeWebhook,
			Config: store.ChannelConfig{
				URL:     srv.URL,
				Secret:  "my-hmac-secret",
				Headers: map[string]string{"X-Custom-Auth": "token-123"},
			},
		}
		payload := d.buildPayload(NotifyEventResolved, inc, now.Unix())
		if err := d.SendToChannel(context.Background(), ch, payload); err != nil {
			t.Fatalf("SendToChannel webhook: %v", err)
		}
		if gotCustomHdr != "token-123" {
			t.Fatalf("expected custom header token-123, got %q", gotCustomHdr)
		}
		mac := hmac.New(sha256.New, []byte("my-hmac-secret"))
		mac.Write(gotBody)
		wantSig := "sha256=" + hex.EncodeToString(mac.Sum(nil))
		if gotSig != wantSig {
			t.Fatalf("HMAC signature mismatch: got %q want %q", gotSig, wantSig)
		}
		var parsed map[string]any
		if err := json.Unmarshal(gotBody, &parsed); err != nil {
			t.Fatalf("unmarshal webhook body: %v", err)
		}
		if parsed["detail_url"] != "https://pulse.example.com/incidents/inc-42" {
			t.Fatalf("unexpected detail_url: %v", parsed["detail_url"])
		}
		if parsed["mttr_human"] != "5m" || parsed["mttr_sec"] != float64(300) {
			t.Fatalf("unexpected MTTR fields: sec=%v human=%v", parsed["mttr_sec"], parsed["mttr_human"])
		}
		if parsed["snapshot"] == nil {
			t.Fatalf("expected snapshot in webhook payload")
		}
	})

	// 2. Webhook without PublicURL must gracefully omit detail_url
	t.Run("webhook_omits_detail_url_when_public_url_empty", func(t *testing.T) {
		var gotBody []byte
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotBody, _ = io.ReadAll(r.Body)
			w.WriteHeader(http.StatusOK)
		}))
		defer srv.Close()

		d := NewDispatcher(nil, DispatcherOptions{
			PublicURL:      "",
			RequestTimeout: 3 * time.Second,
			RetryDelay:     10 * time.Millisecond,
			NowFn:          func() time.Time { return now },
		})
		ch := store.NotificationChannel{
			Type:   store.ChannelTypeWebhook,
			Config: store.ChannelConfig{URL: srv.URL},
		}
		if err := d.SendToChannel(context.Background(), ch, d.buildPayload(NotifyEventTriggered, inc, now.Unix())); err != nil {
			t.Fatalf("SendToChannel: %v", err)
		}
		var parsed map[string]any
		_ = json.Unmarshal(gotBody, &parsed)
		if _, exists := parsed["detail_url"]; exists {
			t.Fatalf("expected detail_url omitted when PG_PUBLIC_URL empty, got %v", parsed["detail_url"])
		}
	})

	// 3. Telegram Markdown escaping + API error detection
	t.Run("telegram_markdown_and_api_check", func(t *testing.T) {
		var gotPath string
		var gotReq map[string]any
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotPath = r.URL.Path
			_ = json.NewDecoder(r.Body).Decode(&gotReq)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true}`))
		}))
		defer srv.Close()

		d := NewDispatcher(nil, DispatcherOptions{
			PublicURL:      "",
			RequestTimeout: 3 * time.Second,
			RetryDelay:     10 * time.Millisecond,
			NowFn:          func() time.Time { return now },
		})
		ch := store.NotificationChannel{
			Type: store.ChannelTypeTelegram,
			Config: store.ChannelConfig{
				BotToken:   "12345:SECRET_BOT",
				ChatID:     "-100999",
				APIBaseURL: srv.URL,
			},
		}
		if err := d.SendToChannel(context.Background(), ch, d.buildPayload(NotifyEventTriggered, inc, now.Unix())); err != nil {
			t.Fatalf("SendToChannel telegram: %v", err)
		}
		if gotPath != "/bot12345:SECRET_BOT/sendMessage" {
			t.Fatalf("unexpected telegram path: %s", gotPath)
		}
		text, _ := gotReq["text"].(string)
		if !strings.Contains(text, `web\_prod\_01`) {
			t.Fatalf("expected escaped underscores in Telegram Markdown, got: %s", text)
		}
		if strings.Contains(text, "View Incident Details") {
			t.Fatalf("expected link omitted when PublicURL empty, got: %s", text)
		}
	})

	// 4. DingTalk HMAC-SHA256 signing + errcode check
	t.Run("dingtalk_hmac_signing", func(t *testing.T) {
		var gotQuery string
		var gotBody map[string]any
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotQuery = r.URL.RawQuery
			_ = json.NewDecoder(r.Body).Decode(&gotBody)
			_, _ = w.Write([]byte(`{"errcode":0,"errmsg":"ok"}`))
		}))
		defer srv.Close()

		d := NewDispatcher(nil, DispatcherOptions{
			PublicURL:      "https://pulse.example.com",
			RequestTimeout: 3 * time.Second,
			RetryDelay:     10 * time.Millisecond,
			NowFn:          func() time.Time { return now },
		})
		ch := store.NotificationChannel{
			Type: store.ChannelTypeDingTalk,
			Config: store.ChannelConfig{
				WebhookURL: srv.URL + "/robot/send?access_token=tok123",
				Secret:     "SECsecretkey",
			},
		}
		if err := d.SendToChannel(context.Background(), ch, d.buildPayload(NotifyEventResolved, inc, now.Unix())); err != nil {
			t.Fatalf("SendToChannel dingtalk: %v", err)
		}
		if !strings.Contains(gotQuery, "access_token=tok123") || !strings.Contains(gotQuery, "timestamp=") || !strings.Contains(gotQuery, "sign=") {
			t.Fatalf("expected signed DingTalk query, got %q", gotQuery)
		}
		md, _ := gotBody["markdown"].(map[string]any)
		mdText, _ := md["text"].(string)
		if !strings.Contains(mdText, "https://pulse.example.com/incidents/inc-42") || !strings.Contains(mdText, "5m") {
			t.Fatalf("expected detail URL and MTTR in DingTalk markdown: %s", mdText)
		}
	})

	// 5. WeCom markdown + API errcode failure
	t.Run("wecom_markdown_and_error", func(t *testing.T) {
		var failMode atomic.Bool
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if failMode.Load() {
				_, _ = w.Write([]byte(`{"errcode":93000,"errmsg":"invalid webhook"}`))
				return
			}
			_, _ = w.Write([]byte(`{"errcode":0,"errmsg":"ok"}`))
		}))
		defer srv.Close()

		d := NewDispatcher(nil, DispatcherOptions{RequestTimeout: 3 * time.Second, RetryDelay: 10 * time.Millisecond})
		ch := store.NotificationChannel{
			Type:   store.ChannelTypeWeCom,
			Config: store.ChannelConfig{WebhookURL: srv.URL},
		}
		if err := d.SendToChannel(context.Background(), ch, d.buildPayload(NotifyEventTriggered, inc, now.Unix())); err != nil {
			t.Fatalf("SendToChannel wecom ok: %v", err)
		}
		failMode.Store(true)
		if err := d.SendToChannel(context.Background(), ch, d.buildPayload(NotifyEventTriggered, inc, now.Unix())); err == nil || !strings.Contains(err.Error(), "93000") {
			t.Fatalf("expected WeCom API error 93000, got %v", err)
		}
	})

	// 6. Feishu interactive card + HMAC sign + conditional action button
	t.Run("feishu_card_sign_and_conditional_button", func(t *testing.T) {
		var gotBody map[string]any
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotBody = nil
			_ = json.NewDecoder(r.Body).Decode(&gotBody)
			_, _ = w.Write([]byte(`{"code":0,"msg":"success"}`))
		}))
		defer srv.Close()

		// Without PublicURL -> 1 element (div only, no action button)
		dNoURL := NewDispatcher(nil, DispatcherOptions{
			PublicURL:      "",
			RequestTimeout: 3 * time.Second,
			RetryDelay:     10 * time.Millisecond,
			NowFn:          func() time.Time { return now },
		})
		ch := store.NotificationChannel{
			Type: store.ChannelTypeFeishu,
			Config: store.ChannelConfig{
				WebhookURL: srv.URL,
				Secret:     "feishu-secret",
			},
		}
		if err := dNoURL.SendToChannel(context.Background(), ch, dNoURL.buildPayload(NotifyEventTriggered, inc, now.Unix())); err != nil {
			t.Fatalf("SendToChannel feishu no url: %v", err)
		}
		// Verify Feishu signature
		stringToSign := fmt.Sprintf("%d\n%s", now.Unix(), "feishu-secret")
		mac := hmac.New(sha256.New, []byte(stringToSign))
		mac.Write(nil)
		wantSign := base64.StdEncoding.EncodeToString(mac.Sum(nil))
		if gotBody["sign"] != wantSign {
			t.Fatalf("feishu sign mismatch: got %v want %s", gotBody["sign"], wantSign)
		}
		card, _ := gotBody["card"].(map[string]any)
		elems, _ := card["elements"].([]any)
		if len(elems) != 1 {
			t.Fatalf("expected 1 card element (no button) when PublicURL empty, got %d", len(elems))
		}

		// With PublicURL -> 2 elements (div + action button)
		dWithURL := NewDispatcher(nil, DispatcherOptions{
			PublicURL:      "https://pulse.example.com",
			RequestTimeout: 3 * time.Second,
			RetryDelay:     10 * time.Millisecond,
			NowFn:          func() time.Time { return now },
		})
		if err := dWithURL.SendToChannel(context.Background(), ch, dWithURL.buildPayload(NotifyEventTriggered, inc, now.Unix())); err != nil {
			t.Fatalf("SendToChannel feishu with url: %v", err)
		}
		card2, _ := gotBody["card"].(map[string]any)
		elems2, _ := card2["elements"].([]any)
		if len(elems2) != 2 {
			t.Fatalf("expected 2 card elements (with action button) when PublicURL configured, got %d", len(elems2))
		}
	})
}

func TestDispatcherRetryAuditRoutingAndTestSend(t *testing.T) {
	st := openAlertTestStore(t)
	ctx := context.Background()

	var attempts atomic.Int32
	flakySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := attempts.Add(1)
		if n == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte("temporary overload"))
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer flakySrv.Close()

	var badReqCalls atomic.Int32
	badSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		badReqCalls.Add(1)
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte("bad request"))
	}))
	defer badSrv.Close()

	// Create 3 channels: flaky (warning), bad (warning), critical-only (critical)
	if _, err := st.CreateNotificationChannel(ctx, store.NotificationChannel{
		ID: "ch-flaky", Name: "Flaky Webhook", Type: store.ChannelTypeWebhook,
		Enabled: true, NotifyOnResolve: true, MinSeverity: store.SeverityWarning,
		Config: store.ChannelConfig{URL: flakySrv.URL},
	}); err != nil {
		t.Fatalf("create ch-flaky: %v", err)
	}
	if _, err := st.CreateNotificationChannel(ctx, store.NotificationChannel{
		ID: "ch-bad", Name: "Bad Webhook", Type: store.ChannelTypeWebhook,
		Enabled: true, NotifyOnResolve: true, MinSeverity: store.SeverityWarning,
		Config: store.ChannelConfig{URL: badSrv.URL},
	}); err != nil {
		t.Fatalf("create ch-bad: %v", err)
	}
	if _, err := st.CreateNotificationChannel(ctx, store.NotificationChannel{
		ID: "ch-crit", Name: "Critical Only", Type: store.ChannelTypeWebhook,
		Enabled: true, NotifyOnResolve: false, MinSeverity: store.SeverityCritical,
		Config: store.ChannelConfig{URL: badSrv.URL},
	}); err != nil {
		t.Fatalf("create ch-crit: %v", err)
	}

	now := time.Now().Unix()
	inc, _, err := st.OpenOrGetActiveIncident(ctx, store.Incident{
		ID: "inc-audit-1", DedupKey: "k-audit", EntityType: store.EntityTypeHost, EntityID: "h1",
		Severity: store.SeverityWarning, Title: "Warning Alert", TriggeredAt: now,
	}, store.IncidentEvent{Message: "triggered", TS: now})
	if err != nil {
		t.Fatalf("open incident: %v", err)
	}

	d := NewDispatcher(st, DispatcherOptions{
		RequestTimeout: 2 * time.Second,
		RetryDelay:     15 * time.Millisecond,
		MaxRetries:     1,
	})

	notified := d.DispatchIncident(ctx, NotifyEventTriggered, inc, nil)
	if !notified {
		t.Fatalf("expected notified=true since ch-flaky succeeds on retry")
	}
	if attempts.Load() != 2 {
		t.Fatalf("expected 2 attempts (1 retry) on 503, got %d", attempts.Load())
	}
	// ch-bad returned 400 -> must NOT retry; ch-crit filtered out by min_severity=critical!
	if badReqCalls.Load() != 1 {
		t.Fatalf("expected exactly 1 call to badSrv (no retry on 400, ch-crit skipped), got %d", badReqCalls.Load())
	}

	// Verify channel audit states
	chFlaky, _ := st.GetNotificationChannelByID(ctx, "ch-flaky")
	if chFlaky.LastStatus != store.DeliveryStatusOK || chFlaky.LastError != "" || chFlaky.LastSentAt == 0 {
		t.Fatalf("unexpected ch-flaky audit: %+v", chFlaky)
	}
	chBad, _ := st.GetNotificationChannelByID(ctx, "ch-bad")
	if chBad.LastStatus != store.DeliveryStatusFailed || !strings.Contains(chBad.LastError, "400") {
		t.Fatalf("unexpected ch-bad audit: %+v", chBad)
	}

	// Verify incident last_notified_at & timeline events (triggered + notified + notify_failed)
	updatedInc, _ := st.GetIncidentByID(ctx, inc.ID)
	if updatedInc.LastNotifiedAt == 0 {
		t.Fatalf("expected last_notified_at updated on incident")
	}
	events, _ := st.ListIncidentEvents(ctx, inc.ID)
	if len(events) != 3 {
		t.Fatalf("expected 3 events (triggered, notified, notify_failed), got %d", len(events))
	}

	// Verify SendTest works and updates channel audit
	if err := d.SendTest(ctx, chFlaky); err != nil {
		t.Fatalf("SendTest ch-flaky: %v", err)
	}
}

func TestDispatcherReusesP2HTTPConnectProxyAndDefaultProxy(t *testing.T) {
	// Target webhook server
	var targetHits atomic.Int32
	targetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer targetSrv.Close()

	// Minimal in-process HTTP CONNECT proxy verifying Basic Auth + tunneling
	var proxyHits atomic.Int32
	var proxyMu sync.Mutex
	var gotProxyAuth string
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen proxy: %v", err)
	}
	defer ln.Close()

	go func() {
		for {
			clientConn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				br := bufio.NewReader(c)
				req, err := http.ReadRequest(br)
				if err != nil || req.Method != http.MethodConnect {
					return
				}
				proxyHits.Add(1)
				proxyMu.Lock()
				gotProxyAuth = req.Header.Get("Proxy-Authorization")
				proxyMu.Unlock()

				upstream, err := net.DialTimeout("tcp", req.Host, 2*time.Second)
				if err != nil {
					_, _ = io.WriteString(c, "HTTP/1.1 502 Bad Gateway\r\n\r\n")
					return
				}
				defer upstream.Close()
				_, _ = io.WriteString(c, "HTTP/1.1 200 Connection Established\r\n\r\n")
				go func() { _, _ = io.Copy(upstream, br) }()
				_, _ = io.Copy(c, upstream)
			}(clientConn)
		}
	}()

	proxyURL := "http://bot:pass42@" + ln.Addr().String()

	// Case 1: UseDefaultProxy=true inherits PG_DEFAULT_PROXY_URL
	d := NewDispatcher(nil, DispatcherOptions{
		DefaultProxyURL: proxyURL,
		RequestTimeout:  3 * time.Second,
		RetryDelay:      10 * time.Millisecond,
	})
	chDefault := store.NotificationChannel{
		Type:            store.ChannelTypeWebhook,
		UseDefaultProxy: true,
		Config:          store.ChannelConfig{URL: targetSrv.URL},
	}
	if err := d.SendTest(context.Background(), chDefault); err != nil {
		t.Fatalf("SendTest via default proxy: %v", err)
	}

	// Case 2: Explicit per-channel ProxyURL overrides empty default proxy
	dNoDefault := NewDispatcher(nil, DispatcherOptions{
		DefaultProxyURL: "",
		RequestTimeout:  3 * time.Second,
		RetryDelay:      10 * time.Millisecond,
	})
	chExplicit := store.NotificationChannel{
		Type:     store.ChannelTypeWebhook,
		ProxyURL: proxyURL,
		Config:   store.ChannelConfig{URL: targetSrv.URL},
	}
	if err := dNoDefault.SendTest(context.Background(), chExplicit); err != nil {
		t.Fatalf("SendTest via channel proxy: %v", err)
	}

	if proxyHits.Load() != 2 || targetHits.Load() != 2 {
		t.Fatalf("expected 2 proxied requests, got proxyHits=%d targetHits=%d", proxyHits.Load(), targetHits.Load())
	}
	wantAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte("bot:pass42"))
	proxyMu.Lock()
	auth := gotProxyAuth
	proxyMu.Unlock()
	if auth != wantAuth {
		t.Fatalf("expected proxy auth %q, got %q", wantAuth, auth)
	}
}

func TestDispatcherSanitizesSecretsInDeliveryErrors(t *testing.T) {
	// Use a closed local port so HTTP client immediately returns a dial error containing the request URL.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	closedAddr := ln.Addr().String()
	_ = ln.Close()

	d := NewDispatcher(nil, DispatcherOptions{
		RequestTimeout: 500 * time.Millisecond,
		MaxRetries:     -1, // disable retries for speed
	})

	cases := []struct {
		name    string
		ch      store.NotificationChannel
		secrets []string
	}{
		{
			name: "telegram_bot_token",
			ch: store.NotificationChannel{
				Type: store.ChannelTypeTelegram,
				Config: store.ChannelConfig{
					BotToken:   "999888777:AAH_super_secret_tg_token",
					ChatID:     "-100123",
					APIBaseURL: "http://" + closedAddr,
				},
			},
			secrets: []string{"999888777:AAH_super_secret_tg_token"},
		},
		{
			name: "dingtalk_access_token_and_secret",
			ch: store.NotificationChannel{
				Type: store.ChannelTypeDingTalk,
				Config: store.ChannelConfig{
					WebhookURL: "http://" + closedAddr + "/robot/send?access_token=ding_secret_token_999",
					Secret:     "SECdingtalk999",
				},
			},
			secrets: []string{"ding_secret_token_999", "SECdingtalk999"},
		},
		{
			name: "feishu_hook_token_and_proxy_password",
			ch: store.NotificationChannel{
				Type:     store.ChannelTypeFeishu,
				ProxyURL: "http://proxyuser:secretProxyPass99@" + closedAddr,
				Config: store.ChannelConfig{
					WebhookURL: "http://" + closedAddr + "/open-apis/bot/v2/hook/feishu-hook-uuid-secret",
					Secret:     "feishu-sign-secret",
				},
			},
			secrets: []string{"feishu-hook-uuid-secret", "feishu-sign-secret", "secretProxyPass99"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := d.SendTest(context.Background(), tc.ch)
			if err == nil {
				t.Fatalf("expected connection error against closed port")
			}
			msg := err.Error()
			for _, sec := range tc.secrets {
				if strings.Contains(msg, sec) {
					t.Fatalf("delivery error leaked secret %q: %s", sec, msg)
				}
			}
		})
	}
}

func TestDispatcherChannelIDsAndNotifyOnResolveFiltering(t *testing.T) {
	channels := []store.NotificationChannel{
		{ID: "ch-1", Enabled: true, NotifyOnResolve: true, MinSeverity: store.SeverityWarning},
		{ID: "ch-2", Enabled: true, NotifyOnResolve: false, MinSeverity: store.SeverityWarning},
		{ID: "ch-3", Enabled: true, NotifyOnResolve: true, MinSeverity: store.SeverityCritical},
		{ID: "ch-off", Enabled: false, NotifyOnResolve: true, MinSeverity: store.SeverityWarning},
	}

	// Triggered warning with empty ruleChannelIDs -> ch-1 + ch-2 (ch-3 filtered by critical, ch-off disabled)
	got := FilterChannelsForIncident(channels, NotifyEventTriggered, store.SeverityWarning, nil)
	if len(got) != 2 || got[0].ID != "ch-1" || got[1].ID != "ch-2" {
		t.Fatalf("unexpected warning trigger channels: %+v", got)
	}

	// Resolved warning with empty ruleChannelIDs -> ONLY ch-1 (ch-2 has NotifyOnResolve=false)
	got = FilterChannelsForIncident(channels, NotifyEventResolved, store.SeverityWarning, nil)
	if len(got) != 1 || got[0].ID != "ch-1" {
		t.Fatalf("unexpected warning resolve channels: %+v", got)
	}

	// Triggered critical restricted to ruleChannelIDs=["ch-3"] -> ONLY ch-3
	got = FilterChannelsForIncident(channels, NotifyEventTriggered, store.SeverityCritical, []string{"ch-3"})
	if len(got) != 1 || got[0].ID != "ch-3" {
		t.Fatalf("unexpected scoped critical channels: %+v", got)
	}
}

func TestDispatcherSanitizesValidationWebhookURLAndHeaderSecrets(t *testing.T) {
	d := NewDispatcher(nil, DispatcherOptions{
		RequestTimeout: 500 * time.Millisecond,
		MaxRetries:     -1,
	})

	// 1. Validation error on malformed proxy URL with credentials must not leak password.
	badProxyCh := store.NotificationChannel{
		Type:     store.ChannelTypeWebhook,
		ProxyURL: "http://proxyuser:leakMeProxyPass@bad host:8080",
		Config:   store.ChannelConfig{URL: "http://127.0.0.1:9/hook"},
	}
	err := d.SendTest(context.Background(), badProxyCh)
	if err == nil {
		t.Fatalf("expected error for malformed proxy URL")
	}
	if strings.Contains(err.Error(), "leakMeProxyPass") {
		t.Fatalf("validation error leaked proxy password: %s", err.Error())
	}

	// 2. Upstream 401 echoing Authorization header & webhook query token must be redacted.
	echoSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = fmt.Fprintf(w, "rejected auth=%s token=%s path=%s",
			r.Header.Get("Authorization"), r.URL.Query().Get("token"), r.URL.Path)
	}))
	defer echoSrv.Close()

	whCh := store.NotificationChannel{
		Type: store.ChannelTypeWebhook,
		Config: store.ChannelConfig{
			URL:     echoSrv.URL + "/hooks/webhook-path-secret?token=webhook-query-secret",
			Secret:  "hmac-secret-val",
			Headers: map[string]string{"Authorization": "Bearer super_secret_bearer_token"},
		},
	}
	err = d.SendTest(context.Background(), whCh)
	if err == nil {
		t.Fatalf("expected 401 error")
	}
	for _, sec := range []string{"super_secret_bearer_token", "webhook-query-secret", "webhook-path-secret"} {
		if strings.Contains(err.Error(), sec) {
			t.Fatalf("webhook delivery error leaked %q: %s", sec, err.Error())
		}
	}

	// 3. Webhook with invalid SnapshotJSON and lowercase x-pulsegrid-signature header must still succeed with valid HMAC.
	var gotSig string
	var gotBody []byte
	okSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotSig = r.Header.Get("X-PulseGrid-Signature")
		gotBody, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusOK)
	}))
	defer okSrv.Close()

	inc := store.Incident{
		ID:           "inc-bad-snap",
		Severity:     store.SeverityWarning,
		Status:       store.IncidentStatusOpen,
		Title:        "Broken snapshot test",
		SnapshotJSON: "{not-valid-json",
		TriggeredAt:  1700000000,
	}
	sigCh := store.NotificationChannel{
		Type: store.ChannelTypeWebhook,
		Config: store.ChannelConfig{
			URL:     okSrv.URL,
			Secret:  "real-hmac-key",
			Headers: map[string]string{"x-pulsegrid-signature": "spoofed"},
		},
	}
	for i := 0; i < 10; i++ {
		if err := d.SendToChannel(context.Background(), sigCh, d.buildPayload(NotifyEventTriggered, inc, 1700000000)); err != nil {
			t.Fatalf("expected valid delivery despite malformed snapshot_json: %v", err)
		}
		mac := hmac.New(sha256.New, []byte("real-hmac-key"))
		mac.Write(gotBody)
		wantSig := "sha256=" + hex.EncodeToString(mac.Sum(nil))
		if gotSig != wantSig {
			t.Fatalf("lowercase header spoofed HMAC signature: got %q want %q", gotSig, wantSig)
		}
	}
}

func TestDispatcherReusesP2SOCKS5ProxyWithAuth(t *testing.T) {
	var targetHits atomic.Int32
	targetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer targetSrv.Close()

	// Minimal in-process RFC 1928/1929 SOCKS5 proxy requiring user=s5user pass=s5pass.
	var proxyHits atomic.Int32
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen socks5: %v", err)
	}
	defer ln.Close()

	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				var hdr [2]byte
				if _, err := io.ReadFull(conn, hdr[:]); err != nil || hdr[0] != 0x05 {
					return
				}
				methods := make([]byte, int(hdr[1]))
				if _, err := io.ReadFull(conn, methods); err != nil {
					return
				}
				// Require username/password auth (0x02)
				_, _ = conn.Write([]byte{0x05, 0x02})

				var authHdr [2]byte
				if _, err := io.ReadFull(conn, authHdr[:]); err != nil {
					return
				}
				uBuf := make([]byte, int(authHdr[1]))
				if _, err := io.ReadFull(conn, uBuf); err != nil {
					return
				}
				var pLen [1]byte
				if _, err := io.ReadFull(conn, pLen[:]); err != nil {
					return
				}
				pBuf := make([]byte, int(pLen[0]))
				if _, err := io.ReadFull(conn, pBuf); err != nil {
					return
				}
				if string(uBuf) != "s5user" || string(pBuf) != "s5pass" {
					_, _ = conn.Write([]byte{0x01, 0x01})
					return
				}
				_, _ = conn.Write([]byte{0x01, 0x00})

				var reqHdr [4]byte
				if _, err := io.ReadFull(conn, reqHdr[:]); err != nil || reqHdr[1] != 0x01 {
					return
				}
				var host string
				switch reqHdr[3] {
				case 0x01:
					var ip [4]byte
					if _, err := io.ReadFull(conn, ip[:]); err != nil {
						return
					}
					host = net.IP(ip[:]).String()
				case 0x03:
					var dLen [1]byte
					if _, err := io.ReadFull(conn, dLen[:]); err != nil {
						return
					}
					d := make([]byte, int(dLen[0]))
					if _, err := io.ReadFull(conn, d); err != nil {
						return
					}
					host = string(d)
				case 0x04:
					var ip [16]byte
					if _, err := io.ReadFull(conn, ip[:]); err != nil {
						return
					}
					host = net.IP(ip[:]).String()
				default:
					return
				}
				var portBuf [2]byte
				if _, err := io.ReadFull(conn, portBuf[:]); err != nil {
					return
				}
				port := int(portBuf[0])<<8 | int(portBuf[1])
				upstream, err := net.DialTimeout("tcp", fmt.Sprintf("%s:%d", host, port), 2*time.Second)
				if err != nil {
					_, _ = conn.Write([]byte{0x05, 0x05, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
					return
				}
				defer upstream.Close()
				proxyHits.Add(1)
				_, _ = conn.Write([]byte{0x05, 0x00, 0x00, 0x01, 127, 0, 0, 1, 0, 0})
				go func() { _, _ = io.Copy(upstream, conn) }()
				_, _ = io.Copy(conn, upstream)
			}(c)
		}
	}()

	d := NewDispatcher(nil, DispatcherOptions{
		RequestTimeout: 3 * time.Second,
		RetryDelay:     10 * time.Millisecond,
	})
	ch := store.NotificationChannel{
		Type:     store.ChannelTypeWebhook,
		ProxyURL: "socks5h://s5user:s5pass@" + ln.Addr().String(),
		Config:   store.ChannelConfig{URL: targetSrv.URL},
	}
	if err := d.SendTest(context.Background(), ch); err != nil {
		t.Fatalf("SendTest via SOCKS5 proxy: %v", err)
	}
	if proxyHits.Load() != 1 || targetHits.Load() != 1 {
		t.Fatalf("expected 1 SOCKS5 proxied request, got proxyHits=%d targetHits=%d", proxyHits.Load(), targetHits.Load())
	}
}

func TestChineseNotificationTemplatesForDingTalkWeComFeishuTelegram(t *testing.T) {
	now := time.Unix(1700000500, 0)
	inc := store.Incident{
		ID:            "inc-zh-1",
		RuleName:      "Host High CPU",
		EntityType:    store.EntityTypeHost,
		EntityID:      "h1",
		EntityName:    "prod-node-01",
		Severity:      store.SeverityCritical,
		Status:        store.IncidentStatusResolved,
		Title:         "High CPU usage on prod-node-01 (96.5%)",
		Summary:       "CPU usage on prod-node-01 reached 96.5%",
		SnapshotJSON:  `{"cpu_pct":96.5,"mem_pct":72.0,"tls_days_left":7,"tls_expiry_at":1700600000}`,
		TriggeredAt:   1700000200,
		ResolvedAt:    1700000500,
		ResolveReason: store.ResolveReasonAuto,
	}

	d := NewDispatcher(nil, DispatcherOptions{
		PublicURL:      "https://pulse.example.com",
		NotifyLang:     LangZhCN,
		RequestTimeout: 3 * time.Second,
		NowFn:          func() time.Time { return now },
	})

	trigPayload := d.buildPayload(NotifyEventTriggered, inc, now.Unix())
	mdTrig := buildMarkdownBody(trigPayload)
	for _, want := range []string{"[严重告警]", "告警摘要", "告警对象", "主机", "告警级别", "严重", "CPU 使用率", "内存使用率", "证书剩余", "7天", "查看故障详情"} {
		if !strings.Contains(mdTrig, want) {
			t.Fatalf("zh-CN triggered markdown missing %q:\n%s", want, mdTrig)
		}
	}

	resPayload := d.buildPayload(NotifyEventResolved, inc, now.Unix())
	mdRes := buildMarkdownBody(resPayload)
	for _, want := range []string{"[已恢复]", "恢复时间", "持续时长", "5分", "查看故障详情"} {
		if !strings.Contains(mdRes, want) {
			t.Fatalf("zh-CN resolved markdown missing %q:\n%s", want, mdRes)
		}
	}

	tg := buildTelegramMarkdown(resPayload)
	for _, want := range []string{"[已恢复]", "告警对象", "持续时长", "查看故障详情"} {
		if !strings.Contains(tg, want) {
			t.Fatalf("zh-CN telegram markdown missing %q:\n%s", want, tg)
		}
	}

	var gotDTBody string
	dtSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		gotDTBody = string(raw)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"errcode":0,"errmsg":"ok"}`))
	}))
	defer dtSrv.Close()

	if err := d.SendTest(context.Background(), store.NotificationChannel{
		Name:   "运维钉钉群",
		Type:   store.ChannelTypeDingTalk,
		Config: store.ChannelConfig{WebhookURL: dtSrv.URL},
	}); err != nil {
		t.Fatalf("SendTest dingtalk zh-CN: %v", err)
	}
	for _, want := range []string{"[测试通知]", "PulseGrid 测试通知", "运维钉钉群", "CPU 使用率"} {
		if !strings.Contains(gotDTBody, want) {
			t.Fatalf("zh-CN dingtalk SendTest missing %q:\n%s", want, gotDTBody)
		}
	}

	d.SetNotifyLang(LangEnUS)
	if d.NotifyLang() != LangEnUS {
		t.Fatalf("expected en-US after SetNotifyLang, got %s", d.NotifyLang())
	}
	enMd := buildMarkdownBody(d.buildPayload(NotifyEventResolved, inc, now.Unix()))
	if !strings.Contains(enMd, "[RESOLVED]") || !strings.Contains(enMd, "View Incident Details") {
		t.Fatalf("expected English markdown after switching back to en-US:\n%s", enMd)
	}
}
