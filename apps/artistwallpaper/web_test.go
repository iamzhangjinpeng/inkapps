package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestWebManagerCSRFProtectionAndActions(t *testing.T) {
	store := NewArtistStore(t.TempDir())
	if err := store.SaveArtists([]string{"赵雷", "痛仰"}); err != nil {
		t.Fatal(err)
	}

	var drawn string
	wm := newWebManager(store, func(trigger string) {
		drawn = trigger
	})
	h := wm.handler()

	// 1. GET / renders page with CSRF token and artist list
	req := httptest.NewRequest(http.MethodGet, "/", nil)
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
		r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(vals.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}

	// 2. Missing or wrong CSRF token must be rejected with 403 on all mutating endpoints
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

	// 3. Valid CSRF on /draw triggers onChange callback
	rec = postForm("/draw", url.Values{"name": {"痛仰"}, "csrf": {wm.csrfToken}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("POST /draw expected 303, got %d", rec.Code)
	}
	if drawn != "痛仰" {
		t.Fatalf("expected drawn='痛仰', got %q", drawn)
	}

	// 4. Valid CSRF on /del removes artist from store
	rec = postForm("/del", url.Values{"name": {"赵雷"}, "csrf": {wm.csrfToken}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("POST /del expected 303, got %d", rec.Code)
	}
	artists := store.ListArtists()
	if len(artists) != 1 || artists[0] != "痛仰" {
		t.Fatalf("expected only [痛仰] remaining, got %v", artists)
	}
}
