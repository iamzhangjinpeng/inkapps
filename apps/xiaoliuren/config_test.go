package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestConfigStore(t *testing.T) {
	dir := t.TempDir()
	s := NewConfigStore(dir)
	if s.Orientation() != OrientPortrait {
		t.Fatalf("default orientation = %q", s.Orientation())
	}
	s.SetOrientation(OrientLandscape)
	if _, err := os.Stat(filepath.Join(dir, "config.json")); err != nil {
		t.Fatalf("config.json not written: %v", err)
	}
	s2 := NewConfigStore(dir)
	if s2.Orientation() != OrientLandscape {
		t.Fatalf("persisted orientation = %q", s2.Orientation())
	}
	s2.SetOrientation("bogus")
	if s2.Orientation() != OrientPortrait {
		t.Fatalf("bogus orientation fallback = %q", s2.Orientation())
	}
	// 空目录只使用内存配置，不落盘也不报错。
	s3 := NewConfigStore("")
	s3.SetOrientation(OrientLandscape)
	if s3.Orientation() != OrientLandscape {
		t.Fatal("memory-only store should keep orientation")
	}
}
