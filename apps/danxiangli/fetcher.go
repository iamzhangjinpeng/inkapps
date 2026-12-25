package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	xdraw "golang.org/x/image/draw"

	"github.com/iamzhangjinpeng/inkapps/pkg/fsutil"
	"github.com/iamzhangjinpeng/inkapps/pkg/netutil"
	"github.com/iamzhangjinpeng/inkapps/pkg/screensaver"
	"github.com/iamzhangjinpeng/inkapps/pkg/ui"
)

const (
	StyleFullscreen = "fullscreen"
	StyleCard       = "card"
	StyleSquareCard = "square_card"

	owspaceBaseURL = "https://img.owspace.com/Public/uploads/Download/"
	owspaceHost    = "img.owspace.com"
	maxJPEGBytes   = 4 * 1024 * 1024
	minJPEGBytes   = 1024
	maxEdge        = 4096
	maxPixels      = 4 * 1024 * 1024
	httpTimeout    = 20 * time.Second
	daemonTimeout  = 5 * time.Second
	cooldown404    = 2 * time.Hour
)

var (
	beijingLoc          = time.FixedZone("CST", 8*3600)
	reDateJPG           = regexp.MustCompile(`^\d{8}\.jpg$`)
	errNotFound         = errors.New("今日单向历尚未发布 (HTTP 404)")
	errOffline          = errors.New("未连接 Wi-Fi")
	sharedHTTPTransport = netutil.NewSharedTransport()
)

type Config struct {
	Style            string `json:"style"` // fullscreen | card
	Dither           bool   `json:"dither"`
	Cooldown404Date  string `json:"cooldown_404_date,omitempty"`
	Cooldown404Until int64  `json:"cooldown_404_until,omitempty"`
	LastFetchDate    string `json:"last_fetch_date,omitempty"`
	LastFetchStatus  string `json:"last_fetch_status,omitempty"`
}

type DanXiangStore struct {
	mu       sync.Mutex
	dataDir  string
	cacheDir string
	cfg      Config
}

func NewDanXiangStore(dataDir string) *DanXiangStore {
	cacheDir := ""
	if dataDir != "" {
		cacheDir = filepath.Join(dataDir, "cache")
	}
	s := &DanXiangStore{
		dataDir:  dataDir,
		cacheDir: cacheDir,
		cfg: Config{
			Style:  StyleFullscreen,
			Dither: true,
		},
	}
	s.LoadConfig()
	return s
}

func (s *DanXiangStore) configPath() string {
	if s.dataDir == "" {
		return ""
	}
	return filepath.Join(s.dataDir, "config.json")
}

func (s *DanXiangStore) LoadConfig() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.configPath() == "" {
		return
	}
	_ = fsutil.WithLock("danxiangli-config", func() error {
		s.loadConfigLocked()
		return nil
	})
}

func (s *DanXiangStore) loadConfigLocked() {
	p := s.configPath()
	if p == "" {
		return
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return
	}
	// Merge onto current defaults so non-omitempty fields absent in legacy files keep their constructor
	// default (e.g. Dither=true). Zero the omitempty status/cooldown fields first so a value another
	// process cleared is taken from disk (absent => zero) instead of resurrected from stale memory.
	c := s.cfg
	c.Cooldown404Date = ""
	c.Cooldown404Until = 0
	c.LastFetchDate = ""
	c.LastFetchStatus = ""
	if err := json.Unmarshal(b, &c); err != nil {
		return
	}
	if c.Style != StyleCard && c.Style != StyleSquareCard {
		c.Style = StyleFullscreen
	}
	s.cfg = c
}

func (s *DanXiangStore) SaveConfig() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.configPath() == "" {
		return
	}
	_ = fsutil.WithLock("danxiangli-config", func() error {
		s.saveConfigLocked()
		return nil
	})
}

func (s *DanXiangStore) saveConfigLocked() {
	p := s.configPath()
	if p == "" {
		return
	}
	if err := fsutil.AtomicWriteJSON(p, s.cfg, 0644); err != nil {
		fmt.Fprintf(os.Stderr, "danxiangli: save config %s failed: %v\n", p, err)
	}
}

func (s *DanXiangStore) updateConfig(fn func(*Config)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.configPath() == "" {
		fn(&s.cfg)
		return
	}
	_ = fsutil.WithLock("danxiangli-config", func() error {
		s.loadConfigLocked()
		fn(&s.cfg)
		s.saveConfigLocked()
		return nil
	})
}

func (s *DanXiangStore) Style() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.Style
}

func (s *DanXiangStore) Dither() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.Dither
}

func (s *DanXiangStore) LastFetchStatus() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.LastFetchStatus
}

func (s *DanXiangStore) SetStyle(style string) {
	if style != StyleCard && style != StyleSquareCard {
		style = StyleFullscreen
	}
	s.updateConfig(func(c *Config) {
		c.Style = style
	})
}

func (s *DanXiangStore) SetDither(v bool) {
	s.updateConfig(func(c *Config) {
		c.Dither = v
	})
}

func TodayBeijing() time.Time {
	return time.Now().In(beijingLoc)
}

func TodayDateStr() string {
	return TodayBeijing().Format("20060102")
}

func BuildOWSpaceURL(t time.Time) string {
	return fmt.Sprintf("%s%04d/%02d%02d.jpg", owspaceBaseURL, t.Year(), int(t.Month()), t.Day())
}

func (s *DanXiangStore) TodayImagePath() string {
	if s.cacheDir == "" {
		return ""
	}
	return filepath.Join(s.cacheDir, TodayDateStr()+".jpg")
}

func (s *DanXiangStore) is404Cooling(dateStr string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.Cooldown404Date == dateStr && time.Now().Unix() < s.cfg.Cooldown404Until
}

// LatestCachedImage returns the newest valid YYYYMMDD.jpg in cacheDir (and its date string).
func (s *DanXiangStore) LatestCachedImage() (string, string) {
	if s.cacheDir == "" {
		return "", ""
	}
	entries, err := os.ReadDir(s.cacheDir)
	if err != nil {
		return "", ""
	}
	var names []string
	for _, ent := range entries {
		if !ent.IsDir() && reDateJPG.MatchString(ent.Name()) {
			names = append(names, ent.Name())
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(names)))
	for _, name := range names {
		p := filepath.Join(s.cacheDir, name)
		if isValidJPEGFile(p) {
			return p, strings.TrimSuffix(name, ".jpg")
		}
	}
	return "", ""
}

// EnsureToday checks if today's JPEG is already cached; if not, downloads it from OWSPACE
// (unless offline, or in 404 cooldown and force==false). Always returns the best available cached path if any.
func (s *DanXiangStore) EnsureToday(ctx context.Context, force bool, timeout time.Duration) (path string, dateStr string, statusMsg string, err error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if s.cacheDir == "" {
		return "", "", "缓存目录未配置", fmt.Errorf("cache dir not configured")
	}
	if timeout <= 0 {
		timeout = httpTimeout
	}
	s.LoadConfig()
	now := TodayBeijing()
	today := now.Format("20060102")
	todayPath := filepath.Join(s.cacheDir, today+".jpg")

	if !force && isValidJPEGFile(todayPath) {
		return todayPath, today, "今日单向历已缓存", nil
	}

	if !force && s.is404Cooling(today) {
		if fbPath, fbDate := s.LatestCachedImage(); fbPath != "" {
			return fbPath, fbDate, "今日暂未发布（冷却中），沿用旧图", nil
		}
		return "", "", "今日单向历尚未发布（404 冷却中）", errNotFound
	}

	if !screensaver.HasActiveNetwork() {
		if fbPath, fbDate := s.LatestCachedImage(); fbPath != "" {
			return fbPath, fbDate, "当前未连 Wi-Fi，沿用旧图", errOffline
		}
		return "", "", "当前未连 Wi-Fi，请联网后重试", errOffline
	}

	dlErr := s.downloadToday(ctx, now, today, todayPath, timeout)
	if dlErr == nil {
		s.updateConfig(func(c *Config) {
			c.Cooldown404Date = ""
			c.Cooldown404Until = 0
			c.LastFetchDate = today
			c.LastFetchStatus = "今日已更新 (" + today + ")"
		})
		s.cleanupOldImages(today)
		return todayPath, today, "今日单向历下载成功", nil
	}

	var lastStatus string
	s.updateConfig(func(c *Config) {
		if errors.Is(dlErr, errNotFound) {
			c.Cooldown404Date = today
			c.Cooldown404Until = time.Now().Add(cooldown404).Unix()
			c.LastFetchStatus = "今日暂未发布 (404)"
		} else {
			c.LastFetchStatus = "联网更新失败：" + dlErr.Error()
		}
		lastStatus = c.LastFetchStatus
	})

	if fbPath, fbDate := s.LatestCachedImage(); fbPath != "" {
		return fbPath, fbDate, lastStatus + "，已回退旧图", dlErr
	}
	return "", "", lastStatus, dlErr
}

func (s *DanXiangStore) downloadToday(ctx context.Context, now time.Time, dateStr, dstPath string, timeout time.Duration) error {
	if s.cacheDir == "" {
		return fmt.Errorf("cache dir not configured")
	}
	rawURL := BuildOWSpaceURL(now)

	data, err := fetchOWSpaceBytes(ctx, rawURL, timeout)
	if err != nil {
		return err
	}

	if err := validateJPEGBytes(data); err != nil {
		return err
	}

	if err := fsutil.AtomicWriteFile(dstPath, data, 0644); err != nil {
		fmt.Fprintf(os.Stderr, "danxiangli: write image %s failed: %v\n", dstPath, err)
		return err
	}
	return nil
}

func fetchOWSpaceBytes(ctx context.Context, rawURL string, timeout time.Duration) ([]byte, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	parsed, err := url.Parse(rawURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return nil, fmt.Errorf("invalid url")
	}
	if !strings.EqualFold(parsed.Hostname(), owspaceHost) {
		return nil, fmt.Errorf("disallowed host: %s", parsed.Hostname())
	}

	client := &http.Client{
		Transport: sharedHTTPTransport,
		Timeout:   timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 2 {
				return fmt.Errorf("too many redirects")
			}
			if !strings.EqualFold(req.URL.Hostname(), owspaceHost) {
				return fmt.Errorf("blocked redirect to %s", req.URL.Hostname())
			}
			return nil
		},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "inkapps-danxiangli/1.0")

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return nil, errNotFound
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}

	limited := io.LimitReader(resp.Body, maxJPEGBytes+1)
	data, err := io.ReadAll(limited)
	if err != nil {
		return nil, err
	}
	if len(data) > maxJPEGBytes {
		return nil, fmt.Errorf("image exceeds 4 MiB limit")
	}
	return data, nil
}

func validateJPEGBytes(data []byte) error {
	if len(data) < minJPEGBytes {
		return fmt.Errorf("JPEG too small (%d bytes)", len(data))
	}
	if data[0] != 0xFF || data[1] != 0xD8 {
		return fmt.Errorf("invalid JPEG header")
	}
	tailStart := len(data) - 64
	if tailStart < 0 {
		tailStart = 0
	}
	if !bytes.Contains(data[tailStart:], []byte{0xFF, 0xD9}) {
		return fmt.Errorf("invalid JPEG trailer")
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("invalid JPEG config: %w", err)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > maxEdge || cfg.Height > maxEdge || cfg.Width*cfg.Height > maxPixels {
		return fmt.Errorf("JPEG dimensions out of bounds (%dx%d)", cfg.Width, cfg.Height)
	}
	return nil
}

func isValidJPEGFile(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.IsDir() || info.Size() < minJPEGBytes || info.Size() > maxJPEGBytes {
		return false
	}
	var hdr [2]byte
	if _, err := io.ReadFull(f, hdr[:]); err != nil || hdr[0] != 0xFF || hdr[1] != 0xD8 {
		return false
	}
	tailLen := int64(64)
	if info.Size() < tailLen {
		tailLen = info.Size()
	}
	tail := make([]byte, tailLen)
	if _, err := f.Seek(-tailLen, io.SeekEnd); err != nil {
		return false
	}
	if _, err := io.ReadFull(f, tail); err != nil || !bytes.Contains(tail, []byte{0xFF, 0xD9}) {
		return false
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return false
	}
	cfg, _, err := image.DecodeConfig(f)
	if err != nil {
		return false
	}
	return cfg.Width > 0 && cfg.Height > 0 && cfg.Width <= maxEdge && cfg.Height <= maxEdge && cfg.Width*cfg.Height <= maxPixels
}

func (s *DanXiangStore) cleanupOldImages(keepDate string) {
	if s.cacheDir == "" {
		return
	}
	keepName := keepDate + ".jpg"
	entries, err := os.ReadDir(s.cacheDir)
	if err != nil {
		return
	}
	for _, ent := range entries {
		if ent.IsDir() {
			continue
		}
		name := ent.Name()
		if reDateJPG.MatchString(name) && name != keepName {
			_ = os.Remove(filepath.Join(s.cacheDir, name))
		}
	}
	fsutil.CleanupStaleTmpFiles(s.cacheDir, 5*time.Minute)
}

// RenderForDaemon ensures today's calendar image (fast-skipping if offline, short timeout if online)
// and renders it in the configured style (fullscreen or rounded white card).
func (s *DanXiangStore) RenderForDaemon(w, h int) (*image.Gray, error) {
	path, _, _, err := s.EnsureToday(context.Background(), false, daemonTimeout)
	if path == "" {
		if err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("no cached danxiangli image available")
	}
	return s.RenderWallpaperFile(path, w, h)
}

// RenderWallpaperFile decodes path, removes OWSPACE corner crop marks, and renders fullscreen or card layout.
func (s *DanXiangStore) RenderWallpaperFile(path string, w, h int) (*image.Gray, error) {
	src, err := screensaver.DecodeImageFile(path)
	if err != nil {
		return nil, err
	}
	cleaned := toGrayAndCleanCorners(src)
	if st := s.Style(); st == StyleCard || st == StyleSquareCard {
		return renderCardWallpaper(cleaned, w, h, st == StyleCard, s.Dither()), nil
	}
	// Fullscreen uses FitContain on pure white so OWSPACE's 591x868 white-paper page
	// blends seamlessly with side margins without cropping top/bottom text.
	return screensaver.RenderImageToGray(cleaned, w, h, screensaver.FitContain, s.Dither()), nil
}

// toGrayAndCleanCorners converts src to 8-bit grayscale and removes OWSPACE's
// thin corner crop marks (~29px from edges on a 591x868 page), matching danxiangli.koplugin.
func toGrayAndCleanCorners(src image.Image) *image.Gray {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	gray := image.NewGray(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		off := y * gray.Stride
		for x := 0; x < w; x++ {
			r, g, bl, _ := src.At(b.Min.X+x, b.Min.Y+y).RGBA()
			lum := (299*(r>>8) + 587*(g>>8) + 114*(bl>>8) + 500) / 1000
			gray.Pix[off+x] = uint8(lum)
		}
	}

	cornerW := int(math.Round(33.0 * float64(w) / 591.0))
	cornerH := int(math.Round(33.0 * float64(h) / 868.0))
	lineX := int(math.Round(29.0 * float64(w) / 591.0))
	lineY := int(math.Round(29.0 * float64(h) / 868.0))
	bandX := maxInt(1, int(math.Round(3.0*float64(w)/591.0)))
	bandY := maxInt(1, int(math.Round(3.0*float64(h)/868.0)))

	cleanCorner := func(x0, y0, dx, dy int) {
		marks := 0
		for y := 0; y < cornerH; y++ {
			for x := 0; x < cornerW; x++ {
				px := x0 + dx*x
				py := y0 + dy*y
				if px < 0 || px >= w || py < 0 || py >= h {
					continue
				}
				shade := gray.Pix[py*gray.Stride+px]
				if shade < 242 {
					if absInt(x-lineX) > bandX && absInt(y-lineY) > bandY {
						return
					}
					marks++
				}
			}
		}
		minMarks := maxInt(3, minInt(cornerW, cornerH)/2)
		if marks >= minMarks {
			left := x0
			if dx < 0 {
				left = x0 - cornerW + 1
			}
			top := y0
			if dy < 0 {
				top = y0 - cornerH + 1
			}
			for py := top; py < top+cornerH; py++ {
				if py < 0 || py >= h {
					continue
				}
				for px := left; px < left+cornerW; px++ {
					if px < 0 || px >= w {
						continue
					}
					gray.Pix[py*gray.Stride+px] = 0xFF
				}
			}
		}
	}

	cleanCorner(0, 0, 1, 1)
	cleanCorner(w-1, 0, -1, 1)
	cleanCorner(0, h-1, 1, -1)
	cleanCorner(w-1, h-1, -1, -1)
	return gray
}

// renderCardWallpaper places the cleaned calendar inside a centered white card (rounded or sharp)
// on a soft light-gray backdrop (proportional to danxiangli.koplugin's 1072x1448 geometry).
func renderCardWallpaper(cleaned *image.Gray, w, h int, rounded bool, dither bool) *image.Gray {
	sx := func(px int) int { return int(math.Round(float64(px) * float64(w) / 1072.0)) }
	sy := func(px int) int { return int(math.Round(float64(px) * float64(h) / 1448.0)) }

	cardX, cardY := sx(72), sy(128)
	cardRight, cardBottom := sx(1000), sy(1292)
	cardW := cardRight - cardX
	cardH := cardBottom - cardY
	radius := 0
	if rounded {
		radius = maxInt(1, sx(52))
	}

	c := ui.NewCanvas(w, h, 0xEE)
	// Subtle shadow + crisp white card
	c.FillRoundedRect(cardX, cardY+sy(10), cardW, cardH, radius, 0xC8)
	c.StrokeRoundedRect(cardX, cardY, cardW, cardH, radius, 2, 0xA8, 0xFF)

	iw, ih := cleaned.Bounds().Dx(), cleaned.Bounds().Dy()
	innerPad := sx(16)
	availW := maxInt(1, cardW-2*innerPad)
	availH := maxInt(1, cardH-2*innerPad)

	scale := math.Min(float64(availW)/float64(iw), float64(availH)/float64(ih))
	pw := maxInt(1, int(math.Round(float64(iw)*scale)))
	ph := maxInt(1, int(math.Round(float64(ih)*scale)))

	scaled := image.NewGray(image.Rect(0, 0, pw, ph))
	xdraw.BiLinear.Scale(scaled, scaled.Bounds(), cleaned, cleaned.Bounds(), xdraw.Over, nil)

	px := cardX + (cardW-pw)/2
	py := cardY + (cardH-ph)/2

	rx := float64(radius)
	for row := 0; row < ph; row++ {
		dstY := py + row
		edgeDist := math.Min(float64(dstY)+0.5-float64(cardY), float64(cardBottom)-float64(dstY)-0.5)
		inset := 0
		if edgeDist < rx && edgeDist >= 0 {
			arc := 1.0 - edgeDist/rx
			inset = int(math.Round(rx * (1.0 - math.Sqrt(math.Max(0, 1.0-arc*arc)))))
		}
		left := maxInt(px, cardX+inset+2)
		right := minInt(px+pw, cardRight-inset-2)
		if right > left {
			dOff := c.Img.PixOffset(left, dstY)
			sOff := scaled.PixOffset(left-px, row)
			copy(c.Img.Pix[dOff:dOff+(right-left)], scaled.Pix[sOff:sOff+(right-left)])
		}
	}

	if dither {
		screensaver.Dither16(c.Img)
	}
	return c.Img
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
