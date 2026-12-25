package lanhttp

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSameOriginAndHost(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "http://192.168.1.10:8898/api/list", nil)
	req.Host = "evil.example"
	if SameOrigin(req, "192.168.1.10:8898") {
		t.Fatalf("expected foreign Host to be rejected")
	}

	req2 := httptest.NewRequest(http.MethodPost, "http://192.168.1.10:8898/api/del", nil)
	req2.Host = "192.168.1.10:8898"
	req2.Header.Set("Sec-Fetch-Site", "cross-site")
	if SameOrigin(req2, "192.168.1.10:8898") {
		t.Fatalf("expected cross-site Sec-Fetch-Site to be rejected")
	}

	req3 := httptest.NewRequest(http.MethodPost, "http://192.168.1.10:8898/api/del", nil)
	req3.Host = "192.168.1.10:8898"
	req3.Header.Set("Origin", "http://192.168.1.10:8898")
	req3.Header.Set("Sec-Fetch-Site", "same-origin")
	if !SameOrigin(req3, "192.168.1.10:8898") {
		t.Fatalf("expected valid same-origin request to pass")
	}
}

func TestCheckPairAuth(t *testing.T) {
	tok, err := GenerateToken(8)
	if err != nil || len(tok) != 16 {
		t.Fatalf("GenerateToken failed: %v %q", err, tok)
	}

	// Unauthenticated rejected
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "http://192.168.1.10:8898/", nil)
	if ok, _ := CheckPairAuth(rec, req, tok); ok {
		t.Fatalf("expected unauthenticated request to be rejected")
	}

	// Query token sets HttpOnly cookie and requests redirect
	rec2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodGet, "http://192.168.1.10:8898/?k="+tok, nil)
	ok, redir := CheckPairAuth(rec2, req2, tok)
	if !ok || !redir {
		t.Fatalf("expected query token on / to authorize and redirect, got ok=%v redir=%v", ok, redir)
	}
	cookies := rec2.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != PairCookieName || !cookies[0].HttpOnly {
		t.Fatalf("expected HttpOnly pairing cookie, got %+v", cookies)
	}

	// Cookie authenticates subsequent request without redirect
	rec3 := httptest.NewRecorder()
	req3 := httptest.NewRequest(http.MethodGet, "http://192.168.1.10:8898/api/list", nil)
	req3.AddCookie(cookies[0])
	ok, redir = CheckPairAuth(rec3, req3, tok)
	if !ok || redir {
		t.Fatalf("expected cookie auth without redirect, got ok=%v redir=%v", ok, redir)
	}
}
