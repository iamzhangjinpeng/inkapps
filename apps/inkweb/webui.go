package main

const inkWebConfigHTML = `<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1,maximum-scale=1,viewport-fit=cover">
<title>墨水网页 · 站点配置</title>
<style>
:root{
  --bg:#f4f5f7;--surface:#ffffff;--surface-2:#f0f2f5;--border:#e5e7eb;
  --text:#111827;--muted:#6b7280;--accent:#2563eb;--accent-soft:#eff6ff;
  --danger:#dc2626;--danger-soft:#fef2f2;--ok:#16a34a;
  --shadow:0 1px 2px rgba(15,23,42,.05);
  --radius:14px;
}
[data-theme="dark"]{
  --bg:#0f1115;--surface:#181b22;--surface-2:#222631;--border:#2b303c;
  --text:#f3f4f6;--muted:#9ca3af;--accent:#3b82f6;--accent-soft:rgba(59,130,246,.16);
  --danger:#f87171;--danger-soft:rgba(248,113,113,.15);--ok:#4ade80;
  --shadow:0 1px 3px rgba(0,0,0,.35);
}
*{box-sizing:border-box;-webkit-tap-highlight-color:transparent}
html,body{margin:0;padding:0;background:var(--bg);color:var(--text);font-family:-apple-system,BlinkMacSystemFont,"SF Pro Text","PingFang SC","Helvetica Neue",sans-serif;font-size:15px;line-height:1.45}
button,input,select{font:inherit;color:inherit}
button{cursor:pointer}

/* Top sticky header */
.topbar{position:sticky;top:0;z-index:30;background:var(--surface);border-bottom:1px solid var(--border);padding:10px 14px;display:flex;align-items:center;justify-content:space-between;gap:10px}
.brand{display:flex;align-items:center;gap:9px;font-weight:700;font-size:17px;letter-spacing:-.2px;min-width:0}
.brand-ico{width:30px;height:30px;border-radius:9px;background:var(--accent-soft);color:var(--accent);display:flex;align-items:center;justify-content:center;flex-shrink:0}
.brand-count{font-size:12px;font-weight:600;padding:2px 8px;border-radius:999px;background:var(--surface-2);color:var(--muted);flex-shrink:0}
.top-actions{display:flex;align-items:center;gap:6px;flex-shrink:0}

.btn{display:inline-flex;align-items:center;justify-content:center;gap:5px;padding:7px 12px;border-radius:10px;border:1px solid var(--border);background:var(--surface);color:var(--text);font-size:13.5px;font-weight:600;transition:background .15s,border-color .15s,opacity .15s}
.btn:active{transform:scale(.97)}
.btn:disabled{opacity:.6;cursor:not-allowed;transform:none}
.btn-primary{background:var(--accent);border-color:var(--accent);color:#fff}
.btn-soft{background:var(--accent-soft);border-color:transparent;color:var(--accent)}
.btn-danger-solid{background:var(--danger);border-color:var(--danger);color:#fff}
.btn-icon{width:34px;height:34px;padding:0}

.wrap{max-width:640px;margin:0 auto;padding:12px 14px calc(40px + env(safe-area-inset-bottom))}

/* Section cards */
.panel{background:var(--surface);border:1px solid var(--border);border-radius:var(--radius);padding:14px;box-shadow:var(--shadow);margin-bottom:12px}
.panel-hdr{display:flex;align-items:center;justify-content:space-between;gap:8px;margin-bottom:11px}
.panel-title{font-size:14px;font-weight:700}
.panel-hint{font-size:12px;color:var(--muted)}

/* Site list */
.list{display:flex;flex-direction:column;gap:8px}
.site-card{background:var(--surface);border:1px solid var(--border);border-radius:var(--radius);padding:11px 12px;box-shadow:var(--shadow);transition:border-color .15s}
.site-card.active{border-color:var(--accent)}
.site-top{display:flex;align-items:flex-start;gap:11px}
.ico-badge{width:38px;height:38px;border-radius:11px;background:var(--surface-2);color:var(--muted);display:flex;align-items:center;justify-content:center;flex-shrink:0;margin-top:1px}
.site-card.active .ico-badge{background:var(--accent-soft);color:var(--accent)}
.meta{flex:1;min-width:0}
.name-row{display:flex;align-items:center;flex-wrap:wrap;gap:5px}
.name{font-weight:600;font-size:14.5px;word-break:break-word}
.badge{display:inline-flex;align-items:center;font-size:11px;font-weight:600;padding:1px 7px;border-radius:999px;background:var(--surface-2);color:var(--muted)}
.badge.active{background:var(--accent-soft);color:var(--accent)}
.site-url{font-size:12.5px;color:var(--muted);margin-top:2px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.site-actions{display:flex;align-items:center;justify-content:space-between;gap:8px;margin-top:10px;padding-top:9px;border-top:1px solid var(--border)}
.site-actions-left{display:flex;flex-wrap:wrap;gap:6px}
.site-actions .btn{padding:6px 10px;border-radius:9px;font-size:13px}
.act-del{width:34px;height:34px;border-radius:9px;border:none;background:transparent;color:var(--muted);display:flex;align-items:center;justify-content:center;flex-shrink:0;transition:background .15s,color .15s}
.act-del:hover{background:var(--danger-soft);color:var(--danger)}

/* Quick preset pills */
.pills{display:flex;flex-wrap:wrap;gap:6px;margin-bottom:12px}
.pill{padding:5px 11px;border-radius:999px;border:1px solid var(--border);background:var(--surface-2);font-size:12.5px;font-weight:600;color:var(--text);transition:background .15s,border-color .15s,color .15s}
.pill:hover{background:var(--accent-soft);border-color:var(--accent);color:var(--accent)}

/* Form controls */
.field{margin-bottom:10px}
.field label{display:block;font-size:12.5px;font-weight:600;color:var(--muted);margin-bottom:5px}
.input{width:100%;height:40px;padding:0 12px;border-radius:11px;border:1px solid var(--border);background:var(--surface-2);outline:none;font-size:14.5px;transition:border-color .15s,background .15s}
.input:focus{border-color:var(--accent);background:var(--surface)}
.form-row{display:flex;gap:12px;align-items:center;flex-wrap:wrap;margin-bottom:12px}
.form-row > *{flex:1;min-width:130px}
.chk-col{display:flex;flex-direction:column;gap:8px;padding-top:18px}
.chk{display:flex;align-items:center;gap:7px;font-size:13.5px;cursor:pointer;user-select:none}
.chk input{width:16px;height:16px;margin:0;accent-color:var(--accent)}
.row2{display:grid;grid-template-columns:1fr 1fr;gap:8px}
.row2 .btn{padding:10px 12px;border-radius:11px;font-size:14px}

/* Segmented control */
.seg{display:grid;grid-template-columns:repeat(3,1fr);gap:8px}
.seg .btn{padding:9px 8px;border-radius:11px;font-size:13.5px}
.seg .btn.active{background:var(--accent-soft);border-color:var(--accent);color:var(--accent)}

/* Empty */
.empty{text-align:center;padding:34px 16px;color:var(--muted);background:var(--surface);border:1px solid var(--border);border-radius:var(--radius);font-size:14px}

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
.sheet-url{display:block;font-size:12.5px;color:var(--muted);margin-top:4px;word-break:break-all}
.sheet .row2 .btn{padding:11px;border-radius:12px;font-size:14.5px}

/* Toast */
.toast{position:fixed;left:50%;bottom:24px;transform:translateX(-50%) translateY(20px);background:#111827;color:#fff;padding:9px 16px;border-radius:999px;font-size:13.5px;font-weight:500;opacity:0;pointer-events:none;transition:opacity .2s,transform .2s;z-index:60;max-width:90vw;text-align:center}
[data-theme="dark"] .toast{background:#f3f4f6;color:#111827}
.toast.show{opacity:1;transform:translateX(-50%) translateY(0)}
</style>
</head>
<body>
<header class="topbar">
  <div class="brand">
    <span class="brand-ico">
      <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.1" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="10"/><line x1="2" y1="12" x2="22" y2="12"/><path d="M12 2a15.3 15.3 0 0 1 4 10 15.3 15.3 0 0 1-4 10 15.3 15.3 0 0 1-4-10 15.3 15.3 0 0 1 4-10z"/></svg>
    </span>
    <span>墨水网页</span>
    <span class="brand-count" id="siteCount">加载中</span>
  </div>
  <div class="top-actions">
    <button class="btn btn-icon" id="btnTheme" type="button" title="切换主题" aria-label="切换主题"></button>
  </div>
</header>

<main class="wrap">
  <section class="panel">
    <div class="panel-hdr">
      <span class="panel-title">已保存站点</span>
      <span class="panel-hint">点击「打开」立即在 Kindle 跳转</span>
    </div>
    <div class="list" id="site-list"><div class="empty">加载中...</div></div>
  </section>

  <section class="panel">
    <div class="panel-hdr">
      <span class="panel-title">添加新站点</span>
      <span class="panel-hint">支持公网 https 或局域网 http</span>
    </div>
    <div class="pills" id="presetPills"></div>
    <div class="field">
      <label for="f-name">站点名称</label>
      <input class="input" id="f-name" type="text" placeholder="例如：豆瓣阅读 / Calibre 书库 / 微信读书" autocomplete="off">
    </div>
    <div class="field">
      <label for="f-url">网址</label>
      <input class="input" id="f-url" type="url" placeholder="https://..." autocomplete="off">
    </div>
    <div class="form-row">
      <div>
        <label style="display:block;font-size:12.5px;font-weight:600;color:var(--muted);margin-bottom:5px" for="f-scale">页面缩放</label>
        <select class="input" id="f-scale">
          <option value="1.0">1.0x（原尺寸）</option>
          <option value="1.5">1.5x（偏小）</option>
          <option value="2.0" selected>2.0x（推荐）</option>
          <option value="2.5">2.5x（大字）</option>
        </select>
      </div>
      <div class="chk-col">
        <label class="chk"><input id="f-ua" type="checkbox"> 桌面版 UA</label>
        <label class="chk"><input id="f-awake" type="checkbox"> 打开时防休眠</label>
      </div>
    </div>
    <div class="row2">
      <button class="btn" type="button" id="btnAddOnly">仅添加到列表</button>
      <button class="btn btn-primary" type="button" id="btnAddOpen">添加并立即打开</button>
    </div>
  </section>

  <section class="panel">
    <div class="panel-hdr">
      <span class="panel-title">Kindle 进程模式</span>
      <span class="panel-hint">下次启动生效</span>
    </div>
    <div class="seg" id="ui-mode-seg">
      <button class="btn" type="button" data-mode="auto">自动</button>
      <button class="btn" type="button" data-mode="lite">保留 UI</button>
      <button class="btn" type="button" data-mode="kpp_stop">停书架</button>
    </div>
  </section>
</main>

<div class="backdrop" id="delBackdrop" role="dialog" aria-modal="true" aria-labelledby="delTitle">
  <div class="sheet">
    <div class="sheet-hdr">
      <span class="sheet-title" id="delTitle">确认删除站点？</span>
      <button class="btn btn-icon" id="delClose" type="button" aria-label="关闭">
        <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"><line x1="18" y1="6" x2="6" y2="18"/><line x1="6" y1="6" x2="18" y2="18"/></svg>
      </button>
    </div>
    <p class="sheet-desc">
      将从站点列表中移除 <strong id="delTargetName"></strong>，之后可随时重新添加。
      <span class="sheet-url" id="delTargetUrl"></span>
    </p>
    <div class="row2">
      <button type="button" class="btn" id="delCancel">取消</button>
      <button type="button" class="btn btn-danger-solid" id="delConfirm">确认删除</button>
    </div>
  </div>
</div>

<div class="toast" id="toast"></div>

<script>
(function(){
  const SVG_SUN = '<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="4"/><path d="M12 2v2"/><path d="M12 20v2"/><path d="m4.93 4.93 1.41 1.41"/><path d="m17.66 17.66 1.41 1.41"/><path d="M2 12h2"/><path d="M20 12h2"/><path d="m6.34 17.66-1.41 1.41"/><path d="m19.07 4.93-1.41 1.41"/></svg>';
  const SVG_MOON = '<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M12 3a6 6 0 0 0 9 9 9 9 0 1 1-9-9Z"/></svg>';
  const SVG_GLOBE = '<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="10"/><line x1="2" y1="12" x2="22" y2="12"/><path d="M12 2a15.3 15.3 0 0 1 4 10 15.3 15.3 0 0 1-4 10 15.3 15.3 0 0 1-4-10 15.3 15.3 0 0 1 4-10z"/></svg>';
  const SVG_PLAY = '<svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"><polygon points="5 3 19 12 5 21 5 3"/></svg>';
  const SVG_TRASH = '<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><polyline points="3 6 5 6 21 6"/><path d="M19 6l-1 14a2 2 0 0 1-2 2H8a2 2 0 0 1-2-2L5 6"/><path d="M10 11v6"/><path d="M14 11v6"/><path d="M9 6V4a1 1 0 0 1 1-1h4a1 1 0 0 1 1 1v2"/></svg>';

  const PRESETS = [
    { label: '微信读书', name: '微信读书墨水屏', url: 'https://ink.weread.qq.com', scale: '2.0', ua: true, awake: false },
    { label: '豆瓣阅读', name: '豆瓣阅读', url: 'https://read.douban.com/ebooks/', scale: '2.0', ua: false, awake: false },
    { label: '今日热榜', name: '今日热榜', url: 'https://tophub.today', scale: '2.0', ua: false, awake: false },
    { label: '少数派', name: '少数派', url: 'https://sspai.com', scale: '2.0', ua: false, awake: false },
    { label: '澎湃新闻', name: '澎湃新闻', url: 'https://m.thepaper.cn', scale: '2.0', ua: false, awake: false }
  ];

  const $ = id => document.getElementById(id);
  const esc = s => String(s || '').replace(/[&<>"']/g, c => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]));
  function storeGet(k){ try{ return localStorage.getItem(k); }catch(_){ return null; } }
  function storeSet(k, v){ try{ localStorage.setItem(k, v); }catch(_){} }

  let theme = storeGet('inkweb_theme') || (window.matchMedia && window.matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light');
  function applyTheme(t){
    theme = t;
    document.documentElement.setAttribute('data-theme', t);
    storeSet('inkweb_theme', t);
    $('btnTheme').innerHTML = t === 'dark' ? SVG_SUN : SVG_MOON;
  }
  applyTheme(theme);
  $('btnTheme').onclick = () => applyTheme(theme === 'dark' ? 'light' : 'dark');

  let state = { active_site_id: '', ui_mode: 'auto', sites: [] };
  let toastTimer = null;
  function toast(msg){
    const el = $('toast');
    el.textContent = msg;
    el.classList.add('show');
    clearTimeout(toastTimer);
    toastTimer = setTimeout(() => el.classList.remove('show'), 2400);
  }

  function renderPresets(){
    $('presetPills').innerHTML = PRESETS.map((p, i) =>
      '<button type="button" class="pill" data-preset="' + i + '">+ ' + esc(p.label) + '</button>'
    ).join('');
    $('presetPills').querySelectorAll('[data-preset]').forEach(btn => {
      btn.onclick = () => {
        const p = PRESETS[Number(btn.dataset.preset)];
        if(!p) return;
        $('f-name').value = p.name;
        $('f-url').value = p.url;
        $('f-scale').value = p.scale;
        $('f-ua').checked = p.ua;
        $('f-awake').checked = p.awake;
      };
    });
  }

  function render(){
    const sites = state.sites || [];
    $('siteCount').textContent = sites.length + ' 个';
    const list = $('site-list');
    if(!sites.length){
      list.innerHTML = '<div class="empty">暂无站点，在下方添加一个网址吧</div>';
    } else {
      list.innerHTML = sites.map((s, idx) => {
        const isAct = s.id === state.active_site_id;
        const badges = [
          isAct ? '<span class="badge active">当前</span>' : '',
          s.keep_awake ? '<span class="badge">防休眠</span>' : '',
          '<span class="badge">' + esc(s.scale_factor || '2.0') + 'x</span>',
          s.desktop_ua ? '<span class="badge">桌面</span>' : ''
        ].join('');
        return ''
          + '<div class="site-card' + (isAct ? ' active' : '') + '">'
          + '  <div class="site-top">'
          + '    <span class="ico-badge">' + SVG_GLOBE + '</span>'
          + '    <div class="meta">'
          + '      <div class="name-row"><span class="name">' + esc(s.name) + '</span>' + badges + '</div>'
          + '      <div class="site-url">' + esc(s.url) + '</div>'
          + '    </div>'
          + '  </div>'
          + '  <div class="site-actions">'
          + '    <div class="site-actions-left">'
          + '      <button type="button" class="btn ' + (isAct ? 'btn-primary' : 'btn-soft') + '" data-open="' + esc(s.id) + '">' + SVG_PLAY + (isAct ? '重新打开' : '打开') + '</button>'
          + '      <button type="button" class="btn" data-awake="' + idx + '">' + (s.keep_awake ? '取消防休眠' : '防休眠') + '</button>'
          + (idx > 0 ? '<button type="button" class="btn" data-up="' + idx + '">上移</button>' : '')
          + '    </div>'
          + (sites.length > 1 ? '<button type="button" class="act-del" data-del="' + idx + '" title="删除" aria-label="删除 ' + esc(s.name) + '">' + SVG_TRASH + '</button>' : '')
          + '  </div>'
          + '</div>';
      }).join('');

      list.querySelectorAll('[data-open]').forEach(b => b.onclick = () => openSite(b.dataset.open));
      list.querySelectorAll('[data-awake]').forEach(b => b.onclick = () => toggleAwake(Number(b.dataset.awake)));
      list.querySelectorAll('[data-up]').forEach(b => b.onclick = () => moveSite(Number(b.dataset.up), -1));
      list.querySelectorAll('[data-del]').forEach(b => b.onclick = () => openDeleteConfirm(Number(b.dataset.del)));
    }
    document.querySelectorAll('#ui-mode-seg button').forEach(btn => {
      btn.classList.toggle('active', btn.dataset.mode === state.ui_mode);
    });
  }

  async function load(){
    try{
      const r = await fetch('/api/config');
      const j = await r.json();
      if(j.ok){ state = j.config; render(); }
    }catch(_){
      toast('读取配置失败');
    }
  }

  async function save(openSiteId){
    try{
      const r = await fetch('/api/config', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ config: state, open_site_id: openSiteId || '' })
      });
      const j = await r.json();
      if(!j.ok){ toast(j.error || '保存失败'); return false; }
      state = j.config;
      render();
      return true;
    }catch(_){
      toast('连接已断开，如需继续请在 Kindle 上重新扫码');
      return false;
    }
  }

  async function openSite(id){
    try{
      const r = await fetch('/api/open', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ site_id: id })
      });
      const j = await r.json();
      if(!j.ok){ toast(j.error || '切换失败'); return; }
      state = j.config;
      render();
      toast('已通知 Kindle 切换站点');
    }catch(_){
      toast('连接已断开，如需继续请在 Kindle 上重新扫码');
    }
  }

  let addBusy = false;
  async function addSite(openNow){
    if(addBusy) return;
    const name = $('f-name').value.trim();
    const url = $('f-url').value.trim();
    const scale = $('f-scale').value;
    const ua = $('f-ua').checked;
    const awake = $('f-awake').checked;
    if(!url){ toast('请先输入网址'); $('f-url').focus(); return; }
    addBusy = true;
    $('btnAddOnly').disabled = true;
    $('btnAddOpen').disabled = true;
    try{
      const id = 'site-' + Date.now();
      // Empty name lets the server default it to the URL's host (displayHost).
      state.sites.push({ id, name: name || '', url, scale_factor: scale, desktop_ua: ua, keep_awake: awake });
      const ok = await save(openNow ? id : '');
      if(ok){
        $('f-name').value = '';
        $('f-url').value = '';
        toast(openNow ? '已添加并正在 Kindle 上打开' : '已添加到站点列表');
      } else {
        state.sites.pop();
      }
    } finally {
      addBusy = false;
      $('btnAddOnly').disabled = false;
      $('btnAddOpen').disabled = false;
    }
  }

  async function toggleAwake(idx){
    if(!state.sites[idx]) return;
    state.sites[idx].keep_awake = !state.sites[idx].keep_awake;
    if(await save('')){ toast('已更新防休眠设置'); }
    else { await load(); }
  }

  async function moveSite(idx, delta){
    const to = idx + delta;
    if(to < 0 || to >= state.sites.length) return;
    const tmp = state.sites[idx];
    state.sites[idx] = state.sites[to];
    state.sites[to] = tmp;
    if(await save('')){ toast('已调整顺序'); }
    else { await load(); }
  }

  /* Delete confirmation bottom sheet */
  let pendingDelIdx = -1;
  let delBusy = false;
  function closeDeleteConfirm(){
    pendingDelIdx = -1;
    $('delBackdrop').classList.remove('open');
  }
  function openDeleteConfirm(idx){
    if(state.sites.length <= 1){ toast('至少保留一个站点'); return; }
    const s = state.sites[idx];
    if(!s) return;
    pendingDelIdx = idx;
    $('delTitle').textContent = '确认删除「' + s.name + '」？';
    $('delTargetName').textContent = '「' + s.name + '」';
    $('delTargetUrl').textContent = s.url;
    $('delConfirm').disabled = false;
    $('delConfirm').textContent = '确认删除';
    $('delBackdrop').classList.add('open');
  }
  $('delClose').onclick = $('delCancel').onclick = () => { if(!delBusy) closeDeleteConfirm(); };
  $('delBackdrop').onclick = e => { if(e.target === $('delBackdrop') && !delBusy) closeDeleteConfirm(); };
  document.addEventListener('keydown', e => {
    if(e.key === 'Escape' && $('delBackdrop').classList.contains('open') && !delBusy) closeDeleteConfirm();
  });
  $('delConfirm').onclick = async () => {
    if(delBusy || pendingDelIdx < 0 || pendingDelIdx >= state.sites.length) return;
    if(state.sites.length <= 1){ closeDeleteConfirm(); toast('至少保留一个站点'); return; }
    // Keep a local copy: closing the sheet while the request is in flight must not
    // change where a failed delete is rolled back to.
    const delIdx = pendingDelIdx;
    delBusy = true;
    $('delConfirm').disabled = true;
    $('delConfirm').textContent = '删除中...';
    const removed = state.sites.splice(delIdx, 1)[0];
    try{
      const ok = await save('');
      if(ok){
        closeDeleteConfirm();
        toast('已删除「' + removed.name + '」');
      } else {
        state.sites.splice(delIdx, 0, removed);
        $('delConfirm').disabled = false;
        $('delConfirm').textContent = '确认删除';
      }
    }finally{
      delBusy = false;
    }
  };

  $('btnAddOnly').onclick = () => addSite(false);
  $('btnAddOpen').onclick = () => addSite(true);
  document.querySelectorAll('#ui-mode-seg button').forEach(btn => {
    btn.onclick = async () => {
      state.ui_mode = btn.dataset.mode;
      if(await save('')){ toast('进程模式已保存'); }
      else { await load(); }
    };
  });

  renderPresets();
  load();
})();
</script>
</body>
</html>
`
