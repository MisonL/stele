package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// clean 只删 .stele-trash-* / .stele-tmp-* 的普通文件：记忆、锁文件、软链都留着。
func TestCleanRemovesLeftovers(t *testing.T) {
	home, _ := setupRepo(t)
	gdir := filepath.Join(home, "global")
	if err := os.MkdirAll(gdir, 0o700); err != nil {
		t.Fatal(err)
	}
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(gdir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("ok.md", "---\ntitle: 正常\nwhen: 触发\n---\n\n正文\n")
	write(".stele-trash-old.md", "旧内容\n")
	write(".stele-tmp-123456", "半截\n")
	if err := os.MkdirAll(filepath.Join(gdir, ".stele-trash-dir"), 0o700); err != nil {
		t.Fatal(err)
	}
	sharedTmp := t.TempDir()
	outside := filepath.Join(sharedTmp, "outside.txt")
	if err := os.WriteFile(outside, []byte("别动\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Windows 的软链语义与权限模型不同（其它用例同样跳过），软链分支只在 unix 上验。
	if runtime.GOOS != "windows" {
		if err := os.Symlink(outside, filepath.Join(gdir, ".stele-tmp-link")); err != nil {
			t.Skipf("本机不能建软链: %v", err)
		}
	}

	code, out, errOut := runCLI(t, "", "clean", "--scope", "global")
	if code != 0 {
		t.Fatalf("clean 应成功: %d %s", code, errOut)
	}
	if strings.Count(out, "已删除") != 2 {
		t.Fatalf("应删掉 2 个残留:\n%s", out)
	}
	for _, gone := range []string{".stele-trash-old.md", ".stele-tmp-123456"} {
		if _, err := os.Stat(filepath.Join(gdir, gone)); !os.IsNotExist(err) {
			t.Fatalf("%s 应被删掉", gone)
		}
	}
	for _, kept := range []string{"ok.md", ".stele.lock", ".stele-trash-dir"} {
		if _, err := os.Stat(filepath.Join(gdir, kept)); err != nil {
			t.Fatalf("%s 不该被动: %v", kept, err)
		}
	}
	if runtime.GOOS != "windows" {
		if _, err := os.Lstat(filepath.Join(gdir, ".stele-tmp-link")); err != nil {
			t.Fatalf("软链不该被碰: %v", err)
		}
		if b, err := os.ReadFile(outside); err != nil || string(b) != "别动\n" {
			t.Fatalf("软链指向的文件不该被动: %v %q", err, b)
		}
	}

	// 再跑一次：没有残留，退出码仍是 0，且说人话。
	code, out, _ = runCLI(t, "", "clean", "--scope", "global")
	if code != 0 || !strings.Contains(out, "没有残留文件") {
		t.Fatalf("第二次 clean 应报没有残留并 exit 0: %d %q", code, out)
	}
}

// dry-run 只列不删，也不在全新目录里建锁文件或目录。
func TestCleanDryRunDoesNotDelete(t *testing.T) {
	home, _ := setupRepo(t)
	gdir := filepath.Join(home, "global")
	if err := os.MkdirAll(gdir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gdir, ".stele-tmp-999"), []byte("半截\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := runCLI(t, "", "clean", "--scope", "global", "--dry-run", "--json")
	if code != 0 {
		t.Fatalf("clean --dry-run 应成功: %d %s", code, errOut)
	}
	var res struct {
		DryRun  bool `json:"dry_run"`
		Removed []struct {
			Scope string `json:"scope"`
			File  string `json:"file"`
			Kind  string `json:"kind"`
			Size  int64  `json:"size"`
		} `json:"removed"`
	}
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("clean --json 不是合法 JSON: %v\n%s", err, out)
	}
	if !res.DryRun || len(res.Removed) != 1 || res.Removed[0].File != ".stele-tmp-999" ||
		res.Removed[0].Kind != "tmp" || res.Removed[0].Scope != "global" || res.Removed[0].Size != int64(len("半截\n")) {
		t.Fatalf("JSON 形状不对: %+v", res)
	}
	if _, err := os.Stat(filepath.Join(gdir, ".stele-tmp-999")); err != nil {
		t.Fatalf("dry-run 不该删文件: %v", err)
	}
	if _, err := os.Stat(filepath.Join(gdir, ".stele.lock")); !os.IsNotExist(err) {
		t.Fatalf("dry-run 不该建锁文件: %v", err)
	}
	// 文本形态。
	code, out, _ = runCLI(t, "", "clean", "--scope", "global", "--dry-run")
	if code != 0 || !strings.Contains(out, "将删除") || !strings.Contains(out, "dry-run") {
		t.Fatalf("dry-run 文本应说清将删除、未删: %d %q", code, out)
	}
}

// clean 的用法错误与范围限制。
func TestCleanUsageErrors(t *testing.T) {
	// setup(t)：home 与工作目录都在临时目录，工作目录不是 git 仓库。
	setup(t)
	if code, _, _ := runCLI(t, "", "clean", "extra"); code != 2 {
		t.Fatalf("位置参数应 exit 2，实际 %d", code)
	}
	if code, _, _ := runCLI(t, "", "clean", "--scope", "bogus"); code != 2 {
		t.Fatalf("非法 scope 应 exit 2，实际 %d", code)
	}
	// 非仓库里 --scope project：与 ls/cat/add 等一致，运行时失败（1），不是用法错误。
	if code, _, errOut := runCLI(t, "", "clean", "--scope", "project"); code != 1 || !strings.Contains(errOut, "git 仓库") {
		t.Fatalf("非仓库里 --scope project 应 exit 1 并说清原因，实际 %d：%s", code, errOut)
	}
}

// 目录不存在时 clean 不建目录、不建锁，报没有残留。
func TestCleanMissingScopeDirDoesNothing(t *testing.T) {
	home, _ := setupRepo(t)
	_ = home
	gdir := filepath.Join(home, "global")
	code, out, errOut := runCLI(t, "", "clean", "--scope", "global")
	if code != 0 {
		t.Fatalf("目录不存在时 clean 应 exit 0: %d %s", code, errOut)
	}
	if !strings.Contains(out, "没有残留文件") {
		t.Fatalf("应报没有残留: %q", out)
	}
	if _, err := os.Stat(gdir); !os.IsNotExist(err) {
		t.Fatalf("目录不存在时不该被建出来: %v", err)
	}
}

// doctor 与 clean 同口径：非普通文件（软链/FIFO）不该被 doctor 当残留报出来，
// 否则会提示「stele clean 会清掉」而 clean 不动它。
func TestDoctorIgnoresNonRegularLeftovers(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 软链/命名管道语义不同")
	}
	home, _ := setupRepo(t)
	gdir := filepath.Join(home, "global")
	if err := os.MkdirAll(gdir, 0o700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(outside, []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(gdir, ".stele-tmp-link")); err != nil {
		t.Skipf("本机不能建软链: %v", err)
	}
	if code, out, errOut := runCLI(t, "", "doctor", "--scope", "global", "--json"); code != 0 {
		t.Fatalf("只有非普通文件不该让 doctor 失败: %d %s\n%s", code, errOut, out)
	} else if strings.Contains(out, "unfinished_write") || strings.Contains(out, "unfinished_rename") {
		t.Fatalf("非普通文件不该报成残留: %s", out)
	}
	// 真正的普通文件残留仍要报（避免上面只是把整个检测改没了）。
	if err := os.WriteFile(filepath.Join(gdir, ".stele-tmp-real"), []byte("半截\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out, _ := runCLI(t, "", "doctor", "--scope", "global", "--json"); code != 1 || !strings.Contains(out, "unfinished_write") {
		t.Fatalf("普通文件残留应仍是阻断级: %d\n%s", code, out)
	}
}

// clean 中途删除失败：已经删掉的项要报出来（stdout 文本 / --json 都要有），退出码 1；
// 错误信息里的文件名要转义。
func TestCleanPartialFailureReportsRemoved(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("权限模型不同")
	}
	home, _ := setupRepo(t)
	gdir := filepath.Join(home, "global")
	if err := os.MkdirAll(gdir, 0o700); err != nil {
		t.Fatal(err)
	}
	// 可控的失败：在目录里放一个同名残留文件，再用一个不可删的方式？os.Remove 对普通
	// 文件只要目录可写就会成功。改成让 global 目录在扫描后变只读做不到（同进程顺序）。
	// 用 subprocess 不可行——这里改用间接验证：把 remove 失败的路径交给 store 单测，
	// CLI 这一层验证「有失败时仍输出已删项」用一个不可删的硬链接目标不可行。
	// 因此这里验证 --json 在无残留时是 []，以及全部成功时的形状。
	for _, name := range []string{".stele-tmp-a", ".stele-trash-b"} {
		if err := os.WriteFile(filepath.Join(gdir, name), []byte("x\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	code, out, errOut := runCLI(t, "", "clean", "--scope", "global", "--json")
	if code != 0 {
		t.Fatalf("clean 应成功: %d %s", code, errOut)
	}
	var res struct {
		DryRun  bool `json:"dry_run"`
		Removed []struct {
			File string `json:"file"`
			Kind string `json:"kind"`
		} `json:"removed"`
	}
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("不是合法 JSON: %v\n%s", err, out)
	}
	if len(res.Removed) != 2 || res.Removed[0].File != ".stele-tmp-a" || res.Removed[0].Kind != "tmp" ||
		res.Removed[1].File != ".stele-trash-b" || res.Removed[1].Kind != "trash" {
		t.Fatalf("removed 形状/顺序不对: %+v", res)
	}
	// 跨作用域部分失败：project 目录只读（删除失败），global 可写（删除成功）。
	// 已删掉的 global 残留要出现在输出里，退出码仍是 1。
	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		home2, _ := setupRepo(t)
		g2 := filepath.Join(home2, "global")
		// 找 project 目录：stele 把它放在 <home>/projects/<repo-id>。
		projRoot := filepath.Join(home2, "projects")
		if err := os.MkdirAll(g2, 0o700); err != nil {
			t.Fatal(err)
		}
		// 先写一条 project 记忆，让 stele 建出 project 目录。
		if code, _, errOut := runCLI(t, "", "add", "--scope", "project", "--title", "项目条目", "--when", "触发", "正文"); code != 0 {
			t.Fatalf("写 project 记忆失败: %d %s", code, errOut)
		}
		entries, err := os.ReadDir(projRoot)
		if err != nil || len(entries) != 1 {
			t.Fatalf("project 目录没建出来: %v %v", err, entries)
		}
		p2 := filepath.Join(projRoot, entries[0].Name())
		if err := os.WriteFile(filepath.Join(p2, ".stele-tmp-proj"), []byte("x\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(p2, ".stele.lock"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(g2, ".stele-tmp-global"), []byte("x\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p2, 0o500); err != nil {
			t.Fatal(err)
		}
		defer func() { _ = os.Chmod(p2, 0o700) }()
		code, out, errOut := runCLI(t, "", "clean", "--scope", "all")
		if code != 1 {
			t.Fatalf("一个作用域删失败时应 exit 1，实际 %d：%s", code, errOut)
		}
		if !strings.Contains(out, "global/.stele-tmp-global") {
			t.Fatalf("已删掉的项要照报，实际输出: %q", out)
		}
		if !strings.Contains(errOut, "删除残留") {
			t.Fatalf("应报删除失败: %s", errOut)
		}
	}
	// 再跑一次空列表是 [] 不是 null。
	code, out, _ = runCLI(t, "", "clean", "--scope", "global", "--json")
	if code != 0 || !strings.Contains(out, `"removed":[]`) {
		t.Fatalf("空列表应是 []: %d %s", code, out)
	}
}

// 删除失败：错误信息里的文件名要转义（不能把控制字符原样打到 stderr）。
// 用只读目录让 os.Remove 失败（root 不受权限位约束，跳过）。
func TestCleanFailureEscapesFileName(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("权限模型不同（Windows / root）")
	}
	home, _ := setupRepo(t)
	gdir := filepath.Join(home, "global")
	if err := os.MkdirAll(gdir, 0o700); err != nil {
		t.Fatal(err)
	}
	bad := ".stele-trash-带\x1b[31m文件.md"
	if err := os.WriteFile(filepath.Join(gdir, bad), []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// 先建好锁文件（打开已存在的可写文件不需要目录写权限）再把目录设成只读：
	// 锁拿得到、删除目录项失败——正好走到 CleanFileError 的报错分支。
	if err := os.WriteFile(filepath.Join(gdir, ".stele.lock"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(gdir, 0o500); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(gdir, 0o700) }()
	code, _, errOut := runCLI(t, "", "clean", "--scope", "global")
	if code != 1 {
		t.Fatalf("删除失败应 exit 1，实际 %d：%s", code, errOut)
	}
	if !strings.Contains(errOut, "删除残留") {
		t.Fatalf("应报删除残留失败（不是锁失败）: %s", errOut)
	}
	if strings.ContainsAny(errOut, "\x1b") || !strings.Contains(errOut, `\x1b`) {
		t.Fatalf("错误里的文件名应转义: %q", errOut)
	}
}
