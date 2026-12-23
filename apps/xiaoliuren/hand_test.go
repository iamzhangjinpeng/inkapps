package main

import (
	"image"
	"math"
	"testing"

	"github.com/iamzhangjinpeng/inkapps/pkg/ui"
)

func TestPixelHandShape(t *testing.T) {
	for y, row := range handSprite {
		if len(row) != handCols {
			t.Fatalf("handSprite row %d len = %d, want %d", y, len(row), handCols)
		}
	}
	h := BuildPixelHand()
	if len(h.Cells) != handCols*handRows {
		t.Fatalf("cells len = %d", len(h.Cells))
	}
	var fill, outline, crease, highlight int
	for _, c := range h.Cells {
		switch c {
		case pxFill:
			fill++
		case pxOutline:
			outline++
		case pxCrease:
			crease++
		case pxHighlight:
			highlight++
		}
	}
	if fill < 300 || outline < 100 || crease < 6 {
		t.Errorf("pixel hand looks empty: fill=%d outline=%d crease=%d", fill, outline, crease)
	}
	if highlight != 4 {
		t.Errorf("highlight cells = %d, want 4", highlight)
	}
}

func TestHandNodesInsideHand(t *testing.T) {
	h := BuildPixelHand()
	seen := map[int]bool{}
	for i, n := range h.Nodes {
		c, r := int(n.X), int(n.Y)
		if c < 0 || c >= handCols || r < 0 || r >= handRows {
			t.Fatalf("node %d out of grid: (%.1f, %.1f)", i, n.X, n.Y)
		}
		// 锚点周围 1 格内必须有手掌像素，确保掌诀落在手指上而不是空白背景。
		found := false
		for dy := -1; dy <= 1 && !found; dy++ {
			for dx := -1; dx <= 1 && !found; dx++ {
				x, y := c+dx, r+dy
				if x >= 0 && x < handCols && y >= 0 && y < handRows && h.Cells[y*handCols+x] != pxEmpty {
					found = true
				}
			}
		}
		if !found {
			t.Errorf("node %d (%s) not on hand at (%.1f, %.1f)", i, Hexagrams[i].Key, n.X, n.Y)
		}
		key := c*100 + r
		if seen[key] {
			t.Errorf("node %d shares cell with another node", i)
		}
		seen[key] = true
	}
	// 传统掌诀方位校验：大安在食指根（左下），留连在食指指尖（左上），速喜在中指尖（中上），
	// 赤口在无名指尖（右上），小吉在无名指根（右下），空亡在中指根（中下）。
	daan, liulian, suxi, chikou, xiaoji, kongwang := h.Nodes[0], h.Nodes[1], h.Nodes[2], h.Nodes[3], h.Nodes[4], h.Nodes[5]
	if !(daan.X < suxi.X && suxi.X < chikou.X) {
		t.Error("base/tip columns do not run index < middle < ring")
	}
	if !(liulian.Y < daan.Y && suxi.Y < kongwang.Y && chikou.Y < xiaoji.Y) {
		t.Error("tips should sit above bases")
	}
	if !(daan.Y > liulian.Y && kongwang.Y > suxi.Y && xiaoji.Y > chikou.Y) {
		t.Error("roots should sit below tips")
	}
	// 手指自然微张，同一指的指尖与指根允许有少量横向偏移（不超过 5 格）。
	for _, pair := range [][2]float64{{liulian.X, daan.X}, {suxi.X, kongwang.X}, {chikou.X, xiaoji.X}} {
		if d := pair[0] - pair[1]; d < -5 || d > 5 {
			t.Errorf("tip and root of the same finger drifted too far: %.1f", d)
		}
	}
}

func TestHandNodeLabelsStayInsideBoxes(t *testing.T) {
	fb, err := ui.LoadSystemFonts()
	if err != nil {
		t.Skipf("fonts unavailable: %v", err)
	}
	defer fb.Close()

	for _, cell := range []int{5, 12} {
		pad := handNodeHiPad(cell)
		w := int(math.Round(nodeBoxW*float64(cell))) + 4*pad + 20
		h := int(math.Round(nodeBoxH*float64(cell))) + 4*pad + 20
		for _, hex := range Hexagrams {
			for _, state := range []nodeState{nodeNormal, nodeDim, nodeCurrent} {
				c := ui.NewCanvas(w, h, graySoft)
				p := &painter{fb: fb, c: c, w: w, h: h, s: 1}
				cx, cy := float64(w/2), float64(h/2)
				p.drawHandNode(hex, cx, cy, cell, state)

				bw := int(math.Round(nodeBoxW * float64(cell)))
				bh := int(math.Round(nodeBoxH * float64(cell)))
				bx := int(math.Round(cx)) - bw/2
				by := int(math.Round(cy)) - bh/2
				boxes := []image.Rectangle{image.Rect(bx, by, bx+bw, by+bh)}
				if state != nodeDim {
					shadow := maxInt(1, cell/4)
					boxes = append(boxes, image.Rect(bx+shadow, by+shadow, bx+bw+shadow, by+bh+shadow))
				}
				if state == nodeCurrent {
					boxes = append(boxes, image.Rect(bx-2*pad, by-2*pad, bx+bw+2*pad, by+bh+2*pad))
				}
				for y := 0; y < h; y++ {
					for x := 0; x < w; x++ {
						inside := false
						for _, r := range boxes {
							if image.Pt(x, y).In(r) {
								inside = true
								break
							}
						}
						if !inside && c.Img.GrayAt(x, y).Y != graySoft {
							t.Errorf("cell %d node %s state %d: ink outside box at (%d,%d)", cell, hex.Key, state, x, y)
							y = h
							break
						}
					}
				}
			}
		}
	}
}

func TestHandNodeBoxesDoNotOverlap(t *testing.T) {
	type rect struct{ x0, y0, x1, y1 int }
	makeRect := func(cx, cy float64, cell int, highlight bool) rect {
		w := int(math.Round(nodeBoxW * float64(cell)))
		h := int(math.Round(nodeBoxH * float64(cell)))
		x := int(math.Round(cx)) - w/2
		y := int(math.Round(cy)) - h/2
		if highlight {
			pad := handNodeHiPad(cell)
			x -= 2 * pad
			y -= 2 * pad
			w += 4 * pad
			h += 4 * pad
		}
		return rect{x, y, x + w, y + h}
	}
	intersects := func(a, b rect) bool {
		return a.x0 < b.x1 && b.x0 < a.x1 && a.y0 < b.y1 && b.y0 < a.y1
	}
	h := BuildPixelHand()
	for _, cell := range []int{3, 4, 5, 6} {
		base := make([]rect, len(h.Nodes))
		for i, n := range h.Nodes {
			base[i] = makeRect(n.X*float64(cell), n.Y*float64(cell), cell, false)
		}
		for i := range h.Nodes {
			for j := i + 1; j < len(h.Nodes); j++ {
				if intersects(base[i], base[j]) {
					t.Errorf("cell %d: node %d overlaps node %d", cell, i, j)
				}
			}
			// 落宫高亮外圈也不能压到相邻掌诀的方框。
			hi := makeRect(h.Nodes[i].X*float64(cell), h.Nodes[i].Y*float64(cell), cell, true)
			for j := range h.Nodes {
				if i != j && intersects(hi, base[j]) {
					t.Errorf("cell %d: highlighted node %d overlaps node %d", cell, i, j)
				}
			}
		}
	}
}
