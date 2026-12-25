package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"math/rand"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/iamzhangjinpeng/inkapps/pkg/fsutil"
	"github.com/iamzhangjinpeng/inkapps/pkg/netutil"
	"github.com/iamzhangjinpeng/inkapps/pkg/screensaver"
)

const (
	StyleCard       = "card"
	StylePoster     = "poster"
	StyleFullscreen = "fullscreen"

	ContrastHigh    = "high"
	ContrastClassic = "classic"

	CornerRound  = "round"
	CornerSquare = "square"

	maxJSONBytes   = 1024 * 1024
	maxImageBytes  = 4 * 1024 * 1024
	minImageBytes  = 1024
	maxImageEdge   = 4096
	maxImagePixels = 8 * 1024 * 1024
	httpTimeout    = 25 * time.Second
	daemonTimeout  = 8 * time.Second
)

var (
	beijingLoc          = time.FixedZone("CST", 8*3600)
	reDateJPG           = regexp.MustCompile(`^\d{8}\.jpg$`)
	reLRCTime           = regexp.MustCompile(`\[(\d{1,2}):(\d{2})(?:[\.:](\d+))?\]`)
	reLRCMeta           = regexp.MustCompile(`^\[[a-zA-Z]+:[^\]]*\]\s*`)
	reInlineTag         = regexp.MustCompile(`<\d{1,2}:\d{2}[\.:]?\d*>|<\d+>`)
	reParens            = regexp.MustCompile(`\s*[\(\[（【][^)\]）】]*[\)\]）】]`)
	reArtSize           = regexp.MustCompile(`/\d+x\d+bb\.(jpg|jpeg|png)$`)
	errOffline          = errors.New("未连接 Wi-Fi")
	sharedHTTPTransport = netutil.NewSharedTransport()
)

const defaultArtistsTemplate = `# 摇滚封面 — 歌手/乐队清单（每行一个，# 开头为注释）
# 可在 Kindle 菜单点「手机扫码管理歌手」或直接编辑本文件增删。
# 以下 58 组歌手/乐队均已实测通过 iTunes 热门曲库校验。
赵雷
朴树
李志
宋冬野
逃跑计划
新裤子
痛仰
万能青年旅店
草东没有派对
声音玩具
声音碎片
刺猬
回春丹
麻园诗人
康姆士
春日玫瑰
不可撤销
汉堡黄
老狼
郭顶
钟立风
橘子海
刘森
蛙池
美秀集团
卢广仲
椿乐队
理想后花园
犬儒乐队
丢火车
薛凯琪
方大同
谢天笑
沉舟乐队
柳爽
石磊4ROCK
反光镜
南青
赞诗
梅卡德尔
夏日入侵企划
棱镜
郝云
对角巷
房东的猫
告五人
郑钧
伍佰
旅行团乐队
李宗盛
许巍
陈奕迅
周杰伦
五月天
王菲
林俊杰
Coldplay
Radiohead
`

type WallpaperMeta struct {
	Date           string   `json:"date"`
	TrackID        int64    `json:"track_id,omitempty"`
	ArtistName     string   `json:"artist_name"`
	TrackName      string   `json:"track_name"`
	CollectionName string   `json:"collection_name,omitempty"`
	Lyrics         []string `json:"lyrics"`
	LyricsSource   string   `json:"lyrics_source,omitempty"` // lrclib | kugou | netease | fallback
}

type Config struct {
	Style           string `json:"style"`    // card | poster | fullscreen
	Contrast        string `json:"contrast"` // high | classic
	Corner          string `json:"corner"`   // round | square
	LastArtistIndex int    `json:"last_artist_index"`
	LastTrackID     int64  `json:"last_track_id,omitempty"`
	LastFetchDate   string `json:"last_fetch_date,omitempty"`
	LastFetchStatus string `json:"last_fetch_status,omitempty"`
}

type ArtistStore struct {
	mu       sync.Mutex
	dataDir  string
	cacheDir string
	cfg      Config
	rng      *rand.Rand
}

func NewArtistStore(dataDir string) *ArtistStore {
	cacheDir := ""
	if dataDir != "" {
		cacheDir = filepath.Join(dataDir, "cache")
	}
	s := &ArtistStore{
		dataDir:  dataDir,
		cacheDir: cacheDir,
		cfg: Config{
			Style:           StyleCard,
			Contrast:        ContrastHigh,
			Corner:          CornerRound,
			LastArtistIndex: -1,
		},
		rng: rand.New(rand.NewSource(time.Now().UnixNano())),
	}
	s.LoadConfig()
	s.EnsureArtistsFile()
	return s
}

func (s *ArtistStore) configPath() string {
	if s.dataDir == "" {
		return ""
	}
	return filepath.Join(s.dataDir, "config.json")
}

func (s *ArtistStore) artistsPath() string {
	if s.dataDir == "" {
		return ""
	}
	return filepath.Join(s.dataDir, "artists.txt")
}

func (s *ArtistStore) LoadConfig() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.configPath() == "" {
		return
	}
	_ = fsutil.WithLock("artistwallpaper-config", func() error {
		s.loadConfigLocked()
		return nil
	})
}

func (s *ArtistStore) loadConfigLocked() {
	p := s.configPath()
	if p == "" {
		return
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return
	}
	// Merge onto current defaults so non-omitempty fields absent in legacy files keep their constructor
	// default. Zero the omitempty status fields first so a value another process cleared is taken from
	// disk (absent => zero) instead of resurrected from stale memory.
	c := s.cfg
	c.LastTrackID = 0
	c.LastFetchDate = ""
	c.LastFetchStatus = ""
	if err := json.Unmarshal(b, &c); err != nil {
		return
	}
	if c.Style != StyleFullscreen && c.Style != StyleCard && c.Style != StylePoster {
		c.Style = StyleCard
	}
	if c.Contrast != ContrastClassic {
		c.Contrast = ContrastHigh
	}
	if c.Corner != CornerSquare {
		c.Corner = CornerRound
	}
	s.cfg = c
}

func (s *ArtistStore) saveConfigLocked() {
	p := s.configPath()
	if p == "" {
		return
	}
	if err := fsutil.AtomicWriteJSON(p, s.cfg, 0644); err != nil {
		fmt.Fprintf(os.Stderr, "artistwallpaper: save config %s failed: %v\n", p, err)
	}
}

func (s *ArtistStore) updateConfig(fn func(*Config)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.configPath() == "" {
		fn(&s.cfg)
		return
	}
	_ = fsutil.WithLock("artistwallpaper-config", func() error {
		s.loadConfigLocked()
		fn(&s.cfg)
		s.saveConfigLocked()
		return nil
	})
}

func (s *ArtistStore) Style() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.Style
}

func (s *ArtistStore) Contrast() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.Contrast
}

func (s *ArtistStore) Corner() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cfg.Corner == CornerSquare {
		return CornerSquare
	}
	return CornerRound
}

func (s *ArtistStore) SetStyle(v string) {
	if v != StyleFullscreen && v != StyleCard && v != StylePoster {
		v = StyleCard
	}
	s.updateConfig(func(c *Config) {
		c.Style = v
	})
}

func (s *ArtistStore) SetContrast(v string) {
	if v != ContrastClassic {
		v = ContrastHigh
	}
	s.updateConfig(func(c *Config) {
		c.Contrast = v
	})
}

func (s *ArtistStore) SetCorner(v string) {
	if v != CornerSquare {
		v = CornerRound
	}
	s.updateConfig(func(c *Config) {
		c.Corner = v
	})
}

func (s *ArtistStore) EnsureArtistsFile() {
	p := s.artistsPath()
	if p == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = fsutil.WithLock("artistwallpaper-artists", func() error {
		if _, err := os.Stat(p); os.IsNotExist(err) {
			if wErr := fsutil.AtomicWriteFile(p, []byte(defaultArtistsTemplate), 0644); wErr != nil {
				fmt.Fprintf(os.Stderr, "artistwallpaper: write default artists %s failed: %v\n", p, wErr)
			}
		}
		return nil
	})
}

func (s *ArtistStore) ListArtists() []string {
	p := s.artistsPath()
	if p == "" {
		return []string{"赵雷", "万能青年旅店", "草东没有派对", "陈奕迅"}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var list []string
	_ = fsutil.WithLock("artistwallpaper-artists", func() error {
		list = readArtistsFile(p)
		return nil
	})
	return list
}

func readArtistsFile(path string) []string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []string
	seen := map[string]bool{}
	sc := bufio.NewScanner(f)
	first := true
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if first {
			line = strings.TrimPrefix(line, "\xef\xbb\xbf")
			first = false
		}
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "//") {
			continue
		}
		key := strings.ToLower(line)
		if !seen[key] {
			seen[key] = true
			out = append(out, line)
		}
	}
	if err := sc.Err(); err != nil {
		fmt.Fprintf(os.Stderr, "artistwallpaper: scan artists %s failed: %v\n", path, err)
	}
	return out
}

func (s *ArtistStore) saveArtistsLocked(artists []string) error {
	p := s.artistsPath()
	if p == "" {
		return nil
	}
	var b strings.Builder
	b.WriteString("# 摇滚封面 — 歌手/乐队清单（每行一个，# 开头为注释）\n")
	seen := map[string]bool{}
	for _, a := range artists {
		a = sanitizeArtistInput(a)
		if a == "" {
			continue
		}
		key := strings.ToLower(a)
		if seen[key] {
			continue
		}
		seen[key] = true
		b.WriteString(a)
		b.WriteByte('\n')
	}
	if err := fsutil.AtomicWriteFile(p, []byte(b.String()), 0644); err != nil {
		fmt.Fprintf(os.Stderr, "artistwallpaper: save artists %s failed: %v\n", p, err)
		return err
	}
	return nil
}

func sanitizeArtistInput(s string) string {
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.TrimSpace(s)
	if s == "" || strings.HasPrefix(s, "#") || strings.HasPrefix(s, "//") {
		return ""
	}
	if utf8.RuneCountInString(s) > 80 {
		s = string([]rune(s)[:80])
	}
	return s
}

func (s *ArtistStore) SaveArtists(artists []string) error {
	if s.artistsPath() == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return fsutil.WithLock("artistwallpaper-artists", func() error {
		return s.saveArtistsLocked(artists)
	})
}

func (s *ArtistStore) AddArtist(name string) error {
	name = sanitizeArtistInput(name)
	if name == "" {
		return fmt.Errorf("歌手名无效（不能为空或以 # / // 开头）")
	}
	p := s.artistsPath()
	if p == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return fsutil.WithLock("artistwallpaper-artists", func() error {
		list := readArtistsFile(p)
		for _, a := range list {
			if strings.EqualFold(a, name) {
				return fmt.Errorf("「%s」已在清单中", name)
			}
		}
		list = append(list, name)
		return s.saveArtistsLocked(list)
	})
}

func (s *ArtistStore) RemoveArtist(name string) error {
	name = strings.TrimSpace(name)
	p := s.artistsPath()
	if p == "" || name == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return fsutil.WithLock("artistwallpaper-artists", func() error {
		list := readArtistsFile(p)
		var next []string
		for _, a := range list {
			if !strings.EqualFold(a, name) {
				next = append(next, a)
			}
		}
		return s.saveArtistsLocked(next)
	})
}

func TodayDateStr() string {
	return time.Now().In(beijingLoc).Format("20060102")
}

// LatestCached returns the newest cached artwork path and metadata.
func (s *ArtistStore) LatestCached() (string, *WallpaperMeta) {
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
		if !isValidImageFile(p) {
			continue
		}
		dateStr := strings.TrimSuffix(name, ".jpg")
		m := loadMetaJSON(filepath.Join(s.cacheDir, dateStr+".json"), dateStr)
		return p, m
	}
	return "", nil
}

func loadMetaJSON(path, fallbackDate string) *WallpaperMeta {
	b, err := os.ReadFile(path)
	if err == nil {
		var m WallpaperMeta
		if json.Unmarshal(b, &m) == nil && m.TrackName != "" {
			if m.Date == "" {
				m.Date = fallbackDate
			}
			return &m
		}
	}
	return &WallpaperMeta{Date: fallbackDate, ArtistName: "摇滚封面", TrackName: "今日曲目"}
}

func hasValidMetaJSON(path string) bool {
	b, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	var m WallpaperMeta
	return json.Unmarshal(b, &m) == nil && strings.TrimSpace(m.TrackName) != ""
}

// EnsureWallpaper returns today's cached wallpaper unless force==true, in which case it
// generates a fresh wallpaper from the artist list (iTunes -> LRCLIB/Kugou/NetEase -> artwork).
func (s *ArtistStore) EnsureWallpaper(ctx context.Context, force bool, specificArtist string, timeout time.Duration) (string, *WallpaperMeta, string, error) {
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

	if !force && specificArtist == "" && isValidImageFile(todayImg) && hasValidMetaJSON(todayMeta) {
		return todayImg, loadMetaJSON(todayMeta, today), "今日摇滚封面已缓存", nil
	}

	if !screensaver.HasActiveNetwork() {
		if p, m := s.LatestCached(); p != "" {
			return p, m, "当前未连 Wi-Fi，沿用旧图", errOffline
		}
		return "", nil, "当前未连 Wi-Fi，请联网后重试", errOffline
	}

	artists := s.ListArtists()
	if len(artists) == 0 && specificArtist == "" {
		return "", nil, "歌手清单为空，请先添加歌手", fmt.Errorf("empty artists list")
	}

	// Build candidate artist order (never repeat last artist when randomizing)
	var order []string
	if specificArtist != "" {
		order = []string{specificArtist}
	} else {
		n := len(artists)
		s.mu.Lock()
		last := s.cfg.LastArtistIndex
		startIdx := 0
		if n > 1 {
			if last < 0 || last >= n {
				startIdx = s.rng.Intn(n)
			} else {
				startIdx = (last + 1 + s.rng.Intn(n-1)) % n
			}
		}
		s.mu.Unlock()
		for i := 0; i < n && i < 3; i++ {
			order = append(order, artists[(startIdx+i)%n])
		}
	}

	deadline := time.Now().Add(timeout)
	var lastErr error
	for _, artistQuery := range order {
		if ctx.Err() != nil {
			lastErr = ctx.Err()
			break
		}
		rem := time.Until(deadline)
		if rem < 2*time.Second {
			lastErr = fmt.Errorf("生成超时")
			break
		}
		meta, imgBytes, err := s.generateForArtist(ctx, artistQuery, today, rem)
		if err != nil {
			lastErr = err
			continue
		}

		// Write metadata before image so concurrent daemon draws never pair a new cover with stale lyrics.
		if mErr := fsutil.AtomicWriteJSON(todayMeta, meta, 0644); mErr != nil {
			fmt.Fprintf(os.Stderr, "artistwallpaper: write metadata %s failed: %v\n", todayMeta, mErr)
			return "", nil, "写入元数据失败", mErr
		}
		if wErr := fsutil.AtomicWriteFile(todayImg, imgBytes, 0644); wErr != nil {
			fmt.Fprintf(os.Stderr, "artistwallpaper: write cover %s failed: %v\n", todayImg, wErr)
			return "", nil, "写入封面失败", wErr
		}

		s.updateConfig(func(c *Config) {
			for i, a := range artists {
				if strings.EqualFold(a, artistQuery) {
					c.LastArtistIndex = i
					break
				}
			}
			if meta.TrackID > 0 {
				c.LastTrackID = meta.TrackID
			}
			c.LastFetchDate = today
			c.LastFetchStatus = fmt.Sprintf("%s - %s (%s)", meta.ArtistName, meta.TrackName, meta.LyricsSource)
		})

		s.cleanupOldCache(today)
		return todayImg, meta, fmt.Sprintf("已生成：%s · %s", meta.ArtistName, meta.TrackName), nil
	}

	errMsg := "生成失败"
	if lastErr != nil {
		errMsg = "生成失败：" + lastErr.Error()
	}
	if p, m := s.LatestCached(); p != "" {
		return p, m, errMsg + "，已回退旧图", lastErr
	}
	return "", nil, errMsg, lastErr
}

func (s *ArtistStore) cleanupOldCache(keepDate string) {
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

// ---------------------------------------------------------------------------
// Apple iTunes Search API (official, free, high-res artwork)
// Popularity-ranked 3-stage algorithm ported from artistwallpaper.koplugin
// ---------------------------------------------------------------------------

const itunesTopTrackCount = 10

type itunesTrack struct {
	WrapperType    string `json:"wrapperType"`
	Kind           string `json:"kind"`
	TrackID        int64  `json:"trackId"`
	ArtistID       int64  `json:"artistId"`
	ArtistName     string `json:"artistName"`
	TrackName      string `json:"trackName"`
	CollectionName string `json:"collectionName"`
	ArtworkURL100  string `json:"artworkUrl100"`
	ArtworkURL60   string `json:"artworkUrl60"`
}

type itunesArtistEntity struct {
	WrapperType string `json:"wrapperType"`
	ArtistType  string `json:"artistType"`
	ArtistID    int64  `json:"artistId"`
	ArtistName  string `json:"artistName"`
}

func (t itunesTrack) artworkURL() string {
	if s := strings.TrimSpace(t.ArtworkURL100); s != "" {
		return s
	}
	return strings.TrimSpace(t.ArtworkURL60)
}

func ValidateArtistOnITunes(ctx context.Context, query string, timeout time.Duration) (string, int, error) {
	tracks, err := fetchITunesTopTracks(ctx, query, timeout)
	if err != nil {
		return "", 0, err
	}
	return tracks[0].ArtistName, len(tracks), nil
}

func normalizeArtistName(name string) string {
	s := strings.ReplaceAll(name, "\u3000", " ")
	s = strings.Join(strings.Fields(s), " ")
	s = strings.ToLower(s)
	s = strings.ReplaceAll(s, "（", "(")
	s = strings.ReplaceAll(s, "）", ")")
	return s
}

func isASCIIOnly(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 128 {
			return false
		}
	}
	return true
}

func splitAliases(norm string) []string {
	out := []string{norm}
	// Strip parenthetical content for main part
	var mainBuf strings.Builder
	var curParen strings.Builder
	depth := 0
	for _, r := range norm {
		if r == '(' {
			depth++
			if depth == 1 {
				mainBuf.WriteRune(' ')
				curParen.Reset()
				continue
			}
		} else if r == ')' && depth > 0 {
			depth--
			if depth == 0 {
				if inside := strings.Join(strings.Fields(curParen.String()), " "); inside != "" {
					out = append(out, inside)
				}
				continue
			}
		}
		if depth == 0 {
			mainBuf.WriteRune(r)
		} else {
			curParen.WriteRune(r)
		}
	}
	if mainPart := strings.Join(strings.Fields(mainBuf.String()), " "); mainPart != "" && mainPart != norm {
		out = append(out, mainPart)
	}
	// Common Chinese band suffix alias: "痛仰乐队" -> "痛仰", "旅行团乐队" -> "旅行团"
	for _, suf := range []string{"乐队", "樂隊", " band"} {
		if strings.HasSuffix(norm, suf) {
			if base := strings.TrimSpace(strings.TrimSuffix(norm, suf)); base != "" {
				out = append(out, base)
			}
		}
	}
	return out
}

func splitCollaborators(norm string) []string {
	s := norm
	for _, sep := range []string{"、", "＆", "×", " feat. ", " feat ", " ft. ", " ft ", " with ", "&", ",", "/"} {
		s = strings.ReplaceAll(s, sep, "|")
	}
	var parts []string
	for _, tok := range strings.Split(s, "|") {
		if c := strings.Join(strings.Fields(tok), " "); c != "" {
			parts = append(parts, c)
		}
	}
	return parts
}

func asciiWordContains(haystack, needle string) bool {
	if needle == "" {
		return false
	}
	idx := 0
	for {
		pos := strings.Index(haystack[idx:], needle)
		if pos < 0 {
			return false
		}
		start := idx + pos
		end := start + len(needle)
		leftOK := start == 0 || !isASCIWordChar(haystack[start-1])
		rightOK := end == len(haystack) || !isASCIWordChar(haystack[end])
		if leftOK && rightOK {
			return true
		}
		idx = start + 1
	}
}

func isASCIWordChar(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_'
}

func artistMatchScore(query, candidate string) int {
	nq := normalizeArtistName(query)
	nc := normalizeArtistName(candidate)
	if nq == "" || nc == "" {
		return 0
	}
	if nc == nq {
		return 100
	}
	qAliases := splitAliases(nq)
	cAliases := splitAliases(nc)
	for _, qa := range qAliases {
		for _, ca := range cAliases {
			if qa == ca {
				return 90
			}
		}
	}
	for _, tok := range splitCollaborators(nc) {
		if tok == nq {
			return 75
		}
		tokAliases := splitAliases(tok)
		for _, qa := range qAliases {
			if tok == qa {
				return 72
			}
			for _, ca := range tokAliases {
				if ca == qa {
					return 72
				}
			}
		}
	}
	if isASCIIOnly(nq) {
		if len(nq) >= 2 && asciiWordContains(nc, nq) {
			return 55
		}
	} else {
		if utf8.RuneCountInString(nq) >= 2 && strings.Contains(nc, nq) {
			return 55
		}
	}
	return 0
}

func isNonOriginalTrack(trackName, collectionName string) bool {
	combined := strings.ToLower(trackName + " " + collectionName)
	bad := []string{
		"karaoke", "tribute", "instrumental", "accompaniment",
		"伴奏", "纯音乐", "卡拉ok", "消音", "翻唱", "cover version",
		"originally performed by", "in the style of",
	}
	for _, kw := range bad {
		if strings.Contains(combined, kw) {
			return true
		}
	}
	return false
}

func isLiveOrRemix(trackName string) bool {
	s := strings.ToLower(trackName)
	return strings.Contains(s, "live") ||
		strings.Contains(s, "remix") ||
		strings.Contains(s, "现场") ||
		strings.Contains(s, "演唱会")
}

func coreTrackKey(trackName string) string {
	s := normalizeArtistName(cleanTrackTitle(trackName))
	if s == "" {
		return normalizeArtistName(trackName)
	}
	return s
}

func filterArtistTracks(results []itunesTrack, query string, expectedArtistID int64) ([]itunesTrack, string, int64) {
	type cand struct {
		raw         itunesTrack
		idx         int
		artistID    int64
		matchScore  int
		nonOriginal bool
		liveOrRemix bool
	}

	var cands []cand
	for i, item := range results {
		if strings.TrimSpace(item.TrackName) == "" || strings.TrimSpace(item.ArtistName) == "" {
			continue
		}
		if item.WrapperType != "" && item.WrapperType != "track" {
			continue
		}
		if item.Kind != "" && item.Kind != "song" {
			continue
		}
		score := artistMatchScore(query, item.ArtistName)
		if expectedArtistID > 0 && item.ArtistID == expectedArtistID && score < 100 {
			score = 100
		}
		if score > 0 {
			cands = append(cands, cand{
				raw:         item,
				idx:         i,
				artistID:    item.ArtistID,
				matchScore:  score,
				nonOriginal: isNonOriginalTrack(item.TrackName, item.CollectionName),
				liveOrRemix: isLiveOrRemix(item.TrackName),
			})
		}
	}
	if len(cands) == 0 {
		return nil, "", 0
	}

	type group struct {
		key           string
		artistID      int64
		bestMatch     int
		originalCount int
		totalCount    int
		firstIdx      int
		canonicalName string
		items         []cand
	}
	groups := map[string]*group{}
	var groupList []*group
	for _, c := range cands {
		gkey := "name:" + normalizeArtistName(c.raw.ArtistName)
		if c.artistID > 0 {
			gkey = fmt.Sprintf("id:%d", c.artistID)
		}
		g := groups[gkey]
		if g == nil {
			g = &group{
				key:           gkey,
				artistID:      c.artistID,
				bestMatch:     c.matchScore,
				firstIdx:      c.idx,
				canonicalName: strings.TrimSpace(c.raw.ArtistName),
			}
			groups[gkey] = g
			groupList = append(groupList, g)
		}
		g.totalCount++
		if !c.nonOriginal {
			g.originalCount++
		}
		if c.matchScore > g.bestMatch {
			g.bestMatch = c.matchScore
			g.canonicalName = strings.TrimSpace(c.raw.ArtistName)
		}
		g.items = append(g.items, c)
	}

	sort.Slice(groupList, func(i, j int) bool {
		a, b := groupList[i], groupList[j]
		if expectedArtistID > 0 {
			ae := a.artistID == expectedArtistID
			be := b.artistID == expectedArtistID
			if ae != be {
				return ae
			}
		}
		aOrig, bOrig := a.originalCount > 0, b.originalCount > 0
		if aOrig != bOrig {
			return aOrig
		}
		if a.bestMatch != b.bestMatch {
			return a.bestMatch > b.bestMatch
		}
		if a.originalCount != b.originalCount {
			return a.originalCount > b.originalCount
		}
		if a.totalCount != b.totalCount {
			return a.totalCount > b.totalCount
		}
		return a.firstIdx < b.firstIdx
	})

	primary := groupList[0]
	selected := append([]cand(nil), primary.items...)
	if len(selected) < itunesTopTrackCount {
		for i := 1; i < len(groupList); i++ {
			g := groupList[i]
			if g.bestMatch >= 72 && g.originalCount > 0 && (primary.artistID == 0 || g.artistID == 0 || g.bestMatch >= 90) {
				for _, item := range g.items {
					if !item.nonOriginal {
						selected = append(selected, item)
					}
				}
			}
		}
	}

	// Prefer original studio tracks over karaoke/tribute/live while preserving iTunes popularity order (idx)
	sort.Slice(selected, func(i, j int) bool {
		a, b := selected[i], selected[j]
		if a.nonOriginal != b.nonOriginal {
			return !a.nonOriginal
		}
		if a.liveOrRemix != b.liveOrRemix {
			return !a.liveOrRemix
		}
		aArt, bArt := a.raw.artworkURL() != "", b.raw.artworkURL() != ""
		if aArt != bArt {
			return aArt
		}
		return a.idx < b.idx
	})

	var tracks []itunesTrack
	seen := map[string]bool{}
	for _, item := range selected {
		if item.raw.artworkURL() == "" {
			continue
		}
		key := coreTrackKey(item.raw.TrackName)
		if seen[key] {
			continue
		}
		seen[key] = true
		tr := item.raw
		tr.ArtworkURL100 = tr.artworkURL()
		tracks = append(tracks, tr)
		if len(tracks) >= itunesTopTrackCount {
			break
		}
	}
	return tracks, primary.canonicalName, primary.artistID
}

func finalizeITunesTracks(tracks []itunesTrack, cleanQuery, displayArtist string) []itunesTrack {
	if displayArtist == "" && len(tracks) > 0 {
		displayArtist = tracks[0].ArtistName
	}
	if !isASCIIOnly(cleanQuery) && isASCIIOnly(displayArtist) {
		displayArtist = cleanQuery
	}
	out := make([]itunesTrack, len(tracks))
	for i, tr := range tracks {
		if !isASCIIOnly(displayArtist) && isASCIIOnly(tr.ArtistName) {
			tr.ArtistName = displayArtist
		}
		out[i] = tr
	}
	return out
}

func matchArtistEntities(results []itunesArtistEntity, query string, knownSongArtistIDs map[int64]bool) []itunesArtistEntity {
	type scored struct {
		ent   itunesArtistEntity
		score int
	}
	var matched []scored
	seen := map[int64]bool{}
	for _, item := range results {
		if (item.WrapperType != "artist" && item.ArtistType != "Artist") || item.ArtistID <= 0 || strings.TrimSpace(item.ArtistName) == "" {
			continue
		}
		if seen[item.ArtistID] {
			continue
		}
		score := artistMatchScore(query, item.ArtistName)
		if score >= 72 {
			seen[item.ArtistID] = true
			matched = append(matched, scored{ent: item, score: score})
		}
	}
	sort.SliceStable(matched, func(i, j int) bool { return matched[i].score > matched[j].score })
	out := make([]itunesArtistEntity, 0, len(matched))
	for _, m := range matched {
		out = append(out, m.ent)
	}
	// Fallback: for romanized Chinese bands (e.g. "重塑雕像的权利" -> "Re-TROS", "新裤子" -> "New Pants"),
	// only trust Apple's #1 ranked musicArtist when its artistId is ALSO corroborated by Stage-1 song search.
	// This keeps romanized aliases working while rejecting typos/bogus queries.
	if len(out) == 0 && len(knownSongArtistIDs) > 0 {
		for _, item := range results {
			if (item.WrapperType == "artist" || item.ArtistType == "Artist") && item.ArtistID > 0 && knownSongArtistIDs[item.ArtistID] {
				out = append(out, item)
				break
			}
		}
	}
	return out
}

func fetchITunesSearchSongs(ctx context.Context, query, country string, limit int, timeout time.Duration) ([]itunesTrack, error) {
	q := url.Values{}
	q.Set("term", query)
	q.Set("media", "music")
	q.Set("entity", "song")
	q.Set("country", country)
	q.Set("limit", fmt.Sprintf("%d", limit))
	b, err := httpGetPinned(ctx, "https://itunes.apple.com/search?"+q.Encode(), []string{"itunes.apple.com"}, maxJSONBytes, timeout)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Results []itunesTrack `json:"results"`
	}
	if err := json.Unmarshal(b, &resp); err != nil {
		return nil, err
	}
	return resp.Results, nil
}

func fetchITunesSearchArtists(ctx context.Context, query, country string, timeout time.Duration) ([]itunesArtistEntity, error) {
	q := url.Values{}
	q.Set("term", query)
	q.Set("media", "music")
	q.Set("entity", "musicArtist")
	q.Set("country", country)
	q.Set("limit", "5")
	b, err := httpGetPinned(ctx, "https://itunes.apple.com/search?"+q.Encode(), []string{"itunes.apple.com"}, maxJSONBytes, timeout)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Results []itunesArtistEntity `json:"results"`
	}
	if err := json.Unmarshal(b, &resp); err != nil {
		return nil, err
	}
	return resp.Results, nil
}

func fetchITunesLookupSongs(ctx context.Context, artistID int64, country string, limit int, timeout time.Duration) ([]itunesTrack, error) {
	q := url.Values{}
	q.Set("id", fmt.Sprintf("%d", artistID))
	q.Set("entity", "song")
	q.Set("country", country)
	q.Set("limit", fmt.Sprintf("%d", limit))
	q.Set("sort", "popular")
	b, err := httpGetPinned(ctx, "https://itunes.apple.com/lookup?"+q.Encode(), []string{"itunes.apple.com"}, maxJSONBytes, timeout)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Results []itunesTrack `json:"results"`
	}
	if err := json.Unmarshal(b, &resp); err != nil {
		return nil, err
	}
	return resp.Results, nil
}

func fetchITunesTopTracks(ctx context.Context, artistQuery string, timeout time.Duration) ([]itunesTrack, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	cleanQuery := strings.TrimSpace(artistQuery)
	if cleanQuery == "" {
		return nil, fmt.Errorf("歌手名为空")
	}
	deadline := time.Now().Add(timeout)
	primaryCountries := []string{"cn", "us"}
	fallbackCountries := []string{"hk"}

	var lastErr error
	primaryResponded := false
	cachedSearch := map[string][]itunesTrack{}
	var bestPartial []itunesTrack

	// Stage 1: Direct popularity-ranked /search?entity=song on primary storefronts (cn, us).
	for _, country := range primaryCountries {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		rem := time.Until(deadline)
		if rem < time.Second {
			break
		}
		results, err := fetchITunesSearchSongs(ctx, cleanQuery, country, 25, minDuration(4*time.Second, rem))
		if err != nil {
			lastErr = err
			continue
		}
		primaryResponded = true
		cachedSearch[country] = results
		tracks, canon, _ := filterArtistTracks(results, cleanQuery, 0)
		if len(tracks) >= 5 {
			return finalizeITunesTracks(tracks, cleanQuery, canon), nil
		}
		if len(tracks) > len(bestPartial) {
			bestPartial = finalizeITunesTracks(tracks, cleanQuery, canon)
		}
	}

	// Stage 2: Resolve authoritative artistId via musicArtist (cn/us), then:
	//   2a. Re-filter already-fetched popularity-ranked /search results (handles romanized names on us).
	//   2b. Fallback to /lookup?id=...&entity=song&sort=popular (cn first, then us).
	if primaryResponded {
		knownSongIDs := map[int64]bool{}
		for _, sres := range cachedSearch {
			for _, tr := range sres {
				if tr.ArtistID > 0 {
					knownSongIDs[tr.ArtistID] = true
				}
			}
		}
		var entities []itunesArtistEntity
		for _, country := range primaryCountries {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			rem := time.Until(deadline)
			if rem < time.Second {
				break
			}
			if _, ok := cachedSearch[country]; !ok {
				continue
			}
			ares, err := fetchITunesSearchArtists(ctx, cleanQuery, country, minDuration(3*time.Second, rem))
			if err != nil {
				lastErr = err
				continue
			}
			if matched := matchArtistEntities(ares, cleanQuery, knownSongIDs); len(matched) > 0 {
				entities = matched
				break
			}
		}

		for i := 0; i < len(entities) && i < 2; i++ {
			ent := entities[i]

			// 2a: Re-match against already-fetched popularity-ranked search results
			for _, country := range primaryCountries {
				sres := cachedSearch[country]
				if len(sres) == 0 {
					continue
				}
				tracks, _, _ := filterArtistTracks(sres, cleanQuery, ent.ArtistID)
				if len(tracks) >= 5 {
					return finalizeITunesTracks(tracks, cleanQuery, ent.ArtistName), nil
				}
				if len(tracks) > len(bestPartial) {
					bestPartial = finalizeITunesTracks(tracks, cleanQuery, ent.ArtistName)
				}
			}

			// 2b: Lookup by artistId (cn first for Simplified Chinese, then us)
			for _, country := range primaryCountries {
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				rem := time.Until(deadline)
				if rem < time.Second {
					break
				}
				if _, ok := cachedSearch[country]; !ok {
					continue
				}
				lres, err := fetchITunesLookupSongs(ctx, ent.ArtistID, country, 25, minDuration(4*time.Second, rem))
				if err != nil {
					lastErr = err
					continue
				}
				tracks, _, _ := filterArtistTracks(lres, cleanQuery, ent.ArtistID)
				if len(tracks) >= 5 {
					return finalizeITunesTracks(tracks, cleanQuery, ent.ArtistName), nil
				}
				if len(tracks) > len(bestPartial) {
					bestPartial = finalizeITunesTracks(tracks, cleanQuery, ent.ArtistName)
				}
			}
		}
	}

	if len(bestPartial) > 0 {
		return bestPartial, nil
	}

	// Stage 3: Last-resort fallback storefront (hk) only if cn & us yielded 0 tracks.
	for _, country := range fallbackCountries {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		rem := time.Until(deadline)
		if rem < time.Second {
			break
		}
		sres, err := fetchITunesSearchSongs(ctx, cleanQuery, country, 20, minDuration(4*time.Second, rem))
		if err != nil {
			lastErr = err
			continue
		}
		if tracks, canon, _ := filterArtistTracks(sres, cleanQuery, 0); len(tracks) > 0 {
			return finalizeITunesTracks(tracks, cleanQuery, canon), nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		rem = time.Until(deadline)
		if rem < time.Second {
			break
		}
		ares, err := fetchITunesSearchArtists(ctx, cleanQuery, country, minDuration(3*time.Second, rem))
		if err != nil {
			continue
		}
		hkSongIDs := map[int64]bool{}
		for _, tr := range sres {
			if tr.ArtistID > 0 {
				hkSongIDs[tr.ArtistID] = true
			}
		}
		entities := matchArtistEntities(ares, cleanQuery, hkSongIDs)
		for i := 0; i < len(entities) && i < 2; i++ {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			rem = time.Until(deadline)
			if rem < time.Second {
				break
			}
			lres, err := fetchITunesLookupSongs(ctx, entities[i].ArtistID, country, 25, minDuration(4*time.Second, rem))
			if err != nil {
				continue
			}
			if ltracks, _, _ := filterArtistTracks(lres, cleanQuery, entities[i].ArtistID); len(ltracks) > 0 {
				return finalizeITunesTracks(ltracks, cleanQuery, entities[i].ArtistName), nil
			}
		}
	}

	if lastErr != nil {
		return nil, lastErr
	}
	return nil, fmt.Errorf("未在 iTunes 找到「%s」的热门曲目", cleanQuery)
}

func downloadArtwork(ctx context.Context, artworkURL100 string, timeout time.Duration) ([]byte, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	deadline := time.Now().Add(timeout)
	rawCandidates := []string{
		reArtSize.ReplaceAllString(artworkURL100, "/1200x1200bb.$1"),
		reArtSize.ReplaceAllString(artworkURL100, "/600x600bb.$1"),
		artworkURL100,
	}
	var candidates []string
	seen := map[string]bool{}
	for _, u := range rawCandidates {
		if u != "" && !seen[u] {
			seen[u] = true
			candidates = append(candidates, u)
		}
	}
	allowed := []string{".mzstatic.com", "mzstatic.com", ".apple.com"}
	var lastErr error
	for _, u := range candidates {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		rem := time.Until(deadline)
		if rem <= 200*time.Millisecond {
			if lastErr == nil {
				lastErr = fmt.Errorf("封面下载超时")
			}
			break
		}
		b, err := httpGetPinned(ctx, u, allowed, maxImageBytes, rem)
		if err != nil {
			lastErr = err
			continue
		}
		if err := validateImageBytes(b); err != nil {
			lastErr = err
			continue
		}
		return b, nil
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, fmt.Errorf("专辑封面下载失败")
}

func (s *ArtistStore) generateForArtist(ctx context.Context, artistQuery, dateStr string, timeout time.Duration) (*WallpaperMeta, []byte, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	deadline := time.Now().Add(timeout)

	tracks, err := fetchITunesTopTracks(ctx, artistQuery, minDuration(10*time.Second, time.Until(deadline)))
	if err != nil {
		return nil, nil, err
	}

	s.mu.Lock()
	excludeID := s.cfg.LastTrackID
	var pool []itunesTrack
	for _, tr := range tracks {
		if excludeID == 0 || tr.TrackID != excludeID {
			pool = append(pool, tr)
		}
	}
	if len(pool) == 0 {
		pool = tracks[:1]
	}
	track := pool[s.rng.Intn(len(pool))]
	s.mu.Unlock()

	// Fetch artwork and 3-tier lyrics (LRCLIB -> Kugou -> NetEase -> fallback)
	artBytes, err := downloadArtwork(ctx, track.ArtworkURL100, minDuration(8*time.Second, time.Until(deadline)))
	if err != nil {
		return nil, nil, err
	}

	lyrics, src := fetchLyrics3Tier(ctx, track.ArtistName, track.TrackName, time.Until(deadline))
	if len(lyrics) == 0 {
		src = "fallback"
		if track.CollectionName != "" {
			lyrics = []string{track.TrackName, "《" + track.CollectionName + "》"}
		} else {
			lyrics = []string{track.TrackName}
		}
	}

	return &WallpaperMeta{
		Date:           dateStr,
		TrackID:        track.TrackID,
		ArtistName:     track.ArtistName,
		TrackName:      cleanTrackTitle(track.TrackName),
		CollectionName: cleanTrackTitle(track.CollectionName),
		Lyrics:         lyrics,
		LyricsSource:   src,
	}, artBytes, nil
}

// ---------------------------------------------------------------------------
// HTTP & validation helpers
// ---------------------------------------------------------------------------

func hostMatches(host string, allowed []string) bool {
	host = strings.ToLower(host)
	for _, a := range allowed {
		a = strings.ToLower(a)
		if strings.HasPrefix(a, ".") {
			if strings.HasSuffix(host, a) {
				return true
			}
		} else if host == a {
			return true
		}
	}
	return false
}

func httpGetPinned(ctx context.Context, rawURL string, allowedHosts []string, maxBytes int64, timeout time.Duration) ([]byte, error) {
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
	if len(allowedHosts) > 0 && !hostMatches(parsed.Hostname(), allowedHosts) {
		return nil, fmt.Errorf("disallowed host: %s", parsed.Hostname())
	}

	client := &http.Client{
		Transport: sharedHTTPTransport,
		Timeout:   timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 2 {
				return fmt.Errorf("too many redirects")
			}
			if len(allowedHosts) > 0 && !hostMatches(req.URL.Hostname(), allowedHosts) {
				return fmt.Errorf("blocked redirect to %s", req.URL.Hostname())
			}
			return nil
		},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; inkapps-artistwallpaper/1.0)")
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

func validateImageBytes(data []byte) error {
	if len(data) < minImageBytes {
		return fmt.Errorf("image too small (%d bytes)", len(data))
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("invalid image: %w", err)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > maxImageEdge || cfg.Height > maxImageEdge || cfg.Width*cfg.Height > maxImagePixels {
		return fmt.Errorf("image dimensions out of bounds (%dx%d)", cfg.Width, cfg.Height)
	}
	return nil
}

func isValidImageFile(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.IsDir() || info.Size() < minImageBytes || info.Size() > maxImageBytes {
		return false
	}
	var hdr [4]byte
	if _, err := io.ReadFull(f, hdr[:]); err != nil {
		return false
	}
	isJPEG := hdr[0] == 0xFF && hdr[1] == 0xD8
	isPNG := hdr[0] == 0x89 && hdr[1] == 'P' && hdr[2] == 'N' && hdr[3] == 'G'
	if !isJPEG && !isPNG {
		return false
	}
	if isJPEG {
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

func minDuration(a, b time.Duration) time.Duration {
	if a < b {
		return a
	}
	return b
}
