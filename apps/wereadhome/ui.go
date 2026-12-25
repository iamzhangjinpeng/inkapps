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

// Interactive dashboard tabs.
const (
	TabOverview = 0
	TabHeatmap  = 1
	TabRhythm   = 2
	TabRanking  = 3
	TabNotes    = 4
)

var tabLabels = [5]string{"总览", "热力图", "节律", "排行", "笔记"}

// HitTarget maps a touchable rectangle to an action string.
type HitTarget struct {
	Rect   image.Rectangle
	Action string
}

// ScreenLayout holds the rendered dashboard frame and all touch hitboxes.
type ScreenLayout struct {
	Canvas       *ui.Canvas
	Hits         []HitTarget
	ShownQuoteID string
}

// UIState holds transient UI navigation and overlay states.
type UIState struct {
	ShowDashboard bool // false = full-screen lockscreen preview home (default); true = 5-tab reading dashboard
	Tab           int
	Mode          string
	BaseTime      int64 // 0 = current period
	QuoteIdx      int
	ShowMenu      bool
	ConfirmClear  bool
	ShowQR        bool
	QRURL         string
	Notice        string
	Syncing       bool
	SyncErr       bool
	AuthFailed    bool
	Now           time.Time
}

var previewContentOrder = []string{
	ContentAuto,
	ContentHeatmap,
	ContentBar,
	ContentClock,
	ContentAuthor,
	ContentBookCloud,
	ContentBookshelf,
	ContentOverview,
	ContentCover,
}

func contentLabelCN(content string) string {
	switch content {
	case ContentAuto:
		return "自动轮换"
	case ContentHeatmap:
		return "年度热力"
	case ContentBar:
		return "周期柱图"
	case ContentClock:
		return "24h 时钟"
	case ContentAuthor:
		return "作者词云"
	case ContentBookCloud:
		return "书籍词云"
	case ContentBookshelf:
		return "我的书架"
	case ContentOverview:
		return "数据总览"
	case ContentCover:
		return "阅读封面"
	default:
		return "自动轮换"
	}
}

func cyclePreviewContent(cur string, delta int) string {
	idx := 0
	for i, c := range previewContentOrder {
		if c == cur {
			idx = i
			break
		}
	}
	n := len(previewContentOrder)
	return previewContentOrder[(idx+delta%n+n)%n]
}

// RenderDashboard renders the full interactive 微信读书 screen including optional overlays.
func RenderDashboard(fb *ui.FontBook, w, h int, store *WeReadStore, status screensaver.Status, st UIState) *ScreenLayout {
	if st.Now.IsZero() {
		st.Now = time.Now()
	}
	st.Now = st.Now.In(beijingLoc)
	if st.Mode == "" {
		st.Mode = ModeMonthly
	}
	c := ui.NewCanvas(w, h, 0xFF)
	layout := &ScreenLayout{Canvas: c}

	pad := roundInt(float64(w) * 0.045)
	cw := w - 2*pad

	// Explain an empty preview while an existing API key has not produced any cache yet.
	noCacheNotice := ""
	if store.HasAPIKey() && !store.HasCachedData() {
		if st.Syncing {
			noCacheNotice = "正在同步微信读书数据，请稍候…"
		} else {
			noCacheNotice = "暂无本地数据，请打开菜单点「立即同步」"
		}
	}

	// Default home view (matching sibling screensaver apps like onepage/danxiangli):
	// full-screen live lockscreen preview with top-left close badge and top-right menu badge.
	if !st.ShowDashboard {
		pstore := store
		userCfg := store.Config()
		isSample := !store.HasAPIKey() && !store.HasCachedData()
		if isSample {
			pstore = buildSamplePreviewStore(st.Now, userCfg)
		}
		// Match onepage/danxiangli badge geometry: top-left exit, top-right menu.
		scale := func(dp int) int {
			v := roundInt(float64(dp) * float64(minInt(w, h)) / 480.0)
			if v < 1 && dp > 0 {
				return 1
			}
			return v
		}
		badgeSz := scale(36)
		margin := scale(18)
		padHit := scale(20)
		exitX, exitY := margin, margin
		menuX, menuY := w-margin-badgeSz, margin
		showBadges := !st.ShowMenu && !st.ShowQR

		wpData := wallpaperDataFor(pstore, st.Now, pstore.Config().SleepSeq+1)
		if noCacheNotice != "" {
			wpData.EmptySummary = "尚未同步微信读书数据"
		}
		if showBadges {
			wpData.PreviewTopInset = margin + badgeSz + scale(8)
		}
		c.Img = RenderWallpaper(fb, wpData, w, h)

		if showBadges {
			c.DrawCloseBadge(exitX, exitY, badgeSz)
			c.DrawMenuBadge(menuX, menuY, badgeSz)

			screenBounds := image.Rect(0, 0, w, h)
			layout.Hits = append(layout.Hits,
				HitTarget{Rect: image.Rect(exitX-padHit, exitY-padHit, exitX+badgeSz+padHit, exitY+badgeSz+padHit).Intersect(screenBounds), Action: "exit"},
				HitTarget{Rect: image.Rect(menuX-padHit, menuY-padHit, menuX+badgeSz+padHit, menuY+badgeSz+padHit).Intersect(screenBounds), Action: "open_menu"},
			)
		}

		// First-run setup CTA pill at bottom when no API Key and no cache exist yet.
		if isSample && !st.ShowMenu && !st.ShowQR {
			ctaW := minInt(w-80, 440)
			ctaH := 64
			ctaX := (w - ctaW) / 2
			ctaY := h - ctaH - 28
			// Cover the underlying sample footer cleanly with the canvas backdrop so no text peeks out.
			backdropGray := wpPaletteFor(userCfg.Contrast).canvas
			c.FillRect(0, ctaY-22, w, h-(ctaY-22), backdropGray)
			c.FillRoundedRect(ctaX, ctaY, ctaW, ctaH, 14, 0x11)
			cf := mustFace(fb, ui.FontSans, 22)
			lbl := "扫码配置微信读书 API Key"
			c.DrawText(cf, lbl, ctaX+(ctaW-ui.MeasureString(cf, lbl))/2, ctaY+(ctaH-cf.Metrics().Height.Ceil())/2, 0xFF, 1)
			layout.Hits = append(layout.Hits, HitTarget{Rect: image.Rect(ctaX, ctaY, ctaX+ctaW, ctaY+ctaH), Action: "open_qr"})
		} else if (st.Notice != "" || noCacheNotice != "") && !st.ShowMenu && !st.ShowQR {
			nf := mustFace(fb, ui.FontSans, 19)
			notice := st.Notice
			if notice == "" {
				notice = noCacheNotice
			}
			msg := truncateToWidth(nf, notice, w-120)
			nw := clampInt(ui.MeasureString(nf, msg)+40, 200, w-80)
			nh := 48
			nx := (w - nw) / 2
			ny := h - nh - 28
			c.FillRoundedRect(nx-2, ny-2, nw+4, nh+4, 14, 0xFF)
			c.StrokeRoundedRect(nx, ny, nw, nh, 12, 2, 0x22, 0xFA)
			c.DrawText(nf, msg, nx+(nw-ui.MeasureString(nf, msg))/2, ny+(nh-nf.Metrics().Height.Ceil())/2, 0x11, 0)
		}

		if st.ShowQR {
			layout.Hits = renderQROverlay(c, fb, w, h, st.QRURL, store.MaskedAPIKey())
		} else if st.ShowMenu {
			layout.Hits = renderSettingsOverlay(c, fb, w, h, store, status, st)
			if st.ConfirmClear {
				layout.Hits = renderClearConfirmOverlay(c, fb, w, h)
			}
		}
		return layout
	}

	onboarding := !store.HasAPIKey() && !store.HasCachedData()
	if st.Notice == "" && noCacheNotice != "" {
		st.Notice = noCacheNotice
	}

	// 1. Top Header Bar
	topH := 86
	brandFace := mustFace(fb, ui.FontSans, clampInt(w/28, 28, 38))
	c.DrawText(brandFace, appName, pad, (topH-brandFace.Metrics().Height.Ceil())/2, 0x08, 2)
	brandW := ui.MeasureString(brandFace, appName)
	subHdrFace := mustFace(fb, ui.FontSans, 17)
	subHdr := "阅读统计锁屏"
	subW := ui.MeasureString(subHdrFace, subHdr)
	segW, segX := 0, w-pad
	if !onboarding {
		segW = minInt(360, w/2-pad)
		segX = w - pad - segW
	}
	// Hide subtitle on narrow screens where it would collide with the period pill.
	if onboarding || pad+brandW+14+subW+10 <= segX {
		c.DrawText(subHdrFace, subHdr, pad+brandW+14, (topH-subHdrFace.Metrics().Height.Ceil())/2+4, 0x66, 0)
	}

	// Period segmented pill tabs on right (hidden during first-run onboarding).
	if !onboarding {
		modes := []string{ModeWeekly, ModeMonthly, ModeAnnually, ModeOverall}
		segH := 56
		segY := (topH - segH) / 2
		c.StrokeRoundedRect(segX, segY, segW, segH, 28, 2, 0x22, 0xFF)
		tabW := segW / 4
		segFace := mustFace(fb, ui.FontSans, 21)
		for i, m := range modes {
			tx := segX + i*tabW
			if m == st.Mode {
				c.FillRoundedRect(tx+3, segY+3, tabW-6, segH-6, 25, 0x11)
				lbl := ModeLabelCN(m)
				lw := ui.MeasureString(segFace, lbl)
				c.DrawText(segFace, lbl, tx+(tabW-lw)/2, segY+(segH-segFace.Metrics().Height.Ceil())/2, 0xFF, 1)
			} else {
				lbl := ModeLabelCN(m)
				lw := ui.MeasureString(segFace, lbl)
				c.DrawText(segFace, lbl, tx+(tabW-lw)/2, segY+(segH-segFace.Metrics().Height.Ceil())/2, 0x22, 0)
			}
			layout.Hits = append(layout.Hits, HitTarget{
				Rect:   image.Rect(tx, segY-8, tx+tabW, segY+segH+8),
				Action: "mode:" + m,
			})
		}
	}
	c.DrawHLine(pad, topH, cw, 2, 0x22)

	// 2. Period Stepper Sub-bar (< 2026年12月 >) + Notice pill
	subY := topH + 12
	subH := 54
	statusMinX := pad
	if onboarding {
		pFace := mustFace(fb, ui.FontSans, 20)
		lbl := "配置 API Key 后可按本周 / 本月 / 本年 / 总计查看阅读统计"
		c.DrawText(pFace, lbl, (w-ui.MeasureString(pFace, lbl))/2, subY+(subH-pFace.Metrics().Height.Ceil())/2, 0x66, 0)
	} else if st.Mode != ModeOverall {
		pLabel := formatPeriodLabel(st.Mode, st.BaseTime, st.Now)
		pFace := mustFace(fb, ui.FontSans, 23)
		pw := ui.MeasureString(pFace, pLabel)
		cx := w / 2
		c.DrawText(pFace, pLabel, cx-pw/2, subY+(subH-pFace.Metrics().Height.Ceil())/2, 0x11, 1)

		prevRect := image.Rect(cx-pw/2-92, subY, cx-pw/2-12, subY+subH)
		nextRect := image.Rect(cx+pw/2+12, subY, cx+pw/2+92, subY+subH)
		statusMinX = nextRect.Max.X + 8
		c.DrawText(pFace, "<", prevRect.Min.X+(prevRect.Dx()-ui.MeasureString(pFace, "<"))/2, subY+(subH-pFace.Metrics().Height.Ceil())/2-1, 0x22, 1)
		layout.Hits = append(layout.Hits, HitTarget{Rect: prevRect, Action: "period:prev"})
		if st.BaseTime > 0 {
			c.DrawText(pFace, ">", nextRect.Min.X+(nextRect.Dx()-ui.MeasureString(pFace, ">"))/2, subY+(subH-pFace.Metrics().Height.Ceil())/2-1, 0x22, 1)
			layout.Hits = append(layout.Hits, HitTarget{Rect: nextRect, Action: "period:next"})
		} else {
			c.DrawText(pFace, ">", nextRect.Min.X+(nextRect.Dx()-ui.MeasureString(pFace, ">"))/2, subY+(subH-pFace.Metrics().Height.Ceil())/2-1, 0xCC, 0)
		}
	} else {
		pFace := mustFace(fb, ui.FontSans, 23)
		lbl := "全部历史阅读总览"
		lw := ui.MeasureString(pFace, lbl)
		c.DrawText(pFace, lbl, (w-lw)/2, subY+(subH-pFace.Metrics().Height.Ceil())/2, 0x11, 1)
		statusMinX = (w+lw)/2 + 8
	}
	// Sync freshness / failure hint on the right side of the stepper bar.
	if !onboarding {
		statusLbl, statusGray := syncStatusLabel(store, store.Config(), st, st.Now)
		if w < 700 {
			if st.AuthFailed {
				statusLbl = "失效·缓存"
			} else if st.SyncErr {
				statusLbl = "失败·缓存"
			}
		}
		statusFace := mustFace(fb, ui.FontSans, clampInt(w/52, 13, 17))
		maxW := w - pad - statusMinX
		if maxW >= 24 {
			statusLbl = truncateToWidth(statusFace, statusLbl, maxW)
			sw := ui.MeasureString(statusFace, statusLbl)
			c.DrawText(statusFace, statusLbl, w-pad-sw, subY+(subH-statusFace.Metrics().Height.Ceil())/2+3, statusGray, 0)
		}
	}

	// Bottom navigation bar geometry
	botH := 104
	botY := h - botH
	c.DrawHLine(0, botY, w, 2, 0x22)

	// Main content area
	contentTop := subY + subH + 12
	contentBot := botY - 14
	if st.Notice != "" {
		noticeH := 42
		contentBot -= noticeH + 8
		nRect := image.Rect(pad, contentBot+8, w-pad, contentBot+8+noticeH)
		c.FillRoundedRect(nRect.Min.X, nRect.Min.Y, nRect.Dx(), nRect.Dy(), 10, 0xF0)
		nFace := mustFace(fb, ui.FontSans, 18)
		msg := truncateToWidth(nFace, st.Notice, nRect.Dx()-28)
		c.DrawText(nFace, msg, nRect.Min.X+14, nRect.Min.Y+(noticeH-nFace.Metrics().Height.Ceil())/2, 0x22, 0)
	}
	contentRect := image.Rect(pad, contentTop, w-pad, contentBot)

	// 3. Render Main Page Content
	curStat := store.GetStat(st.Mode, st.BaseTime)
	heatYear, heatBase := dashboardHeatmapPeriod(st)
	annualStat := store.GetStat(ModeAnnually, heatBase)
	if !store.HasAPIKey() && curStat == nil && annualStat == nil {
		renderOnboardingEmpty(c, fb, contentRect, layout)
	} else {
		switch st.Tab {
		case TabHeatmap:
			renderTabHeatmap(c, fb, contentRect, annualStat, heatYear, st.Now)
		case TabRhythm:
			// Keep the selected period honest: do not silently render annual data under
			// a weekly/monthly header when that period has no rhythm data.
			renderTabRhythm(c, fb, contentRect, curStat)
		case TabRanking:
			renderTabRanking(c, fb, contentRect, curStat)
		case TabNotes:
			renderTabNotes(c, fb, contentRect, store, st, layout)
		default:
			renderTabOverview(c, fb, contentRect, curStat, store, st.Mode, beijingLoc)
		}
	}

	// 4. Bottom Navigation Tabs + Action Buttons (菜单 / 锁屏 / 退出)
	btnH := 62
	btnY := botY + (botH-btnH)/2
	exitW, menuW, syncW := 100, 100, 100
	gapBtn := 10
	if w < 860 {
		exitW, menuW, syncW = 86, 86, 86
	}
	if w < 680 {
		exitW, menuW, syncW = 74, 74, 74
		gapBtn = 6
	}
	rightStart := w - pad - exitW - menuW - syncW - 2*gapBtn

	tabsAreaW := rightStart - pad - 16
	oneTabW := tabsAreaW / 5
	navFace := mustFace(fb, ui.FontSans, clampInt(w/40, 17, 24))
	for i, lbl := range tabLabels {
		tx := pad + i*oneTabW
		lw := ui.MeasureString(navFace, lbl)
		bold := 0
		gray := uint8(0x55)
		if i == st.Tab {
			bold = 2
			gray = 0x08
			c.FillRect(tx+(oneTabW-lw)/2, botY+botH-16, lw, 4, 0x08)
		}
		c.DrawText(navFace, lbl, tx+(oneTabW-lw)/2, botY+(botH-navFace.Metrics().Height.Ceil())/2-4, gray, bold)
		layout.Hits = append(layout.Hits, HitTarget{
			Rect:   image.Rect(tx, botY, tx+oneTabW, h),
			Action: fmt.Sprintf("tab:%d", i),
		})
	}

	btnFace := mustFace(fb, ui.FontSans, clampInt(w/48, 19, 22))
	drawNavBtn := func(x, bw int, label, action string, active bool) {
		if active {
			c.FillRoundedRect(x, btnY, bw, btnH, 12, 0x18)
			c.DrawText(btnFace, label, x+(bw-ui.MeasureString(btnFace, label))/2, btnY+(btnH-btnFace.Metrics().Height.Ceil())/2, 0xFF, 1)
		} else {
			c.StrokeRoundedRect(x, btnY, bw, btnH, 12, 2, 0x33, 0xFF)
			c.DrawText(btnFace, label, x+(bw-ui.MeasureString(btnFace, label))/2, btnY+(btnH-btnFace.Metrics().Height.Ceil())/2, 0x18, 0)
		}
		layout.Hits = append(layout.Hits, HitTarget{
			Rect:   image.Rect(x, btnY-8, x+bw, btnY+btnH+8),
			Action: action,
		})
	}
	drawNavBtn(rightStart, syncW, "锁屏", "close_dashboard", false)
	drawNavBtn(rightStart+syncW+gapBtn, menuW, "菜单", "open_menu", st.ShowMenu)
	drawNavBtn(rightStart+syncW+menuW+2*gapBtn, exitW, "退出", "exit", false)

	// 5. Optional Overlays (Settings Modal or QR Config Modal)
	if st.ShowQR {
		layout.Hits = renderQROverlay(c, fb, w, h, st.QRURL, store.MaskedAPIKey())
	} else if st.ShowMenu {
		layout.Hits = renderSettingsOverlay(c, fb, w, h, store, status, st)
		if st.ConfirmClear {
			layout.Hits = renderClearConfirmOverlay(c, fb, w, h)
		}
	}

	return layout
}

func renderOnboardingEmpty(c *ui.Canvas, fb *ui.FontBook, rect image.Rectangle, layout *ScreenLayout) {
	cx := rect.Min.X + rect.Dx()/2
	cy := rect.Min.Y + rect.Dy()/2 - 140

	titleFace := mustFace(fb, ui.FontSans, 34)
	bodyFace := mustFace(fb, ui.FontSans, 22)
	btnFace := mustFace(fb, ui.FontSans, 24)

	t := "欢迎使用 " + appName
	c.DrawText(titleFace, t, cx-ui.MeasureString(titleFace, t)/2, cy, 0x08, 2)
	cy += 60

	desc := "通过微信读书官方 Skill API Key，查看阅读统计、年度热力图、24h 节律与个人划线，并设为墨水屏锁屏。先配置或预览，再开启锁屏。"
	lines := ui.WrapText(bodyFace, desc, rect.Dx()-100)
	h := c.DrawWrappedText(bodyFace, lines, rect.Min.X+50, cy, 1.48, 0x33, 0)
	cy += h + 16
	note := "非微信读书官方应用，仅只读访问你本人的官方 Skill 数据。"
	noteFace := mustFace(fb, ui.FontSans, 17)
	c.DrawText(noteFace, note, cx-ui.MeasureString(noteFace, note)/2, cy, 0x77, 0)
	cy += 48

	btnW, btnH := 360, 66
	bx := cx - btnW/2
	c.FillRoundedRect(bx, cy, btnW, btnH, 14, 0x11)
	bLabel := "手机扫码配置 API Key"
	c.DrawText(btnFace, bLabel, cx-ui.MeasureString(btnFace, bLabel)/2, cy+(btnH-btnFace.Metrics().Height.Ceil())/2, 0xFF, 1)
	layout.Hits = append(layout.Hits, HitTarget{
		Rect:   image.Rect(bx, cy, bx+btnW, cy+btnH),
		Action: "open_qr",
	})
	cy += btnH + 18
	c.StrokeRoundedRect(bx, cy, btnW, btnH, 14, 2, 0x22, 0xFF)
	pLabel := "先看锁屏预览（示例）"
	c.DrawText(btnFace, pLabel, cx-ui.MeasureString(btnFace, pLabel)/2, cy+(btnH-btnFace.Metrics().Height.Ceil())/2, 0x11, 1)
	layout.Hits = append(layout.Hits, HitTarget{
		Rect:   image.Rect(bx, cy, bx+btnW, cy+btnH),
		Action: "close_dashboard",
	})
}

func renderTabOverview(c *ui.Canvas, fb *ui.FontBook, rect image.Rectangle, d *ReadDataDetail, store *WeReadStore, mode string, loc *time.Location) {
	x0, y0, w, h := rect.Min.X, rect.Min.Y, rect.Dx(), rect.Dy()
	cy := y0

	// 4 KPI Cards
	kpiH := 132
	gap := 14
	cardW := (w - 3*gap) / 4
	totalSec, avgSec := int64(0), int64(0)
	readDays := 0
	cmpText := ModeLabelCN(mode) + "累计"
	if d != nil {
		totalSec = d.TotalReadTime
		avgSec = d.DayAverageReadTime
		readDays = d.ReadDays
		if d.Compare != nil {
			pct := int(math.Round(*d.Compare * 100))
			if pct > 0 {
				cmpText = fmt.Sprintf("↑ 较上期 +%d%%", pct)
			} else if pct < 0 {
				cmpText = fmt.Sprintf("↓ 较上期 %d%%", pct)
			}
		}
	}
	readDayAvg := int64(0)
	if readDays > 0 {
		readDayAvg = totalSec / int64(readDays)
	}
	noteBooks, totalNotes, _ := store.QuoteSummary()

	kpis := [4]struct{ lbl, val, sub string }{
		{"总时长", FormatDurationShort(totalSec), cmpText},
		{"有效天数", fmt.Sprintf("%d天", readDays), "单日满1分钟"},
		{"自然日均", FormatDurationShort(avgSec), "阅读日均 " + FormatDurationShort(readDayAvg)},
		{"累计笔记", fmt.Sprintf("%d条", totalNotes), fmt.Sprintf("历史总计 · %d本", noteBooks)},
	}
	// Narrow 4-column cards cannot fit the long subtitles at readable font sizes;
	// shorten them instead of truncating the numbers away with an ellipsis.
	if cardW < 150 {
		kpis[2].sub = "阅读日均 " + strings.ReplaceAll(FormatDurationShort(readDayAvg), " ", "")
		kpis[3].sub = fmt.Sprintf("历史 · %d本", noteBooks)
	}
	kLblSize := clampInt(cardW/8, 15, 18)
	kLbl := mustFace(fb, ui.FontSans, kLblSize)
	baseValFace := mustFace(fb, ui.FontSans, 30)
	baseValH := baseValFace.Metrics().Height.Ceil()
	kSubSize := clampInt(cardW/9, 13, 16)
	if cardW < 150 {
		kSubSize = 13
	}
	kSub := mustFace(fb, ui.FontSans, kSubSize)
	kPad := 16
	if cardW < 150 {
		kPad = 12
	}
	for i, k := range kpis {
		kx := x0 + i*(cardW+gap)
		c.StrokeRoundedRect(kx, cy, cardW, kpiH, 14, 2, 0x33, 0xFF)
		c.DrawText(kLbl, k.lbl, kx+kPad, cy+16, 0x55, 0)
		kVal := fitFaceToWidth(fb, ui.FontSans, k.val, cardW-2*kPad, 30, 15)
		valY := cy + 46 + maxInt(0, baseValH-kVal.Metrics().Height.Ceil())/2
		c.DrawText(kVal, k.val, kx+kPad, valY, 0x08, 2)
		sub := truncateToWidth(kSub, k.sub, cardW-2*kPad+4)
		c.DrawText(kSub, sub, kx+kPad, cy+96, 0x66, 0)
	}
	cy += kpiH + 28

	// Bar chart (middle ~46%)
	barH := roundInt(float64(h-kpiH-28) * 0.52)
	if barH < 240 {
		barH = 240
	}
	pts := BuildBarPoints(d, mode, loc)
	DrawBarChart(c, fb, image.Rect(x0, cy, x0+w, cy+barH), pts, ModeLabelCN(mode)+"阅读时长分布")
	cy += barH + 26

	// Reading vs Listening split bar if available
	if d != nil && d.ReadRate != nil && (d.WRReadTime > 0 || d.WRListenTime > 0) {
		rlFace := mustFace(fb, ui.FontSans, 18)
		ratio := clampFloat(*d.ReadRate/100.0, 0, 1)
		lbl := fmt.Sprintf("文字阅读 %s (%.0f%%)  ·  听书 %s", FormatDurationCN(d.WRReadTime), *d.ReadRate, FormatDurationCN(d.WRListenTime))
		c.DrawText(rlFace, lbl, x0, cy, 0x33, 0)
		cy += 28
		c.FillRoundedRect(x0, cy, w, 12, 6, 0xDF)
		fw := int(math.Round(float64(w) * ratio))
		if fw > 0 {
			c.FillRoundedRect(x0, cy, fw, 12, 6, 0x18)
		}
		cy += 26
	}

	// Longest read books (top 3 in remaining height)
	remH := (y0 + h) - cy
	if remH >= 140 {
		var items []HBarItem
		if d != nil && len(d.ReadLongest) > 0 {
			maxT := d.ReadLongest[0].ReadTime
			if maxT <= 0 {
				maxT = 1
			}
			for i, b := range d.ReadLongest {
				if i >= 3 {
					break
				}
				lbl := fmt.Sprintf("《%s》", b.DisplayTitle())
				if b.DisplayAuthor() != "" {
					lbl += " · " + b.DisplayAuthor()
				}
				items = append(items, HBarItem{
					Label: lbl,
					Value: FormatDurationCN(b.ReadTime),
					Ratio: float64(b.ReadTime) / float64(maxT),
				})
			}
		}
		DrawHorizontalBars(c, fb, image.Rect(x0, cy, x0+w, y0+h), items, ModeLabelCN(mode)+"阅读最久")
	}
}

func dashboardHeatmapPeriod(st UIState) (year int, baseTime int64) {
	now := st.Now.In(beijingLoc)
	if st.Mode == ModeAnnually && st.BaseTime > 0 {
		t := time.Unix(st.BaseTime, 0).In(beijingLoc)
		return t.Year(), st.BaseTime
	}
	return now.Year(), 0
}

func renderTabHeatmap(c *ui.Canvas, fb *ui.FontBook, rect image.Rectangle, annual *ReadDataDetail, year int, now time.Time) {
	now = now.In(beijingLoc)
	x0, y0, w, h := rect.Min.X, rect.Min.Y, rect.Dx(), rect.Dy()
	cy := y0

	var daily map[string]int64
	var gears []int64
	totalSec, avgSec := int64(0), int64(0)
	readDays := 0
	if annual != nil {
		daily = annual.DailyReadTimes
		gears = annual.ReadTimeGears
		totalSec = annual.TotalReadTime
		avgSec = annual.DayAverageReadTime
		readDays = annual.ReadDays
	}
	streakAnchor := now
	currentStreakLabel := "当前连续阅读"
	if year != now.Year() {
		streakAnchor = time.Date(year, 12, 31, 0, 0, 0, 0, beijingLoc)
		currentStreakLabel = "年末连续阅读"
	}
	curStreak, maxStreak := ComputeStreaks(daily, streakAnchor)

	// Top summary row
	tFace := mustFace(fb, ui.FontSans, 26)
	sFace := mustFace(fb, ui.FontSans, 20)
	c.DrawText(tFace, fmt.Sprintf("%d 年度阅读热力图", year), x0, cy, 0x08, 1)
	right := fmt.Sprintf("%s · %d天", FormatDurationCN(totalSec), readDays)
	c.DrawText(sFace, right, x0+w-ui.MeasureString(sFace, right), cy+4, 0x44, 0)
	cy += 48

	// Annual 53x7 heatmap
	hmH := 260
	DrawAnnualHeatmap(c, fb, image.Rect(x0, cy, x0+w, cy+hmH), year, daily, gears, beijingLoc)
	cy += hmH + 26

	// 3 Streak & Average cards
	kpiH := 112
	gap := 14
	cardW := (w - 2*gap) / 3
	kpis := [3]struct{ lbl, val string }{
		{currentStreakLabel, fmt.Sprintf("%d 天", curStreak)},
		{"年内最长连续", fmt.Sprintf("%d 天", maxStreak)},
		{"年度自然日均", FormatDurationShort(avgSec)},
	}
	kLbl := mustFace(fb, ui.FontSans, 18)
	kVal := mustFace(fb, ui.FontSans, 30)
	for i, k := range kpis {
		kx := x0 + i*(cardW+gap)
		c.StrokeRoundedRect(kx, cy, cardW, kpiH, 12, 2, 0x33, 0xFA)
		c.DrawText(kLbl, k.lbl, kx+18, cy+16, 0x55, 0)
		c.DrawText(kVal, k.val, kx+18, cy+52, 0x08, 2)
	}
	cy += kpiH + 30

	// Monthly distribution bar chart
	if (y0+h)-cy >= 180 {
		pts := BuildBarPoints(annual, ModeAnnually, beijingLoc)
		DrawBarChart(c, fb, image.Rect(x0, cy, x0+w, y0+h), pts, "月度阅读总时长")
	}
}

func renderTabRhythm(c *ui.Canvas, fb *ui.FontBook, rect image.Rectangle, d *ReadDataDetail) {
	x0, y0, w, h := rect.Min.X, rect.Min.Y, rect.Dx(), rect.Dy()
	var hours [24]int64
	sub := "暂无 24 小时阅读时段数据"
	if d != nil {
		hours = NormalizePreferTime24(d.PreferTime)
		sH, eH, peak := PeakReadingWindow(hours)
		if d.PreferTimeWord != "" && peak > 0 {
			sub = fmt.Sprintf("%s · %02d:00–%02d:00 最活跃", d.PreferTimeWord, sH, eH)
		} else if peak > 0 {
			sub = fmt.Sprintf("高峰阅读时段：%02d:00–%02d:00", sH, eH)
		} else if d.PreferTimeWord != "" {
			sub = d.PreferTimeWord
		}
	}

	dialH := roundInt(float64(h) * 0.68)
	DrawPolarClock24(c, fb, image.Rect(x0, y0, x0+w, y0+dialH), hours, sub)

	// 4 Time-of-day buckets below the clock: 清晨(06-11), 午后(12-17), 晚间(18-23), 深夜(00-05)
	buckets := [4]struct {
		name string
		desc string
		sec  int64
	}{
		{"清晨", "06:00–11:59", sumHours(hours, 6, 12)},
		{"午后", "12:00–17:59", sumHours(hours, 12, 18)},
		{"晚间", "18:00–23:59", sumHours(hours, 18, 24)},
		{"深夜", "00:00–05:59", sumHours(hours, 0, 6)},
	}
	cy := y0 + dialH + 28
	boxH := 124
	gap := 14
	boxW := (w - 3*gap) / 4
	bPad := 16
	if boxW < 150 {
		bPad = 10
	}
	nFace := mustFace(fb, ui.FontSans, 20)
	for i, b := range buckets {
		bx := x0 + i*(boxW+gap)
		c.StrokeRoundedRect(bx, cy, boxW, boxH, 12, 2, 0x33, 0xFA)
		c.DrawText(nFace, b.name, bx+bPad, cy+16, 0x11, 1)
		dFace := fitFaceToWidth(fb, ui.FontSans, b.desc, boxW-2*bPad, 15, 11)
		c.DrawText(dFace, b.desc, bx+bPad, cy+46, 0x66, 0)
		valStr := FormatDurationShort(b.sec)
		vFace := fitFaceToWidth(fb, ui.FontSans, valStr, boxW-2*bPad, 24, 14)
		c.DrawText(vFace, valStr, bx+bPad, cy+76, 0x08, 1)
	}
}

func renderTabRanking(c *ui.Canvas, fb *ui.FontBook, rect image.Rectangle, d *ReadDataDetail) {
	x0, y0, w, h := rect.Min.X, rect.Min.Y, rect.Dx(), rect.Dy()
	cy := y0

	// Top 48%: WeRead-style Serif Author Word Cloud for the currently selected period.
	authors := BuildAuthorWeights(d)
	cloudH := roundInt(float64(h) * 0.48)
	cloudTitle := "偏好作者词云"
	if len(authors) > 0 {
		cloudTitle = fmt.Sprintf("偏好作者词云 · 最常读 %s", authors[0].Name)
	}
	c.StrokeRoundedRect(x0, cy, w, cloudH, 16, 1, 0xCC, 0xFC)
	DrawAuthorWordCloud(c, fb, image.Rect(x0+18, cy+14, x0+w-18, cy+cloudH-12), authors, cloudTitle)
	cy += cloudH + 22

	// Bottom half: two-column breakdown (Left: 偏好分类, Right: 阅读最久排行).
	botH := (y0 + h) - cy - 40
	if botH < 200 {
		botH = (y0 + h) - cy
	}
	colGap := 26
	colW := (w - colGap) / 2

	var catItems []HBarItem
	if d != nil {
		for i, cat := range d.PreferCategory {
			if i >= 5 || cat.CategoryTitle == "" {
				continue
			}
			valStr := FormatDurationCN(cat.ReadingTime)
			if cat.ReadingCount > 0 {
				valStr = fmt.Sprintf("%d本 · %s", cat.ReadingCount, valStr)
			}
			ratio := cat.Val
			if ratio > 1 {
				ratio = ratio / 100.0
			}
			catItems = append(catItems, HBarItem{
				Label: cat.CategoryTitle,
				Value: valStr,
				Ratio: ratio,
			})
		}
	}
	catTitle := "偏好分类"
	if d != nil && d.PreferCategoryWord != "" {
		catTitle = d.PreferCategoryWord
	}
	DrawHorizontalBars(c, fb, image.Rect(x0, cy, x0+colW, cy+botH), catItems, catTitle)

	var bookItems []HBarItem
	if d != nil && len(d.ReadLongest) > 0 {
		maxT := d.ReadLongest[0].ReadTime
		if maxT <= 0 {
			maxT = 1
		}
		for i, b := range d.ReadLongest {
			if i >= 5 {
				break
			}
			bookItems = append(bookItems, HBarItem{
				Label: fmt.Sprintf("%d. 《%s》", i+1, b.DisplayTitle()),
				Value: FormatDurationCN(b.ReadTime),
				Ratio: float64(b.ReadTime) / float64(maxT),
			})
		}
	}
	DrawHorizontalBars(c, fb, image.Rect(x0+colW+colGap, cy, x0+w, cy+botH), bookItems, "阅读最久排行")
	cy += botH + 8

	// Publishers compact footer.
	if d != nil && len(d.PreferPublisher) > 0 && cy+24 <= y0+h {
		mFace := mustFace(fb, ui.FontSans, 17)
		var pubs []string
		for i, p := range d.PreferPublisher {
			if i >= 4 {
				break
			}
			pubs = append(pubs, fmt.Sprintf("%s(%d本)", p.Name, p.Count))
		}
		line := truncateToWidth(mFace, "常读出版社："+strings.Join(pubs, "  ·  "), w)
		c.DrawText(mFace, line, x0, cy+4, 0x55, 0)
	}
}

func renderTabNotes(c *ui.Canvas, fb *ui.FontBook, rect image.Rectangle, store *WeReadStore, st UIState, layout *ScreenLayout) {
	x0, y0, w, h := rect.Min.X, rect.Min.Y, rect.Dx(), rect.Dy()
	books, totalNotes, _ := store.QuoteSummary()
	quotes := store.VisibleQuotes()
	cfg := store.Config()
	hiddenN := len(cfg.HiddenQuoteIDs)

	// Top summary row
	hdrFace := mustFace(fb, ui.FontSans, 24)
	subFace := mustFace(fb, ui.FontSans, 19)
	c.DrawText(hdrFace, "我的笔记与锁屏金句", x0, y0, 0x08, 1)
	favN := 0
	for _, q := range quotes {
		if containsID(cfg.FavoriteQuoteIDs, q.ID) {
			favN++
		}
	}
	sumStr := fmt.Sprintf("共 %d 本书 · %d 条笔记 · 可见 %d 句 · 已收藏 %d 句", books, totalNotes, len(quotes), favN)
	sumMaxW := w
	if hiddenN > 0 {
		restoreLbl := fmt.Sprintf("已隐藏 %d 句 · 恢复", hiddenN)
		rw := ui.MeasureString(subFace, restoreLbl) + 24
		sumMaxW = maxInt(60, w-rw-12)
		rr := image.Rect(x0+w-rw, y0+30, x0+w, y0+70)
		c.StrokeRoundedRect(rr.Min.X, rr.Min.Y, rr.Dx(), rr.Dy(), 10, 1, 0x55, 0xFF)
		c.DrawText(subFace, restoreLbl, rr.Min.X+12, rr.Min.Y+8, 0x22, 0)
		layout.Hits = append(layout.Hits, HitTarget{Rect: rr, Action: "quote:unhide_all"})
	}
	c.DrawText(subFace, truncateToWidth(subFace, sumStr, sumMaxW), x0, y0+38, 0x55, 0)

	cardTop := y0 + 84
	btnH := 66
	rowGap := 14
	reserve := 2*btnH + rowGap + 24
	cardBot := y0 + h - reserve
	cardRect := image.Rect(x0, cardTop, x0+w, cardBot)
	c.StrokeRoundedRect(cardRect.Min.X, cardRect.Min.Y, cardRect.Dx(), cardRect.Dy(), 18, 2, 0x22, 0xFA)

	if len(quotes) == 0 {
		msg := "暂无已缓存的个人划线。请配置 API Key 后，在「菜单 → 立即同步」中同步你的微信读书笔记。"
		if hiddenN > 0 {
			msg = "当前所有句子都已隐藏。点击右上角「恢复」可重新显示。"
		}
		lns := ui.WrapText(subFace, msg, cardRect.Dx()-80)
		th := ui.MeasureWrappedHeight(subFace, lns, 1.5)
		c.DrawWrappedText(subFace, lns, cardRect.Min.X+40, cardRect.Min.Y+(cardRect.Dy()-th)/2, 1.5, 0x55, 0)
		return
	}

	idx := st.QuoteIdx
	if idx < 0 {
		idx = 0
	}
	idx = idx % len(quotes)
	q := quotes[idx]

	layout.ShownQuoteID = q.ID
	isFav := containsID(cfg.FavoriteQuoteIDs, q.ID)
	badge := "个人划线"
	switch q.Kind {
	case "thought":
		badge = "个人想法"
	case "summary":
		badge = "阅读摘要"
	}
	if isFav {
		badge += " · 已收藏"
	}
	if cfg.PinnedQuoteID != "" && cfg.PinnedQuoteID == q.ID {
		badge += " · 已设为锁屏金句"
	}
	bFace := mustFace(fb, ui.FontSans, 18)
	bw := ui.MeasureString(bFace, badge) + 24
	c.FillRoundedRect(cardRect.Min.X+32, cardRect.Min.Y+28, bw, 34, 17, 0x22)
	c.DrawText(bFace, badge, cardRect.Min.X+44, cardRect.Min.Y+33, 0xFF, 0)

	attr := "—— 《" + q.BookTitle + "》"
	if q.Author != "" {
		attr += " · " + q.Author
	}
	drawAutoFitQuote(c, fb, image.Rect(cardRect.Min.X+44, cardRect.Min.Y+88, cardRect.Max.X-44, cardRect.Max.Y-40),
		"“"+q.Text+"”", attr, 0x11, 0x55)

	// Bottom action buttons (2 rows): 换一条 / 锁屏固定；收藏 / 隐藏。
	by := cardBot + 18
	gap := 18
	halfW := (w - gap) / 2
	btnFace := mustFace(fb, ui.FontSans, 23)
	drawBtn := func(x, y, bw int, label, action string, primary, selected bool) {
		lbl := truncateToWidth(btnFace, label, bw-16)
		if primary {
			c.FillRoundedRect(x, y, bw, btnH, 12, 0x18)
			c.DrawText(btnFace, lbl, x+(bw-ui.MeasureString(btnFace, lbl))/2, y+(btnH-btnFace.Metrics().Height.Ceil())/2, 0xFF, 1)
		} else if selected {
			c.FillRoundedRect(x, y, bw, btnH, 12, 0x11)
			c.DrawText(btnFace, lbl, x+(bw-ui.MeasureString(btnFace, lbl))/2, y+(btnH-btnFace.Metrics().Height.Ceil())/2, 0xFF, 1)
		} else {
			c.StrokeRoundedRect(x, y, bw, btnH, 12, 2, 0x22, 0xFF)
			c.DrawText(btnFace, lbl, x+(bw-ui.MeasureString(btnFace, lbl))/2, y+(btnH-btnFace.Metrics().Height.Ceil())/2, 0x11, 1)
		}
		layout.Hits = append(layout.Hits, HitTarget{Rect: image.Rect(x, y, x+bw, y+btnH), Action: action})
	}

	drawBtn(x0, by, halfW, fmt.Sprintf("换一条 (%d/%d)", idx+1, len(quotes)), "quote:next", false, false)

	pinLbl := "设为锁屏金句"
	pinAction := "quote:pin"
	if cfg.PinnedQuoteID != "" && cfg.PinnedQuoteID == q.ID {
		pinLbl = "取消锁屏固定"
		pinAction = "quote:unpin"
	}
	drawBtn(x0+halfW+gap, by, halfW, pinLbl, pinAction, true, false)

	by2 := by + btnH + rowGap
	favLbl := "收藏此句"
	if isFav {
		favLbl = "已收藏（点击取消）"
	}
	drawBtn(x0, by2, halfW, favLbl, "quote:favorite", false, isFav)
	drawBtn(x0+halfW+gap, by2, halfW, "隐藏此句（不再轮换）", "quote:hide", false, false)
}

type settingsOpt struct {
	lbl, act string
	sel      bool
}

type settingsRow struct {
	label      string
	splitAfter int
	opts       []settingsOpt
}

// lockscreenToggleState highlights the lockscreen switch from actual ownership,
// not from whether the running daemon uses the latest staged binary. Deploying a
// new binary leaves an older daemon alive (BinaryUpdated=true); it still owns the
// lockscreen, so "开启锁屏" must stay selected and "恢复原生" unselected.
func lockscreenToggleState(status screensaver.Status) (ours, native bool) {
	ours = status.IsOwnedBy(appID)
	native = !status.Active && !status.ExternalConflict
	return ours, native
}

func lockscreenStatusText(status screensaver.Status) string {
	if status.IsOwnedBy(appID) {
		return "当前锁屏：" + appName + "已开启"
	}
	if status.Active {
		name := status.OwnerName
		if name == "" {
			name = status.OwnerApp
		}
		if name == "" {
			name = "其他应用"
		}
		return "当前锁屏：" + name + "（开启将自动切换）"
	}
	if status.ExternalConflict {
		return "当前锁屏：其他第三方屏保（请先关闭）"
	}
	return "当前锁屏：Kindle 原生屏保"
}

// settingsBannerText keeps transient sync notices visible inside the settings
// overlay, where the normal home-screen notice pill is not rendered.
func settingsBannerText(status screensaver.Status, syncLbl, notice string) string {
	if notice != "" {
		return notice
	}
	return lockscreenStatusText(status) + " · " + syncLbl
}

func renderSettingsOverlay(c *ui.Canvas, fb *ui.FontBook, w, h int, store *WeReadStore, status screensaver.Status, st UIState) []HitTarget {
	var hits []HitTarget
	cfg := store.Config()

	// Build only the options relevant to the current content + display mode, so
	// every button can stay large, uncrowded, and easy to tap on e-ink.
	var rows []settingsRow

	viewLbl, viewAct := "数据看板", "open_dashboard"
	if st.ShowDashboard {
		viewLbl, viewAct = "锁屏预览", "close_dashboard"
	}
	enableSel, nativeSel := lockscreenToggleState(status)
	rows = append(rows, settingsRow{
		label:      "锁屏开关",
		splitAfter: 2,
		opts: []settingsOpt{
			{"开启锁屏", "ss:enable", enableSel},
			{"恢复原生", "ss:disable", nativeSel},
			{viewLbl, viewAct, false},
		},
	})

	// Nine content options in a uniform 3x3 grid for balanced button widths.
	rows = append(rows, settingsRow{
		label: "展示内容",
		opts: []settingsOpt{
			{"自动轮换", "content:" + ContentAuto, cfg.Content == ContentAuto},
			{"年度热力", "content:" + ContentHeatmap, cfg.Content == ContentHeatmap},
			{"周期柱图", "content:" + ContentBar, cfg.Content == ContentBar},
		},
	})
	rows = append(rows, settingsRow{
		label: "",
		opts: []settingsOpt{
			{"24h 时钟", "content:" + ContentClock, cfg.Content == ContentClock},
			{"作者词云", "content:" + ContentAuthor, cfg.Content == ContentAuthor},
			{"书籍词云", "content:" + ContentBookCloud, cfg.Content == ContentBookCloud},
		},
	})
	rows = append(rows, settingsRow{
		label: "",
		opts: []settingsOpt{
			{"我的书架", "content:" + ContentBookshelf, cfg.Content == ContentBookshelf},
			{"数据总览", "content:" + ContentOverview, cfg.Content == ContentOverview},
			{"阅读封面", "content:" + ContentCover, cfg.Content == ContentCover},
		},
	})

	rows = append(rows, settingsRow{
		label: "呈现方式",
		opts: []settingsOpt{
			{"全屏", "display:" + DisplayFullscreen, cfg.DisplayMode == DisplayFullscreen},
			{"ONE 全屏", "display:" + DisplayOneFullscreen, cfg.DisplayMode == DisplayOneFullscreen},
			{"ONE 卡片", "display:" + DisplayOneCard, cfg.DisplayMode == DisplayOneCard},
		},
	})

	switch cfg.Content {
	case ContentHeatmap:
		kpiLbl := "指标卡：开"
		if cfg.HeatmapHideKPI {
			kpiLbl = "指标卡：关"
		}
		barLbl := "月度分布：开"
		if cfg.HeatmapHideBar {
			barLbl = "月度分布：关"
		}
		rows = append(rows, settingsRow{
			label: "年度热力附加内容",
			opts: []settingsOpt{
				{kpiLbl, "heatkpi:toggle", !cfg.HeatmapHideKPI},
				{barLbl, "heatbar:toggle", !cfg.HeatmapHideBar},
			},
		})
	case ContentBookCloud:
		rows = append(rows, settingsRow{
			label: "书籍词云来源",
			opts: []settingsOpt{
				{"周期阅读", "bookcloudsrc:" + BookCloudSourcePeriod, cfg.BookCloudSource == BookCloudSourcePeriod},
				{"我的书架", "bookcloudsrc:" + BookCloudSourceShelf, cfg.BookCloudSource == BookCloudSourceShelf},
				{"推荐书籍", "bookcloudsrc:" + BookCloudSourceRecommend, cfg.BookCloudSource == BookCloudSourceRecommend},
			},
		})
	case ContentBookshelf:
		rows = append(rows, settingsRow{
			label: "书架来源",
			opts: []settingsOpt{
				{"我的书架", "shelfsrc:" + ShelfSourceMine, cfg.BookshelfSource == ShelfSourceMine},
				{"为你推荐", "shelfsrc:" + ShelfSourceRecommend, cfg.BookshelfSource == ShelfSourceRecommend},
			},
		})
	}

	// Fullscreen heatmap always renders annual data, and fullscreen book cloud with
	// shelf/recommend sources does not depend on period stats, so hide period controls there.
	showPeriodControls := !(cfg.DisplayMode == DisplayFullscreen && cfg.Content == ContentHeatmap) &&
		!(cfg.DisplayMode == DisplayFullscreen && cfg.Content == ContentBookCloud && cfg.BookCloudSource != BookCloudSourcePeriod)
	if showPeriodControls {
		rows = append(rows, settingsRow{
			label: "统计周期",
			opts: []settingsOpt{
				{"本周", "lockmode:" + ModeWeekly, cfg.LockMode == ModeWeekly},
				{"本月", "lockmode:" + ModeMonthly, cfg.LockMode == ModeMonthly},
				{"本年", "lockmode:" + ModeAnnually, cfg.LockMode == ModeAnnually},
				{"总计", "lockmode:" + ModeOverall, cfg.LockMode == ModeOverall},
			},
		})
	}

	// Corner radius only applies to framed card layouts (ONE card or fullscreen book cover).
	// Contrast only applies to ONE modes and fullscreen bookshelf/cover/auto (which includes bookshelf).
	showCornerControls := cfg.DisplayMode == DisplayOneCard ||
		(cfg.DisplayMode == DisplayFullscreen && cfg.Content == ContentCover)
	showContrastControls := cfg.DisplayMode != DisplayFullscreen ||
		cfg.Content == ContentCover || cfg.Content == ContentBookshelf || cfg.Content == ContentAuto
	if showCornerControls {
		rows = append(rows, settingsRow{
			label:      "圆角与对比度",
			splitAfter: 2,
			opts: []settingsOpt{
				{"圆角", "corner:" + CornerRound, cfg.Corner == CornerRound},
				{"直角", "corner:" + CornerSquare, cfg.Corner == CornerSquare},
				{"高对比", "contrast:" + ContrastHigh, cfg.Contrast == ContrastHigh},
				{"经典灰", "contrast:" + ContrastClassic, cfg.Contrast == ContrastClassic},
			},
		})
	} else if showContrastControls {
		rows = append(rows, settingsRow{
			label: "画面对比度",
			opts: []settingsOpt{
				{"高对比", "contrast:" + ContrastHigh, cfg.Contrast == ContrastHigh},
				{"经典灰", "contrast:" + ContrastClassic, cfg.Contrast == ContrastClassic},
			},
		})
	}

	// Quote settings only matter when the selected combination renders a quote:
	// all ONE modes except reading cover (its bottom slot shows the book itself),
	// plus fullscreen reading cover.
	showQuoteControls := cfg.DisplayMode != DisplayFullscreen && cfg.Content != ContentCover ||
		cfg.DisplayMode == DisplayFullscreen && cfg.Content == ContentCover
	if showQuoteControls {
		rows = append(rows, settingsRow{
			label:      "底部金句",
			splitAfter: 2,
			opts: []settingsOpt{
				{"每日一签", "qref:" + QuoteRefreshDaily, cfg.QuoteRefresh == QuoteRefreshDaily},
				{"每次随机", "qref:" + QuoteRefreshRandom, cfg.QuoteRefresh == QuoteRefreshRandom},
				{"划线+想法", "qsrc:" + QuoteSourceAll, cfg.QuoteSource == QuoteSourceAll},
				{"仅想法", "qsrc:" + QuoteSourceThought, cfg.QuoteSource == QuoteSourceThought},
				{"仅摘要", "qsrc:" + QuoteSourceSummary, cfg.QuoteSource == QuoteSourceSummary},
			},
		})
		rows = append(rows, settingsRow{
			label: "",
			opts: []settingsOpt{
				{"全部句库", "favscope:all", !cfg.FavoritesOnly},
				{"仅收藏", "favscope:only", cfg.FavoritesOnly},
			},
		})
	}

	keyLabel := "扫码配 Key"
	if store.HasAPIKey() {
		keyLabel = "更新 Key"
	}
	rows = append(rows, settingsRow{
		label: "账号与数据",
		opts: []settingsOpt{
			{"立即同步", "sync", false},
			{keyLabel, "open_qr", false},
			{"清除 Key 与缓存", "clear_all", false},
		},
	})

	// Choose generous touch button sizing that adapts smoothly to both KPW4 (1072x1448)
	// and smaller Kindles (758x1024 / 600x800), keeping even 11-row ONE sheets on KPW4's
	// full typography tier while shorter sheets still expand via the growth pass below.
	mw := minInt(w-56, 920)
	pad := 36
	topPad := 26
	hdrStep := 58
	bannerH := 52
	bannerStep := 62
	labelGap := 32
	bh := 66
	rowGap := 18
	subGap := 8
	tPx, sPx, bPx := 30, 21, 23

	calcHeight := func(topP, hdrS, banS, lblG, btnH, rowG, subG int) int {
		total := topP + hdrS + banS + topP - 8
		for _, r := range rows {
			if r.label != "" {
				total += lblG
			} else {
				total -= subG
			}
			total += btnH + rowG
		}
		return total - rowG
	}

	maxMH := h - 48
	mh := calcHeight(topPad, hdrStep, bannerStep, labelGap, bh, rowGap, subGap)
	if mh > maxMH {
		// Compact tier 1 (e.g. 758x1024 or 9-row ONE sheet on medium screens).
		mw = minInt(w-40, 900)
		pad = 24
		topPad = 20
		hdrStep = 48
		bannerH = 40
		bannerStep = 50
		labelGap = 26
		bh = 50
		rowGap = 14
		subGap = 6
		tPx, sPx, bPx = 25, 18, 19
		mh = calcHeight(topPad, hdrStep, bannerStep, labelGap, bh, rowGap, subGap)
	}
	if mh > maxMH {
		// Compact tier 2 (e.g. 600x800).
		topPad = 14
		hdrStep = 40
		bannerH = 34
		bannerStep = 42
		labelGap = 22
		bh = 40
		rowGap = 8
		subGap = 4
		tPx, sPx, bPx = 22, 16, 16
		mh = calcHeight(topPad, hdrStep, bannerStep, labelGap, bh, rowGap, subGap)
	}
	if mh > maxMH {
		// Compact tier 3 (e.g. 10-row ONE sheets on 600x800): keep touch targets,
		// trim only paddings, header, and spacing.
		pad = 20
		topPad = 12
		hdrStep = 40
		bannerH = 32
		bannerStep = 36
		labelGap = 16
		bh = 40
		rowGap = 6
		subGap = 4
		tPx, sPx, bPx = 20, 15, 15
		mh = calcHeight(topPad, hdrStep, bannerStep, labelGap, bh, rowGap, subGap)
	}
	// On tall screens (KPW4), short option lists leave a large empty letterbox.
	// Grow the buttons (up to a comfortable e-ink touch height) so the sheet fills
	// the same visual area regardless of how many rows the current content exposes.
	if mh < maxMH && h >= 1100 && len(rows) > 0 {
		targetMH := minInt(maxMH, roundInt(float64(h)*0.90))
		const maxBH = 94
		if bh < maxBH && mh < targetMH {
			add := (targetMH - mh) / len(rows)
			if add < 1 {
				add = 1
			}
			if bh+add > maxBH {
				add = maxBH - bh
			}
			if add > 0 {
				bh += add
				mh = calcHeight(topPad, hdrStep, bannerStep, labelGap, bh, rowGap, subGap)
			}
		}
		// If a short option list still leaves excess letterbox after hitting maxBH,
		// give the rows slightly more breathing room so the sheet fills a balanced span.
		const maxRowGap = 48
		if mh < targetMH && len(rows) > 1 && rowGap < maxRowGap {
			addGap := (targetMH - mh) / (len(rows) - 1)
			if rowGap+addGap > maxRowGap {
				addGap = maxRowGap - rowGap
			}
			if addGap > 0 {
				rowGap += addGap
				mh = calcHeight(topPad, hdrStep, bannerStep, labelGap, bh, rowGap, subGap)
			}
		}
	}
	if mh > maxMH {
		mh = maxMH
	}

	mx := (w - mw) / 2
	my := (h - mh) / 2

	// Dimmed border + crisp white sheet
	c.FillRoundedRect(mx+10, my+10, mw, mh, 24, 0x99)
	c.StrokeRoundedRect(mx, my, mw, mh, 24, 3, 0x11, 0xFF)

	iw := mw - 2*pad
	cy := my + topPad

	tFace := mustFace(fb, ui.FontSans, tPx)
	sFace := mustFace(fb, ui.FontSans, sPx)
	bFace := mustFace(fb, ui.FontSans, bPx)

	c.DrawText(tFace, appName+"设置", mx+pad, cy, 0x08, 2)
	closeW := clampInt(mw/8, 92, 116)
	closeH := maxInt(36, hdrStep-8)
	closeR := image.Rect(mx+mw-pad-closeW, cy-4, mx+mw-pad, cy-4+closeH)
	c.StrokeRoundedRect(closeR.Min.X, closeR.Min.Y, closeR.Dx(), closeR.Dy(), 12, 2, 0x33, 0xFF)
	c.DrawText(bFace, "关闭", closeR.Min.X+(closeR.Dx()-ui.MeasureString(bFace, "关闭"))/2, closeR.Min.Y+(closeR.Dy()-bFace.Metrics().Height.Ceil())/2, 0x11, 0)
	hits = append(hits, HitTarget{Rect: closeR, Action: "close_menu"})
	cy += hdrStep

	// Lockscreen status banner, sync state and transient notices.
	syncLbl, _ := syncStatusLabel(store, cfg, st, st.Now)
	ssLine := truncateToWidth(sFace, settingsBannerText(status, syncLbl, st.Notice), iw-28)
	c.FillRoundedRect(mx+pad, cy, iw, bannerH, 10, 0xF0)
	c.DrawText(sFace, ssLine, mx+pad+14, cy+(bannerH-sFace.Metrics().Height.Ceil())/2, 0x22, 0)
	cy += bannerStep

	for _, r := range rows {
		if r.label != "" {
			c.DrawText(sFace, r.label, mx+pad, cy, 0x44, 1)
			cy += labelGap
		} else {
			cy -= subGap
		}
		gap := 12
		extraSep := 0
		if r.splitAfter > 0 && r.splitAfter < len(r.opts) {
			extraSep = 20
		}
		bw := (iw - gap*(len(r.opts)-1) - extraSep) / len(r.opts)
		bx := mx + pad
		for i, o := range r.opts {
			if i == r.splitAfter && extraSep > 0 {
				sepX := bx + (extraSep-gap)/2
				c.FillRect(sepX, cy+10, 2, maxInt(10, bh-20), 0xBB)
				bx += extraSep
			}
			if o.sel {
				c.FillRoundedRect(bx, cy, bw, bh, 12, 0x11)
				lbl := truncateToWidth(bFace, o.lbl, bw-12)
				c.DrawText(bFace, lbl, bx+(bw-ui.MeasureString(bFace, lbl))/2, cy+(bh-bFace.Metrics().Height.Ceil())/2, 0xFF, 1)
			} else {
				c.StrokeRoundedRect(bx, cy, bw, bh, 12, 2, 0x44, 0xFF)
				lbl := truncateToWidth(bFace, o.lbl, bw-12)
				c.DrawText(bFace, lbl, bx+(bw-ui.MeasureString(bFace, lbl))/2, cy+(bh-bFace.Metrics().Height.Ceil())/2, 0x18, 0)
			}
			hits = append(hits, HitTarget{Rect: image.Rect(bx, cy, bx+bw, cy+bh), Action: o.act})
			bx += bw + gap
		}
		cy += bh + rowGap
	}

	return hits
}

func renderClearConfirmOverlay(c *ui.Canvas, fb *ui.FontBook, w, h int) []HitTarget {
	mw := minInt(w-56, 680)
	if mw < 300 {
		mw = maxInt(w-24, 240)
	}
	pad := clampInt(mw/18, 22, 30)
	mh := clampInt(h/3, 276, 340)
	mx := (w - mw) / 2
	my := (h - mh) / 2

	c.FillRoundedRect(mx+10, my+10, mw, mh, 22, 0x88)
	c.FillRoundedRect(mx, my, mw, mh, 22, 0xFF)
	c.StrokeRoundedRect(mx, my, mw, mh, 22, 3, 0x11, 0xFF)

	titleFace := mustFace(fb, ui.FontSans, clampInt(mw/24, 22, 28))
	bodyFace := mustFace(fb, ui.FontSans, clampInt(mw/32, 16, 19))
	btnFace := mustFace(fb, ui.FontSans, clampInt(mw/28, 17, 21))

	c.DrawText(titleFace, "确认清除？", mx+pad, my+pad, 0x08, 2)
	body := "将删除本机 API Key、阅读统计、金句、书架与封面缓存，此操作不可恢复。"
	lines := ui.WrapText(bodyFace, body, mw-2*pad)
	bodyY := my + pad + titleFace.Metrics().Height.Ceil() + 14
	c.DrawWrappedText(bodyFace, lines, mx+pad, bodyY, 1.4, 0x44, 0)

	bh := clampInt(mh/5, 52, 62)
	by := my + mh - pad - bh
	gap := 14
	bw := (mw - 2*pad - gap) / 2
	cancelR := image.Rect(mx+pad, by, mx+pad+bw, by+bh)
	confirmR := image.Rect(mx+pad+bw+gap, by, mx+mw-pad, by+bh)
	c.StrokeRoundedRect(cancelR.Min.X, cancelR.Min.Y, cancelR.Dx(), cancelR.Dy(), 12, 2, 0x33, 0xFF)
	c.FillRoundedRect(confirmR.Min.X, confirmR.Min.Y, confirmR.Dx(), confirmR.Dy(), 12, 0x11)
	c.DrawText(btnFace, "取消", cancelR.Min.X+(cancelR.Dx()-ui.MeasureString(btnFace, "取消"))/2, cancelR.Min.Y+(cancelR.Dy()-btnFace.Metrics().Height.Ceil())/2, 0x11, 0)
	c.DrawText(btnFace, "确认清除", confirmR.Min.X+(confirmR.Dx()-ui.MeasureString(btnFace, "确认清除"))/2, confirmR.Min.Y+(confirmR.Dy()-btnFace.Metrics().Height.Ceil())/2, 0xFF, 1)
	return []HitTarget{
		{Rect: cancelR, Action: "clear_cancel"},
		{Rect: confirmR, Action: "clear_confirm"},
	}
}

func renderQROverlay(c *ui.Canvas, fb *ui.FontBook, w, h int, url, maskedKey string) []HitTarget {
	// Match sibling apps (wifitransfer/artistwallpaper/inkweb): QR renders at
	// ~184-188dp scaled by min(w,h)/480, then shrinks only if space is tight.
	scale := func(dp int) int {
		v := roundInt(float64(dp) * float64(minInt(w, h)) / 480.0)
		if v < 1 && dp > 0 {
			return 1
		}
		return v
	}
	mw := minInt(w-80, 880)
	mh := minInt(h-120, 980)
	mx := (w - mw) / 2
	my := (h - mh) / 2
	pad := clampInt(scale(30), 22, 68)

	c.FillRoundedRect(mx+10, my+10, mw, mh, 24, 0x99)
	c.StrokeRoundedRect(mx, my, mw, mh, 24, 3, 0x11, 0xFF)

	cx := mx + mw/2
	cy := my + pad
	tFace := mustFace(fb, ui.FontSans, clampInt(scale(18), 22, 40))
	sFace := mustFace(fb, ui.FontSans, clampInt(scale(13), 16, 29))
	uFace := mustFace(fb, ui.FontSans, clampInt(scale(14), 17, 31))
	qBtnFace := mustFace(fb, ui.FontSans, clampInt(scale(15), 18, 32))

	t := "手机扫码配置微信读书 API Key"
	c.DrawText(tFace, t, cx-ui.MeasureString(tFace, t)/2, cy, 0x08, 2)
	cy += tFace.Metrics().Height.Ceil() + clampInt(scale(10), 12, 24)

	desc := "请确保手机与 Kindle 在同一 Wi-Fi 下，扫码打开本地配置页，再按指引从官方页复制 wrk-... 粘贴提交。"
	lns := ui.WrapText(sFace, desc, mw-2*pad)
	cy += c.DrawWrappedText(sFace, lns, mx+pad, cy, 1.4, 0x33, 0) + clampInt(scale(16), 18, 38)

	btnW := minInt(mw-2*pad, maxInt(240, scale(150)))
	btnH := clampInt(scale(44), 58, 96)
	btnY := my + mh - pad - btnH

	urlGap := 0
	urlLineH := 0
	if url != "" {
		urlGap = clampInt(scale(8), 8, 16)
		urlLineH = uFace.Metrics().Height.Ceil()
	}
	keyGap := 0
	keyLineH := 0
	if maskedKey != "" {
		keyGap = clampInt(scale(6), 6, 12)
		keyLineH = sFace.Metrics().Height.Ceil()
	}
	qrGap := clampInt(scale(12), 12, 24)
	availH := btnY - cy - urlLineH - urlGap - keyLineH - keyGap - clampInt(scale(10), 12, 20)
	qrSize := scale(188)
	if maxW := mw - 2*pad - 16; qrSize > maxW {
		qrSize = maxW
	}
	if availH >= 0 && qrSize > availH {
		qrSize = availH
	}
	if qrSize < 0 {
		qrSize = 0
	}

	qrX := cx - qrSize/2
	if qrSize > 0 {
		c.StrokeRoundedRect(qrX-4, cy-4, qrSize+8, qrSize+8, 8, 2, 0xBB, 0xFF)
		if url != "" {
			c.DrawQRCode(url, qrX, cy, qrSize)
		} else {
			c.StrokeRoundedRect(qrX, cy, qrSize, qrSize, 12, 2, 0x44, 0xF4)
			errMsg := "局域网服务未启动，请先连接 Wi-Fi"
			errLines := ui.WrapText(sFace, errMsg, maxInt(qrSize-20, 40))
			errH := len(errLines)*sFace.Metrics().Height.Ceil() + maxInt(0, len(errLines)-1)*4
			errY := cy + (qrSize-errH)/2
			for _, ln := range errLines {
				c.DrawText(sFace, ln, cx-ui.MeasureString(sFace, ln)/2, errY, 0x55, 0)
				errY += sFace.Metrics().Height.Ceil() + 4
			}
		}
		cy += qrSize + qrGap
	}

	if url != "" {
		urlDraw := truncateToWidth(uFace, url, mw-2*pad)
		c.DrawText(uFace, urlDraw, cx-ui.MeasureString(uFace, urlDraw)/2, cy, 0x11, 1)
		cy += urlLineH + urlGap
	}
	if maskedKey != "" {
		ksRaw := "当前已保存 Key：" + maskedKey
		ks := truncateToWidth(sFace, ksRaw, mw-2*pad)
		c.DrawText(sFace, ks, cx-ui.MeasureString(sFace, ks)/2, cy, 0x55, 0)
	}

	bx := cx - btnW/2
	c.FillRoundedRect(bx, btnY, btnW, btnH, 14, 0x18)
	c.DrawText(qBtnFace, "完成并关闭", cx-ui.MeasureString(qBtnFace, "完成并关闭")/2, btnY+(btnH-qBtnFace.Metrics().Height.Ceil())/2, 0xFF, 1)
	return []HitTarget{{Rect: image.Rect(bx, btnY, bx+btnW, btnY+btnH), Action: "close_qr"}}
}

func syncStatusLabel(store *WeReadStore, cfg AppConfig, st UIState, now time.Time) (string, uint8) {
	if st.Syncing {
		return "同步中…", 0x44
	}
	if st.AuthFailed {
		return "Key 失效 · 显示缓存", 0x08
	}
	if st.SyncErr {
		return "同步失败 · 显示缓存", 0x08
	}
	if !store.HasAPIKey() && store.HasCachedData() {
		return "离线缓存", 0x44
	}
	if cfg.LastSyncAt > 0 {
		now = now.In(beijingLoc)
		t := time.Unix(cfg.LastSyncAt, 0).In(beijingLoc)
		if t.Year() == now.Year() && t.YearDay() == now.YearDay() {
			return "今日 " + t.Format("15:04"), 0x44
		}
		if t.Year() == now.Year() {
			return t.Format("01-02 15:04"), 0x44
		}
		return t.Format("2006-01-02 15:04"), 0x44
	}
	if store.HasCachedData() {
		return "本地缓存", 0x55
	}
	return "尚未同步", 0x55
}

func formatPeriodLabel(mode string, baseTime int64, now time.Time) string {
	now = now.In(beijingLoc)
	t := now
	if baseTime > 0 {
		t = time.Unix(baseTime, 0).In(beijingLoc)
	}
	switch mode {
	case ModeWeekly:
		wd := (int(t.Weekday()) + 6) % 7
		mon := t.AddDate(0, 0, -wd)
		sun := mon.AddDate(0, 0, 6)
		return fmt.Sprintf("%d.%02d.%02d – %02d.%02d", mon.Year(), int(mon.Month()), mon.Day(), int(sun.Month()), sun.Day())
	case ModeMonthly:
		return fmt.Sprintf("%d年%d月", t.Year(), int(t.Month()))
	case ModeAnnually:
		return fmt.Sprintf("%d年", t.Year())
	default:
		return "全部历史"
	}
}

func sumHours(hours [24]int64, start, end int) int64 {
	var total int64
	for h := start; h < end && h < 24; h++ {
		total += hours[h]
	}
	return total
}
