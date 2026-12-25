package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
)

// FontRole distinguishes editorial serif body text from clean sans UI/date labels.
type FontRole int

const (
	FontSerif FontRole = iota
	FontSans
)

type faceKey struct {
	role FontRole
	size int // pixel height at target DPI (72 dpi => size == pixels)
}

// FontBook manages parsed system TrueType/OpenType fonts and caches sized faces.
type FontBook struct {
	mu        sync.Mutex
	serif     *opentype.Font
	sans      *opentype.Font
	serifPath string
	sansPath  string
	faces     map[faceKey]font.Face
	files     []*os.File
}

// LoadSystemFonts discovers Chinese-capable serif and sans fonts from Kindle built-in
// font directories (or macOS/Linux system directories when previewing on desktop).
func LoadSystemFonts() (*FontBook, error) {
	fb := &FontBook{
		faces: make(map[faceKey]font.Face),
	}

	candidates := collectFontPaths()

	// Optional explicit overrides
	if p := strings.TrimSpace(os.Getenv("INK_SERIF_FONT")); p != "" {
		if f, fh, err := parseCJKFont(p); err == nil {
			fb.serif = f
			fb.serifPath = p
			fb.files = append(fb.files, fh)
		}
	}
	if p := strings.TrimSpace(os.Getenv("INK_SANS_FONT")); p != "" {
		if f, fh, err := parseCJKFont(p); err == nil {
			fb.sans = f
			fb.sansPath = p
			fb.files = append(fb.files, fh)
		}
	}

	// Score candidates for serif (editorial body) and sans (crisp date/footer UI).
	type scored struct {
		path  string
		score int
	}
	var serifCands, sansCands []scored
	for _, p := range candidates {
		base := strings.ToLower(filepath.Base(p))
		sScore := scoreSerif(base)
		nScore := scoreSans(base)
		if sScore > 0 {
			serifCands = append(serifCands, scored{p, sScore})
		}
		if nScore > 0 {
			sansCands = append(sansCands, scored{p, nScore})
		}
	}
	sort.SliceStable(serifCands, func(i, j int) bool { return serifCands[i].score > serifCands[j].score })
	sort.SliceStable(sansCands, func(i, j int) bool { return sansCands[i].score > sansCands[j].score })

	failed := map[string]bool{}
	loadCached := func(path string) (*opentype.Font, error) {
		if fb.serif != nil && fb.serifPath == path {
			return fb.serif, nil
		}
		if fb.sans != nil && fb.sansPath == path {
			return fb.sans, nil
		}
		if failed[path] {
			return nil, fmt.Errorf("cached failure")
		}
		f, fh, err := parseCJKFont(path)
		if err != nil {
			failed[path] = true
			return nil, err
		}
		fb.files = append(fb.files, fh)
		return f, nil
	}

	if fb.serif == nil {
		for _, c := range serifCands {
			if f, err := loadCached(c.path); err == nil {
				fb.serif = f
				fb.serifPath = c.path
				break
			}
		}
	}
	if fb.sans == nil {
		for _, c := range sansCands {
			if f, err := loadCached(c.path); err == nil {
				fb.sans = f
				fb.sansPath = c.path
				break
			}
		}
	}

	// Fallback: scan all candidates for any CJK-capable font.
	if fb.serif == nil || fb.sans == nil {
		for _, p := range candidates {
			f, err := loadCached(p)
			if err != nil {
				continue
			}
			if fb.serif == nil {
				fb.serif = f
				fb.serifPath = p
			}
			if fb.sans == nil {
				fb.sans = f
				fb.sansPath = p
			}
			if fb.serif != nil && fb.sans != nil {
				break
			}
		}
	}

	if fb.serif == nil && fb.sans == nil {
		return nil, fmt.Errorf("no Chinese-capable TrueType/OpenType font found on system")
	}
	if fb.serif == nil {
		fb.serif = fb.sans
		fb.serifPath = fb.sansPath
	}
	if fb.sans == nil {
		fb.sans = fb.serif
		fb.sansPath = fb.serifPath
	}
	return fb, nil
}

func (fb *FontBook) SerifPath() string { return fb.serifPath }
func (fb *FontBook) SansPath() string  { return fb.sansPath }

// Face returns a cached font.Face sized in pixels (72 DPI so Size == px).
func (fb *FontBook) Face(role FontRole, sizePx int) (font.Face, error) {
	if sizePx < 8 {
		sizePx = 8
	}
	fb.mu.Lock()
	defer fb.mu.Unlock()
	if fb.faces == nil {
		return nil, fmt.Errorf("font book is closed")
	}
	key := faceKey{role: role, size: sizePx}
	if f, ok := fb.faces[key]; ok {
		return f, nil
	}
	otf := fb.serif
	if role == FontSans {
		otf = fb.sans
	}
	face, err := opentype.NewFace(otf, &opentype.FaceOptions{
		Size:    float64(sizePx),
		DPI:     72,
		Hinting: font.HintingFull,
	})
	if err != nil {
		return nil, err
	}
	fb.faces[key] = face
	return face, nil
}

func (fb *FontBook) Close() {
	fb.mu.Lock()
	defer fb.mu.Unlock()
	for _, f := range fb.faces {
		_ = f.Close()
	}
	fb.faces = nil
	for _, fh := range fb.files {
		_ = fh.Close()
	}
	fb.files = nil
}

func collectFontPaths() []string {
	dirs := []string{
		"/mnt/us/fonts",
		"/usr/java/lib/fonts",
		"/usr/share/fonts",
		"/System/Library/Fonts/Supplemental",
		"/System/Library/Fonts",
		"/Library/Fonts",
	}
	var out []string
	seen := map[string]bool{}
	for _, dir := range dirs {
		_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			ext := strings.ToLower(filepath.Ext(p))
			if ext != ".ttf" && ext != ".otf" && ext != ".ttc" {
				return nil
			}
			if !seen[p] {
				seen[p] = true
				out = append(out, p)
			}
			return nil
		})
	}
	return out
}

func scoreSerif(base string) int {
	switch {
	case strings.Contains(base, "lxgw") || strings.Contains(base, "wenkai"):
		return 100
	case strings.Contains(base, "notoserifcjk") || strings.Contains(base, "sourcehanserif"):
		return 95
	case strings.Contains(base, "songti") || strings.Contains(base, "stsong") || strings.Contains(base, "msung"):
		return 90
	case strings.Contains(base, "song") || strings.Contains(base, "ming") || strings.Contains(base, "serif"):
		return 75
	case strings.Contains(base, "kaiti") || strings.Contains(base, "kai"):
		return 70
	default:
		return 0
	}
}

func scoreSans(base string) int {
	switch {
	case strings.Contains(base, "stheiti") && strings.Contains(base, "medium"):
		return 95
	case strings.Contains(base, "notosanscjk") || strings.Contains(base, "sourcehansans"):
		return 92
	case strings.Contains(base, "pingfang"):
		return 90
	case strings.Contains(base, "hiragino") && strings.Contains(base, "gb"):
		return 88
	case strings.Contains(base, "stheiti") || strings.Contains(base, "heiti") || strings.Contains(base, "mhei"):
		return 85
	case strings.Contains(base, "droidsansfallback") || strings.Contains(base, "code2000"):
		return 65
	case strings.Contains(base, "sans"):
		return 50
	default:
		return 0
	}
}

// parseCJKFont streams the font via ParseReaderAt instead of os.ReadFile so the
// 10-25 MB font file stays in evictable Linux page cache instead of Go heap RAM.
func parseCJKFont(path string) (*opentype.Font, *os.File, error) {
	fh, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	ext := strings.ToLower(filepath.Ext(path))
	if ext == ".ttc" {
		col, err := opentype.ParseCollectionReaderAt(fh)
		if err != nil {
			_ = fh.Close()
			return nil, nil, err
		}
		for i := 0; i < col.NumFonts(); i++ {
			f, err := col.Font(i)
			if err == nil && hasCJKGlyphs(f) {
				return f, fh, nil
			}
		}
		_ = fh.Close()
		return nil, nil, fmt.Errorf("ttc %s has no CJK font", path)
	}
	f, err := opentype.ParseReaderAt(fh)
	if err != nil {
		_ = fh.Close()
		return nil, nil, err
	}
	if !hasCJKGlyphs(f) {
		_ = fh.Close()
		return nil, nil, fmt.Errorf("font %s lacks CJK glyphs", path)
	}
	return f, fh, nil
}

func hasCJKGlyphs(f *opentype.Font) bool {
	var buf sfnt.Buffer
	for _, r := range []rune{'答', '案', '之', '书', 'A'} {
		idx, err := f.GlyphIndex(&buf, r)
		if err != nil || idx == 0 {
			return false
		}
	}
	return true
}
