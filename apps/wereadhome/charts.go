package main

import (
	"fmt"
	"image"
	"math"
	"sort"
	"strconv"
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
		loc = time.Local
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

	maxSec := int64(0)
	for _, p := range pts {
		if p.Seconds > maxSec {
			maxSec = p.Seconds
		}
	}
	if maxSec < 1800 {
		maxSec = 1800 // Minimum 30m Y scale for readability.
	}
	// Round Y ceiling nicely to 30m or 1h step.
	stepSec := int64(1800)
	if maxSec > 7200 {
		stepSec = 3600
	}
	if maxSec > 21600 {
		stepSec = 7200
	}
	yMax := ((maxSec + stepSec - 1) / stepSec) * stepSec

	yAxisW := ui.MeasureString(axisFace, FormatDurationShort(yMax)) + 14
	xAxisH := axisFace.Metrics().Height.Ceil() + 10
	plotX := x0 + yAxisW
	plotW := w - yAxisW - 6
	plotY := topY + 6
	plotH := (y0 + h) - plotY - xAxisH
	if plotW < 40 || plotH < 40 {
		return
	}

	// Horizontal dotted gridlines (0, 33%, 66%, 100%).
	gridLevels := 3
	for i := 0; i <= gridLevels; i++ {
		frac := float64(i) / float64(gridLevels)
		gy := plotY + plotH - int(math.Round(float64(plotH)*frac))
		if i == 0 {
			c.DrawHLine(plotX, gy, plotW, 2, 0x22)
		} else {
			drawDottedHLine(c, plotX, gy, plotW, 0xBB)
		}
		valSec := int64(math.Round(float64(yMax) * frac))
		lbl := "0"
		if valSec > 0 {
			lbl = FormatDurationShort(valSec)
		}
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
			if p.Seconds == maxSec {
				gray = 0x08
			}
			c.FillRoundedRect(bx, by, barW, bh, barRad, gray)
			// Flatten bottom corners cleanly on the baseline.
			if bh > barRad {
				c.FillRect(bx, plotY+plotH-barRad, barW, barRad, gray)
			}
		}
		if i%labelStride == 0 || (n <= 12) {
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
		loc = time.Local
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
	totalDays := int(dec31.Sub(gridStart).Hours()/24) + 1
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
					c.DrawText(lblFace, monthAbbr[m], cx, oy-lblH-6, 0x55, 0)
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
	for h := 0; h < 24; h += 3 {
		ang := (-90.0 + float64(h)*stepDeg) * math.Pi / 180.0
		cosA, sinA := math.Cos(ang), math.Sin(ang)
		drawLine(c, cx+int(math.Round(cosA*float64(outerR+3))), cy+int(math.Round(sinA*float64(outerR+3))),
			cx+int(math.Round(cosA*float64(outerR+10))), cy+int(math.Round(sinA*float64(outerR+10))), 0x88)

		lbl := fmt.Sprintf("%02d", h)
		f := minorFace
		gray := uint8(0x77)
		bold := 0
		labelDist := float64(outerR + 24)
		if h%6 == 0 {
			f = majorFace
			gray = 0x11
			bold = 1
			labelDist = float64(outerR + 30)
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
