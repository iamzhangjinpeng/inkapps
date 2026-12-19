package main

import (
	"context"
	"log"
	"math"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"
)

type HardwareState struct {
	Light      int
	LightMax   int
	SavedLight int
	DarkMode   bool
	KeepAwake  bool
}

func runCmdTimeout(timeout time.Duration, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).Output()
	return strings.TrimSpace(string(out)), err
}

func readHardwareState(prev HardwareState) HardwareState {
	st := prev
	if st.LightMax <= 0 {
		st.LightMax = 24
	}
	if runtime.GOOS != "linux" {
		return st
	}
	if s, err := runCmdTimeout(2*time.Second, "lipc-get-prop", "com.lab126.powerd", "flMaxIntensity"); err == nil {
		if v, err := strconv.Atoi(s); err == nil && v > 0 {
			st.LightMax = v
		}
	}
	if s, err := runCmdTimeout(2*time.Second, "lipc-get-prop", "com.lab126.powerd", "flIntensity"); err == nil {
		if v, err := strconv.Atoi(s); err == nil && v >= 0 {
			if v > st.LightMax {
				v = st.LightMax
			}
			st.Light = v
			if v > 0 {
				st.SavedLight = v
			}
		}
	}
	if s, err := runCmdTimeout(2*time.Second, "lipc-get-prop", "com.lab126.winmgr", "epdcMode"); err == nil {
		st.DarkMode = strings.Contains(strings.ToUpper(s), "INV")
	}
	if s, err := runCmdTimeout(2*time.Second, "lipc-get-prop", "com.lab126.powerd", "preventScreenSaver"); err == nil {
		st.KeepAwake = (s == "1")
	}
	return st
}

func setFrontlightLevel(val, maxVal int) int {
	if maxVal <= 0 {
		maxVal = 24
	}
	if val < 0 {
		val = 0
	}
	if val > maxVal {
		val = maxVal
	}
	if runtime.GOOS != "linux" {
		return val
	}
	if s, err := runCmdTimeout(2*time.Second, "lipc-get-prop", "com.lab126.powerd", "flAuto"); err == nil && s == "1" {
		_, _ = runCmdTimeout(2*time.Second, "lipc-set-prop", "-i", "com.lab126.powerd", "flAuto", "0")
	}
	if _, err := runCmdTimeout(2*time.Second, "lipc-set-prop", "-i", "com.lab126.powerd", "flIntensity", strconv.Itoa(val)); err != nil {
		log.Printf("hardware: set flIntensity=%d failed: %v", val, err)
	} else {
		log.Printf("hardware: flIntensity=%d/%d", val, maxVal)
	}
	return val
}

func setDarkModeState(enable bool) {
	if runtime.GOOS != "linux" {
		return
	}
	mode := "Y8"
	if enable {
		mode = "Y8INV"
	}
	if _, err := runCmdTimeout(2*time.Second, "lipc-set-prop", "-s", "com.lab126.winmgr", "epdcMode", mode); err != nil {
		log.Printf("hardware: set epdcMode=%s failed: %v", mode, err)
	} else {
		log.Printf("hardware: epdcMode=%s", mode)
	}
}

func setKeepAwakeState(enable bool) {
	if runtime.GOOS != "linux" {
		return
	}
	val := "0"
	if enable {
		val = "1"
	}
	if _, err := runCmdTimeout(2*time.Second, "lipc-set-prop", "-i", "com.lab126.powerd", "preventScreenSaver", val); err != nil {
		log.Printf("hardware: set preventScreenSaver=%s failed: %v", val, err)
	} else {
		log.Printf("hardware: preventScreenSaver=%s", val)
	}
}

func clampBrightnessFromRatio(ratio float64, maxVal int) int {
	if maxVal <= 0 {
		maxVal = 24
	}
	if ratio < 0 {
		ratio = 0
	}
	if ratio > 1 {
		ratio = 1
	}
	return int(math.Round(ratio * float64(maxVal)))
}
