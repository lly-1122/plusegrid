package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestBuiltinAlertRulesSeededOnceAndRespectEditsAndDeletes(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "alert-seed.db")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open 1: %v", err)
	}
	ctx := context.Background()

	rules, err := st.ListAlertRules(ctx)
	if err != nil {
		t.Fatalf("ListAlertRules: %v", err)
	}
	if len(rules) != 7 {
		t.Fatalf("expected 7 builtin rules, got %d", len(rules))
	}

	byType := make(map[string]AlertRule, len(rules))
	for _, r := range rules {
		byType[r.RuleType] = r
		if !r.Builtin || !r.Enabled {
			t.Fatalf("expected builtin enabled rule, got %+v", r)
		}
	}

	// Verify defaults match specification.
	if r := byType[RuleTypeHostOffline]; r.Severity != SeverityCritical || r.DurationSec != 0 {
		t.Fatalf("unexpected host_offline defaults: %+v", r)
	}
	if r := byType[RuleTypeHostCPU]; r.Severity != SeverityWarning || r.Threshold != 90 || r.DurationSec != 180 {
		t.Fatalf("unexpected host_cpu defaults: %+v", r)
	}
	if r := byType[RuleTypeHostMem]; r.Severity != SeverityWarning || r.Threshold != 90 || r.DurationSec != 180 {
		t.Fatalf("unexpected host_mem defaults: %+v", r)
	}
	if r := byType[RuleTypeHostDisk]; r.Severity != SeverityCritical || r.Threshold != 90 || r.DurationSec != 60 {
		t.Fatalf("unexpected host_disk defaults: %+v", r)
	}
	if r := byType[RuleTypeContainerAbnormal]; r.Severity != SeverityWarning || r.DurationSec != 60 {
		t.Fatalf("unexpected container_abnormal defaults: %+v", r)
	}
	if r := byType[RuleTypeProbeDown]; r.Severity != SeverityCritical || r.DurationSec != 0 {
		t.Fatalf("unexpected probe_down defaults: %+v", r)
	}
	if r := byType[RuleTypeProbeSSL]; r.Severity != SeverityWarning || r.Threshold != 14 || r.DurationSec != 0 {
		t.Fatalf("unexpected probe_ssl defaults: %+v", r)
	}

	// Edit one builtin rule and delete another.
	newThresh := 85.0
	disabled := false
	if _, err := st.UpdateAlertRule(ctx, "builtin-host-cpu", AlertRuleUpdate{
		Threshold: &newThresh,
		Enabled:   &disabled,
	}); err != nil {
		t.Fatalf("UpdateAlertRule: %v", err)
	}
	if err := st.DeleteAlertRule(ctx, "builtin-probe-ssl"); err != nil {
		t.Fatalf("DeleteAlertRule: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("Close 1: %v", err)
	}

	// Reopen DB: edits and deletions must persist without re-seeding.
	st2, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open 2: %v", err)
	}
	defer func() { _ = st2.Close() }()

	rules2, err := st2.ListAlertRules(ctx)
	if err != nil {
		t.Fatalf("ListAlertRules 2: %v", err)
	}
	if len(rules2) != 6 {
		t.Fatalf("expected 6 rules after reopen (deleted builtin must not reappear), got %d", len(rules2))
	}
	cpuRule, err := st2.GetAlertRuleByID(ctx, "builtin-host-cpu")
	if err != nil {
		t.Fatalf("GetAlertRuleByID cpu: %v", err)
	}
	if cpuRule.Threshold != 85 || cpuRule.Enabled {
		t.Fatalf("expected edited cpu rule preserved, got %+v", cpuRule)
	}
	if _, err := st2.GetAlertRuleByID(ctx, "builtin-probe-ssl"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected deleted rule to stay deleted, got err=%v", err)
	}

	// Even if ALL rules are deleted, restarting must NOT resurrect them.
	for _, r := range rules2 {
		if err := st2.DeleteAlertRule(ctx, r.ID); err != nil {
			t.Fatalf("delete %s: %v", r.ID, err)
		}
	}
	_ = st2.Close()

	st3, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open 3: %v", err)
	}
	defer func() { _ = st3.Close() }()
	rules3, err := st3.ListAlertRules(ctx)
	if err != nil {
		t.Fatalf("ListAlertRules 3: %v", err)
	}
	if len(rules3) != 0 {
		t.Fatalf("expected 0 rules after deleting all and reopening, got %d", len(rules3))
	}
}

func TestIncidentPartialUniqueIndexDedupLifecycleAndConcurrency(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	now := time.Now().Unix()

	// Concurrent creation with the same dedup_key: exactly 1 succeeds with created=true.
	const workers = 12
	var createdCnt atomic.Int32
	var wg sync.WaitGroup
	errs := make(chan error, workers)

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			inc := Incident{
				ID:           fmt.Sprintf("inc-race-%d", idx),
				RuleID:       "builtin-host-cpu",
				RuleName:     "High Host CPU",
				DedupKey:     "rule:builtin-host-cpu:host:h1",
				EntityType:   EntityTypeHost,
				EntityID:     "h1",
				EntityName:   "prod-1",
				Severity:     SeverityWarning,
				Title:        "High CPU on prod-1",
				Summary:      "CPU 95%",
				SnapshotJSON: `{"cpu_pct":95.0}`,
				TriggeredAt:  now,
			}
			_, created, err := st.OpenOrGetActiveIncident(ctx, inc, IncidentEvent{
				Type:    IncidentEventTriggered,
				Actor:   "system",
				Message: "CPU exceeded 90%",
				TS:      now,
			})
			if err != nil {
				errs <- err
				return
			}
			if created {
				createdCnt.Add(1)
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent OpenOrGetActiveIncident err: %v", err)
	}
	if createdCnt.Load() != 1 {
		t.Fatalf("expected exactly 1 created incident under race, got %d", createdCnt.Load())
	}

	active, err := st.GetActiveIncidentByDedupKey(ctx, "rule:builtin-host-cpu:host:h1")
	if err != nil {
		t.Fatalf("GetActiveIncidentByDedupKey: %v", err)
	}

	// Acknowledge transitions open -> acknowledged; dedup_key must STILL block duplicates.
	acked, changed, err := st.AcknowledgeIncident(ctx, active.ID, "admin", "investigating", now+30)
	if err != nil || !changed || acked.Status != IncidentStatusAcknowledged {
		t.Fatalf("AcknowledgeIncident: status=%s changed=%v err=%v", acked.Status, changed, err)
	}
	dup, created, err := st.OpenOrGetActiveIncident(ctx, Incident{
		ID:          "inc-dup-after-ack",
		RuleID:      "builtin-host-cpu",
		RuleName:    "High Host CPU",
		DedupKey:    "rule:builtin-host-cpu:host:h1",
		EntityType:  EntityTypeHost,
		EntityID:    "h1",
		EntityName:  "prod-1",
		Severity:    SeverityWarning,
		Title:       "dup",
		TriggeredAt: now + 40,
	}, IncidentEvent{Message: "dup"})
	if err != nil || created || dup.ID != active.ID {
		t.Fatalf("expected dedup hit while acknowledged: created=%v id=%s err=%v", created, dup.ID, err)
	}

	// Active counts by entity & summary.
	counts, err := st.CountActiveIncidentsByEntity(ctx, EntityTypeHost)
	if err != nil || counts["h1"] != 1 {
		t.Fatalf("CountActiveIncidentsByEntity: %v err=%v", counts, err)
	}
	sum, err := st.GetIncidentSummary(ctx)
	if err != nil || sum.Acknowledged != 1 || sum.ActiveTotal != 1 || sum.Warning != 1 {
		t.Fatalf("GetIncidentSummary: %+v err=%v", sum, err)
	}

	// Resolve incident and verify MTTR & idempotency.
	resolved, changed, err := st.ResolveIncident(ctx, active.ID, ResolveReasonAuto, "system", "CPU normal", now+150)
	if err != nil || !changed {
		t.Fatalf("ResolveIncident: changed=%v err=%v", changed, err)
	}
	if resolved.Status != IncidentStatusResolved || resolved.MTTRSec != 150 || resolved.ResolveReason != ResolveReasonAuto {
		t.Fatalf("unexpected resolved incident: %+v", resolved)
	}
	// Second resolve is a no-op.
	_, changed2, err := st.ResolveIncident(ctx, active.ID, ResolveReasonManual, "admin", "again", now+160)
	if err != nil || changed2 {
		t.Fatalf("expected idempotent resolve, got changed=%v err=%v", changed2, err)
	}
	// Acknowledging a resolved incident returns ErrConflict.
	if _, _, err := st.AcknowledgeIncident(ctx, active.ID, "admin", "too late", now+170); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected ErrConflict acknowledging resolved incident, got %v", err)
	}

	// After resolution, the same dedup_key can open a brand-new incident!
	nextInc, created, err := st.OpenOrGetActiveIncident(ctx, Incident{
		ID:          "inc-new-cycle",
		RuleID:      "builtin-host-cpu",
		RuleName:    "High Host CPU",
		DedupKey:    "rule:builtin-host-cpu:host:h1",
		EntityType:  EntityTypeHost,
		EntityID:    "h1",
		EntityName:  "prod-1",
		Severity:    SeverityWarning,
		Title:       "High CPU again",
		TriggeredAt: now + 300,
	}, IncidentEvent{Message: "CPU spike #2", TS: now + 300})
	if err != nil || !created || nextInc.ID != "inc-new-cycle" {
		t.Fatalf("expected new incident after resolve: created=%v id=%s err=%v", created, nextInc.ID, err)
	}

	// Deleting the referenced rule sets rule_id=NULL via ON DELETE SET NULL while keeping incident history.
	if err := st.DeleteAlertRule(ctx, "builtin-host-cpu"); err != nil {
		t.Fatalf("DeleteAlertRule: %v", err)
	}
	fetched, err := st.GetIncidentByID(ctx, active.ID)
	if err != nil {
		t.Fatalf("GetIncidentByID after rule delete: %v", err)
	}
	if fetched.RuleID != "" || fetched.RuleName != "High Host CPU" {
		t.Fatalf("expected rule_id cleared & rule_name preserved, got rule_id=%q rule_name=%q", fetched.RuleID, fetched.RuleName)
	}

	events, err := st.ListIncidentEvents(ctx, active.ID)
	if err != nil || len(events) != 3 {
		t.Fatalf("expected 3 timeline events (triggered, acknowledged, resolved), got %d err=%v", len(events), err)
	}
}

func TestNotificationChannelMaskingAndPatchPreservation(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()

	cases := []struct {
		ch      NotificationChannel
		secrets []string
	}{
		{
			ch: NotificationChannel{
				ID:              "ch-webhook",
				Name:            "Custom Webhook",
				Type:            ChannelTypeWebhook,
				Enabled:         true,
				NotifyOnResolve: true,
				MinSeverity:     SeverityWarning,
				ProxyURL:        "socks5h://proxyuser:proxypass99@127.0.0.1:1080",
				Config: ChannelConfig{
					URL:     "https://hooks.example.com/ingest/super-secret-hook-path",
					Secret:  "hmac-top-secret-key",
					Headers: map[string]string{"Authorization": "Bearer bearer-secret-token", "X-Team": "sre"},
				},
			},
			secrets: []string{"proxyuser", "proxypass99", "super-secret-hook-path", "hmac-top-secret-key", "bearer-secret-token"},
		},
		{
			ch: NotificationChannel{
				ID:              "ch-tg",
				Name:            "Ops Telegram",
				Type:            ChannelTypeTelegram,
				Enabled:         true,
				NotifyOnResolve: true,
				MinSeverity:     SeverityCritical,
				UseDefaultProxy: true,
				Config: ChannelConfig{
					BotToken: "123456789:AAH_super_secret_telegram_token",
					ChatID:   "-100123456789",
				},
			},
			secrets: []string{"AAH_super_secret_telegram_token", "123456789:AAH"},
		},
		{
			ch: NotificationChannel{
				ID:              "ch-ding",
				Name:            "DingTalk SRE",
				Type:            ChannelTypeDingTalk,
				Enabled:         true,
				NotifyOnResolve: true,
				MinSeverity:     SeverityWarning,
				Config: ChannelConfig{
					WebhookURL: "https://oapi.dingtalk.com/robot/send?access_token=dingtalk_secret_abc123",
					Secret:     "SECdingtalksigningsecret999",
				},
			},
			secrets: []string{"dingtalk_secret_abc123", "SECdingtalksigningsecret999"},
		},
		{
			ch: NotificationChannel{
				ID:              "ch-wecom",
				Name:            "WeCom Bot",
				Type:            ChannelTypeWeCom,
				Enabled:         true,
				NotifyOnResolve: true,
				MinSeverity:     SeverityWarning,
				Config: ChannelConfig{
					WebhookURL: "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=wecom_secret_key_xyz",
				},
			},
			secrets: []string{"wecom_secret_key_xyz"},
		},
		{
			ch: NotificationChannel{
				ID:              "ch-feishu",
				Name:            "Feishu Card",
				Type:            ChannelTypeFeishu,
				Enabled:         true,
				NotifyOnResolve: true,
				MinSeverity:     SeverityWarning,
				Config: ChannelConfig{
					WebhookURL: "https://open.feishu.cn/open-apis/bot/v2/hook/feishu-uuid-secret-token",
					Secret:     "feishu-sign-secret-000",
				},
			},
			secrets: []string{"feishu-uuid-secret-token", "feishu-sign-secret-000"},
		},
	}

	for _, tc := range cases {
		created, err := st.CreateNotificationChannel(ctx, tc.ch)
		if err != nil {
			t.Fatalf("CreateNotificationChannel %s: %v", tc.ch.ID, err)
		}
		rawJSON, err := json.Marshal(created)
		if err != nil {
			t.Fatalf("marshal %s: %v", tc.ch.ID, err)
		}
		body := string(rawJSON)
		for _, sec := range tc.secrets {
			if strings.Contains(body, sec) {
				t.Fatalf("channel %s leaked secret %q in JSON: %s", tc.ch.ID, sec, body)
			}
		}
	}

	// Partial PATCH without Config/ProxyURL must preserve ALL raw secrets & proxy credentials.
	newName := "Custom Webhook v2"
	updated, err := st.UpdateNotificationChannel(ctx, "ch-webhook", NotificationChannelUpdate{
		Name: &newName,
	})
	if err != nil {
		t.Fatalf("UpdateNotificationChannel preserve: %v", err)
	}
	if updated.Name != newName {
		t.Fatalf("expected name %q, got %q", newName, updated.Name)
	}
	if updated.Config.Secret != "hmac-top-secret-key" ||
		updated.Config.URL != "https://hooks.example.com/ingest/super-secret-hook-path" ||
		updated.Config.Headers["Authorization"] != "Bearer bearer-secret-token" ||
		updated.ProxyURL != "socks5h://proxyuser:proxypass99@127.0.0.1:1080" {
		t.Fatalf("PATCH overwrote untouched secrets: %+v proxy=%q", updated.Config, updated.ProxyURL)
	}

	// Partial Config patch updating only ChatID on Telegram must preserve BotToken.
	newChatID := "-100999888777"
	tgUpd, err := st.UpdateNotificationChannel(ctx, "ch-tg", NotificationChannelUpdate{
		Config: &ChannelConfigPatch{ChatID: &newChatID},
	})
	if err != nil {
		t.Fatalf("UpdateNotificationChannel tg: %v", err)
	}
	if tgUpd.Config.ChatID != newChatID || tgUpd.Config.BotToken != "123456789:AAH_super_secret_telegram_token" {
		t.Fatalf("expected bot_token preserved on chat_id patch: %+v", tgUpd.Config)
	}

	// Explicit empty string clears ProxyURL & Secret.
	empty := ""
	cleared, err := st.UpdateNotificationChannel(ctx, "ch-webhook", NotificationChannelUpdate{
		ProxyURL: &empty,
		Config:   &ChannelConfigPatch{Secret: &empty},
	})
	if err != nil {
		t.Fatalf("clear secret/proxy: %v", err)
	}
	if cleared.ProxyURL != "" || cleared.HasProxy || cleared.Config.Secret != "" || cleared.MaskedConfig.HasSecret {
		t.Fatalf("expected cleared proxy & secret, got proxy=%q masked=%+v", cleared.ProxyURL, cleared.MaskedConfig)
	}

	// Delivery status audit update.
	sentAt := time.Now().Unix()
	if err := st.UpdateChannelDeliveryStatus(ctx, "ch-webhook", DeliveryStatusOK, "", sentAt); err != nil {
		t.Fatalf("UpdateChannelDeliveryStatus: %v", err)
	}
	reloaded, err := st.GetNotificationChannelByID(ctx, "ch-webhook")
	if err != nil || reloaded.LastStatus != DeliveryStatusOK || reloaded.LastSentAt != sentAt {
		t.Fatalf("unexpected delivery status: %+v err=%v", reloaded, err)
	}
}

func TestSilenceMatchingAndRetentionCleanup(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	now := time.Now().Truncate(time.Second)
	nowUnix := now.Unix()

	// Create 3 silences:
	// 1. Active host silence (should match host h1 AND containers on h1)
	if _, err := st.CreateSilence(ctx, Silence{
		ID:         "sil-active-host",
		Name:       "Host h1 maintenance",
		EntityType: EntityTypeHost,
		EntityID:   "h1",
		StartsAt:   nowUnix - 60,
		EndsAt:     nowUnix + 3600,
		CreatedBy:  "admin",
	}); err != nil {
		t.Fatalf("CreateSilence active: %v", err)
	}
	// 2. Recently expired silence (2 days ago -> kept by retention)
	if _, err := st.CreateSilence(ctx, Silence{
		ID:       "sil-recent-exp",
		Name:     "Recent maintenance",
		StartsAt: nowUnix - 3*86400,
		EndsAt:   nowUnix - 2*86400,
	}); err != nil {
		t.Fatalf("CreateSilence recent exp: %v", err)
	}
	// 3. Old expired silence (10 days ago -> pruned by retention)
	if _, err := st.CreateSilence(ctx, Silence{
		ID:       "sil-old-exp",
		Name:     "Old maintenance",
		StartsAt: nowUnix - 11*86400,
		EndsAt:   nowUnix - 10*86400,
	}); err != nil {
		t.Fatalf("CreateSilence old exp: %v", err)
	}

	// Match checks
	if sil, err := st.FindMatchingSilence(ctx, EntityTypeHost, "h1", "", "builtin-host-cpu", nowUnix); err != nil || sil == nil || sil.ID != "sil-active-host" {
		t.Fatalf("expected host silence match, got %+v err=%v", sil, err)
	}
	if sil, err := st.FindMatchingSilence(ctx, EntityTypeContainer, "h1:c1", "h1", "builtin-container-abnormal", nowUnix); err != nil || sil == nil || sil.ID != "sil-active-host" {
		t.Fatalf("expected parent host silence to cover container, got %+v err=%v", sil, err)
	}
	if sil, err := st.FindMatchingSilence(ctx, EntityTypeHost, "h2", "", "builtin-host-cpu", nowUnix); err != nil || sil != nil {
		t.Fatalf("expected no silence match for h2, got %+v err=%v", sil, err)
	}

	// Insert 3 incidents for retention check:
	// A. Old resolved (100 days ago) -> pruned + events cascaded
	oldTS := nowUnix - 100*86400
	if _, _, err := st.OpenOrGetActiveIncident(ctx, Incident{
		ID: "inc-old-resolved", DedupKey: "k-old", EntityType: EntityTypeHost, EntityID: "h1",
		Severity: SeverityWarning, Title: "old", TriggeredAt: oldTS - 60,
	}, IncidentEvent{TS: oldTS - 60, Message: "old"}); err != nil {
		t.Fatalf("open old: %v", err)
	}
	if _, _, err := st.ResolveIncident(ctx, "inc-old-resolved", ResolveReasonAuto, "system", "ok", oldTS); err != nil {
		t.Fatalf("resolve old: %v", err)
	}

	// B. Recent resolved (10 days ago) -> kept
	recentTS := nowUnix - 10*86400
	if _, _, err := st.OpenOrGetActiveIncident(ctx, Incident{
		ID: "inc-recent-resolved", DedupKey: "k-recent", EntityType: EntityTypeHost, EntityID: "h1",
		Severity: SeverityWarning, Title: "recent", TriggeredAt: recentTS - 60,
	}, IncidentEvent{TS: recentTS - 60, Message: "recent"}); err != nil {
		t.Fatalf("open recent: %v", err)
	}
	if _, _, err := st.ResolveIncident(ctx, "inc-recent-resolved", ResolveReasonAuto, "system", "ok", recentTS); err != nil {
		t.Fatalf("resolve recent: %v", err)
	}

	// C. Old ACTIVE incident (120 days ago, still open) -> MUST NOT BE PRUNED!
	veryOldTS := nowUnix - 120*86400
	if _, _, err := st.OpenOrGetActiveIncident(ctx, Incident{
		ID: "inc-old-open", DedupKey: "k-open", EntityType: EntityTypeHost, EntityID: "h1",
		Severity: SeverityCritical, Title: "still open", TriggeredAt: veryOldTS,
	}, IncidentEvent{TS: veryOldTS, Message: "open"}); err != nil {
		t.Fatalf("open very old: %v", err)
	}

	if _, err := st.RunRetentionCleanup(ctx, now, RetentionPolicy{IncidentDays: 90}); err != nil {
		t.Fatalf("RunRetentionCleanup: %v", err)
	}

	if _, err := st.GetIncidentByID(ctx, "inc-old-resolved"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected old resolved incident pruned, got err=%v", err)
	}
	if evs, err := st.ListIncidentEvents(ctx, "inc-old-resolved"); err != nil || len(evs) != 0 {
		t.Fatalf("expected cascaded events deleted, got len=%d err=%v", len(evs), err)
	}
	if _, err := st.GetIncidentByID(ctx, "inc-recent-resolved"); err != nil {
		t.Fatalf("expected recent resolved incident kept, got err=%v", err)
	}
	if _, err := st.GetIncidentByID(ctx, "inc-old-open"); err != nil {
		t.Fatalf("expected old open incident kept, got err=%v", err)
	}

	if _, err := st.GetSilenceByID(ctx, "sil-old-exp"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected >7d expired silence pruned, got err=%v", err)
	}
	if _, err := st.GetSilenceByID(ctx, "sil-recent-exp"); err != nil {
		t.Fatalf("expected <7d expired silence kept, got err=%v", err)
	}
	if _, err := st.GetSilenceByID(ctx, "sil-active-host"); err != nil {
		t.Fatalf("expected active silence kept, got err=%v", err)
	}
}

func TestMaskSecretURLMasksPathAndQueryTogether(t *testing.T) {
	cases := []struct {
		raw     string
		secrets []string
	}{
		{
			raw:     "https://open.feishu.cn/open-apis/bot/v2/hook/feishu-secret-uuid?env=prod",
			secrets: []string{"feishu-secret-uuid", "env=prod"},
		},
		{
			raw:     "https://discord.com/api/webhooks/123456/discord-secret-tok?wait=true",
			secrets: []string{"discord-secret-tok", "wait=true"},
		},
		{
			raw:     "https://user:topsecret@hooks.example.com/ingest/hook-secret-path?token=qsecret",
			secrets: []string{"user", "topsecret", "hook-secret-path", "qsecret"},
		},
	}
	for _, tc := range cases {
		masked := MaskSecretURL(tc.raw)
		for _, sec := range tc.secrets {
			if strings.Contains(masked, sec) {
				t.Fatalf("MaskSecretURL(%q) = %q leaked %q", tc.raw, masked, sec)
			}
		}
	}
}
