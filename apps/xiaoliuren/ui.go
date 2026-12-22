package main

import (
	"fmt"
	"image"
	"math"
	"strings"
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
	grayDimOn  uint8 = 0x94
	grayDimOff uint8 = 0xB8
)

// 命中动作标识。
const (
	actMenu          = "menu"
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
	Numbers      [3]string // 三个数字输入框的原始文本
	Results      []int     // 已落定的宫位下标（依次为月、日、时）
	Current      int       // 当前高亮的宫位下标，-1 表示无
	Running      bool
	Status       string
	Message      string
	TimeAnchor   time.Time
	Editing      bool
	EditField    int
	EditText     string
	EditError    string
	ShowSettings bool
	Orient       string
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
	s := float64(w) / 480.0
	if landscape {
		s = float64(h) / 480.0
	}
	p := &painter{fb: fb, c: ui.NewCanvas(w, h, grayPaper), w: w, h: h, s: s}
	layout := &ScreenLayout{Canvas: p.c}

	if !landscape {
		p.renderPortrait(v, layout)
	} else {
		p.renderLandscape(v, layout)
	}

	if v.ShowSettings {
		layout.SettingsHits = p.drawSettings(v, layout)
	} else if v.Editing {
		layout.Hits = p.drawEditSheet(v, layout)
	}
	return layout
}

func (p *painter) addHit(layout *ScreenLayout, action string, r image.Rectangle) {
	layout.Hits = append(layout.Hits, HitRegion{Action: action, Rect: r})
}

// ---------------------------------------------------------------- 竖屏布局

func (p *painter) renderPortrait(v *ViewState, layout *ScreenLayout) {
	p.drawHeader(v, layout, p.w/2, p.d(8), 24, 11)

	cell := p.d(6)
	handOX := (p.w - handCols*cell) / 2
	handOY := p.d(58)
	p.drawHand(v, handOX, handOY, cell)

	contentX := p.d(16)
	contentW := p.w - 2*contentX

	p.drawStatus(v, p.w/2, p.d(386))

	p.drawResultChips(v, contentX, p.d(404), contentW, p.d(52), false)

	p.drawInputLabel(p.w/2, p.d(462))
	p.drawInputs(v, layout, contentX, p.d(476), contentW, p.d(44))

	p.drawTimeInfo(v, p.w/2, p.d(526))
	p.drawTimeButtons(v, layout, contentX, p.d(544), contentW, p.d(30))

	p.drawActions(v, layout, contentX, p.d(580), contentW, p.d(36))

	p.drawFooterHint(p.w/2, p.d(626))
}

// ---------------------------------------------------------------- 横屏布局

func (p *painter) renderLandscape(v *ViewState, layout *ScreenLayout) {
	leftW := p.d(340)
	p.drawHeader(v, layout, leftW/2, p.d(6), 22, 10)

	cell := p.d(6)
	handOX := (leftW - handCols*cell) / 2
	if handOX < p.d(4) {
		handOX = p.d(4)
	}
	handOY := p.d(46)
	p.drawHand(v, handOX, handOY, cell)

	p.drawStatus(v, leftW/2, p.d(386))

	x0 := p.d(348)
	cw := p.w - x0 - p.d(14)

	p.drawResultChips(v, x0, p.d(42), cw, p.d(54), false)

	p.drawInputLabelCentered("数字1 为月 · 数字2 为日 · 数字3 为时（1 ~ 1000）", x0+cw/2, p.d(104))
	p.drawInputs(v, layout, x0, p.d(118), cw, p.d(46))

	p.drawTimeInfo(v, x0+cw/2, p.d(170))
	p.drawTimeButtons(v, layout, x0, p.d(190), cw, p.d(32))

	p.drawActions(v, layout, x0, p.d(232), cw, p.d(40))

	p.drawFooterHint(x0+cw/2, p.d(452))
}

// ---------------------------------------------------------------- 通用组件

func (p *painter) drawHeader(v *ViewState, layout *ScreenLayout, cx, titleY int, titleDP, subDP float64) {
	title := p.face(ui.FontSerif, titleDP)
	tw := ui.MeasureString(title, "小六壬")
	p.c.DrawText(title, "小六壬", cx-tw/2, titleY, grayInk, 2)

	sub := p.face(ui.FontSans, subDP)
	subText := "掌上起卦 · 落子无悔"
	sw := ui.MeasureString(sub, subText)
	subY := titleY + title.Metrics().Height.Ceil() + p.d(1)
	p.c.DrawText(sub, subText, cx-sw/2, subY, grayMuted, 0)

	size := p.d(32)
	mx := p.w - size - p.d(14)
	my := p.d(10)
	p.c.DrawMenuBadge(mx, my, size)
	layout.MenuRect = image.Rect(mx-p.d(8), my-p.d(8), mx+size+p.d(8), my+size+p.d(8))
}

func (p *painter) drawStatus(v *ViewState, cx, y int) {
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
		text = "点数字框输入，或点「此刻」取当前农历"
	}
	face := p.face(ui.FontSans, 11)
	w := ui.MeasureString(face, text)
	p.c.DrawText(face, text, cx-w/2, y, gray, bold)
}

func (p *painter) drawHand(v *ViewState, ox, oy, cell int) {
	DrawPixelHand(p.c, ox, oy, cell, handArt)

	// 落定过的宫位做小角标（月 / 日 / 时）。
	landed := make([]string, NumHexagrams)
	for i, pos := range v.Results {
		if pos >= 0 && pos < NumHexagrams && i < len(slotLabels) {
			if landed[pos] != "" {
				landed[pos] += "/"
			}
			landed[pos] += slotLabels[i]
		}
	}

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
		} else if v.Current == i && len(v.Results) == 0 {
			state = nodeCurrent
		}
		p.drawHandNode(hex, cx, cy, cell, state)
		if tag := landed[i]; tag != "" {
			p.drawNodeTag(tag, cx, cy, cell)
		}
	}
}

type nodeState int

const (
	nodeNormal nodeState = iota
	nodeDim
	nodeCurrent
)

func (p *painter) drawHandNode(hex Hexagram, cx, cy float64, cell int, state nodeState) {
	w := int(math.Round(8.8 * float64(cell)))
	h := int(math.Round(5.2 * float64(cell)))
	x := int(math.Round(cx)) - w/2
	y := int(math.Round(cy)) - h/2
	rad := cell
	border := maxInt(2, cell/4)

	good := hex.Tone == ToneGood
	fill := grayInk
	textGray := grayPaper
	borderGray := grayInk

	switch state {
	case nodeDim:
		if good {
			fill = grayDimOn
			textGray = grayPaper
		} else {
			fill = grayPaper
			textGray = grayMuted
			borderGray = grayDimOff
		}
	case nodeCurrent:
		// 外圈高亮环：黑环 + 纸色留白，再画内部掌诀。
		pad := maxInt(3, cell/3+1)
		ring := maxInt(2, cell/3)
		p.c.StrokeRoundedRect(x-pad-ring, y-pad-ring, w+2*(pad+ring), h+2*(pad+ring), rad+pad+ring, ring, grayInk, grayPaper)
		if !good {
			fill = grayInk
			textGray = grayPaper
		}
	}

	if good && state != nodeCurrent {
		p.c.FillRoundedRect(x, y, w, h, rad, fill)
	} else {
		p.c.StrokeRoundedRect(x, y, w, h, rad, border, borderGray, fill)
	}

	face := p.facePx(ui.FontSerif, int(math.Round(float64(cell)*2.45)))
	tw := ui.MeasureString(face, hex.Key)
	th := face.Metrics().Height.Ceil()
	p.c.DrawText(face, hex.Key, int(math.Round(cx))-tw/2, int(math.Round(cy))-th/2, textGray, 2)
}

func (p *painter) drawNodeTag(tag string, cx, cy float64, cell int) {
	face := p.facePx(ui.FontSans, maxInt(9, int(math.Round(float64(cell)*1.1))))
	tw := ui.MeasureString(face, tag)
	th := face.Metrics().Height.Ceil()
	padX, padY := maxInt(2, cell/4), maxInt(1, cell/6)
	bw := tw + 2*padX
	bh := th + 2*padY
	tx := int(math.Round(cx)) + cell*2 - bw/2
	ty := int(math.Round(cy)) - cell*3 - bh/2
	p.c.StrokeRoundedRect(tx, ty, bw, bh, maxInt(2, cell/3), maxInt(1, cell/6), grayInk, grayPaper)
	p.c.DrawText(face, tag, tx+padX, ty+padY, grayInk, 1)
}

func (p *painter) drawResultChips(v *ViewState, x, y, w, h int, stacked bool) {
	gap := p.d(8)
	if stacked {
		gap = p.d(6)
	}
	colW := (w - 2*gap) / 3
	labelFace := p.face(ui.FontSans, 9.5)
	nameFace := p.face(ui.FontSerif, 17)
	emptyFace := p.face(ui.FontSans, 14)
	rad := p.d(8)

	for i := 0; i < 3; i++ {
		cx := x + i*(colW+gap)
		cy := y
		has := i < len(v.Results)
		var hex Hexagram
		if has && v.Results[i] >= 0 && v.Results[i] < NumHexagrams {
			hex = Hexagrams[v.Results[i]]
		}
		good := has && hex.Tone == ToneGood
		if good {
			p.c.FillRoundedRect(cx, cy, colW, h, rad, grayInk)
		} else {
			borderGray := grayLine
			if has {
				borderGray = grayInk
			}
			p.c.StrokeRoundedRect(cx, cy, colW, h, rad, maxInt(2, p.d(1.2)), borderGray, grayPaper)
		}
		textGray := grayInk
		labelGray := grayMuted
		if good {
			textGray = grayPaper
			labelGray = 0xC8
		}

		lw := ui.MeasureString(labelFace, slotLabels[i])
		p.c.DrawText(labelFace, slotLabels[i], cx+(colW-lw)/2, cy+p.d(5), labelGray, 1)

		if has {
			nw := ui.MeasureString(nameFace, hex.Key)
			ny := cy + (h-nameFace.Metrics().Height.Ceil())/2 + p.d(3)
			p.c.DrawText(nameFace, hex.Key, cx+(colW-nw)/2, ny, textGray, 2)
		} else {
			ew := ui.MeasureString(emptyFace, "—")
			ey := cy + (h-emptyFace.Metrics().Height.Ceil())/2 + p.d(3)
			p.c.DrawText(emptyFace, "—", cx+(colW-ew)/2, ey, grayDimOff, 0)
		}
	}
}

func (p *painter) drawInputLabel(cx, y int) {
	p.drawInputLabelCentered("数字1 为月 · 数字2 为日 · 数字3 为时（1 ~ 1000）", cx, y)
}

func (p *painter) drawInputLabelCentered(text string, cx, y int) {
	face := p.face(ui.FontSans, 10)
	w := ui.MeasureString(face, text)
	p.c.DrawText(face, text, cx-w/2, y, grayMuted, 0)
}

func (p *painter) drawInputs(v *ViewState, layout *ScreenLayout, x, y, w, h int) {
	gap := p.d(8)
	colW := (w - 2*gap) / 3
	valFace := p.face(ui.FontSans, 20)
	rad := p.d(8)

	for i := 0; i < 3; i++ {
		bx := x + i*(colW+gap)
		active := v.Editing && v.EditField == i
		border := maxInt(2, p.d(1.2))
		borderGray := grayLine
		fill := grayPaper
		if active {
			border = maxInt(3, p.d(2))
			borderGray = grayInk
			fill = graySoft
		}
		p.c.StrokeRoundedRect(bx, y, colW, h, rad, border, borderGray, fill)

		text := v.Numbers[i]
		if text == "" {
			text = "—"
		}
		textGray := grayInk
		if v.Numbers[i] == "" {
			textGray = grayDimOff
		}
		vw := ui.MeasureString(valFace, text)
		vy := y + (h-valFace.Metrics().Height.Ceil())/2
		p.c.DrawText(valFace, text, bx+(colW-vw)/2, vy, textGray, 2)

		if !v.Editing && !v.Running && !v.ShowSettings {
			p.addHit(layout, fmt.Sprintf("%s%d", actField, i), image.Rect(bx, y, bx+colW, y+h))
		}
	}
}

func (p *painter) drawTimeInfo(v *ViewState, cx, y int) {
	face := p.face(ui.FontSans, 10)
	anchor := v.TimeAnchor
	if anchor.IsZero() {
		anchor = v.NowOrNow()
	}
	text := anchor.Format("2006-01-02 15:04")
	if lr, err := LunarFromDate(anchor); err == nil {
		text += fmt.Sprintf(" · 农历%s%s月%s %s时", map[bool]string{true: "闰", false: ""}[lr.Leap],
			strings.TrimSuffix(LunarMonthLabel(lr.Month), "月"), lunarDayLabel(lr.Day), ShichenNames[lr.Shichen-1])
	} else {
		text += " · 农历仅支持 1900–2100 年"
	}
	tw := ui.MeasureString(face, text)
	p.c.DrawText(face, text, cx-tw/2, y, grayMuted, 0)
}

// NowOrNow 在未显式记录基准时间时兜底返回当前时间。
func (v *ViewState) NowOrNow() time.Time {
	if !v.TimeAnchor.IsZero() {
		return v.TimeAnchor
	}
	return time.Now()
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
	if v.Running || v.Editing {
		return
	}
	items := []struct {
		label  string
		action string
	}{
		{"-1天", actTimePrevDay},
		{"+1天", actTimeNextDay},
		{"此刻", actTimeNow},
		{"农历→数字", actTimeToLunar},
	}
	gap := p.d(6)
	bw := (w - 3*gap) / 4
	face := p.face(ui.FontSans, 11)
	for i, it := range items {
		bx := x + i*(bw+gap)
		p.c.StrokeRoundedRect(bx, y, bw, h, p.d(7), maxInt(2, p.d(1.2)), grayInk, grayPaper)
		tw := ui.MeasureString(face, it.label)
		ty := y + (h-face.Metrics().Height.Ceil())/2
		p.c.DrawText(face, it.label, bx+(bw-tw)/2, ty, grayInk, 1)
		p.addHit(layout, it.action, image.Rect(bx, y, bx+bw, y+h))
	}
}

func (p *painter) drawActions(v *ViewState, layout *ScreenLayout, x, y, w, h int) {
	if v.Editing {
		return
	}
	gap := p.d(8)
	castW := (w*64 - gap*100) / 100
	resetW := w - castW - gap
	rad := p.d(9)
	face := p.face(ui.FontSans, 15)
	ghostFace := p.face(ui.FontSans, 13)

	// 起卦主按钮
	castLabel := "起卦！落子无悔！"
	labelGray := grayPaper
	bg := grayInk
	if v.Running {
		castLabel = "道爷掐指一算…"
		bg = grayDimOn
	}
	p.c.FillRoundedRect(x, y, castW, h, rad, bg)
	tw := ui.MeasureString(face, castLabel)
	ty := y + (h-face.Metrics().Height.Ceil())/2
	p.c.DrawText(face, castLabel, x+(castW-tw)/2, ty, labelGray, 2)
	if !v.Running {
		p.addHit(layout, actCast, image.Rect(x, y, x+castW, y+h))
	}

	// 重新来过次按钮
	rx := x + castW + gap
	p.c.StrokeRoundedRect(rx, y, resetW, h, rad, maxInt(2, p.d(1.2)), grayLine, grayPaper)
	rw := ui.MeasureString(ghostFace, "重新来过")
	ry := y + (h-ghostFace.Metrics().Height.Ceil())/2
	p.c.DrawText(ghostFace, "重新来过", rx+(resetW-rw)/2, ry, grayInk, 1)
	p.addHit(layout, actReset, image.Rect(rx, y, rx+resetW, y+h))
}

func (p *painter) drawFooterHint(cx, y int) {
	face := p.face(ui.FontSans, 9.5)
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
	sheetBottom := p.h - p.d(6)

	// 面板底板
	rad := p.d(14)
	p.c.FillRoundedRect(dx, sheetTop, sheetW, sheetBottom-sheetTop, rad, grayPaper)
	p.c.StrokeRoundedRect(dx, sheetTop, sheetW, sheetBottom-sheetTop, rad, maxInt(3, p.d(1.5)), grayInk, grayPaper)

	pad := p.d(14)
	innerX := dx + pad
	innerW := sheetW - 2*pad
	cy := sheetTop + p.d(10)

	titleFace := p.face(ui.FontSans, 11)
	title := fmt.Sprintf("输入 %s（1 ~ %d）", fieldLabels[v.EditField], MaxInput)
	p.c.DrawText(titleFace, title, innerX, cy, grayMuted, 1)
	if v.EditError != "" {
		errFace := p.face(ui.FontSans, 11)
		ew := ui.MeasureString(errFace, v.EditError)
		p.c.DrawText(errFace, v.EditError, innerX+innerW-ew, cy, grayInk, 2)
	}
	cy += titleFace.Metrics().Height.Ceil() + p.d(4)

	// 当前输入值展示框
	valH := p.d(40)
	p.c.StrokeRoundedRect(innerX, cy, innerW, valH, p.d(8), maxInt(2, p.d(1.2)), grayInk, graySoft)
	valFace := p.face(ui.FontSans, 22)
	valText := v.EditText
	if valText == "" {
		valText = "—"
	}
	vw := ui.MeasureString(valFace, valText)
	p.c.DrawText(valFace, valText, innerX+(innerW-vw)/2, cy+(valH-valFace.Metrics().Height.Ceil())/2, grayInk, 2)
	cy += valH + p.d(8)

	// 键盘 4 列
	gap := p.d(6)
	keyW := (innerW - 3*gap) / 4
	keyH := (sheetBottom - cy - pad - 3*gap) / 4
	keyFace := p.face(ui.FontSans, 18)
	fnFace := p.face(ui.FontSans, 13)

	type keyDef struct {
		label  string
		action string
		kind   int // 0 数字 1 功能键 2 主操作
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
				p.c.StrokeRoundedRect(kx, cy, kw, keyH, p.d(8), maxInt(2, p.d(1.2)), grayInk, grayPaper)
				tw := ui.MeasureString(keyFace, it.label)
				p.c.DrawText(keyFace, it.label, kx+(kw-tw)/2, cy+(keyH-keyFace.Metrics().Height.Ceil())/2, grayInk, 1)
			case 1:
				p.c.StrokeRoundedRect(kx, cy, kw, keyH, p.d(8), maxInt(2, p.d(1.2)), grayLine, graySoft)
				tw := ui.MeasureString(fnFace, it.label)
				p.c.DrawText(fnFace, it.label, kx+(kw-tw)/2, cy+(keyH-fnFace.Metrics().Height.Ceil())/2, grayInk, 1)
			case 2:
				p.c.FillRoundedRect(kx, cy, kw, keyH, p.d(8), grayInk)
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
	p.c.FillRoundedRect(px, py+p.d(6), panelW, panelH, p.d(16), grayDimOff)
	p.c.StrokeRoundedRect(px, py, panelW, panelH, p.d(16), maxInt(3, p.d(1.5)), grayInk, grayPaper)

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

	p.c.DrawText(secFace, "屏幕方向（全屏铺满 · 旋转 90°）", cx, cy, grayMuted, 1)
	cy += secFace.Metrics().Height.Ceil() + p.d(8)
	colW := (cw - gap) / 2
	opts := []struct {
		label  string
		action string
		active bool
	}{
		{"竖屏", actOrient + "portrait", v.Orient != "landscape"},
		{"横屏", actOrient + "landscape", v.Orient == "landscape"},
	}
	for i, o := range opts {
		bx := cx + i*(colW+gap)
		fill, fg := grayPaper, grayInk
		if o.active {
			fill, fg = grayInk, grayPaper
		}
		p.c.StrokeRoundedRect(bx, cy, colW, btnH, p.d(9), maxInt(2, p.d(1.4)), grayInk, fill)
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
			p.c.FillRoundedRect(bx, cy, actW, btnH, p.d(9), grayInk)
			tw := ui.MeasureString(btnFace, a.label)
			p.c.DrawText(btnFace, a.label, bx+(actW-tw)/2, cy+(btnH-btnFace.Metrics().Height.Ceil())/2, grayPaper, 1)
		} else {
			p.c.StrokeRoundedRect(bx, cy, actW, btnH, p.d(9), maxInt(2, p.d(1.4)), grayLine, grayPaper)
			tw := ui.MeasureString(btnFace, a.label)
			p.c.DrawText(btnFace, a.label, bx+(actW-tw)/2, cy+(btnH-btnFace.Metrics().Height.Ceil())/2, grayInk, 1)
		}
		hits = append(hits, HitRegion{Action: a.action, Rect: image.Rect(bx, cy, bx+actW, cy+btnH)})
	}
	return hits
}

// ---------------------------------------------------------------- 书架封面

// RenderCoverIcon 绘制 600×900 的书架封面：墨色底 + 像素手掌 + 书名。
func RenderCoverIcon(fb *ui.FontBook, w, h int) *ui.Canvas {
	const (
		bgCover  uint8 = 0x18
		light    uint8 = 0xF4
		mid      uint8 = 0xB8
		subtle   uint8 = 0x88
		handFill uint8 = 0xE9
		handLine uint8 = 0x18
	)
	c := ui.NewCanvas(w, h, bgCover)

	// 细边框
	m := w * 7 / 100
	c.StrokeRoundedRect(m, m, w-2*m, h-2*m, 8, 3, 0x55, bgCover)

	// 像素手掌
	cell := w / 70
	if cell*handRows > h*52/100 {
		cell = h * 52 / 100 / handRows
	}
	ox := (w - handCols*cell) / 2
	oy := h * 7 / 100
	drawPixelHandColors(c, ox, oy, cell, handArt, handFill, handLine, 0x8A, bgCover)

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

func drawPixelHandColors(c *ui.Canvas, ox, oy, cell int, h *PixelHand, fill, outline, crease, bg uint8) {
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
