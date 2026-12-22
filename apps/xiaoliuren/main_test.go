package main

import (
	"context"
	"image"
	"os"
	"path/filepath"
	"testing"
	"time"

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
			Numbers:   [3]string{"", "5", "8"},
			Editing:   true,
			EditField: 0,
			EditText:  editText,
			Results:   []int{1, 2, 3},
			Current:   1,
			Status:    "旧结果",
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
	if v.Numbers[0] != "12" || v.Editing || v.EditField != -1 || v.Results != nil || v.Status != "" {
		t.Fatalf("done state = %+v", v)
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

	settings := base
	settings.ShowSettings = true
	r := RenderScreen(fb, 480, 648, &settings)
	for _, act := range []string{actOrient + OrientPortrait, actOrient + OrientLandscape, actSettingsClose, actExit} {
		if !hasAction(r.SettingsHits, act) {
			t.Errorf("settings missing hit %q", act)
		}
	}
}
