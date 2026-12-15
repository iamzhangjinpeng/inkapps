package main

import (
	"github.com/iamzhangjinpeng/inkapps/pkg/ui"
)

// Pure-Go ISO/IEC 18004 QR Code encoder (Byte mode, single-block V1-M / V2-M / V3-M / V4-L, up to 78 bytes).
// Zero external dependencies, tailored for rendering crisp local Wi-Fi URLs on e-ink displays.

type qrSpec struct {
	version   int
	size      int
	ecLevel   int // 0=M, 1=L (ISO 18004 format indicator bits)
	dataBytes int
	ecBytes   int
	alignPos  int // 0 for V1, else single center coordinate (18, 22, 26)
}

var qrSpecs = []qrSpec{
	{version: 1, size: 21, ecLevel: 0, dataBytes: 16, ecBytes: 10, alignPos: 0},  // V1-M: up to 14 bytes
	{version: 2, size: 25, ecLevel: 0, dataBytes: 28, ecBytes: 16, alignPos: 18}, // V2-M: up to 26 bytes
	{version: 3, size: 29, ecLevel: 0, dataBytes: 44, ecBytes: 26, alignPos: 22}, // V3-M: up to 42 bytes
	{version: 4, size: 33, ecLevel: 1, dataBytes: 80, ecBytes: 20, alignPos: 26}, // V4-L: up to 78 bytes
}

type qrMatrix struct {
	size int
	mod  []bool // true = black
}

func (q *qrMatrix) at(x, y int) bool {
	return q.mod[y*q.size+x]
}

// encodeQR encodes text (<= 78 UTF-8 bytes) into a standard QR matrix.
func encodeQR(text string) *qrMatrix {
	payload := []byte(text)
	var spec qrSpec
	found := false
	for _, s := range qrSpecs {
		if len(payload) <= s.dataBytes-2 {
			spec = s
			found = true
			break
		}
	}
	if !found {
		return nil
	}

	// 1. Build data bit stream: 0100 (Byte mode) + 8-bit length + bytes + terminator + pad bytes
	bits := make([]uint8, 0, spec.dataBytes*8)
	appendBits := func(val, n int) {
		for i := n - 1; i >= 0; i-- {
			bits = append(bits, uint8((val>>uint(i))&1))
		}
	}
	appendBits(0x4, 4)
	appendBits(len(payload), 8)
	for _, b := range payload {
		appendBits(int(b), 8)
	}
	maxBits := spec.dataBytes * 8
	for i := 0; i < 4 && len(bits) < maxBits; i++ {
		bits = append(bits, 0)
	}
	for len(bits)%8 != 0 {
		bits = append(bits, 0)
	}
	data := make([]byte, 0, spec.dataBytes)
	for i := 0; i < len(bits); i += 8 {
		var b byte
		for k := 0; k < 8; k++ {
			b = (b << 1) | bits[i+k]
		}
		data = append(data, b)
	}
	padBytes := [2]byte{0xEC, 0x11}
	for i := 0; len(data) < spec.dataBytes; i++ {
		data = append(data, padBytes[i%2])
	}

	// 2. Append Reed-Solomon ECC bytes over GF(256) (poly 0x11D)
	ecc := rsRemainder(data, spec.ecBytes)
	codewords := append(data, ecc...)

	// 3. Place function patterns (finders, timing, alignment, dark module)
	n := spec.size
	funcMask := make([]bool, n*n)
	base := make([]bool, n*n)
	setFunc := func(x, y int, black bool) {
		if x >= 0 && x < n && y >= 0 && y < n {
			funcMask[y*n+x] = true
			base[y*n+x] = black
		}
	}

	drawFinder := func(ox, oy int) {
		for dy := -1; dy <= 7; dy++ {
			for dx := -1; dx <= 7; dx++ {
				x, y := ox+dx, oy+dy
				if x < 0 || x >= n || y < 0 || y >= n {
					continue
				}
				black := false
				if dx >= 0 && dx <= 6 && dy >= 0 && dy <= 6 {
					if dx == 0 || dx == 6 || dy == 0 || dy == 6 || (dx >= 2 && dx <= 4 && dy >= 2 && dy <= 4) {
						black = true
					}
				}
				setFunc(x, y, black)
			}
		}
	}
	drawFinder(0, 0)
	drawFinder(n-7, 0)
	drawFinder(0, n-7)

	// Timing patterns
	for i := 8; i < n-8; i++ {
		setFunc(i, 6, i%2 == 0)
		setFunc(6, i, i%2 == 0)
	}

	// Alignment pattern (Versions 2-4 have a single alignment pattern at (alignPos, alignPos))
	if spec.alignPos > 0 {
		cx, cy := spec.alignPos, spec.alignPos
		for dy := -2; dy <= 2; dy++ {
			for dx := -2; dx <= 2; dx++ {
				black := dx == -2 || dx == 2 || dy == -2 || dy == 2 || (dx == 0 && dy == 0)
				setFunc(cx+dx, cy+dy, black)
			}
		}
	}

	// Reserve format info areas & set dark module
	for i := 0; i <= 8; i++ {
		if i != 6 {
			setFunc(8, i, false)
			setFunc(i, 8, false)
		}
	}
	for i := n - 8; i < n; i++ {
		setFunc(8, i, false)
		setFunc(i, 8, false)
	}
	setFunc(8, 4*spec.version+9, true)

	// 4. Place data + ECC bits in standard upward/downward zigzag
	bitIdx := 0
	totalBits := len(codewords) * 8
	up := true
	for right := n - 1; right >= 1; right -= 2 {
		if right == 6 {
			right = 5
		}
		for step := 0; step < n; step++ {
			y := step
			if up {
				y = n - 1 - step
			}
			for colOff := 0; colOff < 2; colOff++ {
				x := right - colOff
				if funcMask[y*n+x] {
					continue
				}
				var bit bool
				if bitIdx < totalBits {
					bit = ((codewords[bitIdx/8] >> uint(7-(bitIdx%8))) & 1) == 1
					bitIdx++
				}
				base[y*n+x] = bit
			}
		}
		up = !up
	}

	// 5. Evaluate all 8 standard masks and pick the lowest-penalty one
	bestPenalty := 1 << 30
	var bestMod []bool
	for mask := 0; mask < 8; mask++ {
		cand := make([]bool, n*n)
		copy(cand, base)
		for y := 0; y < n; y++ {
			for x := 0; x < n; x++ {
				if funcMask[y*n+x] {
					continue
				}
				if qrMaskBit(mask, x, y) {
					cand[y*n+x] = !cand[y*n+x]
				}
			}
		}
		writeFormatBits(cand, n, spec.ecLevel, mask)
		pen := qrPenalty(cand, n)
		if pen < bestPenalty {
			bestPenalty = pen
			bestMod = cand
		}
	}

	return &qrMatrix{size: n, mod: bestMod}
}

func qrMaskBit(mask, x, y int) bool {
	switch mask {
	case 0:
		return (x+y)%2 == 0
	case 1:
		return y%2 == 0
	case 2:
		return x%3 == 0
	case 3:
		return (x+y)%3 == 0
	case 4:
		return (y/2+x/3)%2 == 0
	case 5:
		return (x*y)%2+(x*y)%3 == 0
	case 6:
		return ((x*y)%2+(x*y)%3)%2 == 0
	case 7:
		return ((x+y)%2+(x*y)%3)%2 == 0
	}
	return false
}

func writeFormatBits(mod []bool, n, ecLevel, mask int) {
	data := (ecLevel << 3) | mask
	rem := data
	for i := 0; i < 10; i++ {
		rem = (rem << 1) ^ ((rem >> 9) * 0x537)
	}
	bits := ((data << 10) | rem) ^ 0x5412

	// Copy 1: around top-left finder
	for i := 0; i <= 5; i++ {
		mod[i*n+8] = ((bits >> uint(i)) & 1) == 1
	}
	mod[7*n+8] = ((bits >> 6) & 1) == 1
	mod[8*n+8] = ((bits >> 7) & 1) == 1
	mod[8*n+7] = ((bits >> 8) & 1) == 1
	for i := 9; i < 15; i++ {
		mod[8*n+(14-i)] = ((bits >> uint(i)) & 1) == 1
	}

	// Copy 2: top-right & bottom-left
	for i := 0; i < 8; i++ {
		mod[8*n+(n-1-i)] = ((bits >> uint(i)) & 1) == 1
	}
	for i := 8; i < 15; i++ {
		mod[(n-15+i)*n+8] = ((bits >> uint(i)) & 1) == 1
	}
}

func qrPenalty(mod []bool, n int) int {
	pen := 0
	// Rule 1: runs of 5+ same-color modules in rows & columns
	for y := 0; y < n; y++ {
		run := 1
		for x := 1; x < n; x++ {
			if mod[y*n+x] == mod[y*n+x-1] {
				run++
				if run == 5 {
					pen += 3
				} else if run > 5 {
					pen++
				}
			} else {
				run = 1
			}
		}
	}
	for x := 0; x < n; x++ {
		run := 1
		for y := 1; y < n; y++ {
			if mod[y*n+x] == mod[(y-1)*n+x] {
				run++
				if run == 5 {
					pen += 3
				} else if run > 5 {
					pen++
				}
			} else {
				run = 1
			}
		}
	}
	// Rule 2: 2x2 blocks of same color
	for y := 0; y < n-1; y++ {
		for x := 0; x < n-1; x++ {
			c := mod[y*n+x]
			if c == mod[y*n+x+1] && c == mod[(y+1)*n+x] && c == mod[(y+1)*n+x+1] {
				pen += 3
			}
		}
	}
	// Rule 4: dark/light balance
	dark := 0
	for _, b := range mod {
		if b {
			dark++
		}
	}
	k := (dark*20 - n*n*10) / (n * n)
	if k < 0 {
		k = -k
	}
	pen += k * 10
	return pen
}

func gfMul(a, b byte) byte {
	var res byte
	for i := 0; i < 8; i++ {
		if (b & 1) != 0 {
			res ^= a
		}
		hi := (a & 0x80) != 0
		a <<= 1
		if hi {
			a ^= 0x1D
		}
		b >>= 1
	}
	return res
}

func rsRemainder(data []byte, ecLen int) []byte {
	// Build generator polynomial (x - alpha^0)(x - alpha^1)...(x - alpha^(ecLen-1))
	gen := make([]byte, ecLen)
	gen[ecLen-1] = 1
	root := byte(1)
	for i := 0; i < ecLen; i++ {
		for j := 0; j < ecLen; j++ {
			gen[j] = gfMul(gen[j], root)
			if j+1 < ecLen {
				gen[j] ^= gen[j+1]
			}
		}
		root = gfMul(root, 2)
	}

	rem := make([]byte, ecLen)
	for _, b := range data {
		factor := b ^ rem[0]
		copy(rem, rem[1:])
		rem[ecLen-1] = 0
		for j := 0; j < ecLen; j++ {
			rem[j] ^= gfMul(gen[j], factor)
		}
	}
	return rem
}

// drawQRCode renders a crisp black-on-white QR code centered inside (x, y, boxSz, boxSz)
// with a standard 4-module quiet zone for reliable phone camera / WeChat scanning.
func drawQRCode(c *ui.Canvas, text string, x, y, boxSz int) bool {
	qr := encodeQR(text)
	if qr == nil || boxSz < 64 {
		return false
	}
	const quiet = 4
	totalMods := qr.size + 2*quiet
	cell := boxSz / totalMods
	if cell < 2 {
		return false
	}
	drawSz := totalMods * cell
	ox := x + (boxSz-drawSz)/2
	oy := y + (boxSz-drawSz)/2

	c.FillRect(ox, oy, drawSz, drawSz, grayWhite)
	for my := 0; my < qr.size; my++ {
		for mx := 0; mx < qr.size; mx++ {
			if qr.at(mx, my) {
				c.FillRect(ox+(mx+quiet)*cell, oy+(my+quiet)*cell, cell, cell, grayBlack)
			}
		}
	}
	return true
}
