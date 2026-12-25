package main

import (
	"fmt"
	"image"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/image/font"

	"github.com/iamzhangjinpeng/inkapps/pkg/ui"
)

var (
	monthAbbr   = []string{"", "Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"}
	weekdayCN   = []string{"周日", "周一", "周二", "周三", "周四", "周五", "周六"}
	defaultGear = []int64{60, 1800, 3600, 10800, 18000}
)

// BarPoint represents a single bucket in a reading duration bar chart.
type BarPoint struct {
	Label   string
	Seconds int64
}

// BuildBarPoints converts ReadDataDetail.ReadTimes into ordered bar points for the given mode.
func BuildBarPoints(d *ReadDataDetail, mode string, loc *time.Location) []BarPoint {
	if d == nil || len(d.ReadTimes) == 0 {
		return nil
	}
	if loc == nil {
		loc = beijingLoc
	}
	type kv struct {
		ts  int64
		sec int64
	}
	items := make([]kv, 0, len(d.ReadTimes))
	for k, v := range d.ReadTimes {
		ts, err := strconv.ParseInt(k, 10, 64)
		if err != nil {
			continue
		}
		items = append(items, kv{ts: ts, sec: v})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].ts < items[j].ts })

	pts := make([]BarPoint, 0, len(items))
	for _, it := range items {
		t := time.Unix(it.ts, 0).In(loc)
		var lbl string
		switch mode {
		case ModeWeekly:
			lbl = weekdayCN[int(t.Weekday())]
		case ModeMonthly:
			lbl = fmt.Sprintf("%d日", t.Day())
		case ModeAnnually:
			lbl = fmt.Sprintf("%d月", int(t.Month()))
		case ModeOverall:
			lbl = fmt.Sprintf("%d", t.Year())
		default:
			lbl = fmt.Sprintf("%d/%d", int(t.Month()), t.Day())
		}
		pts = append(pts, BarPoint{Label: lbl, Seconds: it.sec})
	}
	return pts
}

// DrawBarChart draws a high-contrast monochrome vertical bar chart inside rect.
func DrawBarChart(c *ui.Canvas, fb *ui.FontBook, rect image.Rectangle, pts []BarPoint, title string) {
	if rect.Dx() < 80 || rect.Dy() < 80 {
		return
	}
	x0, y0, w, h := rect.Min.X, rect.Min.Y, rect.Dx(), rect.Dy()

	titleFace := mustFace(fb, ui.FontSans, clampInt(w/36, 16, 26))
	axisFace := mustFace(fb, ui.FontSans, clampInt(w/52, 13, 19))

	topY := y0
	if title != "" {
		c.DrawText(titleFace, title, x0, topY, 0x11, 1)
		topY += titleFace.Metrics().Height.Ceil() + 14
	}

	if len(pts) == 0 {
		emptyFace := mustFace(fb, ui.FontSans, clampInt(w/40, 16, 22))
		msg := "暂无该周期的阅读趋势数据"
		mw := ui.MeasureString(emptyFace, msg)
		c.DrawText(emptyFace, msg, x0+(w-mw)/2, topY+(y0+h-topY)/2-12, 0x77, 0)
		return
	}

	peakSec := int64(0)
	for _, p := range pts {
		if p.Seconds > peakSec {
			peakSec = p.Seconds
		}
	}
	scaleMax := peakSec
	if scaleMax < 1800 {
		scaleMax = 1800 // Minimum 30m Y scale for readability.
	}
	// Round Y ceiling nicely to 30m or 1h step.
	stepSec := int64(1800)
	if scaleMax > 7200 {
		stepSec = 3600
	}
	if scaleMax > 21600 {
		stepSec = 7200
	}
	yMax := ((scaleMax + stepSec - 1) / stepSec) * stepSec

	gridLevels := 3
	axisLabels := make([]string, gridLevels+1)
	yAxisW := 0
	for i := 0; i <= gridLevels; i++ {
		frac := float64(i) / float64(gridLevels)
		valSec := int64(math.Round(float64(yMax) * frac))
		lbl := "0"
		if valSec > 0 {
			lbl = FormatDurationShort(valSec)
		}
		axisLabels[i] = lbl
		if lw := ui.MeasureString(axisFace, lbl); lw > yAxisW {
			yAxisW = lw
		}
	}
	yAxisW += 14
	xAxisH := axisFace.Metrics().Height.Ceil() + 10
	plotX := x0 + yAxisW
	plotW := w - yAxisW - 6
	plotY := topY + 6
	plotH := (y0 + h) - plotY - xAxisH
	if plotW < 40 || plotH < 40 {
		return
	}

	// Horizontal dotted gridlines (0, 33%, 66%, 100%).
	for i := 0; i <= gridLevels; i++ {
		frac := float64(i) / float64(gridLevels)
		gy := plotY + plotH - int(math.Round(float64(plotH)*frac))
		if i == 0 {
			c.DrawHLine(plotX, gy, plotW, 2, 0x22)
		} else {
			drawDottedHLine(c, plotX, gy, plotW, 0xBB)
		}
		lbl := axisLabels[i]
		lw := ui.MeasureString(axisFace, lbl)
		c.DrawText(axisFace, lbl, plotX-lw-10, gy-axisFace.Metrics().Height.Ceil()/2, 0x66, 0)
	}

	// Bars
	n := len(pts)
	slotW := float64(plotW) / float64(n)
	barW := int(math.Floor(slotW * 0.62))
	if barW < 4 {
		barW = 4
	}
	if barW > 46 {
		barW = 46
	}
	barRad := minInt(barW/3, 6)

	// Decide x-axis label stride so labels never overlap.
	labelStride := 1
	if n > 14 {
		labelStride = 7
	} else if n > 8 {
		labelStride = 2
	}

	for i, p := range pts {
		cx := plotX + int(math.Round((float64(i)+0.5)*slotW))
		bx := cx - barW/2
		if p.Seconds > 0 {
			bh := int(math.Round(float64(plotH) * float64(p.Seconds) / float64(yMax)))
			if bh < 3 {
				bh = 3
			}
			by := plotY + plotH - bh
			gray := uint8(0x28)
			if peakSec > 0 && p.Seconds == peakSec {
				gray = 0x08
			}
			c.FillRoundedRect(bx, by, barW, bh, barRad, gray)
			// Flatten bottom corners cleanly on the baseline.
			if bh > barRad {
				c.FillRect(bx, plotY+plotH-barRad, barW, barRad, gray)
			}
		}
		if i%labelStride == 0 {
			lw := ui.MeasureString(axisFace, p.Label)
			lx := clampInt(cx-lw/2, plotX, plotX+plotW-lw)
			c.DrawText(axisFace, p.Label, lx, plotY+plotH+6, 0x55, 0)
		}
	}
}

// HeatmapLevel maps daily reading seconds to 0..4 grayscale intensity using readTimeGears.
func HeatmapLevel(sec int64, gears []int64) int {
	if len(gears) < 4 {
		gears = defaultGear
	}
	if sec < gears[0] {
		return 0
	}
	if sec < gears[1] {
		return 1
	}
	if sec < gears[2] {
		return 2
	}
	if sec < gears[3] {
		return 3
	}
	return 4
}

// DrawAnnualHeatmap renders a 53-week x 7-day monochrome GitHub-style reading heatmap.
func DrawAnnualHeatmap(c *ui.Canvas, fb *ui.FontBook, rect image.Rectangle, year int, daily map[string]int64, gears []int64, loc *time.Location) {
	if rect.Dx() < 200 || rect.Dy() < 100 {
		return
	}
	if loc == nil {
		loc = beijingLoc
	}
	if year <= 0 {
		year = time.Now().In(loc).Year()
	}

	// Index daily seconds by YYYY-MM-DD.
	byDay := make(map[string]int64, len(daily))
	for k, sec := range daily {
		ts, err := strconv.ParseInt(k, 10, 64)
		if err != nil {
			continue
		}
		key := time.Unix(ts, 0).In(loc).Format("2006-01-02")
		byDay[key] += sec
	}

	// Build 53 columns starting from the Monday on or before Jan 1 of `year`.
	jan1 := time.Date(year, 1, 1, 0, 0, 0, 0, loc)
	dec31 := time.Date(year, 12, 31, 0, 0, 0, 0, loc)
	wd := (int(jan1.Weekday()) + 6) % 7 // Monday = 0 .. Sunday = 6
	gridStart := jan1.AddDate(0, 0, -wd)
	totalDays := int(math.Round(dec31.Sub(gridStart).Hours()/24)) + 1
	numCols := (totalDays + 6) / 7
	if numCols < 52 {
		numCols = 52
	}

	lblFace := mustFace(fb, ui.FontSans, clampInt(rect.Dx()/66, 11, 16))
	lblH := lblFace.Metrics().Height.Ceil()
	leftPad := ui.MeasureString(lblFace, "Wed") + 10
	topPad := lblH + 8
	legendH := lblH + 14

	availW := rect.Dx() - leftPad
	availH := rect.Dy() - topPad - legendH
	if availW < 100 || availH < 40 {
		return
	}

	// Compute cell size and gap.
	gap := 3
	if availW/numCols < 12 {
		gap = 2
	}
	cellW := (availW - gap*(numCols-1)) / numCols
	cellH := (availH - gap*6) / 7
	cell := minInt(cellW, cellH)
	if cell < 4 {
		cell = 4
	}
	if cell > 22 {
		cell = 22
	}
	gridW := numCols*cell + (numCols-1)*gap
	gridH := 7*cell + 6*gap

	ox := rect.Min.X + leftPad + (availW-gridW)/2
	oy := rect.Min.Y + topPad + (availH-gridH)/2

	// 5-level e-ink grayscale palette.
	levels := [5]uint8{0xF0, 0xCC, 0x96, 0x55, 0x11}
	cellRad := minInt(2, cell/4)

	// Draw month labels above first column of each month.
	lastMonth := 0
	lastLabelEnd := -1
	for col := 0; col < numCols; col++ {
		colDate := gridStart.AddDate(0, 0, col*7)
		// Pick first day in column belonging to target year for month header.
		for row := 0; row < 7; row++ {
			d := colDate.AddDate(0, 0, row)
			if d.Year() == year && int(d.Month()) != lastMonth {
				m := int(d.Month())
				if d.Day() <= 7 {
					lastMonth = m
					cx := ox + col*(cell+gap)
					if lastLabelEnd < 0 || cx >= lastLabelEnd+4 {
						lbl := monthAbbr[m]
						c.DrawText(lblFace, lbl, cx, oy-lblH-6, 0x55, 0)
						lastLabelEnd = cx + ui.MeasureString(lblFace, lbl)
					}
				}
				break
			}
		}
		for row := 0; row < 7; row++ {
			d := colDate.AddDate(0, 0, row)
			if d.Year() != year {
				continue
			}
			sec := byDay[d.Format("2006-01-02")]
			lv := HeatmapLevel(sec, gears)
			px := ox + col*(cell+gap)
			py := oy + row*(cell+gap)
			if lv == 0 {
				c.StrokeRoundedRect(px, py, cell, cell, cellRad, 1, 0xD8, levels[0])
			} else {
				c.FillRoundedRect(px, py, cell, cell, cellRad, levels[lv])
			}
		}
	}

	// Weekday labels on left (Mon / Wed / Fri).
	for _, r := range []struct {
		row int
		lbl string
	}{{0, "Mon"}, {2, "Wed"}, {4, "Fri"}} {
		py := oy + r.row*(cell+gap) + (cell-lblH)/2
		lw := ui.MeasureString(lblFace, r.lbl)
		c.DrawText(lblFace, r.lbl, ox-lw-8, py, 0x66, 0)
	}

	// Bottom-right grayscale legend: 少 [][][][][] 多
	ly := oy + gridH + 10
	lessW := ui.MeasureString(lblFace, "少")
	moreW := ui.MeasureString(lblFace, "多")
	box := maxInt(10, minInt(cell, 14))
	legW := lessW + 6 + 5*box + 4*4 + 6 + moreW
	lx := ox + gridW - legW
	c.DrawText(lblFace, "少", lx, ly+(box-lblH)/2, 0x66, 0)
	lx += lessW + 6
	for i := 0; i < 5; i++ {
		if i == 0 {
			c.StrokeRoundedRect(lx, ly, box, box, 2, 1, 0xD8, levels[0])
		} else {
			c.FillRoundedRect(lx, ly, box, box, 2, levels[i])
		}
		lx += box + 4
	}
	c.DrawText(lblFace, "多", lx+2, ly+(box-lblH)/2, 0x66, 0)
}

// DrawAnnualHeatmapWrapped renders the annual heatmap across multiple rows (for example
// two half-year rows) so the sparse 53-week strip can use portrait lockscreen space.
func DrawAnnualHeatmapWrapped(c *ui.Canvas, fb *ui.FontBook, rect image.Rectangle, year int, daily map[string]int64, gears []int64, loc *time.Location, rows int) {
	if rect.Dx() < 200 || rect.Dy() < 120 {
		return
	}
	if rows < 2 {
		rows = 2
	}
	if loc == nil {
		loc = beijingLoc
	}
	if year <= 0 {
		year = time.Now().In(loc).Year()
	}

	byDay := make(map[string]int64, len(daily))
	for k, sec := range daily {
		ts, err := strconv.ParseInt(k, 10, 64)
		if err != nil {
			continue
		}
		key := time.Unix(ts, 0).In(loc).Format("2006-01-02")
		byDay[key] += sec
	}

	jan1 := time.Date(year, 1, 1, 0, 0, 0, 0, loc)
	dec31 := time.Date(year, 12, 31, 0, 0, 0, 0, loc)
	wd := (int(jan1.Weekday()) + 6) % 7
	gridStart := jan1.AddDate(0, 0, -wd)
	totalDays := int(math.Round(dec31.Sub(gridStart).Hours()/24)) + 1
	numCols := (totalDays + 6) / 7
	if numCols < 52 {
		numCols = 52
	}
	colsPerRow := (numCols + rows - 1) / rows

	lblFace := mustFace(fb, ui.FontSans, clampInt(rect.Dx()/66, 11, 16))
	lblH := lblFace.Metrics().Height.Ceil()
	leftPad := ui.MeasureString(lblFace, "Wed") + 10
	rightPad := 4
	rowLabelH := lblH + 8
	rowGap := lblH + 18
	legendH := lblH + 16

	availW := rect.Dx() - leftPad - rightPad
	if availW < 120 {
		return
	}
	gap := 3
	cellW := (availW - gap*(colsPerRow-1)) / colsPerRow
	availH := rect.Dy() - rows*rowLabelH - (rows-1)*rowGap - legendH
	if availH < 40 {
		return
	}
	cellH := (availH - rows*gap*6) / (rows * 7)
	cell := minInt(cellW, cellH)
	if cell < 4 {
		cell = 4
	}
	if cell > 30 {
		cell = 30
	}
	gridH := 7*cell + 6*gap
	gridWMax := colsPerRow*cell + (colsPerRow-1)*gap
	ox := rect.Min.X + leftPad + (availW-gridWMax)/2

	rowBlockH := rowLabelH + gridH
	totalH := rows*rowBlockH + (rows-1)*rowGap + legendH
	startY := rect.Min.Y
	if rect.Dy() > totalH {
		startY += (rect.Dy() - totalH) / 2
	}

	levels := [5]uint8{0xF0, 0xCC, 0x96, 0x55, 0x11}
	cellRad := minInt(2, cell/4)

	lastGridBottom := startY
	lastRowCols := 1
	for r := 0; r < rows; r++ {
		rowStartCol := r * colsPerRow
		rowCols := minInt(colsPerRow, numCols-rowStartCol)
		if rowCols <= 0 {
			break
		}
		lastRowCols = rowCols
		rowTop := startY + r*(rowBlockH+rowGap)
		gridY := rowTop + rowLabelH

		// Month labels at the first column where each month appears in this row.
		lastMonth := 0
		lastLabelEnd := -1
		for local := 0; local < rowCols; local++ {
			col := rowStartCol + local
			colDate := gridStart.AddDate(0, 0, col*7)
			firstMonth := 0
			for day := 0; day < 7; day++ {
				d := colDate.AddDate(0, 0, day)
				if d.Year() == year {
					firstMonth = int(d.Month())
					break
				}
			}
			if firstMonth != 0 && firstMonth != lastMonth {
				lastMonth = firstMonth
				cx := ox + local*(cell+gap)
				if lastLabelEnd < 0 || cx >= lastLabelEnd+4 {
					lbl := monthAbbr[firstMonth]
					c.DrawText(lblFace, lbl, cx, rowTop, 0x55, 0)
					lastLabelEnd = cx + ui.MeasureString(lblFace, lbl)
				}
			}
		}

		// Weekday labels on the left (Mon / Wed / Fri).
		for _, wl := range []struct {
			row int
			lbl string
		}{{0, "Mon"}, {2, "Wed"}, {4, "Fri"}} {
			py := gridY + wl.row*(cell+gap) + (cell-lblH)/2
			lw := ui.MeasureString(lblFace, wl.lbl)
			c.DrawText(lblFace, wl.lbl, ox-lw-8, py, 0x66, 0)
		}

		for local := 0; local < rowCols; local++ {
			col := rowStartCol + local
			colDate := gridStart.AddDate(0, 0, col*7)
			for day := 0; day < 7; day++ {
				d := colDate.AddDate(0, 0, day)
				if d.Year() != year {
					continue
				}
				sec := byDay[d.Format("2006-01-02")]
				lv := HeatmapLevel(sec, gears)
				px := ox + local*(cell+gap)
				py := gridY + day*(cell+gap)
				if lv == 0 {
					c.StrokeRoundedRect(px, py, cell, cell, cellRad, 1, 0xD8, levels[0])
				} else {
					c.FillRoundedRect(px, py, cell, cell, cellRad, levels[lv])
				}
			}
		}
		lastGridBottom = gridY + gridH
	}

	// Bottom-right grayscale legend under the last row.
	lastGridW := lastRowCols*cell + (lastRowCols-1)*gap
	ly := lastGridBottom + 10
	lessW := ui.MeasureString(lblFace, "少")
	moreW := ui.MeasureString(lblFace, "多")
	box := maxInt(10, minInt(cell, 14))
	legW := lessW + 6 + 5*box + 4*4 + 6 + moreW
	lx := ox + lastGridW - legW
	c.DrawText(lblFace, "少", lx, ly+(box-lblH)/2, 0x66, 0)
	lx += lessW + 6
	for i := 0; i < 5; i++ {
		if i == 0 {
			c.StrokeRoundedRect(lx, ly, box, box, 2, 1, 0xD8, levels[0])
		} else {
			c.FillRoundedRect(lx, ly, box, box, 2, levels[i])
		}
		lx += box + 4
	}
	c.DrawText(lblFace, "多", lx+2, ly+(box-lblH)/2, 0x66, 0)
}

// DrawPolarClock24 renders a 24-hour monochrome polar rose reading rhythm chart.
// `hours` is standard 00..23 indexed seconds (use NormalizePreferTime24 first).
func DrawPolarClock24(c *ui.Canvas, fb *ui.FontBook, rect image.Rectangle, hours [24]int64, subtitle string) {
	if rect.Dx() < 160 || rect.Dy() < 160 {
		return
	}
	subFace := mustFace(fb, ui.FontSans, clampInt(rect.Dx()/40, 15, 22))
	subH := 0
	if subtitle != "" {
		subH = subFace.Metrics().Height.Ceil() + 18
	}

	dialH := rect.Dy() - subH
	maxD := minInt(rect.Dx(), dialH)
	outerR := int(float64(maxD) * 0.38)
	if outerR < 50 {
		outerR = 50
	}
	innerR := int(float64(outerR) * 0.25)
	cx := rect.Min.X + rect.Dx()/2
	cy := rect.Min.Y + dialH/2

	// Concentric subtle guide rings.
	for _, frac := range []float64{0.45, 0.72, 1.0} {
		r := innerR + int(math.Round(float64(outerR-innerR)*frac))
		drawCircleOutline(c, cx, cy, r, 0xD8)
	}

	// Find peak hour value.
	maxSec := int64(0)
	for _, v := range hours {
		if v > maxSec {
			maxSec = v
		}
	}

	// Draw 24 radial wedges (00:00 at 12 o'clock / -90 deg, clockwise).
	stepDeg := 360.0 / 24.0
	gapDeg := 2.4
	if maxSec > 0 {
		for h := 0; h < 24; h++ {
			if hours[h] <= 0 {
				continue
			}
			ratio := float64(hours[h]) / float64(maxSec)
			// Mild sqrt boost so low non-zero hours remain visible on e-ink.
			vis := 0.14 + 0.86*math.Pow(ratio, 0.75)
			rEnd := float64(innerR) + float64(outerR-innerR)*vis
			startAngle := (-90.0 + float64(h)*stepDeg + gapDeg/2) * math.Pi / 180.0
			endAngle := (-90.0 + float64(h+1)*stepDeg - gapDeg/2) * math.Pi / 180.0

			// Intensity-coded grayscale fill: darker for peak reading hours.
			gray := uint8(0x9A)
			if ratio >= 0.75 {
				gray = 0x10
			} else if ratio >= 0.45 {
				gray = 0x3A
			} else if ratio >= 0.20 {
				gray = 0x6A
			}
			fillAnnularSector(c, cx, cy, float64(innerR+2), rEnd, startAngle, endAngle, gray)
		}
	}

	// Inner white hub + "24h" label.
	c.FillCircle(cx, cy, innerR, 0xFF)
	drawCircleOutline(c, cx, cy, innerR, 0xCC)
	hubFace := mustFace(fb, ui.FontSans, clampInt(innerR/2, 13, 22))
	hubW := ui.MeasureString(hubFace, "24h")
	c.DrawText(hubFace, "24h", cx-hubW/2, cy-hubFace.Metrics().Height.Ceil()/2, 0x22, 1)

	// Cardinal & intermediate hour ticks + labels (00, 03, 06, 09, 12, 15, 18, 21).
	majorFace := mustFace(fb, ui.FontSans, clampInt(outerR/11, 15, 24))
	minorFace := mustFace(fb, ui.FontSans, clampInt(outerR/15, 11, 16))
	tickIn := float64(outerR) + clampFloat(float64(outerR)*0.03, 2, 4)
	tickOut := float64(outerR) + clampFloat(float64(outerR)*0.09, 5, 10)
	majorHalf := float64(maxInt(ui.MeasureString(majorFace, "00"), majorFace.Metrics().Height.Ceil())) / 2.0
	maxLabelDist := math.Max(tickOut+4, float64(maxD)/2.0-majorHalf-2)
	minorOffset := clampFloat(float64(outerR)*0.18, 12, 24)
	majorOffset := clampFloat(float64(outerR)*0.23, 15, 30)
	for h := 0; h < 24; h += 3 {
		ang := (-90.0 + float64(h)*stepDeg) * math.Pi / 180.0
		cosA, sinA := math.Cos(ang), math.Sin(ang)
		drawLine(c, cx+int(math.Round(cosA*tickIn)), cy+int(math.Round(sinA*tickIn)),
			cx+int(math.Round(cosA*tickOut)), cy+int(math.Round(sinA*tickOut)), 0x88)

		lbl := fmt.Sprintf("%02d", h)
		f := minorFace
		gray := uint8(0x77)
		bold := 0
		labelDist := math.Min(float64(outerR)+minorOffset, maxLabelDist)
		if h%6 == 0 {
			f = majorFace
			gray = 0x11
			bold = 1
			labelDist = math.Min(float64(outerR)+majorOffset, maxLabelDist)
		}
		lw := ui.MeasureString(f, lbl)
		lh := f.Metrics().Height.Ceil()
		lx := cx + int(math.Round(cosA*labelDist)) - lw/2
		ly := cy + int(math.Round(sinA*labelDist)) - lh/2
		c.DrawText(f, lbl, lx, ly, gray, bold)
	}

	if subtitle != "" {
		subText := truncateToWidth(subFace, subtitle, rect.Dx()-24)
		sw := ui.MeasureString(subFace, subText)
		c.DrawText(subFace, subText, rect.Min.X+(rect.Dx()-sw)/2, rect.Min.Y+dialH+4, 0x33, 0)
	}
}

// HBarItem represents one row in a horizontal ranked bar chart.
type HBarItem struct {
	Label string
	Value string
	Ratio float64 // 0..1
}

// DrawHorizontalBars renders a crisp horizontal ranked bar list (e.g. preferCategory or top books).
func DrawHorizontalBars(c *ui.Canvas, fb *ui.FontBook, rect image.Rectangle, items []HBarItem, title string) {
	if rect.Dx() < 120 || rect.Dy() < 60 {
		return
	}
	x0, y0, w, h := rect.Min.X, rect.Min.Y, rect.Dx(), rect.Dy()
	titleFace := mustFace(fb, ui.FontSans, clampInt(w/36, 16, 24))
	rowFace := mustFace(fb, ui.FontSans, clampInt(w/42, 15, 21))
	valFace := mustFace(fb, ui.FontSans, clampInt(w/46, 14, 19))

	cy := y0
	if title != "" {
		c.DrawText(titleFace, title, x0, cy, 0x11, 1)
		cy += titleFace.Metrics().Height.Ceil() + 16
	}
	if len(items) == 0 {
		c.DrawText(rowFace, "暂无偏好分布数据", x0, cy+8, 0x77, 0)
		return
	}

	availH := (y0 + h) - cy
	rowH := minInt(availH/len(items), 66)
	if rowH < 36 {
		rowH = 36
	}
	barH := clampInt(rowH/5, 8, 13)

	for i, it := range items {
		if cy+rowH > y0+h+4 {
			break
		}
		vw := ui.MeasureString(valFace, it.Value)
		lbl := truncateToWidth(rowFace, it.Label, maxInt(60, w-vw-18))
		c.DrawText(rowFace, lbl, x0, cy, 0x18, 0)
		c.DrawText(valFace, it.Value, x0+w-vw, cy+1, 0x55, 0)

		by := cy + rowFace.Metrics().Height.Ceil() + 6
		c.FillRoundedRect(x0, by, w, barH, barH/2, 0xE6)
		ratio := it.Ratio
		if ratio < 0 {
			ratio = 0
		} else if ratio > 1 {
			ratio = 1
		}
		fw := int(math.Round(float64(w) * ratio))
		if fw < barH && ratio > 0 {
			fw = barH
		}
		gray := uint8(0x22)
		if i > 0 {
			gray = uint8(minInt(0x78, 0x22+i*14))
		}
		if fw > 0 {
			c.FillRoundedRect(x0, by, fw, barH, barH/2, gray)
		}
		cy += rowH
	}
}

// AuthorWeight holds a normalized author entry for the monochrome author word cloud.
type AuthorWeight struct {
	Name     string
	Weight   float64 // positive score (seconds or weighted count)
	Count    int
	ReadTime string
}

// ParseDurationCN parses WeRead formatted Chinese durations like "5小时30分钟", "12小时", "45分钟" into seconds.
func ParseDurationCN(s string) int64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	var total int64
	var num int64
	inNum := false
	runes := []rune(s)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		if r >= '0' && r <= '9' {
			num = num*10 + int64(r-'0')
			inNum = true
			continue
		}
		if !inNum {
			continue
		}
		switch r {
		case '天', '日':
			total += num * 86400
		case '小', '时':
			total += num * 3600
			if r == '小' && i+1 < len(runes) && runes[i+1] == '时' {
				i++
			}
		case '分':
			total += num * 60
			if i+1 < len(runes) && runes[i+1] == '钟' {
				i++
			}
		case '秒':
			total += num
		}
		num = 0
		inNum = false
	}
	return total
}

// BuildAuthorWeights extracts sorted author weights from /readdata/detail.
// Uses PreferAuthor first, and supplements/falls back to ReadLongest authors when a short period has few PreferAuthor items.
func BuildAuthorWeights(d *ReadDataDetail) []AuthorWeight {
	if d == nil {
		return nil
	}
	byName := make(map[string]*AuthorWeight)
	add := func(name string, weight float64, count int, rt string) {
		name = cleanAuthorName(name)
		if name == "" {
			return
		}
		if weight <= 0 {
			weight = 1800
		}
		if cur, ok := byName[name]; ok {
			if weight > cur.Weight {
				cur.Weight = weight
			}
			if count > cur.Count {
				cur.Count = count
			}
			if cur.ReadTime == "" {
				cur.ReadTime = rt
			}
			return
		}
		byName[name] = &AuthorWeight{Name: name, Weight: weight, Count: count, ReadTime: rt}
	}

	for idx, a := range d.PreferAuthor {
		sec := ParseDurationCN(a.ReadTime)
		w := float64(sec)
		if w <= 0 {
			if a.Count > 0 {
				w = float64(a.Count) * 7200
			} else {
				w = float64(maxInt(1, 20-idx)) * 3600
			}
		} else if a.Count > 1 {
			w += float64(a.Count-1) * 900
		}
		add(a.Name, w, a.Count, a.ReadTime)
	}

	// Supplement from ReadLongest so short periods (weekly/monthly) always have rich author clouds.
	for _, item := range d.ReadLongest {
		author := cleanAuthorName(item.DisplayAuthor())
		if author == "" {
			continue
		}
		if existing, ok := byName[author]; ok {
			if float64(item.ReadTime) > existing.Weight {
				existing.Weight = float64(item.ReadTime)
			}
			continue
		}
		add(author, float64(item.ReadTime), 1, FormatDurationCN(item.ReadTime))
	}

	out := make([]AuthorWeight, 0, len(byName))
	for _, aw := range byName {
		out = append(out, *aw)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Weight != out[j].Weight {
			return out[i].Weight > out[j].Weight
		}
		return out[i].Name < out[j].Name
	})
	return out
}

func cleanAuthorName(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	// Strip common bracketed nationality prefixes like "[法]阿尔贝·加缪" or "（美）雷蒙德·卡佛".
	for _, br := range [][2]rune{{'[', ']'}, {'【', '】'}, {'(', ')'}, {'（', '）'}} {
		runes := []rune(s)
		if len(runes) > 3 && runes[0] == br[0] {
			for i := 1; i < len(runes) && i <= 6; i++ {
				if runes[i] == br[1] {
					s = strings.TrimSpace(string(runes[i+1:]))
					break
				}
			}
		}
	}
	// Take primary author when multiple co-authors are separated by punctuation.
	for _, sep := range []string{"/", "、", ",", "，"} {
		if idx := strings.Index(s, sep); idx > 0 {
			s = strings.TrimSpace(s[:idx])
		}
	}
	return s
}

// cleanBookCloudTitle strips edition/series parentheticals and subtitles so
// book titles render cleanly as prominent serif words inside the cloud.
func cleanBookCloudTitle(s string) string {
	s = strings.TrimSpace(s)
	s = strings.Trim(s, "《》")
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	orig := s

	// Strip trailing or inline edition/series notes in parentheses or brackets.
	for _, pair := range [][2]string{{"（", "）"}, {"(", ")"}, {"【", "】"}, {"[", "]"}} {
		for {
			start := strings.Index(s, pair[0])
			if start < 0 {
				break
			}
			end := strings.Index(s[start+len(pair[0]):], pair[1])
			if end < 0 {
				break
			}
			cand := strings.TrimSpace(s[:start] + s[start+len(pair[0])+end+len(pair[1]):])
			if cand == "" {
				break
			}
			s = cand
		}
	}

	// Trim subtitles after colon/dash when the main title before it is meaningful.
	for _, sep := range []string{"：", ": ", "——", " — ", " - "} {
		if idx := strings.Index(s, sep); idx > 0 {
			prefix := strings.TrimSpace(s[:idx])
			if len([]rune(prefix)) >= 2 {
				s = prefix
			}
		}
	}

	s = strings.TrimSpace(s)
	s = strings.Trim(s, "《》")
	s = strings.TrimSpace(s)
	if s == "" {
		s = orig
	}
	if rs := []rune(s); len(rs) > 12 {
		trimmed := strings.TrimRight(string(rs[:12]), " 、，,·:：-—")
		if trimmed != "" {
			s = trimmed
		} else {
			s = string(rs[:12])
		}
	}
	return s
}

// BuildPeriodBookWeights extracts sorted book weights from /readdata/detail ReadLongest.
func BuildPeriodBookWeights(d *ReadDataDetail) []AuthorWeight {
	if d == nil || len(d.ReadLongest) == 0 {
		return nil
	}
	byTitle := make(map[string]*AuthorWeight, len(d.ReadLongest))
	for idx, item := range d.ReadLongest {
		title := cleanBookCloudTitle(item.DisplayTitle())
		if title == "" || title == "未命名书籍" {
			continue
		}
		w := float64(item.ReadTime)
		if w <= 0 {
			w = float64(maxInt(1, 24-idx)) * 1800
		}
		if cur, ok := byTitle[title]; ok {
			if w > cur.Weight {
				cur.Weight = w
				cur.ReadTime = FormatDurationCN(item.ReadTime)
			}
			continue
		}
		byTitle[title] = &AuthorWeight{
			Name:     title,
			Weight:   w,
			Count:    1,
			ReadTime: FormatDurationCN(item.ReadTime),
		}
	}
	out := make([]AuthorWeight, 0, len(byTitle))
	for _, bw := range byTitle {
		out = append(out, *bw)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Weight != out[j].Weight {
			return out[i].Weight > out[j].Weight
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// BuildBookshelfBookWeights extracts sorted book weights from /shelf/sync or /book/recommend entries.
func BuildBookshelfBookWeights(books []BookshelfBook, source string) []AuthorWeight {
	if len(books) == 0 {
		return nil
	}
	n := len(books)
	byTitle := make(map[string]*AuthorWeight, n)
	for idx, b := range books {
		title := cleanBookCloudTitle(b.Title)
		if title == "" {
			continue
		}
		var w float64
		rank := maxInt(1, n-idx)
		if source == BookCloudSourceRecommend {
			// Recommendations have no read time; keep strict monotonic decay across all items.
			w = math.Pow(float64(rank), 1.45) * 100
		} else {
			// Personal bookshelf: normalize recency rank to [0, 1] (1h max) so large
			// 200-500 book shelves do not drown out actual reading duration while keeping
			// strict monotonic decay across all entries.
			pos := float64(rank) / float64(n)
			w = float64(b.ReadTime) + math.Pow(pos, 1.35)*3600
			if b.Pinned {
				w *= 1.25
			}
			if b.Finished {
				w *= 1.10
			}
		}
		if cur, ok := byTitle[title]; ok {
			if w > cur.Weight {
				cur.Weight = w
			}
			continue
		}
		byTitle[title] = &AuthorWeight{
			Name:     title,
			Weight:   w,
			Count:    1,
			ReadTime: FormatDurationCN(b.ReadTime),
		}
	}
	out := make([]AuthorWeight, 0, len(byTitle))
	for _, bw := range byTitle {
		out = append(out, *bw)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Weight != out[j].Weight {
			return out[i].Weight > out[j].Weight
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// DrawAuthorWordCloud renders a WeRead-inspired monochrome serif author word cloud inside rect.
// Uses deterministic Archimedean spiral collision packing with weight-mapped font sizes,
// 16-level e-ink ink depth, and a soft outer-rim echo halo so the cloud forms an organic oval.
func DrawAuthorWordCloud(c *ui.Canvas, fb *ui.FontBook, rect image.Rectangle, authors []AuthorWeight, title string) {
	drawAuthorWordCloud(c, fb, rect, authors, title, 1.0)
}

// drawAuthorWordCloud is the size-scale-aware implementation behind DrawAuthorWordCloud.
// Fullscreen lockscreen panels pass scale > 1 so the cloud fills the taller hero area
// instead of looking cramped at card-sized font limits.
func drawAuthorWordCloud(c *ui.Canvas, fb *ui.FontBook, rect image.Rectangle, authors []AuthorWeight, title string, scale float64) {
	drawWordCloud(c, fb, rect, authors, title, "暂无该周期的偏好作者数据", scale, 18)
}

// drawBookWordCloud renders a monochrome serif book title word cloud inside rect
// and returns the number of unique book titles placed.
func drawBookWordCloud(c *ui.Canvas, fb *ui.FontBook, rect image.Rectangle, books []AuthorWeight, title, emptyMsg string, scale float64) int {
	if emptyMsg == "" {
		emptyMsg = "暂无可展示的书籍数据"
	}
	return drawWordCloud(c, fb, rect, books, title, emptyMsg, scale, 20)
}

func drawWordCloud(c *ui.Canvas, fb *ui.FontBook, rect image.Rectangle, items []AuthorWeight, title, emptyMsg string, scale float64, maxPrimary int) int {
	if rect.Dx() < 160 || rect.Dy() < 120 {
		return 0
	}
	if scale <= 0 {
		scale = 1.0
	}
	if maxPrimary <= 0 {
		maxPrimary = 18
	}
	x0, y0, w, h := rect.Min.X, rect.Min.Y, rect.Dx(), rect.Dy()
	cloudTop := y0
	if title != "" {
		tFace := mustFace(fb, ui.FontSans, clampInt(w/36, 18, 26))
		c.DrawText(tFace, title, x0, y0, 0x11, 1)
		cloudTop += tFace.Metrics().Height.Ceil() + 12
	}

	cloudRect := image.Rect(x0, cloudTop, x0+w, y0+h)
	if len(items) == 0 {
		emptyFace := mustFace(fb, ui.FontSans, clampInt(w/40, 16, 22))
		mw := ui.MeasureString(emptyFace, emptyMsg)
		c.DrawText(emptyFace, emptyMsg, cloudRect.Min.X+(cloudRect.Dx()-mw)/2, cloudRect.Min.Y+cloudRect.Dy()/2-12, 0x77, 0)
		return 0
	}

	primary := items
	var extras []AuthorWeight
	if len(primary) > maxPrimary {
		extras = primary[maxPrimary:]
		primary = primary[:maxPrimary]
	}
	maxW := primary[0].Weight
	minW := primary[len(primary)-1].Weight
	if maxW <= 0 {
		maxW = 1
	}

	baseDim := minInt(cloudRect.Dx(), int(float64(cloudRect.Dy())*1.25))
	maxPx := clampInt(roundInt(float64(baseDim)/10*scale), roundInt(42*scale), roundInt(96*scale))
	minPx := clampInt(roundInt(float64(baseDim)/28*scale), roundInt(18*scale), roundInt(28*scale))

	type cloudWord struct {
		text      string
		px        int
		gray      uint8
		bold      int
		echo      bool
		startStep int
		phase     float64
	}

	words := make([]cloudWord, 0, len(primary)+36)
	for i, a := range primary {
		var norm float64
		if maxW > minW {
			norm = (a.Weight - minW) / (maxW - minW)
		} else {
			norm = 1.0 - float64(i)/float64(maxInt(1, len(primary)))*0.75
		}
		scaled := math.Pow(clampFloat(norm, 0, 1), 0.72)
		px := minPx + roundInt(float64(maxPx-minPx)*scaled)
		runeLen := len([]rune(a.Name))
		if runeLen >= 9 {
			px = roundInt(float64(px) * 0.70)
		} else if runeLen >= 7 {
			px = roundInt(float64(px) * 0.78)
		} else if runeLen >= 5 {
			px = roundInt(float64(px) * 0.88)
		}
		px = clampInt(px, minPx, maxPx)
		// Guard against overly long names: shrink further (allowing emergency shrink
		// down to 14px) so narrow 600px fullscreen panels don't drop primary entries.
		// Only overly long names are shrunk; short names keep the enlarged size.
		px = fitAuthorNameSize(fb, a.Name, px, minInt(minPx, 14), cloudRect.Dx()-32)

		gray := uint8(0x68)
		bold := 0
		switch {
		case i < 2:
			gray = 0x08
			bold = 2
		case i < 5:
			gray = 0x22
			bold = 1
		case i < 10:
			gray = 0x48
			bold = 0
		default:
			gray = 0x70
			bold = 0
		}
		st := 12
		if i == 0 {
			st = 0
		}
		words = append(words, cloudWord{
			text:      a.Name,
			px:        px,
			gray:      gray,
			bold:      bold,
			startStep: st,
			phase:     float64(i) * 1.15,
		})
	}

	// Outer rim: prefer additional unique items (e.g. books #21..#52 in shelf/recommend)
	// so large collections show 25-40+ distinct titles; when the extra pool is empty or
	// very small (< 6), top up the outer halo with soft echo repeats so the transition
	// from 20 -> 21 items stays visually balanced.
	if len(extras) > 0 {
		maxExtras := minInt(len(extras), roundInt(32*scale))
		half := (maxExtras + 1) / 2
		for i := 0; i < maxExtras; i++ {
			a := extras[i]
			pass := 0
			gray := uint8(0x88)
			st := 45
			if i >= half && maxExtras >= 6 {
				pass = 1
				gray = 0xAE
				st = 85
			}
			px := clampInt(minPx-2-pass*3, roundInt(14*scale), roundInt(22*scale))
			px = fitAuthorNameSize(fb, a.Name, px, minInt(px, 14), cloudRect.Dx()-32)
			words = append(words, cloudWord{
				text:      a.Name,
				px:        px,
				gray:      gray,
				bold:      0,
				echo:      false,
				startStep: st,
				phase:     float64(i*3+pass*7) * 0.85,
			})
		}
		if maxExtras < 6 {
			topUp := minInt(len(primary), roundInt(10*scale))
			for i := 0; i < topUp; i++ {
				a := primary[i]
				px := clampInt(minPx-6, roundInt(13*scale), roundInt(18*scale))
				words = append(words, cloudWord{
					text:      a.Name,
					px:        px,
					gray:      0xC2,
					bold:      0,
					echo:      true,
					startStep: 95,
					phase:     float64(i*3+7) * 0.85,
				})
			}
		}
	} else {
		echoLimit := minInt(len(primary), roundInt(12*scale))
		for pass := 0; pass < 2; pass++ {
			for i := 0; i < echoLimit; i++ {
				a := primary[i]
				px := clampInt(minPx-2-pass*4, roundInt(13*scale), roundInt(20*scale))
				gray := uint8(0xA4)
				if pass == 1 {
					gray = 0xC2
				}
				words = append(words, cloudWord{
					text:      a.Name,
					px:        px,
					gray:      gray,
					bold:      0,
					echo:      true,
					startStep: 90,
					phase:     float64(i*3+pass*7) * 0.85,
				})
			}
		}
	}

	cx := float64(cloudRect.Min.X) + float64(cloudRect.Dx())/2.0
	cy := float64(cloudRect.Min.Y) + float64(cloudRect.Dy())/2.0
	aspectX := float64(cloudRect.Dx()) / float64(maxInt(1, cloudRect.Dy()))
	if aspectX < 1.15 {
		aspectX = 1.15
	}
	if aspectX > 1.75 {
		aspectX = 1.75
	}

	var placed []image.Rectangle
	placedByText := make(map[string][]image.Point, len(items))
	minSameDist := float64(minInt(cloudRect.Dx(), cloudRect.Dy())) * 0.28
	padX, padY := roundInt(10*scale), roundInt(6*scale)
	if len(extras) > 0 {
		padX, padY = roundInt(8*scale), roundInt(5*scale)
	}
	innerBounds := image.Rect(cloudRect.Min.X+8, cloudRect.Min.Y+6, cloudRect.Max.X-8, cloudRect.Max.Y-6)

	overlaps := func(r image.Rectangle) bool {
		for _, p := range placed {
			if r.Overlaps(p) {
				return true
			}
		}
		return false
	}
	tooCloseToSame := func(text string, x, y int) bool {
		for _, pt := range placedByText[text] {
			if math.Hypot(float64(x-pt.X), float64(y-pt.Y)) < minSameDist {
				return true
			}
		}
		return false
	}

	for _, wd := range words {
		face := mustFace(fb, ui.FontSerif, wd.px)
		tw := ui.MeasureString(face, wd.text)
		th := face.Metrics().Height.Ceil()
		if tw <= 0 || th <= 0 || tw > innerBounds.Dx()-12 || th > innerBounds.Dy()-8 {
			continue
		}

		maxSteps := roundInt(560 * scale * scale)
		for step := wd.startStep; step < maxSteps; step++ {
			t := float64(step) * 0.22
			r := 2.4 * t
			angle := t + wd.phase
			px := int(math.Round(cx+r*math.Cos(angle)*aspectX)) - tw/2
			py := int(math.Round(cy+r*math.Sin(angle))) - th/2

			box := image.Rect(px, py, px+tw, py+th)
			if !box.In(innerBounds) {
				continue
			}
			if wd.echo && tooCloseToSame(wd.text, px+tw/2, py+th/2) {
				continue
			}
			padded := image.Rect(px-padX, py-padY, px+tw+padX, py+th+padY)
			if overlaps(padded) {
				continue
			}
			c.DrawText(face, wd.text, px, py, wd.gray, wd.bold)
			placed = append(placed, padded)
			placedByText[wd.text] = append(placedByText[wd.text], image.Pt(px+tw/2, py+th/2))
			break
		}
	}
	return len(placedByText)
}

// fitAuthorNameSize shrinks an over-wide author name to the largest size that
// fits maxWidth. Size-to-width is close to but not strictly linear (glyph
// advance has discrete steps), so the proportional estimate is rounded and then
// re-measured, stepping down until it actually fits. Names that already fit are
// returned unchanged, and the result never exceeds the input size.
func fitAuthorNameSize(fb *ui.FontBook, name string, px, minPx, maxWidth int) int {
	if px <= minPx || maxWidth <= 0 || name == "" {
		return px
	}
	w := ui.MeasureString(mustFace(fb, ui.FontSerif, px), name)
	if w <= maxWidth || w <= 0 {
		return px
	}
	px = clampInt(roundInt(float64(px)*float64(maxWidth)/float64(w)), minPx, px)
	// The estimate can still be a pixel too large because width is not exactly
	// proportional to size; verify and step down.
	for px > minPx && ui.MeasureString(mustFace(fb, ui.FontSerif, px), name) > maxWidth {
		px--
	}
	return px
}

func clampFloat(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// --- Low-level crisp e-ink vector helpers ---

func drawDottedHLine(c *ui.Canvas, x, y, w int, gray uint8) {
	for px := x; px < x+w; px += 6 {
		c.FillRect(px, y, 2, 1, gray)
	}
}

func drawCircleOutline(c *ui.Canvas, cx, cy, r int, gray uint8) {
	if r <= 0 {
		return
	}
	rf := float64(r)
	for dy := -r - 1; dy <= r+1; dy++ {
		py := cy + dy
		if py < 0 || py >= c.Height() {
			continue
		}
		for dx := -r - 1; dx <= r+1; dx++ {
			px := cx + dx
			if px < 0 || px >= c.Width() {
				continue
			}
			d := math.Abs(math.Hypot(float64(dx), float64(dy)) - rf)
			if d < 0.8 {
				c.BlendGray(px, py, gray, 1.0-d/0.8)
			}
		}
	}
}

func fillAnnularSector(c *ui.Canvas, cx, cy int, rIn, rOut, startAng, endAng float64, gray uint8) {
	if rOut <= rIn {
		return
	}
	rMax := int(math.Ceil(rOut)) + 1
	// Normalize angles into [startAng, endAng] where endAng > startAng.
	for endAng < startAng {
		endAng += 2 * math.Pi
	}
	for dy := -rMax; dy <= rMax; dy++ {
		py := cy + dy
		if py < 0 || py >= c.Height() {
			continue
		}
		for dx := -rMax; dx <= rMax; dx++ {
			px := cx + dx
			if px < 0 || px >= c.Width() {
				continue
			}
			dist := math.Hypot(float64(dx), float64(dy))
			if dist < rIn-0.5 || dist > rOut+0.5 {
				continue
			}
			ang := math.Atan2(float64(dy), float64(dx))
			for ang < startAng {
				ang += 2 * math.Pi
			}
			if ang > endAng {
				continue
			}
			alpha := 1.0
			if dist < rIn+0.5 {
				alpha = math.Min(alpha, dist-(rIn-0.5))
			}
			if dist > rOut-0.5 {
				alpha = math.Min(alpha, (rOut+0.5)-dist)
			}
			c.BlendGray(px, py, gray, alpha)
		}
	}
}

func drawLine(c *ui.Canvas, x0, y0, x1, y1 int, gray uint8) {
	dx := x1 - x0
	dy := y1 - y0
	steps := maxInt(absInt(dx), absInt(dy))
	if steps == 0 {
		c.SetGray(x0, y0, gray)
		return
	}
	for i := 0; i <= steps; i++ {
		x := x0 + dx*i/steps
		y := y0 + dy*i/steps
		c.SetGray(x, y, gray)
	}
}

func mustFace(fb *ui.FontBook, family ui.FontRole, px int) font.Face {
	if px < 10 {
		px = 10
	}
	f, err := fb.Face(family, px)
	if err != nil {
		f, _ = fb.Face(ui.FontSans, px)
	}
	return f
}

// fitFaceToWidth picks the largest font size in [minPx, maxPx] whose rendered text
// fits maxW, preventing KPI values from crossing card borders on narrow screens.
func fitFaceToWidth(fb *ui.FontBook, family ui.FontRole, text string, maxW, maxPx, minPx int) font.Face {
	if minPx < 10 {
		minPx = 10
	}
	if maxPx < minPx {
		maxPx = minPx
	}
	if maxW > 0 {
		for px := maxPx; px >= minPx; px-- {
			f := mustFace(fb, family, px)
			if ui.MeasureString(f, text) <= maxW {
				return f
			}
		}
	}
	return mustFace(fb, family, minPx)
}

func truncateToWidth(face font.Face, s string, maxW int) string {
	if maxW <= 0 || ui.MeasureString(face, s) <= maxW {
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

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func roundInt(v float64) int {
	return int(math.Round(v))
}
