package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iamzhangjinpeng/inkapps/pkg/fsutil"
	"github.com/iamzhangjinpeng/inkapps/pkg/lanhttp"
	"github.com/iamzhangjinpeng/inkapps/pkg/screensaver"
	"github.com/iamzhangjinpeng/inkapps/pkg/ui"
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
			_, _ = w.Write([]byte(`{"errcode":0,"totalReadTime":7260,"readDays":5,"dayAverageReadTime":1200,"preferTimeWord":"偏好夜间阅读","preferCategoryWord":"偏好阅读文学","preferCategory":[{"categoryId":12345,"categoryTitle":"文学","val":1,"readingTime":3600,"readingCount":2}],"preferAuthor":[{"authorId":67890,"name":"刘慈欣","count":1,"readTime":"1小时"}]}`))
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
	if len(d.PreferCategory) != 1 || d.PreferCategory[0].CategoryID.String() != "12345" || d.PreferCategory[0].CategoryTitle != "文学" {
		t.Fatalf("numeric categoryId was not decoded: %+v", d.PreferCategory)
	}
	if len(d.PreferAuthor) != 1 || d.PreferAuthor[0].AuthorID.String() != "67890" {
		t.Fatalf("numeric authorId was not decoded: %+v", d.PreferAuthor)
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

func TestFlexStringUnmarshal(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want string
	}{
		{`"12345"`, "12345"},
		{`12345`, "12345"},
		{`0`, "0"},
		{`null`, ""},
	} {
		var v struct {
			ID FlexString `json:"id"`
		}
		if err := json.Unmarshal([]byte(`{"id":`+tc.raw+`}`), &v); err != nil {
			t.Fatalf("unmarshal %s: %v", tc.raw, err)
		}
		if v.ID.String() != tc.want {
			t.Fatalf("unmarshal %s = %q, want %q", tc.raw, v.ID.String(), tc.want)
		}
	}
	var v struct {
		ID FlexString `json:"id"`
	}
	if err := json.Unmarshal([]byte(`{"id":true}`), &v); err == nil {
		t.Fatalf("expected error for boolean ID")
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

	// Test ResolveActiveContent for daily & per-sleep random rotation.
	d1 := time.Date(2026, 12, 24, 10, 0, 0, 0, time.Local)
	d2 := time.Date(2026, 12, 25, 10, 0, 0, 0, time.Local)
	v1 := ResolveActiveContent(ContentAuto, QuoteRefreshDaily, d1, 0)
	v2 := ResolveActiveContent(ContentAuto, QuoteRefreshDaily, d2, 0)
	if v1 == v2 {
		t.Fatalf("expected daily auto rotation to change across consecutive days: %s == %s", v1, v2)
	}
	r1 := ResolveActiveContent(ContentAuto, QuoteRefreshRandom, d1, 1)
	r2 := ResolveActiveContent(ContentAuto, QuoteRefreshRandom, d1, 2)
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

	const host = "192.168.1.50:8901"
	base := "http://" + host
	ws, err := newConfigWebServer(store, nil)
	if err != nil {
		t.Fatalf("newConfigWebServer: %v", err)
	}
	ws.host = host
	h := ws.handler()

	// Foreign Host header (DNS rebinding / LAN attacker) is rejected.
	foreign := httptest.NewRequest(http.MethodGet, "http://evil.example:8901/", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, foreign)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for foreign host, got %d", rec.Code)
	}

	// GET / renders CSRF token and Cache-Control: no-store for the advertised host.
	rec = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, base+"/", nil)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / status=%d", rec.Code)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("expected Cache-Control: no-store, got %q", cc)
	}
	firstToken := ws.currentCSRF()
	if firstToken == "" || !strings.Contains(rec.Body.String(), firstToken) {
		t.Fatalf("GET / missing csrf token")
	}

	// POST /save without CSRF -> 403
	form := url.Values{"api_key": {"wrk-valid-token"}}
	req = httptest.NewRequest(http.MethodPost, base+"/save", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 without CSRF, got %d", rec.Code)
	}

	// Cross-site Origin is rejected even with a valid CSRF token.
	form.Set("csrf", firstToken)
	req = httptest.NewRequest(http.MethodPost, base+"/save", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "http://evil.example:8901")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden || store.HasAPIKey() {
		t.Fatalf("expected cross-origin save rejected, code=%d hasKey=%v", rec.Code, store.HasAPIKey())
	}

	// POST /save with valid CSRF + Origin -> saves key, rotates token, redirects.
	req = httptest.NewRequest(http.MethodPost, base+"/save", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", base)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "配置成功") {
		t.Fatalf("expected 200 success page on valid save, got %d body=%s", rec.Code, rec.Body.String())
	}
	if !store.HasAPIKey() {
		t.Fatalf("expected API key persisted after valid save")
	}
	if ws.currentCSRF() == firstToken {
		t.Fatalf("expected CSRF token to rotate after successful save")
	}

	// Reusing the old token for /clear -> 403.
	clearForm := url.Values{"csrf": {firstToken}}
	req = httptest.NewRequest(http.MethodPost, base+"/clear", strings.NewReader(clearForm.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden || !store.HasAPIKey() {
		t.Fatalf("expected reused CSRF rejected, code=%d hasKey=%v", rec.Code, store.HasAPIKey())
	}

	// POST /clear with the rotated token -> clears key.
	clearForm.Set("csrf", ws.currentCSRF())
	req = httptest.NewRequest(http.MethodPost, base+"/clear", strings.NewReader(clearForm.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || store.HasAPIKey() || !strings.Contains(rec.Body.String(), "已清除") {
		t.Fatalf("expected /clear success page and wiped key, code=%d hasKey=%v body=%s", rec.Code, store.HasAPIKey(), rec.Body.String())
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
		c.Content = ContentAuthor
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
	if cfg.Content != ContentAuthor || cfg.LockMode != ModeAnnually || cfg.APIKey != "wrk-updated-key" {
		t.Fatalf("daemon lost UI config after Reload+NextSleepSeq: %+v", cfg)
	}
}

func TestReloadClearsDeletedCacheAndCredentials(t *testing.T) {
	dir := t.TempDir()
	daemonStore := NewWeReadStore(dir)
	uiStore := NewWeReadStore(dir)
	if err := uiStore.SetAPIKey("wrk-secret-key"); err != nil {
		t.Fatalf("SetAPIKey: %v", err)
	}
	uiStore.PutStat(ModeMonthly, 0, &ReadDataDetail{TotalReadTime: 3600, FetchedAt: time.Now().Unix()})
	uiStore.mu.Lock()
	uiStore.qcache = QuoteCache{
		TotalBookCount: 1,
		TotalNoteCount: 1,
		BookSortMap:    map[string]int64{"b1": 1},
		Quotes:         []QuoteEntry{{ID: "q1", BookID: "b1", Text: "缓存中的个人信息测试句子内容足够长", Kind: "highlight"}},
		UpdatedAt:      time.Now().Unix(),
	}
	if err := fsutil.AtomicWriteJSON(uiStore.quotesCachePath(), uiStore.qcache, 0600); err != nil {
		t.Fatalf("write quotes cache: %v", err)
	}
	uiStore.mu.Unlock()

	daemonStore.Reload()
	if !daemonStore.HasAPIKey() || daemonStore.GetStat(ModeMonthly, 0) == nil {
		t.Fatalf("daemon did not load initial cache")
	}
	if _, _, qs := daemonStore.QuoteSummary(); len(qs) != 1 {
		t.Fatalf("daemon did not load initial quotes: %+v", qs)
	}

	if err := uiStore.ClearCredentialsAndCache(); err != nil {
		t.Fatalf("ClearCredentialsAndCache: %v", err)
	}
	daemonStore.Reload()
	if daemonStore.HasAPIKey() {
		t.Fatalf("daemon retained API key after credentials were cleared")
	}
	if d := daemonStore.GetStat(ModeMonthly, 0); d != nil {
		t.Fatalf("daemon retained reading stats after cache clear: %+v", d)
	}
	if _, _, qs := daemonStore.QuoteSummary(); len(qs) != 0 {
		t.Fatalf("daemon retained quotes after cache clear: %+v", qs)
	}

	// Deleting config/cache files directly must also clear the daemon's in-memory copies.
	if err := uiStore.SetAPIKey("wrk-secret-key-2"); err != nil {
		t.Fatalf("SetAPIKey: %v", err)
	}
	daemonStore.Reload()
	if !daemonStore.HasAPIKey() {
		t.Fatalf("daemon should see newly saved key")
	}
	_ = os.Remove(filepath.Join(dir, "config.json"))
	daemonStore.Reload()
	if daemonStore.HasAPIKey() {
		t.Fatalf("daemon retained API key after config.json was removed")
	}
}

func TestConfigUpdateMergeAndNoCredentialResurrection(t *testing.T) {
	dir := t.TempDir()
	daemonStore := NewWeReadStore(dir)
	uiStore := NewWeReadStore(dir)

	if err := uiStore.UpdateConfig(func(c *AppConfig) {
		c.APIKey = "wrk-shared-key"
		c.Content = ContentHeatmap
	}); err != nil {
		t.Fatalf("initial UpdateConfig: %v", err)
	}
	daemonStore.Reload()

	// UI changes a setting after the daemon already loaded its snapshot.
	if err := uiStore.UpdateConfig(func(c *AppConfig) { c.Content = ContentBar }); err != nil {
		t.Fatalf("second UpdateConfig: %v", err)
	}
	// Daemon writes unrelated fields; it must merge onto disk instead of overwriting UI edits.
	if seq := daemonStore.NextSleepSeq(); seq != 1 {
		t.Fatalf("expected sleep seq 1, got %d", seq)
	}
	fresh := NewWeReadStore(dir).Config()
	if fresh.Content != ContentBar || fresh.APIKey != "wrk-shared-key" || fresh.SleepSeq != 1 {
		t.Fatalf("daemon write lost concurrent UI edit: %+v", fresh)
	}

	// Clearing credentials while the daemon holds an old snapshot must never resurrect the key.
	daemonStore.Reload()
	if err := uiStore.ClearCredentialsAndCache(); err != nil {
		t.Fatalf("ClearCredentialsAndCache: %v", err)
	}
	if err := daemonStore.UpdateConfig(func(c *AppConfig) { c.LastSyncAt = 123 }); err != nil {
		t.Fatalf("daemon UpdateConfig: %v", err)
	}
	fresh = NewWeReadStore(dir).Config()
	if fresh.APIKey != "" {
		t.Fatalf("daemon resurrected cleared API key: %q", fresh.APIKey)
	}
}

func TestSelectQuoteSourceFiltersAndPinned(t *testing.T) {
	store := NewWeReadStore("")
	store.mu.Lock()
	store.cfg.QuoteSource = QuoteSourceAll
	store.cfg.QuoteRefresh = QuoteRefreshRandom
	store.qcache.Quotes = []QuoteEntry{
		{ID: "h1", Kind: "highlight", Text: "这是一条足够长的划线原文用于测试筛选功能"},
		{ID: "t1", Kind: "thought", Text: "这是用户自己的想法内容用于测试筛选", Thought: "这是用户自己的想法内容用于测试筛选", Abstract: "这是书里的摘要原文内容用于测试摘要筛选"},
		{ID: "s1", Kind: "summary", Text: "这是只有摘要没有个人想法的内容用于测试", Abstract: "这是只有摘要没有个人想法的内容用于测试"},
	}
	store.mu.Unlock()
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.Local)

	store.mu.Lock()
	store.cfg.QuoteSource = QuoteSourceThought
	store.mu.Unlock()
	for seq := 0; seq < 3; seq++ {
		q := store.SelectQuote(now, seq)
		if q == nil || q.Thought == "" || q.Text != q.Thought {
			t.Fatalf("thought filter returned wrong quote: %+v", q)
		}
	}

	store.mu.Lock()
	store.cfg.QuoteSource = QuoteSourceSummary
	store.mu.Unlock()
	seenSummary := map[string]bool{}
	for seq := 0; seq < 4; seq++ {
		q := store.SelectQuote(now, seq)
		if q == nil || q.Abstract == "" || q.Text != q.Abstract || q.ID == "h1" {
			t.Fatalf("summary filter returned wrong quote: %+v", q)
		}
		seenSummary[q.ID] = true
	}
	if !seenSummary["t1"] || !seenSummary["s1"] {
		t.Fatalf("summary filter should include both review abstract entries, got %v", seenSummary)
	}

	// A pinned quote always wins, even if it is from another source bucket.
	store.mu.Lock()
	store.cfg.PinnedQuoteID = "h1"
	store.mu.Unlock()
	if q := store.SelectQuote(now, 0); q == nil || q.ID != "h1" {
		t.Fatalf("pinned quote should take precedence, got %+v", q)
	}

	// If no entry has an abstract, summary mode returns nil instead of silently showing highlights.
	store.mu.Lock()
	store.cfg.PinnedQuoteID = ""
	store.qcache.Quotes = []QuoteEntry{{ID: "h1", Kind: "highlight", Text: "仅有一条划线原文内容长度足以通过筛选测试"}}
	store.mu.Unlock()
	if q := store.SelectQuote(now, 0); q != nil {
		t.Fatalf("expected nil when summary pool is empty, got %+v", q)
	}
}

func TestSyncQuotesPreservesOldCacheOnMidwayCancel(t *testing.T) {
	dir := t.TempDir()
	store := NewWeReadStore(dir)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	store.SetClient(newMockGatewayClient(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		switch body["api_name"] {
		case "/user/notebooks":
			_, _ = w.Write([]byte(`{"errcode":0,"totalBookCount":2,"totalNoteCount":2,"books":[` +
				`{"bookId":"b1","book":{"bookId":"b1","title":"书一"},"noteCount":1,"sort":10},` +
				`{"bookId":"b2","book":{"bookId":"b2","title":"书二"},"noteCount":1,"sort":20}]}`))
		case "/book/bookmarklist":
			if body["bookId"] == "b2" {
				cancel()
				_, _ = w.Write([]byte(`{"errcode":0,"updated":[]}`))
				return
			}
			_, _ = w.Write([]byte(`{"errcode":0,"updated":[{"bookmarkId":"new-b1","markText":"这是新抓取到的第一条划线原文内容足够长","createTime":200}]}`))
		default:
			_, _ = w.Write([]byte(`{"errcode":0}`))
		}
	}))
	if err := store.SetAPIKey("wrk-key"); err != nil {
		t.Fatalf("SetAPIKey: %v", err)
	}
	store.mu.Lock()
	gen := store.clearGen
	store.qcache = QuoteCache{
		BookSortMap: map[string]int64{"b1": 9, "b2": 19},
		Quotes: []QuoteEntry{
			{ID: "old-b1", BookID: "b1", Text: "这是旧的b1划线缓存内容足够长用于测试", Kind: "highlight", CreateTime: 100},
			{ID: "old-b2", BookID: "b2", Text: "这是旧的b2划线缓存内容足够长用于测试", Kind: "highlight", CreateTime: 100},
		},
		UpdatedAt: 123456,
	}
	store.mu.Unlock()

	if err := store.syncQuotesIncremental(ctx, store.client, "wrk-key", gen); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context canceled, got %v", err)
	}
	if store.qcache.UpdatedAt != 123456 {
		t.Fatalf("aborted sync must not refresh UpdatedAt, got %d", store.qcache.UpdatedAt)
	}
	_, _, qs := store.QuoteSummary()
	ids := map[string]bool{}
	for _, q := range qs {
		ids[q.ID] = true
	}
	if !ids["bm:new-b1"] || !ids["old-b2"] || ids["old-b1"] {
		t.Fatalf("expected new b1 + preserved old b2, got %+v", qs)
	}
	if store.qcache.BookSortMap["b2"] != 19 {
		t.Fatalf("expected old b2 sort preserved for retry, got %+v", store.qcache.BookSortMap)
	}
}

func TestQuoteCurationFavoritesAndHidden(t *testing.T) {
	store := NewWeReadStore("")
	store.mu.Lock()
	store.cfg.QuoteRefresh = QuoteRefreshRandom
	store.qcache.Quotes = []QuoteEntry{
		{ID: "q1", Kind: "highlight", Text: "第一条足够长的划线原文用于测试收藏与隐藏功能"},
		{ID: "q2", Kind: "highlight", Text: "第二条足够长的划线原文用于测试收藏与隐藏功能"},
		{ID: "q3", Kind: "highlight", Text: "第三条足够长的划线原文用于测试收藏与隐藏功能"},
	}
	store.mu.Unlock()
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.Local)

	if err := store.ToggleFavoriteQuote("q2"); err != nil {
		t.Fatalf("ToggleFavoriteQuote: %v", err)
	}
	if err := store.UpdateConfig(func(c *AppConfig) { c.FavoritesOnly = true }); err != nil {
		t.Fatalf("enable FavoritesOnly: %v", err)
	}
	for seq := 0; seq < 4; seq++ {
		if q := store.SelectQuote(now, seq); q == nil || q.ID != "q2" {
			t.Fatalf("favorites-only rotation should only pick q2, got %+v", q)
		}
	}

	// Pinning a hidden quote must clear the pin and exclude it from rotation/browsing.
	if err := store.UpdateConfig(func(c *AppConfig) { c.PinnedQuoteID = "q1"; c.FavoritesOnly = false }); err != nil {
		t.Fatalf("pin q1: %v", err)
	}
	if err := store.ToggleHiddenQuote("q1"); err != nil {
		t.Fatalf("ToggleHiddenQuote: %v", err)
	}
	cfg := store.Config()
	if cfg.PinnedQuoteID != "" {
		t.Fatalf("hiding pinned quote should clear pin, got %q", cfg.PinnedQuoteID)
	}
	for seq := 0; seq < 4; seq++ {
		if q := store.SelectQuote(now, seq); q == nil || q.ID == "q1" {
			t.Fatalf("hidden quote must not be selected, got %+v", q)
		}
	}
	for _, q := range store.VisibleQuotes() {
		if q.ID == "q1" {
			t.Fatalf("hidden quote must not be visible in notes tab")
		}
	}
	if err := store.UnhideAllQuotes(); err != nil {
		t.Fatalf("UnhideAllQuotes: %v", err)
	}
	if len(store.VisibleQuotes()) != 3 {
		t.Fatalf("expected 3 visible quotes after unhide, got %d", len(store.VisibleQuotes()))
	}

	// Without any favorite matching the current source, favorites-only mode falls back safely.
	store.mu.Lock()
	store.cfg.FavoritesOnly = true
	store.cfg.FavoriteQuoteIDs = []string{"missing"}
	store.mu.Unlock()
	if q := store.SelectQuote(now, 0); q == nil {
		t.Fatalf("favorites-only with empty favorite pool should fall back instead of blank")
	}
}

func TestLegacyTemplateConfigMigration(t *testing.T) {
	cases := []struct {
		tpl, frame string
		content    string
		mode       string
	}{
		{TplOneAuto, FramePoster, ContentAuto, DisplayOneCard},
		{TplOneHeatmap, FrameFullscreen, ContentHeatmap, DisplayOneFullscreen},
		{TplOneBar, FrameCard, ContentBar, DisplayOneCard},
		{TplBookshelfPoster, "", ContentBookshelf, DisplayFullscreen},
		{TplDataPoster, FrameFullscreen, ContentOverview, DisplayFullscreen},
		{TplBookCover, FrameFullscreen, ContentCover, DisplayFullscreen},
	}
	for _, tc := range cases {
		cfg := AppConfig{Template: tc.tpl, Frame: tc.frame}
		cfg.normalize()
		if cfg.Content != tc.content || cfg.DisplayMode != tc.mode || cfg.Template != "" || cfg.Frame != FramePoster {
			t.Fatalf("migrate %s/%s => %s/%s (template=%q frame=%q), want %s/%s/%s", tc.tpl, tc.frame, cfg.Content, cfg.DisplayMode, cfg.Template, cfg.Frame, tc.content, tc.mode, FramePoster)
		}
	}

	// Existing config.json on disk should migrate transparently on reload.
	dir := t.TempDir()
	raw := `{"api_key":"wrk-legacy","template":"one_heatmap","frame":"fullscreen","lock_mode":"annually"}`
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(raw), 0600); err != nil {
		t.Fatalf("write legacy config: %v", err)
	}
	cfg := NewWeReadStore(dir).Config()
	if cfg.Content != ContentHeatmap || cfg.DisplayMode != DisplayOneFullscreen || cfg.Template != "" || cfg.APIKey != "wrk-legacy" {
		t.Fatalf("legacy config migration failed: %+v", cfg)
	}
}

func TestApplyPresetAndPreviewRender(t *testing.T) {
	cfg := defaultConfig()
	ApplyPreset(&cfg, "poster")
	if cfg.Content != ContentOverview || cfg.DisplayMode != DisplayFullscreen {
		t.Fatalf("poster preset applied incorrectly: %+v", cfg)
	}
	ApplyPreset(&cfg, "cover")
	if cfg.Content != ContentCover || cfg.DisplayMode != DisplayFullscreen {
		t.Fatalf("cover preset applied incorrectly: %+v", cfg)
	}
	ApplyPreset(&cfg, "one")
	if cfg.Content != ContentAuto || cfg.DisplayMode != DisplayOneCard || cfg.Frame != FramePoster || cfg.Corner != CornerRound || cfg.Contrast != ContrastHigh {
		t.Fatalf("one preset applied incorrectly: %+v", cfg)
	}

	store := NewWeReadStore("")
	store.mu.Lock()
	store.stats[ModeMonthly] = &ReadDataDetail{TotalReadTime: 3600, ReadDays: 1}
	store.mu.Unlock()
	if !store.HasCachedData() {
		t.Fatalf("expected cached data to be detected")
	}
}

func TestHasCachedDataIncludesBookshelfCaches(t *testing.T) {
	store := NewWeReadStore("")
	if store.HasCachedData() {
		t.Fatalf("empty store should not report cached data")
	}
	store.SetBookshelfCache(BookshelfCache{
		ShelfBooks: []BookshelfBook{{BookID: "b1", Title: "三体"}},
	})
	if !store.HasCachedData() {
		t.Fatalf("shelf-only cache should count as cached data")
	}

	recStore := NewWeReadStore("")
	recStore.SetBookshelfCache(BookshelfCache{
		RecommendBooks: []BookshelfBook{{BookID: "b2", Title: "活着"}},
	})
	if !recStore.HasCachedData() {
		t.Fatalf("recommend-only cache should count as cached data")
	}
}

func TestUpdateConfigPreservesEnvOnlyAPIKeyWithoutPersisting(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("WEREAD_API_KEY", "wrk-env-only-key")

	store := NewWeReadStore(dir)
	if got := store.Config().APIKey; got != "wrk-env-only-key" {
		t.Fatalf("env API key not loaded: %q", got)
	}
	if err := store.UpdateConfig(func(c *AppConfig) { c.Content = ContentBar }); err != nil {
		t.Fatalf("UpdateConfig: %v", err)
	}
	if got := store.Config().APIKey; got != "wrk-env-only-key" {
		t.Fatalf("Updating a preference dropped env API key from memory: %q", got)
	}
	if got := store.Config().Content; got != ContentBar {
		t.Fatalf("preference not applied in memory: %q", got)
	}
	data, err := os.ReadFile(store.configPath())
	if err != nil {
		t.Fatalf("read config.json: %v", err)
	}
	var disk AppConfig
	if err := json.Unmarshal(data, &disk); err != nil {
		t.Fatalf("unmarshal config.json: %v", err)
	}
	if disk.APIKey != "" {
		t.Fatalf("env-only API key must not be persisted to config.json: %q", disk.APIKey)
	}
	if disk.Content != ContentBar {
		t.Fatalf("preference not persisted: %q", disk.Content)
	}

	reloaded := NewWeReadStore(dir)
	if got := reloaded.Config().APIKey; got != "wrk-env-only-key" {
		t.Fatalf("reloaded store lost env API key: %q", got)
	}
}

func TestSamplePreviewStoreKeepsSampleCaches(t *testing.T) {
	now := time.Date(2026, 12, 24, 21, 30, 0, 0, time.Local)
	userCfg := defaultConfig()
	userCfg.Content = ContentBookshelf
	userCfg.DisplayMode = DisplayOneCard

	store := buildSamplePreviewStore(now, userCfg)
	if !store.HasCachedData() {
		t.Fatalf("sample preview store lost its cached data")
	}
	if store.GetStat(ModeMonthly, 0) == nil || store.GetStat(ModeAnnually, 0) == nil {
		t.Fatalf("sample preview store lost its stats")
	}
	if got := store.Config(); got.Content != ContentBookshelf || got.DisplayMode != DisplayOneCard {
		t.Fatalf("sample preview did not preserve user presentation prefs: %+v", got)
	}
	if got := store.Config().APIKey; got != "wrk-sample-preview-only" {
		t.Fatalf("sample preview API key changed unexpectedly: %q", got)
	}
}

func TestWebPageShowsCacheAndSyncStatus(t *testing.T) {
	store := NewWeReadStore("")
	_ = store.UpdateConfig(func(c *AppConfig) {
		c.LastSyncAt = time.Date(2026, 12, 24, 14, 32, 0, 0, beijingLoc).Unix()
	})
	store.mu.Lock()
	store.qcache.Quotes = []QuoteEntry{{ID: "q1", Text: "用于显示本地缓存状态的测试句子"}}
	store.mu.Unlock()
	ws, err := newConfigWebServer(store, nil)
	if err != nil {
		t.Fatalf("newConfigWebServer: %v", err)
	}
	ws.host = "192.168.1.50:8901"
	h := ws.handler()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "http://"+ws.host+"/", nil)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / status=%d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "已有阅读数据") || !strings.Contains(body, "2026-12-24 14:32") {
		t.Fatalf("web config page missing cache/sync status: %s", body)
	}
	for _, want := range []string{`id="saveForm"`, `id="saveBtn"`, "正在校验 API Key", "spinner", "fetch(form.action"} {
		if !strings.Contains(body, want) {
			t.Fatalf("web config page missing loading-state hook %q", want)
		}
	}
}

func TestSyncAllDoesNotResurrectCacheAfterClear(t *testing.T) {
	dir := t.TempDir()
	store := NewWeReadStore(dir)
	if err := store.SetAPIKey("wrk-inflight-key"); err != nil {
		t.Fatalf("SetAPIKey: %v", err)
	}

	reqStarted := make(chan struct{}, 1)
	releaseReq := make(chan struct{})
	store.SetClient(newMockGatewayClient(func(w http.ResponseWriter, r *http.Request) {
		select {
		case reqStarted <- struct{}{}:
		default:
		}
		<-releaseReq
		_, _ = w.Write([]byte(`{"errcode":0,"totalReadTime":7200,"readDays":4}`))
	}))

	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = store.SyncAll(context.Background(), true)
	}()

	<-reqStarted
	if err := store.ClearCredentialsAndCache(); err != nil {
		t.Fatalf("ClearCredentialsAndCache: %v", err)
	}
	close(releaseReq)
	<-done

	if store.HasAPIKey() {
		t.Fatalf("expected API key to remain cleared")
	}
	if store.HasCachedData() {
		t.Fatalf("in-flight SyncAll resurrected cached stats/quotes after clear")
	}
	if cfg := store.Config(); cfg.LastSyncAt != 0 {
		t.Fatalf("in-flight SyncAll resurrected LastSyncAt=%d after clear", cfg.LastSyncAt)
	}
	if matches, _ := filepath.Glob(filepath.Join(dir, "stat_*.json")); len(matches) != 0 {
		t.Fatalf("in-flight SyncAll wrote stat files after clear: %v", matches)
	}
}

func TestConfigSliceIsolationAndInMemoryClear(t *testing.T) {
	store := NewWeReadStore("")
	if err := store.ToggleFavoriteQuote("q1"); err != nil {
		t.Fatalf("ToggleFavoriteQuote: %v", err)
	}
	snap := store.Config()
	if len(snap.FavoriteQuoteIDs) != 1 || snap.FavoriteQuoteIDs[0] != "q1" {
		t.Fatalf("unexpected favorites: %+v", snap.FavoriteQuoteIDs)
	}
	// Mutating the snapshot must not mutate store internals.
	snap.FavoriteQuoteIDs[0] = "tampered"
	if got := store.Config().FavoriteQuoteIDs[0]; got != "q1" {
		t.Fatalf("Config() leaked internal slice backing array: %q", got)
	}
	// Toggling off must not mutate a previously taken snapshot.
	snap2 := store.Config()
	if err := store.ToggleFavoriteQuote("q1"); err != nil {
		t.Fatalf("ToggleFavoriteQuote off: %v", err)
	}
	if snap2.FavoriteQuoteIDs[0] != "q1" {
		t.Fatalf("ToggleFavoriteQuote mutated snapshot backing array: %+v", snap2.FavoriteQuoteIDs)
	}
	// Clearing an in-memory store must keep existing template settings and clear credentials.
	_ = store.UpdateConfig(func(c *AppConfig) {
		c.Content = ContentOverview
		c.DisplayMode = DisplayFullscreen
		c.APIKey = "wrk-mem"
	})
	if err := store.ClearCredentialsAndCache(); err != nil {
		t.Fatalf("ClearCredentialsAndCache: %v", err)
	}
	if cfg := store.Config(); cfg.APIKey != "" || cfg.Content != ContentOverview {
		t.Fatalf("in-memory clear corrupted config: %+v", cfg)
	}
}

func TestComputeStreaksAcrossDST(t *testing.T) {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skip("tzdata unavailable for America/New_York")
	}
	// 2026-03-08 is US Spring-Forward DST (23-hour day).
	d1 := time.Date(2026, 3, 7, 12, 0, 0, 0, loc)
	d2 := time.Date(2026, 3, 8, 12, 0, 0, 0, loc)
	d3 := time.Date(2026, 3, 9, 12, 0, 0, 0, loc)
	daily := map[string]int64{
		formatTS(d1): 600,
		formatTS(d2): 600,
		formatTS(d3): 600,
	}
	cur, longest := ComputeStreaks(daily, d3)
	if cur != 3 || longest != 3 {
		t.Fatalf("expected 3-day streak across DST, got cur=%d longest=%d", cur, longest)
	}
}

func TestAuthError403AndCoverFallback(t *testing.T) {
	var target *APIError
	err403 := &APIError{Code: http.StatusForbidden, Message: "鉴权失败"}
	if !isAuthError(err403, &target) {
		t.Fatalf("expected HTTP 403 to be treated as auth error")
	}
	if !strings.Contains(err403.Error(), "API Key 无效或已过期") {
		t.Fatalf("unexpected 403 error message: %q", err403.Error())
	}

	var buf bytes.Buffer
	img := image.NewGray(image.Rect(0, 0, 4, 4))
	img.SetGray(0, 0, color.Gray{Y: 0x44})
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png encode: %v", err)
	}
	var seenPaths []string
	client := newMockGatewayClient(func(w http.ResponseWriter, r *http.Request) {
		seenPaths = append(seenPaths, r.URL.Path)
		if strings.Contains(r.URL.Path, "/t6_") {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(buf.Bytes())
	})
	got, err := client.DownloadCover(context.Background(), "https://mock.weread.com/cover/s_123.png")
	if err != nil {
		t.Fatalf("DownloadCover fallback failed: %v", err)
	}
	if got.Bounds().Dx() != 4 || len(seenPaths) != 2 || !strings.Contains(seenPaths[0], "/t6_") || !strings.Contains(seenPaths[1], "/s_") {
		t.Fatalf("unexpected fallback sequence: paths=%v bounds=%v", seenPaths, got.Bounds())
	}
}

func TestCoverURLSafetyValidation(t *testing.T) {
	bad := []string{
		"ftp://cdn.example.com/cover.jpg",
		"file:///tmp/cover.jpg",
		"https://localhost/cover.jpg",
		"https://printer.local/cover.jpg",
		"https://127.0.0.1/cover.jpg",
		"https://10.0.0.5/cover.jpg",
		"https://192.168.1.8/cover.jpg",
		"https://169.254.169.254/latest/meta-data",
		"https://[::1]/cover.jpg",
		"https://user:pass@cdn.example.com/cover.jpg",
	}
	for _, raw := range bad {
		if _, err := validateCoverURL(raw); err == nil {
			t.Fatalf("expected cover URL rejection for %q", raw)
		}
	}
	for _, raw := range []string{
		"https://cdn.example.com/cover.jpg",
		"https://8.8.8.8/cover.jpg",
		"http://cdn.example.com/cover.jpg",
	} {
		if _, err := validateCoverURL(raw); err != nil {
			t.Fatalf("valid cover URL rejected %q: %v", raw, err)
		}
	}
}

func TestExpandedSettingsFitsSmallKindleScreens(t *testing.T) {
	fb, err := ui.LoadSystemFonts()
	if err != nil {
		t.Skipf("system fonts unavailable: %v", err)
	}
	defer fb.Close()

	store := NewWeReadStore("")
	st := UIState{Tab: TabOverview, Mode: ModeMonthly, ShowMenu: true, Now: time.Now()}
	for _, dim := range [][2]int{{1072, 1448}, {758, 1024}, {600, 800}} {
		layout := RenderDashboard(fb, dim[0], dim[1], store, screensaver.Status{}, st)
		for _, hit := range layout.Hits {
			if hit.Rect.Min.X < 0 || hit.Rect.Min.Y < 0 || hit.Rect.Max.X > dim[0] || hit.Rect.Max.Y > dim[1] {
				t.Fatalf("hit %q (%v) overflows %dx%d screen", hit.Action, hit.Rect, dim[0], dim[1])
			}
		}
	}
}

func TestReloadInvalidatesInFlightSyncOnCredentialChange(t *testing.T) {
	dir := t.TempDir()
	daemonStore := NewWeReadStore(dir)
	if err := daemonStore.SetAPIKey("wrk-old-key"); err != nil {
		t.Fatalf("SetAPIKey old: %v", err)
	}
	daemonStore.mu.RLock()
	oldGen := daemonStore.clearGen
	daemonStore.mu.RUnlock()

	// Simulate the interactive process replacing credentials on disk.
	uiStore := NewWeReadStore(dir)
	if err := uiStore.SetAPIKey("wrk-new-key"); err != nil {
		t.Fatalf("SetAPIKey new: %v", err)
	}
	daemonStore.Reload()
	if !daemonStore.isStaleSync(oldGen) {
		t.Fatalf("Reload with changed API key did not invalidate previous sync generation")
	}

	// Reloading with unchanged credentials must not cancel a valid in-flight sync.
	daemonStore.mu.RLock()
	gen := daemonStore.clearGen
	daemonStore.mu.RUnlock()
	daemonStore.Reload()
	if daemonStore.isStaleSync(gen) {
		t.Fatalf("Reload with unchanged API key unexpectedly invalidated sync generation")
	}
}

func TestSetAPIKeyWithStatIsAtomicAndCleared(t *testing.T) {
	dir := t.TempDir()
	store := NewWeReadStore(dir)
	d := &ReadDataDetail{TotalReadTime: 3600, ReadDays: 2, FetchedAt: 123}
	if err := store.SetAPIKeyWithStat(" wrk-new-key ", d); err != nil {
		t.Fatalf("SetAPIKeyWithStat: %v", err)
	}
	if got := store.Config().APIKey; got != "wrk-new-key" {
		t.Fatalf("unexpected saved key %q", got)
	}
	if got := store.GetStat(ModeMonthly, 0); got == nil || got.TotalReadTime != 3600 {
		t.Fatalf("monthly stat not saved: %+v", got)
	}
	if err := store.ClearCredentialsAndCache(); err != nil {
		t.Fatalf("ClearCredentialsAndCache: %v", err)
	}
	if store.HasAPIKey() || store.GetStat(ModeMonthly, 0) != nil {
		t.Fatalf("clear did not remove key and stat")
	}
}

func TestReplacingAPIKeyClearsPreviousAccountCaches(t *testing.T) {
	dir := t.TempDir()
	store := NewWeReadStore(dir)
	if err := store.SetAPIKey("wrk-old-account"); err != nil {
		t.Fatalf("SetAPIKey old: %v", err)
	}
	store.PutStat(ModeMonthly, 0, &ReadDataDetail{TotalReadTime: 3600})
	store.PutStat(ModeAnnually, 0, &ReadDataDetail{TotalReadTime: 7200})
	store.PutStat(ModeMonthly, 1760000000, &ReadDataDetail{TotalReadTime: 1800})
	store.mu.Lock()
	store.qcache = QuoteCache{TotalBookCount: 2, TotalNoteCount: 3, BookSortMap: map[string]int64{"b1": 1}, Quotes: []QuoteEntry{{ID: "q1", Text: "旧账号句子"}}}
	store.shelf = BookshelfCache{ShelfBooks: []BookshelfBook{{BookID: "b1", Title: "旧账号书"}}}
	store.mu.Unlock()

	// Adding account-scoped preferences under the same key must not clear data.
	if err := store.UpdateConfig(func(c *AppConfig) {
		c.PinnedQuoteID = "q1"
		c.FavoriteQuoteIDs = []string{"q1"}
		c.HiddenQuoteIDs = []string{"q2"}
		c.FavoritesOnly = true
		c.LastSyncAt = 12345
	}); err != nil {
		t.Fatalf("UpdateConfig prefs: %v", err)
	}
	if store.GetStat(ModeMonthly, 0) == nil {
		t.Fatalf("same-key config update should preserve cached stats")
	}

	if err := store.SetAPIKeyWithStat("wrk-new-account", &ReadDataDetail{TotalReadTime: 60}); err != nil {
		t.Fatalf("SetAPIKeyWithStat: %v", err)
	}
	cfg := store.Config()
	if cfg.APIKey != "wrk-new-account" || cfg.PinnedQuoteID != "" || len(cfg.FavoriteQuoteIDs) != 0 || len(cfg.HiddenQuoteIDs) != 0 || cfg.FavoritesOnly || cfg.LastSyncAt != 0 {
		t.Fatalf("key replacement did not reset account preferences: %+v", cfg)
	}
	if got := store.GetStat(ModeMonthly, 0); got == nil || got.TotalReadTime != 60 {
		t.Fatalf("new key monthly stat missing: %+v", got)
	}
	if store.GetStat(ModeAnnually, 0) != nil || store.GetStat(ModeMonthly, 1760000000) != nil {
		t.Fatalf("old-account stats survived key replacement")
	}
	if books, notes, quotes := store.QuoteSummary(); books != 0 || notes != 0 || len(quotes) != 0 {
		t.Fatalf("old-account quotes survived key replacement: books=%d notes=%d quotes=%d", books, notes, len(quotes))
	}
	if shelf := store.BookshelfBooks(ShelfSourceMine); len(shelf) != 0 {
		t.Fatalf("old-account shelf survived key replacement: %+v", shelf)
	}
	if matches, _ := filepath.Glob(filepath.Join(dir, "stat_monthly_1760000000.json")); len(matches) != 0 {
		t.Fatalf("old historical stat file survived key replacement")
	}

	// The plain SetAPIKey path must apply the same account-cache reset.
	store.PutStat(ModeMonthly, 0, &ReadDataDetail{TotalReadTime: 999})
	if err := store.SetAPIKey("wrk-third-account"); err != nil {
		t.Fatalf("SetAPIKey third: %v", err)
	}
	if store.GetStat(ModeMonthly, 0) != nil {
		t.Fatalf("SetAPIKey did not clear cached stats")
	}
}

func TestHistoricalStatCacheFilesArePruned(t *testing.T) {
	dir := t.TempDir()
	store := NewWeReadStore(dir)
	store.PutStat(ModeMonthly, 0, &ReadDataDetail{TotalReadTime: 3600})
	base := int64(1760000000)
	for i := 0; i < maxHistoricalStatFiles+12; i++ {
		store.PutStat(ModeMonthly, base+int64(i), &ReadDataDetail{TotalReadTime: int64(i)})
	}
	matches, _ := filepath.Glob(filepath.Join(dir, "stat_monthly_*.json"))
	if len(matches) > maxHistoricalStatFiles {
		t.Fatalf("historical stat cache grew to %d files (limit %d)", len(matches), maxHistoricalStatFiles)
	}
	if _, err := os.Stat(filepath.Join(dir, "stat_monthly.json")); err != nil {
		t.Fatalf("current-period stat file was pruned: %v", err)
	}
}

func TestSyncAllStopsWhenDiskKeyReplacedBeforeReload(t *testing.T) {
	dir := t.TempDir()
	daemonStore := NewWeReadStore(dir)
	if err := daemonStore.SetAPIKey("wrk-old-key"); err != nil {
		t.Fatalf("SetAPIKey old: %v", err)
	}
	reqStarted := make(chan struct{}, 1)
	releaseReq := make(chan struct{})
	daemonStore.SetClient(newMockGatewayClient(func(w http.ResponseWriter, r *http.Request) {
		select {
		case reqStarted <- struct{}{}:
		default:
		}
		<-releaseReq
		_, _ = w.Write([]byte(`{"errcode":0,"totalReadTime":7200,"readDays":4}`))
	}))
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = daemonStore.SyncAll(context.Background(), true)
	}()
	<-reqStarted

	// UI process replaces the key while daemon sync is in flight; daemon has not Reloaded yet.
	uiStore := NewWeReadStore(dir)
	if err := uiStore.SetAPIKey("wrk-new-key"); err != nil {
		t.Fatalf("SetAPIKey new: %v", err)
	}
	close(releaseReq)
	<-done

	if got := daemonStore.GetStat(ModeMonthly, 0); got != nil {
		t.Fatalf("old-key sync wrote stat after disk key changed: %+v", got)
	}
	if matches, _ := filepath.Glob(filepath.Join(dir, "stat_*.json")); len(matches) != 0 {
		t.Fatalf("old-key sync wrote stat files after disk key changed: %v", matches)
	}
}

func TestHeatmapPanelOptionsPersistAndRender(t *testing.T) {
	dir := t.TempDir()
	disk := NewWeReadStore(dir)
	if err := disk.UpdateConfig(func(c *AppConfig) {
		c.Content = ContentHeatmap
		c.HeatmapHideKPI = true
		c.HeatmapHideBar = true
	}); err != nil {
		t.Fatalf("UpdateConfig: %v", err)
	}
	reloaded := NewWeReadStore(dir).Config()
	if reloaded.Content != ContentHeatmap || !reloaded.HeatmapHideKPI || !reloaded.HeatmapHideBar {
		t.Fatalf("heatmap options not persisted: %+v", reloaded)
	}

	fb, err := ui.LoadSystemFonts()
	if err != nil {
		t.Skipf("system fonts unavailable: %v", err)
	}
	defer fb.Close()
	now := time.Date(2026, 12, 24, 21, 30, 0, 0, time.Local)
	store := buildSampleStore(now)
	monthly := store.GetStat(ModeMonthly, 0)
	annual := store.GetStat(ModeAnnually, 0)
	quote := store.SelectQuote(now, 0)
	render := func(hideKPI, hideBar bool) *image.Gray {
		cfg := store.Config()
		cfg.Content = ContentHeatmap
		cfg.HeatmapHideKPI = hideKPI
		cfg.HeatmapHideBar = hideBar
		return RenderWallpaper(fb, WallpaperData{
			Now: now, Config: cfg, PeriodStat: monthly, AnnualStat: annual, Quote: quote,
		}, 800, 1080)
	}
	full := render(false, false)
	noBars := render(false, true)
	noKPI := render(true, false)
	only := render(true, true)
	for name, img := range map[string]*image.Gray{"full": full, "no_bars": noBars, "no_kpi": noKPI, "only": only} {
		if img == nil || img.Bounds().Dx() != 800 || img.Bounds().Dy() != 1080 {
			t.Fatalf("%s render unexpected bounds: %v", name, img)
		}
	}
	if bytes.Equal(full.Pix, noBars.Pix) || bytes.Equal(full.Pix, noKPI.Pix) || bytes.Equal(full.Pix, only.Pix) {
		t.Fatalf("heatmap toggle variants should render differently")
	}
}

func TestEffectivePeriodDataUsesAnnualLabelOnFallback(t *testing.T) {
	annual := &ReadDataDetail{TotalReadTime: 3600}
	data := WallpaperData{Config: AppConfig{LockMode: ModeMonthly}, AnnualStat: annual}
	stat, mode := effectivePeriodData(data)
	if stat != annual || mode != ModeAnnually {
		t.Fatalf("expected annual fallback with annual label, got stat=%p mode=%q", stat, mode)
	}
	monthly := &ReadDataDetail{TotalReadTime: 60}
	data.PeriodStat = monthly
	stat, mode = effectivePeriodData(data)
	if stat != monthly || mode != ModeMonthly {
		t.Fatalf("expected requested period when available, got stat=%p mode=%q", stat, mode)
	}
}

func TestCoverImageConfigLimits(t *testing.T) {
	if err := validateCoverImageConfig(image.Config{Width: 1200, Height: 1800}); err != nil {
		t.Fatalf("normal cover rejected: %v", err)
	}
	for _, cfg := range []image.Config{
		{Width: 0, Height: 100},
		{Width: maxCoverImageDimension + 1, Height: 100},
		{Width: 3000, Height: 3000},
		{Width: 4000, Height: 4001},
	} {
		if err := validateCoverImageConfig(cfg); err == nil {
			t.Fatalf("expected oversized/invalid cover rejected: %+v", cfg)
		}
	}
}

func TestSyncAllReportsPartialFailure(t *testing.T) {
	store := NewWeReadStore(t.TempDir())
	if err := store.SetAPIKey("wrk-partial"); err != nil {
		t.Fatalf("SetAPIKey: %v", err)
	}
	store.SetClient(newMockGatewayClient(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		apiName, _ := body["api_name"].(string)
		if apiName == "/readdata/detail" && body["mode"] == ModeWeekly {
			_, _ = w.Write([]byte(`{"errcode":500,"errmsg":"temporary failure"}`))
			return
		}
		if apiName == "/readdata/detail" {
			_, _ = w.Write([]byte(`{"errcode":0,"totalReadTime":600,"readDays":1}`))
			return
		}
		_, _ = w.Write([]byte(`{"errcode":0}`))
	}))
	if err := store.UpdateConfig(func(c *AppConfig) {
		c.LockMode = ModeWeekly
	}); err != nil {
		t.Fatalf("UpdateConfig: %v", err)
	}
	msg, err := store.SyncAll(context.Background(), true)
	if err == nil {
		t.Fatalf("expected partial sync error, got nil (%q)", msg)
	}
	if !strings.Contains(msg, "部分同步完成") {
		t.Fatalf("expected partial-sync message, got %q", msg)
	}
	if store.GetStat(ModeMonthly, 0) == nil {
		t.Fatalf("successful period data should still be cached")
	}
}

func TestSmallScreenOneHeatmapShowsMonthlyBars(t *testing.T) {
	fb, err := ui.LoadSystemFonts()
	if err != nil {
		t.Skipf("system fonts unavailable: %v", err)
	}
	defer fb.Close()
	now := time.Date(2026, 12, 24, 21, 30, 0, 0, time.Local)
	store := buildSampleStore(now)
	render := func(hideKPI bool) (*image.Gray, *image.Gray) {
		makeCfg := func(hideBar bool) AppConfig {
			cfg := store.Config()
			cfg.Content = ContentHeatmap
			cfg.DisplayMode = DisplayOneCard
			cfg.HeatmapHideKPI = hideKPI
			cfg.HeatmapHideBar = hideBar
			return cfg
		}
		data := func(cfg AppConfig) WallpaperData {
			return WallpaperData{
				Now: now, Config: cfg,
				PeriodStat: store.GetStat(ModeMonthly, 0),
				AnnualStat: store.GetStat(ModeAnnually, 0),
			}
		}
		return RenderWallpaper(fb, data(makeCfg(false)), 600, 800), RenderWallpaper(fb, data(makeCfg(true)), 600, 800)
	}
	for _, hideKPI := range []bool{false, true} {
		withBars, withoutBars := render(hideKPI)
		if bytes.Equal(withBars.Pix, withoutBars.Pix) {
			t.Fatalf("hideKPI=%v: 600x800 ONE heatmap should visibly render monthly bars when enabled", hideKPI)
		}
	}
	// 600x800 ONE card geometry: availH=327, panelH=380; DrawBarChart needs
	// ~114px to draw its title/axis/plot, so bars must not be dropped here.
	for _, showKPI := range []bool{false, true} {
		hmH, _, barH, bars := computeOneHeatmapLayout(327, 380, showKPI, true)
		if !bars || barH < 115 || hmH < 100 {
			t.Fatalf("showKPI=%v: expected visible bars on 600x800, got hmH=%d barH=%d bars=%v", showKPI, hmH, barH, bars)
		}
	}
}

func TestClearAllRequiresConfirmationOverlay(t *testing.T) {
	fb, err := ui.LoadSystemFonts()
	if err != nil {
		t.Skipf("system fonts unavailable: %v", err)
	}
	defer fb.Close()
	store := NewWeReadStore("")
	if err := store.SetAPIKey("wrk-keep-me"); err != nil {
		t.Fatalf("SetAPIKey: %v", err)
	}
	now := time.Now()
	st := UIState{ShowMenu: true, ConfirmClear: true, Now: now}
	layout := RenderDashboard(fb, 600, 800, store, screensaver.Status{}, st)
	actions := map[string]bool{}
	for _, h := range layout.Hits {
		actions[h.Action] = true
	}
	if !actions["clear_cancel"] || !actions["clear_confirm"] || actions["clear_all"] {
		t.Fatalf("confirmation overlay should intercept clear actions, got %+v", actions)
	}
	if !store.HasAPIKey() {
		t.Fatalf("rendering confirmation must not clear the API key")
	}
}

func TestPreviewTemplateCyclingAndToolbar(t *testing.T) {
	if got := cyclePreviewContent(ContentAuto, 1); got != ContentHeatmap {
		t.Fatalf("expected %s, got %s", ContentHeatmap, got)
	}
	if got := cyclePreviewContent(ContentAuto, -1); got != ContentCover {
		t.Fatalf("expected wrap-around to %s, got %s", ContentCover, got)
	}
	if got := cyclePreviewContent(ContentCover, 1); got != ContentAuto {
		t.Fatalf("expected wrap-around to %s, got %s", ContentAuto, got)
	}

	fb, err := ui.LoadSystemFonts()
	if err != nil {
		t.Skipf("system fonts unavailable: %v", err)
	}
	defer fb.Close()

	store := NewWeReadStore("")
	// Default home view (no key, no cache) shows lockscreen preview + close/menu badges + setup CTA.
	for _, dim := range [][2]int{{1072, 1448}, {758, 1024}, {600, 800}} {
		layout := RenderDashboard(fb, dim[0], dim[1], store, screensaver.Status{}, UIState{Now: time.Now()})
		actions := map[string]bool{}
		for _, h := range layout.Hits {
			actions[h.Action] = true
			if h.Rect.Min.X < 0 || h.Rect.Min.Y < 0 || h.Rect.Max.X > dim[0] || h.Rect.Max.Y > dim[1] {
				t.Fatalf("home hit %q (%v) overflows %dx%d", h.Action, h.Rect, dim[0], dim[1])
			}
		}
		if !actions["exit"] || !actions["open_menu"] || !actions["open_qr"] {
			t.Fatalf("expected exit/open_menu/open_qr on default onboarding lockscreen home (%dx%d), got %v", dim[0], dim[1], actions)
		}
	}

	// First-run data dashboard's preview button must return to the live lockscreen preview.
	onboard := NewWeReadStore("")
	onboardLayout := RenderDashboard(fb, 1072, 1448, onboard, screensaver.Status{}, UIState{
		ShowDashboard: true, Tab: TabOverview, Mode: ModeMonthly, Now: time.Now(),
	})
	onboardActs := map[string]bool{}
	for _, h := range onboardLayout.Hits {
		onboardActs[h.Action] = true
	}
	if !onboardActs["close_dashboard"] || onboardActs["open_preview"] {
		t.Fatalf("onboarding preview action should close dashboard, got %v", onboardActs)
	}

	// With API key configured, home view shows clean lockscreen preview with exit & menu badges only.
	_ = store.SetAPIKey("wrk-home-test")
	layoutAuthed := RenderDashboard(fb, 1072, 1448, store, screensaver.Status{}, UIState{Now: time.Now()})
	actionsAuthed := map[string]bool{}
	for _, h := range layoutAuthed.Hits {
		actionsAuthed[h.Action] = true
	}
	if !actionsAuthed["exit"] || !actionsAuthed["open_menu"] || actionsAuthed["open_qr"] {
		t.Fatalf("unexpected hits on configured lockscreen home: %v", actionsAuthed)
	}
}

func TestBookshelfAPIPrivacyAndRendering(t *testing.T) {
	dir := t.TempDir()
	store := NewWeReadStore(dir)
	if err := store.SetAPIKey("wrk-shelf-key"); err != nil {
		t.Fatalf("SetAPIKey: %v", err)
	}
	var sawRecommendContext bool
	var recMaxIdx []int
	store.SetClient(newMockGatewayClient(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		switch body["api_name"] {
		case "/shelf/sync":
			_, _ = w.Write([]byte(`{"errcode":0,"books":[` +
				`{"bookId":"s1","title":"三体","author":"刘慈欣","readUpdateTime":200,"isTop":1,"secret":0},` +
				`{"bookId":"s2","title":"私密日记","author":"匿名","readUpdateTime":300,"secret":1},` +
				`{"bookId":"s3","title":"百年孤独","author":"马尔克斯","readUpdateTime":150,"secret":0}],` +
				`"albums":[` +
				`{"albumInfo":{"albumId":"a1","name":"三体有声剧","authorName":"演播者","finish":1},"albumInfoExtra":{"secret":0,"lectureReadUpdateTime":120,"isTop":0}},` +
				`{"albumInfo":{"albumId":"a2","name":"私密专辑","authorName":"匿名"},"albumInfoExtra":{"secret":1}}],` +
				`"mp":{"enabled":true}}`))
		case "/book/recommend":
			if ctxStr, _ := body["context"].(string); strings.TrimSpace(ctxStr) != "" {
				sawRecommendContext = true
			}
			maxIdx := 0
			if v, ok := body["maxIdx"].(float64); ok {
				maxIdx = int(v)
			}
			recMaxIdx = append(recMaxIdx, maxIdx)
			// Real /book/recommend items have no searchIdx; maxIdx is an item offset.
			if maxIdx == 0 {
				_, _ = w.Write([]byte(`{"errcode":0,"books":[` +
					`{"bookId":"r1","title":"悉达多","author":"黑塞"},` +
					`{"bookId":"r2","title":"Sapiens","author":"Yuval Noah Harari"}]}`))
			} else if maxIdx == 2 {
				_, _ = w.Write([]byte(`{"errcode":0,"books":[` +
					`{"bookId":"r3","title":"人类简史","author":"赫拉利"}]}`))
			} else if maxIdx == 3 {
				_, _ = w.Write([]byte(`{"errcode":0,"books":[]}`))
			} else {
				t.Fatalf("unexpected recommend maxIdx=%d (expected item offset 0, 2, 3)", maxIdx)
			}
		default:
			_, _ = w.Write([]byte(`{"errcode":0,"totalReadTime":3600,"readDays":2}`))
		}
	}))

	store.mu.RLock()
	gen := store.clearGen
	store.mu.RUnlock()
	if ok, err := store.syncBookshelf(context.Background(), store.client, "wrk-shelf-key", gen, true, true); !ok || err != nil {
		t.Fatalf("syncBookshelf failed: ok=%v err=%v", ok, err)
	}

	if !sawRecommendContext {
		t.Fatalf("expected /book/recommend to send required top-level context")
	}
	if len(recMaxIdx) != 3 || recMaxIdx[0] != 0 || recMaxIdx[1] != 2 || recMaxIdx[2] != 3 {
		t.Fatalf("recommend pagination should advance maxIdx by items consumed (0, 2, 3), got %v", recMaxIdx)
	}
	mine := store.BookshelfBooks(ShelfSourceMine)
	if len(mine) != 3 {
		t.Fatalf("expected 3 visible shelf entries (2 books + 1 album, no private mp), got %+v", mine)
	}
	gotTitles := map[string]bool{}
	for _, b := range mine {
		gotTitles[b.Title] = true
		if b.Title == "私密日记" || b.Title == "私密专辑" || b.Title == "文章收藏" {
			t.Fatalf("private shelf entry leaked into bookshelf cache: %+v", b)
		}
	}
	for _, want := range []string{"三体", "百年孤独", "三体有声剧"} {
		if !gotTitles[want] {
			t.Fatalf("missing shelf entry %q in %+v", want, mine)
		}
	}
	recs := store.BookshelfBooks(ShelfSourceRecommend)
	if len(recs) != 3 || recs[0].Title != "悉达多" || recs[2].Title != "人类简史" {
		t.Fatalf("unexpected recommend books: %+v", recs)
	}

	// Reload from disk preserves bookshelf_cache.json; ClearCredentialsAndCache removes it.
	reloaded := NewWeReadStore(dir)
	if len(reloaded.BookshelfBooks(ShelfSourceMine)) != 3 {
		t.Fatalf("bookshelf_cache.json not reloaded from disk")
	}
	if err := store.ClearCredentialsAndCache(); err != nil {
		t.Fatalf("ClearCredentialsAndCache: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "bookshelf_cache.json")); !os.IsNotExist(err) {
		t.Fatalf("expected bookshelf_cache.json removed on clear, err=%v", err)
	}

	// Verify both ONE bookshelf and full-screen bookshelf poster render cleanly.
	fb, err := ui.LoadSystemFonts()
	if err != nil {
		t.Skipf("system fonts unavailable: %v", err)
	}
	defer fb.Close()
	now := time.Date(2026, 12, 24, 21, 30, 0, 0, time.Local)
	sample := buildSampleStore(now)
	for _, combo := range [][2]string{{ContentBookshelf, DisplayOneCard}, {ContentBookshelf, DisplayFullscreen}} {
		cfg := sample.Config()
		cfg.Content, cfg.DisplayMode = combo[0], combo[1]
		img := RenderWallpaper(fb, WallpaperData{
			Now:        now,
			Config:     cfg,
			PeriodStat: sample.GetStat(ModeMonthly, 0),
			AnnualStat: sample.GetStat(ModeAnnually, 0),
			Quote:      sample.SelectQuote(now, 0),
			ShelfBooks: sample.BookshelfBooks(ShelfSourceMine),
		}, 1072, 1448)
		if img == nil || img.Bounds().Dx() != 1072 || img.Bounds().Dy() != 1448 {
			t.Fatalf("unexpected render result for %s/%s", combo[0], combo[1])
		}
	}
}

func TestBookshelfSyncEmptyResultClearsStaleCache(t *testing.T) {
	dir := t.TempDir()
	store := NewWeReadStore(dir)
	if err := store.SetAPIKey("wrk-empty-key"); err != nil {
		t.Fatalf("SetAPIKey: %v", err)
	}
	empty := false
	store.SetClient(newMockGatewayClient(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["api_name"] == "/shelf/sync" {
			if empty {
				_, _ = w.Write([]byte(`{"errcode":0,"books":[],"albums":[]}`))
			} else {
				_, _ = w.Write([]byte(`{"errcode":0,"books":[{"bookId":"s1","title":"三体","secret":0}]}`))
			}
			return
		}
		_, _ = w.Write([]byte(`{"errcode":0,"books":[]}`))
	}))
	store.mu.RLock()
	gen := store.clearGen
	store.mu.RUnlock()
	ctx := context.Background()
	if ok, err := store.syncBookshelf(ctx, store.client, "wrk-empty-key", gen, true, false); !ok || err != nil {
		t.Fatalf("initial shelf sync failed: ok=%v err=%v", ok, err)
	}
	if len(store.BookshelfBooks(ShelfSourceMine)) != 1 {
		t.Fatalf("expected 1 cached book before empty sync")
	}
	empty = true
	if ok, err := store.syncBookshelf(ctx, store.client, "wrk-empty-key", gen, true, false); !ok || err != nil {
		t.Fatalf("empty shelf sync should still update cache: ok=%v err=%v", ok, err)
	}
	if got := store.BookshelfBooks(ShelfSourceMine); len(got) != 0 {
		t.Fatalf("empty shelf response must clear stale cache, got %+v", got)
	}
	if !store.BookshelfSynced(ShelfSourceMine) {
		t.Fatalf("successful empty shelf sync should still mark source as synced")
	}
	if got := NewWeReadStore(dir).BookshelfBooks(ShelfSourceMine); len(got) != 0 {
		t.Fatalf("empty shelf cache not persisted, got %+v", got)
	}
}

func TestSyncAllFetchesShelfDespiteFreshStats(t *testing.T) {
	dir := t.TempDir()
	store := NewWeReadStore(dir)
	if err := store.SetAPIKey("wrk-fresh-key"); err != nil {
		t.Fatalf("SetAPIKey: %v", err)
	}
	var shelfCalls int
	store.SetClient(newMockGatewayClient(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		switch body["api_name"] {
		case "/shelf/sync":
			shelfCalls++
			_, _ = w.Write([]byte(`{"errcode":0,"books":[{"bookId":"s1","title":"三体","secret":0}]}`))
		default:
			_, _ = w.Write([]byte(`{"errcode":0}`))
		}
	}))
	now := time.Now().Unix()
	store.mu.Lock()
	for _, m := range []string{ModeMonthly, ModeAnnually, ModeWeekly, ModeOverall} {
		store.stats[m] = &ReadDataDetail{FetchedAt: now}
	}
	store.qcache = QuoteCache{UpdatedAt: now, BookSortMap: map[string]int64{}}
	store.mu.Unlock()

	msg, err := store.SyncAll(context.Background(), false)
	if err != nil {
		t.Fatalf("SyncAll: %v", err)
	}
	if shelfCalls == 0 {
		t.Fatalf("SyncAll returned %q without fetching missing shelf cache", msg)
	}
	if len(store.BookshelfBooks(ShelfSourceMine)) != 1 {
		t.Fatalf("shelf cache was not populated after SyncAll")
	}
	if !strings.Contains(msg, "同步完成") {
		t.Fatalf("expected shelf-only sync to report success, got %q", msg)
	}
}

func TestBookshelfSourceDoesNotCrossFallback(t *testing.T) {
	store := NewWeReadStore("")
	store.SetBookshelfCache(BookshelfCache{
		ShelfBooks: []BookshelfBook{{BookID: "s1", Title: "我的书"}},
		UpdatedAt:  time.Now().Unix(),
	})
	if got := store.BookshelfBooks(ShelfSourceRecommend); len(got) != 0 {
		t.Fatalf("recommend source must not fall back to personal shelf: %+v", got)
	}
	if got := store.BookshelfBooks(ShelfSourceMine); len(got) != 1 {
		t.Fatalf("mine source should keep own books: %+v", got)
	}
}

func TestSyncAllPrioritizesBookshelfTemplate(t *testing.T) {
	store := NewWeReadStore(t.TempDir())
	if err := store.SetAPIKey("wrk-shelf-priority"); err != nil {
		t.Fatalf("SetAPIKey: %v", err)
	}
	var calls []string
	store.SetClient(newMockGatewayClient(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		apiName, _ := body["api_name"].(string)
		calls = append(calls, apiName)
		if apiName == "/shelf/sync" {
			_, _ = w.Write([]byte(`{"errcode":0,"books":[{"bookId":"s1","title":"三体","secret":0}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"errcode":0}`))
	}))
	if err := store.UpdateConfig(func(c *AppConfig) {
		c.Content = ContentBookshelf
		c.DisplayMode = DisplayFullscreen
		c.BookshelfSource = ShelfSourceMine
	}); err != nil {
		t.Fatalf("UpdateConfig: %v", err)
	}
	if _, err := store.SyncAll(context.Background(), false); err != nil {
		t.Fatalf("SyncAll: %v", err)
	}
	if len(calls) == 0 || calls[0] != "/shelf/sync" {
		t.Fatalf("bookshelf template should sync /shelf/sync first, got %v", calls)
	}
	if len(store.BookshelfBooks(ShelfSourceMine)) != 1 || !store.BookshelfSynced(ShelfSourceMine) {
		t.Fatalf("shelf cache not populated after prioritized sync")
	}

	// Auto rotation + random quote refresh resolves to the current sleep seq;
	// when that seq is the bookshelf variant, shelf sync must still run first.
	store2 := NewWeReadStore(t.TempDir())
	if err := store2.SetAPIKey("wrk-shelf-priority-auto"); err != nil {
		t.Fatalf("SetAPIKey: %v", err)
	}
	var calls2 []string
	store2.SetClient(newMockGatewayClient(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		apiName, _ := body["api_name"].(string)
		calls2 = append(calls2, apiName)
		if apiName == "/shelf/sync" {
			_, _ = w.Write([]byte(`{"errcode":0,"books":[{"bookId":"s1","title":"三体","secret":0}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"errcode":0}`))
	}))
	if err := store2.UpdateConfig(func(c *AppConfig) {
		c.Content = ContentAuto
		c.QuoteRefresh = QuoteRefreshRandom
		c.SleepSeq = 5
		c.BookshelfSource = ShelfSourceMine
	}); err != nil {
		t.Fatalf("UpdateConfig: %v", err)
	}
	if _, err := store2.SyncAll(context.Background(), false); err != nil {
		t.Fatalf("SyncAll: %v", err)
	}
	if len(calls2) == 0 || calls2[0] != "/shelf/sync" {
		t.Fatalf("auto+random at bookshelf seq should sync /shelf/sync first, got %v", calls2)
	}
}

func TestDaemonSyncTwoPhasesResumeAfterTimeout(t *testing.T) {
	store := NewWeReadStore(t.TempDir())
	if err := store.SetAPIKey("wrk-daemon-phase"); err != nil {
		t.Fatalf("SetAPIKey: %v", err)
	}
	var shelfCalls atomic.Int32
	store.SetClient(newMockGatewayClient(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["api_name"] == "/shelf/sync" {
			if shelfCalls.Add(1) == 1 {
				time.Sleep(120 * time.Millisecond)
				return
			}
			_, _ = w.Write([]byte(`{"errcode":0,"books":[{"bookId":"s1","title":"三体","secret":0}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"errcode":0}`))
	}))
	now := time.Now().Unix()
	store.mu.Lock()
	for _, m := range []string{ModeMonthly, ModeAnnually, ModeWeekly, ModeOverall} {
		store.stats[m] = &ReadDataDetail{FetchedAt: now}
	}
	store.qcache = QuoteCache{UpdatedAt: now, BookSortMap: map[string]int64{}}
	store.mu.Unlock()

	syncDaemonCache(store, 30*time.Millisecond)
	if got := shelfCalls.Load(); got < 2 {
		t.Fatalf("expected second daemon phase to retry stale shelf, shelfCalls=%d", got)
	}
	if len(store.BookshelfBooks(ShelfSourceMine)) != 1 {
		t.Fatalf("second daemon phase did not populate shelf cache")
	}
}

func TestBookshelfEmptyCopyAndShortPosterRows(t *testing.T) {
	if got := bookshelfEmptyMessage(ShelfSourceMine, false); strings.Contains(got, "公开") {
		t.Fatalf("never-synced mind shelf should ask to sync, got %q", got)
	}
	if got := bookshelfEmptyMessage(ShelfSourceMine, true); !strings.Contains(got, "公开") {
		t.Fatalf("synced empty shelf should not tell user to sync again, got %q", got)
	}
	if got := bookshelfEmptyMessage(ShelfSourceRecommend, true); !strings.Contains(got, "推荐") {
		t.Fatalf("unexpected synced empty recommend copy: %q", got)
	}
	if rows := bookshelfPosterRows(48, 550, 800); rows != 4 {
		t.Fatalf("short screen poster should cap at 4 rows, got %d", rows)
	}
	if rows := bookshelfPosterRows(48, 960, 1448); rows != 3 {
		t.Fatalf("large screen poster should stay at 3 rows for 48 books, got %d", rows)
	}
}

func TestAllContentsSupportThreeDisplayModes(t *testing.T) {
	fb, err := ui.LoadSystemFonts()
	if err != nil {
		t.Skipf("system fonts unavailable: %v", err)
	}
	defer fb.Close()
	now := time.Date(2026, 12, 24, 21, 30, 0, 0, time.Local)
	sample := buildSampleStore(now)
	contents := []string{
		ContentHeatmap, ContentBar, ContentClock, ContentAuthor,
		ContentBookshelf, ContentOverview, ContentCover,
	}
	for _, content := range contents {
		seen := map[string]bool{}
		for _, mode := range []string{DisplayFullscreen, DisplayOneFullscreen, DisplayOneCard} {
			cfg := sample.Config()
			cfg.Content, cfg.DisplayMode = content, mode
			cfg.HeatmapHideKPI, cfg.HeatmapHideBar = false, false
			img := RenderWallpaper(fb, WallpaperData{
				Now:         now,
				Config:      cfg,
				PeriodStat:  sample.GetStat(ModeMonthly, 0),
				AnnualStat:  sample.GetStat(ModeAnnually, 0),
				Quote:       sample.SelectQuote(now, 0),
				TopCover:    image.NewGray(image.Rect(0, 0, 120, 160)),
				ShelfBooks:  sample.BookshelfBooks(ShelfSourceMine),
				ShelfSynced: true,
			}, 600, 800)
			if img == nil || img.Bounds().Dx() != 600 || img.Bounds().Dy() != 800 {
				t.Fatalf("%s/%s render unexpected bounds: %v", content, mode, img)
			}
			key := string(img.Pix)
			if seen[key] {
				t.Fatalf("%s/%s rendered identically to another display mode", content, mode)
			}
			seen[key] = true
		}
	}
}

func TestLockscreenToggleHighlightsActualOwner(t *testing.T) {
	// A deployed binary leaves the old daemon running with BinaryUpdated=true;
	// our app still owns the lockscreen, so 开启锁屏 must remain highlighted.
	oursUpdated := screensaver.Status{Active: true, OwnerApp: appID, OwnerName: appName, BinaryUpdated: true}
	if own, native := lockscreenToggleState(oursUpdated); !own || native {
		t.Fatalf("owned lockscreen with stale binary should highlight enable only, got own=%v native=%v", own, native)
	}
	if got := lockscreenStatusText(oursUpdated); !strings.Contains(got, "已开启") {
		t.Fatalf("owned lockscreen status should say enabled, got %q", got)
	}

	oursCurrent := screensaver.Status{Active: true, OwnerApp: appID, OwnerName: appName}
	if own, native := lockscreenToggleState(oursCurrent); !own || native {
		t.Fatalf("owned lockscreen should highlight enable only, got own=%v native=%v", own, native)
	}

	other := screensaver.Status{Active: true, OwnerApp: "onepage", OwnerName: "ONE"}
	if own, native := lockscreenToggleState(other); own || native {
		t.Fatalf("another inkapps owner should highlight neither toggle, got own=%v native=%v", own, native)
	}
	if got := lockscreenStatusText(other); !strings.Contains(got, "ONE") || !strings.Contains(got, "自动切换") {
		t.Fatalf("other owner status copy mismatch: %q", got)
	}

	nativeStatus := screensaver.Status{}
	if own, native := lockscreenToggleState(nativeStatus); own || !native {
		t.Fatalf("native screensaver should highlight 恢复原生 only, got own=%v native=%v", own, native)
	}

	external := screensaver.Status{ExternalConflict: true}
	if own, native := lockscreenToggleState(external); own || native {
		t.Fatalf("external third-party screensaver should highlight neither toggle, got own=%v native=%v", own, native)
	}
	if got := lockscreenStatusText(external); !strings.Contains(got, "第三方") || !strings.Contains(got, "请先关闭") {
		t.Fatalf("external conflict status copy mismatch: %q", got)
	}

	unknown := screensaver.Status{Active: true}
	if got := lockscreenStatusText(unknown); !strings.Contains(got, "其他应用") {
		t.Fatalf("unknown active owner should fall back to a readable label, got %q", got)
	}
}

func TestSettingsBannerShowsNoticeAndSyncState(t *testing.T) {
	status := screensaver.Status{}
	if got := settingsBannerText(status, "同步中…", ""); !strings.Contains(got, "Kindle 原生屏保") || !strings.Contains(got, "同步中") {
		t.Fatalf("settings banner should expose sync state, got %q", got)
	}
	const failure = "拉取数据失败：请求超时"
	if got := settingsBannerText(status, "今日 21:30", failure); got != failure {
		t.Fatalf("settings banner should show transient notice while menu is open, got %q", got)
	}

	store := NewWeReadStore("")
	if lbl, _ := syncStatusLabel(store, store.Config(), UIState{Syncing: true}, time.Now()); lbl != "同步中…" {
		t.Fatalf("syncStatusLabel should show syncing state, got %q", lbl)
	}
}

func TestSettingsContentButtonsUseUniformWidths(t *testing.T) {
	fb, err := ui.LoadSystemFonts()
	if err != nil {
		t.Skipf("system fonts unavailable: %v", err)
	}
	defer fb.Close()

	for _, dim := range [][2]int{{1072, 1448}, {758, 1024}, {600, 800}} {
		store := NewWeReadStore("")
		layout := RenderDashboard(fb, dim[0], dim[1], store, screensaver.Status{}, UIState{
			ShowMenu: true, Now: time.Now(),
		})
		var rects []image.Rectangle
		for _, hit := range layout.Hits {
			if strings.HasPrefix(hit.Action, "content:") {
				rects = append(rects, hit.Rect)
			}
		}
		if len(rects) != 9 {
			t.Fatalf("%dx%d expected 9 content buttons, got %d", dim[0], dim[1], len(rects))
		}
		width := rects[0].Dx()
		rowY := map[int]bool{}
		for _, r := range rects {
			if r.Dx() != width {
				t.Fatalf("%dx%d content button width %d differs from %d (%v)", dim[0], dim[1], r.Dx(), width, rects)
			}
			rowY[r.Min.Y] = true
		}
		if len(rowY) != 3 {
			t.Fatalf("%dx%d expected content buttons in 3 even rows, got rows %v", dim[0], dim[1], rowY)
		}
	}
}

func TestClockUsesSelectedPeriodWithLabeledOverallFallback(t *testing.T) {
	now := time.Date(2026, 12, 24, 21, 30, 0, 0, time.Local)
	pref := func(idx int) []int64 {
		out := make([]int64, 24)
		out[idx] = 3600
		return out
	}
	monthly := &ReadDataDetail{PreferTime: pref(10), PreferTimeWord: "偏好上午阅读"}
	overall := &ReadDataDetail{PreferTime: pref(16), PreferTimeWord: "偏好夜间阅读"}
	zeroMonthly := &ReadDataDetail{PreferTime: make([]int64, 24)}

	data := WallpaperData{
		Now:         now,
		Config:      AppConfig{Content: ContentClock, DisplayMode: DisplayFullscreen, LockMode: ModeMonthly},
		PeriodStat:  monthly,
		OverallStat: overall,
	}
	if stat, mode, fallback := clockPeriodData(data); stat != monthly || mode != ModeMonthly || fallback {
		t.Fatalf("selected period with preferTime should win, got mode=%q fallback=%v", mode, fallback)
	}

	data.PeriodStat = zeroMonthly
	stat, mode, fallback := clockPeriodData(data)
	if stat != overall || mode != ModeOverall || !fallback {
		t.Fatalf("missing monthly preferTime should fall back to overall, got mode=%q fallback=%v", mode, fallback)
	}
	if got := clockScopeLabel(ModeMonthly, mode, fallback); !strings.Contains(got, "本月暂无") || !strings.Contains(got, "总计") {
		t.Fatalf("fallback label should disclose monthly unavailable + overall, got %q", got)
	}

	data.Config.LockMode = ModeOverall
	data.PeriodStat = nil
	if stat, mode, fallback := clockPeriodData(data); stat != overall || mode != ModeOverall || fallback {
		t.Fatalf("overall mode should use overall cache without fallback, got mode=%q fallback=%v", mode, fallback)
	}

	store := NewWeReadStore("")
	store.PutStat(ModeOverall, 0, overall)
	if got := wallpaperDataFor(store, now, 0).OverallStat; got != overall {
		t.Fatalf("wallpaperDataFor did not expose overall stat for clock fallback")
	}
}

func TestSyncAllPrioritizesOverallForClock(t *testing.T) {
	store := NewWeReadStore(t.TempDir())
	if err := store.SetAPIKey("wrk-clock-priority"); err != nil {
		t.Fatalf("SetAPIKey: %v", err)
	}
	var readModes []string
	store.SetClient(newMockGatewayClient(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		apiName, _ := body["api_name"].(string)
		if apiName == "/readdata/detail" {
			mode, _ := body["mode"].(string)
			readModes = append(readModes, mode)
			_, _ = w.Write([]byte(`{"errcode":0,"totalReadTime":3600,"readDays":2}`))
			return
		}
		_, _ = w.Write([]byte(`{"errcode":0}`))
	}))
	if err := store.UpdateConfig(func(c *AppConfig) {
		c.Content = ContentClock
		c.DisplayMode = DisplayFullscreen
		c.LockMode = ModeMonthly
	}); err != nil {
		t.Fatalf("UpdateConfig: %v", err)
	}
	if _, err := store.SyncAll(context.Background(), true); err != nil {
		t.Fatalf("SyncAll: %v", err)
	}
	if len(readModes) < 2 || readModes[0] != ModeMonthly || readModes[1] != ModeOverall {
		t.Fatalf("clock sync should fetch selected period then overall fallback, got %v", readModes)
	}
}

func TestSettingsOverlayFiltersByContentAndMode(t *testing.T) {
	fb, err := ui.LoadSystemFonts()
	if err != nil {
		t.Skipf("system fonts unavailable: %v", err)
	}
	defer fb.Close()

	actionsFor := func(content, mode string, w, h int) map[string]bool {
		store := NewWeReadStore("")
		_ = store.UpdateConfig(func(c *AppConfig) {
			c.Content = content
			c.DisplayMode = mode
		})
		layout := RenderDashboard(fb, w, h, store, screensaver.Status{}, UIState{
			Tab: TabOverview, Mode: ModeMonthly, ShowMenu: true, Now: time.Now(),
		})
		acts := make(map[string]bool, len(layout.Hits))
		for _, hit := range layout.Hits {
			acts[hit.Action] = true
			if hit.Rect.Min.X < 0 || hit.Rect.Min.Y < 0 || hit.Rect.Max.X > w || hit.Rect.Max.Y > h {
				t.Fatalf("content=%s mode=%s hit %q (%v) overflows %dx%d", content, mode, hit.Action, hit.Rect, w, h)
			}
		}
		return acts
	}

	shelfActs := actionsFor(ContentBookshelf, DisplayFullscreen, 1072, 1448)
	if !shelfActs["content:"+ContentBookshelf] || !shelfActs["display:"+DisplayFullscreen] ||
		!shelfActs["shelfsrc:"+ShelfSourceMine] || !shelfActs["lockmode:"+ModeMonthly] ||
		!shelfActs["contrast:"+ContrastHigh] ||
		shelfActs["qref:"+QuoteRefreshDaily] || shelfActs["heatkpi:toggle"] {
		t.Fatalf("bookshelf fullscreen settings mismatch: %v", shelfActs)
	}

	posterActs := actionsFor(ContentOverview, DisplayFullscreen, 1072, 1448)
	if !posterActs["content:"+ContentOverview] || !posterActs["display:"+DisplayFullscreen] ||
		!posterActs["lockmode:"+ModeMonthly] || posterActs["shelfsrc:"+ShelfSourceMine] ||
		posterActs["contrast:"+ContrastHigh] ||
		posterActs["qref:"+QuoteRefreshDaily] || posterActs["qsrc:"+QuoteSourceAll] {
		t.Fatalf("overview fullscreen settings leaked irrelevant controls: %v", posterActs)
	}

	hmActs := actionsFor(ContentHeatmap, DisplayOneCard, 1072, 1448)
	if !hmActs["heatkpi:toggle"] || !hmActs["heatbar:toggle"] || !hmActs["lockmode:"+ModeMonthly] ||
		!hmActs["contrast:"+ContrastHigh] ||
		!hmActs["qref:"+QuoteRefreshDaily] || !hmActs["qsrc:"+QuoteSourceAll] || hmActs["shelfsrc:"+ShelfSourceMine] {
		t.Fatalf("ONE card heatmap settings mismatch: %v", hmActs)
	}

	// Fullscreen heatmap is annual-only and hides period and contrast controls; fullscreen
	// clock follows the selected period (so period stays visible) while hiding contrast.
	hmFullActs := actionsFor(ContentHeatmap, DisplayFullscreen, 1072, 1448)
	if !hmFullActs["heatkpi:toggle"] || !hmFullActs["heatbar:toggle"] || hmFullActs["lockmode:"+ModeMonthly] ||
		hmFullActs["contrast:"+ContrastHigh] || hmFullActs["qref:"+QuoteRefreshDaily] {
		t.Fatalf("fullscreen heatmap settings mismatch: %v", hmFullActs)
	}
	clockFullActs := actionsFor(ContentClock, DisplayFullscreen, 1072, 1448)
	if !clockFullActs["lockmode:"+ModeMonthly] || !clockFullActs["lockmode:"+ModeOverall] ||
		!clockFullActs["lockmode:"+ModeWeekly] || !clockFullActs["lockmode:"+ModeAnnually] ||
		clockFullActs["contrast:"+ContrastHigh] || clockFullActs["qref:"+QuoteRefreshDaily] {
		t.Fatalf("fullscreen clock settings mismatch: %v", clockFullActs)
	}

	oneShelfActs := actionsFor(ContentBookshelf, DisplayOneFullscreen, 1072, 1448)
	if !oneShelfActs["shelfsrc:"+ShelfSourceMine] || !oneShelfActs["lockmode:"+ModeMonthly] ||
		!oneShelfActs["qref:"+QuoteRefreshDaily] || oneShelfActs["heatkpi:toggle"] {
		t.Fatalf("ONE fullscreen bookshelf settings mismatch: %v", oneShelfActs)
	}

	// Reading cover ONE puts book info in the quote slot, so quote controls are hidden;
	// fullscreen cover still renders a quote and keeps those controls.
	coverOneActs := actionsFor(ContentCover, DisplayOneCard, 1072, 1448)
	if !coverOneActs["lockmode:"+ModeMonthly] || coverOneActs["qref:"+QuoteRefreshDaily] ||
		coverOneActs["qsrc:"+QuoteSourceAll] || coverOneActs["favscope:all"] || coverOneActs["heatkpi:toggle"] {
		t.Fatalf("ONE reading cover settings mismatch: %v", coverOneActs)
	}
	coverFullActs := actionsFor(ContentCover, DisplayFullscreen, 1072, 1448)
	if !coverFullActs["qref:"+QuoteRefreshDaily] || !coverFullActs["qsrc:"+QuoteSourceAll] || !coverFullActs["favscope:all"] {
		t.Fatalf("fullscreen reading cover settings mismatch: %v", coverFullActs)
	}

	// Ensure every content/mode combination fits smaller Kindle screens too.
	for _, content := range []string{ContentAuto, ContentHeatmap, ContentBookCloud, ContentBookshelf, ContentOverview, ContentCover} {
		for _, mode := range []string{DisplayFullscreen, DisplayOneFullscreen, DisplayOneCard} {
			for _, dim := range [][2]int{{758, 1024}, {600, 800}} {
				actionsFor(content, mode, dim[0], dim[1])
			}
		}
	}
}

func TestQROverlayResponsiveBounds(t *testing.T) {
	fb, err := ui.LoadSystemFonts()
	if err != nil {
		t.Skipf("system fonts unavailable: %v", err)
	}
	defer fb.Close()

	store := NewWeReadStore("")
	for _, dim := range [][2]int{{1072, 1448}, {758, 1024}, {600, 800}} {
		layout := RenderDashboard(fb, dim[0], dim[1], store, screensaver.Status{}, UIState{
			ShowQR: true, QRURL: "http://192.168.1.50:8901", Now: time.Now(),
		})
		acts := map[string]bool{}
		for _, hit := range layout.Hits {
			acts[hit.Action] = true
			if hit.Rect.Min.X < 0 || hit.Rect.Min.Y < 0 || hit.Rect.Max.X > dim[0] || hit.Rect.Max.Y > dim[1] {
				t.Fatalf("QR hit %q (%v) overflows %dx%d", hit.Action, hit.Rect, dim[0], dim[1])
			}
		}
		if !acts["close_qr"] || acts["exit"] || acts["open_menu"] {
			t.Fatalf("QR overlay should only expose close_qr on %dx%d, got %v", dim[0], dim[1], acts)
		}
	}
}

func TestCoverFallbackAndAudiobookCoverCache(t *testing.T) {
	annual := &ReadDataDetail{ReadLongest: []ReadLongestItem{{
		Book:     &BookBrief{BookID: "b-annual", Title: "年度之书", Author: "作者"},
		ReadTime: 3600,
	}}}
	monthlyEmpty := &ReadDataDetail{TotalReadTime: 120}
	title, author, readTime, mode, ok := coverTopBook(WallpaperData{
		Config:     AppConfig{LockMode: ModeMonthly},
		PeriodStat: monthlyEmpty,
		AnnualStat: annual,
	})
	if !ok || title != "年度之书" || author != "作者" || readTime != 3600 || mode != ModeAnnually {
		t.Fatalf("cover fallback mismatch: title=%q author=%q read=%d mode=%q ok=%v", title, author, readTime, mode, ok)
	}

	monthlyBook := &ReadDataDetail{ReadLongest: []ReadLongestItem{{
		Book:     &BookBrief{BookID: "b-month", Title: "本月之书", Author: "本月作者"},
		ReadTime: 1800,
	}}}
	title, _, _, mode, ok = coverTopBook(WallpaperData{
		Config:     AppConfig{LockMode: ModeMonthly},
		PeriodStat: monthlyBook,
		AnnualStat: annual,
	})
	if !ok || title != "本月之书" || mode != ModeMonthly {
		t.Fatalf("selected period should win over annual fallback: title=%q mode=%q ok=%v", title, mode, ok)
	}

	// Audiobook entries have no bookId; cover cache must still work via albumId.
	var encoded ReadDataDetail
	if err := json.Unmarshal([]byte(`{"readLongest":[{"albumInfo":{"albumId":"alb1","name":"三体广播剧","authorName":"演播组","cover":"https://mock.weread.com/cover/album.png"},"readTime":5400}]}`), &encoded); err != nil {
		t.Fatalf("unmarshal album readLongest: %v", err)
	}
	if len(encoded.ReadLongest) != 1 {
		t.Fatalf("expected one album item, got %+v", encoded.ReadLongest)
	}
	item := encoded.ReadLongest[0]
	if item.DisplayTitle() != "三体广播剧" || item.DisplayAuthor() != "演播组" || item.CoverKey() != "album_alb1" {
		t.Fatalf("unexpected audiobook metadata: title=%q author=%q key=%q", item.DisplayTitle(), item.DisplayAuthor(), item.CoverKey())
	}

	var buf bytes.Buffer
	pngImg := image.NewGray(image.Rect(0, 0, 4, 4))
	if err := png.Encode(&buf, pngImg); err != nil {
		t.Fatalf("png encode: %v", err)
	}
	dir := t.TempDir()
	store := NewWeReadStore(dir)
	if err := store.SetAPIKey("wrk-cover-key"); err != nil {
		t.Fatalf("SetAPIKey: %v", err)
	}
	store.SetClient(newMockGatewayClient(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(buf.Bytes())
	}))
	store.mu.RLock()
	gen := store.clearGen
	store.mu.RUnlock()
	store.ensureCoverCached(context.Background(), store.client, gen, "wrk-cover-key", item)
	if got := store.LoadBookCover(item.CoverKey()); got == nil {
		t.Fatalf("audiobook cover was not cached under %q", item.CoverKey())
	}
}

func TestQuoteCachePrioritizesPinnedAndFavorites(t *testing.T) {
	in := []QuoteEntry{
		{ID: "q-old-pin", Text: "旧置顶", CreateTime: 100},
		{ID: "q-old-fav", Text: "旧收藏", CreateTime: 200},
		{ID: "q-new-1", Text: "最新1", CreateTime: 500},
		{ID: "q-new-2", Text: "最新2", CreateTime: 400},
		{ID: "q-new-3", Text: "最新3", CreateTime: 300},
	}
	out := deduplicateAndLimitQuotes(in, 3, "q-old-pin", []string{"q-old-fav"})
	if len(out) != 3 {
		t.Fatalf("expected 3 quotes after limit, got %d: %+v", len(out), out)
	}
	got := map[string]bool{}
	for _, q := range out {
		got[q.ID] = true
	}
	for _, want := range []string{"q-old-pin", "q-old-fav", "q-new-1"} {
		if !got[want] {
			t.Fatalf("expected %q to survive quote limit, got %+v", want, out)
		}
	}
}

func TestSyncQuotesPreservesBooksOutsideTopNotebooks(t *testing.T) {
	dir := t.TempDir()
	store := NewWeReadStore(dir)
	if err := store.SetAPIKey("wrk-quote-key"); err != nil {
		t.Fatalf("SetAPIKey: %v", err)
	}
	if err := store.UpdateConfig(func(c *AppConfig) {
		c.PinnedQuoteID = "bm:oldpin"
		c.FavoriteQuoteIDs = []string{"rv:oldfav"}
	}); err != nil {
		t.Fatalf("UpdateConfig: %v", err)
	}
	store.mu.Lock()
	store.qcache = QuoteCache{
		Quotes: []QuoteEntry{
			{ID: "bm:oldpin", BookID: "old-book", BookTitle: "旧书", Text: "置顶金句", Kind: "highlight", CreateTime: 100},
			{ID: "rv:oldfav", BookID: "old-book", BookTitle: "旧书", Text: "收藏想法", Thought: "收藏想法", Kind: "thought", CreateTime: 200},
		},
		BookSortMap: map[string]int64{"old-book": 5},
		UpdatedAt:   100,
	}
	gen := store.clearGen
	store.mu.Unlock()

	client := newMockGatewayClient(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["api_name"] != "/user/notebooks" {
			t.Fatalf("unexpected api call in quote sync: %v", body["api_name"])
		}
		_, _ = w.Write([]byte(`{"errcode":0,"totalBookCount":1,"totalNoteCount":0,"hasMore":0,"books":[{"bookId":"new-book","book":{"bookId":"new-book","title":"新书"},"reviewCount":0,"noteCount":0,"bookmarkCount":0,"sort":10}]}`))
	})
	if err := store.syncQuotesIncremental(context.Background(), client, "wrk-quote-key", gen); err != nil {
		t.Fatalf("syncQuotesIncremental: %v", err)
	}
	visible := store.VisibleQuotes()
	got := map[string]bool{}
	for _, q := range visible {
		got[q.ID] = true
	}
	if !got["bm:oldpin"] || !got["rv:oldfav"] {
		t.Fatalf("quotes from book outside top notebooks were dropped: %+v", visible)
	}
	if q := store.SelectQuote(time.Unix(1700000000, 0), 0); q == nil || q.ID != "bm:oldpin" {
		t.Fatalf("pinned quote no longer selected after sync: %+v", q)
	}
}

func TestDashboardHeatmapPeriodFollowsHistoricalAnnualSelection(t *testing.T) {
	now := time.Date(2026, 12, 24, 21, 30, 0, 0, time.Local)
	base := time.Date(2025, 1, 1, 0, 0, 0, 0, time.Local).Unix()
	year, gotBase := dashboardHeatmapPeriod(UIState{Mode: ModeAnnually, BaseTime: base, Now: now})
	if year != 2025 || gotBase != base {
		t.Fatalf("expected historical annual heatmap period 2025/%d, got %d/%d", base, year, gotBase)
	}
	year, gotBase = dashboardHeatmapPeriod(UIState{Mode: ModeMonthly, BaseTime: base, Now: now})
	if year != 2026 || gotBase != 0 {
		t.Fatalf("non-annual mode should keep current-year heatmap, got %d/%d", year, gotBase)
	}
}

func TestSyncNeedsFullRedrawPolicy(t *testing.T) {
	if syncNeedsFullRedraw(true, true, false, false) {
		t.Fatalf("startup background sync should update cached frame partially")
	}
	if !syncNeedsFullRedraw(true, false, false, false) {
		t.Fatalf("explicit full sync should keep its full refresh")
	}
	if syncNeedsFullRedraw(true, false, true, false) || syncNeedsFullRedraw(true, false, false, true) {
		t.Fatalf("sync completed under an overlay should stay partial")
	}
	if syncNeedsFullRedraw(false, false, false, false) {
		t.Fatalf("period prefetch should stay partial")
	}
}

func TestSettingsSheetAndButtonsAreTallOnKPW4(t *testing.T) {
	fb, err := ui.LoadSystemFonts()
	if err != nil {
		t.Skipf("system fonts unavailable: %v", err)
	}
	defer fb.Close()

	contents := []string{
		ContentAuto, ContentHeatmap, ContentBar, ContentClock,
		ContentAuthor, ContentBookCloud, ContentBookshelf, ContentOverview, ContentCover,
	}
	modes := []string{DisplayFullscreen, DisplayOneFullscreen, DisplayOneCard}
	for _, content := range contents {
		for _, mode := range modes {
			store := NewWeReadStore("")
			_ = store.UpdateConfig(func(c *AppConfig) {
				c.Content = content
				c.DisplayMode = mode
			})
			const w, h = 1072, 1448
			layout := RenderDashboard(fb, w, h, store, screensaver.Status{}, UIState{
				ShowMenu: true, Now: time.Now(),
			})
			minY, maxY := h, 0
			for _, hit := range layout.Hits {
				if hit.Rect.Min.Y < minY {
					minY = hit.Rect.Min.Y
				}
				if hit.Rect.Max.Y > maxY {
					maxY = hit.Rect.Max.Y
				}
				if hit.Action == "close_menu" {
					continue
				}
				if hit.Rect.Dy() < 60 {
					t.Fatalf("%s/%s button %q height %d is too short on KPW4", content, mode, hit.Action, hit.Rect.Dy())
				}
			}
			if span := maxY - minY; span < h*3/4 {
				t.Fatalf("%s/%s settings sheet span %d too small on %dx%d", content, mode, span, w, h)
			}
		}
	}
}

func TestAuthorWordCloudKeepsLongNamesAtFullscreenScale(t *testing.T) {
	fb, err := ui.LoadSystemFonts()
	if err != nil {
		t.Skipf("system fonts unavailable: %v", err)
	}
	defer fb.Close()

	authors := []AuthorWeight{
		{Name: "陀思妥耶夫斯基", Weight: 90},
		{Name: "加西亚·马尔克斯", Weight: 80},
		{Name: "马伯庸", Weight: 70},
		{Name: "余华", Weight: 60},
	}
	// Draw at fullscreen scale (1.35) in a KPW4-sized hero and make sure the
	// longest names still render instead of being dropped as too wide.
	c := ui.NewCanvas(1072, 1448, 0xFF)
	drawAuthorWordCloud(c, fb, image.Rect(0, 0, 1072, 1300), authors, "", 1.35)

	ink := 0
	for _, v := range c.Img.Pix {
		if v < 0xF0 {
			ink++
		}
	}
	if ink == 0 {
		t.Fatal("word cloud rendered nothing at fullscreen scale")
	}
	// The widest author name must not be dropped: it alone contributes a few
	// thousand dark pixels even at the smallest allowed size.
	if ink < 3000 {
		t.Fatalf("long author names appear to have been dropped: only %d ink pixels", ink)
	}
}

func TestFitAuthorNameSizeContract(t *testing.T) {
	fb, err := ui.LoadSystemFonts()
	if err != nil {
		t.Skipf("system fonts unavailable: %v", err)
	}
	defer fb.Close()

	const maxWidth = 1040
	// Longest names we expect from WeRead, plus synthetic extremes to exercise
	// the shrink path across many starting sizes.
	names := []string{
		"陀思妥耶夫斯基", "加西亚·马尔克斯", "赫尔曼·黑塞", "阿尔贝·加缪",
		"雷蒙德·卡佛", "保罗·海恩", "渡边淳一", "村上春树",
	}
	for _, name := range names {
		for px := 150; px >= 20; px-- {
			got := fitAuthorNameSize(fb, name, px, 18, maxWidth)
			if got > px {
				t.Fatalf("%s: fit size %d exceeds input %d", name, got, px)
			}
			if got < 18 {
				t.Fatalf("%s: fit size %d below min 18", name, got)
			}
			// Either it fits, or it is pinned at minPx (cannot shrink further).
			if w := ui.MeasureString(mustFace(fb, ui.FontSerif, got), name); w > maxWidth && got > 18 {
				t.Fatalf("%s: size %d still too wide (%d > %d)", name, got, w, maxWidth)
			}
		}
	}

	// Names that already fit must be returned unchanged.
	if got := fitAuthorNameSize(fb, "余华", 100, 18, maxWidth); got != 100 {
		t.Fatalf("short name should keep its size, got %d", got)
	}
	// Degenerate inputs must not shrink or divide by zero.
	if got := fitAuthorNameSize(fb, "余华", 40, 18, 0); got != 40 {
		t.Fatalf("zero maxWidth should keep size, got %d", got)
	}
	if got := fitAuthorNameSize(fb, "", 40, 18, maxWidth); got != 40 {
		t.Fatalf("empty name should keep size, got %d", got)
	}
	if got := fitAuthorNameSize(fb, "余华", 10, 18, maxWidth); got != 10 {
		t.Fatalf("px at or below min should keep size, got %d", got)
	}

	// Pin the exact algorithm, not just the outcome: round the proportional
	// estimate, then re-measure and step down while it is still too wide.
	// A floored estimate fails "largest fitting size"; an unverified rounded
	// estimate fails "fits". Both regressions have occurred before.
	for _, name := range names {
		measure := func(px int) int {
			return ui.MeasureString(mustFace(fb, ui.FontSerif, px), name)
		}
		for px := 150; px >= 20; px-- {
			w := measure(px)
			if w <= maxWidth {
				continue
			}
			got := fitAuthorNameSize(fb, name, px, 18, maxWidth)
			// Must fit (or be pinned at the floor).
			if got > 18 && measure(got) > maxWidth {
				t.Fatalf("%s @%d: size %d still too wide (%d > %d)", name, px, got, measure(got), maxWidth)
			}
			// Must be the largest fitting size: one step up has to be too wide.
			if got < px && got+1 <= px && measure(got+1) <= maxWidth {
				t.Fatalf("%s @%d: size %d is not maximal, %d also fits (%d <= %d)", name, px, got, got+1, measure(got+1), maxWidth)
			}
		}
	}
}

func TestRecommendFetchesMultiplePagesToFillBookshelf(t *testing.T) {
	store := NewWeReadStore(t.TempDir())
	if err := store.SetAPIKey("wrk-rec-pages"); err != nil {
		t.Fatalf("SetAPIKey: %v", err)
	}
	var pages int
	store.SetClient(newMockGatewayClient(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["api_name"] != "/book/recommend" {
			_, _ = w.Write([]byte(`{"errcode":0}`))
			return
		}
		pages++
		start := 0
		if v, ok := body["maxIdx"].(float64); ok {
			start = int(v)
		}
		// Simulate gateway returning 12 books per page.
		var items []map[string]any
		for i := 1; i <= 12; i++ {
			idx := start + i
			// Real /book/recommend responses carry no searchIdx; paging must work without it.
			items = append(items, map[string]any{
				"bookId": "r-" + jsonNumber(int64(idx)),
				"title":  "推荐书" + jsonNumber(int64(idx)),
				"author": "作者",
			})
		}
		raw, _ := json.Marshal(map[string]any{"errcode": 0, "books": items})
		_, _ = w.Write(raw)
	}))

	store.mu.RLock()
	gen := store.clearGen
	store.mu.RUnlock()
	if _, err := store.syncBookshelf(context.Background(), store.client, "wrk-rec-pages", gen, false, true); err != nil {
		t.Fatalf("syncBookshelf: %v", err)
	}
	recs := store.BookshelfBooks(ShelfSourceRecommend)
	if len(recs) < 60 {
		t.Fatalf("expected >=60 recommended books across multiple pages, got %d (pages=%d)", len(recs), pages)
	}
	if pages > 6 {
		t.Fatalf("expected recommend pagination capped at 6 pages, got %d", pages)
	}
}

// The real gateway honors count up to at least 100, so the whole target should
// arrive in a single request rather than needing a second page.
func TestRecommendHonorsLargeCountInOneRequest(t *testing.T) {
	store := NewWeReadStore(t.TempDir())
	if err := store.SetAPIKey("wrk-rec-count"); err != nil {
		t.Fatalf("SetAPIKey: %v", err)
	}
	var requests, askedCount int
	store.SetClient(newMockGatewayClient(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["api_name"] != "/book/recommend" {
			_, _ = w.Write([]byte(`{"errcode":0}`))
			return
		}
		requests++
		count := 24
		if v, ok := body["count"].(float64); ok {
			count = int(v)
		}
		askedCount = count
		start := 0
		if v, ok := body["maxIdx"].(float64); ok {
			start = int(v)
		}
		var items []map[string]any
		for i := 1; i <= count; i++ {
			idx := start + i
			items = append(items, map[string]any{
				"bookId": "c-" + jsonNumber(int64(idx)),
				"title":  "推荐书" + jsonNumber(int64(idx)),
				"author": "作者",
			})
		}
		raw, _ := json.Marshal(map[string]any{"errcode": 0, "books": items})
		_, _ = w.Write(raw)
	}))

	store.mu.RLock()
	gen := store.clearGen
	store.mu.RUnlock()
	if _, err := store.syncBookshelf(context.Background(), store.client, "wrk-rec-count", gen, false, true); err != nil {
		t.Fatalf("syncBookshelf: %v", err)
	}
	recs := store.BookshelfBooks(ShelfSourceRecommend)
	if len(recs) < 60 {
		t.Fatalf("expected >=60 recommended books from one large-count request, got %d", len(recs))
	}
	if requests != 1 {
		t.Fatalf("expected a single recommend request, got %d", requests)
	}
	if askedCount < 60 {
		t.Fatalf("expected count >= 60, asked %d", askedCount)
	}
}

func TestUTCTimezoneConsistency(t *testing.T) {
	// WeRead API timestamps are CST (UTC+8) midnights.
	// 2026-12-24 00:00:00 CST == 2026-12-23 16:00:00 UTC.
	cstDec22 := time.Date(2026, 12, 22, 0, 0, 0, 0, beijingLoc).Unix()
	cstDec23 := time.Date(2026, 12, 23, 0, 0, 0, 0, beijingLoc).Unix()
	cstDec24 := time.Date(2026, 12, 24, 0, 0, 0, 0, beijingLoc).Unix()

	// BuildBarPoints with nil loc must decode CST midnight to 24日 (not 23日 under UTC).
	pts := BuildBarPoints(&ReadDataDetail{
		ReadTimes: map[string]int64{jsonNumber(cstDec24): 1800},
	}, ModeMonthly, nil)
	if len(pts) != 1 || pts[0].Label != "24日" {
		t.Fatalf("expected 24日 in CST, got %+v", pts)
	}

	// ComputeStreaks with a UTC "now" corresponding to 2026-12-24 01:00 CST (= Dec 23 17:00 UTC)
	// must recognize the CST Dec 22-24 streak as 3 days.
	utcNow := time.Date(2026, 12, 23, 17, 0, 0, 0, time.UTC)
	daily := map[string]int64{
		jsonNumber(cstDec22): 600,
		jsonNumber(cstDec23): 600,
		jsonNumber(cstDec24): 600,
	}
	cur, longest := ComputeStreaks(daily, utcNow)
	if cur != 3 || longest != 3 {
		t.Fatalf("UTC now should still compute 3-day CST streak, got cur=%d longest=%d", cur, longest)
	}

	// shiftPeriodBase with UTC now (= 2026-12-24 01:00 CST) must return CST month-start Unix timestamps.
	prevMonth := shiftPeriodBase(ModeMonthly, 0, -1, utcNow)
	wantNov1CST := time.Date(2026, 11, 1, 0, 0, 0, 0, beijingLoc).Unix()
	if prevMonth != wantNov1CST {
		t.Fatalf("shiftPeriodBase(monthly,-1) = %d, want Nov 1 CST %d", prevMonth, wantNov1CST)
	}

	// syncStatusLabel and web renderPage must display CST clock time even with UTC now.
	store := NewWeReadStore("")
	syncAt := time.Date(2026, 12, 24, 0, 30, 0, 0, beijingLoc).Unix() // Dec 23 16:30 UTC
	_ = store.UpdateConfig(func(c *AppConfig) { c.LastSyncAt = syncAt })
	lbl, _ := syncStatusLabel(store, store.Config(), UIState{}, utcNow)
	if lbl != "今日 00:30" {
		t.Fatalf("syncStatusLabel under UTC = %q, want 今日 00:30", lbl)
	}
	ws, err := newConfigWebServer(store, nil)
	if err != nil {
		t.Fatalf("newConfigWebServer: %v", err)
	}
	ws.host = "192.168.1.50:8901"
	rec := httptest.NewRecorder()
	ws.renderPage(rec, "")
	if !strings.Contains(rec.Body.String(), "2026-12-24 00:30") {
		t.Fatalf("renderPage should format LastSyncAt in CST, got: %s", rec.Body.String())
	}

	// Daily quote & auto rotation keys must agree between UTC instant and CST instant.
	store.mu.Lock()
	store.cfg.QuoteRefresh = QuoteRefreshDaily
	store.qcache.Quotes = []QuoteEntry{
		{ID: "q1", Text: "第一条测试金句用于验证时区一致性"},
		{ID: "q2", Text: "第二条测试金句用于验证时区一致性"},
		{ID: "q3", Text: "第三条测试金句用于验证时区一致性"},
		{ID: "q4", Text: "第四条测试金句用于验证时区一致性"},
	}
	store.mu.Unlock()
	cstNow := utcNow.In(beijingLoc)
	if q1, q2 := store.SelectQuote(utcNow, 0), store.SelectQuote(cstNow, 0); q1 == nil || q2 == nil || q1.ID != q2.ID {
		t.Fatalf("SelectQuote differed between UTC and CST instant: %+v vs %+v", q1, q2)
	}
	if c1, c2 := ResolveActiveContent(ContentAuto, QuoteRefreshDaily, utcNow, 0), ResolveActiveContent(ContentAuto, QuoteRefreshDaily, cstNow, 0); c1 != c2 {
		t.Fatalf("ResolveActiveContent differed between UTC and CST instant: %q vs %q", c1, c2)
	}
}

func TestConfigWebServerPairAuthAndSecurityHeaders(t *testing.T) {
	store := NewWeReadStore(t.TempDir())
	ws, err := newConfigWebServer(store, nil)
	if err != nil {
		t.Fatalf("newConfigWebServer: %v", err)
	}
	ws.host = "192.168.1.50:8901"
	ws.pairToken = "0123456789abcdef"
	ws.lastActivity.Store(time.Now().Add(-5 * time.Minute).UnixNano())
	beforeTouch := ws.lastActivity.Load()
	h := ws.handler()
	base := "http://" + ws.host

	// Missing pair token -> 403 and must NOT touch lastActivity.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, base+"/", nil))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 without pair token, got %d", rec.Code)
	}
	if ws.lastActivity.Load() != beforeTouch {
		t.Fatalf("unauthenticated request must not touch lastActivity")
	}
	if rec.Header().Get("X-Frame-Options") != "DENY" ||
		rec.Header().Get("Content-Security-Policy") != "frame-ancestors 'none'" ||
		rec.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Fatalf("missing security headers on response: %+v", rec.Header())
	}

	// Cross-site Sec-Fetch-Site must be rejected even with valid token.
	reqCross := httptest.NewRequest(http.MethodGet, base+"/?k="+ws.pairToken, nil)
	reqCross.Header.Set("Sec-Fetch-Site", "cross-site")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, reqCross)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for Sec-Fetch-Site: cross-site, got %d", rec.Code)
	}
	if ws.lastActivity.Load() != beforeTouch {
		t.Fatalf("cross-site request must not touch lastActivity")
	}

	// Valid ?k= redirects to / to strip secret from URL, sets HttpOnly cookie, and touches lastActivity.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, base+"/?k="+ws.pairToken, nil))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/" {
		t.Fatalf("expected 303 redirect to /, got %d location=%q", rec.Code, rec.Header().Get("Location"))
	}
	if ws.lastActivity.Load() == beforeTouch {
		t.Fatalf("authenticated request should touch lastActivity")
	}
	var pairCookie *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == lanhttp.PairCookieName {
			pairCookie = c
		}
	}
	if pairCookie == nil || pairCookie.Value != ws.pairToken || !pairCookie.HttpOnly {
		t.Fatalf("expected HttpOnly pair cookie, got %+v", pairCookie)
	}

	// Subsequent GET / with cookie succeeds and includes hardened template markup.
	req := httptest.NewRequest(http.MethodGet, base+"/", nil)
	req.AddCookie(pairCookie)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / with pair cookie status=%d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `rel="noopener noreferrer"`) {
		t.Fatalf("external link should have rel=noopener noreferrer")
	}
	if strings.Contains(body, "权限 0600") || !strings.Contains(body, "FAT32") {
		t.Fatalf("privacy note should clarify FAT32 USB storage instead of promising 0600")
	}
}

func TestShelfPrivateAlbumAndBookFailClosed(t *testing.T) {
	cases := []struct {
		name string
		a    ShelfAlbum
		priv bool
		pin  bool
	}{
		{"top-level secret with non-nil extra", ShelfAlbum{Secret: 1, AlbumInfoExtra: &ShelfAlbumExtra{Secret: 0}}, true, false},
		{"extra secret non-one", ShelfAlbum{AlbumInfoExtra: &ShelfAlbumExtra{Secret: 2}}, true, false},
		{"top-level pinned with non-nil extra", ShelfAlbum{IsTop: 1, AlbumInfoExtra: &ShelfAlbumExtra{IsTop: 0}}, false, true},
		{"public unpinned", ShelfAlbum{AlbumInfoExtra: &ShelfAlbumExtra{}}, false, false},
	}
	for _, tc := range cases {
		if got := tc.a.IsPrivate(); got != tc.priv {
			t.Fatalf("%s: IsPrivate()=%v, want %v", tc.name, got, tc.priv)
		}
		if got := tc.a.IsPinned(); got != tc.pin {
			t.Fatalf("%s: IsPinned()=%v, want %v", tc.name, got, tc.pin)
		}
	}

	store := NewWeReadStore(t.TempDir())
	_ = store.SetAPIKey("wrk-priv")
	store.SetClient(newMockGatewayClient(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"errcode":0,"books":[` +
			`{"bookId":"b1","title":"公开书","secret":0},` +
			`{"bookId":"b2","title":"私密书2","secret":2}],` +
			`"albums":[{"albumId":"a1","name":"顶层私密专辑","secret":1,"albumInfoExtra":{"secret":0}}]}`))
	}))
	store.mu.RLock()
	gen := store.clearGen
	store.mu.RUnlock()
	if ok, err := store.syncBookshelf(context.Background(), store.client, "wrk-priv", gen, true, false); !ok || err != nil {
		t.Fatalf("syncBookshelf: ok=%v err=%v", ok, err)
	}
	books := store.BookshelfBooks(ShelfSourceMine)
	if len(books) != 1 || books[0].Title != "公开书" {
		t.Fatalf("non-zero secret book/album leaked: %+v", books)
	}
}

func TestSyncAllCoverCacheOnFreshAndAnnualFallbackAndSyncPeriod(t *testing.T) {
	var pngBuf bytes.Buffer
	_ = png.Encode(&pngBuf, image.NewGray(image.Rect(0, 0, 4, 4)))

	dir := t.TempDir()
	store := NewWeReadStore(dir)
	_ = store.SetAPIKey("wrk-cover-sync")
	now := time.Now().Unix()
	// Pre-populate fresh stats where monthly has no ReadLongest but annual does.
	store.mu.Lock()
	for _, m := range []string{ModeWeekly, ModeMonthly, ModeOverall} {
		store.stats[m] = &ReadDataDetail{FetchedAt: now}
	}
	store.stats[ModeAnnually] = &ReadDataDetail{
		FetchedAt: now,
		ReadLongest: []ReadLongestItem{{
			Book:     &BookBrief{BookID: "b-fallback", Title: "年度书", Cover: "https://cdn.example.com/cover/s_fb.png"},
			ReadTime: 3600,
		}},
	}
	store.qcache = QuoteCache{UpdatedAt: now, BookSortMap: map[string]int64{}}
	store.shelf = BookshelfCache{ShelfUpdatedAt: now, UpdatedAt: now}
	store.mu.Unlock()

	store.SetClient(newMockGatewayClient(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_, _ = w.Write(pngBuf.Bytes())
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["api_name"] == "/readdata/detail" {
			_, _ = w.Write([]byte(`{"errcode":0,"readLongest":[{"book":{"bookId":"b-period","title":"周期书","cover":"https://cdn.example.com/cover/s_p.png"},"readTime":1800}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"errcode":0}`))
	}))

	if _, err := store.SyncAll(context.Background(), false); err != nil {
		t.Fatalf("SyncAll: %v", err)
	}
	if store.LoadBookCover("b-fallback") == nil {
		t.Fatalf("SyncAll did not cache annual fallback cover when stats were fresh")
	}

	if _, err := store.SyncPeriod(context.Background(), ModeWeekly, 0); err != nil {
		t.Fatalf("SyncPeriod: %v", err)
	}
	if store.LoadBookCover("b-period") == nil {
		t.Fatalf("SyncPeriod(baseTime=0) did not cache top cover")
	}
}

func TestSyncQuotesFilteredBookAndEmptyIDs(t *testing.T) {
	dir := t.TempDir()
	store := NewWeReadStore(dir)
	_ = store.SetAPIKey("wrk-q-edge")
	var bmCalls int
	store.SetClient(newMockGatewayClient(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		switch body["api_name"] {
		case "/user/notebooks":
			_, _ = w.Write([]byte(`{"errcode":0,"totalBookCount":2,"totalNoteCount":4,"books":[` +
				`{"bookId":"short-only","book":{"bookId":"short-only","title":"短句书"},"noteCount":1,"sort":100},` +
				`{"bookId":"empty-ids","book":{"bookId":"empty-ids","title":"无ID书"},"noteCount":2,"reviewCount":2,"sort":200}]}`))
		case "/book/bookmarklist":
			if body["bookId"] == "short-only" {
				bmCalls++
				_, _ = w.Write([]byte(`{"errcode":0,"updated":[{"bookmarkId":"s1","markText":"太短","createTime":10}]}`))
				return
			}
			_, _ = w.Write([]byte(`{"errcode":0,"updated":[` +
				`{"bookmarkId":"","markText":"第一条没有书签编号但足够长的个人划线内容","createTime":10},` +
				`{"bookmarkId":"","markText":"第二条没有书签编号但足够长的个人划线内容","createTime":20}]}`))
		case "/review/list/mine":
			_, _ = w.Write([]byte(`{"errcode":0,"reviews":[` +
				`{"review":{"reviewId":"","content":"第一条没有想法编号但足够长的个人想法内容","createTime":30}},` +
				`{"review":{"reviewId":"","content":"第二条没有想法编号但足够长的个人想法内容","createTime":40}}]}`))
		}
	}))
	store.mu.RLock()
	gen := store.clearGen
	store.mu.RUnlock()

	if err := store.syncQuotesIncremental(context.Background(), store.client, "wrk-q-edge", gen); err != nil {
		t.Fatalf("first syncQuotesIncremental: %v", err)
	}
	if _, _, qs := store.QuoteSummary(); len(qs) != 4 {
		t.Fatalf("empty IDs should hash distinctly instead of colliding, got %d: %+v", len(qs), qs)
	}
	// Second sync with unchanged sort must NOT re-fetch short-only book.
	if err := store.syncQuotesIncremental(context.Background(), store.client, "wrk-q-edge", gen); err != nil {
		t.Fatalf("second syncQuotesIncremental: %v", err)
	}
	if bmCalls != 1 {
		t.Fatalf("expected short-only book to be fetched once, got %d", bmCalls)
	}
}

func TestSyncAllEmptyRecommendRespectsTTLAndCancelPreservesTimestamp(t *testing.T) {
	dir := t.TempDir()
	store := NewWeReadStore(dir)
	_ = store.SetAPIKey("wrk-rec-ttl")
	_ = store.UpdateConfig(func(c *AppConfig) { c.BookshelfSource = ShelfSourceRecommend })

	var recCalls int
	now := time.Now().Unix()
	store.mu.Lock()
	for _, m := range []string{ModeWeekly, ModeMonthly, ModeAnnually, ModeOverall} {
		store.stats[m] = &ReadDataDetail{FetchedAt: now}
	}
	store.qcache = QuoteCache{UpdatedAt: now, BookSortMap: map[string]int64{}}
	store.shelf = BookshelfCache{ShelfUpdatedAt: now, RecommendUpdatedAt: now, UpdatedAt: now}
	store.mu.Unlock()

	store.SetClient(newMockGatewayClient(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["api_name"] == "/book/recommend" {
			recCalls++
		}
		_, _ = w.Write([]byte(`{"errcode":0,"books":[]}`))
	}))

	if _, err := store.SyncAll(context.Background(), false); err != nil {
		t.Fatalf("SyncAll: %v", err)
	}
	if recCalls != 0 {
		t.Fatalf("fresh empty recommend cache should not re-fetch within TTL, recCalls=%d", recCalls)
	}

	// Context cancellation during recommend pagination must preserve old RecommendUpdatedAt.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	const oldRecAt int64 = 111111
	store.mu.Lock()
	store.shelf.RecommendUpdatedAt = oldRecAt
	gen := store.clearGen
	store.mu.Unlock()
	store.SetClient(newMockGatewayClient(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["api_name"] == "/book/recommend" {
			if body["maxIdx"] == nil {
				_, _ = w.Write([]byte(`{"errcode":0,"books":[{"bookId":"r1","title":"推荐1","searchIdx":10}]}`))
				return
			}
			cancel()
			_, _ = w.Write([]byte(`{"errcode":0,"books":[]}`))
		}
	}))
	_, _ = store.syncBookshelf(ctx, store.client, "wrk-rec-ttl", gen, false, true)
	store.mu.RLock()
	gotRecAt := store.shelf.RecommendUpdatedAt
	store.mu.RUnlock()
	if gotRecAt != oldRecAt {
		t.Fatalf("canceled recommend pagination should preserve old RecommendUpdatedAt %d, got %d", oldRecAt, gotRecAt)
	}
}

func TestDownloadCoverStopsFallbackOnCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	var calls int
	client := newMockGatewayClient(func(w http.ResponseWriter, r *http.Request) {
		calls++
		cancel()
		http.Error(w, "canceled", http.StatusRequestTimeout)
	})
	if _, err := client.DownloadCover(ctx, "https://cdn.example.com/cover/s_123.png"); err == nil {
		t.Fatalf("expected error on canceled context")
	}
	if calls != 1 {
		t.Fatalf("should not fall back to /s_ after ctx canceled, calls=%d", calls)
	}
}

func TestResetAccountCacheCleansStaleTmpFiles(t *testing.T) {
	dir := t.TempDir()
	store := NewWeReadStore(dir)
	_ = store.SetAPIKey("wrk-tmp-clean")
	staleTmp := filepath.Join(dir, ".config.json.stale.tmp")
	if err := os.WriteFile(staleTmp, []byte("leftover"), 0600); err != nil {
		t.Fatalf("write stale tmp: %v", err)
	}
	if err := store.ClearCredentialsAndCache(); err != nil {
		t.Fatalf("ClearCredentialsAndCache: %v", err)
	}
	if _, err := os.Stat(staleTmp); !os.IsNotExist(err) {
		t.Fatalf("expected stale tmp file cleaned up, err=%v", err)
	}
}

func TestSmallScreenEdgeCasesAndCopyGrayAtNegativeX(t *testing.T) {
	// copyGrayAt with negative dstX must clip instead of panicking.
	dst := image.NewGray(image.Rect(0, 0, 10, 10))
	src := image.NewGray(image.Rect(0, 0, 6, 6))
	src.SetGray(5, 2, color.Gray{Y: 0x33})
	copyGrayAt(dst, src, -3, 1)
	if got := dst.GrayAt(2, 3).Y; got != 0x33 {
		t.Fatalf("copyGrayAt negative dstX clipped wrong pixel: got %#x, want 0x33", got)
	}

	fb, err := ui.LoadSystemFonts()
	if err != nil {
		t.Skipf("system fonts unavailable: %v", err)
	}
	defer fb.Close()

	// DrawBarChart highlights peak bar even when peakSec < 1800s.
	barCanvas := ui.NewCanvas(320, 200, 0xFF)
	DrawBarChart(barCanvas, fb, image.Rect(0, 0, 320, 200), []BarPoint{
		{Label: "1日", Seconds: 300},
		{Label: "2日", Seconds: 900},
	}, "测试")
	hasPeakInk := false
	for _, v := range barCanvas.Img.Pix {
		if v == 0x08 {
			hasPeakInk = true
			break
		}
	}
	if !hasPeakInk {
		t.Fatalf("DrawBarChart should highlight peak bar (0x08) even when max < 1800s")
	}

	// Compact DrawPolarClock24 and DrawAnnualHeatmapWrapped must render without panic.
	compact := ui.NewCanvas(240, 200, 0xFF)
	var hrs [24]int64
	hrs[21] = 3600
	DrawPolarClock24(compact, fb, image.Rect(20, 10, 180, 170), hrs, "夜间")
	DrawAnnualHeatmapWrapped(compact, fb, image.Rect(0, 0, 240, 180), 2026, nil, nil, nil, 2)

	// 600x800 dashboard views for TabNotes (with hidden quotes), TabRhythm, and ModeOverall.
	now := time.Date(2026, 12, 24, 21, 30, 0, 0, beijingLoc)
	sample := buildSampleStore(now)
	_ = sample.UpdateConfig(func(c *AppConfig) { c.HiddenQuoteIDs = []string{"hidden-1"} })
	for _, st := range []UIState{
		{ShowDashboard: true, Tab: TabNotes, Mode: ModeOverall, Now: now},
		{ShowDashboard: true, Tab: TabRhythm, Mode: ModeOverall, Now: now},
	} {
		layout := RenderDashboard(fb, 600, 800, sample, screensaver.Status{}, st)
		if layout == nil || layout.Canvas.Img.Bounds().Dx() != 600 {
			t.Fatalf("unexpected render on 600x800 for %+v", st)
		}
	}
}

func TestBookCloudTitleCleaningAndWeights(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"《三体（全三册）》", "三体"},
		{"《活着》（余华作品）", "活着"},
		{"《三体》（全三册）", "三体"},
		{"置身事内：中国政府与经济发展", "置身事内"},
		{"原则: 生活和工作", "原则"},
		{"红楼梦（原书第3版）", "红楼梦"},
		{"（仅括号标题）", "（仅括号标题）"},
		{"这是一本名字特别特别长的测试书籍标题示例", "这是一本名字特别特别长的"},
		{"甲乙丙丁戊己庚辛壬癸子、后续说明", "甲乙丙丁戊己庚辛壬癸子"},
	}
	for _, tc := range cases {
		if got := cleanBookCloudTitle(tc.in); got != tc.want {
			t.Errorf("cleanBookCloudTitle(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	// Period weights sort by ReadTime desc and deduplicate cleaned titles.
	detail := &ReadDataDetail{
		ReadLongest: []ReadLongestItem{
			{Book: &BookBrief{BookID: "1", Title: "三体（全三册）"}, ReadTime: 7200},
			{Book: &BookBrief{BookID: "2", Title: "三体"}, ReadTime: 3600},
			{Book: &BookBrief{BookID: "3", Title: "置身事内：中国政府与经济发展"}, ReadTime: 10800},
		},
	}
	pWeights := BuildPeriodBookWeights(detail)
	if len(pWeights) != 2 || pWeights[0].Name != "置身事内" || pWeights[1].Name != "三体" || pWeights[1].Weight != 7200 {
		t.Fatalf("unexpected period book weights: %+v", pWeights)
	}

	// Bookshelf & recommend weights preserve distinct books and boost pinned/top entries.
	shelf := []BookshelfBook{
		{BookID: "s1", Title: "平凡的世界", ReadTime: 1800},
		{BookID: "s2", Title: "百年孤独（50周年纪念版）", ReadTime: 5400, Pinned: true},
	}
	sWeights := BuildBookshelfBookWeights(shelf, BookCloudSourceShelf)
	if len(sWeights) != 2 || sWeights[0].Name != "百年孤独" {
		t.Fatalf("unexpected shelf book weights: %+v", sWeights)
	}
	recs := []BookshelfBook{
		{BookID: "r1", Title: "人类简史：从动物到上帝"},
		{BookID: "r2", Title: "瓦尔登湖"},
	}
	rWeights := BuildBookshelfBookWeights(recs, BookCloudSourceRecommend)
	if len(rWeights) != 2 || rWeights[0].Name != "人类简史" || rWeights[0].Weight <= rWeights[1].Weight {
		t.Fatalf("unexpected recommend book weights: %+v", rWeights)
	}

	// Large 300-book personal bookshelf: high actual reading time must outrank unread recent
	// additions, while unread entries still keep strict monotonic recency decay.
	largeShelf := make([]BookshelfBook, 300)
	for i := range largeShelf {
		largeShelf[i] = BookshelfBook{
			BookID: fmt.Sprintf("ls-%d", i),
			Title:  fmt.Sprintf("书架图书%03d", i+1),
		}
	}
	largeShelf[150].Title = "深读之书"
	largeShelf[150].ReadTime = 10 * 3600
	lsWeights := BuildBookshelfBookWeights(largeShelf, BookCloudSourceShelf)
	if len(lsWeights) != 300 || lsWeights[0].Name != "深读之书" {
		t.Fatalf("expected 10h read book to rank #1 on 300-book shelf, got #1=%+v", lsWeights[0])
	}
	for i := 2; i < len(lsWeights); i++ {
		if lsWeights[i-1].Weight <= lsWeights[i].Weight {
			t.Fatalf("expected strictly decreasing unread shelf weights across 300 books, failed at idx %d: %.2f <= %.2f", i, lsWeights[i-1].Weight, lsWeights[i].Weight)
		}
	}
}

func TestBookCloudConfigSyncAndRenderAllModes(t *testing.T) {
	// Config normalization & rotation
	cfg := AppConfig{Content: ContentBookCloud, BookCloudSource: BookCloudSourceRecommend}
	cfg.normalize()
	if cfg.Content != ContentBookCloud || cfg.BookCloudSource != BookCloudSourceRecommend {
		t.Fatalf("normalize dropped book cloud fields: %+v", cfg)
	}
	badCfg := AppConfig{Content: ContentBookCloud, BookCloudSource: "unknown"}
	badCfg.normalize()
	if badCfg.BookCloudSource != BookCloudSourcePeriod {
		t.Fatalf("expected invalid book_cloud_source to normalize to period, got %q", badCfg.BookCloudSource)
	}
	if got := ResolveActiveContent(ContentBookCloud, QuoteRefreshDaily, time.Now(), 0); got != ContentBookCloud {
		t.Fatalf("ResolveActiveContent(book_cloud) = %q", got)
	}
	sawBookCloud := false
	for seq := 0; seq < 10; seq++ {
		if ResolveActiveContent(ContentAuto, QuoteRefreshRandom, time.Now(), seq) == ContentBookCloud {
			sawBookCloud = true
			break
		}
	}
	if !sawBookCloud {
		t.Fatalf("expected ContentBookCloud in ContentAuto rotation")
	}

	// SyncAll must fetch /book/recommend when BookCloudSource == recommend even if BookshelfSource == shelf.
	store := NewWeReadStore(t.TempDir())
	if err := store.SetAPIKey("wrk-bookcloud-rec"); err != nil {
		t.Fatal(err)
	}
	_ = store.UpdateConfig(func(c *AppConfig) {
		c.Content = ContentBookCloud
		c.BookshelfSource = ShelfSourceMine
		c.BookCloudSource = BookCloudSourceRecommend
	})
	recFetched := false
	store.SetClient(newMockGatewayClient(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		switch body["api_name"] {
		case "/book/recommend":
			recFetched = true
			_, _ = w.Write([]byte(`{"errcode":0,"books":[{"bookInfo":{"bookId":"r1","title":"瓦尔登湖","author":"梭罗"}}]}`))
		case "/shelf/sync":
			_, _ = w.Write([]byte(`{"errcode":0,"books":[{"bookId":"s1","title":"三体","author":"刘慈欣"}]}`))
		case "/user/notebooks":
			_, _ = w.Write([]byte(`{"errcode":0,"books":[]}`))
		default:
			_, _ = w.Write([]byte(`{"errcode":0,"readDays":5,"totalReadTime":3600}`))
		}
	}))
	if _, err := store.SyncAll(context.Background(), false); err != nil {
		t.Fatalf("SyncAll failed: %v", err)
	}
	if !recFetched {
		t.Fatalf("expected SyncAll to fetch /book/recommend for BookCloudSourceRecommend")
	}

	// Render all 3 sources x 3 display modes & verify settings dynamic controls.
	fb, err := ui.LoadSystemFonts()
	if err != nil {
		t.Skipf("system fonts unavailable: %v", err)
	}
	defer fb.Close()

	now := time.Date(2026, 12, 24, 21, 30, 0, 0, beijingLoc)
	sample := buildSampleStore(now)
	for _, src := range []string{BookCloudSourcePeriod, BookCloudSourceShelf, BookCloudSourceRecommend} {
		for _, mode := range []string{DisplayFullscreen, DisplayOneFullscreen, DisplayOneCard} {
			_ = sample.UpdateConfig(func(c *AppConfig) {
				c.Content = ContentBookCloud
				c.BookCloudSource = src
				c.DisplayMode = mode
			})
			wp := RenderWallpaper(fb, wallpaperDataFor(sample, now, 0), 1072, 1448)
			if wp == nil || wp.Bounds().Dx() != 1072 || wp.Bounds().Dy() != 1448 {
				t.Fatalf("RenderWallpaper failed for book_cloud/%s/%s", src, mode)
			}
			// Settings overlay must expose all 3 bookcloudsrc options and hide lockmode in fullscreen non-period.
			layout := RenderDashboard(fb, 1072, 1448, sample, screensaver.Status{}, UIState{
				ShowMenu: true, Now: now,
			})
			acts := map[string]bool{}
			for _, hit := range layout.Hits {
				acts[hit.Action] = true
			}
			for _, wantSrc := range []string{BookCloudSourcePeriod, BookCloudSourceShelf, BookCloudSourceRecommend} {
				if !acts["bookcloudsrc:"+wantSrc] {
					t.Fatalf("missing bookcloudsrc:%s for %s/%s", wantSrc, src, mode)
				}
			}
			wantPeriod := !(mode == DisplayFullscreen && src != BookCloudSourcePeriod)
			if acts["lockmode:"+ModeMonthly] != wantPeriod {
				t.Fatalf("book_cloud/%s/%s lockmode visible=%v, want %v", src, mode, acts["lockmode:"+ModeMonthly], wantPeriod)
			}
		}
	}

	// SyncAll(force=true) must NOT call /book/recommend when neither shelf nor book cloud uses recommend.
	storeNoRec := NewWeReadStore(t.TempDir())
	if err := storeNoRec.SetAPIKey("wrk-no-rec"); err != nil {
		t.Fatal(err)
	}
	_ = storeNoRec.UpdateConfig(func(c *AppConfig) {
		c.Content = ContentBookCloud
		c.BookshelfSource = ShelfSourceMine
		c.BookCloudSource = BookCloudSourcePeriod
	})
	unexpectedRec := false
	storeNoRec.SetClient(newMockGatewayClient(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["api_name"] == "/book/recommend" {
			unexpectedRec = true
		}
		_, _ = w.Write([]byte(`{"errcode":0,"books":[]}`))
	}))
	if _, err := storeNoRec.SyncAll(context.Background(), true); err != nil {
		t.Fatalf("SyncAll(force=true) without recommend failed: %v", err)
	}
	if unexpectedRec {
		t.Fatalf("SyncAll(force=true) must not call /book/recommend when user has not selected recommend source")
	}

	// Verify 64 unique recommendations keep strict monotonic weight ordering across all 64 entries,
	// fill outer rim with distinct books (>= 25 unique titles), and rotate across Seq in random mode.
	var manyRecs []BookshelfBook
	for i := 0; i < 64; i++ {
		manyRecs = append(manyRecs, BookshelfBook{
			BookID: fmt.Sprintf("r-%d", i),
			Title:  fmt.Sprintf("推荐好书%02d", i+1),
		})
	}
	recWeights := BuildBookshelfBookWeights(manyRecs, BookCloudSourceRecommend)
	for i := 1; i < len(recWeights); i++ {
		if recWeights[i-1].Weight <= recWeights[i].Weight {
			t.Fatalf("expected strictly decreasing weights across all 64 recs, failed at idx %d: %.2f <= %.2f", i, recWeights[i-1].Weight, recWeights[i].Weight)
		}
	}
	c := ui.NewCanvas(1072, 1448, 0xFF)
	placed := drawBookWordCloud(c, fb, image.Rect(58, 86, 1014, 1382), recWeights, "", "", 1.20)
	if placed < 25 {
		t.Fatalf("expected >= 25 distinct recommended books placed on fullscreen KPW4, got %d", placed)
	}

	d0 := WallpaperData{
		Now:             now,
		Config:          AppConfig{Content: ContentBookCloud, BookCloudSource: BookCloudSourceRecommend, BookshelfSource: ShelfSourceMine, QuoteRefresh: QuoteRefreshRandom},
		BookCloudBooks:  manyRecs,
		BookCloudSynced: true,
		Seq:             0,
	}
	d1 := d0
	d1.Seq = 1
	w0, _, _ := effectiveBookCloudData(d0)
	w1, _, _ := effectiveBookCloudData(d1)
	if len(w0) == 0 || len(w1) == 0 || w0[0].Name == w1[0].Name {
		t.Fatalf("expected recommend book cloud batch to rotate across Seq: seq0=%v seq1=%v", w0[0].Name, w1[0].Name)
	}
	// Changing BookshelfSource must not alter book cloud rotation seed.
	dOtherShelf := d0
	dOtherShelf.Config.BookshelfSource = ShelfSourceRecommend
	wOtherShelf, _, _ := effectiveBookCloudData(dOtherShelf)
	if len(wOtherShelf) == 0 || wOtherShelf[0].Name != w0[0].Name {
		t.Fatalf("expected book cloud seed independent of BookshelfSource: got %q vs %q", wOtherShelf[0].Name, w0[0].Name)
	}

	// Empty period + empty annual must keep the requested period label rather than switching to annual.
	emptyItems, emptyScope, _ := effectiveBookCloudData(WallpaperData{
		Now:    now,
		Config: AppConfig{Content: ContentBookCloud, BookCloudSource: BookCloudSourcePeriod, LockMode: ModeMonthly},
	})
	if len(emptyItems) != 0 || emptyScope != "本月阅读" {
		t.Fatalf("expected empty monthly book cloud scope \"本月阅读\", got %q (items=%d)", emptyScope, len(emptyItems))
	}

	// 11-row ONE settings sheet on KPW4 must stay on the native KPW4 typography/margin tier
	// (matching 10-row author sheet button X inset instead of dropping into Compact Tier 1).
	leftX := func(content string) int {
		st := NewWeReadStore("")
		_ = st.UpdateConfig(func(c *AppConfig) {
			c.Content = content
			c.DisplayMode = DisplayOneCard
			c.BookCloudSource = BookCloudSourcePeriod
		})
		ly := RenderDashboard(fb, 1072, 1448, st, screensaver.Status{}, UIState{ShowMenu: true, Now: now})
		for _, hit := range ly.Hits {
			if hit.Action == "content:"+ContentAuto {
				return hit.Rect.Min.X
			}
		}
		return -1
	}
	if ax, bx := leftX(ContentAuthor), leftX(ContentBookCloud); ax <= 0 || ax != bx {
		t.Fatalf("expected KPW4 11-row book_cloud settings to match 10-row author sheet inset: author=%d book_cloud=%d", ax, bx)
	}
}
