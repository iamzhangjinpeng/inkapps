package screensaver

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// SleepGuard temporarily inhibits Kindle auto-sleep via LIPC and restores the
// original preventScreenSaver setting on Release().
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

// AcquireSleepGuard enables preventScreenSaver=1 on Kindle Linux if not already enabled.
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

// Release restores the previous preventScreenSaver value if AcquireSleepGuard changed it.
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
