package fsutil

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// AtomicWriteFile writes data atomically to path using a temp file in the same directory,
// syncing file contents before rename so FAT32 (/mnt/us) survives sudden power loss.
// On FAT32/vfat filesystems where POSIX chmod is unsupported, chmod errors are safely ignored.
func AtomicWriteFile(path string, data []byte, perm os.FileMode) error {
	if path == "" {
		return nil
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	cleanup := func() {
		_ = f.Close()
		_ = os.Remove(tmp)
	}
	if _, err := f.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := f.Sync(); err != nil && !isIgnorableSyncErr(err) {
		cleanup()
		return err
	}
	// os.CreateTemp already creates files with mode 0600; only call Chmod when a different mode is requested.
	if perm != 0 && perm.Perm() != 0600 {
		if err := f.Chmod(perm); err != nil && !isIgnorableChmodErr(err) {
			cleanup()
			return err
		}
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// AtomicWriteJSON marshals v as indented JSON and writes it atomically via AtomicWriteFile.
func AtomicWriteJSON(path string, v any, perm os.FileMode) error {
	if path == "" {
		return nil
	}
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return AtomicWriteFile(path, raw, perm)
}

func isIgnorableChmodErr(err error) bool {
	return errors.Is(err, syscall.EPERM) ||
		errors.Is(err, syscall.ENOTSUP) ||
		errors.Is(err, syscall.EOPNOTSUPP) ||
		errors.Is(err, syscall.ENOSYS) ||
		errors.Is(err, syscall.EINVAL)
}

func isIgnorableSyncErr(err error) bool {
	return errors.Is(err, syscall.EINVAL) || errors.Is(err, syscall.ENOSYS)
}

// WithLock serializes cross-process read-modify-write transactions using an exclusive flock
// in /tmp (avoiding FAT32 /mnt/us lockfile quirks and clutter).
func WithLock(lockName string, fn func() error) error {
	if lockName == "" {
		return fn()
	}
	safe := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			return r
		}
		return '_'
	}, lockName)
	lockPath := filepath.Join(os.TempDir(), "inkapps-"+safe+".lock")
	var lockFile *os.File
	if f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0600); err == nil {
		if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err == nil {
			lockFile = f
		} else {
			_ = f.Close()
			// Fail-open keeps the app functional if /tmp is abnormal; log so the degraded
			// cross-process serialization is observable instead of silent.
			fmt.Fprintf(os.Stderr, "fsutil: flock %s failed (%v); proceeding without lock\n", lockPath, err)
		}
	} else {
		fmt.Fprintf(os.Stderr, "fsutil: open lock %s failed (%v); proceeding without lock\n", lockPath, err)
	}
	defer func() {
		if lockFile != nil {
			_ = syscall.Flock(int(lockFile.Fd()), syscall.LOCK_UN)
			_ = lockFile.Close()
		}
	}()
	return fn()
}

// CleanupStaleTmpFiles removes leftover *.tmp files in dir older than maxAge so active
// atomic writes from concurrent UI/daemon processes are never unlinked mid-flight.
func CleanupStaleTmpFiles(dir string, maxAge time.Duration) {
	if dir == "" {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-maxAge)
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".tmp") {
			continue
		}
		info, err := ent.Info()
		if err != nil {
			continue
		}
		if maxAge <= 0 || info.ModTime().Before(cutoff) {
			_ = os.Remove(filepath.Join(dir, ent.Name()))
		}
	}
}
