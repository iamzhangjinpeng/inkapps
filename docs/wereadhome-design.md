# 微信读书（wereadhome）开发设计文档

## 1. 背景与目标

**微信读书**（目录 `apps/wereadhome`，Kindle 书架显示名 `微信读书`）是 `inkapps` 套件中的原生 Go 电子墨水屏应用，面向越狱 Kindle（以 Kindle Paperwhite 4 `1072×1448` 16 级灰度屏为基准，自适应不同分辨率）。

核心目标：
1. **严格基于微信读书官方 Skill（`Tencent/WeChatReading`）**：只通过官方 Agent Gateway（`https://i.weread.qq.com/api/agent/gateway`）与用户本人 `WEREAD_API_KEY`（`wrk-...`）只读获取个人阅读数据，不抓取非官方 Cookie、不逆向登录态、不越界调用私有接口。
2. **多维阅读统计看板**：在墨水屏上呈现清晰的周期阅读统计、柱状图、全年 5 级灰度热力图、24 小时阅读节律玫瑰图、偏好与最久阅读排行、以及个人笔记/划线回顾。
3. **锁屏封面引擎**：对齐 `danxiangli` / `onepage` 的 `pkg/screensaver` 守护进程与互斥切换机制，将锁屏拆成「展示内容 × 呈现方式」两个独立维度：所有内容（自动轮换 / 年度热力 / 周期柱图 / 24h 时钟 / 作者词云 / 我的书架 / 数据总览 / 阅读封面）都支持 **全屏**、**ONE 全屏**（上 68% 内容 + 中 4.5% 深色分类条 + 下左信息 + 下右日历栏）与 **ONE 卡片** 三种模式，支持按日/按次自动轮换内容。

---

## 2. 合规与安全边界

1. **零越界登录**：不内置逆向扫码登录协议。用户在官方页面 `https://weread.qq.com/r/weread-skills` 自行微信扫码获取 `wrk-...` API Key，再通过 Kindle 本地局域网配置页（扫码打开、仅本地 Wi-Fi 可达、带 Host/Origin 校验、一次性 CSRF 令牌与 `Cache-Control: no-store`）或 USB 直接写入 `/mnt/us/inkapps/wereadhome/config.json`。
2. **凭据最小化**：`config.json` 权限为 `0600`；API Key 仅保存在本机，不经过任何第三方中转服务器、不写入日志、不出现在 URL 参数中；设置菜单支持一键清除 Key 与本地缓存。
3. **白名单只读接口**：仅调用官方文档公开的只读接口：
   - `/readdata/detail`（阅读统计详情：`weekly` / `monthly` / `annually` / `overall` + `baseTime` 历史周期）
   - `/user/notebooks`（笔记本概览与总笔记数，顶层 `count` + `lastSort` 游标分页）
   - `/book/bookmarklist`（单书划线原文 `markText`，参数 `bookId`）
   - `/review/list/mine`（单书个人想法与点评 `content`/`abstract`，参数小写 `bookid`）
   - `/shelf/sync`（个人书架书籍列表，按官方口径包含 `books + albums + mp`，自动过滤 `secret == 1` 私密书籍/专辑，绝不上锁屏）
   - `/book/recommend`（个性化「为你推荐」书单，携带规范必填顶层 `context`，翻页使用上页最后一条 `searchIdx` 作为 `maxIdx`）
4. **协议与频率克制**：每次 POST 顶层平铺业务参数并携带 `skill_version`（`1.0.7`）；遇到 `upgrade_info` 非阻塞忽略；前端首帧优先读本地缓存，后台异步更新；锁屏守护进程默认距上次同步 ≥ 2 小时才发起静默更新，采用每段 6 秒、最多两段的后台预算——书架内容优先同步 `/shelf/sync` 与 `/book/recommend`，其余内容优先当前周期与年度统计，首段超时后第二段从剩余过期数据续传；笔记本划线仅对最近更新（`sort` 变化）的 Top 12 本书做增量拉取。

---

## 3. 系统架构与模块划分

```text
apps/wereadhome/
├── main.go          # CLI 入口：交互式看板 / -daemon 锁屏守护 / -preview-dir 离线预览出图
├── api.go           # 微信读书官方 Agent Gateway 客户端（鉴权、超时、errcode 中文映射、封面下载）
├── store.go         # 配置持久化（0600）、分周期统计缓存、增量划线句库筛选、日/次轮换状态
├── charts.go        # 纯 Go 16 级灰度图表引擎（柱状图、53×7 年度热力图、24h 极坐标玫瑰图、条形榜）
├── wallpaper.go     # 内容 × 呈现方式渲染（全屏 / ONE 全屏 / ONE 卡片）与书架封面图标
├── ui.go            # 前台 5 页统计看板、设置弹窗、二维码配置遮罩
├── web.go           # 手机扫码配置 API Key 的临时局域网 HTTP 服务（CSRF + 防火墙自动开关）
└── *_test.go        # 离线单元测试（API 协议校验、Store 筛选与轮换、图表绘制、Web CSRF）
```

配套集成文件：
- `scripts/WeReadHome.sh`：Kindle KUAL/书架启动脚本（单实例锁、`/tmp` 可执行暂存、`GOGC=50 GOMEMLIMIT=64MiB`、`xrefresh` 退出清屏）
- `Makefile`：新增 `build-wereadhome`、`deploy-wereadhome`、`preview` 与 `release-zips` 条目

---

## 4. 数据模型与口径规范

### 4.1 统计数据（`/readdata/detail`）
- **时长单位**：`totalReadTime`、`dayAverageReadTime`、`readTimes[ts]`、`dailyReadTimes[ts]`、`readLongest[].readTime`、`preferCategory[].readingTime`、`preferTime[i]`、`wrReadTime`、`wrListenTime` 均为**秒**；唯独 `preferAuthor[].readTime` 为服务端已格式化的中文字符串（如 `5小时30分钟`）。
- **日均口径**：`dayAverageReadTime` 为自然日均；阅读日均另按 `totalReadTime / readDays` 计算。
- **24 小时时段偏移**：`preferTime` 长度为 24，索引 0 对应 **06:00**，依次至次日 **05:00**；渲染极坐标时钟时自动映射回标准 `00:00–23:00` 钟面坐标。
- **热力图档位**：优先采用回包 `readTimeGears`（默认 `[60, 1800, 3600, 10800, 18000]` 秒，对应 1m / 30m / 1h / 3h / 5h）映射至 5 级灰度（`0xF2`, `0xCC`, `0x99`, `0x55`, `0x11`）。

### 4.2 个人笔记与句库（`quotes_cache.json`）
- **总笔记口径**：每本书笔记数 = `reviewCount + noteCount + bookmarkCount`。
- **精选筛选**：从最近更新的最多 12 本有笔记书籍拉取划线与个人想法，清洗换行与空白，筛选 14~110 字（rune）适合墨水屏排版的句子；支持按 `quote_source` 配置筛选（`all` 划线与想法 / `thought` 仅个人想法 / `summary` 仅阅读摘要）。
- **轮换策略**：
  - `daily`（每日一签）：按 `YYYYMMDD` 确定性哈希选取当天固定一条，与单向历/ONE 体验一致。
  - `random`（每次锁屏随机）：每次渲染锁屏递增轮换索引或随机抽取不同条目。
  - 支持用户在前台「笔记」页手动锁定某条心仪金句；支持本地收藏、隐藏与「仅收藏轮换」，不额外调用服务端接口。

---

## 5. UI 与锁屏视觉规格

### 5.1 前台 5 页看板
- **顶部栏**：`微信读书` 标题 + 周期切换（`本周` / `本月` / `本年` / `总计`）+ 历史周期 `< / >` 翻页（`overall` 隐藏）。
- **主区域（5 页，底部页签 + 左右滑动切换）**：
  1. **总览**：4 枚 KPI 卡片（总时长+环比、有效天数、自然日均、累计笔记）+ 周期趋势柱状图 + 文字/听书占比条。
  2. **热力图**：全年 53×7 5 级灰度贡献格 + 最长/当前连续阅读天数 + 12 个月迷你柱图。
  3. **节律**：极坐标 24 小时阅读玫瑰图（00/06/12/18 钟面）+ 高峰时段与 `preferTimeWord` 文案 + 昼夜时段汇总。
  4. **排行**：上半区展示所选周期的衬线体**偏好作者词云**（支持按本周/本月/本年/总计及历史翻期动态切换），下半区双栏展示 `preferCategory` 分类榜与 `readLongest` 最久阅读排行，底部展示常读出版社。
  5. **笔记**：有笔记书籍数/总笔记数/可见句数/收藏数概览 + 当前精选划线/想法卡片（含来源书籍与作者、已收藏/已锁定徽章）+ 两行操作按钮（换一条 / 设为或取消锁屏金句 / 收藏或取消收藏 / 隐藏此句）；有隐藏句时右上角提供「恢复」。
- **底部栏**：5 个页签 + `刷新` + `菜单` + `退出`。
- **同步状态**：副栏右侧显示「今日 HH:MM / 上次同步时间」、同步失败或 Key 失效时显示「显示缓存」提示；无 Key 但有缓存时显示「离线缓存」。
- **首次使用**：无 Key 且无缓存时隐藏周期选择器，展示欢迎页、非官方应用声明、「手机扫码配置 API Key」与「先看锁屏预览（示例）」；扫码配置期间暂停空闲退出，保存后自动关闭二维码遮罩并同步；无缓存时不直接开启空白锁屏，同步完成后自动继续开启。

### 5.2 锁屏内容与呈现方式
锁屏配置拆分为 `content`（展示内容）与 `display_mode`（呈现方式）两个独立字段，避免内容与版式组合膨胀。旧版 `template` 会迁移为对应的 `content` / `display_mode` 并清理；旧版 `frame` 统一归一为海报框样式，不再保留隐藏的卡片样式分支。

**展示内容（`content`）**

| 内容标识 | 显示名 | 说明 |
| :--- | :--- | :--- |
| `auto` | 自动轮换 | 在热力图 / 柱图 / 24h 时钟 / 作者词云 / 我的书架间按日或按次轮换，保持当前呈现方式 |
| `heatmap` | 年度热力 | 全年热力图 + 年度 KPI + 月度柱图，可单独关闭指标卡/月度分布 |
| `bar` | 周期柱图 | 所选周期柱状趋势图 + KPI |
| `clock` | 24h 时钟 | 24h 极坐标玫瑰图 + 时段文案 |
| `author` | 作者词云 | 所选周期偏好作者衬线词云 |
| `bookshelf` | 我的书架 | 三层真实感竖排书架，支持「我的书架 / 为你推荐」 |
| `overview` | 数据总览 | 大号 KPI + 热力图 + 柱图 + 最久阅读 Top 3 |
| `cover` | 阅读封面 | `readLongest[0]` 封面 16 级灰度抖动 + 书名/作者/时长 |

**呈现方式（`display_mode`，所有内容均支持）**

| 模式标识 | 显示名 | 视觉结构 |
| :--- | :--- | :--- |
| `fullscreen` | 全屏 | 图表内容无边框铺满整屏（不显示日期与底部金句）；书架 / 数据总览 / 阅读封面保留各自满屏页头页脚 |
| `one_fullscreen` | ONE 全屏 | ONE 日历版式但无卡片外框：上 68% 内容 + 深色分类条 + 下左金句/摘要 + 下右日历 |
| `one_card` | ONE 卡片 | ONE 日历版式带统一海报框卡片 |

特殊组合：
- **阅读封面 × ONE**：上方内容区显示书籍封面，底部「金句」位置改为展示当前最久阅读书籍的书名、作者与周期阅读时长；该组合下隐藏金句来源配置，全屏封面仍保留底部金句。
- **数据总览 × ONE**：上方内容区显示 4 枚 KPI + 年度热力图 + 周期柱图，小屏自动收起热力图只保留 KPI 与柱图。

画质与辅助选项对齐 `onepage`：
- 圆角：`round` / `square`
- 对比度：`high` / `classic`
- 锁屏周期：`weekly` / `monthly` / `annually` / `overall`（默认 `monthly`）
- 划线模式：`daily`（每日一签，默认）/ `random`（每次锁屏随机）
- 本地句库筛选：`favorite_quote_ids`（收藏）、`hidden_quote_ids`（隐藏，不参与轮换与笔记浏览）、`favorites_only`（仅收藏轮换，收藏为空时安全回退全部句库）
- 实时预览与动态设置：打开即全屏锁屏预览（左上角 `×` 退出、右上角 `≡` 菜单，左右滑动切换展示内容并保留当前呈现方式）；设置面板按「展示内容 / 呈现方式 / 内容专属选项 / 统计周期（全屏热力、全屏时钟下隐藏）/ 圆角与对比度 / 底部金句（仅实际渲染金句时显示）」组织，采用大号触控按钮并适配 KPW4、758×1024 与 600×800 屏幕

---

## 6. 测试与验证计划

1. **离线单元测试**：覆盖 Gateway 请求体平铺/鉴权/错误处理、时区与秒数格式化、`preferTime` 6:00 偏移映射、连续阅读天数计算、句库筛选与每日/随机轮换、Web 配置页 CSRF 拦截与 Key 校验。
2. **离线预览渲染**：通过 `go run ./apps/wereadhome -preview-dir preview` 生成 1072×1448 样本 PNG（覆盖 5 页前台看板、onboarding、紧凑设置弹窗、锁屏实时预览、各内容及全屏/ONE 全屏/ONE 卡片示例与书架封面图标），并用 `-w 600 -h 800` / `-w 758 -h 1024` 复核小屏版式与字号。
3. **跨平台构建验证**：`go test -race -count=1 ./...`、主机与 `GOOS=linux GOARCH=arm GOARM=7` 双端 `go vet`、`CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 go build` 以及 `sh -n scripts/WeReadHome.sh`。
4. **锁屏守护进程**：先基于本地缓存立即渲染锁屏，再在 2 小时同步周期内后台静默刷新；后台同步按当前展示内容优先、最多两段 6 秒预算，避免慢网/断网阻塞锁屏出图或饿死书架/推荐数据；短屏（<1000px 高）满屏书架最多 4 层以保持书脊标题可读。
