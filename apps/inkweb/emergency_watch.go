package main

import (
	"fmt"
	"io"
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

type touchAxisTransform struct {
	swapXY bool
	flipX  bool
	flipY  bool
}

func loadTouchAxisTransform() touchAxisTransform {
	return touchAxisTransform{
		swapXY: os.Getenv("INK_TOUCH_SWAP_XY") == "1",
		flipX:  os.Getenv("INK_TOUCH_FLIP_X") == "1",
		flipY:  os.Getenv("INK_TOUCH_FLIP_Y") == "1",
	}
}

func (t touchAxisTransform) normalize(rawX, rawY int32, xInfo, yInfo inputAbsInfo) (float64, float64) {
	xSpan := float64(xInfo.Maximum - xInfo.Minimum)
	ySpan := float64(yInfo.Maximum - yInfo.Minimum)
	if xSpan <= 0 {
		xSpan = 1
	}
	if ySpan <= 0 {
		ySpan = 1
	}
	nx := float64(rawX-xInfo.Minimum) / xSpan
	ny := float64(rawY-yInfo.Minimum) / ySpan
	if t.swapXY {
		nx, ny = ny, nx
	}
	if t.flipX {
		nx = 1.0 - nx
	}
	if t.flipY {
		ny = 1.0 - ny
	}
	return nx, ny
}

// startEmergencyWatch 独立被动监听触摸屏 /dev/input/event*（不抢占 EVIOCGRAB，无 X11 依赖）：
// 在屏幕左下角区域持续长按 2 秒触发急停回调（不监听电源键，不干涉锁屏）。
func startEmergencyWatch(stopCh <-chan struct{}, onTrigger func(reason string)) {
	devs, _ := filepath.Glob("/dev/input/event*")
	if len(devs) == 0 {
		return
	}

	var (
		mu          sync.Mutex
		lastTrigger time.Time
	)
	fire := func(reason string) {
		mu.Lock()
		// Allow re-triggering after 3s cooldown in case an exit attempt stalled.
		if time.Since(lastTrigger) < 3*time.Second {
			mu.Unlock()
			return
		}
		lastTrigger = time.Now()
		mu.Unlock()
		log.Printf("emergency-watch: triggered (%s)", reason)
		onTrigger(reason)
	}

	axis := loadTouchAxisTransform()
	watched := 0
	for _, dev := range devs {
		f, err := os.Open(dev)
		if err != nil {
			continue
		}
		xInfo, yInfo, isMT, ok := probeTouchInputDevice(f.Fd())
		if !ok {
			_ = f.Close()
			continue
		}
		name := readInputName(dev)
		log.Printf("emergency-watch: watching %s (%s) x=[%d..%d] y=[%d..%d] mt=%v (bottom-left hold 2s)",
			dev, name, xInfo.Minimum, xInfo.Maximum, yInfo.Minimum, yInfo.Maximum, isMT)
		watched++
		go func(file *os.File, xi, yi inputAbsInfo) {
			if stopCh != nil {
				go func() {
					<-stopCh
					_ = file.Close()
				}()
			}
			readCornerHoldEvents(file, xi, yi, axis, cornerHoldDur, fire)
		}(f, xInfo, yInfo)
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

type cornerSlotState struct {
	active        bool
	touchFresh    bool
	inCornerStart bool
	hasX          bool
	hasY          bool
	curX          int32
	curY          int32
	holdTimer     *time.Timer
}

func readCornerHoldEvents(r io.ReadCloser, xInfo, yInfo inputAbsInfo, axis touchAxisTransform, holdDur time.Duration, trigger func(reason string)) {
	defer r.Close()

	var (
		curSlot int32
		timerMu sync.Mutex
		slots   = map[int32]*cornerSlotState{}
	)

	getSlot := func(id int32) *cornerSlotState {
		st, ok := slots[id]
		if !ok {
			st = &cornerSlotState{curX: xInfo.Value, curY: yInfo.Value}
			slots[id] = st
		}
		return st
	}

	stopSlotTimer := func(st *cornerSlotState) {
		timerMu.Lock()
		if st.holdTimer != nil {
			st.holdTimer.Stop()
			st.holdTimer = nil
		}
		timerMu.Unlock()
	}

	defer func() {
		for _, st := range slots {
			stopSlotTimer(st)
		}
	}()

	resetTouch := func(st *cornerSlotState) {
		stopSlotTimer(st)
		st.active = false
		st.touchFresh = false
		st.inCornerStart = false
		st.hasX = false
		st.hasY = false
	}

	startTouch := func(st *cornerSlotState) {
		stopSlotTimer(st)
		st.active = true
		st.touchFresh = true
		st.inCornerStart = false
		st.hasX = false
		st.hasY = false
	}

	evalSyn := func() {
		for _, st := range slots {
			if !st.active {
				stopSlotTimer(st)
				continue
			}
			if !st.hasX || !st.hasY {
				continue
			}
			xN, yN := axis.normalize(st.curX, st.curY, xInfo, yInfo)
			if st.touchFresh {
				st.touchFresh = false
				if xN <= cornerStartMaxX && yN >= cornerStartMinY {
					st.inCornerStart = true
					sx, sy := xN, yN
					timerMu.Lock()
					if st.holdTimer != nil {
						st.holdTimer.Stop()
					}
					st.holdTimer = time.AfterFunc(holdDur, func() {
						trigger(fmt.Sprintf("bottom-left corner held >= %s (x=%.2f, y=%.2f)", holdDur, sx, sy))
					})
					timerMu.Unlock()
				}
				continue
			}
			if st.inCornerStart && (xN > cornerHoldMaxX || yN < cornerHoldMinY) {
				stopSlotTimer(st)
				st.inCornerStart = false
			}
		}
	}

	var buf [inputEventSize]byte
	for {
		if _, err := io.ReadFull(r, buf[:]); err != nil {
			return
		}
		evType, evCode, evVal := parseInputEvent(buf[:])

		switch evType {
		case evAbs:
			switch evCode {
			case absMTSlot:
				curSlot = evVal
			case absMTTrackID:
				st := getSlot(curSlot)
				if evVal >= 0 {
					startTouch(st)
				} else {
					resetTouch(st)
				}
			case absMTPosX, absX:
				st := getSlot(curSlot)
				if !st.active {
					startTouch(st)
				}
				st.curX = evVal
				st.hasX = true
			case absMTPosY, absY:
				st := getSlot(curSlot)
				if !st.active {
					startTouch(st)
				}
				st.curY = evVal
				st.hasY = true
			}
		case evKey:
			if evCode == btnTouch {
				st := getSlot(0)
				if evVal == 1 {
					if !st.active {
						startTouch(st)
					}
				} else if evVal == 0 {
					resetTouch(st)
				}
			}
		case evSyn:
			if evCode == synReport {
				evalSyn()
			}
		}
	}
}
