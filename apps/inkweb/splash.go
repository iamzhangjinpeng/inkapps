package main

import (
	"bytes"
	_ "embed"
	"fmt"
	"image"
	"image/png"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/iamzhangjinpeng/inkapps/pkg/ui"
)

//go:embed reading.png
var readingArtPNG []byte

var (
	readingArtOnce sync.Once
	readingArtImg  image.Image
)

func getReadingArt() image.Image {
	readingArtOnce.Do(func() {
		if im, err := png.Decode(bytes.NewReader(readingArtPNG)); err == nil {
			readingArtImg = im
		}
	})
	return readingArtImg
}

func drawPixelArtNearest(dst *image.Gray, src image.Image, x0, y0, dstW, dstH int) {
	if src == nil || dstW <= 0 || dstH <= 0 {
		return
	}
	sb := src.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	if sw <= 0 || sh <= 0 {
		return
	}
	b := dst.Bounds()
	for dy := 0; dy < dstH; dy++ {
		sy := sb.Min.Y + dy*sh/dstH
		py := y0 + dy
		if py < b.Min.Y || py >= b.Max.Y {
			continue
		}
		for dx := 0; dx < dstW; dx++ {
			px := x0 + dx
			if px < b.Min.X || px >= b.Max.X {
				continue
			}
			sx := sb.Min.X + dx*sw/dstW
			r, g, bl, a := src.At(sx, sy).RGBA()
			if a < 0x8000 {
				continue
			}
			luma := (299*r + 587*g + 114*bl) / 1000 >> 8
			dst.SetGray(px, py, colorGray(uint8(luma)))
		}
	}
}

func buildSplashImage(fb *ui.FontBook, w, h int, title, sub string) *image.Gray {
	c := ui.NewCanvas(w, h, grayWhite)
	sc := func(dp int) int {
		v := dp * w / 480
		if v < 1 && dp > 0 {
			return 1
		}
		return v
	}

	artW := sc(144)
	artH := sc(90)
	gap := sc(25)
	titleFace := ui.MustFace(fb, ui.FontSans, sc(18))
	subFace := ui.MustFace(fb, ui.FontSans, sc(12))
	titleH := titleFace.Metrics().Height.Ceil()
	subH := subFace.Metrics().Height.Ceil()

	totalH := artH + gap + titleH
	if sub != "" {
		totalH += sc(10) + subH
	}
	topY := (h - totalH) / 2
	if topY < sc(40) {
		topY = sc(40)
	}

	artX := (w - artW) / 2
	drawPixelArtNearest(c.Img, getReadingArt(), artX, topY, artW, artH)

	titleY := topY + artH + gap
	tw := ui.MeasureString(titleFace, title)
	c.DrawText(titleFace, title, (w-tw)/2, titleY, grayBlack, 2)

	if sub != "" {
		subY := titleY + titleH + sc(10)
		sw := ui.MeasureString(subFace, sub)
		c.DrawText(subFace, sub, (w-sw)/2, subY, grayMuted, 0)
	}
	return c.Img
}

func renderSplashToX11(x11 *X11Client, fb *ui.FontBook, wid, gc uint32, title, sub string) error {
	img := buildSplashImage(fb, int(x11.screenW), int(x11.screenH), title, sub)
	return x11.PutGrayImage(wid, gc, img)
}

// runSplash 在启动加载或退出恢复期间显示全屏白底黑字提示（复用像素风阅读插画）。
// 先离屏加载字体并绘制首帧，再 MapWindow + PutGrayImage + Sync 并写 readyFile，消除中间白屏空档。
func runSplash(title, sub, readyFile string) {
	log.SetOutput(os.Stderr)
	log.SetFlags(log.Ldate | log.Ltime)
	log.SetPrefix("[splash] ")

	if title == "" {
		title = "正在安全返回 Kindle 书架…"
	}
	if sub == "" {
		sub = "正在恢复书架与系统服务，请稍候"
	}

	fb, err := ui.LoadSystemFonts()
	if err != nil {
		log.Printf("load fonts failed: %v", err)
		return
	}
	defer fb.Close()

	x11, err := dialX11()
	if err != nil {
		log.Printf("dial X11 failed: %v", err)
		return
	}
	defer x11.Close()

	curImg := buildSplashImage(fb, int(x11.screenW), int(x11.screenH), title, sub+"…")

	wid, err := x11.CreateOverlayWindow(0, 0, x11.screenW, x11.screenH)
	if err != nil {
		log.Printf("create splash window failed: %v", err)
		return
	}
	gc, err := x11.CreateGC(wid)
	if err != nil {
		log.Printf("create splash gc failed: %v", err)
		return
	}
	if err := x11.MapWindow(wid); err != nil {
		return
	}
	_ = x11.ConfigureAndRaise(wid, 0, 0, x11.screenW, x11.screenH)
	_ = x11.PutGrayImage(wid, gc, curImg)
	_ = x11.Sync()

	if readyFile != "" {
		_ = os.WriteFile(readyFile, []byte("1\n"), 0o644)
	}

	exposeCh := make(chan struct{}, 1)
	go func() {
		for {
			ev, err := x11.ReadEvent()
			if err != nil {
				return
			}
			if ev.Type == x11EventExpose {
				select {
				case exposeCh <- struct{}{}:
				default:
				}
			}
		}
	}()

	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)

	start := time.Now()
	raiseTicker := time.NewTicker(400 * time.Millisecond)
	defer raiseTicker.Stop()
	drawTicker := time.NewTicker(3 * time.Second)
	defer drawTicker.Stop()
	maxTimer := time.NewTimer(25 * time.Second)
	defer maxTimer.Stop()

	for {
		select {
		case <-sigCh:
			_ = x11.UnmapWindow(wid)
			_ = x11.Close()
			return
		case <-maxTimer.C:
			_ = x11.UnmapWindow(wid)
			_ = x11.Close()
			return
		case <-exposeCh:
			_ = x11.PutGrayImage(wid, gc, curImg)
		case <-raiseTicker.C:
			_ = x11.RaiseWindow(wid)
		case <-drawTicker.C:
			sec := int(time.Since(start).Seconds())
			curImg = buildSplashImage(fb, int(x11.screenW), int(x11.screenH), title, fmt.Sprintf("%s（%ds）…", sub, sec))
			_ = x11.RaiseWindow(wid)
			_ = x11.PutGrayImage(wid, gc, curImg)
		}
	}
}

func stopStartupSplash(runDir string) {
	splashMu.Lock()
	mode := activeSplash.mode
	splashMu.Unlock()
	if mode != "" && mode != "start" {
		return
	}
	if mode == "" {
		modeBytes, err := os.ReadFile(filepath.Join(runDir, "splash.mode"))
		if err != nil || strings.TrimSpace(string(modeBytes)) != "start" {
			return
		}
	}
	stopSplashProcess(runDir)
}

func isSplashPID(pid int) bool {
	if pid <= 1 {
		return false
	}
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
	if err != nil {
		return false
	}
	return strings.Contains(string(b), "-splash")
}

func stopSplashProcess(runDir string) {
	splashMu.Lock()
	cmd := activeSplash.cmd
	done := activeSplash.done
	activeSplash.cmd = nil
	activeSplash.done = nil
	activeSplash.mode = ""
	splashMu.Unlock()

	if cmd != nil && cmd.Process != nil {
		select {
		case <-done:
			// Already exited and reaped; never signal PID.
		default:
			_ = cmd.Process.Signal(syscall.SIGTERM)
			select {
			case <-done:
			case <-time.After(150 * time.Millisecond):
				_ = cmd.Process.Kill()
				select {
				case <-done:
				case <-time.After(150 * time.Millisecond):
				}
			}
		}
	} else if pidBytes, err := os.ReadFile(filepath.Join(runDir, "splash.pid")); err == nil {
		if pid, err := strconv.Atoi(strings.TrimSpace(string(pidBytes))); err == nil && isSplashPID(pid) {
			_ = syscall.Kill(pid, syscall.SIGTERM)
			time.Sleep(150 * time.Millisecond)
			if isSplashPID(pid) {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		}
	}
	_ = os.Remove(filepath.Join(runDir, "splash.pid"))
	_ = os.Remove(filepath.Join(runDir, "splash.ready"))
	_ = os.Remove(filepath.Join(runDir, "splash.mode"))
}
