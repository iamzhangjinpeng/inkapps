package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// handlerTransport executes an http.Handler in-process without opening any local TCP socket,
// so unit tests run reliably in restricted or offline environments.
type handlerTransport struct {
	handler http.Handler
}

func (rt handlerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	rec := httptest.NewRecorder()
	rt.handler.ServeHTTP(rec, req)
	return rec.Result(), nil
}

func newMockGatewayClient(h http.HandlerFunc) *GatewayClient {
	return &GatewayClient{
		Endpoint:   "https://mock.weread.local/api/agent/gateway",
		SkillVer:   "1.0.7",
		HTTPClient: &http.Client{Transport: handlerTransport{handler: h}},
	}
}

func TestGatewayClientProtocolAndEndpoints(t *testing.T) {
	var seenAuth string
	var seenBodies []map[string]any

	c := newMockGatewayClient(func(w http.ResponseWriter, r *http.Request) {
		seenAuth = r.Header.Get("Authorization")
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("decode body: %v", err)
		}
		seenBodies = append(seenBodies, body)

		apiName, _ := body["api_name"].(string)
		switch apiName {
		case "/readdata/detail":
			_, _ = w.Write([]byte(`{"errcode":0,"totalReadTime":7260,"readDays":5,"dayAverageReadTime":1200,"preferTimeWord":"偏好夜间阅读"}`))
		case "/user/notebooks":
			_, _ = w.Write([]byte(`{"errcode":0,"totalBookCount":2,"totalNoteCount":15,"hasMore":0,"books":[{"bookId":"b1","book":{"bookId":"b1","title":"三体","author":"刘慈欣"},"reviewCount":2,"noteCount":10,"bookmarkCount":3,"sort":100}]}`))
		case "/book/bookmarklist":
			_, _ = w.Write([]byte(`{"errcode":0,"updated":[{"bookmarkId":"bm1","bookId":"b1","markText":"给岁月以文明，而不是给文明以岁月。","createTime":1700000000}]}`))
		case "/review/list/mine":
			// Verify lowercase bookid per official notes.md.
			if body["bookid"] != "b1" {
				t.Errorf("expected lowercase bookid=b1, got %v", body["bookid"])
			}
			_, _ = w.Write([]byte(`{"errcode":0,"reviews":[{"review":{"reviewId":"rv1","content":"很有启发的一句话，值得反复回味。","abstract":"弱小和无知不是生存的障碍，傲慢才是。","createTime":1700000100}}]}`))
		default:
			_, _ = w.Write([]byte(`{"errcode":-2012,"errmsg":"invalid token"}`))
		}
	})
	ctx := context.Background()

	d, err := c.FetchReadData(ctx, "wrk-test-key", ModeMonthly, 0)
	if err != nil {
		t.Fatalf("FetchReadData: %v", err)
	}
	if seenAuth != "Bearer wrk-test-key" {
		t.Fatalf("unexpected Authorization header: %q", seenAuth)
	}
	if d.TotalReadTime != 7260 || d.ReadDays != 5 {
		t.Fatalf("unexpected detail: %+v", d)
	}
	// Ensure flat top-level parameters (never nested under "params").
	if _, hasParams := seenBodies[0]["params"]; hasParams {
		t.Fatalf("payload must be flat top-level, not nested under params")
	}
	if seenBodies[0]["skill_version"] != "1.0.7" {
		t.Fatalf("missing skill_version in body: %+v", seenBodies[0])
	}

	nb, err := c.FetchNotebooks(ctx, "wrk-test-key", 10, 0)
	if err != nil || len(nb.Books) != 1 || nb.Books[0].TotalNotes() != 15 {
		t.Fatalf("FetchNotebooks failed: nb=%+v err=%v", nb, err)
	}
	if _, err := c.FetchBookmarks(ctx, "wrk-test-key", "b1"); err != nil {
		t.Fatalf("FetchBookmarks: %v", err)
	}
	if _, err := c.FetchMineReviews(ctx, "wrk-test-key", "b1", 10); err != nil {
		t.Fatalf("FetchMineReviews: %v", err)
	}
}

func TestNormalizePreferTime24AndStreaks(t *testing.T) {
	raw := make([]int64, 24)
	// Index 0 = 06:00, index 16 = 22:00, index 18 = 00:00.
	raw[0] = 600
	raw[16] = 3600
	raw[18] = 1800

	h := NormalizePreferTime24(raw)
	if h[6] != 600 || h[22] != 3600 || h[0] != 1800 {
		t.Fatalf("unexpected 24h mapping: h[6]=%d h[22]=%d h[0]=%d", h[6], h[22], h[0])
	}
	sH, eH, peak := PeakReadingWindow(h)
	if peak == 0 || (sH != 21 && sH != 22) || eH != (sH+2)%24 {
		t.Fatalf("unexpected peak window: %d-%d (%d)", sH, eH, peak)
	}

	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.Local)
	daily := map[string]int64{
		formatTS(now.AddDate(0, 0, -5)): 1200,
		formatTS(now.AddDate(0, 0, -4)): 1200,
		formatTS(now.AddDate(0, 0, -3)): 1200,
		formatTS(now.AddDate(0, 0, -2)): 30, // < 60s, breaks streak
		formatTS(now.AddDate(0, 0, -1)): 600,
		formatTS(now):                   900,
	}
	cur, longest := ComputeStreaks(daily, now)
	if cur != 2 || longest != 3 {
		t.Fatalf("expected cur=2 longest=3, got cur=%d longest=%d", cur, longest)
	}
}

func formatTS(t time.Time) string {
	return jsonNumber(t.Unix())
}

func jsonNumber(v int64) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestStoreConfigPermissionsAndRotation(t *testing.T) {
	dir := t.TempDir()
	store := NewWeReadStore(dir)
	if err := store.SetAPIKey("wrk-secret-123456"); err != nil {
		t.Fatalf("SetAPIKey: %v", err)
	}
	info, err := os.Stat(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatalf("stat config.json: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0600 {
		t.Fatalf("expected config.json perm 0600, got %o", perm)
	}
	if masked := store.MaskedAPIKey(); !strings.Contains(masked, "••••") || strings.Contains(masked, "secret") {
		t.Fatalf("unexpected masked key: %q", masked)
	}

	// Test ResolveOneChartVariant for daily & per-sleep random rotation.
	d1 := time.Date(2026, 12, 24, 10, 0, 0, 0, time.Local)
	d2 := time.Date(2026, 12, 25, 10, 0, 0, 0, time.Local)
	v1 := ResolveOneChartVariant(TplOneAuto, QuoteRefreshDaily, d1, 0)
	v2 := ResolveOneChartVariant(TplOneAuto, QuoteRefreshDaily, d2, 0)
	if v1 == v2 {
		t.Fatalf("expected daily auto rotation to change across consecutive days: %s == %s", v1, v2)
	}
	r1 := ResolveOneChartVariant(TplOneAuto, QuoteRefreshRandom, d1, 1)
	r2 := ResolveOneChartVariant(TplOneAuto, QuoteRefreshRandom, d1, 2)
	if r1 == r2 {
		t.Fatalf("expected per-sleep auto rotation to advance with seq: %s == %s", r1, r2)
	}

	if err := store.ClearCredentialsAndCache(); err != nil {
		t.Fatalf("ClearCredentialsAndCache: %v", err)
	}
	if store.HasAPIKey() {
		t.Fatalf("expected API key cleared")
	}
}

func TestConfigWebServerCSRFAndSave(t *testing.T) {
	store := NewWeReadStore(t.TempDir())
	store.SetClient(newMockGatewayClient(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer wrk-valid-token" {
			_, _ = w.Write([]byte(`{"errcode":-2012,"errmsg":"bad token"}`))
			return
		}
		_, _ = w.Write([]byte(`{"errcode":0,"totalReadTime":3600,"readDays":2}`))
	}))

	ws := newConfigWebServer(store, nil)
	h := ws.handler()

	// GET / renders CSRF token and Cache-Control: no-store
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / status=%d", rec.Code)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("expected Cache-Control: no-store, got %q", cc)
	}
	if !strings.Contains(rec.Body.String(), ws.csrfToken) {
		t.Fatalf("GET / missing csrf token")
	}

	// POST /save without CSRF -> 403
	form := url.Values{"api_key": {"wrk-valid-token"}}
	req := httptest.NewRequest(http.MethodPost, "/save", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 without CSRF, got %d", rec.Code)
	}

	// POST /save with valid CSRF -> saves key and redirects
	form.Set("csrf", ws.csrfToken)
	req = httptest.NewRequest(http.MethodPost, "/save", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("expected 303 on valid save, got %d", rec.Code)
	}
	if !store.HasAPIKey() {
		t.Fatalf("expected API key persisted after valid save")
	}

	// POST /clear with valid CSRF -> clears key
	clearForm := url.Values{"csrf": {ws.csrfToken}}
	req = httptest.NewRequest(http.MethodPost, "/clear", strings.NewReader(clearForm.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther || store.HasAPIKey() {
		t.Fatalf("expected /clear to redirect and wipe key, code=%d hasKey=%v", rec.Code, store.HasAPIKey())
	}
}

func TestParseDurationCNAndAuthorWeights(t *testing.T) {
	if got := ParseDurationCN("5小时30分钟"); got != 5*3600+30*60 {
		t.Fatalf("ParseDurationCN(5小时30分钟) = %d", got)
	}
	if got := ParseDurationCN("45分钟"); got != 45*60 {
		t.Fatalf("ParseDurationCN(45分钟) = %d", got)
	}
	if got := ParseDurationCN("12小时"); got != 12*3600 {
		t.Fatalf("ParseDurationCN(12小时) = %d", got)
	}

	d := &ReadDataDetail{
		PreferAuthor: []PreferAuthorItem{
			{Name: "[法]阿尔贝·加缪", Count: 2, ReadTime: "10小时15分钟"},
			{Name: "马伯庸", Count: 3, ReadTime: "20小时"},
		},
		ReadLongest: []ReadLongestItem{
			{Book: &BookBrief{Title: "活着", Author: "余华"}, ReadTime: 15 * 3600},
		},
	}
	weights := BuildAuthorWeights(d)
	if len(weights) != 3 {
		t.Fatalf("expected 3 authors, got %d: %+v", len(weights), weights)
	}
	if weights[0].Name != "马伯庸" || weights[1].Name != "余华" || weights[2].Name != "阿尔贝·加缪" {
		t.Fatalf("unexpected author ranking/cleanup: %+v", weights)
	}
}

func TestStoreReloadPreservesInteractiveEdits(t *testing.T) {
	dir := t.TempDir()
	daemonStore := NewWeReadStore(dir)
	uiStore := NewWeReadStore(dir)

	// Interactive UI updates template, lock_mode, and API key on disk.
	if err := uiStore.UpdateConfig(func(c *AppConfig) {
		c.APIKey = "wrk-updated-key"
		c.Template = TplOneAuthor
		c.LockMode = ModeAnnually
	}); err != nil {
		t.Fatalf("uiStore.UpdateConfig: %v", err)
	}

	// Daemon reloads before advancing sleep seq and must see & preserve UI changes.
	daemonStore.Reload()
	seq := daemonStore.NextSleepSeq()
	if seq != 1 {
		t.Fatalf("expected sleep seq 1, got %d", seq)
	}
	cfg := daemonStore.Config()
	if cfg.Template != TplOneAuthor || cfg.LockMode != ModeAnnually || cfg.APIKey != "wrk-updated-key" {
		t.Fatalf("daemon lost UI config after Reload+NextSleepSeq: %+v", cfg)
	}
}
