package screensaver

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func TestDither16QuantizesTo16Levels(t *testing.T) {
	img := image.NewGray(image.Rect(0, 0, 64, 32))
	for y := 0; y < 32; y++ {
		for x := 0; x < 64; x++ {
			img.SetGray(x, y, color.Gray{Y: uint8((x * 4) % 256)})
		}
	}

	Dither16(img)

	for i, px := range img.Pix {
		if px%17 != 0 {
			t.Fatalf("pixel %d has non-16-level gray value %d", i, px)
		}
	}
}

func TestRotate90CW(t *testing.T) {
	src := image.NewGray(image.Rect(0, 0, 3, 2))
	// Row 0: [10, 20, 30]
	// Row 1: [40, 50, 60]
	src.SetGray(0, 0, color.Gray{Y: 10})
	src.SetGray(1, 0, color.Gray{Y: 20})
	src.SetGray(2, 0, color.Gray{Y: 30})
	src.SetGray(0, 1, color.Gray{Y: 40})
	src.SetGray(1, 1, color.Gray{Y: 50})
	src.SetGray(2, 1, color.Gray{Y: 60})

	rot := Rotate90CW(src)
	if rot.Bounds().Dx() != 2 || rot.Bounds().Dy() != 3 {
		t.Fatalf("unexpected rotated bounds: %v", rot.Bounds())
	}
	// Expected rotated (2x3):
	// (0,0)=40, (1,0)=10
	// (0,1)=50, (1,1)=20
	// (0,2)=60, (1,2)=30
	want := [3][2]uint8{{40, 10}, {50, 20}, {60, 30}}
	for y := 0; y < 3; y++ {
		for x := 0; x < 2; x++ {
			if got := rot.GrayAt(x, y).Y; got != want[y][x] {
				t.Fatalf("rot(%d,%d) = %d, want %d", x, y, got, want[y][x])
			}
		}
	}
}

func TestRenderImageToGrayFitModes(t *testing.T) {
	// Wide black rectangle (100x20) rendered into square (100x100)
	src := image.NewGray(image.Rect(0, 0, 100, 20))
	for i := range src.Pix {
		src.Pix[i] = 0
	}

	// FitContain should preserve white top/bottom letterbox margins
	contained := RenderImageToGray(src, 100, 100, FitContain, false)
	if got := contained.GrayAt(50, 5).Y; got != 0xFF {
		t.Fatalf("FitContain top margin expected white (255), got %d", got)
	}
	if got := contained.GrayAt(50, 50).Y; got != 0 {
		t.Fatalf("FitContain center expected black (0), got %d", got)
	}

	// FitFill should fill the entire target without white margins
	filled := RenderImageToGray(src, 100, 100, FitFill, true)
	if got := filled.GrayAt(50, 5).Y; got != 0 {
		t.Fatalf("FitFill top edge expected black (0), got %d", got)
	}
	if filled.Bounds().Dx() != 100 || filled.Bounds().Dy() != 100 {
		t.Fatalf("unexpected FitFill bounds: %v", filled.Bounds())
	}
}

func TestDecodeImageFileValidAndInvalid(t *testing.T) {
	tmp := t.TempDir()
	validPath := filepath.Join(tmp, "ok.png")
	f, err := os.Create(validPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, image.NewGray(image.Rect(0, 0, 16, 12))); err != nil {
		f.Close()
		t.Fatal(err)
	}
	f.Close()

	img, err := DecodeImageFile(validPath)
	if err != nil {
		t.Fatalf("DecodeImageFile valid PNG failed: %v", err)
	}
	if img.Bounds().Dx() != 16 || img.Bounds().Dy() != 12 {
		t.Fatalf("unexpected decoded bounds: %v", img.Bounds())
	}

	badPath := filepath.Join(tmp, "corrupt.png")
	if err := os.WriteFile(badPath, []byte("not-an-image"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := DecodeImageFile(badPath); err == nil {
		t.Fatalf("expected error for corrupt image file")
	}
}

func TestDither16AndRotate90CWSubImage(t *testing.T) {
	parent := image.NewGray(image.Rect(0, 0, 20, 20))
	for y := 0; y < 20; y++ {
		for x := 0; x < 20; x++ {
			parent.SetGray(x, y, color.Gray{Y: uint8((x*7 + y*13) % 256)})
		}
	}
	sub := parent.SubImage(image.Rect(4, 5, 12, 11)).(*image.Gray)
	Dither16(sub)
	for y := 5; y < 11; y++ {
		for x := 4; x < 12; x++ {
			if px := sub.GrayAt(x, y).Y; px%17 != 0 {
				t.Fatalf("sub(%d,%d) not quantized to 16 levels: %d", x, y, px)
			}
		}
	}

	rot := Rotate90CW(sub)
	if rot.Bounds().Dx() != 6 || rot.Bounds().Dy() != 8 {
		t.Fatalf("unexpected rotated sub-image bounds: %v", rot.Bounds())
	}
	// Top-left of sub (4,5) rotates to (sh-1, 0) = (5, 0)
	if got, want := rot.GrayAt(5, 0).Y, sub.GrayAt(4, 5).Y; got != want {
		t.Fatalf("rot(5,0) = %d, want %d", got, want)
	}
}
