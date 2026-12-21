package main

import (
	"context"
	"flag"
	"fmt"
	"image"
	"image/png"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/iamzhangjinpeng/inkapps/pkg/ui"
)

func main() {
	log.SetOutput(os.Stderr)
	log.SetFlags(log.Ldate | log.Ltime)
	log.SetPrefix("[inkweb] ")

	cfgPath := flag.String("config", "/mnt/us/inkapps/inkweb/config.json", "JSON config file path")
	runDir := flag.String("run-dir", "/tmp/inkapps-inkweb-run", "runtime control directory")
	profileDir := flag.String("profile-dir", "/var/local/inkweb-profile", "Chromium ext4 user-data-dir")
	splash := flag.Bool("splash", false, "show fullscreen splash screen")
	splashText := flag.String("splash-text", "正在安全返回 Kindle 书架…", "splash title")
	splashSub := flag.String("splash-sub", "正在恢复书架与系统服务，请稍候", "splash subtitle")
	readyFile := flag.String("ready-file", "", "ready marker file for splash")
	restoreWins := flag.Bool("restore-wins", false, "remap previously hidden Kindle top-bar X11 windows and exit")
	previewDir := flag.String("preview-dir", "", "render sample PNGs to this directory and exit")
	previewW := flag.Int("w", 1072, "preview width")
	previewH := flag.Int("h", 1448, "preview height")
	flag.Parse()

	if *splash {
		runSplash(*splashText, *splashSub, *readyFile)
		return
	}
	if *restoreWins {
		restoreKindleTopBars(*runDir)
		return
	}

	fb, err := ui.LoadSystemFonts()
	if err != nil {
		log.Fatalf("load fonts failed: %v", err)
	}
	defer fb.Close()

	if *previewDir != "" {
		if err := runPreview(fb, *previewDir, *previewW, *previewH); err != nil {
			log.Fatalf("preview failed: %v", err)
		}
		return
	}

	selfBin, err := os.Executable()
	if err != nil {
		selfBin = os.Args[0]
	}

	if err := os.MkdirAll(*runDir, 0o755); err != nil {
		log.Fatalf("mkdir runDir failed: %v", err)
	}

	cfg := loadConfig(*cfgPath)
	if _, err := os.Stat(*cfgPath); os.IsNotExist(err) {
		_ = saveConfig(*cfgPath, cfg)
	}
	activeSite := cfg.ActiveSite()

	// 1. Show startup splash immediately
	startSplashProcess(selfBin, *runDir, "start", "正在启动 "+activeSite.Name+"…", "正在准备全屏网页环境，请稍候")

	// 2. Take over Kindle UI (lite / kpp_stop)
	uiMode := uiTakeover(*runDir, cfg.UIMode)

	var (
		cleanupOnce sync.Once
		curBrowser  *runningBrowser
		browserMu   sync.Mutex
		switchMu    sync.Mutex
		x11         *X11Client
		overlayUI   *OverlayUI
		exitCh      = make(chan struct{})
		switchCh    = make(chan SitePreset, 1)
	)

	requestExit := func() {
		select {
		case <-exitCh:
		default:
			close(exitCh)
		}
	}

	stopCurrentBrowser := func() {
		browserMu.Lock()
		rb := curBrowser
		curBrowser = nil
		browserMu.Unlock()
		stopBrowserProcess(rb)
	}

	cleanup := func() {
		cleanupOnce.Do(func() {
			log.Printf("cleanup begin (uiMode=%s)", uiMode)
			if uiMode == "kpp_stop" {
				startSplashProcess(selfBin, *runDir, "exit", "正在安全返回 Kindle 书架…", "正在恢复书架与系统服务，请稍候")
			}
			if overlayUI != nil {
				overlayUI.Close()
			}
			if x11 != nil {
				_ = x11.Close()
			}
			stopCurrentBrowser()
			killResidualBrowsers()
			cleanupChromiumMount(*runDir)
			uiRestore(selfBin, *runDir)
			_ = os.RemoveAll(*runDir)
			log.Printf("cleanup complete")
		})
	}
	defer cleanup()

	// 3. Signal & bottom-left 2s emergency touch watch
	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	go func() {
		sig := <-sigCh
		log.Printf("received signal %v", sig)
		requestExit()
		stopCurrentBrowser()
	}()

	go startEmergencyWatch(func(reason string) {
		log.Printf("emergency exit: %s", reason)
		requestExit()
		stopCurrentBrowser()
	})

	// 4. Connect X11 and initialize top-swipe overlay UI
	for i := 0; i < 15; i++ {
		x11, err = dialX11()
		if err == nil {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	if err != nil {
		log.Printf("failed to connect X11: %v", err)
		return
	}

	overlayUI, err = newOverlayUI(
		x11, fb, *cfgPath, *runDir,
		func(site SitePreset) {
			switchMu.Lock()
			select {
			case <-switchCh:
			default:
			}
			switchCh <- site
			switchMu.Unlock()
			stopCurrentBrowser()
		},
		func() {
			requestExit()
			stopCurrentBrowser()
		},
	)
	if err != nil {
		log.Printf("init overlay failed: %v", err)
		return
	}

	go startTouchWatch(func() {
		overlayUI.OpenFromGesture()
	})

	// X11 event loop for overlay
	go func() {
		for {
			ev, err := x11.ReadEvent()
			if err != nil {
				return
			}
			switch ev.Type {
			case x11EventExpose:
				_ = overlayUI.redraw()
			case x11EventButtonPress:
				if ev.Window == overlayUI.wid {
					overlayUI.handleClick(int(ev.X), int(ev.Y))
				}
			}
		}
	}()

	// Periodic overlay raise when expanded. Also re-raises the unreachable-site alert
	// if the browser window was mapped after the alert and stacked above it.
	go func() {
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-exitCh:
				return
			case <-ticker.C:
				if overlayUI.IsVisible() {
					_ = x11.RaiseWindow(overlayUI.wid)
				}
			}
		}
	}()

	// 5. Find Chromium binary once
	chromiumBin, err := findChromium(*runDir)
	if err != nil {
		log.Printf("browser init failed: %v", err)
		return
	}

	// 6. Browser supervisor loop (supports live site switching without exiting to bookshelf)
	curSite := activeSite
	for {
		select {
		case <-exitCh:
			return
		default:
		}

		setKeepAwakeState(curSite.KeepAwake)
		killResidualBrowsers()

		cmd, err := startBrowserProcess(chromiumBin, *profileDir, curSite, int(x11.screenW), int(x11.screenH))
		if err != nil {
			log.Printf("start browser failed: %v", err)
			return
		}
		rb := &runningBrowser{cmd: cmd, done: make(chan struct{})}
		browserMu.Lock()
		curBrowser = rb
		browserMu.Unlock()

		targetPID := 0
		if cmd.Process != nil {
			targetPID = cmd.Process.Pid
		}

		// Concurrent reachability probe: zero delay for reachable sites, clear alert card if unreachable.
		go func(done <-chan struct{}, site SitePreset) {
			probeCtx, probeCancel := context.WithCancel(context.Background())
			defer probeCancel()
			go func() {
				select {
				case <-done:
					probeCancel()
				case <-exitCh:
					probeCancel()
				case <-probeCtx.Done():
				}
			}()
			ok, reason := probeSiteReachable(probeCtx, site.URL)
			if ok {
				return
			}
			select {
			case <-done:
				return
			case <-exitCh:
				return
			default:
			}
			stopStartupSplash(*runDir)
			log.Printf("probe: site %s unreachable: %s", site.URL, reason)
			overlayUI.ShowLoadError(site, reason)
		}(rb.done, curSite)

		go func(done <-chan struct{}, pid int) {
			splashDismissed := false
			dismiss := func() {
				if splashDismissed {
					return
				}
				splashDismissed = true
				stopStartupSplash(*runDir)
			}
			for i := 0; i < 16; i++ {
				select {
				case <-done:
					return
				case <-exitCh:
					return
				case <-time.After(500 * time.Millisecond):
				}
				_, browserWID := fixKindleBrowserWindow(overlayUI.wid, *runDir, pid, 0, i == 6, false)
				if browserWID != 0 && !splashDismissed {
					select {
					case <-done:
						return
					case <-exitCh:
						return
					case <-time.After(1500 * time.Millisecond):
					}
					fixKindleBrowserWindow(overlayUI.wid, *runDir, pid, browserWID, false, true)
					dismiss()
					refCmd := exec.Command("xrefresh")
					refCmd.Env = append(os.Environ(), "DISPLAY=:0")
					_ = refCmd.Run()
					if overlayUI.IsVisible() {
						_ = x11.RaiseWindow(overlayUI.wid)
					}
					break
				}
			}
			dismiss()
		}(rb.done, targetPID)

		waitErr := cmd.Wait()
		close(rb.done)
		browserMu.Lock()
		if curBrowser == rb {
			curBrowser = nil
		}
		browserMu.Unlock()
		log.Printf("browser exited: err=%v", waitErr)

		select {
		case <-exitCh:
			return
		case nextSite := <-switchCh:
			log.Printf("switching site -> %s (%s)", nextSite.Name, nextSite.URL)
			curSite = nextSite
			startSplashProcess(selfBin, *runDir, "start", "正在打开 "+curSite.Name+"…", displayHost(curSite.URL))
			continue
		default:
			return
		}
	}
}

func runPreview(fb *ui.FontBook, outDir string, w, h int) error {
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}
	cfg := defaultConfig()
	hw := HardwareState{Light: 12, LightMax: 24, DarkMode: false, KeepAwake: true}

	pw := ((w * 88 / 100) + 3) &^ 3
	mainH := (h*66/100 + 3) &^ 3
	subH := (h*74/100 + 3) &^ 3

	sampleLanURL := fmt.Sprintf("http://%s:%d", "192.168.1.42", 8899)
	errH := (h*54/100 + 3) &^ 3
	mainImg, _ := renderMainPanel(fb, pw, mainH, cfg, hw, mainCallbacks{})
	sitesImg, _ := renderSitesPanel(fb, pw, subH, cfg, 0, sitesCallbacks{})
	qrImg, _ := renderQRPanel(fb, pw, subH, sampleLanURL, "", nil, nil, nil)
	errImg, _ := renderErrorPanel(fb, pw, errH, cfg.Sites[1], "连接超时（6 秒内无响应），该站点在当前网络环境下可能无法直接访问。", nil, nil, nil, nil)
	coverImg := RenderCoverIcon(fb, 600, 900).Img

	samples := []struct {
		name string
		img  *image.Gray
	}{
		{"inkweb-main.png", mainImg},
		{"inkweb-sites.png", sitesImg},
		{"inkweb-qr.png", qrImg},
		{"inkweb-error.png", errImg},
		{"inkweb-cover.png", coverImg},
	}
	for _, s := range samples {
		p := filepath.Join(outDir, s.name)
		f, err := os.Create(p)
		if err != nil {
			return err
		}
		if err := png.Encode(f, s.img); err != nil {
			f.Close()
			return err
		}
		f.Close()
		fmt.Printf("wrote %s (%dx%d)\n", p, s.img.Bounds().Dx(), s.img.Bounds().Dy())
	}
	return nil
}
