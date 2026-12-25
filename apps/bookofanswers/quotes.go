package main

import (
	"bufio"
	_ "embed"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/iamzhangjinpeng/inkapps/pkg/fsutil"
)

//go:embed data/default_answers.json
var embeddedAnswersJSON []byte

const (
	ModeMixed   = "mixed"
	ModeClassic = "classic"
	ModeRock    = "rock"

	StyleCalendar = "calendar"
	StyleDark     = "dark"
)

type Quote struct {
	ZH     string `json:"zh"`
	EN     string `json:"en,omitempty"`
	Source string `json:"source"`
	Kind   string `json:"kind"` // classic | rock | custom
}

type PersistedState struct {
	Mode        string `json:"mode"`
	CardStyle   string `json:"card_style"`
	FullRefresh bool   `json:"full_refresh"`
	DeckMode    string `json:"deck_mode"`
	PoolSize    int    `json:"pool_size"`
	Queue       []int  `json:"queue"`
	LastIndex   int    `json:"last_index"`
}

type QuoteEngine struct {
	dataDir    string
	classic    []Quote
	rock       []Quote
	custom     []Quote
	customRock []Quote

	state PersistedState
	rng   *rand.Rand
}

const customQuotesTemplate = `# 《答案之书》自定义扩展语录
# 每行一条语录，以 # 或 // 开头的行为注释，空行会被自动忽略。
# 支持以下格式：
#   1. 纯文本单行：慢慢来，比较快。
#   2. 中英双语（以 | 分隔）：慢慢来，比较快。 | Going slowly is the faster way.
#   3. 指定出处（可选第三段）：慢慢来，比较快。 | Going slowly is the faster way. | 随笔
#
# 在下方添加属于你自己的句子：
`

func NewQuoteEngine(dataDir string) *QuoteEngine {
	e := &QuoteEngine{
		dataDir: dataDir,
		state: PersistedState{
			Mode:        ModeMixed,
			CardStyle:   StyleCalendar,
			FullRefresh: true,
			LastIndex:   -1,
		},
		rng: rand.New(rand.NewSource(time.Now().UnixNano())),
	}

	e.loadEmbedded()
	e.loadState()
	e.ensureCustomTemplate()
	e.loadExternalQuotes()
	return e
}

func (e *QuoteEngine) loadEmbedded() {
	var all []Quote
	if err := json.Unmarshal(embeddedAnswersJSON, &all); err != nil || len(all) == 0 {
		e.classic = []Quote{
			{ZH: "答案不在这一页，继续往前翻。", EN: "The answer is not on this page; keep turning.", Source: "答案之书", Kind: "classic"},
			{ZH: "不必急着在今晚做决定。", EN: "There is no need to decide tonight.", Source: "答案之书", Kind: "classic"},
			{ZH: "风向正在改变，再等一等。", EN: "The wind is shifting; wait a little longer.", Source: "答案之书", Kind: "classic"},
		}
		return
	}
	for _, q := range all {
		if q.Kind == "rock" {
			e.rock = append(e.rock, q)
		} else {
			if q.Kind == "" {
				q.Kind = "classic"
			}
			if q.Source == "" {
				q.Source = "答案之书"
			}
			e.classic = append(e.classic, q)
		}
	}
}

func (e *QuoteEngine) statePath() string {
	if e.dataDir == "" {
		return ""
	}
	return filepath.Join(e.dataDir, "state.json")
}

func (e *QuoteEngine) loadState() {
	p := e.statePath()
	if p == "" {
		return
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return
	}
	st := e.state
	if err := json.Unmarshal(b, &st); err != nil {
		return
	}
	if !isValidMode(st.Mode) {
		st.Mode = ModeMixed
	}
	if st.CardStyle != StyleDark {
		st.CardStyle = StyleCalendar
	}
	e.state = st
}

func (e *QuoteEngine) SaveState() {
	p := e.statePath()
	if p == "" {
		return
	}
	if err := fsutil.AtomicWriteJSON(p, e.state, 0644); err != nil {
		fmt.Fprintf(os.Stderr, "bookofanswers: save state failed: %v\n", err)
	}
}

func (e *QuoteEngine) ensureCustomTemplate() {
	if e.dataDir == "" {
		return
	}
	_ = os.MkdirAll(e.dataDir, 0755)
	p := filepath.Join(e.dataDir, "custom_quotes.txt")
	if _, err := os.Stat(p); os.IsNotExist(err) {
		_ = os.WriteFile(p, []byte(customQuotesTemplate), 0644)
	}
}

func (e *QuoteEngine) loadExternalQuotes() {
	if e.dataDir == "" {
		return
	}
	e.custom = parseCustomFile(filepath.Join(e.dataDir, "custom_quotes.txt"), "custom", "自定义语录")
	e.customRock = parseCustomFile(filepath.Join(e.dataDir, "rock_lyrics.txt"), "rock", "摇滚歌词")
}

func parseCustomFile(path, kind, defaultSource string) []Quote {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()

	var out []Quote
	sc := bufio.NewScanner(f)
	first := true
	for sc.Scan() {
		raw := sc.Text()
		if first {
			raw = strings.TrimPrefix(raw, "\xef\xbb\xbf")
			first = false
		}
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "//") {
			continue
		}
		parts := strings.Split(line, "|")
		for i := range parts {
			parts[i] = strings.TrimSpace(parts[i])
		}
		if parts[0] == "" {
			continue
		}
		q := Quote{ZH: parts[0], Source: defaultSource, Kind: kind}
		if kind == "rock" {
			if len(parts) >= 2 && parts[1] != "" {
				q.Source = parts[1]
			}
		} else {
			if len(parts) >= 2 && parts[1] != "" {
				q.EN = parts[1]
			}
			if len(parts) >= 3 && parts[2] != "" {
				q.Source = parts[2]
			}
		}
		out = append(out, q)
	}
	if err := sc.Err(); err != nil {
		fmt.Fprintf(os.Stderr, "bookofanswers: read %s failed: %v\n", path, err)
	}
	return out
}

func isValidMode(m string) bool {
	switch m {
	case ModeMixed, ModeClassic, ModeRock:
		return true
	default:
		return false
	}
}

func (e *QuoteEngine) Mode() string      { return e.state.Mode }
func (e *QuoteEngine) CardStyle() string { return e.state.CardStyle }
func (e *QuoteEngine) FullRefresh() bool { return e.state.FullRefresh }

func (e *QuoteEngine) SetMode(mode string) bool {
	if !isValidMode(mode) || e.state.Mode == mode {
		return false
	}
	e.state.Mode = mode
	e.state.Queue = nil
	e.state.DeckMode = ""
	e.state.PoolSize = 0
	e.SaveState()
	return true
}

func (e *QuoteEngine) SetCardStyle(style string) {
	if style != StyleDark {
		style = StyleCalendar
	}
	if e.state.CardStyle == style {
		return
	}
	e.state.CardStyle = style
	e.SaveState()
}

func (e *QuoteEngine) SetFullRefresh(v bool) {
	if e.state.FullRefresh == v {
		return
	}
	e.state.FullRefresh = v
	e.SaveState()
}

func (e *QuoteEngine) activePool() []Quote {
	switch e.state.Mode {
	case ModeClassic:
		return e.classic
	case ModeRock:
		pool := make([]Quote, 0, len(e.rock)+len(e.customRock))
		pool = append(pool, e.rock...)
		pool = append(pool, e.customRock...)
		if len(pool) > 0 {
			return pool
		}
		return e.classic
	default: // ModeMixed: classic + custom + rock
		pool := make([]Quote, 0, len(e.classic)+len(e.custom)+len(e.rock)+len(e.customRock))
		pool = append(pool, e.classic...)
		pool = append(pool, e.custom...)
		pool = append(pool, e.rock...)
		pool = append(pool, e.customRock...)
		return pool
	}
}

// DrawNext pops the next quote from the Fisher-Yates shuffle deck without replacement.
func (e *QuoteEngine) DrawNext() Quote {
	pool := e.activePool()
	if len(pool) == 0 {
		return Quote{ZH: "答案不在这一页，继续往前翻。", EN: "The answer is not on this page; keep turning.", Source: "答案之书", Kind: "classic"}
	}

	if e.state.DeckMode != e.state.Mode || e.state.PoolSize != len(pool) || len(e.state.Queue) == 0 {
		q := make([]int, len(pool))
		for i := range q {
			q[i] = i
		}
		e.rng.Shuffle(len(q), func(i, j int) { q[i], q[j] = q[j], q[i] })
		// Avoid immediate repeat across deck boundary.
		if len(q) > 1 && q[len(q)-1] == e.state.LastIndex {
			q[0], q[len(q)-1] = q[len(q)-1], q[0]
		}
		e.state.DeckMode = e.state.Mode
		e.state.PoolSize = len(pool)
		e.state.Queue = q
	}

	idx := e.state.Queue[len(e.state.Queue)-1]
	e.state.Queue = e.state.Queue[:len(e.state.Queue)-1]
	if idx < 0 || idx >= len(pool) {
		idx = 0
	}
	e.state.LastIndex = idx
	return pool[idx]
}
