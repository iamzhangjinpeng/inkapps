package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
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

func todayDateStr() string {
	return time.Now().In(beijingLoc).Format("20060102")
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
	if c.WorkMins != 45 {
		c.WorkMins = 25
	}
	if c.BreakMins != 10 {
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
	if err := os.MkdirAll(s.dataDir, 0755); err != nil {
		fmt.Fprintf(os.Stderr, "inkclock: mkdir config dir failed: %v\n", err)
		return
	}
	b, err := json.MarshalIndent(s.cfg, "", "  ")
	if err != nil {
		fmt.Fprintf(os.Stderr, "inkclock: marshal config failed: %v\n", err)
		return
	}
	tmp := fmt.Sprintf("%s.%d.tmp", p, os.Getpid())
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0644)
	if err != nil {
		fmt.Fprintf(os.Stderr, "inkclock: create config tmp failed: %v\n", err)
		return
	}
	if _, err := f.Write(b); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		fmt.Fprintf(os.Stderr, "inkclock: write config failed: %v\n", err)
		return
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		fmt.Fprintf(os.Stderr, "inkclock: sync config failed: %v\n", err)
		return
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		fmt.Fprintf(os.Stderr, "inkclock: close config failed: %v\n", err)
		return
	}
	if err := os.Rename(tmp, p); err != nil {
		_ = os.Remove(tmp)
		fmt.Fprintf(os.Stderr, "inkclock: rename config failed: %v\n", err)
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
	today := todayDateStr()
	if s.cfg.StatsDate != today {
		s.cfg.StatsDate = today
		s.cfg.CompletedToday = 0
		s.Save()
	}
	return s.cfg.CompletedToday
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
	s.cfg.Mode = m
	s.Save()
}

func (s *ClockStore) SetTheme(t string) {
	if t != ThemeDark {
		t = ThemeLight
	}
	s.cfg.Theme = t
	s.Save()
}

func (s *ClockStore) SetRingStyle(r string) {
	if r != RingDrain {
		r = RingFill
	}
	s.cfg.RingStyle = r
	s.Save()
}

func (s *ClockStore) SetOrientation(o string) {
	if o != OrientPortrait {
		o = OrientLandscape
	}
	s.cfg.Orientation = o
	s.Save()
}

func (s *ClockStore) SetPreset(work, brk int) {
	if work != 45 {
		work = 25
		brk = 5
	} else {
		brk = 10
	}
	s.cfg.WorkMins = work
	s.cfg.BreakMins = brk
	s.Save()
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

// NextTickDelay chooses an e-ink-friendly refresh interval:
// every 10s during normal countdown (low flash / high battery), and every 1s in the final 10s.
func (p *PomodoroState) NextTickDelay(now time.Time) time.Duration {
	if !p.Running {
		return 0
	}
	rem := p.EndAt.Sub(now)
	if rem <= 0 {
		return 50 * time.Millisecond
	}
	if rem <= 10*time.Second {
		if rem < time.Second {
			if rem < 50*time.Millisecond {
				return 50 * time.Millisecond
			}
			return rem
		}
		step := rem % time.Second
		if step < 80*time.Millisecond {
			return time.Second
		}
		return step
	}
	step := rem % (10 * time.Second)
	if step < 150*time.Millisecond {
		step = 10 * time.Second
	}
	if toFinalTen := rem - 10*time.Second; step > toFinalTen {
		if toFinalTen < 50*time.Millisecond {
			return 50 * time.Millisecond
		}
		return toFinalTen
	}
	return step
}

// ---------------------------------------------------------------------------
// Kindle power & battery helpers
// ---------------------------------------------------------------------------

// SleepGuard temporarily inhibits Kindle auto-sleep while inkclock sits on a desk,
// and always restores the original preventScreenSaver value on Close().
type SleepGuard struct {
	changed bool
	prevVal string
}

func resolveLipcBin(name string) string {
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	fb := filepath.Join("/usr/bin", name)
	if _, err := os.Stat(fb); err == nil {
		return fb
	}
	return ""
}

func AcquireSleepGuard() *SleepGuard {
	g := &SleepGuard{}
	if runtime.GOOS != "linux" {
		return g
	}
	getProp := resolveLipcBin("lipc-get-prop")
	setProp := resolveLipcBin("lipc-set-prop")
	if getProp == "" || setProp == "" {
		return g
	}
	ctx1, cancel1 := context.WithTimeout(context.Background(), 2*time.Second)
	out, err := exec.CommandContext(ctx1, getProp, "com.lab126.powerd", "preventScreenSaver").Output()
	cancel1()
	prev := "0"
	if err == nil {
		if v := strings.TrimSpace(string(out)); v == "0" || v == "1" {
			prev = v
		}
	}
	if prev == "1" {
		return g
	}
	ctx2, cancel2 := context.WithTimeout(context.Background(), 2*time.Second)
	err = exec.CommandContext(ctx2, setProp, "com.lab126.powerd", "preventScreenSaver", "1").Run()
	cancel2()
	if err == nil {
		g.changed = true
		g.prevVal = prev
	}
	return g
}

func (g *SleepGuard) Release() {
	if g == nil || !g.changed {
		return
	}
	if setProp := resolveLipcBin("lipc-set-prop"); setProp != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = exec.CommandContext(ctx, setProp, "com.lab126.powerd", "preventScreenSaver", g.prevVal).Run()
		cancel()
	}
	g.changed = false
}

// ReadBatteryPercent returns 0..100 on Kindle Linux, or -1 if unavailable.
func ReadBatteryPercent() int {
	if runtime.GOOS != "linux" {
		return -1
	}
	matches, err := filepath.Glob("/sys/class/power_supply/*/capacity")
	if err != nil {
		return -1
	}
	for _, p := range matches {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		if v, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil && v >= 0 && v <= 100 {
			return v
		}
	}
	return -1
}
