package ui

import (
	"image"
	"image/color"
	"math"
	"strings"
	"unicode"

	"golang.org/x/image/font"
	"golang.org/x/image/math/fixed"
)

// Canvas wraps an 8-bit grayscale image with crisp e-ink vector & text drawing primitives.
type Canvas struct {
	Img *image.Gray
}

// NewCanvas allocates a grayscale canvas filled with bg.
func NewCanvas(w, h int, bg uint8) *Canvas {
	img := image.NewGray(image.Rect(0, 0, w, h))
	c := &Canvas{Img: img}
	c.Fill(bg)
	return c
}

func (c *Canvas) Width() int  { return c.Img.Bounds().Dx() }
func (c *Canvas) Height() int { return c.Img.Bounds().Dy() }

func (c *Canvas) Fill(gray uint8) {
	for i := range c.Img.Pix {
		c.Img.Pix[i] = gray
	}
}

func (c *Canvas) SetGray(x, y int, gray uint8) {
	if x < 0 || y < 0 || x >= c.Width() || y >= c.Height() {
		return
	}
	c.Img.Pix[c.Img.PixOffset(x, y)] = gray
}

func (c *Canvas) BlendGray(x, y int, gray uint8, alpha float64) {
	if x < 0 || y < 0 || x >= c.Width() || y >= c.Height() || alpha <= 0 {
		return
	}
	if alpha >= 1 {
		c.SetGray(x, y, gray)
		return
	}
	off := c.Img.PixOffset(x, y)
	dst := float64(c.Img.Pix[off])
	v := dst*(1-alpha) + float64(gray)*alpha
	if v < 0 {
		v = 0
	} else if v > 255 {
		v = 255
	}
	c.Img.Pix[off] = uint8(v + 0.5)
}

func (c *Canvas) FillRect(x, y, w, h int, gray uint8) {
	if w <= 0 || h <= 0 {
		return
	}
	x0, y0 := maxInt(0, x), maxInt(0, y)
	x1, y1 := minInt(c.Width(), x+w), minInt(c.Height(), y+h)
	for py := y0; py < y1; py++ {
		off := c.Img.PixOffset(x0, py)
		for i := 0; i < x1-x0; i++ {
			c.Img.Pix[off+i] = gray
		}
	}
}

func (c *Canvas) DrawHLine(x, y, w, thickness int, gray uint8) {
	c.FillRect(x, y, w, thickness, gray)
}

// FillCircle draws a smooth anti-aliased filled circle.
func (c *Canvas) FillCircle(cx, cy, r int, gray uint8) {
	if r <= 0 {
		return
	}
	rf := float64(r)
	for dy := -r - 1; dy <= r+1; dy++ {
		py := cy + dy
		if py < 0 || py >= c.Height() {
			continue
		}
		for dx := -r - 1; dx <= r+1; dx++ {
			px := cx + dx
			if px < 0 || px >= c.Width() {
				continue
			}
			dist := math.Hypot(float64(dx), float64(dy))
			if dist <= rf-0.5 {
				c.SetGray(px, py, gray)
			} else if dist < rf+0.5 {
				c.BlendGray(px, py, gray, rf+0.5-dist)
			}
		}
	}
}

// FillRoundedRect draws an anti-aliased filled rounded rectangle.
func (c *Canvas) FillRoundedRect(x, y, w, h, radius int, gray uint8) {
	if w <= 0 || h <= 0 {
		return
	}
	if radius <= 0 {
		c.FillRect(x, y, w, h, gray)
		return
	}
	maxR := minInt(w, h) / 2
	if radius > maxR {
		radius = maxR
	}

	// Fast center fill
	c.FillRect(x+radius, y, w-2*radius, h, gray)
	c.FillRect(x, y+radius, radius, h-2*radius, gray)
	c.FillRect(x+w-radius, y+radius, radius, h-2*radius, gray)

	rf := float64(radius)
	corners := [4]struct {
		cx, cy float64
		x0, y0 int
		x1, y1 int
	}{
		{float64(x + radius), float64(y + radius), x, y, x + radius, y + radius},
		{float64(x + w - radius - 1), float64(y + radius), x + w - radius, y, x + w, y + radius},
		{float64(x + radius), float64(y + h - radius - 1), x, y + h - radius, x + radius, y + h},
		{float64(x + w - radius - 1), float64(y + h - radius - 1), x + w - radius, y + h - radius, x + w, y + h},
	}

	for _, corner := range corners {
		for py := corner.y0; py < corner.y1; py++ {
			for px := corner.x0; px < corner.x1; px++ {
				dist := math.Hypot(float64(px)-corner.cx, float64(py)-corner.cy)
				if dist <= rf-0.5 {
					c.SetGray(px, py, gray)
				} else if dist < rf+0.5 {
					c.BlendGray(px, py, gray, rf+0.5-dist)
				}
			}
		}
	}
}

// StrokeRoundedRect draws a rounded rectangle border by layering outer and inner fills.
func (c *Canvas) StrokeRoundedRect(x, y, w, h, radius, border int, borderGray, fillGray uint8) {
	if border > 0 {
		c.FillRoundedRect(x, y, w, h, radius, borderGray)
		innerR := maxInt(0, radius-border)
		c.FillRoundedRect(x+border, y+border, w-2*border, h-2*border, innerR, fillGray)
	} else {
		c.FillRoundedRect(x, y, w, h, radius, fillGray)
	}
}

// MeasureString returns pixel width of text in the given face.
func MeasureString(face font.Face, text string) int {
	return font.MeasureString(face, text).Ceil()
}

// DrawText renders a single line of text with top-left at (x, y).
// When bold > 0, applies clean horizontal faux-bold passes for crisp e-ink headings.
func (c *Canvas) DrawText(face font.Face, text string, x, y int, gray uint8, bold int) int {
	if text == "" {
		return 0
	}
	metrics := face.Metrics()
	baseline := y + metrics.Ascent.Ceil()
	src := image.NewUniform(color.Gray{Y: gray})

	passes := 1 + bold
	if passes < 1 {
		passes = 1
	}
	var endDot fixed.Point26_6
	for p := 0; p < passes; p++ {
		d := &font.Drawer{
			Dst:  c.Img,
			Src:  src,
			Face: face,
			Dot:  fixed.P(x+p, baseline),
		}
		d.DrawString(text)
		endDot = d.Dot
	}
	return endDot.X.Ceil() - x
}

// WrapText splits text into lines fitting within maxWidth pixels (CJK & word aware).
func WrapText(face font.Face, text string, maxWidth int) []string {
	if text == "" {
		return nil
	}
	if maxWidth <= 0 {
		return strings.Split(text, "\n")
	}

	var lines []string
	paragraphs := strings.Split(text, "\n")
	for _, para := range paragraphs {
		if para == "" {
			lines = append(lines, "")
			continue
		}
		tokens := tokenizeForWrap(para)
		var cur strings.Builder
		for _, tok := range tokens {
			cand := cur.String() + tok
			if cur.Len() > 0 && MeasureString(face, cand) > maxWidth {
				lines = append(lines, strings.TrimRight(cur.String(), " "))
				cur.Reset()
				tok = strings.TrimLeft(tok, " ")
			}
			// If a single long token still exceeds maxWidth, split by runes.
			if cur.Len() == 0 && MeasureString(face, tok) > maxWidth {
				for _, r := range tok {
					rs := string(r)
					if cur.Len() > 0 && MeasureString(face, cur.String()+rs) > maxWidth {
						lines = append(lines, cur.String())
						cur.Reset()
					}
					cur.WriteRune(r)
				}
				continue
			}
			cur.WriteString(tok)
		}
		if cur.Len() > 0 {
			lines = append(lines, strings.TrimRight(cur.String(), " "))
		}
	}
	return lines
}

// MeasureWrappedHeight computes total pixel height of wrapped lines with lineSpacing multiplier.
func MeasureWrappedHeight(face font.Face, lines []string, lineSpacing float64) int {
	if len(lines) == 0 {
		return 0
	}
	lineH := face.Metrics().Height.Ceil()
	step := int(math.Round(float64(lineH) * lineSpacing))
	if step < lineH {
		step = lineH
	}
	return lineH + (len(lines)-1)*step
}

// DrawWrappedText renders wrapped lines starting at (x, y) and returns total height drawn.
func (c *Canvas) DrawWrappedText(face font.Face, lines []string, x, y int, lineSpacing float64, gray uint8, bold int) int {
	if len(lines) == 0 {
		return 0
	}
	lineH := face.Metrics().Height.Ceil()
	step := int(math.Round(float64(lineH) * lineSpacing))
	if step < lineH {
		step = lineH
	}
	cy := y
	for _, ln := range lines {
		c.DrawText(face, ln, x, cy, gray, bold)
		cy += step
	}
	return lineH + (len(lines)-1)*step
}

// tokenizeForWrap keeps ASCII words together while letting CJK characters wrap naturally,
// and attaches closing punctuation to the preceding token to avoid orphan punctuation.
func tokenizeForWrap(s string) []string {
	runes := []rune(s)
	var tokens []string
	i := 0
	for i < len(runes) {
		r := runes[i]
		if unicode.IsSpace(r) {
			tokens = append(tokens, " ")
			i++
			continue
		}
		if isASCIIWord(r) {
			j := i + 1
			for j < len(runes) && isASCIIWord(runes[j]) {
				j++
			}
			tok := string(runes[i:j])
			tokens = append(tokens, tok)
			i = j
			continue
		}
		// Closing punctuation attaches to previous token so lines never start with "。/，/》/）".
		if isNoLineStartPunct(r) && len(tokens) > 0 {
			tokens[len(tokens)-1] += string(r)
			i++
			continue
		}
		tokens = append(tokens, string(r))
		i++
	}
	return tokens
}

func isASCIIWord(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') ||
		(r >= '0' && r <= '9') || r == '\'' || r == '-' || r == '.'
}

func isNoLineStartPunct(r rune) bool {
	switch r {
	case '，', '。', '、', '；', '：', '！', '？', '”', '’', '」', '』', '》', '〉', '）', '】', '…',
		',', '.', ';', ':', '!', '?', ')', ']', '}':
		return true
	}
	return false
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
