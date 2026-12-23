package main

import "github.com/iamzhangjinpeng/inkapps/pkg/ui"

// 像素风手掌画布尺寸（单位：像素格），参考《星露谷物语》与开罗游戏 16-bit 图标比例。
// 左手掌心朝自己：拇指在左，从左到右依次为食指、中指、无名指、小指。
const (
	handCols = 59
	handRows = 71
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
		{X: 19.8, Y: 29.0}, // 大安：食指根部
		{X: 18.5, Y: 10.5}, // 留连：食指指尖
		{X: 31.2, Y: 6.5},  // 速喜：中指指尖
		{X: 44.0, Y: 9.5},  // 赤口：无名指指尖
		{X: 42.5, Y: 29.0}, // 小吉：无名指根部
		{X: 31.2, Y: 29.0}, // 空亡：中指根部
	}
}

// handSprite 59×71 星露谷/开罗风左手像素精灵：
// '.'=空白, 'o'=浅灰填充, 's'=中灰阴影/掌纹, '#'=深墨描边, 'w'=指尖高光。
var handSprite = [handRows]string{
	"..............................####o........................", // 00
	".............................sssssss.......................", // 01
	"...........................os#oooosso......................", // 02
	"...........................s#owoooss#......................", // 03
	".................ooo.......s#oooooss#......s###............", // 04
	".................###s......s#oooooss#.....sssssso..........", // 05
	"...............sssssss.....s#oooooss#....o#sooo#so.........", // 06
	"..............ossooos#so...s#oooooss#...o#sowoos#s.........", // 07
	"..............#sowoooo#s...s#oooooss#...o#soooos#s.........", // 08
	"..............#soooooo#s...s#oooooss#...o#soooos#s.........", // 09
	"..............#soooooo#s...s#oooooss#...o#soooos#s.........", // 10
	"..............#soooooo#s...s#oooooss#...o#soooos#s.........", // 11
	"..............#soooooo#s...s#oooooss#...o#soooos#s.........", // 12
	"..............#soooooo#s...s#oooooss#..s#oooooosss.........", // 13
	"..............#soooooosss..s#oooooss#..s#oooooo#o..........", // 14
	"..............#soooooos##..s#oooooss#..s#oooooo#o..........", // 15
	"...............s#ooooos##..s#oooooss#..s#ooooos#o....o###s.", // 16
	"...............s#ooooos##..s#oooooss#..s#ooooos#o...sssssss", // 17
	"...............s#ooooos##..s#oooooss#.sssooooos#o..ossooos#", // 18
	"...............s#ooooos##..s#oooooss#.#soooooos#o..#sowoos#", // 19
	"...............s#ooooooss#os#oooooss#.#sooooos#o...#soooos#", // 20
	"...............s#ooooooos#os#oooooss#.#sooooos#....#soooos#", // 21
	"...............s#ooooooos#os#oooooss#.#sooooss#..o#oooooss#", // 22
	"................o#oooooss#os#oooooss#.#sooooss#..s#oooooss#", // 23
	"................o#sooooss#os#oooooss##soooooss#..s#ooooosso", // 24
	"................o#sooooos#ss#oooooss##soooooss#.ssoooooo#s.", // 25
	"................o#ooooooos###oooooss##sooooosss.s#ooooos#s.", // 26
	"................o#soooooos###oooooss##sooooo#s..s#ooooos#s.", // 27
	"................o#ooooooos###sooooss##sooooo#s.#sooooos#so.", // 28
	"..ossso.........ossoooooos###sooooos##oooooo#s.#sooooos#o..", // 29
	"..o####...........#soooooosssooooooossooooos#s.#sooooos#o..", // 30
	".s#ooos##s........#sooooooooooooooooooooooos###oooooss#....", // 31
	"sssoooossss.......#soooooooooooooooooooooooo###oooooss#....", // 32
	"#sooooooosso......#soooooooooooooooooooooooos##oooooss#....", // 33
	"#soooooooos#o.....#soooooooooooooooooooooooooosooooosss....", // 34
	"#ssooooooos#o.....#sooooooooooooooooooooooooooooooos#s.....", // 35
	"sssoooooooosso....#sooooooooooooooooooooooooooooooos#s.....", // 36
	".s#soooooooo#s....#sooooooooooooooooooooooooooooooss#s.....", // 37
	"..o#sooooooos##...#soooooosooooooooooooooooooooooos#s......", // 38
	"..oo#soooooooss#s#ssoooooooosssooooooooooooooooooos#s......", // 39
	"....sssooooooos#s#sssooooooosssooooooooooooooooooos#s......", // 40
	".....s#ooooooooo#####soooooooooosssooooooooooooooos#s......", // 41
	".....s#sooooooooooooooooosoooooooooosssooooooooooos#s......", // 42
	".....osssooooooooooooooooosooooooooooooosssooooooss#s......", // 43
	"......o#ssoooooooooooooooosooooooooooooosssooooosss#o......", // 44
	"........#sooooooooooooooooossoooooooooooooooooooss#........", // 45
	"........#ssoooooooooooooooooosooooooooooooooooooss#........", // 46
	"........sssoooooooooooooooooooooooooooooooooooooss#........", // 47
	".........s#ooooooooooooooooooosoooooooooooooooooss#........", // 48
	".........s#soooooooooooooooooosoooooooooooooooooss#........", // 49
	".........os#soooooooooooooooooosooooooooooooooosss#........", // 50
	"..........o#ssoooooooooooooooooosoooooooooooooosss#........", // 51
	"..........o#sssooooooooooooooooosoooooooooooooosss#........", // 52
	"...........o#ssooooooooooooooooosoooooooooooooos#so........", // 53
	"............ssssooooooooooooooooooooooooooooooos#s.........", // 54
	".............s#sooooooooooooooooooooooooooooooss#s.........", // 55
	"..............o#sssooooooooooooooooooooooooosss#s..........", // 56
	"...............o#sssooooooooooooooooooooooossss#s..........", // 57
	"................sssssoooooooooooooooooooooossssso..........", // 58
	".................s#ssssooooooossssoooooooossss#............", // 59
	"..................o#ssssssssssssssssssssssss#s.............", // 60
	"...................ss###sssssssssssssssss####s.............", // 61
	"....................####ssssssssssssssss#####s.............", // 62
	"....................##ssssssssssssssssssssss#s.............", // 63
	"..................s#os######################ss#............", // 64
	"..................s#osssssssssssssssssssssssss#............", // 65
	"..................s#oooooooooooooooooooooossss#............", // 66
	"..................s#oooooooooooooooooooooossss#............", // 67
	"..................s#oooooooooooooooooooossssss#............", // 68
	"..................ossssssssssssssssssssssssssss............", // 69
	"....................#########################s.............", // 70
}

// BuildPixelHand 将内置的 59×71 像素精灵表解析为 PixelHand 结构。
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
