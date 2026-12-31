package store

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestMonitorCRUDProxyMaskingAndPreservation(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()

	created, err := st.CreateMonitor(ctx, Monitor{
		ID:        "mon-1",
		Name:      "Internal Console",
		Type:      MonitorTypeHTTP,
		Target:    "https://console.campus.internal/health",
		GroupName: "Campus Cloud",
		Tags:      []string{"internal", "tls"},
		Enabled:   true,
		ProxyURL:  "socks5h://alice:supersecretpass@127.0.0.1:1080",
		Config: MonitorConfig{
			InsecureSkipVerify: true,
			CertWarnDays:       14,
		},
	})
	if err != nil {
		t.Fatalf("CreateMonitor: %v", err)
	}
	if created.Status != MonitorStatusPending {
		t.Fatalf("expected pending status, got %s", created.Status)
	}
	if created.ProxyDisplay != "socks5h://***@127.0.0.1:1080" || !created.HasProxyAuth || !created.HasProxy || created.ProxyScheme != "socks5h" {
		t.Fatalf("unexpected proxy metadata: display=%q scheme=%q hasProxy=%v hasAuth=%v",
			created.ProxyDisplay, created.ProxyScheme, created.HasProxy, created.HasProxyAuth)
	}

	// Verify JSON serialization never leaks raw credentials.
	rawJSON, err := json.Marshal(created)
	if err != nil {
		t.Fatalf("marshal monitor: %v", err)
	}
	if strings.Contains(string(rawJSON), "supersecretpass") || strings.Contains(string(rawJSON), "alice") {
		t.Fatalf("proxy credentials leaked in JSON: %s", string(rawJSON))
	}

	// Partial PATCH without ProxyURL must preserve stored credentials.
	newName := "Internal Console v2"
	newInterval := 30
	updated, err := st.UpdateMonitor(ctx, "mon-1", MonitorUpdate{
		Name:        &newName,
		IntervalSec: &newInterval,
	})
	if err != nil {
		t.Fatalf("UpdateMonitor preserve proxy: %v", err)
	}
	if updated.Name != newName || updated.IntervalSec != 30 {
		t.Fatalf("unexpected updated fields: %+v", updated)
	}
	if updated.ProxyURL != "socks5h://alice:supersecretpass@127.0.0.1:1080" {
		t.Fatalf("expected raw proxy URL preserved, got %q", updated.ProxyURL)
	}

	// Pause and resume transitions.
	disabled := false
	paused, err := st.UpdateMonitor(ctx, "mon-1", MonitorUpdate{Enabled: &disabled})
	if err != nil {
		t.Fatalf("pause monitor: %v", err)
	}
	if paused.Status != MonitorStatusPaused || paused.Enabled {
		t.Fatalf("expected paused monitor, got status=%s enabled=%v", paused.Status, paused.Enabled)
	}

	enabled := true
	resumed, err := st.UpdateMonitor(ctx, "mon-1", MonitorUpdate{Enabled: &enabled})
	if err != nil {
		t.Fatalf("resume monitor: %v", err)
	}
	if resumed.Status != MonitorStatusPending || !resumed.Enabled {
		t.Fatalf("expected pending on resume, got status=%s enabled=%v", resumed.Status, resumed.Enabled)
	}

	// Explicit empty ProxyURL clears stored proxy.
	emptyProxy := ""
	cleared, err := st.UpdateMonitor(ctx, "mon-1", MonitorUpdate{ProxyURL: &emptyProxy})
	if err != nil {
		t.Fatalf("clear proxy: %v", err)
	}
	if cleared.ProxyURL != "" || cleared.HasProxy || cleared.HasProxyAuth || cleared.ProxyDisplay != "" {
		t.Fatalf("expected cleared proxy, got %+v", cleared)
	}

	list, err := st.ListMonitors(ctx)
	if err != nil || len(list) != 1 {
		t.Fatalf("ListMonitors: len=%d err=%v", len(list), err)
	}
}

func TestMonitorResultsHeartbeatsStatsRetentionAndCascade(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()

	_, err := st.CreateMonitor(ctx, Monitor{
		ID:      "mon-tls",
		Name:    "DB TLS",
		Type:    MonitorTypeTLS,
		Target:  "198.51.100.5:5432",
		Enabled: true,
	})
	if err != nil {
		t.Fatalf("CreateMonitor: %v", err)
	}

	now := time.Now().Truncate(time.Second)
	// Insert 1 old record (40 days ago) and 5 recent records (within 24h)
	oldTS := now.Add(-40 * 24 * time.Hour).Unix()
	if _, err := st.RecordMonitorCheck(ctx, "mon-tls", MonitorStateSnapshot{
		Status:             MonitorStatusUp,
		LastCheckAt:        oldTS,
		LastStatusChangeAt: oldTS,
		LastLatencyMS:      50,
	}, MonitorResult{
		TS:        oldTS,
		OK:        true,
		Status:    MonitorStatusUp,
		LatencyMS: 50,
	}); err != nil {
		t.Fatalf("RecordMonitorCheck old: %v", err)
	}

	latencies := []int64{20, 40, 60, 100, 15}
	oks := []bool{true, true, false, true, true}
	for i := 0; i < len(latencies); i++ {
		ts := now.Add(-time.Duration(len(latencies)-i) * time.Minute).Unix()
		status := MonitorStatusUp
		errText := ""
		if !oks[i] {
			status = MonitorStatusDegraded
			errText = "dial timeout"
		}
		_, err := st.RecordMonitorCheck(ctx, "mon-tls", MonitorStateSnapshot{
			Status:             status,
			LastCheckAt:        ts,
			LastStatusChangeAt: ts,
			LastLatencyMS:      latencies[i],
			LastError:          errText,
			HasTLS:             true,
			TLSExpiryAt:        now.Add(10 * 24 * time.Hour).Unix(),
			TLSDaysLeft:        10,
			TLSIssuer:          "Campus Root CA",
			TLSSubject:         "db.campus.internal",
			TLSVerified:        false,
		}, MonitorResult{
			TS:          ts,
			OK:          oks[i],
			Status:      status,
			LatencyMS:   latencies[i],
			Error:       errText,
			TLSDaysLeft: 10,
			TLSExpiryAt: now.Add(10 * 24 * time.Hour).Unix(),
		})
		if err != nil {
			t.Fatalf("RecordMonitorCheck[%d]: %v", i, err)
		}
	}

	// Verify snapshot persisted TLS info
	got, err := st.GetMonitorByID(ctx, "mon-tls")
	if err != nil {
		t.Fatalf("GetMonitorByID: %v", err)
	}
	if got.TLSIssuer != "Campus Root CA" || got.TLSDaysLeft != 10 || got.TLSVerified {
		t.Fatalf("unexpected TLS snapshot: %+v", got)
	}

	// Verify heartbeats returned in chronological order with limit
	hbs, err := st.GetRecentMonitorHeartbeats(ctx, []string{"mon-tls"}, 4)
	if err != nil {
		t.Fatalf("GetRecentMonitorHeartbeats: %v", err)
	}
	if len(hbs["mon-tls"]) != 4 {
		t.Fatalf("expected 4 heartbeats, got %d", len(hbs["mon-tls"]))
	}
	if hbs["mon-tls"][0].LatencyMS != 40 || hbs["mon-tls"][3].LatencyMS != 15 {
		t.Fatalf("heartbeats not chronological: %+v", hbs["mon-tls"])
	}

	// Verify 24h uptime batch (4/5 = 80%)
	uptimeMap, err := st.GetMonitorUptimeSinceBatch(ctx, now.Add(-24*time.Hour).Unix())
	if err != nil {
		t.Fatalf("GetMonitorUptimeSinceBatch: %v", err)
	}
	if uptimeMap["mon-tls"].UptimePct != 80 || uptimeMap["mon-tls"].Total != 5 || uptimeMap["mon-tls"].OK != 4 {
		t.Fatalf("unexpected 24h uptime: %+v", uptimeMap["mon-tls"])
	}

	// Verify stats (OK latencies: 20, 40, 100, 15 -> avg 43.8)
	stats, err := st.GetMonitorStats(ctx, "mon-tls", now)
	if err != nil {
		t.Fatalf("GetMonitorStats: %v", err)
	}
	if stats.Uptime24h != 80 || stats.AvgLatencyMS != 43.8 || stats.P95LatencyMS <= 80 {
		t.Fatalf("unexpected stats: %+v", stats)
	}

	// Retention cleanup should delete the 40-day-old row and keep the 5 recent rows
	deleted, err := st.RunRetentionCleanup(ctx, now, RetentionPolicy{
		RawHours:          48,
		FiveMinDays:       30,
		OneHourDays:       365,
		ContainerDays:     7,
		MonitorResultDays: 30,
	})
	if err != nil {
		t.Fatalf("RunRetentionCleanup: %v", err)
	}
	if deleted != 1 {
		t.Fatalf("expected 1 expired monitor result deleted, got %d", deleted)
	}

	// Verify paused status is preserved if monitor was paused during an in-flight check
	disabled := false
	if _, err := st.UpdateMonitor(ctx, "mon-tls", MonitorUpdate{Enabled: &disabled}); err != nil {
		t.Fatalf("pause: %v", err)
	}
	if _, err := st.RecordMonitorCheck(ctx, "mon-tls", MonitorStateSnapshot{
		Status:      MonitorStatusUp,
		LastCheckAt: now.Unix(),
	}, MonitorResult{TS: now.Unix(), OK: true, Status: MonitorStatusUp, LatencyMS: 10}); err != nil {
		t.Fatalf("RecordMonitorCheck while paused: %v", err)
	}
	afterPaused, _ := st.GetMonitorByID(ctx, "mon-tls")
	if afterPaused.Status != MonitorStatusPaused {
		t.Fatalf("expected status to remain paused, got %s", afterPaused.Status)
	}

	// Delete monitor cascades results
	if err := st.DeleteMonitor(ctx, "mon-tls"); err != nil {
		t.Fatalf("DeleteMonitor: %v", err)
	}
	if _, err := st.GetMonitorByID(ctx, "mon-tls"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound after delete, got %v", err)
	}
	var remaining int
	_ = st.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM monitor_results WHERE monitor_id = 'mon-tls'`).Scan(&remaining)
	if remaining != 0 {
		t.Fatalf("expected 0 cascaded results, got %d", remaining)
	}
}
