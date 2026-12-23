package main

import "github.com/iamzhangjinpeng/inkapps/pkg/ui"

// 像素风手掌画布尺寸（单位：像素格），参考《星露谷物语》/ 开罗游戏 16-bit 图标与传统施无畏印掌诀手势。
// 左手掌心朝自己：拇指微张在左，食指、中指、无名指、小指竖直并拢。
const (
	handCols = 34
	handRows = 54
)

// 像素格类型。
const (
	pxEmpty uint8 = iota
	pxFill
	pxOutline
	pxCrease
	pxHighlight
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
		{X: 14.5, Y: 19.0}, // 大安：食指根部
		{X: 14.5, Y: 9.0},  // 留连：食指指尖
		{X: 20.5, Y: 6.0},  // 速喜：中指指尖
		{X: 26.0, Y: 8.5},  // 赤口：无名指指尖
		{X: 26.0, Y: 19.0}, // 小吉：无名指根部
		{X: 20.5, Y: 19.0}, // 空亡：中指根部
	}
}

// handSprite 34×54 星露谷/开罗风四指并拢左手像素精灵：
// '.'=空白, 'o'=浅灰填充, 's'=中灰阴影/掌纹, '#'=深墨描边, 'w'=指尖高光。
var handSprite = [handRows]string{
	"...................###............", // 00
	"..................#ooo#...........", // 01
	".................#oooos#..........", // 02
	".................#oooos#.##.......", // 03
	".............###.#oooos##oo#......", // 04
	"............#woo##oooos#woos#.....", // 05
	"...........#oooos#oooos#ooos#.....", // 06
	"...........#oooos#oooos#ooos#.....", // 07
	"...........#oooos#sssss#ooos#.....", // 08
	"...........#oooos#oooos#ooos#.....", // 09
	"...........#oooos#oooos#soos#.##..", // 10
	"...........#oooos#oooos#ooos##oo#.", // 11
	"...........#oooos#oooos#ooos#ooos#", // 12
	"...........#oooos#oooos#ooos#ooos#", // 13
	"...........#oooos#ossss#ooos#ooos#", // 14
	"...........#oooos#sooss#ooos#ooos#", // 15
	"...........#oooos#oooos#ssss#ooos#", // 16
	"...........#oosss#oooos#osss#ooos#", // 17
	"...........#oooos#oooos#ooos#ooos#", // 18
	"...........#oooos#oooos#ooos#ooos#", // 19
	"...........#oooos#oooos#ooos#ooos#", // 20
	".###.......#oooos#sooss#ooos#ooss#", // 21
	"#ooo#......#oooss#ssss##soos#ooos#", // 22
	"#sooo#.....#ssssssooooosssss#ooos#", // 23
	"#wsooo#....#soooooooooooooo##ooos#", // 24
	".#woooo#..#ssooooooooooooooo#soos#", // 25
	".#soooo#..#sooooooooooooooooossos#", // 26
	"..#ooos#..#soooooooooooooooooooss#", // 27
	"..#oooss#.#ssooooooosooooooooooos#", // 28
	"..#soooos##soossooooosoooooooooos#", // 29
	"...#oooos##sooossssoooosoooooooos#", // 30
	"...#soooos#ssooosoossoooossooooos#", // 31
	"...#soooosssooooosoossoooooosssss#", // 32
	"....#ooooosooosooosooosooooooooos#", // 33
	"....#ooooooooooooosooooooooooooos#", // 34
	"....#sooosooooooooosoooooooooooss#", // 35
	"....#sooooooooooooosoooooooooooss#", // 36
	".....#sooooooooooooooooooooooooss#", // 37
	".....#ssoooooooooooosoooooooooos#.", // 38
	"......#soooooooooooosoooooooooos#.", // 39
	".......#sooooooooooosoooooooooss#.", // 40
	".......#ssoooooooooosoooooooooss#.", // 41
	"........#ssooooooooosooooooooss#..", // 42
	".........#ssoooooooooooooooooss#..", // 43
	"..........#ssoooooooooooooooss#...", // 44
	"...........#ssssssoooooooosss#....", // 45
	"...........##ssssssooosssssss#....", // 46
	"............#sssssooosssssss#.....", // 47
	"............#sssoooooooossss#.....", // 48
	"...........##ssoooosooooosss###...", // 49
	"...........#o################s#...", // 50
	"...........#oooooooooooooossss#...", // 51
	"...........###ooooooooooosss###...", // 52
	".............###############......", // 53
}

// BuildPixelHand 将内置的 34×54 像素精灵表解析为 PixelHand 结构。
func BuildPixelHand() *PixelHand {
	h := &PixelHand{
		Cols:  handCols,
		Rows:  handRows,
		Cells: make([]uint8, handCols*handRows),
		Nodes: handNodes(),
	}
	for y, row := range handSprite {
		for x := 0; x < len(row) && x < handCols; x++ {
			switch row[x] {
			case 'o':
				h.Cells[y*handCols+x] = pxFill
			case '#':
				h.Cells[y*handCols+x] = pxOutline
			case 's':
				h.Cells[y*handCols+x] = pxCrease
			case 'w':
				h.Cells[y*handCols+x] = pxHighlight
			}
		}
	}
	return h
}

// DrawPixelHand 将像素手掌按 cell 像素/格绘制到画布，左上角为 (ox, oy)。
func DrawPixelHand(c *ui.Canvas, ox, oy, cell int, h *PixelHand) {
	const (
		outlineGray   uint8 = 0x16
		fillGray      uint8 = 0xE8
		creaseGray    uint8 = 0xA6
		highlightGray uint8 = 0xFC
	)
	drawPixelHandColorsEx(c, ox, oy, cell, h, fillGray, outlineGray, creaseGray, highlightGray)
}
