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

	const host = "192.168.1.50:8901"
	base := "http://" + host
	ws := newConfigWebServer(store, nil)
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
	if err := writeJSONAtomic(uiStore.quotesCachePath(), uiStore.qcache, 0600); err != nil {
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
		c.Template = TplOneHeatmap
	}); err != nil {
		t.Fatalf("initial UpdateConfig: %v", err)
	}
	daemonStore.Reload()

	// UI changes a setting after the daemon already loaded its snapshot.
	if err := uiStore.UpdateConfig(func(c *AppConfig) { c.Template = TplOneBar }); err != nil {
		t.Fatalf("second UpdateConfig: %v", err)
	}
	// Daemon writes unrelated fields; it must merge onto disk instead of overwriting UI edits.
	if seq := daemonStore.NextSleepSeq(); seq != 1 {
		t.Fatalf("expected sleep seq 1, got %d", seq)
	}
	fresh := NewWeReadStore(dir).Config()
	if fresh.Template != TplOneBar || fresh.APIKey != "wrk-shared-key" || fresh.SleepSeq != 1 {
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
	store.mu.Lock()
	store.qcache = QuoteCache{
		BookSortMap: map[string]int64{"b1": 9, "b2": 19},
		Quotes: []QuoteEntry{
			{ID: "old-b1", BookID: "b1", Text: "这是旧的b1划线缓存内容足够长用于测试", Kind: "highlight", CreateTime: 100},
			{ID: "old-b2", BookID: "b2", Text: "这是旧的b2划线缓存内容足够长用于测试", Kind: "highlight", CreateTime: 100},
		},
	}
	store.mu.Unlock()

	if err := store.syncQuotesIncremental(ctx, store.client, "wrk-key"); err != nil {
		t.Fatalf("syncQuotesIncremental: %v", err)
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

func TestApplyPresetAndPreviewRender(t *testing.T) {
	cfg := defaultConfig()
	ApplyPreset(&cfg, "poster")
	if cfg.Template != TplDataPoster || cfg.Frame != FrameFullscreen {
		t.Fatalf("poster preset applied incorrectly: %+v", cfg)
	}
	ApplyPreset(&cfg, "cover")
	if cfg.Template != TplBookCover {
		t.Fatalf("cover preset applied incorrectly: %+v", cfg)
	}
	ApplyPreset(&cfg, "one")
	if cfg.Template != TplOneAuto || cfg.Frame != FramePoster || cfg.Corner != CornerRound || cfg.Contrast != ContrastHigh {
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

func TestWebPageShowsCacheAndSyncStatus(t *testing.T) {
	store := NewWeReadStore("")
	_ = store.UpdateConfig(func(c *AppConfig) {
		c.LastSyncAt = time.Date(2026, 12, 24, 14, 32, 0, 0, time.Local).Unix()
	})
	store.mu.Lock()
	store.qcache.Quotes = []QuoteEntry{{ID: "q1", Text: "用于显示本地缓存状态的测试句子"}}
	store.mu.Unlock()
	ws := newConfigWebServer(store, nil)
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
}
