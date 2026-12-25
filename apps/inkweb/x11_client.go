package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"io"
	"log"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"time"
)

const maxX11ReplyWords = 65536 // 256 KiB cap prevents 32-bit ARM int overflow / OOM

// 零外部依赖的精简纯 Go X11 协议客户端（专为 Kindle Xorg 8/16/24/32-bit 深度适配）
type X11Client struct {
	conn        net.Conn
	writeMu     sync.Mutex
	seq         uint16
	rootID      uint32
	rootDepth   byte
	rootBPP     byte
	scanlinePad int
	rootVisual  uint32
	screenW     uint16
	screenH     uint16
	ridBase     uint32
	ridMask     uint32
	ridNext     atomic.Uint32
	maxReqBytes int
}

type X11Event struct {
	Type   byte
	Window uint32
	X      int16
	Y      int16
}

const (
	x11EventButtonPress = 4
	x11EventExpose      = 12

	x11MaskExposure    = 0x00008000
	x11MaskButtonPress = 0x00000004
)

func dialX11() (*X11Client, error) {
	conn, err := net.DialTimeout("unix", "/tmp/.X11-unix/X0", 2*time.Second)
	if err != nil {
		return nil, fmt.Errorf("dial X11 unix socket: %w", err)
	}
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	c := &X11Client{conn: conn}
	if err := c.handshake(); err != nil {
		_ = conn.Close()
		return nil, err
	}
	_ = conn.SetDeadline(time.Time{})
	return c, nil
}

func (c *X11Client) Close() error {
	if c.conn != nil {
		return c.conn.Close()
	}
	return nil
}

func (c *X11Client) writeReq(req []byte) error {
	_, err := c.writeReqSeq(req)
	return err
}

func (c *X11Client) writeReqSeq(req []byte) (uint16, error) {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if _, err := c.conn.Write(req); err != nil {
		return 0, err
	}
	c.seq++
	return c.seq, nil
}

// readReply reads X11 replies until the reply (or error) matching wantSeq arrives,
// draining any extra bytes for skipped replies/GenericEvents and bounding allocations.
func (c *X11Client) readReply(wantSeq uint16) ([32]byte, []byte, error) {
	var hdr [32]byte
	for {
		if _, err := io.ReadFull(c.conn, hdr[:]); err != nil {
			return hdr, nil, err
		}
		pktType := hdr[0]
		seq := binary.LittleEndian.Uint16(hdr[2:4])
		switch pktType {
		case 0: // X11 Error
			if seq == wantSeq {
				return hdr, nil, fmt.Errorf("X11 error code=%d major=%d seq=%d", hdr[1], hdr[10], seq)
			}
			// Stale error from an earlier async request; ignore and keep reading for wantSeq.
			continue
		case 1: // X11 Reply
			extraWords := binary.LittleEndian.Uint32(hdr[4:8])
			if extraWords > maxX11ReplyWords {
				return hdr, nil, fmt.Errorf("X11 reply extra length too large: %d words", extraWords)
			}
			var extra []byte
			if extraWords > 0 {
				extra = make([]byte, int(extraWords)*4)
				if _, err := io.ReadFull(c.conn, extra); err != nil {
					return hdr, nil, err
				}
			}
			if seq == wantSeq {
				return hdr, extra, nil
			}
		default: // X11 Event (32 bytes; GenericEvent opcode 35 may carry extra words)
			if (pktType & 0x7f) == 35 {
				extraWords := binary.LittleEndian.Uint32(hdr[4:8])
				if extraWords > maxX11ReplyWords {
					return hdr, nil, fmt.Errorf("X11 generic event too large: %d words", extraWords)
				}
				if extraWords > 0 {
					if _, err := io.CopyN(io.Discard, c.conn, int64(extraWords)*4); err != nil {
						return hdr, nil, err
					}
				}
			}
		}
	}
}

func pad4(n int) int {
	return (4 - (n % 4)) % 4
}

func readXAuthCookie() (string, []byte) {
	paths := []string{os.Getenv("XAUTHORITY"), "/var/tmp/.Xauthority", "/root/.Xauthority"}
	var fallbackName string
	var fallbackCookie []byte
	for _, p := range paths {
		if p == "" {
			continue
		}
		data, err := os.ReadFile(p)
		if err != nil || len(data) < 12 {
			continue
		}
		off := 0
		for off+2 <= len(data) {
			off += 2 // family
			if off+2 > len(data) {
				break
			}
			addrLen := int(binary.BigEndian.Uint16(data[off : off+2]))
			off += 2 + addrLen
			if off+2 > len(data) {
				break
			}
			numLen := int(binary.BigEndian.Uint16(data[off : off+2]))
			off += 2
			if off+numLen > len(data) {
				break
			}
			dispNum := string(data[off : off+numLen])
			off += numLen
			if off+2 > len(data) {
				break
			}
			nameLen := int(binary.BigEndian.Uint16(data[off : off+2]))
			off += 2
			if off+nameLen > len(data) {
				break
			}
			name := string(data[off : off+nameLen])
			off += nameLen
			if off+2 > len(data) {
				break
			}
			cookieLen := int(binary.BigEndian.Uint16(data[off : off+2]))
			off += 2
			if off+cookieLen > len(data) {
				break
			}
			cookie := data[off : off+cookieLen]
			off += cookieLen
			if name == "MIT-MAGIC-COOKIE-1" && len(cookie) > 0 {
				if dispNum == "0" || dispNum == "" {
					return name, cookie
				}
				if fallbackCookie == nil {
					fallbackName, fallbackCookie = name, cookie
				}
			}
		}
	}
	return fallbackName, fallbackCookie
}

func (c *X11Client) handshake() error {
	authName, authData := readXAuthCookie()
	reqLen := 12 + len(authName) + pad4(len(authName)) + len(authData) + pad4(len(authData))
	req := make([]byte, reqLen)
	req[0] = 'l' // Little-Endian
	binary.LittleEndian.PutUint16(req[2:4], 11)
	binary.LittleEndian.PutUint16(req[4:6], 0)
	binary.LittleEndian.PutUint16(req[6:8], uint16(len(authName)))
	binary.LittleEndian.PutUint16(req[8:10], uint16(len(authData)))
	off := 12
	copy(req[off:], authName)
	off += len(authName) + pad4(len(authName))
	copy(req[off:], authData)

	if _, err := c.conn.Write(req); err != nil {
		return err
	}

	hdr := make([]byte, 8)
	if _, err := io.ReadFull(c.conn, hdr); err != nil {
		return err
	}
	if hdr[0] != 1 {
		reasonLen := int(hdr[1])
		extra := make([]byte, int(binary.LittleEndian.Uint16(hdr[6:8]))*4)
		_, _ = io.ReadFull(c.conn, extra)
		if reasonLen > len(extra) {
			reasonLen = len(extra)
		}
		return fmt.Errorf("X11 auth failed (status=%d): %s", hdr[0], string(extra[:reasonLen]))
	}

	bodyLen := int(binary.LittleEndian.Uint16(hdr[6:8])) * 4
	body := make([]byte, bodyLen)
	if _, err := io.ReadFull(c.conn, body); err != nil {
		return err
	}
	if len(body) < 32 {
		return errors.New("X11 setup response too short")
	}

	c.ridBase = binary.LittleEndian.Uint32(body[4:8])
	c.ridMask = binary.LittleEndian.Uint32(body[8:12])
	vendorLen := int(binary.LittleEndian.Uint16(body[16:18]))
	numFormats := int(body[21])
	maxReqWords := int(binary.LittleEndian.Uint16(body[18:20]))
	if maxReqWords == 0 {
		maxReqWords = 16384
	}
	c.maxReqBytes = maxReqWords * 4

	pos := 32 + vendorLen + pad4(vendorLen)
	depthToBPP := make(map[byte]byte)
	depthToPad := make(map[byte]byte)
	for i := 0; i < numFormats && pos+8 <= len(body); i++ {
		depthToBPP[body[pos]] = body[pos+1]
		depthToPad[body[pos]] = body[pos+2]
		pos += 8
	}
	if pos+40 > len(body) {
		return errors.New("X11 setup missing screen info")
	}
	c.rootID = binary.LittleEndian.Uint32(body[pos : pos+4])
	c.screenW = binary.LittleEndian.Uint16(body[pos+20 : pos+22])
	c.screenH = binary.LittleEndian.Uint16(body[pos+22 : pos+24])
	c.rootVisual = binary.LittleEndian.Uint32(body[pos+32 : pos+36])
	c.rootDepth = body[pos+38]
	if bpp, ok := depthToBPP[c.rootDepth]; ok && bpp > 0 {
		c.rootBPP = bpp
	} else {
		c.rootBPP = c.rootDepth
	}
	if sp, ok := depthToPad[c.rootDepth]; ok && sp >= 8 {
		c.scanlinePad = int(sp / 8)
	} else {
		c.scanlinePad = 4
	}
	return nil
}

func (c *X11Client) newID() uint32 {
	n := c.ridNext.Add(1)
	return c.ridBase | (n & c.ridMask)
}

func (c *X11Client) CreateOverlayWindow(x, y int16, w, h uint16) (uint32, error) {
	wid := c.newID()
	// ValueMask: BackPixel(0x2) | OverrideRedirect(0x200) | EventMask(0x800)
	const valMask = 0x00000002 | 0x00000200 | 0x00000800
	req := make([]byte, 32+12)
	req[0] = 1 // CreateWindow
	req[1] = c.rootDepth
	binary.LittleEndian.PutUint16(req[2:4], uint16(len(req)/4))
	binary.LittleEndian.PutUint32(req[4:8], wid)
	binary.LittleEndian.PutUint32(req[8:12], c.rootID)
	binary.LittleEndian.PutUint16(req[12:14], uint16(x))
	binary.LittleEndian.PutUint16(req[14:16], uint16(y))
	binary.LittleEndian.PutUint16(req[16:18], w)
	binary.LittleEndian.PutUint16(req[18:20], h)
	binary.LittleEndian.PutUint16(req[20:22], 0) // border width
	binary.LittleEndian.PutUint16(req[22:24], 1) // InputOutput
	binary.LittleEndian.PutUint32(req[24:28], c.rootVisual)
	binary.LittleEndian.PutUint32(req[28:32], valMask)
	binary.LittleEndian.PutUint32(req[32:36], 0x00ffffff)
	binary.LittleEndian.PutUint32(req[36:40], 1) // override_redirect = true
	binary.LittleEndian.PutUint32(req[40:44], x11MaskExposure|x11MaskButtonPress)

	err := c.writeReq(req)
	return wid, err
}

func (c *X11Client) CreateGC(drawable uint32) (uint32, error) {
	gc := c.newID()
	req := make([]byte, 16)
	req[0] = 55 // CreateGC
	binary.LittleEndian.PutUint16(req[2:4], 4)
	binary.LittleEndian.PutUint32(req[4:8], gc)
	binary.LittleEndian.PutUint32(req[8:12], drawable)
	binary.LittleEndian.PutUint32(req[12:16], 0)
	err := c.writeReq(req)
	return gc, err
}

func (c *X11Client) MapWindow(wid uint32) error {
	req := make([]byte, 8)
	req[0] = 8
	binary.LittleEndian.PutUint16(req[2:4], 2)
	binary.LittleEndian.PutUint32(req[4:8], wid)
	return c.writeReq(req)
}

func (c *X11Client) UnmapWindow(wid uint32) error {
	req := make([]byte, 8)
	req[0] = 10
	binary.LittleEndian.PutUint16(req[2:4], 2)
	binary.LittleEndian.PutUint32(req[4:8], wid)
	return c.writeReq(req)
}

func (c *X11Client) ConfigureGeometry(wid uint32, x, y int16, w, h uint16) error {
	// X(0x1) | Y(0x2) | Width(0x4) | Height(0x8)（仅调整位置尺寸，不改变窗口层级）
	req := make([]byte, 12+16)
	req[0] = 12 // ConfigureWindow
	binary.LittleEndian.PutUint16(req[2:4], uint16(len(req)/4))
	binary.LittleEndian.PutUint32(req[4:8], wid)
	binary.LittleEndian.PutUint16(req[8:10], 0x000f)
	binary.LittleEndian.PutUint32(req[12:16], uint32(uint16(x)))
	binary.LittleEndian.PutUint32(req[16:20], uint32(uint16(y)))
	binary.LittleEndian.PutUint32(req[20:24], uint32(w))
	binary.LittleEndian.PutUint32(req[24:28], uint32(h))
	return c.writeReq(req)
}

func (c *X11Client) ConfigureAndRaise(wid uint32, x, y int16, w, h uint16) error {
	// X(0x1) | Y(0x2) | Width(0x4) | Height(0x8) | StackMode(0x40)
	req := make([]byte, 12+20)
	req[0] = 12 // ConfigureWindow
	binary.LittleEndian.PutUint16(req[2:4], uint16(len(req)/4))
	binary.LittleEndian.PutUint32(req[4:8], wid)
	binary.LittleEndian.PutUint16(req[8:10], 0x004f)
	binary.LittleEndian.PutUint32(req[12:16], uint32(uint16(x)))
	binary.LittleEndian.PutUint32(req[16:20], uint32(uint16(y)))
	binary.LittleEndian.PutUint32(req[20:24], uint32(w))
	binary.LittleEndian.PutUint32(req[24:28], uint32(h))
	binary.LittleEndian.PutUint32(req[28:32], 0) // Above
	return c.writeReq(req)
}

func (c *X11Client) RaiseWindow(wid uint32) error {
	req := make([]byte, 16)
	req[0] = 12 // ConfigureWindow
	binary.LittleEndian.PutUint16(req[2:4], 4)
	binary.LittleEndian.PutUint32(req[4:8], wid)
	binary.LittleEndian.PutUint16(req[8:10], 0x0040) // StackMode
	binary.LittleEndian.PutUint32(req[12:16], 0)     // Above
	return c.writeReq(req)
}

// Sync 发送 GetInputFocus（opcode 43）并等待对应序列号回复，确保之前写入的请求已被 Xorg 处理完。
// 仅限无事件循环的独立短连接调用。
func (c *X11Client) Sync() error {
	req := []byte{43, 0, 1, 0} // GetInputFocus, length=1
	seq, err := c.writeReqSeq(req)
	if err != nil {
		return err
	}
	_, _, err = c.readReply(seq)
	return err
}

// PutGrayImage 将灰度图按 Xorg 根窗口位深编码并自动分条带发送（支持 8/16/24/32 bpp）
func (c *X11Client) PutGrayImage(wid, gc uint32, img *image.Gray) error {
	b := img.Bounds()
	w := b.Dx()
	h := b.Dy()
	if w <= 0 || h <= 0 {
		return nil
	}
	bytesPerPixel := int(c.rootBPP / 8)
	if bytesPerPixel <= 0 {
		bytesPerPixel = 1
	}
	padUnit := c.scanlinePad
	if padUnit < 1 {
		padUnit = 4
	}
	rawRowBytes := w * bytesPerPixel
	rowBytes := ((rawRowBytes + padUnit - 1) / padUnit) * padUnit
	maxPayload := c.maxReqBytes - 64
	const maxProtoPayload = 65535*4 - 64
	if maxPayload > maxProtoPayload {
		maxPayload = maxProtoPayload
	}
	if maxPayload < rowBytes {
		maxPayload = rowBytes
	}
	rowsPerChunk := maxPayload / rowBytes
	if rowsPerChunk < 1 {
		rowsPerChunk = 1
	}

	for y0 := 0; y0 < h; y0 += rowsPerChunk {
		ch := rowsPerChunk
		if y0+ch > h {
			ch = h - y0
		}
		pixLen := ch * rowBytes
		pad := pad4(pixLen)
		req := make([]byte, 24+pixLen+pad)
		req[0] = 72 // PutImage
		req[1] = 2  // ZPixmap
		binary.LittleEndian.PutUint16(req[2:4], uint16(len(req)/4))
		binary.LittleEndian.PutUint32(req[4:8], wid)
		binary.LittleEndian.PutUint32(req[8:12], gc)
		binary.LittleEndian.PutUint16(req[12:14], uint16(w))
		binary.LittleEndian.PutUint16(req[14:16], uint16(ch))
		binary.LittleEndian.PutUint16(req[16:18], 0)
		binary.LittleEndian.PutUint16(req[18:20], uint16(y0))
		req[20] = 0 // left-pad
		req[21] = c.rootDepth

		dst := req[24:]
		for ry := 0; ry < ch; ry++ {
			rowBase := ry * rowBytes
			off := rowBase
			srcRow := img.Pix[(y0+ry)*img.Stride : (y0+ry)*img.Stride+w]
			switch bytesPerPixel {
			case 1:
				copy(dst[off:off+w], srcRow)
			case 2:
				for _, g := range srcRow {
					v := uint16(g>>3)<<11 | uint16(g>>2)<<5 | uint16(g>>3)
					binary.LittleEndian.PutUint16(dst[off:off+2], v)
					off += 2
				}
			case 3:
				for _, g := range srcRow {
					dst[off] = g
					dst[off+1] = g
					dst[off+2] = g
					off += 3
				}
			default: // 4 bytes BGRA
				for _, g := range srcRow {
					dst[off] = g
					dst[off+1] = g
					dst[off+2] = g
					dst[off+3] = 0xff
					off += 4
				}
			}
		}
		if err := c.writeReq(req); err != nil {
			return err
		}
	}
	return nil
}

func (c *X11Client) ReadEvent() (X11Event, error) {
	buf := make([]byte, 32)
	for {
		if _, err := io.ReadFull(c.conn, buf); err != nil {
			return X11Event{}, err
		}
		if buf[0] == 0 {
			log.Printf("X11 error: code=%d major=%d minor=%d seq=%d", buf[1], buf[10], binary.LittleEndian.Uint16(buf[8:10]), binary.LittleEndian.Uint16(buf[2:4]))
			continue
		}
		evType := buf[0] & 0x7f
		switch evType {
		case x11EventButtonPress:
			return X11Event{
				Type:   evType,
				Window: binary.LittleEndian.Uint32(buf[12:16]),
				X:      int16(binary.LittleEndian.Uint16(buf[24:26])),
				Y:      int16(binary.LittleEndian.Uint16(buf[26:28])),
			}, nil
		case x11EventExpose:
			return X11Event{
				Type:   evType,
				Window: binary.LittleEndian.Uint32(buf[4:8]),
			}, nil
		}
	}
}
