package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	// Official WeRead Agent Skill Gateway (Tencent/WeChatReading).
	wereadGatewayURL = "https://i.weread.qq.com/api/agent/gateway"
	wereadSkillVer   = "1.0.7"
	wereadSkillPage  = "https://weread.qq.com/r/weread-skills"

	httpTimeout   = 18 * time.Second
	daemonTimeout = 6 * time.Second
)

// Stat modes supported by /readdata/detail.
const (
	ModeWeekly   = "weekly"
	ModeMonthly  = "monthly"
	ModeAnnually = "annually"
	ModeOverall  = "overall"
)

// GatewayClient talks strictly to the official WeRead Agent Gateway using Bearer API Key auth.
type GatewayClient struct {
	Endpoint   string
	SkillVer   string
	HTTPClient *http.Client
}

func NewGatewayClient(timeout time.Duration) *GatewayClient {
	if timeout <= 0 {
		timeout = httpTimeout
	}
	return &GatewayClient{
		Endpoint:   wereadGatewayURL,
		SkillVer:   wereadSkillVer,
		HTTPClient: &http.Client{Timeout: timeout},
	}
}

// APIError represents a non-zero errcode returned by the official WeRead Agent Gateway.
type APIError struct {
	Code    int
	Message string
}

func (e *APIError) Error() string {
	switch e.Code {
	case -2010, -2012, 401, 403:
		return "API Key 无效或已过期，请前往官方页重新获取"
	}
	if e.Message != "" {
		return fmt.Sprintf("接口错误(%d): %s", e.Code, e.Message)
	}
	return fmt.Sprintf("接口错误(%d)", e.Code)
}

func (c *GatewayClient) call(ctx context.Context, apiKey string, payload map[string]any, out any) error {
	apiKey = strings.TrimSpace(apiKey)
	if apiKey == "" {
		return errors.New("未配置微信读书 API Key")
	}
	endpoint := c.Endpoint
	if endpoint == "" {
		endpoint = wereadGatewayURL
	}
	ver := c.SkillVer
	if ver == "" {
		ver = wereadSkillVer
	}

	// Copy payload and enforce flat top-level skill_version per official SKILL.md.
	bodyMap := make(map[string]any, len(payload)+1)
	for k, v := range payload {
		bodyMap[k] = v
	}
	bodyMap["skill_version"] = ver

	rawReq, err := json.Marshal(bodyMap)
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(rawReq))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "WeReadHome-Kindle/1.0")

	client := c.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: httpTimeout}
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("网络请求失败: %w", err)
	}
	defer resp.Body.Close()

	rawResp, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return fmt.Errorf("读取响应失败: %w", err)
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return &APIError{Code: resp.StatusCode, Message: "鉴权失败"}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("服务返回 HTTP %d", resp.StatusCode)
	}

	var envelope struct {
		ErrCode int    `json:"errcode"`
		ErrMsg  string `json:"errmsg"`
	}
	if err := json.Unmarshal(rawResp, &envelope); err != nil {
		return fmt.Errorf("解析响应失败: %w", err)
	}
	if envelope.ErrCode != 0 {
		return &APIError{Code: envelope.ErrCode, Message: envelope.ErrMsg}
	}
	if out != nil {
		if err := json.Unmarshal(rawResp, out); err != nil {
			return fmt.Errorf("解析业务数据失败: %w", err)
		}
	}
	return nil
}

// --- /readdata/detail ---

type ReadDataDetail struct {
	BaseTime           int64                 `json:"baseTime"`
	ReadTimes          map[string]int64      `json:"readTimes"`
	DailyReadTimes     map[string]int64      `json:"dailyReadTimes"`
	ReadDays           int                   `json:"readDays"`
	TotalReadTime      int64                 `json:"totalReadTime"`
	DayAverageReadTime int64                 `json:"dayAverageReadTime"`
	Compare            *float64              `json:"compare,omitempty"`
	ReadLongest        []ReadLongestItem     `json:"readLongest"`
	ReadStat           []ReadStatItem        `json:"readStat"`
	PreferCategory     []PreferCategoryItem  `json:"preferCategory"`
	PreferCategoryWord string                `json:"preferCategoryWord"`
	PreferTime         []int64               `json:"preferTime"`
	PreferTimeWord     string                `json:"preferTimeWord"`
	PreferAuthor       []PreferAuthorItem    `json:"preferAuthor"`
	PreferPublisher    []PreferPublisherItem `json:"preferPublisher"`
	ReadRate           *float64              `json:"readRate,omitempty"`
	WRReadTime         int64                 `json:"wrReadTime"`
	WRListenTime       int64                 `json:"wrListenTime"`
	Rank               *RankInfo             `json:"rank,omitempty"`
	ReadTimeGears      []int64               `json:"readTimeGears"`
	FetchedAt          int64                 `json:"fetchedAt,omitempty"`
}

type BookBrief struct {
	BookID string `json:"bookId"`
	Title  string `json:"title"`
	Author string `json:"author"`
	Cover  string `json:"cover"`
}

type AlbumBrief struct {
	AlbumID    string `json:"albumId"`
	Name       string `json:"name"`
	Title      string `json:"title"`
	AuthorName string `json:"authorName"`
	Author     string `json:"author"`
	Cover      string `json:"cover"`
}

type ReadLongestItem struct {
	Book      *BookBrief  `json:"book,omitempty"`
	AlbumInfo *AlbumBrief `json:"albumInfo,omitempty"`
	ReadTime  int64       `json:"readTime"`
	Tags      []string    `json:"tags,omitempty"`
}

func (item ReadLongestItem) DisplayTitle() string {
	if item.Book != nil && item.Book.Title != "" {
		return item.Book.Title
	}
	if item.AlbumInfo != nil {
		if item.AlbumInfo.Title != "" {
			return item.AlbumInfo.Title
		}
		if item.AlbumInfo.Name != "" {
			return item.AlbumInfo.Name
		}
	}
	return "未命名书籍"
}

func (item ReadLongestItem) DisplayAuthor() string {
	if item.Book != nil {
		return item.Book.Author
	}
	if item.AlbumInfo != nil {
		if item.AlbumInfo.AuthorName != "" {
			return item.AlbumInfo.AuthorName
		}
		return item.AlbumInfo.Author
	}
	return ""
}

func (item ReadLongestItem) CoverURL() string {
	if item.Book != nil && item.Book.Cover != "" {
		return item.Book.Cover
	}
	if item.AlbumInfo != nil && item.AlbumInfo.Cover != "" {
		return item.AlbumInfo.Cover
	}
	return ""
}

func (item ReadLongestItem) BookID() string {
	if item.Book != nil {
		return item.Book.BookID
	}
	return ""
}

// CoverKey returns a stable local cache key for either an ebook or an audiobook.
// Ebooks keep their raw bookId for backward compatibility with existing cover files;
// audiobooks use albumId, falling back to a hash of cover URL/title when the API omits it.
func (item ReadLongestItem) CoverKey() string {
	if id := strings.TrimSpace(item.BookID()); id != "" {
		return id
	}
	if item.AlbumInfo != nil {
		if id := strings.TrimSpace(item.AlbumInfo.AlbumID); id != "" {
			return "album_" + id
		}
		if cover := strings.TrimSpace(item.AlbumInfo.Cover); cover != "" {
			return "album_cover_" + shortStableKey(cover)
		}
		if title := strings.TrimSpace(item.DisplayTitle()); title != "" && title != "未命名书籍" {
			return "album_title_" + shortStableKey(title)
		}
	}
	if item.Book != nil {
		if cover := strings.TrimSpace(item.Book.Cover); cover != "" {
			return "book_cover_" + shortStableKey(cover)
		}
		if title := strings.TrimSpace(item.Book.Title); title != "" {
			return "book_title_" + shortStableKey(title)
		}
	}
	return ""
}

func shortStableKey(s string) string {
	sum := sha256.Sum256([]byte(s))
	return fmt.Sprintf("%x", sum[:6])
}

type ReadStatItem struct {
	Stat   string `json:"stat"`
	Counts string `json:"counts"`
}

// FlexString accepts IDs returned as either JSON strings or JSON numbers.
// WeRead's /readdata/detail currently returns numeric categoryId/authorId values
// even though they are documented as IDs rather than a fixed scalar type.
type FlexString string

func (s *FlexString) UnmarshalJSON(data []byte) error {
	raw := strings.TrimSpace(string(data))
	if raw == "" || raw == "null" {
		*s = ""
		return nil
	}
	if raw[0] == '"' {
		var v string
		if err := json.Unmarshal(data, &v); err != nil {
			return err
		}
		*s = FlexString(v)
		return nil
	}
	var n json.Number
	if err := json.Unmarshal(data, &n); err != nil {
		return fmt.Errorf("expected string or number, got %s", raw)
	}
	*s = FlexString(n.String())
	return nil
}

func (s FlexString) String() string { return string(s) }

type PreferCategoryItem struct {
	CategoryID          FlexString `json:"categoryId"`
	CategoryTitle       string     `json:"categoryTitle"`
	ParentCategoryTitle string     `json:"parentCategoryTitle"`
	Val                 float64    `json:"val"`
	ReadingTime         int64      `json:"readingTime"`
	ReadingCount        int        `json:"readingCount"`
}

type PreferAuthorItem struct {
	AuthorID FlexString `json:"authorId"`
	Name     string     `json:"name"`
	Count    int        `json:"count"`
	ReadTime string     `json:"readTime"` // Formatted string per official docs (e.g. "5小时30分钟").
}

type PreferPublisherItem struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

type RankInfo struct {
	Text string `json:"text"`
}

func (c *GatewayClient) FetchReadData(ctx context.Context, apiKey, mode string, baseTime int64) (*ReadDataDetail, error) {
	if mode == "" {
		mode = ModeMonthly
	}
	payload := map[string]any{
		"api_name": "/readdata/detail",
		"mode":     mode,
	}
	if mode != ModeOverall && baseTime > 0 {
		payload["baseTime"] = baseTime
	}
	var out ReadDataDetail
	if err := c.call(ctx, apiKey, payload, &out); err != nil {
		return nil, err
	}
	out.FetchedAt = time.Now().Unix()
	return &out, nil
}

// --- /user/notebooks ---

type NotebooksResp struct {
	TotalBookCount int            `json:"totalBookCount"`
	TotalNoteCount int            `json:"totalNoteCount"`
	HasMore        int            `json:"hasMore"`
	Books          []NotebookBook `json:"books"`
}

type NotebookBook struct {
	BookID          string    `json:"bookId"`
	Book            BookBrief `json:"book"`
	ReviewCount     int       `json:"reviewCount"`
	NoteCount       int       `json:"noteCount"`
	BookmarkCount   int       `json:"bookmarkCount"`
	ReadingProgress int       `json:"readingProgress"`
	MarkedStatus    int       `json:"markedStatus"`
	Sort            int64     `json:"sort"`
}

func (b NotebookBook) TotalNotes() int {
	return b.ReviewCount + b.NoteCount + b.BookmarkCount
}

func (c *GatewayClient) FetchNotebooks(ctx context.Context, apiKey string, count int, lastSort int64) (*NotebooksResp, error) {
	if count <= 0 {
		count = 20
	}
	payload := map[string]any{
		"api_name": "/user/notebooks",
		"count":    count,
	}
	if lastSort > 0 {
		payload["lastSort"] = lastSort
	}
	var out NotebooksResp
	if err := c.call(ctx, apiKey, payload, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// --- /book/bookmarklist ---

type BookmarkListResp struct {
	Updated []BookmarkItem `json:"updated"`
}

type BookmarkItem struct {
	BookmarkID string `json:"bookmarkId"`
	BookID     string `json:"bookId"`
	ChapterUID int    `json:"chapterUid"`
	MarkText   string `json:"markText"`
	CreateTime int64  `json:"createTime"`
	Type       int    `json:"type"`
}

func (c *GatewayClient) FetchBookmarks(ctx context.Context, apiKey, bookID string) (*BookmarkListResp, error) {
	payload := map[string]any{
		"api_name": "/book/bookmarklist",
		"bookId":   bookID,
	}
	var out BookmarkListResp
	if err := c.call(ctx, apiKey, payload, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// --- /review/list/mine ---

type MineReviewsResp struct {
	Reviews    []MineReviewWrapper `json:"reviews"`
	TotalCount int                 `json:"totalCount"`
	HasMore    int                 `json:"hasMore"`
	SyncKey    int64               `json:"synckey"`
}

type MineReviewWrapper struct {
	Review MineReviewItem `json:"review"`
}

type MineReviewItem struct {
	ReviewID    string `json:"reviewId"`
	Content     string `json:"content"`
	Abstract    string `json:"abstract"`
	CreateTime  int64  `json:"createTime"`
	ChapterName string `json:"chapterName"`
}

func (c *GatewayClient) FetchMineReviews(ctx context.Context, apiKey, bookID string, count int) (*MineReviewsResp, error) {
	if count <= 0 {
		count = 20
	}
	// Note: official notes.md specifies lowercase "bookid" for /review/list/mine.
	payload := map[string]any{
		"api_name": "/review/list/mine",
		"bookid":   bookID,
		"synckey":  0,
		"count":    count,
	}
	var out MineReviewsResp
	if err := c.call(ctx, apiKey, payload, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ValidateAPIKey checks whether an API key works against the official gateway.
func (c *GatewayClient) ValidateAPIKey(ctx context.Context, apiKey string) (*ReadDataDetail, error) {
	return c.FetchReadData(ctx, apiKey, ModeMonthly, 0)
}

// --- /shelf/sync (official shelf.md) ---

type ShelfResp struct {
	Books  []ShelfBook     `json:"books"`
	Albums []ShelfAlbum    `json:"albums,omitempty"`
	MP     json.RawMessage `json:"mp,omitempty"`
}

type ShelfBook struct {
	BookID         string `json:"bookId"`
	Title          string `json:"title"`
	Author         string `json:"author"`
	Category       string `json:"category,omitempty"`
	ReadUpdateTime int64  `json:"readUpdateTime,omitempty"`
	UpdateTime     int64  `json:"updateTime,omitempty"`
	FinishReading  int    `json:"finishReading,omitempty"`
	IsTop          int    `json:"isTop,omitempty"`
	Secret         int    `json:"secret,omitempty"` // 1 = private book, excluded from lockscreen
}

// ShelfAlbum mirrors the official shelf.md albums[] entry (audiobooks are managed as shelf books).
type ShelfAlbum struct {
	AlbumID        string           `json:"albumId,omitempty"`
	Name           string           `json:"name,omitempty"`
	AuthorName     string           `json:"authorName,omitempty"`
	UpdateTime     int64            `json:"updateTime,omitempty"`
	Finish         int              `json:"finish,omitempty"`
	Secret         int              `json:"secret,omitempty"`
	IsTop          int              `json:"isTop,omitempty"`
	ReadUpdateTime int64            `json:"lectureReadUpdateTime,omitempty"`
	AlbumInfo      *ShelfAlbumInfo  `json:"albumInfo,omitempty"`
	AlbumInfoExtra *ShelfAlbumExtra `json:"albumInfoExtra,omitempty"`
}

type ShelfAlbumInfo struct {
	AlbumID    string `json:"albumId"`
	Name       string `json:"name"`
	AuthorName string `json:"authorName"`
	UpdateTime int64  `json:"updateTime,omitempty"`
	Finish     int    `json:"finish,omitempty"`
}

type ShelfAlbumExtra struct {
	Secret                int   `json:"secret,omitempty"`
	LectureReadUpdateTime int64 `json:"lectureReadUpdateTime,omitempty"`
	IsTop                 int   `json:"isTop,omitempty"`
}

func (a ShelfAlbum) ResolvedID() string {
	if a.AlbumInfo != nil && a.AlbumInfo.AlbumID != "" {
		return a.AlbumInfo.AlbumID
	}
	return a.AlbumID
}

func (a ShelfAlbum) ResolvedTitle() string {
	if a.AlbumInfo != nil && a.AlbumInfo.Name != "" {
		return a.AlbumInfo.Name
	}
	return a.Name
}

func (a ShelfAlbum) ResolvedAuthor() string {
	if a.AlbumInfo != nil && a.AlbumInfo.AuthorName != "" {
		return a.AlbumInfo.AuthorName
	}
	return a.AuthorName
}

func (a ShelfAlbum) ResolvedUpdateTime() int64 {
	if a.AlbumInfoExtra != nil && a.AlbumInfoExtra.LectureReadUpdateTime > 0 {
		return a.AlbumInfoExtra.LectureReadUpdateTime
	}
	if a.ReadUpdateTime > 0 {
		return a.ReadUpdateTime
	}
	if a.AlbumInfo != nil && a.AlbumInfo.UpdateTime > 0 {
		return a.AlbumInfo.UpdateTime
	}
	return a.UpdateTime
}

func (a ShelfAlbum) IsPrivate() bool {
	if a.AlbumInfoExtra != nil {
		return a.AlbumInfoExtra.Secret == 1
	}
	return a.Secret == 1
}

func (a ShelfAlbum) IsPinned() bool {
	if a.AlbumInfoExtra != nil {
		return a.AlbumInfoExtra.IsTop == 1
	}
	return a.IsTop == 1
}

func (a ShelfAlbum) IsFinished() bool {
	if a.AlbumInfo != nil && a.AlbumInfo.Finish == 1 {
		return true
	}
	return a.Finish == 1
}

// HasMP reports whether the shelf has the special "文章收藏" entry (mp non-empty per shelf.md).
func (r *ShelfResp) HasMP() bool {
	if r == nil {
		return false
	}
	b := bytes.TrimSpace(r.MP)
	if len(b) == 0 {
		return false
	}
	switch string(b) {
	case "null", "{}", "[]", `""`:
		return false
	}
	return true
}

func (c *GatewayClient) FetchShelf(ctx context.Context, apiKey string) (*ShelfResp, error) {
	payload := map[string]any{
		"api_name": "/shelf/sync",
	}
	var out ShelfResp
	if err := c.call(ctx, apiKey, payload, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// --- /book/recommend (official discover.md) ---

type RecommendResp struct {
	Books []RecommendBook `json:"books"`
}

type RecommendBook struct {
	BookID    string     `json:"bookId"`
	Title     string     `json:"title"`
	Author    string     `json:"author"`
	Category  string     `json:"category,omitempty"`
	SearchIdx int        `json:"searchIdx,omitempty"`
	BookInfo  *BookBrief `json:"bookInfo,omitempty"`
}

func (b RecommendBook) ResolvedID() string {
	if b.BookID != "" {
		return b.BookID
	}
	if b.BookInfo != nil {
		return b.BookInfo.BookID
	}
	return ""
}

func (b RecommendBook) ResolvedTitle() string {
	if b.Title != "" {
		return b.Title
	}
	if b.BookInfo != nil {
		return b.BookInfo.Title
	}
	return ""
}

func (b RecommendBook) ResolvedAuthor() string {
	if b.Author != "" {
		return b.Author
	}
	if b.BookInfo != nil {
		return b.BookInfo.Author
	}
	return ""
}

func (c *GatewayClient) FetchRecommend(ctx context.Context, apiKey string, count, maxIdx int) (*RecommendResp, error) {
	if count <= 0 {
		count = 24
	}
	// Official discover.md requires top-level context describing the recommendation intent.
	payload := map[string]any{
		"api_name": "/book/recommend",
		"context":  "为我的 Kindle 墨水屏书架推荐一些好书",
		"count":    count,
	}
	if maxIdx > 0 {
		payload["maxIdx"] = maxIdx
	}
	var out RecommendResp
	if err := c.call(ctx, apiKey, payload, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// validateCoverURL restricts cover downloads to public HTTP(S) hosts, rejecting
// credentials, local hostnames, and private/loopback/link-local IP literals.
// HTTP is allowed because the official read API may return legacy cover URLs;
// cover requests carry no API Key or cookies.
func validateCoverURL(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, errors.New("empty cover url")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("invalid cover url: %w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil, errors.New("cover url must use http or https")
	}
	if u.User != nil {
		return nil, errors.New("cover url must not contain credentials")
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host == "" {
		return nil, errors.New("cover url missing host")
	}
	if strings.Contains(host, "%") || host == "localhost" ||
		strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
		return nil, errors.New("cover url host is not public")
	}
	if ip := net.ParseIP(host); ip != nil && !isPublicCoverIP(ip) {
		return nil, errors.New("cover url host is not public")
	}
	return u, nil
}

func isPublicCoverIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() || ip.IsMulticast() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsInterfaceLocalMulticast() {
		return false
	}
	if v4 := ip.To4(); v4 != nil {
		if v4[0] == 0 || (v4[0] == 100 && v4[1] >= 64 && v4[1] <= 127) {
			return false
		}
	}
	return true
}

// coverHTTPClient clones the client with redirect validation and a dialer that only
// connects to public IPs, preventing DNS rebinding into local/private networks.
func coverHTTPClient(base *http.Client) *http.Client {
	if base == nil {
		base = &http.Client{Timeout: httpTimeout}
	}
	cp := *base
	prevRedirect := base.CheckRedirect
	cp.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 4 {
			return errors.New("cover redirect limit exceeded")
		}
		if _, err := validateCoverURL(req.URL.String()); err != nil {
			return err
		}
		if prevRedirect != nil {
			return prevRedirect(req, via)
		}
		return nil
	}
	var tr *http.Transport
	switch t := base.Transport.(type) {
	case nil:
		if dt, ok := http.DefaultTransport.(*http.Transport); ok {
			tr = dt.Clone()
		}
	case *http.Transport:
		tr = t.Clone()
	}
	if tr != nil {
		dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
		tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			if ip := net.ParseIP(host); ip != nil {
				if !isPublicCoverIP(ip) {
					return nil, fmt.Errorf("cover host %s is not public", host)
				}
				return dialer.DialContext(ctx, network, addr)
			}
			ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil {
				return nil, err
			}
			var lastErr error
			rejected := 0
			for _, rec := range ips {
				if !isPublicCoverIP(rec.IP) {
					rejected++
					continue
				}
				conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(rec.IP.String(), port))
				if err == nil {
					return conn, nil
				}
				lastErr = err
			}
			if lastErr != nil {
				return nil, lastErr
			}
			if rejected > 0 {
				return nil, fmt.Errorf("cover host %s only resolves to %d non-public address(es)", host, rejected)
			}
			return nil, fmt.Errorf("cover host %s has no public address", host)
		}
		cp.Transport = tr
	}
	return &cp
}

// DownloadCover downloads and decodes a book cover image with a strict size cap.
func (c *GatewayClient) DownloadCover(ctx context.Context, rawURL string) (image.Image, error) {
	rawURL = strings.TrimSpace(rawURL)
	if _, err := validateCoverURL(rawURL); err != nil {
		return nil, err
	}
	// Prefer larger WeRead cover resolution when s_ thumbnail is returned,
	// falling back to the original URL if the upgraded variant is unavailable.
	upgraded := strings.Replace(rawURL, "/s_", "/t6_", 1)
	if upgraded != rawURL {
		if _, err := validateCoverURL(upgraded); err == nil {
			if img, err := c.downloadCoverURL(ctx, upgraded); err == nil {
				return img, nil
			}
		}
	}
	return c.downloadCoverURL(ctx, rawURL)
}

func (c *GatewayClient) downloadCoverURL(ctx context.Context, targetURL string) (image.Image, error) {
	if _, err := validateCoverURL(targetURL); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "WeReadHome-Kindle/1.0")
	client := coverHTTPClient(c.HTTPClient)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("cover HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	reader := bytes.NewReader(data)
	cfg, _, err := image.DecodeConfig(reader)
	if err != nil {
		return nil, err
	}
	if err := validateCoverImageConfig(cfg); err != nil {
		return nil, err
	}
	if _, err := reader.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	img, _, err := image.Decode(reader)
	if err != nil {
		return nil, err
	}
	return img, nil
}

const (
	maxCoverImageDimension = 4096
	maxCoverImagePixels    = 16_000_000
)

// validateCoverImageConfig rejects oversized decoded images before allocating
// the full pixel buffer. A small compressed payload (or a hostile image) can
// declare huge dimensions and exhaust Kindle memory during image.Decode.
func validateCoverImageConfig(cfg image.Config) error {
	if cfg.Width <= 0 || cfg.Height <= 0 {
		return fmt.Errorf("invalid cover dimensions %dx%d", cfg.Width, cfg.Height)
	}
	if cfg.Width > maxCoverImageDimension || cfg.Height > maxCoverImageDimension {
		return fmt.Errorf("cover dimensions too large: %dx%d", cfg.Width, cfg.Height)
	}
	if int64(cfg.Width)*int64(cfg.Height) > maxCoverImagePixels {
		return fmt.Errorf("cover pixel count too large: %dx%d", cfg.Width, cfg.Height)
	}
	return nil
}
