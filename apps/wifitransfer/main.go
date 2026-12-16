package main

import (
	"context"
	"flag"
	"fmt"
	"image"
	"image/png"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/iamzhangjinpeng/inkapps/pkg/epd"
	"github.com/iamzhangjinpeng/inkapps/pkg/input"
	"github.com/iamzhangjinpeng/inkapps/pkg/ui"
)

func main() {
	booksDir := flag.String("books-dir", "/mnt/us/documents", "directory for uploaded e-books")
	photosDir := flag.String("photos-dir", "/mnt/us/screensavers", "default directory for uploaded screensaver photos")
	localssCfg := flag.String("localss-config", "/mnt/us/inkapps/localss/config.json", "optional localss config.json to inherit custom screensaver directory")
	fbDev := flag.String("fb", "/dev/fb0", "Linux framebuffer device")
	touchDev := flag.String("touch", "", "Linux evdev touchscreen device (auto-detect if empty)")
	idleTimeout := flag.Duration("idle-timeout", 10*time.Minute, "auto-exit interactive UI after no activity")
	startDelay := flag.Duration("start-delay", 450*time.Millisecond, "delay before first frame so Kindle bookshelf tap animation finishes")
	previewDir := flag.String("preview-dir", "", "render sample PNGs to this directory and exit")
	previewW := flag.Int("w", 1072, "preview width (KPW4 default: 1072)")
	previewH := flag.Int("h", 1448, "preview height (KPW4 default: 1448)")
	flag.Parse()

	fb, err := ui.LoadSystemFonts()
	if err != nil {
		fmt.Fprintf(os.Stderr, "wifitransfer: font init failed: %v\n", err)
		os.Exit(1)
	}
	defer fb.Close()

	resolvedPhotosDir := ResolvePhotosDir(*localssCfg, *photosDir)

	if *previewDir != "" {
		if err := runPreview(fb, *previewDir, *previewW, *previewH); err != nil {
			fmt.Fprintf(os.Stderr, "wifitransfer: preview failed: %v\n", err)
			os.Exit(1)
		}
		return
	}

	disp, err := epd.Open(*fbDev)
	if err != nil {
		fmt.Fprintf(os.Stderr, "wifitransfer: display init failed: %v\n", err)
		os.Exit(1)
	}
	defer disp.Close()

	touch, err := input.OpenTouch(*touchDev, disp.Width(), disp.Height())
	if err != nil {
		fmt.Fprintf(os.Stderr, "wifitransfer: touch init failed: %v\n", err)
		os.Exit(1)
	}
	defer touch.Close()

	powerCh, closePower := input.WatchPowerKey()
	defer closePower()

	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)

	// Keep Kindle awake and Wi-Fi active while the transfer server is running;
	// always restore native sleep policy on exit.
	setPreventScreenSaver(true)
	defer setPreventScreenSaver(false)

	if *startDelay > 0 {
		time.Sleep(*startDelay)
	}

	eventCh := make(chan TransferEvent, 16)
	var srv *TransferServer
	var srvErr string

	startSrv := func() {
		if srv != nil {
			srv.Close()
			srv = nil
		}
		s, err := StartTransferServer(*booksDir, resolvedPhotosDir, func(ev TransferEvent) {
			select {
			case eventCh <- ev:
			default:
			}
		})
		if err != nil {
			srvErr = err.Error()
		} else {
			srv = s
			srvErr = ""
		}
	}
	startSrv()
	defer func() {
		if srv != nil {
			srv.Close()
		}
	}()

	redraw := func(full bool) *ScreenLayout {
		var hist []TransferEvent
		totalUploads := 0
		if srv != nil {
			hist = srv.History()
			totalUploads = srv.TotalUploads()
		}
		layout := RenderScreen(fb, disp.Width(), disp.Height(), srv.URL(), *booksDir, resolvedPhotosDir, hist, totalUploads, srvErr)
		mode := epd.RefreshPartial
		if full {
			mode = epd.RefreshFull
		}
		if err := disp.Blit(layout.Canvas.Img, image.Rectangle{}, mode); err != nil {
			fmt.Fprintf(os.Stderr, "wifitransfer: blit error: %v\n", err)
		}
		return layout
	}

	layout := redraw(true)

	// Drain stale launch taps buffered during the bookshelf animation.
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
			fmt.Fprintln(os.Stderr, "wifitransfer: power key pressed, closing server and exiting")
			return
		case <-idleCh:
			if srv.ActiveUploads() > 0 || (*idleTimeout > 0 && time.Since(srv.LastActivity()) < *idleTimeout) {
				resetIdle()
				continue
			}
			fmt.Fprintln(os.Stderr, "wifitransfer: idle timeout reached, closing server and exiting")
			return
		case <-eventCh:
			// Coalesce burst upload/action events into a single e-ink redraw.
		drainEvents:
			for {
				select {
				case <-eventCh:
				default:
					break drainEvents
				}
			}
			resetIdle()
			layout = redraw(false)
		case ev, ok := <-touch.Events():
			if !ok {
				return
			}
			resetIdle()
			if ev.Kind != input.EventTap {
				continue
			}
			pt := image.Pt(ev.X, ev.Y)
			if pt.In(layout.ExitRect) {
				return
			}
			for _, hit := range layout.Hits {
				if pt.In(hit.Rect) {
					switch hit.Action {
					case "exit":
						return
					case "retry":
						startSrv()
						layout = redraw(true)
					}
					break
				}
			}
		}
	}
}

func runPreview(fb *ui.FontBook, outDir string, w, h int) error {
	if err := os.MkdirAll(outDir, 0755); err != nil {
		return err
	}
	now := time.Now()
	sampleHist := []TransferEvent{
		{Action: "upload", RelPath: "documents/三体全集.azw3", FileName: "三体全集.azw3", Size: 4_820_000, Category: "book", Time: now},
		{Action: "upload", RelPath: "screensavers/fuji_mountain.jpg", FileName: "fuji_mountain.jpg", Size: 642_000, Category: "image", Time: now.Add(-1 * time.Minute)},
		{Action: "mkdir", RelPath: "documents/科幻小说", FileName: "科幻小说", Category: "folder", Time: now.Add(-2 * time.Minute)},
	}
	samples := []struct {
		name string
		img  *image.Gray
	}{
		{"wifitransfer-main.png", RenderScreen(fb, w, h, "http://192.168.1.42:8898", "/mnt/us/documents", "/mnt/us/screensavers", sampleHist, 2, "").Canvas.Img},
		{"wifitransfer-offline.png", RenderScreen(fb, w, h, "", "/mnt/us/documents", "/mnt/us/screensavers", nil, 0, "未检测到局域网 Wi-Fi IP，请先连接 Wi-Fi").Canvas.Img},
		{"wifitransfer-cover.png", RenderCoverIcon(fb, 600, 900).Img},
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

func setPreventScreenSaver(prevent bool) {
	lipc, err := exec.LookPath("lipc-set-prop")
	if err != nil {
		if _, stErr := os.Stat("/usr/bin/lipc-set-prop"); stErr != nil {
			return
		}
		lipc = "/usr/bin/lipc-set-prop"
	}
	val := "0"
	if prevent {
		val = "1"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = exec.CommandContext(ctx, lipc, "com.lab126.powerd", "preventScreenSaver", val).Run()
}
