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
	token         int
	kind          int
	done          int
	total         int
	pos           int
	resultIdx     int
	immediateNext bool // true when another event follows with zero delay so redundant blits can be folded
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

// castWait 等待指定时长；期间 ctx 被取消则返回 false。测试里可替换为立即返回。
var castWait = func(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func sendCastEvent(ctx context.Context, out chan<- castEvent, ev castEvent) bool {
	select {
	case out <- ev:
		return true
	case <-ctx.Done():
		return false
	}
}

// startCast 按原项目 start() 的节奏逐格走向三个落宫，并通过 out 通知主循环。
// ctx 取消（用户点「重新来过」或再次起卦）后立即退出，不再产生任何事件。
func startCast(ctx context.Context, values []int, token int, out chan<- castEvent) {
	positions, err := Divine(values)
	if err != nil {
		sendCastEvent(ctx, out, castEvent{token: token, kind: castEvFinished})
		return
	}
	totalSteps := 0
	prev := 0
	for _, target := range positions {
		totalSteps += (target - prev + NumHexagrams) % NumHexagrams
		prev = target
	}

	if !castWait(ctx, castInitialMs*time.Millisecond) {
		return
	}
	if totalSteps == 0 {
		// 三个数字都停在原地，给一点停顿，避免看起来像没反应。
		if !castWait(ctx, castHoldMs*time.Millisecond) {
			return
		}
		for i := range positions {
			if !sendCastEvent(ctx, out, castEvent{token: token, kind: castEvLanded, resultIdx: i, pos: positions[i], immediateNext: true}) {
				return
			}
		}
		sendCastEvent(ctx, out, castEvent{token: token, kind: castEvFinished})
		return
	}

	pos := 0
	done := 0
	for i, target := range positions {
		steps := (target - pos + NumHexagrams) % NumHexagrams
		for s := 0; s < steps; s++ {
			if !castWait(ctx, castDelayFor(totalSteps-done)) {
				return
			}
			done++
			pos = (pos + 1) % NumHexagrams
			if !sendCastEvent(ctx, out, castEvent{
				token:         token,
				kind:          castEvStep,
				done:          done,
				total:         totalSteps,
				pos:           pos,
				immediateNext: s == steps-1,
			}) {
				return
			}
		}
		landImmediate := i == len(positions)-1 || positions[i+1] == pos
		if !sendCastEvent(ctx, out, castEvent{
			token:         token,
			kind:          castEvLanded,
			resultIdx:     i,
			pos:           pos,
			immediateNext: landImmediate,
		}) {
			return
		}
	}
	sendCastEvent(ctx, out, castEvent{token: token, kind: castEvFinished})
}

// applyCastEvent mutates state for a single cast event and reports whether to redraw now and whether full refresh is needed.
func applyCastEvent(state *ViewState, ev castEvent) (redraw bool, full bool) {
	switch ev.kind {
	case castEvStep:
		state.Current = ev.pos
		state.Status = fmt.Sprintf("第 %d / %d 步 · %s", ev.done, ev.total, Hexagrams[ev.pos].Key)
		return !ev.immediateNext, false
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
		return !ev.immediateNext, false
	case castEvFinished:
		state.Running = false
		if len(state.Results) > 0 {
			state.Status = "起卦结果：" + resultKeys(state.Results)
		} else {
			state.Status = ""
		}
		return true, true
	default:
		return false, false
	}
}

// mapPhysicalTouch 把物理竖屏触摸坐标映射为逻辑画布坐标（与 inkclock 一致）。
func mapPhysicalTouch(px, py, physW, physH int, rotated bool) image.Point {
	if !rotated {
		if px < 0 {
			px = 0
		} else if px >= physW {
			px = physW - 1
		}
		if py < 0 {
			py = 0
		} else if py >= physH {
			py = physH - 1
		}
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
	token := 0
	cancelCast := func() {}

	state := &ViewState{
		Current:    -1,
		EditField:  -1,
		TimeAnchor: time.Now(),
		Orient:     store.Orientation(),
	}

	var msgTimer *time.Timer
	var msgTimeout <-chan time.Time
	stopMsgTimer := func() {
		if msgTimer != nil {
			if !msgTimer.Stop() {
				select {
				case <-msgTimer.C:
				default:
				}
			}
		}
		msgTimeout = nil
	}
	notify := func(text string) {
		state.Message = text
		stopMsgTimer()
		msgTimer = time.NewTimer(messageDuration)
		msgTimeout = msgTimer.C
	}
	clearMessage := func() {
		state.Message = ""
		stopMsgTimer()
	}
	defer stopMsgTimer()

	clearResults := func() {
		state.Results = nil
		state.Current = -1
		state.Status = ""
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

	defer func() { cancelCast() }()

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
		cancelCast()
		token++
		ctx, cancel := context.WithCancel(context.Background())
		cancelCast = cancel
		state.Running = true
		state.Results = nil
		state.Current = -1
		state.Status = ""
		state.Editing = false
		state.EditField = -1
		state.EditError = ""
		// Complete the initial full refresh before starting the animation goroutine so steps don't queue and burst.
		layout = redraw(true)
		go startCast(ctx, vals, token, castCh)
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
		state.NumbersFollowLunar = true
		clearResults()
		notify(lunarNotice(lr))
		layout = redraw(false)
	}

	// changeTime 切换基准日期/时刻；若数字仍由农历自动填充，则同步重算，避免日期与数字不一致。
	changeTime := func(t time.Time) {
		if state.Running {
			return
		}
		clearMessage()
		if msg := syncLunarForTime(state, t); msg != "" {
			notify(msg)
		}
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
		case <-msgTimeout:
			if state.Message != "" {
				state.Message = ""
				layout = redraw(false)
			}
			msgTimeout = nil
		case ev := <-castCh:
			if ev.token != token {
				continue
			}
			needRedraw, needFull := applyCastEvent(state, ev)
		drainCast:
			for {
				select {
				case next := <-castCh:
					if next.token != token {
						continue
					}
					r, f := applyCastEvent(state, next)
					needRedraw = r
					if f {
						needFull = true
					}
				default:
					break drainCast
				}
			}
			if needRedraw {
				layout = redraw(needFull)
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
				if state.EditField < 0 || state.EditField >= len(state.Numbers) {
					state.Editing = false
					state.EditField = -1
					state.EditError = ""
					layout = redraw(true)
					continue
				}
				handled := false
				for _, hit := range layout.Hits {
					if pt.In(hit.Rect) {
						handled = true
						full := applyEditKey(state, hit.Action)
						layout = redraw(full)
						break
					}
				}
				if !handled && !pt.In(layout.PanelRect) {
					state.Editing = false
					state.EditField = -1
					state.EditError = ""
					layout = redraw(true)
				}
				continue
			}

			if pt.In(layout.MenuRect) {
				if state.Running {
					cancelCast()
					cancelCast = func() {}
					token++
					state.Running = false
					clearResults()
				}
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
					cancelCast()
					cancelCast = func() {}
					token++
					state.Running = false
					clearResults()
					state.Numbers = [3]string{}
					state.NumbersFollowLunar = false
					state.Editing = false
					state.EditField = -1
					state.EditError = ""
					clearMessage()
					layout = redraw(true)
				case action == actTimePrevDay:
					changeTime(state.TimeAnchor.AddDate(0, 0, -1))
				case action == actTimeNextDay:
					changeTime(state.TimeAnchor.AddDate(0, 0, 1))
				case action == actTimeNow:
					changeTime(time.Now())
				case action == actTimeToLunar:
					fillLunarNumbers()
				}
				break
			}
		}
	}
}

// lunarNotice 生成「农历→数字」成功后的状态提示文案。
func lunarNotice(lr LunarResult) string {
	return fmt.Sprintf("农历%s%s %s时（%d / %d / %d）", LunarMonthText(lr), lunarDayLabel(lr.Day),
		ShichenNames[lr.Shichen-1], lr.Month, lr.Day, lr.Shichen)
}

// syncLunarForTime 将基准时间切到 t，清空旧结果；若数字仍跟随农历自动填充，
// 则按 t 重新计算数字。返回需要提示给用户的文案（为空表示无需提示）。
func syncLunarForTime(v *ViewState, t time.Time) string {
	v.TimeAnchor = t
	if !v.NumbersFollowLunar {
		return ""
	}
	// 只有数字真正跟随农历重算时，旧卦果才失效。
	v.Results = nil
	v.Current = -1
	v.Status = ""
	lr, err := LunarFromDate(t)
	if err != nil {
		v.Numbers = [3]string{}
		v.NumbersFollowLunar = false
		return err.Error()
	}
	v.Numbers[0] = strconv.Itoa(lr.Month)
	v.Numbers[1] = strconv.Itoa(lr.Day)
	v.Numbers[2] = strconv.Itoa(lr.Shichen)
	return lunarNotice(lr)
}

// applyEditKey 处理数字键盘的一次按键，返回是否需要整屏刷新。
// 调用前需保证 v.Editing 为 true 且 v.EditField 合法。
func applyEditKey(v *ViewState, action string) bool {
	switch {
	case strings.HasPrefix(action, actKeyDigit):
		d := action[len(actKeyDigit):]
		if len(v.EditText) < 4 {
			if v.EditText == "0" {
				v.EditText = ""
			}
			v.EditText += d
		}
		v.EditError = ""
		return false
	case action == actKeyBack:
		rs := []rune(v.EditText)
		if len(rs) > 0 {
			v.EditText = string(rs[:len(rs)-1])
		}
		v.EditError = ""
		return false
	case action == actKeyClear:
		v.EditText = ""
		v.EditError = ""
		return false
	case action == actKeyCancel:
		v.EditText = ""
		v.EditError = ""
		v.Editing = false
		v.EditField = -1
		return true
	case action == actKeyDone:
		field := v.EditField
		if field < 0 || field >= len(v.Numbers) {
			v.Editing = false
			v.EditField = -1
			v.EditError = ""
			return true
		}
		if v.EditText == "" {
			v.Numbers[field] = ""
			v.NumbersFollowLunar = false
			v.Results = nil
			v.Current = -1
			v.Status = ""
			v.Editing = false
			v.EditField = -1
			v.EditError = ""
			return true
		}
		n, err := strconv.Atoi(v.EditText)
		if err != nil || !IsValidInput(n) {
			v.EditError = "请输入 1~1000 的整数"
			return false
		}
		v.Numbers[field] = strconv.Itoa(n)
		v.NumbersFollowLunar = false
		v.Results = nil
		v.Current = -1
		v.Status = ""
		v.Editing = false
		v.EditField = -1
		v.EditError = ""
		return true
	default:
		return false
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
