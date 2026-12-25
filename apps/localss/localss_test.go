package main

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/iamzhangjinpeng/inkapps/pkg/screensaver"
	"github.com/iamzhangjinpeng/inkapps/pkg/ui"
)

func writeTestPNG(t *testing.T, path string, w, h int, shade uint8) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	img := image.NewGray(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetGray(x, y, color.Gray{Y: shade})
		}
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}

func TestConfigPersistence(t *testing.T) {
	dataDir := t.TempDir()
	imgDir1 := filepath.Join(t.TempDir(), "pics1")
	imgDir2 := filepath.Join(t.TempDir(), "pics2")

	s := NewImageStore(dataDir, imgDir1)
	if s.Order() != OrderShuffle || s.Fit() != screensaver.FitFill || !s.Dither() || s.ImagesDir() != imgDir1 {
		t.Fatalf("unexpected defaults: order=%q fit=%q dither=%v dir=%q", s.Order(), s.Fit(), s.Dither(), s.ImagesDir())
	}

	s.SetOrder(OrderSequential)
	s.SetFit(screensaver.FitContain)
	s.SetDither(false)
	s.SetImagesDir(imgDir2)

	reloaded := NewImageStore(dataDir, imgDir1)
	if reloaded.Order() != OrderSequential {
		t.Errorf("Order = %q, want %q", reloaded.Order(), OrderSequential)
	}
	if reloaded.Fit() != screensaver.FitContain {
		t.Errorf("Fit = %q, want %q", reloaded.Fit(), screensaver.FitContain)
	}
	if reloaded.Dither() {
		t.Errorf("Dither = true, want false")
	}
	if reloaded.ImagesDir() != imgDir2 {
		t.Errorf("ImagesDir = %q, want %q", reloaded.ImagesDir(), imgDir2)
	}
}

func TestDiscoverImageDirsDescendingCountSortAndScanRoot(t *testing.T) {
	root := t.TempDir()
	dataDir := t.TempDir()

	activeDir := filepath.Join(root, "active")
	fewDir := filepath.Join(root, "alpha_few")
	manyDir := filepath.Join(root, "zeta_many")
	midDir := filepath.Join(root, "beta_mid")
	emptyDir := filepath.Join(root, "empty")

	if err := os.MkdirAll(activeDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(emptyDir, 0755); err != nil {
		t.Fatal(err)
	}
	writeTestPNG(t, filepath.Join(fewDir, "1.png"), 16, 16, 100)
	writeTestPNG(t, filepath.Join(midDir, "1.png"), 16, 16, 100)
	writeTestPNG(t, filepath.Join(midDir, "2.png"), 16, 16, 120)
	writeTestPNG(t, filepath.Join(manyDir, "1.png"), 16, 16, 100)
	writeTestPNG(t, filepath.Join(manyDir, "2.png"), 16, 16, 120)
	writeTestPNG(t, filepath.Join(manyDir, "3.png"), 16, 16, 140)

	s := NewImageStore(dataDir, activeDir)
	got := s.DiscoverImageDirs(root)
	if len(got) != 4 {
		t.Fatalf("expected 4 candidates (active + 3 non-empty), got %d: %+v", len(got), got)
	}
	wantPaths := []string{activeDir, manyDir, midDir, fewDir}
	for i, want := range wantPaths {
		if got[i].Path != want {
			t.Errorf("candidate[%d] = %s (count=%d), want %s", i, got[i].Path, got[i].Count, want)
		}
	}

	if r := scanRootFor("/mnt/us/screensavers"); r != "/mnt/us" {
		t.Errorf("scanRootFor(/mnt/us/screensavers) = %q, want /mnt/us", r)
	}
	if r := scanRootFor("/tmp/custom/wallpapers"); r != "/tmp/custom" {
		t.Errorf("scanRootFor(/tmp/custom/wallpapers) = %q, want /tmp/custom", r)
	}
}

func TestRenderNextForDaemonSequentialShuffleAndCorruptSkip(t *testing.T) {
	dataDir := t.TempDir()
	imgDir := t.TempDir()

	writeTestPNG(t, filepath.Join(imgDir, "01_dark.png"), 32, 32, 0x20)
	if err := os.WriteFile(filepath.Join(imgDir, "02_corrupt.jpg"), []byte("not a valid image"), 0644); err != nil {
		t.Fatal(err)
	}
	writeTestPNG(t, filepath.Join(imgDir, "03_light.png"), 32, 32, 0xE0)

	s := NewImageStore(dataDir, imgDir)
	s.SetOrder(OrderSequential)
	s.SetDither(false)

	// 1st sequential draw -> index 0 (01_dark.png)
	img1, err := s.RenderNextForDaemon(64, 64)
	if err != nil {
		t.Fatalf("first draw failed: %v", err)
	}
	if img1.GrayAt(32, 32).Y > 0x40 {
		t.Errorf("expected dark image first, got shade 0x%02x", img1.GrayAt(32, 32).Y)
	}

	// 2nd sequential draw -> index 1 is corrupt, must skip to index 2 (03_light.png)
	img2, err := s.RenderNextForDaemon(64, 64)
	if err != nil {
		t.Fatalf("second draw failed: %v", err)
	}
	if img2.GrayAt(32, 32).Y < 0xC0 {
		t.Errorf("expected light image after skipping corrupt file, got shade 0x%02x", img2.GrayAt(32, 32).Y)
	}

	// Verify LastIndex persisted to disk as 2
	reloaded := NewImageStore(dataDir, imgDir)
	if reloaded.cfg.LastIndex != 2 {
		t.Errorf("persisted LastIndex = %d, want 2", reloaded.cfg.LastIndex)
	}

	// Shuffle mode must also succeed and skip corrupt files
	s.SetOrder(OrderShuffle)
	for i := 0; i < 6; i++ {
		img, err := s.RenderNextForDaemon(64, 64)
		if err != nil || img == nil {
			t.Fatalf("shuffle draw %d failed: %v", i, err)
		}
	}
}

func TestRenderScreenPortraitAndLandscape(t *testing.T) {
	fb, err := ui.LoadSystemFonts()
	if err != nil {
		t.Skipf("system fonts unavailable: %v", err)
	}
	defer fb.Close()

	store := NewImageStore("", "/mnt/us/very/long/custom/path/to/my/kindle/screensaver/collection")
	status := screensaver.Status{Active: true, OwnerApp: "other", OwnerName: "非常非常长的第三方屏保应用名称"}
	cands := []DirCandidate{
		{Path: "/mnt/us/screensavers", Label: "/screensavers", Count: 10},
		{Path: "/mnt/us/wallpaper", Label: "/wallpaper", Count: 5},
	}

	for _, dims := range [][2]int{{1072, 1448}, {1448, 1072}} {
		w, h := dims[0], dims[1]
		for _, mode := range []OverlayMode{OverlayNone, OverlaySettings, OverlayDirPicker} {
			layout := RenderScreen(fb, w, h, nil, "", 0, 0, store, status, mode, cands, 0, "测试提示信息")
			if layout == nil || layout.Canvas == nil || layout.Canvas.Img.Bounds().Dx() != w || layout.Canvas.Img.Bounds().Dy() != h {
				t.Fatalf("unexpected layout dimensions for %dx%d mode=%d", w, h, mode)
			}
			if mode != OverlayNone {
				if layout.PanelRect.Empty() {
					t.Errorf("expected non-empty PanelRect for %dx%d mode=%d", w, h, mode)
				}
				if layout.PanelRect.Min.Y < 0 || layout.PanelRect.Max.Y > h {
					t.Errorf("PanelRect %v overflows vertical bounds [0,%d] in %dx%d mode=%d", layout.PanelRect, h, w, h, mode)
				}
			}
		}
	}
}
