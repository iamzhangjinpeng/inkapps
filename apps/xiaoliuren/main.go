package main

import (
	"flag"
	"fmt"
	"image"
	"image/png"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/iamzhangjinpeng/inkapps/pkg/epd"
	"github.com/iamzhangjinpeng/inkapps/pkg/input"
	"github.com/iamzhangjinpeng/inkapps/pkg/screensaver"
	"github.com/iamzhangjinpeng/inkapps/pkg/ui"
)

// 起卦动画节奏（比网页版慢，适配墨水屏局刷，避免残影）。
const (
	castInitialMs     = 250
	castStepMs        = 210
	castPenultimateMs = 300
	castLastMs        = 460
	castHoldMs        = 500
	messageDuration   = 4 * time.Second
)

const (
	castEvStep = iota
	castEvLanded
	castEvFinished
)

type castEvent struct {
	token     int
	kind      int
	done      int
	total     int
	pos       int
	resultIdx int
}

func castDelayFor(remaining int) time.Duration {
	switch {
	case remaining <= 1:
		return castLastMs * time.Millisecond
	case remaining == 2:
		return castPenultimateMs * time.Millisecond
	default:
		return castStepMs * time.Millisecond
	}
}

// startCast 按原项目 start() 的节奏逐格走向三个落宫，并通过 out 通知主循环。
func startCast(values []int, token int, out chan<- castEvent) {
	positions, err := Divine(values)
	if err != nil {
		out <- castEvent{token: token, kind: castEvFinished}
		return
	}
	totalSteps := 0
	prev := 0
	for _, target := range positions {
		totalSteps += (target - prev + NumHexagrams) % NumHexagrams
		prev = target
	}

	time.Sleep(castInitialMs * time.Millisecond)
	if totalSteps == 0 {
		// 三个数字都停在原地，给一点停顿，避免看起来像没反应。
		time.Sleep(castHoldMs * time.Millisecond)
		for i := range positions {
			out <- castEvent{token: token, kind: castEvLanded, resultIdx: i, pos: positions[i]}
		}
		out <- castEvent{token: token, kind: castEvFinished}
		return
	}

	pos := 0
	done := 0
	for i, target := range positions {
		steps := (target - pos + NumHexagrams) % NumHexagrams
		for s := 0; s < steps; s++ {
			time.Sleep(castDelayFor(totalSteps - done))
			done++
			pos = (pos + 1) % NumHexagrams
			out <- castEvent{token: token, kind: castEvStep, done: done, total: totalSteps, pos: pos}
		}
		out <- castEvent{token: token, kind: castEvLanded, resultIdx: i, pos: pos}
	}
	out <- castEvent{token: token, kind: castEvFinished}
}

// mapPhysicalTouch 把物理竖屏触摸坐标映射为逻辑画布坐标（与 inkclock 一致）。
func mapPhysicalTouch(px, py, physW, physH int, rotated bool) image.Point {
	if !rotated {
		return image.Pt(px, py)
	}
	lx, ly := py, physW-1-px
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

func main() {
	os.Exit(run())
}

func run() int {
	dataDir := flag.String("data-dir", "/mnt/us/inkapps/xiaoliuren", "directory for config.json")
	fbDev := flag.String("fb", "/dev/fb0", "Linux framebuffer device")
	touchDev := flag.String("touch", "", "Linux evdev touchscreen device (auto-detect if empty)")
	idleTimeout := flag.Duration("idle-timeout", 3*time.Minute, "auto-exit after no touch input (0 disables)")
	startDelay := flag.Duration("start-delay", 450*time.Millisecond, "delay before first frame so Kindle bookshelf tap animation finishes")
	previewDir := flag.String("preview-dir", "", "render sample PNGs to this directory and exit")
	previewW := flag.Int("w", 1072, "preview portrait width (KPW4 default: 1072)")
	previewH := flag.Int("h", 1448, "preview portrait height (KPW4 default: 1448)")
	flag.Parse()

	fb, err := ui.LoadSystemFonts()
	if err != nil {
		fmt.Fprintf(os.Stderr, "xiaoliuren: font init failed: %v\n", err)
		return 1
	}
	defer fb.Close()

	if *previewDir != "" {
		if err := runPreview(fb, *previewDir, *previewW, *previewH); err != nil {
			fmt.Fprintf(os.Stderr, "xiaoliuren: preview failed: %v\n", err)
			return 1
		}
		return 0
	}

	store := NewConfigStore(*dataDir)

	disp, err := epd.Open(*fbDev)
	if err != nil {
		fmt.Fprintf(os.Stderr, "xiaoliuren: display init failed: %v\n", err)
		return 1
	}
	defer disp.Close()

	touch, err := input.OpenTouch(*touchDev, disp.Width(), disp.Height())
	if err != nil {
		fmt.Fprintf(os.Stderr, "xiaoliuren: touch init failed: %v\n", err)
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

	castCh := make(chan castEvent, 64)
	msgCh := make(chan int, 8)
	token := 0
	msgSeq := 0

	state := &ViewState{
		Current:    -1,
		EditField:  -1,
		TimeAnchor: time.Now(),
		Orient:     store.Orientation(),
	}

	notify := func(text string) {
		state.Message = text
		msgSeq++
		seq := msgSeq
		time.AfterFunc(messageDuration, func() {
			select {
			case msgCh <- seq:
			default:
			}
		})
	}
	clearMessage := func() {
		state.Message = ""
		msgSeq++
	}

	isRotated := func() bool {
		physW, physH := disp.Width(), disp.Height()
		landscape := store.Orientation() == OrientLandscape
		return landscape != (physW > physH)
	}

	redraw := func(full bool) *ScreenLayout {
		physW, physH := disp.Width(), disp.Height()
		logW, logH := physW, physH
		rotated := isRotated()
		if rotated {
			logW, logH = physH, physW
		}
		layout := RenderScreen(fb, logW, logH, state)
		img := layout.Canvas.Img
		if rotated {
			img = screensaver.Rotate90CW(img)
		}
		mode := epd.RefreshPartial
		if full {
			mode = epd.RefreshFull
		}
		if err := disp.Blit(img, image.Rectangle{}, mode); err != nil {
			fmt.Fprintf(os.Stderr, "xiaoliuren: blit error: %v\n", err)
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

	parseNumbers := func() ([]int, bool) {
		vals := make([]int, 3)
		for i, raw := range state.Numbers {
			if raw == "" {
				return nil, false
			}
			n, err := strconv.Atoi(raw)
			if err != nil || !IsValidInput(n) {
				return nil, false
			}
			vals[i] = n
		}
		return vals, true
	}

	beginCast := func() {
		vals, ok := parseNumbers()
		if !ok {
			notify("三个数字都要填 1~1000 的整数，道爷才算得动")
			layout = redraw(false)
			return
		}
		clearMessage()
		token++
		state.Running = true
		state.Results = nil
		state.Current = -1
		state.Status = ""
		state.Editing = false
		state.EditError = ""
		go startCast(vals, token, castCh)
		layout = redraw(true)
	}

	handleEditKey := func(action string) {
		switch {
		case strings.HasPrefix(action, actKeyDigit):
			d := action[len(actKeyDigit):]
			if len(state.EditText) < 4 {
				if state.EditText == "0" {
					state.EditText = ""
				}
				state.EditText += d
			}
			state.EditError = ""
		case action == actKeyBack:
			rs := []rune(state.EditText)
			if len(rs) > 0 {
				state.EditText = string(rs[:len(rs)-1])
			}
			state.EditError = ""
		case action == actKeyClear:
			state.EditText = ""
			state.EditError = ""
		case action == actKeyCancel:
			state.Editing = false
			state.EditError = ""
			layout = redraw(true)
			return
		case action == actKeyDone:
			if state.EditText == "" {
				state.Numbers[state.EditField] = ""
				state.Editing = false
				state.EditError = ""
				state.Results = nil
				state.Current = -1
				state.Status = ""
				layout = redraw(true)
				return
			}
			n, err := strconv.Atoi(state.EditText)
			if err != nil || !IsValidInput(n) {
				state.EditError = "请输入 1~1000 的整数"
				layout = redraw(false)
				return
			}
			state.Numbers[state.EditField] = strconv.Itoa(n)
			state.Editing = false
			state.EditError = ""
			state.Results = nil
			state.Current = -1
			state.Status = ""
			layout = redraw(true)
			return
		}
		layout = redraw(false)
	}

	fillLunarNumbers := func() {
		if state.Running {
			return
		}
		anchor := state.TimeAnchor
		if anchor.IsZero() {
			anchor = time.Now()
		}
		lr, err := LunarFromDate(anchor)
		if err != nil {
			notify(err.Error())
			layout = redraw(false)
			return
		}
		state.Numbers[0] = strconv.Itoa(lr.Month)
		state.Numbers[1] = strconv.Itoa(lr.Day)
		state.Numbers[2] = strconv.Itoa(lr.Shichen)
		state.Results = nil
		state.Current = -1
		state.Status = ""
		leap := ""
		if lr.Leap {
			leap = "闰"
		}
		notify(fmt.Sprintf("农历%s%d月%d日 %s时（%d / %d / %d）", leap, lr.Month, lr.Day,
			ShichenNames[lr.Shichen-1], lr.Month, lr.Day, lr.Shichen))
		layout = redraw(false)
	}

	for {
		select {
		case <-sigCh:
			return 0
		case <-powerCh:
			fmt.Fprintln(os.Stderr, "xiaoliuren: power key pressed, exiting cleanly")
			return 2
		case <-idleCh:
			fmt.Fprintln(os.Stderr, "xiaoliuren: idle timeout reached, exiting cleanly")
			return 3
		case seq := <-msgCh:
			if seq == msgSeq && state.Message != "" {
				state.Message = ""
				layout = redraw(false)
			}
		case ev := <-castCh:
			if ev.token != token {
				continue
			}
			switch ev.kind {
			case castEvStep:
				state.Current = ev.pos
				state.Status = fmt.Sprintf("第 %d / %d 步 · %s", ev.done, ev.total, Hexagrams[ev.pos].Key)
				layout = redraw(false)
			case castEvLanded:
				for len(state.Results) < ev.resultIdx {
					state.Results = append(state.Results, -1)
				}
				if len(state.Results) == ev.resultIdx {
					state.Results = append(state.Results, ev.pos)
				} else {
					state.Results[ev.resultIdx] = ev.pos
				}
				state.Current = ev.pos
				layout = redraw(false)
			case castEvFinished:
				state.Running = false
				state.Status = "起卦结果：" + resultKeys(state.Results)
				layout = redraw(true)
			}
		case ev, ok := <-touch.Events():
			if !ok {
				return 0
			}
			resetIdle()
			if ev.Kind != input.EventTap {
				continue
			}
			pt := mapPhysicalTouch(ev.X, ev.Y, disp.Width(), disp.Height(), isRotated())

			if state.ShowSettings {
				handled := false
				for _, hit := range layout.SettingsHits {
					if pt.In(hit.Rect) {
						handled = true
						switch {
						case hit.Action == actOrient+OrientPortrait:
							store.SetOrientation(OrientPortrait)
							state.Orient = store.Orientation()
							layout = redraw(true)
						case hit.Action == actOrient+OrientLandscape:
							store.SetOrientation(OrientLandscape)
							state.Orient = store.Orientation()
							layout = redraw(true)
						case hit.Action == actSettingsClose:
							state.ShowSettings = false
							layout = redraw(true)
						case hit.Action == actExit:
							return 0
						}
						break
					}
				}
				if handled {
					continue
				}
				if !pt.In(layout.PanelRect) {
					state.ShowSettings = false
					layout = redraw(true)
				}
				continue
			}

			if state.Editing {
				handled := false
				for _, hit := range layout.Hits {
					if pt.In(hit.Rect) {
						handled = true
						handleEditKey(hit.Action)
						break
					}
				}
				if !handled && !pt.In(layout.PanelRect) {
					state.Editing = false
					state.EditError = ""
					layout = redraw(true)
				}
				continue
			}

			if pt.In(layout.MenuRect) {
				state.ShowSettings = true
				layout = redraw(true)
				continue
			}

			for _, hit := range layout.Hits {
				if !pt.In(hit.Rect) {
					continue
				}
				action := hit.Action
				switch {
				case strings.HasPrefix(action, actField):
					idx, err := strconv.Atoi(action[len(actField):])
					if err == nil && idx >= 0 && idx < 3 && !state.Running {
						clearMessage()
						state.Editing = true
						state.EditField = idx
						state.EditText = state.Numbers[idx]
						state.EditError = ""
						layout = redraw(true)
					}
				case action == actCast:
					beginCast()
				case action == actReset:
					token++
					state.Running = false
					state.Results = nil
					state.Current = -1
					state.Status = ""
					state.Numbers = [3]string{}
					state.Editing = false
					state.EditError = ""
					clearMessage()
					layout = redraw(true)
				case action == actTimePrevDay:
					if !state.Running {
						state.TimeAnchor = state.TimeAnchor.AddDate(0, 0, -1)
						layout = redraw(false)
					}
				case action == actTimeNextDay:
					if !state.Running {
						state.TimeAnchor = state.TimeAnchor.AddDate(0, 0, 1)
						layout = redraw(false)
					}
				case action == actTimeNow:
					if !state.Running {
						state.TimeAnchor = time.Now()
						layout = redraw(false)
					}
				case action == actTimeToLunar:
					fillLunarNumbers()
				}
				break
			}
		}
	}
}

func resultKeys(results []int) string {
	keys := make([]string, 0, len(results))
	for _, pos := range results {
		if pos >= 0 && pos < len(Hexagrams) {
			keys = append(keys, Hexagrams[pos].Key)
		}
	}
	return strings.Join(keys, "、")
}

func runPreview(fb *ui.FontBook, outDir string, w, h int) error {
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}
	now := time.Date(2026, 12, 22, 19, 40, 0, 0, time.Local)
	base := ViewState{
		Current:    -1,
		EditField:  -1,
		TimeAnchor: now,
		Orient:     OrientPortrait,
	}

	mk := func(mut func(v *ViewState)) ViewState {
		v := base
		if mut != nil {
			mut(&v)
		}
		return v
	}

	samples := []struct {
		name string
		w, h int
		v    ViewState
	}{
		{"xiaoliuren-portrait-idle.png", w, h, mk(func(v *ViewState) {
			v.Numbers = [3]string{"3", "5", "8"}
		})},
		{"xiaoliuren-portrait-running.png", w, h, mk(func(v *ViewState) {
			v.Running = true
			v.Current = 2
			v.Numbers = [3]string{"3", "5", "8"}
			v.Status = "第 4 / 9 步 · 速喜"
			v.Results = []int{2}
		})},
		{"xiaoliuren-portrait-result.png", w, h, mk(func(v *ViewState) {
			v.Current = 1
			v.Numbers = [3]string{"3", "5", "8"}
			v.Results = []int{2, 0, 1}
			v.Status = "起卦结果：速喜、大安、留连"
		})},
		{"xiaoliuren-portrait-keypad.png", w, h, mk(func(v *ViewState) {
			v.Numbers = [3]string{"", "5", "8"}
			v.Editing = true
			v.EditField = 0
			v.EditText = "12"
		})},
		{"xiaoliuren-portrait-settings.png", w, h, mk(func(v *ViewState) {
			v.ShowSettings = true
		})},
		{"xiaoliuren-landscape-result.png", h, w, mk(func(v *ViewState) {
			v.Orient = OrientLandscape
			v.Current = 1
			v.Numbers = [3]string{"3", "5", "8"}
			v.Results = []int{2, 0, 1}
			v.Status = "起卦结果：速喜、大安、留连"
		})},
	}

	for _, s := range samples {
		layout := RenderScreen(fb, s.w, s.h, &s.v)
		dst := filepath.Join(outDir, s.name)
		if err := writePNG(dst, layout.Canvas.Img); err != nil {
			return err
		}
		fmt.Printf("wrote %s (%dx%d)\n", dst, s.w, s.h)
	}

	coverDst := filepath.Join(outDir, "xiaoliuren-cover.png")
	if err := writePNG(coverDst, RenderCoverIcon(fb, 600, 900).Img); err != nil {
		return err
	}
	fmt.Printf("wrote %s (600x900)\n", coverDst)
	return nil
}

func writePNG(path string, img image.Image) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := png.Encode(f, img); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
