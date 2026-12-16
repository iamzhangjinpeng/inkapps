package main

import (
	"fmt"
	"image"
	"math"
	"time"

	"golang.org/x/image/font"

	"github.com/iamzhangjinpeng/inkapps/pkg/ui"
)

type clockPalette struct {
	bg          uint8
	cardFill    uint8
	cardBorder  uint8
	cardShadow  uint8
	digitColor  uint8
	splitLine   uint8
	hingeColor  uint8
	textPrimary uint8
	textMuted   uint8
	btnFill     uint8
	btnText     uint8
	btnSecFill  uint8
	btnSecText  uint8
	btnBorder   uint8
	trackBg     uint8
	trackFill   uint8
}

func paletteForTheme(theme string) clockPalette {
	if theme == ThemeDark {
		return clockPalette{
			bg:          0x12,
			cardFill:    0x24,
			cardBorder:  0x48,
			cardShadow:  0x06,
			digitColor:  0xF5,
			splitLine:   0x10,
			hingeColor:  0x66,
			textPrimary: 0xEE,
			textMuted:   0x99,
			btnFill:     0xEE,
			btnText:     0x11,
			btnSecFill:  0x24,
			btnSecText:  0xEE,
			btnBorder:   0x66,
			trackBg:     0x33,
			trackFill:   0xEE,
		}
	}
	return clockPalette{
		bg:          0xF0,
		cardFill:    0xFF,
		cardBorder:  0x1A,
		cardShadow:  0xC4,
		digitColor:  0x11,
		splitLine:   0xD8,
		hingeColor:  0x99,
		textPrimary: 0x11,
		textMuted:   0x55,
		btnFill:     0x11,
		btnText:     0xFF,
		btnSecFill:  0xFF,
		btnSecText:  0x11,
		btnBorder:   0x22,
		trackBg:     0xD4,
		trackFill:   0x11,
	}
}

var weekdayZH = []string{"星期日", "星期一", "星期二", "星期三", "星期四", "星期五", "星期六"}

type HitRegion struct {
	Action string
	Rect   image.Rectangle
}

type ScreenLayout struct {
	Canvas       *ui.Canvas
	ExitRect     image.Rectangle
	MenuRect     image.Rectangle
	PanelRect    image.Rectangle
	ActionHits   []HitRegion
	SettingsHits []HitRegion
}

func RenderClockScreen(
	fb *ui.FontBook,
	w, h int,
	now time.Time,
	store *ClockStore,
	pomo *PomodoroState,
	batteryPct int,
	showMenu bool,
) *ScreenLayout {
	pal := paletteForTheme(store.Theme())
	minDim := min(w, h)
	scale := func(dp int) int {
		v := int(math.Round(float64(dp) * float64(minDim) / 480.0))
		if v < 1 && dp > 0 {
			return 1
		}
		return v
	}

	c := ui.NewCanvas(w, h, pal.bg)

	// Top badges (× left, ≡ right)
	badgeSz := scale(34)
	margin := scale(16)
	exitX, exitY := margin, margin
	menuX, menuY := w-margin-badgeSz, margin
	c.DrawCloseBadge(exitX, exitY, badgeSz)
	c.DrawMenuBadge(menuX, menuY, badgeSz)

	padHit := scale(16)
	layout := &ScreenLayout{
		Canvas:   c,
		ExitRect: image.Rect(exitX-padHit, exitY-padHit, exitX+badgeSz+padHit, exitY+badgeSz+padHit),
		MenuRect: image.Rect(menuX-padHit, menuY-padHit, menuX+badgeSz+padHit, menuY+badgeSz+padHit),
	}

	// Top centered status header (date/weekday in clock mode; phase + completed tomatoes in pomodoro mode)
	hdrFace := ui.MustFace(fb, ui.FontSans, scale(15))
	localNow := now.In(beijingLoc)
	var hdrText string
	if store.Mode() == ModeClock {
		hdrText = fmt.Sprintf("%04d.%02d.%02d  ·  %s", localNow.Year(), int(localNow.Month()), localNow.Day(), weekdayZH[int(localNow.Weekday())])
	} else {
		phaseLabel := "专注时间"
		if pomo.Phase == PhaseBreak {
			phaseLabel = "休息时间"
		}
		hdrText = fmt.Sprintf("%s  ·  今日已完成 %d 个番茄", phaseLabel, store.CompletedToday())
	}
	if batteryPct >= 0 {
		hdrText += fmt.Sprintf("  ·  电量 %d%%", batteryPct)
	}
	hw := ui.MeasureString(hdrFace, hdrText)
	c.DrawText(hdrFace, hdrText, (w-hw)/2, exitY+(badgeSz-hdrFace.Metrics().Height.Ceil())/2, pal.textMuted, 1)

	// Compute two digits strings
	var leftStr, rightStr string
	if store.Mode() == ModeClock {
		leftStr = fmt.Sprintf("%02d", localNow.Hour())
		rightStr = fmt.Sprintf("%02d", localNow.Minute())
	} else {
		sec := int(math.Ceil(pomo.Remaining.Seconds()))
		if sec < 0 {
			sec = 0
		}
		leftStr = fmt.Sprintf("%02d", sec/60)
		rightStr = fmt.Sprintf("%02d", sec%60)
	}

	// Reserve top & bottom bands
	topBand := exitY + badgeSz + scale(18)
	bottomBand := scale(72)
	if store.Mode() == ModePomodoro {
		bottomBand = scale(104)
	}
	availH := h - topBand - bottomBand

	isLandscape := w > h
	if isLandscape {
		// Side-by-side split-flap cards
		gap := scale(26)
		sideMargin := scale(34)
		cardW := (w - 2*sideMargin - gap) / 2
		cardH := min(availH, int(float64(cardW)*0.94))
		if cardH < availH*72/100 {
			cardW = int(float64(cardH) / 0.94)
		}
		totalW := 2*cardW + gap
		startX := (w - totalW) / 2
		startY := topBand + (availH-cardH)/2

		drawFlipCard(c, fb, startX, startY, cardW, cardH, leftStr, pal)
		drawFlipCard(c, fb, startX+cardW+gap, startY, cardW, cardH, rightStr, pal)

		// Subtle center colon dots
		dotR := max(4, scale(5))
		cx := w / 2
		cy := startY + cardH/2
		c.FillRoundedRect(cx-dotR, cy-cardH/6-dotR, 2*dotR, 2*dotR, dotR, pal.textMuted)
		c.FillRoundedRect(cx-dotR, cy+cardH/6-dotR, 2*dotR, 2*dotR, dotR, pal.textMuted)
	} else {
		// Stacked split-flap cards for portrait desk stand
		gap := scale(22)
		cardH := (availH - gap) / 2
		cardW := min(int(float64(w)*0.78), int(float64(cardH)*1.12))
		startX := (w - cardW) / 2
		startY := topBand + (availH-(2*cardH+gap))/2

		drawFlipCard(c, fb, startX, startY, cardW, cardH, leftStr, pal)
		drawFlipCard(c, fb, startX, startY+cardH+gap, cardW, cardH, rightStr, pal)
	}

	// Bottom interactive controls
	btnFace := ui.MustFace(fb, ui.FontSans, scale(14))
	subFace := ui.MustFace(fb, ui.FontSans, scale(13))
	btnH := scale(40)
	btnY := h - scale(18) - btnH

	if store.Mode() == ModeClock {
		// Quick mode switcher pill at bottom center
		pillW := scale(132)
		gap := scale(12)
		totalW := 2*pillW + gap
		px := (w - totalW) / 2

		drawActionBtn(c, btnFace, px, btnY, pillW, btnH, scale(12), "翻页时钟", true, pal)
		layout.ActionHits = append(layout.ActionHits, HitRegion{Action: "mode:clock", Rect: image.Rect(px, btnY, px+pillW, btnY+btnH)})

		drawActionBtn(c, btnFace, px+pillW+gap, btnY, pillW, btnH, scale(12), "番茄专注钟", false, pal)
		layout.ActionHits = append(layout.ActionHits, HitRegion{Action: "mode:pomodoro", Rect: image.Rect(px+pillW+gap, btnY, px+totalW, btnY+btnH)})
	} else {
		// Progress bar + completion banner above buttons
		barW := int(float64(w) * 0.72)
		barH := scale(8)
		barX := (w - barW) / 2
		barY := btnY - scale(28)

		c.FillRoundedRect(barX, barY, barW, barH, barH/2, pal.trackBg)
		progress := 0.0
		if pomo.Total > 0 {
			progress = 1.0 - float64(pomo.Remaining)/float64(pomo.Total)
			if progress < 0 {
				progress = 0
			} else if progress > 1 {
				progress = 1
			}
		}
		fillW := int(math.Round(float64(barW) * progress))
		if fillW > 0 {
			c.FillRoundedRect(barX, barY, max(barH, fillW), barH, barH/2, pal.trackFill)
		}

		if pomo.JustDone != "" {
			jw := ui.MeasureString(subFace, pomo.JustDone)
			c.DrawText(subFace, pomo.JustDone, (w-jw)/2, barY-subFace.Metrics().Height.Ceil()-scale(8), pal.textPrimary, 1)
		}

		// Three buttons: Start/Pause, Reset, Back to Clock
		gap := scale(10)
		b1W := scale(138)
		b2W := scale(86)
		b3W := scale(102)
		totalW := b1W + b2W + b3W + 2*gap
		bx := (w - totalW) / 2

		startLabel := "开始专注"
		if pomo.Phase == PhaseBreak {
			startLabel = "开始休息"
		}
		if pomo.Running {
			startLabel = "暂停"
		}
		drawActionBtn(c, btnFace, bx, btnY, b1W, btnH, scale(12), startLabel, true, pal)
		layout.ActionHits = append(layout.ActionHits, HitRegion{Action: "pomo:toggle", Rect: image.Rect(bx, btnY, bx+b1W, btnY+btnH)})

		bx2 := bx + b1W + gap
		drawActionBtn(c, btnFace, bx2, btnY, b2W, btnH, scale(12), "重置", false, pal)
		layout.ActionHits = append(layout.ActionHits, HitRegion{Action: "pomo:reset", Rect: image.Rect(bx2, btnY, bx2+b2W, btnY+btnH)})

		bx3 := bx2 + b2W + gap
		drawActionBtn(c, btnFace, bx3, btnY, b3W, btnH, scale(12), "切时钟", false, pal)
		layout.ActionHits = append(layout.ActionHits, HitRegion{Action: "mode:clock", Rect: image.Rect(bx3, btnY, bx3+b3W, btnY+btnH)})
	}

	if showMenu {
		layout.SettingsHits, layout.PanelRect = drawClockSettings(c, fb, w, h, scale, store)
	}
	return layout
}

func drawFlipCard(c *ui.Canvas, fb *ui.FontBook, x, y, w, h int, digits string, pal clockPalette) {
	rad := max(14, min(w, h)/12)
	shadowOff := max(4, min(w, h)/48)

	// Card drop shadow & body
	c.FillRoundedRect(x, y+shadowOff, w, h, rad, pal.cardShadow)
	c.StrokeRoundedRect(x, y, w, h, rad, 3, pal.cardBorder, pal.cardFill)

	// Big bold digits centered in card (auto-fit width & height)
	fontPx := int(float64(h) * 0.68)
	face := ui.MustFace(fb, ui.FontSans, fontPx)
	for fontPx > 48 && ui.MeasureString(face, digits) > int(float64(w)*0.84) {
		fontPx -= 8
		face = ui.MustFace(fb, ui.FontSans, fontPx)
	}
	dw := ui.MeasureString(face, digits)
	asc := face.Metrics().Ascent.Ceil()
	// Center visually using ascent (numeric glyphs sit on baseline with no descenders)
	dx := x + (w-dw)/2
	dy := y + (h-asc)/2 - face.Metrics().Descent.Ceil()/3
	c.DrawText(face, digits, dx, dy, pal.digitColor, 3)

	// Classic mechanical split-flap horizontal seam + left/right hinges
	midY := y + h/2
	seamH := max(3, h/110)
	c.FillRect(x+4, midY-seamH/2, w-8, seamH, pal.splitLine)

	hingeW := max(8, w/34)
	hingeH := max(22, h/10)
	c.FillRoundedRect(x+6, midY-hingeH/2, hingeW, hingeH, 3, pal.hingeColor)
	c.FillRoundedRect(x+w-6-hingeW, midY-hingeH/2, hingeW, hingeH, 3, pal.hingeColor)
}

func drawActionBtn(c *ui.Canvas, face font.Face, x, y, w, h, rad int, label string, primary bool, pal clockPalette) {
	fill := pal.btnSecFill
	fg := pal.btnSecText
	if primary {
		fill = pal.btnFill
		fg = pal.btnText
	}
	c.StrokeRoundedRect(x, y, w, h, rad, 2, pal.btnBorder, fill)
	tw := ui.MeasureString(face, label)
	c.DrawText(face, label, x+(w-tw)/2, y+(h-face.Metrics().Height.Ceil())/2, fg, 1)
}

func drawClockSettings(c *ui.Canvas, fb *ui.FontBook, w, h int, scale func(int) int, store *ClockStore) ([]HitRegion, image.Rectangle) {
	panelW := min(int(float64(w)*0.84), scale(400))
	pad := scale(20)
	btnH := scale(36)
	gap := scale(9)
	radius := scale(18)

	type rowItem struct {
		label  string
		action string
		active bool
	}
	type rowDef struct {
		title string
		items []rowItem
	}

	rows := []rowDef{
		{
			title: "显示模式",
			items: []rowItem{
				{"翻页时钟", "mode:clock", store.Mode() == ModeClock},
				{"番茄专注钟", "mode:pomodoro", store.Mode() == ModePomodoro},
			},
		},
		{
			title: "屏幕方向 / 配色主题",
			items: []rowItem{
				{"横屏摆件", "orient:landscape", store.Orientation() == OrientLandscape},
				{"竖屏摆件", "orient:portrait", store.Orientation() == OrientPortrait},
				{"浅纸白", "theme:light", store.Theme() == ThemeLight},
				{"极夜黑", "theme:dark", store.Theme() == ThemeDark},
			},
		},
		{
			title: "番茄钟时长预设",
			items: []rowItem{
				{"25 / 5 分钟", "preset:25", store.WorkMins() == 25},
				{"45 / 10 分钟", "preset:45", store.WorkMins() == 45},
			},
		},
	}

	titleFace := ui.MustFace(fb, ui.FontSans, scale(17))
	secFace := ui.MustFace(fb, ui.FontSans, scale(12))
	btnFace := ui.MustFace(fb, ui.FontSans, scale(12))

	cw := panelW - 2*pad
	totalH := pad + titleFace.Metrics().Height.Ceil() + scale(14)
	for range rows {
		totalH += secFace.Metrics().Height.Ceil() + scale(6) + btnH + gap
	}
	totalH += scale(6) + btnH + pad

	px := (w - panelW) / 2
	py := (h - totalH) / 2

	c.FillRoundedRect(px, py+scale(6), panelW, totalH, radius, 0x88)
	c.StrokeRoundedRect(px, py, panelW, totalH, radius, 3, 0x00, 0xFF)

	cx := px + pad
	cy := py + pad

	c.DrawText(titleFace, "墨水时钟 · 设置", cx, cy, 0x00, 2)
	cy += titleFace.Metrics().Height.Ceil() + scale(6)
	c.DrawHLine(cx, cy, cw, 2, 0xDD)
	cy += scale(8)

	var hits []HitRegion
	for _, r := range rows {
		c.DrawText(secFace, r.title, cx, cy, 0x55, 1)
		cy += secFace.Metrics().Height.Ceil() + scale(6)
		n := len(r.items)
		colGap := scale(8)
		colW := (cw - colGap*(n-1)) / n
		for i, item := range r.items {
			bx := cx + i*(colW+colGap)
			fill := uint8(0xFF)
			fg := uint8(0x00)
			if item.active {
				fill = 0x00
				fg = 0xFF
			}
			c.StrokeRoundedRect(bx, cy, colW, btnH, scale(10), 2, 0x00, fill)
			tw := ui.MeasureString(btnFace, item.label)
			c.DrawText(btnFace, item.label, bx+(colW-tw)/2, cy+(btnH-btnFace.Metrics().Height.Ceil())/2, fg, 1)
			hits = append(hits, HitRegion{Action: item.action, Rect: image.Rect(bx, cy, bx+colW, cy+btnH)})
		}
		cy += btnH + gap
	}

	cy += scale(6)
	actGap := scale(10)
	actW := (cw - actGap) / 2
	bottom := []rowItem{
		{"返回时钟", "close_menu", false},
		{"退出回书架", "exit", false},
	}
	for i, act := range bottom {
		bx := cx + i*(actW+actGap)
		c.StrokeRoundedRect(bx, cy, actW, btnH, scale(10), 2, 0x88, 0xEE)
		tw := ui.MeasureString(btnFace, act.label)
		c.DrawText(btnFace, act.label, bx+(actW-tw)/2, cy+(btnH-btnFace.Metrics().Height.Ceil())/2, 0x00, 1)
		hits = append(hits, HitRegion{Action: act.action, Rect: image.Rect(bx, cy, bx+actW, cy+btnH)})
	}

	return hits, image.Rect(px, py, px+panelW, py+totalH)
}

// RenderCoverIcon draws a crisp phone-app-style split-flap clock cover for "墨水时钟".
func RenderCoverIcon(fb *ui.FontBook, w, h int) *ui.Canvas {
	const (
		bgCanvas   uint8 = 0xF4
		cardBorder uint8 = 0xC8
		shadowGray uint8 = 0xC4
		iconDark   uint8 = 0x16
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
	c.FillRoundedRect(iconX, iconY, iconSz, iconSz, iconRad, iconDark)

	// Inner white split-flap card displaying "09"
	pad := iconSz * 16 / 100
	fx, fy := iconX+pad, iconY+pad
	fw, fh := iconSz-2*pad, iconSz-2*pad
	c.FillRoundedRect(fx, fy, fw, fh, iconRad/2, 0xFF)

	numFace := ui.MustFace(fb, ui.FontSans, fh*66/100)
	num := "09"
	nw := ui.MeasureString(numFace, num)
	asc := numFace.Metrics().Ascent.Ceil()
	c.DrawText(numFace, num, fx+(fw-nw)/2, fy+(fh-asc)/2-numFace.Metrics().Descent.Ceil()/3, iconDark, 3)

	// Classic horizontal split-flap seam
	midY := fy + fh/2
	seamH := max(4, fh/32)
	c.FillRect(fx, midY-seamH/2, fw, seamH, iconDark)

	titleFace := ui.MustFace(fb, ui.FontSans, w*64/600)
	title := "墨水时钟"
	tw := ui.MeasureString(titleFace, title)
	titleY := iconY + iconSz + h*78/900
	c.DrawText(titleFace, title, cx-tw/2, titleY, titleBlack, max(1, w/300))

	subFace := ui.MustFace(fb, ui.FontSans, w*24/600)
	sub := "INK CLOCK"
	sw := ui.MeasureString(subFace, sub)
	subY := titleY + titleFace.Metrics().Height.Ceil() + h*22/900
	c.DrawText(subFace, sub, cx-sw/2, subY, subGray, 1)

	return c
}
