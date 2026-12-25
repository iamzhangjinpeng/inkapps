package main

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"strings"

	"github.com/iamzhangjinpeng/inkapps/pkg/fsutil"
)

const (
	maxConfigSites = 100
	maxSiteNameLen = 120
	maxSiteURLLen  = 2048
)

type SitePreset struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	URL         string `json:"url"`
	ScaleFactor string `json:"scale_factor,omitempty"`
	DesktopUA   bool   `json:"desktop_ua"`
	KeepAwake   bool   `json:"keep_awake"`
}

type AppConfig struct {
	ActiveSiteID string       `json:"active_site_id"`
	UIMode       string       `json:"ui_mode"` // "auto" | "lite" | "kpp_stop"
	Sites        []SitePreset `json:"sites"`
}

func defaultSites() []SitePreset {
	return []SitePreset{
		{
			ID:          "weread",
			Name:        "微信读书墨水屏",
			URL:         "https://ink.weread.qq.com",
			ScaleFactor: "2.0",
			DesktopUA:   true,
			KeepAwake:   false,
		},
		{
			ID:          "douban-read",
			Name:        "豆瓣阅读",
			URL:         "https://read.douban.com/ebooks/",
			ScaleFactor: "2.0",
			DesktopUA:   false,
			KeepAwake:   false,
		},
		{
			ID:          "tophub",
			Name:        "今日热榜",
			URL:         "https://tophub.today",
			ScaleFactor: "2.0",
			DesktopUA:   false,
			KeepAwake:   false,
		},
		{
			ID:          "sspai",
			Name:        "少数派",
			URL:         "https://sspai.com",
			ScaleFactor: "2.0",
			DesktopUA:   false,
			KeepAwake:   false,
		},
		{
			ID:          "thepaper",
			Name:        "澎湃新闻",
			URL:         "https://m.thepaper.cn",
			ScaleFactor: "2.0",
			DesktopUA:   false,
			KeepAwake:   false,
		},
	}
}

func defaultConfig() AppConfig {
	return AppConfig{
		ActiveSiteID: "weread",
		UIMode:       "auto",
		Sites:        defaultSites(),
	}
}

func validateSiteURL(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", fmt.Errorf("网址不能为空")
	}
	if len(s) > maxSiteURLLen {
		return "", fmt.Errorf("网址长度超过上限")
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("网址格式无效: %s", raw)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", fmt.Errorf("仅支持 http 或 https 网址")
	}
	return u.String(), nil
}

func sanitizeScale(raw string) string {
	switch strings.TrimSpace(raw) {
	case "1", "1.0":
		return "1.0"
	case "1.25":
		return "1.25"
	case "1.5":
		return "1.5"
	case "1.75":
		return "1.75"
	case "2", "2.0":
		return "2.0"
	case "2.5":
		return "2.5"
	case "3", "3.0":
		return "3.0"
	default:
		return "2.0"
	}
}

func sanitizeSiteID(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	var b strings.Builder
	for _, r := range raw {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func normalizeConfig(cfg AppConfig) AppConfig {
	if cfg.UIMode != "auto" && cfg.UIMode != "lite" && cfg.UIMode != "kpp_stop" {
		cfg.UIMode = "auto"
	}
	seen := make(map[string]bool)
	cleaned := make([]SitePreset, 0, len(cfg.Sites))
	for i, s := range cfg.Sites {
		if len(cleaned) >= maxConfigSites {
			break
		}
		u, err := validateSiteURL(s.URL)
		if err != nil {
			continue
		}
		id := sanitizeSiteID(s.ID)
		if id == "" || seen[id] {
			id = fmt.Sprintf("site-%d", i+1)
			for seen[id] {
				id += "x"
			}
		}
		seen[id] = true
		name := strings.TrimSpace(s.Name)
		if name == "" {
			name = displayHost(u)
		}
		if rs := []rune(name); len(rs) > maxSiteNameLen {
			name = string(rs[:maxSiteNameLen])
		}
		cleaned = append(cleaned, SitePreset{
			ID:          id,
			Name:        name,
			URL:         u,
			ScaleFactor: sanitizeScale(s.ScaleFactor),
			DesktopUA:   s.DesktopUA,
			KeepAwake:   s.KeepAwake,
		})
	}
	if len(cleaned) == 0 {
		cleaned = defaultSites()
	}
	cfg.Sites = cleaned

	foundActive := false
	for _, s := range cfg.Sites {
		if s.ID == cfg.ActiveSiteID {
			foundActive = true
			break
		}
	}
	if !foundActive {
		cfg.ActiveSiteID = cfg.Sites[0].ID
	}
	return cfg
}

func (c AppConfig) ActiveSite() SitePreset {
	for _, s := range c.Sites {
		if s.ID == c.ActiveSiteID {
			return s
		}
	}
	if len(c.Sites) > 0 {
		return c.Sites[0]
	}
	return defaultSites()[0]
}

func loadConfig(path string) AppConfig {
	if path == "" {
		return defaultConfig()
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return defaultConfig()
	}
	var cfg AppConfig
	if err := json.Unmarshal(b, &cfg); err != nil {
		return defaultConfig()
	}
	return normalizeConfig(cfg)
}

func saveConfig(path string, cfg AppConfig) error {
	cfg = normalizeConfig(cfg)
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	return fsutil.WithLock("inkweb-config", func() error {
		return fsutil.AtomicWriteFile(path, b, 0o644)
	})
}

func displayHost(rawURL string) string {
	if u, err := url.Parse(rawURL); err == nil && u.Host != "" {
		return u.Host
	}
	return rawURL
}
