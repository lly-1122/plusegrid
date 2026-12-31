package monitor

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pulsegrid/pulsegrid/internal/store"
)

func generateSelfSignedCert(t *testing.T, commonName, issuerCN string, notBefore, notAfter time.Time) tls.Certificate {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject: pkix.Name{
			CommonName:   commonName,
			Organization: []string{"Campus Cloud"},
		},
		Issuer: pkix.Name{
			CommonName: issuerCN,
		},
		NotBefore:             notBefore,
		NotAfter:              notAfter,
		KeyUsage:              x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		DNSNames:              []string{commonName, "localhost"},
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1")},
	}
	// Create a separate issuer template so Issuer.CommonName can differ from Subject.CommonName
	caPriv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate ca key: %v", err)
	}
	caTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(100),
		Subject: pkix.Name{
			CommonName: issuerCN,
		},
		NotBefore:             notBefore.Add(-time.Hour),
		NotAfter:              notAfter.Add(time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	derBytes, err := x509.CreateCertificate(rand.Reader, tmpl, caTmpl, &priv.PublicKey, caPriv)
	if err != nil {
		t.Fatalf("create cert: %v", err)
	}
	return tls.Certificate{
		Certificate: [][]byte{derBytes},
		PrivateKey:  priv,
	}
}

func startCustomTLSServer(t *testing.T, cert tls.Certificate, handler http.Handler) *httptest.Server {
	t.Helper()
	srv := httptest.NewUnstartedServer(handler)
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{cert}}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv
}

func TestProbeHTTPStatusKeywordAndTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":"healthy","cluster":"campus"}`))
		case "/auth-required":
			w.WriteHeader(http.StatusUnauthorized)
		case "/slow":
			time.Sleep(1500 * time.Millisecond)
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	defer srv.Close()

	// 1. 200 OK + keyword match
	out := ProbeOnce(context.Background(), store.Monitor{
		Type:       store.MonitorTypeHTTP,
		Target:     srv.URL + "/ok",
		TimeoutSec: 3,
		Config:     store.MonitorConfig{Keyword: `"healthy"`},
	}, "")
	if !out.OK || out.StatusCode != 200 {
		t.Fatalf("expected OK 200, got %+v", out)
	}

	// 2. Keyword mismatch
	out = ProbeOnce(context.Background(), store.Monitor{
		Type:       store.MonitorTypeHTTP,
		Target:     srv.URL + "/ok",
		TimeoutSec: 3,
		Config:     store.MonitorConfig{Keyword: "missing-token"},
	}, "")
	if out.OK || !strings.Contains(out.Error, "missing keyword") {
		t.Fatalf("expected keyword failure, got %+v", out)
	}

	// 3. Explicit non-2xx expected status (common for internal consoles returning 401)
	out = ProbeOnce(context.Background(), store.Monitor{
		Type:       store.MonitorTypeHTTP,
		Target:     srv.URL + "/auth-required",
		TimeoutSec: 3,
		Config:     store.MonitorConfig{ExpectedStatus: 401},
	}, "")
	if !out.OK || out.StatusCode != 401 {
		t.Fatalf("expected OK for expected_status=401, got %+v", out)
	}

	// 4. Timeout handling
	out = ProbeOnce(context.Background(), store.Monitor{
		Type:       store.MonitorTypeHTTP,
		Target:     srv.URL + "/slow",
		TimeoutSec: 1,
	}, "")
	if out.OK || out.Error == "" {
		t.Fatalf("expected timeout failure, got %+v", out)
	}
}

func TestProbeHTTPSAndTLSSelfSignedCerts(t *testing.T) {
	now := time.Now()
	validCert := generateSelfSignedCert(t, "console.campus.internal", "Campus Internal CA", now.Add(-24*time.Hour), now.Add(45*24*time.Hour))
	expiredCert := generateSelfSignedCert(t, "expired.campus.internal", "Campus Old CA", now.Add(-10*24*time.Hour), now.Add(-48*time.Hour))

	httpsSrv := startCustomTLSServer(t, validCert, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("campus-console"))
	}))
	expiredSrv := startCustomTLSServer(t, expiredCert, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	// 1. HTTPS without skip verify fails on self-signed cert
	out := ProbeOnce(context.Background(), store.Monitor{
		Type:       store.MonitorTypeHTTP,
		Target:     httpsSrv.URL,
		TimeoutSec: 3,
		Config:     store.MonitorConfig{InsecureSkipVerify: false},
	}, "")
	if out.OK {
		t.Fatalf("expected self-signed HTTPS without skip_verify to fail, got %+v", out)
	}

	// 2. HTTPS with skip verify succeeds AND extracts full cert info
	out = ProbeOnce(context.Background(), store.Monitor{
		Type:       store.MonitorTypeHTTP,
		Target:     httpsSrv.URL,
		TimeoutSec: 3,
		Config:     store.MonitorConfig{InsecureSkipVerify: true, Keyword: "campus-console"},
	}, "")
	if !out.OK || !out.HasTLS || out.TLSVerified {
		t.Fatalf("expected OK + HasTLS + TLSVerified=false, got %+v", out)
	}
	if out.TLSIssuer != "Campus Internal CA" || out.TLSSubject != "console.campus.internal" {
		t.Fatalf("unexpected cert issuer/subject: %+v", out)
	}
	if out.TLSDaysLeft < 43 || out.TLSDaysLeft > 45 {
		t.Fatalf("expected ~44 days left, got %d", out.TLSDaysLeft)
	}

	// 3. Standalone TLS probe on expired self-signed cert with skip verify -> OK=true but TLSDaysLeft < 0
	expiredAddr := strings.TrimPrefix(expiredSrv.URL, "https://")
	tlsOut := ProbeOnce(context.Background(), store.Monitor{
		Type:       store.MonitorTypeTLS,
		Target:     expiredAddr,
		TimeoutSec: 3,
		Config: store.MonitorConfig{
			TLSServerName:      "expired.campus.internal",
			InsecureSkipVerify: true,
		},
	}, "")
	if !tlsOut.OK || !tlsOut.HasTLS || tlsOut.TLSDaysLeft >= 0 {
		t.Fatalf("expected OK TLS probe with negative days left for expired self-signed cert, got %+v", tlsOut)
	}
	if tlsOut.TLSIssuer != "Campus Old CA" || tlsOut.TLSSubject != "expired.campus.internal" {
		t.Fatalf("unexpected expired cert details: %+v", tlsOut)
	}
}

func TestProbeThroughSOCKS5ProxyAllTypes(t *testing.T) {
	now := time.Now()
	cert := generateSelfSignedCert(t, "api.campus.internal", "Campus Internal CA", now.Add(-time.Hour), now.Add(30*24*time.Hour))
	httpsSrv := startCustomTLSServer(t, cert, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("proxied-ok"))
	}))
	httpsAddr := strings.TrimPrefix(httpsSrv.URL, "https://")

	socksSrv := startMockSOCKS5(t, mockSOCKS5Config{
		requireAuth: true,
		username:    "u",
		password:    "secretpw",
		replyATYP:   0x03, // domain BND.ADDR to exercise full alignment under TLS
		forwardTo:   httpsAddr,
	})
	proxyURL := "socks5h://u:secretpw@" + socksSrv.addr

	// 1. HTTPS over SOCKS5 with unresolvable internal domain + UseDefaultProxy
	httpOut := ProbeOnce(context.Background(), store.Monitor{
		Type:            store.MonitorTypeHTTP,
		Target:          "https://api.campus.internal:8443/health",
		TimeoutSec:      5,
		UseDefaultProxy: true,
		Config:          store.MonitorConfig{InsecureSkipVerify: true, Keyword: "proxied-ok"},
	}, proxyURL)
	if !httpOut.OK || !httpOut.HasTLS || httpOut.TLSSubject != "api.campus.internal" {
		t.Fatalf("expected proxied HTTPS probe OK with cert info, got %+v", httpOut)
	}

	// 2. TCP over explicit SOCKS5 proxy
	tcpOut := ProbeOnce(context.Background(), store.Monitor{
		Type:       store.MonitorTypeTCP,
		Target:     "db.campus.internal:3306",
		TimeoutSec: 5,
		ProxyURL:   proxyURL,
	}, "")
	if !tcpOut.OK {
		t.Fatalf("expected proxied TCP probe OK, got %+v", tcpOut)
	}

	// 3. Standalone TLS over SOCKS5 proxy
	tlsOut := ProbeOnce(context.Background(), store.Monitor{
		Type:       store.MonitorTypeTLS,
		Target:     "api.campus.internal:8443",
		TimeoutSec: 5,
		ProxyURL:   proxyURL,
		Config:     store.MonitorConfig{InsecureSkipVerify: true},
	}, "")
	if !tlsOut.OK || !tlsOut.HasTLS || tlsOut.TLSIssuer != "Campus Internal CA" {
		t.Fatalf("expected proxied TLS probe OK, got %+v", tlsOut)
	}
}

func TestProbeWithRetriesAbsorbsTransientFailure(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	out := ProbeWithRetries(context.Background(), store.Monitor{
		Type:       store.MonitorTypeHTTP,
		Target:     srv.URL,
		TimeoutSec: 3,
		RetryCount: 1,
	}, "")
	if !out.OK || out.StatusCode != 200 || calls.Load() != 2 {
		t.Fatalf("expected retry to recover on 2nd attempt: out=%+v calls=%d", out, calls.Load())
	}
}

func TestSanitizeProbeErrorRedactsCredentials(t *testing.T) {
	msg := redactURLCredentialsInString(`Get "https://svc.example.internal": proxyconnect tcp: dial http://admin:TopSecret99@198.51.100.1:3128: connection refused`)
	if strings.Contains(msg, "TopSecret99") || strings.Contains(msg, "admin:") {
		t.Fatalf("credentials not redacted: %s", msg)
	}
	if !strings.Contains(msg, "http://***@198.51.100.1:3128") {
		t.Fatalf("expected masked host preserved, got: %s", msg)
	}
}
