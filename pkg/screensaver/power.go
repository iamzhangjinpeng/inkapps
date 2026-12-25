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

const sleepGuardStateFile = "/tmp/inkapps-sleepguard.state"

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
// It persists the pre-existing state in /tmp so a SIGKILL/OOM crash can still be recovered
// cleanly on the next run, and avoids clobbering user state when lipc-get-prop fails.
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
	if err != nil {
		return g
	}
	prev := strings.TrimSpace(string(out))
	if prev != "0" && prev != "1" {
		return g
	}
	if prev == "1" {
		// Check if a crashed inkapps instance left preventScreenSaver=1 behind.
		if b, rerr := os.ReadFile(sleepGuardStateFile); rerr == nil {
			if saved := strings.TrimSpace(string(b)); saved == "0" {
				g.changed = true
				g.prevVal = "0"
			}
		}
		return g
	}
	ctx2, cancel2 := context.WithTimeout(context.Background(), 2*time.Second)
	err = exec.CommandContext(ctx2, setProp, "com.lab126.powerd", "preventScreenSaver", "1").Run()
	cancel2()
	if err == nil {
		g.changed = true
		g.prevVal = prev
		_ = os.WriteFile(sleepGuardStateFile, []byte(prev+"\n"), 0600)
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
		if exec.CommandContext(ctx, setProp, "com.lab126.powerd", "preventScreenSaver", g.prevVal).Run() == nil {
			_ = os.Remove(sleepGuardStateFile)
		}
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
