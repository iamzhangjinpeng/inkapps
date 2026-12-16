package main

import (
	"bufio"
	"bytes"
	"crypto/tls"
	"encoding/base64"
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
	"unicode"
	"unicode/utf8"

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
	beijingLoc  = time.FixedZone("CST", 8*3600)
	reDateJPG   = regexp.MustCompile(`^\d{8}\.jpg$`)
	reLRCTime   = regexp.MustCompile(`\[(\d{1,2}):(\d{2})(?:[\.:](\d+))?\]`)
	reLRCMeta   = regexp.MustCompile(`^\[[a-zA-Z]+:[^\]]*\]\s*`)
	reInlineTag = regexp.MustCompile(`<\d{1,2}:\d{2}[\.:]?\d*>|<\d+>`)
	reParens    = regexp.MustCompile(`\s*[\(\[（【][^)\]）】]*[\)\]）】]`)
	reArtSize   = regexp.MustCompile(`/\d+x\d+bb\.(jpg|jpeg|png)$`)
	errOffline  = errors.New("未连接 Wi-Fi")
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
	s.mu.Lock()
	s.cfg.Style = v
	s.saveConfigLocked()
	s.mu.Unlock()
}

func (s *ArtistStore) SetContrast(v string) {
	if v != ContrastClassic {
		v = ContrastHigh
	}
	s.mu.Lock()
	s.cfg.Contrast = v
	s.saveConfigLocked()
	s.mu.Unlock()
}

func (s *ArtistStore) SetCorner(v string) {
	if v != CornerSquare {
		v = CornerRound
	}
	s.mu.Lock()
	s.cfg.Corner = v
	s.saveConfigLocked()
	s.mu.Unlock()
}

func (s *ArtistStore) EnsureArtistsFile() {
	p := s.artistsPath()
	if p == "" {
		return
	}
	if _, err := os.Stat(p); os.IsNotExist(err) {
		_ = os.MkdirAll(s.dataDir, 0755)
		_ = os.WriteFile(p, []byte(defaultArtistsTemplate), 0644)
	}
}

func (s *ArtistStore) ListArtists() []string {
	p := s.artistsPath()
	if p == "" {
		return []string{"赵雷", "万能青年旅店", "草东没有派对", "陈奕迅"}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return readArtistsFile(p)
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
	return out
}

func (s *ArtistStore) saveArtistsLocked(artists []string) error {
	p := s.artistsPath()
	if p == "" {
		return nil
	}
	_ = os.MkdirAll(s.dataDir, 0755)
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
	tmp := fmt.Sprintf("%s.%d.tmp", p, os.Getpid())
	if err := os.WriteFile(tmp, []byte(b.String()), 0644); err != nil {
		return err
	}
	if err := os.Rename(tmp, p); err != nil {
		_ = os.Remove(tmp)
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
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saveArtistsLocked(artists)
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
	list := readArtistsFile(p)
	for _, a := range list {
		if strings.EqualFold(a, name) {
			return fmt.Errorf("「%s」已在清单中", name)
		}
	}
	list = append(list, name)
	return s.saveArtistsLocked(list)
}

func (s *ArtistStore) RemoveArtist(name string) error {
	name = strings.TrimSpace(name)
	p := s.artistsPath()
	if p == "" || name == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	list := readArtistsFile(p)
	var next []string
	for _, a := range list {
		if !strings.EqualFold(a, name) {
			next = append(next, a)
		}
	}
	return s.saveArtistsLocked(next)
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

// EnsureWallpaper returns today's cached wallpaper unless force==true, in which case it
// generates a fresh wallpaper from the artist list (iTunes -> LRCLIB/Kugou/NetEase -> artwork).
func (s *ArtistStore) EnsureWallpaper(force bool, specificArtist string, timeout time.Duration) (string, *WallpaperMeta, string, error) {
	if timeout <= 0 {
		timeout = httpTimeout
	}
	s.LoadConfig()
	today := TodayDateStr()
	todayImg := filepath.Join(s.cacheDir, today+".jpg")
	todayMeta := filepath.Join(s.cacheDir, today+".json")

	if !force && specificArtist == "" && isValidImageFile(todayImg) {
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
		rem := time.Until(deadline)
		if rem < 2*time.Second {
			lastErr = fmt.Errorf("生成超时")
			break
		}
		meta, imgBytes, err := s.generateForArtist(artistQuery, today, rem)
		if err != nil {
			lastErr = err
			continue
		}

		if mkErr := os.MkdirAll(s.cacheDir, 0755); mkErr != nil {
			return "", nil, "创建缓存目录失败", mkErr
		}
		// Write metadata before image so concurrent daemon draws never pair a new cover with stale lyrics.
		if mb, mErr := json.MarshalIndent(meta, "", "  "); mErr == nil {
			tmpMeta := fmt.Sprintf("%s.%d.tmp", todayMeta, os.Getpid())
			if os.WriteFile(tmpMeta, mb, 0644) == nil {
				if os.Rename(tmpMeta, todayMeta) != nil {
					_ = os.Remove(tmpMeta)
				}
			}
		}
		tmpImg := fmt.Sprintf("%s.%d.tmp", todayImg, os.Getpid())
		if wErr := os.WriteFile(tmpImg, imgBytes, 0644); wErr != nil {
			return "", nil, "写入封面失败", wErr
		}
		if rErr := os.Rename(tmpImg, todayImg); rErr != nil {
			_ = os.Remove(tmpImg)
			return "", nil, "保存封面失败", rErr
		}

		s.mu.Lock()
		for i, a := range artists {
			if strings.EqualFold(a, artistQuery) {
				s.cfg.LastArtistIndex = i
				break
			}
		}
		if meta.TrackID > 0 {
			s.cfg.LastTrackID = meta.TrackID
		}
		s.cfg.LastFetchDate = today
		s.cfg.LastFetchStatus = fmt.Sprintf("%s - %s (%s)", meta.ArtistName, meta.TrackName, meta.LyricsSource)
		s.saveConfigLocked()
		s.mu.Unlock()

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
		if reDateJPG.MatchString(name) || strings.HasSuffix(name, ".json") || strings.HasSuffix(name, ".tmp") {
			_ = os.Remove(filepath.Join(s.cacheDir, name))
		}
	}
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

func ValidateArtistOnITunes(query string, timeout time.Duration) (string, int, error) {
	tracks, err := fetchITunesTopTracks(query, timeout)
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
	for _, v := range splitAliases(nc) {
		if v == nq {
			return 90
		}
	}
	for _, tok := range splitCollaborators(nc) {
		if tok == nq {
			return 75
		}
		for _, v := range splitAliases(tok) {
			if v == nq {
				return 72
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

func fetchITunesSearchSongs(query, country string, limit int, timeout time.Duration) ([]itunesTrack, error) {
	q := url.Values{}
	q.Set("term", query)
	q.Set("media", "music")
	q.Set("entity", "song")
	q.Set("country", country)
	q.Set("limit", fmt.Sprintf("%d", limit))
	b, err := httpGetPinned("https://itunes.apple.com/search?"+q.Encode(), []string{"itunes.apple.com"}, maxJSONBytes, timeout)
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

func fetchITunesSearchArtists(query, country string, timeout time.Duration) ([]itunesArtistEntity, error) {
	q := url.Values{}
	q.Set("term", query)
	q.Set("media", "music")
	q.Set("entity", "musicArtist")
	q.Set("country", country)
	q.Set("limit", "5")
	b, err := httpGetPinned("https://itunes.apple.com/search?"+q.Encode(), []string{"itunes.apple.com"}, maxJSONBytes, timeout)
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

func fetchITunesLookupSongs(artistID int64, country string, limit int, timeout time.Duration) ([]itunesTrack, error) {
	q := url.Values{}
	q.Set("id", fmt.Sprintf("%d", artistID))
	q.Set("entity", "song")
	q.Set("country", country)
	q.Set("limit", fmt.Sprintf("%d", limit))
	q.Set("sort", "popular")
	b, err := httpGetPinned("https://itunes.apple.com/lookup?"+q.Encode(), []string{"itunes.apple.com"}, maxJSONBytes, timeout)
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

func fetchITunesTopTracks(artistQuery string, timeout time.Duration) ([]itunesTrack, error) {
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
		rem := time.Until(deadline)
		if rem < time.Second {
			break
		}
		results, err := fetchITunesSearchSongs(cleanQuery, country, 25, minDuration(4*time.Second, rem))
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
			rem := time.Until(deadline)
			if rem < time.Second {
				break
			}
			if _, ok := cachedSearch[country]; !ok {
				continue
			}
			ares, err := fetchITunesSearchArtists(cleanQuery, country, minDuration(3*time.Second, rem))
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
				rem := time.Until(deadline)
				if rem < time.Second {
					break
				}
				if _, ok := cachedSearch[country]; !ok {
					continue
				}
				lres, err := fetchITunesLookupSongs(ent.ArtistID, country, 25, minDuration(4*time.Second, rem))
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
		rem := time.Until(deadline)
		if rem < time.Second {
			break
		}
		sres, err := fetchITunesSearchSongs(cleanQuery, country, 20, minDuration(4*time.Second, rem))
		if err != nil {
			lastErr = err
			continue
		}
		if tracks, canon, _ := filterArtistTracks(sres, cleanQuery, 0); len(tracks) > 0 {
			return finalizeITunesTracks(tracks, cleanQuery, canon), nil
		}
		rem = time.Until(deadline)
		if rem < time.Second {
			break
		}
		ares, err := fetchITunesSearchArtists(cleanQuery, country, minDuration(3*time.Second, rem))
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
			rem = time.Until(deadline)
			if rem < time.Second {
				break
			}
			lres, err := fetchITunesLookupSongs(entities[i].ArtistID, country, 25, minDuration(4*time.Second, rem))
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

func downloadArtwork(artworkURL100 string, timeout time.Duration) ([]byte, error) {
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
		rem := time.Until(deadline)
		if rem <= 200*time.Millisecond {
			if lastErr == nil {
				lastErr = fmt.Errorf("封面下载超时")
			}
			break
		}
		b, err := httpGetPinned(u, allowed, maxImageBytes, rem)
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

func (s *ArtistStore) generateForArtist(artistQuery, dateStr string, timeout time.Duration) (*WallpaperMeta, []byte, error) {
	deadline := time.Now().Add(timeout)

	tracks, err := fetchITunesTopTracks(artistQuery, minDuration(10*time.Second, time.Until(deadline)))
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
	artBytes, err := downloadArtwork(track.ArtworkURL100, minDuration(8*time.Second, time.Until(deadline)))
	if err != nil {
		return nil, nil, err
	}

	lyrics, src := fetchLyrics3Tier(track.ArtistName, track.TrackName, time.Until(deadline))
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
// 3-Tier Lyrics Engine:
//   - Chinese tracks: Kugou -> NetEase -> LRCLIB (prefers native Simplified Chinese)
//   - Western/Japanese tracks: LRCLIB -> Kugou -> NetEase
// ---------------------------------------------------------------------------

func containsHan(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}

func containsKana(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r) {
			return true
		}
	}
	return false
}

func fetchLyrics3Tier(artist, track string, timeout time.Duration) ([]string, string) {
	deadline := time.Now().Add(timeout)
	cleanTrack := cleanTrackTitle(track)

	type tier struct {
		name string
		fn   func(artist, track string, timeout time.Duration) string
	}
	var order []tier
	if !containsKana(artist) && !containsKana(cleanTrack) && (containsHan(artist) || containsHan(cleanTrack)) {
		order = []tier{
			{"kugou", fetchLyricsKugou},
			{"netease", fetchLyricsNetEase},
			{"lrclib", fetchLyricsLRCLIB},
		}
	} else {
		order = []tier{
			{"lrclib", fetchLyricsLRCLIB},
			{"kugou", fetchLyricsKugou},
			{"netease", fetchLyricsNetEase},
		}
	}

	for _, t := range order {
		rem := time.Until(deadline)
		if rem <= 1500*time.Millisecond {
			break
		}
		if raw := t.fn(artist, cleanTrack, minDuration(5*time.Second, rem)); raw != "" {
			if picked := selectBestLyrics(raw); len(picked) > 0 {
				return picked, t.name
			}
		}
	}

	return nil, "fallback"
}

func fetchLyricsLRCLIB(artist, track string, timeout time.Duration) string {
	q := url.Values{}
	q.Set("track_name", track)
	q.Set("artist_name", artist)
	b, err := httpGetPinned("https://lrclib.net/api/search?"+q.Encode(), []string{"lrclib.net"}, maxJSONBytes, timeout)
	if err != nil {
		return ""
	}
	var items []struct {
		SyncedLyrics string `json:"syncedLyrics"`
		PlainLyrics  string `json:"plainLyrics"`
		Instrumental bool   `json:"instrumental"`
	}
	if err := json.Unmarshal(b, &items); err != nil {
		return ""
	}
	for _, it := range items {
		if it.Instrumental {
			continue
		}
		if strings.TrimSpace(it.SyncedLyrics) != "" {
			return it.SyncedLyrics
		}
		if strings.TrimSpace(it.PlainLyrics) != "" {
			return it.PlainLyrics
		}
	}
	return ""
}

func fetchLyricsKugou(artist, track string, timeout time.Duration) string {
	deadline := time.Now().Add(timeout)
	q := url.Values{}
	q.Set("ver", "1")
	q.Set("man", "yes")
	q.Set("client", "mobi")
	q.Set("keyword", artist+" - "+track)
	b, err := httpGetPinned("https://krcs.kugou.com/search?"+q.Encode(), []string{"krcs.kugou.com", "lyrics.kugou.com"}, maxJSONBytes, minDuration(3*time.Second, time.Until(deadline)))
	if err != nil {
		return ""
	}
	var searchResp struct {
		Candidates []struct {
			ID        string `json:"id"`
			AccessKey string `json:"accesskey"`
		} `json:"candidates"`
	}
	if err := json.Unmarshal(b, &searchResp); err != nil || len(searchResp.Candidates) == 0 {
		return ""
	}
	for i := 0; i < len(searchResp.Candidates) && i < 3; i++ {
		c := searchResp.Candidates[i]
		if c.ID == "" || c.AccessKey == "" {
			continue
		}
		dq := url.Values{}
		dq.Set("ver", "1")
		dq.Set("client", "pc")
		dq.Set("id", c.ID)
		dq.Set("accesskey", c.AccessKey)
		dq.Set("fmt", "lrc")
		dq.Set("charset", "utf8")
		db, err := httpGetPinned("https://lyrics.kugou.com/download?"+dq.Encode(), []string{"lyrics.kugou.com"}, maxJSONBytes, minDuration(3*time.Second, time.Until(deadline)))
		if err != nil {
			continue
		}
		var dlResp struct {
			Content string `json:"content"`
		}
		if err := json.Unmarshal(db, &dlResp); err != nil || dlResp.Content == "" {
			continue
		}
		decoded, err := base64.StdEncoding.DecodeString(dlResp.Content)
		if err == nil && len(decoded) > 20 {
			return string(decoded)
		}
	}
	return ""
}

func fetchLyricsNetEase(artist, track string, timeout time.Duration) string {
	deadline := time.Now().Add(timeout)
	q := url.Values{}
	q.Set("s", artist+" "+track)
	q.Set("type", "1")
	q.Set("limit", "5")
	b, err := httpGetPinned("https://music.163.com/api/search/get/web?"+q.Encode(), []string{"music.163.com", "music.netease.com"}, maxJSONBytes, minDuration(3*time.Second, time.Until(deadline)))
	if err != nil {
		return ""
	}
	var sr struct {
		Result struct {
			Songs []struct {
				ID int64 `json:"id"`
			} `json:"songs"`
		} `json:"result"`
	}
	if err := json.Unmarshal(b, &sr); err != nil || len(sr.Result.Songs) == 0 {
		return ""
	}
	for i := 0; i < len(sr.Result.Songs) && i < 3; i++ {
		u := fmt.Sprintf("https://music.163.com/api/song/lyric?id=%d&lv=1&tv=-1", sr.Result.Songs[i].ID)
		lb, err := httpGetPinned(u, []string{"music.163.com", "music.netease.com"}, maxJSONBytes, minDuration(3*time.Second, time.Until(deadline)))
		if err != nil {
			continue
		}
		var lr struct {
			LRC struct {
				Lyric string `json:"lyric"`
			} `json:"lrc"`
		}
		if err := json.Unmarshal(lb, &lr); err == nil && len(strings.TrimSpace(lr.LRC.Lyric)) > 20 {
			return lr.LRC.Lyric
		}
	}
	return ""
}

// ---------------------------------------------------------------------------
// LRC Parser & Chorus / Golden-Quote Selector
// ---------------------------------------------------------------------------

type lyricLine struct {
	text string
	norm string
}

func selectBestLyrics(raw string) []string {
	lines := parseLyricLines(raw)
	if len(lines) == 0 {
		return nil
	}
	if len(lines) <= 3 {
		out := make([]string, len(lines))
		for i, l := range lines {
			out[i] = l.text
		}
		return out
	}

	freq := map[string]int{}
	for _, l := range lines {
		freq[l.norm]++
	}

	type window struct {
		lines []string
		score float64
	}
	var cands []window
	n := len(lines)

	for winLen := 2; winLen <= 3; winLen++ {
		for i := 0; i+winLen <= n; i++ {
			pos := float64(i) / float64(n)
			var score float64
			if pos >= 0.25 && pos <= 0.78 {
				score += 2.5
			} else if pos < 0.08 || pos > 0.92 {
				score -= 2.0
			}

			var block []string
			seenInBlock := map[string]bool{}
			valid := true
			for k := 0; k < winLen; k++ {
				ln := lines[i+k]
				if seenInBlock[ln.norm] {
					score -= 1.5
				}
				seenInBlock[ln.norm] = true
				rc := utf8.RuneCountInString(ln.text)
				if rc < 4 || rc > 48 {
					valid = false
					break
				}
				if rc >= 8 && rc <= 24 {
					score += 2.0
				} else {
					score += 0.8
				}
				if freq[ln.norm] >= 2 {
					score += 3.0
				}
				if isFillerLine(ln.norm) {
					score -= 4.0
				}
				block = append(block, ln.text)
			}
			if !valid {
				continue
			}
			cands = append(cands, window{lines: block, score: score})
		}
	}

	if len(cands) == 0 {
		end := minInt(3, len(lines))
		out := make([]string, end)
		for i := 0; i < end; i++ {
			out[i] = lines[i].text
		}
		return out
	}
	sort.SliceStable(cands, func(i, j int) bool { return cands[i].score > cands[j].score })
	top := minInt(3, len(cands))
	pick := rand.Intn(top)
	return cands[pick].lines
}

func parseLyricLines(raw string) []lyricLine {
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	raw = strings.ReplaceAll(raw, "\r", "\n")
	var out []lyricLine
	for _, line := range strings.Split(raw, "\n") {
		s := strings.TrimSpace(line)
		if s == "" || strings.HasPrefix(s, "{") {
			continue
		}
		s = reLRCTime.ReplaceAllString(s, "")
		s = reLRCMeta.ReplaceAllString(s, "")
		s = reInlineTag.ReplaceAllString(s, "")
		s = strings.TrimSpace(s)
		if s == "" || isCreditLine(s) {
			continue
		}
		norm := normalizeLyric(s)
		if norm == "" {
			continue
		}
		out = append(out, lyricLine{text: s, norm: norm})
	}
	return out
}

func isCreditLine(s string) bool {
	credits := []string{"作词", "作曲", "编曲", "制作人", "混音", "母带", "录音", "吉他", "贝斯", "鼓手", "和声", "监制", "出品", "发行", "词：", "曲：", "词:", "曲:", "Lyricist", "Composer", "Producer", "Arranged"}
	for _, kw := range credits {
		if strings.Contains(s, kw) {
			return true
		}
	}
	return false
}

func isFillerLine(norm string) bool {
	fillers := []string{"oh", "yeah", "la la", "na na", "woo", "uh", "ha ha", "啦啦", "哦哦"}
	for _, f := range fillers {
		if norm == f || strings.HasPrefix(norm, f+" "+f) {
			return true
		}
	}
	return false
}

func normalizeLyric(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsSpace(r) {
			b.WriteRune(r)
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

func cleanTrackTitle(s string) string {
	// Strip parenthetical/bracketed suffixes iteratively to handle nested parens
	for i := 0; i < 3; i++ {
		next := reParens.ReplaceAllString(s, "")
		if next == s {
			break
		}
		s = next
	}
	if idx := strings.Index(s, " - "); idx > 0 {
		s = s[:idx]
	}
	s = strings.TrimSpace(s)
	// Clean any stray unmatched closing bracket/paren left by malformed metadata
	if strings.HasSuffix(s, ")") && !strings.Contains(s, "(") {
		s = strings.TrimSpace(strings.TrimSuffix(s, ")"))
	}
	return s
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

func httpGetPinned(rawURL string, allowedHosts []string, maxBytes int64, timeout time.Duration) ([]byte, error) {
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
				if len(allowedHosts) > 0 && !hostMatches(req.URL.Hostname(), allowedHosts) {
					return fmt.Errorf("blocked redirect to %s", req.URL.Hostname())
				}
				return nil
			},
		}
		req, err := http.NewRequest(http.MethodGet, rawURL, nil)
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

	data, err := doReq(false)
	if err != nil && (strings.Contains(err.Error(), "x509:") || strings.Contains(err.Error(), "certificate")) {
		data, err = doReq(true)
	}
	return data, err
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
