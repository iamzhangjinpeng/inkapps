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
	appID   = "artistwallpaper"
	appName = "摇滚封面"
)

func main() {
	daemonMode := flag.Bool("daemon", false, "run background screensaver daemon")
	dataDir := flag.String("data-dir", "/mnt/us/inkapps/artistwallpaper", "directory for config, artists.txt, and cache")
	fbDev := flag.String("fb", "/dev/fb0", "Linux framebuffer device")
	touchDev := flag.String("touch", "", "Linux evdev touchscreen device (auto-detect if empty)")
	idleTimeout := flag.Duration("idle-timeout", 3*time.Minute, "auto-exit interactive UI after no touch input")
	startDelay := flag.Duration("start-delay", 450*time.Millisecond, "delay before first frame so Kindle bookshelf tap animation finishes")
	previewDir := flag.String("preview-dir", "", "render sample PNGs to this directory and exit")
	previewW := flag.Int("w", 1072, "preview width (KPW4 default: 1072)")
	previewH := flag.Int("h", 1448, "preview height (KPW4 default: 1448)")
	flag.Parse()

	store := NewArtistStore(*dataDir)

	if *daemonMode {
		// Load fonts on-demand per sleep draw so the idle daemon stays at ~4MB RAM on KPW4.
		renderForDaemon := func(w, h int) (*image.Gray, error) {
			imgPath, meta, _, err := store.EnsureWallpaper(context.Background(), false, "", daemonTimeout)
			if imgPath == "" {
				if err != nil {
					return nil, err
				}
				return nil, fmt.Errorf("no cached artist wallpaper available")
			}
			art, err := screensaver.DecodeImageFile(imgPath)
			if err != nil {
				return nil, err
			}
			dfb, err := ui.LoadSystemFonts()
			if err != nil {
				return nil, err
			}
			defer dfb.Close()
			return RenderArtistWallpaper(dfb, art, meta, w, h, store.Style(), store.Contrast(), store.Corner()), nil
		}
		if err := screensaver.RunDaemon(appID, appName, renderForDaemon); err != nil {
			fmt.Fprintf(os.Stderr, "artistwallpaper daemon error: %v\n", err)
			os.Exit(1)
		}
		return
	}

	debug.SetGCPercent(25)
	debug.SetMemoryLimit(64 << 20)

	fb, err := ui.LoadSystemFonts()
	if err != nil {
		fmt.Fprintf(os.Stderr, "artistwallpaper: font init failed: %v\n", err)
		os.Exit(1)
	}
	defer fb.Close()

	if *previewDir != "" {
		if err := runPreview(fb, *previewDir, *previewW, *previewH); err != nil {
			fmt.Fprintf(os.Stderr, "artistwallpaper: preview failed: %v\n", err)
			os.Exit(1)
		}
		return
	}

	disp, err := epd.Open(*fbDev)
	if err != nil {
		fmt.Fprintf(os.Stderr, "artistwallpaper: display init failed: %v\n", err)
		os.Exit(1)
	}
	defer disp.Close()

	touch, err := input.OpenTouch(*touchDev, disp.Width(), disp.Height())
	if err != nil {
		fmt.Fprintf(os.Stderr, "artistwallpaper: touch init failed: %v\n", err)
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
	var curMeta *WallpaperMeta
	var curPreview *image.Gray
	notice := ""

	loadPreview := func(path string, meta *WallpaperMeta) {
		if path == "" {
			curPreview = nil
			return
		}
		art, err := screensaver.DecodeImageFile(path)
		if err != nil {
			curPreview = nil
			notice = "封面解码失败：" + err.Error()
			return
		}
		curPreview = RenderArtistWallpaper(fb, art, meta, disp.Width(), disp.Height(), store.Style(), store.Contrast(), store.Corner())
	}

	curPath, curMeta = store.LatestCached()
	loadPreview(curPath, curMeta)

	appCtx, appCancel := context.WithCancel(context.Background())
	defer appCancel()

	overlay := OverlayNone
	fetching := false
	fetchingForce := false
	pendingForceFetch := false
	pendingDrawArtist := ""
	pendingEnable := false
	var webMgr *WebManager
	defer func() {
		if webMgr != nil {
			webMgr.Close()
		}
	}()

	type fetchResult struct {
		path string
		meta *WallpaperMeta
		msg  string
	}
	fetchCh := make(chan fetchResult, 1)
	webEventCh := make(chan string, 4)
	webActivityCh := make(chan struct{}, 1)

	startAsyncFetch := func(force bool, specificArtist string) {
		if fetching {
			if specificArtist != "" {
				pendingDrawArtist = specificArtist
				pendingForceFetch = true
			} else if force && !fetchingForce {
				pendingForceFetch = true
			}
			return
		}
		fetching = true
		fetchingForce = force
		go func() {
			p, m, msg, _ := store.EnsureWallpaper(appCtx, force, specificArtist, httpTimeout)
			select {
			case fetchCh <- fetchResult{path: p, meta: m, msg: msg}:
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
		layout := RenderScreen(fb, disp.Width(), disp.Height(), curPreview, curMeta, store, status, overlay, webMgr.URL(), notice)
		mode := epd.RefreshPartial
		if full {
			mode = epd.RefreshFull
		}
		if err := disp.Blit(layout.Canvas.Img, image.Rectangle{}, mode); err != nil {
			fmt.Fprintf(os.Stderr, "artistwallpaper: blit error: %v\n", err)
		}
		return layout
	}

	if curMeta == nil || curMeta.Date != TodayDateStr() {
		notice = "正在检查今日摇滚封面..."
		startAsyncFetch(false, "")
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
			fmt.Fprintln(os.Stderr, "artistwallpaper: power key pressed, exiting UI")
			return
		case <-idleCh:
			fmt.Fprintln(os.Stderr, "artistwallpaper: idle timeout reached, exiting UI")
			return
		case <-webActivityCh:
			resetIdle()
		case triggerArtist := <-webEventCh:
			resetIdle()
			if triggerArtist != "" {
				if fetching {
					pendingDrawArtist = triggerArtist
					pendingForceFetch = true
					notice = fmt.Sprintf("正在生成中，完成后将为「%s」生成壁纸...", triggerArtist)
				} else {
					notice = fmt.Sprintf("正在为「%s」生成壁纸...", triggerArtist)
					startAsyncFetch(true, triggerArtist)
				}
			}
			layout = redraw(false)
		case res := <-fetchCh:
			fetching = false
			fetchingForce = false
			changed := false
			notice = res.msg
			if res.path != "" {
				curPath, curMeta = res.path, res.meta
				loadPreview(curPath, curMeta)
				changed = true
			}
			if pendingDrawArtist != "" || pendingForceFetch {
				nextArtist := pendingDrawArtist
				pendingDrawArtist = ""
				pendingForceFetch = false
				if nextArtist != "" {
					notice = fmt.Sprintf("正在为「%s」生成壁纸...", nextArtist)
				} else {
					notice = "正在抽取歌手、专辑封面与歌词..."
				}
				startAsyncFetch(true, nextArtist)
			} else if pendingEnable && curPath != "" {
				pendingEnable = false
				if err := screensaver.Enable(appID, appName, selfExe, "-data-dir", *dataDir); err != nil {
					notice = err.Error()
				} else {
					notice = "已开启摇滚封面，按电源键锁屏即可生效"
				}
			} else if pendingEnable {
				pendingEnable = false
			}
			layout = redraw(changed && overlay == OverlayNone)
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
						switch hit.Action {
						case "ss:enable":
							if curPath == "" {
								pendingEnable = true
								notice = "正在联网生成壁纸，完成后自动开启..."
								startAsyncFetch(true, "")
								break
							}
							if screensaver.QueryStatus().IsCurrentOwner(appID) {
								notice = "摇滚封面已在运行中，按电源键锁屏即可生效"
							} else if err := screensaver.Enable(appID, appName, selfExe, "-data-dir", *dataDir); err != nil {
								notice = err.Error()
							} else {
								notice = "已开启摇滚封面，按电源键锁屏即可生效"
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
						case "fetch_new":
							if fetching {
								if !fetchingForce {
									pendingForceFetch = true
								}
								notice = "正在生成中，请稍候..."
							} else {
								notice = "正在抽取歌手、专辑封面与歌词..."
								startAsyncFetch(true, "")
							}
						case "open_web":
							if webMgr != nil {
								webMgr.Close()
								webMgr = nil
							}
							wm, err := StartWebManager(store, func(artist string) {
								select {
								case webEventCh <- artist:
								default:
								}
							}, func() {
								select {
								case webActivityCh <- struct{}{}:
								default:
								}
							})
							if err != nil {
								notice = err.Error()
							} else {
								webMgr = wm
								overlay = OverlayWebManager
							}
						case "close_web":
							if webMgr != nil {
								webMgr.Close()
								webMgr = nil
							}
							overlay = OverlaySettings
						case "close_menu":
							overlay = OverlayNone
						case "exit":
							pendingEnable = false
							return
						}
						layout = redraw(overlay == OverlayNone)
						break
					}
				}
				if !handled {
					// Ignore accidental taps inside the modal panel (e.g. tapping the QR code or URL).
					if pt.In(layout.PanelRect) {
						continue
					}
					if overlay == OverlayWebManager {
						if webMgr != nil {
							webMgr.Close()
							webMgr = nil
						}
						overlay = OverlaySettings
					} else {
						overlay = OverlayNone
					}
					notice = ""
					layout = redraw(overlay == OverlayNone)
				}
				continue
			}

			if ev.Kind == input.EventTap {
				if pt.In(layout.ExitRect) {
					return
				} else if pt.In(layout.MenuRect) {
					overlay = OverlaySettings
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
	store := NewArtistStore("")
	sampleMeta := &WallpaperMeta{
		Date:           "20261215",
		ArtistName:     "赵雷",
		TrackName:      "梦中的哈德森",
		CollectionName: "吉姆餐厅",
		Lyrics:         []string{"月亮挂在天上", "照着我回家的路", "吉姆餐厅的灯还亮着"},
		LyricsSource:   "lrclib",
	}

	// Synthetic moody dark album cover to verify adaptive LUT + 16-level dithering
	sampleArt := image.NewGray(image.Rect(0, 0, 800, 800))
	for y := 0; y < 800; y++ {
		for x := 0; x < 800; x++ {
			v := uint8(24 + (y*90)/800)
			if (x-400)*(x-400)+(y-300)*(y-300) < 120*120 {
				v = 195
			}
			sampleArt.SetGray(x, y, color.Gray{Y: v})
		}
	}

	cardImg := RenderArtistWallpaper(fb, sampleArt, sampleMeta, w, h, StyleCard, ContrastHigh, CornerRound)
	st := screensaver.Status{Active: true, OwnerApp: "onepage", OwnerName: "ONE壁纸"}

	samples := []struct {
		name string
		img  *image.Gray
	}{
		{
			name: "artist-card.png",
			img:  cardImg,
		},
		{
			name: "artist-settings.png",
			img:  RenderScreen(fb, w, h, cardImg, sampleMeta, store, st, OverlaySettings, "", "").Canvas.Img,
		},
		{
			name: "artist-web.png",
			img:  RenderScreen(fb, w, h, cardImg, sampleMeta, store, st, OverlayWebManager, "http://192.168.1.42:8899", "").Canvas.Img,
		},
		{
			name: "artist-cover.png",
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
