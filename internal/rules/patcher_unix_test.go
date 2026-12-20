//go:build unix

package rules

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// 备份位置是 FIFO 时不能挂死：类型检查必须早于 restoreFromBackup 的 ReadFile。
func TestApplyRejectsFIFOBackupWithoutHanging(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "AGENTS.md")
	if err := os.WriteFile(path, []byte(sampleDoc), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Apply(path, DefaultBlock(), false, false); err != nil {
		t.Fatalf("install 失败: %v", err)
	}
	backup := path + ".bak-stele"
	if err := os.Remove(backup); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(backup, 0o600); err != nil {
		t.Skipf("本机不能建 FIFO: %v", err)
	}
	for _, dryRun := range []bool{true, false} {
		done := make(chan error, 1)
		go func() {
			_, err := Apply(path, DefaultBlock(), true, dryRun)
			done <- err
		}()
		select {
		case err := <-done:
			if err == nil || !strings.Contains(err.Error(), "不是普通文件") {
				t.Fatalf("dryRun=%v 应报备份不是普通文件，实际: %v", dryRun, err)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("dryRun=%v 在 FIFO 备份上挂住了", dryRun)
		}
	}
}
