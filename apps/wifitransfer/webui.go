package main

const webUIHTML = `<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1,maximum-scale=1,viewport-fit=cover">
<title>Kindle 无线快传 · 文件管理</title>
<style>
:root{
  --bg:#f4f5f7;--surface:#ffffff;--surface-2:#f0f2f5;--border:#e5e7eb;
  --text:#111827;--muted:#6b7280;--accent:#2563eb;--accent-soft:#eff6ff;
  --danger:#dc2626;--danger-soft:#fef2f2;--ok:#16a34a;
  --folder-bg:#fef3c7;--folder-fg:#b45309;
  --book-bg:#dbeafe;--book-fg:#1d4ed8;
  --img-bg:#ede9fe;--img-fg:#6d28d9;
  --other-bg:#f3f4f6;--other-fg:#4b5563;
  --shadow:0 1px 2px rgba(15,23,42,.05);
  --radius:14px;
}
[data-theme="dark"]{
  --bg:#0f1115;--surface:#181b22;--surface-2:#222631;--border:#2b303c;
  --text:#f3f4f6;--muted:#9ca3af;--accent:#3b82f6;--accent-soft:rgba(59,130,246,.16);
  --danger:#f87171;--danger-soft:rgba(248,113,113,.15);--ok:#4ade80;
  --folder-bg:rgba(245,158,11,.16);--folder-fg:#fbbf24;
  --book-bg:rgba(59,130,246,.18);--book-fg:#60a5fa;
  --img-bg:rgba(139,92,246,.18);--img-fg:#a78bfa;
  --other-bg:#252a36;--other-fg:#9ca3af;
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
.top-actions{display:flex;align-items:center;gap:6px;flex-shrink:0}
.btn{display:inline-flex;align-items:center;justify-content:center;gap:5px;padding:7px 12px;border-radius:10px;border:1px solid var(--border);background:var(--surface);color:var(--text);font-size:13.5px;font-weight:600;transition:background .15s,border-color .15s}
.btn:active{transform:scale(.97)}
.btn-primary{background:var(--accent);border-color:var(--accent);color:#fff}
.btn-icon{width:34px;height:34px;padding:0}
.btn-danger{background:var(--danger-soft);border-color:transparent;color:var(--danger)}

.wrap{max-width:780px;margin:0 auto;padding:12px 14px 88px}

/* Shortcut pills + storage */
.quick-row{display:flex;align-items:center;justify-content:space-between;gap:8px;flex-wrap:wrap;margin-bottom:10px}
.pills{display:flex;gap:6px;overflow-x:auto;padding-bottom:2px;scrollbar-width:none}
.pills::-webkit-scrollbar{display:none}
.pill{padding:6px 12px;border-radius:999px;border:1px solid var(--border);background:var(--surface);font-size:13px;font-weight:600;color:var(--muted);white-space:nowrap;display:inline-flex;align-items:center;gap:5px}
.pill.active{background:var(--accent-soft);border-color:var(--accent);color:var(--accent)}
.safe-pill{font-size:12px;padding:5px 10px}

.disk-bar{display:flex;align-items:center;gap:10px;font-size:12px;color:var(--muted);margin-bottom:10px}
.disk-track{flex:1;height:5px;background:var(--border);border-radius:999px;overflow:hidden}
.disk-fill{height:100%;background:var(--accent);border-radius:999px;transition:width .3s}

/* Breadcrumbs */
.crumbs{display:flex;align-items:center;flex-wrap:wrap;gap:4px;font-size:13.5px;margin-bottom:10px;color:var(--muted)}
.crumb{background:none;border:none;padding:3px 6px;border-radius:7px;color:var(--muted);font-weight:500}
.crumb:hover{background:var(--surface-2);color:var(--text)}
.crumb.cur{color:var(--text);font-weight:700}

/* Search & Sort */
.toolbar{display:flex;gap:8px;margin-bottom:12px}
.search-box{flex:1;position:relative}
.search-box svg{position:absolute;left:11px;top:50%;transform:translateY(-50%);color:var(--muted);pointer-events:none}
.search-box input{width:100%;height:38px;padding:0 12px 0 34px;border-radius:11px;border:1px solid var(--border);background:var(--surface);outline:none;font-size:14px}
.search-box input:focus{border-color:var(--accent)}
.sort-sel{height:38px;padding:0 10px;border-radius:11px;border:1px solid var(--border);background:var(--surface);font-size:13px;outline:none;max-width:132px}

/* Expandable Dropzone */
.dropzone{display:none;background:var(--surface);border:2px dashed var(--border);border-radius:16px;padding:22px 16px;text-align:center;margin-bottom:14px;transition:border-color .15s,background .15s}
.dropzone.open{display:block}
.dropzone.dragover{border-color:var(--accent);background:var(--accent-soft)}
.dz-ico{width:44px;height:44px;margin:0 auto 8px;border-radius:12px;background:var(--surface-2);color:var(--muted);display:flex;align-items:center;justify-content:center}
.dz-title{font-size:14px;color:var(--muted);margin:0 0 12px}
.dz-btns{display:flex;gap:8px;justify-content:center;flex-wrap:wrap}
.dz-btns .btn{padding:10px 18px;border-radius:11px;font-size:14px}
.dz-hint{font-size:12px;color:var(--muted);margin:10px 0 0}

/* Upload queue */
.queue{display:none;background:var(--surface);border:1px solid var(--border);border-radius:14px;padding:10px 12px;margin-bottom:14px}
.queue.open{display:block}
.q-item{padding:6px 0;border-bottom:1px solid var(--border)}
.q-item:last-child{border-bottom:none}
.q-top{display:flex;justify-content:space-between;gap:8px;font-size:13px;margin-bottom:5px}
.q-name{overflow:hidden;text-overflow:ellipsis;white-space:nowrap;font-weight:600}
.q-stat{color:var(--muted);flex-shrink:0;font-variant-numeric:tabular-nums}
.q-bar{height:5px;background:var(--surface-2);border-radius:999px;overflow:hidden}
.q-bar i{display:block;height:100%;background:var(--accent);width:0;transition:width .12s}
.q-bar.done i{background:var(--ok)}
.q-bar.err i{background:var(--danger)}

/* List View */
.list{display:flex;flex-direction:column;gap:8px}
.card{display:flex;align-items:center;gap:12px;background:var(--surface);border:1px solid var(--border);border-radius:var(--radius);padding:11px 12px;box-shadow:var(--shadow);transition:border-color .15s,transform .1s;cursor:pointer}
.card:active{transform:scale(.99)}
.ico-badge{width:42px;height:42px;border-radius:11px;display:flex;align-items:center;justify-content:center;flex-shrink:0;overflow:hidden}
.ico-badge.folder{background:var(--folder-bg);color:var(--folder-fg)}
.ico-badge.book{background:var(--book-bg);color:var(--book-fg)}
.ico-badge.image{background:var(--img-bg);color:var(--img-fg)}
.ico-badge.text,.ico-badge.other{background:var(--other-bg);color:var(--other-fg)}
.ico-badge img{width:100%;height:100%;object-fit:cover}
.meta{flex:1;min-width:0}
.name{font-weight:600;font-size:14.5px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.sub{font-size:12.5px;color:var(--muted);margin-top:2px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.act-btn{width:34px;height:34px;border-radius:9px;border:none;background:transparent;color:var(--muted);display:flex;align-items:center;justify-content:center;flex-shrink:0}
.act-btn:hover{background:var(--surface-2);color:var(--text)}

/* Grid View */
.grid{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:10px}
@media(min-width:600px){.grid{grid-template-columns:repeat(3,minmax(0,1fr))}}
.gcard{background:var(--surface);border:1px solid var(--border);border-radius:var(--radius);overflow:hidden;box-shadow:var(--shadow);cursor:pointer;display:flex;flex-direction:column}
.gthumb{height:118px;display:flex;align-items:center;justify-content:center;background:var(--surface-2);position:relative;overflow:hidden}
.gthumb img{width:100%;height:100%;object-fit:cover}
.gthumb .ico-badge{width:54px;height:54px;border-radius:15px}
.ginfo{padding:9px 10px;display:flex;align-items:center;gap:6px}
.ginfo .meta{flex:1;min-width:0}
.ginfo .name{font-size:13.5px}
.ginfo .sub{font-size:11.5px}

/* Empty & Loading */
.empty{text-align:center;padding:48px 20px;color:var(--muted);background:var(--surface);border:1px solid var(--border);border-radius:16px}
.empty p{margin:8px 0 0;font-size:14px}

/* Modal / Bottom Sheet */
.backdrop{position:fixed;inset:0;z-index:50;background:rgba(0,0,0,.45);display:none;align-items:flex-end;justify-content:center;padding:0}
@media(min-width:560px){.backdrop{align-items:center;padding:20px}}
.backdrop.open{display:flex}
.sheet{width:100%;max-width:460px;background:var(--surface);border-radius:20px 20px 0 0;padding:18px 18px calc(18px + env(safe-area-inset-bottom));box-shadow:0 12px 40px rgba(0,0,0,.25);max-height:88vh;overflow-y:auto}
@media(min-width:560px){.sheet{border-radius:18px;padding:20px}}
.sheet-hdr{display:flex;align-items:center;justify-content:space-between;gap:10px;margin-bottom:14px}
.sheet-title{font-weight:700;font-size:16px;word-break:break-all}
.preview-box{width:100%;max-height:260px;border-radius:12px;overflow:hidden;background:var(--surface-2);margin-bottom:14px;display:flex;align-items:center;justify-content:center}
.preview-box img{max-width:100%;max-height:260px;object-fit:contain;display:block}
.detail-grid{display:grid;grid-template-columns:auto 1fr;gap:6px 14px;font-size:13.5px;margin-bottom:16px;padding:12px;background:var(--surface-2);border-radius:12px}
.detail-grid dt{color:var(--muted)}
.detail-grid dd{margin:0;word-break:break-all;font-weight:500}
.sheet-actions{display:flex;flex-direction:column;gap:8px}
.sheet-actions .btn{width:100%;padding:11px;border-radius:12px;font-size:14.5px}
.field{width:100%;height:42px;padding:0 12px;border-radius:11px;border:1px solid var(--border);background:var(--surface-2);outline:none;margin-bottom:12px;font-size:15px}
.field:focus{border-color:var(--accent);background:var(--surface)}
.row2{display:grid;grid-template-columns:1fr 1fr;gap:8px}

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
      <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"><path d="M4 20h16a2 2 0 0 0 2-2V8a2 2 0 0 0-2-2h-7.93a2 2 0 0 1-1.66-.9l-.82-1.2A2 2 0 0 0 7.93 3H4a2 2 0 0 0-2 2v13c0 1.1.9 2 2 2Z"/></svg>
    </span>
    <span>Kindle 无线快传</span>
  </div>
  <div class="top-actions">
    <button class="btn btn-primary" id="btnToggleUpload" type="button">
      <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.3" stroke-linecap="round" stroke-linejoin="round"><path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4"/><polyline points="17 8 12 3 7 8"/><line x1="12" y1="3" x2="12" y2="15"/></svg>
      上传
    </button>
    <button class="btn" id="btnNewFolder" type="button" title="新建文件夹">
      <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.1" stroke-linecap="round" stroke-linejoin="round"><path d="M12 10v6"/><path d="M9 13h6"/><path d="M4 20h16a2 2 0 0 0 2-2V8a2 2 0 0 0-2-2h-7.93a2 2 0 0 1-1.66-.9l-.82-1.2A2 2 0 0 0 7.93 3H4a2 2 0 0 0-2 2v13c0 1.1.9 2 2 2Z"/></svg>
      新建
    </button>
    <button class="btn btn-icon" id="btnView" type="button" title="切换视图"></button>
    <button class="btn btn-icon" id="btnTheme" type="button" title="切换主题"></button>
  </div>
</header>

<main class="wrap">
  <div class="quick-row">
    <div class="pills" id="quickPills"></div>
    <button class="pill safe-pill" id="btnSafe" type="button" title="安全模式仅显示书籍、图片与普通目录"></button>
  </div>

  <div class="disk-bar" id="diskBar" style="display:none">
    <div class="disk-track"><div class="disk-fill" id="diskFill"></div></div>
    <span id="diskText"></span>
  </div>

  <nav class="crumbs" id="crumbs"></nav>

  <div class="toolbar">
    <div class="search-box">
      <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"><circle cx="11" cy="11" r="8"/><path d="m21 21-4.3-4.3"/></svg>
      <input id="searchInput" type="search" placeholder="搜索当前目录..." autocomplete="off">
    </div>
    <select class="sort-sel" id="sortSel" aria-label="排序方式">
      <option value="name_asc">名称 A-Z</option>
      <option value="name_desc">名称 Z-A</option>
      <option value="time_desc">最新修改</option>
      <option value="size_desc">从大到小</option>
      <option value="type">按类型</option>
    </select>
  </div>

  <section class="dropzone" id="dropzone">
    <div class="dz-ico">
      <svg width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4"/><polyline points="17 8 12 3 7 8"/><line x1="12" y1="3" x2="12" y2="15"/></svg>
    </div>
    <p class="dz-title">拖拽文件到此处，或点击下方按钮上传到当前目录</p>
    <div class="dz-btns">
      <button class="btn btn-primary" id="btnPickFiles" type="button">+ 选择文件</button>
      <button class="btn" id="btnPickFolder" type="button">选择文件夹</button>
    </div>
    <p class="dz-hint">支持电子书 / 屏保图片 / 任意文档流式上传（单文件最大 200MB，同名自动保留）</p>
    <input id="fileInput" type="file" multiple hidden>
    <input id="folderInput" type="file" webkitdirectory multiple hidden>
  </section>

  <section class="queue" id="queue"></section>
  <section id="fileContainer"></section>
</main>

<!-- Bottom Sheet / Modal -->
<div class="backdrop" id="backdrop">
  <div class="sheet" id="sheet"></div>
</div>
<div class="toast" id="toast"></div>

<script>
(function(){
  function storageGet(k, def){ try{ const v = localStorage.getItem(k); return v === null ? def : v; }catch(_){ return def; } }
  function storageSet(k, v){ try{ localStorage.setItem(k, v); }catch(_){} }

  const state = {
    info: { booksPath: 'documents', photosPath: 'screensavers' },
    path: '',
    items: [],
    breadcrumbs: [],
    safe: storageGet('wt_safe', '1') !== '0',
    view: storageGet('wt_view', 'list'),
    sort: storageGet('wt_sort', 'name_asc'),
    query: '',
    theme: storageGet('wt_theme', '') || (matchMedia('(prefers-color-scheme:dark)').matches ? 'dark' : 'light'),
    uploadOpen: false,
    loadSeq: 0,
    activeBatches: 0,
    hideQueueTimer: null,
  };

  const $ = id => document.getElementById(id);
  const esc = s => String(s).replace(/[&<>"']/g, c => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]));
  let toastTimer = null;
  function showToast(msg){
    const el = $('toast');
    el.textContent = msg;
    el.classList.add('show');
    clearTimeout(toastTimer);
    toastTimer = setTimeout(()=>el.classList.remove('show'), 2400);
  }

  function fmtSize(n){
    if(n >= 1073741824) return (n/1073741824).toFixed(2)+' GB';
    if(n >= 1048576) return (n/1048576).toFixed(1)+' MB';
    if(n >= 1024) return Math.round(n/1024)+' KB';
    return n+' B';
  }
  function fmtTime(ts){
    if(!ts) return '';
    const d = new Date(ts*1000), diff = (Date.now()-d.getTime())/1000;
    if(diff < 60) return '刚刚';
    if(diff < 3600) return Math.floor(diff/60)+' 分钟前';
    if(diff < 86400) return Math.floor(diff/3600)+' 小时前';
    const y=d.getFullYear(), m=String(d.getMonth()+1).padStart(2,'0'), day=String(d.getDate()).padStart(2,'0');
    return y+'-'+m+'-'+day;
  }

  const ICONS = {
    folder:'<svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M4 20h16a2 2 0 0 0 2-2V8a2 2 0 0 0-2-2h-7.93a2 2 0 0 1-1.66-.9l-.82-1.2A2 2 0 0 0 7.93 3H4a2 2 0 0 0-2 2v13c0 1.1.9 2 2 2Z"/></svg>',
    book:'<svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M4 19.5v-15A2.5 2.5 0 0 1 6.5 2H20v20H6.5a2.5 2.5 0 0 1 0-5H20"/></svg>',
    image:'<svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><rect width="18" height="18" x="3" y="3" rx="2"/><circle cx="9" cy="9" r="2"/><path d="m21 15-3.086-3.086a2 2 0 0 0-2.828 0L6 21"/></svg>',
    text:'<svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M14.5 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7.5L14.5 2z"/><polyline points="14 2 14 8 20 8"/><line x1="16" y1="13" x2="8" y2="13"/><line x1="16" y1="17" x2="8" y2="17"/></svg>',
    other:'<svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M14.5 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7.5L14.5 2z"/><polyline points="14 2 14 8 20 8"/></svg>',
    list:'<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.1" stroke-linecap="round"><line x1="8" y1="6" x2="21" y2="6"/><line x1="8" y1="12" x2="21" y2="12"/><line x1="8" y1="18" x2="21" y2="18"/><line x1="3" y1="6" x2="3.01" y2="6"/><line x1="3" y1="12" x2="3.01" y2="12"/><line x1="3" y1="18" x2="3.01" y2="18"/></svg>',
    grid:'<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.1" stroke-linecap="round" stroke-linejoin="round"><rect width="7" height="7" x="3" y="3" rx="1"/><rect width="7" height="7" x="14" y="3" rx="1"/><rect width="7" height="7" x="14" y="14" rx="1"/><rect width="7" height="7" x="3" y="14" rx="1"/></svg>',
    sun:'<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.1" stroke-linecap="round"><circle cx="12" cy="12" r="4"/><path d="M12 2v2M12 20v2M4.93 4.93l1.41 1.41M17.66 17.66l1.41 1.41M2 12h2M20 12h2M6.34 17.66l-1.41 1.41M19.07 4.93l-1.41 1.41"/></svg>',
    moon:'<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.1" stroke-linecap="round" stroke-linejoin="round"><path d="M12 3a6 6 0 0 0 9 9 9 9 0 1 1-9-9Z"/></svg>',
    more:'<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round"><circle cx="12" cy="5" r="1"/><circle cx="12" cy="12" r="1"/><circle cx="12" cy="19" r="1"/></svg>',
    chev:'<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"><path d="m9 18 6-6-6-6"/></svg>'
  };

  function applyTheme(){
    document.documentElement.setAttribute('data-theme', state.theme);
    $('btnTheme').innerHTML = state.theme === 'dark' ? ICONS.sun : ICONS.moon;
    $('btnView').innerHTML = state.view === 'list' ? ICONS.grid : ICONS.list;
    $('btnSafe').className = 'pill safe-pill' + (state.safe ? ' active' : '');
    $('btnSafe').textContent = state.safe ? '安全视图：仅书与图' : '全部文件';
    $('sortSel').value = state.sort;
  }

  function renderQuickPills(){
    const defs = [
      { label: '书架', path: state.info.booksPath },
      { label: '屏保图', path: state.info.photosPath },
      { label: '全部目录', path: '' }
    ];
    $('quickPills').innerHTML = defs.map(d => {
      const act = d.path === '' ? state.path === '' : (state.path === d.path || state.path.startsWith(d.path + '/'));
      return '<button type="button" class="pill'+(act?' active':'')+'" data-go="'+esc(d.path)+'">'+esc(d.label)+'</button>';
    }).join('');
    $('quickPills').querySelectorAll('button').forEach(b => b.onclick = () => loadDir(b.dataset.go));
  }

  function renderDisk(disk){
    if(!disk || !disk.total){ $('diskBar').style.display='none'; return; }
    $('diskBar').style.display='flex';
    const pct = Math.min(100, Math.round((disk.used / disk.total) * 100));
    $('diskFill').style.width = pct + '%';
    $('diskText').textContent = '可用 ' + fmtSize(disk.free) + ' / ' + fmtSize(disk.total);
  }

  function renderCrumbs(){
    $('crumbs').innerHTML = state.breadcrumbs.map((b, i) => {
      const last = i === state.breadcrumbs.length - 1;
      return (i > 0 ? '<span>/</span>' : '') +
        '<button type="button" class="crumb'+(last?' cur':'')+'" data-go="'+esc(b.path)+'">'+esc(b.name)+'</button>';
    }).join('');
    $('crumbs').querySelectorAll('button').forEach(b => b.onclick = () => loadDir(b.dataset.go));
  }

  function getFilteredSorted(){
    const q = state.query.trim().toLowerCase();
    let arr = state.items.filter(it => !q || it.name.toLowerCase().includes(q));
    arr.sort((a,b) => {
      if(a.isDir !== b.isDir) return a.isDir ? -1 : 1;
      switch(state.sort){
        case 'name_desc': return b.name.localeCompare(a.name, 'zh-CN');
        case 'time_desc': return (b.modTime||0) - (a.modTime||0);
        case 'size_desc': return (b.size||0) - (a.size||0);
        case 'type': return a.category.localeCompare(b.category) || a.name.localeCompare(b.name, 'zh-CN');
        default: return a.name.localeCompare(b.name, 'zh-CN');
      }
    });
    return arr;
  }

  function renderItems(){
    const list = getFilteredSorted();
    const box = $('fileContainer');
    if(!list.length){
      box.innerHTML = '<div class="empty"><strong>'+(state.query ? '没有匹配的文件' : '当前目录为空')+'</strong><p>'+(state.query ? '尝试更换关键词，或关闭安全视图查看全部文件' : '点击右上角「上传」即可向此目录传输文件')+'</p></div>';
      return;
    }
    if(state.view === 'grid'){
      box.innerHTML = '<div class="grid">' + list.map((it, idx) => {
        const thumb = it.category === 'image'
          ? '<img loading="lazy" src="/api/preview?path='+encodeURIComponent(it.path)+'" alt="">'
          : '<span class="ico-badge '+it.category+'">'+(ICONS[it.category]||ICONS.other)+'</span>';
        const sub = it.isDir ? '文件夹' : fmtSize(it.size);
        return '<div class="gcard" data-idx="'+idx+'">'+
          '<div class="gthumb">'+thumb+'</div>'+
          '<div class="ginfo"><div class="meta"><div class="name">'+esc(it.name)+'</div><div class="sub">'+esc(sub)+'</div></div>'+
          '<button type="button" class="act-btn" data-menu="'+idx+'" aria-label="操作">'+ICONS.more+'</button></div></div>';
      }).join('') + '</div>';
    } else {
      box.innerHTML = '<div class="list">' + list.map((it, idx) => {
        const ext = it.isDir ? '文件夹' : (it.name.includes('.') ? it.name.split('.').pop().toUpperCase() : '文件');
        const sub = it.isDir ? ('文件夹 · ' + fmtTime(it.modTime)) : (ext + ' · ' + fmtSize(it.size) + ' · ' + fmtTime(it.modTime));
        const badge = it.category === 'image'
          ? '<span class="ico-badge image"><img loading="lazy" src="/api/preview?path='+encodeURIComponent(it.path)+'" alt=""></span>'
          : '<span class="ico-badge '+it.category+'">'+(ICONS[it.category]||ICONS.other)+'</span>';
        return '<div class="card" data-idx="'+idx+'">'+badge+
          '<div class="meta"><div class="name">'+esc(it.name)+'</div><div class="sub">'+esc(sub)+'</div></div>'+
          '<button type="button" class="act-btn" data-menu="'+idx+'" aria-label="操作">'+(it.isDir ? ICONS.more : ICONS.chev)+'</button></div>';
      }).join('') + '</div>';
    }

    box.querySelectorAll('[data-idx]').forEach(el => {
      el.onclick = e => {
        const menuBtn = e.target.closest('[data-menu]');
        const it = list[Number(el.dataset.idx)];
        if(menuBtn){ e.stopPropagation(); openDetailSheet(it); return; }
        if(it.isDir) loadDir(it.path); else openDetailSheet(it);
      };
    });
  }

  async function loadDir(p){
    const target = p || '';
    const seq = ++state.loadSeq;
    try{
      const r = await fetch('/api/list?path='+encodeURIComponent(target)+'&safe='+(state.safe?'1':'0'));
      const d = await r.json();
      if(seq !== state.loadSeq) return;
      if(!d.ok){ showToast(d.error || '加载失败'); return; }
      if(state.path !== (d.path || '')){
        state.query = '';
        $('searchInput').value = '';
      }
      state.path = d.path || '';
      state.items = d.items || [];
      state.breadcrumbs = d.breadcrumbs || [];
      renderQuickPills();
      renderDisk(d.disk);
      renderCrumbs();
      renderItems();
    }catch(err){
      if(seq === state.loadSeq) showToast('连接 Kindle 失败，请检查 Wi-Fi');
    }
  }

  /* Bottom Sheet Helpers */
  function openSheet(html){
    $('sheet').innerHTML = html;
    $('backdrop').classList.add('open');
  }
  function closeSheet(){ $('backdrop').classList.remove('open'); }
  $('backdrop').onclick = e => { if(e.target === $('backdrop')) closeSheet(); };

  function openDetailSheet(it){
    const prev = it.category === 'image'
      ? '<div class="preview-box"><img src="/api/preview?path='+encodeURIComponent(it.path)+'" alt=""></div>'
      : '';
    const dlBtn = !it.isDir
      ? '<a class="btn btn-primary" style="text-decoration:none" href="/api/download?path='+encodeURIComponent(it.path)+'">下载到手机</a>'
      : '<button class="btn btn-primary" id="shOpen" type="button">打开文件夹</button>';
    const renBtn = it.canRename ? '<button class="btn" id="shRename" type="button">重命名</button>' : '';
    const delBtn = it.canDelete ? '<button class="btn btn-danger" id="shDelete" type="button">删除</button>' : '';
    const protNote = (!it.canDelete && !it.canRename) ? '<p style="font-size:12.5px;color:var(--muted);margin:4px 0 0;text-align:center">系统或默认目录受保护，禁止重命名或删除</p>' : '';

    openSheet(
      '<div class="sheet-hdr"><div class="sheet-title">'+esc(it.name)+'</div><button class="btn btn-icon" id="shClose" type="button">✕</button></div>'+
      prev+
      '<dl class="detail-grid">'+
        '<dt>路径</dt><dd>/'+esc(it.path)+'</dd>'+
        '<dt>类型</dt><dd>'+(it.isDir ? '文件夹' : esc(it.category.toUpperCase()))+'</dd>'+
        (!it.isDir ? '<dt>大小</dt><dd>'+esc(fmtSize(it.size))+'</dd>' : '')+
        '<dt>修改</dt><dd>'+esc(fmtTime(it.modTime))+'</dd>'+
      '</dl>'+
      '<div class="sheet-actions">'+dlBtn+renBtn+delBtn+protNote+'</div>'
    );
    $('shClose').onclick = closeSheet;
    if($('shOpen')) $('shOpen').onclick = () => { closeSheet(); loadDir(it.path); };
    if($('shRename')) $('shRename').onclick = () => openRenameSheet(it);
    if($('shDelete')) $('shDelete').onclick = () => openDeleteConfirm(it);
  }

  function openRenameSheet(it){
    openSheet(
      '<div class="sheet-hdr"><div class="sheet-title">重命名</div><button class="btn btn-icon" id="shClose" type="button">✕</button></div>'+
      '<input class="field" id="renInput" value="'+esc(it.name)+'" autocomplete="off">'+
      '<div class="row2"><button class="btn" id="renCancel" type="button">取消</button><button class="btn btn-primary" id="renOk" type="button">保存</button></div>'
    );
    $('shClose').onclick = $('renCancel').onclick = closeSheet;
    const inp = $('renInput'); inp.focus(); inp.select();
    let busy = false;
    const submit = async () => {
      const newName = inp.value.trim();
      if(!newName || busy) return;
      busy = true;
      $('renOk').disabled = true;
      try{
        const r = await fetch('/api/rename', {method:'POST', headers:{'Content-Type':'application/json'}, body:JSON.stringify({path:it.path, newName})});
        const d = await r.json();
        if(!d.ok){ showToast(d.error || '重命名失败'); return; }
        closeSheet(); showToast('已重命名为 ' + d.name); loadDir(state.path);
      }catch(_){
        showToast('网络异常，重命名失败');
      }finally{
        busy = false;
        if($('renOk')) $('renOk').disabled = false;
      }
    };
    $('renOk').onclick = submit;
    inp.onkeydown = e => { if(e.key==='Enter') submit(); };
  }

  function openDeleteConfirm(it){
    openSheet(
      '<div class="sheet-hdr"><div class="sheet-title">确认删除「'+esc(it.name)+'」？</div><button class="btn btn-icon" id="shClose" type="button">✕</button></div>'+
      '<p style="margin:0 0 16px;color:var(--muted);font-size:14px">将永久删除 <strong>'+esc(it.name)+'</strong>'+(it.isDir?'（含其内部所有文件）':'')+'，此操作不可撤销。</p>'+
      '<div class="row2"><button class="btn" id="delCancel" type="button">取消</button><button class="btn btn-danger" id="delOk" type="button">确认删除</button></div>'
    );
    $('shClose').onclick = $('delCancel').onclick = closeSheet;
    let busy = false;
    $('delOk').onclick = async () => {
      if(busy) return;
      busy = true;
      $('delOk').disabled = true;
      try{
        const r = await fetch('/api/delete', {method:'POST', headers:{'Content-Type':'application/json'}, body:JSON.stringify({path:it.path})});
        const d = await r.json();
        if(!d.ok){ showToast(d.error || '删除失败'); return; }
        closeSheet(); showToast('已删除 ' + it.name); loadDir(state.path);
      }catch(_){
        showToast('网络异常，删除失败');
      }finally{
        busy = false;
        if($('delOk')) $('delOk').disabled = false;
      }
    };
  }

  function openMkdirSheet(){
    openSheet(
      '<div class="sheet-hdr"><div class="sheet-title">新建文件夹</div><button class="btn btn-icon" id="shClose" type="button">✕</button></div>'+
      '<input class="field" id="mkInput" placeholder="输入文件夹名称（如：科幻小说）" autocomplete="off">'+
      '<div class="row2"><button class="btn" id="mkCancel" type="button">取消</button><button class="btn btn-primary" id="mkOk" type="button">创建</button></div>'
    );
    $('shClose').onclick = $('mkCancel').onclick = closeSheet;
    const inp = $('mkInput'); inp.focus();
    let busy = false;
    const submit = async () => {
      const name = inp.value.trim();
      if(!name || busy) return;
      busy = true;
      $('mkOk').disabled = true;
      try{
        const r = await fetch('/api/mkdir', {method:'POST', headers:{'Content-Type':'application/json'}, body:JSON.stringify({path:state.path, name})});
        const d = await r.json();
        if(!d.ok){ showToast(d.error || '创建失败'); return; }
        closeSheet(); showToast('已创建 ' + d.name); loadDir(state.path);
      }catch(_){
        showToast('网络异常，创建失败');
      }finally{
        busy = false;
        if($('mkOk')) $('mkOk').disabled = false;
      }
    };
    $('mkOk').onclick = submit;
    inp.onkeydown = e => { if(e.key==='Enter') submit(); };
  }

  /* Streaming Upload with real XHR progress */
  async function uploadFiles(fileList){
    const files = Array.from(fileList || []);
    if(!files.length) return;
    const targetPath = state.path;
    const q = $('queue');
    clearTimeout(state.hideQueueTimer);
    if(state.activeBatches === 0) q.innerHTML = '';
    q.classList.add('open');
    state.activeBatches++;

    let okCount = 0;
    try{
      for(let i=0; i<files.length; i++){
        const f = files[i];
        const row = document.createElement('div');
        row.className = 'q-item';
        row.innerHTML = '<div class="q-top"><span class="q-name">'+esc(f.webkitRelativePath || f.name)+'</span><span class="q-stat">0%</span></div><div class="q-bar"><i></i></div>';
        q.appendChild(row);
        const stat = row.querySelector('.q-stat');
        const bar = row.querySelector('.q-bar');
        const fill = row.querySelector('.q-bar i');

        const ok = await new Promise(resolve => {
          const fd = new FormData();
          if(f.webkitRelativePath) fd.append('relpath', f.webkitRelativePath);
          fd.append('file', f, f.name);
          const xhr = new XMLHttpRequest();
          xhr.open('POST', '/api/upload?path=' + encodeURIComponent(targetPath));
          xhr.upload.onprogress = e => {
            if(e.lengthComputable){
              const pct = Math.round((e.loaded/e.total)*100);
              fill.style.width = pct + '%';
              stat.textContent = pct + '%';
            }
          };
          xhr.onload = () => {
            try{
              const res = JSON.parse(xhr.responseText || '{}');
              if(xhr.status === 200 && res.ok){
                fill.style.width = '100%';
                bar.classList.add('done');
                stat.textContent = '完成';
                resolve(true);
                return;
              }
              bar.classList.add('err');
              stat.textContent = res.error || '失败';
              resolve(false);
            }catch(_){
              bar.classList.add('err'); stat.textContent = '失败'; resolve(false);
            }
          };
          xhr.onerror = () => { bar.classList.add('err'); stat.textContent = '网络中断'; resolve(false); };
          xhr.send(fd);
        });
        if(ok) okCount++;
      }
      showToast('上传完成：成功 ' + okCount + ' / ' + files.length + ' 个');
      if(state.path === targetPath) loadDir(state.path);
    }finally{
      state.activeBatches--;
      if(state.activeBatches === 0){
        state.hideQueueTimer = setTimeout(()=>{ if(state.activeBatches === 0) q.classList.remove('open'); }, 3000);
      }
    }
  }

  /* Bind controls */
  $('btnToggleUpload').onclick = () => {
    state.uploadOpen = !state.uploadOpen;
    $('dropzone').classList.toggle('open', state.uploadOpen);
  };
  $('btnNewFolder').onclick = openMkdirSheet;
  $('btnView').onclick = () => {
    state.view = state.view === 'list' ? 'grid' : 'list';
    storageSet('wt_view', state.view);
    applyTheme(); renderItems();
  };
  $('btnTheme').onclick = () => {
    state.theme = state.theme === 'dark' ? 'light' : 'dark';
    storageSet('wt_theme', state.theme);
    applyTheme();
  };
  $('btnSafe').onclick = () => {
    state.safe = !state.safe;
    storageSet('wt_safe', state.safe ? '1' : '0');
    applyTheme(); loadDir(state.path);
  };
  $('searchInput').oninput = e => { state.query = e.target.value; renderItems(); };
  $('sortSel').onchange = e => { state.sort = e.target.value; storageSet('wt_sort', state.sort); renderItems(); };

  $('btnPickFiles').onclick = () => $('fileInput').click();
  $('btnPickFolder').onclick = () => $('folderInput').click();
  $('fileInput').onchange = e => { uploadFiles(e.target.files); e.target.value=''; };
  $('folderInput').onchange = e => { uploadFiles(e.target.files); e.target.value=''; };

  const dz = $('dropzone');
  ['dragenter','dragover'].forEach(ev => dz.addEventListener(ev, e => { e.preventDefault(); dz.classList.add('dragover'); }));
  ['dragleave','drop'].forEach(ev => dz.addEventListener(ev, e => { e.preventDefault(); dz.classList.remove('dragover'); }));
  dz.addEventListener('drop', e => { if(e.dataTransfer && e.dataTransfer.files) uploadFiles(e.dataTransfer.files); });
  document.addEventListener('dragover', e => { e.preventDefault(); if(!state.uploadOpen){ state.uploadOpen=true; dz.classList.add('open'); } });

  /* Boot */
  applyTheme();
  fetch('/api/info').then(r=>r.json()).then(info => {
    state.info = info || state.info;
    // Open books shortcut by default so phone users land directly on their library
    loadDir(state.info.booksPath || '');
  }).catch(() => loadDir(''));
})();
</script>
</body>
</html>
`
