package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/iamzhangjinpeng/inkapps/pkg/lanhttp"
)

// ---------------------------------------------------------------------------
// Security & path helpers
// ---------------------------------------------------------------------------

func (ts *TransferServer) resolveSafePath(raw string, allowRoot bool) (string, string, error) {
	if strings.ContainsRune(raw, 0) {
		return "", "", fmt.Errorf("非法路径")
	}
	norm := strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/")
	for _, seg := range strings.Split(norm, "/") {
		if seg == ".." {
			return "", "", fmt.Errorf("禁止跨目录访问")
		}
	}
	cleaned := strings.Trim(path.Clean("/"+norm), "/")
	if cleaned == "" {
		if !allowRoot {
			return "", "", fmt.Errorf("不能操作根目录")
		}
		return "", ts.rootDir, nil
	}

	segs := strings.Split(cleaned, "/")
	for i, seg := range segs {
		if seg == "" || seg == "." || seg == ".." || strings.HasPrefix(seg, ".") {
			return "", "", fmt.Errorf("禁止访问隐藏或系统路径")
		}
		if strings.HasPrefix(strings.ToLower(seg), "zdroid") {
			return "", "", fmt.Errorf("受保护的系统目录禁止访问")
		}
		if i == 0 && ts.isHardBlockedTop(seg) {
			return "", "", fmt.Errorf("受保护的系统目录禁止访问")
		}
	}
	// Always protect inkapps/bin from any web access.
	if strings.EqualFold(segs[0], "inkapps") && len(segs) >= 2 && strings.EqualFold(segs[1], "bin") {
		return "", "", fmt.Errorf("程序二进制目录受保护")
	}

	abs := filepath.Join(ts.rootDir, filepath.FromSlash(cleaned))
	relCheck, err := filepath.Rel(ts.rootDir, abs)
	if err != nil || strings.HasPrefix(relCheck, "..") {
		return "", "", fmt.Errorf("路径越界")
	}
	// Symlink containment check for POSIX filesystems (harmless no-op on Kindle VFAT).
	if err := ensureWithinRootReal(ts.rootDir, abs); err != nil {
		return "", "", err
	}
	return cleaned, abs, nil
}

func ensureWithinRootReal(rootDir, targetAbs string) error {
	realRoot, err := filepath.EvalSymlinks(rootDir)
	if err != nil {
		realRoot = filepath.Clean(rootDir)
	}
	probe := targetAbs
	for {
		realProbe, err := filepath.EvalSymlinks(probe)
		if err == nil {
			rel, rerr := filepath.Rel(realRoot, realProbe)
			if rerr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				return fmt.Errorf("禁止访问越界符号链接")
			}
			return nil
		}
		parent := filepath.Dir(probe)
		if parent == probe {
			return nil
		}
		probe = parent
	}
}

// sameOriginBrowserRequest reports whether a request targets our advertised host and (when
// driven by a browser) comes from our own web UI.
func (ts *TransferServer) sameOriginBrowserRequest(r *http.Request) bool {
	return lanhttp.SameOrigin(r, ts.host)
}

func (ts *TransferServer) requireSameOrigin(w http.ResponseWriter, r *http.Request) bool {
	if !ts.sameOriginBrowserRequest(r) {
		writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "拒绝跨站请求"})
		return false
	}
	return true
}

func (ts *TransferServer) resolveSafeSubdir(baseRel, subRel string) (string, string, error) {
	parts := strings.Split(strings.Trim(subRel, "/"), "/")
	curRel := baseRel
	for _, p := range parts {
		if p == ".." {
			return "", "", fmt.Errorf("禁止跨目录上传")
		}
		cleanP := sanitizeFolderName(p)
		if cleanP == "" {
			continue
		}
		if curRel == "" {
			curRel = cleanP
		} else {
			curRel = curRel + "/" + cleanP
		}
	}
	return ts.resolveSafePath(curRel, true)
}

func (ts *TransferServer) ensureSafeSubdir(baseRel, subRel string) (string, string, error) {
	rel, abs, err := ts.resolveSafeSubdir(baseRel, subRel)
	if err != nil {
		return "", "", err
	}
	if err := os.MkdirAll(abs, 0755); err != nil {
		return "", "", err
	}
	return rel, abs, nil
}

func (ts *TransferServer) isHardBlockedTop(top string) bool {
	low := strings.ToLower(top)
	if strings.HasPrefix(low, "zdroid") {
		return true
	}
	return hardBlockedTopDirs[low]
}

func (ts *TransferServer) isHardBlocked(rel, name string, isDir bool) bool {
	if strings.HasPrefix(name, ".") || strings.HasSuffix(strings.ToLower(name), ".inktmp") {
		return true
	}
	segs := strings.Split(rel, "/")
	for _, seg := range segs {
		if strings.HasPrefix(strings.ToLower(seg), "zdroid") {
			return true
		}
	}
	if len(segs) > 0 && ts.isHardBlockedTop(segs[0]) {
		return true
	}
	if len(segs) >= 2 && strings.EqualFold(segs[0], "inkapps") && strings.EqualFold(segs[1], "bin") {
		return true
	}
	return false
}

func (ts *TransferServer) isSafeHidden(rel, name string, isDir bool) bool {
	low := strings.ToLower(name)
	if isDir {
		if strings.HasSuffix(low, ".sdr") {
			return true
		}
		if !strings.Contains(rel, "/") && safeHiddenTopDirs[low] {
			return true
		}
		return false
	}
	if strings.HasSuffix(low, ".sh") || low == "spidercat.azw3" || low == "jailbroken.txt" {
		return true
	}
	cat := classifyFile(name)
	return cat != "book" && cat != "image"
}

func (ts *TransferServer) canMutatePath(rel, name string, isDir bool) bool {
	if rel == "" {
		return false
	}
	low := strings.ToLower(name)
	if !isDir {
		if strings.HasSuffix(low, ".sh") || low == "spidercat.azw3" || low == "jailbroken.txt" {
			return false
		}
		return true
	}
	// Never allow deleting/renaming top-level shortcut dirs, configured books/photos roots, or their ancestors.
	relLow := strings.ToLower(rel)
	booksLow := strings.ToLower(ts.booksRel)
	photosLow := strings.ToLower(ts.photosRel)
	if relLow == booksLow || relLow == photosLow ||
		strings.HasPrefix(booksLow, relLow+"/") || strings.HasPrefix(photosLow, relLow+"/") {
		return false
	}
	if !strings.Contains(rel, "/") && protectedShortcutDirs[low] {
		return false
	}
	return true
}

func dirContainsProtectedFiles(dir string) bool {
	found := false
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if found {
			return filepath.SkipAll
		}
		if err != nil {
			found = true
			return filepath.SkipAll
		}
		low := strings.ToLower(d.Name())
		if strings.HasPrefix(low, "zdroid") ||
			(!d.IsDir() && (strings.HasSuffix(low, ".sh") || low == "spidercat.azw3" || low == "jailbroken.txt")) {
			found = true
			return filepath.SkipAll
		}
		return nil
	})
	return found
}

func classifyFile(name string) string {
	ext := strings.ToLower(filepath.Ext(name))
	if bookExts[ext] {
		return "book"
	}
	if imageExts[ext] {
		return "image"
	}
	if textExts[ext] {
		return "text"
	}
	return "other"
}

func classifyPath(name string, isDir bool) string {
	if isDir {
		return "folder"
	}
	return classifyFile(name)
}

func buildBreadcrumbs(rel string) []Breadcrumb {
	out := []Breadcrumb{{Name: "根目录", Path: ""}}
	if rel == "" {
		return out
	}
	parts := strings.Split(rel, "/")
	cur := ""
	for _, p := range parts {
		if cur == "" {
			cur = p
		} else {
			cur += "/" + p
		}
		out = append(out, Breadcrumb{Name: p, Path: cur})
	}
	return out
}

func queryDiskInfo(dir string) DiskInfo {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return DiskInfo{}
	}
	bsize := uint64(st.Bsize)
	total := st.Blocks * bsize
	free := st.Bavail * bsize
	var used uint64
	if total >= free {
		used = total - free
	}
	return DiskInfo{Total: total, Free: free, Used: used}
}

func sanitizeUploadFilename(raw string) string {
	raw = strings.ReplaceAll(raw, "\\", "/")
	base := path.Base(strings.TrimSpace(raw))
	if base == "" || base == "." || base == "/" || base == ".." {
		return ""
	}
	var b strings.Builder
	for _, r := range base {
		if r < 0x20 || r == 0x7f || strings.ContainsRune(`/:*?"<>|`, r) {
			b.WriteRune('_')
		} else {
			b.WriteRune(r)
		}
	}
	s := strings.TrimSpace(b.String())
	s = strings.TrimLeft(s, ".")
	s = strings.TrimRight(s, " .")
	if s == "" || s == "." || s == ".." {
		return ""
	}
	ext := filepath.Ext(s)
	if len(ext) > 16 || strings.Contains(ext, " ") {
		ext = ""
	}
	stem := strings.TrimSuffix(s, ext)
	if r := []rune(stem); len(r) > 60 {
		stem = string(r[:60])
	}
	stem = strings.TrimRight(stem, " .")
	if stem == "" {
		stem = "file"
	}
	return stem + ext
}

func sanitizeFolderName(raw string) string {
	raw = strings.TrimSpace(strings.ReplaceAll(raw, "\\", "/"))
	if strings.Contains(raw, "/") || raw == "" || raw == "." || raw == ".." {
		return ""
	}
	var b strings.Builder
	for _, r := range raw {
		if r < 0x20 || r == 0x7f || strings.ContainsRune(`/:*?"<>|`, r) {
			b.WriteRune('_')
		} else {
			b.WriteRune(r)
		}
	}
	s := strings.TrimSpace(b.String())
	s = strings.TrimLeft(s, ".")
	s = strings.TrimRight(s, " .")
	if s == "" || s == "." || s == ".." {
		return ""
	}
	if rs := []rune(s); len(rs) > 40 {
		s = strings.TrimRight(string(rs[:40]), " .")
	}
	return s
}

func uniqueFileName(dir, name string) string {
	if _, err := os.Stat(filepath.Join(dir, name)); os.IsNotExist(err) {
		return name
	}
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for i := 1; i < 1000; i++ {
		cand := fmt.Sprintf("%s (%d)%s", stem, i, ext)
		if _, err := os.Stat(filepath.Join(dir, cand)); os.IsNotExist(err) {
			return cand
		}
	}
	return fmt.Sprintf("%s_%d%s", stem, time.Now().Unix(), ext)
}

func shortenKindlePath(p string) string {
	s := strings.TrimPrefix(filepath.Clean(p), "/mnt/us")
	if s == "" {
		return "/"
	}
	return s
}

func formatBytes(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.0f KB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
