package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/iamzhangjinpeng/inkapps/pkg/screensaver"
)

type ConfigServer struct {
	mu       sync.Mutex
	cfgPath  string
	srv      *http.Server
	url      string
	host     string
	port     int
	fwOpened bool

	onConfigSaved func(cfg AppConfig)
	onOpenSite    func(site SitePreset)
}

func StartConfigServer(cfgPath string, onConfigSaved func(AppConfig), onOpenSite func(SitePreset)) (*ConfigServer, error) {
	ip := screensaver.LocalIPv4()
	if ip == "" {
		return nil, fmt.Errorf("未检测到局域网 Wi-Fi IP，请先连接 Wi-Fi")
	}
	ln, err := net.Listen("tcp", ":8899")
	if err != nil {
		ln, err = net.Listen("tcp", ":0")
		if err != nil {
			return nil, fmt.Errorf("启动配置服务失败: %w", err)
		}
	}
	port := ln.Addr().(*net.TCPAddr).Port

	cs := &ConfigServer{
		cfgPath:       cfgPath,
		port:          port,
		url:           fmt.Sprintf("http://%s:%d", ip, port),
		host:          fmt.Sprintf("%s:%d", ip, port),
		fwOpened:      screensaver.OpenFirewallPort(port),
		onConfigSaved: onConfigSaved,
		onOpenSite:    onOpenSite,
	}
	cs.srv = &http.Server{
		Handler:           cs.handler(),
		ReadHeaderTimeout: 10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	go func() {
		if err := cs.srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			log.Printf("config-server: serve error: %v", err)
		}
	}()
	log.Printf("config-server: listening on %s", cs.url)
	return cs, nil
}

func (cs *ConfigServer) URL() string {
	if cs == nil {
		return ""
	}
	return cs.url
}

func (cs *ConfigServer) Close() {
	if cs == nil {
		return
	}
	cs.mu.Lock()
	srv := cs.srv
	cs.srv = nil
	fwOpened := cs.fwOpened
	cs.fwOpened = false
	port := cs.port
	cs.mu.Unlock()

	if srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		if err := srv.Shutdown(ctx); err != nil {
			_ = srv.Close()
		}
		cancel()
	}
	if fwOpened {
		screensaver.CloseFirewallPort(port)
	}
	log.Printf("config-server: stopped")
}

func (cs *ConfigServer) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", cs.handleIndex)
	mux.HandleFunc("/api/config", cs.handleConfig)
	mux.HandleFunc("/api/open", cs.handleOpen)
	return mux
}

func (cs *ConfigServer) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = io.WriteString(w, inkWebConfigHTML)
}

func writeJSONResp(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// allowAPIWrite rejects cross-site browser requests and DNS-rebinding attempts against the
// JSON write endpoints. A JSON Content-Type makes cross-origin fetch() take the CORS
// preflight path (which this server never approves); the Host/Origin checks are a second
// line of defence for clients that skip preflight or forge headers.
func (cs *ConfigServer) allowAPIWrite(w http.ResponseWriter, r *http.Request) bool {
	ct := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))
	if !strings.HasPrefix(ct, "application/json") {
		writeJSONResp(w, http.StatusUnsupportedMediaType, map[string]any{"ok": false, "error": "仅支持 JSON 请求"})
		return false
	}
	if cs.host != "" && !strings.EqualFold(r.Host, cs.host) {
		writeJSONResp(w, http.StatusForbidden, map[string]any{"ok": false, "error": "请求来源无效"})
		return false
	}
	if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" && !strings.EqualFold(origin, cs.url) {
		writeJSONResp(w, http.StatusForbidden, map[string]any{"ok": false, "error": "请求来源无效"})
		return false
	}
	return true
}

func (cs *ConfigServer) handleConfig(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		cs.mu.Lock()
		cfg := loadConfig(cs.cfgPath)
		cs.mu.Unlock()
		writeJSONResp(w, http.StatusOK, map[string]any{"ok": true, "config": cfg})

	case http.MethodPost:
		if !cs.allowAPIWrite(w, r) {
			return
		}
		var req struct {
			Config     AppConfig `json:"config"`
			OpenSiteID string    `json:"open_site_id"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 64*1024)).Decode(&req); err != nil {
			writeJSONResp(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "JSON 格式错误"})
			return
		}
		if len(req.Config.Sites) == 0 {
			writeJSONResp(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "至少保留一个站点"})
			return
		}
		for _, s := range req.Config.Sites {
			if _, err := validateSiteURL(s.URL); err != nil {
				writeJSONResp(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
				return
			}
		}
		cfg := normalizeConfig(req.Config)
		if req.OpenSiteID != "" {
			for _, s := range cfg.Sites {
				if s.ID == req.OpenSiteID {
					cfg.ActiveSiteID = s.ID
					break
				}
			}
		}

		cs.mu.Lock()
		err := saveConfig(cs.cfgPath, cfg)
		cs.mu.Unlock()
		if err != nil {
			writeJSONResp(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "保存配置失败: " + err.Error()})
			return
		}
		if cs.onConfigSaved != nil {
			cs.onConfigSaved(cfg)
		}
		if req.OpenSiteID != "" && cs.onOpenSite != nil {
			cs.onOpenSite(cfg.ActiveSite())
		}
		writeJSONResp(w, http.StatusOK, map[string]any{"ok": true, "config": cfg})

	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (cs *ConfigServer) handleOpen(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !cs.allowAPIWrite(w, r) {
		return
	}
	var req struct {
		SiteID string `json:"site_id"`
		URL    string `json:"url"`
		Name   string `json:"name"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 8192)).Decode(&req); err != nil {
		writeJSONResp(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "请求格式错误"})
		return
	}

	cs.mu.Lock()
	cfg := loadConfig(cs.cfgPath)
	var target SitePreset
	found := false

	if req.SiteID != "" {
		for _, s := range cfg.Sites {
			if s.ID == req.SiteID {
				target = s
				cfg.ActiveSiteID = s.ID
				found = true
				break
			}
		}
	} else if strings.TrimSpace(req.URL) != "" {
		u, err := validateSiteURL(req.URL)
		if err != nil {
			cs.mu.Unlock()
			writeJSONResp(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		name := strings.TrimSpace(req.Name)
		if name == "" {
			name = displayHost(u)
		}
		target = SitePreset{
			ID:          fmt.Sprintf("site-%d", time.Now().Unix()),
			Name:        name,
			URL:         u,
			ScaleFactor: "2.0",
			DesktopUA:   true,
			KeepAwake:   false,
		}
		cfg.Sites = append([]SitePreset{target}, cfg.Sites...)
		cfg.ActiveSiteID = target.ID
		found = true
	}

	if !found {
		cs.mu.Unlock()
		writeJSONResp(w, http.StatusNotFound, map[string]any{"ok": false, "error": "未找到目标站点"})
		return
	}
	cfg = normalizeConfig(cfg)
	target = cfg.ActiveSite()
	if err := saveConfig(cs.cfgPath, cfg); err != nil {
		cs.mu.Unlock()
		writeJSONResp(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "保存失败"})
		return
	}
	cs.mu.Unlock()

	if cs.onConfigSaved != nil {
		cs.onConfigSaved(cfg)
	}
	if cs.onOpenSite != nil {
		cs.onOpenSite(target)
	}
	writeJSONResp(w, http.StatusOK, map[string]any{"ok": true, "config": cfg, "opened": target})
}
