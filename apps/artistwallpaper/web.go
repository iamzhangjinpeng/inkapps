package main

import (
	"context"
	"fmt"
	"html/template"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/iamzhangjinpeng/inkapps/pkg/lanhttp"
	"github.com/iamzhangjinpeng/inkapps/pkg/screensaver"
)

// validateArtistFn allows offline unit tests to stub iTunes validation.
var validateArtistFn = ValidateArtistOnITunes

// WebManager runs a temporary local-Wi-Fi HTTP server so the user can add/validate/delete
// artists using their phone keyboard, then shuts down immediately when closed.
type WebManager struct {
	store       *ArtistStore
	srv         *http.Server
	url         string
	host        string
	port        int
	fwOpened    bool
	csrfToken   string
	pairToken   string
	validateSem chan struct{}
	onChange    func(triggerArtist string)
	onActivity  func()
}

func newWebManager(store *ArtistStore, onChange func(triggerArtist string)) (*WebManager, error) {
	csrf, err := lanhttp.GenerateToken(16)
	if err != nil {
		return nil, err
	}
	pair, err := lanhttp.GenerateToken(8)
	if err != nil {
		return nil, err
	}
	return &WebManager{
		store:       store,
		csrfToken:   csrf,
		pairToken:   pair,
		validateSem: make(chan struct{}, 2),
		onChange:    onChange,
	}, nil
}

func (wm *WebManager) validCSRF(token string) bool {
	return lanhttp.ConstantTimeEqual(token, wm.csrfToken)
}

func (wm *WebManager) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		wm.renderPage(w, wm.store, r.URL.Query().Get("msg"))
	})
	mux.HandleFunc("/add", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		if !wm.validCSRF(r.FormValue("csrf")) {
			http.Error(w, "页面会话已过期，请刷新页面后重试", http.StatusForbidden)
			return
		}
		name := sanitizeArtistInput(r.FormValue("name"))
		if name == "" {
			http.Redirect(w, r, "/?msg="+template.URLQueryEscaper("请输入有效的歌手或乐队名称"), http.StatusSeeOther)
			return
		}
		select {
		case wm.validateSem <- struct{}{}:
			defer func() { <-wm.validateSem }()
		case <-r.Context().Done():
			return
		default:
			http.Redirect(w, r, "/?msg="+template.URLQueryEscaper("正在校验其他歌手，请稍候再试"), http.StatusSeeOther)
			return
		}
		canonical, count, err := validateArtistFn(r.Context(), name, 10*time.Second)
		if err != nil {
			http.Redirect(w, r, "/?msg="+template.URLQueryEscaper("iTunes 校验失败："+err.Error()), http.StatusSeeOther)
			return
		}
		saveName := name
		if err := wm.store.AddArtist(saveName); err != nil {
			http.Redirect(w, r, "/?msg="+template.URLQueryEscaper(err.Error()), http.StatusSeeOther)
			return
		}
		if wm.onChange != nil {
			wm.onChange("")
		}
		msg := fmt.Sprintf("已添加「%s」（iTunes 匹配 %s，%d 首热门曲）", saveName, canonical, count)
		http.Redirect(w, r, "/?msg="+template.URLQueryEscaper(msg), http.StatusSeeOther)
	})
	mux.HandleFunc("/del", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		if !wm.validCSRF(r.FormValue("csrf")) {
			http.Error(w, "页面会话已过期，请刷新页面后重试", http.StatusForbidden)
			return
		}
		msg := "已删除"
		name := strings.TrimSpace(r.FormValue("name"))
		if name != "" {
			if err := wm.store.RemoveArtist(name); err != nil {
				msg = "删除失败：" + err.Error()
			} else {
				msg = fmt.Sprintf("已删除「%s」", name)
				if wm.onChange != nil {
					wm.onChange("")
				}
			}
		}
		http.Redirect(w, r, "/?msg="+template.URLQueryEscaper(msg), http.StatusSeeOther)
	})
	mux.HandleFunc("/draw", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		if !wm.validCSRF(r.FormValue("csrf")) {
			http.Error(w, "页面会话已过期，请刷新页面后重试", http.StatusForbidden)
			return
		}
		name := strings.TrimSpace(r.FormValue("name"))
		if wm.onChange != nil {
			wm.onChange(name)
		}
		http.Redirect(w, r, "/?msg="+template.URLQueryEscaper("已通知 Kindle 生成壁纸"), http.StatusSeeOther)
	})

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lanhttp.SetSecurityHeaders(w)
		switch r.URL.Path {
		case "/", "/add", "/del", "/draw":
		default:
			http.NotFound(w, r)
			return
		}
		if !lanhttp.SameOrigin(r, wm.host) {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		ok, setCookieRedirect := lanhttp.CheckPairAuth(w, r, wm.pairToken)
		if !ok {
			http.Error(w, "请使用 Kindle 屏幕上的二维码重新扫码访问", http.StatusUnauthorized)
			return
		}
		if wm.onActivity != nil {
			wm.onActivity()
		}
		if setCookieRedirect {
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func StartWebManager(store *ArtistStore, onChange func(triggerArtist string), onActivity func()) (*WebManager, error) {
	ip := screensaver.LocalIPv4()
	if ip == "" {
		return nil, fmt.Errorf("未检测到局域网 Wi-Fi IP，请先连接 Wi-Fi")
	}

	wm, err := newWebManager(store, onChange)
	if err != nil {
		return nil, fmt.Errorf("初始化安全令牌失败: %w", err)
	}
	wm.onActivity = onActivity

	ln, err := net.Listen("tcp", net.JoinHostPort(ip, "8902"))
	if err != nil {
		ln, err = net.Listen("tcp", net.JoinHostPort(ip, "0"))
		if err != nil {
			return nil, fmt.Errorf("启动局域网服务失败: %w", err)
		}
	}
	port := ln.Addr().(*net.TCPAddr).Port

	wm.host = net.JoinHostPort(ip, strconv.Itoa(port))
	wm.url = fmt.Sprintf("http://%s/?%s=%s", wm.host, lanhttp.PairQueryParam, wm.pairToken)
	wm.port = port
	wm.fwOpened = screensaver.OpenFirewallPort("artistwallpaper", port)

	wm.srv = &http.Server{
		Handler:           wm.handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      20 * time.Second,
	}
	go func() {
		_ = wm.srv.Serve(ln)
	}()
	return wm, nil
}

func (wm *WebManager) URL() string {
	if wm == nil {
		return ""
	}
	return wm.url
}

func (wm *WebManager) Close() {
	if wm == nil {
		return
	}
	if wm.srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if err := wm.srv.Shutdown(ctx); err != nil {
			_ = wm.srv.Close()
		}
	}
	if wm.fwOpened {
		screensaver.CloseFirewallPort("artistwallpaper", wm.port)
		wm.fwOpened = false
	}
}

var webPageTmpl = template.Must(template.New("page").Parse(`<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1,maximum-scale=1,viewport-fit=cover">
<title>摇滚封面 · 歌手管理</title>
<style>
:root{
  --bg:#f4f5f7;--surface:#ffffff;--surface-2:#f0f2f5;--border:#e5e7eb;
  --text:#111827;--muted:#6b7280;--accent:#2563eb;--accent-soft:#eff6ff;
  --danger:#dc2626;--danger-soft:#fef2f2;--ok:#16a34a;--ok-soft:#f0fdf4;--ok-border:#bbf7d0;
  --danger-border:#fecaca;
  --music-bg:#ede9fe;--music-fg:#6d28d9;
  --shadow:0 1px 2px rgba(15,23,42,.05);
  --radius:14px;
}
[data-theme="dark"]{
  --bg:#0f1115;--surface:#181b22;--surface-2:#222631;--border:#2b303c;
  --text:#f3f4f6;--muted:#9ca3af;--accent:#3b82f6;--accent-soft:rgba(59,130,246,.16);
  --danger:#f87171;--danger-soft:rgba(248,113,113,.15);--danger-border:rgba(248,113,113,.3);
  --ok:#4ade80;--ok-soft:rgba(74,222,128,.14);--ok-border:rgba(74,222,128,.28);
  --music-bg:rgba(139,92,246,.18);--music-fg:#a78bfa;
  --shadow:0 1px 3px rgba(0,0,0,.35);
}
*{box-sizing:border-box;-webkit-tap-highlight-color:transparent}
html,body{margin:0;padding:0;background:var(--bg);color:var(--text);font-family:-apple-system,BlinkMacSystemFont,"SF Pro Text","PingFang SC","Helvetica Neue",sans-serif;font-size:15px;line-height:1.45}
button,input{font:inherit;color:inherit}
button{cursor:pointer}

/* Top sticky header */
.topbar{position:sticky;top:0;z-index:30;background:var(--surface);border-bottom:1px solid var(--border);padding:10px 14px;display:flex;align-items:center;justify-content:space-between;gap:10px}
.brand{display:flex;align-items:center;gap:9px;font-weight:700;font-size:17px;letter-spacing:-.2px;min-width:0}
.brand-ico{width:30px;height:30px;border-radius:9px;background:var(--music-bg);color:var(--music-fg);display:flex;align-items:center;justify-content:center;flex-shrink:0}
.brand-count{font-size:12px;font-weight:600;padding:2px 8px;border-radius:999px;background:var(--surface-2);color:var(--muted);flex-shrink:0}
.top-actions{display:flex;align-items:center;gap:6px;flex-shrink:0}

.btn{display:inline-flex;align-items:center;justify-content:center;gap:5px;padding:7px 12px;border-radius:10px;border:1px solid var(--border);background:var(--surface);color:var(--text);font-size:13.5px;font-weight:600;transition:background .15s,border-color .15s,opacity .15s}
.btn:active{transform:scale(.97)}
.btn:disabled{opacity:.6;cursor:not-allowed;transform:none}
.btn-primary{background:var(--accent);border-color:var(--accent);color:#fff}
.btn-soft{background:var(--accent-soft);border-color:transparent;color:var(--accent)}
.btn-danger-solid{background:var(--danger);border-color:var(--danger);color:#fff}
.btn-icon{width:34px;height:34px;padding:0}

.wrap{max-width:640px;margin:0 auto;padding:12px 14px calc(32px + env(safe-area-inset-bottom))}

/* Status Banner */
.banner{display:flex;align-items:flex-start;gap:10px;padding:11px 12px;border-radius:12px;margin-bottom:12px;font-size:13.5px;font-weight:500;line-height:1.45;border:1px solid var(--ok-border);background:var(--ok-soft);color:var(--ok)}
.banner.err{border-color:var(--danger-border);background:var(--danger-soft);color:var(--danger)}
.banner-ico{flex-shrink:0;margin-top:1px}
.banner-text{flex:1;min-width:0;word-break:break-word}
.banner-close{border:none;background:none;color:inherit;opacity:.7;padding:2px;display:flex;align-items:center;justify-content:center;border-radius:6px;flex-shrink:0}
.banner-close:hover{opacity:1}

/* Add Artist Card */
.add-card{background:var(--surface);border:1px solid var(--border);border-radius:var(--radius);padding:14px;box-shadow:var(--shadow);margin-bottom:12px}
.add-hdr{display:flex;align-items:center;justify-content:space-between;gap:8px;margin-bottom:10px}
.add-title{font-size:14px;font-weight:700}
.add-hint{font-size:12px;color:var(--muted)}
.add-form{display:flex;gap:8px}
.add-input{flex:1;min-width:0;height:42px;padding:0 12px;border-radius:11px;border:1px solid var(--border);background:var(--surface-2);outline:none;font-size:15px;transition:border-color .15s,background .15s}
.add-input:focus{border-color:var(--accent);background:var(--surface)}
.add-btn{height:42px;padding:0 16px;border-radius:11px;flex-shrink:0;font-size:14px}

/* Search Toolbar */
.toolbar{display:flex;align-items:center;gap:8px;margin-bottom:10px}
.search-box{flex:1;position:relative}
.search-box svg.s-ico{position:absolute;left:11px;top:50%;transform:translateY(-50%);color:var(--muted);pointer-events:none}
.search-box input{width:100%;height:38px;padding:0 34px 0 34px;border-radius:11px;border:1px solid var(--border);background:var(--surface);outline:none;font-size:14px}
.search-box input::-webkit-search-cancel-button{-webkit-appearance:none;appearance:none}
.search-box input:focus{border-color:var(--accent)}
.search-clear{position:absolute;right:6px;top:50%;transform:translateY(-50%);width:26px;height:26px;border:none;border-radius:999px;background:transparent;color:var(--muted);display:none;align-items:center;justify-content:center}
.search-clear.show{display:flex}
.filter-stat{font-size:12px;color:var(--muted);white-space:nowrap;flex-shrink:0}

/* Artist List */
.list{display:flex;flex-direction:column;gap:8px}
.card{display:flex;align-items:center;gap:11px;background:var(--surface);border:1px solid var(--border);border-radius:var(--radius);padding:10px 12px;box-shadow:var(--shadow);transition:border-color .15s}
.card.hidden{display:none}
.ico-badge{width:38px;height:38px;border-radius:11px;background:var(--music-bg);color:var(--music-fg);display:flex;align-items:center;justify-content:center;flex-shrink:0}
.meta{flex:1;min-width:0}
.name{font-weight:600;font-size:14.5px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.acts{display:flex;align-items:center;gap:6px;flex-shrink:0}
.acts form{margin:0}
.btn-gen{padding:6px 11px;border-radius:9px;font-size:13px}
.act-del{width:34px;height:34px;border-radius:9px;border:none;background:transparent;color:var(--muted);display:flex;align-items:center;justify-content:center;flex-shrink:0;transition:background .15s,color .15s}
.act-del:hover{background:var(--danger-soft);color:var(--danger)}

/* Empty */
.empty{text-align:center;padding:40px 20px;color:var(--muted);background:var(--surface);border:1px solid var(--border);border-radius:16px}
.empty p{margin:8px 0 0;font-size:14px}
.empty .btn{margin-top:14px}

/* Bottom Sheet Modal */
.backdrop{position:fixed;inset:0;z-index:50;background:rgba(0,0,0,.45);display:none;align-items:flex-end;justify-content:center;padding:0}
@media(min-width:560px){.backdrop{align-items:center;padding:20px}}
.backdrop.open{display:flex}
.sheet{width:100%;max-width:420px;background:var(--surface);border-radius:20px 20px 0 0;padding:18px 18px calc(18px + env(safe-area-inset-bottom));box-shadow:0 12px 40px rgba(0,0,0,.25)}
@media(min-width:560px){.sheet{border-radius:18px;padding:20px}}
.sheet-hdr{display:flex;align-items:center;justify-content:space-between;gap:10px;margin-bottom:10px}
.sheet-title{font-weight:700;font-size:16px;word-break:break-word;min-width:0}
.sheet-desc{font-size:14px;color:var(--muted);margin:0 0 18px;line-height:1.5;word-break:break-word}
.sheet-desc strong{color:var(--text)}
.row2{display:grid;grid-template-columns:1fr 1fr;gap:8px}
.row2 .btn{padding:11px;border-radius:12px;font-size:14.5px}

/* Spinner */
@keyframes spin{to{transform:rotate(360deg)}}
.spin{width:14px;height:14px;border:2px solid currentColor;border-top-color:transparent;border-radius:50%;animation:spin .7s linear infinite;display:inline-block}
</style>
</head>
<body>
<header class="topbar">
  <div class="brand">
    <span class="brand-ico">
      <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.1" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="10"/><circle cx="12" cy="12" r="3"/></svg>
    </span>
    <span>摇滚封面</span>
    <span class="brand-count">{{len .Artists}} 位</span>
  </div>
  <div class="top-actions">
    <button class="btn btn-icon" id="btnTheme" type="button" title="切换主题" aria-label="切换主题"></button>
  </div>
</header>

<main class="wrap">
  {{if .Msg}}
  <div class="banner{{if .IsErr}} err{{end}}" id="msgBanner" role="status">
    <span class="banner-ico">
      {{if .IsErr}}
      <svg width="17" height="17" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="10"/><line x1="12" y1="8" x2="12" y2="12"/><line x1="12" y1="16" x2="12.01" y2="16"/></svg>
      {{else}}
      <svg width="17" height="17" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"><path d="M22 11.08V12a10 10 0 1 1-5.93-9.14"/><polyline points="22 4 12 14.01 9 11.01"/></svg>
      {{end}}
    </span>
    <span class="banner-text">{{.Msg}}</span>
    <button class="banner-close" id="btnCloseBanner" type="button" aria-label="关闭提示">
      <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"><line x1="18" y1="6" x2="6" y2="18"/><line x1="6" y1="6" x2="18" y2="18"/></svg>
    </button>
  </div>
  {{end}}

  <section class="add-card">
    <div class="add-hdr">
      <span class="add-title">添加乐队或歌手</span>
      <span class="add-hint">自动校验 iTunes 曲库</span>
    </div>
    <form class="add-form" id="addForm" method="post" action="/add">
      <input type="hidden" name="csrf" value="{{.CSRF}}">
      <input class="add-input" id="addInput" type="text" name="name" placeholder="输入乐队或歌手名，如 Pink Floyd" autocomplete="off" required>
      <button class="btn btn-primary add-btn" id="addBtn" type="submit">
        <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round"><line x1="12" y1="5" x2="12" y2="19"/><line x1="5" y1="12" x2="19" y2="12"/></svg>
        添加
      </button>
    </form>
  </section>

  {{if .Artists}}
  <div class="toolbar">
    <div class="search-box">
      <svg class="s-ico" width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"><circle cx="11" cy="11" r="8"/><path d="m21 21-4.3-4.3"/></svg>
      <input id="searchInput" type="search" placeholder="搜索已添加的乐队或歌手..." autocomplete="off">
      <button class="search-clear" id="searchClear" type="button" aria-label="清除搜索">
        <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round"><line x1="18" y1="6" x2="6" y2="18"/><line x1="6" y1="6" x2="18" y2="18"/></svg>
      </button>
    </div>
    <span class="filter-stat" id="filterStat"></span>
  </div>

  <div class="list" id="artistList">
    {{range .Artists}}
    <div class="card" data-name="{{.}}">
      <span class="ico-badge">
        <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M9 18V5l12-2v13"/><circle cx="6" cy="18" r="3"/><circle cx="18" cy="16" r="3"/></svg>
      </span>
      <div class="meta">
        <div class="name">{{.}}</div>
      </div>
      <div class="acts">
        <form method="post" action="/draw" class="draw-form">
          <input type="hidden" name="csrf" value="{{$.CSRF}}">
          <input type="hidden" name="name" value="{{.}}">
          <button type="submit" class="btn btn-soft btn-gen">
            <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"><polygon points="5 3 19 12 5 21 5 3"/></svg>
            生成
          </button>
        </form>
        <button type="button" class="act-del" data-del="{{.}}" title="删除" aria-label="删除 {{.}}">
          <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><polyline points="3 6 5 6 21 6"/><path d="M19 6l-1 14a2 2 0 0 1-2 2H8a2 2 0 0 1-2-2L5 6"/><path d="M10 11v6"/><path d="M14 11v6"/><path d="M9 6V4a1 1 0 0 1 1-1h4a1 1 0 0 1 1 1v2"/></svg>
        </button>
      </div>
    </div>
    {{end}}
  </div>

  <div class="empty" id="searchEmpty" style="display:none">
    <svg width="32" height="32" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><circle cx="11" cy="11" r="8"/><path d="m21 21-4.3-4.3"/></svg>
    <p>没有找到匹配的乐队或歌手</p>
    <button type="button" class="btn" id="btnResetSearch">清除搜索</button>
  </div>
  {{else}}
  <div class="empty">
    <svg width="34" height="34" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="10"/><circle cx="12" cy="12" r="3"/></svg>
    <p>清单还是空的，在上方添加你喜欢的乐队或歌手吧</p>
  </div>
  {{end}}
</main>

<div class="backdrop" id="delBackdrop" role="dialog" aria-modal="true" aria-labelledby="delTitle">
  <div class="sheet">
    <div class="sheet-hdr">
      <span class="sheet-title" id="delTitle">确认删除歌手？</span>
      <button class="btn btn-icon" id="delClose" type="button" aria-label="关闭">
        <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"><line x1="18" y1="6" x2="6" y2="18"/><line x1="6" y1="6" x2="18" y2="18"/></svg>
      </button>
    </div>
    <p class="sheet-desc">将从清单中移除 <strong id="delTargetName"></strong>，之后可随时重新添加。</p>
    <form method="post" action="/del" id="delForm">
      <input type="hidden" name="csrf" value="{{.CSRF}}">
      <input type="hidden" name="name" id="delInputName" value="">
      <div class="row2">
        <button type="button" class="btn" id="delCancel">取消</button>
        <button type="submit" class="btn btn-danger-solid" id="delConfirm">确认删除</button>
      </div>
    </form>
  </div>
</div>

<script>
(function(){
  const SVG_SUN = '<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="4"/><path d="M12 2v2"/><path d="M12 20v2"/><path d="m4.93 4.93 1.41 1.41"/><path d="m17.66 17.66 1.41 1.41"/><path d="M2 12h2"/><path d="M20 12h2"/><path d="m6.34 17.66-1.41 1.41"/><path d="m19.07 4.93-1.41 1.41"/></svg>';
  const SVG_MOON = '<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M12 3a6 6 0 0 0 9 9 9 9 0 1 1-9-9Z"/></svg>';

  function storeGet(k){ try{ return localStorage.getItem(k); }catch(_){ return null; } }
  function storeSet(k,v){ try{ localStorage.setItem(k,v); }catch(_){} }

  const btnTheme = document.getElementById('btnTheme');
  let theme = storeGet('artist_theme') || (window.matchMedia && window.matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light');
  function applyTheme(t){
    theme = t;
    document.documentElement.setAttribute('data-theme', t);
    storeSet('artist_theme', t);
    btnTheme.innerHTML = t === 'dark' ? SVG_SUN : SVG_MOON;
  }
  applyTheme(theme);
  btnTheme.addEventListener('click', function(){ applyTheme(theme === 'dark' ? 'light' : 'dark'); });

  // Clean ?msg=... from URL so refresh won't repeat stale banner
  if(window.location.search && window.history && window.history.replaceState){
    try{ window.history.replaceState(null, '', window.location.pathname); }catch(_){}
  }
  const msgBanner = document.getElementById('msgBanner');
  const btnCloseBanner = document.getElementById('btnCloseBanner');
  if(msgBanner && btnCloseBanner){
    btnCloseBanner.addEventListener('click', function(){ msgBanner.style.display = 'none'; });
  }

  // Add form loading feedback
  const addForm = document.getElementById('addForm');
  const addBtn = document.getElementById('addBtn');
  const addInput = document.getElementById('addInput');
  if(addForm && addBtn){
    addForm.addEventListener('submit', function(){
      if(addInput && !addInput.value.trim()) return;
      addBtn.disabled = true;
      addBtn.innerHTML = '<span class="spin"></span>校验中';
    });
  }

  // Draw button loading feedback
  document.querySelectorAll('.draw-form').forEach(function(f){
    f.addEventListener('submit', function(){
      const b = f.querySelector('button[type="submit"]');
      if(b){
        b.disabled = true;
        b.innerHTML = '<span class="spin"></span>发送中';
      }
    });
  });

  // Search filter
  const searchInput = document.getElementById('searchInput');
  const searchClear = document.getElementById('searchClear');
  const filterStat = document.getElementById('filterStat');
  const searchEmpty = document.getElementById('searchEmpty');
  const btnResetSearch = document.getElementById('btnResetSearch');
  const cards = Array.prototype.slice.call(document.querySelectorAll('#artistList .card'));
  function applyFilter(){
    if(!searchInput) return;
    const q = searchInput.value.trim().toLowerCase();
    if(searchClear) searchClear.classList.toggle('show', q.length > 0);
    let shown = 0;
    cards.forEach(function(c){
      const name = (c.getAttribute('data-name') || '').toLowerCase();
      const ok = !q || name.indexOf(q) !== -1;
      c.classList.toggle('hidden', !ok);
      if(ok) shown++;
    });
    if(filterStat){
      filterStat.textContent = q ? ('匹配 ' + shown + ' / ' + cards.length) : '';
    }
    if(searchEmpty){
      searchEmpty.style.display = (cards.length > 0 && shown === 0) ? 'block' : 'none';
    }
  }
  if(searchInput){
    searchInput.addEventListener('input', applyFilter);
  }
  if(searchClear){
    searchClear.addEventListener('click', function(){
      searchInput.value = '';
      applyFilter();
      searchInput.focus();
    });
  }
  if(btnResetSearch){
    btnResetSearch.addEventListener('click', function(){
      searchInput.value = '';
      applyFilter();
      searchInput.focus();
    });
  }

  // Delete confirmation sheet
  const delBackdrop = document.getElementById('delBackdrop');
  const delTitle = document.getElementById('delTitle');
  const delTargetName = document.getElementById('delTargetName');
  const delInputName = document.getElementById('delInputName');
  const delClose = document.getElementById('delClose');
  const delCancel = document.getElementById('delCancel');
  const delForm = document.getElementById('delForm');
  const delConfirm = document.getElementById('delConfirm');
  function closeDel(){ delBackdrop.classList.remove('open'); }
  function openDel(name){
    delTitle.textContent = '确认删除「' + name + '」？';
    delTargetName.textContent = '「' + name + '」';
    delInputName.value = name;
    delBackdrop.classList.add('open');
  }
  document.querySelectorAll('.act-del').forEach(function(btn){
    btn.addEventListener('click', function(){
      openDel(btn.getAttribute('data-del') || '');
    });
  });
  delClose.addEventListener('click', closeDel);
  delCancel.addEventListener('click', closeDel);
  delBackdrop.addEventListener('click', function(e){ if(e.target === delBackdrop) closeDel(); });
  document.addEventListener('keydown', function(e){ if(e.key === 'Escape' && delBackdrop.classList.contains('open')) closeDel(); });
  delForm.addEventListener('submit', function(){
    delConfirm.disabled = true;
    delConfirm.textContent = '删除中...';
  });
  // Reset disabled submit buttons if restored from mobile Safari bfcache
  window.addEventListener('pageshow', function(e){
    if(!e.persisted) return;
    if(addBtn){
      addBtn.disabled = false;
      addBtn.innerHTML = '<svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round"><line x1="12" y1="5" x2="12" y2="19"/><line x1="5" y1="12" x2="19" y2="12"/></svg>添加';
    }
    document.querySelectorAll('.draw-form button[type="submit"]').forEach(function(b){
      b.disabled = false;
      b.innerHTML = '<svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"><polygon points="5 3 19 12 5 21 5 3"/></svg>生成';
    });
    if(delConfirm){
      delConfirm.disabled = false;
      delConfirm.textContent = '确认删除';
    }
  });
})();
</script>
</body>
</html>`))

func (wm *WebManager) renderPage(w http.ResponseWriter, store *ArtistStore, msg string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	isErr := msg != "" &&
		!strings.HasPrefix(msg, "已添加") &&
		!strings.HasPrefix(msg, "已删除") &&
		!strings.HasPrefix(msg, "已通知")
	_ = webPageTmpl.Execute(w, struct {
		Artists []string
		Msg     string
		IsErr   bool
		CSRF    string
	}{
		Artists: store.ListArtists(),
		Msg:     msg,
		IsErr:   isErr,
		CSRF:    wm.csrfToken,
	})
}
