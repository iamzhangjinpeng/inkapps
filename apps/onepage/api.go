package main

import (
	"bytes"
	"crypto/tls"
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
	beijingLoc  = time.FixedZone("CST", 8*3600)
	reDateJPG   = regexp.MustCompile(`^\d{8}\.jpg$`)
	reVolNum    = regexp.MustCompile(`VOL\.(\d+)`)
	reISODate   = regexp.MustCompile(`^(\d{4})-(\d{2})-(\d{2})`)
	reByline    = regexp.MustCompile(`(?s)^(.*?)\s+by\s+(.+)$`)
	errNotFound = errors.New("今日 ONE 图文尚未发布")
	errOffline  = errors.New("未连接 Wi-Fi")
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
	p := s.configPath()
	if p == "" {
		return
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return
	}
	var c Config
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
	_ = os.MkdirAll(s.dataDir, 0755)
	b, err := json.MarshalIndent(s.cfg, "", "  ")
	if err != nil {
		return
	}
	tmp := fmt.Sprintf("%s.%d.tmp", p, os.Getpid())
	if os.WriteFile(tmp, b, 0644) == nil {
		if os.Rename(tmp, p) != nil {
			_ = os.Remove(tmp)
		}
	}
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
	s.mu.Lock()
	s.cfg.Corner = v
	s.saveConfigLocked()
	s.mu.Unlock()
}

func (s *OneStore) SetStyle(v string) {
	if v != StyleFullscreen && v != StyleCard && v != StylePoster {
		v = StylePoster
	}
	s.mu.Lock()
	s.cfg.Style = v
	s.saveConfigLocked()
	s.mu.Unlock()
}

func (s *OneStore) SetContrast(v string) {
	if v != ContrastClassic {
		v = ContrastHigh
	}
	s.mu.Lock()
	s.cfg.Contrast = v
	s.saveConfigLocked()
	s.mu.Unlock()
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

// EnsureToday ensures today's ONE photo + metadata are cached, falling back to latest cache when offline.
func (s *OneStore) EnsureToday(force bool, timeout time.Duration) (imgPath string, meta *OneMeta, statusMsg string, err error) {
	if timeout <= 0 {
		timeout = httpTimeout
	}
	s.LoadConfig()
	today := TodayDateStr()
	todayImg := filepath.Join(s.cacheDir, today+".jpg")
	todayMeta := filepath.Join(s.cacheDir, today+".json")

	if isValidJPEGFile(todayImg) {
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

	fetchedMeta, imgBytes, dlErr := fetchOneForDate(today, timeout)
	if dlErr == nil {
		if mkErr := os.MkdirAll(s.cacheDir, 0755); mkErr != nil {
			return "", nil, "创建缓存目录失败", mkErr
		}
		// Write metadata before image so concurrent daemon draws never pair a new photo with stale text.
		if mb, mErr := json.MarshalIndent(fetchedMeta, "", "  "); mErr == nil {
			tmpMeta := fmt.Sprintf("%s.%d.tmp", todayMeta, os.Getpid())
			if os.WriteFile(tmpMeta, mb, 0644) == nil {
				if os.Rename(tmpMeta, todayMeta) != nil {
					_ = os.Remove(tmpMeta)
				}
			}
		}
		tmpImg := fmt.Sprintf("%s.%d.tmp", todayImg, os.Getpid())
		if wErr := os.WriteFile(tmpImg, imgBytes, 0644); wErr != nil {
			return "", nil, "写入图片失败", wErr
		}
		if rErr := os.Rename(tmpImg, todayImg); rErr != nil {
			_ = os.Remove(tmpImg)
			return "", nil, "保存图片失败", rErr
		}

		s.mu.Lock()
		s.cfg.Cooldown404Date = ""
		s.cfg.Cooldown404Until = 0
		s.cfg.LastFetchDate = today
		s.cfg.LastFetchStatus = "今日已更新 (" + today + ")"
		s.saveConfigLocked()
		s.mu.Unlock()

		s.cleanupOldCache(today)
		return todayImg, fetchedMeta, "今日 ONE壁纸更新成功", nil
	}

	s.mu.Lock()
	if errors.Is(dlErr, errNotFound) {
		s.cfg.Cooldown404Date = today
		s.cfg.Cooldown404Until = time.Now().Add(cooldown404).Unix()
		s.cfg.LastFetchStatus = "今日 ONE 图文暂未发布"
	} else {
		s.cfg.LastFetchStatus = "联网更新失败：" + dlErr.Error()
	}
	lastStatus := s.cfg.LastFetchStatus
	s.saveConfigLocked()
	s.mu.Unlock()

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
		if reDateJPG.MatchString(name) || strings.HasSuffix(name, ".json") || strings.HasSuffix(name, ".tmp") {
			_ = os.Remove(filepath.Join(s.cacheDir, name))
		}
	}
}

func fetchOneForDate(dateStr string, timeout time.Duration) (*OneMeta, []byte, error) {
	deadline := time.Now().Add(timeout)

	// 1. Fetch idlist (pinned to v3.wufazhuce.com to block captive-portal redirects)
	idListBytes, err := httpGetLimited(oneV3Base+"/api/hp/idlist/0"+oneV3QS, oneV3Host, maxJSONBytes, time.Until(deadline))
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
		rem := time.Until(deadline)
		if rem <= 500*time.Millisecond {
			return nil, nil, fmt.Errorf("请求超时")
		}
		detailURL := fmt.Sprintf("%s/api/hp/detail/%s%s", oneV3Base, url.PathEscape(idResp.Data[i]), oneV3QS)
		b, err := httpGetLimited(detailURL, oneV3Host, maxJSONBytes, rem)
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
	rem := time.Until(deadline)
	if rem < 2*time.Second {
		rem = 2 * time.Second
	}
	imgBytes, err := httpGetLimited(matched.ImageURL, oneImageHost, maxImageBytes, rem)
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
	quote := content
	byline := ""
	if bm := reByline.FindStringSubmatch(content); len(bm) == 3 {
		quote = cleanString(bm[1])
		byline = cleanString(bm[2])
	}
	if quote == "" {
		return nil, fmt.Errorf("empty quote")
	}

	author := getStr("text_author_name")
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

func httpGetLimited(rawURL, pinnedHost string, maxBytes int64, timeout time.Duration) ([]byte, error) {
	if timeout <= 0 {
		return nil, fmt.Errorf("request deadline exceeded")
	}
	doReq := func(skipVerify bool) ([]byte, error) {
		tr := &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: skipVerify},
		}
		defer tr.CloseIdleConnections()

		client := &http.Client{
			Transport: tr,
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
		req, err := http.NewRequest(http.MethodGet, rawURL, nil)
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

	data, err := doReq(false)
	if err != nil && pinnedHost != "" && (strings.Contains(err.Error(), "x509:") || strings.Contains(err.Error(), "certificate")) {
		data, err = doReq(true)
	}
	return data, err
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
	if data[0] != 0xFF || data[1] != 0xD8 || data[len(data)-2] != 0xFF || data[len(data)-1] != 0xD9 {
		return fmt.Errorf("invalid JPEG markers")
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
