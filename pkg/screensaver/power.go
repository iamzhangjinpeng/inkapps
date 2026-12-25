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

// sleepGuardStatePath is scoped per app so concurrent apps never adopt or release each other's
// sleep inhibition. Each app is single-instance locked, so its own leftover state file can only be
// a crashed previous instance of the same app.
func sleepGuardStatePath(appID string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(appID) {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		b.WriteString("app")
	}
	return "/tmp/inkapps-sleepguard-" + b.String() + ".state"
}

// SleepGuard temporarily inhibits Kindle auto-sleep via LIPC and restores the
// original preventScreenSaver setting on Release().
type SleepGuard struct {
	changed   bool
	prevVal   string
	stateFile string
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
// It persists the pre-existing state in a per-app /tmp file so a SIGKILL/OOM crash can still be
// recovered cleanly on the next run of the SAME app, without clobbering user state or another app's guard.
func AcquireSleepGuard(appID string) *SleepGuard {
	g := &SleepGuard{}
	if runtime.GOOS != "linux" {
		return g
	}
	getProp := resolveLipcBin("lipc-get-prop")
	setProp := resolveLipcBin("lipc-set-prop")
	if getProp == "" || setProp == "" {
		return g
	}
	g.stateFile = sleepGuardStatePath(appID)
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
		// Already inhibited. Adopt only THIS app's own crashed leftover (single-instance lock means
		// no live same-app instance can exist), never another app's guard, so concurrent apps cannot
		// release each other's sleep inhibition early.
		if b, rerr := os.ReadFile(g.stateFile); rerr == nil {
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
		_ = os.WriteFile(g.stateFile, []byte(prev+"\n"), 0600)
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
			if g.stateFile != "" {
				_ = os.Remove(g.stateFile)
			}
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
