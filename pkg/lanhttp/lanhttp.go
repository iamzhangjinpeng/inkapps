package lanhttp

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

const (
	PairCookieName = "inkapps_pair"
	PairQueryParam = "k"
	PairHeaderName = "X-Inkapps-Token"
)

// GenerateToken returns n random bytes hex-encoded (length 2*n). Fails closed if crypto/rand fails.
func GenerateToken(n int) (string, error) {
	if n < 8 {
		n = 8
	}
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generate random token: %w", err)
	}
	return hex.EncodeToString(b), nil
}

// ConstantTimeEqual compares two non-empty secret strings in constant time.
func ConstantTimeEqual(a, b string) bool {
	if a == "" || len(a) != len(b) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// CheckHost enforces that r.Host matches expectedHost (blocking DNS rebinding on all methods).
func CheckHost(r *http.Request, expectedHost string) bool {
	if expectedHost == "" {
		return true
	}
	return strings.EqualFold(strings.TrimSpace(r.Host), expectedHost)
}

// SameOrigin validates Host on all requests and Origin / Referer / Sec-Fetch-Site on browser requests.
func SameOrigin(r *http.Request, expectedHost string) bool {
	if !CheckHost(r, expectedHost) {
		return false
	}
	if sfs := strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site"))); sfs != "" {
		if sfs != "same-origin" && sfs != "none" {
			return false
		}
	}
	want := "http://" + r.Host
	if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" {
		return strings.EqualFold(origin, want)
	}
	if ref := strings.TrimSpace(r.Header.Get("Referer")); ref != "" {
		u, err := url.Parse(ref)
		if err != nil {
			return false
		}
		return strings.EqualFold(u.Scheme, "http") && strings.EqualFold(u.Host, r.Host)
	}
	return true
}

// SetSecurityHeaders applies clickjacking, MIME-sniffing, referrer, and caching protections.
func SetSecurityHeaders(w http.ResponseWriter) {
	h := w.Header()
	h.Set("X-Frame-Options", "DENY")
	h.Set("Content-Security-Policy", "frame-ancestors 'none'")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "no-store")
}

// CheckPairAuth verifies that the request carries the per-session QR pairing token
// (via cookie, X-Inkapps-Token header, or ?k= query parameter).
// When token is empty (e.g. legacy unit tests), authentication is skipped.
// If the token was provided via ?k= on a GET request to "/", it sets an HttpOnly
// SameSite=Strict session cookie and returns (true, true) so the caller can redirect
// to strip the secret from the URL bar/history.
func CheckPairAuth(w http.ResponseWriter, r *http.Request, token string) (authorized bool, setCookieRedirect bool) {
	if token == "" {
		return true, false
	}
	if c, err := r.Cookie(PairCookieName); err == nil && ConstantTimeEqual(c.Value, token) {
		return true, false
	}
	if hdr := strings.TrimSpace(r.Header.Get(PairHeaderName)); ConstantTimeEqual(hdr, token) {
		return true, false
	}
	if q := strings.TrimSpace(r.URL.Query().Get(PairQueryParam)); ConstantTimeEqual(q, token) {
		http.SetCookie(w, &http.Cookie{
			Name:     PairCookieName,
			Value:    token,
			Path:     "/",
			HttpOnly: true,
			SameSite: http.SameSiteStrictMode,
		})
		if r.Method == http.MethodGet && r.URL.Path == "/" {
			return true, true
		}
		return true, false
	}
	return false, false
}
