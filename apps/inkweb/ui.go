package main

import (
	"fmt"
	"image"
	"image/color"
	"log"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/image/font"

	"github.com/iamzhangjinpeng/inkapps/pkg/ui"
)

const (
	grayWhite       uint8 = 0xFF
	grayBlack       uint8 = 0x00
	grayBackdrop    uint8 = 0xEE
	grayShadow      uint8 = 0xBB
	grayBorderMuted uint8 = 0x99
	grayDivider     uint8 = 0xDD
	grayMuted       uint8 = 0x55
)

func colorGray(v uint8) color.Gray { return color.Gray{Y: v} }

type panelView int

const (
	viewMain panelView = iota
	viewSites
	viewQR
	viewError
)

type hitRegion struct {
	rect  image.Rectangle
	act   func()
	actXY func(x, y int)
}

type OverlayUI struct {
	mu      sync.Mutex
	x11     *X11Client
	fb      *ui.FontBook
	wid     uint32
	gc      uint32
	cfgPath string
	runDir  string

	cfg       AppConfig
	hw        HardwareState
	hwSeq     uint64
	hwLightCh chan int
	hwDarkCh  chan bool
	hwAwakeCh chan bool
	hwStop    chan struct{}
	hwDone    chan struct{}
	closeOnce sync.Once

	expanded  bool
	exiting   bool
	view      panelView
	sitesPage int

	errSite   SitePreset
	errReason string

	cfgSrv    *ConfigServer
	cfgSrvErr string

	onSwitchSite func(site SitePreset)
	onRequestEnd func()

	hits []hitRegion
}

func newOverlayUI(
	x11 *X11Client,
	fb *ui.FontBook,
	cfgPath, runDir string,
	onSwitchSite func(site SitePreset),
	onRequestEnd func(),
) (*OverlayUI, error) {
	u := &OverlayUI{
		x11:          x11,
		fb:           fb,
		cfgPath:      cfgPath,
		runDir:       runDir,
		cfg:          loadConfig(cfgPath),
		hw:           HardwareState{LightMax: 24},
		hwLightCh:    make(chan int, 1),
		hwDarkCh:     make(chan bool, 1),
		hwAwakeCh:    make(chan bool, 1),
		hwStop:       make(chan struct{}),
		hwDone:       make(chan struct{}),
		onSwitchSite: onSwitchSite,
		onRequestEnd: onRequestEnd,
	}

	go func() {
		defer close(u.hwDone)
		for {
			select {
			case <-u.hwStop:
				return
			case val := <-u.hwLightCh:
				u.mu.Lock()
				maxVal := u.hw.LightMax
				u.mu.Unlock()
				setFrontlightLevel(val, maxVal)
			case dark := <-u.hwDarkCh:
				_ = os.WriteFile(filepath.Join(u.runDir, "ui", "hw_dark_touched"), []byte("1\n"), 0o600)
				setDarkModeState(dark)
			case awake := <-u.hwAwakeCh:
				_ = os.WriteFile(filepath.Join(u.runDir, "ui", "hw_awake_touched"), []byte("1\n"), 0o600)
				setKeepAwakeState(awake)
			}
		}
	}()

	x, y, w, h := u.panelGeometry(viewMain)
	wid, err := x11.CreateOverlayWindow(x, y, w, h)
	if err != nil {
		return nil, err
	}
	gc, err := x11.CreateGC(wid)
	if err != nil {
		return nil, err
	}
	u.wid = wid
	u.gc = gc
	return u, nil
}

func scaleDP(dp, sw int) int {
	v := int(math.Round(float64(dp) * float64(sw) / 480.0))
	if v < 1 && dp > 0 {
		return 1
	}
	return v
}

func (u *OverlayUI) panelGeometry(v panelView) (int16, int16, uint16, uint16) {
	sw := int(u.x11.screenW)
	sh := int(u.x11.screenH)
	base := min(sw, sh)
	w := ((sw * 88 / 100) + 3) &^ 3
	pct := 66
	minDP := 410
	switch v {
	case viewSites, viewQR:
		pct = 74
	case viewError:
		pct = 54
		minDP = 330
	}
	h := sh * pct / 100
	if minH := scaleDP(minDP, base); h < minH {
		h = minH
	}
	if maxH := sh - scaleDP(24, base); h > maxH {
		h = maxH
	}
	h = (h + 3) &^ 3
	x := (sw - w) / 2
	y := (sh - h) / 2
	return int16(x), int16(y), uint16(w), uint16(h)
}

func (u *OverlayUI) IsVisible() bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.exiting || u.expanded
}

func (u *OverlayUI) OpenFromGesture() {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.exiting || u.expanded {
		return
	}
	if err := u.openPanelLocked(); err != nil {
		log.Printf("openPanel failed: %v", err)
	}
}

// ShowLoadError 在后台网络探测确认站点无法访问时弹出提示卡片，
// 若用户已主动展开其他面板则不打断当前操作。
func (u *OverlayUI) ShowLoadError(site SitePreset, reason string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.exiting || (u.expanded && u.view != viewError) {
		return
	}
	u.errSite = site
	u.errReason = reason
	u.expanded = true
	u.view = viewError
	x, y, w, h := u.panelGeometry(viewError)
	if err := u.x11.MapWindow(u.wid); err != nil {
		u.expanded = false
		return
	}
	if err := u.x11.ConfigureAndRaise(u.wid, x, y, w, h); err != nil {
		_ = u.x11.UnmapWindow(u.wid)
		u.expanded = false
		return
	}
	if err := u.redrawLocked(); err != nil {
		_ = u.x11.UnmapWindow(u.wid)
		u.expanded = false
	}
}

func (u *OverlayUI) Close() {
	u.closeOnce.Do(func() {
		u.mu.Lock()
		u.exiting = true
		u.stopConfigServerLocked()
		_ = u.x11.UnmapWindow(u.wid)
		u.mu.Unlock()

		close(u.hwStop)
		select {
		case <-u.hwDone:
		case <-time.After(2 * time.Second):
		}
	})
}

func (u *OverlayUI) stopConfigServerLocked() {
	if u.cfgSrv != nil {
		u.cfgSrv.Close()
		u.cfgSrv = nil
	}
	u.cfgSrvErr = ""
}

func (u *OverlayUI) startConfigServerLocked() {
	u.stopConfigServerLocked()
	srv, err := StartConfigServer(
		u.cfgPath,
		func(newCfg AppConfig) {
			// Run asynchronously: the callback is invoked from an HTTP handler, and the UI
			// goroutine may be holding u.mu inside closePanelLocked -> ConfigServer.Close ->
			// Shutdown(), which waits for this very handler. Blocking here would stall the UI
			// until Shutdown's 2s deadline.
			go func() {
				u.mu.Lock()
				defer u.mu.Unlock()
				if u.exiting {
					return
				}
				u.cfg = newCfg
				newAwake := newCfg.ActiveSite().KeepAwake
				if u.hw.KeepAwake != newAwake {
					u.hwSeq++
					u.hw.KeepAwake = newAwake
					select {
					case <-u.hwAwakeCh:
					default:
					}
					u.hwAwakeCh <- newAwake
				}
				if u.expanded && u.view != viewQR {
					_ = u.redrawLocked()
				}
			}()
		},
		func(site SitePreset) {
			// Defer server shutdown & site switch asynchronously so the HTTP response
			// finishes cleanly before Shutdown() runs (prevents self-deadlock).
			go func() {
				time.Sleep(150 * time.Millisecond)
				u.mu.Lock()
				if u.exiting {
					u.mu.Unlock()
					return
				}
				u.cfg = loadConfig(u.cfgPath)
				_ = u.closePanelLocked()
				u.mu.Unlock()
				if u.onSwitchSite != nil {
					u.onSwitchSite(site)
				}
			}()
		},
	)
	if err != nil {
		u.cfgSrvErr = err.Error()
		return
	}
	u.cfgSrv = srv
	u.cfgSrvErr = ""
}

func (u *OverlayUI) refreshHardwareAsync(prev HardwareState, seq uint64) {
	go func() {
		fresh := readHardwareState(prev)
		u.mu.Lock()
		defer u.mu.Unlock()
		if u.exiting || u.hwSeq != seq {
			return
		}
		changed := fresh.Light != u.hw.Light ||
			fresh.LightMax != u.hw.LightMax ||
			fresh.DarkMode != u.hw.DarkMode ||
			fresh.KeepAwake != u.hw.KeepAwake
		u.hw = fresh
		if u.expanded && u.view == viewMain && changed {
			_ = u.redrawLocked()
		}
	}()
}

func (u *OverlayUI) openPanelLocked() error {
	u.expanded = true
	u.view = viewMain
	u.sitesPage = 0
	u.cfg = loadConfig(u.cfgPath)
	prevHW := u.hw
	seq := u.hwSeq
	x, y, w, h := u.panelGeometry(u.view)
	// Any failure must clear expanded again, otherwise OpenFromGesture would keep
	// returning early and the overlay could never be reopened in this session.
	if err := u.x11.MapWindow(u.wid); err != nil {
		u.expanded = false
		return err
	}
	if err := u.x11.ConfigureAndRaise(u.wid, x, y, w, h); err != nil {
		_ = u.x11.UnmapWindow(u.wid)
		u.expanded = false
		return err
	}
	err := u.redrawLocked()
	if err != nil {
		_ = u.x11.UnmapWindow(u.wid)
		u.expanded = false
		return err
	}
	u.refreshHardwareAsync(prevHW, seq)
	return nil
}

func (u *OverlayUI) closePanelLocked() error {
	u.stopConfigServerLocked()
	u.expanded = false
	u.view = viewMain
	u.hits = nil
	return u.x11.UnmapWindow(u.wid)
}

func (u *OverlayUI) switchViewLocked(v panelView) {
	if v == viewQR {
		u.startConfigServerLocked()
	} else {
		u.stopConfigServerLocked()
	}
	u.view = v
	x, y, w, h := u.panelGeometry(v)
	_ = u.x11.ConfigureAndRaise(u.wid, x, y, w, h)
	_ = u.redrawLocked()
}

func (u *OverlayUI) showExitSplashLocked() {
	u.stopConfigServerLocked()
	u.exiting = true
	u.expanded = false
	u.hits = nil
	_ = u.x11.MapWindow(u.wid)
	_ = u.x11.ConfigureAndRaise(u.wid, 0, 0, u.x11.screenW, u.x11.screenH)
	_ = renderSplashToX11(u.x11, u.fb, u.wid, u.gc, "正在安全返回 Kindle 书架…", "正在恢复书架与系统服务，请稍候…")
}

func (u *OverlayUI) redraw() error {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.redrawLocked()
}

func (u *OverlayUI) redrawLocked() error {
	if u.exiting {
		return renderSplashToX11(u.x11, u.fb, u.wid, u.gc, "正在安全返回 Kindle 书架…", "正在恢复书架与系统服务，请稍候…")
	}
	if !u.expanded {
		return nil
	}
	_, _, uw, uh := u.panelGeometry(u.view)
	w, h := int(uw), int(uh)
	var img *image.Gray
	switch u.view {
	case viewSites:
		img, u.hits = renderSitesPanel(u.fb, w, h, u.cfg, u.sitesPage, u.makeSitesCallbacks())
	case viewQR:
		img, u.hits = renderQRPanel(u.fb, w, h, u.cfgSrv.URL(), u.cfgSrvErr, func() {
			u.startConfigServerLocked()
			_ = u.redrawLocked()
		}, func() {
			u.switchViewLocked(viewMain)
		}, func() {
			_ = u.closePanelLocked()
		})
	case viewError:
		siteCopy := u.errSite
		img, u.hits = renderErrorPanel(u.fb, w, h, siteCopy, u.errReason, func() {
			_ = u.closePanelLocked()
			if u.onSwitchSite != nil {
				go u.onSwitchSite(siteCopy)
			}
		}, func() {
			u.sitesPage = 0
			u.switchViewLocked(viewSites)
		}, func() {
			u.switchViewLocked(viewQR)
		}, func() {
			_ = u.closePanelLocked()
		})
	default:
		img, u.hits = renderMainPanel(u.fb, w, h, u.cfg, u.hw, u.makeMainCallbacks())
	}
	return u.x11.PutGrayImage(u.wid, u.gc, img)
}

type mainCallbacks struct {
	onClose      func()
	onOpenSites  func()
	onOpenQR     func()
	onLight      func(val int)
	onToggleLamp func()
	onDark       func(enable bool)
	onKeepAwake  func(enable bool)
	onUIMode     func(mode string)
	onRefresh    func()
	onExit       func()
}

func (u *OverlayUI) makeMainCallbacks() mainCallbacks {
	return mainCallbacks{
		onClose:     func() { _ = u.closePanelLocked() },
		onOpenSites: func() { u.sitesPage = 0; u.switchViewLocked(viewSites) },
		onOpenQR:    func() { u.switchViewLocked(viewQR) },
		onLight: func(val int) {
			u.applyFrontlightLocked(val)
		},
		onToggleLamp: func() {
			if u.hw.Light > 0 {
				u.hw.SavedLight = u.hw.Light
				u.applyFrontlightLocked(0)
			} else {
				restore := u.hw.SavedLight
				if restore <= 0 || restore > u.hw.LightMax {
					restore = u.hw.LightMax / 2
					if restore < 6 {
						restore = 6
					}
				}
				u.applyFrontlightLocked(restore)
			}
		},
		onDark: func(enable bool) {
			u.hwSeq++
			u.hw.DarkMode = enable
			select {
			case <-u.hwDarkCh:
			default:
			}
			u.hwDarkCh <- enable
			_ = u.redrawLocked()
		},
		onKeepAwake: func(enable bool) {
			u.hwSeq++
			u.hw.KeepAwake = enable
			select {
			case <-u.hwAwakeCh:
			default:
			}
			u.hwAwakeCh <- enable
			_ = u.redrawLocked()
		},
		onUIMode: func(mode string) {
			if u.cfg.UIMode == mode {
				return
			}
			u.cfg.UIMode = mode
			if err := saveConfig(u.cfgPath, u.cfg); err != nil {
				log.Printf("saveConfig failed: %v", err)
			}
			_ = u.redrawLocked()
		},
		onRefresh: func() {
			_ = u.closePanelLocked()
			go func() {
				cmd := exec.Command("xrefresh")
				cmd.Env = append(os.Environ(), "DISPLAY=:0")
				_ = cmd.Run()
			}()
		},
		onExit: func() {
			if u.onRequestEnd != nil {
				modeB, _ := os.ReadFile(filepath.Join(u.runDir, "ui", "mode"))
				if strings.TrimSpace(string(modeB)) == "kpp_stop" {
					u.showExitSplashLocked()
				} else {
					_ = u.closePanelLocked()
				}
				go u.onRequestEnd()
			}
		},
	}
}

type sitesCallbacks struct {
	onClose    func()
	onBack     func()
	onOpenQR   func()
	onPrevPage func()
	onNextPage func()
	onSelect   func(site SitePreset)
}

func (u *OverlayUI) makeSitesCallbacks() sitesCallbacks {
	return sitesCallbacks{
		onClose:  func() { _ = u.closePanelLocked() },
		onBack:   func() { u.switchViewLocked(viewMain) },
		onOpenQR: func() { u.switchViewLocked(viewQR) },
		onPrevPage: func() {
			if u.sitesPage > 0 {
				u.sitesPage--
				_ = u.redrawLocked()
			}
		},
		onNextPage: func() {
			totalPages := (len(u.cfg.Sites) + 4) / 5
			if totalPages < 1 {
				totalPages = 1
			}
			if u.sitesPage+1 < totalPages {
				u.sitesPage++
				_ = u.redrawLocked()
			}
		},
		onSelect: func(site SitePreset) {
			u.cfg.ActiveSiteID = site.ID
			_ = saveConfig(u.cfgPath, u.cfg)
			_ = u.closePanelLocked()
			if u.onSwitchSite != nil {
				go u.onSwitchSite(site)
			}
		},
	}
}

func (u *OverlayUI) applyFrontlightLocked(val int) {
	maxVal := u.hw.LightMax
	if maxVal <= 0 {
		maxVal = 24
	}
	if val < 0 {
		val = 0
	}
	if val > maxVal {
		val = maxVal
	}
	u.hwSeq++
	u.hw.Light = val
	if val > 0 {
		u.hw.SavedLight = val
	}
	select {
	case <-u.hwLightCh:
	default:
	}
	u.hwLightCh <- val
	_ = u.redrawLocked()
}

func (u *OverlayUI) handleClick(x, y int) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.exiting {
		return
	}
	pt := image.Pt(x, y)
	for _, h := range u.hits {
		if pt.In(h.rect) {
			if h.actXY != nil {
				h.actXY(x, y)
			} else if h.act != nil {
				h.act()
			}
			return
		}
	}
}

func drawCenteredText(c *ui.Canvas, face font.Face, r image.Rectangle, text string, fg uint8, bold int) {
	tw := ui.MeasureString(face, text)
	th := face.Metrics().Height.Ceil()
	x := r.Min.X + (r.Dx()-tw)/2
	y := r.Min.Y + (r.Dy()-th)/2
	c.DrawText(face, text, x, y, fg, bold)
}

func truncateText(face font.Face, s string, maxW int) string {
	if s == "" || maxW <= 0 || ui.MeasureString(face, s) <= maxW {
		return s
	}
	rs := []rune(s)
	for len(rs) > 1 {
		rs = rs[:len(rs)-1]
		cand := string(rs) + "…"
		if ui.MeasureString(face, cand) <= maxW {
			return cand
		}
	}
	return "…"
}

func panelScaleBase(w, h, hPct int) int {
	refW := w * 100 / 88
	refH := h * 100 / max(1, hPct)
	return min(refW, refH)
}

func renderMainPanel(fb *ui.FontBook, w, h int, cfg AppConfig, hw HardwareState, cb mainCallbacks) (*image.Gray, []hitRegion) {
	ref := panelScaleBase(w, h, 66)
	sc := func(dp int) int { return scaleDP(dp, ref) }
	c := ui.NewCanvas(w, h, grayWhite)
	var hits []hitRegion

	shadowOff := sc(5)
	cardRad := sc(20)
	btnRad := sc(10)
	pad := sc(16)

	c.FillRoundedRect(0, shadowOff, w, h-shadowOff, cardRad, grayShadow)
	c.StrokeRoundedRect(0, 0, w, h-shadowOff, cardRad, 3, grayBlack, grayWhite)

	titleFace := ui.MustFace(fb, ui.FontSans, sc(17))
	subFace := ui.MustFace(fb, ui.FontSans, sc(11))
	secFace := ui.MustFace(fb, ui.FontSans, sc(12))
	btnFace := ui.MustFace(fb, ui.FontSans, sc(13))

	cx := pad
	cw := w - pad*2
	cy := pad

	closeSz := sc(28)
	closeX := w - pad - closeSz
	c.DrawCloseBadge(closeX, cy, closeSz)
	hits = append(hits, hitRegion{
		rect: image.Rect(closeX-12, cy-12, closeX+closeSz+12, cy+closeSz+12),
		act:  cb.onClose,
	})

	active := cfg.ActiveSite()
	c.DrawText(titleFace, "墨水网页 · 控制面板", cx, cy, grayBlack, 2)
	cy += titleFace.Metrics().Height.Ceil() + sc(4)

	sub := truncateText(subFace, fmt.Sprintf("当前：%s (%s)", active.Name, displayHost(active.URL)), cw-closeSz-8)
	c.DrawText(subFace, sub, cx, cy, grayMuted, 0)
	cy += subFace.Metrics().Height.Ceil() + sc(10)

	c.DrawHLine(cx, cy, cw, 2, grayDivider)
	cy += sc(12)

	// 1. 站点切换与扫码配置
	rowH := sc(34)
	gap := sc(8)
	halfW := (cw - gap) / 2

	sitesR := image.Rect(cx, cy, cx+halfW, cy+rowH)
	qrR := image.Rect(cx+halfW+gap, cy, cx+cw, cy+rowH)

	c.StrokeRoundedRect(sitesR.Min.X, sitesR.Min.Y, sitesR.Dx(), sitesR.Dy(), btnRad, 2, grayBlack, grayWhite)
	drawCenteredText(c, btnFace, sitesR, fmt.Sprintf("切换站点 (%d)", len(cfg.Sites)), grayBlack, 1)

	c.StrokeRoundedRect(qrR.Min.X, qrR.Min.Y, qrR.Dx(), qrR.Dy(), btnRad, 2, grayBlack, grayBlack)
	drawCenteredText(c, btnFace, qrR, "扫码配置网址", grayWhite, 1)

	hits = append(hits,
		hitRegion{rect: sitesR, act: cb.onOpenSites},
		hitRegion{rect: qrR, act: cb.onOpenQR},
	)
	cy += rowH + sc(14)

	// 2. 前光亮度
	secH := secFace.Metrics().Height.Ceil()
	flReadout := fmt.Sprintf("前光亮度（%d / %d）", hw.Light, hw.LightMax)
	if hw.Light == 0 {
		flReadout = fmt.Sprintf("前光亮度（已关闭 0 / %d）", hw.LightMax)
	}
	c.DrawText(secFace, flReadout, cx, cy, grayMuted, 1)
	cy += secH + sc(6)

	flH := sc(34)
	flGap := sc(6)
	stepW := sc(34)
	togW := sc(48)

	minusR := image.Rect(cx, cy, cx+stepW, cy+flH)
	togR := image.Rect(cx+cw-togW, cy, cx+cw, cy+flH)
	plusR := image.Rect(togR.Min.X-flGap-stepW, cy, togR.Min.X-flGap, cy+flH)
	barR := image.Rect(minusR.Max.X+flGap, cy, plusR.Min.X-flGap, cy+flH)

	c.StrokeRoundedRect(minusR.Min.X, minusR.Min.Y, minusR.Dx(), minusR.Dy(), btnRad, 2, grayBlack, grayWhite)
	drawCenteredText(c, titleFace, minusR, "-", grayBlack, 1)

	drawFrontlightSlider(c, barR, hw.Light, hw.LightMax, sc(16))

	c.StrokeRoundedRect(plusR.Min.X, plusR.Min.Y, plusR.Dx(), plusR.Dy(), btnRad, 2, grayBlack, grayWhite)
	drawCenteredText(c, titleFace, plusR, "+", grayBlack, 1)

	togLabel := "关灯"
	togFill, togFg := grayWhite, grayBlack
	if hw.Light == 0 {
		togLabel = "开灯"
		togFill, togFg = grayBlack, grayWhite
	}
	c.StrokeRoundedRect(togR.Min.X, togR.Min.Y, togR.Dx(), togR.Dy(), btnRad, 2, grayBlack, togFill)
	drawCenteredText(c, btnFace, togR, togLabel, togFg, 1)

	hits = append(hits,
		hitRegion{rect: minusR, act: func() { cb.onLight(hw.Light - 1) }},
		hitRegion{rect: plusR, act: func() { cb.onLight(hw.Light + 1) }},
		hitRegion{rect: barR, actXY: func(x, _ int) {
			ratio := float64(x-barR.Min.X) / float64(max(1, barR.Dx()))
			cb.onLight(clampBrightnessFromRatio(ratio, hw.LightMax))
		}},
		hitRegion{rect: togR, act: cb.onToggleLamp},
	)
	cy += flH + sc(14)

	type segItem struct {
		label  string
		active bool
		onTap  func()
	}
	drawSegRow := func(title string, items []segItem) {
		c.DrawText(secFace, title, cx, cy, grayMuted, 1)
		cy += secH + sc(6)
		n := len(items)
		itemW := (cw - gap*(n-1)) / n
		for i, it := range items {
			x0 := cx + i*(itemW+gap)
			x1 := x0 + itemW
			if i == n-1 {
				x1 = cx + cw
			}
			r := image.Rect(x0, cy, x1, cy+rowH)
			fill, fg := grayWhite, grayBlack
			if it.active {
				fill, fg = grayBlack, grayWhite
			}
			c.StrokeRoundedRect(r.Min.X, r.Min.Y, r.Dx(), r.Dy(), btnRad, 2, grayBlack, fill)
			drawCenteredText(c, btnFace, r, it.label, fg, 1)
			hits = append(hits, hitRegion{rect: r, act: it.onTap})
		}
		cy += rowH + sc(13)
	}

	// 3. 夜间反色 & 防休眠（退出自动还原）
	drawSegRow("显示与休眠（即时生效，退出自动恢复）", []segItem{
		{label: "夜间反色", active: hw.DarkMode, onTap: func() { cb.onDark(!hw.DarkMode) }},
		{label: "常亮防休眠", active: hw.KeepAwake, onTap: func() { cb.onKeepAwake(!hw.KeepAwake) }},
	})

	// 4. Kindle 进程模式
	curMode := cfg.UIMode
	if curMode == "" {
		curMode = "auto"
	}
	drawSegRow("Kindle 进程模式（自动保存，下次启动生效）", []segItem{
		{label: "自动", active: curMode == "auto", onTap: func() { cb.onUIMode("auto") }},
		{label: "保留UI", active: curMode == "lite", onTap: func() { cb.onUIMode("lite") }},
		{label: "停书架", active: curMode == "kpp_stop", onTap: func() { cb.onUIMode("kpp_stop") }},
	})

	// 5. 底部按钮栏
	footH := sc(38)
	footY := h - shadowOff - pad - footH
	fGap := sc(12)
	fW := (cw - fGap) / 2
	refR := image.Rect(cx, footY, cx+fW, footY+footH)
	exitR := image.Rect(cx+fW+fGap, footY, cx+cw, footY+footH)

	c.StrokeRoundedRect(refR.Min.X, refR.Min.Y, refR.Dx(), refR.Dy(), btnRad, 2, grayBorderMuted, grayBackdrop)
	drawCenteredText(c, btnFace, refR, "全屏刷新", grayBlack, 1)

	c.StrokeRoundedRect(exitR.Min.X, exitR.Min.Y, exitR.Dx(), exitR.Dy(), btnRad, 2, grayBlack, grayBlack)
	drawCenteredText(c, btnFace, exitR, "退出回书架", grayWhite, 1)

	hits = append(hits,
		hitRegion{rect: refR, act: cb.onRefresh},
		hitRegion{rect: exitR, act: cb.onExit},
	)
	return c.Img, hits
}

func drawFrontlightSlider(c *ui.Canvas, r image.Rectangle, light, maxVal, barH int) {
	top := r.Min.Y + (r.Dy()-barH)/2
	left := r.Min.X
	usable := max(1, r.Dx())
	if maxVal <= 0 {
		maxVal = 24
	}
	fillW := int(math.Round(float64(usable) * float64(light) / float64(maxVal)))
	c.FillRect(left, top, usable, barH, grayWhite)
	if fillW > 0 {
		c.FillRect(left, top, fillW, barH, grayBlack)
	}
	const segs = 6
	for i := 1; i < segs; i++ {
		tx := left + usable*i/segs
		col := grayMuted
		if tx <= left+fillW {
			col = grayWhite
		}
		c.FillRect(tx, top+2, 2, barH-4, col)
	}
	c.FillRect(left, top, usable, 2, grayBlack)
	c.FillRect(left, top+barH-2, usable, 2, grayBlack)
	c.FillRect(left, top, 2, barH, grayBlack)
	c.FillRect(left+usable-2, top, 2, barH, grayBlack)
}

func renderSitesPanel(fb *ui.FontBook, w, h int, cfg AppConfig, page int, cb sitesCallbacks) (*image.Gray, []hitRegion) {
	ref := panelScaleBase(w, h, 74)
	sc := func(dp int) int { return scaleDP(dp, ref) }
	c := ui.NewCanvas(w, h, grayWhite)
	var hits []hitRegion

	shadowOff := sc(5)
	cardRad := sc(20)
	btnRad := sc(10)
	pad := sc(16)

	c.FillRoundedRect(0, shadowOff, w, h-shadowOff, cardRad, grayShadow)
	c.StrokeRoundedRect(0, 0, w, h-shadowOff, cardRad, 3, grayBlack, grayWhite)

	titleFace := ui.MustFace(fb, ui.FontSans, sc(17))
	nameFace := ui.MustFace(fb, ui.FontSans, sc(14))
	subFace := ui.MustFace(fb, ui.FontSans, sc(11))
	btnFace := ui.MustFace(fb, ui.FontSans, sc(13))

	cx := pad
	cw := w - pad*2
	cy := pad

	closeSz := sc(28)
	closeX := w - pad - closeSz
	c.DrawCloseBadge(closeX, cy, closeSz)
	hits = append(hits, hitRegion{
		rect: image.Rect(closeX-12, cy-12, closeX+closeSz+12, cy+closeSz+12),
		act:  cb.onClose,
	})

	c.DrawText(titleFace, "选择要打开的站点", cx, cy, grayBlack, 2)
	cy += titleFace.Metrics().Height.Ceil() + sc(4)
	c.DrawText(subFace, "点击任意站点立即切换 · 更多网址可扫码添加", cx, cy, grayMuted, 0)
	cy += subFace.Metrics().Height.Ceil() + sc(10)
	c.DrawHLine(cx, cy, cw, 2, grayDivider)
	cy += sc(12)

	const pageSize = 5
	totalPages := (len(cfg.Sites) + pageSize - 1) / pageSize
	if totalPages < 1 {
		totalPages = 1
	}
	if page >= totalPages {
		page = totalPages - 1
	}
	if page < 0 {
		page = 0
	}
	start := page * pageSize
	end := min(len(cfg.Sites), start+pageSize)

	itemH := sc(50)
	itemGap := sc(8)
	for i := start; i < end; i++ {
		site := cfg.Sites[i]
		isAct := site.ID == cfg.ActiveSiteID
		r := image.Rect(cx, cy, cx+cw, cy+itemH)
		fill, fg, subFg := grayWhite, grayBlack, grayMuted
		if isAct {
			fill, fg, subFg = grayBlack, grayWhite, grayDivider
		}
		c.StrokeRoundedRect(r.Min.X, r.Min.Y, r.Dx(), r.Dy(), btnRad, 2, grayBlack, fill)
		label := site.Name
		if isAct {
			label = "● " + label
		}
		if site.KeepAwake {
			label += " [常亮]"
		}
		label = truncateText(nameFace, label, cw-sc(20))
		urlLine := truncateText(subFace, displayHost(site.URL)+" · "+site.URL, cw-sc(20))
		c.DrawText(nameFace, label, cx+sc(10), cy+sc(7), fg, 1)
		c.DrawText(subFace, urlLine, cx+sc(10), cy+sc(28), subFg, 0)

		sCopy := site
		hits = append(hits, hitRegion{rect: r, act: func() { cb.onSelect(sCopy) }})
		cy += itemH + itemGap
	}

	footH := sc(38)
	footY := h - shadowOff - pad - footH
	if totalPages > 1 {
		pgH := sc(30)
		pgY := footY - sc(10) - pgH
		pgW := sc(72)
		prevR := image.Rect(cx, pgY, cx+pgW, pgY+pgH)
		nextR := image.Rect(cx+cw-pgW, pgY, cx+cw, pgY+pgH)
		if page > 0 {
			c.StrokeRoundedRect(prevR.Min.X, prevR.Min.Y, prevR.Dx(), prevR.Dy(), btnRad, 2, grayBlack, grayWhite)
			drawCenteredText(c, subFace, prevR, "上一页", grayBlack, 1)
			hits = append(hits, hitRegion{rect: prevR, act: cb.onPrevPage})
		}
		if page+1 < totalPages {
			c.StrokeRoundedRect(nextR.Min.X, nextR.Min.Y, nextR.Dx(), nextR.Dy(), btnRad, 2, grayBlack, grayWhite)
			drawCenteredText(c, subFace, nextR, "下一页", grayBlack, 1)
			hits = append(hits, hitRegion{rect: nextR, act: cb.onNextPage})
		}
		pgInfo := fmt.Sprintf("%d / %d", page+1, totalPages)
		drawCenteredText(c, subFace, image.Rect(cx, pgY, cx+cw, pgY+pgH), pgInfo, grayMuted, 0)
	}

	fGap := sc(12)
	fW := (cw - fGap) / 2
	backR := image.Rect(cx, footY, cx+fW, footY+footH)
	qrR := image.Rect(cx+fW+fGap, footY, cx+cw, footY+footH)

	c.StrokeRoundedRect(backR.Min.X, backR.Min.Y, backR.Dx(), backR.Dy(), btnRad, 2, grayBorderMuted, grayBackdrop)
	drawCenteredText(c, btnFace, backR, "返回设置", grayBlack, 1)

	c.StrokeRoundedRect(qrR.Min.X, qrR.Min.Y, qrR.Dx(), qrR.Dy(), btnRad, 2, grayBlack, grayBlack)
	drawCenteredText(c, btnFace, qrR, "扫码管理网址", grayWhite, 1)

	hits = append(hits,
		hitRegion{rect: backR, act: cb.onBack},
		hitRegion{rect: qrR, act: cb.onOpenQR},
	)
	return c.Img, hits
}

func renderQRPanel(fb *ui.FontBook, w, h int, serverURL, errMsg string, onRetry, onBack, onClose func()) (*image.Gray, []hitRegion) {
	ref := panelScaleBase(w, h, 74)
	sc := func(dp int) int { return scaleDP(dp, ref) }
	c := ui.NewCanvas(w, h, grayWhite)
	var hits []hitRegion

	shadowOff := sc(5)
	cardRad := sc(20)
	btnRad := sc(10)
	pad := sc(16)

	c.FillRoundedRect(0, shadowOff, w, h-shadowOff, cardRad, grayShadow)
	c.StrokeRoundedRect(0, 0, w, h-shadowOff, cardRad, 3, grayBlack, grayWhite)

	titleFace := ui.MustFace(fb, ui.FontSans, sc(17))
	bodyFace := ui.MustFace(fb, ui.FontSans, sc(12))
	urlFace := ui.MustFace(fb, ui.FontSans, sc(15))
	btnFace := ui.MustFace(fb, ui.FontSans, sc(13))

	cx := pad
	cw := w - pad*2
	cy := pad

	closeSz := sc(28)
	closeX := w - pad - closeSz
	c.DrawCloseBadge(closeX, cy, closeSz)
	hits = append(hits, hitRegion{
		rect: image.Rect(closeX-12, cy-12, closeX+closeSz+12, cy+closeSz+12),
		act:  onClose,
	})

	c.DrawText(titleFace, "手机扫码配置站点", cx, cy, grayBlack, 2)
	cy += titleFace.Metrics().Height.Ceil() + sc(10)
	c.DrawHLine(cx, cy, cw, 2, grayDivider)
	cy += sc(14)

	footH := sc(38)
	footY := h - shadowOff - pad - footH

	if serverURL == "" {
		desc := "未检测到局域网 Wi-Fi，请先连接 Wi-Fi 或手机个人热点，然后点击下方重试。"
		lines := ui.WrapText(bodyFace, desc, cw)
		cy += c.DrawWrappedText(bodyFace, lines, cx, cy, 1.5, grayBlack, 0) + sc(14)
		if errMsg != "" {
			eLines := ui.WrapText(bodyFace, "详情："+errMsg, cw)
			c.DrawWrappedText(bodyFace, eLines, cx, cy, 1.4, grayMuted, 0)
		}
		fGap := sc(12)
		fW := (cw - fGap) / 2
		retryR := image.Rect(cx, footY, cx+fW, footY+footH)
		backR := image.Rect(cx+fW+fGap, footY, cx+cw, footY+footH)
		c.StrokeRoundedRect(retryR.Min.X, retryR.Min.Y, retryR.Dx(), retryR.Dy(), btnRad, 2, grayBlack, grayBlack)
		drawCenteredText(c, btnFace, retryR, "重试启动服务", grayWhite, 1)
		c.StrokeRoundedRect(backR.Min.X, backR.Min.Y, backR.Dx(), backR.Dy(), btnRad, 2, grayBorderMuted, grayBackdrop)
		drawCenteredText(c, btnFace, backR, "返回设置", grayBlack, 1)
		hits = append(hits,
			hitRegion{rect: retryR, act: onRetry},
			hitRegion{rect: backR, act: onBack},
		)
		return c.Img, hits
	}

	desc := "手机与 Kindle 连同一 Wi-Fi，扫码即可增删站点、设防休眠或一键推送网址打开："
	lines := ui.WrapText(bodyFace, desc, cw)
	cy += c.DrawWrappedText(bodyFace, lines, cx, cy, 1.4, grayBlack, 0) + sc(14)

	qrSz := sc(184)
	if avail := footY - cy - sc(74); qrSz > avail {
		qrSz = avail
	}
	if qrSz < 120 {
		qrSz = 120
	}
	qrX := cx + (cw-qrSz)/2
	c.StrokeRoundedRect(qrX-4, cy-4, qrSz+8, qrSz+8, sc(8), 2, grayBorderMuted, grayWhite)
	c.DrawQRCode(serverURL, qrX, cy, qrSz)
	cy += qrSz + sc(14)

	urlH := sc(38)
	c.StrokeRoundedRect(cx, cy, cw, urlH, btnRad, 2, grayBlack, grayBackdrop)
	uFace := urlFace
	maxURLW := cw - sc(14)
	for px := sc(15); px >= sc(9); px-- {
		cand := ui.MustFace(fb, ui.FontSans, px)
		if ui.MeasureString(cand, serverURL) <= maxURLW {
			uFace = cand
			break
		}
		uFace = cand
	}
	drawCenteredText(c, uFace, image.Rect(cx, cy, cx+cw, cy+urlH), truncateText(uFace, serverURL, maxURLW), grayBlack, 1)

	backR := image.Rect(cx, footY, cx+cw, footY+footH)
	c.StrokeRoundedRect(backR.Min.X, backR.Min.Y, backR.Dx(), backR.Dy(), btnRad, 2, grayBlack, grayBlack)
	drawCenteredText(c, btnFace, backR, "完成并返回（关闭配置服务）", grayWhite, 1)
	hits = append(hits, hitRegion{rect: backR, act: onBack})
	return c.Img, hits
}

func renderErrorPanel(fb *ui.FontBook, w, h int, site SitePreset, reason string, onRetry, onOpenSites, onOpenQR, onClose func()) (*image.Gray, []hitRegion) {
	ref := panelScaleBase(w, h, 54)
	sc := func(dp int) int { return scaleDP(dp, ref) }
	c := ui.NewCanvas(w, h, grayWhite)
	var hits []hitRegion

	shadowOff := sc(5)
	cardRad := sc(20)
	btnRad := sc(10)
	pad := sc(16)

	c.FillRoundedRect(0, shadowOff, w, h-shadowOff, cardRad, grayShadow)
	c.StrokeRoundedRect(0, 0, w, h-shadowOff, cardRad, 3, grayBlack, grayWhite)

	titleFace := ui.MustFace(fb, ui.FontSans, sc(17))
	bodyFace := ui.MustFace(fb, ui.FontSans, sc(13))
	subFace := ui.MustFace(fb, ui.FontSans, sc(11))
	btnFace := ui.MustFace(fb, ui.FontSans, sc(13))

	cx := pad
	cw := w - pad*2
	cy := pad

	closeSz := sc(28)
	closeX := w - pad - closeSz
	c.DrawCloseBadge(closeX, cy, closeSz)
	hits = append(hits, hitRegion{
		rect: image.Rect(closeX-12, cy-12, closeX+closeSz+12, cy+closeSz+12),
		act:  onClose,
	})

	c.DrawText(titleFace, "无法访问该站点", cx, cy, grayBlack, 2)
	cy += titleFace.Metrics().Height.Ceil() + sc(4)

	sub := truncateText(subFace, fmt.Sprintf("%s (%s)", site.Name, displayHost(site.URL)), cw-closeSz-8)
	c.DrawText(subFace, sub, cx, cy, grayMuted, 0)
	cy += subFace.Metrics().Height.Ceil() + sc(10)

	c.DrawHLine(cx, cy, cw, 2, grayDivider)
	cy += sc(14)

	if reason == "" {
		reason = "网络连接失败，请确认当前 Wi-Fi 可正常访问该站点。"
	}
	boxPad := sc(12)
	innerW := cw - boxPad*2
	reasonLines := ui.WrapText(bodyFace, reason, innerW)
	lineH := int(float64(bodyFace.Metrics().Height.Ceil()) * 1.45)
	urlLine := truncateText(subFace, site.URL, innerW)
	urlH := subFace.Metrics().Height.Ceil()
	boxH := boxPad*2 + len(reasonLines)*lineH + sc(6) + urlH

	c.StrokeRoundedRect(cx, cy, cw, boxH, btnRad, 2, grayBorderMuted, grayBackdrop)
	yText := cy + boxPad
	yText += c.DrawWrappedText(bodyFace, reasonLines, cx+boxPad, yText, 1.45, grayBlack, 1) + sc(6)
	c.DrawText(subFace, urlLine, cx+boxPad, yText, grayMuted, 0)
	cy += boxH + sc(12)

	hint := "可点右上角关闭继续等待，或直接切换其他站点："
	hintLines := ui.WrapText(subFace, hint, cw)
	c.DrawWrappedText(subFace, hintLines, cx, cy, 1.4, grayMuted, 0)

	footH := sc(38)
	rowGap := sc(10)
	fGap := sc(10)
	row2Y := h - shadowOff - pad - footH
	row1Y := row2Y - rowGap - footH
	halfW := (cw - fGap) / 2

	sitesR := image.Rect(cx, row1Y, cx+halfW, row1Y+footH)
	qrR := image.Rect(cx+halfW+fGap, row1Y, cx+cw, row1Y+footH)
	retryR := image.Rect(cx, row2Y, cx+cw, row2Y+footH)

	c.StrokeRoundedRect(sitesR.Min.X, sitesR.Min.Y, sitesR.Dx(), sitesR.Dy(), btnRad, 2, grayBlack, grayWhite)
	drawCenteredText(c, btnFace, sitesR, "切换其他站点", grayBlack, 1)

	c.StrokeRoundedRect(qrR.Min.X, qrR.Min.Y, qrR.Dx(), qrR.Dy(), btnRad, 2, grayBlack, grayWhite)
	drawCenteredText(c, btnFace, qrR, "扫码配置网址", grayBlack, 1)

	c.StrokeRoundedRect(retryR.Min.X, retryR.Min.Y, retryR.Dx(), retryR.Dy(), btnRad, 2, grayBlack, grayBlack)
	drawCenteredText(c, btnFace, retryR, "重试打开", grayWhite, 1)

	hits = append(hits,
		hitRegion{rect: sitesR, act: onOpenSites},
		hitRegion{rect: qrR, act: onOpenQR},
		hitRegion{rect: retryR, act: onRetry},
	)
	return c.Img, hits
}

// RenderCoverIcon draws a crisp minimalist grayscale cover icon for "墨水网页".
func RenderCoverIcon(fb *ui.FontBook, w, h int) *ui.Canvas {
	const (
		bgCanvas   uint8 = 0xF4
		cardBorder uint8 = 0xC8
		shadowGray uint8 = 0xCC
		iconBlack  uint8 = 0x16
		titleBlack uint8 = 0x11
		subGray    uint8 = 0x66
	)

	c := ui.NewCanvas(w, h, bgCanvas)
	cx := w / 2

	margin := max(6, w*14/600)
	c.StrokeRoundedRect(margin, margin, w-2*margin, h-2*margin, w*12/600, max(1, w/300), cardBorder, bgCanvas)

	iconSz := w * 58 / 100
	iconX := cx - iconSz/2
	iconY := h * 20 / 100
	iconRad := iconSz * 22 / 100

	c.FillRoundedRect(iconX, iconY+max(4, h*10/900), iconSz, iconSz, iconRad, shadowGray)
	c.StrokeRoundedRect(iconX, iconY, iconSz, iconSz, iconRad, max(3, w/150), iconBlack, grayWhite)

	// Minimalist browser window glyph inside white tile
	bw := iconSz * 64 / 100
	bh := iconSz * 52 / 100
	bx := cx - bw/2
	by := iconY + (iconSz-bh)/2
	bRad := max(8, bw/12)
	stroke := max(4, bw/28)

	c.StrokeRoundedRect(bx, by, bw, bh, bRad, stroke, iconBlack, grayWhite)
	// Browser top titlebar strip
	barH := bh * 26 / 100
	c.FillRoundedRect(bx, by, bw, barH+bRad/2, bRad, iconBlack)
	c.FillRect(bx, by+barH-bRad/2, bw, bRad, iconBlack)
	// Three crisp window dots on top bar
	dotR := max(3, barH/5)
	dotY := by + barH/2
	for i := 0; i < 3; i++ {
		dotX := bx + bw*16/100 + i*(dotR*3)
		c.FillCircle(dotX, dotY, dotR, grayWhite)
	}
	// Clean minimalist page content lines
	lineX := bx + bw*14/100
	lineW := bw * 72 / 100
	lineH := max(4, bh/18)
	c.FillRoundedRect(lineX, by+barH+bh*16/100, lineW, lineH, lineH/2, iconBlack)
	c.FillRoundedRect(lineX, by+barH+bh*34/100, lineW*75/100, lineH, lineH/2, 0x77)
	c.FillRoundedRect(lineX, by+barH+bh*52/100, lineW*55/100, lineH, lineH/2, 0x99)

	titleFace := ui.MustFace(fb, ui.FontSans, w*64/600)
	title := "墨水网页"
	tw := ui.MeasureString(titleFace, title)
	titleY := iconY + iconSz + h*78/900
	c.DrawText(titleFace, title, cx-tw/2, titleY, titleBlack, max(1, w/300))

	subFace := ui.MustFace(fb, ui.FontSans, w*22/600)
	sub := "INK WEB LAUNCHER"
	sw := ui.MeasureString(subFace, sub)
	subY := titleY + titleFace.Metrics().Height.Ceil() + h*22/900
	c.DrawText(subFace, sub, cx-sw/2, subY, subGray, 1)

	return c
}
