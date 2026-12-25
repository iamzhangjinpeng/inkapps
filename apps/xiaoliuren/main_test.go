package main

import (
	"context"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/iamzhangjinpeng/inkapps/pkg/screensaver"
	"github.com/iamzhangjinpeng/inkapps/pkg/ui"
)

func TestMapPhysicalTouch(t *testing.T) {
	// 竖屏：原样返回。
	if got := mapPhysicalTouch(10, 20, 1072, 1448, false); got != image.Pt(10, 20) {
		t.Fatalf("unrotated = %v", got)
	}
	// 横屏（逻辑画布旋转 90° 回竖屏物理坐标）：(lx,ly) = (py, physW-1-px)。
	if got := mapPhysicalTouch(100, 300, 1072, 1448, true); got != image.Pt(300, 1072-1-100) {
		t.Fatalf("rotated = %v", got)
	}
	// 越界时夹回边界。
	if got := mapPhysicalTouch(0, 5000, 1000, 800, true); got != image.Pt(799, 999) {
		t.Fatalf("clamped = %v", got)
	}
}

func TestApplyEditKey(t *testing.T) {
	newState := func(editText string) *ViewState {
		return &ViewState{
			Numbers:            [3]string{"", "5", "8"},
			NumbersFollowLunar: true,
			Editing:            true,
			EditField:          0,
			EditText:           editText,
			Results:            []int{1, 2, 3},
			Current:            1,
			Status:             "旧结果",
		}
	}

	v := newState("")
	for _, a := range []string{actKeyDigit + "1", actKeyDigit + "2", actKeyDigit + "3", actKeyDigit + "4", actKeyDigit + "5"} {
		if full := applyEditKey(v, a); full {
			t.Fatal("digit key should be partial refresh")
		}
	}
	if v.EditText != "1234" {
		t.Fatalf("max 4 digits, got %q", v.EditText)
	}
	v = newState("")
	applyEditKey(v, actKeyDigit+"0")
	applyEditKey(v, actKeyDigit+"7")
	if v.EditText != "7" {
		t.Fatalf("leading zero should be replaced, got %q", v.EditText)
	}
	applyEditKey(v, actKeyBack)
	if v.EditText != "" {
		t.Fatalf("backspace: %q", v.EditText)
	}

	// 非法值：保留编辑态并给出错误提示。
	v = newState("1001")
	if full := applyEditKey(v, actKeyDone); full || !v.Editing || v.EditError == "" {
		t.Fatalf("invalid value: full=%v editing=%v err=%q", full, v.Editing, v.EditError)
	}
	// 合法值：写回并清空结果。
	v = newState("12")
	if full := applyEditKey(v, actKeyDone); !full {
		t.Fatal("valid done should full refresh")
	}
	if v.Numbers[0] != "12" || v.Editing || v.EditField != -1 || v.Results != nil || v.Status != "" || v.NumbersFollowLunar {
		t.Fatalf("done state = %+v", v)
	}
	// 上限 1000 合法，且手动修改后不再跟随农历。
	v = newState("1000")
	if full := applyEditKey(v, actKeyDone); !full || v.Numbers[0] != "1000" || v.NumbersFollowLunar {
		t.Fatalf("upper bound done = %+v", v)
	}
	// 空值确定：清空该格。
	v = newState("")
	applyEditKey(v, actKeyDone)
	if v.Numbers[0] != "" || v.Editing {
		t.Fatalf("empty done = %+v", v)
	}
	// 取消：丢弃输入，不改写原值。
	v = newState("99")
	applyEditKey(v, actKeyCancel)
	if v.Numbers[0] != "" || v.Editing || v.EditField != -1 {
		t.Fatalf("cancel = %+v", v)
	}
	// 越界字段不应 panic。
	v = newState("1")
	v.EditField = 9
	if full := applyEditKey(v, actKeyDone); !full || v.Editing {
		t.Fatalf("out-of-range field = %+v", v)
	}
}

func TestMapPhysicalTouchClampsUnrotated(t *testing.T) {
	if got := mapPhysicalTouch(-5, 5000, 1072, 1448, false); got != image.Pt(0, 1447) {
		t.Fatalf("clamped top-left = %v", got)
	}
	if got := mapPhysicalTouch(5000, -3, 1072, 1448, false); got != image.Pt(1071, 0) {
		t.Fatalf("clamped bottom-right = %v", got)
	}
}

// 用真实的 Rotate90CW 结果验证横屏触摸反推，避免旋转方向变更后测试仍假通过。
func TestLandscapeTouchMatchesRotate90CW(t *testing.T) {
	physW, physH := 1072, 1448
	logical := image.NewGray(image.Rect(0, 0, physH, physW))
	want := image.Pt(300, 200)
	logical.SetGray(want.X, want.Y, color.Gray{Y: 255})
	rot := screensaver.Rotate90CW(logical)

	phys := image.Pt(-1, -1)
	for y := rot.Rect.Min.Y; y < rot.Rect.Max.Y && phys.X < 0; y++ {
		for x := rot.Rect.Min.X; x < rot.Rect.Max.X; x++ {
			if rot.GrayAt(x, y).Y == 255 {
				phys = image.Pt(x, y)
				break
			}
		}
	}
	if phys.X < 0 {
		t.Fatal("rotated marker not found")
	}
	if got := mapPhysicalTouch(phys.X, phys.Y, physW, physH, true); got != want {
		t.Fatalf("touch %v mapped to %v, want %v", phys, got, want)
	}
}

func TestSyncLunarForTime(t *testing.T) {
	anchor := time.Date(2026, 12, 22, 12, 0, 0, 0, time.Local)
	next := anchor.AddDate(0, 0, 1)
	want, err := LunarFromDate(next)
	if err != nil {
		t.Fatal(err)
	}
	v := &ViewState{
		TimeAnchor:         anchor,
		Numbers:            [3]string{"11", "14", "7"},
		NumbersFollowLunar: true,
		Results:            []int{2, 0, 1},
		Current:            1,
		Status:             "旧结果",
	}
	msg := syncLunarForTime(v, next)
	wantNums := [3]string{strconv.Itoa(want.Month), strconv.Itoa(want.Day), strconv.Itoa(want.Shichen)}
	if v.Numbers != wantNums {
		t.Fatalf("numbers = %v, want %v", v.Numbers, wantNums)
	}
	if msg == "" || v.TimeAnchor != next || v.Results != nil || v.Current != -1 || v.Status != "" {
		t.Fatalf("unexpected state after sync: msg=%q state=%+v", msg, v)
	}

	// 手动输入的数字和当前结果不应被日期切换覆盖或清空。
	manual := &ViewState{
		Numbers: [3]string{"1", "2", "3"}, NumbersFollowLunar: false,
		Results: []int{2, 0, 1}, Current: 1, Status: "旧结果",
	}
	if msg := syncLunarForTime(manual, next); msg != "" || manual.Numbers != [3]string{"1", "2", "3"} {
		t.Fatalf("manual numbers changed: msg=%q numbers=%v", msg, manual.Numbers)
	}
	if manual.Results == nil || manual.Current != 1 || manual.Status != "旧结果" {
		t.Fatalf("manual result cleared by time change: %+v", manual)
	}

	// 日期越界：清空跟随农历的数字并解除跟随。
	edge := &ViewState{Numbers: [3]string{"11", "14", "7"}, NumbersFollowLunar: true}
	if msg := syncLunarForTime(edge, time.Date(1800, 1, 1, 12, 0, 0, 0, time.Local)); msg == "" || edge.Numbers != [3]string{} || edge.NumbersFollowLunar {
		t.Fatalf("out-of-range sync = %+v msg=%q", edge, msg)
	}
}

func TestResultKeys(t *testing.T) {
	if got := resultKeys([]int{2, 0, 1}); got != "速喜、大安、留连" {
		t.Fatalf("got %q", got)
	}
	if got := resultKeys([]int{-1, 9}); got != "" {
		t.Fatalf("invalid indices should be skipped, got %q", got)
	}
}

func TestStartCastSequenceAndCancel(t *testing.T) {
	orig := castWait
	castWait = func(ctx context.Context, d time.Duration) bool { return ctx.Err() == nil }
	defer func() { castWait = orig }()

	out := make(chan castEvent, 64)
	startCast(context.Background(), []int{3, 5, 8}, 7, out)
	close(out)

	var steps, landed []castEvent
	var finished bool
	for ev := range out {
		if ev.token != 7 {
			t.Fatalf("wrong token: %d", ev.token)
		}
		switch ev.kind {
		case castEvStep:
			steps = append(steps, ev)
		case castEvLanded:
			landed = append(landed, ev)
		case castEvFinished:
			finished = true
		}
	}
	if !finished || len(landed) != 3 {
		t.Fatalf("finished=%v landed=%d", finished, len(landed))
	}
	// 3/5/8 → 速喜(2)、大安(0)、留连(1)，共 2+4+1 = 7 步。
	if len(steps) != 7 {
		t.Fatalf("steps = %d, want 7", len(steps))
	}
	for i, want := range []int{2, 0, 1} {
		if landed[i].resultIdx != i || landed[i].pos != want {
			t.Errorf("landed[%d] = %+v, want pos %d", i, landed[i], want)
		}
	}

	// 三个 1 全部原地：无 step，三个 landed 都在大安。
	out2 := make(chan castEvent, 16)
	startCast(context.Background(), []int{1, 1, 1}, 8, out2)
	close(out2)
	for ev := range out2 {
		if ev.kind == castEvStep {
			t.Fatalf("unexpected step for all-ones cast: %+v", ev)
		}
	}

	// 已取消的 ctx：不产生任何事件。
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	out3 := make(chan castEvent, 4)
	startCast(ctx, []int{3, 5, 8}, 9, out3)
	if len(out3) != 0 {
		t.Fatalf("cancelled cast emitted %d events", len(out3))
	}
}

func TestStartCastMidFlightCancelAndRedrawFolding(t *testing.T) {
	orig := castWait
	defer func() { castWait = orig }()

	// 1. Mid-cast cancellation: cancel after 2 waits and verify goroutine stops cleanly without finishing.
	ctx, cancel := context.WithCancel(context.Background())
	waits := 0
	castWait = func(c context.Context, d time.Duration) bool {
		if c.Err() != nil {
			return false
		}
		waits++
		if waits == 3 {
			cancel()
			return false
		}
		return true
	}
	out := make(chan castEvent, 64)
	startCast(ctx, []int{3, 5, 8}, 11, out)
	close(out)

	var got []castEvent
	for ev := range out {
		got = append(got, ev)
		if ev.kind == castEvFinished {
			t.Fatalf("mid-cancelled cast must not emit finished event")
		}
	}
	// Initial wait (1) + step 1 wait (2) -> 1 step emitted; step 2 wait (3) cancels.
	if len(got) != 1 || got[0].kind != castEvStep {
		t.Fatalf("expected 1 step before mid-cast cancel, got %+v", got)
	}

	// 2. Zero-delay redraw folding: 3/5/8 has 7 steps + 3 landed + 1 finished = 11 events,
	//    but should only trigger 7 redraws (one per timed step, folding step->landed->finished).
	castWait = func(c context.Context, d time.Duration) bool { return c.Err() == nil }
	out2 := make(chan castEvent, 64)
	startCast(context.Background(), []int{3, 5, 8}, 12, out2)
	close(out2)

	st := &ViewState{Current: -1, Running: true}
	redraws, fulls := 0, 0
	for ev := range out2 {
		r, f := applyCastEvent(st, ev)
		if r {
			redraws++
		}
		if f {
			fulls++
		}
	}
	if redraws != 7 || fulls != 1 || st.Running || len(st.Results) != 3 {
		t.Fatalf("folded redraws=%d fulls=%d running=%v results=%v", redraws, fulls, st.Running, st.Results)
	}

	// 3. All-ones cast [1,1,1] should fold 3 landed + finished into a single full redraw.
	out3 := make(chan castEvent, 16)
	startCast(context.Background(), []int{1, 1, 1}, 13, out3)
	close(out3)
	st3 := &ViewState{Current: -1, Running: true}
	redraws3, fulls3 := 0, 0
	for ev := range out3 {
		r, f := applyCastEvent(st3, ev)
		if r {
			redraws3++
		}
		if f {
			fulls3++
		}
	}
	if redraws3 != 1 || fulls3 != 1 || len(st3.Results) != 3 {
		t.Fatalf("all-ones folded redraws=%d fulls=%d results=%v", redraws3, fulls3, st3.Results)
	}
}

func TestConfigCorruptFallbackAndPersist(t *testing.T) {
	dir := t.TempDir()
	// 损坏的 JSON 回退默认竖屏。
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte("{oops"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := NewConfigStore(dir)
	if s.Orientation() != OrientPortrait {
		t.Fatalf("corrupt config should fall back to portrait, got %q", s.Orientation())
	}
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"orientation":"bogus"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if NewConfigStore(dir).Orientation() != OrientPortrait {
		t.Fatal("unknown orientation should fall back to portrait")
	}
	// 持久化后重新加载应保持横屏。
	s = NewConfigStore(dir)
	s.SetOrientation(OrientLandscape)
	if got := NewConfigStore(dir).Orientation(); got != OrientLandscape {
		t.Fatalf("persisted orientation = %q", got)
	}
}

func TestRenderScreenHits(t *testing.T) {
	fb, err := ui.LoadSystemFonts()
	if err != nil {
		t.Skipf("fonts unavailable: %v", err)
	}
	defer fb.Close()

	hasAction := func(hits []HitRegion, action string) bool {
		for _, h := range hits {
			if h.Action == action {
				return true
			}
		}
		return false
	}

	base := ViewState{Current: -1, EditField: -1, Numbers: [3]string{"3", "5", "8"}, Orient: OrientPortrait}
	portrait := RenderScreen(fb, 480, 648, &base)
	for _, act := range []string{actField + "0", actField + "1", actField + "2", actCast, actReset, actTimeNow, actTimeToLunar} {
		if !hasAction(portrait.Hits, act) {
			t.Errorf("portrait idle missing hit %q", act)
		}
	}

	running := base
	running.Running = true
	if r := RenderScreen(fb, 480, 648, &running); hasAction(r.Hits, actCast) || hasAction(r.Hits, actTimeNow) {
		t.Error("running state should disable cast/time hits")
	}

	land := ViewState{Current: -1, EditField: -1, Numbers: [3]string{"3", "5", "8"}, Orient: OrientLandscape}
	if r := RenderScreen(fb, 648, 480, &land); !hasAction(r.Hits, actCast) {
		t.Error("landscape idle missing cast hit")
	}
	landEdit := land
	landEdit.Editing = true
	landEdit.EditField = 0
	landEdit.EditText = "12"
	if r := RenderScreen(fb, 648, 480, &landEdit); !hasAction(r.Hits, actKeyDone) || !hasAction(r.Hits, actKeyDigit+"1") {
		t.Error("landscape keypad missing key hits")
	}
	landSettings := land
	landSettings.ShowSettings = true
	if r := RenderScreen(fb, 648, 480, &landSettings); !hasAction(r.SettingsHits, actOrient+OrientLandscape) || !hasAction(r.SettingsHits, actExit) {
		t.Error("landscape settings missing hits")
	}

	settings := base
	settings.ShowSettings = true
	r := RenderScreen(fb, 480, 648, &settings)
	for _, act := range []string{actOrient + OrientPortrait, actOrient + OrientLandscape, actSettingsClose, actExit} {
		if !hasAction(r.SettingsHits, act) {
			t.Errorf("settings missing hit %q", act)
		}
	}
}

func hitsInside(hits []HitRegion, rect image.Rectangle) string {
	for _, h := range hits {
		if h.Rect.Empty() || !h.Rect.In(rect) {
			return h.Action + " " + h.Rect.String()
		}
	}
	return ""
}

func TestRenderLayoutFitsAcrossResolutions(t *testing.T) {
	fb, err := ui.LoadSystemFonts()
	if err != nil {
		t.Skipf("fonts unavailable: %v", err)
	}
	defer fb.Close()

	anchor := time.Date(2026, 12, 22, 19, 40, 0, 0, time.Local)
	sizes := [][2]int{
		{480, 648}, {600, 800}, {758, 1024}, {1072, 1448}, {1236, 1648}, {1860, 2480},
		{648, 480}, {800, 600}, {1448, 1072}, {1648, 1236},
	}
	for _, sz := range sizes {
		w, h := sz[0], sz[1]
		bounds := image.Rect(0, 0, w, h)
		base := ViewState{Current: -1, EditField: -1, Numbers: [3]string{"3", "5", "8"}, TimeAnchor: anchor}

		idle := base
		r := RenderScreen(fb, w, h, &idle)
		if bad := hitsInside(r.Hits, bounds); bad != "" {
			t.Errorf("%dx%d idle hit outside canvas: %s", w, h, bad)
		}
		// 底部两行不应有任何内容，确保底部提示文字和投影留有余量。
		img := r.Canvas.Img
		for y := h - 2; y < h; y++ {
			for x := 0; x < w; x++ {
				if img.GrayAt(x, y).Y != grayPaper {
					t.Errorf("%dx%d idle content touches bottom margin at (%d,%d)", w, h, x, y)
					y = h
					break
				}
			}
		}

		edit := base
		edit.Editing = true
		edit.EditField = 0
		edit.EditText = "12"
		re := RenderScreen(fb, w, h, &edit)
		if len(re.Hits) == 0 {
			t.Errorf("%dx%d keypad has no hits", w, h)
		}
		if re.PanelRect.Empty() || !re.PanelRect.In(bounds) {
			t.Errorf("%dx%d keypad PanelRect %v outside canvas %v", w, h, re.PanelRect, bounds)
		}
		if bad := hitsInside(re.Hits, re.PanelRect); bad != "" {
			t.Errorf("%dx%d keypad hit outside PanelRect: %s", w, h, bad)
		}
		rimg := re.Canvas.Img
		for y := h - 2; y < h; y++ {
			for x := 0; x < w; x++ {
				if rimg.GrayAt(x, y).Y != grayPaper {
					t.Errorf("%dx%d keypad touches bottom margin at (%d,%d)", w, h, x, y)
					y = h
					break
				}
			}
		}

		settings := base
		settings.ShowSettings = true
		rs := RenderScreen(fb, w, h, &settings)
		if len(rs.SettingsHits) == 0 {
			t.Errorf("%dx%d settings has no hits", w, h)
		}
		if len(rs.Hits) != 0 {
			t.Errorf("%dx%d settings should clear base hits, got %d", w, h, len(rs.Hits))
		}
		if rs.PanelRect.Empty() || !rs.PanelRect.In(bounds) {
			t.Errorf("%dx%d settings PanelRect %v outside canvas %v", w, h, rs.PanelRect, bounds)
		}
		if bad := hitsInside(rs.SettingsHits, rs.PanelRect); bad != "" {
			t.Errorf("%dx%d settings hit outside PanelRect %v: %s", w, h, rs.PanelRect, bad)
		}

		running := base
		running.Running = true
		running.Current = 2
		running.Results = []int{2}
		running.Status = "第 4 / 9 步 · 速喜"
		rr := RenderScreen(fb, w, h, &running)
		if bad := hitsInside(rr.Hits, bounds); bad != "" {
			t.Errorf("%dx%d running hit outside canvas: %s", w, h, bad)
		}

		result := base
		result.Current = 1
		result.Results = []int{2, 0, 1}
		result.Status = "起卦结果：速喜、大安、留连"
		rres := RenderScreen(fb, w, h, &result)
		if bad := hitsInside(rres.Hits, bounds); bad != "" {
			t.Errorf("%dx%d result hit outside canvas: %s", w, h, bad)
		}
	}
}

func TestRenderScreenLunarOutOfRange(t *testing.T) {
	fb, err := ui.LoadSystemFonts()
	if err != nil {
		t.Skipf("fonts unavailable: %v", err)
	}
	defer fb.Close()
	for _, y := range []int{1800, 2200} {
		v := ViewState{Current: -1, EditField: -1, TimeAnchor: time.Date(y, 1, 1, 12, 0, 0, 0, time.Local)}
		r := RenderScreen(fb, 480, 648, &v)
		if r == nil || r.Canvas == nil {
			t.Fatalf("year %d render returned nil", y)
		}
	}
}

func TestLandscapeTimeInfoStaysInsideColumn(t *testing.T) {
	fb, err := ui.LoadSystemFonts()
	if err != nil {
		t.Skipf("fonts unavailable: %v", err)
	}
	defer fb.Close()
	// 闰月文案最长，检查右栏时间信息不会越过右边距。
	v := ViewState{Current: -1, EditField: -1, TimeAnchor: time.Date(2033, 12, 22, 12, 0, 0, 0, time.Local)}
	r := RenderScreen(fb, 648, 480, &v)
	img := r.Canvas.Img
	for y := 280; y < 302; y++ {
		for x := 627; x < 648; x++ {
			if img.GrayAt(x, y).Y < 0x80 {
				t.Fatalf("time info ink outside column at (%d,%d)", x, y)
			}
		}
	}
}

func TestRenderCoverIcon(t *testing.T) {
	fb, err := ui.LoadSystemFonts()
	if err != nil {
		t.Skipf("fonts unavailable: %v", err)
	}
	defer fb.Close()
	c := RenderCoverIcon(fb, 600, 900)
	if c.Width() != 600 || c.Height() != 900 {
		t.Fatalf("cover size = %dx%d", c.Width(), c.Height())
	}
	drawn := 0
	for y := 0; y < c.Height(); y++ {
		for x := 0; x < c.Width(); x++ {
			if c.Img.GrayAt(x, y).Y != 0xF4 {
				drawn++
			}
		}
	}
	if drawn < 1000 {
		t.Fatalf("cover looks empty: %d non-bg pixels", drawn)
	}
}

func TestFitTextWidth(t *testing.T) {
	fb, err := ui.LoadSystemFonts()
	if err != nil {
		t.Skipf("fonts unavailable: %v", err)
	}
	defer fb.Close()
	face := ui.MustFace(fb, ui.FontSans, 10)
	short := "起卦结果"
	if got := fitTextWidth(face, short, 200); got != short {
		t.Fatalf("short text changed: %q", got)
	}
	long := "农历换算支持 1900–2100 年（1900-01-31 至 2100-12-31），1800 年超出范围"
	got := fitTextWidth(face, long, 268)
	if !strings.HasSuffix(got, "…") {
		t.Fatalf("long text not truncated: %q", got)
	}
	if w := ui.MeasureString(face, got); w > 268 {
		t.Fatalf("truncated text width %d > 268: %q", w, got)
	}
	if got := fitTextWidth(face, long, 3); got != "" {
		t.Fatalf("tiny width should return empty, got %q", got)
	}
}

func TestLandscapeStatusStaysInsideColumn(t *testing.T) {
	fb, err := ui.LoadSystemFonts()
	if err != nil {
		t.Skipf("fonts unavailable: %v", err)
	}
	defer fb.Close()
	v := ViewState{
		Current: -1, EditField: -1, TimeAnchor: time.Now(), Orient: OrientLandscape,
		Message: "农历换算支持 1900–2100 年（1900-01-31 至 2100-12-31），1800 年超出范围",
	}
	r := RenderScreen(fb, 648, 480, &v)
	img := r.Canvas.Img
	// 状态栏 y≈454..468，可用横向范围 x=22..290（左栏 312 减去两侧 22dp 边距）。
	inkInside, inkOutside := 0, 0
	for y := 450; y < 470; y++ {
		for x := 0; x < 312; x++ {
			if img.GrayAt(x, y).Y < 0x80 {
				if x >= 22 && x <= 290 {
					inkInside++
				} else {
					inkOutside++
				}
			}
		}
	}
	if inkInside == 0 {
		t.Error("status text missing")
	}
	if inkOutside != 0 {
		t.Errorf("status ink outside safe area: %d px", inkOutside)
	}
}

func TestLunarNoticeAndInvalidResultsRender(t *testing.T) {
	if got := lunarNotice(LunarResult{Month: 11, Day: 14, Shichen: 7}); got != "农历冬月十四 午时（11 / 14 / 7）" {
		t.Errorf("lunarNotice = %q", got)
	}
	if got := lunarNotice(LunarResult{Month: 2, Day: 1, Shichen: 6, Leap: true}); got != "农历闰二月初一 巳时（2 / 1 / 6）" {
		t.Errorf("leap lunarNotice = %q", got)
	}
	fb, err := ui.LoadSystemFonts()
	if err != nil {
		t.Skipf("fonts unavailable: %v", err)
	}
	defer fb.Close()
	// 非法落宫下标不应 panic，也不应渲染成有效掌诀卡片。
	v := ViewState{Current: -1, EditField: -1, TimeAnchor: time.Now(), Results: []int{-1, 0, 99}}
	RenderScreen(fb, 480, 648, &v)
}
