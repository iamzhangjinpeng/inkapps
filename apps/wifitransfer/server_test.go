package main

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func setupTestServer(t *testing.T) (*TransferServer, string) {
	t.Helper()
	root := t.TempDir()
	booksDir := filepath.Join(root, "documents")
	photosDir := filepath.Join(root, "screensavers")
	ts := newTransferServer(booksDir, photosDir, nil)
	return ts, root
}

func TestSanitizeUploadAndFolderNames(t *testing.T) {
	if got := sanitizeUploadFilename("../../evil.epub"); got != "evil.epub" {
		t.Fatalf("got %q, want evil.epub", got)
	}
	if got := sanitizeUploadFilename("  a:b*c?.pdf  "); got != "a_b_c_.pdf" {
		t.Fatalf("got %q, want a_b_c_.pdf", got)
	}
	if got := sanitizeUploadFilename("...hidden"); got != "hidden" {
		t.Fatalf("got %q, want hidden", got)
	}
	// VFAT trailing dots must be stripped even after truncation
	longWithDots := strings.Repeat("a", 39) + "....." + ".txt"
	got := sanitizeUploadFilename(longWithDots)
	if strings.HasSuffix(strings.TrimSuffix(got, ".txt"), ".") {
		t.Fatalf("stem should not end with dot: %q", got)
	}
	if got := sanitizeFolderName("a/b"); got != "" {
		t.Fatalf("slash in folder name should fail, got %q", got)
	}
	if got := sanitizeFolderName("  科幻小说... "); got != "科幻小说" {
		t.Fatalf("got %q, want 科幻小说", got)
	}
}

func TestListSafeModeAndHardBlockSecurity(t *testing.T) {
	ts, root := setupTestServer(t)

	// Create normal + protected + hidden dirs/files
	mustMkdir := func(rel string) {
		if err := os.MkdirAll(filepath.Join(root, rel), 0755); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite := func(rel, data string) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(data), 0644); err != nil {
			t.Fatal(err)
		}
	}

	mustMkdir("zdroid-kpw4")
	mustWrite("zdroid-kpw4-sys.img", "img")
	mustMkdir("system")
	mustMkdir("inkapps/bin")
	mustWrite("inkapps/bin/wifitransfer", "bin")
	mustWrite("documents/BookOfAnswers.sh", "#!/bin/sh")
	mustWrite("documents/三体.epub", "bookdata")
	mustWrite("documents/notes.bin", "raw")
	mustMkdir("documents/BookOfAnswers.sh.sdr")

	h := ts.handler()

	// Root listing in safe mode: zdroid*, system, inkapps must NOT appear
	req := httptest.NewRequest(http.MethodGet, "/api/list?path=&safe=1", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var res struct {
		OK    bool        `json:"ok"`
		Items []FileEntry `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	for _, it := range res.Items {
		low := strings.ToLower(it.Name)
		if strings.HasPrefix(low, "zdroid") || low == "system" || low == "inkapps" {
			t.Fatalf("protected/hidden entry leaked in safe root list: %+v", it)
		}
	}

	// Documents listing in safe mode: only 三体.epub visible (no .sh, no .sdr, no .bin)
	req = httptest.NewRequest(http.MethodGet, "/api/list?path=documents&safe=1", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	_ = json.Unmarshal(rec.Body.Bytes(), &res)
	if len(res.Items) != 1 || res.Items[0].Name != "三体.epub" {
		t.Fatalf("unexpected safe documents items: %+v", res.Items)
	}

	// Direct access to zdroid, system, inkapps, koreader, or traversal must return 403
	for _, bad := range []string{"zdroid-kpw4", "system", "inkapps", "inkapps/wereadhome", "inkapps/bin", "koreader", "../etc", "documents/../../etc"} {
		req = httptest.NewRequest(http.MethodGet, "/api/list?path="+bad, nil)
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("path %q expected 403, got %d", bad, rec.Code)
		}
	}
}

func TestUploadDownloadPreviewMkdirRenameDelete(t *testing.T) {
	ts, root := setupTestServer(t)
	h := ts.handler()

	postJSON := func(target, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, target, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}

	// Non-JSON Content-Type on mutating endpoint must be rejected (CSRF guard)
	badCT := httptest.NewRequest(http.MethodPost, "/api/mkdir", strings.NewReader(`{"path":"documents","name":"x"}`))
	badCTRec := httptest.NewRecorder()
	h.ServeHTTP(badCTRec, badCT)
	if badCTRec.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("expected 415 for missing JSON content-type, got %d", badCTRec.Code)
	}

	// 1. Mkdir inside documents
	rec := postJSON("/api/mkdir", `{"path":"documents","name":"科幻小说"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("mkdir failed: %d %s", rec.Code, rec.Body.String())
	}

	// 2. Streaming upload a book + 0-byte note + deduplication + .sh & zdroid rejection
	uploadFile := func(targetPath, relpath, name string, data []byte) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		if relpath != "" {
			_ = mw.WriteField("relpath", relpath)
		}
		fw, _ := mw.CreateFormFile("file", name)
		_, _ = fw.Write(data)
		_ = mw.Close()
		r := httptest.NewRequest(http.MethodPost, "/api/upload?path="+targetPath, &buf)
		r.Header.Set("Content-Type", mw.FormDataContentType())
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}

	w1 := uploadFile("documents/科幻小说", "", "三体.epub", []byte("epub-content-1"))
	if w1.Code != http.StatusOK {
		t.Fatalf("upload 1 failed: %d %s", w1.Code, w1.Body.String())
	}
	w2 := uploadFile("documents/科幻小说", "", "三体.epub", []byte("epub-content-2"))
	if w2.Code != http.StatusOK {
		t.Fatalf("upload 2 failed: %d %s", w2.Code, w2.Body.String())
	}
	if _, err := os.Stat(filepath.Join(root, "documents/科幻小说/三体 (1).epub")); err != nil {
		t.Fatalf("expected deduplicated file 三体 (1).epub: %v", err)
	}
	// 0-byte file should succeed cleanly
	wEmpty := uploadFile("documents/科幻小说", "", "empty.txt", nil)
	if wEmpty.Code != http.StatusOK {
		t.Fatalf("0-byte upload failed: %d %s", wEmpty.Code, wEmpty.Body.String())
	}

	// Folder upload with relpath
	wFolder := uploadFile("documents", "三体合集/第一部/book1.txt", "book1.txt", []byte("hello"))
	if wFolder.Code != http.StatusOK {
		t.Fatalf("folder upload failed: %d %s", wFolder.Code, wFolder.Body.String())
	}
	if _, err := os.Stat(filepath.Join(root, "documents/三体合集/第一部/book1.txt")); err != nil {
		t.Fatalf("expected nested folder upload file: %v", err)
	}

	// Reject .sh upload
	wSh := uploadFile("documents", "", "hack.sh", []byte("#!/bin/sh"))
	if wSh.Code != http.StatusBadRequest {
		t.Fatalf("expected .sh upload rejected (400), got %d", wSh.Code)
	}
	// Reject hard-blocked filename at root or nested (e.g. zdroid*) and protected subdir in relpath
	wZd := uploadFile("", "", "zdroid-fake.img", []byte("x"))
	if wZd.Code != http.StatusBadRequest {
		t.Fatalf("expected zdroid* upload at root rejected (400), got %d", wZd.Code)
	}
	wZdNested := uploadFile("documents", "", "zdroid-nested.txt", []byte("x"))
	if wZdNested.Code != http.StatusBadRequest {
		t.Fatalf("expected zdroid* upload nested rejected (400), got %d", wZdNested.Code)
	}
	wBadSub := uploadFile("", "zdroid-kpw4/book.txt", "book.txt", []byte("x"))
	if wBadSub.Code != http.StatusBadRequest {
		t.Fatalf("expected protected relpath upload rejected (400), got %d", wBadSub.Code)
	}

	// 3. Download uploaded book
	req := httptest.NewRequest(http.MethodGet, "/api/download?path=documents/%E7%A7%91%E5%B9%BB%E5%B0%8F%E8%AF%B4/%E4%B8%89%E4%BD%93.epub", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Body.String() != "epub-content-1" || rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("download mismatch: code=%d body=%q nosniff=%q", rec.Code, rec.Body.String(), rec.Header().Get("X-Content-Type-Options"))
	}

	// 4. Upload PNG and test /api/preview
	var pngBuf bytes.Buffer
	_ = png.Encode(&pngBuf, image.NewGray(image.Rect(0, 0, 8, 8)))
	wImg := uploadFile("screensavers", "", "wall.png", pngBuf.Bytes())
	if wImg.Code != http.StatusOK {
		t.Fatalf("png upload failed: %d %s", wImg.Code, wImg.Body.String())
	}
	req = httptest.NewRequest(http.MethodGet, "/api/preview?path=screensavers/wall.png", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "image/") {
		t.Fatalf("preview failed: code=%d ct=%q", rec.Code, rec.Header().Get("Content-Type"))
	}

	// 5. Rename file (verify .sh blocked, case-only VFAT rename succeeds, normal rename succeeds)
	rec = postJSON("/api/rename", `{"path":"screensavers/wall.png","newName":"evil.sh"}`)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("rename to .sh should be 403, got %d", rec.Code)
	}
	rec = postJSON("/api/rename", `{"path":"screensavers/wall.png","newName":"Wall.png"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("case-only rename failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = postJSON("/api/rename", `{"path":"screensavers/Wall.png","newName":"mountain.png"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("rename failed: %d %s", rec.Code, rec.Body.String())
	}

	// 6. Protected shortcut dir cannot be deleted; normal file can be deleted
	rec = postJSON("/api/delete", `{"path":"documents"}`)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("deleting documents should be 403, got %d", rec.Code)
	}
	rec = postJSON("/api/delete", `{"path":"screensavers/mountain.png"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("delete failed: %d %s", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(filepath.Join(root, "screensavers/mountain.png")); !os.IsNotExist(err) {
		t.Fatalf("expected mountain.png deleted")
	}

	// 7. Directory containing a .sh script cannot be recursively deleted or renamed
	_ = os.MkdirAll(filepath.Join(root, "documents/with_script"), 0755)
	_ = os.WriteFile(filepath.Join(root, "documents/with_script/keep.sh"), []byte("#!/bin/sh"), 0644)
	rec = postJSON("/api/delete", `{"path":"documents/with_script"}`)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("deleting dir containing .sh should be 403, got %d", rec.Code)
	}
	rec = postJSON("/api/rename", `{"path":"documents/with_script","newName":"moved_script"}`)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("renaming dir containing .sh should be 403, got %d", rec.Code)
	}

	// 8. TotalUploads tracks cumulative uploads independently of ring buffer
	if ts.TotalUploads() != 5 {
		t.Fatalf("expected TotalUploads=5, got %d", ts.TotalUploads())
	}

	// 9. Index serves HTML
	req = httptest.NewRequest(http.MethodGet, "/", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	bodyBytes, _ := io.ReadAll(rec.Body)
	if rec.Code != http.StatusOK || !strings.Contains(string(bodyBytes), "Kindle 无线快传") {
		t.Fatalf("index HTML invalid: code=%d", rec.Code)
	}
}

func TestResolvePhotosDirInheritsLocalssConfig(t *testing.T) {
	tmp := t.TempDir()
	custom := filepath.Join(tmp, "wallpaper")
	_ = os.MkdirAll(custom, 0755)
	cfgPath := filepath.Join(tmp, "config.json")
	_ = os.WriteFile(cfgPath, []byte(`{"images_dir":"`+custom+`"}`), 0644)

	if got := ResolvePhotosDir(cfgPath, filepath.Join(tmp, "screensavers")); got != custom {
		t.Fatalf("got %q, want %q", got, custom)
	}
	if got := ResolvePhotosDir(filepath.Join(tmp, "missing.json"), filepath.Join(tmp, "screensavers")); got != filepath.Join(tmp, "screensavers") {
		t.Fatalf("expected fallback default dir, got %q", got)
	}
}

func TestUploadRejectsCrossSiteBrowserRequests(t *testing.T) {
	ts, root := setupTestServer(t)
	h := ts.handler()

	buildUpload := func(origin, referer string) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		fw, _ := mw.CreateFormFile("file", "book.txt")
		_, _ = fw.Write([]byte("hello"))
		_ = mw.Close()
		r := httptest.NewRequest(http.MethodPost, "http://kindle.local:8898/api/upload?path=documents", &buf)
		r.Host = "kindle.local:8898"
		r.Header.Set("Content-Type", mw.FormDataContentType())
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		if referer != "" {
			r.Header.Set("Referer", referer)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}

	// Cross-site Origin, hostile Referer, and same-site-but-wrong-scheme/host must all be rejected.
	for _, tc := range []struct{ origin, referer string }{
		{"https://evil.example", ""},
		{"null", ""},
		{"", "https://evil.example/page"},
		{"", "http://kindle.local:8898.evil.example/"},
	} {
		w := buildUpload(tc.origin, tc.referer)
		if w.Code != http.StatusForbidden {
			t.Fatalf("origin=%q referer=%q: expected 403, got %d %s", tc.origin, tc.referer, w.Code, w.Body.String())
		}
	}
	if _, err := os.Stat(filepath.Join(root, "documents", "book.txt")); !os.IsNotExist(err) {
		t.Fatalf("cross-site upload must not write a file, stat err=%v", err)
	}

	// Same-origin browser upload and header-less client (curl) both go through.
	for _, tc := range []struct{ origin, referer string }{
		{"http://kindle.local:8898", ""},
		{"", "http://kindle.local:8898/"},
		{"", ""},
	} {
		w := buildUpload(tc.origin, tc.referer)
		if w.Code != http.StatusOK {
			t.Fatalf("origin=%q referer=%q: expected 200, got %d %s", tc.origin, tc.referer, w.Code, w.Body.String())
		}
	}
}

func TestWritesRejectForeignHostHeader(t *testing.T) {
	ts, root := setupTestServer(t)
	ts.host = "192.168.1.50:8898"
	h := ts.handler()

	postJSON := func(host, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		r.Host = host
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}

	// DNS rebinding: attacker hostname resolves to the Kindle IP, so Origin is self-consistent
	// with the forged Host; only the advertised host check catches it.
	for _, path := range []string{"/api/mkdir", "/api/rename", "/api/delete"} {
		body := `{"path":"documents","name":"x"}`
		if path == "/api/rename" {
			body = `{"path":"documents/a.txt","newName":"b.txt"}`
		} else if path == "/api/delete" {
			body = `{"path":"documents/a.txt"}`
		}
		if w := postJSON("evil.example:8898", path, body); w.Code != http.StatusForbidden {
			t.Fatalf("%s with foreign host: expected 403, got %d %s", path, w.Code, w.Body.String())
		}
	}
	if _, err := os.Stat(filepath.Join(root, "documents", "x")); !os.IsNotExist(err) {
		t.Fatalf("rebound host must not create anything, stat err=%v", err)
	}

	// Upload path is covered by requireSameOrigin directly.
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("file", "book.txt")
	_, _ = fw.Write([]byte("hello"))
	_ = mw.Close()
	r := httptest.NewRequest(http.MethodPost, "/api/upload?path=documents", &buf)
	r.Host = "evil.example:8898"
	r.Header.Set("Content-Type", mw.FormDataContentType())
	r.Header.Set("Origin", "http://evil.example:8898")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Fatalf("upload with foreign host: expected 403, got %d %s", w.Code, w.Body.String())
	}

	// Advertised host keeps working as before.
	if w := postJSON("192.168.1.50:8898", "/api/mkdir", `{"path":"documents","name":"ok"}`); w.Code != http.StatusOK {
		t.Fatalf("mkdir with advertised host failed: %d %s", w.Code, w.Body.String())
	}
}

func TestGetDNSRebindingPairAuthAndSymlinkContainment(t *testing.T) {
	ts, root := setupTestServer(t)
	ts.host = "192.168.1.50:8898"
	ts.pairToken = "0123456789abcdef"
	h := ts.handler()

	// 1. GET /api/list with foreign Host must be rejected (DNS rebinding guard on GET)
	req := httptest.NewRequest(http.MethodGet, "http://192.168.1.50:8898/api/list?path=documents", nil)
	req.Host = "evil.example:8898"
	req.Header.Set("X-Inkapps-Token", ts.pairToken)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on foreign Host GET /api/list, got %d", rec.Code)
	}

	// 2. Missing pair token must be rejected
	reqNoTok := httptest.NewRequest(http.MethodGet, "http://192.168.1.50:8898/api/list?path=documents", nil)
	reqNoTok.Host = ts.host
	recNoTok := httptest.NewRecorder()
	h.ServeHTTP(recNoTok, reqNoTok)
	if recNoTok.Code != http.StatusForbidden {
		t.Fatalf("expected 403 without pair token, got %d", recNoTok.Code)
	}

	// 3. Pair via /?k=<token> -> 303 + HttpOnly cookie -> authenticated GET succeeds with security headers
	reqPair := httptest.NewRequest(http.MethodGet, "http://192.168.1.50:8898/?k="+ts.pairToken, nil)
	reqPair.Host = ts.host
	recPair := httptest.NewRecorder()
	h.ServeHTTP(recPair, reqPair)
	if recPair.Code != http.StatusSeeOther {
		t.Fatalf("expected 303 redirect on pair, got %d", recPair.Code)
	}
	cookies := recPair.Result().Cookies()
	if len(cookies) != 1 || !cookies[0].HttpOnly {
		t.Fatalf("expected HttpOnly pairing cookie, got %+v", cookies)
	}

	reqOK := httptest.NewRequest(http.MethodGet, "http://192.168.1.50:8898/api/list?path=documents", nil)
	reqOK.Host = ts.host
	reqOK.AddCookie(cookies[0])
	recOK := httptest.NewRecorder()
	h.ServeHTTP(recOK, reqOK)
	if recOK.Code != http.StatusOK || recOK.Header().Get("X-Frame-Options") != "DENY" {
		t.Fatalf("expected 200 + X-Frame-Options: DENY, got code=%d hdr=%q", recOK.Code, recOK.Header().Get("X-Frame-Options"))
	}

	// 4. Symlink escaping rootDir must be blocked
	outside := t.TempDir()
	secretFile := filepath.Join(outside, "secret.txt")
	_ = os.WriteFile(secretFile, []byte("topsecret"), 0644)
	linkPath := filepath.Join(root, "documents", "escape.txt")
	if err := os.Symlink(secretFile, linkPath); err == nil {
		reqSym := httptest.NewRequest(http.MethodGet, "http://192.168.1.50:8898/api/download?path=documents/escape.txt", nil)
		reqSym.Host = ts.host
		reqSym.AddCookie(cookies[0])
		recSym := httptest.NewRecorder()
		h.ServeHTTP(recSym, reqSym)
		if recSym.Code != http.StatusForbidden {
			t.Fatalf("expected 403 on symlink escape, got %d", recSym.Code)
		}
	}

	// 5. ResolvePhotosDir rejects path outside root
	outsideDir := t.TempDir()
	cfgPath := filepath.Join(root, "localss.json")
	_ = os.WriteFile(cfgPath, []byte(`{"images_dir":"`+outsideDir+`"}`), 0644)
	defPhotos := filepath.Join(root, "screensavers")
	if got := ResolvePhotosDir(cfgPath, defPhotos); got != defPhotos {
		t.Fatalf("ResolvePhotosDir must reject outside path, got %q want %q", got, defPhotos)
	}
}
