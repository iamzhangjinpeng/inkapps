package main

import (
	"fmt"
	"image"
	"math"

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

type OverlayMode int

const (
	OverlayNone OverlayMode = iota
	OverlaySettings
	OverlayWebManager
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
	meta *WallpaperMeta,
	store *ArtistStore,
	status screensaver.Status,
	overlay OverlayMode,
	webURL string,
	notice string,
) *ScreenLayout {
	scale := func(dp int) int {
		v := int(math.Round(float64(dp) * float64(minInt(w, h)) / 480.0))
		if v < 1 && dp > 0 {
			return 1
		}
		return v
	}

	c := ui.NewCanvas(w, h, grayBackdrop)

	if previewImg != nil {
		copyGrayAt(c.Img, previewImg, 0, 0)
	} else {
		drawEmptyCard(c, fb, w, h, scale, len(store.ListArtists()), notice)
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

	drawBottomBar(c, fb, w, h, scale, meta, store.Style(), status)

	switch overlay {
	case OverlaySettings:
		layout.SettingsHits, layout.PanelRect = drawSettingsOverlay(c, fb, w, h, scale, store, status, meta, notice)
	case OverlayWebManager:
		layout.SettingsHits, layout.PanelRect = drawWebOverlay(c, fb, w, h, scale, webURL, len(store.ListArtists()), notice)
	}
	return layout
}

func drawEmptyCard(c *ui.Canvas, fb *ui.FontBook, w, h int, scale func(int) int, artistCount int, notice string) {
	cardW := int(float64(w) * 0.84)
	cardH := int(float64(h) * 0.56)
	cardX := (w - cardW) / 2
	cardY := (h - cardH) / 2
	rad := scale(24)

	c.FillRoundedRect(cardX, cardY+scale(6), cardW, cardH, rad, grayShadowDark)
	c.StrokeRoundedRect(cardX, cardY, cardW, cardH, rad, 2, grayLightBorder, grayWhite)

	pad := scale(32)
	ix := cardX + pad
	iw := cardW - 2*pad
	cy := cardY + scale(44)

	titleFace := ui.MustFace(fb, ui.FontSerif, scale(24))
	bodyFace := ui.MustFace(fb, ui.FontSans, scale(15))

	c.DrawText(titleFace, fmt.Sprintf("摇滚封面（%d 位歌手）", artistCount), ix, cy, grayBlack, 2)
	cy += titleFace.Metrics().Height.Ceil() + scale(14)
	c.DrawHLine(ix, cy, iw, 2, grayLightDivider)
	cy += scale(24)

	msg := "尚未生成乐队歌词壁纸。\n请连接 Wi-Fi 后，点右上角菜单中的「换一张新壁纸」拉取专辑封面与歌词。"
	lines := ui.WrapText(bodyFace, msg, iw)
	cy += c.DrawWrappedText(bodyFace, lines, ix, cy, 1.45, grayBlack, 0)
	cy += scale(22)

	if notice != "" {
		nLines := ui.WrapText(bodyFace, notice, iw)
		c.DrawWrappedText(bodyFace, nLines, ix, cy, 1.4, grayLightMuted, 0)
	}
}

func drawBottomBar(c *ui.Canvas, fb *ui.FontBook, w, h int, scale func(int) int, meta *WallpaperMeta, style string, status screensaver.Status) {
	barH := scale(34)
	barW := int(float64(w) * 0.88)
	barX := (w - barW) / 2
	barY := h - barH - scale(18)

	c.StrokeRoundedRect(barX, barY, barW, barH, barH/2, 2, grayBlack, grayWhite)

	face := ui.MustFace(fb, ui.FontSans, scale(12))
	stateLabel := "锁屏：未开启"
	if status.IsOwnedBy(appID) {
		stateLabel = "锁屏：已开启"
	} else if status.Active {
		stateLabel = fmt.Sprintf("锁屏：%s", truncateRunes(status.OwnerName, 10))
	}

	styleLabel := "白底卡"
	switch style {
	case StyleFullscreen:
		styleLabel = "全屏"
	case StylePoster:
		styleLabel = "满版卡"
	}

	info := "未生成"
	if meta != nil && meta.ArtistName != "" {
		info = meta.ArtistName + " · " + meta.TrackName
	}

	text := fmt.Sprintf("%s · %s · %s", truncateRunes(info, 18), styleLabel, stateLabel)
	text = truncateToWidth(face, text, maxInt(60, barW-scale(24)))
	tw := ui.MeasureString(face, text)
	c.DrawText(face, text, barX+(barW-tw)/2, barY+(barH-face.Metrics().Height.Ceil())/2, grayBlack, 1)
}

func drawSettingsOverlay(
	c *ui.Canvas,
	fb *ui.FontBook,
	w, h int,
	scale func(int) int,
	store *ArtistStore,
	status screensaver.Status,
	meta *WallpaperMeta,
	notice string,
) ([]HitRegion, image.Rectangle) {
	panelW := int(float64(w) * 0.84)
	pad := scale(20)
	btnH := scale(38)
	gap := scale(10)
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
	artistCnt := len(store.ListArtists())
	rows := []rowDef{
		{
			title: "系统锁屏开关",
			items: []rowItem{
				{"开启摇滚封面", "ss:enable", isOn},
				{"关闭恢复原生", "ss:disable", !status.Active},
			},
		},
		{
			title: "壁纸样式",
			items: []rowItem{
				{"全屏", "style:fullscreen", store.Style() == StyleFullscreen},
				{"白底卡", "style:card", store.Style() == StyleCard},
				{"满版卡", "style:poster", store.Style() == StylePoster},
			},
		},
		{
			title: "卡片边角 / 配色",
			items: []rowItem{
				{"圆角", "corner:round", store.Corner() == CornerRound},
				{"直角", "corner:square", store.Corner() == CornerSquare},
				{"高对比", "contrast:high", store.Contrast() == ContrastHigh},
				{"经典灰", "contrast:classic", store.Contrast() == ContrastClassic},
			},
		},
		{
			title: fmt.Sprintf("曲库与管理（%d 位歌手）", artistCnt),
			items: []rowItem{
				{"换一张新壁纸", "fetch_new", false},
				{"手机扫码管理歌手", "open_web", false},
			},
		},
	}

	titleFace := ui.MustFace(fb, ui.FontSans, scale(18))
	subFace := ui.MustFace(fb, ui.FontSans, scale(12))
	secFace := ui.MustFace(fb, ui.FontSans, scale(12))
	btnFace := ui.MustFace(fb, ui.FontSans, scale(13))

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

	title := "摇滚封面 · 设置"
	if meta != nil && meta.LyricsSource != "" {
		title = fmt.Sprintf("摇滚封面 · 设置 (%s)", meta.LyricsSource)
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
		colGap := scale(8)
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

func drawWebOverlay(c *ui.Canvas, fb *ui.FontBook, w, h int, scale func(int) int, webURL string, artistCount int, notice string) ([]HitRegion, image.Rectangle) {
	panelW := int(float64(w) * 0.84)
	pad := scale(24)
	btnH := scale(42)
	radius := scale(20)

	titleFace := ui.MustFace(fb, ui.FontSans, scale(18))
	bodyFace := ui.MustFace(fb, ui.FontSans, scale(13))
	urlFace := ui.MustFace(fb, ui.FontSans, scale(16))
	btnFace := ui.MustFace(fb, ui.FontSans, scale(14))

	cw := panelW - 2*pad
	desc := fmt.Sprintf("手机与 Kindle 连接同一 Wi-Fi，扫码或在浏览器打开下方地址即可添加/删除歌手（当前 %d 位）：", artistCount)
	descLines := ui.WrapText(bodyFace, desc, cw)
	descH := ui.MeasureWrappedHeight(bodyFace, descLines, 1.4)

	qrBoxSz := scale(185)
	urlBoxH := scale(40)
	tip := "也可直接用 USB 编辑 Kindle/inkapps/artistwallpaper/artists.txt"
	if notice != "" {
		tip = notice
	}
	totalH := pad + titleFace.Metrics().Height.Ceil() + scale(10) + scale(14) + descH + scale(14) + qrBoxSz + scale(12) + urlBoxH + scale(12) + bodyFace.Metrics().Height.Ceil() + scale(18) + btnH + pad

	px := (w - panelW) / 2
	py := (h - totalH) / 2

	c.FillRoundedRect(px, py+scale(6), panelW, totalH, radius, grayShadowDark)
	c.StrokeRoundedRect(px, py, panelW, totalH, radius, 3, grayBlack, grayWhite)

	cx := px + pad
	cy := py + pad

	c.DrawText(titleFace, "手机扫码管理歌手", cx, cy, grayBlack, 2)
	cy += titleFace.Metrics().Height.Ceil() + scale(10)
	c.DrawHLine(cx, cy, cw, 2, grayLightDivider)
	cy += scale(14)

	cy += c.DrawWrappedText(bodyFace, descLines, cx, cy, 1.4, grayBlack, 0)
	cy += scale(14)

	// Crisp QR code with border
	qrX := cx + (cw-qrBoxSz)/2
	c.StrokeRoundedRect(qrX-4, cy-4, qrBoxSz+8, qrBoxSz+8, scale(8), 2, grayLightBorder, grayWhite)
	if !c.DrawQRCode(webURL, qrX, cy, qrBoxSz) {
		errLines := ui.WrapText(bodyFace, "二维码生成失败\n请手动输入下方网址", maxInt(60, qrBoxSz-scale(16)))
		eh := ui.MeasureWrappedHeight(bodyFace, errLines, 1.35)
		c.DrawWrappedText(bodyFace, errLines, qrX+scale(8), cy+maxInt(0, (qrBoxSz-eh)/2), 1.35, grayLightMuted, 0)
	}
	cy += qrBoxSz + scale(12)

	c.StrokeRoundedRect(cx, cy, cw, urlBoxH, scale(10), 2, grayBlack, grayBackdrop)
	urlMaxW := maxInt(60, cw-scale(16))
	fitURLFace := urlFace
	for _, dp := range []int{15, 13, 12, 10} {
		f := ui.MustFace(fb, ui.FontSans, scale(dp))
		fitURLFace = f
		if ui.MeasureString(f, webURL) <= urlMaxW {
			break
		}
	}
	displayURL := truncateToWidth(fitURLFace, webURL, urlMaxW)
	uw := ui.MeasureString(fitURLFace, displayURL)
	c.DrawText(fitURLFace, displayURL, cx+(cw-uw)/2, cy+(urlBoxH-fitURLFace.Metrics().Height.Ceil())/2, grayBlack, 1)
	cy += urlBoxH + scale(12)

	tipColor := grayLightMuted
	if notice != "" {
		tipColor = grayBlack
	}
	c.DrawText(bodyFace, truncateToWidth(bodyFace, tip, cw), cx, cy, tipColor, 0)
	cy += bodyFace.Metrics().Height.Ceil() + scale(18)

	c.StrokeRoundedRect(cx, cy, cw, btnH, scale(10), 2, grayBlack, grayBlack)
	closeLabel := "关闭网页服务并返回设置"
	tw := ui.MeasureString(btnFace, closeLabel)
	c.DrawText(btnFace, closeLabel, cx+(cw-tw)/2, cy+(btnH-btnFace.Metrics().Height.Ceil())/2, grayWhite, 1)

	return []HitRegion{{
		Action: "close_web",
		Rect:   image.Rect(cx, cy, cx+cw, cy+btnH),
	}}, image.Rect(px, py, px+panelW, py+totalH)
}

// RenderCoverIcon draws a phone-app-style cover for "摇滚封面".
func RenderCoverIcon(fb *ui.FontBook, w, h int) *ui.Canvas {
	const (
		bgCanvas   uint8 = 0xF4
		cardBorder uint8 = 0xC8
		shadowGray uint8 = 0xCC
		iconBlack  uint8 = 0x14
		grooveGray uint8 = 0x4C
		titleBlack uint8 = 0x11
		subGray    uint8 = 0x66
	)

	c := ui.NewCanvas(w, h, bgCanvas)
	cx := w / 2

	c.StrokeRoundedRect(14, 14, w-28, h-28, 12, 2, cardBorder, bgCanvas)

	// Centerpiece: white rounded-square app icon housing a bold classic black vinyl record
	iconSz := w * 56 / 100
	iconX := cx - iconSz/2
	iconY := h * 22 / 100
	iconRad := iconSz * 20 / 100

	c.FillRoundedRect(iconX, iconY+10, iconSz, iconSz, iconRad, shadowGray)
	c.StrokeRoundedRect(iconX, iconY, iconSz, iconSz, iconRad, 6, iconBlack, grayWhite)

	vcx := cx
	vcy := iconY + iconSz/2
	vr := iconSz * 37 / 100

	// Vinyl disc + subtle concentric grooves + center label + spindle hole
	c.FillCircle(vcx, vcy, vr, iconBlack)
	c.FillCircle(vcx, vcy, vr*80/100, grooveGray)
	c.FillCircle(vcx, vcy, vr*76/100, iconBlack)
	c.FillCircle(vcx, vcy, vr*60/100, grooveGray)
	c.FillCircle(vcx, vcy, vr*56/100, iconBlack)
	c.FillCircle(vcx, vcy, vr*33/100, grayWhite)
	c.FillCircle(vcx, vcy, vr*12/100, iconBlack)

	// Bold Chinese title below icon
	titleFace := ui.MustFace(fb, ui.FontSans, w*12/100)
	title := "摇滚封面"
	tw := ui.MeasureString(titleFace, title)
	titleY := iconY + iconSz + h*8/100
	c.DrawText(titleFace, title, cx-tw/2, titleY, titleBlack, 2)

	subFace := ui.MustFace(fb, ui.FontSans, w*34/1000)
	sub := "专 辑 封 面 与 歌 词"
	sw := ui.MeasureString(subFace, sub)
	subY := titleY + titleFace.Metrics().Height.Ceil() + h*2/100
	c.DrawText(subFace, sub, cx-sw/2, subY, subGray, 0)

	return c
}

func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max-1]) + "…"
}
