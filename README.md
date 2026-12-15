# inkapps

100% 自研原生 Linux 墨水屏应用合集（纯 Go 静态单文件，零 Android、零 KOReader、零上游依赖）。

## 目录结构

```text
inkapps/
├── pkg/
│   ├── epd/             # /dev/fb0 + i.MX EPDC 局刷/全刷驱动（自动探测 Rex/Lab126/Wario ABI）
│   ├── input/           # /dev/input/event* 原生触屏驱动（EVIOCGRAB 独占，退出自动释放）
│   └── ui/              # 300ppi 灰度矢量画布、CJK 换行与 Kindle 系统自带字体加载
├── apps/
│   └── bookofanswers/   # 独立原生版《答案之书》
├── scripts/
│   └── BookOfAnswers.sh # Kindle 原生书架 Scriptlet 入口（自动暂存 /tmp 绕过 vfat noexec）
└── Makefile
```

## 第一个应用：`bookofanswers`（原生版《答案之书》）

- **零依赖单文件**：内置 365 条中英双语《答案之书》词库 + 86 条华语摇滚/民谣歌词，复用 Kindle 系统自带中文字体。
- **秒开秒回与防锁死保护**：不停止 Kindle 原生书架，独占触摸绘制；按电源键或 3 分钟无操作自动退出释放触屏，退出自动重绘原生书架。
- **双主题卡片**：白底日期卡（默认） / 纯色深灰卡。
- **自定义语录扩展**：支持在 `inkapps/bookofanswers/custom_quotes.txt` 自由添加句子。
- **手势交互**：
  - 轻触卡片内部 / 左右滑动：翻下一张（无放回洗牌）
  - 轻触右上角星标徽章：打开极简设置（切主题 / 切模式 / 全刷开关 / 退出）
  - 轻触卡片外空白处：直接退出回书架

## 构建与部署

```sh
# 1. 桌面生成 1072x1448 效果预览图（preview/*.png）
make preview

# 2. 交叉编译 Kindle ARM 静态单文件（dist/bookofanswers）
make build-kindle

# 3. USB 连接 Kindle 后一键部署到书架
make deploy-usb KINDLE=/Volumes/Kindle
```
