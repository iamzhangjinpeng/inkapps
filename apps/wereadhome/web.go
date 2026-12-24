package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"html/template"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/iamzhangjinpeng/inkapps/pkg/screensaver"
)

// ConfigWebServer runs a temporary local-Wi-Fi HTTP server so the user can paste their
// official WeRead Skill API Key (obtained from https://weread.qq.com/r/weread-skills)
// from a phone browser without typing on Kindle.
type ConfigWebServer struct {
	store     *WeReadStore
	srv       *http.Server
	url       string
	port      int
	fwOpened  bool
	csrfToken string
	onUpdated func(msg string)
}

func generateCSRFToken() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err == nil {
		return hex.EncodeToString(b[:])
	}
	return fmt.Sprintf("%x", time.Now().UnixNano())
}

func newConfigWebServer(store *WeReadStore, onUpdated func(msg string)) *ConfigWebServer {
	return &ConfigWebServer{
		store:     store,
		csrfToken: generateCSRFToken(),
		onUpdated: onUpdated,
	}
}

func (ws *ConfigWebServer) validCSRF(token string) bool {
	if ws.csrfToken == "" || len(token) != len(ws.csrfToken) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(token), []byte(ws.csrfToken)) == 1
}

func (ws *ConfigWebServer) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		ws.renderPage(w, r.URL.Query().Get("msg"))
	})
	mux.HandleFunc("/save", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		if !ws.validCSRF(r.FormValue("csrf")) {
			http.Error(w, "页面会话已过期，请刷新页面后重试", http.StatusForbidden)
			return
		}
		key := strings.TrimSpace(r.FormValue("api_key"))
		if key == "" {
			http.Redirect(w, r, "/?msg="+template.URLQueryEscaper("请输入微信读书官方 API Key（格式如 wrk-...）"), http.StatusSeeOther)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
		defer cancel()
		detail, err := ws.store.client.ValidateAPIKey(ctx, key)
		if err != nil {
			http.Redirect(w, r, "/?msg="+template.URLQueryEscaper("API Key 校验失败："+err.Error()), http.StatusSeeOther)
			return
		}
		if err := ws.store.SetAPIKey(key); err != nil {
			http.Redirect(w, r, "/?msg="+template.URLQueryEscaper("保存失败："+err.Error()), http.StatusSeeOther)
			return
		}
		if detail != nil {
			ws.store.PutStat(ModeMonthly, 0, detail)
		}
		if ws.onUpdated != nil {
			ws.onUpdated("API Key 已保存，正在同步阅读数据...")
		}
		http.Redirect(w, r, "/?msg="+template.URLQueryEscaper("已保存并验证通过！Kindle 正在同步你的微信读书数据。"), http.StatusSeeOther)
	})
	mux.HandleFunc("/clear", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		if !ws.validCSRF(r.FormValue("csrf")) {
			http.Error(w, "页面会话已过期，请刷新页面后重试", http.StatusForbidden)
			return
		}
		_ = ws.store.ClearCredentialsAndCache()
		if ws.onUpdated != nil {
			ws.onUpdated("已清除 API Key 与本地缓存")
		}
		http.Redirect(w, r, "/?msg="+template.URLQueryEscaper("已清除本机 API Key 与全部阅读缓存"), http.StatusSeeOther)
	})
	return mux
}

func StartConfigWebServer(store *WeReadStore, onUpdated func(msg string)) (*ConfigWebServer, error) {
	ip := screensaver.LocalIPv4()
	if ip == "" {
		return nil, fmt.Errorf("未检测到局域网 Wi-Fi IP，请先连接 Wi-Fi")
	}
	ln, err := net.Listen("tcp", ":8901")
	if err != nil {
		ln, err = net.Listen("tcp", ":0")
		if err != nil {
			return nil, fmt.Errorf("启动局域网配置页失败: %w", err)
		}
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ws := newConfigWebServer(store, onUpdated)
	ws.url = fmt.Sprintf("http://%s:%d", ip, port)
	ws.port = port
	ws.fwOpened = screensaver.OpenFirewallPort(port)
	ws.srv = &http.Server{
		Handler:           ws.handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      20 * time.Second,
	}
	go func() {
		_ = ws.srv.Serve(ln)
	}()
	return ws, nil
}

func (ws *ConfigWebServer) URL() string {
	if ws == nil {
		return ""
	}
	return ws.url
}

func (ws *ConfigWebServer) Close() {
	if ws == nil {
		return
	}
	if ws.srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = ws.srv.Shutdown(ctx)
	}
	if ws.fwOpened {
		screensaver.CloseFirewallPort(ws.port)
		ws.fwOpened = false
	}
}

var configPageTmpl = template.Must(template.New("cfg").Parse(`<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1,maximum-scale=1">
<title>WeRead Home · API Key 配置</title>
<style>
*{box-sizing:border-box}
body{margin:0;padding:18px 14px 40px;background:#f5f6f8;color:#111827;font-family:-apple-system,BlinkMacSystemFont,"PingFang SC","Helvetica Neue",sans-serif;font-size:15px;line-height:1.5}
.wrap{max-width:520px;margin:0 auto}
.card{background:#fff;border:1px solid #e5e7eb;border-radius:16px;padding:18px;margin-bottom:14px;box-shadow:0 1px 3px rgba(0,0,0,.04)}
h1{margin:0 0 6px;font-size:20px;letter-spacing:-.2px}
.sub{margin:0;color:#6b7280;font-size:13.5px}
.banner{padding:11px 13px;border-radius:12px;margin-bottom:14px;font-size:13.5px;border:1px solid #bbf7d0;background:#f0fdf4;color:#15803d}
.banner.err{border-color:#fecaca;background:#fef2f2;color:#b91c1c}
.step{display:flex;gap:10px;margin:12px 0;align-items:flex-start}
.num{width:24px;height:24px;border-radius:999px;background:#111827;color:#fff;font-size:12px;font-weight:700;display:flex;align-items:center;justify-content:center;flex-shrink:0;margin-top:2px}
.btn-link{display:inline-block;margin-top:8px;padding:9px 14px;border-radius:10px;background:#111827;color:#fff;text-decoration:none;font-size:13.5px;font-weight:600}
input[type=text]{width:100%;height:44px;padding:0 12px;border-radius:11px;border:1px solid #d1d5db;font-size:14.5px;margin:10px 0 12px;font-family:ui-monospace,SFMono-Regular,Menlo,monospace}
.btn{width:100%;height:44px;border:none;border-radius:11px;background:#111827;color:#fff;font-size:15px;font-weight:600;cursor:pointer}
.btn-danger{background:#fff;color:#dc2626;border:1px solid #fecaca;margin-top:8px}
.status{font-size:13px;color:#4b5563;background:#f9fafb;padding:9px 12px;border-radius:10px;border:1px solid #e5e7eb;margin-bottom:12px}
.note{font-size:12.5px;color:#6b7280;margin:10px 0 0}
</style>
</head>
<body>
<div class="wrap">
  <div class="card">
    <h1>WeRead Home · Kindle</h1>
    <p class="sub">通过微信读书官方 Skill API Key 连接你的个人阅读统计与划线</p>
  </div>

  {{if .Msg}}
  <div class="banner{{if .IsErr}} err{{end}}">{{.Msg}}</div>
  {{end}}

  <div class="card">
    <div class="step">
      <span class="num">1</span>
      <div>
        <div>前往微信读书官方页面扫码登录并复制个人 API Key（格式如 <code>wrk-...</code>）：</div>
        <a class="btn-link" href="{{.OfficialURL}}" target="_blank" rel="noopener">打开微信读书官方获取页 ↗</a>
      </div>
    </div>
    <div class="step">
      <span class="num">2</span>
      <div>将复制的 API Key 粘贴到下方并保存：</div>
    </div>

    {{if .MaskedKey}}
    <div class="status">当前已配置 Key：<code>{{.MaskedKey}}</code></div>
    {{end}}

    <form method="post" action="/save">
      <input type="hidden" name="csrf" value="{{.CSRF}}">
      <input type="text" name="api_key" placeholder="wrk-xxxxxxxxxxxxxxxx" autocomplete="off" spellcheck="false" required>
      <button class="btn" type="submit">校验并保存到 Kindle</button>
    </form>

    {{if .MaskedKey}}
    <form method="post" action="/clear" onsubmit="return confirm('确认清除本机保存的 API Key 与全部缓存数据？');">
      <input type="hidden" name="csrf" value="{{.CSRF}}">
      <button class="btn btn-danger" type="submit">清除 API Key 与本地缓存</button>
    </form>
    {{end}}

    <p class="note">隐私说明：API Key 仅保存在你的 Kindle 本地（权限 0600），只直连微信读书官方 Agent Gateway，不经过任何第三方中转服务器。</p>
  </div>
</div>
</body>
</html>`))

func (ws *ConfigWebServer) renderPage(w http.ResponseWriter, msg string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	isErr := msg != "" && !strings.HasPrefix(msg, "已保存") && !strings.HasPrefix(msg, "已清除")
	_ = configPageTmpl.Execute(w, struct {
		OfficialURL string
		MaskedKey   string
		Msg         string
		IsErr       bool
		CSRF        string
	}{
		OfficialURL: wereadSkillPage,
		MaskedKey:   ws.store.MaskedAPIKey(),
		Msg:         msg,
		IsErr:       isErr,
		CSRF:        ws.csrfToken,
	})
}
