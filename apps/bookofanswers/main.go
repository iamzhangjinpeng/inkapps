package main

import (
	"flag"
	"fmt"
	"image"
	"image/png"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/iamzhangjinpeng/inkapps/pkg/epd"
	"github.com/iamzhangjinpeng/inkapps/pkg/input"
	"github.com/iamzhangjinpeng/inkapps/pkg/ui"
)

func main() {
	os.Exit(run())
}

func run() int {
	dataDir := flag.String("data-dir", "/mnt/us/inkapps/bookofanswers", "directory for state and custom_quotes.txt")
	fbDev := flag.String("fb", "/dev/fb0", "Linux framebuffer device")
	touchDev := flag.String("touch", "", "Linux evdev touchscreen device (auto-detect if empty)")
	idleTimeout := flag.Duration("idle-timeout", 3*time.Minute, "auto-exit after no touch input to avoid hijacking touch on sleep (0 disables)")
	startDelay := flag.Duration("start-delay", 450*time.Millisecond, "delay before first frame so Kindle bookshelf tap animation finishes")
	previewDir := flag.String("preview-dir", "", "render sample PNG cards to this directory and exit (for desktop testing)")
	previewW := flag.Int("w", 1072, "preview width (KPW4 default: 1072)")
	previewH := flag.Int("h", 1448, "preview height (KPW4 default: 1448)")
	flag.Parse()

	fb, err := ui.LoadSystemFonts()
	if err != nil {
		fmt.Fprintf(os.Stderr, "bookofanswers: font init failed: %v\n", err)
		return 1
	}
	defer fb.Close()
	fmt.Fprintf(os.Stderr, "bookofanswers: serif=%s sans=%s\n", fb.SerifPath(), fb.SansPath())

	if *previewDir != "" {
		if err := runPreview(fb, *previewDir, *previewW, *previewH); err != nil {
			fmt.Fprintf(os.Stderr, "bookofanswers: preview failed: %v\n", err)
			return 1
		}
		return 0
	}

	eng := NewQuoteEngine(*dataDir)
	defer eng.SaveState()

	disp, err := epd.Open(*fbDev)
	if err != nil {
		fmt.Fprintf(os.Stderr, "bookofanswers: display init failed: %v\n", err)
		return 1
	}
	defer disp.Close()

	touch, err := input.OpenTouch(*touchDev, disp.Width(), disp.Height())
	if err != nil {
		fmt.Fprintf(os.Stderr, "bookofanswers: touch init failed: %v\n", err)
		return 1
	}
	defer touch.Close()

	powerCh, closePower := input.WatchPowerKey()
	defer closePower()

	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)

	if *startDelay > 0 {
		time.Sleep(*startDelay)
	}

	current := eng.DrawNext()
	showMenu := false
	refreshMode := func(isFlip, forceFull bool) epd.RefreshMode {
		if forceFull || (isFlip && eng.FullRefresh()) {
			return epd.RefreshFull
		}
		return epd.RefreshPartial
	}

	redraw := func(isFlip, forceFull bool) *CardLayout {
		layout := RenderCard(fb, disp.Width(), disp.Height(), current, eng.CardStyle(), time.Now(), showMenu, eng)
		if err := disp.Blit(layout.Canvas.Img, image.Rectangle{}, refreshMode(isFlip, forceFull)); err != nil {
			fmt.Fprintf(os.Stderr, "bookofanswers: blit error: %v\n", err)
		}
		return layout
	}

	layout := redraw(false, true)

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
			return 0
		case <-powerCh:
			fmt.Fprintln(os.Stderr, "bookofanswers: power key pressed, exiting cleanly")
			return 2
		case <-idleCh:
			fmt.Fprintln(os.Stderr, "bookofanswers: idle timeout reached, exiting cleanly")
			return 0
		case ev, ok := <-touch.Events():
			if !ok {
				return 0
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
						forceFull := false
						switch hit.Action {
						case "style:calendar":
							prev := eng.CardStyle()
							eng.SetCardStyle(StyleCalendar)
							forceFull = prev != eng.CardStyle()
						case "style:dark":
							prev := eng.CardStyle()
							eng.SetCardStyle(StyleDark)
							forceFull = prev != eng.CardStyle()
						case "mode:mixed":
							if eng.SetMode(ModeMixed) {
								current = eng.DrawNext()
							}
						case "mode:classic":
							if eng.SetMode(ModeClassic) {
								current = eng.DrawNext()
							}
						case "mode:rock":
							if eng.SetMode(ModeRock) {
								current = eng.DrawNext()
							}
						case "full:on":
							eng.SetFullRefresh(true)
						case "full:off":
							eng.SetFullRefresh(false)
						case "close_menu":
							showMenu = false
							forceFull = true
						case "exit":
							return 0
						}
						layout = redraw(false, forceFull)
						break
					}
				}
				if !handled && !pt.In(layout.PanelRect) {
					// Tapping outside settings panel closes menu back to card with full refresh to clear ghosting.
					showMenu = false
					layout = redraw(false, true)
				}
				continue
			}

			switch ev.Kind {
			case input.EventSwipeLeft, input.EventSwipeRight:
				current = eng.DrawNext()
				layout = redraw(true, false)
			case input.EventTap:
				if pt.In(layout.EmblemRect) {
					showMenu = true
					layout = redraw(false, false)
				} else if pt.In(layout.CardRect) {
					current = eng.DrawNext()
					layout = redraw(true, false)
				} else {
					// Tap outside card: exit immediately back to Kindle bookshelf.
					return 0
				}
			}
		}
	}
}

func runPreview(fb *ui.FontBook, outDir string, w, h int) error {
	if err := os.MkdirAll(outDir, 0755); err != nil {
		return err
	}
	eng := NewQuoteEngine("")
	sampleDate := time.Date(2026, 12, 15, 14, 30, 0, 0, time.Local)

	samples := []struct {
		name  string
		quote Quote
		style string
		menu  bool
	}{
		{
			name: "calendar-answer.png",
			quote: Quote{
				ZH:     "答案不在这一页，继续往前翻。",
				EN:     "The answer is not on this page; keep turning.",
				Source: "答案之书",
				Kind:   "classic",
			},
			style: StyleCalendar,
		},
		{
			name: "dark-answer.png",
			quote: Quote{
				ZH:     "风向正在改变，再等一等。",
				EN:     "The wind is shifting; wait a little longer.",
				Source: "答案之书",
				Kind:   "classic",
			},
			style: StyleDark,
		},
		{
			name: "rock-lyric.png",
			quote: Quote{
				ZH:     "如此生活三十年，直到大厦崩塌。",
				Source: "万能青年旅店 ·《杀死那个石家庄人》",
				Kind:   "rock",
			},
			style: StyleCalendar,
		},
		{
			name: "settings-overlay.png",
			quote: Quote{
				ZH:     "答案不在这一页，继续往前翻。",
				EN:     "The answer is not on this page; keep turning.",
				Source: "答案之书",
				Kind:   "classic",
			},
			style: StyleCalendar,
			menu:  true,
		},
	}

	for _, s := range samples {
		layout := RenderCard(fb, w, h, s.quote, s.style, sampleDate, s.menu, eng)
		dst := filepath.Join(outDir, s.name)
		f, err := os.Create(dst)
		if err != nil {
			return err
		}
		err = png.Encode(f, layout.Canvas.Img)
		f.Close()
		if err != nil {
			return err
		}
		fmt.Printf("wrote %s (%dx%d)\n", dst, w, h)
	}

	// Render bookshelf cover icon (600x900 2:3 hardcover)
	cover := RenderCoverIcon(fb, 600, 900)
	coverDst := filepath.Join(outDir, "cover-icon.png")
	cf, err := os.Create(coverDst)
	if err != nil {
		return err
	}
	err = png.Encode(cf, cover.Img)
	cf.Close()
	if err != nil {
		return err
	}
	fmt.Printf("wrote %s (600x900)\n", coverDst)
	return nil
}
