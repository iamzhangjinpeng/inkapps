package main

import (
	"context"
	"encoding/json"
	"fmt"
	"html/template"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
)

const (
	ModeBooks  = "books"
	ModePhotos = "photos"

	maxBookBytes   = 200 * 1024 * 1024 // 200MB per book (streamed to disk, O(1) RAM)
	maxPhotoBytes  = 15 * 1024 * 1024  // 15MB per screensaver photo
	maxPhotoEdge   = 8192
	maxPhotoPixels = 12_000_000
)

var (
	allowedBookExts = map[string]bool{
		".azw3": true, ".mobi": true, ".epub": true, ".pdf": true,
		".txt": true, ".kfx": true, ".prc": true, ".azw": true,
		".doc": true, ".docx": true, ".cbz": true,
	}
	allowedPhotoExts = map[string]bool{
		".jpg": true, ".jpeg": true, ".png": true,
	}
)

type TransferEvent struct {
	Mode     string // books | photos
	Action   string // upload | delete
	FileName string
	Size     int64
	Time     time.Time
}

type FileEntry struct {
	Name    string
	SizeStr string
	ModTime time.Time
}

type TransferServer struct {
	booksDir   string
	photosDir  string
	photosRoot string // jail root for photo target folders (e.g. /mnt/us)
	srv        *http.Server
	url        string
	port       int
	fwOpened   bool

	mu            sync.Mutex
	history       []TransferEvent
	activeUploads atomic.Int32
	onChange      func(ev TransferEvent)
}

type DirOption struct {
	Value    string // relative path under jail root ("" for books root)
	Label    string
	Selected bool
}

// ResolvePhotosDir checks if localss has a custom images_dir configured, falling back to defaultDir.
func ResolvePhotosDir(localssConfigPath, defaultDir string) string {
	if defaultDir == "" {
		defaultDir = "/mnt/us/screensavers"
	}
	if localssConfigPath != "" {
		if b, err := os.ReadFile(localssConfigPath); err == nil {
			var cfg struct {
				ImagesDir string `json:"images_dir"`
			}
			if json.Unmarshal(b, &cfg) == nil && strings.TrimSpace(cfg.ImagesDir) != "" {
				if st, err := os.Stat(cfg.ImagesDir); err == nil && st.IsDir() {
					return cfg.ImagesDir
				}
			}
		}
	}
	return defaultDir
}

func StartTransferServer(booksDir, photosDir string, onChange func(ev TransferEvent)) (*TransferServer, error) {
	ip := localIPv4()
	if ip == "" {
		return nil, fmt.Errorf("未检测到局域网 Wi-Fi IP，请先连接 Wi-Fi")
	}

	ln, err := net.Listen("tcp", ":8898")
	if err != nil {
		ln, err = net.Listen("tcp", ":0")
		if err != nil {
			return nil, fmt.Errorf("启动局域网服务失败: %w", err)
		}
	}
	port := ln.Addr().(*net.TCPAddr).Port

	cleanPhotos := filepath.Clean(photosDir)
	photosRoot := filepath.Dir(cleanPhotos)
	if cleanPhotos == "/mnt/us" || strings.HasPrefix(cleanPhotos, "/mnt/us/") {
		photosRoot = "/mnt/us"
	}
	ts := &TransferServer{
		booksDir:   booksDir,
		photosDir:  photosDir,
		photosRoot: photosRoot,
		url:        fmt.Sprintf("http://%s:%d", ip, port),
		port:       port,
		fwOpened:   openKindleFirewallPort(port),
		onChange:   onChange,
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/", ts.handleIndex)
	mux.HandleFunc("/upload", ts.handleUpload)
	mux.HandleFunc("/delete", ts.handleDelete)
	mux.HandleFunc("/mkdir", ts.handleMkdir)

	ts.srv = &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		_ = ts.srv.Serve(ln)
	}()
	return ts, nil
}

func (ts *TransferServer) ActiveUploads() int32 {
	if ts == nil {
		return 0
	}
	return ts.activeUploads.Load()
}

func (ts *TransferServer) URL() string {
	if ts == nil {
		return ""
	}
	return ts.url
}

func (ts *TransferServer) Close() {
	if ts == nil {
		return
	}
	if ts.srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = ts.srv.Shutdown(ctx)
	}
	if ts.fwOpened {
		closeKindleFirewallPort(ts.port)
		ts.fwOpened = false
	}
}

func (ts *TransferServer) History() []TransferEvent {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	out := make([]TransferEvent, len(ts.history))
	copy(out, ts.history)
	return out
}

func (ts *TransferServer) recordEvent(ev TransferEvent) {
	ts.mu.Lock()
	ts.history = append([]TransferEvent{ev}, ts.history...)
	if len(ts.history) > 30 {
		ts.history = ts.history[:30]
	}
	cb := ts.onChange
	ts.mu.Unlock()
	if cb != nil {
		cb(ev)
	}
}

func (ts *TransferServer) handleIndex(w http.ResponseWriter, r *http.Request) {
	mode := r.URL.Query().Get("tab")
	if mode != ModePhotos {
		mode = ModeBooks
	}
	reqDir := strings.TrimSpace(r.URL.Query().Get("dir"))
	msg := r.URL.Query().Get("msg")
	errMsg := r.URL.Query().Get("err")

	targetDir, relDir, err := ts.resolveTargetDir(mode, reqDir)
	if err != nil {
		// Fall back to default dir if query dir was invalid
		targetDir, relDir, _ = ts.resolveTargetDir(mode, "")
	}

	var files []FileEntry
	if mode == ModePhotos {
		files = listDirFiles(targetDir, allowedPhotoExts)
	} else {
		files = listDirFiles(targetDir, allowedBookExts)
	}
	dirs := ts.listTargetDirs(mode, relDir)

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = transferPageTmpl.Execute(w, struct {
		Mode        string
		IsBooks     bool
		IsPhotos    bool
		Msg         string
		ErrMsg      string
		SelectedDir string
		TargetLabel string
		Dirs        []DirOption
		Files       []FileEntry
		FileCount   int
	}{
		Mode:        mode,
		IsBooks:     mode == ModeBooks,
		IsPhotos:    mode == ModePhotos,
		Msg:         msg,
		ErrMsg:      errMsg,
		SelectedDir: relDir,
		TargetLabel: shortenKindlePath(targetDir),
		Dirs:        dirs,
		Files:       files,
		FileCount:   len(files),
	})
}

func (ts *TransferServer) handleUpload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	ts.activeUploads.Add(1)
	defer ts.activeUploads.Add(-1)
	mode := r.URL.Query().Get("tab")
	if mode != ModePhotos {
		mode = ModeBooks
	}
	reqDir := strings.TrimSpace(r.URL.Query().Get("dir"))
	isXHR := r.Header.Get("X-Requested-With") == "XMLHttpRequest"

	targetDir, relDir, dirErr := ts.resolveTargetDir(mode, reqDir)
	if dirErr != nil {
		writeUploadResponse(w, r, mode, "", isXHR, "", "目标目录无效："+dirErr.Error())
		return
	}

	allowedExts := allowedBookExts
	maxSize := int64(maxBookBytes)
	if mode == ModePhotos {
		allowedExts = allowedPhotoExts
		maxSize = int64(maxPhotoBytes)
	}

	mr, err := r.MultipartReader()
	if err != nil {
		writeUploadResponse(w, r, mode, relDir, isXHR, "", "上传格式无效："+err.Error())
		return
	}
	if err := os.MkdirAll(targetDir, 0755); err != nil {
		writeUploadResponse(w, r, mode, relDir, isXHR, "", "创建目标目录失败："+err.Error())
		return
	}

	var uploaded []string
	var errs []string
	buf := make([]byte, 32*1024)

	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			errs = append(errs, "读取上传流失败："+err.Error())
			break
		}
		if part.FormName() != "files" {
			_ = part.Close()
			continue
		}
		rawName := part.FileName()
		cleanName, ext, nErr := sanitizeUploadFilename(rawName, allowedExts)
		if nErr != nil {
			errs = append(errs, fmt.Sprintf("%s：%s", rawName, nErr.Error()))
			_ = part.Close()
			continue
		}

		savedName, written, sErr := saveStreamedFile(targetDir, cleanName, ext, part, maxSize, mode == ModePhotos, buf)
		_ = part.Close()
		if sErr != nil {
			errs = append(errs, fmt.Sprintf("%s：%s", cleanName, sErr.Error()))
			continue
		}
		uploaded = append(uploaded, savedName)
		displayName := savedName
		if relDir != "" {
			displayName = relDir + "/" + savedName
		}
		ts.recordEvent(TransferEvent{
			Mode:     mode,
			Action:   "upload",
			FileName: displayName,
			Size:     written,
			Time:     time.Now(),
		})
	}

	var okMsg, errMsg string
	if len(uploaded) > 0 {
		okMsg = fmt.Sprintf("成功传输 %d 个文件到 %s：%s", len(uploaded), shortenKindlePath(targetDir), strings.Join(uploaded, "、"))
	}
	if len(errs) > 0 {
		errMsg = strings.Join(errs, "；")
	}
	if okMsg == "" && errMsg == "" {
		errMsg = "未选择任何文件"
	}
	writeUploadResponse(w, r, mode, relDir, isXHR, okMsg, errMsg)
}

func (ts *TransferServer) handleMkdir(w http.ResponseWriter, r *http.Request) {
	mode := r.URL.Query().Get("tab")
	if mode != ModePhotos {
		mode = ModeBooks
	}
	if r.Method != http.MethodPost {
		http.Redirect(w, r, "/?tab="+mode, http.StatusSeeOther)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	rawName := strings.TrimSpace(r.FormValue("folder"))
	folder, err := sanitizeFolderName(rawName)
	if err != nil {
		http.Redirect(w, r, "/?tab="+mode+"&err="+template.URLQueryEscaper("文件夹名无效："+err.Error()), http.StatusSeeOther)
		return
	}
	targetDir, relDir, err := ts.resolveTargetDir(mode, folder)
	if err != nil {
		http.Redirect(w, r, "/?tab="+mode+"&err="+template.URLQueryEscaper("无法创建该目录："+err.Error()), http.StatusSeeOther)
		return
	}
	if err := os.MkdirAll(targetDir, 0755); err != nil {
		http.Redirect(w, r, "/?tab="+mode+"&err="+template.URLQueryEscaper("创建目录失败："+err.Error()), http.StatusSeeOther)
		return
	}
	q := "/?tab=" + mode + "&dir=" + template.URLQueryEscaper(relDir) + "&msg=" + template.URLQueryEscaper("已创建并切换至目录："+shortenKindlePath(targetDir))
	http.Redirect(w, r, q, http.StatusSeeOther)
}

func (ts *TransferServer) handleDelete(w http.ResponseWriter, r *http.Request) {
	mode := r.URL.Query().Get("tab")
	if mode != ModePhotos {
		mode = ModeBooks
	}
	reqDir := strings.TrimSpace(r.URL.Query().Get("dir"))
	if r.Method != http.MethodPost {
		http.Redirect(w, r, "/?tab="+mode, http.StatusSeeOther)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	name := strings.TrimSpace(r.FormValue("name"))

	// Only allow deleting photos (safe basename check inside selected photo dir) to avoid accidental book/script deletion.
	if mode != ModePhotos {
		http.Redirect(w, r, "/?tab="+mode+"&err="+template.URLQueryEscaper("为安全起见，仅支持在网页端删除屏保图片"), http.StatusSeeOther)
		return
	}
	targetDir, relDir, dirErr := ts.resolveTargetDir(ModePhotos, reqDir)
	if dirErr != nil {
		http.Redirect(w, r, "/?tab=photos&err="+template.URLQueryEscaper("非法目录"), http.StatusSeeOther)
		return
	}
	if name == "" || strings.ContainsAny(name, `/\`) || strings.HasPrefix(name, ".") || !allowedPhotoExts[strings.ToLower(filepath.Ext(name))] {
		http.Redirect(w, r, "/?tab=photos&dir="+template.URLQueryEscaper(relDir)+"&err="+template.URLQueryEscaper("非法文件名"), http.StatusSeeOther)
		return
	}
	fullPath := filepath.Join(targetDir, name)
	if err := os.Remove(fullPath); err != nil {
		http.Redirect(w, r, "/?tab=photos&dir="+template.URLQueryEscaper(relDir)+"&err="+template.URLQueryEscaper("删除失败："+err.Error()), http.StatusSeeOther)
		return
	}
	ts.recordEvent(TransferEvent{
		Mode:     ModePhotos,
		Action:   "delete",
		FileName: name,
		Time:     time.Now(),
	})
	http.Redirect(w, r, "/?tab=photos&dir="+template.URLQueryEscaper(relDir)+"&msg="+template.URLQueryEscaper("已删除："+name), http.StatusSeeOther)
}

func writeUploadResponse(w http.ResponseWriter, r *http.Request, mode, relDir string, isXHR bool, okMsg, errMsg string) {
	if isXHR {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok":  errMsg == "" || okMsg != "",
			"msg": okMsg,
			"err": errMsg,
			"dir": relDir,
		})
		return
	}
	q := "/?tab=" + mode
	if relDir != "" {
		q += "&dir=" + template.URLQueryEscaper(relDir)
	}
	if okMsg != "" {
		q += "&msg=" + template.URLQueryEscaper(okMsg)
	}
	if errMsg != "" {
		q += "&err=" + template.URLQueryEscaper(errMsg)
	}
	http.Redirect(w, r, q, http.StatusSeeOther)
}

func isReservedKindleDir(name string) bool {
	low := strings.ToLower(strings.TrimSpace(name))
	if low == "" || strings.HasPrefix(low, ".") || strings.HasSuffix(low, ".sdr") || strings.HasPrefix(low, "zdroid") {
		return true
	}
	switch low {
	case "system", "inkapps", "koreader", "extensions", "documents", "audible", "fonts", "dk_system", "kual", "mrpackages", "usbnet", "linkss":
		return true
	}
	return false
}

func sanitizeFolderName(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("名称不能为空")
	}
	if strings.ContainsAny(raw, `/\`) || strings.Contains(raw, "..") {
		return "", fmt.Errorf("不能包含路径分隔符或 ..")
	}
	var b strings.Builder
	for _, r := range raw {
		if unicode.IsControl(r) || r == ':' || r == '*' || r == '?' || r == '"' || r == '<' || r == '>' || r == '|' {
			continue
		}
		b.WriteRune(r)
	}
	name := strings.TrimSpace(b.String())
	if len([]rune(name)) > 40 {
		name = string([]rune(name)[:40])
	}
	name = strings.TrimRight(strings.TrimSpace(name), ". ")
	if name == "" || strings.HasPrefix(name, ".") || strings.HasSuffix(strings.ToLower(name), ".sdr") {
		return "", fmt.Errorf("名称不合法")
	}
	return name, nil
}

func (ts *TransferServer) photoJailRoot() string {
	if ts.photosRoot != "" {
		return filepath.Clean(ts.photosRoot)
	}
	return filepath.Dir(filepath.Clean(ts.photosDir))
}

// resolveTargetDir safely resolves a user-selected relative folder inside the mode's jail root.
func (ts *TransferServer) resolveTargetDir(mode, relDir string) (absPath string, cleanRel string, err error) {
	relDir = strings.TrimSpace(relDir)
	if mode == ModePhotos {
		root := ts.photoJailRoot()
		cleanDefault := filepath.Clean(ts.photosDir)
		defRel, rErr := filepath.Rel(root, cleanDefault)
		if rErr != nil || defRel == "." || strings.HasPrefix(defRel, "..") {
			defRel = filepath.Base(cleanDefault)
		}
		if relDir == "" || relDir == defRel {
			return cleanDefault, defRel, nil
		}
		name, sErr := sanitizeFolderName(relDir)
		if sErr != nil {
			return "", "", sErr
		}
		if isReservedKindleDir(name) {
			return "", "", fmt.Errorf("禁止使用系统目录 %q", name)
		}
		cand := filepath.Join(root, name)
		rel, rErr := filepath.Rel(root, cand)
		if rErr != nil || rel == "." || strings.HasPrefix(rel, "..") || strings.Contains(rel, string(filepath.Separator)) {
			return "", "", fmt.Errorf("路径越界")
		}
		return cand, rel, nil
	}

	// ModeBooks: jailed inside ts.booksDir ("" means root documents/ itself; 1-level subfolder allowed)
	root := filepath.Clean(ts.booksDir)
	if relDir == "" {
		return root, "", nil
	}
	name, sErr := sanitizeFolderName(relDir)
	if sErr != nil {
		return "", "", sErr
	}
	cand := filepath.Join(root, name)
	rel, rErr := filepath.Rel(root, cand)
	if rErr != nil || rel == "." || strings.HasPrefix(rel, "..") || strings.Contains(rel, string(filepath.Separator)) {
		return "", "", fmt.Errorf("路径越界")
	}
	return cand, rel, nil
}

func (ts *TransferServer) listTargetDirs(mode, selectedRel string) []DirOption {
	var out []DirOption
	seen := map[string]bool{}
	add := func(val, label string) {
		if seen[val] {
			return
		}
		seen[val] = true
		out = append(out, DirOption{
			Value:    val,
			Label:    label,
			Selected: val == selectedRel,
		})
	}

	if mode == ModeBooks {
		rootLabel := shortenKindlePath(ts.booksDir)
		add("", rootLabel+"（默认根目录）")
		if entries, err := os.ReadDir(ts.booksDir); err == nil {
			for _, ent := range entries {
				if !ent.IsDir() {
					continue
				}
				name := ent.Name()
				if strings.HasPrefix(name, ".") || strings.HasSuffix(strings.ToLower(name), ".sdr") {
					continue
				}
				add(name, rootLabel+name+"/")
			}
		}
		return out
	}

	// ModePhotos: default photosDir first, then any safe 1-level sibling directories under photosRoot
	root := ts.photoJailRoot()
	defRel, _ := filepath.Rel(root, filepath.Clean(ts.photosDir))
	if defRel != "" && defRel != "." && !strings.HasPrefix(defRel, "..") {
		add(defRel, defRel+"/（当前屏保目录）")
	}
	if entries, err := os.ReadDir(root); err == nil {
		for _, ent := range entries {
			if !ent.IsDir() {
				continue
			}
			name := ent.Name()
			if isReservedKindleDir(name) {
				continue
			}
			add(name, name+"/")
		}
	}
	return out
}

// sanitizeUploadFilename strips path components & unsafe control chars and enforces extension allowlist.
func sanitizeUploadFilename(raw string, allowedExts map[string]bool) (string, string, error) {
	raw = strings.ReplaceAll(raw, "\\", "/")
	base := filepath.Base(strings.TrimSpace(raw))
	if base == "" || base == "." || base == ".." {
		return "", "", fmt.Errorf("文件名为空")
	}
	var b strings.Builder
	for _, r := range base {
		if unicode.IsControl(r) || r == '/' || r == '\\' || r == ':' || r == '*' || r == '?' || r == '"' || r == '<' || r == '>' || r == '|' {
			b.WriteByte('_')
			continue
		}
		b.WriteRune(r)
	}
	clean := strings.TrimSpace(b.String())
	if clean == "" || strings.HasPrefix(clean, ".") {
		return "", "", fmt.Errorf("文件名无效")
	}
	ext := strings.ToLower(filepath.Ext(clean))
	if ext == ".sh" || !allowedExts[ext] {
		return "", "", fmt.Errorf("不支持的文件格式 (%s)", ext)
	}
	return clean, ext, nil
}

// saveStreamedFile streams src directly to a PID-scoped temp file, validates images if requested,
// picks a non-colliding final filename, and atomically renames into targetDir.
func saveStreamedFile(targetDir, cleanName, ext string, src io.Reader, maxBytes int64, validateImage bool, buf []byte) (string, int64, error) {
	tmpPath := filepath.Join(targetDir, fmt.Sprintf(".upload.%d.%d.tmp", os.Getpid(), time.Now().UnixNano()))
	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0644)
	if err != nil {
		return "", 0, err
	}

	limited := io.LimitReader(src, maxBytes+1)
	written, copyErr := io.CopyBuffer(f, limited, buf)
	closeErr := f.Close()
	if copyErr != nil {
		_ = os.Remove(tmpPath)
		return "", 0, copyErr
	}
	if closeErr != nil {
		_ = os.Remove(tmpPath)
		return "", 0, closeErr
	}
	if written <= 0 {
		_ = os.Remove(tmpPath)
		return "", 0, fmt.Errorf("文件内容为空")
	}
	if written > maxBytes {
		_ = os.Remove(tmpPath)
		return "", 0, fmt.Errorf("超过大小限制（最大 %s）", formatBytes(maxBytes))
	}

	if validateImage {
		if err := validateUploadedPhoto(tmpPath); err != nil {
			_ = os.Remove(tmpPath)
			return "", 0, err
		}
	}

	finalName := uniqueFileName(targetDir, cleanName, ext)
	finalPath := filepath.Join(targetDir, finalName)
	if err := os.Rename(tmpPath, finalPath); err != nil {
		_ = os.Remove(tmpPath)
		return "", 0, err
	}
	return finalName, written, nil
}

func validateUploadedPhoto(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	cfg, _, err := image.DecodeConfig(f)
	if err != nil {
		return fmt.Errorf("无效的图片文件（仅支持 JPG/PNG）")
	}
	if cfg.Width <= 0 || cfg.Height <= 0 {
		return fmt.Errorf("图片尺寸异常")
	}
	if cfg.Width > maxPhotoEdge || cfg.Height > maxPhotoEdge || int64(cfg.Width)*int64(cfg.Height) > maxPhotoPixels {
		return fmt.Errorf("图片像素过大（%dx%d），请压缩后再传", cfg.Width, cfg.Height)
	}
	return nil
}

func uniqueFileName(dir, name, ext string) string {
	if _, err := os.Stat(filepath.Join(dir, name)); os.IsNotExist(err) {
		return name
	}
	stem := strings.TrimSuffix(name, filepath.Ext(name))
	for i := 1; i < 1000; i++ {
		cand := fmt.Sprintf("%s (%d)%s", stem, i, ext)
		if _, err := os.Stat(filepath.Join(dir, cand)); os.IsNotExist(err) {
			return cand
		}
	}
	return fmt.Sprintf("%s_%d%s", stem, time.Now().Unix(), ext)
}

func listDirFiles(dir string, allowedExts map[string]bool) []FileEntry {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []FileEntry
	for _, ent := range entries {
		if ent.IsDir() {
			continue
		}
		name := ent.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		ext := strings.ToLower(filepath.Ext(name))
		if !allowedExts[ext] {
			continue
		}
		info, err := ent.Info()
		if err != nil {
			continue
		}
		out = append(out, FileEntry{
			Name:    name,
			SizeStr: formatBytes(info.Size()),
			ModTime: info.ModTime(),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].ModTime.After(out[j].ModTime)
	})
	if len(out) > 60 {
		out = out[:60]
	}
	return out
}

func formatBytes(n int64) string {
	switch {
	case n >= 1024*1024:
		return fmt.Sprintf("%.1f MB", float64(n)/(1024*1024))
	case n >= 1024:
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	default:
		return fmt.Sprintf("%d B", n)
	}
}

func shortenKindlePath(p string) string {
	p = strings.TrimPrefix(p, "/mnt/us/")
	if p == "" {
		return "/"
	}
	return p + "/"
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

var transferPageTmpl = template.Must(template.New("transfer").Parse(`<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>Kindle 无线快传</title>
<style>
body{font-family:-apple-system,BlinkMacSystemFont,"PingFang SC",sans-serif;max-width:520px;margin:20px auto;padding:0 16px 32px;color:#111;background:#f4f4f4}
.card{background:#fff;border-radius:16px;padding:18px;box-shadow:0 2px 12px rgba(0,0,0,.06);margin-bottom:14px}
h1{font-size:20px;margin:0 0 12px;display:flex;align-items:center;justify-content:space-between}
.sub{font-size:12px;color:#666;font-weight:normal}
.tabs{display:grid;grid-template-columns:1fr 1fr;gap:8px;margin-bottom:14px}
.tab{display:block;text-align:center;padding:11px 0;border-radius:10px;text-decoration:none;font-size:15px;font-weight:600;background:#efefef;color:#333}
.tab.active{background:#111;color:#fff}
.msg{background:#edf7ed;border:1px solid #b7dfb9;color:#1b5e20;padding:10px 12px;border-radius:10px;margin-bottom:12px;font-size:14px;word-break:break-all}
.err{background:#fdecea;border:1px solid #f5c2c0;color:#b71c1c;padding:10px 12px;border-radius:10px;margin-bottom:12px;font-size:14px;word-break:break-all}
.dir-row{display:flex;gap:8px;align-items:center;margin-bottom:10px}
.dir-row label{font-size:13px;color:#555;white-space:nowrap}
select{flex:1;padding:9px 10px;border:1px solid #ccc;border-radius:8px;font-size:14px;background:#fff;color:#111}
form.mkdir{display:flex;gap:8px;margin-bottom:12px}
form.mkdir input[type=text]{flex:1;padding:8px 10px;border:1px solid #ddd;border-radius:8px;font-size:14px}
button.sec{padding:8px 12px;border:none;border-radius:8px;background:#e9e9e9;color:#111;font-size:13px;font-weight:600;cursor:pointer;white-space:nowrap}
.drop{border:2px dashed #bbb;border-radius:12px;padding:22px 14px;text-align:center;background:#fafafa;margin-bottom:12px}
.drop p{margin:0 0 10px;font-size:14px;color:#444}
input[type=file]{width:100%;font-size:14px}
button.primary{width:100%;padding:12px;border:none;border-radius:10px;background:#111;color:#fff;font-size:15px;font-weight:600;cursor:pointer}
button.primary:disabled{background:#888}
button.del{padding:6px 10px;border:none;border-radius:8px;background:#efefef;color:#222;font-size:13px;cursor:pointer}
.prog{display:none;margin-top:10px;height:8px;background:#e5e5e5;border-radius:4px;overflow:hidden}
.prog-bar{height:100%;width:0%;background:#111;transition:width .15s}
.prog-txt{display:none;margin-top:6px;font-size:12px;color:#555;text-align:center}
ul{list-style:none;padding:0;margin:0}
li{display:flex;align-items:center;justify-content:space-between;padding:10px 0;border-bottom:1px solid #eee;gap:10px}
li:last-child{border-bottom:none}
.fname{font-size:14px;word-break:break-all;flex:1}
.fsize{font-size:12px;color:#777;white-space:nowrap}
.empty{color:#888;font-size:14px;text-align:center;padding:14px 0}
</style>
</head>
<body>
<div class="card">
  <h1><span>Kindle 无线快传</span><span class="sub">目标：{{.TargetLabel}}</span></h1>
  <div class="tabs">
    <a class="tab {{if .IsBooks}}active{{end}}" href="/?tab=books">传书到书架</a>
    <a class="tab {{if .IsPhotos}}active{{end}}" href="/?tab=photos">传图到屏保</a>
  </div>
  {{if .Msg}}<div class="msg">{{.Msg}}</div>{{end}}
  {{if .ErrMsg}}<div class="err">{{.ErrMsg}}</div>{{end}}
  <div class="dir-row">
    <label for="dirSel">目标目录</label>
    <select id="dirSel" onchange="window.location.href='/?tab={{.Mode}}&dir='+encodeURIComponent(this.value)">
      {{range .Dirs}}
      <option value="{{.Value}}" {{if .Selected}}selected{{end}}>{{.Label}}</option>
      {{end}}
    </select>
  </div>
  <form class="mkdir" method="post" action="/mkdir?tab={{.Mode}}">
    <input type="text" name="folder" placeholder="{{if .IsBooks}}新建书架子文件夹（可选）{{else}}新建屏保图片文件夹（可选）{{end}}" maxlength="40">
    <button class="sec" type="submit">新建</button>
  </form>
  <form id="upForm" method="post" action="/upload?tab={{.Mode}}&dir={{.SelectedDir}}" enctype="multipart/form-data">
    <div class="drop">
      {{if .IsBooks}}
      <p>支持 .azw3 / .mobi / .epub / .pdf / .txt 等（可多选，单本最大 200MB）</p>
      <input id="fileInput" type="file" name="files" multiple accept=".azw3,.mobi,.epub,.pdf,.txt,.kfx,.prc,.azw,.doc,.docx,.cbz">
      {{else}}
      <p>支持手机相册 JPG / PNG 屏保图（可多选，单张最大 15MB）</p>
      <input id="fileInput" type="file" name="files" multiple accept="image/jpeg,image/png,.jpg,.jpeg,.png">
      {{end}}
    </div>
    <button id="upBtn" class="primary" type="submit">{{if .IsBooks}}上传电子书到 Kindle{{else}}上传图片到屏保目录{{end}}</button>
    <div id="prog" class="prog"><div id="progBar" class="prog-bar"></div></div>
    <div id="progTxt" class="prog-txt"></div>
  </form>
</div>

<div class="card">
  <h1><span>{{if .IsBooks}}已有电子书（{{.FileCount}}）{{else}}已有屏保图片（{{.FileCount}}）{{end}}</span></h1>
  {{if .Files}}
  <ul>
    {{range .Files}}
    <li>
      <span class="fname">{{.Name}}</span>
      <span class="fsize">{{.SizeStr}}</span>
      {{if $.IsPhotos}}
      <form method="post" action="/delete?tab=photos&dir={{$.SelectedDir}}"><input type="hidden" name="name" value="{{.Name}}"><button class="del" type="submit">删除</button></form>
      {{end}}
    </li>
    {{end}}
  </ul>
  {{else}}
  <div class="empty">当前目录暂无文件</div>
  {{end}}
</div>

<script>
(function(){
  var form = document.getElementById('upForm');
  var input = document.getElementById('fileInput');
  var btn = document.getElementById('upBtn');
  var prog = document.getElementById('prog');
  var bar = document.getElementById('progBar');
  var txt = document.getElementById('progTxt');
  form.addEventListener('submit', function(e){
    if (!input.files || input.files.length === 0) return;
    e.preventDefault();
    var fd = new FormData();
    for (var i = 0; i < input.files.length; i++) fd.append('files', input.files[i]);
    var xhr = new XMLHttpRequest();
    xhr.open('POST', form.action, true);
    xhr.setRequestHeader('X-Requested-With', 'XMLHttpRequest');
    btn.disabled = true;
    prog.style.display = 'block';
    txt.style.display = 'block';
    xhr.upload.onprogress = function(ev){
      if (ev.lengthComputable) {
        var pct = Math.round(ev.loaded * 100 / ev.total);
        bar.style.width = pct + '%';
        txt.textContent = '正在传输 ' + pct + '% ...';
      }
    };
    xhr.onload = function(){
      try {
        var res = JSON.parse(xhr.responseText);
        var q = '/?tab={{.Mode}}';
        if (res.dir) q += '&dir=' + encodeURIComponent(res.dir);
        if (res.msg) q += '&msg=' + encodeURIComponent(res.msg);
        if (res.err) q += '&err=' + encodeURIComponent(res.err);
        window.location.href = q;
      } catch(_) {
        window.location.reload();
      }
    };
    xhr.onerror = function(){
      btn.disabled = false;
      txt.textContent = '传输中断，请检查 Wi-Fi 连接';
    };
    xhr.send(fd);
  });
})();
</script>
</body>
</html>`))
