package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/iamzhangjinpeng/inkapps/pkg/lanhttp"
	"github.com/iamzhangjinpeng/inkapps/pkg/screensaver"
)

const (
	maxUploadSize         int64  = 200 << 20 // 200 MB per file (streamed with 32KB buffer)
	maxUploadRequestBytes int64  = 1 << 30   // 1 GiB total per HTTP upload request
	maxUploadParts               = 500       // max multipart parts per upload request
	maxConcurrentXfers           = 4         // bound simultaneous uploads/downloads on Kindle RAM
	minFreeDiskHeadroom   uint64 = 16 << 20  // keep >= 16 MB free on /mnt/us
	xferStallTimeout             = 45 * time.Second
	maxHistoryLen                = 24
	streamBufSize                = 32 * 1024
)

var blockedScriptExts = map[string]bool{
	".sh": true, ".lua": true, ".py": true, ".so": true,
}

var bookExts = map[string]bool{
	".azw": true, ".azw3": true, ".mobi": true, ".epub": true,
	".pdf": true, ".txt": true, ".kfx": true, ".prc": true,
	".fb2": true, ".cbz": true, ".cbr": true, ".djvu": true,
	".rtf": true, ".doc": true, ".docx": true,
}

var imageExts = map[string]bool{
	".jpg": true, ".jpeg": true, ".png": true,
	".webp": true, ".gif": true, ".bmp": true,
}

var textExts = map[string]bool{
	".md": true, ".json": true, ".csv": true,
	".cfg": true, ".ini": true, ".yaml": true, ".yml": true,
}

// Always hidden & blocked from all file operations to protect Kindle OS, inkapps configs/keys, KOReader plugins & ZDroid.
var hardBlockedTopDirs = map[string]bool{
	"system":                    true,
	"extensions":                true,
	"libkh":                     true,
	"kmc":                       true,
	"kterm":                     true,
	"audible":                   true,
	"voice":                     true,
	"dictionaries":              true,
	"lost+found":                true,
	"system volume information": true,
	"inkapps":                   true,
	"koreader":                  true,
}

// Hidden in Safe Mode (still accessible when user disables Safe Mode).
var safeHiddenTopDirs = map[string]bool{
	"fonts": true,
}

// Top-level directories that can be browsed/written into but never deleted or renamed themselves.
var protectedShortcutDirs = map[string]bool{
	"documents":    true,
	"screensavers": true,
	"books":        true,
	"wallpaper":    true,
	"screenshots":  true,
	"inkapps":      true,
	"koreader":     true,
	"fonts":        true,
}

type TransferEvent struct {
	Action   string    `json:"action"` // "upload", "download", "mkdir", "rename", "delete"
	RelPath  string    `json:"path"`
	FileName string    `json:"name"`
	Size     int64     `json:"size"`
	Category string    `json:"category"`
	Time     time.Time `json:"time"`
}

type FileEntry struct {
	Name      string `json:"name"`
	Path      string `json:"path"`
	IsDir     bool   `json:"isDir"`
	Size      int64  `json:"size"`
	ModTime   int64  `json:"modTime"`
	Category  string `json:"category"` // "folder", "book", "image", "text", "other"
	CanDelete bool   `json:"canDelete"`
	CanRename bool   `json:"canRename"`
}

type Breadcrumb struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

type DiskInfo struct {
	Total uint64 `json:"total"`
	Free  uint64 `json:"free"`
	Used  uint64 `json:"used"`
}

type TransferServer struct {
	rootDir   string
	booksRel  string
	photosRel string
	srv       *http.Server
	url       string
	host      string
	port      int
	fwOpened  bool
	pairToken string

	mu            sync.Mutex
	writeMu       sync.Mutex
	xferSem       chan struct{}
	history       []TransferEvent
	activeUploads atomic.Int32
	totalUploads  atomic.Int32
	lastActivity  atomic.Int64
	onChange      func(ev TransferEvent)
}

// ResolvePhotosDir checks if localss has a custom images_dir configured under the same root,
// falling back to defaultDir. Rejects paths outside rootDir to prevent config-tampered directory creation.
func ResolvePhotosDir(localssConfigPath, defaultDir string) string {
	if defaultDir == "" {
		defaultDir = "/mnt/us/screensavers"
	}
	cleanDefault := filepath.Clean(defaultDir)
	allowedRoot := "/mnt/us"
	if !strings.HasPrefix(cleanDefault, "/mnt/us") {
		allowedRoot = filepath.Dir(cleanDefault)
	}
	if localssConfigPath != "" {
		if b, err := os.ReadFile(localssConfigPath); err == nil {
			var cfg struct {
				ImagesDir string `json:"images_dir"`
			}
			if json.Unmarshal(b, &cfg) == nil && strings.TrimSpace(cfg.ImagesDir) != "" {
				cand := filepath.Clean(strings.TrimSpace(cfg.ImagesDir))
				rel, rerr := filepath.Rel(allowedRoot, cand)
				if rerr == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
					if st, err := os.Stat(cand); err == nil && st.IsDir() {
						return cand
					}
				}
			}
		}
	}
	return defaultDir
}

func StartTransferServer(booksDir, photosDir string, onChange func(ev TransferEvent)) (*TransferServer, error) {
	ip, iface := screensaver.LocalIPv4WithIface()
	if ip == "" {
		return nil, fmt.Errorf("未检测到局域网 Wi-Fi IP，请先连接 Wi-Fi")
	}
	token, err := lanhttp.GenerateToken(8)
	if err != nil {
		return nil, fmt.Errorf("生成配对令牌失败: %w", err)
	}

	ln, err := net.Listen("tcp", net.JoinHostPort(ip, "8898"))
	if err != nil {
		ln, err = net.Listen("tcp", net.JoinHostPort(ip, "0"))
		if err != nil {
			return nil, fmt.Errorf("启动局域网服务失败: %w", err)
		}
	}
	port := ln.Addr().(*net.TCPAddr).Port
	host := net.JoinHostPort(ip, fmt.Sprintf("%d", port))

	ts := newTransferServer(booksDir, photosDir, onChange)
	ts.port = port
	ts.host = host
	ts.pairToken = token
	ts.url = fmt.Sprintf("http://%s/?%s=%s", host, lanhttp.PairQueryParam, token)
	ts.fwOpened = screensaver.OpenFirewallPortOnIface("wifitransfer", port, iface)

	ts.srv = &http.Server{
		Handler:           ts.handler(),
		ReadHeaderTimeout: 15 * time.Second,
		// No fixed WriteTimeout; per-chunk rolling stall deadlines protect against slowloris.
		IdleTimeout: 60 * time.Second,
	}

	go func() {
		if err := ts.srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			fmt.Fprintf(os.Stderr, "wifitransfer: http serve error: %v\n", err)
		}
	}()

	return ts, nil
}

func sweepStaleTransferTemps(dirs ...string) {
	cutoff := time.Now().Add(-10 * time.Minute)
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			name := e.Name()
			if strings.HasPrefix(name, ".wt-") && strings.HasSuffix(name, ".inktmp") {
				if info, err := e.Info(); err == nil && info.ModTime().Before(cutoff) {
					_ = os.Remove(filepath.Join(dir, name))
				}
			}
		}
	}
}

func newTransferServer(booksDir, photosDir string, onChange func(ev TransferEvent)) *TransferServer {
	cleanBooks := filepath.Clean(booksDir)
	cleanPhotos := filepath.Clean(photosDir)

	rootDir := "/mnt/us"
	if !strings.HasPrefix(cleanBooks, "/mnt/us") {
		rootDir = filepath.Dir(cleanBooks)
	}
	// Never create photosDir outside rootDir.
	if rel, err := filepath.Rel(rootDir, cleanPhotos); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		cleanPhotos = filepath.Join(rootDir, "screensavers")
	}
	_ = os.MkdirAll(cleanBooks, 0755)
	_ = os.MkdirAll(cleanPhotos, 0755)
	sweepStaleTransferTemps(cleanBooks, cleanPhotos)

	booksRel := relUnderRoot(rootDir, cleanBooks, "documents")
	photosRel := relUnderRoot(rootDir, cleanPhotos, "screensavers")

	ts := &TransferServer{
		rootDir:   rootDir,
		booksRel:  booksRel,
		photosRel: photosRel,
		xferSem:   make(chan struct{}, maxConcurrentXfers),
		onChange:  onChange,
	}
	ts.lastActivity.Store(time.Now().Unix())
	return ts
}

func relUnderRoot(rootDir, target, fallback string) string {
	rel, err := filepath.Rel(rootDir, target)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return fallback
	}
	return filepath.ToSlash(rel)
}

func (ts *TransferServer) URL() string {
	if ts == nil {
		return ""
	}
	return ts.url
}

func (ts *TransferServer) ActiveUploads() int {
	if ts == nil {
		return 0
	}
	return int(ts.activeUploads.Load())
}

func (ts *TransferServer) TotalUploads() int {
	if ts == nil {
		return 0
	}
	return int(ts.totalUploads.Load())
}

func (ts *TransferServer) LastActivity() time.Time {
	if ts == nil {
		return time.Time{}
	}
	sec := ts.lastActivity.Load()
	if sec <= 0 {
		return time.Time{}
	}
	return time.Unix(sec, 0)
}

func (ts *TransferServer) History() []TransferEvent {
	if ts == nil {
		return nil
	}
	ts.mu.Lock()
	defer ts.mu.Unlock()
	out := make([]TransferEvent, len(ts.history))
	copy(out, ts.history)
	return out
}

func (ts *TransferServer) recordEvent(ev TransferEvent) {
	ts.mu.Lock()
	ts.history = append([]TransferEvent{ev}, ts.history...)
	if len(ts.history) > maxHistoryLen {
		ts.history = ts.history[:maxHistoryLen]
	}
	cb := ts.onChange
	ts.mu.Unlock()
	if cb != nil {
		cb(ev)
	}
}

func (ts *TransferServer) Close() {
	if ts == nil {
		return
	}
	if ts.srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		if err := ts.srv.Shutdown(ctx); err != nil {
			_ = ts.srv.Close()
		}
		cancel()
	}
	if ts.fwOpened {
		screensaver.CloseFirewallPort("wifitransfer", ts.port)
		ts.fwOpened = false
	}
}

func (ts *TransferServer) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", ts.handleIndex)
	mux.HandleFunc("/api/info", ts.handleInfo)
	mux.HandleFunc("/api/list", ts.handleList)
	mux.HandleFunc("/api/upload", ts.handleUpload)
	mux.HandleFunc("/api/download", ts.handleDownload)
	mux.HandleFunc("/api/preview", ts.handlePreview)
	mux.HandleFunc("/api/mkdir", ts.handleMkdir)
	mux.HandleFunc("/api/rename", ts.handleRename)
	mux.HandleFunc("/api/delete", ts.handleDelete)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lanhttp.SetSecurityHeaders(w)
		if !lanhttp.CheckHost(r, ts.host) {
			writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "拒绝跨站请求"})
			return
		}
		ok, redir := lanhttp.CheckPairAuth(w, r, ts.pairToken)
		if !ok {
			if strings.HasPrefix(r.URL.Path, "/api/") {
				writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "请扫描 Kindle 屏幕上的二维码访问"})
			} else {
				http.Error(w, "请扫描 Kindle 屏幕上的二维码访问", http.StatusForbidden)
			}
			return
		}
		if redir {
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		ts.lastActivity.Store(time.Now().Unix())
		mux.ServeHTTP(w, r)
	})
}

func (ts *TransferServer) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = io.WriteString(w, webUIHTML)
}

func (ts *TransferServer) handleInfo(w http.ResponseWriter, r *http.Request) {
	disk := queryDiskInfo(ts.rootDir)
	writeJSON(w, http.StatusOK, map[string]any{
		"rootLabel":  "Kindle 根目录",
		"booksPath":  ts.booksRel,
		"photosPath": ts.photosRel,
		"disk":       disk,
	})
}

func (ts *TransferServer) handleList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	safeMode := r.URL.Query().Get("safe") != "0"
	rel, abs, err := ts.resolveSafePath(r.URL.Query().Get("path"), true)
	if err != nil {
		writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	st, err := os.Stat(abs)
	if err != nil || !st.IsDir() {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "目录不存在"})
		return
	}

	entries, err := os.ReadDir(abs)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "读取目录失败"})
		return
	}

	items := make([]FileEntry, 0, len(entries))
	for _, e := range entries {
		name := e.Name()
		childRel := name
		if rel != "" {
			childRel = rel + "/" + name
		}
		if ts.isHardBlocked(childRel, name, e.IsDir()) {
			continue
		}
		if safeMode && ts.isSafeHidden(childRel, name, e.IsDir()) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		cat := "folder"
		var sz int64
		if !e.IsDir() {
			cat = classifyFile(name)
			sz = info.Size()
		}
		canMutate := ts.canMutatePath(childRel, name, e.IsDir())
		items = append(items, FileEntry{
			Name:      name,
			Path:      childRel,
			IsDir:     e.IsDir(),
			Size:      sz,
			ModTime:   info.ModTime().Unix(),
			Category:  cat,
			CanDelete: canMutate,
			CanRename: canMutate,
		})
	}

	sort.Slice(items, func(i, j int) bool {
		if items[i].IsDir != items[j].IsDir {
			return items[i].IsDir
		}
		return strings.ToLower(items[i].Name) < strings.ToLower(items[j].Name)
	})

	parent := ""
	if rel != "" {
		if idx := strings.LastIndex(rel, "/"); idx > 0 {
			parent = rel[:idx]
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"path":        rel,
		"parent":      parent,
		"breadcrumbs": buildBreadcrumbs(rel),
		"items":       items,
		"disk":        queryDiskInfo(ts.rootDir),
	})
}

type deadlineReader struct {
	r  io.Reader
	rc *http.ResponseController
}

func (d deadlineReader) Read(p []byte) (int, error) {
	if d.rc != nil {
		_ = d.rc.SetReadDeadline(time.Now().Add(xferStallTimeout))
	}
	return d.r.Read(p)
}

type deadlineWriter struct {
	w  io.Writer
	rc *http.ResponseController
}

func (d deadlineWriter) Write(p []byte) (int, error) {
	if d.rc != nil {
		_ = d.rc.SetWriteDeadline(time.Now().Add(xferStallTimeout))
	}
	return d.w.Write(p)
}

func (ts *TransferServer) acquireXferSlot(w http.ResponseWriter) (func(), bool) {
	if ts.xferSem == nil {
		return func() {}, true
	}
	select {
	case ts.xferSem <- struct{}{}:
		return func() { <-ts.xferSem }, true
	default:
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"ok": false, "error": "当前传输任务过多，请稍后再试"})
		return nil, false
	}
}

func (ts *TransferServer) handleUpload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	// multipart/form-data is a "simple" cross-site request, so unlike the JSON endpoints
	// requireJSON alone cannot stop it; reject foreign browser origins explicitly.
	if !ts.requireSameOrigin(w, r) {
		return
	}
	relDir, absDir, err := ts.resolveSafePath(r.URL.Query().Get("path"), true)
	if err != nil {
		writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if st, err := os.Stat(absDir); err != nil || !st.IsDir() {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "目标目录不存在"})
		return
	}
	releaseSlot, ok := ts.acquireXferSlot(w)
	if !ok {
		return
	}
	defer releaseSlot()

	ts.activeUploads.Add(1)
	defer ts.activeUploads.Add(-1)

	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Now().Add(xferStallTimeout))
	mr, err := r.MultipartReader()
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "无效的上传请求"})
		return
	}

	type uploadedItem struct {
		Name string `json:"name"`
		Path string `json:"path"`
		Size int64  `json:"size"`
	}
	var uploaded []uploadedItem
	var warnings []string
	var pendingRelSubdir string
	var totalBytes int64
	partCount := 0
	buf := make([]byte, streamBufSize)

	for {
		_ = rc.SetReadDeadline(time.Now().Add(xferStallTimeout))
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "读取上传流中断"})
			return
		}
		partCount++
		if partCount > maxUploadParts {
			_ = part.Close()
			warnings = append(warnings, fmt.Sprintf("单次最多上传 %d 个项目", maxUploadParts))
			break
		}
		if part.FormName() == "relpath" {
			b, _ := io.ReadAll(io.LimitReader(deadlineReader{r: part, rc: rc}, 1024))
			_ = part.Close()
			pendingRelSubdir = strings.TrimSpace(string(b))
			continue
		}
		rawName := part.FileName()
		curRelSub := pendingRelSubdir
		pendingRelSubdir = ""
		if rawName == "" {
			_ = part.Close()
			continue
		}

		// Validate filename & security rules BEFORE creating any subdirectory on disk.
		cleanName := sanitizeUploadFilename(rawName)
		if cleanName == "" {
			_ = part.Close()
			warnings = append(warnings, rawName+": 文件名无效")
			continue
		}
		ext := strings.ToLower(filepath.Ext(cleanName))
		if blockedScriptExts[ext] {
			_ = part.Close()
			warnings = append(warnings, cleanName+": 安全限制，禁止上传脚本或可执行扩展名")
			continue
		}

		// Optional folder-upload relative subdir (e.g. "MyFolder/sub/book.epub")
		subDirRel := relDir
		subDirAbs := absDir
		cleanSub := ""
		if curRelSub != "" {
			cleanSub = path.Dir(strings.ReplaceAll(curRelSub, "\\", "/"))
			if cleanSub != "" && cleanSub != "." && cleanSub != "/" {
				joinedRel, joinedAbs, jerr := ts.resolveSafeSubdir(relDir, cleanSub)
				if jerr != nil {
					_ = part.Close()
					warnings = append(warnings, rawName+": 目标子目录受保护或无效")
					continue
				}
				subDirRel = joinedRel
				subDirAbs = joinedAbs
			} else {
				cleanSub = ""
			}
		}

		candRel := cleanName
		if subDirRel != "" {
			candRel = subDirRel + "/" + cleanName
		}
		if ts.isHardBlocked(candRel, cleanName, false) {
			_ = part.Close()
			warnings = append(warnings, cleanName+": 安全限制，系统保留文件名禁止上传")
			continue
		}

		if disk := queryDiskInfo(ts.rootDir); disk.Total > 0 && disk.Free < minFreeDiskHeadroom {
			_ = part.Close()
			warnings = append(warnings, cleanName+": 设备剩余空间不足")
			break
		}

		if cleanSub != "" {
			if err := os.MkdirAll(subDirAbs, 0755); err != nil {
				_ = part.Close()
				warnings = append(warnings, rawName+": 创建子目录失败")
				continue
			}
		}

		f, err := os.CreateTemp(subDirAbs, ".wt-*.inktmp")
		if err != nil {
			_ = part.Close()
			warnings = append(warnings, cleanName+": 创建文件失败")
			continue
		}
		tmpPath := f.Name()

		remainingBudget := maxUploadRequestBytes - totalBytes
		if remainingBudget <= 0 {
			_ = f.Close()
			_ = os.Remove(tmpPath)
			_ = part.Close()
			warnings = append(warnings, cleanName+": 单次上传总大小超过上限")
			break
		}
		partLimit := maxUploadSize
		if remainingBudget < partLimit {
			partLimit = remainingBudget
		}

		limited := io.LimitReader(deadlineReader{r: part, rc: rc}, partLimit+1)
		n, copyErr := io.CopyBuffer(f, limited, buf)
		syncErr := f.Sync()
		closeErr := f.Close()
		_ = part.Close()

		if copyErr != nil || syncErr != nil || closeErr != nil || n > partLimit {
			_ = os.Remove(tmpPath)
			if n > maxUploadSize {
				warnings = append(warnings, cleanName+": 文件超过 200MB 限制")
				// Stop immediately instead of draining an unbounded oversized part.
				break
			} else if n > partLimit {
				warnings = append(warnings, cleanName+": 单次上传总大小超过上限")
				break
			} else {
				warnings = append(warnings, cleanName+": 写入失败")
			}
			continue
		}
		totalBytes += n
		ts.lastActivity.Store(time.Now().Unix())

		ts.writeMu.Lock()
		finalName := uniqueFileName(subDirAbs, cleanName)
		finalAbs := filepath.Join(subDirAbs, finalName)
		renErr := os.Rename(tmpPath, finalAbs)
		ts.writeMu.Unlock()
		if renErr != nil {
			_ = os.Remove(tmpPath)
			warnings = append(warnings, cleanName+": 保存失败")
			continue
		}

		itemRel := finalName
		if subDirRel != "" {
			itemRel = subDirRel + "/" + finalName
		}
		ts.totalUploads.Add(1)
		uploaded = append(uploaded, uploadedItem{Name: finalName, Path: itemRel, Size: n})
		ts.recordEvent(TransferEvent{
			Action:   "upload",
			RelPath:  itemRel,
			FileName: finalName,
			Size:     n,
			Category: classifyFile(finalName),
			Time:     time.Now(),
		})
	}

	if len(uploaded) == 0 {
		msg := "没有可保存的文件"
		if len(warnings) > 0 {
			msg = strings.Join(warnings, "；")
		}
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": msg})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"uploaded": uploaded,
		"warnings": warnings,
	})
}

func (ts *TransferServer) handleDownload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	rel, abs, err := ts.resolveSafePath(r.URL.Query().Get("path"), false)
	if err != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	st, err := os.Stat(abs)
	if err != nil || st.IsDir() {
		http.NotFound(w, r)
		return
	}
	f, err := os.Open(abs)
	if err != nil {
		http.Error(w, "无法读取文件", http.StatusInternalServerError)
		return
	}
	defer f.Close()

	base := filepath.Base(abs)
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Length", strconv.FormatInt(st.Size(), 10))
	if cd := mime.FormatMediaType("attachment", map[string]string{"filename": base}); cd != "" {
		w.Header().Set("Content-Disposition", cd)
	} else {
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename*=UTF-8''%s", url.PathEscape(base)))
	}

	releaseSlot, ok := ts.acquireXferSlot(w)
	if !ok {
		return
	}
	defer releaseSlot()

	ts.activeUploads.Add(1)
	defer ts.activeUploads.Add(-1)

	rc := http.NewResponseController(w)
	buf := make([]byte, streamBufSize)
	if _, err := io.CopyBuffer(deadlineWriter{w: w, rc: rc}, f, buf); err == nil {
		ts.recordEvent(TransferEvent{
			Action:   "download",
			RelPath:  rel,
			FileName: base,
			Size:     st.Size(),
			Category: classifyFile(base),
			Time:     time.Now(),
		})
	}
}

func (ts *TransferServer) handlePreview(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	_, abs, err := ts.resolveSafePath(r.URL.Query().Get("path"), false)
	if err != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	st, err := os.Stat(abs)
	if err != nil || st.IsDir() {
		http.NotFound(w, r)
		return
	}
	if !imageExts[strings.ToLower(filepath.Ext(abs))] {
		http.Error(w, "不支持预览该格式", http.StatusUnsupportedMediaType)
		return
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=300")
	http.ServeFile(w, r, abs)
}

func (ts *TransferServer) requireJSON(w http.ResponseWriter, r *http.Request) bool {
	ct := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))
	if !strings.HasPrefix(ct, "application/json") {
		writeJSON(w, http.StatusUnsupportedMediaType, map[string]any{"ok": false, "error": "仅支持 JSON 请求"})
		return false
	}
	return ts.requireSameOrigin(w, r)
}

func (ts *TransferServer) handleMkdir(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !ts.requireJSON(w, r) {
		return
	}
	var req struct {
		Path string `json:"path"`
		Name string `json:"name"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "请求格式错误"})
		return
	}
	parentRel, parentAbs, err := ts.resolveSafePath(req.Path, true)
	if err != nil {
		writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	folderName := sanitizeFolderName(req.Name)
	if folderName == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "文件夹名称无效"})
		return
	}
	childRel := folderName
	if parentRel != "" {
		childRel = parentRel + "/" + folderName
	}
	if ts.isHardBlocked(childRel, folderName, true) {
		writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "该目录名为系统保留名称"})
		return
	}
	targetAbs := filepath.Join(parentAbs, folderName)
	ts.writeMu.Lock()
	err = os.MkdirAll(targetAbs, 0755)
	ts.writeMu.Unlock()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "创建目录失败"})
		return
	}
	ts.recordEvent(TransferEvent{
		Action:   "mkdir",
		RelPath:  childRel,
		FileName: folderName,
		Category: "folder",
		Time:     time.Now(),
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "path": childRel, "name": folderName})
}

func (ts *TransferServer) handleRename(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !ts.requireJSON(w, r) {
		return
	}
	var req struct {
		Path    string `json:"path"`
		NewName string `json:"newName"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "请求格式错误"})
		return
	}
	oldRel, oldAbs, err := ts.resolveSafePath(req.Path, false)
	if err != nil {
		writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	ts.writeMu.Lock()
	defer ts.writeMu.Unlock()

	st, err := os.Stat(oldAbs)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "目标不存在"})
		return
	}
	oldBase := filepath.Base(oldAbs)
	if !ts.canMutatePath(oldRel, oldBase, st.IsDir()) {
		writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "受保护项目禁止重命名"})
		return
	}
	if st.IsDir() && dirContainsProtectedFiles(oldAbs) {
		writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "该目录包含受保护的系统/启动脚本，禁止重命名"})
		return
	}

	var newBase string
	if st.IsDir() {
		newBase = sanitizeFolderName(req.NewName)
	} else {
		newBase = sanitizeUploadFilename(req.NewName)
	}
	if newBase == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "新名称无效"})
		return
	}
	if !st.IsDir() && blockedScriptExts[strings.ToLower(filepath.Ext(newBase))] {
		writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "安全限制，禁止重命名为脚本或可执行扩展名"})
		return
	}

	parentRel := ""
	if idx := strings.LastIndex(oldRel, "/"); idx > 0 {
		parentRel = oldRel[:idx]
	}
	newRel := newBase
	if parentRel != "" {
		newRel = parentRel + "/" + newBase
	}
	if ts.isHardBlocked(newRel, newBase, st.IsDir()) {
		writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "目标名称为系统保留名称"})
		return
	}

	newAbs := filepath.Join(filepath.Dir(oldAbs), newBase)
	if newAbs == oldAbs {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "path": newRel, "name": newBase})
		return
	}
	// Handle case-only rename on case-insensitive filesystems (e.g. Kindle VFAT /mnt/us),
	// while still refusing to overwrite a distinct file on case-sensitive filesystems.
	caseOnly := strings.EqualFold(oldBase, newBase)
	if !caseOnly {
		if _, err := os.Stat(newAbs); err == nil {
			writeJSON(w, http.StatusConflict, map[string]any{"ok": false, "error": "同名文件或文件夹已存在"})
			return
		}
		if err := os.Rename(oldAbs, newAbs); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "重命名失败"})
			return
		}
	} else {
		if newSt, err := os.Stat(newAbs); err == nil && !os.SameFile(st, newSt) {
			writeJSON(w, http.StatusConflict, map[string]any{"ok": false, "error": "同名文件或文件夹已存在"})
			return
		}
		tmpAbs := fmt.Sprintf("%s.%d.inktmp", oldAbs, time.Now().UnixNano())
		if err := os.Rename(oldAbs, tmpAbs); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "重命名失败"})
			return
		}
		if err := os.Rename(tmpAbs, newAbs); err != nil {
			_ = os.Rename(tmpAbs, oldAbs)
			writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "重命名失败"})
			return
		}
	}
	ts.recordEvent(TransferEvent{
		Action:   "rename",
		RelPath:  newRel,
		FileName: oldBase + " -> " + newBase,
		Category: classifyPath(newBase, st.IsDir()),
		Time:     time.Now(),
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "path": newRel, "name": newBase})
}

func (ts *TransferServer) handleDelete(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !ts.requireJSON(w, r) {
		return
	}
	var req struct {
		Path string `json:"path"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "请求格式错误"})
		return
	}
	rel, abs, err := ts.resolveSafePath(req.Path, false)
	if err != nil {
		writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	ts.writeMu.Lock()
	defer ts.writeMu.Unlock()

	st, err := os.Stat(abs)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "目标不存在"})
		return
	}
	base := filepath.Base(abs)
	if !ts.canMutatePath(rel, base, st.IsDir()) {
		writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "受保护项目禁止删除"})
		return
	}
	// Extra safety: never recursively delete a directory containing any .sh script.
	if st.IsDir() && dirContainsProtectedFiles(abs) {
		writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "该目录包含受保护的系统/启动脚本，禁止直接删除"})
		return
	}
	if err := os.RemoveAll(abs); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "删除失败"})
		return
	}
	ts.recordEvent(TransferEvent{
		Action:   "delete",
		RelPath:  rel,
		FileName: base,
		Category: classifyPath(base, st.IsDir()),
		Time:     time.Now(),
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
