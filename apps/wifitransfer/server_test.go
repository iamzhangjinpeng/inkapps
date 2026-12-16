package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSanitizeUploadFilename(t *testing.T) {
	// Reject scriptlets, traversal, and disallowed extensions
	for _, bad := range []string{"", ".", "..", "evil.sh", "../hack.sh", ".hidden.epub", "movie.mp4"} {
		if _, _, err := sanitizeUploadFilename(bad, allowedBookExts); err == nil {
			t.Errorf("expected %q to be rejected", bad)
		}
	}
	// Strip path components safely
	clean, ext, err := sanitizeUploadFilename("../../books/三体:全集.azw3", allowedBookExts)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if clean != "三体_全集.azw3" || ext != ".azw3" {
		t.Errorf("got (%q, %q), want (三体_全集.azw3, .azw3)", clean, ext)
	}
}

func makeValidPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewGray(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = uint8(i % 255)
	}
	img.SetGray(0, 0, color.Gray{Y: 0x80})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func uploadMultipart(t *testing.T, ts *TransferServer, tab, filename string, data []byte) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, err := mw.CreateFormFile("files", filename)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fw.Write(data); err != nil {
		t.Fatal(err)
	}
	mw.Close()

	req := httptest.NewRequest(http.MethodPost, "/upload?tab="+tab, &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("X-Requested-With", "XMLHttpRequest")
	rec := httptest.NewRecorder()
	ts.handleUpload(rec, req)
	return rec
}

func TestBookUploadAndDeduplication(t *testing.T) {
	booksDir := t.TempDir()
	photosDir := t.TempDir()
	ts := &TransferServer{booksDir: booksDir, photosDir: photosDir}

	rec1 := uploadMultipart(t, ts, ModeBooks, "三体.epub", []byte("fake epub content 1"))
	if rec1.Code != http.StatusOK || !strings.Contains(rec1.Body.String(), "三体.epub") {
		t.Fatalf("first upload failed: code=%d body=%s", rec1.Code, rec1.Body.String())
	}

	// Second upload with same name should auto-rename to "三体 (1).epub"
	rec2 := uploadMultipart(t, ts, ModeBooks, "三体.epub", []byte("fake epub content 2"))
	if rec2.Code != http.StatusOK || !strings.Contains(rec2.Body.String(), "三体 (1).epub") {
		t.Fatalf("second upload did not deduplicate: code=%d body=%s", rec2.Code, rec2.Body.String())
	}

	if _, err := os.Stat(filepath.Join(booksDir, "三体.epub")); err != nil {
		t.Errorf("original book missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(booksDir, "三体 (1).epub")); err != nil {
		t.Errorf("deduplicated book missing: %v", err)
	}
}

func TestPhotoUploadValidationAndSafeDelete(t *testing.T) {
	booksDir := t.TempDir()
	photosDir := t.TempDir()
	ts := &TransferServer{booksDir: booksDir, photosDir: photosDir}

	// Corrupt image must be rejected
	recBad := uploadMultipart(t, ts, ModePhotos, "corrupt.png", []byte("not a real png"))
	if !strings.Contains(recBad.Body.String(), "无效的图片文件") {
		t.Fatalf("expected corrupt image rejection, got: %s", recBad.Body.String())
	}

	// Valid PNG must succeed
	recOK := uploadMultipart(t, ts, ModePhotos, "cover.png", makeValidPNG(t, 64, 64))
	if !strings.Contains(recOK.Body.String(), "cover.png") {
		t.Fatalf("valid photo upload failed: %s", recOK.Body.String())
	}

	// Path-traversal delete attempt must be rejected
	formBad := url.Values{"name": {"../cover.png"}}
	reqDelBad := httptest.NewRequest(http.MethodPost, "/delete?tab=photos", strings.NewReader(formBad.Encode()))
	reqDelBad.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recDelBad := httptest.NewRecorder()
	ts.handleDelete(recDelBad, reqDelBad)
	if _, err := os.Stat(filepath.Join(photosDir, "cover.png")); err != nil {
		t.Errorf("photo should still exist after rejected delete")
	}

	// Valid photo delete must succeed
	formOK := url.Values{"name": {"cover.png"}}
	reqDelOK := httptest.NewRequest(http.MethodPost, "/delete?tab=photos", strings.NewReader(formOK.Encode()))
	reqDelOK.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recDelOK := httptest.NewRecorder()
	ts.handleDelete(recDelOK, reqDelOK)
	if _, err := os.Stat(filepath.Join(photosDir, "cover.png")); !os.IsNotExist(err) {
		t.Errorf("expected cover.png to be deleted")
	}
}

func TestResolvePhotosDirInheritsLocalssConfig(t *testing.T) {
	dir := t.TempDir()
	customDir := filepath.Join(dir, "my_photos")
	if err := os.MkdirAll(customDir, 0755); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(dir, "config.json")
	if err := os.WriteFile(cfgPath, []byte(`{"images_dir":"`+customDir+`"}`), 0644); err != nil {
		t.Fatal(err)
	}
	if got := ResolvePhotosDir(cfgPath, "/mnt/us/screensavers"); got != customDir {
		t.Errorf("ResolvePhotosDir = %q, want %q", got, customDir)
	}
}

func TestTargetDirSelectionAndSecurity(t *testing.T) {
	kindleRoot := t.TempDir()
	booksDir := filepath.Join(kindleRoot, "documents")
	photosDir := filepath.Join(kindleRoot, "screensavers")
	_ = os.MkdirAll(booksDir, 0755)
	_ = os.MkdirAll(photosDir, 0755)
	_ = os.MkdirAll(filepath.Join(kindleRoot, "wallpapers"), 0755)
	_ = os.MkdirAll(filepath.Join(kindleRoot, "zdroid-kpw4"), 0755)
	_ = os.MkdirAll(filepath.Join(kindleRoot, "system"), 0755)
	_ = os.MkdirAll(filepath.Join(booksDir, "科幻"), 0755)
	_ = os.MkdirAll(filepath.Join(booksDir, "Book.sh.sdr"), 0755)

	ts := &TransferServer{
		booksDir:   booksDir,
		photosDir:  photosDir,
		photosRoot: kindleRoot,
	}

	// Books dir listing includes 科幻 but excludes .sdr
	bDirs := ts.listTargetDirs(ModeBooks, "科幻")
	foundSciFi := false
	for _, d := range bDirs {
		if d.Value == "科幻" && d.Selected {
			foundSciFi = true
		}
		if strings.HasSuffix(d.Value, ".sdr") {
			t.Errorf(".sdr dir leaked into books list: %+v", d)
		}
	}
	if !foundSciFi {
		t.Errorf("expected 科幻 in books dirs, got %+v", bDirs)
	}

	// Photos dir listing includes wallpapers but excludes zdroid-kpw4 and system
	pDirs := ts.listTargetDirs(ModePhotos, "wallpapers")
	foundWall := false
	for _, d := range pDirs {
		if d.Value == "wallpapers" && d.Selected {
			foundWall = true
		}
		if d.Value == "zdroid-kpw4" || d.Value == "system" {
			t.Errorf("reserved dir leaked into photos list: %+v", d)
		}
	}
	if !foundWall {
		t.Errorf("expected wallpapers in photos dirs, got %+v", pDirs)
	}

	// Security: reject traversal and reserved system/zdroid dirs
	for _, bad := range []string{"../etc", "a/b", "system", "zdroid-kpw4", "inkapps", ".hidden"} {
		if _, _, err := ts.resolveTargetDir(ModePhotos, bad); err == nil {
			t.Errorf("expected photo dir %q to be rejected", bad)
		}
	}

	// Create subfolder via /mkdir and upload into it
	reqMk := httptest.NewRequest(http.MethodPost, "/mkdir?tab=books", strings.NewReader(url.Values{"folder": {"小说"}}.Encode()))
	reqMk.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recMk := httptest.NewRecorder()
	ts.handleMkdir(recMk, reqMk)
	if _, err := os.Stat(filepath.Join(booksDir, "小说")); err != nil {
		t.Fatalf("expected 小说 folder to be created: %v", err)
	}
}
