package main

import (
	"fmt"
	"image"
	"math"

	"golang.org/x/image/font"

	"github.com/iamzhangjinpeng/inkapps/pkg/screensaver"
	"github.com/iamzhangjinpeng/inkapps/pkg/ui"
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
	imgDate string,
	store *DanXiangStore,
	status screensaver.Status,
	showMenu bool,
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
		copyGray(c.Img, previewImg)
	} else {
		drawEmptyCard(c, fb, w, h, scale, notice)
	}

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

	drawBottomBar(c, fb, w, h, scale, imgDate, store.Style(), status)

	if showMenu {
		layout.SettingsHits, layout.PanelRect = drawSettingsOverlay(c, fb, w, h, scale, store, status, imgDate, notice)
	}
	return layout
}

func drawEmptyCard(c *ui.Canvas, fb *ui.FontBook, w, h int, scale func(int) int, notice string) {
	cardW := int(float64(w) * 0.84)
	cardH := int(float64(h) * 0.54)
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

	c.DrawText(titleFace, "单向历", ix, cy, grayBlack, 2)
	cy += titleFace.Metrics().Height.Ceil() + scale(14)
	c.DrawHLine(ix, cy, iw, 2, grayLightDivider)
	cy += scale(24)

	msg := "尚未缓存单向历图片。\n请连接 Wi-Fi 后，点右上角菜单中的「立即更新今日单向历」拉取当日壁纸。"
	lines := ui.WrapText(bodyFace, msg, iw)
	cy += c.DrawWrappedText(bodyFace, lines, ix, cy, 1.45, grayBlack, 0)
	cy += scale(22)

	if notice != "" {
		nLines := ui.WrapText(bodyFace, notice, iw)
		c.DrawWrappedText(bodyFace, nLines, ix, cy, 1.4, grayLightMuted, 0)
	}
}

func drawBottomBar(c *ui.Canvas, fb *ui.FontBook, w, h int, scale func(int) int, imgDate, style string, status screensaver.Status) {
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
	styleLabel := "全屏"
	switch style {
	case StyleCard:
		styleLabel = "圆角白卡"
	case StyleSquareCard:
		styleLabel = "直角白卡"
	}

	dateLabel := "未缓存"
	if len(imgDate) == 8 {
		dateLabel = fmt.Sprintf("%s.%s.%s", imgDate[0:4], imgDate[4:6], imgDate[6:8])
	}

	text := fmt.Sprintf("单向历 %s · %s · %s", dateLabel, styleLabel, stateLabel)
	text = truncateToWidth(face, text, maxInt(60, barW-scale(24)))
	tw := ui.MeasureString(face, text)
	c.DrawText(face, text, barX+(barW-tw)/2, barY+(barH-face.Metrics().Height.Ceil())/2, grayBlack, 1)
}

func drawSettingsOverlay(
	c *ui.Canvas,
	fb *ui.FontBook,
	w, h int,
	scale func(int) int,
	store *DanXiangStore,
	status screensaver.Status,
	imgDate string,
	notice string,
) ([]HitRegion, image.Rectangle) {
	panelW := int(float64(w) * 0.82)
	pad := scale(22)
	btnH := scale(40)
	gap := scale(11)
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
	rows := []rowDef{
		{
			title: "系统锁屏开关",
			items: []rowItem{
				{"开启单向历屏保", "ss:enable", isOn},
				{"关闭恢复原生", "ss:disable", !status.Active},
			},
		},
		{
			title: "壁纸样式",
			items: []rowItem{
				{"全屏", "style:fullscreen", store.Style() == StyleFullscreen},
				{"圆角白卡", "style:card", store.Style() == StyleCard},
				{"直角白卡", "style:square_card", store.Style() == StyleSquareCard},
			},
		},
		{
			title: "墨水屏画质",
			items: []rowItem{
				{"16 级抖动：开", "dither:on", store.Dither()},
				{"16 级抖动：关", "dither:off", !store.Dither()},
			},
		},
		{
			title: "联网更新（北京时间）",
			items: []rowItem{
				{"立即更新今日单向历", "fetch_today", false},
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

	totalH := pad + titleFace.Metrics().Height.Ceil() + scale(6) + statusH + scale(14)
	for _, r := range rows {
		if r.title != "" {
			totalH += secFace.Metrics().Height.Ceil() + scale(7)
		}
		totalH += btnH + gap
	}
	totalH += scale(6) + btnH + pad

	px := (w - panelW) / 2
	py := (h - totalH) / 2

	c.FillRoundedRect(px, py+scale(6), panelW, totalH, radius, grayShadowDark)
	c.StrokeRoundedRect(px, py, panelW, totalH, radius, 3, grayBlack, grayWhite)

	cx := px + pad
	cy := py + pad

	title := "单向历 · 设置"
	if len(imgDate) == 8 {
		title = fmt.Sprintf("单向历 · 设置 (%s.%s)", imgDate[4:6], imgDate[6:8])
	}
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
			cy += secFace.Metrics().Height.Ceil() + scale(7)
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
			tw := ui.MeasureString(btnFace, item.label)
			c.DrawText(btnFace, item.label, bx+(colW-tw)/2, cy+(btnH-btnFace.Metrics().Height.Ceil())/2, fg, 1)
			hits = append(hits, HitRegion{
				Action: item.action,
				Rect:   image.Rect(bx, cy, bx+colW, cy+btnH),
			})
		}
		cy += btnH + gap
	}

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

// RenderCoverIcon draws an e-ink-adapted official OWSPACE app icon cover for "单向历".
func RenderCoverIcon(fb *ui.FontBook, w, h int) *ui.Canvas {
	const (
		bgCanvas   uint8 = 0xF4
		cardBorder uint8 = 0xC8
		shadowGray uint8 = 0xCC
		iconBlack  uint8 = 0x10
		titleBlack uint8 = 0x11
		subGray    uint8 = 0x66
	)

	c := ui.NewCanvas(w, h, bgCanvas)
	cx := w / 2

	// Clean outer hairline border for crisp separation on Kindle bookshelf
	c.StrokeRoundedRect(14, 14, w-28, h-28, 12, 2, cardBorder, bgCanvas)

	// Centerpiece: official solid-black OWSPACE rounded-square app icon
	iconSz := w * 56 / 100 // ~336px on 600px width
	iconX := cx - iconSz/2
	iconY := h * 22 / 100
	iconRad := iconSz * 20 / 100

	// Subtle drop shadow + solid black rounded square
	c.FillRoundedRect(iconX, iconY+10, iconSz, iconSz, iconRad, shadowGray)
	c.FillRoundedRect(iconX, iconY, iconSz, iconSz, iconRad, iconBlack)

	// Crisp white spaced serif "O W S P A C E" centered inside the black icon
	letters := []string{"O", "W", "S", "P", "A", "C", "E"}
	logoFace := mustFace(fb, ui.FontSerif, iconSz*115/1000)
	tracking := iconSz * 38 / 1000
	totalW := 0
	widths := make([]int, len(letters))
	for i, ch := range letters {
		widths[i] = ui.MeasureString(logoFace, ch)
		totalW += widths[i]
		if i < len(letters)-1 {
			totalW += tracking
		}
	}
	lx := cx - totalW/2
	ly := iconY + (iconSz-logoFace.Metrics().Height.Ceil())/2
	for i, ch := range letters {
		c.DrawText(logoFace, ch, lx, ly, grayWhite, 0)
		lx += widths[i] + tracking
	}

	// Bold clean Chinese title below the icon
	titleFace := mustFace(fb, ui.FontSans, w*12/100)
	title := "单向历"
	tw := ui.MeasureString(titleFace, title)
	titleY := iconY + iconSz + h*8/100
	c.DrawText(titleFace, title, cx-tw/2, titleY, titleBlack, 2)

	// Subtle caption
	subFace := mustFace(fb, ui.FontSans, w*34/1000)
	sub := "每 日 一 页 历 书"
	sw := ui.MeasureString(subFace, sub)
	subY := titleY + titleFace.Metrics().Height.Ceil() + h*2/100
	c.DrawText(subFace, sub, cx-sw/2, subY, subGray, 0)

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

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
