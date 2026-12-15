package ui

import (
	"fmt"

	"golang.org/x/image/font"
)

// MustFace returns a cached font.Face or panics with context if font creation fails.
func MustFace(fb *FontBook, role FontRole, px int) font.Face {
	face, err := fb.Face(role, px)
	if err != nil {
		panic(fmt.Sprintf("font face init failed (role=%d, px=%d): %v", role, px, err))
	}
	return face
}

// DrawCloseBadge draws a crisp high-contrast circular "×" exit badge.
func (c *Canvas) DrawCloseBadge(x, y, size int) {
	r := size / 2
	cx, cy := x+r, y+r
	c.FillCircle(cx, cy, r, 0x00)
	c.FillCircle(cx, cy, r-3, 0xFF)
	arm := r * 42 / 100
	for d := -arm; d <= arm; d++ {
		c.FillRect(cx+d-1, cy+d-1, 3, 3, 0x00)
		c.FillRect(cx+d-1, cy-d-1, 3, 3, 0x00)
	}
}

// DrawMenuBadge draws a crisp high-contrast circular "≡" settings badge.
func (c *Canvas) DrawMenuBadge(x, y, size int) {
	r := size / 2
	cx, cy := x+r, y+r
	c.FillCircle(cx, cy, r, 0xFF)
	c.FillCircle(cx, cy, r-3, 0x00)
	lineW := r * 92 / 100
	thick := maxInt(3, size/15)
	step := r * 40 / 100
	for _, dy := range []int{-step, 0, step} {
		c.FillRect(cx-lineW/2, cy+dy-thick/2, lineW, thick, 0xFF)
	}
}
