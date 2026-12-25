package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iamzhangjinpeng/inkapps/pkg/lanhttp"
)

func TestWebManagerPairAuthSecurityAndActions(t *testing.T) {
	store := NewArtistStore(t.TempDir())
	if err := store.SaveArtists([]string{"赵雷", "痛仰"}); err != nil {
		t.Fatal(err)
	}

	var drawn string
	activityHits := 0
	wm, err := newWebManager(store, func(trigger string) {
		drawn = trigger
	})
	if err != nil {
		t.Fatalf("newWebManager failed: %v", err)
	}
	wm.host = "192.168.1.42:8899"
	wm.onActivity = func() { activityHits++ }
	h := wm.handler()

	// 1. Unauthenticated requests must be rejected with 401 on all routes
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/"},
		{http.MethodPost, "/add"},
		{http.MethodPost, "/del"},
		{http.MethodPost, "/draw"},
	} {
		req := httptest.NewRequest(tc.method, "http://192.168.1.42:8899"+tc.path, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("unauthenticated %s %s expected 401, got %d", tc.method, tc.path, rec.Code)
		}
		if got := rec.Header().Get("X-Frame-Options"); got != "DENY" {
			t.Fatalf("missing security header X-Frame-Options on %s: %q", tc.path, got)
		}
	}

	// 2. Unknown paths return 404
	{
		req := httptest.NewRequest(http.MethodGet, "http://192.168.1.42:8899/secret", nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("GET /secret expected 404, got %d", rec.Code)
		}
	}

	// 3. Wrong Host or cross-origin request rejected with 403
	{
		req := httptest.NewRequest(http.MethodGet, "http://evil.example.com/?k="+wm.pairToken, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("wrong Host expected 403, got %d", rec.Code)
		}

		req2 := httptest.NewRequest(http.MethodPost, "http://192.168.1.42:8899/del", nil)
		req2.Header.Set("Origin", "http://attacker.local")
		req2.Header.Set(lanhttp.PairHeaderName, wm.pairToken)
		rec2 := httptest.NewRecorder()
		h.ServeHTTP(rec2, req2)
		if rec2.Code != http.StatusForbidden {
			t.Fatalf("cross-origin POST expected 403, got %d", rec2.Code)
		}
	}

	// 4. Pairing via GET /?k=<token> sets HttpOnly cookie and redirects 303 to /
	pairReq := httptest.NewRequest(http.MethodGet, "http://192.168.1.42:8899/?k="+wm.pairToken, nil)
	pairRec := httptest.NewRecorder()
	h.ServeHTTP(pairRec, pairReq)
	if pairRec.Code != http.StatusSeeOther || pairRec.Header().Get("Location") != "/" {
		t.Fatalf("GET /?k=... expected 303 -> /, got %d loc=%q", pairRec.Code, pairRec.Header().Get("Location"))
	}
	cookies := pairRec.Result().Cookies()
	var pairCookie *http.Cookie
	for _, c := range cookies {
		if c.Name == lanhttp.PairCookieName {
			pairCookie = c
			break
		}
	}
	if pairCookie == nil || pairCookie.Value != wm.pairToken || !pairCookie.HttpOnly {
		t.Fatalf("expected HttpOnly pair cookie, got %+v", cookies)
	}

	// 5. Authenticated GET / renders page with CSRF token and artist list
	req := httptest.NewRequest(http.MethodGet, "http://192.168.1.42:8899/", nil)
	req.AddCookie(pairCookie)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / status=%d", rec.Code)
	}
	body := rec.Body.String()
	// 1x /add + 2x /draw (2 artists) + 1x /del = 4 hidden CSRF inputs
	csrfField := `<input type="hidden" name="csrf" value="` + wm.csrfToken + `">`
	if got := strings.Count(body, csrfField); got != 4 {
		t.Fatalf("GET / expected 4 csrf hidden inputs, got %d", got)
	}
	if !strings.Contains(body, "赵雷") {
		t.Fatalf("GET / missing artist name")
	}

	postForm := func(path string, vals url.Values) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "http://192.168.1.42:8899"+path, strings.NewReader(vals.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.AddCookie(pairCookie)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}

	// 6. Missing or wrong CSRF token must be rejected with 403 on all mutating endpoints
	for _, ep := range []string{"/add", "/del", "/draw"} {
		rec = postForm(ep, url.Values{"name": {"赵雷"}})
		if rec.Code != http.StatusForbidden {
			t.Fatalf("POST %s without csrf expected 403, got %d", ep, rec.Code)
		}
		rec = postForm(ep, url.Values{"name": {"赵雷"}, "csrf": {"wrong-token"}})
		if rec.Code != http.StatusForbidden {
			t.Fatalf("POST %s with bad csrf expected 403, got %d", ep, rec.Code)
		}
	}

	// 7. POST /add pre-validates input before calling iTunes, and adds valid artist with stubbed iTunes
	origValidate := validateArtistFn
	defer func() { validateArtistFn = origValidate }()
	validateCalls := 0
	validateArtistFn = func(ctx context.Context, query string, timeout time.Duration) (string, int, error) {
		validateCalls++
		return query, 10, nil
	}

	rec = postForm("/add", url.Values{"name": {"#comment"}, "csrf": {wm.csrfToken}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("POST /add invalid name expected 303, got %d", rec.Code)
	}
	if validateCalls != 0 {
		t.Fatalf("expected #comment to be rejected before calling iTunes, got %d calls", validateCalls)
	}

	rec = postForm("/add", url.Values{"name": {"新裤子"}, "csrf": {wm.csrfToken}})
	if rec.Code != http.StatusSeeOther || validateCalls != 1 {
		t.Fatalf("POST /add valid name failed: code=%d calls=%d", rec.Code, validateCalls)
	}

	// 8. Valid CSRF on /draw triggers onChange callback
	rec = postForm("/draw", url.Values{"name": {"痛仰"}, "csrf": {wm.csrfToken}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("POST /draw expected 303, got %d", rec.Code)
	}
	if drawn != "痛仰" {
		t.Fatalf("expected drawn='痛仰', got %q", drawn)
	}

	// 9. Valid CSRF on /del removes artist from store
	rec = postForm("/del", url.Values{"name": {"赵雷"}, "csrf": {wm.csrfToken}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("POST /del expected 303, got %d", rec.Code)
	}
	artists := store.ListArtists()
	if len(artists) != 2 || artists[0] != "痛仰" || artists[1] != "新裤子" {
		t.Fatalf("expected [痛仰 新裤子] remaining, got %v", artists)
	}
	if activityHits == 0 {
		t.Errorf("expected onActivity to be called on authenticated requests")
	}
}

func TestWebManagerAddConcurrencyLimit(t *testing.T) {
	store := NewArtistStore(t.TempDir())
	wm, err := newWebManager(store, nil)
	if err != nil {
		t.Fatal(err)
	}
	h := wm.handler()

	origValidate := validateArtistFn
	defer func() { validateArtistFn = origValidate }()

	started := make(chan struct{}, 2)
	release := make(chan struct{})
	validateArtistFn = func(ctx context.Context, query string, timeout time.Duration) (string, int, error) {
		started <- struct{}{}
		<-release
		return query, 5, nil
	}

	var wg sync.WaitGroup
	for _, name := range []string{"A1", "A2"} {
		wg.Add(1)
		go func(n string) {
			defer wg.Done()
			vals := url.Values{"name": {n}, "csrf": {wm.csrfToken}}
			r := httptest.NewRequest(http.MethodPost, "/add", strings.NewReader(vals.Encode()))
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			r.Header.Set(lanhttp.PairHeaderName, wm.pairToken)
			h.ServeHTTP(httptest.NewRecorder(), r)
		}(name)
	}
	<-started
	<-started

	// 3rd concurrent /add must be turned away without blocking on iTunes
	vals := url.Values{"name": {"A3"}, "csrf": {wm.csrfToken}}
	r3 := httptest.NewRequest(http.MethodPost, "/add", strings.NewReader(vals.Encode()))
	r3.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r3.Header.Set(lanhttp.PairHeaderName, wm.pairToken)
	w3 := httptest.NewRecorder()
	h.ServeHTTP(w3, r3)
	if w3.Code != http.StatusSeeOther || !strings.Contains(w3.Header().Get("Location"), url.QueryEscape("正在校验其他歌手")) {
		t.Fatalf("expected 3rd concurrent /add to redirect with busy msg, got %d loc=%q", w3.Code, w3.Header().Get("Location"))
	}

	close(release)
	wg.Wait()
}
