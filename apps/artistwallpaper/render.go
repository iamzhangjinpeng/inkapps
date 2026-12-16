package main

import (
	"fmt"
	"image"
	"math"
	"strconv"
	"strings"
	"time"

	"golang.org/x/image/font"

	"github.com/iamzhangjinpeng/inkapps/pkg/screensaver"
	"github.com/iamzhangjinpeng/inkapps/pkg/ui"
)

var (
	monthAbbr  = []string{"", "Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"}
	weekdaysEN = []string{"SUN", "MON", "TUE", "WED", "THU", "FRI", "SAT"}
)

type artistPalette struct {
	canvas  uint8
	card    uint8
	cat     uint8
	catText uint8
	info    uint8
	date    uint8
	text    uint8
	meta    uint8
	rule    uint8
}

func paletteFor(contrast string) artistPalette {
	if contrast == ContrastClassic {
		return artistPalette{
			canvas: 0xEE, card: 0xFF, cat: 0x4A, catText: 0xFF,
			info: 0xD9, date: 0xFA, text: 0x1A, meta: 0x44, rule: 0xC0,
		}
	}
	return artistPalette{
		canvas: 0xE8, card: 0xFF, cat: 0x22, catText: 0xFF,
		info: 0xFF, date: 0xFF, text: 0x00, meta: 0x44, rule: 0x99,
	}
}

// RenderArtistWallpaper composes the album cover + adaptive dark-cover LUT + lyrics + calendar
// into card/poster/fullscreen styles with round/square corners and high/classic palettes.
func RenderArtistWallpaper(fb *ui.FontBook, artwork image.Image, meta *WallpaperMeta, w, h int, style, contrast, corner string) *image.Gray {
	if meta == nil {
		meta = &WallpaperMeta{Date: TodayDateStr(), ArtistName: "摇滚封面", TrackName: "今日曲目"}
	}
	pal := paletteFor(contrast)
	isCard := style == StyleCard || style == StylePoster

	c := ui.NewCanvas(w, h, pal.canvas)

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

	cw, ch := contentRect.Dx(), contentRect.Dy()
	content := c
	if isCard {
		content = ui.NewCanvas(cw, ch, pal.info)
	}

	photoFrac := 0.725
	if isCard {
		photoFrac = 0.720
	}
	photoH := minInt(cw, roundInt(float64(ch)*photoFrac))
	catH := roundInt(float64(ch) * 0.042)
	infoH := ch - photoH - catH
	dateW := roundInt(float64(cw) * 0.215)
	infoW := cw - dateW

	// 1. Album cover photo with adaptive dark-cover e-ink LUT + 16-level Floyd-Steinberg dithering
	if artwork != nil {
		photoGray := screensaver.RenderImageToGray(artwork, cw, photoH, screensaver.FitFill, false)
		applyAdaptiveEinkLUT(photoGray)
		screensaver.Dither16(photoGray)
		copyGrayAt(content.Img, photoGray, 0, 0)
	} else {
		content.FillRect(0, 0, cw, photoH, 0xCC)
	}

	// 2. Category / album band
	content.FillRect(0, photoH, cw, catH, pal.cat)
	padX := roundInt(float64(cw) * 0.036)
	catPx := maxInt(10, minInt(roundInt(float64(cw)*0.022), int(float64(catH)*0.68)))
	catFace := ui.MustFace(fb, ui.FontSans, catPx)
	catLabel := "音乐  ·  歌词"
	if meta.CollectionName != "" {
		catLabel = "《" + meta.CollectionName + "》"
	}
	catLabel = truncateToWidth(catFace, catLabel, maxInt(60, cw-2*padX))
	content.DrawText(catFace, catLabel, padX, photoH+(catH-catFace.Metrics().Height.Ceil())/2, pal.catText, 1)

	// 3. Bottom-left lyrics + byline & Bottom-right calendar
	infoTop := photoH + catH
	content.FillRect(0, infoTop, infoW, infoH, pal.info)
	content.FillRect(infoW, infoTop, dateW, infoH, pal.date)
	content.FillRect(infoW, infoTop+padX/2, 2, maxInt(1, infoH-padX), pal.rule)

	padY := maxInt(10, roundInt(float64(infoH)*0.085))
	innerH := maxInt(24, infoH-2*padY)
	bylineH := maxInt(20, roundInt(float64(innerH)*0.24))
	gap := maxInt(6, roundInt(float64(innerH)*0.06))
	lyricsH := maxInt(24, innerH-bylineH-gap)
	textMaxW := maxInt(60, infoW-2*padX)

	// Lyrics block with auto-shrink and overflow clamp
	lyricsText := strings.Join(meta.Lyrics, "\n")
	if lyricsText == "" {
		lyricsText = meta.TrackName
	}
	lyrMaxPx := maxInt(12, minInt(roundInt(float64(cw)*0.036), int(float64(lyricsH)*0.30)))
	lyrMinPx := maxInt(10, minInt(roundInt(float64(cw)*0.022), lyrMaxPx))
	chosenPx := lyrMaxPx
	var lines []string
	for px := lyrMaxPx; px >= lyrMinPx; px -= 2 {
		f := ui.MustFace(fb, ui.FontSerif, px)
		lns := ui.WrapText(f, lyricsText, textMaxW)
		if ui.MeasureWrappedHeight(f, lns, 1.38) <= lyricsH {
			chosenPx = px
			lines = lns
			break
		}
		chosenPx = px
		lines = lns
	}
	lyrFace := ui.MustFace(fb, ui.FontSerif, chosenPx)
	for len(lines) > 1 && ui.MeasureWrappedHeight(lyrFace, lines, 1.38) > lyricsH {
		lines = lines[:len(lines)-1]
		r := []rune(lines[len(lines)-1])
		if len(r) > 1 {
			lines[len(lines)-1] = string(r[:len(r)-1]) + "…"
		} else {
			lines[len(lines)-1] = "…"
		}
	}
	totalLyrH := ui.MeasureWrappedHeight(lyrFace, lines, 1.38)
	ly := infoTop + padY + maxInt(0, (lyricsH-totalLyrH)/2)
	content.DrawWrappedText(lyrFace, lines, padX, ly, 1.38, pal.text, 0)

	// Byline: "—— 歌手 · 歌名"
	byline := buildByline(meta)
	if byline != "" {
		byPx := maxInt(11, minInt(roundInt(float64(cw)*0.021), int(float64(bylineH)*0.75)))
		byFace := ui.MustFace(fb, ui.FontSans, byPx)
		byline = truncateToWidth(byFace, byline, textMaxW)
		byY := infoTop + padY + lyricsH + gap + maxInt(0, (bylineH-byFace.Metrics().Height.Ceil())/2)
		content.DrawText(byFace, byline, padX, byY, pal.meta, 0)
	}

	// 4. Right-hand calendar column: WEEKDAY / big Day / Mon YYYY
	wkStr, dayStr, monYearStr := parseCalendarDate(meta.Date)
	wkFace := ui.MustFace(fb, ui.FontSans, maxInt(10, roundInt(float64(cw)*0.020)))
	dayFace := ui.MustFace(fb, ui.FontSans, maxInt(24, minInt(roundInt(float64(cw)*0.088), int(float64(infoH)*0.34))))
	monFace := ui.MustFace(fb, ui.FontSans, maxInt(10, roundInt(float64(cw)*0.019)))

	wkH := wkFace.Metrics().Height.Ceil()
	dayH := dayFace.Metrics().Height.Ceil()
	monH := monFace.Metrics().Height.Ceil()
	gapV := maxInt(4, infoH/28)
	colH := wkH + gapV + dayH + gapV + monH
	dy := infoTop + (infoH-colH)/2
	dateCX := infoW + dateW/2

	content.DrawText(wkFace, wkStr, dateCX-ui.MeasureString(wkFace, wkStr)/2, dy, pal.rule, 1)
	dy += wkH + gapV
	content.DrawText(dayFace, dayStr, dateCX-ui.MeasureString(dayFace, dayStr)/2, dy, pal.text, 2)
	dy += dayH + gapV
	content.DrawText(monFace, monYearStr, dateCX-ui.MeasureString(monFace, monYearStr)/2, dy, pal.text, 1)

	// Blit content with rounded-corner clipping and 2px border preservation for poster style
	if isCard && (cardRadius > 0 || style == StylePoster) {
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

	// 5. Outer header & footer for card/poster modes
	if isCard {
		outerMaxW := maxInt(120, w-roundInt(float64(w)*0.12))
		hdrFace := ui.MustFace(fb, ui.FontSans, maxInt(12, roundInt(float64(w)*0.021)))
		hdrText := meta.ArtistName
		if hdrText == "" {
			hdrText = "摇滚封面"
		}
		hdrText = truncateToWidth(hdrFace, hdrText, outerMaxW)
		c.DrawText(hdrFace, hdrText, (w-ui.MeasureString(hdrFace, hdrText))/2, headerY+(headerH-hdrFace.Metrics().Height.Ceil())/2, pal.text, 1)

		footFace := ui.MustFace(fb, ui.FontSans, maxInt(11, roundInt(float64(w)*0.017)))
		footText := buildFooterText(meta)
		if footText != "" {
			footText = truncateToWidth(footFace, footText, outerMaxW)
			c.DrawText(footFace, footText, (w-ui.MeasureString(footFace, footText))/2, footerY+(footerH-footFace.Metrics().Height.Ceil())/2, pal.rule, 1)
		}
	}

	return c.Img
}

// applyAdaptiveEinkLUT lifts dark album covers using the exact tone-curve from artistwallpaper.koplugin
// so dark artwork preserves shadow detail instead of crushing to solid black on 16-level e-ink.
func applyAdaptiveEinkLUT(img *image.Gray) {
	if img == nil || len(img.Pix) == 0 {
		return
	}
	var hist [256]int
	var sum int64
	for _, v := range img.Pix {
		hist[v]++
		sum += int64(v)
	}
	total := len(img.Pix)
	mean := float64(sum) / float64(total)

	p90Target := total * 90 / 100
	acc := 0
	p90 := 220.0
	for v := 0; v < 256; v++ {
		acc += hist[v]
		if acc >= p90Target {
			p90 = float64(v)
			break
		}
	}

	gamma := 1.0
	blackFloor := 12.0
	whiteCeil := 250.0
	gain := 1.0

	switch {
	case mean < 65 || p90 < 130:
		gamma = 0.72
		blackFloor = 22
		gain = 1.08
	case mean < 95 || p90 < 165:
		gamma = 0.84
		blackFloor = 18
		gain = 1.04
	case mean > 210:
		gamma = 1.08
		blackFloor = 8
		gain = 1.0
	}

	var lut [256]uint8
	span := whiteCeil - blackFloor
	for v := 0; v < 256; v++ {
		norm := float64(v) / 255.0
		lifted := math.Pow(norm, gamma)
		centered := (lifted-0.5)*gain + 0.5
		if centered < 0 {
			centered = 0
		} else if centered > 1 {
			centered = 1
		}
		mapped := int(math.Round(blackFloor + centered*span))
		if mapped < 0 {
			mapped = 0
		} else if mapped > 255 {
			mapped = 255
		}
		lut[v] = uint8(mapped)
	}

	for i, v := range img.Pix {
		img.Pix[i] = lut[v]
	}
}

func buildByline(meta *WallpaperMeta) string {
	if meta.ArtistName != "" && meta.TrackName != "" {
		return "—— " + meta.ArtistName + " · " + meta.TrackName
	}
	if meta.TrackName != "" {
		return "—— " + meta.TrackName
	}
	if meta.ArtistName != "" {
		return "—— " + meta.ArtistName
	}
	return ""
}

func buildFooterText(meta *WallpaperMeta) string {
	var parts []string
	if len(meta.Date) == 8 {
		parts = append(parts, fmt.Sprintf("%s.%s.%s", meta.Date[0:4], meta.Date[4:6], meta.Date[6:8]))
	}
	if meta.ArtistName != "" {
		parts = append(parts, meta.ArtistName)
	}
	if meta.CollectionName != "" {
		parts = append(parts, "《"+meta.CollectionName+"》")
	} else if meta.TrackName != "" {
		parts = append(parts, meta.TrackName)
	}
	return strings.Join(parts, "  ·  ")
}

func parseCalendarDate(dateStr string) (weekday, day, monYear string) {
	now := time.Now().In(beijingLoc)
	t := now
	if len(dateStr) == 8 {
		y, err1 := strconv.Atoi(dateStr[0:4])
		m, err2 := strconv.Atoi(dateStr[4:6])
		d, err3 := strconv.Atoi(dateStr[6:8])
		if err1 == nil && err2 == nil && err3 == nil && m >= 1 && m <= 12 && d >= 1 && d <= 31 {
			t = time.Date(y, time.Month(m), d, 12, 0, 0, 0, beijingLoc)
		}
	}
	return weekdaysEN[int(t.Weekday())], fmt.Sprintf("%02d", t.Day()), fmt.Sprintf("%s %04d", monthAbbr[int(t.Month())], t.Year())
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

func truncateToWidth(face font.Face, s string, maxW int) string {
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

func roundInt(v float64) int { return int(math.Round(v)) }
func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
