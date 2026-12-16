package main

import (
	"fmt"
	"image"
	"image/color"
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
	desc := "手机与 Kindle 连同一 Wi-Fi（或手机热点），扫码即可传书或传屏保图："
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
	uw := ui.MeasureString(urlFace, serverURL)
	c.DrawText(urlFace, serverURL, cx+(cw-uw)/2, cy+(urlBoxH-urlFace.Metrics().Height.Ceil())/2, grayBlack, 2)
	cy += urlBoxH + scale(12)

	pathInfo := fmt.Sprintf("传书 -> %s   ·   传图 -> %s", shortenKindlePath(booksDir), shortenKindlePath(photosDir))
	pathInfo = truncateToWidth(smallFace, pathInfo, cw)
	c.DrawText(smallFace, pathInfo, cx+(cw-ui.MeasureString(smallFace, pathInfo))/2, cy, grayLightMuted, 0)
	cy += smallFace.Metrics().Height.Ceil() + scale(14)

	c.DrawHLine(cx, cy, cw, 2, grayLightDivider)
	cy += scale(12)

	// Live transfer history
	uploadCount := 0
	for _, ev := range history {
		if ev.Action == "upload" {
			uploadCount++
		}
	}
	logHdr := fmt.Sprintf("本次传输记录（已接收 %d 个文件）", uploadCount)
	c.DrawText(bodyFace, logHdr, cx, cy, grayBlack, 1)
	cy += bodyFace.Metrics().Height.Ceil() + scale(10)

	availLogH := btnY - scale(14) - cy
	lineH := smallFace.Metrics().Height.Ceil() + scale(8)
	maxRows := availLogH / max(1, lineH)
	if maxRows > 5 {
		maxRows = 5
	}
	if len(history) == 0 {
		c.DrawText(smallFace, "等待手机端上传文件...", cx, cy, grayLightMuted, 0)
	} else {
		for i := 0; i < len(history) && i < maxRows; i++ {
			ev := history[i]
			tag := "[书]"
			if ev.Mode == ModePhotos {
				tag = "[图]"
			}
			var row string
			if ev.Action == "delete" {
				row = fmt.Sprintf("%s 已删除 %s (%s)", tag, ev.FileName, ev.Time.Format("15:04"))
			} else {
				row = fmt.Sprintf("%s %s  %s  (%s)", tag, ev.FileName, formatBytes(ev.Size), ev.Time.Format("15:04"))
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

// RenderCoverIcon draws a minimalist, anti-aliased AirDrop-style wireless transfer cover for "无线快传".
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
	iconRad := iconSz * 22 / 100

	c.FillRoundedRect(iconX, iconY+max(4, h*10/900), iconSz, iconSz, iconRad, shadowGray)
	c.FillRoundedRect(iconX, iconY, iconSz, iconSz, iconRad, iconDark)

	// 2x2 supersampled AirDrop-style concentric open arcs with rounded end-caps + sleek bottom upward chevron
	fcx := float64(cx)
	fcy := float64(iconY) + float64(iconSz)*0.485
	scaleR := float64(iconSz)
	strokeHalf := scaleR * 0.036

	// Three concentric rings opening at the bottom (gap ±36° around +90° downward)
	radii := []float64{scaleR * 0.34, scaleR * 0.23, scaleR * 0.12}
	gapHalf := 38.0 * math.Pi / 180.0
	dotR := scaleR * 0.044

	// Sleek upward chevron nestled cleanly in the bottom opening
	chevApexX := fcx
	chevApexY := fcy + scaleR*0.165
	chevSpanX := scaleR * 0.115
	chevSpanY := scaleR * 0.105
	chevHalf := scaleR * 0.034

	b := c.Img.Bounds()
	for y := iconY + 4; y < iconY+iconSz-4; y++ {
		if y < b.Min.Y || y >= b.Max.Y {
			continue
		}
		for x := iconX + 4; x < iconX+iconSz-4; x++ {
			if x < b.Min.X || x >= b.Max.X {
				continue
			}
			hits := 0
			for sy := 0; sy < 2; sy++ {
				for sx := 0; sx < 2; sx++ {
					px := float64(x) + 0.25 + 0.5*float64(sx)
					py := float64(y) + 0.25 + 0.5*float64(sy)
					dx := px - fcx
					dy := py - fcy
					dist := math.Hypot(dx, dy)

					inside := dist <= dotR
					if !inside {
						ang := math.Atan2(dy, dx) // +pi/2 is straight down
						// Signed angular distance from +pi/2 (straight down)
						diff := math.Abs(ang - math.Pi/2)
						for _, r := range radii {
							if diff >= gapHalf {
								if math.Abs(dist-r) <= strokeHalf {
									inside = true
									break
								}
							} else {
								// Rounded end-caps at +pi/2 ± gapHalf
								for _, sign := range []float64{-1, 1} {
									capAng := math.Pi/2 + sign*gapHalf
									ex := fcx + r*math.Cos(capAng)
									ey := fcy + r*math.Sin(capAng)
									if math.Hypot(px-ex, py-ey) <= strokeHalf {
										inside = true
										break
									}
								}
								if inside {
									break
								}
							}
						}
					}
					if !inside {
						// Left and right legs of sleek rounded upward chevron
						d1 := distPointToSegment(px, py, chevApexX, chevApexY, chevApexX-chevSpanX, chevApexY+chevSpanY)
						d2 := distPointToSegment(px, py, chevApexX, chevApexY, chevApexX+chevSpanX, chevApexY+chevSpanY)
						if d1 <= chevHalf || d2 <= chevHalf {
							inside = true
						}
					}
					if inside {
						hits++
					}
				}
			}
			if hits > 0 {
				t := float64(hits) / 4.0
				v := uint8(math.Round(float64(iconDark) + t*float64(grayWhite-iconDark)))
				c.Img.SetGray(x, y, color.Gray{Y: v})
			}
		}
	}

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

func distPointToSegment(px, py, ax, ay, bx, by float64) float64 {
	abx, aby := bx-ax, by-ay
	apx, apy := px-ax, py-ay
	lenSq := abx*abx + aby*aby
	if lenSq <= 1e-9 {
		return math.Hypot(apx, apy)
	}
	t := (apx*abx + apy*aby) / lenSq
	if t < 0 {
		t = 0
	} else if t > 1 {
		t = 1
	}
	cx, cy := ax+t*abx, ay+t*aby
	return math.Hypot(px-cx, py-cy)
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
