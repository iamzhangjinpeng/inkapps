package main

import (
	"encoding/binary"
	"log"
	"math"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

const (
	evSyn = 0x00
	evAbs = 0x03

	synReport = 0x00
	btnTouch  = 0x14a

	absX          = 0x00
	absY          = 0x01
	absMTSlot     = 0x2f
	absMTPosX     = 0x35
	absMTPosY     = 0x36
	absMTTrackID  = 0x39

	// Linux struct input_event = struct timeval (2*sizeof(long)) + type(2) + code(2) + value(4)
	// 自动适配 32 位 ARM（16 字节）与 64 位 ARM/x86_64（24 字节）
	inputEventTimevalSize = int(unsafe.Sizeof(uintptr(0))) * 2
	inputEventSize        = inputEventTimevalSize + 8
)

func parseInputEvent(buf []byte) (evType, evCode uint16, evVal int32) {
	off := inputEventTimevalSize
	evType = binary.LittleEndian.Uint16(buf[off : off+2])
	evCode = binary.LittleEndian.Uint16(buf[off+2 : off+4])
	evVal = int32(binary.LittleEndian.Uint32(buf[off+4 : off+8]))
	return
}

type inputAbsInfo struct {
	Value      int32
	Minimum    int32
	Maximum    int32
	Fuzz       int32
	Flat       int32
	Resolution int32
}

func ioctlGetAbs(fd uintptr, absCode uint16) (inputAbsInfo, bool) {
	var info inputAbsInfo
	// Linux _IOR('E', 0x40 + abs, struct input_absinfo[24 bytes])
	const eviocgabsBase = uintptr(0x80184540)
	_, _, errno := syscall.Syscall(
		syscall.SYS_IOCTL,
		fd,
		eviocgabsBase+uintptr(absCode),
		uintptr(unsafe.Pointer(&info)),
	)
	if errno != 0 || info.Maximum <= info.Minimum {
		return info, false
	}
	return info, true
}

func hasBtnTouch(fd uintptr) bool {
	var keyBits [96]byte
	// Linux _IOC(_IOC_READ, 'E', 0x20 + EV_KEY(1), 96)
	const eviocgbitKey = uintptr((2 << 30) | (96 << 16) | ('E' << 8) | (0x20 + 1))
	_, _, errno := syscall.Syscall(
		syscall.SYS_IOCTL,
		fd,
		eviocgbitKey,
		uintptr(unsafe.Pointer(&keyBits[0])),
	)
	if errno != 0 {
		return false
	}
	idx := btnTouch / 8
	if idx >= len(keyBits) {
		return false
	}
	return (keyBits[idx] & (1 << uint(btnTouch%8))) != 0
}

// probeTouchInputDevice checks whether fd is a touchscreen: either it exposes
// multitouch axes (ABS_MT_POSITION_X/Y) or single-touch ABS_X/Y together with BTN_TOUCH.
// This filters out accelerometers/gyros that also report ABS_X/ABS_Y without BTN_TOUCH.
func probeTouchInputDevice(fd uintptr) (xInfo, yInfo inputAbsInfo, isMT bool, ok bool) {
	xInfo, okX := ioctlGetAbs(fd, absMTPosX)
	yInfo, okY := ioctlGetAbs(fd, absMTPosY)
	if okX && okY {
		return xInfo, yInfo, true, true
	}
	if !hasBtnTouch(fd) {
		return inputAbsInfo{}, inputAbsInfo{}, false, false
	}
	xInfo, okX = ioctlGetAbs(fd, absX)
	yInfo, okY = ioctlGetAbs(fd, absY)
	if okX && okY {
		return xInfo, yInfo, false, true
	}
	return inputAbsInfo{}, inputAbsInfo{}, false, false
}

// startTouchWatch 被动监听触摸屏 /dev/input/event*（不 EVIOCGRAB，不影响浏览器触控），
// 检测到“从屏幕顶部向下滑动”手势时回调 onTopSwipeDown 唤出菜单。
func startTouchWatch(onTopSwipeDown func()) {
	devs, _ := filepath.Glob("/dev/input/event*")
	if len(devs) == 0 {
		return
	}

	var (
		mu          sync.Mutex
		lastTrigger time.Time
	)
	fire := func(startYN, endYN, dxN float64) {
		mu.Lock()
		if time.Since(lastTrigger) < 800*time.Millisecond {
			mu.Unlock()
			return
		}
		lastTrigger = time.Now()
		mu.Unlock()
		log.Printf("touch-watch: top-swipe detected (y: %.2f -> %.2f, dx=%.2f)", startYN, endYN, dxN)
		onTopSwipeDown()
	}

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
		log.Printf("touch-watch: watching %s (%s) x=[%d..%d] y=[%d..%d] mt=%v",
			dev, name, xInfo.Minimum, xInfo.Maximum, yInfo.Minimum, yInfo.Maximum, isMT)
		watched++
		go readTouchEvents(f, xInfo, yInfo, fire)
	}
	if watched == 0 {
		log.Printf("touch-watch: no touchscreen input device found")
	}
}

func readTouchEvents(f *os.File, xInfo, yInfo inputAbsInfo, fire func(startYN, endYN, dxN float64)) {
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
		slot      int32
		active    bool
		hasStartX bool
		hasStartY bool
		startX    int32
		startY    int32
		curX      int32 = xInfo.Value
		curY      int32 = yInfo.Value
		startTime time.Time
		triggered bool
	)

	reset := func() {
		active = false
		hasStartX = false
		hasStartY = false
		triggered = false
	}

	checkSwipe := func(minDY float64) {
		if !active || triggered || !hasStartY {
			return
		}
		if time.Since(startTime) > 1500*time.Millisecond {
			return
		}
		startYN := float64(startY-yInfo.Minimum) / ySpan
		curYN := float64(curY-yInfo.Minimum) / ySpan
		dyN := curYN - startYN
		if startYN > 0.14 || dyN < minDY {
			return
		}
		dxN := 0.0
		if hasStartX {
			dxN = math.Abs(float64(curX-startX)) / xSpan
			if dxN > dyN*0.85 {
				return
			}
		}
		triggered = true
		fire(startYN, curYN, dxN)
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
					active = true
					hasStartX = false
					hasStartY = false
					triggered = false
					startTime = time.Now()
				} else {
					checkSwipe(0.11)
					reset()
				}
			case absMTPosX, absX:
				if slot != 0 {
					continue
				}
				if !active {
					active = true
					triggered = false
					startTime = time.Now()
				}
				curX = evVal
				if !hasStartX {
					startX = evVal
					hasStartX = true
				}
			case absMTPosY, absY:
				if slot != 0 {
					continue
				}
				if !active {
					active = true
					triggered = false
					startTime = time.Now()
				}
				curY = evVal
				if !hasStartY {
					startY = evVal
					hasStartY = true
				}
			}
		case evKey:
			if evCode == btnTouch {
				if evVal == 1 {
					if !active {
						active = true
						hasStartX = false
						hasStartY = false
						triggered = false
						startTime = time.Now()
					}
				} else if evVal == 0 {
					checkSwipe(0.11)
					reset()
				}
			}
		case evSyn:
			if evCode == synReport {
				checkSwipe(0.15)
			}
		}
	}
}
