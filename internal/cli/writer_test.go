package cli

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

// failWriter 模拟一个写不出去的目标（磁盘/配额满、写目标只读等）。
type failWriter struct{ err error }

func (f failWriter) Write(p []byte) (int, error) { return 0, f.err }

// 写失败必须带退出码 3，且错误要说到 stderr 上。
func TestOutputFailureReturnsExitIOError(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("STELE_HOME", dir)

	var errBuf bytes.Buffer
	code := run([]string{"ls"}, failWriter{errors.New("no space left on device")}, &errBuf, strings.NewReader(""))
	if code != ExitIOError {
		t.Fatalf("写失败应返回 %d，实际 %d", ExitIOError, code)
	}
	if !strings.Contains(errBuf.String(), "输出失败") {
		t.Fatalf("stderr 应说明输出失败: %q", errBuf.String())
	}
}

// 命令本身已经失败时，保留原退出码，不要被写错误覆盖成 3。
func TestOutputFailureKeepsOriginalCode(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("STELE_HOME", dir)

	var errBuf bytes.Buffer
	code := run([]string{"cat", "不存在的记忆"}, failWriter{errors.New("broken")}, &errBuf, strings.NewReader(""))
	if code != ExitFailure {
		t.Fatalf("本身失败的命令应保留 1，实际 %d", code)
	}
}

// 正常写入不该误报。
func TestOutputSuccessReturnsZero(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("STELE_HOME", dir)

	var out, errBuf bytes.Buffer
	if code := run([]string{"ls"}, &out, &errBuf, strings.NewReader("")); code != ExitOK {
		t.Fatalf("正常输出应返回 0，实际 %d（stderr: %s）", code, errBuf.String())
	}
}
