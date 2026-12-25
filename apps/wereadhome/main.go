package main

import (
	"context"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/iamzhangjinpeng/inkapps/pkg/epd"
	"github.com/iamzhangjinpeng/inkapps/pkg/input"
	"github.com/iamzhangjinpeng/inkapps/pkg/screensaver"
	"github.com/iamzhangjinpeng/inkapps/pkg/ui"
)

const (
	appID   = "wereadhome"
	appName = "微信读书"
)

// syncNeedsFullRedraw decides whether a completed sync should use a flashing full
// refresh. The startup background sync only updates an already-rendered cached frame,
// so it uses a partial refresh to avoid a second wave of screen flashes on entry.
func syncNeedsFullRedraw(isFull, isStartup, menuOpen, qrOpen bool) bool {
	return isFull && !isStartup && !menuOpen && !qrOpen
}

// syncDaemonCache runs up to two short sync phases. If the first phase exhausts its
// budget (for example during long notebook scrolling), the second resumes from the
// remaining stale sources instead of starving bookshelf/recommend until the next sleep.
func syncDaemonCache(store *WeReadStore, timeout time.Duration) {
	if store.usesProductionGateway() && !screensaver.HasActiveNetwork() {
		return
	}
	for attempt := 0; attempt < 2; attempt++ {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		_, _ = store.SyncAll(ctx, false)
		timedOut := ctx.Err() != nil
		cancel()
		if !timedOut {
			return
		}
	}
}

func main() {
	daemonMode := flag.Bool("daemon", false, "run background screensaver daemon")
	dataDir := flag.String("data-dir", "/mnt/us/inkapps/wereadhome", "directory for config.json and cache")
	fbDev := flag.String("fb", "/dev/fb0", "Linux framebuffer device")
	touchDev := flag.String("touch", "", "Linux evdev touchscreen device (auto-detect if empty)")
	idleTimeout := flag.Duration("idle-timeout", 3*time.Minute, "auto-exit interactive UI after no touch input")
	startDelay := flag.Duration("start-delay", 450*time.Millisecond, "delay before first frame so Kindle bookshelf tap animation finishes")
	previewDir := flag.String("preview-dir", "", "render sample PNGs to this directory and exit")
	previewW := flag.Int("w", 1072, "preview width (KPW4 default: 1072)")
	previewH := flag.Int("h", 1448, "preview height (KPW4 default: 1448)")
	flag.Parse()

	store := NewWeReadStore(*dataDir)

	if *daemonMode {
		// Load fonts on-demand per sleep draw so the idle daemon stays at ~4MB RAM on KPW4.
		var daemonSyncing atomic.Bool
		renderForDaemon := func(w, h int) (*image.Gray, error) {
			// Always reload config & caches from disk so interactive UI edits take effect immediately
			// and NextSleepSeq never overwrites newly saved settings with stale in-memory config.
			store.Reload()
			dfb, err := ui.LoadSystemFonts()
			if err != nil {
				return nil, err
			}
			defer dfb.Close()

			now := time.Now().In(beijingLoc)
			seq := store.NextSleepSeq()
			img := RenderWallpaper(dfb, wallpaperDataFor(store, now, seq), w, h)
			// Cache-first: draw the lockscreen immediately from local data, then refresh
			// quietly in the background so slow/offline Wi-Fi never delays the lock screen.
			if store.HasAPIKey() && daemonSyncing.CompareAndSwap(false, true) {
				go func() {
					defer daemonSyncing.Store(false)
					syncDaemonCache(store, daemonTimeout)
				}()
			}
			return img, nil
		}
		if err := screensaver.RunDaemon(appID, appName, renderForDaemon); err != nil {
			fmt.Fprintf(os.Stderr, "wereadhome daemon error: %v\n", err)
			os.Exit(1)
		}
		return
	}

	fb, err := ui.LoadSystemFonts()
	if err != nil {
		fmt.Fprintf(os.Stderr, "wereadhome: font init failed: %v\n", err)
		os.Exit(1)
	}
	defer fb.Close()

	if *previewDir != "" {
		if err := runPreview(fb, *previewDir, *previewW, *previewH); err != nil {
			fmt.Fprintf(os.Stderr, "wereadhome: preview failed: %v\n", err)
			os.Exit(1)
		}
		return
	}

	disp, err := epd.Open(*fbDev)
	if err != nil {
		fmt.Fprintf(os.Stderr, "wereadhome: display init failed: %v\n", err)
		os.Exit(1)
	}
	defer disp.Close()

	touch, err := input.OpenTouch(*touchDev, disp.Width(), disp.Height())
	if err != nil {
		fmt.Fprintf(os.Stderr, "wereadhome: touch init failed: %v\n", err)
		os.Exit(1)
	}
	defer touch.Close()

	powerCh, closePower := input.WatchPowerKey()
	defer closePower()

	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)

	if *startDelay > 0 {
		time.Sleep(*startDelay)
	}

	selfExe, _ := os.Executable()
	if selfExe == "" {
		selfExe = os.Args[0]
	}

	st := UIState{
		Tab:  TabOverview,
		Mode: ModeMonthly,
		Now:  time.Now().In(beijingLoc),
	}

	type syncMsg struct {
		id         uint64
		notice     string
		full       bool
		isFullSync bool
		failed     bool
		authFailed bool
		// optional marks an automatic period prefetch: failures keep their notice
		// but must not flip the global sync status to failed.
		optional bool
	}
	syncCh := make(chan syncMsg, 8)
	syncReqCh := make(chan bool, 4)
	sendSync := func(m syncMsg) {
		select {
		case syncCh <- m:
		default:
		}
	}
	requestSync := func(force bool) {
		select {
		case syncReqCh <- force:
		default:
		}
	}

	var syncCancel context.CancelFunc
	var syncSeq, activeSyncID, startupSyncID uint64
	cancelActiveSync := func() {
		if syncCancel != nil {
			syncCancel()
			syncCancel = nil
		}
		activeSyncID = 0
		startupSyncID = 0
		st.Syncing = false
	}
	defer cancelActiveSync()

	pendingForce := false
	pendingQueuedSync := false
	pendingEnable := false
	pendingPeriodMode := ""
	startAsyncSync := func(force bool) {
		if st.Syncing {
			pendingQueuedSync = true
			if force {
				pendingForce = true
			}
			return
		}
		pendingQueuedSync = false
		pendingForce = false
		// A full sync reads the latest config and fetches any missing period cache.
		pendingPeriodMode = ""
		cancelActiveSync()
		syncSeq++
		id := syncSeq
		activeSyncID = id
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		syncCancel = cancel
		st.Syncing = true
		go func() {
			defer cancel()
			msg, err := store.SyncAll(ctx, force)
			failed, authFailed := false, false
			if err != nil {
				failed = true
				var ae *APIError
				if isAuthError(err, &ae) {
					authFailed = true
					msg = "API Key 已失效或过期，请在菜单中更新 Key"
				}
			}
			sendSync(syncMsg{id: id, notice: msg, full: true, isFullSync: true, failed: failed, authFailed: authFailed})
		}()
	}

	startAsyncPeriod := func(mode string, baseTime int64, optional bool) {
		if st.Syncing {
			return
		}
		cancelActiveSync()
		syncSeq++
		id := syncSeq
		activeSyncID = id
		ctx, cancel := context.WithTimeout(context.Background(), httpTimeout)
		syncCancel = cancel
		st.Syncing = true
		go func() {
			defer cancel()
			_, err := store.SyncPeriod(ctx, mode, baseTime)
			if err != nil {
				notice := "拉取数据失败：" + err.Error()
				authFailed := false
				var ae *APIError
				if isAuthError(err, &ae) {
					authFailed = true
					notice = "API Key 已失效或过期，请在菜单中更新 Key"
				}
				sendSync(syncMsg{id: id, notice: notice, full: false, isFullSync: false, failed: true, authFailed: authFailed, optional: optional})
				return
			}
			sendSync(syncMsg{id: id, notice: "", full: false, isFullSync: false, optional: optional})
		}()
	}

	var webSrv *ConfigWebServer
	webEventCh := make(chan string, 4)
	closeWeb := func() {
		if webSrv != nil {
			webSrv.Close()
			webSrv = nil
		}
		st.ShowQR = false
		st.QRURL = ""
	}
	defer closeWeb()
	openQR := func() string {
		closeWeb()
		ws, err := StartConfigWebServer(store, func(msg string) {
			select {
			case webEventCh <- msg:
			default:
			}
		})
		if err != nil {
			return err.Error()
		}
		webSrv = ws
		st.ShowQR = true
		st.QRURL = ws.URL()
		return ""
	}

	redraw := func(full bool) *ScreenLayout {
		st.Now = time.Now().In(beijingLoc)
		status := screensaver.QueryStatus()
		layout := RenderDashboard(fb, disp.Width(), disp.Height(), store, status, st)
		mode := epd.RefreshPartial
		if full {
			mode = epd.RefreshFull
		}
		if err := disp.Blit(layout.Canvas.Img, image.Rectangle{}, mode); err != nil {
			fmt.Fprintf(os.Stderr, "wereadhome: blit error: %v\n", err)
		}
		return layout
	}

	// Render cached first frame immediately, then async sync if API key exists.
	// Remember this background sync's ID so only its completion updates the cached
	// frame with a partial refresh instead of triggering another flashing full refresh.
	if store.HasAPIKey() {
		st.Notice = "正在后台同步微信读书数据..."
		startAsyncSync(false)
		startupSyncID = activeSyncID
	}
	layout := redraw(true)

	var idleTimer *time.Timer
	var idleCh <-chan time.Time
	resetIdle := func() {
		if *idleTimeout <= 0 {
			return
		}
		if idleTimer == nil {
			idleTimer = time.NewTimer(*idleTimeout)
			idleCh = idleTimer.C
			return
		}
		if !idleTimer.Stop() {
			select {
			case <-idleTimer.C:
			default:
			}
		}
		idleTimer.Reset(*idleTimeout)
	}
	resetIdle()
	if idleTimer != nil {
		defer idleTimer.Stop()
	}

	for {
		select {
		case <-sigCh:
			return
		case <-powerCh:
			fmt.Fprintln(os.Stderr, "wereadhome: power key pressed, exiting UI")
			return
		case <-idleCh:
			if st.ShowQR {
				// Phone-side configuration needs time; keep the QR page alive while the phone
				// is active and only close the local server after 10 minutes of real inactivity.
				if webSrv != nil && webSrv.IdleFor() < 10*time.Minute {
					resetIdle()
					continue
				}
				closeWeb()
				pendingEnable = false
				st.Notice = "配置页长时间无操作，已自动关闭"
				layout = redraw(true)
				resetIdle()
				continue
			}
			if st.ShowMenu {
				st.ShowMenu = false
				st.ConfirmClear = false
				layout = redraw(true)
				resetIdle()
				continue
			}
			fmt.Fprintln(os.Stderr, "wereadhome: idle timeout reached, exiting UI")
			return
		case force := <-syncReqCh:
			startAsyncSync(force)
		case msg := <-webEventCh:
			closeWeb()
			st.Notice = msg
			if strings.HasPrefix(msg, "API Key 已保存") {
				pendingForce = false
				pendingQueuedSync = false
				pendingPeriodMode = ""
				cancelActiveSync()
				st.SyncErr = false
				st.AuthFailed = false
				layout = redraw(true)
				requestSync(true)
			} else {
				pendingEnable = false
				pendingForce = false
				pendingQueuedSync = false
				pendingPeriodMode = ""
				cancelActiveSync()
				st.SyncErr = false
				st.AuthFailed = false
				layout = redraw(true)
			}
		case res := <-syncCh:
			if res.id == 0 || res.id != activeSyncID {
				continue
			}
			activeSyncID = 0
			startupSync := startupSyncID != 0 && res.id == startupSyncID
			startupSyncID = 0
			st.Syncing = false
			st.Notice = res.notice
			if !res.optional {
				st.SyncErr = res.failed && !res.authFailed
				st.AuthFailed = res.authFailed
			} else if res.authFailed || !res.failed {
				// Optional prefetch failure must not mark the whole sync failed,
				// but an auth failure (or a later success) still updates that badge.
				st.AuthFailed = res.authFailed
			}
			layout = redraw(syncNeedsFullRedraw(res.full, startupSync, st.ShowMenu, st.ShowQR))
			if pendingForce {
				pendingForce = false
				pendingQueuedSync = false
				st.Notice = "正在联网同步微信读书数据..."
				startAsyncSync(true)
				layout = redraw(false)
			} else {
				if res.isFullSync && pendingEnable {
					pendingEnable = false
					if !res.failed && store.HasCachedData() {
						if err := screensaver.Enable(appID, appName, selfExe, "-data-dir", *dataDir); err != nil {
							st.Notice = err.Error()
						} else {
							st.Notice = "已开启" + appName + "锁屏，按电源键锁屏即可生效"
						}
						layout = redraw(true)
					} else if res.failed {
						st.Notice = "同步失败，未自动开启锁屏；请联网重试"
						layout = redraw(false)
					}
				}
				if pendingQueuedSync {
					pendingQueuedSync = false
					if !res.authFailed {
						st.Notice = "正在刷新微信读书数据..."
						startAsyncSync(false)
						layout = redraw(false)
					} else {
						pendingPeriodMode = ""
					}
				}
				if pendingPeriodMode != "" {
					mode := pendingPeriodMode
					pendingPeriodMode = ""
					// The completed full sync already fetched every mode; only fetch
					// when the selected period is still missing from cache.
					if !res.authFailed && store.HasAPIKey() && store.GetStat(mode, 0) == nil {
						st.Notice = "正在拉取" + ModeLabelCN(mode) + "数据..."
						startAsyncPeriod(mode, 0, true)
						layout = redraw(false)
					}
				}
			}
		case ev, ok := <-touch.Events():
			if !ok {
				return
			}
			resetIdle()

			needsRecommendSync := func(content string) bool {
				if !store.HasAPIKey() || store.BookshelfSynced(ShelfSourceRecommend) {
					return false
				}
				curCfg := store.Config()
				resolved := ResolveActiveContent(content, curCfg.QuoteRefresh, st.Now, curCfg.SleepSeq+1)
				return (resolved == ContentBookCloud && curCfg.BookCloudSource == BookCloudSourceRecommend) ||
					(resolved == ContentBookshelf && curCfg.BookshelfSource == ShelfSourceRecommend)
			}

			// Horizontal swipe cycles lockscreen templates on the lockscreen home,
			// or switches dashboard tabs when viewing the 5-tab reading dashboard.
			if !st.ShowMenu && !st.ShowQR {
				if !st.ShowDashboard {
					if ev.Kind == input.EventSwipeLeft || ev.Kind == input.EventSwipeRight {
						delta := 1
						if ev.Kind == input.EventSwipeRight {
							delta = -1
						}
						nextContent := cyclePreviewContent(store.Config().Content, delta)
						_ = store.UpdateConfig(func(c *AppConfig) { c.Content = nextContent })
						needRec := needsRecommendSync(nextContent)
						if needRec {
							st.Notice = "正在拉取推荐书籍..."
						} else {
							st.Notice = ""
						}
						layout = redraw(true)
						if needRec {
							startAsyncSync(false)
						}
						continue
					}
				} else {
					if ev.Kind == input.EventSwipeLeft {
						st.Tab = (st.Tab + 1) % 5
						st.Notice = ""
						layout = redraw(false)
						continue
					}
					if ev.Kind == input.EventSwipeRight {
						st.Tab = (st.Tab + 4) % 5
						st.Notice = ""
						layout = redraw(false)
						continue
					}
				}
			}

			if ev.Kind != input.EventTap {
				continue
			}

			pt := image.Pt(ev.X, ev.Y)
			handled := false
			for _, hit := range layout.Hits {
				if !pt.In(hit.Rect) {
					continue
				}
				handled = true
				st.Notice = ""
				switch {
				case hit.Action == "exit":
					return
				case hit.Action == "open_menu":
					st.ShowMenu = true
					st.ConfirmClear = false
					layout = redraw(false)
				case hit.Action == "close_menu":
					st.ShowMenu = false
					st.ConfirmClear = false
					layout = redraw(true)
				case hit.Action == "open_qr":
					st.ShowMenu = false
					st.ConfirmClear = false
					if msg := openQR(); msg != "" {
						st.Notice = msg
					}
					layout = redraw(false)
				case hit.Action == "close_qr":
					pendingEnable = false
					pendingPeriodMode = ""
					closeWeb()
					layout = redraw(true)
				case hit.Action == "open_dashboard":
					st.ShowMenu = false
					st.ShowDashboard = true
					layout = redraw(true)
				case hit.Action == "close_dashboard":
					st.ShowMenu = false
					st.ShowDashboard = false
					layout = redraw(true)
				case hit.Action == "sync":
					st.ShowMenu = false
					st.Notice = "正在联网同步微信读书数据..."
					startAsyncSync(true)
					layout = redraw(false)
				case hit.Action == "clear_all":
					st.ConfirmClear = true
					layout = redraw(false)
				case hit.Action == "clear_cancel":
					st.ConfirmClear = false
					layout = redraw(false)
				case hit.Action == "clear_confirm":
					pendingEnable = false
					pendingForce = false
					pendingQueuedSync = false
					pendingPeriodMode = ""
					cancelActiveSync()
					st.ConfirmClear = false
					if err := store.ClearCredentialsAndCache(); err != nil {
						st.Notice = "清除失败：" + err.Error()
						st.ShowMenu = false
						layout = redraw(true)
						break
					}
					st.SyncErr = false
					st.AuthFailed = false
					st.Notice = "已清除 API Key 与全部本地缓存"
					st.ShowMenu = false
					layout = redraw(true)
				case hit.Action == "ss:enable":
					st.ShowMenu = false
					if !store.HasCachedData() {
						// Content-first: never enable a blank lockscreen. Guide the user through
						// Key configuration + sync, then continue enabling automatically.
						if !store.HasAPIKey() {
							if msg := openQR(); msg != "" {
								pendingEnable = false
								st.Notice = msg
							} else {
								pendingEnable = true
								st.Notice = "请扫码配置 API Key，完成后将自动同步并开启锁屏"
							}
						} else {
							pendingEnable = true
							st.Notice = "正在同步微信读书数据，完成后将自动开启锁屏..."
							startAsyncSync(true)
						}
						layout = redraw(false)
						break
					}
					if err := screensaver.Enable(appID, appName, selfExe, "-data-dir", *dataDir); err != nil {
						st.Notice = err.Error()
					} else {
						st.Notice = "已开启" + appName + "锁屏，按电源键锁屏即可生效"
					}
					layout = redraw(false)
				case hit.Action == "ss:disable":
					if err := screensaver.Disable(""); err != nil {
						st.Notice = "恢复原生屏保失败：" + err.Error()
					} else {
						st.Notice = "已关闭，恢复 Kindle 原生屏保"
					}
					layout = redraw(false)
				case strings.HasPrefix(hit.Action, "tab:"):
					if idx, err := strconv.Atoi(strings.TrimPrefix(hit.Action, "tab:")); err == nil && idx >= 0 && idx < 5 {
						st.Tab = idx
						layout = redraw(false)
					}
				case strings.HasPrefix(hit.Action, "mode:"):
					m := strings.TrimPrefix(hit.Action, "mode:")
					st.Mode = m
					st.BaseTime = 0
					pendingPeriodMode = ""
					if store.GetStat(m, 0) == nil && store.HasAPIKey() {
						if st.Syncing {
							pendingPeriodMode = m
							st.Notice = "正在同步，完成后拉取" + ModeLabelCN(m) + "数据..."
						} else {
							st.Notice = "正在拉取" + ModeLabelCN(m) + "数据..."
							startAsyncPeriod(m, 0, true)
						}
					}
					layout = redraw(false)
				case hit.Action == "period:prev":
					st.BaseTime = shiftPeriodBase(st.Mode, st.BaseTime, -1, time.Now().In(beijingLoc))
					if store.GetStat(st.Mode, st.BaseTime) == nil && store.HasAPIKey() {
						if st.Syncing {
							st.Notice = "正在同步数据，完成后再查看该历史周期"
						} else {
							st.Notice = "正在拉取历史周期..."
							startAsyncPeriod(st.Mode, st.BaseTime, false)
						}
					}
					layout = redraw(false)
				case hit.Action == "period:next":
					st.BaseTime = shiftPeriodBase(st.Mode, st.BaseTime, +1, time.Now().In(beijingLoc))
					if st.BaseTime > 0 && store.GetStat(st.Mode, st.BaseTime) == nil && store.HasAPIKey() {
						if st.Syncing {
							st.Notice = "正在同步数据，完成后再查看该历史周期"
						} else {
							st.Notice = "正在拉取历史周期..."
							startAsyncPeriod(st.Mode, st.BaseTime, false)
						}
					}
					layout = redraw(false)
				case hit.Action == "quote:next":
					st.QuoteIdx++
					layout = redraw(false)
				case hit.Action == "quote:pin":
					quoteID := layout.ShownQuoteID
					if quoteID == "" {
						qs := store.VisibleQuotes()
						if len(qs) > 0 {
							quoteID = qs[st.QuoteIdx%len(qs)].ID
						}
					}
					if quoteID != "" {
						_ = store.UpdateConfig(func(c *AppConfig) { c.PinnedQuoteID = quoteID })
						st.Notice = "已固定为锁屏金句"
					}
					layout = redraw(false)
				case hit.Action == "quote:unpin":
					_ = store.UpdateConfig(func(c *AppConfig) { c.PinnedQuoteID = "" })
					st.Notice = "已恢复自动轮换金句"
					layout = redraw(false)
				case hit.Action == "quote:favorite":
					quoteID := layout.ShownQuoteID
					if quoteID != "" {
						wasFav := containsID(store.Config().FavoriteQuoteIDs, quoteID)
						_ = store.ToggleFavoriteQuote(quoteID)
						if wasFav {
							st.Notice = "已取消收藏"
						} else {
							st.Notice = "已收藏，可在菜单中开启「仅收藏轮换」"
						}
					}
					layout = redraw(false)
				case hit.Action == "quote:hide":
					quoteID := layout.ShownQuoteID
					if quoteID != "" {
						_ = store.ToggleHiddenQuote(quoteID)
						st.Notice = "已隐藏此句，不再用于锁屏轮换"
					}
					layout = redraw(false)
				case hit.Action == "quote:unhide_all":
					_ = store.UnhideAllQuotes()
					st.Notice = "已恢复全部隐藏句子"
					layout = redraw(false)
				case strings.HasPrefix(hit.Action, "contrast:"):
					v := strings.TrimPrefix(hit.Action, "contrast:")
					_ = store.UpdateConfig(func(c *AppConfig) { c.Contrast = v })
					layout = redraw(false)
				case strings.HasPrefix(hit.Action, "favscope:"):
					v := strings.TrimPrefix(hit.Action, "favscope:") == "only"
					_ = store.UpdateConfig(func(c *AppConfig) { c.FavoritesOnly = v })
					if v {
						st.Notice = "锁屏金句将优先从收藏句库中轮换"
					} else {
						st.Notice = "锁屏金句已恢复全部句库轮换"
					}
					layout = redraw(false)
				case hit.Action == "heatkpi:toggle":
					hide := false
					_ = store.UpdateConfig(func(c *AppConfig) {
						c.HeatmapHideKPI = !c.HeatmapHideKPI
						hide = c.HeatmapHideKPI
					})
					if hide {
						st.Notice = "已隐藏年度热力图指标卡"
					} else {
						st.Notice = "已显示年度热力图指标卡"
					}
					layout = redraw(false)
				case hit.Action == "heatbar:toggle":
					hide := false
					_ = store.UpdateConfig(func(c *AppConfig) {
						c.HeatmapHideBar = !c.HeatmapHideBar
						hide = c.HeatmapHideBar
					})
					if hide {
						st.Notice = "已隐藏年度热力图月度分布"
					} else {
						st.Notice = "已显示年度热力图月度分布"
					}
					layout = redraw(false)
				case strings.HasPrefix(hit.Action, "shelfsrc:"):
					v := strings.TrimPrefix(hit.Action, "shelfsrc:")
					_ = store.UpdateConfig(func(c *AppConfig) { c.BookshelfSource = v })
					canSync := store.HasAPIKey()
					label := BookshelfSourceLabelCN(v)
					if canSync && st.Syncing {
						st.Notice = "书架来源已切为「" + label + "」，将在当前同步完成后刷新"
					} else if canSync && v == ShelfSourceRecommend {
						st.Notice = "书架来源已切为「为你推荐」，正在刷新推荐..."
					} else {
						st.Notice = "书架来源已切为「" + label + "」"
					}
					layout = redraw(false)
					if canSync {
						startAsyncSync(false)
					}
				case strings.HasPrefix(hit.Action, "bookcloudsrc:"):
					v := strings.TrimPrefix(hit.Action, "bookcloudsrc:")
					prevCfg := store.Config()
					_ = store.UpdateConfig(func(c *AppConfig) { c.BookCloudSource = v })
					canSync := store.HasAPIKey()
					label := BookCloudSourceLabelCN(v)
					needFetch := canSync && (v == BookCloudSourceShelf || v == BookCloudSourceRecommend)
					if needFetch && st.Syncing {
						st.Notice = "书籍词云来源已切为「" + label + "」，将在当前同步完成后刷新"
					} else if needFetch && v == BookCloudSourceRecommend {
						st.Notice = "书籍词云来源已切为「推荐书籍」，正在刷新推荐..."
					} else {
						st.Notice = "书籍词云来源已切为「" + label + "」"
					}
					rowLayoutChanged := prevCfg.DisplayMode == DisplayFullscreen &&
						(prevCfg.BookCloudSource == BookCloudSourcePeriod) != (v == BookCloudSourcePeriod)
					layout = redraw(rowLayoutChanged)
					if needFetch {
						startAsyncSync(false)
					}
				case strings.HasPrefix(hit.Action, "content:"):
					v := strings.TrimPrefix(hit.Action, "content:")
					_ = store.UpdateConfig(func(c *AppConfig) { c.Content = v })
					needRecFetch := needsRecommendSync(v)
					if needRecFetch {
						st.Notice = "正在拉取推荐书籍..."
					}
					layout = redraw(true)
					if needRecFetch {
						startAsyncSync(false)
					}
				case strings.HasPrefix(hit.Action, "display:"):
					v := strings.TrimPrefix(hit.Action, "display:")
					_ = store.UpdateConfig(func(c *AppConfig) { c.DisplayMode = v })
					layout = redraw(true)
				case strings.HasPrefix(hit.Action, "corner:"):
					v := strings.TrimPrefix(hit.Action, "corner:")
					_ = store.UpdateConfig(func(c *AppConfig) { c.Corner = v })
					layout = redraw(false)
				case strings.HasPrefix(hit.Action, "lockmode:"):
					v := strings.TrimPrefix(hit.Action, "lockmode:")
					_ = store.UpdateConfig(func(c *AppConfig) { c.LockMode = v })
					// Replace any queued fetch from an earlier selection, even when
					// the new mode is already cached.
					pendingPeriodMode = ""
					if store.HasAPIKey() && store.GetStat(v, 0) == nil {
						if st.Syncing {
							pendingPeriodMode = v
							st.Notice = "正在同步，完成后拉取" + ModeLabelCN(v) + "数据..."
						} else {
							st.Notice = "正在拉取" + ModeLabelCN(v) + "数据..."
							startAsyncPeriod(v, 0, true)
						}
					}
					layout = redraw(false)
				case strings.HasPrefix(hit.Action, "qref:"):
					v := strings.TrimPrefix(hit.Action, "qref:")
					_ = store.UpdateConfig(func(c *AppConfig) { c.QuoteRefresh = v })
					layout = redraw(false)
				case strings.HasPrefix(hit.Action, "qsrc:"):
					v := strings.TrimPrefix(hit.Action, "qsrc:")
					_ = store.UpdateConfig(func(c *AppConfig) { c.QuoteSource = v })
					layout = redraw(false)
				}
				break
			}

			// Tap outside modal closes it cleanly.
			if !handled && st.ShowMenu {
				st.ShowMenu = false
				st.ConfirmClear = false
				layout = redraw(true)
			}
		}
	}
}

// wallpaperDataFor assembles everything RenderWallpaper needs from local config + cache.
func wallpaperDataFor(store *WeReadStore, now time.Time, seq int) WallpaperData {
	cfg := store.Config()
	periodStat := store.GetStat(cfg.LockMode, 0)
	annualStat := store.GetStat(ModeAnnually, 0)
	overallStat := store.GetStat(ModeOverall, 0)
	var topCover image.Image
	coverStat, _ := effectiveCoverData(WallpaperData{
		Config:     cfg,
		PeriodStat: periodStat,
		AnnualStat: annualStat,
	})
	if coverStat != nil && len(coverStat.ReadLongest) > 0 {
		topCover = store.LoadBookCover(coverStat.ReadLongest[0].CoverKey())
	}
	emptySummary := ""
	if store.HasAPIKey() && !store.HasCachedData() {
		emptySummary = "已配置 API Key，正在等待首次阅读数据同步。"
	}
	var bookCloudBooks []BookshelfBook
	bookCloudSynced := false
	switch cfg.BookCloudSource {
	case BookCloudSourceShelf:
		bookCloudBooks = store.BookshelfBooks(ShelfSourceMine)
		bookCloudSynced = store.BookshelfSynced(ShelfSourceMine)
	case BookCloudSourceRecommend:
		bookCloudBooks = store.BookshelfBooks(ShelfSourceRecommend)
		bookCloudSynced = store.BookshelfSynced(ShelfSourceRecommend)
	}
	return WallpaperData{
		Now:             now,
		Config:          cfg,
		PeriodStat:      periodStat,
		AnnualStat:      annualStat,
		OverallStat:     overallStat,
		Quote:           store.SelectQuote(now, seq),
		TopCover:        topCover,
		ShelfBooks:      store.BookshelfBooks(cfg.BookshelfSource),
		ShelfSynced:     store.BookshelfSynced(cfg.BookshelfSource),
		BookCloudBooks:  bookCloudBooks,
		BookCloudSynced: bookCloudSynced,
		Seq:             seq,
		EmptySummary:    emptySummary,
	}
}

func shiftPeriodBase(mode string, currentBase int64, delta int, now time.Time) int64 {
	if mode == ModeOverall {
		return 0
	}
	now = now.In(beijingLoc)
	t := now
	if currentBase > 0 {
		t = time.Unix(currentBase, 0).In(beijingLoc)
	}
	var next time.Time
	switch mode {
	case ModeWeekly:
		wd := (int(t.Weekday()) + 6) % 7
		mon := time.Date(t.Year(), t.Month(), t.Day()-wd, 0, 0, 0, 0, beijingLoc)
		next = mon.AddDate(0, 0, delta*7)
		curMon := time.Date(now.Year(), now.Month(), now.Day()-((int(now.Weekday())+6)%7), 0, 0, 0, 0, beijingLoc)
		if !next.Before(curMon) {
			return 0
		}
	case ModeMonthly:
		m1 := time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, beijingLoc)
		next = m1.AddDate(0, delta, 0)
		curM1 := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, beijingLoc)
		if !next.Before(curM1) {
			return 0
		}
	case ModeAnnually:
		y1 := time.Date(t.Year(), 1, 1, 0, 0, 0, 0, beijingLoc)
		next = y1.AddDate(delta, 0, 0)
		curY1 := time.Date(now.Year(), 1, 1, 0, 0, 0, 0, beijingLoc)
		if !next.Before(curY1) {
			return 0
		}
	default:
		return 0
	}
	return next.Unix()
}

// runPreview generates high-res offline preview PNGs of all key views & lockscreen templates.
func runPreview(fb *ui.FontBook, outDir string, w, h int) error {
	if err := os.MkdirAll(outDir, 0755); err != nil {
		return err
	}
	now := time.Date(2026, 12, 24, 21, 30, 0, 0, beijingLoc)
	store := buildSampleStore(now)
	stActive := screensaver.Status{Active: true, OwnerApp: appID, OwnerName: appName}

	monthly := store.GetStat(ModeMonthly, 0)
	annual := store.GetStat(ModeAnnually, 0)
	overall := store.GetStat(ModeOverall, 0)
	quote := store.SelectQuote(now, 0)

	// Synthetic monochrome book cover for offline book_cover preview.
	sampleCover := image.NewGray(image.Rect(0, 0, 420, 580))
	for y := 0; y < 580; y++ {
		for x := 0; x < 420; x++ {
			v := uint8(45 + (y*110)/580)
			if (x-210)*(x-210)+(y-230)*(y-230) < 120*120 {
				v = 215
			}
			sampleCover.SetGray(x, y, color.Gray{Y: v})
		}
	}

	mkWP := func(content, mode string) *image.Gray {
		cfg := store.Config()
		cfg.Content = content
		cfg.DisplayMode = mode
		return RenderWallpaper(fb, WallpaperData{
			Now:         now,
			Config:      cfg,
			PeriodStat:  monthly,
			AnnualStat:  annual,
			OverallStat: overall,
			Quote:       quote,
			TopCover:    sampleCover,
			ShelfBooks:  store.BookshelfBooks(cfg.BookshelfSource),
			ShelfSynced: true,
			Seq:         0,
		}, w, h)
	}
	mkClockFallbackWP := func(mode string) *image.Gray {
		cfg := store.Config()
		cfg.Content = ContentClock
		cfg.DisplayMode = mode
		cfg.LockMode = ModeMonthly
		return RenderWallpaper(fb, WallpaperData{
			Now:         now,
			Config:      cfg,
			PeriodStat:  &ReadDataDetail{TotalReadTime: 3600, ReadDays: 2},
			OverallStat: overall,
			AnnualStat:  annual,
			Quote:       quote,
			Seq:         0,
		}, w, h)
	}
	mkHeatmapWP := func(hideKPI, hideBar bool) *image.Gray {
		cfg := store.Config()
		cfg.Content = ContentHeatmap
		cfg.DisplayMode = DisplayOneCard
		cfg.HeatmapHideKPI = hideKPI
		cfg.HeatmapHideBar = hideBar
		return RenderWallpaper(fb, WallpaperData{
			Now:         now,
			Config:      cfg,
			PeriodStat:  monthly,
			AnnualStat:  annual,
			OverallStat: overall,
			Quote:       quote,
			TopCover:    sampleCover,
			Seq:         0,
		}, w, h)
	}

	mkBookCloudWP := func(src, display string) *image.Gray {
		d := wallpaperDataFor(store, now, 0)
		d.Config.Content = ContentBookCloud
		d.Config.DisplayMode = display
		d.Config.BookCloudSource = src
		switch src {
		case BookCloudSourceShelf:
			d.BookCloudBooks = store.BookshelfBooks(ShelfSourceMine)
			d.BookCloudSynced = store.BookshelfSynced(ShelfSourceMine)
		case BookCloudSourceRecommend:
			d.BookCloudBooks = store.BookshelfBooks(ShelfSourceRecommend)
			d.BookCloudSynced = store.BookshelfSynced(ShelfSourceRecommend)
		}
		return RenderWallpaper(fb, d, w, h)
	}

	shelfStore := buildSampleStore(now)
	_ = shelfStore.UpdateConfig(func(c *AppConfig) { c.Content = ContentBookshelf; c.DisplayMode = DisplayFullscreen })
	authorStore := buildSampleStore(now)
	_ = authorStore.UpdateConfig(func(c *AppConfig) { c.Content = ContentAuthor; c.DisplayMode = DisplayFullscreen })
	bookCloudStore := buildSampleStore(now)
	_ = bookCloudStore.UpdateConfig(func(c *AppConfig) { c.Content = ContentBookCloud; c.DisplayMode = DisplayFullscreen })

	stInactive := screensaver.Status{}
	samples := []struct {
		name string
		img  *image.Gray
	}{
		{"wereadhome-ui-overview.png", RenderDashboard(fb, w, h, store, stActive, UIState{ShowDashboard: true, Tab: TabOverview, Mode: ModeMonthly, Now: now}).Canvas.Img},
		{"wereadhome-ui-heatmap.png", RenderDashboard(fb, w, h, store, stActive, UIState{ShowDashboard: true, Tab: TabHeatmap, Mode: ModeAnnually, Now: now}).Canvas.Img},
		{"wereadhome-ui-rhythm.png", RenderDashboard(fb, w, h, store, stActive, UIState{ShowDashboard: true, Tab: TabRhythm, Mode: ModeMonthly, Now: now}).Canvas.Img},
		{"wereadhome-ui-ranking.png", RenderDashboard(fb, w, h, store, stActive, UIState{ShowDashboard: true, Tab: TabRanking, Mode: ModeMonthly, Now: now}).Canvas.Img},
		{"wereadhome-ui-notes.png", RenderDashboard(fb, w, h, store, stActive, UIState{ShowDashboard: true, Tab: TabNotes, Mode: ModeMonthly, Now: now}).Canvas.Img},
		{"wereadhome-ui-settings.png", RenderDashboard(fb, w, h, store, stActive, UIState{ShowMenu: true, Now: now}).Canvas.Img},
		{"wereadhome-ui-settings-bookshelf.png", RenderDashboard(fb, w, h, shelfStore, stActive, UIState{ShowMenu: true, Now: now}).Canvas.Img},
		{"wereadhome-ui-settings-author-fullscreen.png", RenderDashboard(fb, w, h, authorStore, stActive, UIState{ShowMenu: true, Now: now}).Canvas.Img},
		{"wereadhome-ui-settings-bookcloud.png", RenderDashboard(fb, w, h, bookCloudStore, stActive, UIState{ShowMenu: true, Now: now}).Canvas.Img},
		{"wereadhome-lock-preview.png", RenderDashboard(fb, w, h, store, stActive, UIState{Now: now}).Canvas.Img},
		{"wereadhome-lock-preview-bookshelf.png", RenderDashboard(fb, w, h, shelfStore, stActive, UIState{Now: now}).Canvas.Img},
		{"wereadhome-onboarding.png", RenderDashboard(fb, w, h, NewWeReadStore(""), stInactive, UIState{Now: now}).Canvas.Img},
		{"wereadhome-lock-one-heatmap.png", mkWP(ContentHeatmap, DisplayOneCard)},
		{"wereadhome-lock-one-heatmap-no-bars.png", mkHeatmapWP(false, true)},
		{"wereadhome-lock-one-heatmap-no-kpi.png", mkHeatmapWP(true, false)},
		{"wereadhome-lock-one-heatmap-only.png", mkHeatmapWP(true, true)},
		{"wereadhome-lock-one-bar.png", mkWP(ContentBar, DisplayOneCard)},
		{"wereadhome-lock-one-clock.png", mkWP(ContentClock, DisplayOneCard)},
		{"wereadhome-lock-one-clock-fallback.png", mkClockFallbackWP(DisplayOneCard)},
		{"wereadhome-lock-clock-fullscreen-fallback.png", mkClockFallbackWP(DisplayFullscreen)},
		{"wereadhome-lock-one-author.png", mkWP(ContentAuthor, DisplayOneCard)},
		{"wereadhome-lock-one-author-fullscreen.png", mkWP(ContentAuthor, DisplayOneFullscreen)},
		{"wereadhome-lock-author-fullscreen.png", mkWP(ContentAuthor, DisplayFullscreen)},
		{"wereadhome-lock-one-bookcloud.png", mkBookCloudWP(BookCloudSourcePeriod, DisplayOneCard)},
		{"wereadhome-lock-bookcloud-fullscreen.png", mkBookCloudWP(BookCloudSourcePeriod, DisplayFullscreen)},
		{"wereadhome-lock-bookcloud-shelf.png", mkBookCloudWP(BookCloudSourceShelf, DisplayFullscreen)},
		{"wereadhome-lock-one-bookcloud-recommend.png", mkBookCloudWP(BookCloudSourceRecommend, DisplayOneFullscreen)},
		{"wereadhome-lock-one-bookshelf.png", mkWP(ContentBookshelf, DisplayOneCard)},
		{"wereadhome-lock-one-overview.png", mkWP(ContentOverview, DisplayOneCard)},
		{"wereadhome-lock-one-cover.png", mkWP(ContentCover, DisplayOneCard)},
		{"wereadhome-lock-heatmap-fullscreen.png", mkWP(ContentHeatmap, DisplayFullscreen)},
		{"wereadhome-lock-one-heatmap-fullscreen.png", mkWP(ContentHeatmap, DisplayOneFullscreen)},
		{"wereadhome-lock-one-cover-fullscreen.png", mkWP(ContentCover, DisplayOneFullscreen)},
		{"wereadhome-lock-bookshelf-poster.png", mkWP(ContentBookshelf, DisplayFullscreen)},
		{"wereadhome-lock-data-poster.png", mkWP(ContentOverview, DisplayFullscreen)},
		{"wereadhome-lock-book-cover.png", mkWP(ContentCover, DisplayFullscreen)},
		{"wereadhome-cover.png", RenderCoverIcon(fb, 600, 900).Img},
	}

	for _, s := range samples {
		dst := filepath.Join(outDir, s.name)
		f, err := os.Create(dst)
		if err != nil {
			return err
		}
		err = png.Encode(f, s.img)
		f.Close()
		if err != nil {
			return err
		}
		fmt.Printf("wrote %s (%dx%d)\n", dst, s.img.Bounds().Dx(), s.img.Bounds().Dy())
	}
	return nil
}

func buildSampleStore(now time.Time) *WeReadStore {
	now = now.In(beijingLoc)
	store := NewWeReadStore("")
	_ = store.SetAPIKey("wrk-sample-preview-only")
	_ = store.UpdateConfig(func(c *AppConfig) { c.LastSyncAt = now.Unix() })

	cmp := 0.18
	readRate := 88.0
	monthRT := make(map[string]int64, 24)
	for d := 1; d <= 24; d++ {
		ts := time.Date(now.Year(), now.Month(), d, 0, 0, 0, 0, now.Location()).Unix()
		sec := int64(((d*37)%110 + 18) * 60)
		if d%6 == 0 {
			sec = 0
		}
		monthRT[strconv.FormatInt(ts, 10)] = sec
	}

	// Official preferTime starts at 06:00 .. next-day 05:00.
	preferTime := []int64{
		900, 2100, 3200, 1800, 1400, 900, // 06..11
		2400, 3800, 2900, 2200, 1900, 2600, // 12..17
		3600, 4800, 6200, 9400, 11800, 10200, // 18..23
		5400, 1600, 400, 0, 0, 300, // 00..05
	}

	longest := []ReadLongestItem{
		{Book: &BookBrief{BookID: "b1", Title: "三体", Author: "刘慈欣"}, ReadTime: 12*3600 + 40*60},
		{Book: &BookBrief{BookID: "b2", Title: "长安的荔枝", Author: "马伯庸"}, ReadTime: 6*3600 + 15*60},
		{Book: &BookBrief{BookID: "b3", Title: "百年孤独", Author: "加西亚·马尔克斯"}, ReadTime: 5*3600 + 20*60},
		{Book: &BookBrief{BookID: "b4", Title: "活着", Author: "余华"}, ReadTime: 3*3600 + 50*60},
		{Book: &BookBrief{BookID: "b5", Title: "局外人", Author: "阿尔贝·加缪"}, ReadTime: 3*3600 + 10*60},
		{Book: &BookBrief{BookID: "b6", Title: "置身事内：中国政府与经济发展", Author: "兰小欢"}, ReadTime: 2*3600 + 45*60},
		{Book: &BookBrief{BookID: "b7", Title: "太白金星有点烦", Author: "马伯庸"}, ReadTime: 2*3600 + 20*60},
		{Book: &BookBrief{BookID: "b8", Title: "红楼梦（全二册）", Author: "曹雪芹"}, ReadTime: 1*3600 + 55*60},
		{Book: &BookBrief{BookID: "b9", Title: "人类简史", Author: "尤瓦尔·赫拉利"}, ReadTime: 1*3600 + 35*60},
		{Book: &BookBrief{BookID: "b10", Title: "瓦尔登湖", Author: "亨利·戴维·梭罗"}, ReadTime: 1*3600 + 15*60},
		{Book: &BookBrief{BookID: "b11", Title: "明朝那些事儿", Author: "当年明月"}, ReadTime: 55 * 60},
		{Book: &BookBrief{BookID: "b12", Title: "当我谈跑步时我谈些什么", Author: "村上春树"}, ReadTime: 40 * 60},
	}

	cats := []PreferCategoryItem{
		{CategoryTitle: "文学", Val: 1.0, ReadingTime: 62 * 3600, ReadingCount: 9},
		{CategoryTitle: "科幻", Val: 0.78, ReadingTime: 48 * 3600, ReadingCount: 6},
		{CategoryTitle: "历史", Val: 0.62, ReadingTime: 38 * 3600, ReadingCount: 5},
		{CategoryTitle: "社会文化", Val: 0.45, ReadingTime: 27 * 3600, ReadingCount: 4},
		{CategoryTitle: "传记", Val: 0.30, ReadingTime: 18 * 3600, ReadingCount: 3},
	}

	monthly := &ReadDataDetail{
		ReadTimes:          monthRT,
		ReadDays:           21,
		TotalReadTime:      32*3600 + 15*60,
		DayAverageReadTime: 80 * 60,
		Compare:            &cmp,
		ReadLongest:        longest,
		PreferCategory:     cats,
		PreferCategoryWord: "偏好阅读文学",
		PreferTime:         preferTime,
		PreferTimeWord:     "偏好夜间阅读",
		PreferAuthor: []PreferAuthorItem{
			{Name: "马伯庸", Count: 5, ReadTime: "28小时40分钟"},
			{Name: "余华", Count: 4, ReadTime: "24小时10分钟"},
			{Name: "阿尔贝·加缪", Count: 3, ReadTime: "21小时30分钟"},
			{Name: "雷蒙德·卡佛", Count: 3, ReadTime: "18小时15分钟"},
			{Name: "霍华德·马克斯", Count: 2, ReadTime: "16小时20分钟"},
			{Name: "刘慈欣", Count: 3, ReadTime: "14小时50分钟"},
			{Name: "吴思", Count: 2, ReadTime: "12小时10分钟"},
			{Name: "老舍", Count: 2, ReadTime: "10小时45分钟"},
			{Name: "赫尔曼·黑塞", Count: 2, ReadTime: "9小时20分钟"},
			{Name: "陀思妥耶夫斯基", Count: 1, ReadTime: "8小时10分钟"},
			{Name: "黄仁宇", Count: 1, ReadTime: "6小时30分钟"},
			{Name: "阿来", Count: 1, ReadTime: "5小时15分钟"},
			{Name: "刘震云", Count: 1, ReadTime: "4小时20分钟"},
			{Name: "保罗·海恩", Count: 1, ReadTime: "3小时40分钟"},
		},
		PreferPublisher: []PreferPublisherItem{
			{Name: "新经典文化", Count: 6},
			{Name: "理想国", Count: 4},
		},
		ReadRate:     &readRate,
		WRReadTime:   28*3600 + 20*60,
		WRListenTime: 3*3600 + 55*60,
	}
	store.PutStat(ModeMonthly, 0, monthly)

	// Annual daily heatmap & monthly bar breakdown.
	daily := make(map[string]int64, 360)
	annualMonths := make(map[string]int64, 12)
	for d := time.Date(now.Year(), 1, 1, 0, 0, 0, 0, now.Location()); !d.After(now); d = d.AddDate(0, 0, 1) {
		seed := (d.YearDay()*29 + int(d.Month())*13) % 10
		var sec int64
		switch {
		case seed < 2:
			sec = 0
		case seed < 4:
			sec = 900
		case seed < 7:
			sec = 2700
		case seed < 9:
			sec = 5400
		default:
			sec = 12600
		}
		daily[strconv.FormatInt(d.Unix(), 10)] = sec
		mKey := strconv.FormatInt(time.Date(now.Year(), d.Month(), 1, 0, 0, 0, 0, now.Location()).Unix(), 10)
		annualMonths[mKey] += sec
	}
	annual := &ReadDataDetail{
		ReadTimes:          annualMonths,
		DailyReadTimes:     daily,
		ReadDays:           216,
		TotalReadTime:      248*3600 + 12*60,
		DayAverageReadTime: 42 * 60,
		ReadLongest:        longest,
		PreferCategory:     cats,
		PreferCategoryWord: "偏好阅读文学",
		PreferTime:         preferTime,
		PreferTimeWord:     "偏好夜间阅读",
		ReadTimeGears:      defaultGear,
	}
	store.PutStat(ModeAnnually, 0, annual)

	overall := *monthly
	overall.TotalReadTime = 128*3600 + 40*60
	overall.ReadDays = 182
	store.PutStat(ModeOverall, 0, &overall)

	store.qcache = QuoteCache{
		TotalBookCount: 28,
		TotalNoteCount: 146,
		Quotes: []QuoteEntry{
			{
				ID:        "q1",
				BookID:    "b3",
				BookTitle: "百年孤独",
				Author:    "加西亚·马尔克斯",
				Text:      "真正读进去的句子，会在某个寻常的傍晚突然回响，提醒你曾经走过怎样的世界。",
				Kind:      "highlight",
			},
			{
				ID:        "q2",
				BookID:    "b4",
				BookTitle: "活着",
				Author:    "余华",
				Text:      "人是为了活着本身而活着的，而不是为了活着之外的任何事物而活着。",
				Kind:      "highlight",
			},
		},
	}

	sampleShelfTitles := []struct {
		title  string
		readH  int64
		pinned bool
	}{
		{"三体", 14, true},
		{"百年孤独", 10, true},
		{"长安的荔枝", 7, false},
		{"活着", 6, false},
		{"局外人", 5, false},
		{"悉达多", 8, false},
		{"万历十五年", 11, false},
		{"鼠疫", 6, false},
		{"卡拉马佐夫兄弟", 16, false},
		{"人类简史", 9, false},
		{"大教堂", 4, false},
		{"置身事内", 8, false},
		{"红楼梦", 20, false},
		{"茶馆", 3, false},
		{"白鹿原", 13, false},
		{"Sapiens", 7, false},
		{"罪与罚", 12, false},
		{"月亮与六便士", 6, false},
		{"老人与海", 4, false},
		{"枪炮、病菌与钢铁", 11, false},
		{"设计心理学", 7, false},
		{"沉默的大多数", 5, false},
		{"乌合之众", 5, false},
		{"看不见的城市", 4, false},
		{"刀锋", 6, false},
		{"小王子", 3, false},
		{"围城", 8, false},
		{"平凡的世界", 15, false},
		{"时间简史", 6, false},
		{"银河帝国", 12, false},
		{"道德经", 5, false},
		{"乡土中国", 4, false},
		{"追风筝的人", 7, false},
		{"解忧杂货店", 5, false},
		{"杀死一只知更鸟", 8, false},
		{"1984", 7, false},
		{"瓦尔登湖", 6, false},
		{"理想国", 10, false},
		{"呼啸山庄", 9, false},
		{"荒原狼", 5, false},
		{"霍乱时期的爱情", 11, false},
		{"金阁寺", 6, false},
		{"雪国", 4, false},
		{"挪威的森林", 8, false},
		{"城南旧事", 4, false},
		{"边城", 4, false},
		{"呐喊", 5, false},
		{"朝花夕拾", 4, false},
	}
	shelfBooks := make([]BookshelfBook, 0, len(sampleShelfTitles))
	for i, b := range sampleShelfTitles {
		shelfBooks = append(shelfBooks, BookshelfBook{
			BookID:     fmt.Sprintf("sb-%d", i+1),
			Title:      b.title,
			ReadTime:   b.readH * 3600,
			RecentTime: now.Unix() - int64(i)*3600*6,
			Pinned:     b.pinned,
		})
	}
	store.SetBookshelfCache(BookshelfCache{
		ShelfBooks:     shelfBooks,
		RecommendBooks: shelfBooks,
		UpdatedAt:      now.Unix(),
	})
	return store
}

// buildSamplePreviewStore applies the user's presentation preferences to the fixture
// while keeping the fixture's own API key so UpdateConfig does not treat it as an
// account switch and wipe the sample caches.
func buildSamplePreviewStore(now time.Time, userCfg AppConfig) *WeReadStore {
	store := buildSampleStore(now)
	_ = store.UpdateConfig(func(c *AppConfig) {
		sampleKey := c.APIKey
		sampleSyncAt := c.LastSyncAt
		*c = userCfg
		c.APIKey = sampleKey
		if c.LastSyncAt == 0 {
			c.LastSyncAt = sampleSyncAt
		}
	})
	return store
}
