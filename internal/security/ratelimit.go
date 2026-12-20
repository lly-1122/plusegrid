package security

import (
	"container/list"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// ClientIP extracts the caller IP respecting Cloudflare / reverse proxy headers when enabled.
func ClientIP(r *http.Request, trustProxy bool) string {
	if trustProxy {
		if cf := strings.TrimSpace(r.Header.Get("CF-Connecting-IP")); cf != "" {
			if ip := parseIP(cf); ip != "" {
				return ip
			}
		}
		if xri := strings.TrimSpace(r.Header.Get("X-Real-IP")); xri != "" {
			if ip := parseIP(xri); ip != "" {
				return ip
			}
		}
		if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
			parts := strings.Split(xff, ",")
			if len(parts) > 0 {
				if ip := parseIP(strings.TrimSpace(parts[0])); ip != "" {
					return ip
				}
			}
		}
	}
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err == nil && host != "" {
		return host
	}
	return strings.TrimSpace(r.RemoteAddr)
}

func parseIP(raw string) string {
	ip := net.ParseIP(raw)
	if ip == nil {
		return ""
	}
	return ip.String()
}

type bucketEntry struct {
	key        string
	tokens     float64
	lastRefill time.Time
}

// LRURateLimiter is a bounded-memory O(1) token-bucket rate limiter.
type LRURateLimiter struct {
	mu         sync.Mutex
	capacity   int
	ratePerSec float64
	burst      float64
	order      *list.List
	items      map[string]*list.Element
	nowFunc    func() time.Time
}

// NewLRURateLimiter constructs a rate limiter with bounded cardinality.
func NewLRURateLimiter(maxEntries int, perMinute int) *LRURateLimiter {
	if maxEntries < 64 {
		maxEntries = 64
	}
	if perMinute < 1 {
		perMinute = 60
	}
	rate := float64(perMinute) / 60.0
	burst := float64(perMinute) / 3.0
	if burst < 10 {
		burst = 10
	}
	return &LRURateLimiter{
		capacity:   maxEntries,
		ratePerSec: rate,
		burst:      burst,
		order:      list.New(),
		items:      make(map[string]*list.Element, maxEntries),
		nowFunc:    time.Now,
	}
}

// Allow consumes 1 token for key if available.
func (l *LRURateLimiter) Allow(key string) bool {
	if key == "" {
		key = "_anon"
	}
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.nowFunc()
	if elem, ok := l.items[key]; ok {
		l.order.MoveToFront(elem)
		entry := elem.Value.(*bucketEntry)
		elapsed := now.Sub(entry.lastRefill).Seconds()
		if elapsed > 0 {
			entry.tokens += elapsed * l.ratePerSec
			if entry.tokens > l.burst {
				entry.tokens = l.burst
			}
			entry.lastRefill = now
		}
		if entry.tokens < 1.0 {
			return false
		}
		entry.tokens -= 1.0
		return true
	}

	if l.order.Len() >= l.capacity {
		back := l.order.Back()
		if back != nil {
			old := back.Value.(*bucketEntry)
			delete(l.items, old.key)
			l.order.Remove(back)
		}
	}

	entry := &bucketEntry{
		key:        key,
		tokens:     l.burst - 1.0,
		lastRefill: now,
	}
	elem := l.order.PushFront(entry)
	l.items[key] = elem
	return true
}

type lockoutEntry struct {
	failures    int
	lockedUntil time.Time
	lastSeen    time.Time
}

// LoginGuard implements progressive lockout (3 -> 30s, 6 -> 5m, 10+ -> 30m).
type LoginGuard struct {
	mu      sync.Mutex
	entries map[string]*lockoutEntry
	nowFunc func() time.Time
}

// NewLoginGuard creates a login lockout guard.
func NewLoginGuard() *LoginGuard {
	return &LoginGuard{
		entries: make(map[string]*lockoutEntry),
		nowFunc: time.Now,
	}
}

// Check returns whether key is currently locked and remaining wait duration.
func (g *LoginGuard) Check(key string) (locked bool, retryAfter time.Duration) {
	g.mu.Lock()
	defer g.mu.Unlock()

	now := g.nowFunc()
	e, ok := g.entries[key]
	if !ok {
		return false, 0
	}
	if now.Before(e.lockedUntil) {
		return true, e.lockedUntil.Sub(now)
	}
	if now.Sub(e.lastSeen) > time.Hour {
		delete(g.entries, key)
	}
	return false, 0
}

// RecordFailure increments failure counter and applies progressive backoff.
func (g *LoginGuard) RecordFailure(key string) time.Duration {
	g.mu.Lock()
	defer g.mu.Unlock()

	now := g.nowFunc()
	if len(g.entries) > 4096 {
		for k, v := range g.entries {
			if now.Sub(v.lastSeen) > time.Hour {
				delete(g.entries, k)
			}
		}
	}
	e, ok := g.entries[key]
	if !ok {
		e = &lockoutEntry{}
		g.entries[key] = e
	}
	e.failures++
	e.lastSeen = now
	var dur time.Duration
	switch {
	case e.failures >= 10:
		dur = 30 * time.Minute
	case e.failures >= 6:
		dur = 5 * time.Minute
	case e.failures >= 3:
		dur = 30 * time.Second
	}
	if dur > 0 {
		e.lockedUntil = now.Add(dur)
	}
	return dur
}

// RecordSuccess clears failure state for key.
func (g *LoginGuard) RecordSuccess(key string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.entries, key)
}
