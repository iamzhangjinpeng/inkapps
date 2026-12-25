package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/rand"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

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

func fetchLyrics3Tier(ctx context.Context, artist, track string, timeout time.Duration) ([]string, string) {
	if ctx == nil {
		ctx = context.Background()
	}
	deadline := time.Now().Add(timeout)
	cleanTrack := cleanTrackTitle(track)

	type tier struct {
		name string
		fn   func(ctx context.Context, artist, track string, timeout time.Duration) string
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
		if ctx.Err() != nil {
			break
		}
		rem := time.Until(deadline)
		if rem <= 1500*time.Millisecond {
			break
		}
		if raw := t.fn(ctx, artist, cleanTrack, minDuration(5*time.Second, rem)); raw != "" {
			if picked := selectBestLyrics(raw); len(picked) > 0 {
				return picked, t.name
			}
		}
	}

	return nil, "fallback"
}

func fetchLyricsLRCLIB(ctx context.Context, artist, track string, timeout time.Duration) string {
	q := url.Values{}
	q.Set("track_name", track)
	q.Set("artist_name", artist)
	b, err := httpGetPinned(ctx, "https://lrclib.net/api/search?"+q.Encode(), []string{"lrclib.net"}, maxJSONBytes, timeout)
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

func fetchLyricsKugou(ctx context.Context, artist, track string, timeout time.Duration) string {
	deadline := time.Now().Add(timeout)
	q := url.Values{}
	q.Set("ver", "1")
	q.Set("man", "yes")
	q.Set("client", "mobi")
	q.Set("keyword", artist+" - "+track)
	b, err := httpGetPinned(ctx, "https://krcs.kugou.com/search?"+q.Encode(), []string{"krcs.kugou.com", "lyrics.kugou.com"}, maxJSONBytes, minDuration(3*time.Second, time.Until(deadline)))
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
		if ctx.Err() != nil {
			break
		}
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
		db, err := httpGetPinned(ctx, "https://lyrics.kugou.com/download?"+dq.Encode(), []string{"lyrics.kugou.com"}, maxJSONBytes, minDuration(3*time.Second, time.Until(deadline)))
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

func fetchLyricsNetEase(ctx context.Context, artist, track string, timeout time.Duration) string {
	deadline := time.Now().Add(timeout)
	q := url.Values{}
	q.Set("s", artist+" "+track)
	q.Set("type", "1")
	q.Set("limit", "5")
	b, err := httpGetPinned(ctx, "https://music.163.com/api/search/get/web?"+q.Encode(), []string{"music.163.com", "music.netease.com"}, maxJSONBytes, minDuration(3*time.Second, time.Until(deadline)))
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
		if ctx.Err() != nil {
			break
		}
		u := fmt.Sprintf("https://music.163.com/api/song/lyric?id=%d&lv=1&tv=-1", sr.Result.Songs[i].ID)
		lb, err := httpGetPinned(ctx, u, []string{"music.163.com", "music.netease.com"}, maxJSONBytes, minDuration(3*time.Second, time.Until(deadline)))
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
	raw = strings.TrimPrefix(raw, "\xef\xbb\xbf")
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	raw = strings.ReplaceAll(raw, "\r", "\n")
	var out []lyricLine
	for _, line := range strings.Split(raw, "\n") {
		s := strings.TrimSpace(strings.TrimPrefix(line, "\xef\xbb\xbf"))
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

var (
	reRoleCreditColon = regexp.MustCompile(`(?:吉他|贝斯|鼓手|和声|发行|出品|录音)\s*[:：]`)
	reRoleCreditHead  = regexp.MustCompile(`^(?:(?:木|电|箱|节奏|主音|合声|伴唱)?(?:吉他|贝斯|鼓手|和声|发行|出品|录音))(?:\s*[:：]|\s+\S)`)
	reEngCredit       = regexp.MustCompile(`(?i)(?:^|[\s/])(?:lyricist|lyrics\s+by|composer|composed\s+by|producer|produced\s+by|arranged(?:\s+by)?|arranger|mixed\s+by|mastered\s+by)(?:\s*[:：]|\s+\S|$)`)
)

func isCreditLine(s string) bool {
	strictCredits := []string{"作词", "作曲", "编曲", "制作人", "混音", "母带", "监制", "词：", "曲：", "词:", "曲:"}
	for _, kw := range strictCredits {
		if strings.Contains(s, kw) {
			return true
		}
	}
	if reRoleCreditColon.MatchString(s) || reRoleCreditHead.MatchString(s) {
		return true
	}
	return reEngCredit.MatchString(s)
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
	orig := strings.TrimSpace(s)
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
	if s == "" {
		return orig
	}
	return s
}
