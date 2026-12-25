package main

import (
	"fmt"
	"image"
	"math"

	"golang.org/x/image/font"

	"github.com/iamzhangjinpeng/inkapps/pkg/ui"
)

const (
	grayWhite        uint8 = 0xFF
	grayBlack        uint8 = 0x00
	grayBackdrop     uint8 = 0xEE
	grayShadowDark   uint8 = 0xBB
	grayLightBorder  uint8 = 0x99
	grayLightDivider uint8 = 0xDD
	grayLightMuted   uint8 = 0x55
)

type HitRegion struct {
	Action string
	Rect   image.Rectangle
}

type ScreenLayout struct {
	Canvas   *ui.Canvas
	ExitRect image.Rectangle
	Hits     []HitRegion
}

func RenderScreen(
	fb *ui.FontBook,
	w, h int,
	serverURL string,
	booksDir string,
	photosDir string,
	history []TransferEvent,
	totalUploads int,
	errMsg string,
) *ScreenLayout {
	scale := func(dp int) int {
		v := int(math.Round(float64(dp) * float64(min(w, h)) / 480.0))
		if v < 1 && dp > 0 {
			return 1
		}
		return v
	}

	c := ui.NewCanvas(w, h, grayBackdrop)

	badgeSz := scale(36)
	margin := scale(18)
	exitX, exitY := margin, margin
	c.DrawCloseBadge(exitX, exitY, badgeSz)

	hdrFace := ui.MustFace(fb, ui.FontSans, scale(18))
	hdrTitle := "无线快传"
	c.DrawText(hdrFace, hdrTitle, (w-ui.MeasureString(hdrFace, hdrTitle))/2, exitY+(badgeSz-hdrFace.Metrics().Height.Ceil())/2, grayBlack, 2)

	padHit := scale(18)
	layout := &ScreenLayout{
		Canvas:   c,
		ExitRect: image.Rect(exitX-padHit, exitY-padHit, exitX+badgeSz+padHit, exitY+badgeSz+padHit),
	}

	// Main centered white card
	cardW := int(float64(w) * 0.86)
	cardH := h - exitY - badgeSz - scale(36)
	cardX := (w - cardW) / 2
	cardY := exitY + badgeSz + scale(16)
	rad := scale(22)

	c.FillRoundedRect(cardX, cardY+scale(6), cardW, cardH, rad, grayShadowDark)
	c.StrokeRoundedRect(cardX, cardY, cardW, cardH, rad, 2, grayBlack, grayWhite)

	pad := scale(24)
	cx := cardX + pad
	cw := cardW - 2*pad
	cy := cardY + pad

	titleFace := ui.MustFace(fb, ui.FontSans, scale(16))
	bodyFace := ui.MustFace(fb, ui.FontSans, scale(13))
	smallFace := ui.MustFace(fb, ui.FontSans, scale(12))
	urlFace := ui.MustFace(fb, ui.FontSans, scale(17))
	btnFace := ui.MustFace(fb, ui.FontSans, scale(14))

	btnH := scale(44)
	btnY := cardY + cardH - pad - btnH

	if serverURL == "" {
		// Offline state
		c.DrawText(titleFace, "未检测到局域网 Wi-Fi", cx, cy, grayBlack, 2)
		cy += titleFace.Metrics().Height.Ceil() + scale(12)
		c.DrawHLine(cx, cy, cw, 2, grayLightDivider)
		cy += scale(20)

		desc := "请先在 Kindle 顶部下拉栏连接 Wi-Fi（或连接手机个人热点），然后点击下方「重新启动服务」。"
		lines := ui.WrapText(bodyFace, desc, cw)
		cy += c.DrawWrappedText(bodyFace, lines, cx, cy, 1.5, grayBlack, 0)
		cy += scale(18)

		if errMsg != "" {
			eLines := ui.WrapText(smallFace, "详情："+errMsg, cw)
			c.DrawWrappedText(smallFace, eLines, cx, cy, 1.4, grayLightMuted, 0)
		}

		// Two buttons: Retry + Exit
		gap := scale(12)
		halfW := (cw - gap) / 2
		c.StrokeRoundedRect(cx, btnY, halfW, btnH, scale(10), 2, grayBlack, grayBlack)
		rLabel := "重新启动服务"
		c.DrawText(btnFace, rLabel, cx+(halfW-ui.MeasureString(btnFace, rLabel))/2, btnY+(btnH-btnFace.Metrics().Height.Ceil())/2, grayWhite, 1)
		layout.Hits = append(layout.Hits, HitRegion{Action: "retry", Rect: image.Rect(cx, btnY, cx+halfW, btnY+btnH)})

		ex := cx + halfW + gap
		c.StrokeRoundedRect(ex, btnY, halfW, btnH, scale(10), 2, grayLightBorder, grayBackdrop)
		eLabel := "退出回书架"
		c.DrawText(btnFace, eLabel, ex+(halfW-ui.MeasureString(btnFace, eLabel))/2, btnY+(btnH-btnFace.Metrics().Height.Ceil())/2, grayBlack, 1)
		layout.Hits = append(layout.Hits, HitRegion{Action: "exit", Rect: image.Rect(ex, btnY, ex+halfW, btnY+btnH)})
		return layout
	}

	// Online state: QR + URL + target paths + live transfer log
	desc := "手机与 Kindle 连同一 Wi-Fi（或手机热点），扫码即可无线管理文件、传书或传屏保图："
	descLines := ui.WrapText(bodyFace, desc, cw)
	cy += c.DrawWrappedText(bodyFace, descLines, cx, cy, 1.4, grayBlack, 0)
	cy += scale(14)

	qrBoxSz := scale(188)
	qrX := cx + (cw-qrBoxSz)/2
	c.StrokeRoundedRect(qrX-4, cy-4, qrBoxSz+8, qrBoxSz+8, scale(8), 2, grayLightBorder, grayWhite)
	c.DrawQRCode(serverURL, qrX, cy, qrBoxSz)
	cy += qrBoxSz + scale(14)

	urlBoxH := scale(42)
	c.StrokeRoundedRect(cx, cy, cw, urlBoxH, scale(10), 2, grayBlack, grayBackdrop)
	uFace := urlFace
	maxURLW := cw - scale(16)
	for px := scale(17); px >= scale(9); px-- {
		cand := ui.MustFace(fb, ui.FontSans, px)
		if ui.MeasureString(cand, serverURL) <= maxURLW {
			uFace = cand
			break
		}
		uFace = cand
	}
	dispURL := truncateToWidth(uFace, serverURL, maxURLW)
	uw := ui.MeasureString(uFace, dispURL)
	c.DrawText(uFace, dispURL, cx+(cw-uw)/2, cy+(urlBoxH-uFace.Metrics().Height.Ceil())/2, grayBlack, 1)
	cy += urlBoxH + scale(12)

	pathInfo := fmt.Sprintf("传书 -> %s   ·   传图 -> %s", shortenKindlePath(booksDir), shortenKindlePath(photosDir))
	pathInfo = truncateToWidth(smallFace, pathInfo, cw)
	c.DrawText(smallFace, pathInfo, cx+(cw-ui.MeasureString(smallFace, pathInfo))/2, cy, grayLightMuted, 0)
	cy += smallFace.Metrics().Height.Ceil() + scale(14)

	c.DrawHLine(cx, cy, cw, 2, grayLightDivider)
	cy += scale(12)

	// Live transfer history
	logHdr := fmt.Sprintf("本次传输记录（已接收 %d 个文件）", totalUploads)
	c.DrawText(bodyFace, logHdr, cx, cy, grayBlack, 1)
	cy += bodyFace.Metrics().Height.Ceil() + scale(10)

	availLogH := btnY - scale(14) - cy
	lineH := smallFace.Metrics().Height.Ceil() + scale(8)
	maxRows := availLogH / max(1, lineH)
	if maxRows > 5 {
		maxRows = 5
	}
	if len(history) == 0 {
		c.DrawText(smallFace, "等待手机端扫码连接与操作...", cx, cy, grayLightMuted, 0)
	} else {
		for i := 0; i < len(history) && i < maxRows; i++ {
			ev := history[i]
			var row string
			tm := ev.Time.Format("15:04")
			switch ev.Action {
			case "upload":
				tag := "[上传]"
				if ev.Category == "book" {
					tag = "[传书]"
				} else if ev.Category == "image" {
					tag = "[传图]"
				}
				row = fmt.Sprintf("%s %s  %s  (%s)", tag, ev.FileName, formatBytes(ev.Size), tm)
			case "download":
				row = fmt.Sprintf("[下载] %s  %s  (%s)", ev.FileName, formatBytes(ev.Size), tm)
			case "mkdir":
				row = fmt.Sprintf("[新建] %s  (%s)", ev.FileName, tm)
			case "rename":
				row = fmt.Sprintf("[改名] %s  (%s)", ev.FileName, tm)
			case "delete":
				row = fmt.Sprintf("[删除] %s  (%s)", ev.FileName, tm)
			default:
				row = fmt.Sprintf("[操作] %s  (%s)", ev.FileName, tm)
			}
			row = truncateToWidth(smallFace, row, cw)
			c.DrawText(smallFace, row, cx, cy, grayBlack, 0)
			cy += lineH
		}
	}

	// Bottom full-width close button
	c.StrokeRoundedRect(cx, btnY, cw, btnH, scale(10), 2, grayBlack, grayBlack)
	closeLabel := "关闭服务并退出回书架"
	c.DrawText(btnFace, closeLabel, cx+(cw-ui.MeasureString(btnFace, closeLabel))/2, btnY+(btnH-btnFace.Metrics().Height.Ceil())/2, grayWhite, 1)
	layout.Hits = append(layout.Hits, HitRegion{Action: "exit", Rect: image.Rect(cx, btnY, cx+cw, btnY+btnH)})

	return layout
}

// RenderCoverIcon draws a minimalist Apple-Files-style folder icon cover for "无线快传".
func RenderCoverIcon(fb *ui.FontBook, w, h int) *ui.Canvas {
	const (
		bgCanvas   uint8 = 0xF4
		cardBorder uint8 = 0xC8
		shadowGray uint8 = 0xCC
		iconBlack  uint8 = 0x16
		iconBorder uint8 = 0x22
		titleBlack uint8 = 0x11
		subGray    uint8 = 0x66
	)

	c := ui.NewCanvas(w, h, bgCanvas)
	cx := w / 2

	margin := max(6, w*14/600)
	c.StrokeRoundedRect(margin, margin, w-2*margin, h-2*margin, w*12/600, max(1, w/300), cardBorder, bgCanvas)

	// Clean white rounded-square app tile (Apple Files style)
	iconSz := w * 58 / 100
	iconX := cx - iconSz/2
	iconY := h * 20 / 100
	iconRad := iconSz * 22 / 100

	c.FillRoundedRect(iconX, iconY+max(4, h*10/900), iconSz, iconSz, iconRad, shadowGray)
	c.StrokeRoundedRect(iconX, iconY, iconSz, iconSz, iconRad, max(3, w/150), iconBorder, grayWhite)

	// Classic minimalist Apple Files folder silhouette centered inside the white tile
	fw := iconSz * 62 / 100
	fh := iconSz * 48 / 100
	fx := cx - fw/2
	fy := iconY + (iconSz-fh)/2 + iconSz*2/100
	fRad := max(10, fw/11)

	// Folder top-left tab (clean, smooth Apple Files silhouette)
	tabW := fw * 40 / 100
	tabH := fh * 22 / 100
	c.FillRoundedRect(fx, fy-tabH*62/100, tabW, tabH+fRad, fRad*7/10, iconBlack)

	// Main folder body
	c.FillRoundedRect(fx, fy, fw, fh, fRad, iconBlack)
	// Square off the top-left corner of main body where tab meets it
	c.FillRect(fx, fy, fRad, fRad, iconBlack)

	// Iconic crisp white horizontal fold crease line near top of folder body (Apple Files detail)
	creaseY := fy + fh*17/100
	creaseH := max(5, fh/24)
	c.FillRect(fx, creaseY, fw, creaseH, grayWhite)

	titleFace := ui.MustFace(fb, ui.FontSans, w*64/600)
	title := "无线快传"
	tw := ui.MeasureString(titleFace, title)
	titleY := iconY + iconSz + h*78/900
	c.DrawText(titleFace, title, cx-tw/2, titleY, titleBlack, max(1, w/300))

	subFace := ui.MustFace(fb, ui.FontSans, w*22/600)
	sub := "WIFI TRANSFER"
	sw := ui.MeasureString(subFace, sub)
	subY := titleY + titleFace.Metrics().Height.Ceil() + h*22/900
	c.DrawText(subFace, sub, cx-sw/2, subY, subGray, 1)

	return c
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
