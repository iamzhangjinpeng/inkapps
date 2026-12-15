package screensaver

import (
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"math"
	"os"

	xdraw "golang.org/x/image/draw"
)

const (
	FitFill    = "fill"    // scale and center-crop to fill the entire display
	FitContain = "contain" // scale to fit completely inside the display with white margins

	maxImageSide   = 8192
	maxImagePixels = 12_000_000 // ~12MP cap to prevent OOM on 512MB Kindle RAM
)

// DecodeImageFile validates image dimensions via DecodeConfig before decoding PNG/JPEG.
func DecodeImageFile(path string) (image.Image, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	cfg, _, err := image.DecodeConfig(f)
	if err != nil {
		return nil, err
	}
	if cfg.Width <= 0 || cfg.Height <= 0 {
		return nil, fmt.Errorf("invalid image dimensions %dx%d", cfg.Width, cfg.Height)
	}
	if cfg.Width > maxImageSide || cfg.Height > maxImageSide || int64(cfg.Width)*int64(cfg.Height) > maxImagePixels {
		return nil, fmt.Errorf("image too large (%dx%d) for Kindle memory", cfg.Width, cfg.Height)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}

	img, _, err := image.Decode(f)
	if err != nil {
		return nil, err
	}
	return img, nil
}

// RenderImageToGray scales src into a dstW x dstH 8-bit grayscale image optimized for 300ppi e-ink.
// When dither is true, applies 16-level Floyd-Steinberg dithering to prevent grayscale banding.
func RenderImageToGray(src image.Image, dstW, dstH int, fitMode string, dither bool) *image.Gray {
	if dstW <= 0 {
		dstW = 1072
	}
	if dstH <= 0 {
		dstH = 1448
	}

	sb := src.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	if sw <= 0 || sh <= 0 {
		out := image.NewGray(image.Rect(0, 0, dstW, dstH))
		for i := range out.Pix {
			out.Pix[i] = 0xFF
		}
		return out
	}

	rgba := image.NewRGBA(image.Rect(0, 0, dstW, dstH))
	// White canvas background for contain mode or transparent PNGs
	for i := 0; i < len(rgba.Pix); i += 4 {
		rgba.Pix[i] = 0xFF
		rgba.Pix[i+1] = 0xFF
		rgba.Pix[i+2] = 0xFF
		rgba.Pix[i+3] = 0xFF
	}

	var srcRect image.Rectangle
	var dstRect image.Rectangle

	srcAspect := float64(sw) / float64(sh)
	dstAspect := float64(dstW) / float64(dstH)

	if fitMode == FitContain {
		srcRect = sb
		var rw, rh int
		if srcAspect > dstAspect {
			rw = dstW
			rh = max(1, int(math.Round(float64(dstW)/srcAspect)))
		} else {
			rh = dstH
			rw = max(1, int(math.Round(float64(dstH)*srcAspect)))
		}
		ox := (dstW - rw) / 2
		oy := (dstH - rh) / 2
		dstRect = image.Rect(ox, oy, ox+rw, oy+rh)
	} else {
		// FitFill: center-crop source to match target aspect ratio, then scale to full screen.
		dstRect = image.Rect(0, 0, dstW, dstH)
		if srcAspect > dstAspect {
			cropW := max(1, int(math.Round(float64(sh)*dstAspect)))
			if cropW > sw {
				cropW = sw
			}
			cx := sb.Min.X + (sw-cropW)/2
			srcRect = image.Rect(cx, sb.Min.Y, cx+cropW, sb.Max.Y)
		} else {
			cropH := max(1, int(math.Round(float64(sw)/dstAspect)))
			if cropH > sh {
				cropH = sh
			}
			cy := sb.Min.Y + (sh-cropH)/2
			srcRect = image.Rect(sb.Min.X, cy, sb.Max.X, cy+cropH)
		}
	}

	xdraw.BiLinear.Scale(rgba, dstRect, src, srcRect, xdraw.Over, nil)

	gray := image.NewGray(image.Rect(0, 0, dstW, dstH))
	for y := 0; y < dstH; y++ {
		rOff := y * rgba.Stride
		gOff := y * gray.Stride
		for x := 0; x < dstW; x++ {
			p := rOff + x*4
			r := uint32(rgba.Pix[p])
			g := uint32(rgba.Pix[p+1])
			b := uint32(rgba.Pix[p+2])
			// ITU-R BT.601 luma
			gray.Pix[gOff+x] = uint8((299*r + 587*g + 114*b + 500) / 1000)
		}
	}

	if dither {
		Dither16(gray)
	}
	return gray
}

// Dither16 applies in-place Floyd-Steinberg error diffusion quantized to 16 e-ink grayscale levels (0, 17, ..., 255).
func Dither16(img *image.Gray) {
	w := img.Bounds().Dx()
	h := img.Bounds().Dy()
	if w <= 0 || h <= 0 {
		return
	}

	cur := make([]float32, w)
	next := make([]float32, w)

	for y := 0; y < h; y++ {
		off := y * img.Stride
		for x := 0; x < w; x++ {
			cur[x] = float32(img.Pix[off+x]) + next[x]
			next[x] = 0
		}
		for x := 0; x < w; x++ {
			oldVal := cur[x]
			if oldVal < 0 {
				oldVal = 0
			} else if oldVal > 255 {
				oldVal = 255
			}
			// Quantize to 16 levels: 0, 17, 34, ..., 255
			level := int(oldVal/17.0 + 0.5)
			if level < 0 {
				level = 0
			} else if level > 15 {
				level = 15
			}
			newVal := float32(level * 17)
			img.Pix[off+x] = uint8(level * 17)

			err := oldVal - newVal
			if x+1 < w {
				cur[x+1] += err * (7.0 / 16.0)
			}
			if y+1 < h {
				if x > 0 {
					next[x-1] += err * (3.0 / 16.0)
				}
				next[x] += err * (5.0 / 16.0)
				if x+1 < w {
					next[x+1] += err * (1.0 / 16.0)
				}
			}
		}
	}
}

// Rotate90CW rotates a grayscale image 90 degrees clockwise.
// Used when the Kindle framebuffer is in landscape so portrait screensavers stay upright.
func Rotate90CW(src *image.Gray) *image.Gray {
	sw := src.Bounds().Dx()
	sh := src.Bounds().Dy()
	dst := image.NewGray(image.Rect(0, 0, sh, sw))
	for y := 0; y < sh; y++ {
		sOff := y * src.Stride
		dstX := sh - 1 - y
		for x := 0; x < sw; x++ {
			dst.Pix[x*dst.Stride+dstX] = src.Pix[sOff+x]
		}
	}
	return dst
}
