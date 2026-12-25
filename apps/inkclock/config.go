package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/iamzhangjinpeng/inkapps/pkg/fsutil"
)

const (
	ModeClock    = "clock"
	ModePomodoro = "pomodoro"

	ThemeLight = "light"
	ThemeDark  = "dark"

	OrientLandscape = "landscape"
	OrientPortrait  = "portrait"

	RingFill  = "fill"  // 0% -> 100% gradually closes
	RingDrain = "drain" // 100% -> 0% gradually drains
)

var beijingLoc = time.FixedZone("CST", 8*3600)

type ClockConfig struct {
	Mode           string `json:"mode"`        // clock | pomodoro
	Theme          string `json:"theme"`       // light | dark
	Orientation    string `json:"orientation"` // landscape | portrait
	WorkMins       int    `json:"work_mins"`   // 25 | 45
	BreakMins      int    `json:"break_mins"`  // 5 | 10
	RingStyle      string `json:"ring_style"`  // fill | drain
	StatsDate      string `json:"stats_date"`  // YYYYMMDD
	CompletedToday int    `json:"completed_today"`
}

type ClockStore struct {
	dataDir string
	cfg     ClockConfig
}

func NewClockStore(dataDir string) *ClockStore {
	s := &ClockStore{
		dataDir: dataDir,
		cfg: ClockConfig{
			Mode:        ModeClock,
			Theme:       ThemeLight,
			Orientation: OrientLandscape,
			WorkMins:    25,
			BreakMins:   5,
			RingStyle:   RingFill,
			StatsDate:   todayDateStr(),
		},
	}
	s.Load()
	return s
}

func dateStrFor(t time.Time) string {
	return t.In(beijingLoc).Format("20060102")
}

func todayDateStr() string {
	return dateStrFor(time.Now())
}

func (s *ClockStore) configPath() string {
	if s.dataDir == "" {
		return ""
	}
	return filepath.Join(s.dataDir, "config.json")
}

func (s *ClockStore) Load() {
	p := s.configPath()
	if p == "" {
		return
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return
	}
	c := s.cfg
	if err := json.Unmarshal(b, &c); err != nil {
		return
	}
	if c.Mode != ModePomodoro {
		c.Mode = ModeClock
	}
	if c.Theme != ThemeDark {
		c.Theme = ThemeLight
	}
	if c.Orientation != OrientPortrait {
		c.Orientation = OrientLandscape
	}
	if c.WorkMins == 45 && c.BreakMins == 10 {
		// valid 45/10 preset
	} else {
		c.WorkMins = 25
		c.BreakMins = 5
	}
	if c.RingStyle != RingDrain {
		c.RingStyle = RingFill
	}
	today := todayDateStr()
	if c.StatsDate != today {
		c.StatsDate = today
		c.CompletedToday = 0
	}
	s.cfg = c
}

func (s *ClockStore) Save() {
	p := s.configPath()
	if p == "" {
		return
	}
	if err := fsutil.AtomicWriteJSON(p, s.cfg, 0644); err != nil {
		fmt.Fprintf(os.Stderr, "inkclock: save config failed: %v\n", err)
	}
}

func (s *ClockStore) Mode() string        { return s.cfg.Mode }
func (s *ClockStore) Theme() string       { return s.cfg.Theme }
func (s *ClockStore) Orientation() string { return s.cfg.Orientation }
func (s *ClockStore) WorkMins() int       { return s.cfg.WorkMins }
func (s *ClockStore) BreakMins() int      { return s.cfg.BreakMins }
func (s *ClockStore) RingStyle() string {
	if s.cfg.RingStyle == RingDrain {
		return RingDrain
	}
	return RingFill
}

func (s *ClockStore) CompletedToday() int {
	if s.cfg.StatsDate != todayDateStr() {
		return 0
	}
	return s.cfg.CompletedToday
}

// RolloverDaily resets the daily completed counter when the calendar date changes.
func (s *ClockStore) RolloverDaily(now time.Time) bool {
	today := dateStrFor(now)
	if s.cfg.StatsDate == today {
		return false
	}
	s.cfg.StatsDate = today
	s.cfg.CompletedToday = 0
	s.Save()
	return true
}

func (s *ClockStore) IncrementCompleted() {
	today := todayDateStr()
	if s.cfg.StatsDate != today {
		s.cfg.StatsDate = today
		s.cfg.CompletedToday = 0
	}
	s.cfg.CompletedToday++
	s.Save()
}

func (s *ClockStore) SetMode(m string) {
	if m != ModePomodoro {
		m = ModeClock
	}
	if s.cfg.Mode == m {
		return
	}
	s.cfg.Mode = m
	s.Save()
}

func (s *ClockStore) SetTheme(t string) {
	if t != ThemeDark {
		t = ThemeLight
	}
	if s.cfg.Theme == t {
		return
	}
	s.cfg.Theme = t
	s.Save()
}

func (s *ClockStore) SetRingStyle(r string) {
	if r != RingDrain {
		r = RingFill
	}
	if s.cfg.RingStyle == r {
		return
	}
	s.cfg.RingStyle = r
	s.Save()
}

func (s *ClockStore) SetOrientation(o string) {
	if o != OrientPortrait {
		o = OrientLandscape
	}
	if s.cfg.Orientation == o {
		return
	}
	s.cfg.Orientation = o
	s.Save()
}

func (s *ClockStore) SetPreset(work, brk int) bool {
	if work != 45 {
		work = 25
		brk = 5
	} else {
		brk = 10
	}
	if s.cfg.WorkMins == work && s.cfg.BreakMins == brk {
		return false
	}
	s.cfg.WorkMins = work
	s.cfg.BreakMins = brk
	s.Save()
	return true
}

// ---------------------------------------------------------------------------
// Pomodoro state machine
// ---------------------------------------------------------------------------

type PomoPhase int

const (
	PhaseWork PomoPhase = iota
	PhaseBreak
)

type PomodoroState struct {
	Phase     PomoPhase
	Running   bool
	Remaining time.Duration
	Total     time.Duration
	EndAt     time.Time
	JustDone  string
}

func NewPomodoroState(workMins int) *PomodoroState {
	d := time.Duration(workMins) * time.Minute
	return &PomodoroState{
		Phase:     PhaseWork,
		Running:   false,
		Remaining: d,
		Total:     d,
	}
}

func (p *PomodoroState) Reset(phase PomoPhase, mins int) {
	d := time.Duration(mins) * time.Minute
	p.Phase = phase
	p.Running = false
	p.Remaining = d
	p.Total = d
	p.EndAt = time.Time{}
	p.JustDone = ""
}

func (p *PomodoroState) Toggle(now time.Time) {
	p.JustDone = ""
	if p.Running {
		rem := p.EndAt.Sub(now)
		if rem < 0 {
			rem = 0
		}
		p.Remaining = rem
		p.Running = false
		return
	}
	if p.Remaining <= 0 {
		p.Remaining = p.Total
	}
	p.EndAt = now.Add(p.Remaining)
	p.Running = true
}

// Tick updates remaining time. Returns true if a phase just completed.
func (p *PomodoroState) Tick(now time.Time, workMins, breakMins int) (completedWork bool, completedPhase bool) {
	if !p.Running {
		return false, false
	}
	rem := p.EndAt.Sub(now)
	if rem > 0 {
		p.Remaining = rem
		return false, false
	}
	p.Running = false
	if p.Phase == PhaseWork {
		p.Phase = PhaseBreak
		p.Total = time.Duration(breakMins) * time.Minute
		p.Remaining = p.Total
		p.JustDone = "专注完成！休息一下吧"
		return true, true
	}
	p.Phase = PhaseWork
	p.Total = time.Duration(workMins) * time.Minute
	p.Remaining = p.Total
	p.JustDone = "休息结束，准备下一轮专注"
	return false, true
}

// EffectiveRemaining returns the up-to-date remaining duration at now without mutating state.
func (p *PomodoroState) EffectiveRemaining(now time.Time) time.Duration {
	if !p.Running || p.EndAt.IsZero() {
		if p.Remaining < 0 {
			return 0
		}
		return p.Remaining
	}
	rem := p.EndAt.Sub(now)
	if rem < 0 {
		return 0
	}
	return rem
}

// NextTickDelay chooses an e-ink-friendly refresh interval:
// every 10s during normal countdown (low flash / high battery), and every 1s in the final 10s.
// A small positive bias (+30ms) prevents early timer wakeups from repeating the same second via math.Ceil.
func (p *PomodoroState) NextTickDelay(now time.Time) time.Duration {
	const tickBias = 30 * time.Millisecond
	if !p.Running {
		return 0
	}
	rem := p.EndAt.Sub(now)
	if rem <= 0 {
		return 50 * time.Millisecond
	}
	if rem <= 10*time.Second {
		if rem <= time.Second {
			return max(50*time.Millisecond, rem+tickBias)
		}
		step := rem % time.Second
		if step < 80*time.Millisecond {
			step = time.Second
		}
		return step + tickBias
	}
	step := rem % (10 * time.Second)
	if step < 150*time.Millisecond {
		step = 10 * time.Second
	}
	if toFinalTen := rem - 10*time.Second; step > toFinalTen {
		return max(50*time.Millisecond, toFinalTen+tickBias)
	}
	return step + tickBias
}
