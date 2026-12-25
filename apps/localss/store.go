package main

import (
	"encoding/json"
	"fmt"
	"image"
	"math/rand"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/iamzhangjinpeng/inkapps/pkg/fsutil"
	"github.com/iamzhangjinpeng/inkapps/pkg/screensaver"
)

const (
	OrderShuffle    = "shuffle"
	OrderSequential = "sequential"
)

type Config struct {
	ImagesDir string `json:"images_dir,omitempty"` // custom directory (defaults to /mnt/us/screensavers)
	Order     string `json:"order"`                // shuffle | sequential
	Fit       string `json:"fit"`                  // fill | contain
	Dither    bool   `json:"dither"`               // 16-level Floyd-Steinberg dithering
	LastIndex int    `json:"last_index"`           // last displayed image index
}

type ImageStore struct {
	mu         sync.Mutex
	dataDir    string
	defaultDir string
	cfg        Config
	rng        *rand.Rand
}

func NewImageStore(dataDir, defaultImagesDir string) *ImageStore {
	if defaultImagesDir == "" {
		defaultImagesDir = "/mnt/us/screensavers"
	}
	s := &ImageStore{
		dataDir:    dataDir,
		defaultDir: defaultImagesDir,
		cfg: Config{
			ImagesDir: defaultImagesDir,
			Order:     OrderShuffle,
			Fit:       screensaver.FitFill,
			Dither:    true,
			LastIndex: -1,
		},
		rng: rand.New(rand.NewSource(time.Now().UnixNano())),
	}
	s.LoadConfig()
	return s
}

func (s *ImageStore) configPath() string {
	if s.dataDir == "" {
		return ""
	}
	return filepath.Join(s.dataDir, "config.json")
}

func (s *ImageStore) LoadConfig() {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.configPath()
	if p == "" {
		return
	}
	_ = fsutil.WithLock("localss-config", func() error {
		s.loadConfigFromDiskLocked()
		return nil
	})
}

func (s *ImageStore) loadConfigFromDiskLocked() {
	p := s.configPath()
	if p == "" {
		return
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return
	}
	c := s.cfg
	if err := json.Unmarshal(b, &c); err != nil {
		return
	}
	if c.ImagesDir == "" {
		c.ImagesDir = s.defaultDir
	}
	if c.Order != OrderSequential {
		c.Order = OrderShuffle
	}
	if c.Fit != screensaver.FitContain {
		c.Fit = screensaver.FitFill
	}
	s.cfg = c
}

func (s *ImageStore) saveConfigToDiskLocked() {
	p := s.configPath()
	if p == "" {
		return
	}
	if err := fsutil.AtomicWriteJSON(p, s.cfg, 0644); err != nil {
		fmt.Fprintf(os.Stderr, "localss: save config %s failed: %v\n", p, err)
	}
}

func (s *ImageStore) SaveConfig() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.configPath() == "" {
		return
	}
	_ = fsutil.WithLock("localss-config", func() error {
		s.saveConfigToDiskLocked()
		return nil
	})
}

func (s *ImageStore) updateConfig(fn func(*Config)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.configPath() == "" {
		fn(&s.cfg)
		return
	}
	_ = fsutil.WithLock("localss-config", func() error {
		s.loadConfigFromDiskLocked()
		fn(&s.cfg)
		s.saveConfigToDiskLocked()
		return nil
	})
}

func (s *ImageStore) Order() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.Order
}

func (s *ImageStore) Fit() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.Fit
}

func (s *ImageStore) Dither() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.Dither
}

func (s *ImageStore) ImagesDir() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cfg.ImagesDir != "" {
		return s.cfg.ImagesDir
	}
	return s.defaultDir
}

func (s *ImageStore) SetImagesDir(dir string) {
	dir = filepath.Clean(strings.TrimSpace(dir))
	if dir == "" || dir == "." {
		dir = s.defaultDir
	}
	s.updateConfig(func(c *Config) {
		if c.ImagesDir != dir {
			c.ImagesDir = dir
			c.LastIndex = -1
		}
	})
}

func (s *ImageStore) SetOrder(v string) {
	if v != OrderSequential {
		v = OrderShuffle
	}
	s.updateConfig(func(c *Config) {
		c.Order = v
	})
}

func (s *ImageStore) SetFit(v string) {
	if v != screensaver.FitContain {
		v = screensaver.FitFill
	}
	s.updateConfig(func(c *Config) {
		c.Fit = v
	})
}

func (s *ImageStore) SetDither(v bool) {
	s.updateConfig(func(c *Config) {
		c.Dither = v
	})
}

// EnsureImagesDir creates the configured images directory if missing.
func (s *ImageStore) EnsureImagesDir() {
	dir := s.ImagesDir()
	if dir == "" {
		return
	}
	_ = os.MkdirAll(dir, 0755)
}

// ScanImages lists all supported PNG/JPEG files in the active ImagesDir sorted by name (ignoring dotfiles).
func (s *ImageStore) ScanImages() []string {
	return countImagesInDir(s.ImagesDir())
}

func countImagesInDir(dir string) []string {
	if dir == "" {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, ent := range entries {
		if ent.IsDir() {
			continue
		}
		name := ent.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		ext := strings.ToLower(filepath.Ext(name))
		if ext == ".png" || ext == ".jpg" || ext == ".jpeg" {
			out = append(out, filepath.Join(dir, name))
		}
	}
	sort.Strings(out)
	return out
}

// DirCandidate represents a selectable image folder discovered on Kindle storage.
type DirCandidate struct {
	Path  string
	Label string
	Count int
}

var skipScanDirs = map[string]bool{
	"system":       true,
	"dictionaries": true,
	"audible":      true,
	"voice":        true,
	"fonts":        true,
	"extensions":   true,
	"kmc":          true,
	"kterm":        true,
	"libkh":        true,
	"zdroid-kpw4":  true,
	"documents":    true,
}

// DiscoverImageDirs scans /mnt/us up to 2 levels deep (skipping system/plugin/.sdr folders)
// to find directories containing PNG/JPG images, plus always includes the active & default dirs.
func (s *ImageStore) DiscoverImageDirs(root string) []DirCandidate {
	if root == "" {
		root = "/mnt/us"
	}
	seen := map[string]bool{}
	var out []DirCandidate

	addDir := func(p string, force bool) {
		p = filepath.Clean(p)
		if seen[p] {
			return
		}
		imgs := countImagesInDir(p)
		if !force && len(imgs) == 0 {
			return
		}
		seen[p] = true
		label := strings.TrimPrefix(p, root)
		if label == "" {
			label = p
		}
		out = append(out, DirCandidate{
			Path:  p,
			Label: label,
			Count: len(imgs),
		})
	}

	// Always include current configured dir and default /mnt/us/screensavers.
	addDir(s.ImagesDir(), true)
	addDir(s.defaultDir, true)

	// Scan 2 levels under root (e.g. /mnt/us/wallpaper, /mnt/us/koreader/screenshots)
	l1Entries, err := os.ReadDir(root)
	if err == nil {
		for _, e1 := range l1Entries {
			if !e1.IsDir() {
				continue
			}
			n1 := e1.Name()
			if strings.HasPrefix(n1, ".") || strings.HasSuffix(n1, ".sdr") || skipScanDirs[n1] {
				continue
			}
			p1 := filepath.Join(root, n1)
			addDir(p1, n1 == "wallpaper" || n1 == "screensavers")

			l2Entries, err := os.ReadDir(p1)
			if err != nil {
				continue
			}
			for _, e2 := range l2Entries {
				if !e2.IsDir() {
					continue
				}
				n2 := e2.Name()
				if strings.HasPrefix(n2, ".") || strings.HasSuffix(n2, ".sdr") {
					continue
				}
				if n1 == "koreader" && n2 != "screenshots" {
					continue
				}
				addDir(filepath.Join(p1, n2), false)
			}
		}
	}

	// Sort: active dir first, then directories with images (descending count), then path.
	active := filepath.Clean(s.ImagesDir())
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Path == active {
			return true
		}
		if out[j].Path == active {
			return false
		}
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Path < out[j].Path
	})
	return out
}

func scanRootFor(imagesDir string) string {
	clean := filepath.Clean(strings.TrimSpace(imagesDir))
	if clean == "" || clean == "." {
		return "/mnt/us"
	}
	if clean == "/mnt/us" || strings.HasPrefix(clean, "/mnt/us/") {
		return "/mnt/us"
	}
	parent := filepath.Dir(clean)
	if parent == "" || parent == "." {
		return clean
	}
	return parent
}

// RenderNextForDaemon reloads latest config, selects the next image, and renders it for sleep display.
func (s *ImageStore) RenderNextForDaemon(w, h int) (*image.Gray, error) {
	s.LoadConfig()
	s.mu.Lock()
	dir := s.cfg.ImagesDir
	if dir == "" {
		dir = s.defaultDir
	}
	order := s.cfg.Order
	fit := s.cfg.Fit
	dither := s.cfg.Dither
	last := s.cfg.LastIndex
	s.mu.Unlock()

	images := countImagesInDir(dir)
	if len(images) == 0 {
		return nil, fmt.Errorf("no PNG/JPG images found in %s", dir)
	}

	n := len(images)
	if last < -1 || last >= n {
		last = -1
	}

	var startIdx int
	if order == OrderShuffle && n > 1 {
		s.mu.Lock()
		if last == -1 {
			startIdx = s.rng.Intn(n)
		} else {
			step := 1 + s.rng.Intn(n-1)
			startIdx = (last + step) % n
		}
		s.mu.Unlock()
	} else {
		startIdx = (last + 1) % n
	}

	var lastErr error
	for attempt := 0; attempt < n; attempt++ {
		idx := (startIdx + attempt) % n
		path := images[idx]
		src, err := screensaver.DecodeImageFile(path)
		if err != nil {
			lastErr = fmt.Errorf("decode %s: %w", filepath.Base(path), err)
			continue
		}
		gray := screensaver.RenderImageToGray(src, w, h, fit, dither)
		s.updateConfig(func(c *Config) {
			if c.ImagesDir == dir {
				c.LastIndex = idx
			}
		})
		return gray, nil
	}
	return nil, fmt.Errorf("all %d images failed to decode: %w", n, lastErr)
}
