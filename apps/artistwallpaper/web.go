package main

import (
	"context"
	"fmt"
	"html/template"
	"net"
	"net/http"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// WebManager runs a temporary local-Wi-Fi HTTP server so the user can add/validate/delete
// artists using their phone keyboard, then shuts down immediately when closed.
type WebManager struct {
	srv      *http.Server
	url      string
	port     int
	fwOpened bool
	onChange func(triggerArtist string)
}

func StartWebManager(store *ArtistStore, onChange func(triggerArtist string)) (*WebManager, error) {
	ip := localIPv4()
	if ip == "" {
		return nil, fmt.Errorf("未检测到局域网 Wi-Fi IP，请先连接 Wi-Fi")
	}

	ln, err := net.Listen("tcp", ":8899")
	if err != nil {
		ln, err = net.Listen("tcp", ":0")
		if err != nil {
			return nil, fmt.Errorf("启动局域网服务失败: %w", err)
		}
	}
	port := ln.Addr().(*net.TCPAddr).Port

	wm := &WebManager{
		url:      fmt.Sprintf("http://%s:%d", ip, port),
		port:     port,
		fwOpened: openKindleFirewallPort(port),
		onChange: onChange,
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		wm.renderPage(w, store, r.URL.Query().Get("msg"))
	})
	mux.HandleFunc("/add", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		name := strings.TrimSpace(r.FormValue("name"))
		if name == "" {
			http.Redirect(w, r, "/?msg="+template.URLQueryEscaper("请输入歌手或乐队名称"), http.StatusSeeOther)
			return
		}
		canonical, count, err := ValidateArtistOnITunes(name, 10*time.Second)
		if err != nil {
			http.Redirect(w, r, "/?msg="+template.URLQueryEscaper("iTunes 校验失败："+err.Error()), http.StatusSeeOther)
			return
		}
		saveName := name
		if err := store.AddArtist(saveName); err != nil {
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
		if r.Method == http.MethodPost {
			r.Body = http.MaxBytesReader(w, r.Body, 4096)
			name := strings.TrimSpace(r.FormValue("name"))
			_ = store.RemoveArtist(name)
			if wm.onChange != nil {
				wm.onChange("")
			}
		}
		http.Redirect(w, r, "/?msg="+template.URLQueryEscaper("已删除"), http.StatusSeeOther)
	})
	mux.HandleFunc("/draw", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			r.Body = http.MaxBytesReader(w, r.Body, 4096)
			name := strings.TrimSpace(r.FormValue("name"))
			if wm.onChange != nil {
				wm.onChange(name)
			}
		}
		http.Redirect(w, r, "/?msg="+template.URLQueryEscaper("已通知 Kindle 生成壁纸"), http.StatusSeeOther)
	})

	wm.srv = &http.Server{
		Handler:           mux,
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
		_ = wm.srv.Shutdown(ctx)
	}
	if wm.fwOpened {
		closeKindleFirewallPort(wm.port)
		wm.fwOpened = false
	}
}

func openKindleFirewallPort(port int) bool {
	if runtime.GOOS != "linux" || port <= 0 {
		return false
	}
	iptablesPath, err := exec.LookPath("iptables")
	if err != nil {
		return false
	}
	return exec.Command(iptablesPath, "-I", "INPUT", "-p", "tcp", "--dport", strconv.Itoa(port), "-j", "ACCEPT").Run() == nil
}

func closeKindleFirewallPort(port int) {
	if runtime.GOOS != "linux" || port <= 0 {
		return
	}
	iptablesPath, err := exec.LookPath("iptables")
	if err != nil {
		return
	}
	_ = exec.Command(iptablesPath, "-D", "INPUT", "-p", "tcp", "--dport", strconv.Itoa(port), "-j", "ACCEPT").Run()
}

var webPageTmpl = template.Must(template.New("page").Parse(`<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>乐队壁纸 · 歌手管理</title>
<style>
body{font-family:-apple-system,BlinkMacSystemFont,sans-serif;max-width:520px;margin:24px auto;padding:0 16px;color:#111;background:#f5f5f5}
.card{background:#fff;border-radius:14px;padding:18px;box-shadow:0 2px 10px rgba(0,0,0,.06);margin-bottom:14px}
h1{font-size:20px;margin:0 0 8px}
.msg{background:#eef6ff;border:1px solid #b6d4fe;padding:10px 12px;border-radius:8px;margin-bottom:12px;font-size:14px}
form.add{display:flex;gap:8px}
input[type=text]{flex:1;padding:10px 12px;border:1px solid #ccc;border-radius:8px;font-size:16px}
button{padding:10px 14px;border:none;border-radius:8px;background:#111;color:#fff;font-size:14px;cursor:pointer}
button.sec{background:#e9e9e9;color:#111}
ul{list-style:none;padding:0;margin:0}
li{display:flex;align-items:center;justify-content:space-between;padding:10px 0;border-bottom:1px solid #eee;gap:8px}
li:last-child{border-bottom:none}
.acts{display:flex;gap:6px}
</style>
</head>
<body>
<div class="card">
  <h1>乐队壁纸 · 歌手管理（{{len .Artists}}）</h1>
  {{if .Msg}}<div class="msg">{{.Msg}}</div>{{end}}
  <form class="add" method="post" action="/add">
    <input type="text" name="name" placeholder="输入乐队或歌手名（自动校验 iTunes）" required>
    <button type="submit">添加</button>
  </form>
</div>
<div class="card">
  <ul>
    {{range .Artists}}
    <li>
      <span>{{.}}</span>
      <span class="acts">
        <form method="post" action="/draw"><input type="hidden" name="name" value="{{.}}"><button type="submit" class="sec">生成</button></form>
        <form method="post" action="/del"><input type="hidden" name="name" value="{{.}}"><button type="submit" class="sec">删除</button></form>
      </span>
    </li>
    {{end}}
  </ul>
</div>
</body>
</html>`))

func (wm *WebManager) renderPage(w http.ResponseWriter, store *ArtistStore, msg string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = webPageTmpl.Execute(w, struct {
		Artists []string
		Msg     string
	}{
		Artists: store.ListArtists(),
		Msg:     msg,
	})
}

func localIPv4() string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return ""
	}
	var fallback string
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		name := strings.ToLower(iface.Name)
		if strings.HasPrefix(name, "usb") {
			// Skip Kindle USB gadget network (usb0 192.168.15.x) so phones get the Wi-Fi IP
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipnet, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			v4 := ipnet.IP.To4()
			if v4 == nil || v4.IsLoopback() || v4.IsLinkLocalUnicast() {
				continue
			}
			ipStr := v4.String()
			if strings.HasPrefix(name, "wlan") || strings.HasPrefix(name, "wl") || strings.HasPrefix(name, "en") {
				return ipStr
			}
			if fallback == "" {
				fallback = ipStr
			}
		}
	}
	return fallback
}
