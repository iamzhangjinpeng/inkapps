package main

import (
	"image"
	"math"

	"github.com/iamzhangjinpeng/inkapps/pkg/ui"
)

// 像素风手掌画布尺寸（单位：像素格）。左手掌心朝自己：拇指在左，
// 从左到右依次为食指、中指、无名指、小指。
const (
	handCols = 48
	handRows = 56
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
	X  float64
	Y  float64
	Fx float64 // 相对画布中心的横向权重，供结果徽标微调使用
	Fy float64
}

// 掌诀在手指上的位置：食指根大安、食指尖留连、中指尖速喜、
// 无名指尖赤口、无名指根小吉、中指根空亡。
func handNodes() [NumHexagrams]NodeAnchor {
	return [NumHexagrams]NodeAnchor{
		{X: 12.0, Y: 29.6}, // 大安：食指根部
		{X: 12.0, Y: 10.6}, // 留连：食指指尖
		{X: 20.0, Y: 8.0},  // 速喜：中指指尖
		{X: 28.0, Y: 11.2}, // 赤口：无名指指尖
		{X: 28.0, Y: 29.6}, // 小吉：无名指根部
		{X: 20.0, Y: 29.6}, // 空亡：中指根部
	}
}

// BuildPixelHand 用几何图元在格点画布上拼出像素手掌：四指 + 手掌 + 拇指，
// 再按 4 邻域描出一圈深色轮廓。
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

	// 手掌（掌心 + 掌根），下缘圆润。
	roundRect(8, 33, 40, 54.5, 3, 3, 8, 9)
	// 四指：指尖半圆，向下插入手掌。
	roundRect(9, 4, 15, 36, 3, 3, 0, 0)       // 食指
	roundRect(17, 1, 23, 36, 3, 3, 0, 0)      // 中指（最长）
	roundRect(25, 5, 31, 36, 3, 3, 0, 0)      // 无名指
	roundRect(33, 15, 38, 36, 2.5, 2.5, 0, 0) // 小指（最短）

	// 拇指：从掌根左侧斜向上伸出的粗胶囊。
	capsule := func(x0, y0, x1, y1, r float64) {
		dx, dy := x1-x0, y1-y0
		len2 := dx*dx + dy*dy
		for y := int(math.Floor(math.Min(y0, y1) - r - 1)); y <= int(math.Ceil(math.Max(y0, y1)+r+1)); y++ {
			for x := int(math.Floor(math.Min(x0, x1) - r - 1)); x <= int(math.Ceil(math.Max(x0, x1)+r+1)); x++ {
				cx, cy := float64(x)+0.5, float64(y)+0.5
				t := ((cx-x0)*dx + (cy-y0)*dy) / len2
				if t < 0 {
					t = 0
				} else if t > 1 {
					t = 1
				}
				px, py := x0+dx*t, y0+dy*t
				if math.Hypot(cx-px, cy-py) <= r {
					set(x, y)
				}
			}
		}
	}
	capsule(6.8, 46.5, 2.6, 32.5, 3.1)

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

	// 指节纹与掌纹：用中间调短横线点缀，增加像素感又不过度抢眼。
	crease := func(row, c0, c1 int) {
		for c := c0; c <= c1; c++ {
			if row >= 0 && row < handRows && c >= 0 && c < handCols && h.Cells[row*handCols+c] == pxFill {
				h.Cells[row*handCols+c] = pxCrease
			}
		}
	}
	crease(18, 10, 13) // 食指指节
	crease(17, 18, 21) // 中指指节
	crease(18, 26, 29) // 无名指指节
	crease(25, 34, 36) // 小指指节
	crease(42, 12, 18) // 掌纹
	crease(45, 17, 25)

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

// HandRect 返回像素手掌在画布上的外接矩形（不含留白，用于命中与排版）。
func HandRect(ox, oy, cell int) image.Rectangle {
	// 图形实际占据列 1..40、行 1..55 左右，留 1 格余量。
	return image.Rect(ox, oy, ox+42*cell, oy+56*cell)
}
