package monitor

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestValidateProxyURL(t *testing.T) {
	valid := []string{
		"",
		"socks5://127.0.0.1:1080",
		"socks5h://proxy.internal:1080",
		"socks5h://alice:secret@127.0.0.1:1080",
		"http://127.0.0.1:8080",
		"http://user:pass@proxy.local:3128",
		"http://proxy.local",
	}
	for _, raw := range valid {
		if err := ValidateProxyURL(raw); err != nil {
			t.Fatalf("expected valid proxy %q, got err: %v", raw, err)
		}
	}

	invalid := []string{
		"ftp://127.0.0.1:21",
		"https://127.0.0.1:8443",
		"socks5://127.0.0.1",
		"socks5h://:1080",
		"socks5://127.0.0.1:99999",
		"://bad",
	}
	for _, raw := range invalid {
		if err := ValidateProxyURL(raw); err == nil {
			t.Fatalf("expected error for invalid proxy %q", raw)
		}
	}
}

type mockSOCKS5Config struct {
	requireAuth bool
	username    string
	password    string
	replyATYP   byte
	forwardTo   string
}

type mockSOCKS5Server struct {
	addr string
	ln   net.Listener

	mu           sync.Mutex
	lastReqATYP  byte
	lastReqHost  string
	lastReqPort  uint16
	authAttempts int
}

func startMockSOCKS5(t *testing.T, cfg mockSOCKS5Config) *mockSOCKS5Server {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen mock socks5: %v", err)
	}
	srv := &mockSOCKS5Server{addr: ln.Addr().String(), ln: ln}
	t.Cleanup(func() { _ = ln.Close() })

	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go srv.handleConn(c, cfg)
		}
	}()
	return srv
}

func (s *mockSOCKS5Server) handleConn(c net.Conn, cfg mockSOCKS5Config) {
	defer func() { _ = c.Close() }()

	// 1. Greeting
	var hdr [2]byte
	if _, err := io.ReadFull(c, hdr[:]); err != nil || hdr[0] != 0x05 {
		return
	}
	methods := make([]byte, int(hdr[1]))
	if _, err := io.ReadFull(c, methods); err != nil {
		return
	}

	if cfg.requireAuth {
		hasUserPass := false
		for _, m := range methods {
			if m == 0x02 {
				hasUserPass = true
				break
			}
		}
		if !hasUserPass {
			_, _ = c.Write([]byte{0x05, 0xFF})
			return
		}
		_, _ = c.Write([]byte{0x05, 0x02})

		var authHdr [2]byte
		if _, err := io.ReadFull(c, authHdr[:]); err != nil || authHdr[0] != 0x01 {
			return
		}
		uBuf := make([]byte, int(authHdr[1]))
		if _, err := io.ReadFull(c, uBuf); err != nil {
			return
		}
		var pLen [1]byte
		if _, err := io.ReadFull(c, pLen[:]); err != nil {
			return
		}
		pBuf := make([]byte, int(pLen[0]))
		if _, err := io.ReadFull(c, pBuf); err != nil {
			return
		}
		s.mu.Lock()
		s.authAttempts++
		s.mu.Unlock()
		if string(uBuf) != cfg.username || string(pBuf) != cfg.password {
			_, _ = c.Write([]byte{0x01, 0x01})
			return
		}
		_, _ = c.Write([]byte{0x01, 0x00})
	} else {
		_, _ = c.Write([]byte{0x05, 0x00})
	}

	// 2. Request
	var reqHdr [4]byte
	if _, err := io.ReadFull(c, reqHdr[:]); err != nil || reqHdr[0] != 0x05 || reqHdr[1] != 0x01 {
		return
	}
	var reqHost string
	switch reqHdr[3] {
	case 0x01:
		var ip [4]byte
		if _, err := io.ReadFull(c, ip[:]); err != nil {
			return
		}
		reqHost = net.IP(ip[:]).String()
	case 0x03:
		var l [1]byte
		if _, err := io.ReadFull(c, l[:]); err != nil {
			return
		}
		dom := make([]byte, int(l[0]))
		if _, err := io.ReadFull(c, dom); err != nil {
			return
		}
		reqHost = string(dom)
	case 0x04:
		var ip [16]byte
		if _, err := io.ReadFull(c, ip[:]); err != nil {
			return
		}
		reqHost = net.IP(ip[:]).String()
	default:
		return
	}
	var portBuf [2]byte
	if _, err := io.ReadFull(c, portBuf[:]); err != nil {
		return
	}
	reqPort := binary.BigEndian.Uint16(portBuf[:])

	s.mu.Lock()
	s.lastReqATYP = reqHdr[3]
	s.lastReqHost = reqHost
	s.lastReqPort = reqPort
	s.mu.Unlock()

	dstAddr := cfg.forwardTo
	if dstAddr == "" {
		dstAddr = net.JoinHostPort(reqHost, "0")
	}
	upstream, err := net.DialTimeout("tcp", dstAddr, 3*time.Second)
	if err != nil {
		_, _ = c.Write([]byte{0x05, 0x05, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
		return
	}
	defer func() { _ = upstream.Close() }()

	// 3. Reply with configured BND.ADDR ATYP (IPv4 / Domain / IPv6)
	atyp := cfg.replyATYP
	if atyp == 0 {
		atyp = 0x01
	}
	var reply []byte
	switch atyp {
	case 0x01:
		reply = []byte{0x05, 0x00, 0x00, 0x01, 127, 0, 0, 1, 0x04, 0x38}
	case 0x03:
		bnd := "proxy-node-01.campus.internal"
		reply = append([]byte{0x05, 0x00, 0x00, 0x03, byte(len(bnd))}, []byte(bnd)...)
		reply = append(reply, 0x04, 0x38)
	case 0x04:
		reply = []byte{
			0x05, 0x00, 0x00, 0x04,
			0x20, 0x01, 0x0d, 0xb8, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1,
			0x04, 0x38,
		}
	}
	if _, err := c.Write(reply); err != nil {
		return
	}

	// Bidirectional relay
	done := make(chan struct{}, 2)
	go func() { _, _ = io.Copy(upstream, c); done <- struct{}{} }()
	go func() { _, _ = io.Copy(c, upstream); done <- struct{}{} }()
	<-done
}

func startTCPEchoServer(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen echo: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer func() { _ = conn.Close() }()
				_, _ = io.Copy(conn, conn)
			}(c)
		}
	}()
	return ln.Addr().String()
}

func TestSOCKS5DialerAuthDomainAndReplyATYP(t *testing.T) {
	echoAddr := startTCPEchoServer(t)

	cases := []struct {
		name      string
		replyATYP byte
		auth      bool
		scheme    string
	}{
		{name: "ipv4_bind_noauth", replyATYP: 0x01, auth: false, scheme: "socks5"},
		{name: "domain_bind_auth", replyATYP: 0x03, auth: true, scheme: "socks5h"},
		{name: "ipv6_bind_auth", replyATYP: 0x04, auth: true, scheme: "socks5h"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := startMockSOCKS5(t, mockSOCKS5Config{
				requireAuth: tc.auth,
				username:    "campus",
				password:    "p@ss123",
				replyATYP:   tc.replyATYP,
				forwardTo:   echoAddr,
			})

			proxyURL := tc.scheme + "://" + srv.addr
			if tc.auth {
				proxyURL = tc.scheme + "://campus:p%40ss123@" + srv.addr
			}

			dialerFn, err := NewProxyDialer(proxyURL, &net.Dialer{Timeout: 3 * time.Second})
			if err != nil {
				t.Fatalf("NewProxyDialer: %v", err)
			}

			// Use an unresolvable internal domain to prove remote DNS (ATYP 0x03) is sent verbatim.
			conn, err := dialerFn(context.Background(), "tcp", "db.campus.internal:5432")
			if err != nil {
				t.Fatalf("dial through socks5: %v", err)
			}
			defer func() { _ = conn.Close() }()

			srv.mu.Lock()
			gotATYP := srv.lastReqATYP
			gotHost := srv.lastReqHost
			gotPort := srv.lastReqPort
			srv.mu.Unlock()

			if gotATYP != socks5AtypDomain || gotHost != "db.campus.internal" || gotPort != 5432 {
				t.Fatalf("expected remote domain request (ATYP=0x03, db.campus.internal:5432), got ATYP=0x%02x %s:%d",
					gotATYP, gotHost, gotPort)
			}

			// Verify stream alignment: first byte read must be our exact echo payload (zero leftover BND bytes).
			payload := "PULSEGRID-STREAM-ALIGNED-CHECK\n"
			if _, err := io.WriteString(conn, payload); err != nil {
				t.Fatalf("write payload: %v", err)
			}
			buf := make([]byte, len(payload))
			if _, err := io.ReadFull(conn, buf); err != nil {
				t.Fatalf("read echo: %v", err)
			}
			if string(buf) != payload {
				t.Fatalf("stream misaligned! got %q, want %q", string(buf), payload)
			}
		})
	}

	// Wrong credentials must be rejected cleanly.
	authSrv := startMockSOCKS5(t, mockSOCKS5Config{
		requireAuth: true,
		username:    "campus",
		password:    "correct",
		forwardTo:   echoAddr,
	})
	badDialer, err := NewProxyDialer("socks5h://campus:wrong@"+authSrv.addr, &net.Dialer{Timeout: 3 * time.Second})
	if err != nil {
		t.Fatalf("NewProxyDialer bad creds: %v", err)
	}
	if _, err := badDialer(context.Background(), "tcp", "db.campus.internal:5432"); err == nil || !strings.Contains(err.Error(), "authentication rejected") {
		t.Fatalf("expected auth rejection error, got %v", err)
	}
}

func TestSOCKS5DialerContextCancelWithoutDeadline(t *testing.T) {
	// Stalling proxy accepts TCP connection and never writes a reply.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen stalling proxy: %v", err)
	}
	defer func() { _ = ln.Close() }()

	accepted := make(chan struct{})
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		close(accepted)
		defer func() { _ = c.Close() }()
		// Hold connection open without replying
		time.Sleep(5 * time.Second)
	}()

	dialerFn, err := NewProxyDialer("socks5h://"+ln.Addr().String(), &net.Dialer{Timeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("NewProxyDialer: %v", err)
	}

	// Deadline-less cancelable context (tests context.AfterFunc path specifically).
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		<-accepted
		time.Sleep(60 * time.Millisecond)
		cancel()
	}()

	start := time.Now()
	_, err = dialerFn(ctx, "tcp", "hang.campus.internal:443")
	elapsed := time.Since(start)
	if err == nil {
		t.Fatalf("expected cancellation error, got nil")
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if elapsed > 1*time.Second {
		t.Fatalf("cancel took too long (%v); AfterFunc deadline may not have triggered", elapsed)
	}
}

func TestHTTPConnectDialerAuthBufferedBannerAndCancel(t *testing.T) {
	// Mock HTTP CONNECT proxy that validates Basic auth and immediately sends a tunneled server banner
	// in the same TCP write after 200 Connection Established to test bufferedConn preservation.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen mock http proxy: %v", err)
	}
	defer func() { _ = ln.Close() }()

	expectedAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte("u1:p1"))
	const banner = "SSH-2.0-MockCampusBanner\r\n"

	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer func() { _ = conn.Close() }()
				br := bufio.NewReader(conn)
				req, err := http.ReadRequest(br)
				if err != nil {
					return
				}
				if req.Method != http.MethodConnect {
					_, _ = io.WriteString(conn, "HTTP/1.1 405 Method Not Allowed\r\n\r\n")
					return
				}
				if req.Header.Get("Proxy-Authorization") != expectedAuth {
					_, _ = io.WriteString(conn, "HTTP/1.1 407 Proxy Authentication Required\r\n\r\n")
					return
				}
				// Write 200 OK AND immediate tunneled banner in one shot
				_, _ = io.WriteString(conn, "HTTP/1.1 200 Connection Established\r\n\r\n"+banner)
			}(c)
		}
	}()

	dialerFn, err := NewProxyDialer("http://u1:p1@"+ln.Addr().String(), &net.Dialer{Timeout: 3 * time.Second})
	if err != nil {
		t.Fatalf("NewProxyDialer http: %v", err)
	}
	conn, err := dialerFn(context.Background(), "tcp", "ssh.campus.internal:22")
	if err != nil {
		t.Fatalf("dialHTTPConnect: %v", err)
	}
	defer func() { _ = conn.Close() }()

	gotBanner := make([]byte, len(banner))
	if _, err := io.ReadFull(conn, gotBanner); err != nil {
		t.Fatalf("read banner after CONNECT: %v", err)
	}
	if string(gotBanner) != banner {
		t.Fatalf("lost buffered banner bytes: got %q, want %q", string(gotBanner), banner)
	}

	// Wrong auth -> 407 rejection
	badDialer, _ := NewProxyDialer("http://u1:wrong@"+ln.Addr().String(), &net.Dialer{Timeout: 3 * time.Second})
	if _, err := badDialer(context.Background(), "tcp", "ssh.campus.internal:22"); err == nil || !strings.Contains(err.Error(), "407") {
		t.Fatalf("expected 407 rejection, got %v", err)
	}

	// Deadline-less cancellation on stalling HTTP proxy
	stallLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen stall http proxy: %v", err)
	}
	defer func() { _ = stallLn.Close() }()
	accepted := make(chan struct{})
	go func() {
		c, err := stallLn.Accept()
		if err != nil {
			return
		}
		close(accepted)
		defer func() { _ = c.Close() }()
		time.Sleep(5 * time.Second)
	}()

	stallDialer, _ := NewProxyDialer("http://"+stallLn.Addr().String(), &net.Dialer{Timeout: 5 * time.Second})
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		<-accepted
		time.Sleep(60 * time.Millisecond)
		cancel()
	}()
	start := time.Now()
	_, err = stallDialer(ctx, "tcp", "hang.campus.internal:443")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled from HTTP CONNECT, got %v", err)
	}
	if time.Since(start) > 1*time.Second {
		t.Fatalf("HTTP CONNECT cancel took too long")
	}
}
