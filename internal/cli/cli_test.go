package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"stele/internal/rules"
	"stele/internal/store"
	"stele/internal/version"
)

func runCLI(t *testing.T, stdin string, args ...string) (int, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := run(args, &out, &errOut, strings.NewReader(stdin))
	return code, out.String(), errOut.String()
}

// setup 准备独立的 STELE_HOME、工作目录（默认非 git 仓库），并把进程切过去。
func setup(t *testing.T) (string, string) {
	t.Helper()
	home := t.TempDir()
	work := t.TempDir()
	t.Setenv("STELE_HOME", home)
	t.Chdir(work)
	return home, work
}

func setupRepo(t *testing.T) (string, string) {
	t.Helper()
	home, work := setup(t)
	gitDir := filepath.Join(work, ".git")
	if err := os.MkdirAll(gitDir, 0o700); err != nil {
		t.Fatal(err)
	}
	cfg := "[remote \"origin\"]\n\turl = git@github.com:example/demo.git\n"
	if err := os.WriteFile(filepath.Join(gitDir, "config"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	return home, work
}

func decodeArray(t *testing.T, raw string) []map[string]any {
	t.Helper()
	var payload []map[string]any
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		t.Fatalf("JSON 数组解析失败: %v\n%s", err, raw)
	}
	return payload
}

// add → ls → cat → edit → rm 的完整往返。
func TestAddCatEditRemoveRoundTrip(t *testing.T) {
	setup(t)

	code, out, errOut := runCLI(t, "", "add", "--scope", "global", "--title", "发版审批", "--when", "涉及生产发布时触发", "发版前找小周审批。")
	if code != 0 {
		t.Fatalf("add 退出码 = %d, stderr=%s", code, errOut)
	}
	if !strings.Contains(out, "发版审批") {
		t.Fatalf("add 应回显 id:\n%s", out)
	}

	code, out, _ = runCLI(t, "", "ls", "--scope", "global")
	if code != 0 {
		t.Fatalf("ls 退出码 = %d", code)
	}
	if !strings.Contains(out, "发版审批") || !strings.Contains(out, "涉及生产发布时触发") {
		t.Fatalf("ls 应列出标题与触发条件:\n%s", out)
	}

	// ls 打印的是去后缀 id，cat 必须能直接用。
	code, out, errOut = runCLI(t, "", "cat", "--scope", "global", "发版审批")
	if code != 0 {
		t.Fatalf("cat 退出码 = %d, stderr=%s", code, errOut)
	}
	if !strings.Contains(out, "发版前找小周审批") || !strings.Contains(out, "etag: ") {
		t.Fatalf("cat 应给出正文与 etag:\n%s", out)
	}

	_, out, _ = runCLI(t, "", "cat", "--scope", "global", "发版审批", "--json")
	entries := decodeArray(t, out)
	if len(entries) != 1 {
		t.Fatalf("cat --json 应返回一条: %s", out)
	}
	etag := entries[0]["etag"].(string)

	// 只改正文
	if code, _, errOut := runCLI(t, "", "edit", "发版审批", "--scope", "global", "--etag", etag, "改为走 CI 自动审批。"); code != 0 {
		t.Fatalf("edit 正文失败: %s", errOut)
	}
	_, out, _ = runCLI(t, "", "cat", "--scope", "global", "发版审批", "--json")
	entries = decodeArray(t, out)
	if !strings.Contains(entries[0]["body"].(string), "CI 自动审批") {
		t.Fatalf("正文没更新: %v", entries[0]["body"])
	}
	if entries[0]["when"] != "涉及生产发布时触发" {
		t.Fatalf("只改正文时 when 应保留: %v", entries[0]["when"])
	}
	etag = entries[0]["etag"].(string)

	// 只改 when
	if code, _, errOut := runCLI(t, "", "edit", "发版审批", "--scope", "global", "--etag", etag, "--when", "上线交接时触发"); code != 0 {
		t.Fatalf("edit when 失败: %s", errOut)
	}
	_, out, _ = runCLI(t, "", "cat", "--scope", "global", "发版审批", "--json")
	entries = decodeArray(t, out)
	if entries[0]["when"] != "上线交接时触发" {
		t.Fatalf("when 没更新: %v", entries[0]["when"])
	}
	if !strings.Contains(entries[0]["body"].(string), "CI 自动审批") {
		t.Fatal("只改 when 时正文应保留")
	}
	etag = entries[0]["etag"].(string)

	// 改标题会重命名文件
	if code, _, errOut := runCLI(t, "", "edit", "发版审批", "--scope", "global", "--etag", etag, "--title", "审批流程"); code != 0 {
		t.Fatalf("edit title 失败: %s", errOut)
	}
	if _, err := os.Stat(filepath.Join(os.Getenv("STELE_HOME"), "global", "发版审批.md")); !os.IsNotExist(err) {
		t.Fatal("改标题后旧文件应消失")
	}
	_, out, _ = runCLI(t, "", "ls", "--scope", "global")
	if !strings.Contains(out, "审批流程") || strings.Contains(out, "发版审批") {
		t.Fatalf("ls 应只剩新标题:\n%s", out)
	}

	// 删除需要 etag
	_, out, _ = runCLI(t, "", "cat", "--scope", "global", "审批流程", "--json")
	etag = decodeArray(t, out)[0]["etag"].(string)
	if code, _, _ := runCLI(t, "", "rm", "审批流程", "--scope", "global", "--etag", "deadbeef0000"); code != 1 {
		t.Fatalf("错 etag 删除应失败，code=%d", code)
	}
	if code, _, errOut := runCLI(t, "", "rm", "审批流程", "--scope", "global", "--etag", etag); code != 0 {
		t.Fatalf("rm 失败: %s", errOut)
	}
	_, out, _ = runCLI(t, "", "ls", "--scope", "global")
	if strings.Contains(out, "审批流程") {
		t.Fatalf("删除后仍在列表里:\n%s", out)
	}
}

func TestAddRejectsDuplicateAndSuggestsEdit(t *testing.T) {
	setup(t)
	if code, _, _ := runCLI(t, "", "add", "--scope", "global", "--title", "同名", "--when", "同名测试", "第一版"); code != 0 {
		t.Fatal("首次 add 应成功")
	}
	code, _, errOut := runCLI(t, "", "add", "--scope", "global", "--title", "同名", "--when", "同名测试", "第二版")
	if code != 1 {
		t.Fatalf("同名 add 应失败，code=%d", code)
	}
	if !strings.Contains(errOut, "已存在") || !strings.Contains(errOut, "etag") {
		t.Fatalf("错误信息应指出已有文件与 etag: %s", errOut)
	}
}

func TestAddStdinAndFind(t *testing.T) {
	setup(t)
	body := "第一行结论。\n\n第二段有 deploy_pipeline 这个标识符。\n"
	code, _, errOut := runCLI(t, body, "add", "--scope", "global", "--title", "部署约定", "--when", "改流水线前", "--stdin")
	if code != 0 {
		t.Fatalf("stdin 写入失败: %s", errOut)
	}
	_, out, _ := runCLI(t, "", "cat", "--scope", "global", "部署约定", "--json")
	entries := decodeArray(t, out)
	if !strings.Contains(entries[0]["body"].(string), "第二段有") {
		t.Fatalf("多行正文被压平了: %v", entries[0]["body"])
	}

	// 中文关键词
	code, out, _ = runCLI(t, "", "find", "部署", "--scope", "global")
	if code != 0 || !strings.Contains(out, "部署约定") {
		t.Fatalf("中文检索失败: code=%d\n%s", code, out)
	}
	// 代码标识符
	code, out, _ = runCLI(t, "", "find", "deploy_pipeline", "--scope", "global")
	if code != 0 || !strings.Contains(out, "部署约定") {
		t.Fatalf("标识符检索失败: code=%d\n%s", code, out)
	}
	// 不存在的关键词不应返回任何条目
	_, out, _ = runCLI(t, "", "find", "完全不相干的词", "--scope", "global")
	if strings.Contains(out, "部署约定") {
		t.Fatalf("无命中时不应列出条目:\n%s", out)
	}
}

func TestProjectScopeRequiresRepo(t *testing.T) {
	_, _ = setup(t)

	code, _, errOut := runCLI(t, "", "ls", "--scope", "project")
	if code != 1 || !strings.Contains(errOut, "--scope global") || !strings.Contains(errOut, "git init") {
		t.Fatalf("非仓库应给出可操作提示: code=%d stderr=%s", code, errOut)
	}
	code, _, errOut = runCLI(t, "", "add", "--title", "x", "--when", "非仓库场景", "正文")
	if code != 1 || !strings.Contains(errOut, "--scope global") {
		t.Fatalf("默认 project 作用域应失败: code=%d stderr=%s", code, errOut)
	}

	// 无参数 stele 在非仓库里只输出 global，并附可用动作。
	code, out, _ := runCLI(t, "")
	if code != 0 {
		t.Fatalf("stele 无参数退出码 = %d", code)
	}
	if !strings.Contains(out, filepath.Join(os.Getenv("STELE_HOME"), "global")) {
		t.Fatalf("缺少 global 作用域头部:\n%s", out)
	}
	if !strings.Contains(out, "stele add") || !strings.Contains(out, "--dry-run") {
		t.Fatalf("无参数应附可用动作提示（含 --dry-run）:\n%s", out)
	}
}

// 仓库内 project 作用域可用，目录名形如 <slug>-<10 位 hash>。
func TestProjectScopeInRepo(t *testing.T) {
	setupRepo(t)
	code, _, errOut := runCLI(t, "", "add", "--title", "项目约定", "--when", "改接口前", "对齐 JSON 字段。")
	if code != 0 {
		t.Fatalf("仓库内 add 失败: %s", errOut)
	}
	_, out, _ := runCLI(t, "", "ls", "--json")
	payload := decodeArray(t, out)
	if len(payload) != 1 {
		t.Fatalf("ls --json 应返回一个作用域: %s", out)
	}
	dir := payload[0]["dir"].(string)
	if ok, _ := regexp.MatchString(`[/\\][0-9A-Za-z-]+-[0-9a-f]{10}$`, dir); !ok {
		t.Fatalf("project 目录应为 <slug>-<10 位 hash>: %s", dir)
	}
	if payload[0]["scope"] != "project" {
		t.Fatalf("作用域应为 project: %v", payload[0]["scope"])
	}
}

func TestLsLimitPerScope(t *testing.T) {
	setupRepo(t)
	for i := 1; i <= 3; i++ {
		if code, _, errOut := runCLI(t, "", "add", "--title", fmt.Sprintf("项目%d", i), "--when", "测试", "正文"); code != 0 {
			t.Fatalf("add project 失败: %d %s", code, errOut)
		}
		if code, _, errOut := runCLI(t, "", "add", "--scope", "global", "--title", fmt.Sprintf("全局%d", i), "--when", "测试", "正文"); code != 0 {
			t.Fatalf("add global 失败: %d %s", code, errOut)
		}
	}

	// 默认仍返回全部；没有截断提示。
	code, out, errOut := runCLI(t, "", "ls", "--scope", "all", "--json")
	if code != 0 {
		t.Fatalf("默认 ls 失败: %d %s", code, errOut)
	}
	if got := len(decodeArray(t, out)); got != 6 {
		t.Fatalf("默认 ls 应有 6 条，实际 %d", got)
	}
	if strings.Contains(errOut, "未显示") {
		t.Fatalf("未限流不该提示截断: %q", errOut)
	}

	// --limit 按作用域分别限制，两个作用域各 2 条，并分别说明隐藏数。
	code, out, errOut = runCLI(t, "", "ls", "--scope", "all", "--limit", "2", "--json")
	if code != 0 {
		t.Fatalf("ls --limit 失败: %d %s", code, errOut)
	}
	payload := decodeArray(t, out)
	if len(payload) != 4 {
		t.Fatalf("每个作用域限 2 条应得到 4 条，实际 %d", len(payload))
	}
	counts := map[string]int{}
	for _, item := range payload {
		counts[item["scope"].(string)]++
	}
	if counts["project"] != 2 || counts["global"] != 2 {
		t.Fatalf("作用域分配不对: %v", counts)
	}
	for _, want := range []string{"project 还有 1 条未显示", "global 还有 1 条未显示"} {
		if !strings.Contains(errOut, want) {
			t.Fatalf("stderr 缺少 %q: %q", want, errOut)
		}
	}

	// 指定单个作用域时只限制该作用域；未截断时不提示。
	code, out, errOut = runCLI(t, "", "ls", "--scope", "global", "--limit=2", "--json")
	if code != 0 || len(decodeArray(t, out)) != 2 {
		t.Fatalf("global 限 2 失败: code=%d out=%s err=%s", code, out, errOut)
	}
	if !strings.Contains(errOut, "global 还有 1 条未显示") || strings.Contains(errOut, "project 还有") {
		t.Fatalf("只该提示 global: %q", errOut)
	}
	code, out, errOut = runCLI(t, "", "ls", "--scope", "global", "--limit", "10", "--json")
	if code != 0 || len(decodeArray(t, out)) != 3 || strings.Contains(errOut, "未显示") {
		t.Fatalf("limit 足够时不该截断: code=%d out=%s err=%s", code, out, errOut)
	}
	// 精确边界 limit == count 不截断。
	code, out, errOut = runCLI(t, "", "ls", "--scope", "global", "--limit", "3", "--json")
	if code != 0 || len(decodeArray(t, out)) != 3 || strings.Contains(errOut, "未显示") {
		t.Fatalf("limit 等于条目数时不该截断: code=%d out=%s err=%s", code, out, errOut)
	}
	// 重复 flag 沿用 parseFlags 的后者胜出，不报错也不取最小值。
	code, out, errOut = runCLI(t, "", "ls", "--scope", "global", "--limit", "2", "--limit", "3", "--json")
	if code != 0 || len(decodeArray(t, out)) != 3 || strings.Contains(errOut, "未显示") {
		t.Fatalf("--limit 重复应后者胜出: code=%d out=%s err=%s", code, out, errOut)
	}

	// 文本模式截断提示走 stderr，不混进 stdout。
	code, out, errOut = runCLI(t, "", "ls", "--scope", "all", "--limit", "1")
	if code != 0 || strings.Contains(out, "未显示") || !strings.Contains(errOut, "还有 2 条未显示") {
		t.Fatalf("文本模式截断提示不对: code=%d out=%s err=%s", code, out, errOut)
	}

	// --limit 只接受正整数。
	for _, arg := range []string{"0", "-1", "abc", "99999999999999999999"} {
		if code, _, errOut := runCLI(t, "", "ls", "--limit", arg); code != 2 || !strings.Contains(errOut, "--limit 需要正整数") {
			t.Fatalf("非法 --limit %q 应 exit 2: code=%d err=%s", arg, code, errOut)
		}
	}
}

func TestLsLimitKeepsNewestPerScope(t *testing.T) {
	home, _ := setup(t)
	gdir := filepath.Join(home, "global")
	if err := os.MkdirAll(gdir, 0o700); err != nil {
		t.Fatal(err)
	}
	mtimes := []int64{1000, 2000, 3000}
	names := []string{"a.md", "b.md", "c.md"}
	for i, name := range names {
		body := "---\ntitle: " + name[:len(name)-3] + " 条目\nwhen: 测试\n---\n\n正文\n"
		if err := os.WriteFile(filepath.Join(gdir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		when := time.Unix(mtimes[i], 0)
		if err := os.Chtimes(filepath.Join(gdir, name), when, when); err != nil {
			t.Fatal(err)
		}
	}
	code, out, errOut := runCLI(t, "", "ls", "--scope", "global", "--limit", "2", "--json")
	if code != 0 {
		t.Fatalf("ls --limit 失败: %d %s", code, errOut)
	}
	payload := decodeArray(t, out)
	if len(payload) != 2 {
		t.Fatalf("应保留 2 条，实际 %d", len(payload))
	}
	if payload[0]["id"] != "c" || payload[1]["id"] != "b" {
		t.Fatalf("应保留最新 c,b，实际 %v,%v", payload[0]["id"], payload[1]["id"])
	}
}

func TestLsLimitEmptyScope(t *testing.T) {
	_, _ = setup(t)
	code, out, errOut := runCLI(t, "", "ls", "--scope", "global", "--limit", "1", "--json")
	if code != 0 || strings.TrimSpace(out) != "[]" || strings.Contains(errOut, "未显示") {
		t.Fatalf("空作用域 limit 应返回 []: code=%d out=%q err=%s", code, out, errOut)
	}
}

func TestSecretBlockedAndPrivateStripped(t *testing.T) {
	setup(t)
	secret := "sk-ant-api03-AaBbCcDdEeFfGgHh"
	code, _, errOut := runCLI(t, "", "add", "--scope", "global", "--title", "泄漏", "--when", "密钥测试", "token "+secret)
	if code != 1 {
		t.Fatalf("密钥应被拒绝: code=%d stderr=%s", code, errOut)
	}
	if !strings.Contains(errOut, "anthropic_key") {
		t.Fatalf("应报告规则名: %s", errOut)
	}
	if strings.Contains(errOut, secret) {
		t.Fatalf("错误信息不应回显原文: %s", errOut)
	}

	code, _, errOut = runCLI(t, "", "add", "--scope", "global", "--title", "隐私", "--when", "隐私测试",
		"公开部分\n<private>不该落盘的内容</private>\n结尾")
	if code != 0 {
		t.Fatalf("剥离 private 后应成功: %s", errOut)
	}
	_, out, _ := runCLI(t, "", "cat", "--scope", "global", "隐私")
	if strings.Contains(out, "不该落盘的内容") {
		t.Fatalf("<private> 没被剔除:\n%s", out)
	}
}

func TestCatLimitsAndMissingFile(t *testing.T) {
	setup(t)
	for _, title := range []string{"甲", "乙"} {
		if code, _, errOut := runCLI(t, "", "add", "--scope", "global", "--title", title, "--when", "批量准备", "正文"); code != 0 {
			t.Fatalf("准备数据失败: %s", errOut)
		}
	}

	if code, _, _ := runCLI(t, "", "cat", "--scope", "global", "甲", "乙"); code != 0 {
		t.Fatal("两个文件应能一次读完")
	}
	code, _, errOut := runCLI(t, "", "cat", "--scope", "global", "不存在")
	if code != 1 {
		t.Fatalf("缺文件退出码 = %d", code)
	}
	if !strings.Contains(errOut, "甲") || !strings.Contains(errOut, "乙") {
		t.Fatalf("错误信息应列出现有条目: %s", errOut)
	}

	args := []string{"cat", "--scope", "global"}
	for i := 0; i < 6; i++ {
		args = append(args, fmt.Sprintf("文件%d", i))
	}
	if code, _, _ := runCLI(t, "", args...); code != 2 {
		t.Fatal("超过 5 个文件应算用法错误")
	}
}

func TestVersionAndUsageErrors(t *testing.T) {
	setup(t)
	code, out, _ := runCLI(t, "", "version")
	if code != 0 || strings.TrimSpace(out) != version.Get().String() {
		t.Fatalf("version 输出 = %q, code=%d", out, code)
	}
	if code, _, _ := runCLI(t, "", "nope"); code != 2 {
		t.Fatalf("未知命令应算用法错误")
	}
	if code, _, _ := runCLI(t, "", "ls", "--scope", "bogus"); code != 2 {
		t.Fatalf("非法 scope 应算用法错误")
	}
	if code, _, _ := runCLI(t, "", "ls", "--nope"); code != 2 {
		t.Fatalf("未知参数应算用法错误")
	}
	if code, _, _ := runCLI(t, "", "add", "--scope", "global", "--when", "x", "正文"); code != 2 {
		t.Fatalf("add 缺 --title 应算用法错误")
	}
	if code, _, _ := runCLI(t, "", "add", "--scope", "global", "--title", "x"); code != 2 {
		t.Fatalf("add 空正文应算用法错误")
	}
	if code, _, _ := runCLI(t, "", "edit", "x", "--scope", "global", "--etag", "aaaaaaaaaaaa"); code != 2 {
		t.Fatalf("edit 没有任何改动应算用法错误")
	}
	if code, _, _ := runCLI(t, "", "help"); code != 0 {
		t.Fatalf("help 应返回 0")
	}
}

func TestHelpFlagsAndHandWrittenFileShowsUp(t *testing.T) {
	home, _ := setup(t)
	for _, arg := range []string{"help", "-h", "--help"} {
		code, out, _ := runCLI(t, "", arg)
		if code != 0 || !strings.Contains(out, "stele ls") {
			t.Fatalf("%s 应输出帮助: code=%d", arg, code)
		}
	}

	code, out, _ := runCLI(t, "", "ls", "--scope", "global")
	if code != 0 || !strings.Contains(out, "（暂无记忆）") {
		t.Fatalf("空目录应提示暂无记忆: code=%d\n%s", code, out)
	}

	// 人手丢进去的文件，不改任何东西就应该出现 —— 没有索引需要重建。
	dir := filepath.Join(home, "global")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "手写.md"), []byte("---\ntitle: 手写条目\nwhen: 手工触发\n---\n\n正文\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, _ = runCLI(t, "", "ls", "--scope", "global")
	if code != 0 {
		t.Fatalf("ls 退出码 = %d", code)
	}
	if !strings.Contains(out, "手写  ") || !strings.Contains(out, "手写条目 — 手工触发") {
		t.Fatalf("手写文件应直接出现在列表里:\n%s", out)
	}
}

// 跨作用域同名时 cat 不能静默选一条。
func TestCatCrossScopeAmbiguity(t *testing.T) {
	setupRepo(t)
	if code, _, errOut := runCLI(t, "", "add", "--title", "审批人", "--when", "项目场景", "项目内容"); code != 0 {
		t.Fatal(errOut)
	}
	if code, _, errOut := runCLI(t, "", "add", "--scope", "global", "--title", "审批人", "--when", "全局场景", "全局内容"); code != 0 {
		t.Fatal(errOut)
	}

	// ADR 0005：歧义需要显式指定作用域，属用法错误（2），不是运行时失败（1）。
	code, _, errOut := runCLI(t, "", "cat", "审批人")
	if code != 2 {
		t.Fatalf("歧义应 exit 2，实际 %d", code)
	}
	for _, want := range []string{"project 和 global", "project/审批人", "global/审批人", "stele cat project/审批人"} {
		if !strings.Contains(errOut, want) {
			t.Fatalf("歧义提示缺 %q:\n%s", want, errOut)
		}
	}

	// 显式限定后必须能读，且输出的是限定 id。
	code, out, _ := runCLI(t, "", "cat", "global/审批人")
	if code != 0 || !strings.Contains(out, "# 审批人 (global/审批人)") {
		t.Fatalf("global/ 前缀应能读: code=%d\n%s", code, out)
	}
}

// 唯一作用域有它时，edit/rm 不需要 --scope（自动定位）。
func TestEditAutoLocatesSingleScope(t *testing.T) {
	setupRepo(t)
	_, _, _ = runCLI(t, "", "add", "--scope", "global", "--title", "只在全局", "--when", "全局约定", "内容")
	_, out, _ := runCLI(t, "", "cat", "只在全局", "--json")
	etag := decodeArray(t, out)[0]["etag"].(string)

	// project 里没有它；edit 不带 --scope 应该自动找到 global。
	code, _, errOut := runCLI(t, "", "edit", "只在全局", "--etag", etag, "新内容")
	if code != 0 {
		t.Fatalf("自动定位失败: %s", errOut)
	}
}

// 拿另一作用域的 etag 写，必须被诊断为「etag 属于别处」而不是「etag 过期」。
func TestEditETagOwnershipDiagnosis(t *testing.T) {
	setupRepo(t)
	_, _, _ = runCLI(t, "", "add", "--title", "审批人", "--when", "项目场景", "项目内容甲")
	_, _, _ = runCLI(t, "", "add", "--scope", "global", "--title", "审批人", "--when", "全局场景", "全局内容乙")
	_, out, _ := runCLI(t, "", "cat", "global/审批人", "--json")
	globalTag := decodeArray(t, out)[0]["etag"].(string)

	code, _, errOut := runCLI(t, "", "edit", "project/审批人", "--etag", globalTag, "被篡改")
	if code != 1 {
		t.Fatalf("应被拒绝，code=%d", code)
	}
	for _, want := range []string{"这个 etag 属于 global 的 审批人", "stele edit global/审批人"} {
		if !strings.Contains(errOut, want) {
			t.Fatalf("缺 %q:\n%s", want, errOut)
		}
	}
}

// 两个作用域内容相同 → etag 相同 → 不能静默改 project。
func TestSameContentSameETagBlocked(t *testing.T) {
	setupRepo(t)
	_, _, _ = runCLI(t, "", "add", "--title", "同内容", "--when", "同场景", "一模一样")
	_, _, _ = runCLI(t, "", "add", "--scope", "global", "--title", "同内容", "--when", "同场景", "一模一样")
	_, out, _ := runCLI(t, "", "cat", "global/同内容", "--json")
	tag := decodeArray(t, out)[0]["etag"].(string)

	code, _, errOut := runCLI(t, "", "edit", "同内容", "--etag", tag, "被篡改")
	if code != 2 {
		t.Fatalf("内容相同时也必须报歧义，code=%d\n%s", code, errOut)
	}
	if !strings.Contains(errOut, "写哪一个必须指定") {
		t.Fatalf("应要求显式:\n%s", errOut)
	}
}

// add 制造歧义的那一刻就要提醒，而不是等 cat 撞墙。
func TestAddTwinNotice(t *testing.T) {
	setupRepo(t)
	_, _, _ = runCLI(t, "", "add", "--title", "审批人", "--when", "项目场景", "项目内容")
	code, out, errOut := runCLI(t, "", "add", "--scope", "global", "--title", "审批人", "--when", "全局场景", "全局内容")
	if code != 0 {
		t.Fatal("add 本身应成功")
	}
	// 提醒走 stderr：stdout 是正经输出，脚本会拿它做解析。
	if !strings.Contains(errOut, "注意: project 里已有同名条目") {
		t.Fatalf("缺提示:\n%s", errOut)
	}
	if strings.Contains(out, "注意:") {
		t.Fatalf("提醒不该混进 stdout:\n%s", out)
	}
}

// 非 git 目录读操作要说明「只查了 global」。
func TestNoProjectNotice(t *testing.T) {
	setup(t)
	_, _, _ = runCLI(t, "", "add", "--scope", "global", "--title", "全局条目", "--when", "全局场景", "内容")
	code, out, errOut := runCLI(t, "", "ls")
	if code != 0 {
		t.Fatal("ls 应成功")
	}
	if !strings.Contains(errOut, "只查了 global") {
		t.Fatalf("stderr 应有提示:\n%s", errOut)
	}
	if !strings.Contains(out, "全局条目") {
		t.Fatalf("global 条目应列出:\n%s", out)
	}
}

// 正文以 --- 分隔线开头的手写文件，不能被吃成 frontmatter。
func TestFrontmatterHypothesisHR(t *testing.T) {
	home, _ := setup(t)
	dir := filepath.Join(home, "global")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	raw := "---\n默认分支是 main，PR 必须合并到 main。\n---\n补充：hotfix 走 hotfix/ 前缀。\n"
	if err := os.WriteFile(filepath.Join(dir, "hr.md"), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	_, out, _ := runCLI(t, "", "cat", "hr", "--scope", "global", "--json")
	entries := decodeArray(t, out)
	body := entries[0]["body"].(string)
	if !strings.Contains(body, "默认分支是 main") || !strings.Contains(body, "补充：hotfix") {
		t.Fatalf("正文被吃了:\n%q", body)
	}
}

// when 降级不能取 **Why:** / 代码围栏 / 表格行这些结构。
func TestWhenFallbackSkipsStructuralLines(t *testing.T) {
	home, _ := setup(t)
	dir := filepath.Join(home, "global")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	cases := map[string]string{
		"强调.md": "# 部署窗口\n\n**Why:** 2024 年出过事故。\n\n正常流程说明放在后面。\n",
		"围栏.md": "# 构建\n\n```sh\nmake all\n```\n构建前先核对环境变量。\n",
		"引用.md": "# 规范\n\n> 注：这是引用块。\n\n真实的触发条件在后面这一行。\n",
	}
	for name, content := range cases {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	_, out, _ := runCLI(t, "", "ls", "--scope", "global", "--json")
	entries := decodeArray(t, out)
	for _, e := range entries {
		when, _ := e["when"].(string)
		if strings.HasPrefix(when, "**") || strings.HasPrefix(when, "```") || strings.HasPrefix(when, ">") {
			t.Fatalf("%s 的 when 降级取了结构行: %q", e["file"], when)
		}
	}
}

// cat --json 部分缺失也要 exit 1，别让脚本拿不到失败信号。
func TestCatJSONMissingExitsNonZero(t *testing.T) {
	setup(t)
	_, _, _ = runCLI(t, "", "add", "--scope", "global", "--title", "存在", "--when", "测试", "内容")
	code, out, _ := runCLI(t, "", "cat", "--scope", "global", "存在", "不存在", "--json")
	if code != 1 {
		t.Fatalf("部分缺失时 json 模式也应 exit 1，实际 %d\n%s", code, out)
	}
	if !strings.Contains(out, "存在") {
		t.Fatalf("找到的条目仍应输出: %s", out)
	}
}

// doctor 的提示级问题（如文件名含空格）不该让脚本判为不健康。
func TestDoctorAdvisoryDoesNotFail(t *testing.T) {
	home, _ := setup(t)
	writeGlobalFile(t, home, "带 空格.md", "---\ntitle: 带 空格\nwhen: 涉及测试时\n---\n\n正文\n")
	code, out, _ := runCLI(t, "", "doctor", "--scope", "global")
	if code != 0 {
		t.Fatalf("仅提示性问题时应 exit 0，实际 %d\n%s", code, out)
	}
	if !strings.Contains(out, "提示") {
		t.Fatalf("应给出提示汇总:\n%s", out)
	}
}

// 标题带空格时落盘名是 slug；用标题原文 cat/edit/rm 必须也能命中。
func TestTitleWithSpacesResolvesToSlugFile(t *testing.T) {
	setup(t)
	_, _, errOut := runCLI(t, "", "add", "--scope", "global", "--title", "带 空格 标题", "--when", "测试", "内容")
	if errOut != "" {
		t.Fatal(errOut)
	}

	code, out, _ := runCLI(t, "", "cat", "--scope", "global", "带 空格 标题", "--json")
	entries := decodeArray(t, out)
	if code != 0 || len(entries) != 1 {
		t.Fatalf("标题原文应能 cat: code=%d out=%s", code, out)
	}
	if entries[0]["file"] != "带_空格_标题.md" {
		t.Fatalf("应解析到 slug 文件，实际 %v", entries[0]["file"])
	}

	etag := entries[0]["etag"].(string)
	code, _, errOut = runCLI(t, "", "edit", "--scope", "global", "带 空格 标题", "--etag", etag, "新内容")
	if code != 0 {
		t.Fatalf("标题原文应能 edit: %s", errOut)
	}
	code, _, _ = runCLI(t, "", "rm", "--scope", "global", "带 空格 标题", "--etag", etag)
	if code == 0 {
		t.Fatal("etag 已过期，rm 应被拒")
	}
}

// 非法 ID 是用法错误（2），不是「记忆不存在」（1）：拼路径的输入、空串都算。
func TestInvalidIDIsUsageError(t *testing.T) {
	_, _ = setupRepo(t)
	if code, _, errOut := runCLI(t, "", "add", "--title", "正常条目", "--when", "触发", "正文"); code != 0 {
		t.Fatal(errOut)
	}
	// 注意 "." / ".." 会被归一成合法名字（".." → "..md"），按「不存在」处理；
	// 这里测的是名字本身不合法的那一类。
	for _, id := range []string{"", "a/b.md", "../../etc/passwd"} {
		code, _, errOut := runCLI(t, "", "cat", id)
		if code != 2 {
			t.Fatalf("cat %q 应 exit 2，实际 %d（%s）", id, code, errOut)
		}
		if !strings.Contains(errOut, "ID 不合法") {
			t.Fatalf("错误信息应说清 id 不合法:\n%s", errOut)
		}
	}
	// 写路径同样：edit/rm 的非法 id 也应是 2。
	if code, _, _ := runCLI(t, "", "edit", "a/b.md", "--etag", "x", "新正文"); code != 2 {
		t.Fatalf("edit 非法 id 应 exit 2，实际 %d", code)
	}
	if code, _, _ := runCLI(t, "", "rm", "../x.md", "--etag", "x"); code != 2 {
		t.Fatalf("rm 非法 id 应 exit 2，实际 %d", code)
	}
}

// --scope 与 id 前缀矛盾是用法错误（2），两个方向都得拦。
func TestScopeConflictIsUsageError(t *testing.T) {
	_, _ = setupRepo(t)
	if code, _, errOut := runCLI(t, "", "add", "--scope", "global", "--title", "全局条目", "--when", "触发", "正文"); code != 0 {
		t.Fatal(errOut)
	}
	// 读：--scope project + global/X 曾经是「作用域不可用」exit 1。
	code, _, errOut := runCLI(t, "", "cat", "--scope", "project", "global/全局条目")
	if code != 2 {
		t.Fatalf("cat --scope project global/X 应 exit 2，实际 %d（%s）", code, errOut)
	}
	if !strings.Contains(errOut, "冲突") {
		t.Fatalf("应说明冲突:\n%s", errOut)
	}
	// 写：--scope project + global/X 曾经被静默写成 global。
	if code, _, errOut := runCLI(t, "", "edit", "--scope", "project", "global/全局条目", "--etag", "x", "新正文"); code != 2 {
		t.Fatalf("edit --scope project global/X 应 exit 2，实际 %d（%s）", code, errOut)
	}
	// 写：--scope all 曾经被当成「没写」而静默自动定位。
	if code, _, errOut := runCLI(t, "", "edit", "--scope", "all", "全局条目", "--etag", "x", "新正文"); code != 2 {
		t.Fatalf("edit --scope all 应 exit 2，实际 %d（%s）", code, errOut)
	}
}

// version / help 不需要存储：HOME 未设置时也要能跑（容器、CI、sudo 后的 shell
// 里很常见——版本查询和帮助恰恰是这种场景下最先要用的）。
func TestVersionAndHelpWorkWithoutHome(t *testing.T) {
	t.Setenv(store.HomeEnv, "")
	t.Setenv("HOME", "")
	if runtime.GOOS == "windows" {
		t.Setenv("USERPROFILE", "")
	}
	code, out, errOut := runCLI(t, "", "version")
	if code != 0 || !strings.Contains(out, "stele v") {
		t.Fatalf("version 不应依赖存储: code=%d out=%s err=%s", code, out, errOut)
	}
	if code, out, _ := runCLI(t, "", "help"); code != 0 || !strings.Contains(out, "用法:") {
		t.Fatalf("help 不应依赖存储: code=%d\n%s", code, out)
	}
	// 其它命令照旧要存储（这里报存储错误，exit 1）。
	if code, _, _ := runCLI(t, "", "ls"); code == 0 {
		t.Fatal("ls 依赖存储，不该在存储不可用时 exit 0")
	}
}

// add/edit/rm 的 JSON 用 action 区分（此前新建与更新完全同形）。
func TestMutationJSONCarriesAction(t *testing.T) {
	_, _ = setupRepo(t)
	code, out, _ := runCLI(t, "", "add", "--title", "条目", "--when", "触发", "--json", "正文")
	if code != 0 {
		t.Fatalf("add --json 失败: %d %s", code, out)
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatalf("add --json 不是合法 JSON: %v\n%s", err, out)
	}
	if m["action"] != "add" {
		t.Fatalf("add 的 action 应为 add: %v", m)
	}
	etag, _ := m["etag"].(string)
	code, out, _ = runCLI(t, "", "edit", "条目", "--etag", etag, "--json", "新正文")
	if code != 0 {
		t.Fatalf("edit --json 失败: %d %s", code, out)
	}
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatalf("edit --json 不是合法 JSON: %v\n%s", err, out)
	}
	if m["action"] != "edit" {
		t.Fatalf("edit 的 action 应为 edit: %v", m)
	}
	etag, _ = m["etag"].(string)
	code, out, _ = runCLI(t, "", "rm", "条目", "--etag", etag, "--json")
	if code != 0 {
		t.Fatalf("rm --json 失败: %d %s", code, out)
	}
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatalf("rm --json 不是合法 JSON: %v\n%s", err, out)
	}
	if m["action"] != "rm" {
		t.Fatalf("rm 的 action 应为 rm: %v", m)
	}
}

// help 与其它命令一样按命令解析：位置参数与未知 flag 是用法错误（2）。
func TestHelpRejectsExtraArgs(t *testing.T) {
	for _, args := range [][]string{{"help", "extra"}, {"help", "--bogus"}, {"-h", "junk"}} {
		code, _, errOut := runCLI(t, "", args...)
		if code != 2 {
			t.Fatalf("%v 应 exit 2，实际 %d（%s）", args, code, errOut)
		}
	}
	for _, args := range [][]string{{"help"}, {"-h"}, {"--help"}} {
		code, out, _ := runCLI(t, "", args...)
		if code != 0 || !strings.Contains(out, "用法:") {
			t.Fatalf("%v 应正常打印帮助: code=%d\n%s", args, code, out)
		}
	}
}

// 写路径（install/uninstall）要求 --agents-file 是绝对路径：主档目录不存在时
// 会把它建出来，相对路径按 CWD 解释——拼错一个路径就会在工作目录里建出一串目录。
func TestRulesInstallRejectsRelativeAgentsFile(t *testing.T) {
	setup(t)
	code, _, errOut := runCLI(t, "", "rules", "install", "--agents-file", "rel/dir/AGENTS.md")
	if code != 2 {
		t.Fatalf("相对路径应 exit 2（用法错误），实际 %d", code)
	}
	if !strings.Contains(errOut, "绝对路径") {
		t.Fatalf("错误信息应说清要绝对路径:\n%s", errOut)
	}
	if _, err := os.Stat("rel/dir"); err == nil {
		t.Fatal("不该在 CWD 下建出目录")
	}
}

// STELE_AGENTS_FILE 指向相对路径时，错误信息要说清是哪个来源。
func TestRulesRejectsRelativeAgentsFileFromEnv(t *testing.T) {
	setup(t)
	t.Setenv("STELE_AGENTS_FILE", "rel/AGENTS.md")
	code, _, errOut := runCLI(t, "", "rules", "install")
	if code != 2 {
		t.Fatalf("相对路径应 exit 2，实际 %d", code)
	}
	if !strings.Contains(errOut, "STELE_AGENTS_FILE") {
		t.Fatalf("错误信息应说明是环境变量给的:\\n%s", errOut)
	}
}

// rules status 与 rules install 对主档的判断必须一致：标记顺序颠倒时，
// status 不能说「可插入规则段」（install 会拒绝改写）。
func TestRulesStatusMatchesInstallJudgement(t *testing.T) {
	home, _ := setup(t)
	target := filepath.Join(home, "AGENTS.md")
	body := "# 主档\n\n" + rules.EndMarker + "\n规则内容\n" + rules.StartMarker + "\n\n尾部\n"
	if err := os.WriteFile(target, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := runCLI(t, "", "rules", "status", "--agents-file", target)
	if code != 0 {
		t.Fatalf("rules status 应 exit 0: %d %s", code, errOut)
	}
	if !strings.Contains(out, "顺序颠倒") {
		t.Fatalf("应说明顺序颠倒:\n%s", out)
	}
	if strings.Contains(out, "可插入规则段") {
		t.Fatalf("主档坏了就不该说「可插入规则段」（install 会拒绝）:\n%s", out)
	}
}

// 读路径只拒「点开头的中间态」：这类文件 ls 看不见却能被 cat 读到、还能被 edit。
func TestReadPathRejectsHiddenIntermediates(t *testing.T) {
	home, _ := setupRepo(t)
	gdir := filepath.Join(home, "global")
	if err := os.MkdirAll(gdir, 0o700); err != nil {
		t.Fatal(err)
	}
	hidden := filepath.Join(gdir, ".stele-trash-abc.md")
	if err := os.WriteFile(hidden, []byte("---\ntitle: x\nwhen: y\n---\n\n正文\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, _, errOut := runCLI(t, "", "cat", ".stele-trash-abc.md")
	if code != 2 {
		t.Fatalf("cat 点开头的中间态应 exit 2，实际 %d", code)
	}
	if !strings.Contains(errOut, "ID 不合法") {
		t.Fatalf("错误信息应说 ID 不合法:\n%s", errOut)
	}
}

// 名字「不规矩」但已经存在的文件（Windows 保留设备名、控制字符）必须照常读、
// 照常被 doctor 扫（密钥扫描不能被读路径的收紧悄悄关掉）。
func TestOddNamesStayReadableAndSecretScanned(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 建不出这类文件名（NUL.md 会被当设备名）")
	}
	home, _ := setupRepo(t)
	gdir := filepath.Join(home, "global")
	if err := os.MkdirAll(gdir, 0o700); err != nil {
		t.Fatal(err)
	}
	// 设备名文件里藏一个密钥：doctor 必须报出来（阻断），不能因为读路径
	// 收紧就静默跳过扫描。
	body := "---\ntitle: NUL\nwhen: 触发\n---\n\nsk-abcdefghijklmnopqrstuvwxyz0123456789ABCD\n"
	if err := os.WriteFile(filepath.Join(gdir, "NUL.md"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	// 读得到。
	code, out, errOut := runCLI(t, "", "cat", "NUL.md")
	if code != 0 {
		t.Fatalf("设备名文件应照常读: code=%d %s", code, errOut)
	}
	if !strings.Contains(out, "NUL") {
		t.Fatalf("读出来应有这条记忆:\n%s", out)
	}
	// doctor 扫得到密钥（阻断级 exit 1）。
	code, out, _ = runCLI(t, "", "doctor", "--scope", "global")
	if code != 1 {
		t.Fatalf("有密钥时 doctor 应 exit 1，实际 %d:\n%s", code, out)
	}
	if !strings.Contains(out, "密钥") && !strings.Contains(out, "命中") {
		t.Fatalf("doctor 应报出命中密钥:\n%s", out)
	}
}

// 写路径遇到 Windows 保留设备名要显式报错，不能静默换下一个名字
// （NUL → NUL-2.md：文件名与标题对不上，那份记忆永远 cat 不到）。
func TestAddRejectsWindowsDeviceNameTitle(t *testing.T) {
	_, _ = setupRepo(t)
	code, _, errOut := runCLI(t, "", "add", "--scope", "global", "--title", "NUL", "--when", "触发", "正文")
	if code != 2 {
		t.Fatalf("设备名标题应 exit 2（用法错误），实际 %d（%s）", code, errOut)
	}
	if !strings.Contains(errOut, "NUL") {
		t.Fatalf("错误信息应点名这个文件名:\n%s", errOut)
	}
}

// ls 的文本输出不能把文件名里的控制字符原样打到终端。
func TestLsEscapesControlCharsInNames(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 不允许文件名含控制字符：这类文件建不出来")
	}
	home, _ := setupRepo(t)
	gdir := filepath.Join(home, "global")
	if err := os.MkdirAll(gdir, 0o700); err != nil {
		t.Fatal(err)
	}
	name := "带\x1b[31m控制符.md"
	if err := os.WriteFile(filepath.Join(gdir, name), []byte("---\ntitle: t\nwhen: w\n---\n\n正文\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, _ := runCLI(t, "", "ls", "--scope", "global")
	if code != 0 {
		t.Fatalf("ls 应成功: %d", code)
	}
	if strings.Contains(out, "\x1b") {
		t.Fatalf("输出里不该有裸 ESC 序列:\n%q", out)
	}
	if !strings.Contains(out, `\x1b`) {
		t.Fatalf("应把控制字符转成可见形式:\n%q", out)
	}
}

// displayName 的控制字符转义本身（不依赖文件系统，跨平台都测）。
func TestDisplayNameEscapesControlChars(t *testing.T) {
	if got := displayName("正常名字"); got != "正常名字" {
		t.Fatalf("正常名字应原样返回: %q", got)
	}
	if got := displayName("带\x1b[31m红\x1b[0m"); strings.Contains(got, "\x1b") {
		t.Fatalf("转义后不该还有裸 ESC: %q", got)
	}
	if got := displayName("a\nb"); !strings.Contains(got, `\x0a`) {
		t.Fatalf("换行应转成 \\x0a: %q", got)
	}
	if got := displayName("a\x7fb"); !strings.Contains(got, `\x7f`) {
		t.Fatalf("DEL 应转成 \\x7f: %q", got)
	}
}

// sync --dry-run 是「只是看看」：不该在用户家目录里建出 ~/.stele/global。
func TestSyncDryRunDoesNotCreateGlobalDir(t *testing.T) {
	home, _ := setup(t)
	if code, _, errOut := runCLI(t, "", "sync", "--dry-run"); code != 0 {
		t.Fatalf("sync --dry-run 应成功: %d %s", code, errOut)
	}
	if _, err := os.Stat(filepath.Join(home, "global")); err == nil {
		t.Fatal("dry-run 不该创建全局目录")
	}
}

// find 与 cat 的非正文输出（标题、when、文件名列表）也要转义控制字符。
func TestFindAndCatEscapeControlChars(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 不允许文件名含控制字符")
	}
	home, _ := setupRepo(t)
	gdir := filepath.Join(home, "global")
	if err := os.MkdirAll(gdir, 0o700); err != nil {
		t.Fatal(err)
	}
	body := "---\ntitle: 带\x1b[31m色的标题\nwhen: 带\x1b[32m色的触发\n---\n\n正文\n"
	if err := os.WriteFile(filepath.Join(gdir, "带\x1b[31m文件.md"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	// find：标题与 when 不能带裸 ESC。
	code, out, _ := runCLI(t, "", "find", "色的标题", "--scope", "global")
	if code != 0 {
		t.Fatalf("find 应成功: %d", code)
	}
	if strings.Contains(out, "\x1b") {
		t.Fatalf("find 输出里不该有裸 ESC:\n%q", out)
	}
	// cat：when 行不能带裸 ESC。
	code, out, _ = runCLI(t, "", "cat", "带\x1b[31m文件.md", "--scope", "global")
	if code != 0 {
		t.Fatalf("cat 应成功: %d", code)
	}
	if strings.Contains(out, "\x1b") {
		t.Fatalf("cat 输出里不该有裸 ESC:\n%q", out)
	}
	// cat 找不到时的「现有：…」列表也不能带裸 ESC。
	code, _, errOut := runCLI(t, "", "cat", "不存在的条目", "--scope", "global")
	if code != 1 {
		t.Fatalf("不存在的条目应 exit 1，实际 %d", code)
	}
	if strings.Contains(errOut, "\x1b") {
		t.Fatalf("错误信息里不该有裸 ESC:\n%q", errOut)
	}
	// rm 的回显同样要转义（先取真 etag，让 rm 真的成功）。
	_, catOut, _ := runCLI(t, "", "cat", "带\x1b[31m文件.md", "--scope", "global")
	etag := ""
	for _, line := range strings.Split(catOut, "\n") {
		if strings.HasPrefix(line, "etag: ") {
			etag = strings.TrimSpace(strings.TrimPrefix(line, "etag: "))
			etag = strings.TrimSpace(strings.SplitN(etag, " ", 2)[0])
		}
	}
	if etag == "" {
		t.Fatalf("应能从 cat 输出里拿到 etag:\n%s", catOut)
	}
	code, out, errOut = runCLI(t, "", "rm", "带\x1b[31m文件.md", "--scope", "global", "--etag", etag)
	if code != 0 {
		t.Fatalf("rm 应成功: %d %s", code, errOut)
	}
	if strings.Contains(out, "\x1b") {
		t.Fatalf("rm 的回显不该带裸 ESC:\n%q", out)
	}
}

// 软链拒绝是运行时环境问题（exit 1），不是用法错误（2）——别与「标题落成的文件名
// 不合法」混在一起。
func TestSymlinkRejectionStaysRuntimeFailure(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 的软链语义不同")
	}
	home, _ := setupRepo(t)
	gdir := filepath.Join(home, "global")
	if err := os.MkdirAll(gdir, 0o700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "outside.md")
	if err := os.WriteFile(outside, []byte("---\ntitle: 外部\nwhen: x\n---\n\n正文\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(gdir, "link.md")); err != nil {
		t.Skipf("本机不能建软链: %v", err)
	}
	code, _, errOut := runCLI(t, "", "rm", "link.md", "--scope", "global")
	if code != 1 {
		t.Fatalf("软链拒绝应 exit 1（运行时失败），实际 %d：%s", code, errOut)
	}
}

// 保留名标题（如 memory）现在直接报错并说清落成的文件名，不再静默改成 memory-2.md。
func TestAddRejectsReservedNameTitle(t *testing.T) {
	setupRepo(t)
	code, _, errOut := runCLI(t, "", "add", "--scope", "global", "--title", "memory", "--when", "触发", "正文")
	if code != 2 {
		t.Fatalf("保留名标题应 exit 2，实际 %d", code)
	}
	if !strings.Contains(errOut, "memory") {
		t.Fatalf("错误信息应带出用户输入的标题:\\n%s", errOut)
	}
	if !strings.Contains(errOut, "MEMORY.md") {
		t.Fatalf("错误信息应带出实际落成的文件名:\\n%s", errOut)
	}
}

// 跨作用域歧义消息里的「读其中一条 / 两条都要看」两行也要转义：它们回显的是
// 文件名，带控制字符时不能原样进终端。
func TestCatAmbiguityHintEscapesControlChars(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 不允许文件名含控制字符")
	}
	home, _ := setupRepo(t)
	name := "带\x1b[31m同名.md"
	body := []byte("---\ntitle: 同名\nwhen: 触发\n---\n\n正文\n")
	// 先在 project 作用域写一条正常的记忆，作用域目录才会被建出来。
	if code, _, errOut := runCLI(t, "", "add", "--scope", "project", "--title", "占位", "--when", "触发", "正文"); code != 0 {
		t.Fatalf("写 project 记忆失败: %s", errOut)
	}
	// project 作用域在 <根>/projects/<repo-id>/，global 在 <根>/global/。
	projRoot := filepath.Join(home, "projects")
	entries, err := os.ReadDir(projRoot)
	if err != nil || len(entries) == 0 {
		t.Fatalf("应能找到 project 作用域目录: %v", err)
	}
	for _, dir := range []string{filepath.Join(projRoot, entries[0].Name()), filepath.Join(home, "global")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), body, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	code, _, errOut := runCLI(t, "", "cat", name)
	if code != 2 {
		t.Fatalf("同名歧义应 exit 2，实际 %d", code)
	}
	if strings.Contains(errOut, "\x1b") {
		t.Fatalf("歧义提示里不该有裸 ESC:\\n%q", errOut)
	}
	if !strings.Contains(errOut, `\x1b`) {
		t.Fatalf("应把控制字符转成可见形式:\\n%q", errOut)
	}
}

// add --json 也要发跨作用域同名提醒（走 stderr），stdout 保持纯 JSON。
func TestAddJSONEmitsCrossScopeTwinNote(t *testing.T) {
	setupRepo(t)
	if code, _, errOut := runCLI(t, "", "add", "--scope", "global", "--title", "同名", "--when", "触发", "全局那份"); code != 0 {
		t.Fatalf("写 global 失败: %s", errOut)
	}
	code, out, errOut := runCLI(t, "", "add", "--scope", "project", "--title", "同名", "--when", "触发", "--json", "项目那份")
	if code != 0 {
		t.Fatalf("写 project 失败: %d %s", code, errOut)
	}
	if !strings.Contains(errOut, "已有同名条目") {
		t.Fatalf("--json 下也应在 stderr 提醒同名: %q", errOut)
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(out), &payload); err != nil {
		t.Fatalf("stdout 应是纯 JSON: %v\n%s", err, out)
	}
	if payload["action"] != "add" {
		t.Fatalf("JSON 应有 action=add: %v", payload)
	}
}

// find 单字中文查询要能命中（此前恒为空）。
func TestFindSingleCharQuery(t *testing.T) {
	setupRepo(t)
	if code, _, errOut := runCLI(t, "", "add", "--scope", "global", "--title", "发版审批人", "--when", "涉及生产发布时", "找小周"); code != 0 {
		t.Fatalf("add 失败: %s", errOut)
	}
	code, out, errOut := runCLI(t, "", "find", "审", "--scope", "global")
	if code != 0 {
		t.Fatalf("find 失败: %d %s", code, errOut)
	}
	if !strings.Contains(out, "发版审批人") {
		t.Fatalf("单字查询应命中「发版审批人」:\n%s", out)
	}
}

// help 的退出码说明包含 3（与 ADR 0005 一致）。
func TestHelpListsExitCode3(t *testing.T) {
	code, out, _ := runCLI(t, "", "help")
	if code != 0 {
		t.Fatalf("help 应 exit 0: %d", code)
	}
	if !strings.Contains(out, "3 输出失败") {
		t.Fatalf("help 的退出码说明应含 3:\n%s", out)
	}
}

// unescapeID 把列表里显示的 \xNN 还原回原字符（跨平台，不依赖文件系统）。
func TestUnescapeID(t *testing.T) {
	cases := []struct{ in, want string }{
		{"正常名字", "正常名字"},
		{"带\x1b[31m红", "带\x1b[31m红"},
		{`z\x1b[31m`, "z\x1b[31m"},
		{`z\x1B[31m`, "z\x1b[31m"},
		{`a\x80b`, "a\u0080b"},
		{`a\xZZb`, `a\xZZb`},
		{`结尾\x1`, `结尾\x1`},
		{`a\\b`, `a\\b`},
		// 含 \xNN 就按转义还原；字面文件名存在时由 idCandidates 优先命中字面那份
		{`a\\x1b`, "a\\\x1b"},
	}
	for _, tc := range cases {
		if got := unescapeID(tc.in); got != tc.want {
			t.Errorf("unescapeID(%q) = %q，want %q", tc.in, got, tc.want)
		}
	}
}

// ls 的文本输出里带控制字符的 ID 是 \xNN 转义形式——这个形式要能直接粘回 cat/rm。
func TestEscapedIDFromLsCanBeUsedAsID(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 不允许文件名含控制字符")
	}
	home, _ := setupRepo(t)
	gdir := filepath.Join(home, "global")
	if err := os.MkdirAll(gdir, 0o700); err != nil {
		t.Fatal(err)
	}
	rawName := "带\x1b[31m文件.md"
	body := "---\ntitle: 怪名字\nwhen: 触发\n---\n\n正文\n"
	if err := os.WriteFile(filepath.Join(gdir, rawName), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	// ls 文本输出打印的 id 是转义形式（JSON 的字符串天然转义，不在此列）。
	code, out, errOut := runCLI(t, "", "ls", "--scope", "global")
	if code != 0 {
		t.Fatalf("ls 应成功: %d %s", code, errOut)
	}
	escapedID := ""
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "#") || strings.TrimSpace(line) == "" {
			continue
		}
		escapedID = strings.Fields(line)[0]
		break
	}
	if escapedID == "" {
		t.Fatalf("ls 输出里应有一行记忆:\n%s", out)
	}
	if strings.Contains(escapedID, "\x1b") || !strings.Contains(escapedID, `\x1b`) {
		t.Fatalf("ls 的 id 应是转义形式，实际 %q", escapedID)
	}
	// 这个转义形式直接当 id 用：cat 读得到。
	code, out, errOut = runCLI(t, "", "cat", escapedID, "--scope", "global")
	if code != 0 {
		t.Fatalf("用转义形式做 id 应能 cat 到: %d %s", code, errOut)
	}
	if !strings.Contains(out, "怪名字") {
		t.Fatalf("cat 应读出正文标题:\n%s", out)
	}
	// rm 同样认（先取 etag）。
	etag := ""
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "etag: ") {
			etag = strings.TrimSpace(strings.SplitN(strings.TrimPrefix(line, "etag: "), " ", 2)[0])
		}
	}
	if etag == "" {
		t.Fatalf("应能从 cat 输出里拿到 etag:\n%s", out)
	}
	code, _, errOut = runCLI(t, "", "edit", escapedID, "--scope", "global", "--etag", etag, "改过的正文")
	if code != 0 {
		t.Fatalf("用转义形式做 id 应能 edit: %d %s", code, errOut)
	}
	code, out, errOut = runCLI(t, "", "cat", escapedID, "--scope", "global")
	if code != 0 || !strings.Contains(out, "改过的正文") {
		t.Fatalf("edit 后应能读回新正文: %d %s\n%s", code, errOut, out)
	}
	etag = ""
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "etag: ") {
			etag = strings.TrimSpace(strings.SplitN(strings.TrimPrefix(line, "etag: "), " ", 2)[0])
		}
	}
	code, _, errOut = runCLI(t, "", "rm", escapedID, "--scope", "global", "--etag", etag)
	if code != 0 {
		t.Fatalf("用转义形式做 id 应能 rm: %d %s", code, errOut)
	}
	if _, err := os.Stat(filepath.Join(gdir, rawName)); !os.IsNotExist(err) {
		t.Fatalf("rm 后文件应被删掉: %v", err)
	}
}

// 转义还原后越界 / 非法的 id 仍是用法错误（2）：路径分隔符、点前缀、NUL。
func TestUnescapedInvalidIDsAreUsageErrors(t *testing.T) {
	setupRepo(t)
	for _, id := range []string{`\x2f等等`, `\x2e\x2e`, `\x2este\stele-trash-x`, `\x00`, `x\x00y`} {
		code, _, errOut := runCLI(t, "", "cat", "--scope", "global", id)
		if code != 2 {
			t.Fatalf("id %q 应 exit 2，实际 %d：%s", id, code, errOut)
		}
	}
}

// 只有控制字符且不存在的 id：报「记忆不存在」（1），不该被 slug 回退成 `.md` 报非法文件名。
func TestControlOnlyMissingIDReportsNotFound(t *testing.T) {
	setupRepo(t)
	code, _, errOut := runCLI(t, "", "cat", "--scope", "global", `\x1b`)
	if code != 1 {
		t.Fatalf("不存在的控制字符 id 应 exit 1，实际 %d：%s", code, errOut)
	}
	if strings.Contains(errOut, "非法文件名") {
		t.Fatalf("应报记忆不存在，而不是非法文件名: %s", errOut)
	}
}

// 错误信息里回显的 id 必须转义（转义形式还原后含控制字符，不能再原样打到 stderr）。
// 直接调 mutationFailure：Windows 不允许文件名里带控制字符，做不出这样的文件。
func TestMutationErrorsEscapeControlCharID(t *testing.T) {
	home, work := setupRepo(t)
	c := &ctx{store: store.New(home, work), errw: &bytes.Buffer{}, out: &bytes.Buffer{}}
	id := "带\x1b[31m文件"
	sc, err := c.store.Scope(store.KindGlobal)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		err  error
		code int
	}{
		{"缺 etag", &store.ETagRequiredError{Current: "abc123"}, 2},
		{"etag 不匹配", &store.ETagMismatchError{Current: "abc123"}, 1},
		{"记忆不存在", store.ErrFileNotExists, 1},
	}
	for _, tc := range cases {
		c.errw = &bytes.Buffer{}
		code := c.mutationFailure(sc, id, "", tc.err)
		if code != tc.code {
			t.Fatalf("%s 应 exit %d，实际 %d", tc.name, tc.code, code)
		}
		got := c.errw.(*bytes.Buffer).String()
		if strings.ContainsAny(got, "\x1b") || !strings.Contains(got, `\x1b`) {
			t.Fatalf("%s 的报错里 id 应转义: %q", tc.name, got)
		}
	}
	// 自动定位失败（writeTarget 的 case 0）：同样不能回显未转义的 id。
	c.errw = &bytes.Buffer{}
	if code := c.writeTargetProbe(id); code != 1 {
		t.Fatalf("自动定位失败应 exit 1，实际 %d", code)
	}
	if got := c.errw.(*bytes.Buffer).String(); strings.ContainsAny(got, "\x1b") || !strings.Contains(got, `\x1b`) {
		t.Fatalf("自动定位失败的报错里 id 应转义: %q", got)
	}
	// 写歧义（project/global 同名）：writeTarget 的报错也要转义。
	c.errw = &bytes.Buffer{}
	if code := c.mutationFailure(sc, id, "", &store.TitleExistsError{File: "带\x1b[31m文件.md", ETag: "abc"}); code != 1 {
		t.Fatalf("同名冲突应 exit 1，实际 %d", code)
	}
	if got := c.errw.(*bytes.Buffer).String(); strings.ContainsAny(got, "\x1b") || !strings.Contains(got, `\x1b`) {
		t.Fatalf("同名冲突的报错里文件名应转义: %q", got)
	}
}

// 端到端复现评审的 P1：真实文件（文件名含 ESC）上用转义 id 跑 rm/edit，
// stderr 不能出现裸 ESC。Windows 不允许控制字符文件名，跳过。
func TestMutationErrorsEscapeControlCharIDCLI(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 文件名不允许控制字符")
	}
	home, _ := setupRepo(t)
	gdir := filepath.Join(home, "global")
	if err := os.MkdirAll(gdir, 0o700); err != nil {
		t.Fatal(err)
	}
	rawName := "带\x1b[31m文件.md"
	if err := os.WriteFile(filepath.Join(gdir, rawName), []byte("---\ntitle: 怪\nwhen: 触发\n---\n\n正文\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	escaped := `带\x1b[31m文件`
	code, _, errOut := runCLI(t, "", "rm", "--scope", "global", escaped)
	if code != 2 {
		t.Fatalf("缺 etag 应 exit 2，实际 %d：%s", code, errOut)
	}
	if strings.ContainsAny(errOut, "\x1b") || !strings.Contains(errOut, `\x1b`) {
		t.Fatalf("rm 报错里的 id 应转义: %q", errOut)
	}
	code, _, errOut = runCLI(t, "", "edit", escaped, "--scope", "global", "--etag", "deadbeefdead", "新正文")
	if code != 1 {
		t.Fatalf("etag 不匹配应 exit 1，实际 %d：%s", code, errOut)
	}
	if strings.ContainsAny(errOut, "\x1b") || !strings.Contains(errOut, `\x1b`) {
		t.Fatalf("edit 报错里的 id 应转义: %q", errOut)
	}
}

// writeTargetProbe 走一次「自动定位失败」的路径（不带 --scope，id 不存在），
// 返回退出码，stderr 留在 c.errw 里供断言。
func (c *ctx) writeTargetProbe(id string) int {
	sc, _, _, code := c.writeTarget(id, "", false)
	if code != 0 {
		return code
	}
	_ = sc
	return 0
}

// 报错里的文件名也要转义：cat 的「记忆不存在」与 ls/find 的「读取失败」。
func TestErrorPathsEscapeControlCharNames(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 文件名不允许控制字符")
	}
	home, _ := setupRepo(t)
	gdir := filepath.Join(home, "global")
	if err := os.MkdirAll(gdir, 0o700); err != nil {
		t.Fatal(err)
	}
	// cat 缺失：带控制字符的 id
	code, _, errOut := runCLI(t, "", "cat", "--scope", "global", "no\x1b[31msuch")
	if code != 1 {
		t.Fatalf("缺失条目应 exit 1，实际 %d：%s", code, errOut)
	}
	if strings.ContainsAny(errOut, "\x1b") || !strings.Contains(errOut, `\x1b`) {
		t.Fatalf("cat 缺失提示里的 id 应转义: %q", errOut)
	}
	// ls/find 读取失败：带控制字符的文件名（chmod 000 后不可读）
	bad := filepath.Join(gdir, "u\x1b[31m.md")
	if err := os.WriteFile(bad, []byte("---\ntitle: t\nwhen: w\n---\n\n正文\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(bad, 0o000); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(bad, 0o600) }()
	if os.Geteuid() == 0 {
		t.Skip("root 仍能读 000 文件，无法触发读取失败")
	}
	for _, args := range [][]string{{"ls", "--scope", "global"}, {"find", "t", "--scope", "global"}} {
		code, _, errOut := runCLI(t, "", args...)
		if code == 0 {
			t.Fatalf("%v 有读不动的文件时不该 exit 0", args)
		}
		if strings.ContainsAny(errOut, "\x1b") || !strings.Contains(errOut, `\x1b`) {
			t.Fatalf("%v 的读取失败提示应转义: %q", args, errOut)
		}
	}
}

// rules status 不接受 --dry-run（只有 install|uninstall 收），与 skill 一致是用法错误。
func TestRulesStatusRejectsDryRun(t *testing.T) {
	setup(t)
	code, _, errOut := runCLI(t, "", "rules", "status", "--dry-run", "--agents-file", filepath.Join(t.TempDir(), "AGENTS.md"))
	if code != 2 {
		t.Fatalf("rules status --dry-run 应 exit 2，实际 %d：%s", code, errOut)
	}
	if !strings.Contains(errOut, "dry-run") && !strings.Contains(errOut, "未知") && !strings.Contains(errOut, "flag") {
		t.Fatalf("报错应说清不收 --dry-run: %s", errOut)
	}
}

// cat 读不动的文件（chmod 000 且文件名含 ESC）时，OS 错误的原始路径也不能把裸 ESC
// 打进 stderr。
func TestCatUnreadableEscapesOSErrorPath(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("权限模型不同（Windows / root）")
	}
	home, _ := setupRepo(t)
	gdir := filepath.Join(home, "global")
	if err := os.MkdirAll(gdir, 0o700); err != nil {
		t.Fatal(err)
	}
	bad := filepath.Join(gdir, "u\x1b[31m.md")
	if err := os.WriteFile(bad, []byte("---\ntitle: t\nwhen: w\n---\n\n正文\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(bad, 0o000); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(bad, 0o600) }()
	code, _, errOut := runCLI(t, "", "cat", "--scope", "global", "u\x1b[31m")
	if code != 1 {
		t.Fatalf("读不动应 exit 1，实际 %d：%s", code, errOut)
	}
	if strings.ContainsAny(errOut, "\x1b") || !strings.Contains(errOut, `\x1b`) {
		t.Fatalf("OS 错误里的路径也要转义: %q", errOut)
	}
}

// 显式作用域 + 不存在的无后缀 id 应报「记忆不存在」，不能变成「非法文件名」。
func TestScopedMissingIDReportsNotFound(t *testing.T) {
	home, _ := setupRepo(t)
	gdir := filepath.Join(home, "global")
	if err := os.MkdirAll(gdir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gdir, "exists.md"), []byte("---\ntitle: e\nwhen: w\n---\n\nx\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"edit", "nope", "--scope", "global", "--etag", "deadbeef", "新"},
		{"rm", "nope", "--scope", "global", "--etag", "deadbeef"},
		{"edit", "global/nope", "--etag", "deadbeef", "新"},
	} {
		code, _, errOut := runCLI(t, "", args...)
		if code != 1 {
			t.Fatalf("%v 应 exit 1，实际 %d：%s", args, code, errOut)
		}
		if strings.Contains(errOut, "非法文件名") {
			t.Fatalf("%v 报错串成非法文件名了: %s", args, errOut)
		}
		if !strings.Contains(errOut, "不存在") {
			t.Fatalf("%v 应报记忆不存在: %s", args, errOut)
		}
	}
	// 作用域前缀前的空格不再让整串变成非法文件名。
	if code, _, errOut := runCLI(t, "", "cat", " global/exists", "--scope", "all"); code != 0 {
		t.Fatalf("前导空格 + global/ 前缀应能解析: %d %s", code, errOut)
	}
}

// ls 打印的 id 必须一律能回读：前导空格、`x.md.md`、字面反斜杠（`a\x41.md`）。
// 以前这些名字在 cat/edit/rm 里都不可达（TrimSpace / 反转义 / 去 ext 三处有损归一）。
func TestListedIDsUsableForOddFileNames(t *testing.T) {
	home, _ := setupRepo(t)
	gdir := filepath.Join(home, "global")
	if err := os.MkdirAll(gdir, 0o700); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		" lead.md": "前导空格",
		"x.md.md":  "双后缀",
	}
	want := map[string]string{
		" lead": "前导空格",
		"x.md":  "双后缀",
	}
	// 反斜杠只在 unix 是合法文件名字符；Windows 上它是路径分隔符。
	if runtime.GOOS != "windows" {
		files["a\\x41.md"] = "字面反斜杠"
		files["aA.md"] = "转义解码后的名字"
		want["a\\x41"] = "字面反斜杠"
		want["aA"] = "转义解码后的名字"
	}
	for name, body := range files {
		raw := "---\ntitle: " + name + "\nwhen: 触发\n---\n\n" + body + "\n"
		if err := os.WriteFile(filepath.Join(gdir, name), []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	code, out, errOut := runCLI(t, "", "ls", "--scope", "global", "--json")
	if code != 0 {
		t.Fatalf("ls 失败: %d %s", code, errOut)
	}
	var items []struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(out), &items); err != nil {
		t.Fatalf("JSON 解析失败: %v\n%s", err, out)
	}
	if len(items) != len(files) {
		t.Fatalf("ls 应列出 %d 条，实际 %d: %+v", len(files), len(items), items)
	}
	for _, it := range items {
		body, ok := want[it.ID]
		if !ok {
			t.Fatalf("出现了预期外的 id %q", it.ID)
		}
		code, out, errOut := runCLI(t, "", "cat", it.ID, "--scope", "global")
		if code != 0 {
			t.Fatalf("ls 的 id %q 应能 cat: %d %s", it.ID, code, errOut)
		}
		if !strings.Contains(out, body) {
			t.Fatalf("cat %q 读到的不是 %q 那份:\n%s", it.ID, body, out)
		}
	}
	// 撞名布局：同时有 x.md 与 x.md.md 时，ls 显示的 x.md 指向 x.md；
	// 后一份要写全名 x.md.md（这是文档里写明的例外）。
	if err := os.WriteFile(filepath.Join(gdir, "x.md"), []byte("---\ntitle: x\nwhen: 触发\n---\n\n短后缀\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out, _ := runCLI(t, "", "cat", "x.md", "--scope", "global"); code != 0 || !strings.Contains(out, "短后缀") {
		t.Fatalf("撞名时 x.md 应指向 x.md 那份: %d\n%s", code, out)
	}
	if code, out, _ := runCLI(t, "", "cat", "x.md.md", "--scope", "global"); code != 0 || !strings.Contains(out, "双后缀") {
		t.Fatalf("x.md.md 应能读回双后缀那份: %d\n%s", code, out)
	}
	// x.md.md 的 edit/rm 也要通。
	code, out, errOut = runCLI(t, "", "cat", "x.md.md", "--scope", "global")
	if code != 0 {
		t.Fatalf("cat x.md.md 失败: %s", errOut)
	}
	xEtag := ""
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "etag: ") {
			xEtag = strings.TrimSpace(strings.SplitN(strings.TrimPrefix(line, "etag: "), " ", 2)[0])
		}
	}
	if code, _, errOut := runCLI(t, "", "edit", "x.md.md", "--scope", "global", "--etag", xEtag, "改过"); code != 0 {
		t.Fatalf("x.md.md 应能 edit: %d %s", code, errOut)
	}
	if code, _, errOut := runCLI(t, "", "rm", "x.md.md", "--scope", "global", "--etag", xEtag, ""); code == 0 {
		t.Fatalf("edit 后 etag 已变，用旧 etag rm 不该成功: %s", errOut)
	}
	// 正向：用新 etag 能删掉。
	_, out, _ = runCLI(t, "", "cat", "x.md.md", "--scope", "global")
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "etag: ") {
			xEtag = strings.TrimSpace(strings.SplitN(strings.TrimPrefix(line, "etag: "), " ", 2)[0])
		}
	}
	if code, _, errOut := runCLI(t, "", "rm", "x.md.md", "--scope", "global", "--etag", xEtag); code != 0 {
		t.Fatalf("x.md.md 应能用新 etag rm: %d %s", code, errOut)
	}
	// 字面优先：`a\x41` 指向字面文件，不该被解码成 `aA` 那份。
	if runtime.GOOS != "windows" {
		if code, out, _ := runCLI(t, "", "cat", "a\\x41", "--scope", "global"); code != 0 || !strings.Contains(out, "字面反斜杠") {
			t.Fatalf("字面文件名应优先于转义解码: %d\n%s", code, out)
		}
	}
	// 带前导空格的 id 也能 edit/rm（需要 etag）。
	_, out, _ = runCLI(t, "", "cat", " lead", "--scope", "global")
	etag := ""
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "etag: ") {
			etag = strings.TrimSpace(strings.SplitN(strings.TrimPrefix(line, "etag: "), " ", 2)[0])
		}
	}
	if code, _, errOut := runCLI(t, "", "edit", " lead", "--scope", "global", "--etag", etag, "改过"); code != 0 {
		t.Fatalf("前导空格的 id 应能 edit: %d %s", code, errOut)
	}
	_, out, _ = runCLI(t, "", "cat", " lead", "--scope", "global")
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "etag: ") {
			etag = strings.TrimSpace(strings.SplitN(strings.TrimPrefix(line, "etag: "), " ", 2)[0])
		}
	}
	if code, _, errOut := runCLI(t, "", "rm", " lead", "--scope", "global", "--etag", etag); code != 0 {
		t.Fatalf("前导空格的 id 应能 rm: %d %s", code, errOut)
	}
}

// --limit 截断时要在 stderr 说还有多少条（JSON 的 stdout 仍是纯数组）。
func TestFindLimitTruncationHint(t *testing.T) {
	home, _ := setup(t)
	gdir := filepath.Join(home, "global")
	if err := os.MkdirAll(gdir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a", "b", "c"} {
		body := "---\ntitle: " + name + " 审批\nwhen: 涉及审批时\n---\n\n审批流程\n"
		if err := os.WriteFile(filepath.Join(gdir, name+".md"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	code, out, errOut := runCLI(t, "", "find", "审批", "--scope", "global", "--limit", "1", "--json")
	if code != 0 {
		t.Fatalf("find 失败: %d %s", code, errOut)
	}
	var res []map[string]any
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("stdout 不是纯 JSON: %v\n%s", err, out)
	}
	if len(res) != 1 {
		t.Fatalf("--limit 1 应只返回 1 条: %d", len(res))
	}
	if !strings.Contains(errOut, "还有 2 条匹配未显示") {
		t.Fatalf("应在 stderr 说明截断: %q", errOut)
	}
	// 不截断时不该出现提示。
	if _, _, errOut := runCLI(t, "", "find", "审批", "--scope", "global", "--limit", "5", "--json"); strings.Contains(errOut, "未显示") {
		t.Fatalf("未截断时不该提示: %q", errOut)
	}
	// 文本模式：提示走 stderr，不能混进 stdout。
	code, out, errOut = runCLI(t, "", "find", "审批", "--scope", "global", "--limit", "1")
	if code != 0 {
		t.Fatalf("文本模式 find 失败: %d %s", code, errOut)
	}
	if strings.Contains(out, "未显示") {
		t.Fatalf("提示不该混进 stdout:\n%s", out)
	}
	if !strings.Contains(errOut, "还有 2 条匹配未显示") {
		t.Fatalf("文本模式也应在 stderr 提示截断: %q", errOut)
	}
}

func TestFindStatsJSONAndText(t *testing.T) {
	home, _ := setup(t)
	gdir := filepath.Join(home, "global")
	if err := os.MkdirAll(gdir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a", "b", "c"} {
		body := "---\ntitle: " + name + " 审批\nwhen: 涉及审批时\n---\n\n审批流程\n"
		if err := os.WriteFile(filepath.Join(gdir, name+".md"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	// 默认 --json 仍是数组。
	code, out, errOut := runCLI(t, "", "find", "审批", "--scope", "global", "--limit", "1", "--json")
	if code != 0 || !strings.HasPrefix(strings.TrimSpace(out), "[") {
		t.Fatalf("默认 --json 应保持数组: code=%d out=%s err=%s", code, out, errOut)
	}

	// --stats 在保留 stderr 截断提示的同时，stdout 返回统计对象。
	code, out, errOut = runCLI(t, "", "find", "审批", "--scope", "global", "--limit", "1", "--stats", "--json")
	if code != 0 {
		t.Fatalf("find --stats 失败: %d %s", code, errOut)
	}
	var stats struct {
		Query     string           `json:"query"`
		Total     int              `json:"total"`
		Returned  int              `json:"returned"`
		Limit     int              `json:"limit"`
		Truncated bool             `json:"truncated"`
		Results   []map[string]any `json:"results"`
	}
	if err := json.Unmarshal([]byte(out), &stats); err != nil {
		t.Fatalf("--stats stdout 应是纯 JSON 对象: %v\n%s", err, out)
	}
	if stats.Query != "审批" || stats.Total != 3 || stats.Returned != 1 || stats.Limit != 1 || !stats.Truncated || len(stats.Results) != 1 {
		t.Fatalf("统计字段不对: %+v", stats)
	}
	if !strings.Contains(errOut, "还有 2 条匹配未显示") {
		t.Fatalf("--stats 仍应保留既有 stderr 截断提示: %q", errOut)
	}

	// 无命中时 results 必须是 [] 而不是 null；truncated=false。
	code, out, errOut = runCLI(t, "", "find", "不存在的词", "--scope", "global", "--stats", "--json")
	if code != 0 {
		t.Fatalf("无命中的 --stats 失败: %d %s", code, errOut)
	}
	if !strings.Contains(out, `"results":[]`) || !strings.Contains(out, `"total":0`) || !strings.Contains(out, `"truncated":false`) {
		t.Fatalf("无命中对象形状不对: %s", out)
	}

	// 文本模式：结果仍打到 stdout，末尾给统计行。
	code, out, errOut = runCLI(t, "", "find", "审批", "--scope", "global", "--limit", "1", "--stats")
	if code != 0 {
		t.Fatalf("文本 --stats 失败: %d %s", code, errOut)
	}
	if !strings.Contains(out, "共 3 条匹配，显示 1 条（limit 1）") {
		t.Fatalf("文本统计行缺失:\n%s", out)
	}
	if !strings.Contains(errOut, "还有 2 条匹配未显示") {
		t.Fatalf("文本截断提示缺失: %q", errOut)
	}

	// 边界 total == limit：不截断，stderr 不该有旧提示，对象 truncated=false。
	code, out, errOut = runCLI(t, "", "find", "审批", "--scope", "global", "--limit", "3", "--stats", "--json")
	if code != 0 || !strings.Contains(out, `"total":3`) || !strings.Contains(out, `"returned":3`) || !strings.Contains(out, `"truncated":false`) {
		t.Fatalf("total == limit 应未截断: code=%d out=%s err=%s", code, out, errOut)
	}
	if strings.Contains(errOut, "未显示") {
		t.Fatalf("total == limit 不该提示截断: %q", errOut)
	}

	// 多个关键词的 query 以单空格拼接，且仍作为 JSON 字段原样返回。
	code, out, errOut = runCLI(t, "", "find", "审批", "流程", "--scope", "global", "--stats", "--json")
	if code != 0 {
		t.Fatalf("多关键词 --stats 失败: %d %s", code, errOut)
	}
	var multi struct {
		Query string `json:"query"`
	}
	if err := json.Unmarshal([]byte(out), &multi); err != nil {
		t.Fatalf("多关键词 stdout 应是 JSON: %v\n%s", err, out)
	}
	if multi.Query != "审批 流程" {
		t.Fatalf("query 字段不对: %q", multi.Query)
	}

	// 文本模式无命中时也只显示统计行。
	code, out, errOut = runCLI(t, "", "find", "不存在的词", "--scope", "global", "--stats")
	if code != 0 || strings.TrimSpace(out) != "共 0 条匹配，显示 0 条（limit 8）" {
		t.Fatalf("无命中文本统计行不对: code=%d out=%q err=%s", code, out, errOut)
	}

	// --stats 是布尔参数，拒绝取值。
	if code, _, _ := runCLI(t, "", "find", "审批", "--stats=1"); code != 2 {
		t.Fatalf("--stats=1 应作为用法错误 exit 2，实际 %d", code)
	}
}
