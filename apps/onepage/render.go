package main

import (
	"fmt"
	"image"
	"math"
	"strconv"
	"strings"

	"golang.org/x/image/font"

	"github.com/iamzhangjinpeng/inkapps/pkg/screensaver"
	"github.com/iamzhangjinpeng/inkapps/pkg/ui"
)

var monthAbbr = []string{"", "Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"}

type onePalette struct {
	canvas  uint8
	card    uint8
	cat     uint8
	catText uint8
	info    uint8
	date    uint8
	text    uint8
	rule    uint8
}

func paletteFor(contrast string) onePalette {
	if contrast == ContrastClassic {
		return onePalette{
			canvas: 0xEE, card: 0xFF, cat: 0x4A, catText: 0xFF,
			info: 0xD9, date: 0xFA, text: 0x1A, rule: 0xC0,
		}
	}
	return onePalette{
		canvas: 0xE8, card: 0xFF, cat: 0x22, catText: 0xFF,
		info: 0xFF, date: 0xFF, text: 0x00, rule: 0x99,
	}
}

// RenderOneWallpaper composes the ONE daily photo + quote + date into one of three styles
// ("fullscreen", "card", "poster"), two palettes ("high", "classic"), and round/square card corners.
func RenderOneWallpaper(fb *ui.FontBook, photo image.Image, meta *OneMeta, w, h int, style, contrast, corner string) *image.Gray {
	if meta == nil {
		meta = &OneMeta{Date: TodayDateStr(), Category: "摄影"}
	}
	pal := paletteFor(contrast)
	isCard := style == StyleCard || style == StylePoster

	c := ui.NewCanvas(w, h, pal.canvas)

	// Determine card & content geometry (matching onepage_layout.lua)
	var cardRect image.Rectangle
	var cardRadius int
	var contentRect image.Rectangle
	var headerY, headerH, footerY, footerH int

	if !isCard {
		contentRect = image.Rect(0, 0, w, h)
	} else {
		marginX := roundInt(float64(w) * 0.067)
		cardY := roundInt(float64(h) * 0.115)
		cardH := roundInt(float64(h) * 0.740)
		if corner == CornerSquare {
			cardRadius = 0
		} else {
			cardRadius = roundInt(float64(minInt(w, h)) * 0.045)
		}
		cardRect = image.Rect(marginX, cardY, w-marginX, cardY+cardH)

		// Soft shadow + white rounded card frame
		c.FillRoundedRect(cardRect.Min.X, cardRect.Min.Y+roundInt(float64(h)*0.006), cardRect.Dx(), cardRect.Dy(), cardRadius, 0xC4)
		c.StrokeRoundedRect(cardRect.Min.X, cardRect.Min.Y, cardRect.Dx(), cardRect.Dy(), cardRadius, 2, pal.rule, pal.card)

		if style == StylePoster {
			contentRect = cardRect
		} else {
			pad := roundInt(float64(w) * 0.032)
			contentRect = image.Rect(cardRect.Min.X+pad, cardRect.Min.Y+pad, cardRect.Max.X-pad, cardRect.Max.Y-pad)
		}
		headerY = roundInt(float64(cardY) * 0.42)
		headerH = roundInt(float64(cardY) * 0.38)
		below := h - cardRect.Max.Y
		footerY = cardRect.Max.Y + roundInt(float64(below)*0.30)
		footerH = roundInt(float64(below) * 0.42)
	}

	// Render content into its own offscreen canvas only for card/poster modes;
	// fullscreen draws directly onto c to save a 1.55 MB buffer and full-screen copy.
	cw, ch := contentRect.Dx(), contentRect.Dy()
	content := c
	if isCard {
		content = ui.NewCanvas(cw, ch, pal.info)
	}

	photoFrac := 0.722
	catFrac := 0.049
	if isCard {
		photoFrac = 0.680
		catFrac = 0.045
	}
	photoH := roundInt(float64(ch) * photoFrac)
	catH := roundInt(float64(ch) * catFrac)
	infoH := ch - photoH - catH
	dateW := roundInt(float64(cw) * 0.176)
	infoW := cw - dateW

	// 1. Photo panel (scaled, center-cropped, 16-level Floyd-Steinberg dithered)
	if photo != nil {
		photoGray := screensaver.RenderImageToGray(photo, cw, photoH, screensaver.FitFill, true)
		copyGrayAt(content.Img, photoGray, 0, 0)
	} else {
		content.FillRect(0, 0, cw, photoH, 0xCC)
	}

	// 2. Category band
	content.FillRect(0, photoH, cw, catH, pal.cat)
	unit := cw
	if !isCard {
		unit = w
	}
	pad := roundInt(float64(unit) * 0.032)
	catPx := maxInt(10, minInt(roundInt(float64(unit)*0.022), int(float64(catH)*0.70)))
	catFace := mustFace(fb, ui.FontSans, catPx)
	catLabel := meta.Category
	if catLabel == "" {
		catLabel = "摄影"
	}
	if !isCard && meta.ImageAuthor != "" {
		catLabel = catLabel + " · " + meta.ImageAuthor
	}
	catLabel = truncateToWidth(catFace, catLabel, maxInt(40, cw-2*pad))
	content.DrawText(catFace, catLabel, pad, photoH+(catH-catFace.Metrics().Height.Ceil())/2, pal.catText, 1)

	// 3. Info (quote) panel on the left + vertical rule + Date panel on the right
	infoTop := photoH + catH
	content.FillRect(0, infoTop, infoW, infoH, pal.info)
	content.FillRect(infoW, infoTop, dateW, infoH, pal.date)
	content.FillRect(infoW, infoTop+pad/2, 2, maxInt(1, infoH-pad), pal.rule)

	// Draw quote with automatic font-size shrink to fit cleanly inside info box
	quoteMaxPx := maxInt(11, minInt(roundInt(float64(unit)*0.036), int(float64(infoH)*0.17)))
	quoteMinPx := maxInt(10, minInt(roundInt(float64(unit)*0.022), quoteMaxPx))
	textMaxW := maxInt(60, infoW-2*pad)
	textMaxH := maxInt(30, infoH-2*pad)

	quoteText := meta.Quote
	if meta.Author != "" && !strings.Contains(quoteText, meta.Author) {
		quoteText = quoteText + "\n—— " + meta.Author
	}
	if quoteText != "" {
		chosenPx := quoteMaxPx
		var lines []string
		for px := quoteMaxPx; px >= quoteMinPx; px -= 2 {
			f := mustFace(fb, ui.FontSerif, px)
			lns := ui.WrapText(f, quoteText, textMaxW)
			th := ui.MeasureWrappedHeight(f, lns, 1.38)
			chosenPx = px
			lines = lns
			if th <= textMaxH {
				break
			}
		}
		qFace := mustFace(fb, ui.FontSerif, chosenPx)
		// Clamp overflowing lines with an ellipsis if an unusually long quote exceeds textMaxH.
		for len(lines) > 1 && ui.MeasureWrappedHeight(qFace, lines, 1.38) > textMaxH {
			lines = lines[:len(lines)-1]
			r := []rune(lines[len(lines)-1])
			if len(r) > 1 {
				lines[len(lines)-1] = string(r[:len(r)-1]) + "…"
			} else {
				lines[len(lines)-1] = "…"
			}
		}
		totalTH := ui.MeasureWrappedHeight(qFace, lines, 1.38)
		qy := infoTop + (infoH-totalTH)/2
		if qy < infoTop+pad/2 {
			qy = infoTop + pad/2
		}
		content.DrawWrappedText(qFace, lines, pad, qy, 1.38, pal.text, 0)
	}

	// 4. Right-hand date column: VOL.xxx / big Day numeral / Mon.YYYY
	volPx := maxInt(10, roundInt(float64(unit)*0.019))
	dayPx := maxInt(24, minInt(roundInt(float64(unit)*0.088), int(float64(infoH)*0.32)))
	monPx := maxInt(10, roundInt(float64(unit)*0.019))

	volFace := mustFace(fb, ui.FontSans, volPx)
	dayFace := mustFace(fb, ui.FontSans, dayPx)
	monFace := mustFace(fb, ui.FontSans, monPx)

	volStr := ""
	if meta.Vol != "" {
		volStr = "VOL." + meta.Vol
	}
	dayStr, monYearStr := formatDateParts(meta.Date)

	volH := volFace.Metrics().Height.Ceil()
	dayH := dayFace.Metrics().Height.Ceil()
	monH := monFace.Metrics().Height.Ceil()
	gapV := maxInt(4, infoH/28)
	colH := dayH + gapV + monH
	if volStr != "" {
		colH += volH + gapV
	}
	dy := infoTop + (infoH-colH)/2
	dateCX := infoW + dateW/2

	if volStr != "" {
		vw := ui.MeasureString(volFace, volStr)
		content.DrawText(volFace, volStr, dateCX-vw/2, dy, pal.rule, 1)
		dy += volH + gapV
	}
	dw := ui.MeasureString(dayFace, dayStr)
	content.DrawText(dayFace, dayStr, dateCX-dw/2, dy, pal.text, 2)
	dy += dayH + gapV
	mw := ui.MeasureString(monFace, monYearStr)
	content.DrawText(monFace, monYearStr, dateCX-mw/2, dy, pal.text, 1)

	// Blit content onto main canvas (with row-by-row rounded corner clipping for both poster and card styles)
	if style == StylePoster || style == StyleCard {
		clipRad := cardRadius
		margin := 2
		if style == StyleCard {
			padLip := contentRect.Min.X - cardRect.Min.X
			clipRad = maxInt(0, cardRadius-padLip)
			margin = 0
		}
		for row := margin; row < ch-margin; row++ {
			inset := rowInset(row, ch, clipRad)
			left := inset + margin
			right := cw - inset - margin
			if right > left {
				dOff := c.Img.PixOffset(contentRect.Min.X+left, contentRect.Min.Y+row)
				sOff := content.Img.PixOffset(left, row)
				copy(c.Img.Pix[dOff:dOff+(right-left)], content.Img.Pix[sOff:sOff+(right-left)])
			}
		}
	} else if content != c {
		copyGrayAt(c.Img, content.Img, contentRect.Min.X, contentRect.Min.Y)
	}

	// 5. Outer header ("ONE · 一个") and footer (VOL · date · photo credit) for card & poster styles
	if isCard {
		hdrFace := mustFace(fb, ui.FontSans, maxInt(12, roundInt(float64(w)*0.021)))
		hdrText := "ONE · 一个"
		hw := ui.MeasureString(hdrFace, hdrText)
		c.DrawText(hdrFace, hdrText, (w-hw)/2, headerY+(headerH-hdrFace.Metrics().Height.Ceil())/2, pal.text, 1)

		footFace := mustFace(fb, ui.FontSans, maxInt(11, roundInt(float64(w)*0.017)))
		footText := buildFooterText(meta)
		if footText != "" {
			footText = truncateToWidth(footFace, footText, cardRect.Dx())
			fw := ui.MeasureString(footFace, footText)
			c.DrawText(footFace, footText, (w-fw)/2, footerY+(footerH-footFace.Metrics().Height.Ceil())/2, pal.rule, 1)
		}
	}

	return c.Img
}

func rowInset(yInCard, cardH, radius int) int {
	if radius <= 0 {
		return 0
	}
	edge := math.Min(float64(yInCard)+0.5, float64(cardH)-float64(yInCard)-0.5)
	if edge >= float64(radius) {
		return 0
	}
	arc := math.Max(0, 1.0-edge/float64(radius))
	return roundInt(float64(radius) * (1.0 - math.Sqrt(math.Max(0, 1.0-arc*arc))))
}

func formatDateParts(dateStr string) (dayStr, monYear string) {
	if len(dateStr) != 8 {
		now := TodayDateStr()
		dateStr = now
	}
	year := dateStr[0:4]
	monIdx, _ := strconv.Atoi(dateStr[4:6])
	if monIdx < 1 || monIdx > 12 {
		monIdx = 1
	}
	return dateStr[6:8], fmt.Sprintf("%s.%s", monthAbbr[monIdx], year)
}

func buildFooterText(meta *OneMeta) string {
	var parts []string
	if meta.Vol != "" {
		parts = append(parts, "VOL."+meta.Vol)
	}
	if len(meta.Date) == 8 {
		parts = append(parts, fmt.Sprintf("%s.%s.%s", meta.Date[0:4], meta.Date[4:6], meta.Date[6:8]))
	}
	if meta.ImageAuthor != "" {
		parts = append(parts, meta.ImageAuthor)
	}
	return strings.Join(parts, "  ·  ")
}

func copyGrayAt(dst, src *image.Gray, dstX, dstY int) {
	sb := src.Bounds()
	db := dst.Bounds()
	for y := 0; y < sb.Dy(); y++ {
		dy := dstY + y
		if dy < 0 || dy >= db.Dy() {
			continue
		}
		srcX := sb.Min.X
		dx := dstX
		w := sb.Dx()
		if dx < 0 {
			srcX -= dx
			w += dx
			dx = 0
		}
		if dx+w > db.Dx() {
			w = db.Dx() - dx
		}
		if w <= 0 {
			continue
		}
		dOff := dst.PixOffset(dx, dy)
		sOff := src.PixOffset(srcX, sb.Min.Y+y)
		copy(dst.Pix[dOff:dOff+w], src.Pix[sOff:sOff+w])
	}
}

func roundInt(v float64) int {
	return int(math.Round(v))
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func truncateToWidth(face font.Face, s string, maxW int) string {
	if ui.MeasureString(face, s) <= maxW {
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
