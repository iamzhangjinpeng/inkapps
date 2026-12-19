package main

import (
	"encoding/binary"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// QueryTree 返回 root 下的所有顶层窗口 ID（仅在独立短连接上调用，避免与事件循环并发读）
func (c *X11Client) QueryTree(win uint32) ([]uint32, error) {
	req := make([]byte, 8)
	req[0] = 15 // QueryTree
	binary.LittleEndian.PutUint16(req[2:4], 2)
	binary.LittleEndian.PutUint32(req[4:8], win)
	if err := c.writeReq(req); err != nil {
		return nil, err
	}
	hdr := make([]byte, 32)
	for {
		if _, err := io.ReadFull(c.conn, hdr); err != nil {
			return nil, err
		}
		if hdr[0] == 1 {
			break
		}
		if hdr[0] == 0 {
			return nil, io.ErrUnexpectedEOF
		}
	}
	extraWords := int(binary.LittleEndian.Uint32(hdr[4:8]))
	nChildren := int(binary.LittleEndian.Uint16(hdr[16:18]))
	extra := make([]byte, extraWords*4)
	if len(extra) > 0 {
		if _, err := io.ReadFull(c.conn, extra); err != nil {
			return nil, err
		}
	}
	out := make([]uint32, 0, nChildren)
	for i := 0; i < nChildren && (i+1)*4 <= len(extra); i++ {
		out = append(out, binary.LittleEndian.Uint32(extra[i*4:(i+1)*4]))
	}
	return out, nil
}

// GetWMName 读取指定窗口的 WM_NAME（atom 39）
func (c *X11Client) GetWMName(win uint32) (string, error) {
	req := make([]byte, 24)
	req[0] = 20 // GetProperty
	req[1] = 0  // delete=false
	binary.LittleEndian.PutUint16(req[2:4], 6)
	binary.LittleEndian.PutUint32(req[4:8], win)
	binary.LittleEndian.PutUint32(req[8:12], 39) // WM_NAME
	binary.LittleEndian.PutUint32(req[12:16], 0) // AnyPropertyType
	binary.LittleEndian.PutUint32(req[16:20], 0) // long-offset
	binary.LittleEndian.PutUint32(req[20:24], 64)
	if err := c.writeReq(req); err != nil {
		return "", err
	}
	hdr := make([]byte, 32)
	for {
		if _, err := io.ReadFull(c.conn, hdr); err != nil {
			return "", err
		}
		if hdr[0] == 1 {
			break
		}
		if hdr[0] == 0 {
			return "", nil
		}
	}
	extraWords := int(binary.LittleEndian.Uint32(hdr[4:8]))
	valLen := int(binary.LittleEndian.Uint32(hdr[16:20]))
	extra := make([]byte, extraWords*4)
	if len(extra) > 0 {
		if _, err := io.ReadFull(c.conn, extra); err != nil {
			return "", err
		}
	}
	if valLen > len(extra) {
		valLen = len(extra)
	}
	return string(extra[:valLen]), nil
}

// InternAtom 查询 X11 Atom ID（onlyIfExists=true，不存在返回 0）
func (c *X11Client) InternAtom(name string) (uint32, error) {
	b := []byte(name)
	pad := pad4(len(b))
	req := make([]byte, 8+len(b)+pad)
	req[0] = 16 // InternAtom
	req[1] = 1  // only-if-exists = true
	binary.LittleEndian.PutUint16(req[2:4], uint16(len(req)/4))
	binary.LittleEndian.PutUint16(req[4:6], uint16(len(b)))
	copy(req[8:], b)
	if err := c.writeReq(req); err != nil {
		return 0, err
	}
	hdr := make([]byte, 32)
	for {
		if _, err := io.ReadFull(c.conn, hdr); err != nil {
			return 0, err
		}
		if hdr[0] == 1 {
			return binary.LittleEndian.Uint32(hdr[8:12]), nil
		}
		if hdr[0] == 0 {
			return 0, nil
		}
	}
}

// GetWMClass 读取指定窗口的 WM_CLASS（atom 67）
func (c *X11Client) GetWMClass(win uint32) (string, error) {
	req := make([]byte, 24)
	req[0] = 20 // GetProperty
	binary.LittleEndian.PutUint16(req[2:4], 6)
	binary.LittleEndian.PutUint32(req[4:8], win)
	binary.LittleEndian.PutUint32(req[8:12], 67) // WM_CLASS
	binary.LittleEndian.PutUint32(req[12:16], 0) // AnyPropertyType
	binary.LittleEndian.PutUint32(req[16:20], 0)
	binary.LittleEndian.PutUint32(req[20:24], 64)
	if err := c.writeReq(req); err != nil {
		return "", err
	}
	hdr := make([]byte, 32)
	for {
		if _, err := io.ReadFull(c.conn, hdr); err != nil {
			return "", err
		}
		if hdr[0] == 1 {
			break
		}
		if hdr[0] == 0 {
			return "", nil
		}
	}
	extraWords := int(binary.LittleEndian.Uint32(hdr[4:8]))
	valLen := int(binary.LittleEndian.Uint32(hdr[16:20]))
	extra := make([]byte, extraWords*4)
	if len(extra) > 0 {
		if _, err := io.ReadFull(c.conn, extra); err != nil {
			return "", err
		}
	}
	if valLen > len(extra) {
		valLen = len(extra)
	}
	return strings.ReplaceAll(string(extra[:valLen]), "\x00", " "), nil
}

// GetWMPid 读取指定窗口的 _NET_WM_PID
func (c *X11Client) GetWMPid(win uint32, pidAtom uint32) (int, error) {
	if pidAtom == 0 {
		return 0, nil
	}
	req := make([]byte, 24)
	req[0] = 20 // GetProperty
	binary.LittleEndian.PutUint16(req[2:4], 6)
	binary.LittleEndian.PutUint32(req[4:8], win)
	binary.LittleEndian.PutUint32(req[8:12], pidAtom)
	binary.LittleEndian.PutUint32(req[12:16], 6) // CARDINAL
	binary.LittleEndian.PutUint32(req[16:20], 0)
	binary.LittleEndian.PutUint32(req[20:24], 1)
	if err := c.writeReq(req); err != nil {
		return 0, err
	}
	hdr := make([]byte, 32)
	for {
		if _, err := io.ReadFull(c.conn, hdr); err != nil {
			return 0, err
		}
		if hdr[0] == 1 {
			break
		}
		if hdr[0] == 0 {
			return 0, nil
		}
	}
	extraWords := int(binary.LittleEndian.Uint32(hdr[4:8]))
	valLen := int(binary.LittleEndian.Uint32(hdr[16:20]))
	extra := make([]byte, extraWords*4)
	if len(extra) > 0 {
		if _, err := io.ReadFull(c.conn, extra); err != nil {
			return 0, err
		}
	}
	if valLen >= 1 && len(extra) >= 4 {
		return int(binary.LittleEndian.Uint32(extra[:4])), nil
	}
	return 0, nil
}

// SetWMName 修改指定窗口的 WM_NAME（atom 39, type STRING=31）
func (c *X11Client) SetWMName(win uint32, name string) error {
	b := []byte(name)
	pad := pad4(len(b))
	req := make([]byte, 24+len(b)+pad)
	req[0] = 18 // ChangeProperty
	req[1] = 0  // Replace
	binary.LittleEndian.PutUint16(req[2:4], uint16(len(req)/4))
	binary.LittleEndian.PutUint32(req[4:8], win)
	binary.LittleEndian.PutUint32(req[8:12], 39) // WM_NAME
	binary.LittleEndian.PutUint32(req[12:16], 31) // STRING
	req[16] = 8
	binary.LittleEndian.PutUint32(req[20:24], uint32(len(b)))
	copy(req[24:], b)
	return c.writeReq(req)
}

func isKindleTopBarWindow(name string) bool {
	return strings.Contains(name, "N:titleBar") ||
		strings.Contains(name, "N:topBar") ||
		strings.Contains(name, "N:searchBar")
}

// isBrowserWindow 判断 X11 顶层窗口是否为 Chromium/kindle_browser 窗口：
// 严格排除 Kindle 系统窗口，优先按 _NET_WM_PID 或 WM_CLASS 匹配，再兜底 WM_NAME，
// 确保任意自定义网页加载 <title> 后仍能准确识别。
func isBrowserWindow(name, wmClass string, winPID, targetPID int) bool {
	lowName := strings.ToLower(name)
	for _, skip := range []string{
		"titlebar", "topbar", "searchbar", "statusbar",
		"blankbackground", "blankwindow", "kppmainapp",
		"screensaver", "pillow", "keyboard", "mesquite",
	} {
		if strings.Contains(lowName, skip) {
			return false
		}
	}
	if targetPID > 0 && winPID == targetPID {
		return true
	}
	lowClass := strings.ToLower(wmClass)
	for _, match := range []string{
		"kindle_browser", "chromium", "chrome", "browser", "content_shell", "content shell",
	} {
		if strings.Contains(lowClass, match) || strings.Contains(lowName, match) {
			return true
		}
	}
	return false
}

func recordHiddenWin(runDir string, wid uint32) {
	if runDir == "" {
		return
	}
	p := filepath.Join(runDir, "hidden_wins")
	token := fmt.Sprintf("0x%x", wid)
	existing, _ := os.ReadFile(p)
	for _, line := range strings.Split(string(existing), "\n") {
		if strings.TrimSpace(line) == token {
			return
		}
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.WriteString(token + "\n")
}

// fixKindleBrowserWindow 通过独立短连接扫描 X11 顶层窗口：
// 1. 隐藏 Kindle 顶栏（N:titleBar 等）并把窗口 ID 记录到 runDir/hidden_wins，退出时由 restoreKindleTopBars 成对 MapWindow 恢复
// 2. 通过 cachedWID / _NET_WM_PID / WM_CLASS / WM_NAME 识别浏览器窗口，去掉 PC:TS/T/S 顶栏占位并铺满全屏
func fixKindleBrowserWindow(selfWID uint32, runDir string, targetPID int, cachedWID uint32, logAll, raiseBrowser bool) (bool, uint32) {
	c, err := dialX11()
	if err != nil {
		return false, 0
	}
	defer c.Close()

	children, err := c.QueryTree(c.rootID)
	if err != nil {
		return false, 0
	}
	pidAtom, _ := c.InternAtom("_NET_WM_PID")
	hidTopBar := false
	var matchedWID uint32
	changed := false
	for _, w := range children {
		if w == selfWID {
			continue
		}
		name, _ := c.GetWMName(w)
		if isKindleTopBarWindow(name) {
			recordHiddenWin(runDir, w)
			if err := c.UnmapWindow(w); err == nil {
				hidTopBar = true
				changed = true
			}
			continue
		}
		matched := cachedWID != 0 && w == cachedWID
		if !matched {
			wmClass, _ := c.GetWMClass(w)
			winPID, _ := c.GetWMPid(w, pidAtom)
			if logAll && (name != "" || wmClass != "") {
				log.Printf("x11 win 0x%x: name=%q class=%q pid=%d", w, name, wmClass, winPID)
			}
			matched = isBrowserWindow(name, wmClass, winPID, targetPID)
		}
		if matched {
			matchedWID = w
			if name != "" {
				newName := name
				newName = strings.ReplaceAll(newName, "PC:TS", "PC:N")
				newName = strings.ReplaceAll(newName, "PC:T", "PC:N")
				newName = strings.ReplaceAll(newName, "PC:S", "PC:N")
				if newName != name {
					_ = c.SetWMName(w, newName)
					log.Printf("x11 win 0x%x WM_NAME -> %q", w, newName)
				}
			}
			if raiseBrowser {
				_ = c.ConfigureAndRaise(w, 0, 0, c.screenW, c.screenH)
			} else {
				_ = c.ConfigureGeometry(w, 0, 0, c.screenW, c.screenH)
			}
			changed = true
		}
	}
	if changed {
		_ = c.Sync()
	}
	return hidTopBar, matchedWID
}

// restoreKindleTopBars 成对恢复进入时 Unmap 的 Kindle 状态栏窗口，避免退出回书架后顶栏失踪或底部留白
func restoreKindleTopBars(runDir string) {
	p := filepath.Join(runDir, "hidden_wins")
	b, err := os.ReadFile(p)
	if err != nil {
		return
	}
	_ = os.Remove(p)

	c, err := dialX11()
	if err != nil {
		log.Printf("restore-wins: dial X11 failed: %v", err)
		return
	}
	defer c.Close()

	remapped := false
	for _, line := range strings.Split(string(b), "\n") {
		s := strings.TrimSpace(line)
		if s == "" {
			continue
		}
		v, err := strconv.ParseUint(strings.TrimPrefix(s, "0x"), 16, 32)
		if err != nil || v == 0 {
			continue
		}
		if err := c.MapWindow(uint32(v)); err != nil {
			log.Printf("restore-wins: MapWindow 0x%x failed: %v", v, err)
		} else {
			log.Printf("restore-wins: remapped 0x%x", v)
			remapped = true
		}
	}
	if remapped {
		_ = c.Sync()
	}
}
