package main

import (
	"fmt"
	"image"
	"math"
	"path/filepath"
	"strings"

	"golang.org/x/image/font"

	"github.com/iamzhangjinpeng/inkapps/pkg/screensaver"
	"github.com/iamzhangjinpeng/inkapps/pkg/ui"
)

type OverlayMode int

const (
	OverlayNone OverlayMode = iota
	OverlaySettings
	OverlayDirPicker
)

const (
	grayWhite        uint8 = 0xFF
	grayBlack        uint8 = 0x00
	grayBackdrop     uint8 = 0xEE
	grayShadowDark   uint8 = 0xBB
	grayLightBorder  uint8 = 0x99
	grayLightDivider uint8 = 0xDD
	grayLightMuted   uint8 = 0x66
)

type HitRegion struct {
	Action string
	Rect   image.Rectangle
}

type ScreenLayout struct {
	Canvas       *ui.Canvas
	MenuRect     image.Rectangle
	ExitRect     image.Rectangle
	PanelRect    image.Rectangle
	SettingsHits []HitRegion
}

func RenderScreen(
	fb *ui.FontBook,
	w, h int,
	previewImg *image.Gray,
	imageName string,
	imageIdx int,
	imageCount int,
	store *ImageStore,
	status screensaver.Status,
	overlay OverlayMode,
	dirCandidates []DirCandidate,
	dirPage int,
	notice string,
) *ScreenLayout {
	scale := func(dp int) int {
		v := int(math.Round(float64(dp) * float64(min(w, h)) / 480.0))
		if v < 1 && dp > 0 {
			return 1
		}
		return v
	}

	c := ui.NewCanvas(w, h, grayBackdrop)

	if previewImg != nil {
		// Fullscreen photo preview
		copyGray(c.Img, previewImg)
	} else if imageCount > 0 {
		// Current file exists but could not be decoded
		drawDecodeErrorCard(c, fb, w, h, scale, imageName, imageCount)
	} else {
		// Clean empty-state card
		drawEmptyCard(c, fb, w, h, scale, store.ImagesDir())
	}

	// Top-left exit badge ("×") and top-right settings badge ("≡")
	badgeSz := scale(36)
	margin := scale(18)
	exitX, exitY := margin, margin
	menuX, menuY := w-margin-badgeSz, margin

	c.DrawCloseBadge(exitX, exitY, badgeSz)
	c.DrawMenuBadge(menuX, menuY, badgeSz)

	padHit := scale(18)
	layout := &ScreenLayout{
		Canvas:   c,
		ExitRect: image.Rect(exitX-padHit, exitY-padHit, exitX+badgeSz+padHit, exitY+badgeSz+padHit),
		MenuRect: image.Rect(menuX-padHit, menuY-padHit, menuX+badgeSz+padHit, menuY+badgeSz+padHit),
	}

	// Subtle bottom status pill showing filename, index, and lockscreen state
	drawBottomBar(c, fb, w, h, scale, imageName, imageIdx, imageCount, status)

	switch overlay {
	case OverlaySettings:
		layout.SettingsHits, layout.PanelRect = drawSettingsOverlay(c, fb, w, h, scale, store, status, imageCount, notice)
	case OverlayDirPicker:
		layout.SettingsHits, layout.PanelRect = drawDirPickerOverlay(c, fb, w, h, scale, store, dirCandidates, dirPage)
	}
	return layout
}

func drawEmptyCard(c *ui.Canvas, fb *ui.FontBook, w, h int, scale func(int) int, imagesDir string) {
	cardW := int(float64(w) * 0.84)
	cardH := int(float64(h) * 0.58)
	cardX := (w - cardW) / 2
	cardY := (h - cardH) / 2
	rad := scale(24)

	c.FillRoundedRect(cardX, cardY+scale(6), cardW, cardH, rad, grayShadowDark)
	c.StrokeRoundedRect(cardX, cardY, cardW, cardH, rad, 2, grayLightBorder, grayWhite)

	pad := scale(32)
	ix := cardX + pad
	iw := cardW - 2*pad
	cy := cardY + scale(44)

	titleFace := mustFace(fb, ui.FontSerif, scale(24))
	bodyFace := mustFace(fb, ui.FontSans, scale(15))
	monoFace := mustFace(fb, ui.FontSans, scale(14))

	c.DrawText(titleFace, "本地目录屏保", ix, cy, grayBlack, 2)
	cy += titleFace.Metrics().Height.Ceil() + scale(14)
	c.DrawHLine(ix, cy, iw, 2, grayLightDivider)
	cy += scale(24)

	msg := "当前目录暂无屏保图片。\n请用 USB 连接电脑把 PNG/JPG 放入以下目录，或点右上角菜单切换其他含图目录："
	lines := ui.WrapText(bodyFace, msg, iw)
	cy += c.DrawWrappedText(bodyFace, lines, ix, cy, 1.45, grayBlack, 0)
	cy += scale(18)

	boxH := scale(40)
	c.StrokeRoundedRect(ix, cy, iw, boxH, scale(10), 2, grayLightBorder, grayBackdrop)
	pathText := imagesDir
	if pathText == "" {
		pathText = "/mnt/us/screensavers"
	}
	pathText = truncateToWidth(monoFace, pathText, maxInt(40, iw-scale(16)))
	pw := ui.MeasureString(monoFace, pathText)
	c.DrawText(monoFace, pathText, ix+(iw-pw)/2, cy+(boxH-monoFace.Metrics().Height.Ceil())/2, grayBlack, 1)
	cy += boxH + scale(22)

	tip := "放入图片后重新打开本程序，点右上角菜单即可开启系统锁屏。"
	tipLines := ui.WrapText(bodyFace, tip, iw)
	c.DrawWrappedText(bodyFace, tipLines, ix, cy, 1.4, grayLightMuted, 0)
}

func drawDecodeErrorCard(c *ui.Canvas, fb *ui.FontBook, w, h int, scale func(int) int, imageName string, imageCount int) {
	cardW := int(float64(w) * 0.84)
	cardH := int(float64(h) * 0.52)
	cardX := (w - cardW) / 2
	cardY := (h - cardH) / 2
	rad := scale(24)

	c.FillRoundedRect(cardX, cardY+scale(6), cardW, cardH, rad, grayShadowDark)
	c.StrokeRoundedRect(cardX, cardY, cardW, cardH, rad, 2, grayLightBorder, grayWhite)

	pad := scale(32)
	ix := cardX + pad
	iw := cardW - 2*pad
	cy := cardY + scale(44)

	titleFace := mustFace(fb, ui.FontSerif, scale(24))
	bodyFace := mustFace(fb, ui.FontSans, scale(15))
	monoFace := mustFace(fb, ui.FontSans, scale(14))

	c.DrawText(titleFace, "当前图片无法解码", ix, cy, grayBlack, 2)
	cy += titleFace.Metrics().Height.Ceil() + scale(14)
	c.DrawHLine(ix, cy, iw, 2, grayLightDivider)
	cy += scale(24)

	msg := "该文件可能已损坏，或不是标准的 PNG / JPG 图片："
	lines := ui.WrapText(bodyFace, msg, iw)
	cy += c.DrawWrappedText(bodyFace, lines, ix, cy, 1.45, grayBlack, 0)
	cy += scale(18)

	boxH := scale(40)
	c.StrokeRoundedRect(ix, cy, iw, boxH, scale(10), 2, grayLightBorder, grayBackdrop)
	nameText := truncateRunes(filepath.Base(imageName), 28)
	if nameText == "" || nameText == "." {
		nameText = "(未知文件)"
	}
	nameText = truncateToWidth(monoFace, nameText, maxInt(40, iw-scale(16)))
	nw := ui.MeasureString(monoFace, nameText)
	c.DrawText(monoFace, nameText, ix+(iw-nw)/2, cy+(boxH-monoFace.Metrics().Height.Ceil())/2, grayBlack, 1)
	cy += boxH + scale(22)

	tip := "请检查文件格式，或点右上角菜单切换其他含图目录。"
	if imageCount > 1 {
		tip = "左右滑动或轻点屏幕可切换下一张图片，后台锁屏也会自动跳过无法解码的文件。"
	}
	tipLines := ui.WrapText(bodyFace, tip, iw)
	c.DrawWrappedText(bodyFace, tipLines, ix, cy, 1.4, grayLightMuted, 0)
}

func drawBottomBar(c *ui.Canvas, fb *ui.FontBook, w, h int, scale func(int) int, imageName string, idx, count int, status screensaver.Status) {
	barH := scale(34)
	barW := int(float64(w) * 0.88)
	barX := (w - barW) / 2
	barY := h - barH - scale(18)

	c.StrokeRoundedRect(barX, barY, barW, barH, barH/2, 2, grayBlack, grayWhite)

	face := mustFace(fb, ui.FontSans, scale(12))
	stateLabel := "锁屏：未开启"
	if status.IsOwnedBy(appID) {
		stateLabel = "锁屏：已开启"
	} else if status.Active {
		stateLabel = fmt.Sprintf("锁屏：%s", truncateRunes(status.OwnerName, 10))
	}

	var text string
	if count > 0 {
		base := filepath.Base(imageName)
		text = fmt.Sprintf("%d/%d · %s · %s", idx+1, count, truncateRunes(base, 18), stateLabel)
	} else {
		text = fmt.Sprintf("0 张图片 · %s · 点右上角设置", stateLabel)
	}
	text = truncateToWidth(face, text, maxInt(60, barW-scale(24)))
	tw := ui.MeasureString(face, text)
	c.DrawText(face, text, barX+(barW-tw)/2, barY+(barH-face.Metrics().Height.Ceil())/2, grayBlack, 1)
}

func drawSettingsOverlay(
	c *ui.Canvas,
	fb *ui.FontBook,
	w, h int,
	scale func(int) int,
	store *ImageStore,
	status screensaver.Status,
	imageCount int,
	notice string,
) ([]HitRegion, image.Rectangle) {
	panelW := int(float64(w) * 0.82)
	pad := scale(22)
	btnH := scale(40)
	gap := scale(11)
	secGap := scale(7)
	radius := scale(20)

	type rowItem struct {
		label  string
		action string
		active bool
	}
	type rowDef struct {
		title string
		items []rowItem
	}

	isOn := status.IsOwnedBy(appID)
	shortDir := strings.TrimPrefix(store.ImagesDir(), "/mnt/us")
	if shortDir == "" {
		shortDir = store.ImagesDir()
	}
	dirBtnLabel := fmt.Sprintf("目录：%s  （点击切换 >）", truncateRunes(shortDir, 18))

	rows := []rowDef{
		{
			title: "系统锁屏开关",
			items: []rowItem{
				{"开启本地屏保", "ss:enable", isOn},
				{"关闭恢复原生", "ss:disable", !status.Active},
			},
		},
		{
			title: "图片目录（可触屏切换或改 config.json）",
			items: []rowItem{
				{dirBtnLabel, "open_dir_picker", false},
			},
		},
		{
			title: "轮播顺序",
			items: []rowItem{
				{"随机轮播", "order:shuffle", store.Order() == OrderShuffle},
				{"顺序轮播", "order:sequential", store.Order() == OrderSequential},
			},
		},
		{
			title: "图片缩放",
			items: []rowItem{
				{"铺满裁剪", "fit:fill", store.Fit() == screensaver.FitFill},
				{"完整留白", "fit:contain", store.Fit() == screensaver.FitContain},
			},
		},
		{
			title: "墨水屏画质",
			items: []rowItem{
				{"16 级抖动：开", "dither:on", store.Dither()},
				{"16 级抖动：关", "dither:off", !store.Dither()},
			},
		},
	}

	titleFace := mustFace(fb, ui.FontSans, scale(18))
	subFace := mustFace(fb, ui.FontSans, scale(12))
	secFace := mustFace(fb, ui.FontSans, scale(12))
	btnFace := mustFace(fb, ui.FontSans, scale(14))

	statusLine := status.SummaryZH(appID)
	if notice != "" {
		statusLine = notice
	}
	cw := panelW - 2*pad
	statusLines := ui.WrapText(subFace, statusLine, cw)
	statusH := ui.MeasureWrappedHeight(subFace, statusLines, 1.3)

	computeTotalH := func() int {
		th := pad + titleFace.Metrics().Height.Ceil() + scale(6) + statusH + scale(14)
		for _, r := range rows {
			if r.title != "" {
				th += secFace.Metrics().Height.Ceil() + secGap
			}
			th += btnH + gap
		}
		th += scale(6) + btnH + pad
		return th
	}
	totalH := computeTotalH()
	if totalH > h-scale(24) {
		pad = scale(14)
		btnH = scale(32)
		gap = scale(7)
		secGap = scale(4)
		cw = panelW - 2*pad
		statusLines = ui.WrapText(subFace, statusLine, cw)
		statusH = ui.MeasureWrappedHeight(subFace, statusLines, 1.3)
		totalH = computeTotalH()
	}

	px := (w - panelW) / 2
	py := (h - totalH) / 2
	if py < 0 {
		py = 0
	}

	c.FillRoundedRect(px, py+scale(6), panelW, totalH, radius, grayShadowDark)
	c.StrokeRoundedRect(px, py, panelW, totalH, radius, 3, grayBlack, grayWhite)

	cx := px + pad
	cy := py + pad

	title := fmt.Sprintf("本地屏保 · 设置（%d 张）", imageCount)
	c.DrawText(titleFace, title, cx, cy, grayBlack, 2)
	cy += titleFace.Metrics().Height.Ceil() + scale(6)

	cy += c.DrawWrappedText(subFace, statusLines, cx, cy, 1.3, grayLightMuted, 0)
	cy += scale(8)
	c.DrawHLine(cx, cy, cw, 2, grayLightDivider)
	cy += scale(8)

	var hits []HitRegion
	for _, r := range rows {
		if r.title != "" {
			c.DrawText(secFace, r.title, cx, cy, grayLightMuted, 1)
			cy += secFace.Metrics().Height.Ceil() + secGap
		}
		n := len(r.items)
		colGap := scale(10)
		colW := (cw - colGap*(n-1)) / n
		for i, item := range r.items {
			bx := cx + i*(colW+colGap)
			fill := grayWhite
			fg := grayBlack
			if item.active {
				fill = grayBlack
				fg = grayWhite
			}
			c.StrokeRoundedRect(bx, cy, colW, btnH, scale(10), 2, grayBlack, fill)
			lbl := truncateToWidth(btnFace, item.label, maxInt(30, colW-scale(12)))
			tw := ui.MeasureString(btnFace, lbl)
			c.DrawText(btnFace, lbl, bx+(colW-tw)/2, cy+(btnH-btnFace.Metrics().Height.Ceil())/2, fg, 1)
			hits = append(hits, HitRegion{
				Action: item.action,
				Rect:   image.Rect(bx, cy, bx+colW, cy+btnH),
			})
		}
		cy += btnH + gap
	}

	// Bottom row: "返回预览" + "退出回书架"
	cy += scale(6)
	actGap := scale(12)
	actW := (cw - actGap) / 2
	bottomActions := []rowItem{
		{"返回预览", "close_menu", false},
		{"退出回书架", "exit", false},
	}
	for i, act := range bottomActions {
		bx := cx + i*(actW+actGap)
		c.StrokeRoundedRect(bx, cy, actW, btnH, scale(10), 2, grayLightBorder, grayBackdrop)
		tw := ui.MeasureString(btnFace, act.label)
		c.DrawText(btnFace, act.label, bx+(actW-tw)/2, cy+(btnH-btnFace.Metrics().Height.Ceil())/2, grayBlack, 1)
		hits = append(hits, HitRegion{
			Action: act.action,
			Rect:   image.Rect(bx, cy, bx+actW, cy+btnH),
		})
	}

	return hits, image.Rect(px, py, px+panelW, py+totalH)
}

const dirsPerPage = 6

func drawDirPickerOverlay(
	c *ui.Canvas,
	fb *ui.FontBook,
	w, h int,
	scale func(int) int,
	store *ImageStore,
	candidates []DirCandidate,
	page int,
) ([]HitRegion, image.Rectangle) {
	panelW := int(float64(w) * 0.84)
	pad := scale(22)
	btnH := scale(42)
	gap := scale(10)
	radius := scale(20)

	totalPages := (len(candidates) + dirsPerPage - 1) / dirsPerPage
	if totalPages < 1 {
		totalPages = 1
	}
	if page < 0 {
		page = 0
	} else if page >= totalPages {
		page = totalPages - 1
	}
	start := page * dirsPerPage
	end := start + dirsPerPage
	if end > len(candidates) {
		end = len(candidates)
	}
	visible := candidates[start:end]

	titleFace := mustFace(fb, ui.FontSans, scale(18))
	subFace := mustFace(fb, ui.FontSans, scale(12))
	btnFace := mustFace(fb, ui.FontSans, scale(14))

	cw := panelW - 2*pad
	subText := "自动扫描 /mnt/us 下两层含图目录（更深路径可改 config.json）"
	subLines := ui.WrapText(subFace, subText, cw)
	subH := ui.MeasureWrappedHeight(subFace, subLines, 1.3)

	totalH := pad + titleFace.Metrics().Height.Ceil() + scale(6) + subH + scale(14)
	totalH += len(visible)*(btnH+gap) + scale(6) + btnH + pad
	if totalH > h-scale(24) {
		pad = scale(14)
		btnH = scale(34)
		gap = scale(7)
		cw = panelW - 2*pad
		subLines = ui.WrapText(subFace, subText, cw)
		subH = ui.MeasureWrappedHeight(subFace, subLines, 1.3)
		totalH = pad + titleFace.Metrics().Height.Ceil() + scale(6) + subH + scale(14)
		totalH += len(visible)*(btnH+gap) + scale(6) + btnH + pad
	}

	px := (w - panelW) / 2
	py := (h - totalH) / 2
	if py < 0 {
		py = 0
	}

	c.FillRoundedRect(px, py+scale(6), panelW, totalH, radius, grayShadowDark)
	c.StrokeRoundedRect(px, py, panelW, totalH, radius, 3, grayBlack, grayWhite)

	cx := px + pad
	cy := py + pad

	title := fmt.Sprintf("选择图片目录 (%d/%d)", page+1, totalPages)
	c.DrawText(titleFace, title, cx, cy, grayBlack, 2)
	cy += titleFace.Metrics().Height.Ceil() + scale(6)
	cy += c.DrawWrappedText(subFace, subLines, cx, cy, 1.3, grayLightMuted, 0)
	cy += scale(8)
	c.DrawHLine(cx, cy, cw, 2, grayLightDivider)
	cy += scale(10)

	var hits []HitRegion
	activeDir := filepath.Clean(store.ImagesDir())
	for idx, cand := range visible {
		absIdx := start + idx
		active := filepath.Clean(cand.Path) == activeDir
		fill := grayWhite
		fg := grayBlack
		if active {
			fill = grayBlack
			fg = grayWhite
		}
		c.StrokeRoundedRect(cx, cy, cw, btnH, scale(10), 2, grayBlack, fill)
		label := fmt.Sprintf("%s   (%d 张)", truncateRunes(cand.Label, 24), cand.Count)
		label = truncateToWidth(btnFace, label, maxInt(40, cw-scale(16)))
		tw := ui.MeasureString(btnFace, label)
		c.DrawText(btnFace, label, cx+(cw-tw)/2, cy+(btnH-btnFace.Metrics().Height.Ceil())/2, fg, 1)
		hits = append(hits, HitRegion{
			Action: fmt.Sprintf("pick_dir:%d", absIdx),
			Rect:   image.Rect(cx, cy, cx+cw, cy+btnH),
		})
		cy += btnH + gap
	}

	cy += scale(6)
	type navItem struct {
		label  string
		action string
	}
	var navs []navItem
	if totalPages > 1 {
		navs = append(navs, navItem{"上一页", "dir_prev"}, navItem{"下一页", "dir_next"})
	}
	navs = append(navs, navItem{"返回设置", "back_settings"})

	navGap := scale(10)
	navW := (cw - navGap*(len(navs)-1)) / len(navs)
	for i, nav := range navs {
		bx := cx + i*(navW+navGap)
		c.StrokeRoundedRect(bx, cy, navW, btnH, scale(10), 2, grayLightBorder, grayBackdrop)
		tw := ui.MeasureString(btnFace, nav.label)
		c.DrawText(btnFace, nav.label, bx+(navW-tw)/2, cy+(btnH-btnFace.Metrics().Height.Ceil())/2, grayBlack, 1)
		hits = append(hits, HitRegion{
			Action: nav.action,
			Rect:   image.Rect(bx, cy, bx+navW, cy+btnH),
		})
	}

	return hits, image.Rect(px, py, px+panelW, py+totalH)
}

// RenderCoverIcon draws a clean phone-gallery-style icon cover for the Kindle bookshelf.
func RenderCoverIcon(fb *ui.FontBook, w, h int) *ui.Canvas {
	const (
		bgCanvas     uint8 = 0xF2
		cardBorder   uint8 = 0xC8
		shadowGray   uint8 = 0xCC
		iconFrame    uint8 = 0x18
		skyGray      uint8 = 0xE8
		sunWhite     uint8 = 0xFF
		mountainBack uint8 = 0x78
		mountainFore uint8 = 0x22
		titleBlack   uint8 = 0x11
		subGray      uint8 = 0x66
	)

	c := ui.NewCanvas(w, h, bgCanvas)
	cx := w / 2

	// Subtle outer border so the light cover stays crisp on Kindle's white bookshelf
	c.StrokeRoundedRect(14, 14, w-28, h-28, 12, 2, cardBorder, bgCanvas)

	// Centerpiece: large phone-style rounded-square Gallery app icon
	iconSz := w * 54 / 100 // ~324px on 600px width
	iconX := cx - iconSz/2
	iconY := h * 22 / 100
	iconRad := iconSz * 22 / 100

	// Subtle layered photo-card peeking behind top edge (classic album stack cue)
	backW := iconSz * 84 / 100
	backH := iconSz * 14 / 100
	backX := cx - backW/2
	backY := iconY - backH*55/100
	c.StrokeRoundedRect(backX, backY, backW, backH+iconRad, iconRad*70/100, 3, iconFrame, 0xDF)

	// Soft drop shadow beneath main app icon
	c.FillRoundedRect(iconX, iconY+10, iconSz, iconSz, iconRad, shadowGray)

	// Main white rounded-square frame with crisp dark outline
	c.StrokeRoundedRect(iconX, iconY, iconSz, iconSz, iconRad, 6, iconFrame, grayWhite)

	// Inner photo viewport (inset inside the white polaroid/app-icon mat)
	pad := iconSz * 10 / 100
	vx := iconX + pad
	vy := iconY + pad
	vw := iconSz - 2*pad
	vh := iconSz - 2*pad
	vRad := maxInt(12, iconRad-pad)

	// Fill sky inside inner rounded viewport
	c.FillRoundedRect(vx, vy, vw, vh, vRad, skyGray)

	// Draw two overlapping smooth mountain peaks clipped strictly inside the rounded inner viewport
	clipMask := func(px, py int) bool {
		// Check if (px, py) is inside the rounded rectangle (vx, vy, vw, vh, vRad)
		if px < vx || px >= vx+vw || py < vy || py >= vy+vh {
			return false
		}
		rx := float64(vRad)
		var ccx, ccy float64
		inCorner := false
		if px < vx+vRad && py < vy+vRad {
			ccx, ccy, inCorner = float64(vx+vRad), float64(vy+vRad), true
		} else if px >= vx+vw-vRad && py < vy+vRad {
			ccx, ccy, inCorner = float64(vx+vw-vRad-1), float64(vy+vRad), true
		} else if px < vx+vRad && py >= vy+vh-vRad {
			ccx, ccy, inCorner = float64(vx+vRad), float64(vy+vh-vRad-1), true
		} else if px >= vx+vw-vRad && py >= vy+vh-vRad {
			ccx, ccy, inCorner = float64(vx+vw-vRad-1), float64(vy+vh-vRad-1), true
		}
		if !inCorner {
			return true
		}
		return math.Hypot(float64(px)-ccx, float64(py)-ccy) <= rx
	}

	// Sun circle in upper-left sky (bright white with crisp dark ring)
	sunCX := vx + vw*28/100
	sunCY := vy + vh*28/100
	sunR := vw * 12 / 100
	c.FillCircle(sunCX, sunCY, sunR+3, iconFrame)
	c.FillCircle(sunCX, sunCY, sunR, sunWhite)

	// Back mountain peak (right side, mid-gray)
	p2X := float64(vx) + float64(vw)*0.70
	p2Y := float64(vy) + float64(vh)*0.40
	// Front mountain peak (left-center, dark charcoal)
	p1X := float64(vx) + float64(vw)*0.36
	p1Y := float64(vy) + float64(vh)*0.48

	for py := vy; py < vy+vh; py++ {
		for px := vx; px < vx+vw; px++ {
			if !clipMask(px, py) {
				continue
			}
			// Back mountain: slope 1.05
			if float64(py) >= p2Y+math.Abs(float64(px)-p2X)*1.05 {
				c.SetGray(px, py, mountainBack)
			}
			// Front mountain: slope 1.10
			if float64(py) >= p1Y+math.Abs(float64(px)-p1X)*1.10 {
				c.SetGray(px, py, mountainFore)
			}
		}
	}

	// Clean inner hairline border around photo viewport
	// (re-stroke top/bottom/sides cleanly by drawing a thin dark ring outside sky? Already crisp with white mat!)

	// Bold clean sans-serif title below the app icon
	titleFace := mustFace(fb, ui.FontSans, w*12/100)
	title := "本地屏保"
	tw := ui.MeasureString(titleFace, title)
	titleY := iconY + iconSz + h*8/100
	c.DrawText(titleFace, title, cx-tw/2, titleY, titleBlack, 2)

	// Subtle English subtitle
	subFace := mustFace(fb, ui.FontSans, w*36/1000)
	sub := "PHOTO SCREENSAVER"
	sw := ui.MeasureString(subFace, sub)
	subY := titleY + titleFace.Metrics().Height.Ceil() + h*2/100
	c.DrawText(subFace, sub, cx-sw/2, subY, subGray, 1)

	return c
}

func copyGray(dst, src *image.Gray) {
	b := dst.Bounds().Intersect(src.Bounds())
	for y := b.Min.Y; y < b.Max.Y; y++ {
		dOff := dst.PixOffset(b.Min.X, y)
		sOff := src.PixOffset(b.Min.X, y)
		copy(dst.Pix[dOff:dOff+b.Dx()], src.Pix[sOff:sOff+b.Dx()])
	}
}

func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max-1]) + "…"
}

func truncateToWidth(face font.Face, s string, maxW int) string {
	if s == "" || maxW <= 0 || ui.MeasureString(face, s) <= maxW {
		return s
	}
	runes := []rune(s)
	for len(runes) > 1 {
		runes = runes[:len(runes)-1]
		cand := string(runes) + "…"
		if ui.MeasureString(face, cand) <= maxW {
			return cand
		}
	}
	return "…"
}

func mustFace(fb *ui.FontBook, role ui.FontRole, px int) font.Face {
	return ui.MustFace(fb, role, px)
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
