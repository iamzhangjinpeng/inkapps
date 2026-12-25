//go:build linux

package epd

import (
	"fmt"
	"image"
	"os"
	"sync"
	"syscall"
	"unsafe"
)

const (
	fbioGetVScreenInfo = 0x4600
	fbioGetFScreenInfo = 0x4602

	// MXCFB_SEND_UPDATE ioctl variants across Kindle i.MX and MTK kernels (verified against KOReader mxcfb_kindle_h.lua):
	// _IOW('F', 0x2E, sizeof(struct mxcfb_update_data*))
	mxcfbSendUpdateMTK   = 0x4060462e // 96 bytes: MediaTek MT8110/MT8113 (KPW5, KPW6, KT5, Scribe, Colorsoft)
	mxcfbSendUpdateRex   = 0x4050462e // 80 bytes: i.MX6SLL Rex (KPW4, KT4, Linux 4.1.15)
	mxcfbSendUpdateZelda = 0x4058462e // 88 bytes: i.MX7D Zelda (Oasis 2/3)
	mxcfbSendUpdateWario = 0x4048462e // 72 bytes: i.MX6SL Wario (KPW2/3, KV, Oasis 1)
	mxcfbSendUpdateV1    = 0x4044462e // 68 bytes: legacy i.MX50/6SL without hist fields

	waveformModeAuto = 0x101
	waveformModeDU   = 1
	waveformModeGC16 = 2

	updateModePartial = 0
	updateModeFull    = 1

	tempUseAmbient = 0x1001

	grayscale8Bit         = 1
	grayscale8BitInverted = 2
)

type fbBitfield struct {
	Offset   uint32
	Length   uint32
	MsbRight uint32
}

type fbVarScreenInfo struct {
	Xres         uint32
	Yres         uint32
	XresVirtual  uint32
	YresVirtual  uint32
	Xoffset      uint32
	Yoffset      uint32
	BitsPerPixel uint32
	Grayscale    uint32
	Red          fbBitfield
	Green        fbBitfield
	Blue         fbBitfield
	Transp       fbBitfield
	Nonstd       uint32
	Activate     uint32
	Height       uint32
	Width        uint32
	AccelFlags   uint32
	Pixclock     uint32
	LeftMargin   uint32
	RightMargin  uint32
	UpperMargin  uint32
	LowerMargin  uint32
	HsyncLen     uint32
	VsyncLen     uint32
	Sync         uint32
	Vmode        uint32
	Rotate       uint32
	Colorspace   uint32
	Reserved     [4]uint32
}

type fbFixScreenInfo struct {
	ID           [16]byte
	SmemStart    uintptr
	SmemLen      uint32
	Type         uint32
	TypeAux      uint32
	Visual       uint32
	Xpanstep     uint16
	Ypanstep     uint16
	Ywrapstep    uint16
	_            uint16
	LineLength   uint32
	MmioStart    uintptr
	MmioLen      uint32
	Accel        uint32
	Capabilities uint16
	Reserved     [2]uint16
}

type mxcfbRect struct {
	Top    uint32
	Left   uint32
	Width  uint32
	Height uint32
}

type mxcfbAltBufferDataV2 struct {
	PhysAddr        uint32
	Width           uint32
	Height          uint32
	AltUpdateRegion mxcfbRect
}

type mxcfbAltBufferDataV1 struct {
	VirtAddr        uint32
	PhysAddr        uint32
	Width           uint32
	Height          uint32
	AltUpdateRegion mxcfbRect
}

type mxcfbSwipeData struct {
	Direction uint32
	Steps     uint32
}

// 96 bytes — MediaTek MT8110/MT8113 (Kindle Paperwhite 5/6, Basic 2022/2024, Scribe, Colorsoft)
type mxcfbUpdateDataMTK struct {
	UpdateRegion         mxcfbRect
	WaveformMode         uint32
	UpdateMode           uint32
	UpdateMarker         uint32
	Temp                 int32
	Flags                uint32
	DitherMode           int32
	QuantBit             int32
	AltBufferData        mxcfbAltBufferDataV2
	SwipeData            mxcfbSwipeData
	HistBWWaveformMode   uint32
	HistGrayWaveformMode uint32
	TsPxp                uint32
	TsEpdc               uint32
}

// 80 bytes — i.MX6SLL Rex (Kindle Paperwhite 4, KT4, Linux 4.1.15)
type mxcfbUpdateDataRex struct {
	UpdateRegion         mxcfbRect
	WaveformMode         uint32
	UpdateMode           uint32
	UpdateMarker         uint32
	Temp                 int32
	Flags                uint32
	DitherMode           int32
	QuantBit             int32
	AltBufferData        mxcfbAltBufferDataV2
	HistBWWaveformMode   uint32
	HistGrayWaveformMode uint32
}

// 88 bytes — i.MX7D Zelda (Kindle Oasis 2/3)
type mxcfbUpdateDataZelda struct {
	UpdateRegion         mxcfbRect
	WaveformMode         uint32
	UpdateMode           uint32
	UpdateMarker         uint32
	Temp                 int32
	Flags                uint32
	DitherMode           int32
	QuantBit             int32
	AltBufferData        mxcfbAltBufferDataV2
	HistBWWaveformMode   uint32
	HistGrayWaveformMode uint32
	TsPxp                uint32
	TsEpdc               uint32
}

// 72 bytes — i.MX6SL Wario (Kindle PW2/PW3, KV, Oasis 1)
type mxcfbUpdateDataWario struct {
	UpdateRegion         mxcfbRect
	WaveformMode         uint32
	UpdateMode           uint32
	UpdateMarker         uint32
	HistBWWaveformMode   uint32
	HistGrayWaveformMode uint32
	Temp                 int32
	Flags                uint32
	AltBufferData        mxcfbAltBufferDataV2
}

// 68 bytes — legacy i.MX50/6SL
type mxcfbUpdateDataV1 struct {
	UpdateRegion  mxcfbRect
	WaveformMode  uint32
	UpdateMode    uint32
	UpdateMarker  uint32
	Temp          int32
	Flags         uint32
	AltBufferData mxcfbAltBufferDataV1
}

// FBDisplay writes directly to Linux /dev/fb0 and triggers i.MX EPDC refreshes.
type FBDisplay struct {
	mu         sync.Mutex
	file       *os.File
	mem        []byte
	vinfo      fbVarScreenInfo
	finfo      fbFixScreenInfo
	marker     uint32
	ioctlProto uintptr // cached working MXCFB_SEND_UPDATE ioctl
}

// Open opens /dev/fb0 (or devicePath if non-empty) and mmaps the framebuffer.
func Open(devicePath string) (*FBDisplay, error) {
	if devicePath == "" {
		devicePath = "/dev/fb0"
	}
	f, err := os.OpenFile(devicePath, os.O_RDWR, 0)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", devicePath, err)
	}

	d := &FBDisplay{file: f, marker: 1}
	if err := ioctlPtr(f.Fd(), fbioGetVScreenInfo, unsafe.Pointer(&d.vinfo)); err != nil {
		f.Close()
		return nil, fmt.Errorf("FBIOGET_VSCREENINFO: %w", err)
	}
	if err := ioctlPtr(f.Fd(), fbioGetFScreenInfo, unsafe.Pointer(&d.finfo)); err != nil {
		f.Close()
		return nil, fmt.Errorf("FBIOGET_FSCREENINFO: %w", err)
	}

	mapLen := int(d.finfo.SmemLen)
	if mapLen <= 0 {
		mapLen = int(d.vinfo.YresVirtual * d.finfo.LineLength)
	}
	mem, err := syscall.Mmap(int(f.Fd()), 0, mapLen, syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_SHARED)
	if err != nil {
		f.Close()
		return nil, fmt.Errorf("mmap %s (%d bytes): %w", devicePath, mapLen, err)
	}
	d.mem = mem
	return d, nil
}

func (d *FBDisplay) Width() int  { return int(d.vinfo.Xres) }
func (d *FBDisplay) Height() int { return int(d.vinfo.Yres) }

func (d *FBDisplay) Close() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	var firstErr error
	if d.mem != nil {
		if err := syscall.Munmap(d.mem); err != nil && firstErr == nil {
			firstErr = err
		}
		d.mem = nil
	}
	if d.file != nil {
		if err := d.file.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
		d.file = nil
	}
	return firstErr
}

// Blit copies img to /dev/fb0 and submits an EPDC refresh ioctl.
func (d *FBDisplay) Blit(img *image.Gray, rect image.Rectangle, mode RefreshMode) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.mem == nil {
		return fmt.Errorf("framebuffer closed")
	}
	screenBounds := image.Rect(0, 0, d.Width(), d.Height())
	if rect.Empty() {
		rect = screenBounds
	}
	rect = rect.Intersect(screenBounds).Intersect(img.Bounds())
	if rect.Empty() {
		return nil
	}

	bpp := d.vinfo.BitsPerPixel
	stride := int(d.finfo.LineLength)
	xOff := int(d.vinfo.Xoffset)
	yOff := int(d.vinfo.Yoffset)
	invert := d.vinfo.Grayscale == grayscale8BitInverted

	switch bpp {
	case 8:
		for y := rect.Min.Y; y < rect.Max.Y; y++ {
			dstRow := (y+yOff)*stride + (rect.Min.X + xOff)
			srcRow := img.PixOffset(rect.Min.X, y)
			w := rect.Dx()
			if dstRow < 0 || dstRow+w > len(d.mem) {
				continue
			}
			if !invert {
				copy(d.mem[dstRow:dstRow+w], img.Pix[srcRow:srcRow+w])
			} else {
				for i := 0; i < w; i++ {
					d.mem[dstRow+i] = 255 - img.Pix[srcRow+i]
				}
			}
		}
	case 16:
		for y := rect.Min.Y; y < rect.Max.Y; y++ {
			dstRow := (y+yOff)*stride + (rect.Min.X+xOff)*2
			srcRow := img.PixOffset(rect.Min.X, y)
			w := rect.Dx()
			if dstRow < 0 || dstRow+w*2 > len(d.mem) {
				continue
			}
			for i := 0; i < w; i++ {
				g := img.Pix[srcRow+i]
				// RGB565 grayscale
				rgb565 := (uint16(g>>3) << 11) | (uint16(g>>2) << 5) | uint16(g>>3)
				d.mem[dstRow+i*2] = byte(rgb565 & 0xff)
				d.mem[dstRow+i*2+1] = byte(rgb565 >> 8)
			}
		}
	case 32:
		for y := rect.Min.Y; y < rect.Max.Y; y++ {
			dstRow := (y+yOff)*stride + (rect.Min.X+xOff)*4
			srcRow := img.PixOffset(rect.Min.X, y)
			w := rect.Dx()
			if dstRow < 0 || dstRow+w*4 > len(d.mem) {
				continue
			}
			for i := 0; i < w; i++ {
				g := img.Pix[srcRow+i]
				o := dstRow + i*4
				d.mem[o] = g
				d.mem[o+1] = g
				d.mem[o+2] = g
				d.mem[o+3] = 0xff
			}
		}
	default:
		return fmt.Errorf("unsupported framebuffer bpp=%d", bpp)
	}

	return d.sendUpdate(rect, mode)
}

func (d *FBDisplay) sendUpdate(rect image.Rectangle, mode RefreshMode) error {
	d.marker++
	if d.marker == 0 {
		d.marker = 1
	}

	reg := mxcfbRect{
		Top:    uint32(rect.Min.Y),
		Left:   uint32(rect.Min.X),
		Width:  uint32(rect.Dx()),
		Height: uint32(rect.Dy()),
	}

	wf := uint32(waveformModeGC16)
	updMode := uint32(updateModePartial)
	if mode == RefreshFull {
		wf = waveformModeGC16
		updMode = updateModeFull
	}

	tryProto := func(proto uintptr) error {
		switch proto {
		case mxcfbSendUpdateMTK:
			u := mxcfbUpdateDataMTK{
				UpdateRegion:         reg,
				WaveformMode:         wf,
				UpdateMode:           updMode,
				UpdateMarker:         d.marker,
				Temp:                 tempUseAmbient,
				Flags:                0,
				DitherMode:           0,
				QuantBit:             0,
				HistBWWaveformMode:   waveformModeDU,
				HistGrayWaveformMode: waveformModeGC16,
			}
			return ioctlPtr(d.file.Fd(), proto, unsafe.Pointer(&u))
		case mxcfbSendUpdateRex:
			u := mxcfbUpdateDataRex{
				UpdateRegion:         reg,
				WaveformMode:         wf,
				UpdateMode:           updMode,
				UpdateMarker:         d.marker,
				Temp:                 tempUseAmbient,
				Flags:                0,
				DitherMode:           0, // Disable PxP ordered dithering (prevents vertical stripes on KPW4 Rex)
				QuantBit:             0,
				HistBWWaveformMode:   waveformModeDU,
				HistGrayWaveformMode: waveformModeGC16,
			}
			return ioctlPtr(d.file.Fd(), proto, unsafe.Pointer(&u))
		case mxcfbSendUpdateZelda:
			u := mxcfbUpdateDataZelda{
				UpdateRegion:         reg,
				WaveformMode:         wf,
				UpdateMode:           updMode,
				UpdateMarker:         d.marker,
				Temp:                 tempUseAmbient,
				Flags:                0,
				DitherMode:           0,
				QuantBit:             0,
				HistBWWaveformMode:   waveformModeDU,
				HistGrayWaveformMode: waveformModeGC16,
			}
			return ioctlPtr(d.file.Fd(), proto, unsafe.Pointer(&u))
		case mxcfbSendUpdateWario:
			u := mxcfbUpdateDataWario{
				UpdateRegion:         reg,
				WaveformMode:         wf,
				UpdateMode:           updMode,
				UpdateMarker:         d.marker,
				HistBWWaveformMode:   waveformModeDU,
				HistGrayWaveformMode: waveformModeGC16,
				Temp:                 tempUseAmbient,
				Flags:                0,
			}
			return ioctlPtr(d.file.Fd(), proto, unsafe.Pointer(&u))
		case mxcfbSendUpdateV1:
			u := mxcfbUpdateDataV1{
				UpdateRegion: reg,
				WaveformMode: wf,
				UpdateMode:   updMode,
				UpdateMarker: d.marker,
				Temp:         tempUseAmbient,
				Flags:        0,
			}
			return ioctlPtr(d.file.Fd(), proto, unsafe.Pointer(&u))
		default:
			return fmt.Errorf("unknown mxcfb ioctl 0x%x", proto)
		}
	}

	if d.ioctlProto != 0 {
		return tryProto(d.ioctlProto)
	}

	// Probe in order of likelihood: Rex (80B, KPW4/KT4) -> MTK (96B, KPW5/6/KT5/Scribe/Colorsoft) -> Zelda (88B, Oasis 2/3) -> Wario (72B, PW2/3/KV/Oasis 1) -> V1 (68B).
	var lastErr error
	for _, proto := range []uintptr{mxcfbSendUpdateRex, mxcfbSendUpdateMTK, mxcfbSendUpdateZelda, mxcfbSendUpdateWario, mxcfbSendUpdateV1} {
		if err := tryProto(proto); err == nil {
			d.ioctlProto = proto
			fmt.Fprintf(os.Stderr, "epd: using MXCFB_SEND_UPDATE ioctl=0x%x (%dx%d bpp=%d gray=%d)\n",
				proto, d.vinfo.Xres, d.vinfo.Yres, d.vinfo.BitsPerPixel, d.vinfo.Grayscale)
			return nil
		} else {
			lastErr = err
		}
	}
	return fmt.Errorf("MXCFB_SEND_UPDATE failed on all known ABIs: %w", lastErr)
}

func ioctlPtr(fd uintptr, req uintptr, arg unsafe.Pointer) error {
	for i := 0; i < 5; i++ {
		_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, req, uintptr(arg))
		if errno == 0 {
			return nil
		}
		if errno != syscall.EINTR {
			return errno
		}
	}
	return syscall.EINTR
}
