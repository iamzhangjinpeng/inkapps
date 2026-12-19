package main

import (
	"bufio"
	"context"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

var kindleBgServices = []string{
	"webreader", "kfxreader", "kfxview", "todo", "tmd", "rcm", "archive", "scanner", "stackdumpd",
}

func memTotalMB() int {
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return 512
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "MemTotal:") {
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				if kb, err := strconv.Atoi(fields[1]); err == nil && kb > 0 {
					return kb / 1024
				}
			}
		}
	}
	return 512
}

func resolveUIMode(req string) string {
	switch req {
	case "lite", "kpp_stop":
		return req
	default:
		if memTotalMB() <= 600 {
			return "kpp_stop"
		}
		return "lite"
	}
}

// corePatternSentinel replaces the system core_pattern while inkweb runs in kpp_stop mode
// so Kindle crash handlers don't pile up on a 512MB device.
const corePatternSentinel = "|/bin/true"

// savedCorePattern decides which core_pattern value to record as the "original" before we
// overwrite it with the sentinel. If the live value is already the sentinel (left behind by
// an abnormal exit), recording it verbatim would make every later restore re-install the
// sentinel and disable core dumps for the rest of the boot, so fall back to the kernel default.
func savedCorePattern(live string) string {
	v := strings.TrimSpace(live)
	if v == "" {
		return ""
	}
	if v == corePatternSentinel {
		log.Printf("ui: core_pattern still holds our sentinel, falling back to \"core\"")
		return "core"
	}
	return v
}

func runKillTimeout(timeout time.Duration, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err
}

func runningUpstartServices() map[string]bool {
	out, err := runKillTimeout(3*time.Second, "initctl", "list")
	res := make(map[string]bool)
	if err != nil {
		return res
	}
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && strings.HasPrefix(fields[1], "start/") {
			res[fields[0]] = true
		}
	}
	return res
}

func clearUpstartRestarts(extra []string) {
	all := make([]string, 0, len(kindleBgServices)+1+len(extra))
	all = append(all, kindleBgServices...)
	all = append(all, "kppmainapp")
	all = append(all, extra...)
	for _, s := range all {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		_ = os.Remove(filepath.Join("/var/run/upstart", s+".restarts"))
		_ = os.Remove(filepath.Join("/var/local/upstart", s+".restarts"))
	}
}

func pidofFirst(name string) int {
	out, err := runKillTimeout(2*time.Second, "pidof", name)
	if err != nil {
		return 0
	}
	fields := strings.Fields(out)
	if len(fields) == 0 {
		return 0
	}
	pid, _ := strconv.Atoi(fields[0])
	return pid
}

func stopKPPMainApp() {
	kp := pidofFirst("KPPMainApp")
	var flagFile string
	if b, err := os.ReadFile("/etc/upstart/kppmainapp.conf"); err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			if strings.HasPrefix(line, "env KPPMAINAPP_FLAG_FILE=") {
				flagFile = strings.TrimSpace(strings.TrimPrefix(line, "env KPPMAINAPP_FLAG_FILE="))
				break
			}
		}
	}

	done := make(chan struct{})
	cmd := exec.Command("stop", "kppmainapp")
	if err := cmd.Start(); err == nil {
		go func() {
			_ = cmd.Wait()
			close(done)
		}()
	} else {
		close(done)
	}

	start := time.Now()
	how := "exit"
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.After(10 * time.Second)

loop:
	for {
		select {
		case <-done:
			break loop
		case <-deadline:
			if kp > 1 {
				_ = syscall.Kill(kp, syscall.SIGKILL)
			}
			if cmd.Process != nil {
				_ = cmd.Process.Kill()
			}
			how = "killed after 10s"
			break loop
		case <-ticker.C:
			if how == "exit" && kp > 1 && syscall.Kill(kp, 0) == nil {
				out, _ := runKillTimeout(1*time.Second, "tail", "-n", "40", "/var/log/messages")
				if strings.Contains(out, fmt.Sprintf("[%d]", kp)) && strings.Contains(out, "main() returns") {
					if flagFile != "" {
						_ = os.Remove(flagFile)
					}
					_ = syscall.Kill(kp, syscall.SIGKILL)
					how = "killed after main() returned"
				}
			}
		}
	}
	log.Printf("ui: KPPMainApp stopped (%dms, %s)", time.Since(start).Milliseconds(), how)
}

func startSplashProcess(selfBin, runDir, mode, title, sub string) {
	if runtime.GOOS != "linux" {
		return
	}
	// If same mode splash is already alive, keep it.
	if pidB, err := os.ReadFile(filepath.Join(runDir, "splash.pid")); err == nil {
		if pid, err := strconv.Atoi(strings.TrimSpace(string(pidB))); err == nil && pid > 1 && syscall.Kill(pid, 0) == nil {
			if mB, err := os.ReadFile(filepath.Join(runDir, "splash.mode")); err == nil && strings.TrimSpace(string(mB)) == mode {
				return
			}
			stopSplashProcess(runDir)
		}
	}

	readyFile := filepath.Join(runDir, "splash.ready")
	_ = os.Remove(readyFile)
	_ = os.WriteFile(filepath.Join(runDir, "splash.mode"), []byte(mode+"\n"), 0o644)

	cmd := exec.Command(selfBin, "-splash", "-splash-text", title, "-splash-sub", sub, "-ready-file", readyFile)
	cmd.Env = append(os.Environ(), "DISPLAY=:0", "GOMEMLIMIT=8MiB", "GOGC=20")
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		log.Printf("ui: start splash failed: %v", err)
		return
	}
	_ = os.WriteFile(filepath.Join(runDir, "splash.pid"), []byte(strconv.Itoa(cmd.Process.Pid)+"\n"), 0o644)
	go func() { _ = cmd.Wait() }()

	// Wait up to 5s for first frame painted + Sync
	for i := 0; i < 100; i++ {
		if _, err := os.Stat(readyFile); err == nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func uiTakeover(runDir, reqMode string) string {
	uiDir := filepath.Join(runDir, "ui")
	_ = os.MkdirAll(uiDir, 0o755)
	activeFile := filepath.Join(uiDir, "active")

	if _, err := os.Stat(activeFile); err == nil {
		if pidofFirst("KPPMainApp") > 0 {
			log.Printf("ui: stale active marker found while KPPMainApp running, resetting")
			_ = os.RemoveAll(uiDir)
			_ = os.MkdirAll(uiDir, 0o755)
		} else {
			if m, err := os.ReadFile(filepath.Join(uiDir, "mode")); err == nil {
				return strings.TrimSpace(string(m))
			}
			return "lite"
		}
	}

	_ = os.Remove(filepath.Join(runDir, "hidden_wins"))
	mode := resolveUIMode(reqMode)
	_ = os.WriteFile(filepath.Join(uiDir, "mode"), []byte(mode+"\n"), 0o644)
	_ = os.WriteFile(activeFile, []byte("1\n"), 0o644)
	log.Printf("ui: takeover begin (mode=%s, mem=%dMB)", mode, memTotalMB())

	if runtime.GOOS != "linux" {
		return mode
	}

	// Save original epdcMode & preventScreenSaver so exit always restores Kindle cleanly
	if epdc, err := runKillTimeout(2*time.Second, "lipc-get-prop", "com.lab126.winmgr", "epdcMode"); err == nil && epdc != "" {
		_ = os.WriteFile(filepath.Join(uiDir, "epdc_mode"), []byte(epdc+"\n"), 0o644)
	}
	if ss, err := runKillTimeout(2*time.Second, "lipc-get-prop", "com.lab126.powerd", "preventScreenSaver"); err == nil && (ss == "0" || ss == "1") {
		_ = os.WriteFile(filepath.Join(uiDir, "prevent_ss"), []byte(ss+"\n"), 0o644)
	}

	var stopped []string
	if mode == "kpp_stop" {
		if cp, err := os.ReadFile("/proc/sys/kernel/core_pattern"); err == nil {
			if orig := savedCorePattern(string(cp)); orig != "" {
				_ = os.WriteFile(filepath.Join(uiDir, "core_pattern"), []byte(orig+"\n"), 0o644)
			}
		}
		_ = os.WriteFile("/proc/sys/kernel/core_pattern", []byte(corePatternSentinel+"\n"), 0o644)

		running := runningUpstartServices()
		if running["stackdumpd"] {
			stopped = append(stopped, "stackdumpd")
			_, _ = runKillTimeout(5*time.Second, "stop", "stackdumpd")
			_, _ = runKillTimeout(2*time.Second, "killall", "stackdumpd")
		}
		if _, err := os.Stat("/etc/upstart/kppmainapp.conf"); err == nil && running["kppmainapp"] {
			stopped = append(stopped, "kppmainapp")
			stopKPPMainApp()
		}
		for _, svc := range kindleBgServices {
			if svc == "stackdumpd" {
				continue
			}
			if running[svc] {
				stopped = append(stopped, svc)
				_, _ = runKillTimeout(4*time.Second, "stop", svc)
			}
		}
		_ = os.WriteFile(filepath.Join(uiDir, "stopped.svcs"), []byte(strings.Join(stopped, "\n")+"\n"), 0o644)
		clearUpstartRestarts(stopped)
	}

	_, _ = runKillTimeout(3*time.Second, "lipc-set-prop", "com.lab126.pillow", "disableEnablePillow", "disable")
	log.Printf("ui: takeover complete (mode=%s)", mode)
	return mode
}

func uiRestore(selfBin, runDir string) {
	uiDir := filepath.Join(runDir, "ui")
	activeFile := filepath.Join(uiDir, "active")
	if _, err := os.Stat(activeFile); err != nil {
		stopSplashProcess(runDir)
		return
	}

	mode := "lite"
	if m, err := os.ReadFile(filepath.Join(uiDir, "mode")); err == nil && strings.TrimSpace(string(m)) != "" {
		mode = strings.TrimSpace(string(m))
	}
	log.Printf("ui: restore begin (mode=%s)", mode)

	if runtime.GOOS != "linux" {
		_ = os.RemoveAll(uiDir)
		return
	}

	var stopped []string
	if b, err := os.ReadFile(filepath.Join(uiDir, "stopped.svcs")); err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			if s := strings.TrimSpace(line); s != "" {
				stopped = append(stopped, s)
			}
		}
	}
	clearUpstartRestarts(stopped)

	// 1. Restore core_pattern, epdcMode & preventScreenSaver synchronously so a quick
	// relaunch can never capture our sentinel as the "original" value.
	if b, err := os.ReadFile(filepath.Join(uiDir, "core_pattern")); err == nil {
		if orig := strings.TrimSpace(string(b)); orig != "" {
			_ = os.WriteFile("/proc/sys/kernel/core_pattern", []byte(orig+"\n"), 0o644)
		}
	}
	if b, err := os.ReadFile(filepath.Join(uiDir, "epdc_mode")); err == nil {
		orig := strings.TrimSpace(string(b))
		cur, _ := runKillTimeout(2*time.Second, "lipc-get-prop", "com.lab126.winmgr", "epdcMode")
		if orig != "" && orig != cur {
			_, _ = runKillTimeout(2*time.Second, "lipc-set-prop", "-s", "com.lab126.winmgr", "epdcMode", orig)
			log.Printf("ui: restored epdcMode=%s (was %s)", orig, cur)
		}
	}
	if b, err := os.ReadFile(filepath.Join(uiDir, "prevent_ss")); err == nil {
		orig := strings.TrimSpace(string(b))
		if orig == "0" || orig == "1" {
			_, _ = runKillTimeout(2*time.Second, "lipc-set-prop", "-i", "com.lab126.powerd", "preventScreenSaver", orig)
		}
	}

	if mode == "kpp_stop" {
		startSplashProcess(selfBin, runDir, "exit", "正在安全返回 Kindle 书架…", "正在恢复书架与系统服务，请稍候")
	}

	// 2. Remap hidden Kindle top bars and re-enable pillow
	restoreKindleTopBars(runDir)
	_, _ = runKillTimeout(3*time.Second, "lipc-set-prop", "com.lab126.pillow", "disableEnablePillow", "enable")

	// 3. Restart KPPMainApp if stopped
	hasKPP := false
	for _, s := range stopped {
		if s == "kppmainapp" {
			hasKPP = true
			break
		}
	}
	if mode == "kpp_stop" && hasKPP {
		_, _ = runKillTimeout(8*time.Second, "start", "kppmainapp")
		var readySec int
		for i := 0; i < 40; i++ {
			out, _ := runKillTimeout(2*time.Second, "lipc-probe", "com.lab126.KPPMainApp")
			if strings.Contains(" "+out+" ", " go ") {
				readySec = i / 2
				break
			}
			time.Sleep(500 * time.Millisecond)
			readySec = (i + 1) / 2
		}
		log.Printf("ui: KPPMainApp ready after %ds", readySec)
	}

	// 4. Switch to Kindle home and dismiss splash
	homeApp := "app://com.lab126.booklet.home"
	if _, err := os.Stat("/etc/upstart/kppmainapp.conf"); err == nil {
		homeApp = "app://com.lab126.KPPMainApp?view=KPP_HOME"
	}
	if mode == "kpp_stop" {
		_, _ = runKillTimeout(2*time.Second, "lipc-set-prop", "com.lab126.pillow", "disableEnablePillow", "enable")
		_, _ = runKillTimeout(2*time.Second, "lipc-set-prop", "com.lab126.appmgrd", "start", homeApp)
		time.Sleep(1 * time.Second)
		stopSplashProcess(runDir)
	} else {
		stopSplashProcess(runDir)
		_, _ = runKillTimeout(2*time.Second, "lipc-set-prop", "com.lab126.appmgrd", "start", homeApp)
	}
	cmd := exec.Command("xrefresh")
	cmd.Env = append(os.Environ(), "DISPLAY=:0")
	_ = cmd.Run()

	clearUpstartRestarts(stopped)
	_ = os.RemoveAll(uiDir)
	log.Printf("ui: restore complete (mode=%s)", mode)

	// 5. Detached async restore of non-critical background services
	if mode == "kpp_stop" && len(stopped) > 0 {
		var bgList []string
		hasStackdump := false
		for _, s := range stopped {
			if s == "kppmainapp" {
				continue
			}
			if s == "stackdumpd" {
				hasStackdump = true
				continue
			}
			bgList = append(bgList, s)
		}
		var sb strings.Builder
		if len(bgList) > 0 {
			sb.WriteString("for s in " + strings.Join(bgList, " ") + "; do ")
			sb.WriteString("[ -f '" + activeFile + "' ] && exit 0; ")
			sb.WriteString("timeout -s KILL 4 start \"$s\" >/dev/null 2>&1 || timeout -t 4 -s KILL start \"$s\" >/dev/null 2>&1 || start \"$s\" >/dev/null 2>&1 || true; ")
			sb.WriteString("done; ")
		}
		if hasStackdump {
			sb.WriteString("[ -f '" + activeFile + "' ] && exit 0; ")
			sb.WriteString("timeout -s KILL 4 start stackdumpd >/dev/null 2>&1 || timeout -t 4 -s KILL start stackdumpd >/dev/null 2>&1 || start stackdumpd >/dev/null 2>&1 || true; ")
		}
		if sb.Len() > 0 {
			bgCmd := exec.Command("sh", "-c", sb.String())
			bgCmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
			_ = bgCmd.Start()
		}
	}
}
