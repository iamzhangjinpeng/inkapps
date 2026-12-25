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
	"github.com/iamzhangjinpeng/inkapps/pkg/screensaver"
	"github.com/iamzhangjinpeng/inkapps/pkg/ui"
)

// mapPhysicalTouch converts physical portrait framebuffer coordinates (px, py)
// into logical canvas coordinates matching screensaver.Rotate90CW when landscape is true.
func mapPhysicalTouch(px, py, physW, physH int, landscape bool) image.Point {
	if !landscape {
		return image.Pt(px, py)
	}
	lx := py
	ly := physW - 1 - px
	if lx < 0 {
		lx = 0
	} else if lx >= physH {
		lx = physH - 1
	}
	if ly < 0 {
		ly = 0
	} else if ly >= physW {
		ly = physW - 1
	}
	return image.Pt(lx, ly)
}

func nextMinuteDelay(now time.Time) time.Duration {
	next := now.Truncate(time.Minute).Add(time.Minute + 50*time.Millisecond)
	d := next.Sub(now)
	if d < 50*time.Millisecond {
		return 50 * time.Millisecond
	}
	return d
}

func isLowBattery(pct, threshold int) bool {
	return threshold > 0 && pct >= 0 && pct <= threshold
}

// pausePomodoro flushes any already-elapsed completion before pausing an active Pomodoro,
// so switching modes or tapping pause right at expiry records the tomato instead of dropping it.
func pausePomodoro(now time.Time, pomo *PomodoroState, store *ClockStore) (completedWork bool) {
	if !pomo.Running {
		return false
	}
	completedWork, completedPhase := pomo.Tick(now, store.WorkMins(), store.BreakMins())
	if completedWork {
		store.IncrementCompleted()
	}
	if !completedPhase {
		pomo.Toggle(now)
	}
	return completedWork
}

func main() {
	os.Exit(run())
}

func run() int {
	dataDir := flag.String("data-dir", "/mnt/us/inkapps/inkclock", "directory for config.json")
	fbDev := flag.String("fb", "/dev/fb0", "Linux framebuffer device")
	touchDev := flag.String("touch", "", "Linux evdev touchscreen device (auto-detect if empty)")
	minBattery := flag.Int("min-battery", 5, "auto-exit when battery percentage is at or below this threshold (0 disables)")
	startDelay := flag.Duration("start-delay", 450*time.Millisecond, "delay before first frame so Kindle bookshelf tap animation finishes")
	previewDir := flag.String("preview-dir", "", "render sample PNGs to this directory and exit")
	previewW := flag.Int("w", 1072, "preview portrait width (KPW4 default: 1072)")
	previewH := flag.Int("h", 1448, "preview portrait height (KPW4 default: 1448)")
	flag.Parse()

	store := NewClockStore(*dataDir)

	fb, err := ui.LoadSystemFonts()
	if err != nil {
		fmt.Fprintf(os.Stderr, "inkclock: font init failed: %v\n", err)
		return 1
	}
	defer fb.Close()

	if *previewDir != "" {
		if err := runPreview(fb, *previewDir, *previewW, *previewH); err != nil {
			fmt.Fprintf(os.Stderr, "inkclock: preview failed: %v\n", err)
			return 1
		}
		return 0
	}

	if batt := screensaver.ReadBatteryPercent(); isLowBattery(batt, *minBattery) {
		fmt.Fprintf(os.Stderr, "inkclock: battery %d%% <= %d%%, exiting cleanly\n", batt, *minBattery)
		return 0
	}

	disp, err := epd.Open(*fbDev)
	if err != nil {
		fmt.Fprintf(os.Stderr, "inkclock: display init failed: %v\n", err)
		return 1
	}
	defer disp.Close()

	touch, err := input.OpenTouch(*touchDev, disp.Width(), disp.Height())
	if err != nil {
		fmt.Fprintf(os.Stderr, "inkclock: touch init failed: %v\n", err)
		return 1
	}
	defer touch.Close()

	powerCh, closePower := input.WatchPowerKey()
	defer closePower()

	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)

	// Inhibit auto-sleep while acting as a desk clock; guaranteed to restore on exit.
	sleepGuard := screensaver.AcquireSleepGuard("inkclock")
	defer sleepGuard.Release()

	if *startDelay > 0 {
		time.Sleep(*startDelay)
	}

	pomo := NewPomodoroState(store.WorkMins())
	showMenu := false
	partialTicks := 0

	redraw := func(full bool) *ScreenLayout {
		return redrawWithBattery(fb, disp, store, pomo, screensaver.ReadBatteryPercent(), showMenu, full, &partialTicks)
	}

	layout := redraw(true)

	// Drain any stale launch taps buffered during the bookshelf animation.
drainInit:
	for {
		select {
		case <-touch.Events():
		default:
			break drainInit
		}
	}

	var battCh <-chan time.Time
	if *minBattery > 0 {
		battTicker := time.NewTicker(5 * time.Minute)
		defer battTicker.Stop()
		battCh = battTicker.C
	}

	var tickTimer *time.Timer
	var tickCh <-chan time.Time
	scheduleTick := func() {
		if tickTimer != nil {
			if !tickTimer.Stop() {
				select {
				case <-tickTimer.C:
				default:
				}
			}
		}
		now := time.Now()
		var d time.Duration
		if store.Mode() == ModeClock {
			d = nextMinuteDelay(now)
		} else if pomo.Running {
			d = pomo.NextTickDelay(now)
		} else {
			tickCh = nil
			return
		}
		if tickTimer == nil {
			tickTimer = time.NewTimer(d)
		} else {
			tickTimer.Reset(d)
		}
		tickCh = tickTimer.C
	}
	scheduleTick()
	defer func() {
		if tickTimer != nil {
			tickTimer.Stop()
		}
	}()

	for {
		select {
		case <-sigCh:
			return 0
		case <-powerCh:
			fmt.Fprintln(os.Stderr, "inkclock: power key pressed, exiting cleanly")
			return 2
		case <-battCh:
			if batt := screensaver.ReadBatteryPercent(); isLowBattery(batt, *minBattery) {
				fmt.Fprintf(os.Stderr, "inkclock: battery %d%% <= %d%%, exiting cleanly\n", batt, *minBattery)
				return 0
			}
		case <-tickCh:
			now := time.Now()
			batt := screensaver.ReadBatteryPercent()
			if isLowBattery(batt, *minBattery) {
				fmt.Fprintf(os.Stderr, "inkclock: battery %d%% <= %d%%, exiting cleanly\n", batt, *minBattery)
				return 0
			}
			store.RolloverDaily(now)
			full := false
			if store.Mode() == ModePomodoro {
				completedWork, completedPhase := pomo.Tick(now, store.WorkMins(), store.BreakMins())
				if completedWork {
					store.IncrementCompleted()
				}
				if completedPhase || (partialTicks >= 30 && pomo.Remaining > 10*time.Second) {
					full = true
				}
			} else if now.In(beijingLoc).Minute() == 0 || partialTicks >= 30 {
				// Full refresh on the hour (or every 30 partial updates) to clear any e-ink ghosting.
				full = true
			}
			if !showMenu {
				layout = redrawWithBattery(fb, disp, store, pomo, batt, showMenu, full, &partialTicks)
			}
			scheduleTick()
		case ev, ok := <-touch.Events():
			if !ok {
				return 0
			}
			if ev.Kind != input.EventTap {
				continue
			}
			physW, physH := disp.Width(), disp.Height()
			needRotate := (store.Orientation() == OrientLandscape) != (physW > physH)
			pt := mapPhysicalTouch(ev.X, ev.Y, physW, physH, needRotate)

			if showMenu {
				handled := false
				for _, hit := range layout.SettingsHits {
					if pt.In(hit.Rect) {
						handled = true
						switch hit.Action {
						case "mode:clock":
							pausePomodoro(time.Now(), pomo, store)
							store.SetMode(ModeClock)
						case "mode:pomodoro":
							store.SetMode(ModePomodoro)
						case "orient:landscape":
							store.SetOrientation(OrientLandscape)
						case "orient:portrait":
							store.SetOrientation(OrientPortrait)
						case "theme:light":
							store.SetTheme(ThemeLight)
						case "theme:dark":
							store.SetTheme(ThemeDark)
						case "preset:25":
							if store.SetPreset(25, 5) {
								pomo.Reset(PhaseWork, 25)
							}
						case "preset:45":
							if store.SetPreset(45, 10) {
								pomo.Reset(PhaseWork, 45)
							}
						case "ring:fill":
							store.SetRingStyle(RingFill)
						case "ring:drain":
							store.SetRingStyle(RingDrain)
						case "close_menu":
							showMenu = false
						case "exit":
							return 0
						}
						layout = redraw(true)
						scheduleTick()
						break
					}
				}
				if !handled && !pt.In(layout.PanelRect) {
					showMenu = false
					layout = redraw(true)
				}
				continue
			}

			if pt.In(layout.MenuRect) {
				showMenu = true
				layout = redraw(store.Theme() == ThemeDark)
				continue
			}
			for _, hit := range layout.ActionHits {
				if pt.In(hit.Rect) {
					switch hit.Action {
					case "mode:clock":
						if store.Mode() != ModeClock {
							pausePomodoro(time.Now(), pomo, store)
							store.SetMode(ModeClock)
							layout = redraw(true)
							scheduleTick()
						}
					case "mode:pomodoro":
						if store.Mode() != ModePomodoro {
							store.SetMode(ModePomodoro)
							layout = redraw(true)
							scheduleTick()
						}
					case "pomo:toggle":
						now := time.Now()
						full := false
						if pomo.Running {
							full = pausePomodoro(now, pomo, store)
						} else {
							pomo.Toggle(now)
						}
						layout = redraw(full)
						scheduleTick()
					case "pomo:reset":
						if pomo.Phase == PhaseBreak {
							pomo.Reset(PhaseBreak, store.BreakMins())
						} else {
							pomo.Reset(PhaseWork, store.WorkMins())
						}
						layout = redraw(true)
						scheduleTick()
					}
					break
				}
			}
		}
	}
}

func redrawWithBattery(
	fb *ui.FontBook,
	disp epd.Display,
	store *ClockStore,
	pomo *PomodoroState,
	batteryPct int,
	showMenu bool,
	full bool,
	partialTicks *int,
) *ScreenLayout {
	physW, physH := disp.Width(), disp.Height()
	needRotate := (store.Orientation() == OrientLandscape) != (physW > physH)
	logW, logH := physW, physH
	if needRotate {
		logW, logH = physH, physW
	}
	layout := RenderClockScreen(fb, logW, logH, time.Now(), store, pomo, batteryPct, showMenu)
	img := layout.Canvas.Img
	if needRotate {
		img = screensaver.Rotate90CW(img)
	}
	mode := epd.RefreshPartial
	if full {
		mode = epd.RefreshFull
		*partialTicks = 0
	} else {
		*partialTicks++
	}
	if err := disp.Blit(img, image.Rectangle{}, mode); err != nil {
		fmt.Fprintf(os.Stderr, "inkclock: blit error: %v\n", err)
	}
	return layout
}

func runPreview(fb *ui.FontBook, outDir string, w, h int) error {
	if err := os.MkdirAll(outDir, 0755); err != nil {
		return err
	}
	sampleNow := time.Date(2026, 12, 16, 10, 42, 0, 0, beijingLoc)

	// 1. Landscape Light Flip Clock (1448x1072)
	s1 := NewClockStore("")
	s1.cfg.Mode = ModeClock
	s1.cfg.Theme = ThemeLight
	s1.cfg.Orientation = OrientLandscape
	p1 := NewPomodoroState(25)

	// 2. Landscape Dark Flip Clock (1448x1072)
	s2 := NewClockStore("")
	s2.cfg.Mode = ModeClock
	s2.cfg.Theme = ThemeDark
	s2.cfg.Orientation = OrientLandscape

	// 3. Portrait Light Pomodoro (1072x1448)
	s3 := NewClockStore("")
	s3.cfg.Mode = ModePomodoro
	s3.cfg.Theme = ThemeLight
	s3.cfg.Orientation = OrientPortrait
	s3.cfg.CompletedToday = 3
	p3 := NewPomodoroState(25)
	p3.Running = true
	p3.Remaining = 18*time.Minute + 30*time.Second

	samples := []struct {
		name string
		img  *image.Gray
	}{
		{"inkclock-landscape-light.png", RenderClockScreen(fb, h, w, sampleNow, s1, p1, 86, false).Canvas.Img},
		{"inkclock-landscape-dark.png", RenderClockScreen(fb, h, w, sampleNow, s2, p1, 86, false).Canvas.Img},
		{"inkclock-portrait-pomo.png", RenderClockScreen(fb, w, h, sampleNow, s3, p3, 86, false).Canvas.Img},
		{"inkclock-landscape-pomo.png", RenderClockScreen(fb, h, w, sampleNow, s3, p3, 86, false).Canvas.Img},
		{"inkclock-cover.png", RenderCoverIcon(fb, 600, 900).Img},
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
