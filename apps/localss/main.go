package main

import (
	"flag"
	"fmt"
	"image"
	"image/png"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/iamzhangjinpeng/inkapps/pkg/epd"
	"github.com/iamzhangjinpeng/inkapps/pkg/input"
	"github.com/iamzhangjinpeng/inkapps/pkg/screensaver"
	"github.com/iamzhangjinpeng/inkapps/pkg/ui"
)

const (
	appID   = "localss"
	appName = "本地屏保"
)

func main() {
	daemonMode := flag.Bool("daemon", false, "run background screensaver daemon")
	dataDir := flag.String("data-dir", "/mnt/us/inkapps/localss", "directory for config.json")
	imagesDir := flag.String("images-dir", "/mnt/us/screensavers", "directory containing PNG/JPG screensaver images")
	fbDev := flag.String("fb", "/dev/fb0", "Linux framebuffer device")
	touchDev := flag.String("touch", "", "Linux evdev touchscreen device (auto-detect if empty)")
	idleTimeout := flag.Duration("idle-timeout", 3*time.Minute, "auto-exit interactive UI after no touch input")
	startDelay := flag.Duration("start-delay", 450*time.Millisecond, "delay before first frame so Kindle bookshelf tap animation finishes")
	previewDir := flag.String("preview-dir", "", "render sample PNGs to this directory and exit")
	previewW := flag.Int("w", 1072, "preview width (KPW4 default: 1072)")
	previewH := flag.Int("h", 1448, "preview height (KPW4 default: 1448)")
	flag.Parse()

	store := NewImageStore(*dataDir, *imagesDir)

	if *daemonMode {
		if err := screensaver.RunDaemon(appID, appName, store.RenderNextForDaemon); err != nil {
			fmt.Fprintf(os.Stderr, "localss daemon error: %v\n", err)
			os.Exit(1)
		}
		return
	}

	debug.SetGCPercent(25)
	debug.SetMemoryLimit(64 << 20)

	fb, err := ui.LoadSystemFonts()
	if err != nil {
		fmt.Fprintf(os.Stderr, "localss: font init failed: %v\n", err)
		os.Exit(1)
	}
	defer fb.Close()

	if *previewDir != "" {
		if err := runPreview(fb, *previewDir, *previewW, *previewH); err != nil {
			fmt.Fprintf(os.Stderr, "localss: preview failed: %v\n", err)
			os.Exit(1)
		}
		return
	}

	store.EnsureImagesDir()

	disp, err := epd.Open(*fbDev)
	if err != nil {
		fmt.Fprintf(os.Stderr, "localss: display init failed: %v\n", err)
		os.Exit(1)
	}
	defer disp.Close()

	touch, err := input.OpenTouch(*touchDev, disp.Width(), disp.Height())
	if err != nil {
		fmt.Fprintf(os.Stderr, "localss: touch init failed: %v\n", err)
		os.Exit(1)
	}
	defer touch.Close()

	powerCh, closePower := input.WatchPowerKey()
	defer closePower()

	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)

	if *startDelay > 0 {
		time.Sleep(*startDelay)
	}

	images := store.ScanImages()
	curIdx := 0
	var curPreview *image.Gray
	var curName string

	loadCurrentPreview := func() {
		if len(images) == 0 {
			curPreview = nil
			curName = ""
			return
		}
		if curIdx < 0 {
			curIdx = len(images) - 1
		} else if curIdx >= len(images) {
			curIdx = 0
		}
		curName = images[curIdx]
		src, err := screensaver.DecodeImageFile(curName)
		if err != nil {
			fmt.Fprintf(os.Stderr, "localss: decode %s failed: %v\n", curName, err)
			curPreview = nil
			return
		}
		curPreview = screensaver.RenderImageToGray(src, disp.Width(), disp.Height(), store.Fit(), store.Dither())
	}
	loadCurrentPreview()

	overlay := OverlayNone
	var dirCandidates []DirCandidate
	dirPage := 0
	notice := ""
	selfExe, _ := os.Executable()
	if selfExe == "" {
		selfExe = os.Args[0]
	}

	redraw := func(full bool) *ScreenLayout {
		status := screensaver.QueryStatus()
		layout := RenderScreen(fb, disp.Width(), disp.Height(), curPreview, curName, curIdx, len(images), store, status, overlay, dirCandidates, dirPage, notice)
		mode := epd.RefreshPartial
		if full {
			mode = epd.RefreshFull
		}
		if err := disp.Blit(layout.Canvas.Img, image.Rectangle{}, mode); err != nil {
			fmt.Fprintf(os.Stderr, "localss: blit error: %v\n", err)
		}
		return layout
	}

	layout := redraw(true)

	// Drain any stale taps buffered during the bookshelf launch animation.
drainInit:
	for {
		select {
		case <-touch.Events():
		default:
			break drainInit
		}
	}

	var idleTimer *time.Timer
	var idleCh <-chan time.Time
	resetIdle := func() {
		if *idleTimeout <= 0 {
			return
		}
		if idleTimer == nil {
			idleTimer = time.NewTimer(*idleTimeout)
			idleCh = idleTimer.C
			return
		}
		if !idleTimer.Stop() {
			select {
			case <-idleTimer.C:
			default:
			}
		}
		idleTimer.Reset(*idleTimeout)
	}
	resetIdle()
	if idleTimer != nil {
		defer idleTimer.Stop()
	}

	for {
		select {
		case <-sigCh:
			return
		case <-powerCh:
			fmt.Fprintln(os.Stderr, "localss: power key pressed, exiting UI")
			return
		case <-idleCh:
			fmt.Fprintln(os.Stderr, "localss: idle timeout reached, exiting UI")
			return
		case ev, ok := <-touch.Events():
			if !ok {
				return
			}
			resetIdle()
			pt := image.Pt(ev.X, ev.Y)

			if overlay != OverlayNone {
				if ev.Kind != input.EventTap {
					continue
				}
				handled := false
				for _, hit := range layout.SettingsHits {
					if pt.In(hit.Rect) {
						handled = true
						notice = ""
						switch {
						case hit.Action == "ss:enable":
							if len(images) == 0 {
								notice = "当前目录内暂无 PNG/JPG 图片，请切换目录或放入图片"
							} else if screensaver.QueryStatus().IsCurrentOwner(appID) {
								notice = "本地屏保已在运行中，按电源键锁屏即可生效"
							} else if err := screensaver.Enable(appID, appName, selfExe, "-data-dir", *dataDir, "-images-dir", store.ImagesDir()); err != nil {
								notice = err.Error()
							} else {
								notice = "已开启本地屏保，按电源键锁屏即可生效"
							}
						case hit.Action == "ss:disable":
							if err := screensaver.Disable(""); err != nil {
								notice = "恢复原生屏保失败：" + err.Error()
							} else {
								notice = "已关闭，恢复 Kindle 原生屏保"
							}
						case hit.Action == "open_dir_picker":
							dirCandidates = store.DiscoverImageDirs(scanRootFor(store.ImagesDir()))
							dirPage = 0
							overlay = OverlayDirPicker
						case hit.Action == "back_settings":
							overlay = OverlaySettings
						case hit.Action == "dir_prev":
							if dirPage > 0 {
								dirPage--
							}
						case hit.Action == "dir_next":
							totalPages := (len(dirCandidates) + dirsPerPage - 1) / dirsPerPage
							if dirPage+1 < totalPages {
								dirPage++
							}
						case strings.HasPrefix(hit.Action, "pick_dir:"):
							idxStr := strings.TrimPrefix(hit.Action, "pick_dir:")
							if idx, err := strconv.Atoi(idxStr); err == nil && idx >= 0 && idx < len(dirCandidates) {
								store.SetImagesDir(dirCandidates[idx].Path)
								images = store.ScanImages()
								curIdx = 0
								loadCurrentPreview()
								notice = fmt.Sprintf("已切换目录：%s（%d 张）", dirCandidates[idx].Label, len(images))
								overlay = OverlaySettings
							}
						case hit.Action == "order:shuffle":
							store.SetOrder(OrderShuffle)
						case hit.Action == "order:sequential":
							store.SetOrder(OrderSequential)
						case hit.Action == "fit:fill":
							store.SetFit(screensaver.FitFill)
							loadCurrentPreview()
						case hit.Action == "fit:contain":
							store.SetFit(screensaver.FitContain)
							loadCurrentPreview()
						case hit.Action == "dither:on":
							store.SetDither(true)
							loadCurrentPreview()
						case hit.Action == "dither:off":
							store.SetDither(false)
							loadCurrentPreview()
						case hit.Action == "close_menu":
							overlay = OverlayNone
						case hit.Action == "exit":
							return
						}
						layout = redraw(overlay == OverlayNone)
						break
					}
				}
				if !handled {
					if pt.In(layout.PanelRect) {
						continue
					}
					if overlay == OverlayDirPicker {
						overlay = OverlaySettings
					} else {
						overlay = OverlayNone
					}
					notice = ""
					layout = redraw(overlay == OverlayNone)
				}
				continue
			}

			switch ev.Kind {
			case input.EventSwipeLeft:
				if len(images) > 1 {
					curIdx++
					loadCurrentPreview()
					layout = redraw(true)
				}
			case input.EventSwipeRight:
				if len(images) > 1 {
					curIdx--
					loadCurrentPreview()
					layout = redraw(true)
				}
			case input.EventTap:
				if pt.In(layout.ExitRect) {
					return
				} else if pt.In(layout.MenuRect) {
					overlay = OverlaySettings
					notice = ""
					layout = redraw(false)
				} else if len(images) > 1 {
					curIdx++
					loadCurrentPreview()
					layout = redraw(true)
				}
			}
		}
	}
}

func runPreview(fb *ui.FontBook, outDir string, w, h int) error {
	if err := os.MkdirAll(outDir, 0755); err != nil {
		return err
	}
	store := NewImageStore("", "/mnt/us/screensavers")
	st := screensaver.Status{Active: false}

	sampleDirs := []DirCandidate{
		{Path: "/mnt/us/screensavers", Label: "/screensavers", Count: 0},
		{Path: "/mnt/us/wallpaper", Label: "/wallpaper", Count: 12},
		{Path: "/mnt/us/koreader/screenshots", Label: "/koreader/screenshots", Count: 5},
	}

	samples := []struct {
		name string
		img  *image.Gray
	}{
		{
			name: "localss-empty.png",
			img:  RenderScreen(fb, w, h, nil, "", 0, 0, store, st, OverlayNone, nil, 0, "").Canvas.Img,
		},
		{
			name: "localss-settings.png",
			img:  RenderScreen(fb, w, h, nil, "", 0, 0, store, screensaver.Status{Active: true, OwnerApp: "danxiangli", OwnerName: "单向历"}, OverlaySettings, nil, 0, "").Canvas.Img,
		},
		{
			name: "localss-dirpicker.png",
			img:  RenderScreen(fb, w, h, nil, "", 0, 0, store, st, OverlayDirPicker, sampleDirs, 0, "").Canvas.Img,
		},
		{
			name: "localss-cover.png",
			img:  RenderCoverIcon(fb, 600, 900).Img,
		},
	}

	for _, s := range samples {
		dst := filepath.Join(outDir, s.name)
		f, err := os.Create(dst)
		if err != nil {
			return err
		}
		err = png.Encode(f, s.img)
		f.Close()
		if err != nil {
			return err
		}
		fmt.Printf("wrote %s (%dx%d)\n", dst, s.img.Bounds().Dx(), s.img.Bounds().Dy())
	}
	return nil
}
