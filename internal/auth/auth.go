package auth

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/pulsegrid/pulsegrid/internal/config"
	"github.com/pulsegrid/pulsegrid/internal/security"
	"github.com/pulsegrid/pulsegrid/internal/store"
	"github.com/pulsegrid/pulsegrid/internal/version"
)

const SessionCookieName = "pg_session"

type contextKey string

const userContextKey contextKey = "pg_auth_user"
const tokenHashContextKey contextKey = "pg_session_token_hash"

// Service handles admin authentication and session lifecycle.
type Service struct {
	store  *store.Store
	cfg    config.Config
	guard  *security.LoginGuard
	logger *slog.Logger
}

// NewService creates a new auth service.
func NewService(st *store.Store, cfg config.Config, logger *slog.Logger) *Service {
	if logger == nil {
		logger = slog.Default()
	}
	return &Service{
		store:  st,
		cfg:    cfg,
		guard:  security.NewLoginGuard(),
		logger: logger,
	}
}

// EnsureAdmin creates the initial admin user if no users exist yet.
// Returns the generated password if one was auto-generated (empty otherwise).
func (s *Service) EnsureAdmin(ctx context.Context) (generatedPass string, err error) {
	count, err := s.store.CountUsers(ctx)
	if err != nil {
		return "", fmt.Errorf("count users: %w", err)
	}
	if count > 0 {
		return "", nil
	}
	pass := strings.TrimSpace(s.cfg.AdminPassword)
	if pass == "" {
		buf := make([]byte, 12)
		if _, err := rand.Read(buf); err != nil {
			return "", fmt.Errorf("generate admin password: %w", err)
		}
		pass = base64.RawURLEncoding.EncodeToString(buf)
		generatedPass = pass
	}
	hash, err := security.HashPassword(pass)
	if err != nil {
		return "", fmt.Errorf("hash admin password: %w", err)
	}
	uid, err := security.GenerateRandomID(12)
	if err != nil {
		return "", fmt.Errorf("generate admin id: %w", err)
	}
	if err := s.store.CreateUser(ctx, store.User{
		ID:           uid,
		Username:     s.cfg.AdminUser,
		PasswordHash: hash,
		Role:         "admin",
	}); err != nil {
		return "", fmt.Errorf("create admin user: %w", err)
	}
	return generatedPass, nil
}

// CurrentUser extracts the authenticated user from request context.
func CurrentUser(ctx context.Context) (store.User, bool) {
	u, ok := ctx.Value(userContextKey).(store.User)
	return u, ok
}

// RequireAuth middleware validates the HttpOnly session cookie.
func (s *Service) RequireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, tokenHash, ok := s.authenticateRequest(r)
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]any{
				"error": "unauthorized",
			})
			return
		}
		ctx := context.WithValue(r.Context(), userContextKey, user)
		ctx = context.WithValue(ctx, tokenHashContextKey, tokenHash)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (s *Service) authenticateRequest(r *http.Request) (store.User, string, bool) {
	c, err := r.Cookie(SessionCookieName)
	if err != nil || strings.TrimSpace(c.Value) == "" {
		return store.User{}, "", false
	}
	hash := security.HashToken(c.Value)
	sess, user, err := s.store.GetSessionByTokenHash(r.Context(), hash)
	if err != nil {
		return store.User{}, "", false
	}
	if !security.EqualTokenHash(sess.TokenHash, hash) {
		return store.User{}, "", false
	}
	if time.Now().Unix() > sess.ExpiresAt {
		_ = s.store.DeleteSessionByTokenHash(r.Context(), hash)
		return store.User{}, "", false
	}
	return user, hash, true
}

// HandleLogin processes POST /api/v1/auth/login.
func (s *Service) HandleLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid request body"})
		return
	}
	username := strings.TrimSpace(req.Username)
	if username == "" || req.Password == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "username and password are required"})
		return
	}

	clientIP := security.ClientIP(r, s.cfg.TrustProxy)
	guardKey := clientIP + ":" + strings.ToLower(username)
	if locked, wait := s.guard.Check(guardKey); locked {
		secs := int(wait.Seconds()) + 1
		w.Header().Set("Retry-After", fmt.Sprintf("%d", secs))
		writeJSON(w, http.StatusTooManyRequests, map[string]any{
			"error":               fmt.Sprintf("too many failed attempts, retry in %ds", secs),
			"retry_after_seconds": secs,
		})
		return
	}

	user, err := s.store.GetUserByUsername(r.Context(), username)
	if err != nil || !security.VerifyPassword(req.Password, user.PasswordHash) {
		wait := s.guard.RecordFailure(guardKey)
		resp := map[string]any{"error": "invalid username or password"}
		if wait > 0 {
			resp["retry_after_seconds"] = int(wait.Seconds())
		}
		writeJSON(w, http.StatusUnauthorized, resp)
		return
	}

	s.guard.RecordSuccess(guardKey)

	rawToken, tokenHash, err := security.GenerateToken("pg_sess_")
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to create session"})
		return
	}
	sessID, err := security.GenerateRandomID(12)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to create session"})
		return
	}
	expiresAt := time.Now().Add(s.cfg.SessionTTL)
	if err := s.store.CreateSession(r.Context(), store.Session{
		ID:        sessID,
		UserID:    user.ID,
		TokenHash: tokenHash,
		ExpiresAt: expiresAt.Unix(),
		IP:        clientIP,
		UserAgent: truncate(r.UserAgent(), 200),
	}); err != nil {
		s.logger.Error("create session failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to persist session"})
		return
	}

	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    rawToken,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   s.cfg.CookieSecure,
		Expires:  expiresAt,
		MaxAge:   int(s.cfg.SessionTTL.Seconds()),
	})

	writeJSON(w, http.StatusOK, map[string]any{
		"user": map[string]any{
			"id":       user.ID,
			"username": user.Username,
			"role":     user.Role,
		},
		"version": version.Version,
	})
}

// HandleLogout revokes the current session and clears the cookie.
func (s *Service) HandleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(SessionCookieName); err == nil && c.Value != "" {
		_ = s.store.DeleteSessionByTokenHash(r.Context(), security.HashToken(c.Value))
	}
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   s.cfg.CookieSecure,
		MaxAge:   -1,
		Expires:  time.Unix(0, 0),
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// HandleMe returns the active authenticated session info.
func (s *Service) HandleMe(w http.ResponseWriter, r *http.Request) {
	user, ok := CurrentUser(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthorized"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"user": map[string]any{
			"id":       user.ID,
			"username": user.Username,
			"role":     user.Role,
		},
		"version": version.Version,
		"features": map[string]bool{
			"vlogs_enabled": s.cfg.VLogsURL != "",
			"ai_enabled":    s.cfg.AIAPIKey != "",
		},
	})
}

// HandleChangePassword updates the admin password and revokes other sessions.
func (s *Service) HandleChangePassword(w http.ResponseWriter, r *http.Request) {
	user, ok := CurrentUser(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthorized"})
		return
	}
	var req struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid request body"})
		return
	}
	if len(req.NewPassword) < 8 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "new password must be at least 8 characters"})
		return
	}
	freshUser, err := s.store.GetUserByID(r.Context(), user.ID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthorized"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "database error"})
		return
	}
	if !security.VerifyPassword(req.CurrentPassword, freshUser.PasswordHash) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "current password is incorrect"})
		return
	}
	newHash, err := security.HashPassword(req.NewPassword)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to hash password"})
		return
	}
	if err := s.store.UpdateUserPassword(r.Context(), user.ID, newHash); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to update password"})
		return
	}
	if keepHash, ok := r.Context().Value(tokenHashContextKey).(string); ok && keepHash != "" {
		_ = s.store.DeleteUserSessionsExcept(r.Context(), user.ID, keepHash)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max]
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
