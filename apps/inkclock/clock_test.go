package main

import (
	"image"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/iamzhangjinpeng/inkapps/pkg/ui"
)

func TestMapPhysicalTouchLandscapeCorners(t *testing.T) {
	const physW, physH = 1072, 1448
	// Logical landscape is 1448 x 1072; Rotate90CW maps logical (lx, ly) -> physical (physW-1-ly, lx)
	cases := []struct {
		name           string
		px, py         int
		wantLX, wantLY int
	}{
		{"top-left", physW - 1, 0, 0, 0},
		{"top-right", physW - 1, physH - 1, physH - 1, 0},
		{"bottom-left", 0, 0, 0, physW - 1},
		{"bottom-right", 0, physH - 1, physH - 1, physW - 1},
	}
	for _, tc := range cases {
		got := mapPhysicalTouch(tc.px, tc.py, physW, physH, true)
		want := image.Pt(tc.wantLX, tc.wantLY)
		if got != want {
			t.Errorf("%s: mapPhysicalTouch(%d,%d) = %v, want %v", tc.name, tc.px, tc.py, got, want)
		}
	}
	// Portrait is identity
	if got := mapPhysicalTouch(123, 456, physW, physH, false); got != image.Pt(123, 456) {
		t.Errorf("portrait mapping = %v, want (123,456)", got)
	}
}

func TestClockStorePersistenceAndDailyReset(t *testing.T) {
	dir := t.TempDir()
	s := NewClockStore(dir)
	s.SetMode(ModePomodoro)
	s.SetTheme(ThemeDark)
	s.SetOrientation(OrientPortrait)
	if !s.SetPreset(45, 10) {
		t.Fatalf("expected SetPreset(45, 10) to report change")
	}
	if s.SetPreset(45, 10) {
		t.Fatalf("expected repeated SetPreset(45, 10) to be a no-op")
	}
	s.SetRingStyle(RingDrain)
	s.IncrementCompleted()
	s.IncrementCompleted()

	s2 := NewClockStore(dir)
	if s2.Mode() != ModePomodoro || s2.Theme() != ThemeDark || s2.Orientation() != OrientPortrait || s2.WorkMins() != 45 || s2.BreakMins() != 10 || s2.RingStyle() != RingDrain || s2.CompletedToday() != 2 {
		t.Fatalf("reloaded config mismatch: %+v", s2.cfg)
	}

	// Simulate yesterday's date in config.json -> completed count must auto-reset to 0
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"stats_date":"20200101","completed_today":9}`), 0644); err != nil {
		t.Fatal(err)
	}
	s3 := NewClockStore(dir)
	if s3.CompletedToday() != 0 {
		t.Errorf("expected stale date counter to reset to 0, got %d", s3.CompletedToday())
	}

	// CompletedToday must not write to disk on stale date
	roDir := t.TempDir()
	s4 := NewClockStore(roDir)
	s4.cfg.StatsDate = "20200101"
	s4.cfg.CompletedToday = 5
	if got := s4.CompletedToday(); got != 0 {
		t.Errorf("stale CompletedToday = %d, want 0", got)
	}
	if _, err := os.Stat(filepath.Join(roDir, "config.json")); !os.IsNotExist(err) {
		t.Errorf("CompletedToday should not write config.json as a side effect")
	}
}

func TestClockStorePresetPairValidation(t *testing.T) {
	cases := []struct {
		name      string
		raw       string
		wantWork  int
		wantBreak int
	}{
		{"valid 45/10", `{"work_mins":45,"break_mins":10}`, 45, 10},
		{"valid 25/5", `{"work_mins":25,"break_mins":5}`, 25, 5},
		{"mismatched 45/5", `{"work_mins":45,"break_mins":5}`, 25, 5},
		{"mismatched 25/10", `{"work_mins":25,"break_mins":10}`, 25, 5},
		{"invalid 30/10", `{"work_mins":30,"break_mins":10}`, 25, 5},
	}
	for _, tc := range cases {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(tc.raw), 0644); err != nil {
			t.Fatal(err)
		}
		s := NewClockStore(dir)
		if s.WorkMins() != tc.wantWork || s.BreakMins() != tc.wantBreak {
			t.Errorf("%s: got (%d,%d), want (%d,%d)", tc.name, s.WorkMins(), s.BreakMins(), tc.wantWork, tc.wantBreak)
		}
	}
}

func TestPomodoroStateMachine(t *testing.T) {
	p := NewPomodoroState(25)
	t0 := time.Date(2026, 12, 16, 10, 0, 0, 0, beijingLoc)

	p.Toggle(t0)
	if !p.Running {
		t.Fatalf("expected pomodoro to be running after Toggle")
	}
	// EffectiveRemaining reflects live elapsed time even before Tick
	if got := p.EffectiveRemaining(t0.Add(7 * time.Second)); got != 25*time.Minute-7*time.Second {
		t.Fatalf("EffectiveRemaining = %v, want 24m53s", got)
	}
	// Tick mid-way (10 minutes elapsed)
	doneWork, donePhase := p.Tick(t0.Add(10*time.Minute), 25, 5)
	if doneWork || donePhase || p.Remaining != 15*time.Minute {
		t.Fatalf("unexpected mid-tick state: doneWork=%v donePhase=%v rem=%v", doneWork, donePhase, p.Remaining)
	}

	// Pause & resume
	p.Toggle(t0.Add(10 * time.Minute))
	if p.Running || p.Remaining != 15*time.Minute {
		t.Fatalf("pause failed: running=%v rem=%v", p.Running, p.Remaining)
	}
	p.Toggle(t0.Add(12 * time.Minute))

	// Complete work phase
	doneWork, donePhase = p.Tick(t0.Add(27*time.Minute), 25, 5)
	if !doneWork || !donePhase || p.Phase != PhaseBreak || p.Running || p.Remaining != 5*time.Minute {
		t.Fatalf("work completion mismatch: doneWork=%v donePhase=%v phase=%v rem=%v", doneWork, donePhase, p.Phase, p.Remaining)
	}
}

func TestPausePomodoroRecordsExpiredWorkOnModeSwitch(t *testing.T) {
	store := NewClockStore(t.TempDir())
	p := NewPomodoroState(25)
	t0 := time.Date(2026, 12, 16, 10, 0, 0, 0, beijingLoc)
	p.Toggle(t0)

	// Switching to clock mode after EndAt has already passed must credit the completed tomato.
	if !pausePomodoro(t0.Add(25*time.Minute+500*time.Millisecond), p, store) {
		t.Fatalf("expected expired work session to record completion")
	}
	if store.CompletedToday() != 1 {
		t.Fatalf("CompletedToday = %d, want 1", store.CompletedToday())
	}
	if p.Running || p.Phase != PhaseBreak {
		t.Fatalf("expected paused break phase after completion, got running=%v phase=%v", p.Running, p.Phase)
	}

	// Pausing mid-phase should not credit completion and should preserve remaining duration.
	p2 := NewPomodoroState(25)
	p2.Toggle(t0)
	if pausePomodoro(t0.Add(5*time.Minute), p2, store) {
		t.Fatalf("mid-session pause should not credit completion")
	}
	if p2.Running || p2.Remaining != 20*time.Minute || store.CompletedToday() != 1 {
		t.Fatalf("unexpected mid-session pause state: running=%v rem=%v completed=%d", p2.Running, p2.Remaining, store.CompletedToday())
	}
}

func TestIsLowBattery(t *testing.T) {
	if isLowBattery(-1, 5) {
		t.Error("unknown battery (-1) must not trigger low-battery exit")
	}
	if isLowBattery(5, 0) {
		t.Error("threshold 0 must disable low-battery exit")
	}
	if !isLowBattery(5, 5) || !isLowBattery(0, 5) {
		t.Error("battery <= threshold must trigger low-battery exit")
	}
	if isLowBattery(6, 5) {
		t.Error("battery > threshold must not trigger low-battery exit")
	}
}

func TestNextMinuteDelay(t *testing.T) {
	t0 := time.Date(2026, 12, 16, 10, 42, 15, 0, beijingLoc)
	if d := nextMinuteDelay(t0); d != 45*time.Second+50*time.Millisecond {
		t.Errorf("nextMinuteDelay = %v, want 45.05s", d)
	}
	// 50ms before minute boundary must NOT skip an entire minute
	tEdge := time.Date(2026, 12, 16, 10, 41, 59, int(950*time.Millisecond), beijingLoc)
	if d := nextMinuteDelay(tEdge); d != 100*time.Millisecond {
		t.Errorf("nextMinuteDelay at :59.950 = %v, want 100ms", d)
	}
}

func TestPomodoroNextTickBoundary(t *testing.T) {
	t0 := time.Date(2026, 12, 16, 10, 0, 0, 0, beijingLoc)
	cases := []struct {
		name string
		rem  time.Duration
		want time.Duration
	}{
		{"enter final 10s from 10.5s", 10*time.Second + 500*time.Millisecond, 530 * time.Millisecond},
		{"enter final 10s from 10.05s", 10*time.Second + 50*time.Millisecond, 80 * time.Millisecond},
		{"exact 10s ticks to 9s", 10 * time.Second, time.Second + 30*time.Millisecond},
		{"within final 10s steady", 8*time.Second + 970*time.Millisecond, time.Second},
		{"final second completes past EndAt", 970 * time.Millisecond, time.Second},
		{"normal 25m start", 25 * time.Minute, 10*time.Second + 30*time.Millisecond},
		{"already expired", -10 * time.Millisecond, 50 * time.Millisecond},
	}
	for _, tc := range cases {
		p := &PomodoroState{
			Phase:     PhaseWork,
			Running:   true,
			Remaining: tc.rem,
			EndAt:     t0.Add(tc.rem),
		}
		if got := p.NextTickDelay(t0); got != tc.want {
			t.Errorf("%s: NextTickDelay = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestRenderClockScreenBoundsAndTopTextFit(t *testing.T) {
	fb, err := ui.LoadSystemFonts()
	if err != nil {
		t.Skipf("fonts unavailable: %v", err)
	}
	defer fb.Close()

	now := time.Date(2026, 12, 16, 10, 42, 0, 0, beijingLoc)
	sizes := [][2]int{
		{1448, 1072},
		{1072, 1448},
		{800, 600},
		{600, 800},
	}

	for _, sz := range sizes {
		w, h := sz[0], sz[1]
		bounds := image.Rect(0, 0, w, h)
		for _, mode := range []string{ModeClock, ModePomodoro} {
			store := NewClockStore("")
			store.cfg.Mode = mode
			store.cfg.CompletedToday = 12
			pomo := NewPomodoroState(25)
			pomo.Toggle(now.Add(-4*time.Minute - 17*time.Second))

			// Render with settings overlay and verify all SettingsHits lie inside PanelRect and canvas.
			layout := RenderClockScreen(fb, w, h, now, store, pomo, 100, true)
			if layout.PanelRect.Empty() || !layout.PanelRect.In(bounds) {
				t.Errorf("%dx%d %s: PanelRect %v outside canvas %v", w, h, mode, layout.PanelRect, bounds)
			}
			if len(layout.SettingsHits) == 0 {
				t.Errorf("%dx%d %s: expected non-empty SettingsHits", w, h, mode)
			}
			for _, hit := range layout.SettingsHits {
				if hit.Rect.Empty() || !hit.Rect.In(layout.PanelRect) {
					t.Errorf("%dx%d %s: hit %q %v outside PanelRect %v", w, h, mode, hit.Action, hit.Rect, layout.PanelRect)
				}
			}

			// Verify landscape Pomodoro right-column topText stays within right margin.
			if mode == ModePomodoro && w > h {
				noMenu := RenderClockScreen(fb, w, h, now, store, pomo, 100, false)
				img := noMenu.Canvas.Img
				pal := paletteForTheme(store.Theme())
				// Rightmost 8px strip below the top menu icon should stay pure background.
				for y := h / 4; y < h*3/4; y++ {
					for x := w - 8; x < w; x++ {
						if img.GrayAt(x, y).Y != pal.bg {
							t.Errorf("%dx%d landscape pomodoro right-column text overflowed at (%d,%d)", w, h, x, y)
							y = h
							break
						}
					}
				}
			}
		}
	}
}
