package main

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/iamzhangjinpeng/inkapps/pkg/ui"
)

func makeValidOneJPEG(t *testing.T, w, h int, trailing []byte) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{
				R: uint8((x * 255) / maxInt(1, w)),
				G: uint8((y * 255) / maxInt(1, h)),
				B: uint8((x ^ y) & 0xFF),
				A: 255,
			})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	return append(buf.Bytes(), trailing...)
}

func TestParseOneDetailAndBylineHandling(t *testing.T) {
	// 1. Standard Chinese quote with trailing "by 作者" and fullwidth credit separator
	m, err := parseOneDetail(map[string]any{
		"hp_makettime": "2026-12-25 06:00:00",
		"hp_img_url":   "http://image.wufazhuce.com/abc123",
		"hp_content":   "把每一个寻常的日子，都过成值得珍藏的一页。 by 韩寒",
		"hp_author":    "摄影＆张三作品",
		"hp_title":     "VOL.5183",
		"hpcontent_id": "9999",
	})
	if err != nil {
		t.Fatalf("parseOneDetail failed: %v", err)
	}
	if m.Date != "20261225" || m.Vol != "5183" {
		t.Errorf("unexpected date/vol: %+v", m)
	}
	if m.Quote != "把每一个寻常的日子，都过成值得珍藏的一页。" || m.Author != "韩寒" {
		t.Errorf("unexpected quote=%q author=%q", m.Quote, m.Author)
	}
	if m.Category != "摄影" || m.ImageAuthor != "张三" {
		t.Errorf("unexpected category=%q imageAuthor=%q", m.Category, m.ImageAuthor)
	}

	// 2. English prose containing "by" must NOT be mis-split!
	eng, err := parseOneDetail(map[string]any{
		"hp_makettime": "2026-12-25 06:00:00",
		"hp_img_url":   "http://image.wufazhuce.com/abc123",
		"hp_content":   "Walking by the sea",
		"hp_author":    "Photo & Alice",
	})
	if err != nil {
		t.Fatalf("parseOneDetail English failed: %v", err)
	}
	if eng.Quote != "Walking by the sea" {
		t.Errorf("English quote was mis-split: got %q", eng.Quote)
	}
	if eng.Author != "" {
		t.Errorf("expected empty author for plain English sentence, got %q", eng.Author)
	}

	// 3. Punctuated English quote with explicit capitalized author byline splits cleanly
	engBy, err := parseOneDetail(map[string]any{
		"hp_makettime": "2026-12-25 06:00:00",
		"hp_img_url":   "http://image.wufazhuce.com/abc123",
		"hp_content":   "Walking by the sea. by Jane Doe",
	})
	if err != nil {
		t.Fatalf("parseOneDetail punctuated English failed: %v", err)
	}
	if engBy.Quote != "Walking by the sea." || engBy.Author != "Jane Doe" {
		t.Errorf("unexpected punctuated split: quote=%q author=%q", engBy.Quote, engBy.Author)
	}
}

func TestNormalizeImageURL(t *testing.T) {
	got, err := normalizeImageURL("//image.wufazhuce.com/foo/bar?old=1#frag", 1080)
	if err != nil {
		t.Fatalf("normalizeImageURL failed: %v", err)
	}
	want := "http://image.wufazhuce.com/foo/bar?imageMogr2/thumbnail/1080x/format/jpg"
	if got != want {
		t.Errorf("normalizeImageURL = %q, want %q", got, want)
	}

	if _, err := normalizeImageURL("https://evil.example.com/x.jpg", 1080); err == nil {
		t.Errorf("expected disallowed host to fail")
	}
	if _, err := normalizeImageURL("", 1080); err == nil {
		t.Errorf("expected empty URL to fail")
	}
}

func TestValidateJPEGBytesTrailingPadding(t *testing.T) {
	padded := makeValidOneJPEG(t, 128, 128, []byte{0x00, 0x00, 0xAA, 0xBB})
	if err := validateJPEGBytes(padded); err != nil {
		t.Fatalf("expected padded JPEG to pass: %v", err)
	}
}

func TestEnsureTodayCacheForceAndMissingMetaRecovery(t *testing.T) {
	// Empty dataDir must return early without hitting network
	emptyStore := NewOneStore("")
	if _, _, _, err := emptyStore.EnsureToday(context.Background(), false, time.Second); err == nil {
		t.Errorf("expected error for empty cacheDir")
	}

	dir := t.TempDir()
	store := NewOneStore(dir)
	if err := os.MkdirAll(store.cacheDir, 0755); err != nil {
		t.Fatal(err)
	}

	today := TodayDateStr()
	todayImg := filepath.Join(store.cacheDir, today+".jpg")
	todayMeta := filepath.Join(store.cacheDir, today+".json")
	if err := os.WriteFile(todayImg, makeValidOneJPEG(t, 128, 128, nil), 0644); err != nil {
		t.Fatal(err)
	}

	// 1. Missing metadata: hasValidMetaFile must be false, so EnsureToday(force=false)
	// must NOT short-circuit as "今日 ONE壁纸已缓存" (with cancelled ctx it attempts fetch and falls back).
	if hasValidMetaFile(todayMeta) {
		t.Fatalf("expected missing meta file to be invalid")
	}
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _, statusMsg, err := store.EnsureToday(canceledCtx, false, time.Second)
	if err == nil || statusMsg == "今日 ONE壁纸已缓存" {
		t.Errorf("expected missing meta to bypass cache hit and attempt fetch, got status=%q err=%v", statusMsg, err)
	}

	// 2. Write valid metadata: EnsureToday(force=false) must return cached immediately without network.
	metaBytes, _ := json.Marshal(OneMeta{Date: today, Quote: "测试金句", Category: "摄影"})
	if err := os.WriteFile(todayMeta, metaBytes, 0644); err != nil {
		t.Fatal(err)
	}
	p, m, msg, err := store.EnsureToday(canceledCtx, false, time.Second)
	if err != nil || p != todayImg || m == nil || m.Quote != "测试金句" || msg != "今日 ONE壁纸已缓存" {
		t.Fatalf("expected valid cache hit, got path=%q meta=%+v msg=%q err=%v", p, m, msg, err)
	}

	// 3. EnsureToday(force=true) MUST NOT short-circuit to cached file even when today's cache is valid.
	_, _, msgForce, errForce := store.EnsureToday(canceledCtx, true, time.Second)
	if errForce == nil || msgForce == "今日 ONE壁纸已缓存" {
		t.Errorf("expected force=true to bypass cache, got msg=%q err=%v", msgForce, errForce)
	}
}

func TestRenderOneWallpaperAndCopyGrayAtNegativeX(t *testing.T) {
	// Verify copyGrayAt safely handles negative dstX without panicking
	dst := image.NewGray(image.Rect(0, 0, 20, 20))
	src := image.NewGray(image.Rect(0, 0, 10, 10))
	for i := range src.Pix {
		src.Pix[i] = 0x55
	}
	copyGrayAt(dst, src, -4, 2)
	if got := dst.GrayAt(0, 2).Y; got != 0x55 {
		t.Errorf("expected copied pixel 0x55 at (0,2), got 0x%02x", got)
	}
	if got := dst.GrayAt(6, 2).Y; got != 0x00 {
		t.Errorf("expected untouched pixel 0x00 at (6,2), got 0x%02x", got)
	}

	fb, err := ui.LoadSystemFonts()
	if err != nil {
		t.Skipf("system fonts unavailable: %v", err)
	}
	defer fb.Close()

	photo := image.NewGray(image.Rect(0, 0, 200, 150))
	for i := range photo.Pix {
		photo.Pix[i] = 0x90
	}
	meta := &OneMeta{
		Date:        "20261225",
		Vol:         "5183",
		Quote:       "把每一个寻常的日子，都过成值得珍藏的一页。",
		Author:      "ONE · 一个",
		Category:    "摄影",
		ImageAuthor: "Test",
	}
	for _, st := range []string{StyleFullscreen, StyleCard, StylePoster} {
		for _, ct := range []string{ContrastHigh, ContrastClassic} {
			for _, cr := range []string{CornerRound, CornerSquare} {
				out := RenderOneWallpaper(fb, photo, meta, 536, 724, st, ct, cr)
				if out == nil || out.Bounds().Dx() != 536 || out.Bounds().Dy() != 724 {
					t.Fatalf("RenderOneWallpaper(%s,%s,%s) invalid bounds", st, ct, cr)
				}
			}
		}
	}
}
