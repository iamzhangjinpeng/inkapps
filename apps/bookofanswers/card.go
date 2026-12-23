package main

import (
	"fmt"
	"image"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/image/font"

	"github.com/iamzhangjinpeng/inkapps/pkg/ui"
)

// Grayscale palette matching bookofanswers.koplugin / yiyan.koplugin on 300ppi e-ink.
const (
	grayWhite        uint8 = 0xFF
	grayBlack        uint8 = 0x00
	grayBackdrop     uint8 = 0xEE
	grayShadowLight  uint8 = 0xCC
	grayShadowDark   uint8 = 0xBB
	grayLightBorder  uint8 = 0x99
	grayLightDivider uint8 = 0xDD
	grayLightMuted   uint8 = 0x66
	grayDarkBG       uint8 = 0x44
	grayDarkMuted    uint8 = 0xBB
	grayDarkDivider  uint8 = 0x77
	grayDarkBadge    uint8 = 0xEE
)

var (
	monthsAbbr = []string{"", "Jan.", "Feb.", "Mar.", "Apr.", "May", "Jun.", "Jul.", "Aug.", "Sep.", "Oct.", "Nov.", "Dec."}
	weekdaysZH = []string{"星期日", "星期一", "星期二", "星期三", "星期四", "星期五", "星期六"}
	weekdaysEN = []string{"SUN", "MON", "TUE", "WED", "THU", "FRI", "SAT"}
)

// HitRegion represents a clickable rectangle on screen.
type HitRegion struct {
	Action string
	Rect   image.Rectangle
}

// CardLayout holds the rendered canvas and interactive hit areas.
type CardLayout struct {
	Canvas       *ui.Canvas
	CardRect     image.Rectangle
	EmblemRect   image.Rectangle
	SettingsHits []HitRegion
}

// RenderCard draws either the White Date Card ("calendar") or Solid Dark Card ("dark"),
// optionally with the minimalist settings drawer overlaid.
func RenderCard(fb *ui.FontBook, w, h int, quote Quote, style string, now time.Time, showMenu bool, eng *QuoteEngine) *CardLayout {
	isDark := style == StyleDark
	scale := func(dp int) int {
		// Base reference: KPW4 1072px width (KOReader Screen:scaleBySize is ~2.2x on 300dpi)
		v := int(math.Round(float64(dp) * float64(w) / 480.0))
		if v < 1 && dp > 0 {
			return 1
		}
		return v
	}

	c := ui.NewCanvas(w, h, grayBackdrop)

	cardW := int(float64(w) * 0.84)
	targetH := int(float64(h) * 0.74)
	maxH := int(float64(h) * 0.88)

	padH := scale(36)
	padTop := scale(36)
	padBottom := scale(30)
	border := 2
	if isDark {
		border = 0
	}
	radius := scale(26)
	shadowH := scale(6)
	innerW := cardW - 2*padH - 2*border

	bgColor := grayWhite
	fgColor := grayBlack
	mutedColor := grayLightMuted
	dividerColor := grayLightDivider
	borderColor := grayLightBorder
	shadowColor := grayShadowLight
	if isDark {
		bgColor = grayDarkBG
		fgColor = grayWhite
		mutedColor = grayDarkMuted
		dividerColor = grayDarkDivider
		borderColor = grayDarkBG
		shadowColor = grayShadowDark
	}

	rawMain := quote.ZH
	if rawMain == "" {
		rawMain = quote.EN
	}
	mainText := rawMain
	if isDark {
		mainText = formatPoeticBody(rawMain)
	}
	subText := ""
	if quote.ZH != "" && quote.EN != "" {
		subText = quote.EN
	}
	sourceTitle := quote.Source
	if sourceTitle == "" {
		sourceTitle = "答案之书"
	}
	attribution := attributionLabel(quote.Kind)
	hintText := "轻触翻下一张 · 点空白退出 · 点右上星标设置"

	// Choose body font size with automatic shrink for long excerpts.
	bodySizeDP := 21
	if utf8.RuneCountInString(rawMain) > 52 {
		bodySizeDP = 18
	}

	type metrics struct {
		bodyPx     int
		subPx      int
		attrPx     int
		headerH    int
		topDivH    int
		bodyH      int
		footerH    int
		mainLines  []string
		subLines   []string
		srcLines   []string
		srcPx      int
		hintPx     int
		gapAbove   int
		gapBelow   int
		totalCardH int
		vPadTop    int
		vPadBottom int
	}

	measureLayout := func(dpSize, vpTop, vpBot int) metrics {
		m := metrics{
			bodyPx:     scale(dpSize),
			subPx:      scale(13),
			attrPx:     scale(12),
			hintPx:     scale(11),
			vPadTop:    vpTop,
			vPadBottom: vpBot,
		}
		m.srcPx = scale(15)
		if utf8.RuneCountInString(sourceTitle) > 16 {
			m.srcPx = scale(13)
		}

		bodyFace := mustFace(fb, ui.FontSerif, m.bodyPx)
		subFace := mustFace(fb, ui.FontSerif, m.subPx)
		attrFace := mustFace(fb, ui.FontSans, m.attrPx)
		srcFace := mustFace(fb, ui.FontSans, m.srcPx)
		hintFace := mustFace(fb, ui.FontSans, m.hintPx)

		m.mainLines = ui.WrapText(bodyFace, mainText, innerW)
		lineSp := 1.45
		if isDark {
			lineSp = 1.55
		}
		m.bodyH = ui.MeasureWrappedHeight(bodyFace, m.mainLines, lineSp)

		if subText != "" {
			m.subLines = ui.WrapText(subFace, subText, innerW)
			m.bodyH += scale(16) + ui.MeasureWrappedHeight(subFace, m.subLines, 1.32)
		}
		if !isDark {
			m.bodyH += scale(22) + attrFace.Metrics().Height.Ceil()
		}

		emblemSz := scale(34)
		if isDark {
			hdrFace := mustFace(fb, ui.FontSans, scale(16))
			m.headerH = maxInt(emblemSz, hdrFace.Metrics().Height.Ceil())
			m.topDivH = 0
		} else {
			monFace := mustFace(fb, ui.FontSans, scale(38))
			m.headerH = maxInt(emblemSz, monFace.Metrics().Height.Ceil())
			m.topDivH = scale(16) + 2
		}

		footEmblemSz := scale(44)
		triW := scale(12)
		gapEmb := scale(16)
		gapTri := scale(12)
		footTextW := maxInt(100, innerW-footEmblemSz-gapEmb-triW-gapTri)
		m.srcLines = ui.WrapText(srcFace, sourceTitle, footTextW)
		srcH := ui.MeasureWrappedHeight(srcFace, m.srcLines, 1.15)
		hintH := hintFace.Metrics().Height.Ceil()
		footRowH := maxInt(footEmblemSz, srcH+scale(5)+hintH)
		m.footerH = 2 + scale(20) + footRowH

		minAbove := scale(34)
		if isDark {
			minAbove = scale(84)
		}
		minBelow := scale(32)

		natInner := m.headerH + m.topDivH + minAbove + m.bodyH + minBelow + m.footerH
		tgtInner := maxInt(0, targetH-vpTop-vpBot-2*border-shadowH)
		m.gapAbove = minAbove
		m.gapBelow = minBelow
		if natInner < tgtInner {
			extra := tgtInner - natInner
			if isDark {
				extraTop := int(float64(extra) * 0.62)
				m.gapAbove += extraTop
				m.gapBelow += extra - extraTop
			} else {
				extraTop := int(float64(extra) * 0.14)
				m.gapAbove += extraTop
				m.gapBelow += extra - extraTop
			}
		}

		m.totalCardH = vpTop + m.headerH + m.topDivH + m.gapAbove + m.bodyH + m.gapBelow + m.footerH + vpBot + 2*border
		return m
	}

	m := measureLayout(bodySizeDP, padTop, padBottom)
	if m.totalCardH+shadowH > maxH && bodySizeDP > 18 {
		m = measureLayout(18, scale(28), scale(24))
	}
	if m.totalCardH+shadowH > maxH {
		m = measureLayout(16, scale(22), scale(20))
	}

	cardX := (w - cardW) / 2
	cardY := (h - (m.totalCardH + shadowH)) / 2
	if cardY < scale(16) {
		cardY = scale(16)
	}

	// 1. Subtle bottom depth shadow lip + rounded card container
	if shadowH > 0 {
		c.FillRoundedRect(cardX, cardY+shadowH, cardW, m.totalCardH, radius, shadowColor)
	}
	c.StrokeRoundedRect(cardX, cardY, cardW, m.totalCardH, radius, border, borderColor, bgColor)

	innerX := cardX + border + padH
	curY := cardY + border + m.vPadTop

	// 2. Header row: date on left + 4-point star emblem on right
	emblemSz := scale(34)
	emblemX := innerX + innerW - emblemSz
	emblemY := curY
	if isDark {
		emblemY = curY + (m.headerH-emblemSz)/2
		hdrFace := mustFace(fb, ui.FontSans, scale(16))
		dateStr := fmt.Sprintf("%02d.%02d  /  %s", int(now.Month()), now.Day(), weekdaysEN[int(now.Weekday())])
		textY := curY + (m.headerH-hdrFace.Metrics().Height.Ceil())/2
		c.DrawText(hdrFace, dateStr, innerX, textY, fgColor, 1)
		drawTopEmblem(c, emblemX, emblemY, emblemSz, grayDarkBadge, grayDarkBG)
	} else {
		monFace := mustFace(fb, ui.FontSans, scale(38))
		dayFace := mustFace(fb, ui.FontSans, scale(19))
		wkFace := mustFace(fb, ui.FontSans, scale(14))

		monStr := monthsAbbr[int(now.Month())]
		monW := c.DrawText(monFace, monStr, innerX, curY, fgColor, 2)

		dayStr := fmt.Sprintf("%02d", now.Day())
		dayX := innerX + monW + scale(14)
		dayY := curY + scale(4)
		dayW := c.DrawText(dayFace, dayStr, dayX, dayY, fgColor, 2)

		wkStr := weekdaysZH[int(now.Weekday())]
		wkX := dayX + dayW + scale(8)
		wkY := dayY + (dayFace.Metrics().Height.Ceil()-wkFace.Metrics().Height.Ceil())/2
		c.DrawText(wkFace, wkStr, wkX, wkY, fgColor, 1)

		emblemY = curY + scale(4)
		drawTopEmblem(c, emblemX, emblemY, emblemSz, grayBlack, grayWhite)
	}

	// Generous tap hitbox around the top-right star emblem so fingers hit it effortlessly.
	emblemPad := scale(22)
	emblemHit := image.Rect(
		emblemX-emblemPad,
		emblemY-emblemPad,
		emblemX+emblemSz+emblemPad,
		emblemY+emblemSz+emblemPad,
	)

	curY += m.headerH
	if !isDark {
		curY += scale(16)
		c.DrawHLine(innerX, curY, innerW, 2, dividerColor)
		curY += 2
	}

	// 3. Body section
	curY += m.gapAbove
	bodyFace := mustFace(fb, ui.FontSerif, m.bodyPx)
	lineSp := 1.45
	if isDark {
		lineSp = 1.55
	}
	curY += c.DrawWrappedText(bodyFace, m.mainLines, innerX, curY, lineSp, fgColor, 0)

	if subText != "" {
		curY += scale(16)
		subFace := mustFace(fb, ui.FontSerif, m.subPx)
		curY += c.DrawWrappedText(subFace, m.subLines, innerX, curY, 1.32, mutedColor, 0)
	}
	if !isDark {
		curY += scale(22)
		attrFace := mustFace(fb, ui.FontSans, m.attrPx)
		c.DrawText(attrFace, attribution, innerX, curY, mutedColor, 0)
		curY += attrFace.Metrics().Height.Ceil()
	}

	// 4. Footer divider + emblem + source/hint + play-next triangle
	curY += m.gapBelow
	c.DrawHLine(innerX, curY, innerW, 2, dividerColor)
	curY += 2 + scale(20)

	footEmblemSz := scale(44)
	triW := scale(12)
	triH := scale(16)
	gapEmb := scale(16)

	srcFace := mustFace(fb, ui.FontSans, m.srcPx)
	hintFace := mustFace(fb, ui.FontSans, m.hintPx)
	srcH := ui.MeasureWrappedHeight(srcFace, m.srcLines, 1.15)
	hintH := hintFace.Metrics().Height.Ceil()
	textColH := srcH + scale(5) + hintH
	footRowH := maxInt(footEmblemSz, textColH)

	drawFooterEmblem(c, innerX, curY+(footRowH-footEmblemSz)/2, footEmblemSz, isDark)

	textX := innerX + footEmblemSz + gapEmb
	textY := curY + (footRowH-textColH)/2
	c.DrawWrappedText(srcFace, m.srcLines, textX, textY, 1.15, fgColor, 1)
	c.DrawText(hintFace, hintText, textX, textY+srcH+scale(5), mutedColor, 0)

	triX := innerX + innerW - triW
	triY := curY + (footRowH-triH)/2
	drawNextTriangle(c, triX, triY, triW, triH, fgColor)

	layout := &CardLayout{
		Canvas:     c,
		CardRect:   image.Rect(cardX, cardY, cardX+cardW, cardY+m.totalCardH),
		EmblemRect: emblemHit,
	}

	if showMenu && eng != nil {
		layout.SettingsHits = drawSettingsOverlay(c, fb, w, h, scale, eng)
	}
	return layout
}

func drawSettingsOverlay(c *ui.Canvas, fb *ui.FontBook, w, h int, scale func(int) int, eng *QuoteEngine) []HitRegion {
	panelW := int(float64(w) * 0.78)
	pad := scale(24)
	btnH := scale(42)
	gap := scale(12)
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

	rows := []rowDef{
		{
			title: "卡片样式",
			items: []rowItem{
				{"白底日期卡", "style:calendar", eng.CardStyle() == StyleCalendar},
				{"纯色深灰卡", "style:dark", eng.CardStyle() == StyleDark},
			},
		},
		{
			title: "抽卡模式",
			items: []rowItem{
				{"混合模式", "mode:mixed", eng.Mode() == ModeMixed},
				{"经典答案", "mode:classic", eng.Mode() == ModeClassic},
				{"摇滚歌词", "mode:rock", eng.Mode() == ModeRock},
			},
		},
		{
			title: "屏幕刷新",
			items: []rowItem{
				{"翻页全刷：开", "full:on", eng.FullRefresh()},
				{"翻页全刷：关", "full:off", !eng.FullRefresh()},
			},
		},
	}

	titleFace := mustFace(fb, ui.FontSans, scale(18))
	secFace := mustFace(fb, ui.FontSans, scale(12))
	btnFace := mustFace(fb, ui.FontSans, scale(14))

	// Calculate total overlay height
	totalH := pad + titleFace.Metrics().Height.Ceil() + scale(14)
	for _, r := range rows {
		if r.title != "" {
			totalH += secFace.Metrics().Height.Ceil() + scale(8)
		}
		totalH += btnH + gap
	}
	totalH += scale(6) + btnH + pad // bottom action row ("返回卡片" / "退出回书架")

	px := (w - panelW) / 2
	py := (h - totalH) / 2

	c.FillRoundedRect(px, py+scale(6), panelW, totalH, radius, grayShadowDark)
	c.StrokeRoundedRect(px, py, panelW, totalH, radius, 3, grayBlack, grayWhite)

	cx := px + pad
	cw := panelW - 2*pad
	cy := py + pad

	c.DrawText(titleFace, "答案之书 · 设置", cx, cy, grayBlack, 2)
	cy += titleFace.Metrics().Height.Ceil() + scale(10)
	c.DrawHLine(cx, cy, cw, 2, grayLightDivider)
	cy += scale(10)

	var hits []HitRegion
	for _, r := range rows {
		if r.title != "" {
			c.DrawText(secFace, r.title, cx, cy, grayLightMuted, 1)
			cy += secFace.Metrics().Height.Ceil() + scale(8)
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
			tx := bx + (colW-tw)/2
			ty := cy + (btnH-btnFace.Metrics().Height.Ceil())/2
			c.DrawText(btnFace, item.label, tx, ty, fg, 1)
			hits = append(hits, HitRegion{
				Action: item.action,
				Rect:   image.Rect(bx, cy, bx+colW, cy+btnH),
			})
		}
		cy += btnH + gap
	}

	// Bottom action row: "返回卡片" + "退出回书架"
	cy += scale(6)
	actGap := scale(12)
	actW := (cw - actGap) / 2
	bottomActions := []rowItem{
		{"返回卡片", "close_menu", false},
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

	return hits
}

func drawTopEmblem(c *ui.Canvas, x, y, size int, circleColor, iconColor uint8) {
	r := size / 2
	cx, cy := x+r, y+r
	c.FillCircle(cx, cy, r, circleColor)

	// 4-point star sparkle
	arm := maxInt(4, int(math.Round(float64(r)*0.54)))
	core := maxInt(2, int(math.Round(float64(r)*0.22)))
	for dy := -arm; dy <= arm; dy++ {
		dist := dy
		if dist < 0 {
			dist = -dist
		}
		var halfW int
		if dist <= core {
			halfW = int(math.Round(float64(arm) - float64(arm-core)*(float64(dist)/float64(maxInt(1, core)))))
		} else {
			t := float64(dist-core) / float64(maxInt(1, arm-core))
			halfW = maxInt(1, int(math.Round(float64(core)*(1.0-t))))
		}
		c.FillRect(cx-halfW, cy+dy, halfW*2+1, 1, iconColor)
	}
}

func drawFooterEmblem(c *ui.Canvas, x, y, size int, dark bool) {
	if dark {
		rad := maxInt(4, int(math.Round(float64(size)*0.22)))
		bdr := maxInt(2, int(math.Round(float64(size)*0.055)))
		c.StrokeRoundedRect(x, y, size, size, rad, bdr, grayWhite, grayDarkDivider)
		return
	}
	r := size / 2
	cx, cy := x+r, y+r
	c.FillCircle(cx, cy, r, grayBlack)
	c.FillCircle(cx, cy, int(math.Round(float64(r)*0.78)), grayLightMuted)
	c.FillCircle(cx, cy, int(math.Round(float64(r)*0.72)), grayBlack)
	c.FillCircle(cx, cy, int(math.Round(float64(r)*0.56)), grayLightMuted)
	c.FillCircle(cx, cy, int(math.Round(float64(r)*0.50)), grayBlack)
	c.FillCircle(cx, cy, int(math.Round(float64(r)*0.28)), grayWhite)
	c.FillCircle(cx, cy, maxInt(2, int(math.Round(float64(r)*0.11))), grayBlack)
}

func drawNextTriangle(c *ui.Canvas, x, y, w, h int, gray uint8) {
	mid := float64(h-1) / 2.0
	for row := 0; row < h; row++ {
		ratio := 1.0 - math.Abs(float64(row)-mid)/math.Max(1.0, mid)
		span := maxInt(1, int(math.Round(float64(w)*ratio)))
		c.FillRect(x, y+row, span, 1, gray)
	}
}

func formatPoeticBody(text string) string {
	if text == "" || utf8.RuneCountInString(text) > 42 {
		return text
	}
	var b strings.Builder
	breakPending := false
	for _, r := range text {
		if breakPending && !isPoeticBreak(r) && !isPoeticSuffix(r) {
			if r != '\n' {
				b.WriteRune('\n')
			}
			breakPending = false
		}
		b.WriteRune(r)
		if isPoeticBreak(r) {
			breakPending = true
		}
	}
	return b.String()
}

func isPoeticBreak(r rune) bool {
	switch r {
	case '，', '。', '；', '！', '？':
		return true
	}
	return false
}

func isPoeticSuffix(r rune) bool {
	switch r {
	case '”', '’', '」', '』', '》', '〉', '）', '】', '〕', '〗', '"', '\'', ')', ']', '}', '!', '?', '…':
		return true
	}
	return false
}

func attributionLabel(kind string) string {
	switch kind {
	case "rock":
		return "来自摇滚歌词"
	case "custom":
		return "来自自定义语录"
	default:
		return "来自答案之书"
	}
}

func mustFace(fb *ui.FontBook, role ui.FontRole, px int) font.Face {
	face, err := fb.Face(role, px)
	if err != nil {
		panic(fmt.Sprintf("font face init failed (role=%d, px=%d): %v", role, px, err))
	}
	return face
}

// RenderCoverIcon draws a classic centered light-paper "答案之书" book cover with dark ink for the Kindle bookshelf.
func RenderCoverIcon(fb *ui.FontBook, w, h int) *ui.Canvas {
	const (
		bgCover    uint8 = 0xF4
		frameOuter uint8 = 0x16
		frameInner uint8 = 0x88
		textBright uint8 = 0x11
		textMuted  uint8 = 0x55
		textSubtle uint8 = 0x66
	)

	c := ui.NewCanvas(w, h, bgCover)
	cx := w / 2

	// Perfectly centered double ornamental frame
	padOuter := w * 7 / 100
	fx := padOuter
	fy := padOuter
	fw := w - 2*padOuter
	fh := h - 2*padOuter
	c.StrokeRoundedRect(fx, fy, fw, fh, 6, 3, frameOuter, bgCover)

	inset := 14
	c.StrokeRoundedRect(fx+inset, fy+inset, fw-2*inset, fh-2*inset, 3, 1, frameInner, bgCover)

	// Top 4-point star emblem inside a delicate ring
	ringR := w * 10 / 100
	emblemCY := h * 26 / 100
	c.FillCircle(cx, emblemCY, ringR, frameOuter)
	c.FillCircle(cx, emblemCY, ringR-3, bgCover)
	drawTopEmblem(c, cx-ringR+6, emblemCY-ringR+6, (ringR-6)*2, bgCover, textBright)

	// Flanking accent dots beside the emblem
	dotOff := ringR + 28
	c.FillCircle(cx-dotOff, emblemCY, 3, frameInner)
	c.FillCircle(cx+dotOff, emblemCY, 3, frameInner)

	// Main serif title: 答案之书 (large and high-contrast for small bookshelf thumbnails)
	titleFace := mustFace(fb, ui.FontSerif, w*16/100)
	title := "答案之书"
	tw := ui.MeasureString(titleFace, title)
	titleY := h * 44 / 100
	c.DrawText(titleFace, title, cx-tw/2, titleY, textBright, 2)

	// Ornamental divider with center diamond
	divY := titleY + titleFace.Metrics().Height.Ceil() + h*4/100
	divW := w * 50 / 100
	c.DrawHLine(cx-divW/2, divY, divW, 2, frameInner)
	// Center diamond
	for dy := -6; dy <= 6; dy++ {
		half := 6 - absInt(dy)
		c.FillRect(cx-half, divY+dy, half*2+1, 1, frameOuter)
	}

	// English subtitle
	subFace := mustFace(fb, ui.FontSans, w*39/1000)
	sub := "THE BOOK OF ANSWERS"
	sw := ui.MeasureString(subFace, sub)
	subY := divY + h*4/100
	c.DrawText(subFace, sub, cx-sw/2, subY, textMuted, 1)

	// Bottom minimalist imprint
	footFace := mustFace(fb, ui.FontSerif, w*42/1000)
	foot := "翻 开 即 答 案"
	fw2 := ui.MeasureString(footFace, foot)
	footY := h * 83 / 100
	c.DrawText(footFace, foot, cx-fw2/2, footY, textSubtle, 0)

	return c
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
