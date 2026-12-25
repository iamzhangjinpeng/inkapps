package main

import (
	"image"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/iamzhangjinpeng/inkapps/pkg/ui"
)

func TestParseCustomFileBOMAndComments(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "custom_quotes.txt")
	content := "\xef\xbb\xbf  # comment after BOM and spaces\n" +
		"// another comment\n" +
		"\n" +
		"慢慢来，比较快。 | Going slowly is faster. | 随笔\n" +
		"只写一句中文\n" +
		"   | missing zh ignored\n"
	if err := os.WriteFile(p, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	got := parseCustomFile(p, "custom", "自定义语录")
	if len(got) != 2 {
		t.Fatalf("expected 2 quotes, got %d: %+v", len(got), got)
	}
	if got[0].ZH != "慢慢来，比较快。" || got[0].EN != "Going slowly is faster." || got[0].Source != "随笔" {
		t.Errorf("unexpected first quote: %+v", got[0])
	}
	if got[1].ZH != "只写一句中文" || got[1].Source != "自定义语录" {
		t.Errorf("unexpected second quote: %+v", got[1])
	}

	// Rock lyrics format uses 2nd column as source.
	rp := filepath.Join(dir, "rock_lyrics.txt")
	if err := os.WriteFile(rp, []byte("如此生活三十年 | 万能青年旅店\n无出处歌词\n"), 0644); err != nil {
		t.Fatal(err)
	}
	rock := parseCustomFile(rp, "rock", "摇滚歌词")
	if len(rock) != 2 || rock[0].Source != "万能青年旅店" || rock[0].EN != "" || rock[1].Source != "摇滚歌词" {
		t.Errorf("unexpected rock quotes: %+v", rock)
	}

	// Missing file returns nil cleanly.
	if missing := parseCustomFile(filepath.Join(dir, "nonexistent.txt"), "custom", "自定义语录"); len(missing) != 0 {
		t.Errorf("expected empty slice for missing file, got %d", len(missing))
	}
}

func TestLoadStatePreservesDefaultFullRefresh(t *testing.T) {
	dir := t.TempDir()
	// Partial JSON omitting full_refresh should keep default true
	if err := os.WriteFile(filepath.Join(dir, "state.json"), []byte(`{"mode":"rock","card_style":"dark"}`), 0644); err != nil {
		t.Fatal(err)
	}
	eng := NewQuoteEngine(dir)
	if !eng.FullRefresh() {
		t.Errorf("expected FullRefresh default true to be preserved when omitted from JSON")
	}
	if eng.Mode() != ModeRock || eng.CardStyle() != StyleDark {
		t.Errorf("unexpected loaded state: mode=%q style=%q", eng.Mode(), eng.CardStyle())
	}
}

func TestSetModeReturnValueAndSaveState(t *testing.T) {
	dir := t.TempDir()
	eng := NewQuoteEngine(dir)
	if eng.Mode() != ModeMixed {
		t.Fatalf("expected default mode %q, got %q", ModeMixed, eng.Mode())
	}
	// No-op on same mode or invalid mode.
	if eng.SetMode(ModeMixed) {
		t.Errorf("SetMode with current mode should return false")
	}
	if eng.SetMode("invalid") {
		t.Errorf("SetMode with invalid mode should return false")
	}
	// Actual mode change returns true and persists via SaveState.
	if !eng.SetMode(ModeClassic) {
		t.Errorf("SetMode changing to classic should return true")
	}
	eng.SetCardStyle(StyleDark)
	eng.SetFullRefresh(false)
	eng.DrawNext()
	eng.SaveState()

	reloaded := NewQuoteEngine(dir)
	if reloaded.Mode() != ModeClassic || reloaded.CardStyle() != StyleDark || reloaded.FullRefresh() {
		t.Fatalf("reloaded state mismatch: mode=%q style=%q full=%v", reloaded.Mode(), reloaded.CardStyle(), reloaded.FullRefresh())
	}
}

func TestQuoteDeckNoImmediateRepeat(t *testing.T) {
	eng := NewQuoteEngine(t.TempDir())
	first := eng.DrawNext()
	second := eng.DrawNext()
	if first.ZH == "" || second.ZH == "" {
		t.Fatalf("expected non-empty quotes")
	}
	if first.ZH == second.ZH {
		t.Errorf("expected consecutive draws from shuffled deck not to repeat %q", first.ZH)
	}
}

func TestRenderCardLayoutsAndSettingsBounds(t *testing.T) {
	fb, err := ui.LoadSystemFonts()
	if err != nil {
		t.Skipf("fonts unavailable: %v", err)
	}
	defer fb.Close()

	eng := NewQuoteEngine("")
	now := time.Date(2026, 12, 15, 14, 30, 0, 0, time.Local)
	q := Quote{
		ZH:     "答案不在这一页，继续往前翻。",
		EN:     "The answer is not on this page; keep turning.",
		Source: "答案之书",
		Kind:   "classic",
	}

	sizes := [][2]int{
		{480, 648},
		{1072, 1448},
		{1448, 1072},
		{800, 600},
	}
	for _, sz := range sizes {
		w, h := sz[0], sz[1]
		bounds := image.Rect(0, 0, w, h)
		for _, style := range []string{StyleCalendar, StyleDark} {
			// Card without settings menu
			l := RenderCard(fb, w, h, q, style, now, false, eng)
			if !l.CardRect.In(bounds) {
				t.Errorf("%dx%d %s: CardRect %v outside canvas %v", w, h, style, l.CardRect, bounds)
			}
			if !l.PanelRect.Empty() || len(l.SettingsHits) != 0 {
				t.Errorf("%dx%d %s: expected empty settings when showMenu=false", w, h, style)
			}

			// Card with settings menu
			lm := RenderCard(fb, w, h, q, style, now, true, eng)
			if lm.PanelRect.Empty() || !lm.PanelRect.In(bounds) {
				t.Errorf("%dx%d %s: PanelRect %v outside canvas %v", w, h, style, lm.PanelRect, bounds)
			}
			if len(lm.SettingsHits) == 0 {
				t.Errorf("%dx%d %s: SettingsHits empty", w, h, style)
			}
			for _, hit := range lm.SettingsHits {
				if hit.Rect.Empty() || !hit.Rect.In(lm.PanelRect) {
					t.Errorf("%dx%d %s: settings hit %q %v outside PanelRect %v", w, h, style, hit.Action, hit.Rect, lm.PanelRect)
				}
			}
		}
	}
}
