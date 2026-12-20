package monitor

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/pulsegrid/pulsegrid/internal/store"
)

const (
	maxKeywordBodyBytes = 256 * 1024
	retryBackoff        = 500 * time.Millisecond
)

// ProbeOutcome captures the normalized result of executing a single synthetic check.
type ProbeOutcome struct {
	OK          bool   `json:"ok"`
	LatencyMS   int64  `json:"latency_ms"`
	StatusCode  int    `json:"status_code"`
	Error       string `json:"error,omitempty"`
	HasTLS      bool   `json:"has_tls"`
	TLSExpiryAt int64  `json:"tls_expiry_at,omitempty"`
	TLSDaysLeft int    `json:"tls_days_left,omitempty"`
	TLSIssuer   string `json:"tls_issuer,omitempty"`
	TLSSubject  string `json:"tls_subject,omitempty"`
	TLSVerified bool   `json:"tls_verified"`
}

// ValidateMonitorSpec validates monitor configuration fields prior to creation, update, or dry-run test.
func ValidateMonitorSpec(m store.Monitor) error {
	name := strings.TrimSpace(m.Name)
	if name == "" || len(name) > 80 {
		return fmt.Errorf("name must be between 1 and 80 characters")
	}

	target := strings.TrimSpace(m.Target)
	if target == "" {
		return fmt.Errorf("target is required")
	}

	switch m.Type {
	case store.MonitorTypeHTTP:
		u, err := url.Parse(target)
		if err != nil {
			return fmt.Errorf("invalid HTTP target URL: %w", err)
		}
		scheme := strings.ToLower(u.Scheme)
		if scheme != "http" && scheme != "https" {
			return fmt.Errorf("HTTP monitor target must start with http:// or https://")
		}
		if u.Hostname() == "" {
			return fmt.Errorf("HTTP monitor target missing hostname")
		}
		if m.Config.ExpectedStatus != 0 && (m.Config.ExpectedStatus < 100 || m.Config.ExpectedStatus > 599) {
			return fmt.Errorf("expected_status must be 0 (any 2xx) or 100..599")
		}
	case store.MonitorTypeTCP, store.MonitorTypeTLS:
		host, portStr, err := net.SplitHostPort(target)
		if err != nil || strings.TrimSpace(host) == "" {
			return fmt.Errorf("%s target must be in host:port format", m.Type)
		}
		port, err := strconv.Atoi(portStr)
		if err != nil || port < 1 || port > 65535 {
			return fmt.Errorf("invalid target port %q", portStr)
		}
	default:
		return fmt.Errorf("unsupported monitor type %q (expected http, tcp, or tls)", m.Type)
	}

	if err := ValidateProxyURL(m.ProxyURL); err != nil {
		return err
	}
	if m.IntervalSec < 10 || m.IntervalSec > 3600 {
		return fmt.Errorf("interval_sec must be between 10 and 3600")
	}
	if m.TimeoutSec < 1 || m.TimeoutSec > 60 {
		return fmt.Errorf("timeout_sec must be between 1 and 60")
	}
	if m.RetryCount < 0 || m.RetryCount > 3 {
		return fmt.Errorf("retry_count must be between 0 and 3")
	}
	if m.FailureThreshold < 1 || m.FailureThreshold > 10 {
		return fmt.Errorf("failure_threshold must be between 1 and 10")
	}
	if m.RecoveryThreshold < 1 || m.RecoveryThreshold > 5 {
		return fmt.Errorf("recovery_threshold must be between 1 and 5")
	}
	if m.Config.CertWarnDays < 0 || m.Config.CertWarnDays > 365 {
		return fmt.Errorf("cert_warn_days must be between 0 and 365")
	}
	return nil
}

// ResolveProxyURL chooses the effective proxy URL for a monitor.
// Explicit per-monitor ProxyURL takes precedence; otherwise UseDefaultProxy falls back to defaultProxyURL.
func ResolveProxyURL(m store.Monitor, defaultProxyURL string) string {
	if p := strings.TrimSpace(m.ProxyURL); p != "" {
		return p
	}
	if m.UseDefaultProxy {
		return strings.TrimSpace(defaultProxyURL)
	}
	return ""
}

// ProbeWithRetries executes a probe with up to m.RetryCount in-cycle retries to absorb transient proxy jitter.
func ProbeWithRetries(ctx context.Context, m store.Monitor, defaultProxyURL string) ProbeOutcome {
	attempts := 1 + m.RetryCount
	if attempts < 1 {
		attempts = 1
	}
	var last ProbeOutcome
	for i := 0; i < attempts; i++ {
		if i > 0 {
			timer := time.NewTimer(retryBackoff)
			select {
			case <-ctx.Done():
				timer.Stop()
				if last.Error == "" {
					last.Error = ctx.Err().Error()
				}
				return last
			case <-timer.C:
			}
		}
		last = ProbeOnce(ctx, m, defaultProxyURL)
		if last.OK {
			return last
		}
		if ctx.Err() != nil {
			return last
		}
	}
	return last
}

// ProbeOnce runs a single attempt of an HTTP(S), TCP, or TLS probe respecting timeout and optional proxy.
func ProbeOnce(ctx context.Context, m store.Monitor, defaultProxyURL string) ProbeOutcome {
	timeout := time.Duration(m.TimeoutSec) * time.Second
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	probeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	proxyURL := ResolveProxyURL(m, defaultProxyURL)

	switch m.Type {
	case store.MonitorTypeHTTP:
		return probeHTTP(probeCtx, m, proxyURL, timeout)
	case store.MonitorTypeTCP:
		return probeTCP(probeCtx, m, proxyURL, timeout)
	case store.MonitorTypeTLS:
		return probeTLS(probeCtx, m, proxyURL, timeout)
	default:
		return ProbeOutcome{OK: false, Error: fmt.Sprintf("unsupported monitor type %q", m.Type)}
	}
}

func probeHTTP(ctx context.Context, m store.Monitor, proxyURL string, timeout time.Duration) ProbeOutcome {
	start := time.Now()
	baseDialer := &net.Dialer{Timeout: timeout}

	tr := &http.Transport{
		DisableKeepAlives:     true,
		TLSHandshakeTimeout:   timeout,
		ResponseHeaderTimeout: timeout,
		ForceAttemptHTTP2:     true,
		TLSClientConfig: &tls.Config{
			InsecureSkipVerify: m.Config.InsecureSkipVerify, //nolint:gosec // user-controlled option for internal self-signed certs
		},
	}
	defer tr.CloseIdleConnections()

	if proxyURL != "" {
		u, err := url.Parse(proxyURL)
		if err != nil {
			return ProbeOutcome{OK: false, LatencyMS: time.Since(start).Milliseconds(), Error: fmt.Sprintf("invalid proxy URL: %v", err)}
		}
		switch strings.ToLower(u.Scheme) {
		case "http":
			// Standard HTTP proxy handles both plain HTTP (absolute-URI GET) and HTTPS (CONNECT).
			tr.Proxy = http.ProxyURL(u)
			tr.DialContext = baseDialer.DialContext
		case "socks5", "socks5h":
			dialerFn, err := NewProxyDialer(proxyURL, baseDialer)
			if err != nil {
				return ProbeOutcome{OK: false, LatencyMS: time.Since(start).Milliseconds(), Error: err.Error()}
			}
			tr.Proxy = nil
			tr.DialContext = dialerFn
		default:
			return ProbeOutcome{OK: false, LatencyMS: time.Since(start).Milliseconds(), Error: fmt.Sprintf("unsupported proxy scheme %q", u.Scheme)}
		}
	} else {
		// Explicitly disable process env HTTP_PROXY so direct probes stay direct.
		tr.Proxy = nil
		tr.DialContext = baseDialer.DialContext
	}

	client := &http.Client{
		Transport: tr,
	}
	if !m.Config.EffectiveFollowRedirects() {
		client.CheckRedirect = func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}
	}

	req, err := http.NewRequestWithContext(ctx, m.Config.EffectiveMethod(), m.Target, nil)
	if err != nil {
		return ProbeOutcome{OK: false, LatencyMS: time.Since(start).Milliseconds(), Error: fmt.Sprintf("build request: %v", err)}
	}
	req.Header.Set("User-Agent", "PulseGrid-Probe/1.0")

	resp, err := client.Do(req)
	latency := time.Since(start).Milliseconds()
	if err != nil {
		return ProbeOutcome{
			OK:        false,
			LatencyMS: latency,
			Error:     sanitizeProbeError(err),
		}
	}
	defer func() { _ = resp.Body.Close() }()

	out := ProbeOutcome{
		OK:         true,
		LatencyMS:  latency,
		StatusCode: resp.StatusCode,
	}

	if resp.TLS != nil && len(resp.TLS.PeerCertificates) > 0 {
		applyTLSInfo(&out, *resp.TLS, m.Config.InsecureSkipVerify, time.Now())
	}

	// Status code assertion
	if m.Config.ExpectedStatus > 0 {
		if resp.StatusCode != m.Config.ExpectedStatus {
			out.OK = false
			out.Error = fmt.Sprintf("unexpected status %d (expected %d)", resp.StatusCode, m.Config.ExpectedStatus)
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			return out
		}
	} else if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		out.OK = false
		out.Error = fmt.Sprintf("unexpected status %d (expected 2xx)", resp.StatusCode)
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return out
	}

	// Optional body keyword assertion (only meaningful on non-HEAD requests)
	if kw := m.Config.Keyword; kw != "" && m.Config.EffectiveMethod() != "HEAD" {
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxKeywordBodyBytes))
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			out.OK = false
			out.Error = fmt.Sprintf("read body: %v", readErr)
			return out
		}
		if !bytes.Contains(body, []byte(kw)) {
			out.OK = false
			out.Error = fmt.Sprintf("response body missing keyword %q", kw)
			return out
		}
	} else {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	}

	return out
}

func probeTCP(ctx context.Context, m store.Monitor, proxyURL string, timeout time.Duration) ProbeOutcome {
	start := time.Now()
	dialerFn, err := NewProxyDialer(proxyURL, &net.Dialer{Timeout: timeout})
	if err != nil {
		return ProbeOutcome{OK: false, LatencyMS: time.Since(start).Milliseconds(), Error: err.Error()}
	}
	conn, err := dialerFn(ctx, "tcp", m.Target)
	latency := time.Since(start).Milliseconds()
	if err != nil {
		return ProbeOutcome{
			OK:        false,
			LatencyMS: latency,
			Error:     sanitizeProbeError(err),
		}
	}
	_ = conn.Close()
	return ProbeOutcome{
		OK:        true,
		LatencyMS: latency,
	}
}

func probeTLS(ctx context.Context, m store.Monitor, proxyURL string, timeout time.Duration) ProbeOutcome {
	start := time.Now()
	dialerFn, err := NewProxyDialer(proxyURL, &net.Dialer{Timeout: timeout})
	if err != nil {
		return ProbeOutcome{OK: false, LatencyMS: time.Since(start).Milliseconds(), Error: err.Error()}
	}
	rawConn, err := dialerFn(ctx, "tcp", m.Target)
	if err != nil {
		return ProbeOutcome{
			OK:        false,
			LatencyMS: time.Since(start).Milliseconds(),
			Error:     sanitizeProbeError(err),
		}
	}
	defer func() { _ = rawConn.Close() }()

	sni := strings.TrimSpace(m.Config.TLSServerName)
	if sni == "" {
		host, _, splitErr := net.SplitHostPort(m.Target)
		if splitErr == nil {
			sni = host
		}
	}

	tlsConn := tls.Client(rawConn, &tls.Config{
		ServerName:         sni,
		InsecureSkipVerify: m.Config.InsecureSkipVerify, //nolint:gosec // user-controlled option for internal self-signed certs
	})
	defer func() { _ = tlsConn.Close() }()

	if err := tlsConn.HandshakeContext(ctx); err != nil {
		out := ProbeOutcome{
			OK:        false,
			LatencyMS: time.Since(start).Milliseconds(),
			Error:     sanitizeProbeError(err),
		}
		// Even on handshake failure, inspect PeerCertificates if the server sent them before verification failed.
		st := tlsConn.ConnectionState()
		if len(st.PeerCertificates) > 0 {
			applyTLSInfo(&out, st, true, time.Now())
			out.TLSVerified = false
		}
		return out
	}

	out := ProbeOutcome{
		OK:        true,
		LatencyMS: time.Since(start).Milliseconds(),
	}
	st := tlsConn.ConnectionState()
	if len(st.PeerCertificates) > 0 {
		applyTLSInfo(&out, st, m.Config.InsecureSkipVerify, time.Now())
	}
	return out
}

func applyTLSInfo(out *ProbeOutcome, state tls.ConnectionState, skipVerify bool, now time.Time) {
	if len(state.PeerCertificates) == 0 {
		return
	}
	leaf := state.PeerCertificates[0]
	out.HasTLS = true
	out.TLSExpiryAt = leaf.NotAfter.Unix()
	out.TLSDaysLeft = int(math.Floor(leaf.NotAfter.Sub(now).Hours() / 24))

	issuer := strings.TrimSpace(leaf.Issuer.CommonName)
	if issuer == "" && len(leaf.Issuer.Organization) > 0 {
		issuer = strings.TrimSpace(strings.Join(leaf.Issuer.Organization, ", "))
	}
	out.TLSIssuer = issuer

	subject := strings.TrimSpace(leaf.Subject.CommonName)
	if subject == "" && len(leaf.DNSNames) > 0 {
		subject = strings.TrimSpace(leaf.DNSNames[0])
	}
	out.TLSSubject = subject
	out.TLSVerified = !skipVerify
}

// sanitizeProbeError trims overly noisy Go URL wrappers and redacts any embedded proxy credentials.
func sanitizeProbeError(err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	// Defensive redaction in case net/http includes a proxy URL with userinfo in the error string.
	if idx := strings.Index(msg, "://"); idx != -1 {
		msg = redactURLCredentialsInString(msg)
	}
	if len(msg) > 320 {
		msg = msg[:320] + "..."
	}
	return msg
}

func redactURLCredentialsInString(s string) string {
	// Look for scheme://user:pass@host patterns and replace user:pass with ***.
	var out strings.Builder
	rest := s
	for {
		idx := strings.Index(rest, "://")
		if idx == -1 {
			out.WriteString(rest)
			break
		}
		out.WriteString(rest[:idx+3])
		after := rest[idx+3:]
		// Stop boundary for URL token
		end := strings.IndexAny(after, " \t\r\n\"'<>")
		var token string
		if end == -1 {
			token = after
			rest = ""
		} else {
			token = after[:end]
			rest = after[end:]
		}
		if at := strings.IndexByte(token, '@'); at != -1 {
			slash := strings.IndexByte(token, '/')
			if slash == -1 || at < slash {
				token = "***@" + token[at+1:]
			}
		}
		out.WriteString(token)
		if rest == "" {
			break
		}
	}
	return out.String()
}
