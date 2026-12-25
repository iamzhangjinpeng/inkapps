# inkapps

100% 自研原生 Linux 墨水屏应用合集（纯 Go 静态单文件，零 Android、零 KOReader、零上游依赖）。

## 适配机型与实测状态

- **已真机完整验证**：Kindle Paperwhite 4（KPW4，i.MX6SLL Rex，1072×1448，SpiderCat 越狱）。
- **其他越狱 Kindle 机型**：底层 EPDC 驱动已自动探测兼容 **MTK（KPW5 / KPW6 / KT5 / Scribe / Colorsoft）** 与 **Rex / Zelda / Wario / V1** 共五套 `mxcfb` ABI。欢迎其他机型用户试用并提 Issue 反馈（反馈时请附上 Kindle 型号、固件版本及 `inkapps/<应用名>/run.log`）。
- **版本变更记录**：详见 [更新日志（CHANGELOG.md）](CHANGELOG.md)。

## 目录结构

```text
inkapps/
├── pkg/
│   ├── epd/               # /dev/fb0 + EPDC 局刷/全刷驱动（自动探测 Rex/MTK/Zelda/Wario/V1 ABI）
│   ├── input/             # /dev/input/event* 原生触屏驱动与电源键监听
│   ├── ui/                # 300ppi 灰度矢量画布、CJK 换行与 Kindle 系统自带字体加载
│   └── screensaver/       # 公共锁屏接管引擎（blanket 接管/移交/恢复、纯 Go X11 护盾、全自动让步）
├── apps/
│   ├── bookofanswers/     # 独立原生版《答案之书》
│   ├── localss/           # 独立原生「本地屏保」（自定义目录 + 触屏选目录 + 16 级抖动）
│   ├── danxiangli/        # 独立原生「单向历」锁屏（OWSPACE 每日日历 + 去四角线 + 全屏/圆角/直角）
│   ├── onepage/           # 独立原生「ONE壁纸」锁屏（ONE · 一个每日图文 + 三样式 + 圆角/直角）
│   ├── artistwallpaper/   # 独立原生「摇滚封面」锁屏（iTunes 热门榜 + 三级歌词 + 手机扫码管理）
│   ├── wifitransfer/      # 独立原生「无线快传」（手机扫码完整无线文件管理 + 快捷传书/传图）
│   ├── inkclock/          # 独立原生「墨水时钟」（机械翻页时钟 + 番茄专注钟，横竖屏 + 深浅双主题）
│   ├── inkweb/            # 独立原生「墨水网页」（全屏 Chromium Web App 启动器 + 扫码配站 + 切站面板）
│   ├── xiaoliuren/        # 独立原生「小六壬」（像素手掌掌诀 + 月上起日/日上起时 + 农历换算 + 横竖屏）
│   └── wereadhome/        # 独立原生「微信读书」（阅读统计看板 + 锁屏热力/词云/书籍封面）
├── scripts/
│   ├── BookOfAnswers.sh   # 《答案之书》书架入口（含精装封面）
│   ├── LocalScreensaver.sh# 《本地屏保》书架入口（含相册封面）
│   ├── DanXiangLi.sh      # 《单向历》书架入口（含 OWSPACE 封面）
│   ├── ONEWallpaper.sh    # 《ONE壁纸》书架入口（含 ONE · 一个封面）
│   ├── ArtistWallpaper.sh # 《摇滚封面》书架入口（含墨水屏音乐图标封面）
│   ├── WiFiTransfer.sh    # 《无线快传》书架入口（含无线传输封面）
│   ├── InkClock.sh        # 《墨水时钟》书架入口（含翻页时钟封面）
│   ├── InkWeb.sh          # 《墨水网页》书架入口（含全屏网页封面）
│   ├── XiaoLiuRen.sh      # 《小六壬》书架入口（含像素手掌封面）
│   └── WeReadHome.sh      # 《微信读书》书架入口（含阅读统计封面）
└── Makefile
```

## 应用列表

### 1. `bookofanswers`（原生版《答案之书》）

- **零依赖单文件**：内置 365 条中英双语《答案之书》词库 + 86 条华语摇滚/民谣歌词，复用 Kindle 系统自带中文字体。
- **秒开秒回与防锁死保护**：不停止 Kindle 原生书架，独占触摸绘制；按电源键或 3 分钟无操作自动退出释放触屏，退出自动重绘原生书架。
- **双主题卡片**：白底日期卡（默认） / 纯色深灰卡。
- **自定义语录扩展**：支持在 `inkapps/bookofanswers/custom_quotes.txt` 自由添加句子。
- **手势交互**：
  - 轻触卡片内部 / 左右滑动：翻下一张（无放回洗牌）
  - 轻触右上角星标徽章：打开极简设置（切主题 / 切模式 / 全刷开关 / 退出）
  - 轻触卡片外空白处：直接退出回书架

| 白底日历卡 | 纯色深灰卡 |
| :---: | :---: |
| <img src="docs/images/bookofanswers-light.png" width="240" alt="答案之书白底卡" /> | <img src="docs/images/bookofanswers-dark.png" width="240" alt="答案之书深灰卡" /> |

### 2. `localss`（本地目录屏保）

- **独立单文件双模式**：书架点开为触屏预览与设置界面；开启后后台运行零轮询 LIPC 守护进程接管系统锁屏。
- **自定义目录 + 触屏选目录**：默认 `/mnt/us/screensavers/`，可在设置里直接触屏选择 `/mnt/us/` 下任意含图目录（或修改 `config.json`）。
- **画质与方向适配**：支持铺满裁剪 / 完整留白、16 级 Floyd-Steinberg 墨水屏灰度抖动、横屏阅读锁屏自动旋转 90°。
- **安全与自动让步**：不改系统分区，退出或无图自动恢复原生屏保；在 KOReader / ZDroid 等全屏程序运行时自动让步不抢屏；多个 `inkapps` 屏保之间自动“开新停旧”无缝移交。

| 全屏 16 级抖动 | 触屏选择本地目录 |
| :---: | :---: |
| <img src="docs/images/localss-full.png" width="240" alt="本地屏保全屏" /> | <img src="docs/images/localss-picker.png" width="240" alt="本地屏保选目录" /> |

### 3. `danxiangli`（单向历每日锁屏）

- **每日自动拉取**：按北京时间拉取 OWSPACE 当日单向历原图（支持 404 冷却、损坏校验、旧图清理与断网回退上一张有效缓存）。
- **视觉优化**：自动识别并清除原图四角裁切线，支持 **全屏** / **圆角白卡** / **直角白卡** 三样式与 16 级抖动。
- **无缝切换**：与「本地屏保」共享 `pkg/screensaver`，开启时自动停掉旧屏保并无缝接管系统锁屏。

| 全屏模式（无裁剪） | 白卡模式 |
| :---: | :---: |
| <img src="docs/images/danxiangli-full.png" width="240" alt="单向历全屏" /> | <img src="docs/images/danxiangli-card.png" width="240" alt="单向历白卡" /> |

### 4. `onepage`（ONE壁纸每日图文锁屏）

- **每日自动拉取**：按北京时间拉取「ONE · 一个」当日摄影与一句话（严格域名白名单 `image.wufazhuce.com`，404 冷却与断网回退缓存）。
- **三样式 + 双配色**：支持 **全屏** / **白底卡** / **满版卡**、**圆角 / 直角** 边角以及 **高对比白** / **经典灰** 配色，切换样式离线秒重绘。
- **无缝切换**：与「本地屏保」「单向历」共享 `pkg/screensaver`，开启时自动停掉旧屏保并无缝接管系统锁屏。

| 全屏模式 | 白底卡片模式 |
| :---: | :---: |
| <img src="docs/images/onepage-full.png" width="240" alt="ONE壁纸全屏" /> | <img src="docs/images/onepage-card.png" width="240" alt="ONE壁纸白底卡" /> |

### 5. `artistwallpaper`（摇滚封面锁屏）

- **稳定多源策略**：Apple iTunes 官方三阶段热度选歌（Top 10 热门曲 + 高清专辑封面）+ 按语种分流三级歌词链（华语优先 **酷狗 → 网易云 → LRCLIB** 拿原生简体，外语优先 **LRCLIB → 酷狗 → 网易云**）+ 副歌段落打分筛选。
- **墨水屏画质优化**：内置深色专辑封面自适应亮度 LUT + 16 级抖动，支持 **全屏 / 白底卡 / 满版卡**、**圆角 / 直角** 与 **高对比 / 经典灰**。
- **免打字歌手管理**：内置 58 组经 iTunes 实测校验的华语摇滚/民谣/流行乐队与歌手开箱即用，支持设置里一键开启临时 **手机扫码管理歌手**（弹窗直出二维码、临时放行局域网端口、手机浏览器增删并实时校验 iTunes），也支持直接编辑 `artists.txt`。

| 全屏模式 | 白底卡片模式 | 手机扫码管理歌手 |
| :---: | :---: | :---: |
| <img src="docs/images/rockcover-full.png" width="240" alt="摇滚封面全屏" /> | <img src="docs/images/rockcover-card.png" width="240" alt="摇滚封面白底卡" /> | <img src="docs/images/rockcover-qr.png" width="240" alt="摇滚封面扫码管理" /> |

### 6. `wifitransfer`（无线快传 · 手机端无线文件管理）

- **零线材扫码直连 & 自动防休眠**：书架点开自动生成局域网二维码、临时放行防火墙端口并开启 LIPC 防休眠（防传大书断 Wi-Fi），支持同 Wi-Fi 或手机热点直连，退出即关服务恢复休眠、0 后台常驻。
- **完整无线文件管理 + 快捷入口**：
  - 顶部内置 **书架 (`documents`) / 屏保图 (自动对齐本地屏保目录) / 全部目录** 三个快捷入口与磁盘空间条；
  - 支持面包屑目录浏览、实时搜索、5 种排序、列表/网格双视图（网格带图片懒加载缩略图）、浅色/深色主题自适应；
  - 支持多文件与**整文件夹 32KB 流式上传**（单文件最大 200MB、进度条、同名自动保留）、一键下载到手机、新建文件夹、重命名、图片大图预览与内嵌确认删除。
- **Kindle 安全护栏**：底层永久隐藏并禁止读写 `zdroid*`、`system`、`extensions`、`libkh`、`inkapps/bin` 与 `.sh` 启动脚本，默认开启「安全视图（仅书与图）」防止误删系统文件。

| 扫码快传主界面 |
| :---: |
| <img src="docs/images/wifitransfer-main.png" width="240" alt="无线快传主界面" /> |

### 7. `inkclock`（墨水时钟 · 翻页时钟 / 番茄专注钟）

- **桌搭摆件双模式**：一键在 **极简机械翻页时钟** 与 **番茄专注钟**（25/5 与 45/10 预设、进度条、今日完成番茄计数）间切换，支持 **横屏 / 竖屏** 与 **浅纸白 / 极夜黑** 双主题。
- **低功耗防残影**：时钟模式精准对齐整分钟局刷（0% 空闲 CPU），整点自动全刷消残影；番茄钟正常倒计时每 10 秒刷新一次、最后 10 秒逐秒倒数，兼顾流畅与省电。
- **自动防息屏与安全退出**：运行期间通过 LIPC 临时禁止自动休眠，点退出或按电源键立即恢复原生休眠策略，0 后台常驻。

| 横屏翻页时钟（极夜黑） | 横屏番茄专注钟（双栏大表盘） | 竖屏番茄专注钟（浅纸白） |
| :---: | :---: | :---: |
| <img src="docs/images/inkclock-clock.png" width="280" alt="墨水时钟横屏" /> | <img src="docs/images/inkclock-pomo-landscape.png" width="280" alt="番茄专注钟横屏双栏" /> | <img src="docs/images/inkclock-pomo.png" width="200" alt="番茄专注钟竖屏" /> |

### 8. `inkweb`（墨水网页 · 全屏 Web App 启动器）

- **全屏沉浸网页阅读**：复用 Kindle 内置 Chromium（固件 ≥ 5.16.4），自动隐藏顶部状态栏全屏运行，内置微信读书墨水屏、豆瓣阅读、今日热榜、少数派、澎湃新闻 5 个墨水屏友好站点，支持自定义缩放、桌面 UA 与防休眠。
- **顶部下滑快捷面板 & 手机扫码配站**：浏览期间从屏幕顶部向下滑动唤出原生控制面板（调节前光、反色深色模式、防休眠、在线切换站点、手机扫码增删排序站点，支持不可达站点并发探测提示）。
- **防卡死与安全退出**：自动按内存选择 `lite` / `kpp_stop` 接管模式，独立监听**左下角长按 2 秒**紧急退出回书架，退出自动恢复 Kindle 原生书架、亮度、反色与休眠设置。

| 控制面板（前光 / 反色 / 防休眠 / 进程模式） | 站点切换（内置 5 站） | 手机扫码配站 |
| :---: | :---: | :---: |
| <img src="docs/images/inkweb-main.png" width="240" alt="墨水网页控制面板" /> | <img src="docs/images/inkweb-sites.png" width="240" alt="墨水网页站点切换" /> | <img src="docs/images/inkweb-qr.png" width="240" alt="墨水网页手机扫码配站" /> |

| 书架封面图标 | 不可达站点提示（并发探测） |
| :---: | :---: |
| <img src="docs/images/inkweb-cover.png" width="200" alt="墨水网页书架封面" /> | <img src="docs/images/inkweb-error.png" width="240" alt="墨水网页不可达站点提示" /> |

### 9. `xiaoliuren`（小六壬 · 掌诀占卜）

- **像素手掌 + 六宫定位**：用像素风左手掌心图作背景，六个掌诀按传统方位落在手指上——食指根大安、食指尖留连、中指尖速喜、无名指尖赤口、无名指根小吉、中指根空亡；星露谷 / 开罗风 16-bit 像素手，左手掌心朝自己，四指并拢（施无畏印 / 传统掌诀手势）、指尖带高光，六宫徽章竖排双字居中落于对应指节，掌心与指节有阴影刻线；吉宫实心、凶宫描边，起卦时逐格高亮跳动，落定后在掌心下方结果卡展示「月 / 日 / 时」。
- **算法与原项目完全一致**：移植自 [cyber_taoist](https://github.com/iamzhangjinpeng/cyber_taoist)（月上起日、日上起时，1 停在原地，超过 6 按六循环，输入 1~1000），单测覆盖原项目全部用例与 1~12 月 × 1~30 日 × 1~12 时的逐格手工对照。
- **农历自动换算**：内置 1900–2100 年农历表（与原项目浏览器 Intl 中国历法逐日校验一致），按设备本地时间把「月 / 日 / 时辰」填入三个数字框；支持 -1 天 / +1 天 / 回到此刻。
- **触屏数字键盘**：点任意数字框弹出大号按键面板（数字、退格、清空、确定），无需实体键盘；「重新来过」随时打断起卦。
- **全屏横竖屏**：默认竖屏铺满整个屏幕，右上角菜单可切换横屏（旋转 90° 并记住设置）；3 分钟无操作、按电源键或在菜单里点「退出回书架」安全退出。

| 竖屏起卦结果 | 横屏起卦结果（全屏铺满） | 触屏数字键盘 |
| :---: | :---: | :---: |
| <img src="docs/images/xiaoliuren-result.png" width="220" alt="小六壬竖屏起卦结果" /> | <img src="docs/images/xiaoliuren-landscape.png" width="280" alt="小六壬横屏起卦结果" /> | <img src="docs/images/xiaoliuren-keypad.png" width="220" alt="小六壬数字键盘" /> |

### 10. `wereadhome`（微信读书 · 阅读统计看板与锁屏）

- **官方 Skill 只读接入**：通过微信读书官方 Agent Gateway 与个人 `WEREAD_API_KEY` 只读获取阅读统计、个人划线与想法、个人书架（`/shelf/sync`，自动过滤私密书籍/专辑）及「为你推荐」书单（`/book/recommend`，仅当用户主动选择该来源时调用，携带规范 `context`）；非微信读书官方应用，不抓取 Cookie、不逆向登录态、不访问 Skill 之外的接口。
- **官方 Skill 只读接入**：通过微信读书官方 Agent Gateway 与个人 `WEREAD_API_KEY` 只读获取阅读统计、个人划线与想法、个人书架（`/shelf/sync`，自动过滤私密书籍/专辑）及「为你推荐」书单（`/book/recommend`，单次最多约 64 本，接口返回不足时自动翻页补齐；仅当用户主动选择该来源时调用，携带规范 `context`）；非微信读书官方应用，不抓取 Cookie、不逆向登录态、不访问 Skill 之外的接口。
- **配置与首次使用流程**：Kindle 上生成二维码，手机扫码粘贴并校验 Key；配置期间暂停空闲退出，手机端长时间无操作自动关闭本地服务，保存后自动关页并开始同步。支持无 Key 时先看本地示例锁屏预览；未配置且无缓存时不会直接开启空白锁屏，同步完成后自动继续开启。
- **5 页阅读看板**：总览 KPI、年度 53×7 灰度热力图、24 小时阅读节律玫瑰图、偏好作者词云与最久阅读排行、个人笔记/划线回顾；支持本周/本月/本年/总计及历史周期翻页，并显示上次同步时间、同步失败或 Key 失效状态。
- **8 种展示内容 × 3 种呈现方式**：先选内容（自动轮换 / 年度热力 / 周期柱图 / 24h 时钟 / 作者词云 / 我的书架 / 数据总览 / 阅读封面），再选呈现方式（全屏 / ONE 全屏 / ONE 卡片），所有内容均支持三种模式与左右滑动切换；对齐 `onepage` / `danxiangli` 交互体验，打开即全屏锁屏实时预览（左上角退出、右上角菜单、左右滑动切换展示内容），改完设置关菜单即见最新效果；书架支持「我的书架 / 为你推荐」数据源切换，年度热力支持独立关闭指标卡与月度分布；阅读封面 × ONE 在底部展示书名、作者与周期时长。
- **全屏版式优化**：全屏作者词云只保留词云本身，不再显示顶部标题，字号整体放大并对长作者名做自适应缩放；全屏书架海报同样去掉标题，让书架铺满整页；设置面板加高、按钮加高，一屏可容纳更多选项，触屏点按更从容。
- **锁屏金句与本地句库筛选**：笔记页支持收藏句子、隐藏不想再看到的句子、恢复隐藏句，以及「设为锁屏金句」固定一条句子；被固定的金句在 ONE 全屏 / ONE 卡片的底部金句栏优先展示，不受来源筛选、仅收藏与轮换方式影响，同时只能固定一条，可随时取消。所有筛选与固定仅保存在本地，不增加微信读书接口请求。
- **缓存优先与隐私安全**：锁屏守护进程先立即用本地缓存出图，再在同步周期内后台静默刷新（当前模板优先；慢网时分两段短超时续传，避免书架/推荐被统计与划线同步饿死），断网或慢 Wi-Fi 不拖慢锁屏；API Key 与缓存保存在 `inkapps/wereadhome/`，配置网页仅绑定当前局域网 IP，带 Host/Origin 校验与一次性 CSRF 令牌；设置里可一键清除 Key 与全部本地缓存。

| 统计看板总览 | 锁屏实时预览 | 设置面板（加高按钮） |
| :---: | :---: | :---: |
| <img src="docs/images/wereadhome-overview.png" width="200" alt="微信读书统计看板总览" /> | <img src="docs/images/wereadhome-preview.png" width="200" alt="微信读书锁屏预览" /> | <img src="docs/images/wereadhome-settings.png" width="200" alt="微信读书设置面板" /> |
| **全屏作者词云（去标题放大）** | **锁屏 ONE·偏好作者** | **锁屏 ONE·我的书架** |
| <img src="docs/images/wereadhome-author-fullscreen.png" width="200" alt="微信读书全屏作者词云" /> | <img src="docs/images/wereadhome-author-one.png" width="200" alt="微信读书锁屏 ONE 偏好作者" /> | <img src="docs/images/wereadhome-bookshelf-one.png" width="200" alt="微信读书锁屏 ONE 我的书架" /> |
| **全屏书架海报（去标题）** | **全屏书架设置** | **全屏作者词云设置** |
| <img src="docs/images/wereadhome-bookshelf-poster.png" width="200" alt="微信读书全屏书架锁屏" /> | <img src="docs/images/wereadhome-settings-bookshelf.png" width="200" alt="微信读书全屏书架设置" /> | <img src="docs/images/wereadhome-settings-author-fullscreen.png" width="200" alt="微信读书全屏作者词云设置" /> |

## 安装与更新

### 首次安装（免命令行拖拽，适合所有用户）

前置要求：Kindle 已越狱并安装 Scriptlet（如 SpiderCat 越狱自带），**无需电脑装 Go、无需命令行**。

1. 前往本仓库右侧的 **[Releases](https://github.com/iamzhangjinpeng/inkapps/releases)** 页面，按需下载任意单个独立应用包：
   - `BookOfAnswers.zip` — 《答案之书》
   - `LocalScreensaver.zip` — 「本地屏保」
   - `DanXiangLi.zip` — 「单向历」
   - `ONEWallpaper.zip` — 「ONE壁纸」
   - `RockCover.zip` — 「摇滚封面」
   - `WiFiTransfer.zip` — 「无线快传」
   - `InkClock.zip` — 「墨水时钟」
   - `InkWeb.zip` — 「墨水网页」
   - `XiaoLiuRen.zip` — 「小六壬」
   - `WeReadHome.zip` — 「微信读书」
2. 解压后可看到 `inkapps`（内含 `inkapps/bin/<应用二进制>`）和 `documents`（内含书架启动脚本 `*.sh`）两个文件夹；
3. 用 USB 线将 Kindle 连上电脑，把这两个文件夹拖进 Kindle U 盘根目录：
   - **Windows**：提示合并文件夹时选「是」，提示同名文件时选「替换目标中的文件」；
   - **macOS**：按住 `Option` 键拖拽并在弹窗中选**「合并」**（切勿直接点「替换」整个 `documents` 或 `inkapps` 文件夹，以免误删原有书籍或配置），或直接进入子目录分别覆盖 `inkapps/bin/` 与 `documents/` 下的对应文件；
4. 安全弹出 Kindle 并拔线，书架上即可看到对应封面图标，点击即用。

### 如何更新

升级新版本**不会丢失你的个人配置、自定义歌手清单、自定义语录与已缓存壁纸**（升级包仅包含 `inkapps/bin/` 下的可执行文件与 `documents/*.sh` 启动脚本，不会触碰 `config.json`、`artists.txt`、`custom_quotes.txt` 等数据文件）。

- **普通用户（拖拽覆盖升级）**：
  1. 前往 **[Releases](https://github.com/iamzhangjinpeng/inkapps/releases)** 下载最新版对应的 `*.zip` 并解压；
  2. USB 连接 Kindle，将解压后的 `inkapps/bin/<应用名>` 覆盖到 Kindle 的 `inkapps/bin/`，将 `documents/<应用名>.sh` 覆盖到 Kindle 的 `documents/`（也可按上述首次安装的「合并」方式直接拖入根目录）；
  3. 安全弹出拔线即可使用新版。
  4. **屏保类应用特别说明**（「本地屏保」「单向历」「ONE壁纸」「摇滚封面」「微信读书」）：如果你此前已开启旧版锁屏守护进程，更新后只需在书架打开对应应用，点菜单里的**「开启」**一次，程序会自动检测到二进制已更新并无缝热重启后台守护进程（无需先点「关闭恢复原生」）。
- **开发者（命令行一键更新）**：
  ```sh
  # 拉取最新代码并一次性更新全部 10 个应用
  git pull && make deploy-all KINDLE=/Volumes/Kindle

  # 或只更新指定应用（例如墨水网页 + 摇滚封面）
  git pull && make deploy-inkweb deploy-artistwallpaper KINDLE=/Volumes/Kindle
  ```

### 开发者从源码构建与部署

```sh
# 1. 桌面生成 1072x1448 效果预览图（preview/*.png）
make preview

# 2. 交叉编译全部 Kindle ARM 静态单文件（dist/）
make build-all

# 3. 本地打包 10 个独立拖拽安装包（dist/release/*.zip）
make release-zips

# 4. USB 连接 Kindle 后按需独立部署（或 make deploy-all 一键全部部署）
make deploy-usb KINDLE=/Volumes/Kindle             # 部署《答案之书》
make deploy-localss KINDLE=/Volumes/Kindle         # 部署《本地屏保》
make deploy-danxiangli KINDLE=/Volumes/Kindle      # 部署《单向历》
make deploy-onepage KINDLE=/Volumes/Kindle         # 部署《ONE壁纸》
make deploy-artistwallpaper KINDLE=/Volumes/Kindle # 部署《摇滚封面》
make deploy-wifitransfer KINDLE=/Volumes/Kindle    # 部署《无线快传》
make deploy-inkclock KINDLE=/Volumes/Kindle        # 部署《墨水时钟》
make deploy-inkweb KINDLE=/Volumes/Kindle          # 部署《墨水网页》
make deploy-xiaoliuren KINDLE=/Volumes/Kindle      # 部署《小六壬》
make deploy-wereadhome KINDLE=/Volumes/Kindle      # 部署《微信读书》
```

### 问题排查与反馈

如遇到某机型无法刷新、触屏偏移或功能异常，请通过 USB 连接 Kindle，打开对应应用目录下的日志文件 `inkapps/<应用名>/run.log`（例如 `inkapps/artistwallpaper/run.log`），在提交 Issue 时附上 **Kindle 型号、系统固件版本与 `run.log` 内容**，方便快速定位修复。
