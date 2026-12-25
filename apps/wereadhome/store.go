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

	"github.com/iamzhangjinpeng/inkapps/pkg/fsutil"
	"github.com/iamzhangjinpeng/inkapps/pkg/screensaver"
)

// WeRead API timestamps (readTimes, dailyReadTimes, baseTime) use China Standard Time (UTC+8).
var beijingLoc = time.FixedZone("CST", 8*3600)

// Lockscreen content types (what data to show), independent from presentation mode.
const (
	ContentAuto      = "auto"
	ContentHeatmap   = "heatmap"
	ContentBar       = "bar"
	ContentClock     = "clock"
	ContentAuthor    = "author"
	ContentBookCloud = "book_cloud"
	ContentBookshelf = "bookshelf"
	ContentOverview  = "overview"
	ContentCover     = "cover"
)

// Lockscreen presentation modes (how the selected content is laid out).
const (
	DisplayFullscreen    = "fullscreen"
	DisplayOneFullscreen = "one_fullscreen"
	DisplayOneCard       = "one_card"
)

// Legacy template identifiers kept only for migrating existing config.json files.
const (
	TplOneAuto         = "one_auto"
	TplOneHeatmap      = "one_heatmap"
	TplOneBar          = "one_bar"
	TplOneClock        = "one_clock"
	TplOneAuthor       = "one_author"
	TplOneBookshelf    = "one_bookshelf"
	TplBookshelfPoster = "bookshelf_poster"
	TplDataPoster      = "data_poster"
	TplBookCover       = "book_cover"
)

// Bookshelf data sources (both strictly via official WeRead Skill read-only endpoints).
const (
	ShelfSourceMine      = "shelf"     // /shelf/sync (personal bookshelf)
	ShelfSourceRecommend = "recommend" // /book/recommend (personalized recommendations)
)

// Book cloud data sources (all strictly via official WeRead Skill read-only endpoints).
const (
	BookCloudSourcePeriod    = "period"    // /readdata/detail ReadLongest (period reading duration)
	BookCloudSourceShelf     = "shelf"     // /shelf/sync (personal bookshelf)
	BookCloudSourceRecommend = "recommend" // /book/recommend (personalized recommendations)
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
	defaultSyncTTL = 2 * time.Hour
	// Recommendations change faster than the user's own reading stats, so
	// they expire sooner to keep the "为你推荐" shelf from going stale.
	recommendSyncTTL = 30 * time.Minute
	maxNotebookSync  = 12
	minQuoteRunes    = 14
	maxQuoteRunes    = 110
	maxCachedQuotes  = 120
	coverCacheSubdir = "covers"
)

// AppConfig holds user settings and the local WeRead Skill API Key.
type AppConfig struct {
	APIKey           string   `json:"api_key"`
	Content          string   `json:"content"`
	DisplayMode      string   `json:"display_mode"`
	Template         string   `json:"template,omitempty"` // legacy config.json field; migrated and cleared on normalize
	Frame            string   `json:"frame,omitempty"`    // legacy config.json field; normalized to poster
	Corner           string   `json:"corner"`
	Contrast         string   `json:"contrast"`
	LockMode         string   `json:"lock_mode"`     // weekly / monthly / annually / overall
	QuoteRefresh     string   `json:"quote_refresh"` // daily / random
	QuoteSource      string   `json:"quote_source"`  // all / thought / summary
	PinnedQuoteID    string   `json:"pinned_quote_id,omitempty"`
	FavoriteQuoteIDs []string `json:"favorite_quote_ids,omitempty"`
	HiddenQuoteIDs   []string `json:"hidden_quote_ids,omitempty"`
	FavoritesOnly    bool     `json:"favorites_only,omitempty"`
	HeatmapHideKPI   bool     `json:"heatmap_hide_kpi,omitempty"`
	HeatmapHideBar   bool     `json:"heatmap_hide_bar,omitempty"`
	BookshelfSource  string   `json:"bookshelf_source,omitempty"`  // shelf / recommend
	BookCloudSource  string   `json:"book_cloud_source,omitempty"` // period / shelf / recommend
	SleepSeq         int      `json:"sleep_seq"`
	LastSyncAt       int64    `json:"last_sync_at"`
}

func defaultConfig() AppConfig {
	return AppConfig{
		Content:         ContentAuto,
		DisplayMode:     DisplayOneCard,
		Frame:           FramePoster,
		Corner:          CornerRound,
		Contrast:        ContrastHigh,
		LockMode:        ModeMonthly,
		QuoteRefresh:    QuoteRefreshDaily,
		QuoteSource:     QuoteSourceAll,
		BookshelfSource: ShelfSourceMine,
		BookCloudSource: BookCloudSourcePeriod,
	}
}

func migrateLegacyTemplate(tpl, frame string) (content, mode string) {
	mode = DisplayOneCard
	if frame == FrameFullscreen {
		mode = DisplayOneFullscreen
	}
	switch tpl {
	case TplOneHeatmap:
		content = ContentHeatmap
	case TplOneBar:
		content = ContentBar
	case TplOneClock:
		content = ContentClock
	case TplOneAuthor:
		content = ContentAuthor
	case TplOneBookshelf:
		content = ContentBookshelf
	case TplBookshelfPoster:
		return ContentBookshelf, DisplayFullscreen
	case TplDataPoster:
		return ContentOverview, DisplayFullscreen
	case TplBookCover:
		return ContentCover, DisplayFullscreen
	default:
		content = ContentAuto
	}
	return content, mode
}

func (c *AppConfig) normalize() {
	// Migrate configs written before content and display_mode were split apart.
	if c.Content == "" {
		content, mode := migrateLegacyTemplate(c.Template, c.Frame)
		c.Content, c.DisplayMode = content, mode
	}
	c.Template = ""
	switch c.Content {
	case ContentAuto, ContentHeatmap, ContentBar, ContentClock, ContentAuthor, ContentBookCloud, ContentBookshelf, ContentOverview, ContentCover:
	default:
		c.Content = ContentAuto
	}
	switch c.DisplayMode {
	case DisplayFullscreen, DisplayOneFullscreen, DisplayOneCard:
	default:
		c.DisplayMode = DisplayOneCard
	}
	if c.BookshelfSource != ShelfSourceRecommend {
		c.BookshelfSource = ShelfSourceMine
	}
	switch c.BookCloudSource {
	case BookCloudSourcePeriod, BookCloudSourceShelf, BookCloudSourceRecommend:
	default:
		c.BookCloudSource = BookCloudSourcePeriod
	}
	// The legacy card/poster frame split is folded into the unified ONE card
	// presentation mode; keep the field only for old config.json compatibility.
	c.Frame = FramePoster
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
	c.FavoriteQuoteIDs = dedupeIDs(c.FavoriteQuoteIDs)
	c.HiddenQuoteIDs = dedupeIDs(c.HiddenQuoteIDs)
	// A quote cannot be both hidden and pinned/favorited at the same time.
	if len(c.HiddenQuoteIDs) > 0 {
		hidden := make(map[string]bool, len(c.HiddenQuoteIDs))
		for _, id := range c.HiddenQuoteIDs {
			hidden[id] = true
		}
		if hidden[c.PinnedQuoteID] {
			c.PinnedQuoteID = ""
		}
		var kept []string
		for _, id := range c.FavoriteQuoteIDs {
			if !hidden[id] {
				kept = append(kept, id)
			}
		}
		c.FavoriteQuoteIDs = kept
	}
}

func dedupeIDs(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, id := range in {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

func containsID(ids []string, id string) bool {
	for _, v := range ids {
		if v == id {
			return true
		}
	}
	return false
}

// QuoteEntry represents a single curated personal highlight or thought for Kindle display.
type QuoteEntry struct {
	ID         string `json:"id"`
	BookID     string `json:"book_id"`
	BookTitle  string `json:"book_title"`
	Author     string `json:"author"`
	Text       string `json:"text"`
	Thought    string `json:"thought,omitempty"`
	Abstract   string `json:"abstract,omitempty"`
	Kind       string `json:"kind"` // "highlight", "thought", or "summary"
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

// BookshelfBook represents one book spine entry for the visual bookshelf lockscreen.
type BookshelfBook struct {
	BookID     string `json:"book_id"`
	Title      string `json:"title"`
	Author     string `json:"author,omitempty"`
	RecentTime int64  `json:"recent_time,omitempty"`
	ReadTime   int64  `json:"read_time,omitempty"`
	Finished   bool   `json:"finished,omitempty"`
	Pinned     bool   `json:"pinned,omitempty"`
}

// BookshelfCache caches books fetched from /shelf/sync and /book/recommend.
type BookshelfCache struct {
	ShelfBooks         []BookshelfBook `json:"shelf_books,omitempty"`
	RecommendBooks     []BookshelfBook `json:"recommend_books,omitempty"`
	UpdatedAt          int64           `json:"updated_at"`
	ShelfUpdatedAt     int64           `json:"shelf_updated_at,omitempty"`
	RecommendUpdatedAt int64           `json:"recommend_updated_at,omitempty"`
}

// normalizeTimestamps migrates caches written by earlier builds that only had UpdatedAt.
func (c *BookshelfCache) normalizeTimestamps() {
	if c.ShelfUpdatedAt == 0 && len(c.ShelfBooks) > 0 && c.UpdatedAt > 0 {
		c.ShelfUpdatedAt = c.UpdatedAt
	}
	if c.RecommendUpdatedAt == 0 && len(c.RecommendBooks) > 0 && c.UpdatedAt > 0 {
		c.RecommendUpdatedAt = c.UpdatedAt
	}
}

// WeReadStore manages local configuration, cached reading stats, quotes, and cover thumbnails.
type WeReadStore struct {
	mu       sync.RWMutex
	dir      string
	cfg      AppConfig
	stats    map[string]*ReadDataDetail // key: mode or mode_baseTime
	qcache   QuoteCache
	shelf    BookshelfCache
	client   *GatewayClient
	clearGen uint64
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
	oldKey := strings.TrimSpace(s.cfg.APIKey)
	// Reset every in-memory copy before reading disk so deleting config/cache files
	// (for example via "清除Key与缓存") can never leave stale credentials or personal
	// reading data visible in the long-running lockscreen daemon.
	s.cfg = defaultConfig()
	s.stats = make(map[string]*ReadDataDetail)
	s.qcache = QuoteCache{BookSortMap: make(map[string]int64)}
	s.shelf = BookshelfCache{}
	s.loadAll()
	// The daemon may still have a background SyncAll using the previous API key while
	// another process clears or replaces credentials. Invalidate that in-flight sync.
	if strings.TrimSpace(s.cfg.APIKey) != oldKey {
		s.clearGen++
	}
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

func (s *WeReadStore) bookshelfCachePath() string {
	return filepath.Join(s.dir, "bookshelf_cache.json")
}

func (s *WeReadStore) loadAll() {
	cfg := defaultConfig()
	if data, err := os.ReadFile(s.configPath()); err == nil {
		var diskCfg AppConfig
		if json.Unmarshal(data, &diskCfg) == nil {
			diskCfg.normalize()
			cfg = diskCfg
		}
	}
	// Also allow WEREAD_API_KEY env fallback if config has none.
	if cfg.APIKey == "" {
		if envKey := strings.TrimSpace(os.Getenv("WEREAD_API_KEY")); envKey != "" {
			cfg.APIKey = envKey
		}
	}
	s.cfg = cfg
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
			migrateQuoteCache(&qc)
			s.qcache = qc
		}
	}
	if data, err := os.ReadFile(s.bookshelfCachePath()); err == nil {
		var sc BookshelfCache
		if json.Unmarshal(data, &sc) == nil {
			sc.normalizeTimestamps()
			s.shelf = sc
		}
	}
}

// migrateQuoteCache upgrades caches written by earlier builds where
// reviews always used Kind="thought" and stored the book abstract in Text.
func migrateQuoteCache(qc *QuoteCache) {
	for i := range qc.Quotes {
		q := &qc.Quotes[i]
		if q.Kind != "thought" && q.Kind != "summary" && q.Kind != "highlight" {
			q.Kind = "highlight"
		}
		if q.Kind == "thought" && q.Abstract == "" && q.Thought != "" && q.Text != "" && q.Text != q.Thought {
			q.Abstract = q.Text
			q.Text = q.Thought
		}
		if q.Kind == "thought" && q.Thought == "" && q.Text != "" {
			q.Kind = "summary"
			q.Abstract = q.Text
		}
	}
}

func statKey(mode string, baseTime int64) string {
	if baseTime > 0 && mode != ModeOverall {
		return fmt.Sprintf("%s:%d", mode, baseTime)
	}
	return mode
}

// withConfigLock serializes read-modify-write transactions on config.json across
// the interactive UI, the lockscreen daemon, and the temporary web server.
func (s *WeReadStore) withConfigLock(fn func() error) error {
	if s.dir == "" {
		return fn()
	}
	return fsutil.WithLock("wereadhome-config", fn)
}

// readDiskConfig returns the current on-disk config without env fallback, so
// updating one field never persists an environment-only API key.
func (s *WeReadStore) readDiskConfig() AppConfig {
	cfg := defaultConfig()
	if data, err := os.ReadFile(s.configPath()); err == nil {
		var diskCfg AppConfig
		if json.Unmarshal(data, &diskCfg) == nil {
			diskCfg.normalize()
			cfg = diskCfg
		}
	}
	return cfg
}

func (s *WeReadStore) writeConfigLocked(cfg AppConfig) error {
	if s.dir == "" {
		return nil
	}
	// Request 0600 (best-effort on FAT32 USB storage; fsutil ignores unsupported chmod).
	return fsutil.AtomicWriteJSON(s.configPath(), cfg, 0600)
}

func (s *WeReadStore) saveConfigLocked() error {
	return s.writeConfigLocked(s.cfg)
}

// resetAccountPreferencesLocked clears settings that reference the previous account's
// quotes or sync history while preserving device/layout preferences.
func resetAccountPreferencesLocked(cfg *AppConfig) {
	cfg.PinnedQuoteID = ""
	cfg.FavoriteQuoteIDs = nil
	cfg.HiddenQuoteIDs = nil
	cfg.FavoritesOnly = false
	cfg.LastSyncAt = 0
}

// resetAccountCacheLocked removes every locally cached personal dataset so switching
// API Keys can never show one account's stats, quotes, shelf, or covers under another.
func (s *WeReadStore) resetAccountCacheLocked() {
	s.stats = make(map[string]*ReadDataDetail)
	s.qcache = QuoteCache{BookSortMap: make(map[string]int64)}
	s.shelf = BookshelfCache{}
	if s.dir == "" {
		return
	}
	matches, _ := filepath.Glob(filepath.Join(s.dir, "stat_*.json"))
	for _, m := range matches {
		_ = os.Remove(m)
	}
	_ = os.Remove(s.quotesCachePath())
	_ = os.Remove(s.bookshelfCachePath())
	_ = os.Remove(s.configPath() + ".lock")
	_ = os.RemoveAll(filepath.Join(s.dir, coverCacheSubdir))
	_ = os.MkdirAll(filepath.Join(s.dir, coverCacheSubdir), 0755)
	fsutil.CleanupStaleTmpFiles(s.dir, 0)
}

func (s *WeReadStore) Config() AppConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	cp := s.cfg
	if len(s.cfg.FavoriteQuoteIDs) > 0 {
		cp.FavoriteQuoteIDs = append([]string(nil), s.cfg.FavoriteQuoteIDs...)
	}
	if len(s.cfg.HiddenQuoteIDs) > 0 {
		cp.HiddenQuoteIDs = append([]string(nil), s.cfg.HiddenQuoteIDs...)
	}
	return cp
}

func (s *WeReadStore) HasAPIKey() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return strings.TrimSpace(s.cfg.APIKey) != ""
}

// HasCachedData reports whether any locally cached reading stats, quotes, or
// bookshelf data exist.
func (s *WeReadStore) HasCachedData() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.stats) > 0 || len(s.qcache.Quotes) > 0 ||
		len(s.shelf.ShelfBooks) > 0 || len(s.shelf.RecommendBooks) > 0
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
	return s.withConfigLock(func() error {
		s.mu.Lock()
		defer s.mu.Unlock()
		// Merge onto the latest on-disk config instead of overwriting the whole file with
		// a stale in-memory snapshot held by the long-running daemon process.
		diskKey := ""
		envKey := strings.TrimSpace(os.Getenv("WEREAD_API_KEY"))
		cfg := s.cfg
		if s.dir != "" {
			cfg = s.readDiskConfig()
			diskKey = strings.TrimSpace(cfg.APIKey)
			// Preserve the env-only key in memory while editing unrelated settings.
			if diskKey == "" && envKey != "" {
				cfg.APIKey = envKey
			}
		}
		prevKey := strings.TrimSpace(cfg.APIKey)
		fn(&cfg)
		cfg.normalize()
		newKey := strings.TrimSpace(cfg.APIKey)
		if newKey != prevKey {
			s.clearGen++
			resetAccountPreferencesLocked(&cfg)
			s.resetAccountCacheLocked()
		}
		s.cfg = cfg
		// Never persist an env-only key to config.json when saving unrelated settings.
		diskCfg := cfg
		if envKey != "" && diskKey == "" && newKey == envKey {
			diskCfg.APIKey = ""
		}
		return s.writeConfigLocked(diskCfg)
	})
}

func (s *WeReadStore) SetAPIKey(key string) error {
	return s.UpdateConfig(func(c *AppConfig) {
		c.APIKey = strings.TrimSpace(key)
	})
}

// SetAPIKeyWithStat saves a validated API key and its initial monthly stat under the
// same config lock, so a concurrent clear cannot interleave between the two writes.
func (s *WeReadStore) SetAPIKeyWithStat(key string, d *ReadDataDetail) error {
	key = strings.TrimSpace(key)
	return s.withConfigLock(func() error {
		s.mu.Lock()
		defer s.mu.Unlock()
		cfg := s.cfg
		if s.dir != "" {
			cfg = s.readDiskConfig()
		}
		prevKey := strings.TrimSpace(cfg.APIKey)
		cfg.APIKey = key
		cfg.normalize()
		if key != prevKey {
			s.clearGen++
			resetAccountPreferencesLocked(&cfg)
			s.resetAccountCacheLocked()
		}
		s.cfg = cfg
		if err := s.saveConfigLocked(); err != nil {
			return err
		}
		if d != nil && key != "" {
			s.stats[statKey(ModeMonthly, 0)] = d
			if s.dir != "" {
				_ = fsutil.AtomicWriteJSON(s.statCachePath(ModeMonthly, 0), d, 0600)
			}
		}
		return nil
	})
}

// ClearCredentialsAndCache wipes the API Key and all cached personal data from disk.
func (s *WeReadStore) ClearCredentialsAndCache() error {
	return s.withConfigLock(func() error {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.clearGen++
		cfg := s.cfg
		if s.dir != "" {
			cfg = s.readDiskConfig()
		}
		cfg.APIKey = ""
		resetAccountPreferencesLocked(&cfg)
		s.cfg = cfg
		s.resetAccountCacheLocked()
		if s.dir != "" {
			return s.saveConfigLocked()
		}
		return nil
	})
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
		_ = fsutil.AtomicWriteJSON(s.statCachePath(mode, baseTime), d, 0600)
		if baseTime > 0 && mode != ModeOverall {
			s.pruneHistoricalStatsLocked()
		}
	}
}

// putStatIfGen writes a stat only if no ClearCredentialsAndCache occurred since gen
// and the API key used by this sync is still the active credential on disk.
func (s *WeReadStore) putStatIfGen(gen uint64, apiKey, mode string, baseTime int64, d *ReadDataDetail) bool {
	if d == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.clearGen != gen || strings.TrimSpace(s.cfg.APIKey) == "" || !s.credentialMatchesDisk(apiKey) {
		return false
	}
	s.stats[statKey(mode, baseTime)] = d
	if s.dir != "" {
		_ = fsutil.AtomicWriteJSON(s.statCachePath(mode, baseTime), d, 0600)
		if baseTime > 0 && mode != ModeOverall {
			s.pruneHistoricalStatsLocked()
		}
	}
	return true
}

const maxHistoricalStatFiles = 48

// pruneHistoricalStatsLocked keeps historical period cache files bounded while leaving
// the four current-period files (stat_<mode>.json, no timestamp suffix) untouched.
func (s *WeReadStore) pruneHistoricalStatsLocked() {
	if s.dir == "" {
		return
	}
	matches, _ := filepath.Glob(filepath.Join(s.dir, "stat_*_*.json"))
	if len(matches) <= maxHistoricalStatFiles {
		return
	}
	type cacheFile struct {
		path  string
		mtime time.Time
	}
	files := make([]cacheFile, 0, len(matches))
	for _, m := range matches {
		if info, err := os.Stat(m); err == nil {
			files = append(files, cacheFile{path: m, mtime: info.ModTime()})
		}
	}
	sort.Slice(files, func(i, j int) bool {
		if !files[i].mtime.Equal(files[j].mtime) {
			return files[i].mtime.After(files[j].mtime)
		}
		return files[i].path > files[j].path
	})
	for _, f := range files[maxHistoricalStatFiles:] {
		_ = os.Remove(f.path)
	}
}

func (s *WeReadStore) isStaleSync(gen uint64) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.clearGen != gen || strings.TrimSpace(s.cfg.APIKey) == ""
}

// credentialMatchesDisk guards cross-process credential changes (UI clear/save while the
// daemon has an older API key in memory). In-memory stores rely on clearGen instead.
func (s *WeReadStore) credentialMatchesDisk(apiKey string) bool {
	apiKey = strings.TrimSpace(apiKey)
	if apiKey == "" {
		return false
	}
	if s.dir == "" {
		return true
	}
	diskKey := strings.TrimSpace(s.readDiskConfig().APIKey)
	if diskKey == "" {
		diskKey = strings.TrimSpace(os.Getenv("WEREAD_API_KEY"))
	}
	return diskKey == apiKey
}

func (s *WeReadStore) isStaleSyncFor(gen uint64, apiKey string) bool {
	return s.isStaleSync(gen) || !s.credentialMatchesDisk(apiKey)
}

func (s *WeReadStore) QuoteSummary() (books int, notes int, quotes []QuoteEntry) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	cp := make([]QuoteEntry, len(s.qcache.Quotes))
	copy(cp, s.qcache.Quotes)
	return s.qcache.TotalBookCount, s.qcache.TotalNoteCount, cp
}

// VisibleQuotes returns cached quotes excluding locally hidden entries.
func (s *WeReadStore) VisibleQuotes() []QuoteEntry {
	s.mu.RLock()
	defer s.mu.RUnlock()
	hidden := make(map[string]bool, len(s.cfg.HiddenQuoteIDs))
	for _, id := range s.cfg.HiddenQuoteIDs {
		hidden[id] = true
	}
	out := make([]QuoteEntry, 0, len(s.qcache.Quotes))
	for _, q := range s.qcache.Quotes {
		if !hidden[q.ID] {
			out = append(out, q)
		}
	}
	return out
}

// ToggleFavoriteQuote adds/removes a quote from the local favorites list.
func (s *WeReadStore) ToggleFavoriteQuote(id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil
	}
	return s.UpdateConfig(func(c *AppConfig) {
		if containsID(c.FavoriteQuoteIDs, id) {
			out := make([]string, 0, len(c.FavoriteQuoteIDs))
			for _, v := range c.FavoriteQuoteIDs {
				if v != id {
					out = append(out, v)
				}
			}
			c.FavoriteQuoteIDs = out
			return
		}
		out := make([]string, 0, len(c.HiddenQuoteIDs))
		for _, v := range c.HiddenQuoteIDs {
			if v != id {
				out = append(out, v)
			}
		}
		c.HiddenQuoteIDs = out
		c.FavoriteQuoteIDs = append(append([]string(nil), c.FavoriteQuoteIDs...), id)
	})
}

// ToggleHiddenQuote hides/unhides a quote locally so it is excluded from lockscreen rotation.
func (s *WeReadStore) ToggleHiddenQuote(id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil
	}
	return s.UpdateConfig(func(c *AppConfig) {
		if containsID(c.HiddenQuoteIDs, id) {
			out := make([]string, 0, len(c.HiddenQuoteIDs))
			for _, v := range c.HiddenQuoteIDs {
				if v != id {
					out = append(out, v)
				}
			}
			c.HiddenQuoteIDs = out
			return
		}
		c.HiddenQuoteIDs = append(append([]string(nil), c.HiddenQuoteIDs...), id)
		if c.PinnedQuoteID == id {
			c.PinnedQuoteID = ""
		}
		out := make([]string, 0, len(c.FavoriteQuoteIDs))
		for _, v := range c.FavoriteQuoteIDs {
			if v != id {
				out = append(out, v)
			}
		}
		c.FavoriteQuoteIDs = out
	})
}

func (s *WeReadStore) UnhideAllQuotes() error {
	return s.UpdateConfig(func(c *AppConfig) { c.HiddenQuoteIDs = nil })
}

func isProductionGateway(client *GatewayClient) bool {
	return client == nil || client.Endpoint == "" || client.Endpoint == wereadGatewayURL
}

func (s *WeReadStore) usesProductionGateway() bool {
	s.mu.RLock()
	client := s.client
	s.mu.RUnlock()
	return isProductionGateway(client)
}

// SyncAll fetches active reading statistics and incrementally refreshes personal highlights.
func (s *WeReadStore) SyncAll(ctx context.Context, force bool) (string, error) {
	s.mu.RLock()
	apiKey := strings.TrimSpace(s.cfg.APIKey)
	lockMode := s.cfg.LockMode
	content := s.cfg.Content
	quoteRefresh := s.cfg.QuoteRefresh
	shelfSource := s.cfg.BookshelfSource
	bookCloudSource := s.cfg.BookCloudSource
	sleepSeq := s.cfg.SleepSeq
	client := s.client
	qUpdated := s.qcache.UpdatedAt
	shelfUpdated := s.shelf.ShelfUpdatedAt
	recUpdated := s.shelf.RecommendUpdatedAt
	gen := s.clearGen
	s.mu.RUnlock()

	if apiKey == "" {
		return "请先在菜单中扫码配置微信读书 API Key", fmt.Errorf("missing api key")
	}
	if isProductionGateway(client) && !screensaver.HasActiveNetwork() {
		return "当前未连接 Wi-Fi，显示本地缓存", errors.New("network offline")
	}

	now := time.Now().In(beijingLoc)
	activeContent := content
	if activeContent == ContentAuto {
		resolveSeq := 0
		if quoteRefresh == QuoteRefreshRandom {
			resolveSeq = sleepSeq
		}
		activeContent = ResolveActiveContent(activeContent, quoteRefresh, now, resolveSeq)
	}

	// Prioritize active lockMode and annually first so short-timeout daemon syncs
	// always refresh the primary lockscreen charts even on slow Wi-Fi. Bookshelf
	// templates instead refresh /shelf/sync and /book/recommend before stats/quotes.
	// The 24h clock prefers the selected period, but official responses may only
	// include preferTime for overall, so fetch overall right after it as fallback.
	ordered := []string{lockMode, ModeAnnually, ModeMonthly, ModeWeekly, ModeOverall}
	if activeContent == ContentClock && lockMode != ModeOverall {
		ordered = []string{lockMode, ModeOverall, ModeAnnually, ModeMonthly, ModeWeekly}
	}
	seen := make(map[string]bool, len(ordered))
	var modes []string
	for _, m := range ordered {
		if m == "" || seen[m] {
			continue
		}
		seen[m] = true
		modes = append(modes, m)
	}

	topCoverItem := func() (ReadLongestItem, bool) {
		coverStat, _ := effectiveCoverData(WallpaperData{
			Config:     AppConfig{LockMode: lockMode},
			PeriodStat: s.GetStat(lockMode, 0),
			AnnualStat: s.GetStat(ModeAnnually, 0),
		})
		if coverStat != nil && len(coverStat.ReadLongest) > 0 {
			return coverStat.ReadLongest[0], true
		}
		return ReadLongestItem{}, false
	}

	needCover := false
	if s.dir != "" {
		if item, ok := topCoverItem(); ok && item.CoverKey() != "" && item.CoverURL() != "" {
			if _, err := os.Stat(s.coverFilePath(item.CoverKey())); err != nil {
				needCover = true
			}
		}
	}

	wantRecommend := shelfSource == ShelfSourceRecommend || bookCloudSource == BookCloudSourceRecommend
	needShelf := force || shelfUpdated == 0 || now.Sub(time.Unix(shelfUpdated, 0)) >= defaultSyncTTL
	needRecommend := wantRecommend && (force || recUpdated == 0 || now.Sub(time.Unix(recUpdated, 0)) >= recommendSyncTTL)
	if !force {
		allFresh := true
		for _, m := range modes {
			if !statFresh(s.GetStat(m, 0), now) {
				allFresh = false
				break
			}
		}
		quotesFresh := qUpdated > 0 && now.Sub(time.Unix(qUpdated, 0)) < defaultSyncTTL
		if allFresh && quotesFresh && !needShelf && !needRecommend && !needCover {
			return "已是最新缓存", nil
		}
	}

	var firstErr error
	synced := 0
	quotesSynced := false
	shelfSynced := false
	needQuotes := force || qUpdated == 0 || now.Sub(time.Unix(qUpdated, 0)) >= defaultSyncTTL
	bookshelfPriority := activeContent == ContentBookshelf ||
		(activeContent == ContentBookCloud && (bookCloudSource == BookCloudSourceShelf || bookCloudSource == BookCloudSourceRecommend))

	syncShelfIfNeeded := func() {
		if (needShelf || needRecommend) && ctx.Err() == nil && !s.isStaleSyncFor(gen, apiKey) {
			updated, err := s.syncBookshelf(ctx, client, apiKey, gen, needShelf, needRecommend)
			if updated {
				shelfSynced = true
			}
			if err != nil && firstErr == nil {
				firstErr = err
			}
		}
	}
	syncQuotesIfNeeded := func() {
		if !needQuotes || ctx.Err() != nil || s.isStaleSyncFor(gen, apiKey) {
			return
		}
		if err := s.syncQuotesIncremental(ctx, client, apiKey, gen); err != nil {
			if firstErr == nil {
				firstErr = err
			}
		} else if !s.isStaleSyncFor(gen, apiKey) {
			quotesSynced = true
		}
	}

	if bookshelfPriority {
		syncShelfIfNeeded()
	}

	for _, m := range modes {
		if ctx.Err() != nil || s.isStaleSyncFor(gen, apiKey) {
			break
		}
		if !force && statFresh(s.GetStat(m, 0), now) {
			continue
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
		if !s.putStatIfGen(gen, apiKey, m, 0, d) {
			return "已取消同步", nil
		}
		synced++
	}

	// Cache the effective cover book (active lockMode or annual fallback) even if
	// stats were already fresh or lockMode had no ReadLongest entries.
	if ctx.Err() == nil && !s.isStaleSyncFor(gen, apiKey) {
		if item, ok := topCoverItem(); ok {
			s.ensureCoverCached(ctx, client, gen, apiKey, item)
		}
	}

	// Incrementally sync personal highlights & thoughts from top updated notebooks.
	syncQuotesIfNeeded()

	// Best-effort sync of personal bookshelf (/shelf/sync) and recommendations (/book/recommend).
	// When a bookshelf template is active this already ran before stats/quotes.
	if !bookshelfPriority {
		syncShelfIfNeeded()
	}

	if s.isStaleSyncFor(gen, apiKey) {
		return "已取消同步", nil
	}

	if synced > 0 || quotesSynced || shelfSynced {
		_ = s.UpdateConfig(func(c *AppConfig) {
			if strings.TrimSpace(c.APIKey) == apiKey {
				c.LastSyncAt = now.Unix()
			}
		})
		if firstErr != nil {
			return fmt.Sprintf("部分同步完成（%s），部分数据失败", now.Format("15:04")), firstErr
		}
		return fmt.Sprintf("同步完成（%s）", now.Format("15:04")), nil
	}
	if firstErr != nil {
		return "同步失败：" + firstErr.Error(), firstErr
	}
	return "已是最新缓存", nil
}

func statFresh(d *ReadDataDetail, now time.Time) bool {
	if d == nil || d.FetchedAt <= 0 {
		return false
	}
	return now.Sub(time.Unix(d.FetchedAt, 0)) < defaultSyncTTL
}

// SyncPeriod fetches a specific mode + baseTime on demand (e.g., historical week/month/year).
func (s *WeReadStore) SyncPeriod(ctx context.Context, mode string, baseTime int64) (*ReadDataDetail, error) {
	s.mu.RLock()
	apiKey := strings.TrimSpace(s.cfg.APIKey)
	client := s.client
	gen := s.clearGen
	s.mu.RUnlock()
	if apiKey == "" {
		return nil, fmt.Errorf("未配置微信读书 API Key")
	}
	if isProductionGateway(client) && !screensaver.HasActiveNetwork() {
		return nil, errors.New("当前未连接 Wi-Fi")
	}
	d, err := client.FetchReadData(ctx, apiKey, mode, baseTime)
	if err != nil {
		return nil, err
	}
	if !s.putStatIfGen(gen, apiKey, mode, baseTime, d) {
		return nil, fmt.Errorf("已清除缓存，取消写入")
	}
	if baseTime == 0 && len(d.ReadLongest) > 0 && ctx.Err() == nil {
		s.ensureCoverCached(ctx, client, gen, apiKey, d.ReadLongest[0])
	}
	return d, nil
}

func isAuthError(err error, target **APIError) bool {
	var ae *APIError
	if errors.As(err, &ae) {
		*target = ae
		return ae.Code == -2010 || ae.Code == -2012 || ae.Code == 401 || ae.Code == 403
	}
	return false
}

func (s *WeReadStore) syncQuotesIncremental(ctx context.Context, client *GatewayClient, apiKey string, gen uint64) error {
	nb, err := client.FetchNotebooks(ctx, apiKey, maxNotebookSync, 0)
	if err != nil {
		return err
	}

	s.mu.RLock()
	oldUpdatedAt := s.qcache.UpdatedAt
	oldSort := make(map[string]int64, len(s.qcache.BookSortMap))
	for k, v := range s.qcache.BookSortMap {
		oldSort[k] = v
	}
	existingByBook := make(map[string][]QuoteEntry)
	for _, q := range s.qcache.Quotes {
		existingByBook[q.BookID] = append(existingByBook[q.BookID], q)
	}
	pinnedID := strings.TrimSpace(s.cfg.PinnedQuoteID)
	favoriteIDs := append([]string(nil), s.cfg.FavoriteQuoteIDs...)
	s.mu.RUnlock()

	newSort := make(map[string]int64, len(nb.Books))
	handled := make(map[string]bool, len(nb.Books))
	var merged []QuoteEntry

	for _, b := range nb.Books {
		if ctx.Err() != nil {
			break
		}
		if b.BookID == "" {
			continue
		}
		handled[b.BookID] = true
		// Reuse cached quotes if book's notebook sort timestamp hasn't changed,
		// even when all quotes for that book were filtered out by length.
		if prev, ok := oldSort[b.BookID]; ok && prev == b.Sort {
			newSort[b.BookID] = b.Sort
			merged = append(merged, existingByBook[b.BookID]...)
			continue
		}
		var bookQuotes []QuoteEntry
		fetchErr := false
		if b.NoteCount > 0 {
			bm, err := client.FetchBookmarks(ctx, apiKey, b.BookID)
			if err != nil {
				fetchErr = true
			} else {
				for _, item := range bm.Updated {
					txt := cleanQuoteText(item.MarkText)
					if !isGoodQuoteLength(txt) {
						continue
					}
					bmID := strings.TrimSpace(item.BookmarkID)
					if bmID == "" {
						bmID = shortStableKey(fmt.Sprintf("%s:%d:%s", b.BookID, item.CreateTime, txt))
					}
					bookQuotes = append(bookQuotes, QuoteEntry{
						ID:         "bm:" + bmID,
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
		if b.ReviewCount > 0 && ctx.Err() == nil {
			rv, err := client.FetchMineReviews(ctx, apiKey, b.BookID, 15)
			if err != nil {
				fetchErr = true
			} else {
				for _, wrap := range rv.Reviews {
					r := wrap.Review
					content := cleanQuoteText(r.Content)
					abstract := cleanQuoteText(r.Abstract)
					contentGood := isGoodQuoteLength(content)
					abstractGood := isGoodQuoteLength(abstract)
					if !contentGood && !abstractGood {
						continue
					}
					rvID := strings.TrimSpace(r.ReviewID)
					if rvID == "" {
						rvID = shortStableKey(fmt.Sprintf("%s:%d:%s:%s", b.BookID, r.CreateTime, content, abstract))
					}
					entry := QuoteEntry{
						ID:         "rv:" + rvID,
						BookID:     b.BookID,
						BookTitle:  b.Book.Title,
						Author:     b.Book.Author,
						CreateTime: r.CreateTime,
					}
					if contentGood {
						entry.Kind = "thought"
						entry.Text = content
						entry.Thought = content
						if abstractGood {
							entry.Abstract = abstract
						}
					} else {
						entry.Kind = "summary"
						entry.Text = abstract
						entry.Abstract = abstract
					}
					bookQuotes = append(bookQuotes, entry)
				}
			}
		}
		if fetchErr || ctx.Err() != nil {
			// Preserve this book's previous cache and old sort marker so the next sync retries.
			if prev, ok := oldSort[b.BookID]; ok {
				newSort[b.BookID] = prev
			}
			if old, ok := existingByBook[b.BookID]; ok {
				merged = append(merged, old...)
			}
			continue
		}
		newSort[b.BookID] = b.Sort
		merged = append(merged, bookQuotes...)
	}

	// Preserve cached quotes for books outside the current top notebooks. A book can
	// fall out of the top N list while its cached quote is still pinned, favorited or
	// useful for rotation; the global cap below keeps the cache bounded.
	for bookID, old := range existingByBook {
		if !handled[bookID] {
			merged = append(merged, old...)
		}
	}

	// If the context expires partway through, preserve old sort markers for untouched
	// books so the next sync retries them instead of treating a partial result as done.
	if ctx.Err() != nil {
		for bookID, prev := range oldSort {
			if _, ok := newSort[bookID]; !ok {
				newSort[bookID] = prev
			}
		}
	}

	merged = deduplicateAndLimitQuotes(merged, maxCachedQuotes, pinnedID, favoriteIDs)

	// If the context expired midway, keep the preserved cache but do not advance
	// UpdatedAt; otherwise the aborted sync would look fresh for a full TTL.
	aborted := ctx.Err() != nil
	updatedAt := time.Now().Unix()
	if aborted {
		updatedAt = oldUpdatedAt
	}

	s.mu.Lock()
	if s.clearGen != gen || strings.TrimSpace(s.cfg.APIKey) == "" || !s.credentialMatchesDisk(apiKey) {
		s.mu.Unlock()
		return nil
	}
	s.qcache = QuoteCache{
		TotalBookCount: nb.TotalBookCount,
		TotalNoteCount: nb.TotalNoteCount,
		BookSortMap:    newSort,
		Quotes:         merged,
		UpdatedAt:      updatedAt,
	}
	if s.dir != "" {
		_ = fsutil.AtomicWriteJSON(s.quotesCachePath(), s.qcache, 0600)
	}
	s.mu.Unlock()
	if aborted {
		return ctx.Err()
	}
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

func deduplicateAndLimitQuotes(in []QuoteEntry, limit int, pinnedID string, favoriteIDs []string) []QuoteEntry {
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
	pinnedID = strings.TrimSpace(pinnedID)
	favorite := make(map[string]bool, len(favoriteIDs))
	for _, id := range favoriteIDs {
		if id = strings.TrimSpace(id); id != "" {
			favorite[id] = true
		}
	}
	quotePriority := func(q QuoteEntry) int {
		if pinnedID != "" && q.ID == pinnedID {
			return 0
		}
		if favorite[q.ID] {
			return 1
		}
		return 2
	}
	sort.SliceStable(out, func(i, j int) bool {
		pi, pj := quotePriority(out[i]), quotePriority(out[j])
		if pi != pj {
			return pi < pj
		}
		if out[i].CreateTime != out[j].CreateTime {
			return out[i].CreateTime > out[j].CreateTime
		}
		return out[i].ID < out[j].ID
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

// SelectQuote chooses a quote according to config (pinned / daily / random / source / favorites / hidden).
func (s *WeReadStore) SelectQuote(now time.Time, seq int) *QuoteEntry {
	s.mu.RLock()
	cfg := s.cfg
	all := s.qcache.Quotes
	s.mu.RUnlock()

	if len(all) == 0 {
		return nil
	}
	hidden := make(map[string]bool, len(cfg.HiddenQuoteIDs))
	for _, id := range cfg.HiddenQuoteIDs {
		hidden[id] = true
	}
	var visible []QuoteEntry
	for _, q := range all {
		if !hidden[q.ID] {
			visible = append(visible, q)
		}
	}
	if len(visible) == 0 {
		return nil
	}
	if cfg.PinnedQuoteID != "" {
		for _, q := range visible {
			if q.ID == cfg.PinnedQuoteID {
				cp := q
				return &cp
			}
		}
	}
	var pool []QuoteEntry
	for _, q := range visible {
		switch cfg.QuoteSource {
		case QuoteSourceThought:
			if q.Thought == "" {
				continue
			}
			q.Text = q.Thought
		case QuoteSourceSummary:
			if q.Abstract == "" {
				continue
			}
			q.Text = q.Abstract
		}
		pool = append(pool, q)
	}
	if len(pool) == 0 {
		if cfg.QuoteSource == QuoteSourceSummary {
			return nil
		}
		pool = visible
	}
	if cfg.FavoritesOnly {
		fav := make([]QuoteEntry, 0, len(pool))
		for _, q := range pool {
			if containsID(cfg.FavoriteQuoteIDs, q.ID) {
				fav = append(fav, q)
			}
		}
		// Do not leave the lockscreen blank when the user has not favorited any matching quote yet.
		if len(fav) > 0 {
			pool = fav
		}
	}
	var idx int
	if cfg.QuoteRefresh == QuoteRefreshRandom {
		if seq < 0 {
			seq = 0
		}
		idx = seq % len(pool)
	} else {
		// Deterministic daily pick based on CST YYYYMMDD.
		h := sha256.Sum256([]byte(now.In(beijingLoc).Format("20060102") + ":wereadhome"))
		idx = int(binary.BigEndian.Uint64(h[:8]) % uint64(len(pool)))
	}
	cp := pool[idx]
	return &cp
}

// ResolveActiveContent resolves ContentAuto into one of the chart/bookshelf
// contents. Presentation mode is intentionally not involved.
func ResolveActiveContent(content, quoteRefresh string, now time.Time, seq int) string {
	switch content {
	case ContentHeatmap, ContentBar, ContentClock, ContentAuthor, ContentBookCloud, ContentBookshelf, ContentOverview, ContentCover:
		return content
	case ContentAuto:
		variants := []string{ContentHeatmap, ContentBar, ContentClock, ContentAuthor, ContentBookCloud, ContentBookshelf}
		if quoteRefresh == QuoteRefreshRandom {
			if seq < 0 {
				seq = 0
			}
			return variants[seq%len(variants)]
		}
		return variants[now.In(beijingLoc).YearDay()%len(variants)]
	default:
		return ContentHeatmap
	}
}

// BookCloudSourceLabelCN returns the localized display name for a book cloud data source.
func BookCloudSourceLabelCN(source string) string {
	switch source {
	case BookCloudSourceShelf:
		return "我的书架"
	case BookCloudSourceRecommend:
		return "推荐书籍"
	default:
		return "周期阅读"
	}
}

// syncBookshelf fetches /shelf/sync (filtering private entries) and optionally /book/recommend.
// It reports whether any source updated the cache, plus the first request error (if any).
func (s *WeReadStore) syncBookshelf(ctx context.Context, client *GatewayClient, apiKey string, gen uint64, wantShelf, wantRecommend bool) (bool, error) {
	if !wantShelf && !wantRecommend {
		return false, nil
	}
	s.mu.RLock()
	next := BookshelfCache{
		ShelfBooks:         append([]BookshelfBook(nil), s.shelf.ShelfBooks...),
		RecommendBooks:     append([]BookshelfBook(nil), s.shelf.RecommendBooks...),
		UpdatedAt:          s.shelf.UpdatedAt,
		ShelfUpdatedAt:     s.shelf.ShelfUpdatedAt,
		RecommendUpdatedAt: s.shelf.RecommendUpdatedAt,
	}
	s.mu.RUnlock()
	next.normalizeTimestamps()

	updated := false
	var firstErr error
	nowUnix := time.Now().Unix()

	if wantShelf {
		resp, err := client.FetchShelf(ctx, apiKey)
		if err != nil {
			firstErr = err
		} else if resp != nil {
			books := make([]BookshelfBook, 0, len(resp.Books)+len(resp.Albums)+1)
			seen := make(map[string]bool, len(resp.Books)+len(resp.Albums))
			for _, b := range resp.Books {
				if b.Secret != 0 {
					continue // Never display private/hidden shelf books on lockscreen.
				}
				title := strings.TrimSpace(b.Title)
				if title == "" {
					continue
				}
				key := b.BookID
				if key == "" {
					key = title
				}
				key = "book:" + key
				if seen[key] {
					continue
				}
				seen[key] = true
				rt := b.ReadUpdateTime
				if rt == 0 {
					rt = b.UpdateTime
				}
				books = append(books, BookshelfBook{
					BookID:     b.BookID,
					Title:      title,
					Author:     strings.TrimSpace(b.Author),
					RecentTime: rt,
					Finished:   b.FinishReading == 1,
					Pinned:     b.IsTop == 1,
				})
			}
			// Official shelf.md counts albums/audiobooks as shelf books too.
			for _, a := range resp.Albums {
				if a.IsPrivate() {
					continue
				}
				title := strings.TrimSpace(a.ResolvedTitle())
				if title == "" {
					continue
				}
				key := a.ResolvedID()
				if key == "" {
					key = title
				}
				key = "album:" + key
				if seen[key] {
					continue
				}
				seen[key] = true
				books = append(books, BookshelfBook{
					BookID:     a.ResolvedID(),
					Title:      title,
					Author:     strings.TrimSpace(a.ResolvedAuthor()),
					RecentTime: a.ResolvedUpdateTime(),
					Finished:   a.IsFinished(),
					Pinned:     a.IsPinned(),
				})
			}
			// Official shelf.md treats a non-empty mp ("文章收藏") as a fixed private
			// shelf entry, so never expose it on the lockscreen's public bookshelf view.
			sort.SliceStable(books, func(i, j int) bool {
				if books[i].Pinned != books[j].Pinned {
					return books[i].Pinned
				}
				return books[i].RecentTime > books[j].RecentTime
			})
			// A successful empty shelf must clear stale cached books (e.g. all made private).
			next.ShelfBooks = books
			next.ShelfUpdatedAt = nowUnix
			next.UpdatedAt = nowUnix
			updated = true
		}
	}

	if wantRecommend && ctx.Err() == nil && !s.isStaleSyncFor(gen, apiKey) {
		var recs []BookshelfBook
		seen := make(map[string]bool)
		recOK := false
		cursor := 0
		// Ask for the whole target in one request; the gateway honors count >= 64.
		// /book/recommend books carry no searchIdx, so fall back to paging with
		// maxIdx as an item offset (advance by the number of items consumed).
		const recTarget = 64
		for page := 0; page < 6 && len(recs) < recTarget && ctx.Err() == nil; page++ {
			resp, err := client.FetchRecommend(ctx, apiKey, recTarget, cursor)
			if err != nil {
				if firstErr == nil {
					firstErr = err
				}
				break
			}
			if resp == nil {
				break
			}
			recOK = true
			if len(resp.Books) == 0 {
				break
			}
			added := 0
			for _, b := range resp.Books {
				title := strings.TrimSpace(b.ResolvedTitle())
				if title == "" {
					continue
				}
				key := b.ResolvedID()
				if key == "" {
					key = title
				}
				if seen[key] {
					continue
				}
				seen[key] = true
				recs = append(recs, BookshelfBook{
					BookID: b.ResolvedID(),
					Title:  title,
					Author: strings.TrimSpace(b.ResolvedAuthor()),
				})
				added++
			}
			if added == 0 {
				break
			}
			cursor += len(resp.Books)
		}
		if recOK {
			// A successful empty recommendation response also clears stale recommendations.
			next.RecommendBooks = recs
			// Preserve old RecommendUpdatedAt when pagination was cut short by ctx cancellation
			// so the next sync retries instead of treating partial results as fresh.
			if ctx.Err() == nil {
				next.RecommendUpdatedAt = nowUnix
				next.UpdatedAt = nowUnix
			}
			updated = true
		}
	}

	if s.isStaleSyncFor(gen, apiKey) {
		return false, nil
	}
	if !updated {
		return false, firstErr
	}
	s.mu.Lock()
	if s.clearGen != gen || strings.TrimSpace(s.cfg.APIKey) == "" || !s.credentialMatchesDisk(apiKey) {
		s.mu.Unlock()
		return false, nil
	}
	s.shelf = next
	if s.dir != "" {
		_ = fsutil.AtomicWriteJSON(s.bookshelfCachePath(), s.shelf, 0600)
	}
	s.mu.Unlock()
	return true, firstErr
}

// SetBookshelfCache replaces the in-memory bookshelf cache (used by sample preview & tests).
func (s *WeReadStore) SetBookshelfCache(sc BookshelfCache) {
	sc.normalizeTimestamps()
	if sc.UpdatedAt == 0 {
		sc.UpdatedAt = time.Now().Unix()
	}
	if sc.ShelfUpdatedAt == 0 && len(sc.ShelfBooks) > 0 {
		sc.ShelfUpdatedAt = sc.UpdatedAt
	}
	if sc.RecommendUpdatedAt == 0 && len(sc.RecommendBooks) > 0 {
		sc.RecommendUpdatedAt = sc.UpdatedAt
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.shelf = sc
}

// BookshelfSynced reports whether the requested source has completed at least one
// successful sync, allowing empty-state copy to distinguish "not synced" from
// "synced but no public books to display".
func (s *WeReadStore) BookshelfSynced(source string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if source == ShelfSourceRecommend {
		return s.shelf.RecommendUpdatedAt > 0
	}
	return s.shelf.ShelfUpdatedAt > 0
}

// BookshelfBooks returns the books for the requested source only, enriching ReadTime from
// cached stats. Missing sources stay empty instead of falling back to another source's list.
func (s *WeReadStore) BookshelfBooks(source string) []BookshelfBook {
	s.mu.RLock()
	defer s.mu.RUnlock()

	readTimeByID := make(map[string]int64)
	readTimeByTitle := make(map[string]int64)
	for _, m := range []string{ModeOverall, ModeAnnually, ModeMonthly, ModeWeekly} {
		d := s.stats[m]
		if d == nil {
			continue
		}
		for _, item := range d.ReadLongest {
			t := strings.TrimSpace(item.DisplayTitle())
			if t == "" || t == "未命名书籍" {
				continue
			}
			if id := item.BookID(); id != "" && item.ReadTime > readTimeByID[id] {
				readTimeByID[id] = item.ReadTime
			}
			if item.ReadTime > readTimeByTitle[t] {
				readTimeByTitle[t] = item.ReadTime
			}
		}
	}

	primary := s.shelf.ShelfBooks
	if source == ShelfSourceRecommend {
		primary = s.shelf.RecommendBooks
	}
	out := make([]BookshelfBook, 0, len(primary))
	for _, b := range primary {
		if b.ReadTime == 0 {
			if b.BookID != "" && readTimeByID[b.BookID] > 0 {
				b.ReadTime = readTimeByID[b.BookID]
			} else if readTimeByTitle[b.Title] > 0 {
				b.ReadTime = readTimeByTitle[b.Title]
			}
		}
		out = append(out, b)
	}
	return out
}

// ApplyPreset applies one of the three curated lockscreen presets.
func ApplyPreset(cfg *AppConfig, preset string) {
	switch preset {
	case "one":
		cfg.Content = ContentAuto
		cfg.DisplayMode = DisplayOneCard
		cfg.Frame = FramePoster
		cfg.Corner = CornerRound
		cfg.Contrast = ContrastHigh
	case "poster":
		cfg.Content = ContentOverview
		cfg.DisplayMode = DisplayFullscreen
		cfg.Frame = FramePoster
		cfg.Corner = CornerRound
		cfg.Contrast = ContrastHigh
	case "cover":
		cfg.Content = ContentCover
		cfg.DisplayMode = DisplayFullscreen
		cfg.Frame = FramePoster
		cfg.Corner = CornerRound
		cfg.Contrast = ContrastHigh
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

func (s *WeReadStore) ensureCoverCached(ctx context.Context, client *GatewayClient, gen uint64, apiKey string, item ReadLongestItem) {
	key := item.CoverKey()
	if s.dir == "" || key == "" || item.CoverURL() == "" || s.isStaleSyncFor(gen, apiKey) {
		return
	}
	dst := s.coverFilePath(key)
	if _, err := os.Stat(dst); err == nil {
		return
	}
	img, err := client.DownloadCover(ctx, item.CoverURL())
	if err != nil || s.isStaleSyncFor(gen, apiKey) {
		return
	}
	dir := filepath.Dir(dst)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return
	}
	f, err := os.CreateTemp(dir, ".cover-*.tmp")
	if err != nil {
		return
	}
	tmp := f.Name()
	if err := png.Encode(f, img); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return
	}
	_ = f.Sync()
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return
	}
	// Hold s.mu across the stale-sync check and rename so a concurrent
	// ClearCredentialsAndCache / account switch cannot race and resurrect a cover.
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.clearGen != gen || strings.TrimSpace(s.cfg.APIKey) == "" || !s.credentialMatchesDisk(apiKey) {
		_ = os.Remove(tmp)
		return
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		_ = os.Remove(tmp)
		return
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
	}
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
// WeRead API timestamps are CST (UTC+8) midnights, so day bucketing is pinned to beijingLoc.
func ComputeStreaks(daily map[string]int64, today time.Time) (current int, longest int) {
	if len(daily) == 0 {
		return 0, 0
	}
	loc := beijingLoc
	today = today.In(loc)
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
		if days[i-1].AddDate(0, 0, 1).Equal(days[i]) {
			run++
			if run > longest {
				longest = run
			}
		} else if !days[i-1].Equal(days[i]) {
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
