package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateSiteURL(t *testing.T) {
	cases := []struct {
		in      string
		wantOK  bool
		wantOut string
	}{
		{"https://ink.weread.qq.com", true, "https://ink.weread.qq.com"},
		{"https://zh.m.wikipedia.org", true, "https://zh.m.wikipedia.org"},
		{"ink.weread.qq.com", true, "https://ink.weread.qq.com"},
		{"javascript:alert(1)", false, ""},
		{"file:///etc/passwd", false, ""},
		{"", false, ""},
	}
	for _, tc := range cases {
		got, err := validateSiteURL(tc.in)
		if tc.wantOK && err != nil {
			t.Errorf("validateSiteURL(%q) unexpected err: %v", tc.in, err)
		}
		if !tc.wantOK && err == nil {
			t.Errorf("validateSiteURL(%q) expected error, got %q", tc.in, got)
		}
		if tc.wantOK && got != tc.wantOut {
			t.Errorf("validateSiteURL(%q) = %q, want %q", tc.in, got, tc.wantOut)
		}
	}
}

func TestConfigSaveLoadRoundTrip(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.json")
	cfg := defaultConfig()
	cfg.UIMode = "lite"
	cfg.Sites = append(cfg.Sites, SitePreset{
		ID:          "custom",
		Name:        "自定义阅读站",
		URL:         "https://zh.m.wikipedia.org",
		ScaleFactor: "1.5",
		DesktopUA:   true,
		KeepAwake:   true,
	})
	cfg.ActiveSiteID = "custom"

	if err := saveConfig(p, cfg); err != nil {
		t.Fatalf("saveConfig failed: %v", err)
	}
	got := loadConfig(p)
	if got.UIMode != "lite" || got.ActiveSiteID != "custom" || len(got.Sites) != len(cfg.Sites) {
		t.Fatalf("round-trip mismatch: got %+v", got)
	}
	if !got.ActiveSite().KeepAwake || got.ActiveSite().ScaleFactor != "1.5" {
		t.Fatalf("active site fields mismatch: %+v", got.ActiveSite())
	}
}

func TestConfigServerAPI(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	var opened SitePreset
	cs := &ConfigServer{
		cfgPath: cfgPath,
		onOpenSite: func(s SitePreset) {
			opened = s
		},
	}
	h := cs.handler()

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/config", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/config status=%d", rec.Code)
	}

	body := bytes.NewBufferString(`{"name":"维基百科","url":"https://zh.m.wikipedia.org"}`)
	rec2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodPost, "/api/open", body)
	req2.Header.Set("Content-Type", "application/json")
	h.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("POST /api/open status=%d body=%s", rec2.Code, rec2.Body.String())
	}
	if opened.URL != "https://zh.m.wikipedia.org" || opened.Name != "维基百科" {
		t.Fatalf("expected onOpenSite callback, got %+v", opened)
	}

	var resp struct {
		OK     bool      `json:"ok"`
		Config AppConfig `json:"config"`
	}
	if err := json.Unmarshal(rec2.Body.Bytes(), &resp); err != nil || !resp.OK {
		t.Fatalf("decode response failed: %v", err)
	}
	if resp.Config.ActiveSite().URL != "https://zh.m.wikipedia.org" {
		t.Fatalf("active site not updated: %+v", resp.Config.ActiveSite())
	}

	// Reject invalid URL scheme in POST /api/config
	badBody := bytes.NewBufferString(`{"config":{"ui_mode":"auto","sites":[{"id":"bad","name":"x","url":"javascript:alert(1)"}]}}`)
	rec3 := httptest.NewRecorder()
	req3 := httptest.NewRequest(http.MethodPost, "/api/config", badBody)
	req3.Header.Set("Content-Type", "application/json")
	h.ServeHTTP(rec3, req3)
	if rec3.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for javascript: URL, got %d", rec3.Code)
	}
}

func TestConfigServerRejectsCrossSiteWrites(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	cs := &ConfigServer{
		cfgPath: cfgPath,
		url:     "http://192.168.1.50:8899",
		host:    "192.168.1.50:8899",
	}
	h := cs.handler()

	openBody := `{"site_id":"","url":"https://example.com","name":"x"}`
	cases := []struct {
		name        string
		contentType string
		host        string
		origin      string
		wantStatus  int
	}{
		{
			// text/plain keeps the request "simple" for browsers, so it must be refused.
			name:        "text/plain cross-site simple request",
			contentType: "text/plain",
			host:        "192.168.1.50:8899",
			origin:      "http://evil.example",
			wantStatus:  http.StatusUnsupportedMediaType,
		},
		{
			name:        "missing content type",
			contentType: "",
			host:        "192.168.1.50:8899",
			wantStatus:  http.StatusUnsupportedMediaType,
		},
		{
			name:        "json content type from foreign origin",
			contentType: "application/json",
			host:        "192.168.1.50:8899",
			origin:      "http://evil.example",
			wantStatus:  http.StatusForbidden,
		},
		{
			// DNS rebinding: attacker hostname resolves to the Kindle IP.
			name:        "json content type with foreign host",
			contentType: "application/json",
			host:        "evil.example:8899",
			wantStatus:  http.StatusForbidden,
		},
		{
			name:        "same-origin write allowed",
			contentType: "application/json; charset=utf-8",
			host:        "192.168.1.50:8899",
			origin:      "http://192.168.1.50:8899",
			wantStatus:  http.StatusOK,
		},
	}
	for _, tc := range cases {
		for _, path := range []string{"/api/open", "/api/config"} {
			body := openBody
			if path == "/api/config" {
				body = `{"config":{"ui_mode":"auto","sites":[{"id":"s1","name":"x","url":"https://example.com"}]}}`
			}
			req := httptest.NewRequest(http.MethodPost, path, bytes.NewBufferString(body))
			req.Host = tc.host
			if tc.contentType != "" {
				req.Header.Set("Content-Type", tc.contentType)
			}
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != tc.wantStatus {
				t.Errorf("%s (%s): status=%d, want %d body=%s", tc.name, path, rec.Code, tc.wantStatus, rec.Body.String())
			}
		}
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestProbeSiteReachable(t *testing.T) {
	okRT := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusMethodNotAllowed, Body: io.NopCloser(strings.NewReader(""))}, nil
	})
	if ok, reason := probeSiteReachableWithTransport(context.Background(), "https://zh.m.wikipedia.org", okRT); !ok {
		t.Fatalf("expected 405 response to count as reachable, got err=%q", reason)
	}

	refusedRT := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return nil, errors.New("dial tcp: connect: connection refused")
	})
	if ok, reason := probeSiteReachableWithTransport(context.Background(), "https://zh.m.wikipedia.org", refusedRT); ok || !strings.Contains(reason, "拒绝连接") {
		t.Fatalf("expected connection refused error, got ok=%v reason=%q", ok, reason)
	}

	timeoutRT := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return nil, context.DeadlineExceeded
	})
	if ok, reason := probeSiteReachableWithTransport(context.Background(), "https://zh.m.wikipedia.org", timeoutRT); ok || !strings.Contains(reason, "连接超时") {
		t.Fatalf("expected timeout error, got ok=%v reason=%q", ok, reason)
	}

	dnsRT := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return nil, &net.DNSError{Err: "no such host", Name: "example.invalid"}
	})
	if ok, reason := probeSiteReachableWithTransport(context.Background(), "https://example.invalid", dnsRT); ok || !strings.Contains(reason, "无法解析") {
		t.Fatalf("expected DNS error, got ok=%v reason=%q", ok, reason)
	}

	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if ok, _ := probeSiteReachableWithTransport(canceledCtx, "https://zh.m.wikipedia.org", refusedRT); !ok {
		t.Fatalf("expected canceled probe to be suppressed")
	}
}

func TestSanitizeSiteIDAndIsBrowserWindow(t *testing.T) {
	if got := sanitizeSiteID("site-1_'\"<script>"); got != "site-1_script" {
		t.Fatalf("sanitizeSiteID unexpected: %q", got)
	}
	if !isBrowserWindow("Hacker News", "kindle_browser Kindle_browser", 0, 0) {
		t.Fatalf("expected WM_CLASS match for arbitrary webpage title")
	}
	if !isBrowserWindow("自定义桌面时钟", "", 1234, 1234) {
		t.Fatalf("expected _NET_WM_PID match for arbitrary webpage title")
	}
	if isBrowserWindow("L:A_N:titleBar_ID:system", "kindle_browser", 1234, 1234) {
		t.Fatalf("must exclude Kindle system titleBar window")
	}
}

func TestProbeHeadProtocolNoiseFallsBackToRangedGet(t *testing.T) {
	var methods []string
	var gotRange string
	rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		methods = append(methods, r.Method)
		if r.Method == http.MethodHead {
			return nil, io.ErrUnexpectedEOF
		}
		gotRange = r.Header.Get("Range")
		return &http.Response{StatusCode: http.StatusPartialContent, Body: io.NopCloser(strings.NewReader("x"))}, nil
	})
	if ok, reason := probeSiteReachableWithTransport(context.Background(), "https://example.com", rt); !ok {
		t.Fatalf("expected ranged GET fallback to count as reachable, got err=%q", reason)
	}
	if len(methods) != 2 || methods[0] != http.MethodHead || methods[1] != http.MethodGet || gotRange != "bytes=0-0" {
		t.Fatalf("unexpected probe sequence methods=%v range=%q", methods, gotRange)
	}

	// HEAD reset and GET reset as well: stay conservative and suppress the alert.
	var calls int
	resetRT := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		return nil, errors.New("read tcp 10.0.0.2:443: connection reset by peer")
	})
	if ok, reason := probeSiteReachableWithTransport(context.Background(), "https://example.com", resetRT); !ok {
		t.Fatalf("expected double protocol reset to be treated as reachable, got err=%q", reason)
	}
	if calls != 2 {
		t.Fatalf("expected HEAD then ranged GET, got %d calls", calls)
	}

	// HEAD noise followed by a real failure (connection refused) must still report unreachable.
	var n int
	mixedRT := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		n++
		if r.Method == http.MethodHead {
			return nil, errors.New("read tcp 10.0.0.2:443: unexpected EOF")
		}
		return nil, errors.New("dial tcp 10.0.0.2:443: connect: connection refused")
	})
	if ok, reason := probeSiteReachableWithTransport(context.Background(), "https://example.com", mixedRT); ok || !strings.Contains(reason, "拒绝连接") {
		t.Fatalf("expected connection refused after HEAD noise, got ok=%v reason=%q", ok, reason)
	}
}

func TestConfigServerRejectsForeignHostOnGetAndRequiresPairToken(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	cs := &ConfigServer{
		cfgPath:   cfgPath,
		url:       "http://192.168.1.50:8899/?k=deadbeef12345678",
		host:      "192.168.1.50:8899",
		pairToken: "deadbeef12345678",
	}
	h := cs.handler()

	// Foreign Host on GET /api/config (DNS rebinding) must be rejected.
	reqDNS := httptest.NewRequest(http.MethodGet, "http://192.168.1.50:8899/api/config", nil)
	reqDNS.Host = "evil.example:8899"
	reqDNS.Header.Set("X-Inkapps-Token", cs.pairToken)
	recDNS := httptest.NewRecorder()
	h.ServeHTTP(recDNS, reqDNS)
	if recDNS.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on foreign Host GET /api/config, got %d", recDNS.Code)
	}

	// Missing pair token must be rejected on both / and /api/config.
	reqNoTok := httptest.NewRequest(http.MethodGet, "http://192.168.1.50:8899/api/config", nil)
	reqNoTok.Host = cs.host
	recNoTok := httptest.NewRecorder()
	h.ServeHTTP(recNoTok, reqNoTok)
	if recNoTok.Code != http.StatusForbidden {
		t.Fatalf("expected 403 without pair token, got %d", recNoTok.Code)
	}

	// Visiting /?k=<token> sets HttpOnly cookie and redirects to /.
	reqPair := httptest.NewRequest(http.MethodGet, "http://192.168.1.50:8899/?k="+cs.pairToken, nil)
	reqPair.Host = cs.host
	recPair := httptest.NewRecorder()
	h.ServeHTTP(recPair, reqPair)
	if recPair.Code != http.StatusSeeOther {
		t.Fatalf("expected 303 redirect after pairing, got %d", recPair.Code)
	}
	cookies := recPair.Result().Cookies()
	if len(cookies) != 1 || !cookies[0].HttpOnly {
		t.Fatalf("expected HttpOnly pairing cookie, got %+v", cookies)
	}

	// Paired cookie grants GET /api/config and sets security headers.
	reqOK := httptest.NewRequest(http.MethodGet, "http://192.168.1.50:8899/api/config", nil)
	reqOK.Host = cs.host
	reqOK.AddCookie(cookies[0])
	recOK := httptest.NewRecorder()
	h.ServeHTTP(recOK, reqOK)
	if recOK.Code != http.StatusOK {
		t.Fatalf("expected 200 with pairing cookie, got %d", recOK.Code)
	}
	if recOK.Header().Get("X-Frame-Options") != "DENY" {
		t.Fatalf("missing X-Frame-Options: DENY header")
	}

	// Cross-site Sec-Fetch-Site must be rejected even with cookie.
	reqCSRF := httptest.NewRequest(http.MethodPost, "http://192.168.1.50:8899/api/open", bytes.NewBufferString(`{"url":"https://example.com"}`))
	reqCSRF.Host = cs.host
	reqCSRF.Header.Set("Content-Type", "application/json")
	reqCSRF.Header.Set("Sec-Fetch-Site", "cross-site")
	reqCSRF.AddCookie(cookies[0])
	recCSRF := httptest.NewRecorder()
	h.ServeHTTP(recCSRF, reqCSRF)
	if recCSRF.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on cross-site Sec-Fetch-Site, got %d", recCSRF.Code)
	}
}
