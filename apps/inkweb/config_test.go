package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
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
