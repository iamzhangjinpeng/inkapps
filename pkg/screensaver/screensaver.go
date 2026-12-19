package screensaver

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	// Shared runtime coordination files in /tmp (cleared automatically on Kindle reboot).
	PIDFile          = "/tmp/inkapps-ss.pid"
	OwnerFile        = "/tmp/inkapps-ss.owner"
	BlanketStateFile = "/tmp/inkapps-ss.blanket"
	HandoffMarker    = "/tmp/inkapps-ss.handoff"
)

// OwnerInfo records which inkapps screensaver currently owns the system lockscreen.
type OwnerInfo struct {
	App  string `json:"app"`
	Name string `json:"name"`
	PID  int    `json:"pid"`
}

// Status describes the current system lockscreen takeover state.
type Status struct {
	Active           bool
	OwnerApp         string
	OwnerName        string
	PID              int
	BinaryUpdated    bool
	ExternalConflict bool
	BlanketModules   string
}

// IsOwnedBy reports whether the given inkapps appID currently owns the lockscreen.
func (s Status) IsOwnedBy(appID string) bool {
	return s.Active && s.OwnerApp == appID
}

// IsCurrentOwner reports whether appID owns the lockscreen and is already running the latest staged binary.
func (s Status) IsCurrentOwner(appID string) bool {
	return s.IsOwnedBy(appID) && !s.BinaryUpdated
}

// SummaryZH returns a concise Chinese status line suitable for e-ink settings panels.
func (s Status) SummaryZH(selfAppID string) string {
	if s.Active {
		if s.OwnerApp == selfAppID {
			return "当前状态：已接管系统锁屏"
		}
		name := s.OwnerName
		if name == "" {
			name = s.OwnerApp
		}
		return fmt.Sprintf("当前由「%s」接管（开启将自动切换）", name)
	}
	if s.ExternalConflict {
		return "检测到其他第三方屏保运行中，请先关闭它"
	}
	return "当前状态：未开启（使用 Kindle 原生屏保）"
}

func readOwnerFile() (OwnerInfo, error) {
	var info OwnerInfo
	b, err := os.ReadFile(OwnerFile)
	if err != nil {
		return info, err
	}
	if err := json.Unmarshal(b, &info); err != nil {
		return info, err
	}
	return info, nil
}

func writeOwnerFile(info OwnerInfo) error {
	b, err := json.Marshal(info)
	if err != nil {
		return err
	}
	return atomicWriteFile(OwnerFile, b, 0644)
}

func atomicWriteFile(path string, data []byte, perm os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, perm); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// mergeBlanketState combines the state recorded in an existing BlanketStateFile with the
// stock renderer modules that are still loaded right now. A non-trivial saved record always
// wins: after a daemon crash the stock modules are already unloaded, so blanket no longer
// lists them and re-capturing from the live module list would overwrite the record with
// "none", leaving the stock screensaver permanently unrestorable.
func mergeBlanketState(saved string, unloaded []string) string {
	saved = strings.TrimSpace(saved)
	if saved != "" && saved != "none" {
		return saved
	}
	if len(unloaded) > 0 {
		return strings.Join(unloaded, " ")
	}
	return "none"
}

func normalizeModules(raw string) []string {
	fields := strings.Fields(raw)
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		if f != "" {
			out = append(out, f)
		}
	}
	return out
}
