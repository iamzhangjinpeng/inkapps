package main

import (
	"math"

	"github.com/iamzhangjinpeng/inkapps/pkg/ui"
)

// 像素风手掌画布尺寸（单位：像素格）。左手掌心朝自己：拇指在左，
// 从左到右依次为食指、中指、无名指、小指。
const (
	handCols = 68
	handRows = 64
)

// 像素格类型。
const (
	pxEmpty uint8 = iota
	pxFill
	pxOutline
	pxCrease
)

// PixelHand 是一张按格绘制的像素手掌图，以及六个掌诀在格坐标里的中心锚点。
type PixelHand struct {
	Cols  int
	Rows  int
	Cells []uint8
	Nodes [NumHexagrams]NodeAnchor
}

// NodeAnchor 掌诀锚点，使用连续格坐标（格 (c,r) 占据 [c,c+1)×[r,r+1)）。
type NodeAnchor struct {
	X float64
	Y float64
}

// 掌诀在手指上的位置：食指根大安、食指尖留连、中指尖速喜、
// 无名指尖赤口、无名指根小吉、中指根空亡。
func handNodes() [NumHexagrams]NodeAnchor {
	return [NumHexagrams]NodeAnchor{
		{X: 18.2, Y: 32.8}, // 大安：食指根部
		{X: 16.0, Y: 13.0}, // 留连：食指指尖
		{X: 27.8, Y: 8.2},  // 速喜：中指指尖
		{X: 40.0, Y: 12.2}, // 赤口：无名指指尖
		{X: 38.6, Y: 32.8}, // 小吉：无名指根部
		{X: 28.2, Y: 32.8}, // 空亡：中指根部
	}
}

// BuildPixelHand 用几何图元在格点画布上拼出像素手掌：四指（微微张开、带锥度）+
// 手掌 + 鱼际与拇指，再按 4 邻域描出一圈深色轮廓，最后点缀指节纹与掌纹。
func BuildPixelHand() *PixelHand {
	h := &PixelHand{Cols: handCols, Rows: handRows, Cells: make([]uint8, handCols*handRows), Nodes: handNodes()}

	set := func(x, y int) {
		if x >= 0 && x < handCols && y >= 0 && y < handRows {
			h.Cells[y*handCols+x] = pxFill
		}
	}
	// 圆角矩形（每个角可单独给半径），坐标使用连续边界 [x0,x1)×[y0,y1)。
	roundRect := func(x0, y0, x1, y1, rTL, rTR, rBR, rBL float64) {
		for y := int(math.Floor(y0)); y < int(math.Ceil(y1)); y++ {
			for x := int(math.Floor(x0)); x < int(math.Ceil(x1)); x++ {
				cx, cy := float64(x)+0.5, float64(y)+0.5
				if cx < x0 || cx >= x1 || cy < y0 || cy >= y1 {
					continue
				}
				if rTL > 0 && cx < x0+rTL && cy < y0+rTL {
					if math.Hypot(cx-(x0+rTL), cy-(y0+rTL)) > rTL {
						continue
					}
				}
				if rTR > 0 && cx > x1-rTR && cy < y0+rTR {
					if math.Hypot(cx-(x1-rTR), cy-(y0+rTR)) > rTR {
						continue
					}
				}
				if rBR > 0 && cx > x1-rBR && cy > y1-rBR {
					if math.Hypot(cx-(x1-rBR), cy-(y1-rBR)) > rBR {
						continue
					}
				}
				if rBL > 0 && cx < x0+rBL && cy > y1-rBL {
					if math.Hypot(cx-(x0+rBL), cy-(y1-rBL)) > rBL {
						continue
					}
				}
				set(x, y)
			}
		}
	}
	// 椭圆。
	ellipse := func(cx, cy, rx, ry float64) {
		for y := int(math.Floor(cy - ry)); y <= int(math.Ceil(cy+ry)); y++ {
			for x := int(math.Floor(cx - rx)); x <= int(math.Ceil(cx+rx)); x++ {
				px, py := float64(x)+0.5, float64(y)+0.5
				if (px-cx)*(px-cx)/(rx*rx)+(py-cy)*(py-cy)/(ry*ry) <= 1 {
					set(x, y)
				}
			}
		}
	}
	// 锥形胶囊：从 (x0,y0) 半径 r0 到 (x1,y1) 半径 r1，两端圆头。
	taperedCapsule := func(x0, y0, r0, x1, y1, r1 float64) {
		dx, dy := x1-x0, y1-y0
		len2 := dx*dx + dy*dy
		rmax := math.Max(r0, r1) + 1
		for y := int(math.Floor(math.Min(y0, y1) - rmax)); y <= int(math.Ceil(math.Max(y0, y1)+rmax)); y++ {
			for x := int(math.Floor(math.Min(x0, x1) - rmax)); x <= int(math.Ceil(math.Max(x0, x1)+rmax)); x++ {
				cx, cy := float64(x)+0.5, float64(y)+0.5
				t := ((cx-x0)*dx + (cy-y0)*dy) / len2
				if t < 0 {
					t = 0
				} else if t > 1 {
					t = 1
				}
				px, py := x0+dx*t, y0+dy*t
				r := r0 + (r1-r0)*t
				if math.Hypot(cx-px, cy-py) <= r {
					set(x, y)
				}
			}
		}
	}

	// 手掌主体：上宽、掌根略收，下方接一截手腕。
	roundRect(14, 30.5, 53.5, 55.5, 6, 6, 10, 11)
	roundRect(22, 51, 46, 61, 4, 4, 6, 6)
	// 四指：并拢、指尖圆润，自然微张，指根插入手掌。
	taperedCapsule(18.0, 35, 5.1, 16.0, 9.5, 4.6)  // 食指
	taperedCapsule(28.2, 35, 5.2, 28.0, 4.5, 4.7)  // 中指（最长）
	taperedCapsule(38.6, 35, 5.1, 41.0, 9.0, 4.6)  // 无名指
	taperedCapsule(48.2, 35, 4.7, 50.6, 18.5, 4.1) // 小指（最短，紧贴无名指）
	// 鱼际（拇指根部的肉垫）与斜向外伸的拇指。
	ellipse(16.5, 45.5, 7.0, 10.0)
	taperedCapsule(13.8, 44.5, 5.0, 8.2, 28.5, 4.2)

	// 描边：紧邻空白（或越界）的填充格变成轮廓。
	outline := make([]bool, len(h.Cells))
	for y := 0; y < handRows; y++ {
		for x := 0; x < handCols; x++ {
			if h.Cells[y*handCols+x] != pxFill {
				continue
			}
			edge := false
			for _, d := range [4][2]int{{0, -1}, {0, 1}, {-1, 0}, {1, 0}} {
				nx, ny := x+d[0], y+d[1]
				if nx < 0 || nx >= handCols || ny < 0 || ny >= handRows || h.Cells[ny*handCols+nx] == pxEmpty {
					edge = true
					break
				}
			}
			if edge {
				outline[y*handCols+x] = true
			}
		}
	}
	for i, isEdge := range outline {
		if isEdge {
			h.Cells[i] = pxOutline
		}
	}

	// 指节纹：每根手指中段的短横线（只落在填充格内，不碰轮廓）。
	creaseAt := func(row int, c0, c1 int) {
		for c := c0; c <= c1; c++ {
			if row >= 0 && row < handRows && c >= 0 && c < handCols && h.Cells[row*handCols+c] == pxFill {
				h.Cells[row*handCols+c] = pxCrease
			}
		}
	}
	creaseAt(21, 14, 18) // 食指指节
	creaseAt(19, 25, 31) // 中指指节
	creaseAt(21, 37, 43) // 无名指指节
	creaseAt(29, 47, 51) // 小指指节
	// 掌纹：生命线弧 + 智慧线 + 腕纹，用连续细线勾出，简洁不杂乱。
	creaseCurve := func(sample func(t float64) (float64, float64)) {
		for i := 0; i <= 100; i++ {
			x, y := sample(float64(i) / 100)
			creaseAt(int(math.Round(y)), int(math.Round(x)), int(math.Round(x)))
		}
	}
	creaseCurve(func(t float64) (float64, float64) { // 生命线：绕拇指根部的弧
		return 19.5 + 7*t*t, 36 + 9.5*t
	})
	creaseCurve(func(t float64) (float64, float64) { // 智慧线：横过掌心的浅弧
		return 24.5 + 11*t, 37 + 2.2*t + 0.6*math.Sin(t*math.Pi)
	})
	creaseAt(56, 25, 31) // 腕纹 1
	creaseAt(57, 35, 41) // 腕纹 2

	return h
}

// DrawPixelHand 将像素手掌按 cell 像素/格绘制到画布，左上角为 (ox, oy)。
func DrawPixelHand(c *ui.Canvas, ox, oy, cell int, h *PixelHand) {
	const (
		outlineGray uint8 = 0x1A
		fillGray    uint8 = 0xE2
		creaseGray  uint8 = 0x86
	)
	for y := 0; y < h.Rows; y++ {
		for x := 0; x < h.Cols; x++ {
			var g uint8
			switch h.Cells[y*h.Cols+x] {
			case pxFill:
				g = fillGray
			case pxOutline:
				g = outlineGray
			case pxCrease:
				g = creaseGray
			default:
				continue
			}
			c.FillRect(ox+x*cell, oy+y*cell, cell, cell, g)
		}
	}
}
