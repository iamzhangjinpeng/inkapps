package main

import (
	"fmt"
	"hash/fnv"
	"image"
	"math"
	"strings"
	"unicode"

	"github.com/iamzhangjinpeng/inkapps/pkg/ui"
)

// BookshelfSourceLabelCN returns the localized display name for a bookshelf data source.
func BookshelfSourceLabelCN(source string) string {
	if source == ShelfSourceRecommend {
		return "为你推荐"
	}
	return "我的书架"
}

// bookshelfEmptyMessage distinguishes never-synced caches from a successful sync that
// legitimately has no public entries to show (e.g. all private or no recommendations).
func bookshelfEmptyMessage(source string, synced bool) string {
	if !synced {
		if source == ShelfSourceRecommend {
			return "尚未同步推荐数据，请联网同步后查看"
		}
		return "尚未同步书架数据，请联网同步后查看"
	}
	if source == ShelfSourceRecommend {
		return "暂无可展示的推荐书籍，稍后再试"
	}
	return "书架暂无可展示的公开书籍"
}

// DrawOrganicBookshelf renders a realistic, slightly messy multi-shelf bookcase in minimalist
// 16-level e-ink style: varied heights & thicknesses, some books pulled forward over the plank,
// some pushed back into the shelf, occasional diagonally leaning books and casual flat stacks.
func DrawOrganicBookshelf(c *ui.Canvas, fb *ui.FontBook, rect image.Rectangle, books []BookshelfBook, rows int, seed uint64, contrast, source string, synced bool) {
	if rect.Dx() < 240 || rect.Dy() < 180 {
		return
	}
	if rows < 2 {
		rows = 3
	}
	if len(books) == 0 {
		f := mustFace(fb, ui.FontSans, clampInt(rect.Dx()/36, 16, 22))
		msg := bookshelfEmptyMessage(source, synced)
		mw := ui.MeasureString(f, msg)
		c.DrawText(f, msg, rect.Min.X+(rect.Dx()-mw)/2, rect.Min.Y+rect.Dy()/2-12, 0x66, 0)
		return
	}

	// Bookcase outer cabinet geometry.
	postW := clampInt(rect.Dx()/80, 8, 13)
	plankH := clampInt(rect.Dy()/(rows*20), 10, 14)
	topCapH := plankH - 2

	wallGray := uint8(0xF0)
	plankFace := uint8(0x76)
	plankEdge := uint8(0x1E)
	postFace := uint8(0x64)
	if contrast == ContrastClassic {
		wallGray = 0xEA
		plankFace = 0x86
		plankEdge = 0x30
		postFace = 0x76
	}

	// Cabinet recessed back wall + vertical side posts + top cap.
	c.FillRect(rect.Min.X, rect.Min.Y, rect.Dx(), rect.Dy(), wallGray)
	c.FillRect(rect.Min.X, rect.Min.Y, postW, rect.Dy(), postFace)
	c.FillRect(rect.Max.X-postW, rect.Min.Y, postW, rect.Dy(), postFace)
	c.FillRect(rect.Min.X, rect.Min.Y, 1, rect.Dy(), plankEdge)
	c.FillRect(rect.Min.X+postW-1, rect.Min.Y, 1, rect.Dy(), plankEdge)
	c.FillRect(rect.Max.X-postW, rect.Min.Y, 1, rect.Dy(), plankEdge)
	c.FillRect(rect.Max.X-1, rect.Min.Y, 1, rect.Dy(), plankEdge)
	c.FillRect(rect.Min.X, rect.Min.Y, rect.Dx(), topCapH, plankFace)
	c.DrawHLine(rect.Min.X, rect.Min.Y, rect.Dx(), 1, plankEdge)
	c.DrawHLine(rect.Min.X, rect.Min.Y+topCapH-1, rect.Dx(), 1, plankEdge)

	innerX := rect.Min.X + postW
	innerW := rect.Dx() - 2*postW
	availH := rect.Dy() - topCapH
	rowH := availH / rows

	// Compute max readTime for subtle thickness mapping.
	var maxRead int64
	for _, b := range books {
		if b.ReadTime > maxRead {
			maxRead = b.ReadTime
		}
	}

	// Deterministic shuffled/cycled view starting from seed so daily/sleep rotation feels alive
	// while keeping top/recent books prominent.
	ordered := orderBooksForShelf(books, seed)

	bookCursor := 0
	for r := 0; r < rows; r++ {
		rowTop := rect.Min.Y + topCapH + r*rowH
		rowBot := rowTop + rowH
		if r == rows-1 {
			rowBot = rect.Max.Y
		}
		plankY := rowBot - plankH
		clearH := plankY - rowTop - 8 // Leave subtle air gap under upper plank.
		if clearH < 60 {
			continue
		}

		// Soft cast shadow under upper plank onto recessed back wall.
		for sy := 0; sy < 7; sy++ {
			sh := uint8(minInt(int(wallGray), 0xCC+sy*5))
			c.DrawHLine(innerX, rowTop+sy, innerW, 1, sh)
		}
		// Subtle vertical inner shadows along left/right side posts.
		for sx := 0; sx < 4; sx++ {
			sh := uint8(minInt(int(wallGray), 0xD2+sx*7))
			c.FillRect(innerX+sx, rowTop, 1, plankY-rowTop, sh)
			c.FillRect(innerX+innerW-1-sx, rowTop, 1, plankY-rowTop, sh)
		}

		if bookCursor >= len(ordered) {
			// If user has very few books, still draw empty wooden plank gracefully.
			drawShelfPlank(c, rect.Min.X, plankY, rect.Dx(), plankH, plankFace, plankEdge)
			continue
		}

		rowSeed := hashU64(fmt.Sprintf("row:%d:%d", r, seed))
		remBooks := len(ordered) - bookCursor
		remRows := rows - r
		// Spread books across all rows so lower shelves never look awkwardly empty
		// when a user has 15-45 books.
		rowBudget := (remBooks + remRows - 1) / remRows
		if remRows > 1 && rowBudget >= 6 {
			// Add gentle ±1 organic variation per row.
			if rowSeed%3 == 0 {
				rowBudget++
			} else if rowSeed%3 == 1 && rowBudget > 6 {
				rowBudget--
			}
		}
		nextCursor := drawOneShelfRow(c, fb, innerX, plankY, innerW, clearH, plankH, plankFace, plankEdge, rect.Min.X, rect.Dx(), ordered, bookCursor, rowBudget, r, rows, rowSeed, maxRead)
		bookCursor = nextCursor
	}
}

type placedSpine struct {
	book  BookshelfBook
	x     int
	w, h  int
	depth int // -1 pushed back, 0 normal, +1 pulled forward over plank
	style int
	lean  float64 // radians; 0 = upright, <0 = lean left, >0 = lean right
	flat  bool
	flatY int
}

func drawOneShelfRow(
	c *ui.Canvas,
	fb *ui.FontBook,
	innerX, plankY, innerW, clearH, plankH int,
	plankFace, plankEdge uint8,
	cabX, cabW int,
	books []BookshelfBook,
	startIdx, rowBudget, rowIdx, totalRows int,
	rowSeed uint64,
	maxRead int64,
) int {
	// Vary horizontal breathing room so shelves feel organic rather than packed wall-to-wall.
	leftMargin := 8 + int(rowSeed%22)
	rightReserve := 10 + int((rowSeed>>5)%20)
	wantFlatStack := (rowIdx == totalRows-1 || (totalRows >= 4 && rowIdx == 1)) && (len(books)-startIdx >= 6) && rowBudget >= 6
	flatReserve := 0
	if wantFlatStack {
		flatReserve = clampInt(innerW/5, 130, 168)
	}

	usableRight := innerX + innerW - rightReserve - flatReserve
	curX := innerX + leftMargin
	idx := startIdx
	standingLimit := startIdx + rowBudget
	if wantFlatStack && rowBudget > 4 {
		standingLimit = startIdx + rowBudget - 2
	}
	if standingLimit > len(books) {
		standingLimit = len(books)
	}

	var standing []placedSpine
	var flatStack []placedSpine
	prevH := 0
	leanUsed := false
	gapInserted := false

	// Mid-row casual gap position (creates 2 natural clusters on wider shelves).
	midGapTrigger := innerX + innerW/3 + int((rowSeed>>9)%uint64(maxInt(1, innerW/4)))

	for idx < standingLimit {
		b := books[idx]
		bhHash := hashU64(b.Title + ":" + b.BookID)

		// Spine width: 32..52px scaled mildly to shelf width, thicker for longer ReadTime/Pinned.
		minW := clampInt(innerW/25, 28, 34)
		maxW := clampInt(innerW/16, 44, 54)
		bw := minW + int(bhHash%uint64(maxInt(1, maxW-minW+1)))
		if maxRead > 0 && b.ReadTime > 0 {
			boost := int(math.Round(float64(b.ReadTime) / float64(maxRead) * 8.0))
			bw = minInt(maxW+4, bw+boost)
		}
		if b.Pinned {
			bw = minInt(maxW+4, bw+4)
		}

		// Spine height: 67%..93% of shelf clearance, avoiding flat identical neighbors.
		minH := roundInt(float64(clearH) * 0.67)
		maxH := roundInt(float64(clearH) * 0.93)
		bh := minH + int((bhHash>>8)%uint64(maxInt(1, maxH-minH+1)))
		if prevH > 0 && absInt(bh-prevH) < 10 {
			if bh+14 <= maxH {
				bh += 14
			} else if bh-14 >= minH {
				bh -= 14
			}
		}

		// Depth: -1 pushed in, 0 normal, +1 pulled forward over plank edge.
		depth := 0
		dRoll := (bhHash ^ rowSeed) % 100
		if b.Pinned || (idx-startIdx < 2 && dRoll < 45) {
			depth = 1
		} else if dRoll < 22 {
			depth = 1
		} else if dRoll > 74 {
			depth = -1
		}

		style := int((bhHash >> 16) % 4)
		if len(standing) > 0 && standing[len(standing)-1].style == style {
			style = (style + 1 + int((bhHash>>20)%3)) % 4
		}

		// Optionally insert a leaning book at the end of the first cluster, then a small gap.
		if !leanUsed && len(standing) >= 3 && curX >= midGapTrigger {
			angleDeg := 11.0 + float64((bhHash>>24)%5)
			rad := angleDeg * math.Pi / 180.0
			leanH := minInt(bh, roundInt(float64(clearH)*0.84))
			leanSpan := int(math.Ceil(float64(leanH)*math.Sin(rad) + float64(bw)*math.Cos(rad)))
			if curX+leanSpan+18 <= usableRight {
				standing = append(standing, placedSpine{
					book:  b,
					x:     curX,
					w:     bw,
					h:     leanH,
					depth: 0,
					style: style,
					lean:  -rad, // top leans left onto previous upright book
				})
				curX += leanSpan + 16 + int((rowSeed>>13)%18)
				prevH = 0
				leanUsed = true
				gapInserted = true
				idx++
				continue
			}
		}

		if curX+bw > usableRight {
			// If we haven't used a leaning book yet and there's room for a subtle right-leaning end book.
			break
		}

		// Tiny organic 0..2px micro-spacing between books.
		microGap := int((bhHash >> 28) % 3)
		if len(standing) == 0 || gapInserted {
			microGap = 0
			gapInserted = false
		}
		if curX+microGap+bw > usableRight {
			break
		}
		curX += microGap

		standing = append(standing, placedSpine{
			book:  b,
			x:     curX,
			w:     bw,
			h:     bh,
			depth: depth,
			style: style,
		})
		curX += bw
		prevH = bh
		idx++
	}

	// Optional casual flat stack of 2 books at the right end of the shelf.
	if wantFlatStack && idx+1 < len(books) {
		stackW := flatReserve - 14
		stackX := innerX + innerW - rightReserve - stackW
		if stackX > curX+10 {
			curY := plankY
			for s := 0; s < 2 && idx < len(books); s++ {
				b := books[idx]
				hHash := hashU64(b.Title + ":flat")
				fh := clampInt(clearH/6, 26, 34)
				fw := stackW - s*8
				fx := stackX + s*4 + int(hHash%5) - 2
				curY -= fh
				flatStack = append(flatStack, placedSpine{
					book:  b,
					x:     fx,
					w:     fw,
					h:     fh,
					depth: 0,
					style: int((hHash >> 8) % 4),
					flat:  true,
					flatY: curY,
				})
				idx++
			}
		}
	}

	// Balance visual weight when a shelf has generous spare space: split the standing books
	// into a left cluster and a right cluster resting near the right wall (or flat stack).
	if len(standing) >= 5 {
		last := standing[len(standing)-1]
		usedRight := last.x + last.w
		if last.lean < 0 {
			alpha := -last.lean
			usedRight = last.x + int(math.Ceil(float64(last.h)*math.Sin(alpha)+float64(last.w)*math.Cos(alpha)))
		}
		spare := usableRight - usedRight
		if spare > 96 {
			// Pick split index right after the leaning book (if any), otherwise ~55% through.
			splitIdx := (len(standing) * 55) / 100
			for i, sp := range standing {
				if sp.lean != 0 && i+1 < len(standing) {
					splitIdx = i + 1
					break
				}
			}
			// Shift the right cluster toward usableRight with a small random margin.
			shift := spare - int((rowSeed>>17)%28)
			if shift > 24 && splitIdx > 0 && splitIdx < len(standing) {
				for i := splitIdx; i < len(standing); i++ {
					standing[i].x += shift
				}
			}
		}
	}

	// Layer 1: Pushed-back books (depth == -1), slightly higher baseline & softer contrast.
	for _, sp := range standing {
		if sp.depth != -1 || sp.lean != 0 {
			continue
		}
		drawUprightSpine(c, fb, sp, plankY-4)
	}

	// Layer 2: Flush upright books (depth == 0), leaning books, and flat stack.
	for _, sp := range standing {
		if sp.depth != 0 || sp.lean != 0 {
			continue
		}
		drawUprightSpine(c, fb, sp, plankY)
	}
	for _, sp := range standing {
		if sp.lean == 0 {
			continue
		}
		drawLeaningSpine(c, fb, sp, plankY)
	}
	for _, sp := range flatStack {
		drawFlatSpine(c, fb, sp)
	}

	// Layer 3: Wooden shelf plank itself.
	drawShelfPlank(c, cabX, plankY, cabW, plankH, plankFace, plankEdge)

	// Layer 4: Pulled-forward books (depth == +1) drawn OVER the plank lip with cast shadow!
	for _, sp := range standing {
		if sp.depth != 1 || sp.lean != 0 {
			continue
		}
		protrude := clampInt(plankH-3, 6, 10)
		// Soft shadow on plank & neighbor right edge.
		c.FillRect(sp.x+sp.w, plankY-sp.h+protrude+6, 4, sp.h-6, 0xB8)
		c.FillRect(sp.x+4, plankY+protrude, sp.w, 4, 0x44)
		drawUprightSpine(c, fb, sp, plankY+protrude)
	}

	return idx
}

func drawShelfPlank(c *ui.Canvas, x, y, w, h int, face, edge uint8) {
	c.FillRect(x, y, w, h, face)
	c.DrawHLine(x, y, w, 1, edge)
	if h >= 6 {
		// Subtle top highlight bevel & bottom edge.
		c.DrawHLine(x+1, y+1, w-2, 1, uint8(minInt(0xD8, int(face)+0x38)))
		c.DrawHLine(x+2, y+h/2, w-4, 1, uint8(maxInt(0x28, int(face)-0x12)))
	}
	c.DrawHLine(x, y+h-1, w, 1, edge)
}

func drawUprightSpine(c *ui.Canvas, fb *ui.FontBook, sp placedSpine, baseY int) {
	y := baseY - sp.h
	spine := renderMinimalSpineCanvas(fb, sp.w, sp.h, sp.book.Title, sp.style, sp.depth)
	copyGrayAt(c.Img, spine.Img, sp.x, y)
}

func drawLeaningSpine(c *ui.Canvas, fb *ui.FontBook, sp placedSpine, plankY int) {
	// Slightly thicker border keeps rotated spines continuous instead of looking dashed.
	spine := renderMinimalSpineCanvasWithBorder(fb, sp.w, sp.h, sp.book.Title, sp.style, 0, 2)
	// sp.lean < 0 means top leans left by alpha = -sp.lean; bottom-left foot rests on plankY
	// shifted right by h*sin(alpha) so top-left just kisses sp.x.
	alpha := -sp.lean
	footX := float64(sp.x) + float64(sp.h)*math.Sin(alpha) + 1.0
	footY := float64(plankY)
	blitRotatedSpine(c, spine, footX, footY, sp.lean)
}

func drawFlatSpine(c *ui.Canvas, fb *ui.FontBook, sp placedSpine) {
	// Render horizontal book spine directly (width = sp.w, height = sp.h).
	bg, fg, border, rule, band := spinePalette(sp.style, 0)
	c.FillRect(sp.x, sp.flatY, sp.w, sp.h, bg)
	c.StrokeRoundedRect(sp.x, sp.flatY, sp.w, sp.h, 2, 1, border, bg)
	// Simple binding lines near left and right edges.
	if sp.style == 3 {
		c.FillRect(sp.x+1, sp.flatY+1, 12, sp.h-2, band)
		c.FillRect(sp.x+sp.w-10, sp.flatY+2, 1, sp.h-4, rule)
	} else {
		c.FillRect(sp.x+8, sp.flatY+2, 1, sp.h-4, rule)
		c.FillRect(sp.x+sp.w-9, sp.flatY+2, 1, sp.h-4, rule)
	}
	title := cleanSpineTitle(sp.book.Title)
	px := clampInt(sp.h-12, 12, 18)
	f := mustFace(fb, ui.FontSerif, px)
	t := truncateToWidth(f, title, sp.w-28)
	tw := ui.MeasureString(f, t)
	th := f.Metrics().Height.Ceil()
	bold := 0
	if sp.style == 0 {
		bold = 1
	}
	c.DrawText(f, t, sp.x+(sp.w-tw)/2, sp.flatY+(sp.h-th)/2, fg, bold)
}

func spinePalette(style, depth int) (bg, fg, border, rule, band uint8) {
	switch style % 4 {
	case 0: // Dark hardcover
		bg, fg, border, rule, band = 0x1E, 0xFA, 0x0A, 0x9C, 0x1E
		if depth == -1 {
			bg, fg, rule = 0x3A, 0xEC, 0xA8
		}
	case 1: // Crisp literary white
		bg, fg, border, rule, band = 0xFF, 0x10, 0x1E, 0x88, 0x24
		if depth == -1 {
			bg, fg, border = 0xEE, 0x2C, 0x48
		}
	case 2: // Soft paper gray
		bg, fg, border, rule, band = 0xE2, 0x14, 0x38, 0x70, 0x30
		if depth == -1 {
			bg, fg, border = 0xD8, 0x30, 0x55
		}
	default: // Banded off-white spine
		bg, fg, border, rule, band = 0xFA, 0x12, 0x26, 0x84, 0x26
		if depth == -1 {
			bg, fg, band = 0xE8, 0x2E, 0x44
		}
	}
	return
}

func renderMinimalSpineCanvas(fb *ui.FontBook, w, h int, rawTitle string, style, depth int) *ui.Canvas {
	return renderMinimalSpineCanvasWithBorder(fb, w, h, rawTitle, style, depth, 0)
}

func renderMinimalSpineCanvasWithBorder(fb *ui.FontBook, w, h int, rawTitle string, style, depth, minBorder int) *ui.Canvas {
	bg, fg, border, rule, band := spinePalette(style, depth)
	sp := ui.NewCanvas(w, h, bg)

	// Minimalist outer border.
	bw := 1
	if depth == 1 && style != 0 {
		bw = 2
	}
	if minBorder > bw {
		bw = minBorder
	}
	sp.DrawHLine(0, 0, w, bw, border)
	sp.DrawHLine(0, h-bw, w, bw, border)
	sp.FillRect(0, 0, bw, h, border)
	sp.FillRect(w-bw, 0, bw, h, border)

	// Minimalist binding decoration lines (no clutter, just classic bookbinding lines).
	textTop := 14
	textBot := h - 14
	switch style % 4 {
	case 0: // Double fine rules top & bottom
		sp.DrawHLine(3, 10, w-6, 1, rule)
		sp.DrawHLine(3, 14, w-6, 1, rule)
		sp.DrawHLine(3, h-15, w-6, 1, rule)
		sp.DrawHLine(3, h-11, w-6, 1, rule)
		textTop = 22
		textBot = h - 22
	case 1: // Single minimalist hairline near top & bottom
		sp.DrawHLine(4, 12, w-8, 1, rule)
		sp.DrawHLine(4, h-13, w-8, 1, rule)
		textTop = 20
		textBot = h - 20
	case 2: // Subtle top/bottom binding bars
		sp.DrawHLine(3, 9, w-6, 2, rule)
		sp.DrawHLine(3, h-11, w-6, 2, rule)
		textTop = 18
		textBot = h - 18
	default: // Solid dark top cap + thin bottom rule
		capH := clampInt(h/12, 12, 18)
		sp.FillRect(bw, bw, w-2*bw, capH, band)
		sp.DrawHLine(4, h-12, w-8, 1, rule)
		textTop = capH + 10
		textBot = h - 18
	}

	// Recessed shadow strip at top for pushed-back books.
	if depth == -1 {
		sp.DrawHLine(1, 1, w-2, 2, 0x99)
	}

	title := cleanSpineTitle(rawTitle)
	if title == "" || textBot-textTop < 24 {
		return sp
	}

	bold := 0
	if style == 0 || depth == 1 {
		bold = 1
	}

	if isMostlyASCII(title) {
		drawRotatedASCIISpineTitle(sp, fb, title, textTop, textBot, fg, bold)
	} else {
		drawVerticalCJKSpineTitle(sp, fb, title, textTop, textBot, fg, bold)
	}
	return sp
}

func drawVerticalCJKSpineTitle(sp *ui.Canvas, fb *ui.FontBook, title string, topY, botY int, fg uint8, bold int) {
	availH := botY - topY
	runes := []rune(title)
	if len(runes) == 0 {
		return
	}

	maxPx := clampInt(sp.Width()-12, 13, 22)
	minPx := 12
	chosenPx := minPx
	for px := maxPx; px >= minPx; px-- {
		step := px + 2
		if len(runes)*step <= availH {
			chosenPx = px
			break
		}
	}

	step := chosenPx + 2
	maxChars := availH / step
	if maxChars < 1 {
		return
	}
	if len(runes) > maxChars {
		if maxChars >= 2 {
			runes = append(runes[:maxChars-1], '…')
		} else {
			runes = runes[:1]
		}
	}

	face := mustFace(fb, ui.FontSerif, chosenPx)
	totalH := len(runes) * step
	startY := topY + (availH-totalH)/2
	if startY < topY {
		startY = topY
	}
	for i, r := range runes {
		ch := string(mapVerticalRune(r))
		cw := ui.MeasureString(face, ch)
		x := (sp.Width() - cw) / 2
		y := startY + i*step
		sp.DrawText(face, ch, x, y, fg, bold)
	}
}

func drawRotatedASCIISpineTitle(sp *ui.Canvas, fb *ui.FontBook, title string, topY, botY int, fg uint8, bold int) {
	availH := botY - topY
	px := clampInt(sp.Width()-12, 12, 18)
	face := mustFace(fb, ui.FontSerif, px)
	t := truncateToWidth(face, title, availH-4)
	tw := ui.MeasureString(face, t)
	th := face.Metrics().Height.Ceil()
	if tw <= 0 || th <= 0 {
		return
	}
	// Draw onto a small horizontal white-on-black/black-on-white mask canvas, then copy rotated 90° CW.
	tmp := ui.NewCanvas(tw+4, th+4, 0xFF)
	tmp.DrawText(face, t, 2, 2, 0x00, bold)

	ox := (sp.Width() - tmp.Height()) / 2
	oy := topY + (availH-tmp.Width())/2
	for sy := 0; sy < tmp.Height(); sy++ {
		for sx := 0; sx < tmp.Width(); sx++ {
			v := tmp.Img.GrayAt(sx, sy).Y
			if v >= 0xF8 {
				continue
			}
			alpha := float64(0xFF-v) / 255.0
			// 90° clockwise rotation: (sx, sy) -> (tmpH-1-sy, sx)
			dx := ox + (tmp.Height() - 1 - sy)
			dy := oy + sx
			if dx >= 1 && dx < sp.Width()-1 && dy >= topY && dy < botY {
				sp.BlendGray(dx, dy, fg, alpha)
			}
		}
	}
}

// blitRotatedSpine blits an upright spine canvas onto dst rotated by angle around its bottom-left corner (0, h).
func blitRotatedSpine(dst, src *ui.Canvas, footX, footY, angle float64) {
	sw, sh := src.Width(), src.Height()
	cosA, sinA := math.Cos(angle), math.Sin(angle)

	// Compute bounding box of the 4 corners in dst coordinates.
	corners := [4][2]float64{
		{0, -float64(sh)},
		{float64(sw), -float64(sh)},
		{0, 0},
		{float64(sw), 0},
	}
	minX, maxX := math.MaxFloat64, -math.MaxFloat64
	minY, maxY := math.MaxFloat64, -math.MaxFloat64
	for _, pt := range corners {
		rx := footX + pt[0]*cosA - pt[1]*sinA
		ry := footY + pt[0]*sinA + pt[1]*cosA
		if rx < minX {
			minX = rx
		}
		if rx > maxX {
			maxX = rx
		}
		if ry < minY {
			minY = ry
		}
		if ry > maxY {
			maxY = ry
		}
	}

	x0 := maxInt(0, int(math.Floor(minX)))
	x1 := minInt(dst.Width()-1, int(math.Ceil(maxX)))
	y0 := maxInt(0, int(math.Floor(minY)))
	y1 := minInt(dst.Height()-1, int(math.Ceil(maxY)))

	for dy := y0; dy <= y1; dy++ {
		if float64(dy) > footY {
			continue // Clip cleanly at shelf plank top.
		}
		for dx := x0; dx <= x1; dx++ {
			rx := float64(dx) - footX
			ry := float64(dy) - footY
			// Inverse rotate by -angle.
			sx := rx*cosA + ry*sinA
			sy := -rx*sinA + ry*cosA + float64(sh)
			if sx < 0 || sx > float64(sw-1) || sy < 0 || sy > float64(sh-1) {
				continue
			}
			// Bilinear sample from src.
			ix := int(sx)
			iy := int(sy)
			fx := sx - float64(ix)
			fy := sy - float64(iy)
			ix2 := minInt(sw-1, ix+1)
			iy2 := minInt(sh-1, iy+1)
			c00 := float64(src.Img.GrayAt(ix, iy).Y)
			c10 := float64(src.Img.GrayAt(ix2, iy).Y)
			c01 := float64(src.Img.GrayAt(ix, iy2).Y)
			c11 := float64(src.Img.GrayAt(ix2, iy2).Y)
			v := (c00*(1-fx)+c10*fx)*(1-fy) + (c01*(1-fx)+c11*fx)*fy
			dst.SetGray(dx, dy, uint8(roundInt(v)))
		}
	}
}

// drawOneBookshelfPanel draws the 3-shelf bookcase inside the top 68% of ONE calendar template.
func drawOneBookshelfPanel(c *ui.Canvas, fb *ui.FontBook, rect image.Rectangle, books []BookshelfBook, source string, synced bool, seed uint64, contrast string) {
	x0, y0, w, h := rect.Min.X, rect.Min.Y, rect.Dx(), rect.Dy()
	titleFace := mustFace(fb, ui.FontSans, clampInt(w/28, 22, 34))
	statFace := mustFace(fb, ui.FontSans, clampInt(w/40, 16, 23))
	title := BookshelfSourceLabelCN(source)
	c.DrawText(titleFace, title, x0, y0, 0x11, 1)

	if len(books) > 0 {
		right := fmt.Sprintf("共 %d 本书", len(books))
		rw := ui.MeasureString(statFace, right)
		c.DrawText(statFace, right, x0+w-rw, y0+(titleFace.Metrics().Height.Ceil()-statFace.Metrics().Height.Ceil())/2, 0x55, 0)
	}
	curY := y0 + titleFace.Metrics().Height.Ceil() + 14
	DrawOrganicBookshelf(c, fb, image.Rect(x0, curY, x0+w, y0+h), books, 3, seed, contrast, source, synced)
}

// bookshelfPosterRows picks 3..5 shelves that hold the collection at this width, reducing
// the cap to 4 rows on short screens so vertical spine titles remain readable.
func bookshelfPosterRows(bookCount, contentW, screenH int) int {
	if bookCount <= 0 {
		return 3
	}
	maxRows := 5
	if screenH < 1000 {
		maxRows = 4
	}
	postW := clampInt(contentW/80, 8, 13)
	innerW := maxInt(120, contentW-2*postW)
	perRow := maxInt(4, innerW/46)
	needRows := (bookCount + perRow - 1) / perRow
	return clampInt(needRows, 3, maxRows)
}

// renderBookshelfPosterWallpaper renders a full-screen 4-to-5 shelf bookcase lockscreen.
func renderBookshelfPosterWallpaper(fb *ui.FontBook, data WallpaperData, w, h int) *image.Gray {
	pal := wpPaletteFor(data.Config.Contrast)
	c := ui.NewCanvas(w, h, 0xFF)
	pad := roundInt(float64(w) * 0.048)
	cw := w - 2*pad

	// Minimal top header: brand + bookshelf source on left, date on right.
	cy := roundInt(float64(h) * 0.032)
	titleFace := mustFace(fb, ui.FontSans, clampInt(w/30, 24, 34))
	metaFace := mustFace(fb, ui.FontSans, clampInt(w/50, 15, 21))

	hdr := "WEREAD · " + BookshelfSourceLabelCN(data.Config.BookshelfSource)
	c.DrawText(titleFace, hdr, pad, cy, pal.text, 1)

	dateStr := fmt.Sprintf("%s · %s", data.Now.Format("2006.01.02"), weekdayCN[int(data.Now.Weekday())])
	dw := ui.MeasureString(metaFace, dateStr)
	c.DrawText(metaFace, dateStr, w-pad-dw, cy+(titleFace.Metrics().Height.Ceil()-metaFace.Metrics().Height.Ceil())/2, pal.muted, 0)

	shelfTop := cy + titleFace.Metrics().Height.Ceil() + 18
	footH := metaFace.Metrics().Height.Ceil() + roundInt(float64(h)*0.028)
	shelfBot := h - footH - 12

	rows := bookshelfPosterRows(len(data.ShelfBooks), cw, h)
	seed := bookshelfSeed(data)
	DrawOrganicBookshelf(c, fb, image.Rect(pad, shelfTop, pad+cw, shelfBot), data.ShelfBooks, rows, seed, data.Config.Contrast, data.Config.BookshelfSource, data.ShelfSynced)

	// Minimal footer.
	footParts := []string{}
	if len(data.ShelfBooks) > 0 {
		footParts = append(footParts, fmt.Sprintf("收录 %d 本", len(data.ShelfBooks)))
	}
	if data.PeriodStat != nil {
		footParts = append(footParts, ModeLabelCN(data.Config.LockMode)+"阅读 "+FormatDurationShort(data.PeriodStat.TotalReadTime))
	}
	if len(footParts) == 0 {
		footParts = append(footParts, "WEREAD HOME · 微信读书官方 Skill")
	}
	foot := strings.Join(footParts, "  ·  ")
	fw := ui.MeasureString(metaFace, foot)
	c.DrawText(metaFace, foot, (w-fw)/2, shelfBot+14, pal.muted, 0)
	return c.Img
}

func bookshelfSeed(data WallpaperData) uint64 {
	if data.Config.QuoteRefresh == QuoteRefreshRandom {
		return hashU64(fmt.Sprintf("shelf:seq:%d:%s", data.Seq, data.Config.BookshelfSource))
	}
	return hashU64(fmt.Sprintf("shelf:day:%s:%s", data.Now.Format("20060102"), data.Config.BookshelfSource))
}

func orderBooksForShelf(books []BookshelfBook, seed uint64) []BookshelfBook {
	out := append([]BookshelfBook(nil), books...)
	if len(out) <= 4 {
		return out
	}
	// Keep the first few pinned/most-recent books near the top shelves, and apply a deterministic
	// Fisher-Yates shuffle on the rest so every shelf feels naturally mixed.
	keep := minInt(3, len(out)/4)
	state := seed ^ 0x9e3779b97f4a7c15
	nextRand := func() uint64 {
		state ^= state << 13
		state ^= state >> 7
		state ^= state << 17
		return state
	}
	for i := len(out) - 1; i > keep; i-- {
		j := keep + int(nextRand()%uint64(i-keep+1))
		out[i], out[j] = out[j], out[i]
	}
	return out
}

func cleanSpineTitle(s string) string {
	s = strings.TrimSpace(s)
	s = strings.Trim(s, "《》\"'“”")
	for _, sep := range []string{"：", ":", "（", "(", "【", " - ", "——"} {
		if idx := strings.Index(s, sep); idx > 0 {
			prefix := strings.TrimSpace(s[:idx])
			if len([]rune(prefix)) >= 2 {
				s = prefix
			}
		}
	}
	return strings.TrimSpace(s)
}

func isMostlyASCII(s string) bool {
	total, ascii := 0, 0
	for _, r := range s {
		if unicode.IsSpace(r) {
			continue
		}
		total++
		if r < 128 {
			ascii++
		}
	}
	return total > 0 && ascii*10 >= total*7
}

func mapVerticalRune(r rune) rune {
	switch r {
	case '—', '-', '－':
		return '│'
	case '（', '(':
		return '︵'
	case '）', ')':
		return '︶'
	case '《':
		return '︽'
	case '》':
		return '︾'
	}
	return r
}

func hashU64(s string) uint64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(s))
	return h.Sum64()
}
