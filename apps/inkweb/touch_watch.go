package main

import (
	"encoding/binary"
	"io"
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

	absX         = 0x00
	absY         = 0x01
	absMTSlot    = 0x2f
	absMTPosX    = 0x35
	absMTPosY    = 0x36
	absMTTrackID = 0x39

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
func startTouchWatch(stopCh <-chan struct{}, onTopSwipeDown func()) {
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
		log.Printf("touch-watch: watching %s (%s) x=[%d..%d] y=[%d..%d] mt=%v",
			dev, name, xInfo.Minimum, xInfo.Maximum, yInfo.Minimum, yInfo.Maximum, isMT)
		watched++
		go func(file *os.File, xi, yi inputAbsInfo) {
			if stopCh != nil {
				go func() {
					<-stopCh
					_ = file.Close()
				}()
			}
			readTouchEvents(file, xi, yi, axis, fire)
		}(f, xInfo, yInfo)
	}
	if watched == 0 {
		log.Printf("touch-watch: no touchscreen input device found")
	}
}

type swipeSlotState struct {
	active    bool
	hasStartX bool
	hasStartY bool
	startX    int32
	startY    int32
	curX      int32
	curY      int32
	startTime time.Time
	triggered bool
}

func readTouchEvents(r io.ReadCloser, xInfo, yInfo inputAbsInfo, axis touchAxisTransform, fire func(startYN, endYN, dxN float64)) {
	defer r.Close()

	var (
		curSlot int32
		slots   = map[int32]*swipeSlotState{}
	)

	getSlot := func(id int32) *swipeSlotState {
		st, ok := slots[id]
		if !ok {
			st = &swipeSlotState{curX: xInfo.Value, curY: yInfo.Value}
			slots[id] = st
		}
		return st
	}

	reset := func(st *swipeSlotState) {
		st.active = false
		st.hasStartX = false
		st.hasStartY = false
		st.triggered = false
	}

	checkSwipe := func(st *swipeSlotState, minDY float64) {
		if !st.active || st.triggered || !st.hasStartY {
			return
		}
		if time.Since(st.startTime) > 1500*time.Millisecond {
			return
		}
		sx := st.startX
		cx := st.curX
		if !st.hasStartX {
			sx, cx = xInfo.Minimum, xInfo.Minimum
		}
		startXN, startYN := axis.normalize(sx, st.startY, xInfo, yInfo)
		curXN, curYN := axis.normalize(cx, st.curY, xInfo, yInfo)
		dyN := curYN - startYN
		if startYN > 0.14 || dyN < minDY {
			return
		}
		dxN := 0.0
		if st.hasStartX {
			dxN = math.Abs(curXN - startXN)
			if dxN > dyN*0.85 {
				return
			}
		}
		st.triggered = true
		fire(startYN, curYN, dxN)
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
					st.active = true
					st.hasStartX = false
					st.hasStartY = false
					st.triggered = false
					st.startTime = time.Now()
				} else {
					checkSwipe(st, 0.11)
					reset(st)
				}
			case absMTPosX, absX:
				st := getSlot(curSlot)
				if !st.active {
					st.active = true
					st.triggered = false
					st.startTime = time.Now()
				}
				st.curX = evVal
				if !st.hasStartX {
					st.startX = evVal
					st.hasStartX = true
				}
			case absMTPosY, absY:
				st := getSlot(curSlot)
				if !st.active {
					st.active = true
					st.triggered = false
					st.startTime = time.Now()
				}
				st.curY = evVal
				if !st.hasStartY {
					st.startY = evVal
					st.hasStartY = true
				}
			}
		case evKey:
			if evCode == btnTouch {
				st := getSlot(0)
				if evVal == 1 {
					if !st.active {
						st.active = true
						st.hasStartX = false
						st.hasStartY = false
						st.triggered = false
						st.startTime = time.Now()
					}
				} else if evVal == 0 {
					checkSwipe(st, 0.11)
					reset(st)
				}
			}
		case evSyn:
			if evCode == synReport {
				for _, st := range slots {
					checkSwipe(st, 0.15)
				}
			}
		}
	}
}
