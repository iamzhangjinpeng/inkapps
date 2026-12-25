package main

import (
	"fmt"
	"image"
	"math"
	"strings"
	"time"

	"github.com/iamzhangjinpeng/inkapps/pkg/screensaver"
	"github.com/iamzhangjinpeng/inkapps/pkg/ui"
)

type wpPalette struct {
	canvas  uint8
	card    uint8
	cat     uint8
	catText uint8
	info    uint8
	date    uint8
	text    uint8
	muted   uint8
	rule    uint8
}

func wpPaletteFor(contrast string) wpPalette {
	if contrast == ContrastClassic {
		return wpPalette{
			canvas: 0xEE, card: 0xFF, cat: 0x46, catText: 0xFF,
			info: 0xE6, date: 0xFA, text: 0x1A, muted: 0x55, rule: 0xBC,
		}
	}
	return wpPalette{
		canvas: 0xE8, card: 0xFF, cat: 0x20, catText: 0xFF,
		info: 0xFF, date: 0xFF, text: 0x08, muted: 0x55, rule: 0x9E,
	}
}

// WallpaperData bundles all pre-fetched inputs needed to render any 微信读书 lockscreen.
type WallpaperData struct {
	Now             time.Time
	Config          AppConfig
	PeriodStat      *ReadDataDetail // For cfg.LockMode (weekly/monthly/annually/overall)
	AnnualStat      *ReadDataDetail // For annual heatmap
	Quote           *QuoteEntry
	TopCover        image.Image
	ShelfBooks      []BookshelfBook
	ShelfSynced     bool
	BookCloudBooks  []BookshelfBook
	BookCloudSynced bool
	Seq             int
	// PreviewTopInset reserves space for the interactive home badges so full-screen
	// templates do not draw titles under the top-left exit/top-right menu controls.
	// Daemon-rendered lockscreens leave this at zero.
	PreviewTopInset int
	// EmptySummary replaces the default "connect API key" fallback quote when a key
	// is already configured but no cached reading data is available yet.
	EmptySummary string
	// OverallStat is the all-history cache used as a labelled fallback for 24h clock
	// data when a weekly/monthly/annual response omits preferTime.
	OverallStat *ReadDataDetail
}

// RenderWallpaper renders the configured content in the selected presentation
// mode. Content and presentation are independent: every content type supports
// fullscreen, ONE fullscreen and ONE card.
func RenderWallpaper(fb *ui.FontBook, data WallpaperData, w, h int) *image.Gray {
	if data.Now.IsZero() {
		data.Now = time.Now()
	}
	data.Now = data.Now.In(beijingLoc)
	cfg := data.Config
	cfg.normalize()
	cfg.Content = ResolveActiveContent(cfg.Content, cfg.QuoteRefresh, data.Now, data.Seq)
	data.Config = cfg

	if cfg.DisplayMode == DisplayFullscreen {
		switch cfg.Content {
		case ContentOverview:
			return renderDataPosterWallpaper(fb, data, w, h)
		case ContentCover:
			return renderBookCoverWallpaper(fb, data, w, h)
		case ContentBookshelf:
			return renderBookshelfPosterWallpaper(fb, data, w, h)
		default:
			return renderContentFullscreenWallpaper(fb, data, cfg.Content, w, h)
		}
	}
	return renderOneCalendarWallpaper(fb, data, cfg.Content, w, h)
}

// renderContentFullscreenWallpaper draws a single content panel edge-to-edge
// without ONE's date, quote or card chrome.
func renderContentFullscreenWallpaper(fb *ui.FontBook, data WallpaperData, content string, w, h int) *image.Gray {
	c := ui.NewCanvas(w, h, 0xFF)
	padX := roundInt(float64(w) * 0.055)
	top := roundInt(float64(h) * 0.06)
	if data.PreviewTopInset > top && data.PreviewTopInset < h/4 {
		top = data.PreviewTopInset
	}
	bottom := h - roundInt(float64(h)*0.045)
	rect := image.Rect(padX, top, w-padX, bottom)
	switch content {
	case ContentBar:
		stat, mode := effectivePeriodData(data)
		drawOneBarPanel(c, fb, rect, stat, mode, beijingLoc)
	case ContentClock:
		stat, mode, fallback := clockPeriodData(data)
		drawOneClockPanel(c, fb, rect, stat, clockScopeLabel(data.Config.LockMode, mode, fallback))
	case ContentAuthor:
		stat, mode := data.PeriodStat, data.Config.LockMode
		if stat == nil || len(BuildAuthorWeights(stat)) == 0 {
			stat, mode = data.AnnualStat, ModeAnnually
		}
		drawOneAuthorPanel(c, fb, rect, BuildAuthorWeights(stat), mode, true, false)
	case ContentBookCloud:
		items, scope, emptyMsg := effectiveBookCloudData(data)
		drawOneBookCloudPanel(c, fb, rect, items, scope, emptyMsg, true, false)
	default: // ContentHeatmap
		drawOneHeatmapPanel(c, fb, rect, data.AnnualStat, data.Now, data.Config.HeatmapHideKPI, data.Config.HeatmapHideBar)
	}
	return c.Img
}

// renderOneCalendarWallpaper builds the ONE-inspired calendar lockscreen:
// top 68% selected content + 4.5% dark band + bottom-left quote/summary + bottom-right calendar.
func renderOneCalendarWallpaper(fb *ui.FontBook, data WallpaperData, contentType string, w, h int) *image.Gray {
	cfg := data.Config
	pal := wpPaletteFor(cfg.Contrast)
	isCard := cfg.DisplayMode == DisplayOneCard

	c := ui.NewCanvas(w, h, pal.canvas)

	var cardRect, contentRect image.Rectangle
	var cardRadius int
	var headerY, headerH, footerY, footerH int
	previewTopInset := 0

	if !isCard {
		if data.PreviewTopInset > 0 && data.PreviewTopInset < h/4 {
			previewTopInset = data.PreviewTopInset
		}
		contentRect = image.Rect(0, previewTopInset, w, h)
	} else {
		marginX := roundInt(float64(w) * 0.065)
		cardY := roundInt(float64(h) * 0.105)
		cardH := roundInt(float64(h) * 0.765)
		if cfg.Corner == CornerSquare {
			cardRadius = 0
		} else {
			cardRadius = roundInt(float64(minInt(w, h)) * 0.042)
		}
		cardRect = image.Rect(marginX, cardY, w-marginX, cardY+cardH)

		// Soft shadow + white rounded frame
		c.FillRoundedRect(cardRect.Min.X, cardRect.Min.Y+roundInt(float64(h)*0.006), cardRect.Dx(), cardRect.Dy(), cardRadius, 0xC4)
		c.StrokeRoundedRect(cardRect.Min.X, cardRect.Min.Y, cardRect.Dx(), cardRect.Dy(), cardRadius, 2, pal.rule, pal.card)

		contentRect = cardRect
		headerY = roundInt(float64(cardY) * 0.40)
		headerH = roundInt(float64(cardY) * 0.40)
		below := h - cardRect.Max.Y
		footerY = cardRect.Max.Y + roundInt(float64(below)*0.28)
		footerH = roundInt(float64(below) * 0.44)
	}

	cw, ch := contentRect.Dx(), contentRect.Dy()
	content := c
	if isCard || previewTopInset > 0 {
		content = ui.NewCanvas(cw, ch, pal.card)
	} else {
		content.Fill(pal.card)
	}

	chartFrac := 0.675
	catFrac := 0.047
	if !isCard {
		chartFrac = 0.695
		catFrac = 0.046
	}
	chartH := roundInt(float64(ch) * chartFrac)
	catH := roundInt(float64(ch) * catFrac)
	infoH := ch - chartH - catH
	dateW := roundInt(float64(cw) * 0.205)
	infoW := cw - dateW
	pad := roundInt(float64(cw) * 0.042)

	// 1. Top 68% selected content area.
	var catLabel string
	chartRect := image.Rect(pad, pad, cw-pad, chartH-pad/2)
	switch contentType {
	case ContentBar:
		stat, mode := effectivePeriodData(data)
		drawOneBarPanel(content, fb, chartRect, stat, mode, beijingLoc)
		catLabel = fmt.Sprintf("阅读趋势 · %s统计", ModeLabelCN(mode))
		if stat != nil {
			catLabel += " · " + FormatDurationCN(stat.TotalReadTime)
		}
	case ContentClock:
		stat, mode, fallback := clockPeriodData(data)
		scope := clockScopeLabel(cfg.LockMode, mode, fallback)
		drawOneClockPanel(content, fb, chartRect, stat, scope)
		if stat == nil {
			catLabel = "阅读节律 · " + scope + "暂无时段数据"
		} else {
			catLabel = "阅读节律 · " + scope + " · 24小时时段分布"
		}
	case ContentAuthor:
		stat, mode := data.PeriodStat, cfg.LockMode
		if stat == nil || len(BuildAuthorWeights(stat)) == 0 {
			stat, mode = data.AnnualStat, ModeAnnually
		}
		authors := BuildAuthorWeights(stat)
		drawOneAuthorPanel(content, fb, chartRect, authors, mode, !isCard, true)
		catLabel = fmt.Sprintf("偏好作者 · %s阅读词云", ModeLabelCN(mode))
		if len(authors) > 0 {
			catLabel += " · 最常读 " + authors[0].Name
		}
	case ContentBookCloud:
		books, scope, emptyMsg := effectiveBookCloudData(data)
		drawOneBookCloudPanel(content, fb, chartRect, books, scope, emptyMsg, !isCard, true)
		catLabel = fmt.Sprintf("书籍词云 · %s", scope)
		if len(books) > 0 {
			if cfg.BookCloudSource == BookCloudSourcePeriod {
				catLabel += " · 最常读 《" + books[0].Name + "》"
			} else {
				catLabel += " · 《" + books[0].Name + "》"
			}
		}
	case ContentBookshelf:
		drawOneBookshelfPanel(content, fb, chartRect, data.ShelfBooks, cfg.BookshelfSource, data.ShelfSynced, bookshelfSeed(data), cfg.Contrast)
		catLabel = fmt.Sprintf("纸墨书架 · %s", BookshelfSourceLabelCN(cfg.BookshelfSource))
		if len(data.ShelfBooks) > 0 {
			catLabel += fmt.Sprintf(" · 共 %d 本", len(data.ShelfBooks))
		}
	case ContentOverview:
		stat, mode := effectivePeriodData(data)
		drawOneOverviewPanel(content, fb, chartRect, data)
		catLabel = fmt.Sprintf("数据总览 · %s阅读", ModeLabelCN(mode))
		if stat != nil {
			catLabel += " · " + FormatDurationCN(stat.TotalReadTime)
		}
	case ContentCover:
		topTitle := drawOneCoverPanel(content, fb, chartRect, data)
		catLabel = "最久阅读"
		if topTitle != "" {
			catLabel += " · " + topTitle
		}
	default: // ContentHeatmap
		stat := data.AnnualStat
		drawOneHeatmapPanel(content, fb, chartRect, stat, data.Now, cfg.HeatmapHideKPI, cfg.HeatmapHideBar)
		catLabel = fmt.Sprintf("阅读统计 · %d 年度热力图", data.Now.Year())
		if stat != nil {
			catLabel += " · " + FormatDurationCN(stat.TotalReadTime)
		}
	}

	// 2. Dark category band (matching ONE).
	content.FillRect(0, chartH, cw, catH, pal.cat)
	catPx := clampInt(roundInt(float64(cw)*0.024), 13, int(float64(catH)*0.64))
	catFace := mustFace(fb, ui.FontSans, catPx)
	catLabel = truncateToWidth(catFace, catLabel, cw-2*pad)
	catW := ui.MeasureString(catFace, catLabel)
	content.DrawText(catFace, catLabel, (cw-catW)/2, chartH+(catH-catFace.Metrics().Height.Ceil())/2, pal.catText, 1)

	// 3. Bottom-left Quote / Summary + Vertical Rule + Bottom-right ONE Calendar.
	infoTop := chartH + catH
	content.FillRect(0, infoTop, infoW, infoH, pal.info)
	content.FillRect(infoW, infoTop, dateW, infoH, pal.date)
	content.FillRect(infoW, infoTop+pad/2, 2, maxInt(1, infoH-pad), pal.rule)

	infoRect := image.Rect(pad, infoTop+pad/2, infoW-pad, infoTop+infoH-pad/2)
	if contentType == ContentCover {
		// Reading cover uses the bottom "quote" slot for the book itself.
		drawCoverInfoBlock(content, fb, infoRect, data, pal)
	} else {
		stat, mode := effectivePeriodData(data)
		quoteText := BuildFallbackSummary(stat, mode)
		if stat == nil && data.EmptySummary != "" {
			quoteText = data.EmptySummary
		}
		quoteAttr := ""
		if data.Quote != nil && data.Quote.Text != "" {
			quoteText = "“" + data.Quote.Text + "”"
			if data.Quote.BookTitle != "" {
				quoteAttr = "—— 《" + data.Quote.BookTitle + "》"
				if data.Quote.Author != "" {
					quoteAttr += " · " + data.Quote.Author
				}
			}
		}
		drawAutoFitQuote(content, fb, infoRect, quoteText, quoteAttr, pal.text, pal.muted)
	}

	// 4. Right-hand ONE Calendar column (DAY xxx / Big Day Numeral / Mon.YYYY).
	drawOneDateColumn(content, fb, image.Rect(infoW+4, infoTop+pad/2, cw-4, infoTop+infoH-pad/2), data.Now, pal)

	// Blit content onto main canvas with rounded-corner clipping.
	if isCard {
		blitRounded(c, content, contentRect, cardRect, cardRadius, true)
		hdrFace := mustFace(fb, ui.FontSans, clampInt(roundInt(float64(w)*0.022), 14, 24))
		hdrText := "微信读书"
		hw := ui.MeasureString(hdrFace, hdrText)
		c.DrawText(hdrFace, hdrText, (w-hw)/2, headerY+(headerH-hdrFace.Metrics().Height.Ceil())/2, pal.text, 1)

		footFace := mustFace(fb, ui.FontSans, clampInt(roundInt(float64(w)*0.018), 12, 20))
		footText := buildWallpaperFooter(data)
		footText = truncateToWidth(footFace, footText, cardRect.Dx())
		fw := ui.MeasureString(footFace, footText)
		c.DrawText(footFace, footText, (w-fw)/2, footerY+(footerH-footFace.Metrics().Height.Ceil())/2, pal.muted, 0)
	} else if previewTopInset > 0 {
		copyGrayAt(c.Img, content.Img, 0, previewTopInset)
	}

	return c.Img
}

func computeOneHeatmapLayout(availH, panelH int, showKPI, showBars bool) (hmH, kpiH, barH int, bars bool) {
	const gap = 18
	const minBarH = 115
	const minHeatmapH = 100
	hmH = roundInt(float64(panelH) * 0.42)
	kpiH = clampInt(roundInt(float64(panelH)*0.16), 72, 106)
	bars = showBars
	if !bars {
		return
	}
	// Only reserve vertical space for KPI cards when they are actually shown.
	// On small screens shrink the heatmap down to its minimum readable height
	// so an enabled monthly distribution chart is not silently dropped.
	blockGaps := gap
	if showKPI {
		blockGaps += gap + kpiH
	}
	if availH-blockGaps-minHeatmapH >= minBarH {
		if availH-hmH-blockGaps < minBarH {
			hmH = availH - blockGaps - minBarH
		}
		barH = availH - hmH - blockGaps
	} else {
		bars = false
	}
	return
}

func drawOneHeatmapPanel(c *ui.Canvas, fb *ui.FontBook, rect image.Rectangle, annual *ReadDataDetail, now time.Time, hideKPI, hideBar bool) {
	now = now.In(beijingLoc)
	x0, y0, w, h := rect.Min.X, rect.Min.Y, rect.Dx(), rect.Dy()

	// Top row: Year title on left, total hours & active days on right.
	titleFace := mustFace(fb, ui.FontSans, clampInt(w/28, 22, 34))
	statFace := mustFace(fb, ui.FontSans, clampInt(w/38, 17, 25))
	title := fmt.Sprintf("%d 年度阅读", now.Year())
	c.DrawText(titleFace, title, x0, y0, 0x11, 1)

	var totalSec int64
	var readDays int
	var daily map[string]int64
	var gears []int64
	if annual != nil {
		totalSec = annual.TotalReadTime
		readDays = annual.ReadDays
		daily = annual.DailyReadTimes
		gears = annual.ReadTimeGears
	}
	rightStat := fmt.Sprintf("%s · %d天", FormatDurationCN(totalSec), readDays)
	rw := ui.MeasureString(statFace, rightStat)
	c.DrawText(statFace, rightStat, x0+w-rw, y0+(titleFace.Metrics().Height.Ceil()-statFace.Metrics().Height.Ceil())/2, 0x33, 0)

	curY := y0 + titleFace.Metrics().Height.Ceil() + 20
	bottom := y0 + h
	availH := bottom - curY
	showKPI := !hideKPI
	showBars := !hideBar && annual != nil && len(annual.ReadTimes) > 0

	// Heatmap-only: wrap the long annual strip into two half-year rows inside the
	// fixed top panel (bottom quote/date block stays untouched).
	if !showKPI && !showBars {
		DrawAnnualHeatmapWrapped(c, fb, image.Rect(x0, curY, x0+w, bottom), now.Year(), daily, gears, beijingLoc, 2)
		return
	}

	drawKPIs := func(y, kpiH int) {
		curStreak, maxStreak := ComputeStreaks(daily, now)
		gap := 14
		cardW := (w - 2*gap) / 3
		avgSec := int64(0)
		if annual != nil {
			avgSec = annual.DayAverageReadTime
		}
		kpis := [3]struct{ lbl, val string }{
			{"自然日均", FormatDurationShort(avgSec)},
			{"当前连续", fmt.Sprintf("%d 天", curStreak)},
			{"最长连续", fmt.Sprintf("%d 天", maxStreak)},
		}
		kLblFace := mustFace(fb, ui.FontSans, clampInt(w/52, 13, 18))
		kValFace := mustFace(fb, ui.FontSans, clampInt(w/32, 20, 28))
		for i, k := range kpis {
			kx := x0 + i*(cardW+gap)
			c.StrokeRoundedRect(kx, y, cardW, kpiH, 10, 1, 0xCC, 0xFA)
			c.DrawText(kLblFace, k.lbl, kx+14, y+12, 0x66, 0)
			c.DrawText(kValFace, k.val, kx+14, y+14+kLblFace.Metrics().Height.Ceil()+6, 0x11, 1)
		}
	}

	// Keep the PANEL height fixed. Each add-on keeps its original block size; when some
	// blocks are hidden, the remaining group is vertically centered in the same area.
	gap := 18
	hmH, kpiH, barH, showBars := computeOneHeatmapLayout(availH, h, showKPI, showBars)

	groupH := hmH
	if showKPI {
		groupH += gap + kpiH
	}
	if showBars {
		groupH += gap + barH
	}
	startY := curY
	if availH > groupH {
		startY += (availH - groupH) / 2
	}

	curY = startY
	DrawAnnualHeatmap(c, fb, image.Rect(x0, curY, x0+w, curY+hmH), now.Year(), daily, gears, beijingLoc)
	curY += hmH
	if showKPI {
		curY += gap
		drawKPIs(curY, kpiH)
		curY += kpiH
	}
	if showBars {
		curY += gap
		pts := BuildBarPoints(annual, ModeAnnually, beijingLoc)
		DrawBarChart(c, fb, image.Rect(x0, curY, x0+w, curY+barH), pts, "月度阅读分布")
	}
}

func drawOneBarPanel(c *ui.Canvas, fb *ui.FontBook, rect image.Rectangle, stat *ReadDataDetail, mode string, loc *time.Location) {
	x0, y0, w, h := rect.Min.X, rect.Min.Y, rect.Dx(), rect.Dy()

	titleFace := mustFace(fb, ui.FontSans, clampInt(w/28, 22, 34))
	subFace := mustFace(fb, ui.FontSans, clampInt(w/42, 15, 22))
	title := ModeLabelCN(mode) + "阅读统计"
	c.DrawText(titleFace, title, x0, y0, 0x11, 1)

	totalSec, avgSec := int64(0), int64(0)
	readDays := 0
	compareStr := ""
	if stat != nil {
		totalSec = stat.TotalReadTime
		avgSec = stat.DayAverageReadTime
		readDays = stat.ReadDays
		if stat.Compare != nil {
			pct := int(math.Round(*stat.Compare * 100))
			if pct > 0 {
				compareStr = fmt.Sprintf("较上期 +%d%%", pct)
			} else if pct < 0 {
				compareStr = fmt.Sprintf("较上期 %d%%", pct)
			}
		}
	}
	if compareStr != "" {
		cw := ui.MeasureString(subFace, compareStr)
		c.DrawText(subFace, compareStr, x0+w-cw, y0+6, 0x33, 1)
	}

	curY := y0 + titleFace.Metrics().Height.Ceil() + 18

	// 3 KPI summary tiles.
	kpiH := clampInt(roundInt(float64(h)*0.17), 78, 112)
	gap := 14
	cardW := (w - 2*gap) / 3
	kpis := [3]struct{ lbl, val string }{
		{"总时长", FormatDurationShort(totalSec)},
		{"有效天数", fmt.Sprintf("%d 天", readDays)},
		{"自然日均", FormatDurationShort(avgSec)},
	}
	kLblFace := mustFace(fb, ui.FontSans, clampInt(w/52, 13, 18))
	kValFace := mustFace(fb, ui.FontSans, clampInt(w/30, 20, 30))
	for i, k := range kpis {
		kx := x0 + i*(cardW+gap)
		c.StrokeRoundedRect(kx, curY, cardW, kpiH, 10, 1, 0xCC, 0xFA)
		c.DrawText(kLblFace, k.lbl, kx+14, curY+12, 0x66, 0)
		c.DrawText(kValFace, k.val, kx+14, curY+16+kLblFace.Metrics().Height.Ceil()+4, 0x11, 1)
	}
	curY += kpiH + 22

	// Main bar chart.
	pts := BuildBarPoints(stat, mode, loc)
	DrawBarChart(c, fb, image.Rect(x0, curY, x0+w, y0+h), pts, "阅读时长分布")
}

func drawOneClockPanel(c *ui.Canvas, fb *ui.FontBook, rect image.Rectangle, stat *ReadDataDetail, scopeLabel string) {
	var hours [24]int64
	sub := "24小时阅读时段分布"
	if scopeLabel != "" {
		sub = scopeLabel + " · " + sub
	}
	if stat == nil {
		if scopeLabel != "" {
			sub = scopeLabel + "暂无时段数据"
		}
		DrawPolarClock24(c, fb, rect, hours, sub)
		return
	}
	hours = NormalizePreferTime24(stat.PreferTime)
	sH, eH, peak := PeakReadingWindow(hours)
	prefix := ""
	if scopeLabel != "" {
		prefix = scopeLabel + " · "
	}
	if stat.PreferTimeWord != "" && peak > 0 {
		sub = fmt.Sprintf("%s%s · %02d:00–%02d:00 最活跃", prefix, stat.PreferTimeWord, sH, eH)
	} else if peak > 0 {
		sub = fmt.Sprintf("%s%02d:00–%02d:00 阅读最活跃", prefix, sH, eH)
	} else if stat.PreferTimeWord != "" {
		sub = prefix + stat.PreferTimeWord
	} else if prefix != "" {
		sub = prefix + "24小时时段分布"
	}
	DrawPolarClock24(c, fb, rect, hours, sub)
}

// hasPreferTimeData reports whether a stat carries a real 24-hour distribution.
// Official /readdata/detail may return preferTime only for overall, or omit it
// when the period has too little data; an all-zero 24-slot array is not useful.
func hasPreferTimeData(d *ReadDataDetail) bool {
	if d == nil || len(d.PreferTime) < 24 {
		return false
	}
	for _, v := range d.PreferTime {
		if v > 0 {
			return true
		}
	}
	return false
}

// clockPeriodData always prefers the selected lock period's own 24h distribution.
// If weekly/monthly/annual lacks preferTime, fall back to total/all-history data
// (or annual data) and report the fallback so the UI can label the scope honestly.
func clockPeriodData(data WallpaperData) (stat *ReadDataDetail, mode string, fallback bool) {
	requested := data.Config.LockMode
	if requested == "" {
		requested = ModeMonthly
	}
	candidates := []struct {
		mode string
		d    *ReadDataDetail
	}{
		{requested, data.PeriodStat},
		{ModeOverall, data.OverallStat},
		{ModeAnnually, data.AnnualStat},
	}
	for _, c := range candidates {
		if c.mode == "" {
			continue
		}
		if hasPreferTimeData(c.d) {
			return c.d, c.mode, c.mode != requested
		}
	}
	return nil, requested, false
}

func clockScopeLabel(requested, mode string, fallback bool) string {
	if requested == "" {
		requested = ModeMonthly
	}
	if mode == "" {
		mode = requested
	}
	if fallback && mode != requested {
		return ModeLabelCN(requested) + "暂无 · " + ModeLabelCN(mode)
	}
	return ModeLabelCN(mode)
}

func drawOneAuthorPanel(c *ui.Canvas, fb *ui.FontBook, rect image.Rectangle, authors []AuthorWeight, mode string, fullscreen, showHeader bool) {
	x0, y0, w, h := rect.Min.X, rect.Min.Y, rect.Dx(), rect.Dy()
	cloudRect := image.Rect(x0, y0, x0+w, y0+h)
	if showHeader {
		titleFace := mustFace(fb, ui.FontSans, clampInt(w/28, 22, 34))
		statFace := mustFace(fb, ui.FontSans, clampInt(w/40, 16, 23))
		title := ModeLabelCN(mode) + "偏好作者"
		c.DrawText(titleFace, title, x0, y0, 0x11, 1)

		if len(authors) > 0 {
			right := fmt.Sprintf("共 %d 位作者", len(authors))
			rw := ui.MeasureString(statFace, right)
			c.DrawText(statFace, right, x0+w-rw, y0+(titleFace.Metrics().Height.Ceil()-statFace.Metrics().Height.Ceil())/2, 0x55, 0)
		}
		curY := y0 + titleFace.Metrics().Height.Ceil() + 12
		cloudRect = image.Rect(x0, curY, x0+w, y0+h)
	}

	scale := 1.0
	if fullscreen {
		// Fullscreen and ONE-fullscreen author panels have much more room than
		// the ONE card chart slot; enlarge the word cloud so it fills the hero.
		scale = 1.35
	}
	drawAuthorWordCloud(c, fb, cloudRect, authors, "", scale)
}

func bookCloudSeed(data WallpaperData) uint64 {
	if data.Config.QuoteRefresh == QuoteRefreshRandom {
		return hashU64(fmt.Sprintf("bookcloud:seq:%d:%s", data.Seq, data.Config.BookCloudSource))
	}
	return hashU64(fmt.Sprintf("bookcloud:day:%s:%s", data.Now.In(beijingLoc).Format("20060102"), data.Config.BookCloudSource))
}

func rotateBookSlice(books []BookshelfBook, seed uint64) []BookshelfBook {
	n := len(books)
	if n <= 1 || seed == 0 {
		return books
	}
	off := int((seed * 7) % uint64(n))
	if off == 0 {
		return books
	}
	out := make([]BookshelfBook, n)
	copy(out, books[off:])
	copy(out[n-off:], books[:off])
	return out
}

func effectiveBookCloudData(data WallpaperData) (items []AuthorWeight, scopeLabel, emptyMsg string) {
	switch data.Config.BookCloudSource {
	case BookCloudSourceShelf:
		books := data.BookCloudBooks
		synced := data.BookCloudSynced
		if len(books) == 0 && !synced && data.Config.BookshelfSource == ShelfSourceMine {
			books = data.ShelfBooks
			synced = data.ShelfSynced
		}
		return BuildBookshelfBookWeights(books, BookCloudSourceShelf),
			"我的书架",
			bookshelfEmptyMessage(ShelfSourceMine, synced)
	case BookCloudSourceRecommend:
		books := data.BookCloudBooks
		synced := data.BookCloudSynced
		if len(books) == 0 && !synced && data.Config.BookshelfSource == ShelfSourceRecommend {
			books = data.ShelfBooks
			synced = data.ShelfSynced
		}
		rotated := rotateBookSlice(books, bookCloudSeed(data))
		return BuildBookshelfBookWeights(rotated, BookCloudSourceRecommend),
			"推荐书籍",
			bookshelfEmptyMessage(ShelfSourceRecommend, synced)
	default: // BookCloudSourcePeriod
		mode := data.Config.LockMode
		items = BuildPeriodBookWeights(data.PeriodStat)
		if len(items) == 0 {
			if annualItems := BuildPeriodBookWeights(data.AnnualStat); len(annualItems) > 0 {
				items = annualItems
				mode = ModeAnnually
			}
		}
		return items, ModeLabelCN(mode) + "阅读", "暂无该周期的阅读书籍数据"
	}
}

func drawOneBookCloudPanel(c *ui.Canvas, fb *ui.FontBook, rect image.Rectangle, books []AuthorWeight, scopeLabel, emptyMsg string, fullscreen, showHeader bool) {
	x0, y0, w, h := rect.Min.X, rect.Min.Y, rect.Dx(), rect.Dy()
	cloudRect := image.Rect(x0, y0, x0+w, y0+h)
	if showHeader {
		titleFace := mustFace(fb, ui.FontSans, clampInt(w/28, 22, 34))
		statFace := mustFace(fb, ui.FontSans, clampInt(w/40, 16, 23))
		title := scopeLabel + " · 书籍词云"
		c.DrawText(titleFace, title, x0, y0, 0x11, 1)

		if len(books) > 0 {
			right := fmt.Sprintf("共 %d 本书", len(books))
			rw := ui.MeasureString(statFace, right)
			c.DrawText(statFace, right, x0+w-rw, y0+(titleFace.Metrics().Height.Ceil()-statFace.Metrics().Height.Ceil())/2, 0x55, 0)
		}
		curY := y0 + titleFace.Metrics().Height.Ceil() + 12
		cloudRect = image.Rect(x0, curY, x0+w, y0+h)
	}

	scale := 1.0
	if fullscreen {
		// Slightly trimmer than author cloud (1.35) because book titles are longer,
		// allowing 25-40+ distinct titles to pack cleanly into the fullscreen hero.
		scale = 1.20
	}
	drawBookWordCloud(c, fb, cloudRect, books, "", emptyMsg, scale)
}

// effectiveCoverData picks the period data used by reading-cover views. If the
// requested period has no "read longest" entries, fall back to annual data and
// return the matching mode so every label stays consistent with the shown book.
func effectiveCoverData(data WallpaperData) (*ReadDataDetail, string) {
	requested := data.Config.LockMode
	if data.PeriodStat != nil && len(data.PeriodStat.ReadLongest) > 0 {
		return data.PeriodStat, requested
	}
	if data.AnnualStat != nil && len(data.AnnualStat.ReadLongest) > 0 {
		return data.AnnualStat, ModeAnnually
	}
	stat, mode := effectivePeriodData(data)
	return stat, mode
}

func coverTopBook(data WallpaperData) (title, author string, readTime int64, mode string, ok bool) {
	stat, mode := effectiveCoverData(data)
	if stat != nil && len(stat.ReadLongest) > 0 {
		top := stat.ReadLongest[0]
		return top.DisplayTitle(), top.DisplayAuthor(), top.ReadTime, mode, true
	}
	return "", "", 0, mode, false
}

// effectivePeriodData returns the data and the matching period label. When a
// requested period is unavailable and rendering falls back to the annual
// summary, every title/chart label must switch to the annual label too.
func effectivePeriodData(data WallpaperData) (*ReadDataDetail, string) {
	if data.PeriodStat != nil {
		return data.PeriodStat, data.Config.LockMode
	}
	if data.AnnualStat != nil {
		return data.AnnualStat, ModeAnnually
	}
	return nil, data.Config.LockMode
}

func drawOneCoverPanel(c *ui.Canvas, fb *ui.FontBook, rect image.Rectangle, data WallpaperData) string {
	x0, y0, w, h := rect.Min.X, rect.Min.Y, rect.Dx(), rect.Dy()
	title, _, _, _, ok := coverTopBook(data)
	heading := ""
	if ok && strings.TrimSpace(title) != "" {
		heading = "《" + title + "》"
	}
	coverH := minInt(h-16, roundInt(float64(w)*0.62*1.38))
	if coverH < 120 {
		coverH = maxInt(120, h-16)
	}
	coverW := roundInt(float64(coverH) / 1.38)
	cx := x0 + w/2
	coverX := cx - coverW/2
	coverY := y0 + maxInt(0, (h-coverH)/2)

	c.FillRoundedRect(coverX+8, coverY+10, coverW, coverH, 6, 0xC4)
	if data.TopCover != nil {
		c.StrokeRoundedRect(coverX, coverY, coverW, coverH, 0, 2, 0x22, 0xFF)
		grayCover := screensaver.RenderImageToGray(data.TopCover, coverW-4, coverH-4, screensaver.FitFill, true)
		copyGrayAt(c.Img, grayCover, coverX+2, coverY+2)
	} else {
		c.StrokeRoundedRect(coverX, coverY, coverW, coverH, 8, 2, 0x22, 0xF4)
		f := mustFace(fb, ui.FontSerif, clampInt(coverW/8, 18, 28))
		lbl := "微信读书"
		if ok {
			lbl = title
		}
		lns := ui.WrapText(f, lbl, coverW-28)
		th := ui.MeasureWrappedHeight(f, lns, 1.35)
		c.DrawWrappedText(f, lns, coverX+14, coverY+(coverH-th)/2, 1.35, 0x22, 1)
	}
	return heading
}

func drawCoverInfoBlock(c *ui.Canvas, fb *ui.FontBook, rect image.Rectangle, data WallpaperData, pal wpPalette) {
	w, h := rect.Dx(), rect.Dy()
	if w < 80 || h < 40 {
		return
	}
	title, author, readTime, mode, ok := coverTopBook(data)
	meta := "本周期暂无阅读记录"
	titleText := "最久阅读"
	if ok && strings.TrimSpace(title) != "" {
		meta = ModeLabelCN(mode) + "已读 " + FormatDurationCN(readTime)
		if strings.TrimSpace(author) != "" {
			meta = author + " · " + meta
		}
		titleText = "《" + title + "》"
	}

	metaFace := mustFace(fb, ui.FontSans, clampInt(w/38, 14, 20))
	meta = truncateToWidth(metaFace, meta, w)
	metaH := metaFace.Metrics().Height.Ceil()

	maxPx := clampInt(w/18, 22, 34)
	minPx := clampInt(w/30, 16, maxPx)
	var titleLines []string
	titlePx := maxPx
	for px := maxPx; px >= minPx; px-- {
		f := mustFace(fb, ui.FontSerif, px)
		lns := ui.WrapText(f, titleText, w)
		if len(lns) > 2 {
			lns = lns[:2]
			r := []rune(lns[1])
			if len(r) > 2 {
				lns[1] = string(r[:len(r)-2]) + "…"
			}
		}
		if ui.MeasureWrappedHeight(f, lns, 1.35)+13+metaH <= h || px == minPx {
			titlePx = px
			titleLines = lns
			break
		}
	}
	titleFace := mustFace(fb, ui.FontSerif, titlePx)
	titleH := ui.MeasureWrappedHeight(titleFace, titleLines, 1.35)
	totalH := titleH + 13 + metaH
	startY := rect.Min.Y + maxInt(0, (h-totalH)/2)
	drawnH := c.DrawWrappedText(titleFace, titleLines, rect.Min.X, startY, 1.35, pal.text, 1)
	c.DrawText(metaFace, meta, rect.Min.X, startY+drawnH+13, pal.muted, 0)
}

func drawOneOverviewPanel(c *ui.Canvas, fb *ui.FontBook, rect image.Rectangle, data WallpaperData) {
	x0, y0, w, h := rect.Min.X, rect.Min.Y, rect.Dx(), rect.Dy()
	stat, mode := effectivePeriodData(data)
	titleFace := mustFace(fb, ui.FontSans, clampInt(w/28, 22, 34))
	subFace := mustFace(fb, ui.FontSans, clampInt(w/42, 15, 22))
	title := ModeLabelCN(mode) + "数据总览"
	c.DrawText(titleFace, title, x0, y0, 0x11, 1)

	curY := y0 + titleFace.Metrics().Height.Ceil() + 18
	totalSec, avgSec := int64(0), int64(0)
	readDays := 0
	if stat != nil {
		totalSec = stat.TotalReadTime
		avgSec = stat.DayAverageReadTime
		readDays = stat.ReadDays
	}
	curStreak, _ := ComputeStreaks(func() map[string]int64 {
		if data.AnnualStat != nil {
			return data.AnnualStat.DailyReadTimes
		}
		return nil
	}(), data.Now)
	right := fmt.Sprintf("%s · %d天", FormatDurationCN(totalSec), readDays)
	rw := ui.MeasureString(subFace, right)
	c.DrawText(subFace, right, x0+w-rw, y0+(titleFace.Metrics().Height.Ceil()-subFace.Metrics().Height.Ceil())/2, 0x33, 0)

	kpiH := clampInt(roundInt(float64(h)*0.17), 72, 110)
	kgap := 12
	cardW := (w - 3*kgap) / 4
	kpis := [4]struct{ lbl, val string }{
		{"总时长", FormatDurationShort(totalSec)},
		{"有效天数", fmt.Sprintf("%d天", readDays)},
		{"自然日均", FormatDurationShort(avgSec)},
		{"连续阅读", fmt.Sprintf("%d天", curStreak)},
	}
	kLbl := mustFace(fb, ui.FontSans, clampInt(w/58, 12, 17))
	for i, k := range kpis {
		kx := x0 + i*(cardW+kgap)
		c.StrokeRoundedRect(kx, curY, cardW, kpiH, 10, 1, 0xCC, 0xFA)
		c.DrawText(kLbl, k.lbl, kx+10, curY+10, 0x66, 0)
		val := fitFaceToWidth(fb, ui.FontSans, k.val, cardW-20, clampInt(w/38, 17, 25), 13)
		c.DrawText(val, k.val, kx+10, curY+12+kLbl.Metrics().Height.Ceil()+6, 0x11, 1)
	}
	curY += kpiH + 18
	avail := y0 + h - curY
	if avail < 90 {
		return
	}
	var daily map[string]int64
	var gears []int64
	if data.AnnualStat != nil {
		daily = data.AnnualStat.DailyReadTimes
		gears = data.AnnualStat.ReadTimeGears
	}
	now := data.Now.In(beijingLoc)
	pts := BuildBarPoints(stat, mode, beijingLoc)
	if avail >= 300 {
		hmTitleFace := mustFace(fb, ui.FontSans, clampInt(w/48, 14, 19))
		c.DrawText(hmTitleFace, fmt.Sprintf("%d 年度阅读热力图", now.Year()), x0, curY, 0x11, 1)
		curY += hmTitleFace.Metrics().Height.Ceil() + 8
		avail = y0 + h - curY
		hmH := maxInt(110, roundInt(float64(avail)*0.42))
		DrawAnnualHeatmap(c, fb, image.Rect(x0, curY, x0+w, curY+hmH), now.Year(), daily, gears, beijingLoc)
		curY += hmH + 16
		avail = y0 + h - curY
		if avail >= 110 {
			DrawBarChart(c, fb, image.Rect(x0, curY, x0+w, y0+h), pts, ModeLabelCN(mode)+"阅读趋势")
		}
	} else {
		DrawBarChart(c, fb, image.Rect(x0, curY, x0+w, y0+h), pts, ModeLabelCN(mode)+"阅读趋势")
	}
}

// renderDataPosterWallpaper renders a full-screen high-density reading dashboard poster.
func renderDataPosterWallpaper(fb *ui.FontBook, data WallpaperData, w, h int) *image.Gray {
	c := ui.NewCanvas(w, h, 0xFF)
	pad := roundInt(float64(w) * 0.055)
	cw := w - 2*pad
	cy := pad

	// Centered header so top-left/right preview badges never overlap title or date.
	brandFace := mustFace(fb, ui.FontSans, clampInt(w/30, 26, 36))
	brand := "微信读书"
	bw := ui.MeasureString(brandFace, brand)
	c.DrawText(brandFace, brand, (w-bw)/2, cy, 0x08, 1)
	cy += brandFace.Metrics().Height.Ceil() + clampInt(roundInt(float64(h)*0.012), 10, 18)
	c.DrawHLine(pad, cy, cw, 2, 0x11)
	cy += clampInt(roundInt(float64(h)*0.016), 12, 24)

	stat, mode := effectivePeriodData(data)

	// Compute a vertical budget so all sections stay inside the footer on 600x800,
	// 758x1024, and 1072x1448 screens instead of using large fixed heights.
	bodyBottom := h - pad - 36
	bodyH := maxInt(bodyBottom-cy, 320)
	gap := clampInt(roundInt(float64(bodyH)*0.022), 12, 26)
	kpiH := clampInt(roundInt(float64(bodyH)*0.095), 84, 112)
	hmTitleFaceSize := clampInt(w/34, 18, 22)
	hmTitle := mustFace(fb, ui.FontSans, hmTitleFaceSize)
	hmTitleH := hmTitle.Metrics().Height.Ceil() + clampInt(roundInt(float64(bodyH)*0.008), 6, 10)
	hmH := clampInt(roundInt(float64(bodyH)*0.20), 120, 230)
	barsH := clampInt(roundInt(float64(bodyH)*0.27), 155, 320)
	const minTop3H = 130
	if avail := bodyH - 3*gap - kpiH - hmTitleH - minTop3H; avail > 0 && hmH+barsH > avail {
		scale := float64(avail) / float64(hmH+barsH)
		hmH = maxInt(96, int(math.Floor(float64(hmH)*scale)))
		barsH = maxInt(110, int(math.Floor(float64(barsH)*scale)))
	}

	// 4 KPI row
	kgap := 14
	cardW := (cw - 3*kgap) / 4
	kPad := clampInt(cardW/9, 10, 14)
	kLbl := mustFace(fb, ui.FontSans, clampInt(w/42, 14, 16))
	kValSize := clampInt(w/38, 24, 28)
	totalSec, avgSec := int64(0), int64(0)
	days := 0
	if stat != nil {
		totalSec = stat.TotalReadTime
		avgSec = stat.DayAverageReadTime
		days = stat.ReadDays
	}
	curStreak, _ := ComputeStreaks(func() map[string]int64 {
		if data.AnnualStat != nil {
			return data.AnnualStat.DailyReadTimes
		}
		return nil
	}(), data.Now)

	kpis := [4]struct{ lbl, val string }{
		{ModeLabelCN(mode) + "总时长", FormatDurationShort(totalSec)},
		{"有效天数", fmt.Sprintf("%d天", days)},
		{"自然日均", FormatDurationShort(avgSec)},
		{"连续阅读", fmt.Sprintf("%d天", curStreak)},
	}
	labelTop := clampInt(kpiH/9, 10, 16)
	valueBottom := clampInt(kpiH/8, 10, 16)
	for i, k := range kpis {
		kx := pad + i*(cardW+kgap)
		c.StrokeRoundedRect(kx, cy, cardW, kpiH, 12, 2, 0x22, 0xFF)
		c.DrawText(kLbl, k.lbl, kx+kPad, cy+labelTop, 0x55, 0)
		kVal := fitFaceToWidth(fb, ui.FontSans, k.val, cardW-2*kPad, kValSize, 16)
		valY := cy + kpiH - kVal.Metrics().Height.Ceil() - valueBottom
		if minY := cy + labelTop + kLbl.Metrics().Height.Ceil() + 4; valY < minY {
			valY = minY
		}
		c.DrawText(kVal, k.val, kx+kPad, valY, 0x08, 1)
	}
	cy += kpiH + gap

	// Annual heatmap block
	now := data.Now.In(beijingLoc)
	c.DrawText(hmTitle, fmt.Sprintf("%d 年度阅读热力图", now.Year()), pad, cy, 0x11, 1)
	cy += hmTitleH
	var daily map[string]int64
	var gears []int64
	if data.AnnualStat != nil {
		daily = data.AnnualStat.DailyReadTimes
		gears = data.AnnualStat.ReadTimeGears
	}
	DrawAnnualHeatmap(c, fb, image.Rect(pad, cy, pad+cw, cy+hmH), now.Year(), daily, gears, beijingLoc)
	cy += hmH + gap

	// Period trend bar chart
	pts := BuildBarPoints(stat, mode, beijingLoc)
	DrawBarChart(c, fb, image.Rect(pad, cy, pad+cw, cy+barsH), pts, ModeLabelCN(mode)+"阅读趋势")
	cy += barsH + gap

	// Top 3 longest books use the remaining body height above the footer.
	var topBars []HBarItem
	if stat != nil && len(stat.ReadLongest) > 0 {
		maxT := stat.ReadLongest[0].ReadTime
		if maxT <= 0 {
			maxT = 1
		}
		for i, b := range stat.ReadLongest {
			if i >= 3 {
				break
			}
			topBars = append(topBars, HBarItem{
				Label: fmt.Sprintf("《%s》", b.DisplayTitle()),
				Value: FormatDurationCN(b.ReadTime),
				Ratio: float64(b.ReadTime) / float64(maxT),
			})
		}
	}
	DrawHorizontalBars(c, fb, image.Rect(pad, cy, pad+cw, bodyBottom), topBars, ModeLabelCN(mode)+"阅读最久")

	// Footer
	footFace := mustFace(fb, ui.FontSans, 16)
	foot := fmt.Sprintf("%s · %s  ·  微信读书", now.Format("2006.01.02"), weekdayCN[int(now.Weekday())])
	fw := ui.MeasureString(footFace, foot)
	c.DrawText(footFace, foot, (w-fw)/2, h-pad-18, 0x77, 0)
	return c.Img
}

// renderBookCoverWallpaper renders the current top-read book cover with e-ink dithering + quote + date.
func renderBookCoverWallpaper(fb *ui.FontBook, data WallpaperData, w, h int) *image.Gray {
	pal := wpPaletteFor(data.Config.Contrast)
	c := ui.NewCanvas(w, h, pal.canvas)
	pad := roundInt(float64(w) * 0.065)

	cardRect := image.Rect(pad, roundInt(float64(h)*0.08), w-pad, h-roundInt(float64(h)*0.09))
	rad := 0
	if data.Config.Corner != CornerSquare {
		rad = 36
	}
	c.FillRoundedRect(cardRect.Min.X, cardRect.Min.Y+8, cardRect.Dx(), cardRect.Dy(), rad, 0xC4)
	c.StrokeRoundedRect(cardRect.Min.X, cardRect.Min.Y, cardRect.Dx(), cardRect.Dy(), rad, 2, pal.rule, pal.card)

	cw := cardRect.Dx()
	cx := cardRect.Min.X + cw/2
	curY := cardRect.Min.Y + 48

	// Book cover frame centered
	coverStat, coverMode := effectiveCoverData(data)
	coverW := roundInt(float64(cw) * 0.50)
	coverH := roundInt(float64(coverW) * 1.38)
	coverX := cx - coverW/2
	c.FillRect(coverX+8, curY+8, coverW, coverH, 0xC8)
	if data.TopCover != nil {
		c.StrokeRoundedRect(coverX, curY, coverW, coverH, 0, 2, 0x22, 0xFF)
		grayCover := screensaver.RenderImageToGray(data.TopCover, coverW-4, coverH-4, screensaver.FitFill, true)
		copyGrayAt(c.Img, grayCover, coverX+2, curY+2)
	} else {
		c.StrokeRoundedRect(coverX, curY, coverW, coverH, 8, 2, 0x22, 0xF4)
		f := mustFace(fb, ui.FontSerif, 28)
		lbl := "微信读书"
		if coverStat != nil && len(coverStat.ReadLongest) > 0 {
			lbl = coverStat.ReadLongest[0].DisplayTitle()
		}
		lns := ui.WrapText(f, lbl, coverW-36)
		th := ui.MeasureWrappedHeight(f, lns, 1.35)
		c.DrawWrappedText(f, lns, coverX+18, curY+(coverH-th)/2, 1.35, 0x22, 1)
	}
	curY += coverH + 34

	// Book title + reading time
	titleFace := mustFace(fb, ui.FontSerif, 30)
	metaFace := mustFace(fb, ui.FontSans, 19)
	bookTitle := "最久阅读"
	now := data.Now.In(beijingLoc)
	bookSub := fmt.Sprintf("%s · %s", now.Format("2006.01.02"), weekdayCN[int(now.Weekday())])
	if coverStat != nil && len(coverStat.ReadLongest) > 0 {
		top := coverStat.ReadLongest[0]
		bookTitle = "《" + top.DisplayTitle() + "》"
		var parts []string
		if top.DisplayAuthor() != "" {
			parts = append(parts, top.DisplayAuthor())
		}
		parts = append(parts, ModeLabelCN(coverMode)+"已读 "+FormatDurationCN(top.ReadTime))
		bookSub = strings.Join(parts, "  ·  ")
	}
	bookTitle = truncateToWidth(titleFace, bookTitle, cw-80)
	tw := ui.MeasureString(titleFace, bookTitle)
	c.DrawText(titleFace, bookTitle, cx-tw/2, curY, pal.text, 1)
	curY += titleFace.Metrics().Height.Ceil() + 12

	bookSub = truncateToWidth(metaFace, bookSub, cw-80)
	sw := ui.MeasureString(metaFace, bookSub)
	c.DrawText(metaFace, bookSub, cx-sw/2, curY, pal.muted, 0)
	curY += metaFace.Metrics().Height.Ceil() + 26

	c.DrawHLine(cardRect.Min.X+48, curY, cw-96, 1, pal.rule)
	curY += 20

	// Quote or summary below divider
	quoteStat, quoteMode := effectivePeriodData(data)
	quoteText := BuildFallbackSummary(quoteStat, quoteMode)
	if quoteStat == nil && data.EmptySummary != "" {
		quoteText = data.EmptySummary
	}
	quoteAttr := ""
	if data.Quote != nil && data.Quote.Text != "" {
		quoteText = "“" + data.Quote.Text + "”"
		if data.Quote.BookTitle != "" {
			quoteAttr = "—— 《" + data.Quote.BookTitle + "》"
		}
	}
	drawAutoFitQuote(c, fb, image.Rect(cardRect.Min.X+48, curY, cardRect.Max.X-48, cardRect.Max.Y-30), quoteText, quoteAttr, pal.text, pal.muted)

	// Top header + bottom footer
	hdrFace := mustFace(fb, ui.FontSans, 20)
	hdr := "微信读书"
	c.DrawText(hdrFace, hdr, (w-ui.MeasureString(hdrFace, hdr))/2, roundInt(float64(h)*0.033), pal.text, 1)

	footFace := mustFace(fb, ui.FontSans, 18)
	foot := buildWallpaperFooter(data)
	c.DrawText(footFace, foot, (w-ui.MeasureString(footFace, foot))/2, cardRect.Max.Y+roundInt(float64(h)*0.032), pal.muted, 0)
	return c.Img
}

func drawAutoFitQuote(c *ui.Canvas, fb *ui.FontBook, rect image.Rectangle, quote, attr string, textGray, attrGray uint8) {
	w, h := rect.Dx(), rect.Dy()
	if w < 60 || h < 40 || quote == "" {
		return
	}
	attrH := 0
	attrFace := mustFace(fb, ui.FontSans, clampInt(w/36, 15, 20))
	if attr != "" {
		attrH = attrFace.Metrics().Height.Ceil() + 12
	}
	maxTextH := maxInt(30, h-attrH)

	maxPx := clampInt(w/22, 18, 30)
	minPx := clampInt(w/36, 14, maxPx)
	chosenPx := maxPx
	var lines []string
	for px := maxPx; px >= minPx; px -= 2 {
		f := mustFace(fb, ui.FontSerif, px)
		lns := ui.WrapText(f, quote, w)
		if ui.MeasureWrappedHeight(f, lns, 1.42) <= maxTextH {
			chosenPx = px
			lines = lns
			break
		}
		chosenPx = px
		lines = lns
	}
	qFace := mustFace(fb, ui.FontSerif, chosenPx)
	for len(lines) > 1 && ui.MeasureWrappedHeight(qFace, lines, 1.42) > maxTextH {
		lines = lines[:len(lines)-1]
		r := []rune(lines[len(lines)-1])
		if len(r) > 2 {
			lines[len(lines)-1] = string(r[:len(r)-2]) + "…”"
		}
	}
	totalH := ui.MeasureWrappedHeight(qFace, lines, 1.42) + attrH
	startY := rect.Min.Y + (h-totalH)/2
	if startY < rect.Min.Y {
		startY = rect.Min.Y
	}
	drawnH := c.DrawWrappedText(qFace, lines, rect.Min.X, startY, 1.42, textGray, 0)
	if attr != "" {
		attr = truncateToWidth(attrFace, attr, w)
		aw := ui.MeasureString(attrFace, attr)
		c.DrawText(attrFace, attr, rect.Max.X-aw, startY+drawnH+10, attrGray, 0)
	}
}

func drawOneDateColumn(c *ui.Canvas, fb *ui.FontBook, rect image.Rectangle, now time.Time, pal wpPalette) {
	now = now.In(beijingLoc)
	cx := rect.Min.X + rect.Dx()/2
	dayOfYear := fmt.Sprintf("DAY %d", now.YearDay())
	dayStr := fmt.Sprintf("%02d", now.Day())
	monYear := fmt.Sprintf("%s.%d", monthAbbr[int(now.Month())], now.Year())

	topFace := mustFace(fb, ui.FontSans, clampInt(rect.Dx()/10, 12, 18))
	dayFace := mustFace(fb, ui.FontSans, clampInt(minInt(rect.Dx()/2, rect.Dy()/3), 36, 76))
	monFace := mustFace(fb, ui.FontSans, clampInt(rect.Dx()/9, 13, 20))

	topH := topFace.Metrics().Height.Ceil()
	dayH := dayFace.Metrics().Height.Ceil()
	monH := monFace.Metrics().Height.Ceil()
	gap := maxInt(6, rect.Dy()/22)
	totalH := topH + gap + dayH + gap + monH
	y := rect.Min.Y + (rect.Dy()-totalH)/2

	c.DrawText(topFace, dayOfYear, cx-ui.MeasureString(topFace, dayOfYear)/2, y, pal.muted, 0)
	y += topH + gap
	c.DrawText(dayFace, dayStr, cx-ui.MeasureString(dayFace, dayStr)/2, y, pal.text, 2)
	y += dayH + gap
	c.DrawText(monFace, monYear, cx-ui.MeasureString(monFace, monYear)/2, y, pal.text, 1)
}

func buildWallpaperFooter(data WallpaperData) string {
	parts := []string{data.Now.In(beijingLoc).Format("2006.01.02")}
	if stat, mode := effectivePeriodData(data); stat != nil {
		parts = append(parts, ModeLabelCN(mode)+" "+FormatDurationShort(stat.TotalReadTime))
		parts = append(parts, fmt.Sprintf("有效 %d天", stat.ReadDays))
	}
	return strings.Join(parts, "  ·  ")
}

func blitRounded(dst, src *ui.Canvas, contentRect, cardRect image.Rectangle, cardRadius int, isPoster bool) {
	cw, ch := contentRect.Dx(), contentRect.Dy()
	clipRad := cardRadius
	margin := 2
	if !isPoster {
		padLip := contentRect.Min.X - cardRect.Min.X
		clipRad = maxInt(0, cardRadius-padLip)
		margin = 0
	}
	for row := margin; row < ch-margin; row++ {
		inset := rowInset(row, ch, clipRad)
		left := inset + margin
		right := cw - inset - margin
		if right > left {
			dOff := dst.Img.PixOffset(contentRect.Min.X+left, contentRect.Min.Y+row)
			sOff := src.Img.PixOffset(left, row)
			copy(dst.Img.Pix[dOff:dOff+(right-left)], src.Img.Pix[sOff:sOff+(right-left)])
		}
	}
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

func copyGrayAt(dst, src *image.Gray, dstX, dstY int) {
	if dst == nil || src == nil {
		return
	}
	sb := src.Bounds()
	db := dst.Bounds()
	for y := 0; y < sb.Dy(); y++ {
		dy := dstY + y
		if dy < 0 || dy >= db.Dy() {
			continue
		}
		dx := dstX
		srcX := sb.Min.X
		w := sb.Dx()
		if dx < 0 {
			srcX += -dx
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

// RenderCoverIcon draws the 600x900 Kindle bookshelf cover icon for 微信读书.
// It follows the shared inkapps cover layout: light-paper canvas with a hairline border,
// centered rounded-square icon in the upper area, then title and spaced caption below.
func RenderCoverIcon(fb *ui.FontBook, w, h int) *ui.Canvas {
	const (
		bgCanvas   uint8 = 0xF4
		cardBorder uint8 = 0xC8
		shadowGray uint8 = 0xCC
		iconBlack  uint8 = 0x18
		titleBlack uint8 = 0x11
		subGray    uint8 = 0x66
	)

	c := ui.NewCanvas(w, h, bgCanvas)
	cx := w / 2
	c.StrokeRoundedRect(14, 14, w-28, h-28, 12, 2, cardBorder, bgCanvas)

	// Centerpiece: white rounded-square app tile with a compact reading heatmap.
	iconSz := w * 54 / 100
	iconX := cx - iconSz/2
	iconY := h * 22 / 100
	iconRad := iconSz * 20 / 100
	c.FillRoundedRect(iconX, iconY+10, iconSz, iconSz, iconRad, shadowGray)
	c.StrokeRoundedRect(iconX, iconY, iconSz, iconSz, iconRad, 4, iconBlack, 0xFF)

	cols, rows := 7, 5
	cell, gap := iconSz*8/100, iconSz*24/1000
	gw := cols*cell + (cols-1)*gap
	gh := rows*cell + (rows-1)*gap
	gx := iconX + (iconSz-gw)/2
	gy := iconY + (iconSz-gh)/2
	shades := []uint8{0xE6, 0xC4, 0x96, 0x5A, 0x18}
	pattern := [5][7]int{
		{0, 1, 2, 1, 0, 3, 1},
		{1, 3, 4, 2, 1, 2, 0},
		{2, 4, 3, 1, 2, 4, 3},
		{0, 2, 1, 4, 3, 1, 2},
		{1, 0, 2, 2, 4, 3, 1},
	}
	cellRad := maxInt(2, cell/5)
	for row := 0; row < rows; row++ {
		for col := 0; col < cols; col++ {
			c.FillRoundedRect(gx+col*(cell+gap), gy+row*(cell+gap), cell, cell, cellRad, shades[pattern[row][col]])
		}
	}

	// Bold title below icon, matching the shared horizontal/vertical rhythm.
	titleFace := mustFace(fb, ui.FontSans, w*104/1000)
	title := "微信读书"
	tw := ui.MeasureString(titleFace, title)
	titleY := iconY + iconSz + h*8/100
	c.DrawText(titleFace, title, cx-tw/2, titleY, titleBlack, 2)

	// Spaced caption directly under the title.
	subFace := mustFace(fb, ui.FontSans, w*34/1000)
	sub := "阅 读 统 计 · 锁 屏"
	sw := ui.MeasureString(subFace, sub)
	subY := titleY + titleFace.Metrics().Height.Ceil() + h*2/100
	c.DrawText(subFace, sub, cx-sw/2, subY, subGray, 0)
	return c
}
