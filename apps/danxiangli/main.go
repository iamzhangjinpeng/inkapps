package main

import (
	"context"
	"flag"
	"fmt"
	"image"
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
	appID   = "danxiangli"
	appName = "单向历"
)

func main() {
	daemonMode := flag.Bool("daemon", false, "run background screensaver daemon")
	dataDir := flag.String("data-dir", "/mnt/us/inkapps/danxiangli", "directory for config.json and daily cache")
	fbDev := flag.String("fb", "/dev/fb0", "Linux framebuffer device")
	touchDev := flag.String("touch", "", "Linux evdev touchscreen device (auto-detect if empty)")
	idleTimeout := flag.Duration("idle-timeout", 3*time.Minute, "auto-exit interactive UI after no touch input")
	startDelay := flag.Duration("start-delay", 450*time.Millisecond, "delay before first frame so Kindle bookshelf tap animation finishes")
	previewDir := flag.String("preview-dir", "", "render sample PNGs to this directory and exit")
	previewW := flag.Int("w", 1072, "preview width (KPW4 default: 1072)")
	previewH := flag.Int("h", 1448, "preview height (KPW4 default: 1448)")
	flag.Parse()

	store := NewDanXiangStore(*dataDir)

	if *daemonMode {
		if err := screensaver.RunDaemon(appID, appName, store.RenderForDaemon); err != nil {
			fmt.Fprintf(os.Stderr, "danxiangli daemon error: %v\n", err)
			os.Exit(1)
		}
		return
	}

	debug.SetGCPercent(25)
	debug.SetMemoryLimit(64 << 20)

	fb, err := ui.LoadSystemFonts()
	if err != nil {
		fmt.Fprintf(os.Stderr, "danxiangli: font init failed: %v\n", err)
		os.Exit(1)
	}
	defer fb.Close()

	if *previewDir != "" {
		if err := runPreview(fb, *previewDir, *previewW, *previewH); err != nil {
			fmt.Fprintf(os.Stderr, "danxiangli: preview failed: %v\n", err)
			os.Exit(1)
		}
		return
	}

	disp, err := epd.Open(*fbDev)
	if err != nil {
		fmt.Fprintf(os.Stderr, "danxiangli: display init failed: %v\n", err)
		os.Exit(1)
	}
	defer disp.Close()

	touch, err := input.OpenTouch(*touchDev, disp.Width(), disp.Height())
	if err != nil {
		fmt.Fprintf(os.Stderr, "danxiangli: touch init failed: %v\n", err)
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

	var curPath, curDate string
	var curPreview *image.Gray
	notice := ""

	loadPreview := func(path string) {
		if path == "" {
			curPreview = nil
			return
		}
		img, err := store.RenderWallpaperFile(path, disp.Width(), disp.Height())
		if err != nil {
			curPreview = nil
			notice = "渲染失败：" + err.Error()
			return
		}
		curPreview = img
	}

	// Draw first frame IMMEDIATELY from cache (never block first frame on network I/O).
	curPath, curDate = store.LatestCachedImage()
	loadPreview(curPath)

	appCtx, appCancel := context.WithCancel(context.Background())
	defer appCancel()

	showMenu := false
	fetching := false
	fetchingForce := false
	pendingForceFetch := false
	pendingEnable := false
	type fetchResult struct {
		path string
		date string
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
			p, d, msg, err := store.EnsureToday(appCtx, force, httpTimeout)
			select {
			case fetchCh <- fetchResult{path: p, date: d, msg: msg, err: err}:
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
		layout := RenderScreen(fb, disp.Width(), disp.Height(), curPreview, curDate, store, status, showMenu, notice)
		mode := epd.RefreshPartial
		if full {
			mode = epd.RefreshFull
		}
		if err := disp.Blit(layout.Canvas.Img, image.Rectangle{}, mode); err != nil {
			fmt.Fprintf(os.Stderr, "danxiangli: blit error: %v\n", err)
		}
		return layout
	}

	if curDate != TodayDateStr() {
		notice = "正在检查今日单向历..."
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
			fmt.Fprintln(os.Stderr, "danxiangli: power key pressed, exiting UI")
			return
		case <-idleCh:
			fmt.Fprintln(os.Stderr, "danxiangli: idle timeout reached, exiting UI")
			return
		case res := <-fetchCh:
			fetching = false
			fetchingForce = false
			changed := false
			notice = res.msg
			if res.path != "" && (res.err == nil || res.path != curPath || curPreview == nil) {
				curPath, curDate = res.path, res.date
				loadPreview(curPath)
				changed = true
			}
			if pendingForceFetch {
				pendingForceFetch = false
				notice = "正在联网拉取今日单向历..."
				startAsyncFetch(true)
			} else if pendingEnable && curPath != "" {
				pendingEnable = false
				if err := screensaver.Enable(appID, appName, selfExe, "-data-dir", *dataDir); err != nil {
					notice = err.Error()
				} else {
					notice = "已开启单向历屏保，按电源键锁屏即可生效"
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
								notice = "正在联网下载今日单向历，完成后自动开启..."
								startAsyncFetch(true)
								break
							}
							if screensaver.QueryStatus().IsCurrentOwner(appID) {
								notice = "单向历屏保已在运行中，按电源键锁屏即可生效"
							} else if err := screensaver.Enable(appID, appName, selfExe, "-data-dir", *dataDir); err != nil {
								notice = err.Error()
							} else {
								notice = "已开启单向历屏保，按电源键锁屏即可生效"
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
							loadPreview(curPath)
						case "style:card":
							store.SetStyle(StyleCard)
							loadPreview(curPath)
						case "style:square_card":
							store.SetStyle(StyleSquareCard)
							loadPreview(curPath)
						case "dither:on":
							store.SetDither(true)
							loadPreview(curPath)
						case "dither:off":
							store.SetDither(false)
							loadPreview(curPath)
						case "fetch_today":
							if fetching {
								if !fetchingForce {
									pendingForceFetch = true
								}
								notice = "正在联网更新中，请稍候..."
							} else {
								notice = "正在联网拉取今日单向历..."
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
	store := NewDanXiangStore("")
	st := screensaver.Status{Active: true, OwnerApp: "localss", OwnerName: "本地屏保"}

	samples := []struct {
		name string
		img  *image.Gray
	}{
		{
			name: "danxiangli-empty.png",
			img:  RenderScreen(fb, w, h, nil, "", store, screensaver.Status{}, false, "").Canvas.Img,
		},
		{
			name: "danxiangli-settings.png",
			img:  RenderScreen(fb, w, h, nil, "20261215", store, st, true, "").Canvas.Img,
		},
		{
			name: "danxiangli-cover.png",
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
