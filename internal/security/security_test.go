package security

import (
	"net/http/httptest"
	"testing"
	"time"
)

func TestPasswordHashAndVerify(t *testing.T) {
	h, err := HashPassword("s3cur3P@ss!")
	if err != nil {
		t.Fatalf("HashPassword error: %v", err)
	}
	if !VerifyPassword("s3cur3P@ss!", h) {
		t.Fatalf("expected password to verify")
	}
	if VerifyPassword("wrong-pass", h) {
		t.Fatalf("expected wrong password to fail")
	}
}

func TestTokenGenerationAndCompare(t *testing.T) {
	raw, hash, err := GenerateToken("pg_tok_")
	if err != nil {
		t.Fatalf("GenerateToken error: %v", err)
	}
	if len(raw) < 20 || len(hash) != 64 {
		t.Fatalf("unexpected token/hash length: %d / %d", len(raw), len(hash))
	}
	if !EqualTokenHash(HashToken(raw), hash) {
		t.Fatalf("expected constant-time hash match")
	}
	if EqualTokenHash(HashToken("pg_tok_other"), hash) {
		t.Fatalf("expected mismatch")
	}
}

func TestClientIPPriority(t *testing.T) {
	req := httptest.NewRequest("POST", "/ingest/v1/metrics", nil)
	req.RemoteAddr = "10.0.0.1:4321"
	req.Header.Set("X-Forwarded-For", "198.51.100.2, 10.0.0.1")
	req.Header.Set("X-Real-IP", "198.51.100.3")
	req.Header.Set("CF-Connecting-IP", "203.0.113.9")

	if got := ClientIP(req, true); got != "203.0.113.9" {
		t.Fatalf("expected CF-Connecting-IP, got %s", got)
	}
	if got := ClientIP(req, false); got != "10.0.0.1" {
		t.Fatalf("expected RemoteAddr when untrusted, got %s", got)
	}
}

func TestLoginGuardProgressiveLockout(t *testing.T) {
	g := NewLoginGuard()
	now := time.Unix(1700000000, 0)
	g.nowFunc = func() time.Time { return now }

	g.RecordFailure("ip:admin")
	g.RecordFailure("ip:admin")
	if locked, _ := g.Check("ip:admin"); locked {
		t.Fatalf("should not lock before 3 failures")
	}
	g.RecordFailure("ip:admin")
	if locked, wait := g.Check("ip:admin"); !locked || wait != 30*time.Second {
		t.Fatalf("expected 30s lock after 3 failures, got locked=%v wait=%v", locked, wait)
	}
	now = now.Add(31 * time.Second)
	if locked, _ := g.Check("ip:admin"); locked {
		t.Fatalf("expected lock to expire")
	}
	g.RecordSuccess("ip:admin")
	g.RecordFailure("ip:admin")
	if locked, _ := g.Check("ip:admin"); locked {
		t.Fatalf("expected reset after success")
	}
}
