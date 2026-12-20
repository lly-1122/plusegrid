package monitor

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// DialContextFunc matches net.Dialer.DialContext / http.Transport.DialContext.
type DialContextFunc func(ctx context.Context, network, addr string) (net.Conn, error)

// ValidateProxyURL checks that raw is either empty (direct) or a supported proxy URL
// (socks5://, socks5h://, or http://) with a valid host and port.
func ValidateProxyURL(raw string) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return fmt.Errorf("invalid proxy URL: %w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	switch scheme {
	case "socks5", "socks5h", "http":
	default:
		return fmt.Errorf("unsupported proxy scheme %q (use socks5://, socks5h://, or http://)", u.Scheme)
	}
	if u.Hostname() == "" {
		return fmt.Errorf("proxy URL missing host")
	}
	if portStr := u.Port(); portStr != "" {
		p, err := strconv.Atoi(portStr)
		if err != nil || p < 1 || p > 65535 {
			return fmt.Errorf("invalid proxy port %q", portStr)
		}
	} else if scheme == "socks5" || scheme == "socks5h" {
		return fmt.Errorf("SOCKS5 proxy URL requires an explicit port (e.g. %s://host:1080)", scheme)
	}
	if u.User != nil {
		if len(u.User.Username()) > 255 {
			return fmt.Errorf("proxy username exceeds 255 bytes")
		}
		if pass, ok := u.User.Password(); ok && len(pass) > 255 {
			return fmt.Errorf("proxy password exceeds 255 bytes")
		}
	}
	return nil
}

// NewProxyDialer returns a DialContextFunc supporting direct connections,
// RFC 1928/1929 SOCKS5 (with remote DNS resolution via ATYP 0x03), and HTTP CONNECT proxies.
func NewProxyDialer(proxyURL string, baseDialer *net.Dialer) (DialContextFunc, error) {
	if baseDialer == nil {
		baseDialer = &net.Dialer{Timeout: 10 * time.Second}
	}
	trimmed := strings.TrimSpace(proxyURL)
	if trimmed == "" {
		return baseDialer.DialContext, nil
	}
	if err := ValidateProxyURL(trimmed); err != nil {
		return nil, err
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return nil, err
	}
	scheme := strings.ToLower(u.Scheme)
	host := u.Hostname()
	port := u.Port()
	if port == "" && scheme == "http" {
		port = "80"
	}
	proxyAddr := net.JoinHostPort(host, port)

	var user, pass string
	var hasAuth bool
	if u.User != nil {
		user = u.User.Username()
		pass, _ = u.User.Password()
		hasAuth = true
	}

	switch scheme {
	case "socks5", "socks5h":
		return func(ctx context.Context, network, targetAddr string) (net.Conn, error) {
			return dialSOCKS5(ctx, baseDialer, proxyAddr, user, pass, hasAuth, network, targetAddr)
		}, nil
	case "http":
		return func(ctx context.Context, network, targetAddr string) (net.Conn, error) {
			return dialHTTPConnect(ctx, baseDialer, proxyAddr, user, pass, hasAuth, network, targetAddr)
		}, nil
	default:
		return nil, fmt.Errorf("unsupported proxy scheme %q", scheme)
	}
}

// bindContextDeadline wires both ctx.Deadline() and deadline-less ctx cancellation (via context.AfterFunc)
// to conn.SetDeadline for the duration of a proxy handshake. Call the returned release func when the
// handshake finishes; if release returns a non-nil error, ctx was canceled during the handshake.
func bindContextDeadline(ctx context.Context, conn net.Conn) (release func() error) {
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	stop := context.AfterFunc(ctx, func() {
		_ = conn.SetDeadline(time.Now())
	})
	return func() error {
		if !stop() {
			// ctx was canceled or its deadline fired; keep conn unusable and surface ctx.Err().
			if err := ctx.Err(); err != nil {
				return err
			}
			return context.Canceled
		}
		_ = conn.SetDeadline(time.Time{})
		return ctx.Err()
	}
}

const (
	socks5Version         = 0x05
	socks5CmdConnect      = 0x01
	socks5AuthNone        = 0x00
	socks5AuthUserPass    = 0x02
	socks5AuthNoAccept    = 0xFF
	socks5UserPassVersion = 0x01
	socks5AtypIPv4        = 0x01
	socks5AtypDomain      = 0x03
	socks5AtypIPv6        = 0x04
)

func dialSOCKS5(
	ctx context.Context,
	baseDialer *net.Dialer,
	proxyAddr, user, pass string,
	hasAuth bool,
	network, targetAddr string,
) (net.Conn, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	switch network {
	case "tcp", "tcp4", "tcp6":
	default:
		return nil, fmt.Errorf("socks5: unsupported network %q", network)
	}

	targetHost, targetPortStr, err := net.SplitHostPort(targetAddr)
	if err != nil {
		return nil, fmt.Errorf("socks5: invalid target address %q: %w", targetAddr, err)
	}
	targetPort, err := strconv.Atoi(targetPortStr)
	if err != nil || targetPort < 1 || targetPort > 65535 {
		return nil, fmt.Errorf("socks5: invalid target port %q", targetPortStr)
	}

	conn, err := baseDialer.DialContext(ctx, "tcp", proxyAddr)
	if err != nil {
		return nil, fmt.Errorf("socks5: dial proxy: %w", err)
	}
	success := false
	defer func() {
		if !success {
			_ = conn.Close()
		}
	}()

	release := bindContextDeadline(ctx, conn)

	// 1. Greeting: offer NoAuth, plus Username/Password if credentials were supplied.
	var greeting []byte
	if hasAuth {
		greeting = []byte{socks5Version, 2, socks5AuthNone, socks5AuthUserPass}
	} else {
		greeting = []byte{socks5Version, 1, socks5AuthNone}
	}
	if _, err := conn.Write(greeting); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, fmt.Errorf("socks5: greeting: %w", ctxErr)
		}
		return nil, fmt.Errorf("socks5: write greeting: %w", err)
	}

	var methodChoice [2]byte
	if _, err := io.ReadFull(conn, methodChoice[:]); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, fmt.Errorf("socks5: greeting reply: %w", ctxErr)
		}
		return nil, fmt.Errorf("socks5: read method selection: %w", err)
	}
	if methodChoice[0] != socks5Version {
		return nil, fmt.Errorf("socks5: unexpected proxy version 0x%02x", methodChoice[0])
	}

	// 2. Optional RFC 1929 username/password sub-negotiation.
	switch methodChoice[1] {
	case socks5AuthNone:
		// proceed
	case socks5AuthUserPass:
		if !hasAuth {
			return nil, errors.New("socks5: proxy requires username/password authentication")
		}
		authReq := make([]byte, 0, 3+len(user)+len(pass))
		authReq = append(authReq, socks5UserPassVersion, byte(len(user)))
		authReq = append(authReq, user...)
		authReq = append(authReq, byte(len(pass)))
		authReq = append(authReq, pass...)
		if _, err := conn.Write(authReq); err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, fmt.Errorf("socks5: auth write: %w", ctxErr)
			}
			return nil, fmt.Errorf("socks5: write auth: %w", err)
		}
		var authResp [2]byte
		if _, err := io.ReadFull(conn, authResp[:]); err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, fmt.Errorf("socks5: auth reply: %w", ctxErr)
			}
			return nil, fmt.Errorf("socks5: read auth response: %w", err)
		}
		if authResp[1] != 0x00 {
			return nil, errors.New("socks5: authentication rejected by proxy")
		}
	case socks5AuthNoAccept:
		return nil, errors.New("socks5: no acceptable authentication methods")
	default:
		return nil, fmt.Errorf("socks5: unsupported auth method 0x%02x", methodChoice[1])
	}

	// 3. CONNECT request: preserve hostnames as ATYP 0x03 so proxy performs remote DNS resolution.
	req := make([]byte, 0, 4+1+len(targetHost)+2)
	req = append(req, socks5Version, socks5CmdConnect, 0x00)
	if ip := net.ParseIP(targetHost); ip != nil {
		if ip4 := ip.To4(); ip4 != nil {
			req = append(req, socks5AtypIPv4)
			req = append(req, ip4...)
		} else {
			req = append(req, socks5AtypIPv6)
			req = append(req, ip.To16()...)
		}
	} else {
		if len(targetHost) == 0 || len(targetHost) > 255 {
			return nil, fmt.Errorf("socks5: invalid target hostname length %d", len(targetHost))
		}
		req = append(req, socks5AtypDomain, byte(len(targetHost)))
		req = append(req, targetHost...)
	}
	var portBuf [2]byte
	binary.BigEndian.PutUint16(portBuf[:], uint16(targetPort))
	req = append(req, portBuf[:]...)

	if _, err := conn.Write(req); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, fmt.Errorf("socks5: connect write: %w", ctxErr)
		}
		return nil, fmt.Errorf("socks5: write connect request: %w", err)
	}

	// 4. Read CONNECT reply header (VER, REP, RSV, ATYP).
	var hdr [4]byte
	if _, err := io.ReadFull(conn, hdr[:]); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, fmt.Errorf("socks5: connect reply: %w", ctxErr)
		}
		return nil, fmt.Errorf("socks5: read connect reply header: %w", err)
	}
	if hdr[0] != socks5Version {
		return nil, fmt.Errorf("socks5: unexpected reply version 0x%02x", hdr[0])
	}
	if hdr[1] != 0x00 {
		return nil, fmt.Errorf("socks5: connect failed: %s", socks5ReplyMessage(hdr[1]))
	}

	// 5. Strictly consume BND.ADDR + BND.PORT according to ATYP to keep stream aligned.
	switch hdr[3] {
	case socks5AtypIPv4:
		var discard [4 + 2]byte
		if _, err := io.ReadFull(conn, discard[:]); err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, fmt.Errorf("socks5: read ipv4 bind addr: %w", ctxErr)
			}
			return nil, fmt.Errorf("socks5: read ipv4 bind addr: %w", err)
		}
	case socks5AtypDomain:
		var lenBuf [1]byte
		if _, err := io.ReadFull(conn, lenBuf[:]); err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, fmt.Errorf("socks5: read domain bind len: %w", ctxErr)
			}
			return nil, fmt.Errorf("socks5: read domain bind len: %w", err)
		}
		discard := make([]byte, int(lenBuf[0])+2)
		if _, err := io.ReadFull(conn, discard); err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, fmt.Errorf("socks5: read domain bind addr: %w", ctxErr)
			}
			return nil, fmt.Errorf("socks5: read domain bind addr: %w", err)
		}
	case socks5AtypIPv6:
		var discard [16 + 2]byte
		if _, err := io.ReadFull(conn, discard[:]); err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, fmt.Errorf("socks5: read ipv6 bind addr: %w", ctxErr)
			}
			return nil, fmt.Errorf("socks5: read ipv6 bind addr: %w", err)
		}
	default:
		return nil, fmt.Errorf("socks5: unknown reply ATYP 0x%02x", hdr[3])
	}

	if err := release(); err != nil {
		return nil, fmt.Errorf("socks5: handshake canceled: %w", err)
	}
	success = true
	return conn, nil
}

func socks5ReplyMessage(code byte) string {
	switch code {
	case 0x01:
		return "general SOCKS server failure"
	case 0x02:
		return "connection not allowed by ruleset"
	case 0x03:
		return "network unreachable"
	case 0x04:
		return "host unreachable"
	case 0x05:
		return "connection refused"
	case 0x06:
		return "TTL expired"
	case 0x07:
		return "command not supported"
	case 0x08:
		return "address type not supported"
	default:
		return fmt.Sprintf("error code 0x%02x", code)
	}
}

func dialHTTPConnect(
	ctx context.Context,
	baseDialer *net.Dialer,
	proxyAddr, user, pass string,
	hasAuth bool,
	network, targetAddr string,
) (net.Conn, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	switch network {
	case "tcp", "tcp4", "tcp6":
	default:
		return nil, fmt.Errorf("http proxy: unsupported network %q", network)
	}

	conn, err := baseDialer.DialContext(ctx, "tcp", proxyAddr)
	if err != nil {
		return nil, fmt.Errorf("http proxy: dial proxy: %w", err)
	}
	success := false
	defer func() {
		if !success {
			_ = conn.Close()
		}
	}()

	release := bindContextDeadline(ctx, conn)

	var sb strings.Builder
	sb.WriteString("CONNECT ")
	sb.WriteString(targetAddr)
	sb.WriteString(" HTTP/1.1\r\nHost: ")
	sb.WriteString(targetAddr)
	sb.WriteString("\r\n")
	if hasAuth {
		token := base64.StdEncoding.EncodeToString([]byte(user + ":" + pass))
		sb.WriteString("Proxy-Authorization: Basic ")
		sb.WriteString(token)
		sb.WriteString("\r\n")
	}
	sb.WriteString("\r\n")

	if _, err := io.WriteString(conn, sb.String()); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, fmt.Errorf("http proxy: write CONNECT: %w", ctxErr)
		}
		return nil, fmt.Errorf("http proxy: write CONNECT: %w", err)
	}

	br := bufio.NewReader(conn)
	connectReq := &http.Request{Method: http.MethodConnect}
	resp, err := http.ReadResponse(br, connectReq)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, fmt.Errorf("http proxy: read CONNECT response: %w", ctxErr)
		}
		return nil, fmt.Errorf("http proxy: read CONNECT response: %w", err)
	}
	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("http proxy: CONNECT rejected with %s", resp.Status)
	}

	if err := release(); err != nil {
		return nil, fmt.Errorf("http proxy: handshake canceled: %w", err)
	}

	success = true
	if br.Buffered() > 0 {
		return &bufferedConn{Conn: conn, r: br}, nil
	}
	return conn, nil
}

// bufferedConn preserves any tunneled bytes already read ahead by bufio.Reader during HTTP CONNECT.
type bufferedConn struct {
	net.Conn
	r *bufio.Reader
}

func (c *bufferedConn) Read(p []byte) (int, error) {
	return c.r.Read(p)
}
