//go:build linux

package input

import (
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

const (
	evSyn = 0x00
	evKey = 0x01
	evAbs = 0x03

	synReport  = 0x00
	synDropped = 0x03

	btnTouch = 0x14a
	keyPower = 116

	absX            = 0x00
	absY            = 0x01
	absMTSlot       = 0x2f
	absMTPositionX  = 0x35
	absMTPositionY  = 0x36
	absMTTrackingID = 0x39

	eviocGrab = 0x40044590
)

type inputAbsInfo struct {
	Value      int32
	Minimum    int32
	Maximum    int32
	Fuzz       int32
	Flat       int32
	Resolution int32
}

type inputEvent struct {
	Time  syscall.Timeval
	Type  uint16
	Code  uint16
	Value int32
}

func eviocGBit(evType uint32, byteLen uint32) uintptr {
	// _IOC(_IOC_READ, 'E', 0x20 + evType, byteLen)
	return uintptr((2 << 30) | (byteLen << 16) | ('E' << 8) | (0x20 + evType))
}

func eviocGAbs(absCode uint32) uintptr {
	// _IOR('E', 0x40 + absCode, struct input_absinfo) — sizeof(input_absinfo) == 24
	return uintptr((2 << 30) | (24 << 16) | ('E' << 8) | (0x40 + absCode))
}

func testBit(buf []byte, bit int) bool {
	idx := bit / 8
	if idx < 0 || idx >= len(buf) {
		return false
	}
	return (buf[idx] & (1 << uint(bit%8))) != 0
}

// TouchReader reads and grabs a Linux evdev touchscreen device.
type TouchReader struct {
	file      *os.File
	closeOnce sync.Once
	events    chan Event
	screenW   int
	screenH   int
	minX      int32
	maxX      int32
	minY      int32
	maxY      int32
	initX     int32
	initY     int32
	initHasX  bool
	initHasY  bool
	swapXY    bool
	flipX     bool
	flipY     bool
	grabbed   bool
}

// OpenTouch discovers the touchscreen evdev node (or uses devPath if specified),
// grabs it exclusively (EVIOCGRAB) so the Kindle UI underneath does not receive taps,
// and starts streaming parsed gesture events.
func OpenTouch(devPath string, screenW, screenH int) (*TouchReader, error) {
	if devPath == "" {
		var err error
		devPath, err = discoverTouchDevice()
		if err != nil {
			return nil, err
		}
	}

	f, err := os.OpenFile(devPath, os.O_RDONLY, 0)
	if err != nil {
		return nil, fmt.Errorf("open touch %s: %w", devPath, err)
	}

	tr := &TouchReader{
		file:    f,
		events:  make(chan Event, 16),
		screenW: screenW,
		screenH: screenH,
		maxX:    int32(screenW - 1),
		maxY:    int32(screenH - 1),
		swapXY:  os.Getenv("INK_TOUCH_SWAP_XY") == "1",
		flipX:   os.Getenv("INK_TOUCH_FLIP_X") == "1",
		flipY:   os.Getenv("INK_TOUCH_FLIP_Y") == "1",
	}

	// Read raw coordinate bounds (prefer MT axes, fallback to single-touch ABS_X/ABS_Y).
	var absXInfo, absYInfo inputAbsInfo
	if ioctlFilePtr(f, eviocGAbs(absMTPositionX), unsafe.Pointer(&absXInfo)) == nil && absXInfo.Maximum > absXInfo.Minimum {
		tr.minX, tr.maxX, tr.initX, tr.initHasX = absXInfo.Minimum, absXInfo.Maximum, absXInfo.Value, true
	} else if ioctlFilePtr(f, eviocGAbs(absX), unsafe.Pointer(&absXInfo)) == nil && absXInfo.Maximum > absXInfo.Minimum {
		tr.minX, tr.maxX, tr.initX, tr.initHasX = absXInfo.Minimum, absXInfo.Maximum, absXInfo.Value, true
	}
	if ioctlFilePtr(f, eviocGAbs(absMTPositionY), unsafe.Pointer(&absYInfo)) == nil && absYInfo.Maximum > absYInfo.Minimum {
		tr.minY, tr.maxY, tr.initY, tr.initHasY = absYInfo.Minimum, absYInfo.Maximum, absYInfo.Value, true
	} else if ioctlFilePtr(f, eviocGAbs(absY), unsafe.Pointer(&absYInfo)) == nil && absYInfo.Maximum > absYInfo.Minimum {
		tr.minY, tr.maxY, tr.initY, tr.initHasY = absYInfo.Minimum, absYInfo.Maximum, absYInfo.Value, true
	}

	// Grab exclusively so underlying Kindle X11 / KPPMainApp ignores our taps.
	if ioctlFileInt(f, eviocGrab, 1) == nil {
		tr.grabbed = true
	}

	fmt.Fprintf(os.Stderr, "input: touch dev=%s X=[%d,%d] Y=[%d,%d] swapXY=%v flipX=%v flipY=%v grabbed=%v\n",
		devPath, tr.minX, tr.maxX, tr.minY, tr.maxY, tr.swapXY, tr.flipX, tr.flipY, tr.grabbed)

	go tr.loop(f)
	return tr, nil
}

// WatchPowerKey passively listens (without EVIOCGRAB) on evdev devices that support
// KEY_POWER so the app can exit cleanly before Kindle enters screensaver/sleep.
func WatchPowerKey() (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	matches, err := filepath.Glob("/dev/input/event*")
	if err != nil {
		return ch, func() {}
	}
	var files []*os.File
	for _, p := range matches {
		f, err := os.OpenFile(p, os.O_RDONLY, 0)
		if err != nil {
			continue
		}
		var evBits [8]byte
		var keyBits [96]byte
		okEv := ioctlFilePtr(f, eviocGBit(0, uint32(len(evBits))), unsafe.Pointer(&evBits[0])) == nil
		okKey := okEv && testBit(evBits[:], evKey) &&
			ioctlFilePtr(f, eviocGBit(evKey, uint32(len(keyBits))), unsafe.Pointer(&keyBits[0])) == nil
		if !okKey || !testBit(keyBits[:], keyPower) {
			f.Close()
			continue
		}
		files = append(files, f)
		go func(dev *os.File) {
			var ev inputEvent
			for {
				if err := binary.Read(dev, binary.LittleEndian, &ev); err != nil {
					return
				}
				if ev.Type == evKey && ev.Code == keyPower && ev.Value == 1 {
					select {
					case ch <- struct{}{}:
					default:
					}
					return
				}
			}
		}(f)
	}
	closeAll := func() {
		for _, f := range files {
			_ = f.Close()
		}
	}
	return ch, closeAll
}

func discoverTouchDevice() (string, error) {
	if env := strings.TrimSpace(os.Getenv("INK_TOUCH_DEV")); env != "" {
		return env, nil
	}
	matches, err := filepath.Glob("/dev/input/event*")
	if err != nil {
		return "", err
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
		f.Close()
		if okAbs && (testBit(absBits[:], absMTPositionX) || (testBit(absBits[:], absX) && testBit(absBits[:], absY))) {
			return p, nil
		}
	}
	return "", fmt.Errorf("no touchscreen evdev found under /dev/input/event*")
}

func (tr *TouchReader) Events() <-chan Event {
	return tr.events
}

func (tr *TouchReader) Close() error {
	var err error
	tr.closeOnce.Do(func() {
		if tr.file == nil {
			return
		}
		if tr.grabbed {
			_ = ioctlFileInt(tr.file, eviocGrab, 0)
			tr.grabbed = false
		}
		err = tr.file.Close()
	})
	return err
}

func (tr *TouchReader) mapPoint(rawX, rawY int32) (int, int) {
	xRange := tr.maxX - tr.minX
	yRange := tr.maxY - tr.minY
	if xRange <= 0 {
		xRange = 1
	}
	if yRange <= 0 {
		yRange = 1
	}

	nx := float64(rawX-tr.minX) / float64(xRange)
	ny := float64(rawY-tr.minY) / float64(yRange)
	if tr.swapXY {
		nx, ny = ny, nx
	}
	if tr.flipX {
		nx = 1.0 - nx
	}
	if tr.flipY {
		ny = 1.0 - ny
	}

	x := int(nx*float64(tr.screenW) + 0.5)
	y := int(ny*float64(tr.screenH) + 0.5)
	if x < 0 {
		x = 0
	} else if x >= tr.screenW {
		x = tr.screenW - 1
	}
	if y < 0 {
		y = 0
	} else if y >= tr.screenH {
		y = tr.screenH - 1
	}
	return x, y
}

func (tr *TouchReader) loop(f *os.File) {
	defer close(tr.events)

	var (
		ev        inputEvent
		curSlot   int32
		touching  bool
		hasStart  bool
		curX      = tr.initX
		curY      = tr.initY
		startX    int
		startY    int
		hasX      = tr.initHasX
		hasY      = tr.initHasY
		sawMT     bool
		pendingUp bool
	)

	swipeThreshold := tr.screenW / 12
	if swipeThreshold < 60 {
		swipeThreshold = 60
	}

	for {
		if err := binary.Read(f, binary.LittleEndian, &ev); err != nil {
			return
		}
		switch ev.Type {
		case evAbs:
			switch ev.Code {
			case absMTSlot:
				curSlot = ev.Value
			case absMTPositionX:
				sawMT = true
				if curSlot == 0 {
					curX = ev.Value
					hasX = true
				}
			case absMTPositionY:
				sawMT = true
				if curSlot == 0 {
					curY = ev.Value
					hasY = true
				}
			case absX:
				if !sawMT {
					curX = ev.Value
					hasX = true
				}
			case absY:
				if !sawMT {
					curY = ev.Value
					hasY = true
				}
			case absMTTrackingID:
				sawMT = true
				if curSlot != 0 {
					continue
				}
				if ev.Value >= 0 {
					touching = true
					hasStart = false
					pendingUp = false
				} else if touching {
					pendingUp = true
				}
			}
		case evKey:
			if ev.Code == btnTouch {
				if ev.Value > 0 {
					touching = true
					hasStart = false
					pendingUp = false
				} else if touching {
					pendingUp = true
				}
			}
		case evSyn:
			if ev.Code == synDropped {
				touching = false
				hasStart = false
				pendingUp = false
				continue
			}
			if ev.Code != synReport {
				continue
			}
			if touching && !hasStart && hasX && hasY {
				startX, startY = tr.mapPoint(curX, curY)
				hasStart = true
			}
			if pendingUp {
				if hasStart {
					endX, endY := tr.mapPoint(curX, curY)
					dx := endX - startX
					dy := endY - startY
					absDX := dx
					if absDX < 0 {
						absDX = -absDX
					}
					absDY := dy
					if absDY < 0 {
						absDY = -absDY
					}

					kind := EventTap
					if absDX >= swipeThreshold && absDX >= absDY {
						if dx < 0 {
							kind = EventSwipeLeft
						} else {
							kind = EventSwipeRight
						}
					} else if absDY >= swipeThreshold && absDY > absDX {
						if dy < 0 {
							kind = EventSwipeUp
						} else {
							kind = EventSwipeDown
						}
					}

					select {
					case tr.events <- Event{
						Kind:   kind,
						X:      endX,
						Y:      endY,
						StartX: startX,
						StartY: startY,
					}:
					default:
					}
				}
				touching = false
				hasStart = false
				pendingUp = false
			}
		}
	}
}

func ioctlFilePtr(f *os.File, req uintptr, arg unsafe.Pointer) error {
	raw, err := f.SyscallConn()
	if err != nil {
		return ioctlPtr(f.Fd(), req, arg)
	}
	var ierr error
	if cerr := raw.Control(func(fd uintptr) {
		ierr = ioctlPtr(fd, req, arg)
	}); cerr != nil {
		return cerr
	}
	return ierr
}

func ioctlFileInt(f *os.File, req uintptr, val uintptr) error {
	raw, err := f.SyscallConn()
	if err != nil {
		_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), req, val)
		if errno != 0 {
			return errno
		}
		return nil
	}
	var ierr error
	if cerr := raw.Control(func(fd uintptr) {
		_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, req, val)
		if errno != 0 {
			ierr = errno
		}
	}); cerr != nil {
		return cerr
	}
	return ierr
}

func ioctlPtr(fd uintptr, req uintptr, arg unsafe.Pointer) error {
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, req, uintptr(arg))
	if errno != 0 {
		return errno
	}
	return nil
}
