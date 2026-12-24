package security

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	// HeaderPullTimestamp carries the Unix timestamp (seconds) for replay-resistant pull auth.
	HeaderPullTimestamp = "X-PulseGrid-TS"
	// DefaultPullSkew is the maximum allowed clock skew between pulsegrid-server and pulsegrid-agent.
	DefaultPullSkew = 5 * time.Minute
)

var (
	ErrMissingPullAuth = errors.New("missing pull authentication headers")
	ErrExpiredPullAuth = errors.New("pull signature timestamp outside allowed skew window")
	ErrInvalidPullAuth = errors.New("invalid pull authentication signature")
)

// SignPullRequest generates HMAC-SHA256 authentication headers using the SHA-256 tokenHash
// (so pulsegrid-server never needs to store raw plaintext tokens in SQLite).
func SignPullRequest(tokenHash, method, pathWithQuery string, ts int64) (tsHeader, authHeader string) {
	tsStr := strconv.FormatInt(ts, 10)
	sig := computePullHMAC(tokenHash, method, pathWithQuery, tsStr)
	return tsStr, "Bearer " + sig
}

// ApplyPullAuth signs an outbound *http.Request in-place using tokenHash.
func ApplyPullAuth(req *http.Request, tokenHash string, now time.Time) {
	pathWithQuery := req.URL.RequestURI()
	if pathWithQuery == "" {
		pathWithQuery = "/"
	}
	tsStr, authHdr := SignPullRequest(tokenHash, req.Method, pathWithQuery, now.Unix())
	req.Header.Set(HeaderPullTimestamp, tsStr)
	req.Header.Set("Authorization", authHdr)
}

// VerifyPullHTTPRequest verifies an incoming HTTP pull request against expectedTokenHash.
func VerifyPullHTTPRequest(r *http.Request, expectedTokenHash string, now time.Time, maxSkew time.Duration) error {
	tsHdr := strings.TrimSpace(r.Header.Get(HeaderPullTimestamp))
	authHdr := strings.TrimSpace(r.Header.Get("Authorization"))
	pathWithQuery := r.URL.RequestURI()
	if pathWithQuery == "" {
		pathWithQuery = r.URL.Path
	}
	return VerifyPullRequest(expectedTokenHash, r.Method, pathWithQuery, tsHdr, authHdr, now, maxSkew)
}

// VerifyPullRequest validates the timestamp window and constant-time HMAC-SHA256 signature.
func VerifyPullRequest(expectedTokenHash, method, pathWithQuery, tsHeader, authHeader string, now time.Time, maxSkew time.Duration) error {
	expectedKey := strings.ToLower(strings.TrimSpace(expectedTokenHash))
	if len(expectedKey) != 64 {
		return ErrInvalidPullAuth
	}
	tsStr := strings.TrimSpace(tsHeader)
	authStr := strings.TrimSpace(authHeader)
	if tsStr == "" || len(authStr) < 8 || !strings.EqualFold(authStr[:7], "Bearer ") {
		return ErrMissingPullAuth
	}
	sigHex := strings.TrimSpace(authStr[7:])
	gotSig, err := hex.DecodeString(sigHex)
	if err != nil || len(gotSig) != sha256.Size {
		return ErrInvalidPullAuth
	}

	tsVal, err := strconv.ParseInt(tsStr, 10, 64)
	if err != nil || tsVal <= 0 {
		return ErrInvalidPullAuth
	}
	if maxSkew <= 0 {
		maxSkew = DefaultPullSkew
	}
	skewSec := int64(maxSkew.Seconds())
	diff := now.Unix() - tsVal
	if diff < -skewSec || diff > skewSec {
		return ErrExpiredPullAuth
	}

	wantHex := computePullHMAC(expectedKey, method, pathWithQuery, tsStr)
	wantSig, err := hex.DecodeString(wantHex)
	if err != nil {
		return ErrInvalidPullAuth
	}
	if !hmac.Equal(gotSig, wantSig) {
		return ErrInvalidPullAuth
	}
	return nil
}

func computePullHMAC(tokenHash, method, pathWithQuery, tsStr string) string {
	key := []byte(strings.ToLower(strings.TrimSpace(tokenHash)))
	mac := hmac.New(sha256.New, key)
	msg := fmt.Sprintf("pg-pull-v1:%s:%s:%s", tsStr, strings.ToUpper(strings.TrimSpace(method)), pathWithQuery)
	_, _ = mac.Write([]byte(msg))
	return hex.EncodeToString(mac.Sum(nil))
}
