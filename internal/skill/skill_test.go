package skill

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// testLayout 造一份落在临时目录里的落点，避免碰真实家目录。
func testLayout(t *testing.T) Layout {
	t.Helper()
	root := t.TempDir()
	return Layout{
		Canonical: filepath.Join(root, ".agents", "skills", DirName),
		Harnesses: []string{
			filepath.Join(root, ".claude", "skills"),
			filepath.Join(root, ".codex", "skills"),
		},
	}
}

func mustMkdir(t *testing.T, p string) {
	t.Helper()
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestInstallWritesFileAndLinks(t *testing.T) {
	l := testLayout(t)
	mustMkdir(t, l.Harnesses[0])
	mustMkdir(t, l.Harnesses[1])

	res, err := Install(l, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.Action != "installed" {
		t.Fatalf("应报告 installed，实际 %s", res.Action)
	}
	got, err := os.ReadFile(res.File)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != Content() {
		t.Fatal("写入的 SKILL.md 与内嵌内容不一致")
	}
	for _, dir := range l.Harnesses {
		link := filepath.Join(dir, DirName)
		fi, err := os.Lstat(link)
		if err != nil {
			t.Fatalf("%s 没建出来: %v", link, err)
		}
		if fi.Mode()&os.ModeSymlink == 0 {
			// Windows 无软链权限时会退化成复制目录，两种都算装上。
			if !hasMarker(link) {
				t.Fatalf("%s 既不是软链也不是带标记的复制目录", link)
			}
			continue
		}
		target, err := os.Readlink(link)
		if err != nil {
			t.Fatal(err)
		}
		if !samePath(target, l.Canonical) {
			t.Fatalf("软链指向 %s，应指向 %s", target, l.Canonical)
		}
	}
}

func TestInstallIsIdempotent(t *testing.T) {
	l := testLayout(t)
	mustMkdir(t, l.Harnesses[0])
	if _, err := Install(l, false); err != nil {
		t.Fatal(err)
	}
	res, err := Install(l, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.Action != "unchanged" {
		t.Fatalf("第二次安装应报告 unchanged，实际 %s", res.Action)
	}
	for _, rep := range res.Links {
		if rep.Action != "unchanged" && rep.Action != "skipped" {
			t.Fatalf("第二次安装不应改动 %s，实际 %s", rep.Path, rep.Action)
		}
	}
}

func TestInstallUpdatesStaleFile(t *testing.T) {
	l := testLayout(t)
	mustMkdir(t, l.Canonical)
	path := filepath.Join(l.Canonical, FileName)
	if err := os.WriteFile(path, []byte("旧版内容\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := Install(l, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.Action != "updated" {
		t.Fatalf("应报告 updated，实际 %s", res.Action)
	}
	got, _ := os.ReadFile(path)
	if string(got) != Content() {
		t.Fatal("旧内容没被更新")
	}
}

func TestInstallSkipsMissingHarnessDir(t *testing.T) {
	l := testLayout(t)
	res, err := Install(l, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, rep := range res.Links {
		if rep.Action != "skipped" {
			t.Fatalf("harness 目录不存在时应跳过，实际 %s", rep.Action)
		}
		if _, err := os.Lstat(rep.Path); !os.IsNotExist(err) {
			t.Fatalf("跳过的落点不该被创建: %s", rep.Path)
		}
	}
}

func TestInstallDoesNotTouchForeignDirectory(t *testing.T) {
	l := testLayout(t)
	mustMkdir(t, l.Harnesses[0])
	foreign := filepath.Join(l.Harnesses[0], DirName)
	mustMkdir(t, foreign)
	// 用户自己写的同名 skill：没有我们的标记，就不能动。
	own := filepath.Join(foreign, FileName)
	if err := os.WriteFile(own, []byte("用户自己写的\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := Install(l, false)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, rep := range res.Links {
		if rep.Path == foreign {
			found = true
			if rep.Action != "skipped" {
				t.Fatalf("用户目录应跳过，实际 %s", rep.Action)
			}
		}
	}
	if !found {
		t.Fatal("报告里没有那个用户目录")
	}
	got, _ := os.ReadFile(own)
	if string(got) != "用户自己写的\n" {
		t.Fatal("用户目录里的文件被改了")
	}
}

func TestInstallUpgradesManagedCopyDirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 上软链通常可用，这条测的是复制分支")
	}
	l := testLayout(t)
	mustMkdir(t, l.Harnesses[0])
	link := filepath.Join(l.Harnesses[0], DirName)
	mustMkdir(t, link)
	if err := os.WriteFile(filepath.Join(link, markerName), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(link, FileName), []byte("旧\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := Install(l, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, rep := range res.Links {
		if rep.Path == link && rep.Action != "updated" {
			t.Fatalf("带标记的复制目录应升级，实际 %s", rep.Action)
		}
	}
	got, _ := os.ReadFile(filepath.Join(link, FileName))
	if string(got) != Content() {
		t.Fatal("复制目录里的 SKILL.md 没更新")
	}
}

func TestUninstallRemovesOnlyOwnArtifacts(t *testing.T) {
	l := testLayout(t)
	mustMkdir(t, l.Harnesses[0])
	mustMkdir(t, l.Harnesses[1])
	if _, err := Install(l, false); err != nil {
		t.Fatal(err)
	}
	own := filepath.Join(l.Harnesses[0], DirName)

	// 把第二个落点换成「不属于 stele 的」：指向别处的软链；
	// 建不了软链的机器（Windows 无开发者模式）改用无标记的真实目录，
	// 两种都属于「不是我们装的」，卸载都不该动。
	foreign := filepath.Join(l.Harnesses[1], DirName)
	if err := os.Remove(foreign); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(l.Harnesses[1], "other-dir")
	mustMkdir(t, other)
	if err := os.Symlink(other, foreign); err != nil {
		mustMkdir(t, foreign)
		if err := os.WriteFile(filepath.Join(foreign, FileName), []byte("用户自己的\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	res, err := Uninstall(l, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.Action != "removed" {
		t.Fatalf("应报告 removed，实际 %s", res.Action)
	}
	if _, err := os.Stat(res.File); !os.IsNotExist(err) {
		t.Fatal("规范文件没删掉")
	}
	if _, err := os.Lstat(own); !os.IsNotExist(err) {
		t.Fatal("指向规范目录的落点没删掉")
	}
	if _, err := os.Lstat(foreign); err != nil {
		t.Fatal("不属于 stele 的落点被删了——不该动")
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatal("软链目标目录被连带删了——不该动")
	}
}

func TestUninstallKeepsModifiedFile(t *testing.T) {
	l := testLayout(t)
	mustMkdir(t, l.Canonical)
	path := filepath.Join(l.Canonical, FileName)
	if err := os.WriteFile(path, []byte("用户改过的\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := Uninstall(l, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.Action != "kept" {
		t.Fatalf("内容不一致时应保留，实际 %s", res.Action)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal("用户改过的文件被删了")
	}
}

func TestUninstallWhenAbsent(t *testing.T) {
	l := testLayout(t)
	res, err := Uninstall(l, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.Action != "absent" {
		t.Fatalf("未安装时应报告 absent，实际 %s", res.Action)
	}
}

func TestStatusReportsPresenceAndMatch(t *testing.T) {
	l := testLayout(t)
	st, err := Status(l)
	if err != nil {
		t.Fatal(err)
	}
	if st.Present {
		t.Fatal("未安装时不该报 present")
	}
	mustMkdir(t, l.Canonical)
	if err := os.WriteFile(filepath.Join(l.Canonical, FileName), []byte("旧\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err = Status(l)
	if err != nil {
		t.Fatal(err)
	}
	if !st.Present {
		t.Fatal("文件在就该报 present")
	}
	if st.Matches {
		t.Fatal("内容不一致时不该报 matches")
	}
	if _, err := Install(l, false); err != nil {
		t.Fatal(err)
	}
	st, err = Status(l)
	if err != nil {
		t.Fatal(err)
	}
	if !st.Matches {
		t.Fatal("装完内容应与内嵌一致")
	}
}

func TestDryRunWritesNothing(t *testing.T) {
	l := testLayout(t)
	mustMkdir(t, l.Harnesses[0])
	res, err := Install(l, true)
	if err != nil {
		t.Fatal(err)
	}
	if res.Action != "installed" {
		t.Fatalf("dry-run 也应报告将做什么，实际 %s", res.Action)
	}
	if !strings.Contains(res.Message, "将安装") {
		t.Fatalf("dry-run 的提示要说清楚是「将」：%q", res.Message)
	}
	if _, err := os.Stat(res.File); !os.IsNotExist(err) {
		t.Fatal("dry-run 不该写文件")
	}
}
