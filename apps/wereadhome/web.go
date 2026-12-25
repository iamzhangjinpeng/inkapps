package main

import (
	"context"
	"fmt"
	"html/template"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/iamzhangjinpeng/inkapps/pkg/lanhttp"
	"github.com/iamzhangjinpeng/inkapps/pkg/screensaver"
)

// ConfigWebServer runs a temporary local-Wi-Fi HTTP server so the user can paste their
// official WeRead Skill API Key (obtained from https://weread.qq.com/r/weread-skills)
// from a phone browser without typing on Kindle.
type ConfigWebServer struct {
	store        *WeReadStore
	srv          *http.Server
	url          string
	host         string
	port         int
	fwOpened     bool
	pairToken    string
	tokenMu      sync.RWMutex
	csrfToken    string
	onUpdated    func(msg string)
	lastActivity atomic.Int64
}

// generateCSRFToken returns a cryptographically random token. It fails closed:
// a predictable fallback would defeat the CSRF check, so the caller must abort
// the temporary config server instead of opening it with a weak token.
func generateCSRFToken() (string, error) {
	token, err := lanhttp.GenerateToken(16)
	if err != nil {
		return "", fmt.Errorf("生成会话令牌失败: %w", err)
	}
	return token, nil
}

func newConfigWebServer(store *WeReadStore, onUpdated func(msg string)) (*ConfigWebServer, error) {
	token, err := generateCSRFToken()
	if err != nil {
		return nil, err
	}
	ws := &ConfigWebServer{
		store:     store,
		csrfToken: token,
		onUpdated: onUpdated,
	}
	ws.lastActivity.Store(time.Now().UnixNano())
	return ws, nil
}

// touch records phone-side HTTP activity so the Kindle UI can keep the QR page alive.
func (ws *ConfigWebServer) touch() {
	ws.lastActivity.Store(time.Now().UnixNano())
}

// IdleFor returns how long since the last local HTTP request.
func (ws *ConfigWebServer) IdleFor() time.Duration {
	ns := ws.lastActivity.Load()
	if ns <= 0 {
		return 0
	}
	return time.Since(time.Unix(0, ns))
}

func (ws *ConfigWebServer) currentCSRF() string {
	ws.tokenMu.RLock()
	defer ws.tokenMu.RUnlock()
	return ws.csrfToken
}

// rotateCSRF replaces the token after each successful mutation. On the rare
// crypto/rand failure the old token is kept rather than swapping in a weak one.
func (ws *ConfigWebServer) rotateCSRF() string {
	token, err := generateCSRFToken()
	if err != nil {
		return ws.currentCSRF()
	}
	ws.tokenMu.Lock()
	defer ws.tokenMu.Unlock()
	ws.csrfToken = token
	return ws.csrfToken
}

func (ws *ConfigWebServer) validCSRF(token string) bool {
	return lanhttp.ConstantTimeEqual(token, ws.currentCSRF())
}

// sameOrigin rejects foreign Host headers and cross-site Origin/Referer/Sec-Fetch-Site values,
// protecting the local config page against DNS rebinding and CSRF.
func (ws *ConfigWebServer) sameOrigin(r *http.Request) bool {
	return lanhttp.SameOrigin(r, ws.host)
}

func (ws *ConfigWebServer) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		lanhttp.SetSecurityHeaders(w)
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		if !ws.sameOrigin(r) {
			http.Error(w, "非法来源", http.StatusForbidden)
			return
		}
		ok, stripRedirect := lanhttp.CheckPairAuth(w, r, ws.pairToken)
		if !ok {
			http.Error(w, "请使用 Kindle 屏幕上的二维码重新扫码访问", http.StatusForbidden)
			return
		}
		ws.touch()
		if stripRedirect {
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		ws.renderPage(w, r.URL.Query().Get("msg"))
	})
	mux.HandleFunc("/save", func(w http.ResponseWriter, r *http.Request) {
		lanhttp.SetSecurityHeaders(w)
		if !ws.sameOrigin(r) {
			http.Error(w, "非法来源", http.StatusForbidden)
			return
		}
		ok, _ := lanhttp.CheckPairAuth(w, r, ws.pairToken)
		if !ok {
			http.Error(w, "请使用 Kindle 屏幕上的二维码重新扫码访问", http.StatusForbidden)
			return
		}
		if r.Method != http.MethodPost {
			ws.touch()
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		if !ws.validCSRF(r.FormValue("csrf")) {
			http.Error(w, "页面会话已过期，请刷新页面后重试", http.StatusForbidden)
			return
		}
		ws.touch()
		key := strings.TrimSpace(r.FormValue("api_key"))
		if key == "" {
			http.Redirect(w, r, "/?msg="+template.URLQueryEscaper("请输入微信读书官方 API Key（格式如 wrk-...）"), http.StatusSeeOther)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
		defer cancel()
		detail, err := ws.store.ValidateAPIKey(ctx, key)
		if err != nil {
			http.Redirect(w, r, "/?msg="+template.URLQueryEscaper("API Key 校验失败："+err.Error()), http.StatusSeeOther)
			return
		}
		if err := ws.store.SetAPIKeyWithStat(key, detail); err != nil {
			http.Redirect(w, r, "/?msg="+template.URLQueryEscaper("保存失败："+err.Error()), http.StatusSeeOther)
			return
		}
		ws.rotateCSRF()
		// Return a standalone success page instead of a redirect: the Kindle side closes this
		// temporary server right after receiving the callback, so the phone never needs a second request.
		ws.renderResultPage(w, "配置成功", "API Key 已保存并校验通过，Kindle 正在同步你的微信读书数据。现在可以关闭此页面。")
		if ws.onUpdated != nil {
			ws.onUpdated("API Key 已保存，正在同步阅读数据...")
		}
	})
	mux.HandleFunc("/clear", func(w http.ResponseWriter, r *http.Request) {
		lanhttp.SetSecurityHeaders(w)
		if !ws.sameOrigin(r) {
			http.Error(w, "非法来源", http.StatusForbidden)
			return
		}
		ok, _ := lanhttp.CheckPairAuth(w, r, ws.pairToken)
		if !ok {
			http.Error(w, "请使用 Kindle 屏幕上的二维码重新扫码访问", http.StatusForbidden)
			return
		}
		if r.Method != http.MethodPost {
			ws.touch()
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		if !ws.validCSRF(r.FormValue("csrf")) {
			http.Error(w, "页面会话已过期，请刷新页面后重试", http.StatusForbidden)
			return
		}
		ws.touch()
		if err := ws.store.ClearCredentialsAndCache(); err != nil {
			http.Redirect(w, r, "/?msg="+template.URLQueryEscaper("清除失败："+err.Error()), http.StatusSeeOther)
			return
		}
		ws.rotateCSRF()
		ws.renderResultPage(w, "已清除", "已清除本机 API Key 与全部阅读缓存。现在可以关闭此页面。")
		if ws.onUpdated != nil {
			ws.onUpdated("已清除 API Key 与本地缓存")
		}
	})
	return mux
}

func StartConfigWebServer(store *WeReadStore, onUpdated func(msg string)) (*ConfigWebServer, error) {
	ip := screensaver.LocalIPv4()
	if ip == "" {
		return nil, fmt.Errorf("未检测到局域网 Wi-Fi IP，请先连接 Wi-Fi")
	}
	ln, err := net.Listen("tcp", net.JoinHostPort(ip, "8901"))
	if err != nil {
		ln, err = net.Listen("tcp", net.JoinHostPort(ip, "0"))
		if err != nil {
			return nil, fmt.Errorf("启动局域网配置页失败: %w", err)
		}
	}
	addr := ln.Addr().(*net.TCPAddr)
	ws, err := newConfigWebServer(store, onUpdated)
	if err != nil {
		_ = ln.Close()
		return nil, err
	}
	pairToken, err := lanhttp.GenerateToken(8)
	if err != nil {
		_ = ln.Close()
		return nil, fmt.Errorf("生成配对令牌失败: %w", err)
	}
	ws.host = net.JoinHostPort(ip, fmt.Sprintf("%d", addr.Port))
	ws.pairToken = pairToken
	ws.url = "http://" + ws.host + "/?" + lanhttp.PairQueryParam + "=" + pairToken
	ws.port = addr.Port
	ws.fwOpened = screensaver.OpenFirewallPort("wereadhome", ws.port)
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
		if err := ws.srv.Shutdown(ctx); err != nil {
			_ = ws.srv.Close()
		}
	}
	if ws.fwOpened {
		screensaver.CloseFirewallPort("wereadhome", ws.port)
		ws.fwOpened = false
	}
}

var configPageTmpl = template.Must(template.New("cfg").Parse(`<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1,maximum-scale=1">
<title>微信读书 · API Key 配置</title>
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
.btn:disabled{opacity:.78;cursor:wait}
.btn.loading{display:inline-flex;align-items:center;justify-content:center;gap:8px}
.spinner{width:15px;height:15px;border:2px solid rgba(255,255,255,.35);border-top-color:#fff;border-radius:50%;animation:spin .8s linear infinite}
@keyframes spin{to{transform:rotate(360deg)}}
.btn-danger{background:#fff;color:#dc2626;border:1px solid #fecaca;margin-top:8px}
.status{font-size:13px;color:#4b5563;background:#f9fafb;padding:9px 12px;border-radius:10px;border:1px solid #e5e7eb;margin-bottom:12px}
.note{font-size:12.5px;color:#6b7280;margin:10px 0 0}
</style>
</head>
<body>
<div class="wrap">
  <div class="card">
    <h1>微信读书 · Kindle</h1>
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
        <a class="btn-link" href="{{.OfficialURL}}" target="_blank" rel="noopener noreferrer">打开微信读书官方获取页 ↗</a>
      </div>
    </div>
    <div class="step">
      <span class="num">2</span>
      <div>将复制的 API Key 粘贴到下方并保存：</div>
    </div>

    {{if .MaskedKey}}
    <div class="status">当前已配置 Key：<code>{{.MaskedKey}}</code></div>
    {{end}}
    <div class="status">{{.SyncStatus}}</div>

    <form id="saveForm" method="post" action="/save">
      <input type="hidden" name="csrf" value="{{.CSRF}}">
      <input type="text" name="api_key" placeholder="wrk-xxxxxxxxxxxxxxxx" autocomplete="off" spellcheck="false" required>
      <button id="saveBtn" class="btn" type="submit">校验并保存到 Kindle</button>
    </form>
    <div id="formMsg" class="banner err" role="alert" style="display:none;margin:12px 0 0"></div>

    {{if .MaskedKey}}
    <form method="post" action="/clear" onsubmit="return confirm('确认清除本机保存的 API Key 与全部缓存数据？');">
      <input type="hidden" name="csrf" value="{{.CSRF}}">
      <button class="btn btn-danger" type="submit">清除 API Key 与本地缓存</button>
    </form>
    {{end}}

    <p class="note">隐私说明：API Key 仅保存在你的 Kindle 本地存储中，只直连微信读书官方 Agent Gateway，不经过任何第三方中转服务器。请注意 Kindle 的 USB 存储区（FAT32）连接电脑时可读取本地文件，转借或出售设备前请先清除 Key 与缓存。</p>
  </div>
</div>
<script>
(function () {
  var form = document.getElementById('saveForm');
  if (!form || !window.fetch || !window.FormData) return;
  var btn = document.getElementById('saveBtn');
  var msg = document.getElementById('formMsg');
  var input = form.querySelector('input[name="api_key"]');
  var checking = false;
  var originalHtml = btn ? btn.innerHTML : '';
  form.addEventListener('submit', function (ev) {
    ev.preventDefault();
    if (checking) return;
    checking = true;
    if (msg) {
      msg.style.display = 'none';
      msg.textContent = '';
    }
    if (btn) {
      btn.disabled = true;
      btn.classList.add('loading');
      btn.setAttribute('aria-busy', 'true');
      btn.innerHTML = '<span class="spinner" aria-hidden="true"></span>正在校验 API Key...';
    }
    if (input) input.readOnly = true;
    fetch(form.action, {
      method: 'POST',
      body: new FormData(form),
      credentials: 'same-origin'
    }).then(function (resp) {
      return resp.text().then(function (text) {
        return { ok: resp.ok, text: text };
      });
    }).then(function (res) {
      if (!res.ok) {
        throw new Error((res.text || '').replace(/\s+/g, ' ').trim() || '校验请求失败');
      }
      document.open();
      document.write(res.text);
      document.close();
    }).catch(function (err) {
      checking = false;
      if (btn) {
        btn.disabled = false;
        btn.classList.remove('loading');
        btn.removeAttribute('aria-busy');
        btn.innerHTML = originalHtml;
      }
      if (input) input.readOnly = false;
      if (msg) {
        msg.textContent = '校验请求失败：' + (err && err.message ? err.message : '请检查网络后重试');
        msg.style.display = 'block';
      }
    });
  });
})();
</script>
</body>
</html>`))

var resultPageTmpl = template.Must(template.New("result").Parse(`<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1,maximum-scale=1">
<title>微信读书 · {{.Title}}</title>
<style>
body{margin:0;padding:28px 18px;background:#f5f6f8;color:#111827;font-family:-apple-system,BlinkMacSystemFont,"PingFang SC","Helvetica Neue",sans-serif;line-height:1.6}
.card{max-width:520px;margin:0 auto;background:#fff;border:1px solid #e5e7eb;border-radius:16px;padding:24px 20px;box-shadow:0 1px 3px rgba(0,0,0,.04)}
h1{margin:0 0 12px;font-size:21px}
p{margin:0;color:#374151;font-size:15px}
.note{margin-top:14px;color:#6b7280;font-size:13px}
</style>
</head>
<body>
<div class="card">
  <h1>{{.Title}}</h1>
  <p>{{.Message}}</p>
  <p class="note">微信读书 · 仅在本机局域网临时服务中处理，不经过第三方服务器。</p>
</div>
</body>
</html>`))

func (ws *ConfigWebServer) renderResultPage(w http.ResponseWriter, title, msg string) {
	lanhttp.SetSecurityHeaders(w)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = resultPageTmpl.Execute(w, struct {
		Title   string
		Message string
	}{Title: title, Message: msg})
}

func (ws *ConfigWebServer) renderPage(w http.ResponseWriter, msg string) {
	lanhttp.SetSecurityHeaders(w)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	isErr := msg != "" && !strings.HasPrefix(msg, "已保存") && !strings.HasPrefix(msg, "已清除")
	cfg := ws.store.Config()
	syncStatus := "本地缓存：暂无"
	if ws.store.HasCachedData() {
		syncStatus = "本地缓存：已有阅读数据"
	}
	if cfg.LastSyncAt > 0 {
		syncStatus += " · 上次同步 " + time.Unix(cfg.LastSyncAt, 0).In(beijingLoc).Format("2006-01-02 15:04")
	}
	_ = configPageTmpl.Execute(w, struct {
		OfficialURL string
		MaskedKey   string
		SyncStatus  string
		Msg         string
		IsErr       bool
		CSRF        string
	}{
		OfficialURL: wereadSkillPage,
		MaskedKey:   ws.store.MaskedAPIKey(),
		SyncStatus:  syncStatus,
		Msg:         msg,
		IsErr:       isErr,
		CSRF:        ws.currentCSRF(),
	})
}
