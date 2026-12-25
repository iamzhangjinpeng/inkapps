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
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/iamzhangjinpeng/inkapps/pkg/fsutil"
	"github.com/iamzhangjinpeng/inkapps/pkg/netutil"
	"github.com/iamzhangjinpeng/inkapps/pkg/screensaver"
)

const (
	StyleFullscreen = "fullscreen"
	StyleCard       = "card"
	StylePoster     = "poster"

	ContrastHigh    = "high"
	ContrastClassic = "classic"

	CornerRound  = "round"
	CornerSquare = "square"

	oneV3Base      = "http://v3.wufazhuce.com:8000"
	oneV3Host      = "v3.wufazhuce.com"
	oneV3QS        = "?version=3.5.0&platform=android"
	oneImageHost   = "image.wufazhuce.com"
	maxJSONBytes   = 512 * 1024
	maxImageBytes  = 4 * 1024 * 1024
	minImageBytes  = 1024
	maxImageEdge   = 4096
	maxImagePixels = 8 * 1024 * 1024
	maxIDProbes    = 10
	httpTimeout    = 20 * time.Second
	daemonTimeout  = 6 * time.Second
	cooldown404    = 2 * time.Hour
)

var (
	beijingLoc          = time.FixedZone("CST", 8*3600)
	reDateJPG           = regexp.MustCompile(`^\d{8}\.jpg$`)
	reVolNum            = regexp.MustCompile(`VOL\.(\d+)`)
	reISODate           = regexp.MustCompile(`^(\d{4})-(\d{2})-(\d{2})`)
	reByline            = regexp.MustCompile(`(?s)^(.*)\s+by\s+(.+)$`)
	errNotFound         = errors.New("今日 ONE 图文尚未发布")
	errOffline          = errors.New("未连接 Wi-Fi")
	sharedHTTPTransport = netutil.NewSharedTransport()
)

type OneMeta struct {
	Date        string `json:"date"`
	Vol         string `json:"vol"`
	Quote       string `json:"quote"`
	Author      string `json:"author,omitempty"`
	Category    string `json:"category"`
	ImageAuthor string `json:"image_author,omitempty"`
	ImageURL    string `json:"image_url"`
	HPID        string `json:"hp_id,omitempty"`
	MakeTime    string `json:"makettime,omitempty"`
}

type Config struct {
	Style            string `json:"style"`    // fullscreen | card | poster
	Contrast         string `json:"contrast"` // high | classic
	Corner           string `json:"corner"`   // round | square
	Cooldown404Date  string `json:"cooldown_404_date,omitempty"`
	Cooldown404Until int64  `json:"cooldown_404_until,omitempty"`
	LastFetchDate    string `json:"last_fetch_date,omitempty"`
	LastFetchStatus  string `json:"last_fetch_status,omitempty"`
}

type OneStore struct {
	mu       sync.Mutex
	dataDir  string
	cacheDir string
	cfg      Config
}

func NewOneStore(dataDir string) *OneStore {
	cacheDir := ""
	if dataDir != "" {
		cacheDir = filepath.Join(dataDir, "cache")
	}
	s := &OneStore{
		dataDir:  dataDir,
		cacheDir: cacheDir,
		cfg: Config{
			Style:    StylePoster,
			Contrast: ContrastHigh,
			Corner:   CornerRound,
		},
	}
	s.LoadConfig()
	return s
}

func (s *OneStore) configPath() string {
	if s.dataDir == "" {
		return ""
	}
	return filepath.Join(s.dataDir, "config.json")
}

func (s *OneStore) LoadConfig() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.configPath() == "" {
		return
	}
	_ = fsutil.WithLock("onepage-config", func() error {
		s.loadConfigLocked()
		return nil
	})
}

func (s *OneStore) loadConfigLocked() {
	p := s.configPath()
	if p == "" {
		return
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return
	}
	// Merge onto current defaults so non-omitempty fields absent in legacy files keep their constructor
	// default. Zero the omitempty status/cooldown fields first so a value another process cleared is
	// taken from disk (absent => zero) instead of resurrected from stale memory.
	c := s.cfg
	c.Cooldown404Date = ""
	c.Cooldown404Until = 0
	c.LastFetchDate = ""
	c.LastFetchStatus = ""
	if err := json.Unmarshal(b, &c); err != nil {
		return
	}
	if c.Style != StyleFullscreen && c.Style != StyleCard && c.Style != StylePoster {
		c.Style = StylePoster
	}
	if c.Contrast != ContrastClassic {
		c.Contrast = ContrastHigh
	}
	if c.Corner != CornerSquare {
		c.Corner = CornerRound
	}
	s.cfg = c
}

func (s *OneStore) saveConfigLocked() {
	p := s.configPath()
	if p == "" {
		return
	}
	if err := fsutil.AtomicWriteJSON(p, s.cfg, 0644); err != nil {
		fmt.Fprintf(os.Stderr, "onepage: save config %s failed: %v\n", p, err)
	}
}

func (s *OneStore) updateConfig(fn func(*Config)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.configPath() == "" {
		fn(&s.cfg)
		return
	}
	_ = fsutil.WithLock("onepage-config", func() error {
		s.loadConfigLocked()
		fn(&s.cfg)
		s.saveConfigLocked()
		return nil
	})
}

func (s *OneStore) Style() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.Style
}

func (s *OneStore) Contrast() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.Contrast
}

func (s *OneStore) Corner() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cfg.Corner == CornerSquare {
		return CornerSquare
	}
	return CornerRound
}

func (s *OneStore) SetCorner(v string) {
	if v != CornerSquare {
		v = CornerRound
	}
	s.updateConfig(func(c *Config) {
		c.Corner = v
	})
}

func (s *OneStore) SetStyle(v string) {
	if v != StyleFullscreen && v != StyleCard && v != StylePoster {
		v = StylePoster
	}
	s.updateConfig(func(c *Config) {
		c.Style = v
	})
}

func (s *OneStore) SetContrast(v string) {
	if v != ContrastClassic {
		v = ContrastHigh
	}
	s.updateConfig(func(c *Config) {
		c.Contrast = v
	})
}

func TodayDateStr() string {
	return time.Now().In(beijingLoc).Format("20060102")
}

func (s *OneStore) is404Cooling(dateStr string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.Cooldown404Date == dateStr && time.Now().Unix() < s.cfg.Cooldown404Until
}

// LatestCached returns the newest valid cached image path and its parsed metadata (if present).
func (s *OneStore) LatestCached() (imgPath string, meta *OneMeta) {
	if s.cacheDir == "" {
		return "", nil
	}
	entries, err := os.ReadDir(s.cacheDir)
	if err != nil {
		return "", nil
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
		if !isValidJPEGFile(p) {
			continue
		}
		dateStr := strings.TrimSuffix(name, ".jpg")
		m := loadMetaFile(filepath.Join(s.cacheDir, dateStr+".json"), dateStr)
		return p, m
	}
	return "", nil
}

func loadMetaFile(path, fallbackDate string) *OneMeta {
	b, err := os.ReadFile(path)
	if err == nil {
		var m OneMeta
		if json.Unmarshal(b, &m) == nil && m.Date != "" {
			return &m
		}
	}
	return &OneMeta{Date: fallbackDate, Category: "摄影"}
}

func hasValidMetaFile(path string) bool {
	b, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	var m OneMeta
	return json.Unmarshal(b, &m) == nil && m.Date != "" && strings.TrimSpace(m.Quote) != ""
}

// EnsureToday ensures today's ONE photo + metadata are cached, falling back to latest cache when offline.
func (s *OneStore) EnsureToday(ctx context.Context, force bool, timeout time.Duration) (imgPath string, meta *OneMeta, statusMsg string, err error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if s.cacheDir == "" {
		return "", nil, "缓存目录未配置", fmt.Errorf("cache dir not configured")
	}
	if timeout <= 0 {
		timeout = httpTimeout
	}
	s.LoadConfig()
	today := TodayDateStr()
	todayImg := filepath.Join(s.cacheDir, today+".jpg")
	todayMeta := filepath.Join(s.cacheDir, today+".json")

	if !force && isValidJPEGFile(todayImg) && hasValidMetaFile(todayMeta) {
		return todayImg, loadMetaFile(todayMeta, today), "今日 ONE壁纸已缓存", nil
	}

	if !force && s.is404Cooling(today) {
		if p, m := s.LatestCached(); p != "" {
			return p, m, "今日暂未发布（冷却中），沿用旧图", nil
		}
		return "", nil, "今日 ONE 图文尚未发布（冷却中）", errNotFound
	}

	if !screensaver.HasActiveNetwork() {
		if p, m := s.LatestCached(); p != "" {
			return p, m, "当前未连 Wi-Fi，沿用旧图", errOffline
		}
		return "", nil, "当前未连 Wi-Fi，请联网后重试", errOffline
	}

	fetchedMeta, imgBytes, dlErr := fetchOneForDate(ctx, today, timeout)
	if dlErr == nil {
		// Write metadata before image so concurrent daemon draws never pair a new photo with stale text.
		if mErr := fsutil.AtomicWriteJSON(todayMeta, fetchedMeta, 0644); mErr != nil {
			fmt.Fprintf(os.Stderr, "onepage: write metadata %s failed: %v\n", todayMeta, mErr)
			return "", nil, "写入元数据失败", mErr
		}
		if wErr := fsutil.AtomicWriteFile(todayImg, imgBytes, 0644); wErr != nil {
			fmt.Fprintf(os.Stderr, "onepage: write image %s failed: %v\n", todayImg, wErr)
			return "", nil, "写入图片失败", wErr
		}

		s.updateConfig(func(c *Config) {
			c.Cooldown404Date = ""
			c.Cooldown404Until = 0
			c.LastFetchDate = today
			c.LastFetchStatus = "今日已更新 (" + today + ")"
		})

		s.cleanupOldCache(today)
		return todayImg, fetchedMeta, "今日 ONE壁纸更新成功", nil
	}

	var lastStatus string
	s.updateConfig(func(c *Config) {
		if errors.Is(dlErr, errNotFound) {
			c.Cooldown404Date = today
			c.Cooldown404Until = time.Now().Add(cooldown404).Unix()
			c.LastFetchStatus = "今日 ONE 图文暂未发布"
		} else {
			c.LastFetchStatus = "联网更新失败：" + dlErr.Error()
		}
		lastStatus = c.LastFetchStatus
	})

	if p, m := s.LatestCached(); p != "" {
		return p, m, lastStatus + "，已回退旧图", dlErr
	}
	return "", nil, lastStatus, dlErr
}

func (s *OneStore) cleanupOldCache(keepDate string) {
	if s.cacheDir == "" {
		return
	}
	entries, err := os.ReadDir(s.cacheDir)
	if err != nil {
		return
	}
	keepJPG := keepDate + ".jpg"
	keepJSON := keepDate + ".json"
	for _, ent := range entries {
		if ent.IsDir() {
			continue
		}
		name := ent.Name()
		if name == keepJPG || name == keepJSON {
			continue
		}
		if reDateJPG.MatchString(name) || strings.HasSuffix(name, ".json") {
			_ = os.Remove(filepath.Join(s.cacheDir, name))
		}
	}
	fsutil.CleanupStaleTmpFiles(s.cacheDir, 5*time.Minute)
}

func fetchOneForDate(ctx context.Context, dateStr string, timeout time.Duration) (*OneMeta, []byte, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	deadline := time.Now().Add(timeout)

	// 1. Fetch idlist (pinned to v3.wufazhuce.com to block captive-portal redirects)
	idListBytes, err := httpGetLimited(ctx, oneV3Base+"/api/hp/idlist/0"+oneV3QS, oneV3Host, maxJSONBytes, time.Until(deadline))
	if err != nil {
		return nil, nil, err
	}
	var idResp struct {
		Res  int      `json:"res"`
		Data []string `json:"data"`
	}
	if err := json.Unmarshal(idListBytes, &idResp); err != nil || idResp.Res != 0 || len(idResp.Data) == 0 {
		return nil, nil, fmt.Errorf("idlist 解析失败")
	}

	// 2. Probe details until today's date matches (idlist is date-descending, so stop early if date < today)
	limit := len(idResp.Data)
	if limit > maxIDProbes {
		limit = maxIDProbes
	}
	var matched *OneMeta
	notPublished := false
	var lastErr error
	for i := 0; i < limit; i++ {
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		rem := time.Until(deadline)
		if rem <= 500*time.Millisecond {
			return nil, nil, fmt.Errorf("请求超时")
		}
		detailURL := fmt.Sprintf("%s/api/hp/detail/%s%s", oneV3Base, url.PathEscape(idResp.Data[i]), oneV3QS)
		b, err := httpGetLimited(ctx, detailURL, oneV3Host, maxJSONBytes, rem)
		if err != nil {
			lastErr = err
			continue
		}
		var dResp struct {
			Res  int            `json:"res"`
			Data map[string]any `json:"data"`
		}
		if err := json.Unmarshal(b, &dResp); err != nil || dResp.Res != 0 || dResp.Data == nil {
			lastErr = fmt.Errorf("detail 解析失败")
			continue
		}
		meta, err := parseOneDetail(dResp.Data)
		if err != nil {
			lastErr = err
			continue
		}
		if meta.Date == dateStr {
			matched = meta
			break
		}
		if meta.Date < dateStr {
			notPublished = true
			break
		}
	}
	if matched == nil {
		if notPublished {
			return nil, nil, errNotFound
		}
		if lastErr != nil {
			return nil, nil, lastErr
		}
		return nil, nil, fmt.Errorf("网络请求失败")
	}

	// 3. Download thumbnail image strictly from image.wufazhuce.com
	if ctx.Err() != nil {
		return nil, nil, ctx.Err()
	}
	rem := time.Until(deadline)
	if rem <= 200*time.Millisecond {
		return nil, nil, fmt.Errorf("请求超时")
	}
	imgBytes, err := httpGetLimited(ctx, matched.ImageURL, oneImageHost, maxImageBytes, rem)
	if err != nil {
		return nil, nil, err
	}
	if err := validateJPEGBytes(imgBytes); err != nil {
		return nil, nil, err
	}
	return matched, imgBytes, nil
}

func parseOneDetail(data map[string]any) (*OneMeta, error) {
	getStr := func(key string) string {
		if v, ok := data[key]; ok && v != nil {
			return cleanString(fmt.Sprint(v))
		}
		return ""
	}

	makeTime := getStr("hp_makettime")
	m := reISODate.FindStringSubmatch(makeTime)
	if len(m) != 4 {
		return nil, fmt.Errorf("bad date")
	}
	dateStr := m[1] + m[2] + m[3]

	rawURL := getStr("hp_img_url")
	if rawURL == "" {
		rawURL = getStr("hp_img_original_url")
	}
	imgURL, err := normalizeImageURL(rawURL, 1080)
	if err != nil {
		return nil, err
	}

	content := getStr("hp_content")
	author := getStr("text_author_name")
	quote := content
	byline := ""
	if bm := reByline.FindStringSubmatch(content); len(bm) == 3 {
		qPart := cleanString(bm[1])
		bPart := cleanString(bm[2])
		if qPart != "" && bPart != "" && ((author != "" && strings.EqualFold(bPart, author)) || looksLikeByline(qPart, bPart)) {
			quote = qPart
			byline = bPart
		}
	}
	if quote == "" {
		return nil, fmt.Errorf("empty quote")
	}

	if author == "" {
		author = byline
	}

	credit := getStr("hp_author")
	category := ""
	imgAuthor := ""
	if idx := strings.Index(credit, "＆"); idx >= 0 {
		category = cleanString(credit[:idx])
		imgAuthor = cleanString(strings.TrimSuffix(credit[idx+len("＆"):], "作品"))
	} else if idx := strings.Index(credit, "&"); idx >= 0 {
		category = cleanString(credit[:idx])
		imgAuthor = cleanString(strings.TrimSuffix(credit[idx+1:], "作品"))
	}
	if category == "" {
		category = "摄影"
	}
	if imgAuthor == "" {
		imgAuthor = getStr("image_authors")
	}

	vol := ""
	if vm := reVolNum.FindStringSubmatch(getStr("hp_title")); len(vm) == 2 {
		vol = vm[1]
	}

	return &OneMeta{
		Date:        dateStr,
		Vol:         vol,
		Quote:       quote,
		Author:      author,
		Category:    category,
		ImageAuthor: imgAuthor,
		ImageURL:    imgURL,
		HPID:        getStr("hpcontent_id"),
		MakeTime:    makeTime,
	}, nil
}

func looksLikeByline(quotePart, byline string) bool {
	if quotePart == "" || byline == "" {
		return false
	}
	if utf8.RuneCountInString(byline) > 24 {
		return false
	}
	if strings.ContainsAny(byline, ".,?!。，？！;；:\n") {
		return false
	}
	lower := strings.ToLower(byline)
	for _, bad := range []string{
		"the ", "a ", "an ", "my ", "your ", "our ", "his ", "her ", "their ",
		"this ", "that ", "all ", "one ", "me", "you", "us", "him", "them",
		"myself", "yourself", "himself", "herself", "itself", "side", "step",
		"day", "night", "heart", "hand", "chance", "mistake", "accident", "far", "now", "then",
	} {
		// Whole-word boundary: block prose fragments ("the sea", "me", "far away") but not author
		// names that merely start with a short token ("Melville", "Day-Lewis", "Farrell").
		b := strings.TrimSpace(bad)
		if b == "" {
			continue
		}
		if lower == b || strings.HasPrefix(lower, b+" ") {
			return false
		}
	}
	isASCIIQuote := true
	for i := 0; i < len(quotePart); i++ {
		if quotePart[i] >= 128 {
			isASCIIQuote = false
			break
		}
	}
	if isASCIIQuote {
		// For English prose like "Walking by the sea", only split on "by <Author>"
		// when the quote ends with sentence/quote punctuation and the trailing author looks like a name.
		lastRune, _ := utf8.DecodeLastRuneInString(quotePart)
		if !strings.ContainsRune(".!?\"'”’…—-", lastRune) {
			return false
		}
		firstRune, _ := utf8.DecodeRuneInString(byline)
		if firstRune < 128 && !unicode.IsUpper(firstRune) {
			return false
		}
		if len(strings.Fields(byline)) > 4 {
			return false
		}
	}
	return true
}

func normalizeImageURL(raw string, width int) (string, error) {
	if raw == "" {
		return "", fmt.Errorf("empty image url")
	}
	if strings.HasPrefix(raw, "//") {
		raw = "http://" + raw[2:]
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return "", fmt.Errorf("invalid image url")
	}
	if !strings.EqualFold(u.Hostname(), oneImageHost) {
		return "", fmt.Errorf("disallowed image host: %s", u.Hostname())
	}
	u.RawQuery = ""
	u.Fragment = ""
	base := u.String()
	if width > 0 {
		return fmt.Sprintf("%s?imageMogr2/thumbnail/%dx/format/jpg", base, width), nil
	}
	return base, nil
}

func httpGetLimited(ctx context.Context, rawURL, pinnedHost string, maxBytes int64, timeout time.Duration) ([]byte, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if timeout <= 0 {
		return nil, fmt.Errorf("request deadline exceeded")
	}
	parsed, err := url.Parse(rawURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return nil, fmt.Errorf("invalid url")
	}
	if pinnedHost != "" && !strings.EqualFold(parsed.Hostname(), pinnedHost) {
		return nil, fmt.Errorf("disallowed host: %s", parsed.Hostname())
	}

	client := &http.Client{
		Transport: sharedHTTPTransport,
		Timeout:   timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 2 {
				return fmt.Errorf("too many redirects")
			}
			if pinnedHost != "" && !strings.EqualFold(req.URL.Hostname(), pinnedHost) {
				return fmt.Errorf("blocked redirect to %s", req.URL.Hostname())
			}
			return nil
		},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; inkapps-onepage/1.0)")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("response exceeds size limit")
	}
	return data, nil
}

func cleanString(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r < 32 || r == 127 {
			b.WriteByte(' ')
		} else {
			b.WriteRune(r)
		}
	}
	return strings.TrimSpace(b.String())
}

func validateJPEGBytes(data []byte) error {
	if len(data) < minImageBytes {
		return fmt.Errorf("image too small (%d bytes)", len(data))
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
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > maxImageEdge || cfg.Height > maxImageEdge || cfg.Width*cfg.Height > maxImagePixels {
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
	if err != nil || info.IsDir() || info.Size() < minImageBytes || info.Size() > maxImageBytes {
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
	return cfg.Width > 0 && cfg.Height > 0 && cfg.Width <= maxImageEdge && cfg.Height <= maxImageEdge && cfg.Width*cfg.Height <= maxImagePixels
}
