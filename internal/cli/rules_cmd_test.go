package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// rules 的 --json 要带 dry_run，且与真跑可区分；dsh 预算警告只走 stderr。
func TestRulesJSONReportsDryRunAndWarning(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "AGENTS.md")
	if err := os.WriteFile(path, []byte("# 全局\n\n## 一\n\n内容\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := runCLI(t, "", "rules", "install", "--agents-file", path, "--dry-run", "--json")
	if code != 0 {
		t.Fatalf("dry-run 失败: %d %s", code, errOut)
	}
	var res struct {
		Action  string `json:"action"`
		Changed bool   `json:"changed"`
		DryRun  bool   `json:"dry_run"`
		Warning string `json:"warning"`
	}
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("不是合法 JSON: %v\n%s", err, out)
	}
	if !res.DryRun || !res.Changed || res.Action != "inserted" {
		t.Fatalf("dry-run 的 JSON 形状不对: %+v", res)
	}
	// 真跑后 dry_run 是 false。
	code, out, _ = runCLI(t, "", "rules", "install", "--agents-file", path, "--json")
	if code != 0 {
		t.Fatalf("install 失败: %d", code)
	}
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatal(err)
	}
	if res.DryRun {
		t.Fatalf("真跑的 dry_run 应为 false: %+v", res)
	}

	// 大前言：规则段落到 65536 之后，警告走 stderr，stdout 仍是纯 JSON。
	big := strings.Repeat("前言内容\n", 20000) + "# 标题\n\n内容\n"
	path2 := filepath.Join(dir, "big.md")
	if err := os.WriteFile(path2, []byte(big), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errOut = runCLI(t, "", "rules", "install", "--agents-file", path2, "--json")
	if code != 0 {
		t.Fatalf("install 失败: %d %s", code, errOut)
	}
	if !strings.Contains(errOut, "65536") {
		t.Fatalf("预算警告应走 stderr: %q", errOut)
	}
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("stdout 应仍是纯 JSON: %v\n%s", err, out)
	}
	if !strings.Contains(res.Warning, "65536") {
		t.Fatalf("JSON 里也要有 warning: %+v", res)
	}
}
