package main

import (
	"fmt"
	"image"
	"math"
	"time"

	"golang.org/x/image/font"

	"github.com/iamzhangjinpeng/inkapps/pkg/ui"
)

// 灰度色板，沿用 inkapps 其它应用的纸感配色。
const (
	grayPaper  uint8 = 0xFC
	grayInk    uint8 = 0x12
	grayMuted  uint8 = 0x6C
	grayLine   uint8 = 0xD4
	graySoft   uint8 = 0xEC
	grayShade  uint8 = 0x9C
	grayDimOn  uint8 = 0x94
	grayDimOff uint8 = 0xB8
)

// 命中动作标识。
const (
	actField         = "field:"
	actCast          = "cast"
	actReset         = "reset"
	actTimePrevDay   = "time:prevday"
	actTimeNextDay   = "time:nextday"
	actTimeNow       = "time:now"
	actTimeToLunar   = "time:lunar"
	actKeyDigit      = "key:digit:"
	actKeyBack       = "key:back"
	actKeyClear      = "key:clear"
	actKeyCancel     = "key:cancel"
	actKeyDone       = "key:done"
	actOrient        = "orient:"
	actSettingsClose = "settings:close"
	actExit          = "exit"
)

// HitRegion 可点击矩形区域。
type HitRegion struct {
	Action string
	Rect   image.Rectangle
}

// ViewState 渲染一帧界面所需的全部状态。
type ViewState struct {
	Numbers            [3]string // 三个数字输入框的原始文本
	NumbersFollowLunar bool      // 数字是否仍由农历换算自动填入（切换日期时联动更新）
	Results            []int     // 已落定的宫位下标（依次为月、日、时）
	Current            int       // 当前高亮的宫位下标，-1 表示无
	Running            bool
	Status             string
	Message            string
	TimeAnchor         time.Time
	Editing            bool
	EditField          int
	EditText           string
	EditError          string
	ShowSettings       bool
	Orient             string
}

// ScreenLayout 一帧的渲染结果与命中区域。
type ScreenLayout struct {
	Canvas       *ui.Canvas
	Hits         []HitRegion
	SettingsHits []HitRegion
	PanelRect    image.Rectangle
	MenuRect     image.Rectangle
}

var fieldLabels = [3]string{"数字 1 · 月", "数字 2 · 日", "数字 3 · 时"}
var slotLabels = [3]string{"月", "日", "时"}

var handArt = BuildPixelHand()

type painter struct {
	fb *ui.FontBook
	c  *ui.Canvas
	w  int
	h  int
	s  float64 // 1dp 对应的像素数
}

func (p *painter) d(dp float64) int {
	v := int(math.Round(dp * p.s))
	if v == 0 && dp > 0 {
		return 1
	}
	return v
}

func (p *painter) face(role ui.FontRole, dp float64) font.Face {
	return ui.MustFace(p.fb, role, p.d(dp))
}

// facePx 直接按像素字号取字体（用于跟随像素格缩放的掌诀文字）。
func (p *painter) facePx(role ui.FontRole, px int) font.Face {
	return ui.MustFace(p.fb, role, px)
}

// RenderScreen 根据当前屏幕尺寸自动选择竖屏或横屏布局。
func RenderScreen(fb *ui.FontBook, w, h int, v *ViewState) *ScreenLayout {
	landscape := w > h
	// 竖屏按 480×648、横屏按 648×480 的设计稿等比缩放，取宽高约束的较小值，
	// 避免 3:4（如 600×800、1236×1648）屏幕底部文字被裁切。
	s := math.Min(float64(w)/480.0, float64(h)/648.0)
	if landscape {
		s = math.Min(float64(h)/480.0, float64(w)/648.0)
	}
	p := &painter{fb: fb, c: ui.NewCanvas(w, h, grayPaper), w: w, h: h, s: s}
	layout := &ScreenLayout{Canvas: p.c}

	if !landscape {
		p.renderPortrait(v, layout)
	} else {
		p.renderLandscape(v, layout)
	}

	if v.ShowSettings {
		layout.Hits = nil
		layout.PanelRect = image.Rectangle{}
		layout.SettingsHits = p.drawSettings(v, layout)
	} else if v.Editing {
		layout.Hits = p.drawEditSheet(v, layout)
	}
	return layout
}

func (p *painter) addHit(layout *ScreenLayout, action string, r image.Rectangle) {
	layout.Hits = append(layout.Hits, HitRegion{Action: action, Rect: r})
}

// ---------------------------------------------------------------- 像素风绘制辅助

func (p *painter) drawPixelBox(x, y, w, h, border, shadow int, fill, stroke uint8, ditherShadow bool) {
	if shadow > 0 {
		if ditherShadow {
			step := maxInt(2, p.d(2.4))
			dot := maxInt(1, step/2)
			for sy := y + shadow; sy < y+h+shadow; sy += step {
				for sx := x + shadow; sx < x+w+shadow; sx += step {
					if sx >= x+w || sy >= y+h {
						p.c.FillRect(sx, sy, dot, dot, grayShade)
					}
				}
			}
		} else {
			p.c.FillRect(x+shadow, y+shadow, w, h, grayShade)
		}
	}
	p.c.FillRect(x, y, w, h, stroke)
	if w > 2*border && h > 2*border {
		p.c.FillRect(x+border, y+border, w-2*border, h-2*border, fill)
	}
}

func (p *painter) drawCornerOrnament(x, y, sz int, flipX, flipY bool) {
	t := maxInt(2, p.d(2))
	type seg struct{ sx, sy, w, h int }
	segs := []seg{
		{0, 0, sz, t},
		{0, 0, t, sz},
		{t * 3, t * 3, sz * 6 / 10, t},
		{t * 3, t * 3, t, sz * 6 / 10},
	}
	for _, s := range segs {
		rx := x + s.sx
		ry := y + s.sy
		if flipX {
			rx = x + sz - s.sx - s.w
		}
		if flipY {
			ry = y + sz - s.sy - s.h
		}
		p.c.FillRect(rx, ry, s.w, s.h, grayInk)
	}
}

func (p *painter) drawDitherHLine(x, y, w int) {
	dot := maxInt(2, p.d(2.2))
	for cx := x; cx < x+w; cx += dot * 2 {
		dw := dot
		if cx+dw > x+w {
			dw = x + w - cx
		}
		p.c.FillRect(cx, y, dw, dot, grayLine)
	}
}

func (p *painter) drawDitherVLine(x, y, h int) {
	dot := maxInt(2, p.d(2.2))
	for cy := y; cy < y+h; cy += dot * 2 {
		dh := dot
		if cy+dh > y+h {
			dh = y + h - cy
		}
		p.c.FillRect(x, cy, dot, dh, grayLine)
	}
}

func (p *painter) drawPixelMenuIcon(x, y, size int) {
	b := maxInt(2, p.d(1.6))
	p.drawPixelBox(x, y, size, size, b, 0, grayPaper, grayInk, false)
	barW := size * 56 / 100
	barH := maxInt(2, size/12)
	bx := x + (size-barW)/2
	for _, frac := range []int{30, 50, 70} {
		by := y + size*frac/100 - barH/2
		p.c.FillRect(bx, by, barW, barH, grayInk)
	}
}

// ---------------------------------------------------------------- 竖屏布局

func (p *painter) renderPortrait(v *ViewState, layout *ScreenLayout) {
	margin := p.d(22)
	contentW := p.w - 2*margin

	// 顶栏：左标题 + 右菜单按钮 + 细黑分割线
	p.drawTopBar(layout, margin, p.d(10), p.w-2*margin, 21, 10)

	// 手掌区四角回纹装饰
	ornSz := p.d(20)
	ornTop := p.d(54)
	ornBot := p.d(356)
	p.drawCornerOrnament(margin, ornTop, ornSz, false, false)
	p.drawCornerOrnament(p.w-margin-ornSz, ornTop, ornSz, true, false)
	p.drawCornerOrnament(margin, ornBot-ornSz, ornSz, false, true)
	p.drawCornerOrnament(p.w-margin-ornSz, ornBot-ornSz, ornSz, true, true)

	// 星露谷/开罗风像素手掌居中
	cell := minInt((p.w-2*p.d(48))/handCols, p.d(296)/handRows)
	if cell < 1 {
		cell = 1
	}
	handOX := (p.w - handCols*cell) / 2
	handOY := ornTop + (ornBot-ornTop-handRows*cell)/2
	p.drawHand(v, handOX, handOY, cell)

	// 状态/提示行
	p.drawStatus(v, p.w/2, p.d(360), contentW)

	// 点状分割线
	p.drawDitherHLine(margin, p.d(378), contentW)

	// 三宫结果方卡
	p.drawResultChips(v, margin, p.d(389), contentW, p.d(70))

	// 输入框标签与三个数字框
	p.drawInputFieldsWithLabels(v, layout, margin, p.d(471), contentW, p.d(40))

	// 农历信息与四枚时间按钮
	p.drawTimeInfo(v, p.w/2, p.d(535), contentW)
	p.drawTimeButtons(v, layout, margin, p.d(553), contentW, p.d(28))

	// 底部主次操作按钮
	p.drawActions(v, layout, margin, p.d(588), contentW, p.d(34))

	p.drawFooterHint(p.w/2, p.d(628))
}

// ---------------------------------------------------------------- 横屏布局

func (p *painter) renderLandscape(v *ViewState, layout *ScreenLayout) {
	leftW := p.d(312)
	margin := p.d(22)

	// 左侧标题与细黑分割线
	title := p.face(ui.FontSerif, 22)
	ty := p.d(12)
	p.c.DrawText(title, "小六壬", margin, ty, grayInk, 2)
	sub := p.face(ui.FontSans, 10)
	tw := ui.MeasureString(title, "小六壬")
	p.c.DrawText(sub, "掌上起卦 · 落子无悔", margin+tw+p.d(10), ty+(title.Metrics().Height.Ceil()-sub.Metrics().Height.Ceil())/2+p.d(2), grayMuted, 0)
	p.c.FillRect(margin, p.d(46), leftW-margin-p.d(12), maxInt(2, p.d(1.6)), grayInk)

	// 手掌区四角回纹装饰
	ornSz := p.d(19)
	ornTop := p.d(58)
	ornBot := p.h - p.d(36)
	p.drawCornerOrnament(margin, ornTop, ornSz, false, false)
	p.drawCornerOrnament(leftW-p.d(14)-ornSz, ornTop, ornSz, true, false)
	p.drawCornerOrnament(margin, ornBot-ornSz, ornSz, false, true)
	p.drawCornerOrnament(leftW-p.d(14)-ornSz, ornBot-ornSz, ornSz, true, true)

	// 像素手掌居中
	cell := minInt((leftW-margin-p.d(28))/handCols, (ornBot-ornTop-p.d(18))/handRows)
	if cell < 1 {
		cell = 1
	}
	handOX := (leftW - handCols*cell) / 2
	handOY := ornTop + (ornBot-ornTop-handRows*cell)/2
	p.drawHand(v, handOX, handOY, cell)

	p.drawStatus(v, leftW/2, p.h-p.d(26), leftW-2*p.d(22))

	// 中缝竖向点线
	p.drawDitherVLine(leftW, p.d(20), p.h-p.d(40))

	// 右栏控制区
	x0 := leftW + p.d(22)
	cw := p.w - x0 - margin

	// 右上角菜单图标
	size := p.d(26)
	mx := p.w - margin - size
	my := p.d(14)
	p.drawPixelMenuIcon(mx, my, size)
	layout.MenuRect = image.Rect(mx-p.d(8), my-p.d(8), mx+size+p.d(8), my+size+p.d(8))

	// 结果方卡
	p.drawResultChips(v, x0, p.d(60), cw, p.d(104))

	p.drawDitherHLine(x0, p.d(184), cw)

	// 数字输入框
	p.drawInputFieldsWithLabels(v, layout, x0, p.d(198), cw, p.d(56))

	// 农历与四枚时间按钮
	p.drawTimeInfo(v, x0+cw/2, p.d(286), cw)
	p.drawTimeButtons(v, layout, x0, p.d(308), cw, p.d(36))

	// 主次操作按钮
	p.drawActions(v, layout, x0, p.d(366), cw, p.d(46))

	p.drawFooterHint(x0+cw/2, p.d(442))
}

// ---------------------------------------------------------------- 通用组件

func (p *painter) drawTopBar(layout *ScreenLayout, x, y, w int, titleDP, subDP float64) {
	title := p.face(ui.FontSerif, titleDP)
	p.c.DrawText(title, "小六壬", x, y, grayInk, 2)

	tw := ui.MeasureString(title, "小六壬")
	sub := p.face(ui.FontSans, subDP)
	subY := y + (title.Metrics().Height.Ceil()-sub.Metrics().Height.Ceil())/2 + p.d(2)
	p.c.DrawText(sub, "掌上起卦", x+tw+p.d(10), subY, grayMuted, 0)

	size := p.d(24)
	mx := x + w - size
	my := y + (title.Metrics().Height.Ceil()-size)/2
	p.drawPixelMenuIcon(mx, my, size)
	layout.MenuRect = image.Rect(mx-p.d(8), my-p.d(8), mx+size+p.d(8), my+size+p.d(8))

	lineY := y + title.Metrics().Height.Ceil() + p.d(6)
	p.c.FillRect(x, lineY, w, maxInt(2, p.d(1.5)), grayInk)
}

func (p *painter) drawStatus(v *ViewState, cx, y, maxW int) {
	var text string
	gray := grayMuted
	bold := 0
	switch {
	case v.Message != "":
		text = v.Message
		gray = grayInk
		bold = 1
	case v.Status != "":
		text = v.Status
		gray = grayInk
	case v.Running:
		text = "道爷掐指一算…"
	default:
		text = ""
	}
	if text == "" {
		return
	}
	face := p.face(ui.FontSans, 10)
	text = fitTextWidth(face, text, maxW)
	w := ui.MeasureString(face, text)
	p.c.DrawText(face, text, cx-w/2, y, gray, bold)
}

// fitTextWidth 在文本超出 maxW 时按字符截断并追加省略号，保证单行文案不越界。
func fitTextWidth(face font.Face, text string, maxW int) string {
	if maxW <= 0 || ui.MeasureString(face, text) <= maxW {
		return text
	}
	ellipsis := "…"
	ellW := ui.MeasureString(face, ellipsis)
	if ellW > maxW {
		return ""
	}
	runes := []rune(text)
	lo, hi := 0, len(runes)
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if ui.MeasureString(face, string(runes[:mid]))+ellW <= maxW {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return string(runes[:lo]) + ellipsis
}

func (p *painter) drawHand(v *ViewState, ox, oy, cell int) {
	DrawPixelHand(p.c, ox, oy, cell, handArt)

	for i, hex := range Hexagrams {
		anchor := handArt.Nodes[i]
		cx := float64(ox) + anchor.X*float64(cell)
		cy := float64(oy) + anchor.Y*float64(cell)
		state := nodeNormal
		if v.Running {
			state = nodeDim
			if v.Current == i {
				state = nodeCurrent
			}
		} else if v.Current == i {
			state = nodeCurrent
		}
		p.drawHandNode(hex, cx, cy, cell, state)
	}
}

type nodeState int

const (
	nodeNormal nodeState = iota
	nodeDim
	nodeCurrent
)

const (
	nodeBoxW = 4.0
	nodeBoxH = 7.4
)

func handNodeHiPad(cell int) int { return maxInt(1, cell/4) }

func (p *painter) drawHandNode(hex Hexagram, cx, cy float64, cell int, state nodeState) {
	p.drawHandNodeBorder(hex, cx, cy, cell, state, grayInk)
}

func (p *painter) drawHandNodeBorder(hex Hexagram, cx, cy float64, cell int, state nodeState, goodBorder uint8) {
	w := int(math.Round(nodeBoxW * float64(cell)))
	h := int(math.Round(nodeBoxH * float64(cell)))
	x := int(math.Round(cx)) - w/2
	y := int(math.Round(cy)) - h/2
	border := maxInt(1, cell/4)
	shadow := maxInt(1, cell/4)

	good := hex.Tone == ToneGood
	fill := grayInk
	textGray := grayPaper
	borderGray := goodBorder

	switch state {
	case nodeDim:
		if good {
			fill = grayDimOn
			textGray = grayPaper
			borderGray = grayDimOn
		} else {
			fill = grayPaper
			textGray = grayMuted
			borderGray = grayDimOff
		}
		shadow = 0
	case nodeCurrent:
		pad := handNodeHiPad(cell)
		ring := handNodeHiPad(cell)
		p.c.FillRect(x-pad-ring, y-pad-ring, w+2*(pad+ring), h+2*(pad+ring), grayInk)
		p.c.FillRect(x-pad, y-pad, w+2*pad, h+2*pad, grayPaper)
		if !good {
			fill = grayPaper
			textGray = grayInk
			borderGray = grayInk
		}
	default:
		if !good {
			fill = grayPaper
			textGray = grayInk
			borderGray = grayInk
		}
	}

	if shadow > 0 {
		p.c.FillRect(x+shadow, y+shadow, w, h, grayShade)
	}
	p.c.FillRect(x, y, w, h, borderGray)
	if w > 2*border && h > 2*border {
		p.c.FillRect(x+border, y+border, w-2*border, h-2*border, fill)
	}

	// 竖排双字，贴合四指并拢的传统掌诀形态，避免横向溢出指缝。
	runes := []rune(hex.Key)
	innerH := h - 2*border
	innerW := w - 2*border
	fontPx := int(math.Round(math.Min(float64(innerW)*0.82, float64(innerH)*0.44)))
	if fontPx < 10 {
		fontPx = 10
	}
	face := p.facePx(ui.FontSerif, fontPx)
	chH := face.Metrics().Height.Ceil()
	if len(runes) == 2 {
		// 字体实际行高约为字号的 1.4 倍，需按真实 metrics 回缩，避免双字超出方框。
		for fontPx > 8 && 2*chH > innerH {
			fontPx--
			face = p.facePx(ui.FontSerif, fontPx)
			chH = face.Metrics().Height.Ceil()
		}
		gap := maxInt(0, (innerH-2*chH)/3)
		topY := y + border + (innerH-(2*chH+gap))/2
		for i, r := range runes {
			s := string(r)
			tw := ui.MeasureString(face, s)
			p.c.DrawText(face, s, int(math.Round(cx))-tw/2, topY+i*(chH+gap), textGray, 2)
		}
		return
	}
	tw := ui.MeasureString(face, hex.Key)
	p.c.DrawText(face, hex.Key, int(math.Round(cx))-tw/2, int(math.Round(cy))-chH/2, textGray, 2)
}

func (p *painter) drawResultChips(v *ViewState, x, y, w, h int) {
	gap := p.d(12)
	colW := (w - 2*gap) / 3
	labelDP, nameDP, emptyDP := 9.0, 21.0, 18.0
	if h >= p.d(88) {
		labelDP, nameDP, emptyDP = 10.5, 26.0, 22.0
	}
	labelFace := p.face(ui.FontSans, labelDP)
	nameFace := p.face(ui.FontSerif, nameDP)
	emptyFace := p.face(ui.FontSans, emptyDP)
	border := maxInt(2, p.d(1.8))
	shadow := maxInt(3, p.d(3.5))

	for i := 0; i < 3; i++ {
		cx := x + i*(colW+gap)
		has := i < len(v.Results) && v.Results[i] >= 0 && v.Results[i] < NumHexagrams
		var hex Hexagram
		if has {
			hex = Hexagrams[v.Results[i]]
		}
		good := has && hex.Tone == ToneGood
		stroke := grayInk
		if !has {
			stroke = grayLine
		}
		p.drawPixelBox(cx, y, colW, h, border, shadow, grayPaper, stroke, true)

		// 顶部小方标：月 / 日 / 时
		tagSize := p.d(17)
		if h >= p.d(88) {
			tagSize = p.d(22)
		}
		tx := cx + (colW-tagSize)/2
		ty := y + p.d(7)
		p.drawPixelBox(tx, ty, tagSize, tagSize, maxInt(1, p.d(1.2)), 0, grayPaper, stroke, false)
		lw := ui.MeasureString(labelFace, slotLabels[i])
		lh := labelFace.Metrics().Height.Ceil()
		lGray := grayInk
		if !has {
			lGray = grayMuted
		}
		p.c.DrawText(labelFace, slotLabels[i], tx+(tagSize-lw)/2, ty+(tagSize-lh)/2, lGray, 1)

		if has {
			nw := ui.MeasureString(nameFace, hex.Key)
			ny := y + (h-nameFace.Metrics().Height.Ceil())/2 + p.d(5)
			p.c.DrawText(nameFace, hex.Key, cx+(colW-nw)/2, ny, grayInk, 2)

			// 底部吉凶小横条：吉实心黑，凶空心黑框
			barW := p.d(24)
			barH := maxInt(3, p.d(3.2))
			bx := cx + (colW-barW)/2
			by := y + h - p.d(11)
			if good {
				p.c.FillRect(bx, by, barW, barH, grayInk)
			} else {
				p.drawPixelBox(bx, by, barW, barH, maxInt(1, p.d(1)), 0, grayPaper, grayInk, false)
			}
		} else {
			ew := ui.MeasureString(emptyFace, "—")
			ey := y + (h-emptyFace.Metrics().Height.Ceil())/2 + p.d(5)
			p.c.DrawText(emptyFace, "—", cx+(colW-ew)/2, ey, grayDimOff, 0)
		}
	}
}

func (p *painter) drawInputFieldsWithLabels(v *ViewState, layout *ScreenLayout, x, y, w, h int) {
	gap := p.d(12)
	colW := (w - 2*gap) / 3
	lblFace := p.face(ui.FontSans, 9)
	lblH := lblFace.Metrics().Height.Ceil() + p.d(4)
	valDP := 18.0
	if h >= p.d(50) {
		valDP = 24
	}
	valFace := p.face(ui.FontSans, valDP)
	border := maxInt(2, p.d(1.6))
	shadow := maxInt(2, p.d(2.5))

	for i := 0; i < 3; i++ {
		bx := x + i*(colW+gap)
		lw := ui.MeasureString(lblFace, fieldLabels[i])
		p.c.DrawText(lblFace, fieldLabels[i], bx+(colW-lw)/2, y, grayMuted, 0)

		by := y + lblH
		active := v.Editing && v.EditField == i
		fill := grayPaper
		stroke := grayInk
		bw := border
		if active {
			fill = graySoft
			bw = maxInt(3, p.d(2.2))
		}
		p.drawPixelBox(bx, by, colW, h, bw, shadow, fill, stroke, false)

		text := v.Numbers[i]
		if text == "" {
			text = "—"
		}
		textGray := grayInk
		if v.Numbers[i] == "" {
			textGray = grayDimOff
		}
		vw := ui.MeasureString(valFace, text)
		vy := by + (h-valFace.Metrics().Height.Ceil())/2
		p.c.DrawText(valFace, text, bx+(colW-vw)/2, vy, textGray, 2)

		if !v.Editing && !v.Running && !v.ShowSettings {
			p.addHit(layout, fmt.Sprintf("%s%d", actField, i), image.Rect(bx, by, bx+colW, by+h))
		}
	}
}

func (p *painter) drawTimeInfo(v *ViewState, cx, y, maxW int) {
	face := p.face(ui.FontSans, 9.5)
	anchor := v.TimeAnchor
	if anchor.IsZero() {
		anchor = time.Now()
	}
	text := anchor.Format("2006-01-02 15:04")
	if lr, err := LunarFromDate(anchor); err == nil {
		text += fmt.Sprintf(" · 农历%s%s %s时", LunarMonthText(lr), lunarDayLabel(lr.Day), ShichenNames[lr.Shichen-1])
	} else {
		text += " · 农历仅支持 1900–2100 年"
	}
	text = fitTextWidth(face, text, maxW)
	tw := ui.MeasureString(face, text)
	p.c.DrawText(face, text, cx-tw/2, y, grayMuted, 0)
}

func lunarDayLabel(day int) string {
	names := []string{"", "初一", "初二", "初三", "初四", "初五", "初六", "初七", "初八", "初九", "初十",
		"十一", "十二", "十三", "十四", "十五", "十六", "十七", "十八", "十九", "二十",
		"廿一", "廿二", "廿三", "廿四", "廿五", "廿六", "廿七", "廿八", "廿九", "三十"}
	if day < 1 || day > 30 {
		return ""
	}
	return names[day]
}

func (p *painter) drawTimeButtons(v *ViewState, layout *ScreenLayout, x, y, w, h int) {
	enabled := !v.Running && !v.Editing
	items := []struct {
		label  string
		action string
	}{
		{"-1天", actTimePrevDay},
		{"+1天", actTimeNextDay},
		{"此刻", actTimeNow},
		{"农历→数字", actTimeToLunar},
	}
	gap := p.d(8)
	bw := (w - 3*gap) / 4
	labelDP := 10.0
	if h >= p.d(34) {
		labelDP = 11.5
	}
	face := p.face(ui.FontSans, labelDP)
	border := maxInt(2, p.d(1.4))
	for i, it := range items {
		bx := x + i*(bw+gap)
		labelGray := grayInk
		if !enabled {
			p.drawPixelBox(bx, y, bw, h, border, 0, grayPaper, grayLine, false)
			labelGray = grayDimOff
		} else if it.action == actTimeNow {
			p.drawPixelBox(bx, y, bw, h, border, 0, grayInk, grayInk, false)
			labelGray = grayPaper
		} else {
			p.drawPixelBox(bx, y, bw, h, border, 0, grayPaper, grayInk, false)
		}
		tw := ui.MeasureString(face, it.label)
		ty := y + (h-face.Metrics().Height.Ceil())/2
		p.c.DrawText(face, it.label, bx+(bw-tw)/2, ty, labelGray, 1)
		if enabled {
			p.addHit(layout, it.action, image.Rect(bx, y, bx+bw, y+h))
		}
	}
}

func (p *painter) drawActions(v *ViewState, layout *ScreenLayout, x, y, w, h int) {
	if v.Editing {
		return
	}
	gap := p.d(10)
	castW := (w*62 - gap*100) / 100
	resetW := w - castW - gap
	castDP, ghostDP := 13.5, 12.0
	if h >= p.d(42) {
		castDP, ghostDP = 16, 14
	}
	face := p.face(ui.FontSans, castDP)
	ghostFace := p.face(ui.FontSans, ghostDP)
	border := maxInt(2, p.d(1.8))
	shadow := maxInt(2, p.d(3))

	// 起卦主按钮
	castLabel := "起卦！落子无悔！"
	bg := grayInk
	if v.Running {
		castLabel = "道爷掐指一算…"
		bg = grayDimOn
	}
	p.drawPixelBox(x, y, castW, h, border, shadow, bg, bg, false)
	tw := ui.MeasureString(face, castLabel)
	ty := y + (h-face.Metrics().Height.Ceil())/2
	p.c.DrawText(face, castLabel, x+(castW-tw)/2, ty, grayPaper, 2)
	if !v.Running {
		p.addHit(layout, actCast, image.Rect(x, y, x+castW, y+h))
	}

	// 重新来过次按钮
	rx := x + castW + gap
	p.drawPixelBox(rx, y, resetW, h, border, shadow, grayPaper, grayInk, false)
	rw := ui.MeasureString(ghostFace, "重新来过")
	ry := y + (h-ghostFace.Metrics().Height.Ceil())/2
	p.c.DrawText(ghostFace, "重新来过", rx+(resetW-rw)/2, ry, grayInk, 1)
	p.addHit(layout, actReset, image.Rect(rx, y, rx+resetW, y+h))
}

func (p *painter) drawFooterHint(cx, y int) {
	face := p.face(ui.FontSans, 8.5)
	text := "右上角设置（横竖屏切换 · 退出回书架）"
	w := ui.MeasureString(face, text)
	p.c.DrawText(face, text, cx-w/2, y, grayMuted, 0)
}

// ---------------------------------------------------------------- 数字键盘面板

func (p *painter) drawEditSheet(v *ViewState, layout *ScreenLayout) []HitRegion {
	var hits []HitRegion
	dx := p.d(12)
	sheetW := p.w - 2*dx
	dx = (p.w - sheetW) / 2
	sheetTop := p.h - p.d(268)
	sheetBottom := p.h - p.d(10)

	p.drawPixelBox(dx, sheetTop, sheetW, sheetBottom-sheetTop, maxInt(3, p.d(2)), maxInt(4, p.d(4)), grayPaper, grayInk, false)

	pad := p.d(14)
	innerX := dx + pad
	innerW := sheetW - 2*pad
	cy := sheetTop + p.d(10)

	fieldIdx := v.EditField
	if fieldIdx < 0 || fieldIdx >= len(fieldLabels) {
		fieldIdx = 0
	}
	titleFace := p.face(ui.FontSans, 11)
	title := fmt.Sprintf("输入 %s（1 ~ %d）", fieldLabels[fieldIdx], MaxInput)
	p.c.DrawText(titleFace, title, innerX, cy, grayMuted, 1)
	if v.EditError != "" {
		errFace := p.face(ui.FontSans, 11)
		ew := ui.MeasureString(errFace, v.EditError)
		p.c.DrawText(errFace, v.EditError, innerX+innerW-ew, cy, grayInk, 2)
	}
	cy += titleFace.Metrics().Height.Ceil() + p.d(4)

	valH := p.d(40)
	p.drawPixelBox(innerX, cy, innerW, valH, maxInt(2, p.d(1.4)), 0, graySoft, grayInk, false)
	valFace := p.face(ui.FontSans, 22)
	valText := v.EditText
	if valText == "" {
		valText = "—"
	}
	vw := ui.MeasureString(valFace, valText)
	p.c.DrawText(valFace, valText, innerX+(innerW-vw)/2, cy+(valH-valFace.Metrics().Height.Ceil())/2, grayInk, 2)
	cy += valH + p.d(8)

	gap := p.d(6)
	keyW := (innerW - 3*gap) / 4
	keyH := (sheetBottom - cy - pad - 3*gap) / 4
	keyFace := p.face(ui.FontSans, 18)
	fnFace := p.face(ui.FontSans, 13)
	kb := maxInt(2, p.d(1.4))

	type keyDef struct {
		label  string
		action string
		kind   int
		span   int
	}
	rows := [][]keyDef{
		{{"1", actKeyDigit + "1", 0, 1}, {"2", actKeyDigit + "2", 0, 1}, {"3", actKeyDigit + "3", 0, 1}, {"退格", actKeyBack, 1, 1}},
		{{"4", actKeyDigit + "4", 0, 1}, {"5", actKeyDigit + "5", 0, 1}, {"6", actKeyDigit + "6", 0, 1}, {"清空", actKeyClear, 1, 1}},
		{{"7", actKeyDigit + "7", 0, 1}, {"8", actKeyDigit + "8", 0, 1}, {"9", actKeyDigit + "9", 0, 1}, {"收起", actKeyCancel, 1, 1}},
		{{"0", actKeyDigit + "0", 0, 3}, {"确定", actKeyDone, 2, 1}},
	}
	for _, row := range rows {
		k := 0
		col := 0
		for col < 4 && k < len(row) {
			it := row[k]
			span := it.span
			if col+span > 4 {
				span = 4 - col
			}
			kx := innerX + col*(keyW+gap)
			kw := span*keyW + (span-1)*gap
			switch it.kind {
			case 0:
				p.drawPixelBox(kx, cy, kw, keyH, kb, 0, grayPaper, grayInk, false)
				tw := ui.MeasureString(keyFace, it.label)
				p.c.DrawText(keyFace, it.label, kx+(kw-tw)/2, cy+(keyH-keyFace.Metrics().Height.Ceil())/2, grayInk, 1)
			case 1:
				p.drawPixelBox(kx, cy, kw, keyH, kb, 0, graySoft, grayLine, false)
				tw := ui.MeasureString(fnFace, it.label)
				p.c.DrawText(fnFace, it.label, kx+(kw-tw)/2, cy+(keyH-fnFace.Metrics().Height.Ceil())/2, grayInk, 1)
			case 2:
				p.drawPixelBox(kx, cy, kw, keyH, kb, 0, grayInk, grayInk, false)
				tw := ui.MeasureString(keyFace, it.label)
				p.c.DrawText(keyFace, it.label, kx+(kw-tw)/2, cy+(keyH-keyFace.Metrics().Height.Ceil())/2, grayPaper, 2)
			}
			hits = append(hits, HitRegion{Action: it.action, Rect: image.Rect(kx, cy, kx+kw, cy+keyH)})
			col += span
			k++
		}
		cy += keyH + gap
	}
	layout.PanelRect = image.Rect(dx, sheetTop, dx+sheetW, sheetBottom)
	return hits
}

// ---------------------------------------------------------------- 设置面板

func (p *painter) drawSettings(v *ViewState, layout *ScreenLayout) []HitRegion {
	var hits []HitRegion
	panelW := p.d(340)
	panelH := p.d(236)
	px := (p.w - panelW) / 2
	py := (p.h - panelH) / 2
	layout.PanelRect = image.Rect(px, py, px+panelW, py+panelH)
	p.drawPixelBox(px, py, panelW, panelH, maxInt(3, p.d(2)), maxInt(5, p.d(5)), grayPaper, grayInk, false)

	pad := p.d(18)
	cx := px + pad
	cw := panelW - 2*pad
	cy := py + pad

	titleFace := p.face(ui.FontSans, 17)
	p.c.DrawText(titleFace, "小六壬 · 设置", cx, cy, grayInk, 2)
	cy += titleFace.Metrics().Height.Ceil() + p.d(8)
	p.c.DrawHLine(cx, cy, cw, 2, grayLine)
	cy += p.d(12)

	secFace := p.face(ui.FontSans, 11)
	btnFace := p.face(ui.FontSans, 13)
	btnH := p.d(38)
	gap := p.d(10)
	bw := maxInt(2, p.d(1.6))

	p.c.DrawText(secFace, "屏幕方向（全屏铺满 · 旋转 90°）", cx, cy, grayMuted, 1)
	cy += secFace.Metrics().Height.Ceil() + p.d(8)
	colW := (cw - gap) / 2
	opts := []struct {
		label  string
		action string
		active bool
	}{
		{"竖屏", actOrient + OrientPortrait, v.Orient != OrientLandscape},
		{"横屏", actOrient + OrientLandscape, v.Orient == OrientLandscape},
	}
	for i, o := range opts {
		bx := cx + i*(colW+gap)
		fill, fg := grayPaper, grayInk
		if o.active {
			fill, fg = grayInk, grayPaper
		}
		p.drawPixelBox(bx, cy, colW, btnH, bw, 0, fill, grayInk, false)
		tw := ui.MeasureString(btnFace, o.label)
		p.c.DrawText(btnFace, o.label, bx+(colW-tw)/2, cy+(btnH-btnFace.Metrics().Height.Ceil())/2, fg, 1)
		hits = append(hits, HitRegion{Action: o.action, Rect: image.Rect(bx, cy, bx+colW, cy+btnH)})
	}
	cy += btnH + p.d(16)

	noteFace := p.face(ui.FontSans, 10)
	p.c.DrawText(noteFace, "起卦算法与 cyber_taoist 一致：月上起日，日上起时。", cx, cy, grayMuted, 0)
	cy += noteFace.Metrics().Height.Ceil() + p.d(2)
	p.c.DrawText(noteFace, "农历换算支持 1900–2100 年，按设备本地时间计算。", cx, cy, grayMuted, 0)
	cy += noteFace.Metrics().Height.Ceil() + p.d(16)

	actW := (cw - gap) / 2
	actions := []struct {
		label  string
		action string
		solid  bool
	}{
		{"返回", actSettingsClose, false},
		{"退出回书架", actExit, true},
	}
	for i, a := range actions {
		bx := cx + i*(actW+gap)
		if a.solid {
			p.drawPixelBox(bx, cy, actW, btnH, bw, 0, grayInk, grayInk, false)
			tw := ui.MeasureString(btnFace, a.label)
			p.c.DrawText(btnFace, a.label, bx+(actW-tw)/2, cy+(btnH-btnFace.Metrics().Height.Ceil())/2, grayPaper, 1)
		} else {
			p.drawPixelBox(bx, cy, actW, btnH, bw, 0, grayPaper, grayLine, false)
			tw := ui.MeasureString(btnFace, a.label)
			p.c.DrawText(btnFace, a.label, bx+(actW-tw)/2, cy+(btnH-btnFace.Metrics().Height.Ceil())/2, grayInk, 1)
		}
		hits = append(hits, HitRegion{Action: a.action, Rect: image.Rect(bx, cy, bx+actW, cy+btnH)})
	}
	return hits
}

// ---------------------------------------------------------------- 书架封面

// RenderCoverIcon 绘制 600×900 的书架封面：墨色底 + 星露谷/开罗风像素手掌 + 书名。
func RenderCoverIcon(fb *ui.FontBook, w, h int) *ui.Canvas {
	const (
		bgCover   uint8 = 0x18
		light     uint8 = 0xF4
		mid       uint8 = 0xB8
		subtle    uint8 = 0x88
		handFill  uint8 = 0xE9
		handLine  uint8 = 0x18
		handShade uint8 = 0x92
		handHi    uint8 = 0xFC
	)
	c := ui.NewCanvas(w, h, bgCover)

	// 细像素边框
	m := w * 7 / 100
	c.FillRect(m, m, w-2*m, h-2*m, 0x55)
	c.FillRect(m+3, m+3, w-2*m-6, h-2*m-6, bgCover)

	// 像素手掌
	cell := w / 66
	if cell*handRows > h*50/100 {
		cell = h * 50 / 100 / handRows
	}
	if cell < 1 {
		cell = 1
	}
	ox := (w - handCols*cell) / 2
	oy := h * 9 / 100
	drawPixelHandCover(c, ox, oy, cell, handArt, handFill, handLine, handShade, handHi)

	// 与主界面一致，在手指对应位置叠加六个掌诀标签；暗底封面给吉宫加浅色描边以提升对比度。
	coverPainter := &painter{fb: fb, c: c, w: w, h: h}
	for i, hex := range Hexagrams {
		anchor := handArt.Nodes[i]
		coverPainter.drawHandNodeBorder(hex, float64(ox)+anchor.X*float64(cell), float64(oy)+anchor.Y*float64(cell), cell, nodeNormal, handFill)
	}

	// 书名
	titleFace := ui.MustFace(fb, ui.FontSerif, w*16/100)
	title := "小六壬"
	tw := ui.MeasureString(titleFace, title)
	titleY := h * 62 / 100
	c.DrawText(titleFace, title, (w-tw)/2, titleY, light, 2)

	subFace := ui.MustFace(fb, ui.FontSans, w*44/1000)
	sub := "掌 上 起 卦 · 落 子 无 悔"
	sw := ui.MeasureString(subFace, sub)
	c.DrawText(subFace, sub, (w-sw)/2, titleY+titleFace.Metrics().Height.Ceil()+h*1/100, mid, 1)

	divY := h * 83 / 100
	c.DrawHLine(w*28/100, divY, w*44/100, 2, 0x55)

	footFace := ui.MustFace(fb, ui.FontSans, w*38/1000)
	foot := "CYBER TAOIST · XIAOLIUREN"
	fw := ui.MeasureString(footFace, foot)
	c.DrawText(footFace, foot, (w-fw)/2, h*88/100, subtle, 0)
	return c
}

func drawPixelHandCover(c *ui.Canvas, ox, oy, cell int, h *PixelHand, fill, outline, crease, highlight uint8) {
	for y := 0; y < h.Rows; y++ {
		for x := 0; x < h.Cols; x++ {
			v := h.Cells[y*h.Cols+x]
			if v == pxEmpty {
				continue
			}
			if v != pxOutline {
				touchesEmpty := false
				for _, d := range [4][2]int{{0, -1}, {0, 1}, {-1, 0}, {1, 0}} {
					nx, ny := x+d[0], y+d[1]
					if nx < 0 || nx >= h.Cols || ny < 0 || ny >= h.Rows || h.Cells[ny*h.Cols+nx] == pxEmpty {
						touchesEmpty = true
						break
					}
				}
				if touchesEmpty {
					continue
				}
			}
			var g uint8
			switch v {
			case pxFill:
				g = fill
			case pxOutline:
				g = outline
			case pxCrease:
				g = crease
			case pxHighlight:
				g = highlight
			}
			c.FillRect(ox+x*cell, oy+y*cell, cell, cell, g)
		}
	}
}

func drawPixelHandColorsEx(c *ui.Canvas, ox, oy, cell int, h *PixelHand, fill, outline, crease, highlight uint8) {
	for y := 0; y < h.Rows; y++ {
		for x := 0; x < h.Cols; x++ {
			var g uint8
			switch h.Cells[y*h.Cols+x] {
			case pxFill:
				g = fill
			case pxOutline:
				g = outline
			case pxCrease:
				g = crease
			case pxHighlight:
				g = highlight
			default:
				continue
			}
			c.FillRect(ox+x*cell, oy+y*cell, cell, cell, g)
		}
	}
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
