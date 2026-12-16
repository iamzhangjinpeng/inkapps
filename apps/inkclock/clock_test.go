package main

import (
	"image"
	"os"
	"path/filepath"
	"testing"
	"time"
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
	s.SetPreset(45, 10)
	s.SetRingStyle(RingDrain)
	s.IncrementCompleted()
	s.IncrementCompleted()

	s2 := NewClockStore(dir)
	if s2.Mode() != ModePomodoro || s2.Theme() != ThemeDark || s2.Orientation() != OrientPortrait || s2.WorkMins() != 45 || s2.RingStyle() != RingDrain || s2.CompletedToday() != 2 {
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
}

func TestPomodoroStateMachine(t *testing.T) {
	p := NewPomodoroState(25)
	t0 := time.Date(2026, 12, 16, 10, 0, 0, 0, beijingLoc)

	p.Toggle(t0)
	if !p.Running {
		t.Fatalf("expected pomodoro to be running after Toggle")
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
	p := &PomodoroState{
		Phase:     PhaseWork,
		Running:   true,
		Remaining: 10*time.Second + 500*time.Millisecond,
		EndAt:     t0.Add(10*time.Second + 500*time.Millisecond),
	}
	// Must wake at the 10s boundary (500ms) instead of skipping past the final 10s window
	if d := p.NextTickDelay(t0); d != 500*time.Millisecond {
		t.Errorf("NextTickDelay at 10.5s = %v, want 500ms", d)
	}
}
