package main

import (
	"context"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"syscall"
	"time"

	"github.com/iamzhangjinpeng/inkapps/pkg/epd"
	"github.com/iamzhangjinpeng/inkapps/pkg/input"
	"github.com/iamzhangjinpeng/inkapps/pkg/screensaver"
	"github.com/iamzhangjinpeng/inkapps/pkg/ui"
)

const (
	appID   = "onepage"
	appName = "ONE壁纸"
)

func main() {
	daemonMode := flag.Bool("daemon", false, "run background screensaver daemon")
	dataDir := flag.String("data-dir", "/mnt/us/inkapps/onepage", "directory for config.json and daily cache")
	fbDev := flag.String("fb", "/dev/fb0", "Linux framebuffer device")
	touchDev := flag.String("touch", "", "Linux evdev touchscreen device (auto-detect if empty)")
	idleTimeout := flag.Duration("idle-timeout", 3*time.Minute, "auto-exit interactive UI after no touch input")
	startDelay := flag.Duration("start-delay", 450*time.Millisecond, "delay before first frame so Kindle bookshelf tap animation finishes")
	previewDir := flag.String("preview-dir", "", "render sample PNGs to this directory and exit")
	previewW := flag.Int("w", 1072, "preview width (KPW4 default: 1072)")
	previewH := flag.Int("h", 1448, "preview height (KPW4 default: 1448)")
	flag.Parse()

	store := NewOneStore(*dataDir)

	if *daemonMode {
		// Load fonts on-demand per sleep draw so the idle daemon stays at ~4MB RAM on KPW4.
		renderForDaemon := func(w, h int) (*image.Gray, error) {
			imgPath, meta, _, err := store.EnsureToday(context.Background(), false, daemonTimeout)
			if imgPath == "" {
				if err != nil {
					return nil, err
				}
				return nil, fmt.Errorf("no cached ONE image available")
			}
			photo, err := screensaver.DecodeImageFile(imgPath)
			if err != nil {
				return nil, err
			}
			dfb, err := ui.LoadSystemFonts()
			if err != nil {
				return nil, err
			}
			defer dfb.Close()
			return RenderOneWallpaper(dfb, photo, meta, w, h, store.Style(), store.Contrast(), store.Corner()), nil
		}
		if err := screensaver.RunDaemon(appID, appName, renderForDaemon); err != nil {
			fmt.Fprintf(os.Stderr, "onepage daemon error: %v\n", err)
			os.Exit(1)
		}
		return
	}

	debug.SetGCPercent(25)
	debug.SetMemoryLimit(64 << 20)

	fb, err := ui.LoadSystemFonts()
	if err != nil {
		fmt.Fprintf(os.Stderr, "onepage: font init failed: %v\n", err)
		os.Exit(1)
	}
	defer fb.Close()

	if *previewDir != "" {
		if err := runPreview(fb, *previewDir, *previewW, *previewH); err != nil {
			fmt.Fprintf(os.Stderr, "onepage: preview failed: %v\n", err)
			os.Exit(1)
		}
		return
	}

	disp, err := epd.Open(*fbDev)
	if err != nil {
		fmt.Fprintf(os.Stderr, "onepage: display init failed: %v\n", err)
		os.Exit(1)
	}
	defer disp.Close()

	touch, err := input.OpenTouch(*touchDev, disp.Width(), disp.Height())
	if err != nil {
		fmt.Fprintf(os.Stderr, "onepage: touch init failed: %v\n", err)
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

	var curPath string
	var curMeta *OneMeta
	var curPreview *image.Gray
	notice := ""

	loadPreview := func(path string, meta *OneMeta) {
		if path == "" {
			curPreview = nil
			return
		}
		photo, err := screensaver.DecodeImageFile(path)
		if err != nil {
			curPreview = nil
			notice = "解码失败：" + err.Error()
			return
		}
		curPreview = RenderOneWallpaper(fb, photo, meta, disp.Width(), disp.Height(), store.Style(), store.Contrast(), store.Corner())
	}

	// Render first frame immediately from cache; fetch asynchronously if not today's.
	curPath, curMeta = store.LatestCached()
	loadPreview(curPath, curMeta)

	appCtx, appCancel := context.WithCancel(context.Background())
	defer appCancel()

	showMenu := false
	fetching := false
	fetchingForce := false
	pendingForceFetch := false
	pendingEnable := false
	type fetchResult struct {
		path string
		meta *OneMeta
		msg  string
		err  error
	}
	fetchCh := make(chan fetchResult, 1)

	startAsyncFetch := func(force bool) {
		if fetching {
			if force && !fetchingForce {
				pendingForceFetch = true
			}
			return
		}
		fetching = true
		fetchingForce = force
		go func() {
			p, m, msg, err := store.EnsureToday(appCtx, force, httpTimeout)
			select {
			case fetchCh <- fetchResult{path: p, meta: m, msg: msg, err: err}:
			case <-appCtx.Done():
			}
		}()
	}

	selfExe, _ := os.Executable()
	if selfExe == "" {
		selfExe = os.Args[0]
	}

	redraw := func(full bool) *ScreenLayout {
		status := screensaver.QueryStatus()
		layout := RenderScreen(fb, disp.Width(), disp.Height(), curPreview, curMeta, store, status, showMenu, notice)
		mode := epd.RefreshPartial
		if full {
			mode = epd.RefreshFull
		}
		if err := disp.Blit(layout.Canvas.Img, image.Rectangle{}, mode); err != nil {
			fmt.Fprintf(os.Stderr, "onepage: blit error: %v\n", err)
		}
		return layout
	}

	if curMeta == nil || curMeta.Date != TodayDateStr() {
		notice = "正在检查今日 ONE壁纸..."
		startAsyncFetch(false)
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
			fmt.Fprintln(os.Stderr, "onepage: power key pressed, exiting UI")
			return
		case <-idleCh:
			fmt.Fprintln(os.Stderr, "onepage: idle timeout reached, exiting UI")
			return
		case res := <-fetchCh:
			fetching = false
			fetchingForce = false
			changed := false
			notice = res.msg
			if res.path != "" && (res.err == nil || res.path != curPath || curPreview == nil) {
				curPath, curMeta = res.path, res.meta
				loadPreview(curPath, curMeta)
				changed = true
			}
			if pendingForceFetch {
				pendingForceFetch = false
				notice = "正在联网拉取今日 ONE壁纸..."
				startAsyncFetch(true)
			} else if pendingEnable && curPath != "" {
				pendingEnable = false
				if err := screensaver.Enable(appID, appName, selfExe, "-data-dir", *dataDir); err != nil {
					notice = err.Error()
				} else {
					notice = "已开启 ONE壁纸，按电源键锁屏即可生效"
				}
			} else if pendingEnable {
				pendingEnable = false
			}
			layout = redraw(changed && !showMenu)
		case ev, ok := <-touch.Events():
			if !ok {
				return
			}
			resetIdle()
			pt := image.Pt(ev.X, ev.Y)

			if showMenu {
				if ev.Kind != input.EventTap {
					continue
				}
				handled := false
				for _, hit := range layout.SettingsHits {
					if pt.In(hit.Rect) {
						handled = true
						notice = ""
						switch hit.Action {
						case "ss:enable":
							if curPath == "" {
								pendingEnable = true
								notice = "正在联网下载今日 ONE壁纸，完成后自动开启..."
								startAsyncFetch(true)
								break
							}
							if screensaver.QueryStatus().IsCurrentOwner(appID) {
								notice = "ONE壁纸已在运行中，按电源键锁屏即可生效"
							} else if err := screensaver.Enable(appID, appName, selfExe, "-data-dir", *dataDir); err != nil {
								notice = err.Error()
							} else {
								notice = "已开启 ONE壁纸，按电源键锁屏即可生效"
							}
						case "ss:disable":
							pendingEnable = false
							if err := screensaver.Disable(""); err != nil {
								notice = "恢复原生屏保失败：" + err.Error()
							} else {
								notice = "已关闭，恢复 Kindle 原生屏保"
							}
						case "style:fullscreen":
							store.SetStyle(StyleFullscreen)
							loadPreview(curPath, curMeta)
						case "style:card":
							store.SetStyle(StyleCard)
							loadPreview(curPath, curMeta)
						case "style:poster":
							store.SetStyle(StylePoster)
							loadPreview(curPath, curMeta)
						case "corner:round":
							store.SetCorner(CornerRound)
							loadPreview(curPath, curMeta)
						case "corner:square":
							store.SetCorner(CornerSquare)
							loadPreview(curPath, curMeta)
						case "contrast:high":
							store.SetContrast(ContrastHigh)
							loadPreview(curPath, curMeta)
						case "contrast:classic":
							store.SetContrast(ContrastClassic)
							loadPreview(curPath, curMeta)
						case "fetch_today":
							if fetching {
								if !fetchingForce {
									pendingForceFetch = true
								}
								notice = "正在联网更新中，请稍候..."
							} else {
								notice = "正在联网拉取今日 ONE壁纸..."
								startAsyncFetch(true)
							}
						case "close_menu":
							showMenu = false
						case "exit":
							pendingEnable = false
							return
						}
						layout = redraw(!showMenu)
						break
					}
				}
				if !handled {
					if pt.In(layout.PanelRect) {
						continue
					}
					showMenu = false
					notice = ""
					layout = redraw(true)
				}
				continue
			}

			if ev.Kind == input.EventTap {
				if pt.In(layout.ExitRect) {
					return
				} else if pt.In(layout.MenuRect) {
					showMenu = true
					notice = ""
					layout = redraw(false)
				}
			}
		}
	}
}

func runPreview(fb *ui.FontBook, outDir string, w, h int) error {
	if err := os.MkdirAll(outDir, 0755); err != nil {
		return err
	}
	store := NewOneStore("")
	sampleMeta := &OneMeta{
		Date:        "20261215",
		Vol:         "5183",
		Quote:       "把每一个寻常的日子，都过成值得珍藏的一页。",
		Author:      "ONE · 一个",
		Category:    "摄影",
		ImageAuthor: "Sample Photo",
	}

	// Synthetic scenic grayscale gradient photo for offline preview rendering
	samplePhoto := image.NewGray(image.Rect(0, 0, 1080, 760))
	for y := 0; y < 760; y++ {
		for x := 0; x < 1080; x++ {
			v := uint8(60 + (y*160)/760)
			if y > 480 && (x+y)%17 < 8 {
				v = uint8(35 + (y-480)/3)
			}
			samplePhoto.SetGray(x, y, color.Gray{Y: v})
		}
	}

	posterImg := RenderOneWallpaper(fb, samplePhoto, sampleMeta, w, h, StylePoster, ContrastHigh, CornerSquare)
	st := screensaver.Status{Active: true, OwnerApp: "danxiangli", OwnerName: "单向历"}

	samples := []struct {
		name string
		img  *image.Gray
	}{
		{
			name: "onepage-poster.png",
			img:  posterImg,
		},
		{
			name: "onepage-settings.png",
			img:  RenderScreen(fb, w, h, posterImg, sampleMeta, store, st, true, "").Canvas.Img,
		},
		{
			name: "onepage-cover.png",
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
