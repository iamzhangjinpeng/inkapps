package main

const inkWebConfigHTML = `<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1,maximum-scale=1,user-scalable=no">
<title>墨水网页 · 站点配置</title>
<style>
  :root {
    --bg: #f4f4f6;
    --card: #ffffff;
    --ink: #111111;
    --muted: #666666;
    --line: #e4e4e7;
    --accent: #111111;
    --danger: #b91c1c;
  }
  * { box-sizing: border-box; -webkit-tap-highlight-color: transparent; }
  body {
    margin: 0; padding: 16px 14px 40px;
    background: var(--bg); color: var(--ink);
    font-family: -apple-system, BlinkMacSystemFont, "PingFang SC", "Helvetica Neue", sans-serif;
    line-height: 1.45;
  }
  .wrap { max-width: 560px; margin: 0 auto; }
  header { display: flex; justify-content: space-between; align-items: baseline; margin-bottom: 14px; }
  h1 { margin: 0; font-size: 20px; font-weight: 700; letter-spacing: -.01em; }
  .sub { font-size: 12px; color: var(--muted); }
  .card {
    background: var(--card); border: 1px solid var(--line);
    border-radius: 14px; padding: 14px; margin-bottom: 14px;
    box-shadow: 0 2px 8px rgba(0,0,0,.03);
  }
  .card-title { font-size: 13px; font-weight: 600; color: var(--muted); margin: 0 0 10px; }
  .site-item {
    border: 1px solid var(--line); border-radius: 12px;
    padding: 11px 12px; margin-bottom: 10px; background: #fafafa;
  }
  .site-item.active { border-color: var(--ink); background: #fff; }
  .site-head { display: flex; justify-content: space-between; align-items: center; gap: 8px; }
  .site-name { font-weight: 600; font-size: 15px; word-break: break-all; }
  .badge {
    display: inline-block; font-size: 11px; padding: 2px 7px; border-radius: 999px;
    background: #ececef; color: #333; margin-left: 4px; vertical-align: middle;
  }
  .badge.dark { background: #111; color: #fff; }
  .site-url { font-size: 12px; color: var(--muted); margin: 4px 0 8px; word-break: break-all; }
  .site-actions { display: flex; flex-wrap: wrap; gap: 6px; }
  button {
    font: inherit; font-size: 13px; border-radius: 9px; padding: 7px 11px;
    border: 1px solid var(--line); background: #fff; color: var(--ink); cursor: pointer;
  }
  button.primary { background: var(--accent); color: #fff; border-color: var(--accent); font-weight: 600; }
  button.danger { color: var(--danger); border-color: #f3c6c6; }
  button:active { opacity: .75; }
  .field { margin-bottom: 10px; }
  .field label { display: block; font-size: 12px; color: var(--muted); margin-bottom: 4px; }
  input[type=text], input[type=url], select {
    width: 100%; padding: 9px 10px; font: inherit; font-size: 14px;
    border: 1px solid var(--line); border-radius: 9px; background: #fff; color: var(--ink);
  }
  .row { display: flex; gap: 10px; align-items: center; flex-wrap: wrap; }
  .row > * { flex: 1; min-width: 120px; }
  .chk { display: flex; align-items: center; gap: 6px; font-size: 13px; cursor: pointer; user-select: none; }
  .chk input { width: 16px; height: 16px; margin: 0; }
  .seg { display: grid; grid-template-columns: repeat(3, 1fr); gap: 8px; }
  .seg button.active { background: #111; color: #fff; border-color: #111; font-weight: 600; }
  .chips { display: flex; flex-wrap: wrap; gap: 6px; margin-bottom: 10px; }
  .chip { font-size: 12px; padding: 5px 9px; border-radius: 999px; background: #f0f0f3; border: 1px solid var(--line); }
  #toast {
    position: fixed; left: 50%; bottom: 22px; transform: translateX(-50%);
    background: #111; color: #fff; padding: 9px 16px; border-radius: 999px;
    font-size: 13px; opacity: 0; pointer-events: none; transition: opacity .2s;
    z-index: 99; max-width: 90%; text-align: center;
  }
  #toast.show { opacity: .94; }
</style>
</head>
<body>
<div class="wrap">
  <header>
    <h1>墨水网页</h1>
    <span class="sub">Kindle 局域网站点配置</span>
  </header>

  <section class="card">
    <div class="card-title">已保存站点（点击「在 Kindle 打开」立即跳转）</div>
    <div id="site-list">加载中...</div>
  </section>

  <section class="card">
    <div class="card-title">添加新站点</div>
    <div class="chips">
      <button type="button" class="chip" onclick="fillPreset('微信读书墨水屏', 'https://ink.weread.qq.com', '2.0', true, false)">+ 微信读书</button>
      <button type="button" class="chip" onclick="fillPreset('豆瓣阅读', 'https://read.douban.com/ebooks/', '2.0', false, false)">+ 豆瓣阅读</button>
      <button type="button" class="chip" onclick="fillPreset('今日热榜', 'https://tophub.today', '2.0', false, false)">+ 今日热榜</button>
      <button type="button" class="chip" onclick="fillPreset('少数派', 'https://sspai.com', '2.0', false, false)">+ 少数派</button>
      <button type="button" class="chip" onclick="fillPreset('澎湃新闻', 'https://m.thepaper.cn', '2.0', false, false)">+ 澎湃新闻</button>
    </div>
    <div class="field">
      <label>站点名称</label>
      <input id="f-name" type="text" placeholder="例如：桌面时钟 / Calibre 书库 / 微信读书">
    </div>
    <div class="field">
      <label>网址（支持公网 https 或局域网 http 地址）</label>
      <input id="f-url" type="url" placeholder="https://...">
    </div>
    <div class="row field">
      <div>
        <label>页面缩放</label>
        <select id="f-scale">
          <option value="1.0">1.0x（原尺寸）</option>
          <option value="1.5">1.5x（偏小）</option>
          <option value="2.0" selected>2.0x（推荐）</option>
          <option value="2.5">2.5x（大字）</option>
        </select>
      </div>
      <div style="display:flex;flex-direction:column;gap:8px;padding-top:16px">
        <label class="chk"><input id="f-ua" type="checkbox" checked> 桌面版 UA</label>
        <label class="chk"><input id="f-awake" type="checkbox"> 打开时防休眠</label>
      </div>
    </div>
    <div class="row">
      <button type="button" onclick="addSite(false)">仅添加到列表</button>
      <button type="button" class="primary" onclick="addSite(true)">添加并立即打开</button>
    </div>
  </section>

  <section class="card">
    <div class="card-title">Kindle 进程模式（下次启动生效）</div>
    <div class="seg" id="ui-mode-seg">
      <button type="button" data-mode="auto" onclick="setUIMode('auto')">自动</button>
      <button type="button" data-mode="lite" onclick="setUIMode('lite')">保留 UI</button>
      <button type="button" data-mode="kpp_stop" onclick="setUIMode('kpp_stop')">停书架</button>
    </div>
  </section>
</div>

<div id="toast"></div>

<script>
let state = { active_site_id: '', ui_mode: 'auto', sites: [] };

function toast(msg) {
  const el = document.getElementById('toast');
  el.textContent = msg;
  el.classList.add('show');
  clearTimeout(window._tt);
  window._tt = setTimeout(() => el.classList.remove('show'), 2200);
}

function esc(s) {
  return String(s || '').replace(/[&<>"']/g, c => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]));
}

function fillPreset(name, url, scale, ua, awake) {
  document.getElementById('f-name').value = name;
  document.getElementById('f-url').value = url;
  document.getElementById('f-scale').value = scale;
  document.getElementById('f-ua').checked = ua;
  document.getElementById('f-awake').checked = awake;
}

function render() {
  const list = document.getElementById('site-list');
  if (!state.sites || state.sites.length === 0) {
    list.innerHTML = '<div class="sub">暂无站点</div>';
  } else {
    list.innerHTML = state.sites.map((s, idx) => {
      const isAct = s.id === state.active_site_id;
      const badges = [
        isAct ? '<span class="badge dark">当前</span>' : '',
        s.keep_awake ? '<span class="badge">防休眠</span>' : '',
        '<span class="badge">' + esc(s.scale_factor || '2.0') + 'x</span>'
      ].join('');
      return ''
        + '<div class="site-item ' + (isAct ? 'active' : '') + '">'
        + '  <div class="site-head"><div class="site-name">' + esc(s.name) + badges + '</div></div>'
        + '  <div class="site-url">' + esc(s.url) + '</div>'
        + '  <div class="site-actions">'
        + '    <button type="button" class="primary" data-id="' + esc(s.id) + '" onclick="openSite(this.dataset.id)">在 Kindle 打开</button>'
        + '    <button type="button" onclick="toggleAwake(' + idx + ')">' + (s.keep_awake ? '取消防休眠' : '设为防休眠') + '</button>'
        + (idx > 0 ? '<button type="button" onclick="moveSite(' + idx + ',-1)">上移</button>' : '')
        + (state.sites.length > 1 ? '<button type="button" class="danger" onclick="delSite(' + idx + ')">删除</button>' : '')
        + '  </div>'
        + '</div>';
    }).join('');
  }
  document.querySelectorAll('#ui-mode-seg button').forEach(btn => {
    btn.classList.toggle('active', btn.dataset.mode === state.ui_mode);
  });
}

async function load() {
  try {
    const r = await fetch('/api/config');
    const j = await r.json();
    if (j.ok) { state = j.config; render(); }
  } catch (e) { toast('读取配置失败'); }
}

async function save(openSiteId) {
  try {
    const r = await fetch('/api/config', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ config: state, open_site_id: openSiteId || '' })
    });
    const j = await r.json();
    if (!j.ok) { toast(j.error || '保存失败'); return false; }
    state = j.config;
    render();
    return true;
  } catch (e) {
    toast('连接已断开，如需继续请在 Kindle 上重新扫码');
    return false;
  }
}

async function openSite(id) {
  try {
    const r = await fetch('/api/open', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ site_id: id })
    });
    const j = await r.json();
    if (!j.ok) { toast(j.error || '切换失败'); return; }
    state = j.config;
    render();
    toast('已通知 Kindle 切换站点');
  } catch (e) {
    toast('连接已断开，如需继续请在 Kindle 上重新扫码');
  }
}

async function addSite(openNow) {
  const name = document.getElementById('f-name').value.trim();
  const url = document.getElementById('f-url').value.trim();
  const scale = document.getElementById('f-scale').value;
  const ua = document.getElementById('f-ua').checked;
  const awake = document.getElementById('f-awake').checked;
  if (!url) { toast('请先输入网址'); return; }
  const id = 'site-' + Date.now();
  state.sites.push({ id, name: name || url, url, scale_factor: scale, desktop_ua: ua, keep_awake: awake });
  const ok = await save(openNow ? id : '');
  if (ok) {
    document.getElementById('f-name').value = '';
    document.getElementById('f-url').value = '';
    toast(openNow ? '已添加并正在 Kindle 上打开' : '已添加到站点列表');
  } else {
    state.sites.pop();
  }
}

async function toggleAwake(idx) {
  state.sites[idx].keep_awake = !state.sites[idx].keep_awake;
  if (await save('')) toast('已更新防休眠设置');
}

async function moveSite(idx, delta) {
  const to = idx + delta;
  if (to < 0 || to >= state.sites.length) return;
  const tmp = state.sites[idx];
  state.sites[idx] = state.sites[to];
  state.sites[to] = tmp;
  if (await save('')) toast('已调整顺序');
}

async function delSite(idx) {
  if (state.sites.length <= 1) { toast('至少保留一个站点'); return; }
  state.sites.splice(idx, 1);
  if (await save('')) toast('已删除站点');
}

async function setUIMode(mode) {
  state.ui_mode = mode;
  if (await save('')) toast('进程模式已保存');
}

load();
</script>
</body>
</html>
`
