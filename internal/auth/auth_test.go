package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/pulsegrid/pulsegrid/internal/config"
	"github.com/pulsegrid/pulsegrid/internal/store"
)

func TestAuthLifecycleAndLockout(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "auth.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	cfg := config.Config{
		AdminUser:     "admin",
		AdminPassword: "InitialPassword123!",
		SessionTTL:    time.Hour,
		TrustProxy:    true,
	}
	svc := NewService(st, cfg, nil)
	gen, err := svc.EnsureAdmin(context.Background())
	if err != nil {
		t.Fatalf("EnsureAdmin: %v", err)
	}
	if gen != "" {
		t.Fatalf("expected empty generated pass when configured")
	}

	// 3 wrong logins should trigger lockout on 4th attempt
	for i := 0; i < 3; i++ {
		body, _ := json.Marshal(map[string]string{"username": "admin", "password": "wrong"})
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewReader(body))
		req.RemoteAddr = "203.0.113.5:1234"
		rec := httptest.NewRecorder()
		svc.HandleLogin(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d: expected 401, got %d", i+1, rec.Code)
		}
	}

	// 4th attempt is rate-limited / locked out (429)
	body, _ := json.Marshal(map[string]string{"username": "admin", "password": "InitialPassword123!"})
	reqLocked := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewReader(body))
	reqLocked.RemoteAddr = "203.0.113.5:1234"
	recLocked := httptest.NewRecorder()
	svc.HandleLogin(recLocked, reqLocked)
	if recLocked.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 lockout, got %d", recLocked.Code)
	}

	// Login from another IP succeeds and sets HttpOnly cookie
	reqOK := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewReader(body))
	reqOK.RemoteAddr = "203.0.113.99:5555"
	recOK := httptest.NewRecorder()
	svc.HandleLogin(recOK, reqOK)
	if recOK.Code != http.StatusOK {
		t.Fatalf("expected 200 login, got %d: %s", recOK.Code, recOK.Body.String())
	}
	var sessCookie *http.Cookie
	for _, c := range recOK.Result().Cookies() {
		if c.Name == SessionCookieName {
			sessCookie = c
		}
	}
	if sessCookie == nil || !sessCookie.HttpOnly || sessCookie.Value == "" {
		t.Fatalf("expected HttpOnly session cookie, got %+v", sessCookie)
	}

	// Authenticated /me succeeds
	meHandler := svc.RequireAuth(http.HandlerFunc(svc.HandleMe))
	reqMe := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	reqMe.AddCookie(sessCookie)
	recMe := httptest.NewRecorder()
	meHandler.ServeHTTP(recMe, reqMe)
	if recMe.Code != http.StatusOK {
		t.Fatalf("expected 200 /me, got %d", recMe.Code)
	}

	// Logout revokes session
	reqOut := httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", nil)
	reqOut.AddCookie(sessCookie)
	recOut := httptest.NewRecorder()
	svc.HandleLogout(recOut, reqOut)
	if recOut.Code != http.StatusOK {
		t.Fatalf("expected 200 logout, got %d", recOut.Code)
	}

	// Reusing revoked cookie fails with 401
	reqMe2 := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	reqMe2.AddCookie(sessCookie)
	recMe2 := httptest.NewRecorder()
	meHandler.ServeHTTP(recMe2, reqMe2)
	if recMe2.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 after logout, got %d", recMe2.Code)
	}
}
