package fsutil

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAtomicWriteFileAndJSON(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "sub", "data.json")
	type payload struct {
		Name string `json:"name"`
		N    int    `json:"n"`
	}
	if err := AtomicWriteJSON(p, payload{Name: "inkapps", N: 42}, 0600); err != nil {
		t.Fatalf("AtomicWriteJSON failed: %v", err)
	}
	info, err := os.Stat(p)
	if err != nil {
		t.Fatalf("stat failed: %v", err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("expected perm 0600, got %o", info.Mode().Perm())
	}
	// Verify no temp files left behind
	entries, _ := os.ReadDir(filepath.Dir(p))
	if len(entries) != 1 || entries[0].Name() != "data.json" {
		t.Fatalf("unexpected files in dir: %v", entries)
	}
}

func TestCleanupStaleTmpFilesPreservesFresh(t *testing.T) {
	dir := t.TempDir()
	fresh := filepath.Join(dir, "active.tmp")
	stale := filepath.Join(dir, "old.tmp")
	keep := filepath.Join(dir, "keep.jpg")
	for _, p := range []string{fresh, stale, keep} {
		if err := os.WriteFile(p, []byte("x"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	oldTime := time.Now().Add(-10 * time.Minute)
	if err := os.Chtimes(stale, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}

	CleanupStaleTmpFiles(dir, 5*time.Minute)

	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("expected stale tmp to be removed")
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Fatalf("expected fresh tmp to be preserved: %v", err)
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatalf("expected non-tmp file to be preserved: %v", err)
	}
}

func TestWithLock(t *testing.T) {
	called := false
	err := WithLock("test-lock-unit", func() error {
		called = true
		return nil
	})
	if err != nil || !called {
		t.Fatalf("WithLock failed: err=%v called=%v", err, called)
	}
}
