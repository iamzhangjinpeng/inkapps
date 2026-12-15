package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseCustomFileBOMAndComments(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "custom_quotes.txt")
	content := "\xef\xbb\xbf  # comment after BOM and spaces\n" +
		"// another comment\n" +
		"\n" +
		"慢慢来，比较快。 | Going slowly is faster. | 随笔\n" +
		"只写一句中文\n"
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
