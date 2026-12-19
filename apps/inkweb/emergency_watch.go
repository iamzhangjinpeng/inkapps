package main

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	evKey = 1

	cornerStartMaxX = 0.18
	cornerStartMinY = 0.85
	cornerHoldMaxX  = 0.22
	cornerHoldMinY  = 0.80
	cornerHoldDur   = 2 * time.Second
)

// startEmergencyWatch 独立被动监听触摸屏 /dev/input/event*（不抢占 EVIOCGRAB，无 X11 依赖）：
// 在屏幕左下角区域持续长按 2 秒触发急停回调（不监听电源键，不干涉锁屏）。
func startEmergencyWatch(onTrigger func(reason string)) {
	devs, _ := filepath.Glob("/dev/input/event*")
	if len(devs) == 0 {
		return
	}

	var (
		mu        sync.Mutex
		triggered bool
	)
	fire := func(reason string) {
		mu.Lock()
		if triggered {
			mu.Unlock()
			return
		}
		triggered = true
		mu.Unlock()
		log.Printf("emergency-watch: triggered (%s)", reason)
		onTrigger(reason)
	}

	watched := 0
	for _, dev := range devs {
		f, err := os.Open(dev)
		if err != nil {
			continue
		}
		xInfo, okX := ioctlGetAbs(f.Fd(), absMTPosX)
		yInfo, okY := ioctlGetAbs(f.Fd(), absMTPosY)
		isMT := okX && okY
		if !isMT {
			xInfo, okX = ioctlGetAbs(f.Fd(), absX)
			yInfo, okY = ioctlGetAbs(f.Fd(), absY)
		}
		if !okX || !okY {
			_ = f.Close()
			continue
		}
		name := readInputName(dev)
		log.Printf("emergency-watch: watching %s (%s) x=[%d..%d] y=[%d..%d] mt=%v (bottom-left hold 2s)",
			dev, name, xInfo.Minimum, xInfo.Maximum, yInfo.Minimum, yInfo.Maximum, isMT)
		watched++
		go readCornerHoldEvents(f, xInfo, yInfo, fire)
	}
	if watched == 0 {
		log.Printf("emergency-watch: no touchscreen input device found")
	}
}

func readInputName(devPath string) string {
	base := filepath.Base(devPath)
	b, err := os.ReadFile(filepath.Join("/sys/class/input", base, "device", "name"))
	if err != nil {
		return "unknown"
	}
	return strings.TrimSpace(string(b))
}

func readCornerHoldEvents(f *os.File, xInfo, yInfo inputAbsInfo, trigger func(reason string)) {
	defer f.Close()

	xSpan := float64(xInfo.Maximum - xInfo.Minimum)
	ySpan := float64(yInfo.Maximum - yInfo.Minimum)
	if xSpan <= 0 {
		xSpan = 1
	}
	if ySpan <= 0 {
		ySpan = 1
	}

	var (
		slot          int32
		active        bool
		touchFresh    bool
		inCornerStart bool
		seenX         bool
		seenY         bool
		curX          int32 = xInfo.Value
		curY          int32 = yInfo.Value

		timerMu   sync.Mutex
		holdTimer *time.Timer
	)

	stopTimer := func() {
		timerMu.Lock()
		if holdTimer != nil {
			holdTimer.Stop()
			holdTimer = nil
		}
		timerMu.Unlock()
	}
	defer stopTimer()

	resetTouch := func() {
		stopTimer()
		active = false
		touchFresh = false
		inCornerStart = false
	}

	startTouch := func() {
		stopTimer()
		active = true
		touchFresh = true
		inCornerStart = false
	}

	evalSyn := func() {
		if !active {
			stopTimer()
			return
		}
		if !seenX || !seenY {
			return
		}
		xN := float64(curX-xInfo.Minimum) / xSpan
		yN := float64(curY-yInfo.Minimum) / ySpan

		if touchFresh {
			touchFresh = false
			if xN <= cornerStartMaxX && yN >= cornerStartMinY {
				inCornerStart = true
				sx, sy := xN, yN
				timerMu.Lock()
				if holdTimer != nil {
					holdTimer.Stop()
				}
				holdTimer = time.AfterFunc(cornerHoldDur, func() {
					trigger(fmt.Sprintf("bottom-left corner held >= 2s (x=%.2f, y=%.2f)", sx, sy))
				})
				timerMu.Unlock()
			}
			return
		}

		if inCornerStart && (xN > cornerHoldMaxX || yN < cornerHoldMinY) {
			stopTimer()
			inCornerStart = false
		}
	}

	var buf [inputEventSize]byte
	for {
		n, err := f.Read(buf[:])
		if err != nil {
			return
		}
		if n < inputEventSize {
			continue
		}
		evType, evCode, evVal := parseInputEvent(buf[:])

		switch evType {
		case evAbs:
			switch evCode {
			case absMTSlot:
				slot = evVal
			case absMTTrackID:
				if slot != 0 {
					continue
				}
				if evVal >= 0 {
					startTouch()
				} else {
					resetTouch()
				}
			case absMTPosX, absX:
				if slot != 0 {
					continue
				}
				if !active {
					startTouch()
				}
				curX = evVal
				seenX = true
			case absMTPosY, absY:
				if slot != 0 {
					continue
				}
				if !active {
					startTouch()
				}
				curY = evVal
				seenY = true
			}
		case evKey:
			if evCode == btnTouch {
				if evVal == 1 {
					if !active {
						startTouch()
					}
				} else if evVal == 0 {
					resetTouch()
				}
			}
		case evSyn:
			if evCode == synReport {
				evalSyn()
			}
		}
	}
}
