package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/iamzhangjinpeng/inkapps/pkg/fsutil"
)

const (
	OrientPortrait  = "portrait"
	OrientLandscape = "landscape"
)

// Config 小六壬的持久化设置（只保留跨会话有意义的项）。
type Config struct {
	Orientation string `json:"orientation"` // "portrait" | "landscape"
}

func defaultConfig() Config {
	return Config{Orientation: OrientPortrait}
}

// ConfigStore 读写 data-dir 下的 config.json，读写失败时回退默认值。
type ConfigStore struct {
	dir string
	cfg Config
}

// NewConfigStore 从 dir/config.json 加载设置；dir 为空时仅使用内存默认值。
func NewConfigStore(dir string) *ConfigStore {
	s := &ConfigStore{dir: dir, cfg: defaultConfig()}
	if dir == "" {
		return s
	}
	data, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil {
		return s
	}
	var c Config
	if json.Unmarshal(data, &c) != nil {
		return s
	}
	if c.Orientation != OrientLandscape {
		c.Orientation = OrientPortrait
	}
	s.cfg = c
	return s
}

func (s *ConfigStore) Orientation() string {
	if s.cfg.Orientation == OrientLandscape {
		return OrientLandscape
	}
	return OrientPortrait
}

func (s *ConfigStore) SetOrientation(o string) {
	if o != OrientLandscape {
		o = OrientPortrait
	}
	if s.cfg.Orientation == o {
		return
	}
	s.cfg.Orientation = o
	s.save()
}

func (s *ConfigStore) save() {
	if s.dir == "" {
		return
	}
	if err := fsutil.AtomicWriteJSON(filepath.Join(s.dir, "config.json"), s.cfg, 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "xiaoliuren: save config failed: %v\n", err)
	}
}
