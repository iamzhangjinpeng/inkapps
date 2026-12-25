package main

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func makeValidJPEG(t *testing.T, w, h int, trailing []byte) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{
				R: uint8((x * 255) / maxInt(1, w)),
				G: uint8((y * 255) / maxInt(1, h)),
				B: uint8((x + y) % 256),
				A: 255,
			})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	data := buf.Bytes()
	if len(trailing) > 0 {
		data = append(data, trailing...)
	}
	return data
}

func TestLoadConfigLockedPreservesDefaultDither(t *testing.T) {
	dir := t.TempDir()
	// Config JSON omitting "dither" must keep Dither == true
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"style":"card"}`), 0644); err != nil {
		t.Fatal(err)
	}
	store := NewDanXiangStore(dir)
	if store.Style() != StyleCard {
		t.Errorf("Style = %q, want %q", store.Style(), StyleCard)
	}
	if !store.Dither() {
		t.Errorf("Dither = false when omitted from config.json, want true")
	}

	// Explicit false must still be respected
	store.SetDither(false)
	reloaded := NewDanXiangStore(dir)
	if reloaded.Dither() {
		t.Errorf("Dither = true after explicit SetDither(false), want false")
	}
}

func TestValidateJPEGBytesTrailingPadding(t *testing.T) {
	valid := makeValidJPEG(t, 128, 128, nil)
	if err := validateJPEGBytes(valid); err != nil {
		t.Fatalf("expected clean JPEG to pass: %v", err)
	}

	// Trailing padding bytes after FF D9 within last 64 bytes must be accepted
	padded := makeValidJPEG(t, 128, 128, []byte{0x00, 0x00, 0x00, 0x00, 0x11, 0x22})
	if err := validateJPEGBytes(padded); err != nil {
		t.Fatalf("expected JPEG with trailing padding to pass: %v", err)
	}

	// Truncated JPEG missing FF D9 must fail
	truncated := append([]byte(nil), valid[:len(valid)-4]...)
	if err := validateJPEGBytes(truncated); err == nil {
		t.Errorf("expected truncated JPEG to fail")
	}

	// Too small payload must fail
	if err := validateJPEGBytes([]byte{0xFF, 0xD8, 0xFF, 0xD9}); err == nil {
		t.Errorf("expected tiny JPEG to fail")
	}
}

func TestToGrayAndCleanCorners(t *testing.T) {
	const w, h = 591, 868
	src := image.NewGray(image.Rect(0, 0, w, h))
	for i := range src.Pix {
		src.Pix[i] = 0xFF
	}
	// Draw OWSPACE-style crop marks at x=29, y=0..29 and y=29, x=0..29 in top-left corner
	for y := 0; y <= 29; y++ {
		src.SetGray(29, y, color.Gray{Y: 0x40})
	}
	for x := 0; x <= 29; x++ {
		src.SetGray(x, 29, color.Gray{Y: 0x40})
	}
	// Draw legitimate center content that must NOT be erased
	src.SetGray(w/2, h/2, color.Gray{Y: 0x10})

	cleaned := toGrayAndCleanCorners(src)
	if got := cleaned.GrayAt(29, 10).Y; got != 0xFF {
		t.Errorf("expected top-left crop mark to be erased to 0xFF, got 0x%02x", got)
	}
	if got := cleaned.GrayAt(w/2, h/2).Y; got != 0x10 {
		t.Errorf("expected center content preserved as 0x10, got 0x%02x", got)
	}
}

func TestRenderCardWallpaper(t *testing.T) {
	cleaned := image.NewGray(image.Rect(0, 0, 591, 868))
	for i := range cleaned.Pix {
		cleaned.Pix[i] = 0x80
	}
	for _, rounded := range []bool{true, false} {
		for _, dither := range []bool{true, false} {
			out := renderCardWallpaper(cleaned, 536, 724, rounded, dither)
			if out == nil || out.Bounds().Dx() != 536 || out.Bounds().Dy() != 724 {
				t.Fatalf("unexpected output bounds for rounded=%v dither=%v", rounded, dither)
			}
			// Top-left corner outside card should remain backdrop gray (~0xEE, or dithered close to 0xEE)
			if corner := out.GrayAt(2, 2).Y; corner < 0xD0 {
				t.Errorf("expected light backdrop at (2,2), got 0x%02x", corner)
			}
		}
	}
}

func TestEnsureTodayEmptyCacheDirAndStaleTmpCleanup(t *testing.T) {
	// Empty dataDir must return early without network fetch
	emptyStore := NewDanXiangStore("")
	if _, _, _, err := emptyStore.EnsureToday(context.Background(), false, time.Second); err == nil {
		t.Errorf("expected error for empty cacheDir")
	}

	// cleanupOldImages must preserve fresh .tmp files while removing old date JPGs
	dir := t.TempDir()
	store := NewDanXiangStore(dir)
	if err := os.MkdirAll(store.cacheDir, 0755); err != nil {
		t.Fatal(err)
	}
	keep := TodayDateStr()
	oldJPG := filepath.Join(store.cacheDir, "20200101.jpg")
	freshTmp := filepath.Join(store.cacheDir, ".active.tmp")
	staleTmp := filepath.Join(store.cacheDir, ".stale.tmp")
	for _, p := range []string{oldJPG, freshTmp, staleTmp} {
		if err := os.WriteFile(p, []byte("x"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	oldTime := time.Now().Add(-10 * time.Minute)
	if err := os.Chtimes(staleTmp, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}

	store.cleanupOldImages(keep)

	if _, err := os.Stat(oldJPG); !os.IsNotExist(err) {
		t.Errorf("expected old JPG %s to be deleted", oldJPG)
	}
	if _, err := os.Stat(freshTmp); err != nil {
		t.Errorf("expected fresh .tmp file to survive cleanup: %v", err)
	}
	if _, err := os.Stat(staleTmp); !os.IsNotExist(err) {
		t.Errorf("expected stale .tmp file to be deleted")
	}
}
