//go:build linux

package screensaver

import (
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"sync"
	"time"
)

// x11Shield maintains a minimal pure-Go override-redirect fullscreen X11 window
// with BackgroundPixmap=None over /tmp/.X11-unix/X0. It prevents the underlying
// Kindle UI from repainting over /dev/fb0 while asleep, without painting anything itself.
type x11Shield struct {
	mu   sync.Mutex
	conn net.Conn
	wid  uint32
}

func openX11Shield() (*x11Shield, error) {
	conn, err := net.DialTimeout("unix", "/tmp/.X11-unix/X0", 2*time.Second)
	if err != nil {
		return nil, fmt.Errorf("x11 dial: %w", err)
	}
	_ = conn.SetDeadline(time.Now().Add(2 * time.Second))

	// X11 setup request: little-endian ('l'), protocol 11.0, no auth
	setupReq := [12]byte{'l', 0, 11, 0, 0, 0, 0, 0, 0, 0, 0, 0}
	if _, err := conn.Write(setupReq[:]); err != nil {
		conn.Close()
		return nil, fmt.Errorf("x11 write setup: %w", err)
	}

	var hdr [8]byte
	if _, err := io.ReadFull(conn, hdr[:]); err != nil {
		conn.Close()
		return nil, fmt.Errorf("x11 read setup hdr: %w", err)
	}
	if hdr[0] != 1 {
		conn.Close()
		return nil, fmt.Errorf("x11 setup rejected (status=%d)", hdr[0])
	}

	bodyLen := int(binary.LittleEndian.Uint16(hdr[6:8])) * 4
	if bodyLen < 32 || bodyLen > 1<<20 {
		conn.Close()
		return nil, fmt.Errorf("x11 unexpected setup length %d", bodyLen)
	}
	body := make([]byte, bodyLen)
	if _, err := io.ReadFull(conn, body); err != nil {
		conn.Close()
		return nil, fmt.Errorf("x11 read setup body: %w", err)
	}

	resIDBase := binary.LittleEndian.Uint32(body[4:8])
	resIDMask := binary.LittleEndian.Uint32(body[8:12])
	vendorLen := int(binary.LittleEndian.Uint16(body[16:18]))
	numScreens := int(body[20])
	numFormats := int(body[21])
	if numScreens < 1 {
		conn.Close()
		return nil, fmt.Errorf("x11 no screens available")
	}

	pad4 := (vendorLen + 3) &^ 3
	screenOff := 32 + pad4 + numFormats*8
	if screenOff+40 > len(body) {
		conn.Close()
		return nil, fmt.Errorf("x11 setup body truncated before screen info")
	}

	rootWin := binary.LittleEndian.Uint32(body[screenOff : screenOff+4])
	width := binary.LittleEndian.Uint16(body[screenOff+20 : screenOff+22])
	height := binary.LittleEndian.Uint16(body[screenOff+22 : screenOff+24])
	step := resIDMask & -resIDMask
	if step == 0 {
		step = 1
	}
	wid := resIDBase | step

	// CreateWindow (opcode 1, len=10 dwords = 40 bytes)
	// valueMask: CWBackPixmap (0x1) | CWOverrideRedirect (0x200) = 0x201
	var createReq [40]byte
	createReq[0] = 1 // CreateWindow
	createReq[1] = 0 // CopyFromParent depth
	binary.LittleEndian.PutUint16(createReq[2:4], 10)
	binary.LittleEndian.PutUint32(createReq[4:8], wid)
	binary.LittleEndian.PutUint32(createReq[8:12], rootWin)
	binary.LittleEndian.PutUint16(createReq[12:14], 0) // x
	binary.LittleEndian.PutUint16(createReq[14:16], 0) // y
	binary.LittleEndian.PutUint16(createReq[16:18], width)
	binary.LittleEndian.PutUint16(createReq[18:20], height)
	binary.LittleEndian.PutUint16(createReq[20:22], 0)      // border_width
	binary.LittleEndian.PutUint16(createReq[22:24], 1)      // InputOutput
	binary.LittleEndian.PutUint32(createReq[24:28], 0)      // CopyFromParent visual
	binary.LittleEndian.PutUint32(createReq[28:32], 0x0201) // CWBackPixmap | CWOverrideRedirect
	binary.LittleEndian.PutUint32(createReq[32:36], 0)      // BackgroundPixmap = None
	binary.LittleEndian.PutUint32(createReq[36:40], 1)      // OverrideRedirect = True

	// MapWindow (opcode 8, len=2 dwords = 8 bytes)
	var mapReq [8]byte
	mapReq[0] = 8
	binary.LittleEndian.PutUint16(mapReq[2:4], 2)
	binary.LittleEndian.PutUint32(mapReq[4:8], wid)

	// GetInputFocus (opcode 43, len=1 dword = 4 bytes) as round-trip sync
	syncReq := [4]byte{43, 0, 1, 0}

	var batch [52]byte
	copy(batch[0:40], createReq[:])
	copy(batch[40:48], mapReq[:])
	copy(batch[48:52], syncReq[:])
	if _, err := conn.Write(batch[:]); err != nil {
		conn.Close()
		return nil, fmt.Errorf("x11 map shield: %w", err)
	}

	// Read 32-byte GetInputFocus reply (fail fast on X11 error packet reply[0]==0)
	var reply [32]byte
	for i := 0; i < 8; i++ {
		if _, err := io.ReadFull(conn, reply[:]); err != nil {
			conn.Close()
			return nil, fmt.Errorf("x11 sync shield: %w", err)
		}
		if reply[0] == 0 {
			conn.Close()
			return nil, fmt.Errorf("x11 error code=%d major=%d", reply[1], reply[10])
		}
		if reply[0] == 1 {
			break
		}
	}

	_ = conn.SetDeadline(time.Time{})
	return &x11Shield{conn: conn, wid: wid}, nil
}

// Close unmaps and destroys the X11 shield window and closes the connection.
func (s *x11Shield) Close() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn == nil {
		return
	}
	_ = s.conn.SetDeadline(time.Now().Add(1 * time.Second))

	var req [16]byte
	// UnmapWindow (opcode 10)
	req[0] = 10
	binary.LittleEndian.PutUint16(req[2:4], 2)
	binary.LittleEndian.PutUint32(req[4:8], s.wid)
	// DestroyWindow (opcode 4)
	req[8] = 4
	binary.LittleEndian.PutUint16(req[10:12], 2)
	binary.LittleEndian.PutUint32(req[12:16], s.wid)

	_, _ = s.conn.Write(req[:])
	_ = s.conn.Close()
	s.conn = nil
}
