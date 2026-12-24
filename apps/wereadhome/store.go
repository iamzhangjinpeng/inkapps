package main

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Lockscreen template styles.
const (
	TplOneAuto    = "one_auto"
	TplOneHeatmap = "one_heatmap"
	TplOneBar     = "one_bar"
	TplOneClock   = "one_clock"
	TplOneAuthor  = "one_author"
	TplDataPoster = "data_poster"
	TplBookCover  = "book_cover"
)

// Frame styles (matching onepage visual language).
const (
	FramePoster     = "poster"
	FrameCard       = "card"
	FrameFullscreen = "fullscreen"

	CornerRound  = "round"
	CornerSquare = "square"

	ContrastHigh    = "high"
	ContrastClassic = "classic"
)

// Quote refresh & source modes.
const (
	QuoteRefreshDaily  = "daily"
	QuoteRefreshRandom = "random"

	QuoteSourceAll     = "all"
	QuoteSourceThought = "thought"
	QuoteSourceSummary = "summary"
)

const (
	defaultSyncTTL   = 2 * time.Hour
	maxNotebookSync  = 12
	minQuoteRunes    = 14
	maxQuoteRunes    = 110
	maxCachedQuotes  = 120
	coverCacheSubdir = "covers"
)

// AppConfig holds user settings and the local WeRead Skill API Key.
type AppConfig struct {
	APIKey        string `json:"api_key"`
	Template      string `json:"template"`
	Frame         string `json:"frame"`
	Corner        string `json:"corner"`
	Contrast      string `json:"contrast"`
	LockMode      string `json:"lock_mode"`     // weekly / monthly / annually / overall
	QuoteRefresh  string `json:"quote_refresh"` // daily / random
	QuoteSource   string `json:"quote_source"`  // all / thought / summary
	PinnedQuoteID string `json:"pinned_quote_id,omitempty"`
	SleepSeq      int    `json:"sleep_seq"`
	LastSyncAt    int64  `json:"last_sync_at"`
}

func defaultConfig() AppConfig {
	return AppConfig{
		Template:     TplOneAuto,
		Frame:        FramePoster,
		Corner:       CornerRound,
		Contrast:     ContrastHigh,
		LockMode:     ModeMonthly,
		QuoteRefresh: QuoteRefreshDaily,
		QuoteSource:  QuoteSourceAll,
	}
}

func (c *AppConfig) normalize() {
	switch c.Template {
	case TplOneAuto, TplOneHeatmap, TplOneBar, TplOneClock, TplOneAuthor, TplDataPoster, TplBookCover:
	default:
		c.Template = TplOneAuto
	}
	switch c.Frame {
	case FramePoster, FrameCard, FrameFullscreen:
	default:
		c.Frame = FramePoster
	}
	if c.Corner != CornerSquare {
		c.Corner = CornerRound
	}
	if c.Contrast != ContrastClassic {
		c.Contrast = ContrastHigh
	}
	switch c.LockMode {
	case ModeWeekly, ModeMonthly, ModeAnnually, ModeOverall:
	default:
		c.LockMode = ModeMonthly
	}
	if c.QuoteRefresh != QuoteRefreshRandom {
		c.QuoteRefresh = QuoteRefreshDaily
	}
	switch c.QuoteSource {
	case QuoteSourceAll, QuoteSourceThought, QuoteSourceSummary:
	default:
		c.QuoteSource = QuoteSourceAll
	}
}

// QuoteEntry represents a single curated personal highlight or thought for Kindle display.
type QuoteEntry struct {
	ID         string `json:"id"`
	BookID     string `json:"book_id"`
	BookTitle  string `json:"book_title"`
	Author     string `json:"author"`
	Text       string `json:"text"`
	Thought    string `json:"thought,omitempty"`
	Kind       string `json:"kind"` // "highlight" or "thought"
	CreateTime int64  `json:"create_time"`
}

// QuoteCache stores incrementally fetched quotes and notebook summary metadata.
type QuoteCache struct {
	TotalBookCount int              `json:"total_book_count"`
	TotalNoteCount int              `json:"total_note_count"`
	BookSortMap    map[string]int64 `json:"book_sort_map"`
	Quotes         []QuoteEntry     `json:"quotes"`
	UpdatedAt      int64            `json:"updated_at"`
}

// WeReadStore manages local configuration, cached reading stats, quotes, and cover thumbnails.
type WeReadStore struct {
	mu     sync.RWMutex
	dir    string
	cfg    AppConfig
	stats  map[string]*ReadDataDetail // key: mode or mode_baseTime
	qcache QuoteCache
	client *GatewayClient
}

func NewWeReadStore(dir string) *WeReadStore {
	s := &WeReadStore{
		dir:   dir,
		cfg:   defaultConfig(),
		stats: make(map[string]*ReadDataDetail),
		qcache: QuoteCache{
			BookSortMap: make(map[string]int64),
		},
		client: NewGatewayClient(httpTimeout),
	}
	if dir != "" {
		_ = os.MkdirAll(filepath.Join(dir, coverCacheSubdir), 0755)
		s.loadAll()
	}
	return s
}

func (s *WeReadStore) SetClient(c *GatewayClient) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c != nil {
		s.client = c
	}
}

// ValidateAPIKey validates a candidate API Key using the store's configured GatewayClient safely.
func (s *WeReadStore) ValidateAPIKey(ctx context.Context, key string) (*ReadDataDetail, error) {
	s.mu.RLock()
	client := s.client
	s.mu.RUnlock()
	return client.ValidateAPIKey(ctx, key)
}

// Reload refreshes config.json, cached period stats, and quotes_cache.json from disk.
// Used by the long-running screensaver daemon before each lockscreen render so edits
// made in the interactive UI take effect immediately without overwriting user settings.
func (s *WeReadStore) Reload() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.dir == "" {
		return
	}
	s.loadAll()
}

func (s *WeReadStore) configPath() string {
	return filepath.Join(s.dir, "config.json")
}

func (s *WeReadStore) statCachePath(mode string, baseTime int64) string {
	if baseTime > 0 && mode != ModeOverall {
		return filepath.Join(s.dir, fmt.Sprintf("stat_%s_%d.json", mode, baseTime))
	}
	return filepath.Join(s.dir, fmt.Sprintf("stat_%s.json", mode))
}

func (s *WeReadStore) quotesCachePath() string {
	return filepath.Join(s.dir, "quotes_cache.json")
}

func (s *WeReadStore) loadAll() {
	if data, err := os.ReadFile(s.configPath()); err == nil {
		var cfg AppConfig
		if json.Unmarshal(data, &cfg) == nil {
			cfg.normalize()
			s.cfg = cfg
		}
	}
	// Also allow WEREAD_API_KEY env fallback if config has none.
	if s.cfg.APIKey == "" {
		if envKey := strings.TrimSpace(os.Getenv("WEREAD_API_KEY")); envKey != "" {
			s.cfg.APIKey = envKey
		}
	}
	for _, m := range []string{ModeWeekly, ModeMonthly, ModeAnnually, ModeOverall} {
		if data, err := os.ReadFile(s.statCachePath(m, 0)); err == nil {
			var d ReadDataDetail
			if json.Unmarshal(data, &d) == nil {
				s.stats[statKey(m, 0)] = &d
			}
		}
	}
	if data, err := os.ReadFile(s.quotesCachePath()); err == nil {
		var qc QuoteCache
		if json.Unmarshal(data, &qc) == nil {
			if qc.BookSortMap == nil {
				qc.BookSortMap = make(map[string]int64)
			}
			s.qcache = qc
		}
	}
}

func statKey(mode string, baseTime int64) string {
	if baseTime > 0 && mode != ModeOverall {
		return fmt.Sprintf("%s:%d", mode, baseTime)
	}
	return mode
}

func writeJSONAtomic(path string, v any, perm os.FileMode) error {
	if path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, perm); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (s *WeReadStore) saveConfigLocked() error {
	if s.dir == "" {
		return nil
	}
	// Strictly 0600 because config.json holds the user's personal API Key.
	return writeJSONAtomic(s.configPath(), s.cfg, 0600)
}

func (s *WeReadStore) Config() AppConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg
}

func (s *WeReadStore) HasAPIKey() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return strings.TrimSpace(s.cfg.APIKey) != ""
}

func (s *WeReadStore) MaskedAPIKey() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	k := strings.TrimSpace(s.cfg.APIKey)
	if k == "" {
		return ""
	}
	if len(k) <= 10 {
		return k[:minInt(4, len(k))] + "****"
	}
	return k[:6] + "••••" + k[len(k)-4:]
}

func (s *WeReadStore) UpdateConfig(fn func(*AppConfig)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn(&s.cfg)
	s.cfg.normalize()
	return s.saveConfigLocked()
}

func (s *WeReadStore) SetAPIKey(key string) error {
	return s.UpdateConfig(func(c *AppConfig) {
		c.APIKey = strings.TrimSpace(key)
	})
}

// ClearCredentialsAndCache wipes the API Key and all cached personal data from disk.
func (s *WeReadStore) ClearCredentialsAndCache() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg.APIKey = ""
	s.cfg.PinnedQuoteID = ""
	s.cfg.LastSyncAt = 0
	s.stats = make(map[string]*ReadDataDetail)
	s.qcache = QuoteCache{BookSortMap: make(map[string]int64)}
	if s.dir != "" {
		matches, _ := filepath.Glob(filepath.Join(s.dir, "stat_*.json"))
		for _, m := range matches {
			_ = os.Remove(m)
		}
		_ = os.Remove(s.quotesCachePath())
		_ = os.RemoveAll(filepath.Join(s.dir, coverCacheSubdir))
		_ = os.MkdirAll(filepath.Join(s.dir, coverCacheSubdir), 0755)
		return s.saveConfigLocked()
	}
	return nil
}

func (s *WeReadStore) GetStat(mode string, baseTime int64) *ReadDataDetail {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if d, ok := s.stats[statKey(mode, baseTime)]; ok {
		return d
	}
	if s.dir != "" && baseTime > 0 {
		if data, err := os.ReadFile(s.statCachePath(mode, baseTime)); err == nil {
			var d ReadDataDetail
			if json.Unmarshal(data, &d) == nil {
				return &d
			}
		}
	}
	return nil
}

func (s *WeReadStore) PutStat(mode string, baseTime int64, d *ReadDataDetail) {
	if d == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stats[statKey(mode, baseTime)] = d
	if s.dir != "" {
		_ = writeJSONAtomic(s.statCachePath(mode, baseTime), d, 0600)
	}
}

func (s *WeReadStore) QuoteSummary() (books int, notes int, quotes []QuoteEntry) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	cp := make([]QuoteEntry, len(s.qcache.Quotes))
	copy(cp, s.qcache.Quotes)
	return s.qcache.TotalBookCount, s.qcache.TotalNoteCount, cp
}

// SyncAll fetches active reading statistics and incrementally refreshes personal highlights.
func (s *WeReadStore) SyncAll(ctx context.Context, force bool) (string, error) {
	s.mu.RLock()
	apiKey := strings.TrimSpace(s.cfg.APIKey)
	lastSync := s.cfg.LastSyncAt
	lockMode := s.cfg.LockMode
	client := s.client
	s.mu.RUnlock()

	if apiKey == "" {
		return "请先在菜单中扫码配置微信读书 API Key", fmt.Errorf("missing api key")
	}
	if !force && lastSync > 0 && time.Since(time.Unix(lastSync, 0)) < defaultSyncTTL {
		return "已是最新缓存", nil
	}

	// Prioritize active lockMode and annually first so short-timeout daemon syncs
	// always refresh the primary lockscreen charts even on slow Wi-Fi.
	ordered := []string{lockMode, ModeAnnually, ModeMonthly, ModeWeekly, ModeOverall}
	seen := make(map[string]bool, len(ordered))
	var modes []string
	for _, m := range ordered {
		if m == "" || seen[m] {
			continue
		}
		seen[m] = true
		modes = append(modes, m)
	}

	var firstErr error
	synced := 0
	for _, m := range modes {
		if ctx.Err() != nil {
			break
		}
		d, err := client.FetchReadData(ctx, apiKey, m, 0)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			// Stop early if auth failed.
			var apiErr *APIError
			if isAuthError(err, &apiErr) {
				return apiErr.Error(), err
			}
			continue
		}
		s.PutStat(m, 0, d)
		synced++
		// Cache top book cover for the active lockscreen period.
		if len(d.ReadLongest) > 0 && m == lockMode {
			s.ensureCoverCached(ctx, client, d.ReadLongest[0])
		}
	}

	// Incrementally sync personal highlights & thoughts from top updated notebooks.
	if synced > 0 {
		if ctx.Err() == nil {
			_ = s.syncQuotesIncremental(ctx, client, apiKey)
		}
		_ = s.UpdateConfig(func(c *AppConfig) {
			c.LastSyncAt = time.Now().Unix()
		})
		return fmt.Sprintf("同步完成（%s）", time.Now().Format("15:04")), nil
	}
	if firstErr != nil {
		return "同步失败：" + firstErr.Error(), firstErr
	}
	return "暂无新数据", nil
}

// SyncPeriod fetches a specific mode + baseTime on demand (e.g., historical week/month/year).
func (s *WeReadStore) SyncPeriod(ctx context.Context, mode string, baseTime int64) (*ReadDataDetail, error) {
	s.mu.RLock()
	apiKey := strings.TrimSpace(s.cfg.APIKey)
	client := s.client
	s.mu.RUnlock()
	if apiKey == "" {
		return nil, fmt.Errorf("未配置微信读书 API Key")
	}
	d, err := client.FetchReadData(ctx, apiKey, mode, baseTime)
	if err != nil {
		return nil, err
	}
	s.PutStat(mode, baseTime, d)
	return d, nil
}

func isAuthError(err error, target **APIError) bool {
	var ae *APIError
	if errors.As(err, &ae) {
		*target = ae
		return ae.Code == -2010 || ae.Code == -2012 || ae.Code == 401
	}
	return false
}

func (s *WeReadStore) syncQuotesIncremental(ctx context.Context, client *GatewayClient, apiKey string) error {
	nb, err := client.FetchNotebooks(ctx, apiKey, maxNotebookSync, 0)
	if err != nil {
		return err
	}

	s.mu.RLock()
	oldSort := make(map[string]int64, len(s.qcache.BookSortMap))
	for k, v := range s.qcache.BookSortMap {
		oldSort[k] = v
	}
	existingByBook := make(map[string][]QuoteEntry)
	for _, q := range s.qcache.Quotes {
		existingByBook[q.BookID] = append(existingByBook[q.BookID], q)
	}
	s.mu.RUnlock()

	newSort := make(map[string]int64, len(nb.Books))
	var merged []QuoteEntry

	for _, b := range nb.Books {
		if ctx.Err() != nil {
			break
		}
		if b.BookID == "" {
			continue
		}
		newSort[b.BookID] = b.Sort
		// Reuse cached quotes if book's notebook sort timestamp hasn't changed.
		if prev, ok := oldSort[b.BookID]; ok && prev == b.Sort && len(existingByBook[b.BookID]) > 0 {
			merged = append(merged, existingByBook[b.BookID]...)
			continue
		}
		var bookQuotes []QuoteEntry
		if b.NoteCount > 0 {
			if bm, err := client.FetchBookmarks(ctx, apiKey, b.BookID); err == nil {
				for _, item := range bm.Updated {
					txt := cleanQuoteText(item.MarkText)
					if !isGoodQuoteLength(txt) {
						continue
					}
					bookQuotes = append(bookQuotes, QuoteEntry{
						ID:         "bm:" + item.BookmarkID,
						BookID:     b.BookID,
						BookTitle:  b.Book.Title,
						Author:     b.Book.Author,
						Text:       txt,
						Kind:       "highlight",
						CreateTime: item.CreateTime,
					})
				}
			}
		}
		if b.ReviewCount > 0 {
			if rv, err := client.FetchMineReviews(ctx, apiKey, b.BookID, 15); err == nil {
				for _, wrap := range rv.Reviews {
					r := wrap.Review
					content := cleanQuoteText(r.Content)
					abstract := cleanQuoteText(r.Abstract)
					text := content
					thought := ""
					if abstract != "" && isGoodQuoteLength(abstract) {
						text = abstract
						thought = content
					}
					if !isGoodQuoteLength(text) {
						continue
					}
					bookQuotes = append(bookQuotes, QuoteEntry{
						ID:         "rv:" + r.ReviewID,
						BookID:     b.BookID,
						BookTitle:  b.Book.Title,
						Author:     b.Book.Author,
						Text:       text,
						Thought:    thought,
						Kind:       "thought",
						CreateTime: r.CreateTime,
					})
				}
			}
		}
		merged = append(merged, bookQuotes...)
	}

	merged = deduplicateAndLimitQuotes(merged, maxCachedQuotes)

	s.mu.Lock()
	s.qcache = QuoteCache{
		TotalBookCount: nb.TotalBookCount,
		TotalNoteCount: nb.TotalNoteCount,
		BookSortMap:    newSort,
		Quotes:         merged,
		UpdatedAt:      time.Now().Unix(),
	}
	if s.dir != "" {
		_ = writeJSONAtomic(s.quotesCachePath(), s.qcache, 0600)
	}
	s.mu.Unlock()
	return nil
}

func cleanQuoteText(s string) string {
	s = strings.TrimSpace(s)
	s = strings.ReplaceAll(s, "\r\n", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	fields := strings.Fields(s)
	return strings.Join(fields, " ")
}

func isGoodQuoteLength(s string) bool {
	n := utf8.RuneCountInString(s)
	return n >= minQuoteRunes && n <= maxQuoteRunes
}

func deduplicateAndLimitQuotes(in []QuoteEntry, limit int) []QuoteEntry {
	seen := make(map[string]struct{}, len(in))
	var out []QuoteEntry
	for _, q := range in {
		key := q.ID
		if key == "" {
			key = q.Text
		}
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, q)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].CreateTime > out[j].CreateTime
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

// SelectQuote chooses a quote according to config (pinned / daily / random / source filter).
func (s *WeReadStore) SelectQuote(now time.Time, seq int) *QuoteEntry {
	s.mu.RLock()
	cfg := s.cfg
	all := s.qcache.Quotes
	s.mu.RUnlock()

	if cfg.QuoteSource == QuoteSourceSummary || len(all) == 0 {
		return nil
	}
	var pool []QuoteEntry
	for _, q := range all {
		if cfg.PinnedQuoteID != "" && q.ID == cfg.PinnedQuoteID {
			cp := q
			return &cp
		}
		if cfg.QuoteSource == QuoteSourceThought && q.Kind != "thought" {
			continue
		}
		pool = append(pool, q)
	}
	if len(pool) == 0 {
		pool = all
	}
	var idx int
	if cfg.QuoteRefresh == QuoteRefreshRandom {
		if seq < 0 {
			seq = 0
		}
		idx = seq % len(pool)
	} else {
		// Deterministic daily pick based on YYYYMMDD.
		h := sha256.Sum256([]byte(now.Format("20060102") + ":wereadhome"))
		idx = int(binary.BigEndian.Uint64(h[:8]) % uint64(len(pool)))
	}
	cp := pool[idx]
	return &cp
}

// ResolveOneChartVariant resolves TplOneAuto into one of the four ONE-style chart variants.
func ResolveOneChartVariant(tpl, quoteRefresh string, now time.Time, seq int) string {
	switch tpl {
	case TplOneHeatmap, TplOneBar, TplOneClock, TplOneAuthor:
		return tpl
	case TplOneAuto:
		variants := []string{TplOneHeatmap, TplOneBar, TplOneClock, TplOneAuthor}
		if quoteRefresh == QuoteRefreshRandom {
			if seq < 0 {
				seq = 0
			}
			return variants[seq%len(variants)]
		}
		return variants[now.YearDay()%len(variants)]
	default:
		return TplOneHeatmap
	}
}

// NextSleepSeq increments and persists the sleep counter used for per-sleep rotation.
func (s *WeReadStore) NextSleepSeq() int {
	var next int
	_ = s.UpdateConfig(func(c *AppConfig) {
		c.SleepSeq++
		next = c.SleepSeq
	})
	return next
}

func (s *WeReadStore) ensureCoverCached(ctx context.Context, client *GatewayClient, item ReadLongestItem) {
	if s.dir == "" || item.BookID() == "" || item.CoverURL() == "" {
		return
	}
	dst := s.coverFilePath(item.BookID())
	if _, err := os.Stat(dst); err == nil {
		return
	}
	img, err := client.DownloadCover(ctx, item.CoverURL())
	if err != nil {
		return
	}
	f, err := os.Create(dst + ".tmp")
	if err != nil {
		return
	}
	if err := png.Encode(f, img); err != nil {
		f.Close()
		_ = os.Remove(dst + ".tmp")
		return
	}
	f.Close()
	_ = os.Rename(dst+".tmp", dst)
}

func (s *WeReadStore) coverFilePath(bookID string) string {
	safe := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			return r
		}
		return '_'
	}, bookID)
	return filepath.Join(s.dir, coverCacheSubdir, safe+".png")
}

func (s *WeReadStore) LoadBookCover(bookID string) image.Image {
	if s.dir == "" || bookID == "" {
		return nil
	}
	f, err := os.Open(s.coverFilePath(bookID))
	if err != nil {
		return nil
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	if err != nil {
		return nil
	}
	return img
}

// --- Pure helpers for formatting & analytics ---

// FormatDurationCN formats seconds into "X小时Y分钟" or "Y分钟".
func FormatDurationCN(sec int64) string {
	if sec <= 0 {
		return "0分钟"
	}
	mins := sec / 60
	if mins == 0 {
		return "1分钟"
	}
	h := mins / 60
	m := mins % 60
	if h == 0 {
		return fmt.Sprintf("%d分钟", m)
	}
	if m == 0 {
		return fmt.Sprintf("%d小时", h)
	}
	return fmt.Sprintf("%d小时%d分", h, m)
}

// FormatDurationShort formats seconds into compact "32h 15m" or "45m".
func FormatDurationShort(sec int64) string {
	if sec <= 0 {
		return "0m"
	}
	mins := sec / 60
	if mins == 0 {
		return "1m"
	}
	h := mins / 60
	m := mins % 60
	if h == 0 {
		return fmt.Sprintf("%dm", m)
	}
	if m == 0 {
		return fmt.Sprintf("%dh", h)
	}
	return fmt.Sprintf("%dh %dm", h, m)
}

// NormalizePreferTime24 converts official preferTime (which starts at 06:00 through next-day 05:00)
// into standard 00:00..23:00 hour-indexed array (seconds).
func NormalizePreferTime24(raw []int64) [24]int64 {
	var out [24]int64
	if len(raw) < 24 {
		return out
	}
	for i := 0; i < 24; i++ {
		hour := (6 + i) % 24
		if raw[i] > 0 {
			out[hour] = raw[i]
		}
	}
	return out
}

// PeakReadingWindow finds the highest-activity 2-hour window from normalized 00..23 data.
func PeakReadingWindow(hours [24]int64) (startHour, endHour int, peakSec int64) {
	bestSum := int64(-1)
	bestH := 21
	for h := 0; h < 24; h++ {
		sum := hours[h] + hours[(h+1)%24]
		if sum > bestSum {
			bestSum = sum
			bestH = h
		}
	}
	if bestSum <= 0 {
		return 0, 0, 0
	}
	return bestH, (bestH + 2) % 24, bestSum
}

// ComputeStreaks calculates (currentStreak, longestStreak) in days from dailyReadTimes (threshold >= 60s).
func ComputeStreaks(daily map[string]int64, today time.Time) (current int, longest int) {
	if len(daily) == 0 {
		return 0, 0
	}
	loc := today.Location()
	active := make(map[string]bool, len(daily))
	var days []time.Time
	for k, sec := range daily {
		if sec < 60 {
			continue
		}
		ts, err := strconv.ParseInt(k, 10, 64)
		if err != nil {
			continue
		}
		d := time.Unix(ts, 0).In(loc)
		key := d.Format("2006-01-02")
		if !active[key] {
			active[key] = true
			days = append(days, time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, loc))
		}
	}
	if len(days) == 0 {
		return 0, 0
	}
	sort.Slice(days, func(i, j int) bool { return days[i].Before(days[j]) })

	run := 1
	longest = 1
	for i := 1; i < len(days); i++ {
		diff := int(days[i].Sub(days[i-1]).Hours() / 24)
		if diff == 1 {
			run++
			if run > longest {
				longest = run
			}
		} else if diff > 1 {
			run = 1
		}
	}

	// Current streak: count backwards from today (or yesterday if today not yet read).
	cur := time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, loc)
	if !active[cur.Format("2006-01-02")] {
		cur = cur.AddDate(0, 0, -1)
	}
	for active[cur.Format("2006-01-02")] {
		current++
		cur = cur.AddDate(0, 0, -1)
	}
	return current, longest
}

// BuildFallbackSummary creates a clean Chinese reading summary when no quote is available.
func BuildFallbackSummary(d *ReadDataDetail, mode string) string {
	if d == nil {
		return "连接微信读书官方 Skill API Key，即可在墨水屏上查看你的年度热力图、阅读节律与个人划线。"
	}
	label := ModeLabelCN(mode)
	parts := []string{
		fmt.Sprintf("%s累计阅读 %s", label, FormatDurationCN(d.TotalReadTime)),
		fmt.Sprintf("有效阅读 %d 天", d.ReadDays),
	}
	if d.Compare != nil {
		pct := int(*d.Compare * 100)
		if pct > 0 {
			parts = append(parts, fmt.Sprintf("较上期增长 %d%%", pct))
		} else if pct < 0 {
			parts = append(parts, fmt.Sprintf("较上期变化 %d%%", pct))
		}
	}
	if len(d.ReadLongest) > 0 {
		parts = append(parts, fmt.Sprintf("最常读《%s》", d.ReadLongest[0].DisplayTitle()))
	}
	return strings.Join(parts, "，") + "。"
}

func ModeLabelCN(mode string) string {
	switch mode {
	case ModeWeekly:
		return "本周"
	case ModeMonthly:
		return "本月"
	case ModeAnnually:
		return "本年"
	case ModeOverall:
		return "总计"
	default:
		return "本月"
	}
}
