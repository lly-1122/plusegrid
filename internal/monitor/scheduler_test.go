package monitor

import (
	"context"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pulsegrid/pulsegrid/internal/store"
)

func TestEvaluateStateAntiFlappingAndCertDegraded(t *testing.T) {
	now := time.Now()
	base := store.Monitor{
		ID:                "m1",
		Name:              "Campus Portal",
		Type:              store.MonitorTypeHTTP,
		Target:            "https://portal.campus.internal",
		Status:            store.MonitorStatusUp,
		FailureThreshold:  3,
		RecoveryThreshold: 2,
		Config: store.MonitorConfig{
			InsecureSkipVerify: true,
			CertWarnDays:       14,
		},
	}

	// Failure 1/3 -> degraded (anti-flapping jitter absorption)
	snap, st, changed := EvaluateState(base, ProbeOutcome{OK: false, Error: "socks5 timeout"}, now)
	if st != store.MonitorStatusDegraded || !changed || snap.ConsecutiveFailures != 1 {
		t.Fatalf("fail 1/3: expected degraded (changed=true), got st=%s changed=%v cf=%d", st, changed, snap.ConsecutiveFailures)
	}

	// Failure 2/3 -> stays degraded
	base.Status = snap.Status
	base.ConsecutiveFailures = snap.ConsecutiveFailures
	snap, st, changed = EvaluateState(base, ProbeOutcome{OK: false, Error: "socks5 timeout"}, now.Add(time.Minute))
	if st != store.MonitorStatusDegraded || changed || snap.ConsecutiveFailures != 2 {
		t.Fatalf("fail 2/3: expected degraded (changed=false), got st=%s changed=%v cf=%d", st, changed, snap.ConsecutiveFailures)
	}

	// Failure 3/3 -> transitions to down
	base.Status = snap.Status
	base.ConsecutiveFailures = snap.ConsecutiveFailures
	snap, st, changed = EvaluateState(base, ProbeOutcome{OK: false, Error: "socks5 timeout"}, now.Add(2*time.Minute))
	if st != store.MonitorStatusDown || !changed || snap.ConsecutiveFailures != 3 {
		t.Fatalf("fail 3/3: expected down (changed=true), got st=%s changed=%v cf=%d", st, changed, snap.ConsecutiveFailures)
	}

	// Recovery 1/2 -> stays down until recovery_threshold reached
	base.Status = snap.Status
	base.ConsecutiveFailures = snap.ConsecutiveFailures
	base.ConsecutiveSuccesses = snap.ConsecutiveSuccesses
	snap, st, changed = EvaluateState(base, ProbeOutcome{OK: true, HasTLS: true, TLSDaysLeft: 60}, now.Add(3*time.Minute))
	if st != store.MonitorStatusDown || changed || snap.ConsecutiveSuccesses != 1 {
		t.Fatalf("recover 1/2: expected down (changed=false), got st=%s changed=%v cs=%d", st, changed, snap.ConsecutiveSuccesses)
	}

	// Recovery 2/2 -> transitions to up
	base.Status = snap.Status
	base.ConsecutiveSuccesses = snap.ConsecutiveSuccesses
	snap, st, changed = EvaluateState(base, ProbeOutcome{OK: true, HasTLS: true, TLSDaysLeft: 60}, now.Add(4*time.Minute))
	if st != store.MonitorStatusUp || !changed || snap.ConsecutiveSuccesses != 2 {
		t.Fatalf("recover 2/2: expected up (changed=true), got st=%s changed=%v cs=%d", st, changed, snap.ConsecutiveSuccesses)
	}

	// Reachable with expiring cert (<= 14d) -> degraded
	base.Status = store.MonitorStatusUp
	base.ConsecutiveSuccesses = 2
	_, st, changed = EvaluateState(base, ProbeOutcome{OK: true, HasTLS: true, TLSDaysLeft: 7}, now.Add(5*time.Minute))
	if st != store.MonitorStatusDegraded || !changed {
		t.Fatalf("expiring cert: expected degraded, got st=%s changed=%v", st, changed)
	}

	// Reachable with self-signed EXPIRED cert (InsecureSkipVerify=true, OK=true, daysLeft=-3) -> degraded (not down)
	base.Status = store.MonitorStatusUp
	_, st, changed = EvaluateState(base, ProbeOutcome{OK: true, HasTLS: true, TLSDaysLeft: -3, TLSVerified: false}, now.Add(6*time.Minute))
	if st != store.MonitorStatusDegraded || !changed {
		t.Fatalf("self-signed expired cert: expected degraded, got st=%s changed=%v", st, changed)
	}
}

func TestSchedulerExecutesRecordsAndFiresTransitionHook(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "sched.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	_, err = st.CreateMonitor(ctx, store.Monitor{
		ID:                "mon-sched-1",
		Name:              "Mock API",
		Type:              store.MonitorTypeHTTP,
		Target:            "http://mock.local/health",
		Enabled:           true,
		IntervalSec:       60,
		TimeoutSec:        5,
		RetryCount:        0,
		FailureThreshold:  2,
		RecoveryThreshold: 1,
	})
	if err != nil {
		t.Fatalf("CreateMonitor: %v", err)
	}

	// Sequence of deterministic probe outcomes: OK -> Fail -> Fail -> OK
	outcomes := []ProbeOutcome{
		{OK: true, LatencyMS: 12, StatusCode: 200},
		{OK: false, LatencyMS: 50, Error: "timeout"},
		{OK: false, LatencyMS: 55, Error: "timeout"},
		{OK: true, LatencyMS: 15, StatusCode: 200},
	}
	var idx atomic.Int32

	var mu sync.Mutex
	var transitions []StateTransition
	var checkCount int

	sched := NewScheduler(st, SchedulerOptions{
		MaxConcurrency: 4,
		TickInterval:   20 * time.Millisecond,
		ProbeFn: func(ctx context.Context, m store.Monitor, defaultProxyURL string) ProbeOutcome {
			i := int(idx.Add(1)) - 1
			if i >= len(outcomes) {
				return outcomes[len(outcomes)-1]
			}
			return outcomes[i]
		},
		OnCheck: func(monitorID string) {
			mu.Lock()
			checkCount++
			mu.Unlock()
		},
		OnStateChange: func(tr StateTransition) {
			mu.Lock()
			transitions = append(transitions, tr)
			mu.Unlock()
		},
	})

	sched.Start(ctx)

	// Wait for the initial scheduled check (pending -> up)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		cc := checkCount
		mu.Unlock()
		if cc >= 1 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	// Trigger remaining 3 checks deterministically via CheckNow:
	// 2nd: Fail (1/2) -> degraded
	// 3rd: Fail (2/2) -> down
	// 4th: OK (1/1)   -> up
	for i := 0; i < 3; i++ {
		if _, _, err := sched.CheckNow(ctx, "mon-sched-1"); err != nil {
			t.Fatalf("CheckNow[%d]: %v", i, err)
		}
	}

	cancel()

	mu.Lock()
	defer mu.Unlock()
	if checkCount < 4 {
		t.Fatalf("expected >=4 checks, got %d", checkCount)
	}
	wantFlow := [][2]string{
		{store.MonitorStatusPending, store.MonitorStatusUp},
		{store.MonitorStatusUp, store.MonitorStatusDegraded},
		{store.MonitorStatusDegraded, store.MonitorStatusDown},
		{store.MonitorStatusDown, store.MonitorStatusUp},
	}
	if len(transitions) != len(wantFlow) {
		t.Fatalf("expected %d transitions, got %d: %+v", len(wantFlow), len(transitions), transitions)
	}
	for i, want := range wantFlow {
		if transitions[i].PrevStatus != want[0] || transitions[i].NewStatus != want[1] {
			t.Fatalf("transition[%d]: got %s->%s, want %s->%s",
				i, transitions[i].PrevStatus, transitions[i].NewStatus, want[0], want[1])
		}
	}
}
