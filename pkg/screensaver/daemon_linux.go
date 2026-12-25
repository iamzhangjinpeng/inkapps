//go:build linux

package screensaver

import (
	"bufio"
	"fmt"
	"image"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/iamzhangjinpeng/inkapps/pkg/epd"
)

const (
	evAbs          = 0x03
	absX           = 0x00
	absY           = 0x01
	absMTPositionX = 0x35
	eviocGrab      = 0x40044590
	blanketService = "com.lab126.blanket"
	powerdService  = "com.lab126.powerd"
)

// QueryStatus inspects whether an inkapps screensaver daemon is currently active,
// or whether a third-party screensaver has already unloaded Kindle's stock blanket renderer.
func QueryStatus() Status {
	var st Status

	if mods, err := getBlanketModules(); err == nil {
		st.BlanketModules = strings.Join(mods, " ")
	}

	if pid, alive := readAlivePID(); alive {
		st.Active = true
		st.PID = pid
		if owner, err := readOwnerFile(); err == nil {
			st.OwnerApp = owner.App
			st.OwnerName = owner.Name
		}
		if exe, err := os.Readlink(filepath.Join("/proc", strconv.Itoa(pid), "exe")); err == nil && strings.HasSuffix(exe, " (deleted)") {
			st.BinaryUpdated = true
		}
		return st
	}

	// No inkapps daemon running. If blanket has no stock screensaver renderer loaded
	// and we don't have a leftover BlanketStateFile of our own, a third-party screensaver is likely active.
	if _, err := os.Stat(BlanketStateFile); os.IsNotExist(err) && st.BlanketModules != "" {
		mods := normalizeModules(st.BlanketModules)
		if !hasAnyStockRenderer(mods) {
			st.ExternalConflict = true
		}
	}
	return st
}

// Enable starts binPath in daemon mode for appID. If another inkapps screensaver daemon
// is currently running, it performs a seamless handoff without flashing back to stock blanket.
func Enable(appID, appName, binPath string, extraArgs ...string) error {
	st := QueryStatus()
	if st.ExternalConflict {
		fmt.Fprintf(os.Stderr, "screensaver: warning: no stock screensaver module in blanket (%q); proceeding conservatively\n", st.BlanketModules)
	}

	// Handoff from any currently running inkapps screensaver daemon.
	if st.Active && st.PID > 0 {
		_ = atomicWriteFile(HandoffMarker, []byte(appID+"\n"), 0644)
		_ = syscall.Kill(st.PID, syscall.SIGTERM)
		if !waitProcessExit(st.PID, 5*time.Second) {
			_ = os.Remove(HandoffMarker)
			return fmt.Errorf("旧屏保进程 (PID %d) 未能在 5 秒内退出", st.PID)
		}
	} else {
		// Clean up any stale PID/owner files from an abnormal exit.
		_ = os.Remove(PIDFile)
		_ = os.Remove(OwnerFile)
		_ = os.Remove(HandoffMarker)
	}

	args := append([]string{"-daemon"}, extraArgs...)
	cmd := exec.Command(binPath, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}

	logPath := fmt.Sprintf("/tmp/inkapps-ss-%s.log", appID)
	if lf, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0644); err == nil {
		cmd.Stdout = lf
		cmd.Stderr = lf
		defer lf.Close()
	}

	if err := cmd.Start(); err != nil {
		_ = os.Remove(HandoffMarker)
		if st.Active {
			if rErr := restoreBlanketFromState(); rErr == nil {
				_ = os.Remove(BlanketStateFile)
			}
		}
		return fmt.Errorf("启动屏保守护进程失败: %w", err)
	}
	_ = cmd.Process.Release()

	// Wait up to 4 seconds for the new daemon to register PIDFile + OwnerFile.
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		cur := QueryStatus()
		if cur.Active && cur.OwnerApp == appID {
			return nil
		}
		time.Sleep(150 * time.Millisecond)
	}
	_ = os.Remove(HandoffMarker)
	if _, alive := readAlivePID(); !alive {
		if rErr := restoreBlanketFromState(); rErr == nil {
			_ = os.Remove(BlanketStateFile)
		}
	}
	return fmt.Errorf("屏保守护进程启动超时，请查看 %s", logPath)
}

// Disable stops the active inkapps screensaver daemon (if appID is empty or matches owner)
// and guarantees Kindle's stock blanket screensaver renderer is restored.
func Disable(appID string) error {
	_ = os.Remove(HandoffMarker)

	if pid, alive := readAlivePID(); alive {
		if appID != "" {
			if owner, err := readOwnerFile(); err == nil && owner.App != "" && owner.App != appID {
				return nil
			}
		}
		_ = syscall.Kill(pid, syscall.SIGTERM)
		if !waitProcessExit(pid, 5*time.Second) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			_ = waitProcessExit(pid, 1*time.Second)
		}
	}

	// Emergency cleanup in case the daemon died before restoring blanket.
	if err := restoreBlanketFromState(); err != nil {
		return err
	}
	_ = os.Remove(PIDFile)
	_ = os.Remove(OwnerFile)
	_ = os.Remove(BlanketStateFile)
	_ = os.Remove(HandoffMarker)
	return nil
}

// RenderFunc produces a portrait grayscale screensaver image sized (w x h).
type RenderFunc func(w, h int) (*image.Gray, error)

// RunDaemon runs the zero-polling LIPC screensaver daemon loop until signaled to exit.
func RunDaemon(appID, appName string, render RenderFunc) error {
	// Keep background daemon heap footprint tight on 512MB Kindle (no swap).
	debug.SetGCPercent(25)
	debug.SetMemoryLimit(48 << 20)

	isHandoff := false
	if _, err := os.Stat(HandoffMarker); err == nil {
		isHandoff = true
		_ = os.Remove(HandoffMarker)
	}

	if !isHandoff {
		if err := captureAndUnloadBlanket(); err != nil {
			return fmt.Errorf("blanket takeover failed: %w", err)
		}
	} else {
		// Ensure blanket state file exists; if missing, capture it now.
		if _, err := os.Stat(BlanketStateFile); os.IsNotExist(err) {
			if err := captureAndUnloadBlanket(); err != nil {
				return fmt.Errorf("blanket handoff takeover failed: %w", err)
			}
		}
	}

	pid := os.Getpid()
	if err := atomicWriteFile(PIDFile, []byte(strconv.Itoa(pid)+"\n"), 0644); err != nil {
		_ = restoreBlanketFromState()
		return err
	}
	if err := writeOwnerFile(OwnerInfo{App: appID, Name: appName, PID: pid}); err != nil {
		_ = os.Remove(PIDFile)
		_ = restoreBlanketFromState()
		return err
	}

	fmt.Fprintf(os.Stderr, "screensaver[%s]: READY (pid=%d handoff=%v)\n", appID, pid, isHandoff)

	eventsCh := make(chan string, 16)
	stopWaiters := startLipcWaiters(eventsCh)

	var shield *x11Shield
	yielded := false

	cleanup := func() {
		stopWaiters()
		if shield != nil {
			shield.Close()
			shield = nil
		}
		// If another inkapps screensaver is taking over, preserve blanket unloaded state.
		if _, err := os.Stat(HandoffMarker); err == nil {
			fmt.Fprintf(os.Stderr, "screensaver[%s]: handing off lockscreen to another inkapps screensaver\n", appID)
		} else {
			if err := restoreBlanketFromState(); err != nil {
				fmt.Fprintf(os.Stderr, "screensaver[%s]: restore blanket error: %v\n", appID, err)
			} else {
				_ = os.Remove(BlanketStateFile)
			}
		}
		// Only remove PID/Owner files if they still belong to us.
		if curPID, _ := readPIDRaw(); curPID == pid {
			_ = os.Remove(PIDFile)
			_ = os.Remove(OwnerFile)
		}
		fmt.Fprintf(os.Stderr, "screensaver[%s]: stopped cleanly\n", appID)
	}
	defer cleanup()

	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)

	debug.FreeOSMemory()

	for {
		select {
		case sig := <-sigCh:
			fmt.Fprintf(os.Stderr, "screensaver[%s]: received signal %v\n", appID, sig)
			return nil

		case line, ok := <-eventsCh:
			if !ok {
				return nil
			}
			fmt.Fprintf(os.Stderr, "screensaver[%s]: event=%s\n", appID, line)

			switch {
			case strings.Contains(line, "goingToScreenSaver"):
				if yes, reason := shouldYield(); yes {
					yielded = true
					fmt.Fprintf(os.Stderr, "screensaver[%s]: auto-yield (%s)\n", appID, reason)
					continue
				}
				yielded = false

				if shield != nil {
					shield.Close()
					shield = nil
				}
				if sh, err := openX11Shield(); err == nil {
					shield = sh
				} else {
					fmt.Fprintf(os.Stderr, "screensaver[%s]: x11 shield skipped: %v\n", appID, err)
				}

				if err := drawOnce(render); err != nil {
					fmt.Fprintf(os.Stderr, "screensaver[%s]: draw error: %v; shutting down and restoring stock screensaver\n", appID, err)
					if shield != nil {
						shield.Close()
						shield = nil
					}
					return err
				}
				debug.FreeOSMemory()

			case strings.Contains(line, "goingToPasswdDlg"):
				// Release shield so Kindle's stock PIN dialog is guaranteed visible and interactive.
				if shield != nil {
					shield.Close()
					shield = nil
				}

			case strings.Contains(line, "outOfScreenSaver"):
				if yielded {
					yielded = false
					continue
				}
				if shield != nil {
					shield.Close()
					shield = nil
				}
				repaintKindleUI()
			}
		}
	}
}

func drawOnce(render RenderFunc) error {
	disp, err := epd.Open("/dev/fb0")
	if err != nil {
		return err
	}
	defer disp.Close()

	fbW, fbH := disp.Width(), disp.Height()
	landscape := fbW > fbH
	targetW, targetH := fbW, fbH
	if landscape {
		targetW, targetH = fbH, fbW
	}

	img, err := render(targetW, targetH)
	if err != nil {
		return err
	}
	if landscape {
		img = Rotate90CW(img)
	}
	return disp.Blit(img, image.Rectangle{}, epd.RefreshFull)
}

func startLipcWaiters(out chan<- string) func() {
	stopCh := make(chan struct{})
	var mu sync.Mutex
	stopped := false
	procs := map[string]*exec.Cmd{}

	spawnLoop := func(events string) {
		for {
			select {
			case <-stopCh:
				return
			default:
			}

			cmd := exec.Command("lipc-wait-event", "-m", powerdService, events)
			stdout, err := cmd.StdoutPipe()
			if err != nil {
				fmt.Fprintf(os.Stderr, "screensaver: lipc-wait-event pipe error: %v\n", err)
				select {
				case <-stopCh:
					return
				case <-time.After(2 * time.Second):
					continue
				}
			}
			if err := cmd.Start(); err != nil {
				fmt.Fprintf(os.Stderr, "screensaver: lipc-wait-event start error: %v\n", err)
				select {
				case <-stopCh:
					return
				case <-time.After(2 * time.Second):
					continue
				}
			}

			mu.Lock()
			if stopped {
				mu.Unlock()
				if cmd.Process != nil {
					_ = cmd.Process.Kill()
				}
				_ = cmd.Wait()
				return
			}
			procs[events] = cmd
			mu.Unlock()

			sc := bufio.NewScanner(stdout)
			exiting := false
			for sc.Scan() {
				line := strings.TrimSpace(sc.Text())
				if line != "" {
					select {
					case out <- line:
					case <-stopCh:
						exiting = true
					}
					if exiting {
						break
					}
				}
			}
			if exiting && cmd.Process != nil {
				_ = cmd.Process.Kill()
			}
			_ = cmd.Wait()
			mu.Lock()
			if procs[events] == cmd {
				delete(procs, events)
			}
			mu.Unlock()
			if exiting {
				return
			}

			select {
			case <-stopCh:
				return
			case <-time.After(2 * time.Second):
				fmt.Fprintf(os.Stderr, "screensaver: lipc-wait-event (%s) exited unexpectedly, restarting\n", events)
			}
		}
	}

	go spawnLoop("goingToScreenSaver")
	go spawnLoop("outOfScreenSaver,goingToPasswdDlg")

	return func() {
		mu.Lock()
		if stopped {
			mu.Unlock()
			return
		}
		stopped = true
		close(stopCh)
		for _, c := range procs {
			if c != nil && c.Process != nil {
				_ = c.Process.Kill()
			}
		}
		mu.Unlock()
	}
}

// shouldYield performs automatic, whitelist-free OS-level checks to determine whether
// another fullscreen application (e.g. KOReader, ZDroid, BookOfAnswers, or any future app)
// currently owns the Kindle display or input.
func shouldYield() (bool, string) {
	// 1. Check whether Kindle native UI (Xorg / awesome / cvm / KPPMainApp) is stopped (SIGSTOP) or gone.
	xorgRunning := false
	entries, err := os.ReadDir("/proc")
	if err == nil {
		for _, ent := range entries {
			if !ent.IsDir() {
				continue
			}
			if _, err := strconv.Atoi(ent.Name()); err != nil {
				continue
			}
			commBytes, err := os.ReadFile(filepath.Join("/proc", ent.Name(), "comm"))
			if err != nil {
				continue
			}
			comm := strings.TrimSpace(string(commBytes))
			if comm == "Xorg" {
				xorgRunning = true
			}
			if comm == "Xorg" || comm == "awesome" || comm == "cvm" || comm == "KPPMainApp" {
				if isProcStopped(ent.Name()) {
					return true, fmt.Sprintf("native UI process %s is stopped", comm)
				}
			}
		}
	}
	if !xorgRunning {
		return true, "Xorg is not running"
	}

	// 2. Probe touchscreen evdev with EVIOCGRAB: EBUSY means another fullscreen app holds exclusive touch.
	// Re-check once after 200ms to avoid racing with an inkapps UI that is actively exiting on power key.
	if busy, dev := isTouchGrabbedByOther(); busy {
		time.Sleep(200 * time.Millisecond)
		if busy2, dev2 := isTouchGrabbedByOther(); busy2 {
			return true, fmt.Sprintf("touchscreen %s is exclusively grabbed", dev2)
		}
		_ = dev
	}

	return false, ""
}

func isProcStopped(pidStr string) bool {
	b, err := os.ReadFile(filepath.Join("/proc", pidStr, "stat"))
	if err != nil {
		return false
	}
	s := string(b)
	idx := strings.LastIndex(s, ")")
	if idx < 0 || idx+2 >= len(s) {
		return false
	}
	state := s[idx+2]
	return state == 'T' || state == 't'
}

func isTouchGrabbedByOther() (bool, string) {
	matches, err := filepath.Glob("/dev/input/event*")
	if err != nil {
		return false, ""
	}
	for _, p := range matches {
		f, err := os.OpenFile(p, os.O_RDONLY, 0)
		if err != nil {
			continue
		}
		var evBits [8]byte
		var absBits [16]byte
		okEv := ioctlPtr(f.Fd(), eviocGBit(0, uint32(len(evBits))), unsafe.Pointer(&evBits[0])) == nil
		okAbs := okEv && testBit(evBits[:], evAbs) &&
			ioctlPtr(f.Fd(), eviocGBit(evAbs, uint32(len(absBits))), unsafe.Pointer(&absBits[0])) == nil
		isTouch := okAbs && (testBit(absBits[:], absMTPositionX) || (testBit(absBits[:], absX) && testBit(absBits[:], absY)))
		if !isTouch {
			f.Close()
			continue
		}
		_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), eviocGrab, 1)
		if errno == 0 {
			_, _, _ = syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), eviocGrab, 0)
			f.Close()
			continue
		}
		f.Close()
		if errno == syscall.EBUSY {
			return true, p
		}
	}
	return false, ""
}

func getBlanketModules() ([]string, error) {
	out, err := exec.Command("lipc-get-prop", blanketService, "load").Output()
	if err != nil {
		return nil, err
	}
	return normalizeModules(string(out)), nil
}

func hasAnyStockRenderer(mods []string) bool {
	for _, m := range mods {
		if m == "screensaver" || m == "ad_screensaver" {
			return true
		}
	}
	return false
}

func captureAndUnloadBlanket() error {
	mods, err := getBlanketModules()
	if err != nil {
		return fmt.Errorf("lipc-get-prop blanket: %w", err)
	}
	fmt.Fprintf(os.Stderr, "screensaver: blanket modules at startup: %v\n", mods)
	var toUnload []string
	for _, m := range mods {
		if m == "screensaver" || m == "ad_screensaver" {
			toUnload = append(toUnload, m)
		}
	}
	saved := ""
	if b, rerr := os.ReadFile(BlanketStateFile); rerr == nil {
		saved = string(b)
	}
	stateVal := mergeBlanketState(saved, toUnload)
	if err := atomicWriteFile(BlanketStateFile, []byte(stateVal+"\n"), 0644); err != nil {
		return err
	}
	for _, m := range toUnload {
		if err := exec.Command("lipc-set-prop", blanketService, "unload", m).Run(); err != nil {
			_ = restoreBlanketFromState()
			return fmt.Errorf("unload blanket %s: %w", m, err)
		}
	}
	return nil
}

func restoreBlanketFromState() error {
	b, err := os.ReadFile(BlanketStateFile)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	saved := strings.TrimSpace(string(b))
	if saved == "" || saved == "none" {
		return nil
	}
	curMods, _ := getBlanketModules()
	curSet := map[string]bool{}
	for _, m := range curMods {
		curSet[m] = true
	}
	var firstErr error
	for _, m := range normalizeModules(saved) {
		if curSet[m] {
			continue
		}
		if err := exec.Command("lipc-set-prop", blanketService, "load", m).Run(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func repaintKindleUI() {
	cmd := exec.Command("xrefresh")
	cmd.Env = append(os.Environ(), "DISPLAY=:0")
	if err := cmd.Run(); err != nil {
		cmd2 := exec.Command("/usr/bin/xrefresh")
		cmd2.Env = append(os.Environ(), "DISPLAY=:0")
		_ = cmd2.Run()
	}
	_ = exec.Command("eips", "").Run()
}

func readPIDRaw() (int, error) {
	b, err := os.ReadFile(PIDFile)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(string(b)))
}

func readAlivePID() (int, bool) {
	pid, err := readPIDRaw()
	if err != nil || pid <= 0 {
		return 0, false
	}
	if err := syscall.Kill(pid, 0); err != nil {
		return 0, false
	}
	// Verify PID belongs to an inkapps screensaver daemon to guard against PID reuse.
	procDir := filepath.Join("/proc", strconv.Itoa(pid))
	b, err := os.ReadFile(filepath.Join(procDir, "cmdline"))
	if err != nil || !strings.Contains(string(b), "-daemon") {
		return 0, false
	}
	exe, err := os.Readlink(filepath.Join(procDir, "exe"))
	if err != nil {
		return 0, false
	}
	// Staged binaries live at /tmp/inkapps-<app> (a replaced binary shows up as " (deleted)").
	// Also allow direct invocation (/mnt/us/inkapps/bin/<app>) when OwnerFile confirms the app name and PID.
	exe = strings.TrimSuffix(exe, " (deleted)")
	base := filepath.Base(exe)
	if !strings.HasPrefix(base, "inkapps-") {
		owner, oerr := readOwnerFile()
		if oerr != nil || owner.PID != pid || owner.App == "" || base != owner.App {
			return 0, false
		}
	}
	return pid, true
}

func waitProcessExit(pid int, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if err := syscall.Kill(pid, 0); err != nil {
			return true
		}
		time.Sleep(100 * time.Millisecond)
	}
	return syscall.Kill(pid, 0) != nil
}

func eviocGBit(evType uint32, byteLen uint32) uintptr {
	return uintptr((2 << 30) | (byteLen << 16) | ('E' << 8) | (0x20 + evType))
}

func testBit(buf []byte, bit int) bool {
	idx := bit / 8
	if idx < 0 || idx >= len(buf) {
		return false
	}
	return (buf[idx] & (1 << uint(bit%8))) != 0
}

func ioctlPtr(fd uintptr, req uintptr, arg unsafe.Pointer) error {
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, req, uintptr(arg))
	if errno != 0 {
		return errno
	}
	return nil
}
