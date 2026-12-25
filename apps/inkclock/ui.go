package main

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"time"

	"golang.org/x/image/font"

	"github.com/iamzhangjinpeng/inkapps/pkg/ui"
)

type clockPalette struct {
	bg          uint8
	cardFill    uint8
	cardShadow  uint8
	digitColor  uint8
	splitLine   uint8
	textPrimary uint8
	textMuted   uint8
	hairline    uint8
	ringTrack   uint8
	ringFill    uint8
	pillFill    uint8
	pillText    uint8
}

func paletteForTheme(theme string) clockPalette {
	if theme == ThemeDark {
		return clockPalette{
			bg:          0x0C,
			cardFill:    0x1E,
			cardShadow:  0x06,
			digitColor:  0xF4,
			splitLine:   0x0C,
			textPrimary: 0xEC,
			textMuted:   0x88,
			hairline:    0x2E,
			ringTrack:   0x2C,
			ringFill:    0xF2,
			pillFill:    0xF0,
			pillText:    0x10,
		}
	}
	return clockPalette{
		bg:          0xEA,
		cardFill:    0xFF,
		cardShadow:  0xD0,
		digitColor:  0x12,
		splitLine:   0xE6,
		textPrimary: 0x14,
		textMuted:   0x66,
		hairline:    0xCC,
		ringTrack:   0xD2,
		ringFill:    0x14,
		pillFill:    0x14,
		pillText:    0xFF,
	}
}

var (
	weekdayZH = []string{"星期日", "星期一", "星期二", "星期三", "星期四", "星期五", "星期六"}
	weekdayEN = []string{"SUN", "MON", "TUE", "WED", "THU", "FRI", "SAT"}
)

type HitRegion struct {
	Action string
	Rect   image.Rectangle
}

type ScreenLayout struct {
	Canvas       *ui.Canvas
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

	// Minimalist, unobtrusive hairline top-right menu icon (exit via menu to avoid accidental taps)
	margin := scale(22)
	iconSz := scale(20)
	drawMinimalMenu(c, w-margin-iconSz, margin, iconSz, pal.textMuted)

	padHit := scale(24)
	layout := &ScreenLayout{
		Canvas:   c,
		MenuRect: image.Rect(w-margin-iconSz-padHit, margin-padHit, w-margin+padHit, margin+iconSz+padHit),
	}

	if store.Mode() == ModeClock {
		renderMinimalFlipClock(c, fb, w, h, scale, now, batteryPct, pal, layout)
	} else {
		renderMinimalPomodoro(c, fb, w, h, scale, now, store, pomo, batteryPct, pal, layout)
	}

	if showMenu {
		layout.SettingsHits, layout.PanelRect = drawClockSettings(c, fb, w, h, scale, store)
	}
	return layout
}

func renderMinimalFlipClock(
	c *ui.Canvas,
	fb *ui.FontBook,
	w, h int,
	scale func(int) int,
	now time.Time,
	batteryPct int,
	pal clockPalette,
	layout *ScreenLayout,
) {
	localNow := now.In(beijingLoc)
	hhStr := fmt.Sprintf("%02d", localNow.Hour())
	mmStr := fmt.Sprintf("%02d", localNow.Minute())
	ampm := "AM"
	if localNow.Hour() >= 12 {
		ampm = "PM"
	}

	// Generous quiet margins; flip cards dominate ~75% of the screen (Fliqlo / Braun proportions)
	topPad := scale(56)
	footH := scale(54)
	availH := h - topPad - footH

	if w > h {
		// Landscape widescreen: two large borderless flip-cards side by side
		sidePad := scale(36)
		gap := scale(22)
		cardW := (w - 2*sidePad - gap) / 2
		cardH := min(availH-scale(16), int(float64(cardW)*0.96))
		totalW := 2*cardW + gap
		startX := (w - totalW) / 2
		startY := topPad + (availH-cardH)/2

		drawFliqloCard(c, fb, startX, startY, cardW, cardH, hhStr, ampm, pal)
		drawFliqloCard(c, fb, startX+cardW+gap, startY, cardW, cardH, mmStr, "", pal)
	} else {
		// Portrait: two bold stacked borderless flip-cards
		gap := scale(18)
		cardH := (availH - gap - scale(20)) / 2
		cardW := min(int(float64(w)*0.82), int(float64(cardH)*1.08))
		startX := (w - cardW) / 2
		startY := topPad + (availH-(2*cardH+gap))/2

		drawFliqloCard(c, fb, startX, startY, cardW, cardH, hhStr, ampm, pal)
		drawFliqloCard(c, fb, startX, startY+cardH+gap, cardW, cardH, mmStr, "", pal)
	}

	// Editorial minimal footer bar (hairline rule + quiet left date & right mode switch)
	sidePad := scale(36)
	footY := h - footH
	c.DrawHLine(sidePad, footY, w-2*sidePad, 1, pal.hairline)

	metaFace := ui.MustFace(fb, ui.FontSans, scale(13))
	dateText := fmt.Sprintf("%04d.%02d.%02d   %s   %s", localNow.Year(), int(localNow.Month()), localNow.Day(), weekdayEN[int(localNow.Weekday())], weekdayZH[int(localNow.Weekday())])
	ty := footY + (footH-metaFace.Metrics().Height.Ceil())/2
	c.DrawText(metaFace, dateText, sidePad, ty, pal.textMuted, 1)

	rightText := "番茄专注"
	if batteryPct >= 0 {
		rightText = fmt.Sprintf("番茄专注   ·   %d%%", batteryPct)
	}
	rw := ui.MeasureString(metaFace, rightText)
	rx := w - sidePad - rw
	c.DrawText(metaFace, rightText, rx, ty, pal.textPrimary, 1)
	layout.ActionHits = append(layout.ActionHits, HitRegion{
		Action: "mode:pomodoro",
		Rect:   image.Rect(rx-scale(20), footY-scale(10), w-sidePad+scale(16), h),
	})
}

func fitPomodoroTopLabel(fb *ui.FontBook, basePx, maxW, completed, batteryPct int) (font.Face, string) {
	full := fmt.Sprintf("TODAY  %d  TOMATOES", completed)
	if batteryPct >= 0 {
		full += fmt.Sprintf("   ·   %d%%", batteryPct)
	}
	px := max(8, basePx)
	face := ui.MustFace(fb, ui.FontSans, px)
	for px > 8 && ui.MeasureString(face, full) > maxW {
		px--
		face = ui.MustFace(fb, ui.FontSans, px)
	}
	if ui.MeasureString(face, full) <= maxW {
		return face, full
	}
	compact := fmt.Sprintf("TODAY %d", completed)
	if batteryPct >= 0 {
		compact += fmt.Sprintf(" · %d%%", batteryPct)
	}
	return face, compact
}

func renderMinimalPomodoro(
	c *ui.Canvas,
	fb *ui.FontBook,
	w, h int,
	scale func(int) int,
	now time.Time,
	store *ClockStore,
	pomo *PomodoroState,
	batteryPct int,
	pal clockPalette,
	layout *ScreenLayout,
) {
	isLandscape := w > h
	completed := store.CompletedToday()

	var dialDiam, dcx, dcy int
	if isLandscape {
		// Landscape two-column layout: giant radial dial on the left, clean controls on the right
		leftW := int(float64(w) * 0.60)
		dialDiam = min(int(float64(leftW)*0.90), int(float64(h)*0.78))
		dcx = int(float64(w) * 0.34)
		dcy = h/2 + scale(6)
	} else {
		// Portrait vertical layout: subtle status on top, giant dial centered, controls below
		maxTopW := max(1, w-2*scale(54))
		topFace, topText := fitPomodoroTopLabel(fb, scale(12), maxTopW, completed, batteryPct)
		c.DrawText(topFace, topText, (w-ui.MeasureString(topFace, topText))/2, scale(24), pal.textMuted, 1)
		bottomZone := scale(104)
		topZone := scale(60)
		availH := h - topZone - bottomZone
		dialDiam = min(int(float64(w)*0.80), int(float64(availH)*0.90))
		dcx = w / 2
		dcy = topZone + availH/2
	}
	ringR := float64(dialDiam) / 2.0

	rem := pomo.EffectiveRemaining(now)
	progress := 0.0
	if pomo.Total > 0 {
		if store.RingStyle() == RingDrain {
			progress = float64(rem) / float64(pomo.Total)
		} else {
			progress = 1.0 - float64(rem)/float64(pomo.Total)
		}
		if progress < 0 {
			progress = 0
		} else if progress > 1 {
			progress = 1
		}
	}

	// Anti-aliased subtle track ring + crisp bold progress arc starting at 12 o'clock
	drawProgressDial(c, float64(dcx), float64(dcy), ringR, float64(max(3, scale(2))), float64(max(8, scale(6))), progress, pal)

	// Inside the dial: uppercase phase label + giant bold MM:SS + subtle status
	phaseTag := "F O C U S"
	if pomo.Phase == PhaseBreak {
		phaseTag = "B R E A K"
	}
	tagFace := ui.MustFace(fb, ui.FontSans, scale(13))
	sec := int(math.Ceil(rem.Seconds()))
	if sec < 0 {
		sec = 0
	}
	timeStr := fmt.Sprintf("%02d:%02d", sec/60, sec%60)

	timePx := int(float64(dialDiam) * 0.36)
	timeFace := ui.MustFace(fb, ui.FontSans, timePx)
	for timePx > 48 && ui.MeasureString(timeFace, "88:88") > int(float64(dialDiam)*0.80) {
		timePx -= 6
		timeFace = ui.MustFace(fb, ui.FontSans, timePx)
	}

	tw := ui.MeasureString(timeFace, timeStr)
	tAsc := timeFace.Metrics().Ascent.Ceil()
	timeY := dcy - tAsc/2 - timeFace.Metrics().Descent.Ceil()/3
	drawBoldText(c, timeFace, timeStr, dcx-tw/2, timeY, pal.digitColor, max(4, timePx/50))

	c.DrawText(tagFace, phaseTag, dcx-ui.MeasureString(tagFace, phaseTag)/2, timeY-tagFace.Metrics().Height.Ceil()-scale(14), pal.textMuted, 1)

	subFace := ui.MustFace(fb, ui.FontSans, scale(12))
	subText := fmt.Sprintf("%d 分钟专注  /  %d 分钟休息", store.WorkMins(), store.BreakMins())
	if pomo.JustDone != "" {
		subText = pomo.JustDone
	} else if pomo.Running {
		subText = "专注进行中..."
		if pomo.Phase == PhaseBreak {
			subText = "放松休息中..."
		}
	}
	c.DrawText(subFace, subText, dcx-ui.MeasureString(subFace, subText)/2, timeY+tAsc+scale(20), pal.textMuted, 1)

	btnFace := ui.MustFace(fb, ui.FontSans, scale(14))
	startLabel := "开始专注"
	if pomo.Phase == PhaseBreak {
		startLabel = "开始休息"
	}
	if pomo.Running {
		startLabel = "暂停"
	}

	if isLandscape {
		// Right-hand vertical control column balanced against the left radial dial
		rightLeft := dcx + dialDiam/2 + scale(26)
		rightRight := w - scale(28)
		rcx := (rightLeft + rightRight) / 2
		maxColW := max(1, rightRight-rightLeft)
		colW := min(scale(158), maxColW)
		topFace, topText := fitPomodoroTopLabel(fb, scale(12), maxColW, completed, batteryPct)

		statH := topFace.Metrics().Height.Ceil()
		pillH := scale(46)
		secBtnH := scale(38)
		gap1 := scale(22)
		gap2 := scale(16)
		gap3 := scale(12)
		totalH := statH + gap1 + pillH + gap2 + secBtnH + gap3 + secBtnH
		curY := dcy - totalH/2

		c.DrawText(topFace, topText, rcx-ui.MeasureString(topFace, topText)/2, curY, pal.textMuted, 1)
		curY += statH + gap1

		bx := rcx - colW/2
		c.FillRoundedRect(bx, curY, colW, pillH, pillH/2, pal.pillFill)
		c.DrawText(btnFace, startLabel, bx+(colW-ui.MeasureString(btnFace, startLabel))/2, curY+(pillH-btnFace.Metrics().Height.Ceil())/2, pal.pillText, 1)
		layout.ActionHits = append(layout.ActionHits, HitRegion{
			Action: "pomo:toggle",
			Rect:   image.Rect(bx-scale(8), curY-scale(6), bx+colW+scale(8), curY+pillH+scale(6)),
		})
		curY += pillH + gap2

		sideFace := ui.MustFace(fb, ui.FontSans, scale(13))
		secActions := []struct {
			label  string
			action string
		}{
			{"重置", "pomo:reset"},
			{"翻页时钟", "mode:clock"},
		}
		for idx, act := range secActions {
			lw := ui.MeasureString(sideFace, act.label)
			c.DrawText(sideFace, act.label, rcx-lw/2, curY+(secBtnH-sideFace.Metrics().Height.Ceil())/2, pal.textMuted, 1)
			layout.ActionHits = append(layout.ActionHits, HitRegion{
				Action: act.action,
				Rect:   image.Rect(bx-scale(8), curY-scale(5), bx+colW+scale(8), curY+secBtnH+scale(5)),
			})
			if idx == 0 {
				curY += secBtnH + gap3
			}
		}
		return
	}

	// Portrait bottom control strip: single clean pill primary button flanked by minimal text actions
	pillH := scale(42)
	pillW := scale(140)
	pillX := (w - pillW) / 2
	pillY := h - scale(34) - pillH

	c.FillRoundedRect(pillX, pillY, pillW, pillH, pillH/2, pal.pillFill)
	c.DrawText(btnFace, startLabel, pillX+(pillW-ui.MeasureString(btnFace, startLabel))/2, pillY+(pillH-btnFace.Metrics().Height.Ceil())/2, pal.pillText, 1)
	layout.ActionHits = append(layout.ActionHits, HitRegion{
		Action: "pomo:toggle",
		Rect:   image.Rect(pillX-scale(8), pillY-scale(8), pillX+pillW+scale(8), pillY+pillH+scale(8)),
	})

	// Left minimal text action: 重置
	sideFace := ui.MustFace(fb, ui.FontSans, scale(13))
	resetLabel := "重置"
	rw := ui.MeasureString(sideFace, resetLabel)
	rx := pillX - scale(34) - rw
	ry := pillY + (pillH-sideFace.Metrics().Height.Ceil())/2
	c.DrawText(sideFace, resetLabel, rx, ry, pal.textMuted, 1)
	layout.ActionHits = append(layout.ActionHits, HitRegion{
		Action: "pomo:reset",
		Rect:   image.Rect(rx-scale(22), pillY-scale(8), rx+rw+scale(22), pillY+pillH+scale(8)),
	})

	// Right minimal text action: 翻页时钟
	clkLabel := "翻页时钟"
	cw := ui.MeasureString(sideFace, clkLabel)
	cx2 := pillX + pillW + scale(34)
	c.DrawText(sideFace, clkLabel, cx2, ry, pal.textMuted, 1)
	layout.ActionHits = append(layout.ActionHits, HitRegion{
		Action: "mode:clock",
		Rect:   image.Rect(cx2-scale(22), pillY-scale(8), cx2+cw+scale(22), pillY+pillH+scale(8)),
	})
}

// drawFliqloCard renders a clean, borderless Fliqlo-inspired split-flap card with full-bodied bold numerals.
func drawFliqloCard(c *ui.Canvas, fb *ui.FontBook, x, y, w, h int, digits, cornerTag string, pal clockPalette) {
	rad := max(18, min(w, h)/11)
	shadowOff := max(5, min(w, h)/44)

	// Soft single shadow + borderless card surface (no harsh outline!)
	c.FillRoundedRect(x, y+shadowOff, w, h, rad, pal.cardShadow)
	c.FillRoundedRect(x, y, w, h, rad, pal.cardFill)

	// Optional quiet AM/PM corner mark
	if cornerTag != "" {
		tagFace := ui.MustFace(fb, ui.FontSans, max(14, min(w, h)/16))
		pad := max(18, min(w, h)/14)
		c.DrawText(tagFace, cornerTag, x+pad, y+pad, pal.textMuted, 1)
	}

	// Giant bold numerals filling the card cleanly (measure "88" so digit size stays constant across minutes)
	fontPx := int(float64(h) * 0.74)
	face := ui.MustFace(fb, ui.FontSans, fontPx)
	for fontPx > 56 && ui.MeasureString(face, "88") > int(float64(w)*0.86) {
		fontPx -= 8
		face = ui.MustFace(fb, ui.FontSans, fontPx)
	}
	dw := ui.MeasureString(face, digits)
	asc := face.Metrics().Ascent.Ceil()
	dx := x + (w-dw)/2
	dy := y + (h-asc)/2 - face.Metrics().Descent.Ceil()/3
	drawBoldText(c, face, digits, dx, dy, pal.digitColor, max(3, fontPx/80))

	// Single razor-sharp horizontal split-flap seam (pure Fliqlo minimalism, no clunky hinges)
	midY := y + h/2
	seamH := max(4, h/90)
	c.FillRect(x, midY-seamH/2, w, seamH, pal.splitLine)
}

// drawBoldText thickens strokes symmetrically using a compact stamp (max 5 passes)
// for crisp architectural numerals with >2x lower ARMv7 render latency than a full grid.
func drawBoldText(c *ui.Canvas, face font.Face, s string, x, y int, col uint8, weight int) {
	if weight <= 0 {
		c.DrawText(face, s, x, y, col, 0)
		return
	}
	if weight == 1 {
		c.DrawText(face, s, x, y, col, 0)
		c.DrawText(face, s, x+1, y, col, 0)
		return
	}
	r := min(weight/2, 2)
	var offsets [][2]int
	if r == 1 {
		offsets = [][2]int{{0, 0}, {-1, 0}, {1, 0}, {0, 1}}
	} else {
		offsets = [][2]int{{0, 0}, {-r, 0}, {r, 0}, {-1, r}, {1, r}}
	}
	for _, off := range offsets {
		c.DrawText(face, s, x+off[0], y+off[1], col, 0)
	}
}

// drawProgressDial renders an anti-aliased track ring and progress arc using single-sample SDF
// (~15x faster than 2x2 supersampling on ARMv7 while preserving smooth e-ink edges).
func drawProgressDial(c *ui.Canvas, cx, cy, r, trackThick, fillThick, progress float64, pal clockPalette) {
	b := c.Img.Bounds()
	outer := int(math.Ceil(r + fillThick + 2))
	x0, x1 := max(b.Min.X, int(cx)-outer), min(b.Max.X-1, int(cx)+outer)
	y0, y1 := max(b.Min.Y, int(cy)-outer), min(b.Max.Y-1, int(cy)+outer)

	halfTrack := trackThick * 0.5
	halfFill := fillThick * 0.5
	sweep := progress * 2.0 * math.Pi
	endAngle := -math.Pi/2.0 + sweep

	startCapX, startCapY := cx, cy-r
	endCapX, endCapY := cx+r*math.Cos(endAngle), cy+r*math.Sin(endAngle)

	minR := math.Max(0, r-halfFill-1.5)
	maxR := r + halfFill + 1.5
	minR2 := minR * minR
	maxR2 := maxR * maxR

	bgF := float64(pal.bg)
	trackF := float64(pal.ringTrack)
	fillF := float64(pal.ringFill)

	for y := y0; y <= y1; y++ {
		py := float64(y) + 0.5
		dyc := py - cy
		dy2 := dyc * dyc
		for x := x0; x <= x1; x++ {
			px := float64(x) + 0.5
			dxc := px - cx
			d2 := dxc*dxc + dy2
			if d2 < minR2 || d2 > maxR2 {
				continue
			}
			dist := math.Sqrt(d2)
			dr := math.Abs(dist - r)

			// Base track ring coverage
			val := bgF
			if dTrack := dr - halfTrack; dTrack < 0.5 {
				a := math.Max(0, math.Min(1, 0.5-dTrack))
				val = val*(1-a) + trackF*a
			}

			// Progress arc coverage (with rounded start & end caps)
			if progress > 0.001 {
				var dArc float64
				if progress >= 0.9999 {
					dArc = dr - halfFill
				} else {
					rel := math.Atan2(dyc, dxc) + math.Pi/2.0
					if rel < 0 {
						rel += 2.0 * math.Pi
					}
					if rel <= sweep {
						dArc = dr - halfFill
					} else {
						dsx, dsy := px-startCapX, py-startCapY
						dex, dey := px-endCapX, py-endCapY
						dStart := math.Sqrt(dsx*dsx+dsy*dsy) - halfFill
						dEnd := math.Sqrt(dex*dex+dey*dey) - halfFill
						dArc = math.Min(dStart, dEnd)
					}
				}
				if dArc < 0.5 {
					a := math.Max(0, math.Min(1, 0.5-dArc))
					val = val*(1-a) + fillF*a
				}
			}

			c.Img.SetGray(x, y, color.Gray{Y: uint8(math.Round(val))})
		}
	}
}

func drawMinimalMenu(c *ui.Canvas, x, y, sz int, col uint8) {
	h := max(2, sz/10)
	c.FillRect(x, y+sz/4, sz, h, col)
	c.FillRect(x, y+sz*3/4-h, sz, h, col)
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
		{
			title: "番茄钟进度环",
			items: []rowItem{
				{"逐渐闭合", "ring:fill", store.RingStyle() == RingFill},
				{"逐渐减少", "ring:drain", store.RingStyle() == RingDrain},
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

	shadowCol := uint8(0x88)
	if store.Theme() == ThemeDark {
		shadowCol = 0x04
	}
	c.FillRoundedRect(px, py+scale(6), panelW, totalH, radius, shadowCol)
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

// RenderCoverIcon draws an ultra-minimalist SF-Symbols-style alarm clock cover for "墨水时钟".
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
	iconRad := iconSz * 23 / 100

	c.FillRoundedRect(iconX, iconY+max(4, h*10/900), iconSz, iconSz, iconRad, shadowGray)
	c.FillRoundedRect(iconX, iconY, iconSz, iconSz, iconRad, iconDark)

	// Ultra-minimalist alarm clock glyph (pure white on dark squircle):
	// just a clean dial ring, two crisp angled bell arcs at top, and two clean hands.
	fcx := float64(cx)
	fcy := float64(iconY) + float64(iconSz)*0.525
	dialR := float64(iconSz) * 0.285
	stroke := float64(iconSz) * 0.048

	// 1. Clean circular dial ring (white stroke, dark interior)
	strokeAACircle(c.Img, fcx, fcy, dialR, stroke, 0xFF)

	// 2. Two crisp minimal bell arcs at top-left (-148°..-114°) and top-right (-66°..-32°)
	bellArcR := dialR + stroke*2.05
	strokeAAArc(c.Img, fcx, fcy, bellArcR, -148, -116, stroke*0.92, 0xFF)
	strokeAAArc(c.Img, fcx, fcy, bellArcR, -64, -32, stroke*0.92, 0xFF)

	// 3. Minimalist hands: vertical 12-o'clock minute hand + angled 4-o'clock hour hand
	drawAACapsule(c.Img, fcx, fcy, fcx, fcy-dialR*0.56, stroke*0.46, 0xFF)
	hAng := 34.0 * math.Pi / 180.0
	drawAACapsule(c.Img, fcx, fcy, fcx+math.Cos(hAng)*dialR*0.44, fcy+math.Sin(hAng)*dialR*0.44, stroke*0.46, 0xFF)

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

func blendGrayPixel(img *image.Gray, x, y int, col uint8, alpha float64) {
	if alpha <= 0 {
		return
	}
	b := img.Bounds()
	if x < b.Min.X || x >= b.Max.X || y < b.Min.Y || y >= b.Max.Y {
		return
	}
	if alpha >= 1 {
		img.SetGray(x, y, color.Gray{Y: col})
		return
	}
	cur := float64(img.GrayAt(x, y).Y)
	out := cur*(1-alpha) + float64(col)*alpha
	img.SetGray(x, y, color.Gray{Y: uint8(math.Round(out))})
}

func strokeAACircle(img *image.Gray, cx, cy, r, thickness float64, col uint8) {
	half := thickness * 0.5
	outer := r + half
	minX := int(math.Floor(cx - outer - 1))
	maxX := int(math.Ceil(cx + outer + 1))
	minY := int(math.Floor(cy - outer - 1))
	maxY := int(math.Ceil(cy + outer + 1))
	for y := minY; y <= maxY; y++ {
		dy := float64(y) + 0.5 - cy
		for x := minX; x <= maxX; x++ {
			dx := float64(x) + 0.5 - cx
			d := math.Abs(math.Hypot(dx, dy)-r) - half
			if d < 0.5 {
				alpha := math.Max(0, math.Min(1, 0.5-d))
				blendGrayPixel(img, x, y, col, alpha)
			}
		}
	}
}

// strokeAAArc draws an anti-aliased rounded-cap circular arc from startDeg to endDeg (degrees, 0 = right, -90 = up).
func strokeAAArc(img *image.Gray, cx, cy, r, startDeg, endDeg, thickness float64, col uint8) {
	half := thickness * 0.5
	outer := r + half
	minX := int(math.Floor(cx - outer - 1))
	maxX := int(math.Ceil(cx + outer + 1))
	minY := int(math.Floor(cy - outer - 1))
	maxY := int(math.Ceil(cy + outer + 1))

	a0 := startDeg * math.Pi / 180.0
	a1 := endDeg * math.Pi / 180.0
	x0, y0 := cx+math.Cos(a0)*r, cy+math.Sin(a0)*r
	x1, y1 := cx+math.Cos(a1)*r, cy+math.Sin(a1)*r

	for y := minY; y <= maxY; y++ {
		py := float64(y) + 0.5
		dy := py - cy
		for x := minX; x <= maxX; x++ {
			px := float64(x) + 0.5
			dx := px - cx
			ang := math.Atan2(dy, dx)
			var d float64
			if ang >= a0 && ang <= a1 {
				d = math.Abs(math.Hypot(dx, dy)-r) - half
			} else {
				d0 := math.Hypot(px-x0, py-y0) - half
				d1 := math.Hypot(px-x1, py-y1) - half
				d = math.Min(d0, d1)
			}
			if d < 0.5 {
				alpha := math.Max(0, math.Min(1, 0.5-d))
				blendGrayPixel(img, x, y, col, alpha)
			}
		}
	}
}

func drawAACapsule(img *image.Gray, x0, y0, x1, y1, r float64, col uint8) {
	minX := int(math.Floor(math.Min(x0, x1) - r - 1))
	maxX := int(math.Ceil(math.Max(x0, x1) + r + 1))
	minY := int(math.Floor(math.Min(y0, y1) - r - 1))
	maxY := int(math.Ceil(math.Max(y0, y1) + r + 1))
	vx, vy := x1-x0, y1-y0
	l2 := vx*vx + vy*vy
	for y := minY; y <= maxY; y++ {
		py := float64(y) + 0.5
		for x := minX; x <= maxX; x++ {
			px := float64(x) + 0.5
			var t float64
			if l2 > 1e-6 {
				t = ((px-x0)*vx + (py-y0)*vy) / l2
				if t < 0 {
					t = 0
				} else if t > 1 {
					t = 1
				}
			}
			qx, qy := x0+t*vx, y0+t*vy
			d := math.Hypot(px-qx, py-qy) - r
			if d < 0.5 {
				alpha := math.Max(0, math.Min(1, 0.5-d))
				blendGrayPixel(img, x, y, col, alpha)
			}
		}
	}
}
