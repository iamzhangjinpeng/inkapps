package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iamzhangjinpeng/inkapps/pkg/ui"
)

func TestArtistMatchScore(t *testing.T) {
	cases := []struct {
		query, cand string
		minScore    int
		maxScore    int
	}{
		{"赵雷", "赵雷", 100, 100},
		{"周杰伦", "Jay Chou (周杰伦)", 90, 90},
		{"痛仰", "痛仰乐队", 90, 90},
		{"痛仰乐队", "痛仰", 90, 90},
		{"旅行团", "旅行团乐队", 90, 90},
		{"旅行团乐队", "旅行团", 90, 90},
		{"旅行团乐队", "旅行团 & 房东的猫", 72, 75},
		{"周杰伦", "周杰伦 & 费玉清", 75, 75},
		{"Coldplay", "Coldplay", 100, 100},
		{"不存在的乐队", "周杰伦", 0, 0},
		{"a", "abc", 0, 0},
	}
	for _, tc := range cases {
		got := artistMatchScore(tc.query, tc.cand)
		if got < tc.minScore || got > tc.maxScore {
			t.Errorf("artistMatchScore(%q, %q) = %d, want [%d, %d]", tc.query, tc.cand, got, tc.minScore, tc.maxScore)
		}
	}
}

func TestFilterArtistTracksPopularityOrder(t *testing.T) {
	raw := []itunesTrack{
		{WrapperType: "track", Kind: "song", TrackID: 1, ArtistID: 100, ArtistName: "痛仰乐队", TrackName: "再见杰克 (Live)", ArtworkURL100: "https://is1-ssl.mzstatic.com/a/100x100bb.jpg"},
		{WrapperType: "track", Kind: "song", TrackID: 2, ArtistID: 100, ArtistName: "痛仰乐队", TrackName: "公路之歌", ArtworkURL100: "https://is1-ssl.mzstatic.com/b/100x100bb.jpg"},
		{WrapperType: "track", Kind: "song", TrackID: 3, ArtistID: 100, ArtistName: "痛仰乐队", TrackName: "西湖 (伴奏)", ArtworkURL100: "https://is1-ssl.mzstatic.com/c/100x100bb.jpg"},
		{WrapperType: "track", Kind: "song", TrackID: 4, ArtistID: 100, ArtistName: "痛仰乐队", TrackName: "再见杰克", ArtworkURL100: "https://is1-ssl.mzstatic.com/d/100x100bb.jpg"},
		{WrapperType: "track", Kind: "song", TrackID: 5, ArtistID: 999, ArtistName: "Tribute to 痛仰", TrackName: "公路之歌 (Cover Version)", ArtworkURL100: "https://is1-ssl.mzstatic.com/e/100x100bb.jpg"},
	}

	tracks, canon, aid := filterArtistTracks(raw, "痛仰", 0)
	if aid != 100 || canon != "痛仰乐队" {
		t.Fatalf("unexpected primary artist: canon=%q aid=%d", canon, aid)
	}
	if len(tracks) != 3 {
		t.Fatalf("expected 3 deduplicated tracks (2 studio + 1 non-original demoted), got %d: %+v", len(tracks), tracks)
	}
	// Studio original tracks must rank ahead of Live and Karaoke/伴奏 while preserving iTunes order
	if tracks[0].TrackID != 2 || tracks[1].TrackID != 4 {
		t.Errorf("expected studio tracks [2, 4] first, got [%d, %d]", tracks[0].TrackID, tracks[1].TrackID)
	}
}

func TestMatchArtistEntitiesTypoGuard(t *testing.T) {
	entities := []itunesArtistEntity{
		{WrapperType: "artist", ArtistID: 42, ArtistName: "Re-TROS"},
	}
	// Without Stage-1 song corroboration, 0-score entity must be rejected
	if got := matchArtistEntities(entities, "不存在的乐队", map[int64]bool{999: true}); len(got) != 0 {
		t.Fatalf("expected bogus query to be rejected, got %+v", got)
	}
	// With Stage-1 song corroboration, romanized band alias is accepted
	if got := matchArtistEntities(entities, "重塑雕像的权利", map[int64]bool{42: true}); len(got) != 1 || got[0].ArtistID != 42 {
		t.Fatalf("expected corroborated alias to pass, got %+v", got)
	}
}

func TestCleanTrackTitle(t *testing.T) {
	cases := map[string]string{
		"再见杰克 (Live at Beijing)":       "再见杰克",
		"Love Song of the 80s)":        "Love Song of the 80s",
		"山丘 - Single Version":          "山丘",
		"杀死那个石家庄人 (Remastered (2020))": "杀死那个石家庄人",
		"(Untitled)":                   "(Untitled)",
		"  [Intro]  ":                  "[Intro]",
	}
	for in, want := range cases {
		if got := cleanTrackTitle(in); got != want {
			t.Errorf("cleanTrackTitle(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestParseLyricLinesBOMAndCreditFiltering(t *testing.T) {
	lrc := "\xef\xbb\xbf[ti:吉他之歌]\n" +
		"[00:01.00]作词：李宗盛\n" +
		"[00:02.00]木吉他：张三\n" +
		"[00:03.00]吉他 李四\n" +
		"[00:04.00]lyricist: bob\n" +
		"[00:05.00]Arranged by Alice\n" +
		"[00:10.00]背着我的吉他去流浪\n" +
		"[00:15.00]风吹过鼓手沉默的广场\n"

	lines := parseLyricLines(lrc)
	if len(lines) != 2 {
		t.Fatalf("expected 2 non-credit lyric lines, got %d: %+v", len(lines), lines)
	}
	if lines[0].text != "背着我的吉他去流浪" {
		t.Errorf("expected lyric line with '吉他' preserved, got %q", lines[0].text)
	}
	if lines[1].text != "风吹过鼓手沉默的广场" {
		t.Errorf("expected lyric line with '鼓手' preserved, got %q", lines[1].text)
	}
}

func TestEnsureWallpaperEmptyCacheDir(t *testing.T) {
	store := NewArtistStore("")
	if _, _, _, err := store.EnsureWallpaper(context.Background(), false, "", time.Second); err == nil {
		t.Errorf("expected error for empty cacheDir")
	}
}

func TestSelectBestLyrics(t *testing.T) {
	lrc := strings.Join([]string{
		"[ti:山丘]",
		"[00:01.00]作词：李宗盛",
		"[00:02.00]作曲：李宗盛",
		"[00:10.00]想说却还没说的 还很多",
		"[00:15.00]攒着是因为想写成歌",
		"[00:25.00]越过山丘 虽然已白了头",
		"[00:30.00]喋喋不休 时不我予的哀愁",
		"[00:40.00]还未如愿见着不朽 就把自己先搞丢",
		"[00:50.00]越过山丘 虽然已白了头",
		"[00:55.00]喋喋不休 时不我予的哀愁",
		"[01:10.00]oh oh oh",
	}, "\n")

	picked := selectBestLyrics(lrc)
	if len(picked) < 2 || len(picked) > 3 {
		t.Fatalf("expected 2-3 lyric lines, got %d: %v", len(picked), picked)
	}
	for _, ln := range picked {
		if strings.Contains(ln, "作词") || strings.Contains(ln, "作曲") {
			t.Errorf("credit line leaked into picked lyrics: %q", ln)
		}
	}
}

func TestContainsHanAndKana(t *testing.T) {
	if !containsHan("陈奕迅") || containsKana("陈奕迅") {
		t.Errorf("expected Chinese detection for 陈奕迅")
	}
	if !containsKana("一体どうしよう") {
		t.Errorf("expected Japanese kana detection")
	}
	if containsHan("Coldplay") || containsKana("Coldplay") {
		t.Errorf("expected ASCII detection for Coldplay")
	}
}

func TestEncodeQR(t *testing.T) {
	urls := []string{
		"http://10.0.0.1:8899",                                   // V2-M (20 bytes)
		"http://192.168.1.42:8899",                               // V2-M (24 bytes)
		"http://192.168.100.254:8899/manage",                     // V3-M (34 bytes)
		"http://192.168.100.254:8899/" + strings.Repeat("a", 30), // V4-L (59 bytes)
	}
	for _, u := range urls {
		q := ui.EncodeQR(u)
		if q == nil {
			t.Fatalf("EncodeQR(%q) returned nil", u)
		}
		// Verify top-left finder center (3,3) is black and separator (7,0) is white
		if !q.At(3, 3) || q.At(7, 0) {
			t.Errorf("EncodeQR(%q) finder/separator invalid", u)
		}
	}
	if q := ui.EncodeQR(strings.Repeat("x", 100)); q != nil {
		t.Errorf("expected nil for payload exceeding V4-L capacity")
	}
}

func TestArtistStoreSanitizeAndPersistence(t *testing.T) {
	dir := t.TempDir()
	store := NewArtistStore(dir)

	if err := store.AddArtist("# comment"); err == nil {
		t.Errorf("expected comment-prefixed artist to be rejected")
	}
	if err := store.AddArtist("测试乐队\n恶意行"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "artists.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "\n恶意行\n") {
		t.Errorf("newline injection occurred in artists.txt")
	}
}
