package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"syscall"
	"time"
)

const (
	chromiumMountDir = "/usr/bin/chromium"
	desktopUAStr     = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36"
)

var chromiumBinCandidates = []string{
	"/usr/bin/chromium/bin/kindle_browser",
	"/usr/bin/chromium/bin/chrome",
	"/usr/bin/chromium/bin/chromium",
	"/usr/bin/chromium/kindle_browser",
	"/usr/bin/chromium/chrome",
	"/usr/lib/chromium/chrome",
	"/usr/lib/chromium/chromium",
	"/var/tmp/chromium/bin/kindle_browser",
	"/var/tmp/chromium/chrome",
}

var chromiumSqshCandidates = []string{
	"/usr/bin/chromium.sqsh",
	"/usr/share/browser/chromium.sqsh",
	"/usr/lib/chromium/chromium.sqsh",
	"/opt/amazon/ebook/chromium.sqsh",
}

func checkChromiumBin() string {
	for _, p := range chromiumBinCandidates {
		if st, err := os.Stat(p); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
			return p
		}
	}
	return ""
}

func findChromium(runDir string) (string, error) {
	if bin := checkChromiumBin(); bin != "" {
		return bin, nil
	}
	for _, sq := range chromiumSqshCandidates {
		if _, err := os.Stat(sq); err != nil {
			continue
		}
		_ = os.MkdirAll(chromiumMountDir, 0o755)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		err := exec.CommandContext(ctx, "mount", "-t", "squashfs", "-o", "loop,ro", sq, chromiumMountDir).Run()
		cancel()
		if err == nil {
			log.Printf("browser: mounted %s -> %s", sq, chromiumMountDir)
			if bin := checkChromiumBin(); bin != "" {
				_ = os.WriteFile(filepath.Join(runDir, "chromium.mounted"), []byte("1\n"), 0o600)
				return bin, nil
			}
			// Unmount non-matching candidate before trying the next one.
			umCtx, umCancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = exec.CommandContext(umCtx, "umount", chromiumMountDir).Run()
			umCancel()
		}
	}
	return "", fmt.Errorf("未找到 Kindle 内置 Chromium（需要固件 >= 5.16.4）")
}

func prepareChromiumProfile(profileDir string) {
	_ = os.MkdirAll(filepath.Join(profileDir, "Cache"), 0o755)
	for _, lock := range []string{"SingletonLock", "SingletonCookie", "SingletonSocket"} {
		_ = os.Remove(filepath.Join(profileDir, lock))
	}
	for _, cache := range []string{"Default/GPUCache", "ShaderCache", "GrShaderCache"} {
		_ = os.RemoveAll(filepath.Join(profileDir, cache))
	}
}

var fbModeRe = regexp.MustCompile(`:(\d+)x(\d+)p`)

func detectScreenSize() (int, int) {
	if b, err := os.ReadFile("/sys/class/graphics/fb0/modes"); err == nil {
		if m := fbModeRe.FindStringSubmatch(string(b)); len(m) == 3 {
			w, err1 := strconv.Atoi(m[1])
			h, err2 := strconv.Atoi(m[2])
			if err1 == nil && err2 == nil && w > 0 && h > 0 {
				return w, h
			}
		}
	}
	return 1072, 1448
}

func startBrowserProcess(bin, profileDir string, site SitePreset, scrW, scrH int) (*exec.Cmd, error) {
	prepareChromiumProfile(profileDir)
	if scrW <= 0 || scrH <= 0 {
		scrW, scrH = detectScreenSize()
	}
	scale := sanitizeScale(site.ScaleFactor)

	args := []string{
		"--no-zygote",
		"--no-sandbox",
		"--single-process",
		"--skia-resource-cache-limit-mb=32",
		"--disable-gpu",
		"--in-process-gpu",
		"--disable-gpu-sandbox",
		"--disable-gpu-compositing",
		"--disable-webgl",
		"--disable-3d-apis",
		"--enable-low-end-device-mode",
		"--enable-low-res-tiling",
		"--content-shell-hide-toolbar",
		"--content-shell-host-window-cord=0,0",
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-translate",
		"--disable-sync",
		"--disable-extensions",
		"--disable-background-networking",
		"--overscroll-history-navigation=0",
		"--log-level=3",
		"--user-data-dir=" + profileDir,
		"--disk-cache-dir=" + filepath.Join(profileDir, "Cache"),
		"--disk-cache-size=16777216",
		"--media-cache-size=4194304",
		"--window-position=0,0",
		fmt.Sprintf("--window-size=%d,%d", scrW, scrH),
	}
	if scale != "" && scale != "1" && scale != "1.0" {
		args = append(args, "--force-device-scale-factor="+scale)
	}
	if site.DesktopUA {
		args = append(args, "--user-agent="+desktopUAStr)
	}
	args = append(args, "--", site.URL)

	cmd := exec.Command(bin, args...)
	ldPath := "/usr/bin/chromium/lib:/usr/bin/chromium/usr/lib:/usr/lib"
	if cur := os.Getenv("LD_LIBRARY_PATH"); cur != "" {
		ldPath += ":" + cur
	}
	cmd.Env = append(os.Environ(), "DISPLAY=:0", "LD_LIBRARY_PATH="+ldPath)
	cmd.Stderr = os.Stderr
	cmd.Stdout = os.Stderr

	log.Printf("browser: launching %s (site=%s url=%s size=%dx%d scale=%s desktopUA=%v keepAwake=%v)",
		bin, site.Name, site.URL, scrW, scrH, scale, site.DesktopUA, site.KeepAwake)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return cmd, nil
}

type runningBrowser struct {
	cmd  *exec.Cmd
	done chan struct{}
}

func stopBrowserProcess(rb *runningBrowser) {
	if rb == nil || rb.cmd == nil || rb.cmd.Process == nil {
		return
	}
	select {
	case <-rb.done:
		return
	default:
	}
	_ = rb.cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-rb.done:
		return
	case <-time.After(800 * time.Millisecond):
		_ = rb.cmd.Process.Kill()
	}
}

func killResidualBrowsers() {
	for _, procName := range []string{"kindle_browser", "chrome", "chromium"} {
		if pidofFirst(procName) > 0 {
			_, _ = runKillTimeout(2*time.Second, "killall", procName)
			time.Sleep(200 * time.Millisecond)
			_, _ = runKillTimeout(2*time.Second, "killall", "-9", procName)
		}
	}
}

func cleanupChromiumMount(runDir string) {
	mountedFlag := filepath.Join(runDir, "chromium.mounted")
	if _, err := os.Stat(mountedFlag); err == nil {
		ctx1, cancel1 := context.WithTimeout(context.Background(), 5*time.Second)
		err := exec.CommandContext(ctx1, "umount", chromiumMountDir).Run()
		cancel1()
		if err != nil {
			ctx2, cancel2 := context.WithTimeout(context.Background(), 5*time.Second)
			_ = exec.CommandContext(ctx2, "umount", "-l", chromiumMountDir).Run()
			cancel2()
		}
		_ = os.Remove(mountedFlag)
	}
}
