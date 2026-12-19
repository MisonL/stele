package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"stele/internal/skill"
)

// skillEnv 把 skill 的三个落点指到临时目录，避免碰真实家目录。
func skillEnv(t *testing.T) (canonical, claude, codex string) {
	t.Helper()
	setup(t)
	root := t.TempDir()
	canonical = filepath.Join(root, ".agents", "skills", "stele")
	claude = filepath.Join(root, ".claude", "skills")
	codex = filepath.Join(root, ".codex", "skills")
	for _, d := range []string{claude, codex} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("STELE_SKILL_DIR", canonical)
	t.Setenv("STELE_CLAUDE_SKILLS", claude)
	t.Setenv("STELE_CODEX_SKILLS", codex)
	return canonical, claude, codex
}

func TestSkillInstallStatusUninstall(t *testing.T) {
	canonical, claude, _ := skillEnv(t)

	code, out, errOut := runCLI(t, "", "skill", "install", "--json")
	if code != 0 {
		t.Fatalf("install 退出码 %d，stderr=%s", code, errOut)
	}
	var res skill.Result
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("install --json 输出不是 JSON: %v\n%s", err, out)
	}
	if res.Action != "installed" {
		t.Fatalf("应报告 installed，实际 %s", res.Action)
	}
	got, err := os.ReadFile(filepath.Join(canonical, "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != skill.Content() {
		t.Fatal("装出来的 SKILL.md 与内嵌内容不一致")
	}
	if _, err := os.Lstat(filepath.Join(claude, "stele")); err != nil {
		t.Fatalf("claude 落点没建出来: %v", err)
	}

	code, out, _ = runCLI(t, "", "skill", "install")
	if code != 0 || !strings.Contains(out, "已是最新") {
		t.Fatalf("第二次安装应报已是最新：code=%d out=%q", code, out)
	}

	code, out, _ = runCLI(t, "", "skill", "status")
	if code != 0 || !strings.Contains(out, "内容与当前版本一致") {
		t.Fatalf("status 应报内容一致：code=%d out=%q", code, out)
	}

	code, out, _ = runCLI(t, "", "skill", "uninstall", "--json")
	if code != 0 {
		t.Fatalf("uninstall 退出码 %d: %s", code, out)
	}
	if _, err := os.Stat(filepath.Join(canonical, "SKILL.md")); !os.IsNotExist(err) {
		t.Fatal("uninstall 后 SKILL.md 还在")
	}
}

func TestSkillDryRunWritesNothing(t *testing.T) {
	canonical, claude, _ := skillEnv(t)
	code, out, errOut := runCLI(t, "", "skill", "install", "--dry-run")
	if code != 0 {
		t.Fatalf("dry-run 退出码 %d: %s", code, errOut)
	}
	if !strings.Contains(out, "将安装") {
		t.Fatalf("dry-run 应说明将要做的事：%q", out)
	}
	if _, err := os.Stat(filepath.Join(canonical, "SKILL.md")); !os.IsNotExist(err) {
		t.Fatal("dry-run 不该写文件")
	}
	if _, err := os.Lstat(filepath.Join(claude, "stele")); !os.IsNotExist(err) {
		t.Fatal("dry-run 不该建软链")
	}
}

func TestSkillUsageErrors(t *testing.T) {
	skillEnv(t)
	cases := [][]string{
		{"skill"},
		{"skill", "bogus"},
		{"skill", "status", "--dry-run"},
		{"skill", "install", "extra"},
	}
	for _, args := range cases {
		code, _, _ := runCLI(t, "", args...)
		if code != 2 {
			t.Fatalf("%v 应以用法错误退出 2，实际 %d", args, code)
		}
	}
}

func TestSkillStatusWhenMissing(t *testing.T) {
	skillEnv(t)
	code, out, _ := runCLI(t, "", "skill", "status", "--json")
	if code != 0 {
		t.Fatalf("status 退出码 %d", code)
	}
	var st skill.StatusResult
	if err := json.Unmarshal([]byte(out), &st); err != nil {
		t.Fatalf("status --json 不是 JSON: %v\n%s", err, out)
	}
	if st.Present {
		t.Fatal("未安装时不该报 present")
	}
}

// --json 的字段命名统一 snake_case：skill 曾用 dryRun，sync 用 dry_run。
func TestSkillJSONUsesSnakeCase(t *testing.T) {
	_, _, _ = skillEnv(t)
	code, out, errOut := runCLI(t, "", "skill", "install", "--dry-run", "--json")
	if code != 0 {
		t.Fatalf("skill install --dry-run --json 失败: %d %s", code, errOut)
	}
	var raw map[string]any
	if err := json.Unmarshal([]byte(out), &raw); err != nil {
		t.Fatalf("不是合法 JSON: %v\n%s", err, out)
	}
	if _, ok := raw["dry_run"]; !ok {
		t.Fatalf("JSON 应含 dry_run（snake_case）:\n%s", out)
	}
	if _, ok := raw["dryRun"]; ok {
		t.Fatalf("JSON 不应再出现 dryRun（已统一成 dry_run）:\n%s", out)
	}
}
