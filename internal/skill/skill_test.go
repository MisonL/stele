package skill

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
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

// failingSymlink 模拟「这个系统建不了软链」。用 os.ErrPermission：各平台
// 都指向「没有权限」，正好代表 Windows 没开发者模式那条路。
func failingSymlink(t *testing.T) func(string, string) error {
	t.Helper()
	return func(_, _ string) error {
		return &os.LinkError{Op: "symlink", Err: os.ErrPermission}
	}
}

func TestInstallWritesFileMarkerAndLinks(t *testing.T) {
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
	// 标记里记着我们写入内容的哈希：归属判定靠它。
	marker, err := os.ReadFile(filepath.Join(l.Canonical, markerName))
	if err != nil {
		t.Fatalf("标记文件没写: %v", err)
	}
	if strings.TrimSpace(string(marker)) != hashOf(Content()) {
		t.Fatalf("标记里的哈希不对: %q", marker)
	}
	for _, dir := range l.Harnesses {
		link := filepath.Join(dir, DirName)
		fi, err := os.Lstat(link)
		if err != nil {
			t.Fatalf("%s 没建出来: %v", link, err)
		}
		if fi.Mode()&os.ModeSymlink == 0 {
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
	before, err := os.Stat(filepath.Join(l.Canonical, FileName))
	if err != nil {
		t.Fatal(err)
	}
	res, err := Install(l, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.Action != "unchanged" {
		t.Fatalf("第二次安装应报告 unchanged，实际 %s", res.Action)
	}
	after, err := os.Stat(filepath.Join(l.Canonical, FileName))
	if err != nil {
		t.Fatal(err)
	}
	if !before.ModTime().Equal(after.ModTime()) {
		t.Fatal("内容一致时不该重写文件")
	}
}

// 覆盖旧内容前必须留备份：用户手改过的内容不能凭空消失。
func TestInstallUpdatesStaleFileAndKeepsBackup(t *testing.T) {
	l := testLayout(t)
	mustMkdir(t, l.Canonical)
	path := filepath.Join(l.Canonical, FileName)
	old := "旧版内容\n"
	if err := os.WriteFile(path, []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := Install(l, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.Action != "updated" {
		t.Fatalf("应报告 updated，实际 %s", res.Action)
	}
	if res.Backup == "" {
		t.Fatal("覆盖前应留备份")
	}
	kept, err := os.ReadFile(res.Backup)
	if err != nil {
		t.Fatalf("备份读不出来: %v", err)
	}
	if string(kept) != old {
		t.Fatalf("备份内容不对: %q", kept)
	}
	if len(res.Warnings) == 0 {
		t.Fatal("覆盖了不一样的内容，应给出警告")
	}
}

// 用户自己建的软链（指向别处）不能被接管。
func TestInstallDoesNotReplaceForeignSymlink(t *testing.T) {
	l := testLayout(t)
	mustMkdir(t, l.Harnesses[0])
	other := filepath.Join(l.Harnesses[0], "my-skill")
	mustMkdir(t, other)
	link := filepath.Join(l.Harnesses[0], DirName)
	if err := os.Symlink(other, link); err != nil {
		t.Skipf("本机不能建软链: %v", err)
	}
	res, err := Install(l, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, rep := range res.Links {
		if rep.Path == link {
			if rep.Action != "skipped" {
				t.Fatalf("外来软链应跳过，实际 %s", rep.Action)
			}
			if !strings.Contains(rep.Detail, "未改动") {
				t.Fatalf("跳过时要说清原因: %q", rep.Detail)
			}
		}
	}
	target, err := os.Readlink(link)
	if err != nil || !samePath(target, other) {
		t.Fatalf("用户的软链被改了: %v %s", err, target)
	}
}

func TestInstallDoesNotTouchForeignDirectory(t *testing.T) {
	l := testLayout(t)
	mustMkdir(t, l.Harnesses[0])
	foreign := filepath.Join(l.Harnesses[0], DirName)
	mustMkdir(t, foreign)
	own := filepath.Join(foreign, FileName)
	if err := os.WriteFile(own, []byte("用户自己写的\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := Install(l, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, rep := range res.Links {
		if rep.Path == foreign && rep.Action != "skipped" {
			t.Fatalf("用户目录应跳过，实际 %s", rep.Action)
		}
	}
	got, _ := os.ReadFile(own)
	if string(got) != "用户自己写的\n" {
		t.Fatal("用户目录里的文件被改了")
	}
}

// 软链建不了时退化成复制，并留下标记（归属靠标记判定）。
func TestInstallFallsBackToCopyWhenSymlinkUnsupported(t *testing.T) {
	l := testLayout(t)
	l.symlink = failingSymlink(t)
	mustMkdir(t, l.Harnesses[0])

	res, err := Install(l, false)
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(l.Harnesses[0], DirName)
	for _, rep := range res.Links {
		if rep.Path == link {
			if rep.Mode != "copy" {
				t.Fatalf("应退化成 copy，实际 %q", rep.Mode)
			}
			if !strings.Contains(rep.Detail, "软链") {
				t.Fatalf("退化原因要说清: %q", rep.Detail)
			}
		}
	}
	if !hasMarker(link) {
		t.Fatal("复制目录必须带标记，否则下次分不清是不是我们装的")
	}
	got, err := os.ReadFile(filepath.Join(link, FileName))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != Content() {
		t.Fatal("复制出来的 SKILL.md 与内嵌内容不一致")
	}
}

// 带标记的复制目录要能被升级（复制分支在 unix 上也必须被覆盖到）。
func TestInstallUpgradesManagedCopyDirectory(t *testing.T) {
	l := testLayout(t)
	l.symlink = failingSymlink(t)
	mustMkdir(t, l.Harnesses[0])
	if _, err := Install(l, false); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(l.Harnesses[0], DirName)
	// 模拟旧版内容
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
	// 建不了软链的机器改用无标记的真实目录，两种都不该动。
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

// 用户改过的文件不能被删。
func TestUninstallKeepsModifiedFile(t *testing.T) {
	l := testLayout(t)
	mustMkdir(t, l.Canonical)
	path := filepath.Join(l.Canonical, FileName)
	if err := os.WriteFile(path, []byte("用户改过的\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// 有标记但哈希对不上 = 用户改过
	if err := os.WriteFile(filepath.Join(l.Canonical, markerName), []byte(hashOf("别的内容\n")), 0o644); err != nil {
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
	if len(res.Warnings) == 0 {
		t.Fatal("保留用户内容要给出说明")
	}
}

// 二进制升级后（内嵌内容变了）再卸载：装的是旧版也要删掉，不能说成
// 「不是 stele 装的」——它确实是 stele 装的。
func TestUninstallRemovesOldVersionWeInstalled(t *testing.T) {
	l := testLayout(t)
	mustMkdir(t, l.Canonical)
	path := filepath.Join(l.Canonical, FileName)
	old := "旧版本内容\n"
	if err := os.WriteFile(path, []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(l.Canonical, markerName), []byte(hashOf(old)), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := Uninstall(l, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.Action != "removed" {
		t.Fatalf("旧版也该删，实际 %s（warnings=%v）", res.Action, res.Warnings)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("旧版文件没删掉")
	}
}

// 复制目录里有别的文件时，整个目录保留，不删一半。
func TestUninstallSkipsCopyDirWithExtraFiles(t *testing.T) {
	l := testLayout(t)
	l.symlink = failingSymlink(t)
	mustMkdir(t, l.Harnesses[0])
	if _, err := Install(l, false); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(l.Harnesses[0], DirName)
	extra := filepath.Join(link, "reference.md")
	if err := os.WriteFile(extra, []byte("用户放的\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := Uninstall(l, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, rep := range res.Links {
		if rep.Path == link {
			if rep.Action != "skipped" {
				t.Fatalf("有额外文件时应整目录保留，实际 %s", rep.Action)
			}
			if !strings.Contains(rep.Detail, "reference.md") {
				t.Fatalf("应列出多余的文件: %q", rep.Detail)
			}
		}
	}
	if _, err := os.Stat(extra); err != nil {
		t.Fatal("用户的文件被删了")
	}
	if _, err := os.Stat(filepath.Join(link, FileName)); err != nil {
		t.Fatal("不该出现半删状态：SKILL.md 应该还在")
	}
}

// 规范目录里有别的文件时，只删 SKILL.md，别的留下并说出来。
func TestUninstallKeepsUserFilesInCanonicalDir(t *testing.T) {
	l := testLayout(t)
	mustMkdir(t, l.Canonical)
	if _, err := Install(l, false); err != nil {
		t.Fatal(err)
	}
	extra := filepath.Join(l.Canonical, "mine.md")
	if err := os.WriteFile(extra, []byte("我的\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := Uninstall(l, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.Action != "removed" {
		t.Fatalf("应报告 removed，实际 %s", res.Action)
	}
	if _, err := os.Stat(extra); err != nil {
		t.Fatal("用户的文件被删了")
	}
	if len(res.Warnings) == 0 {
		t.Fatal("目录保留要给出说明")
	}
}

// 规范位置本身是软链（dotfiles 常见做法）时，卸载不能把用户的软链删掉。
func TestUninstallKeepsSymlinkedCanonicalDir(t *testing.T) {
	real := filepath.Join(t.TempDir(), "dotfiles-skills", DirName)
	mustMkdir(t, real)
	if _, err := Install(Layout{Canonical: real}, false); err != nil {
		t.Fatal(err)
	}
	linkParent := filepath.Join(t.TempDir(), ".agents", "skills")
	mustMkdir(t, linkParent)
	link := filepath.Join(linkParent, DirName)
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("本机不能建软链: %v", err)
	}
	res, err := Uninstall(Layout{Canonical: link}, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.Action != "removed" {
		t.Fatalf("应报告 removed，实际 %s", res.Action)
	}
	if _, err := os.Lstat(link); err != nil {
		t.Fatal("用户的软链被删了")
	}
	if _, err := os.Stat(filepath.Join(real, FileName)); !os.IsNotExist(err) {
		t.Fatal("我们自己写的文件没删掉")
	}
}

// 软链能力判断要按错误码，不按错误文本。
func TestSymlinkUnsupportedTable(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"权限不足", &os.LinkError{Op: "symlink", Err: os.ErrPermission}, true},
		{"Windows 没开发者模式", &os.LinkError{Op: "symlink", Err: syscall.Errno(1314)}, runtime.GOOS == "windows"},
		{"不支持", &os.LinkError{Op: "symlink", Err: errors.ErrUnsupported}, true},
		{"磁盘满", &os.LinkError{Op: "symlink", Err: syscall.Errno(28)}, false},
		{"路径非法", &os.LinkError{Op: "symlink", Err: syscall.Errno(20)}, false},
	}
	for _, c := range cases {
		if got := symlinkUnsupported(c.err); got != c.want {
			t.Fatalf("%s：symlinkUnsupported=%v，期望 %v", c.name, got, c.want)
		}
	}
}

func TestStatusReportsOwnership(t *testing.T) {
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
	if st.Current {
		t.Fatal("内容不一致时不该报 current")
	}
	if st.Owned {
		t.Fatal("没有标记时不该报 owned")
	}
	if _, err := Install(l, false); err != nil {
		t.Fatal(err)
	}
	st, err = Status(l)
	if err != nil {
		t.Fatal(err)
	}
	if !st.Current || !st.Owned {
		t.Fatalf("装完应报 current+owned，实际 current=%v owned=%v", st.Current, st.Owned)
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
	if _, err := os.Lstat(filepath.Join(l.Harnesses[0], DirName)); !os.IsNotExist(err) {
		t.Fatal("dry-run 不该建软链")
	}
}

// 落点只接受绝对路径：相对路径会按当前工作目录解释，等于往用户仓库里写文件。
func TestDefaultLayoutRejectsRelativePaths(t *testing.T) {
	t.Setenv("STELE_SKILL_DIR", "relative/skills/stele")
	if _, err := DefaultLayout(); err == nil {
		t.Fatal("相对路径应被拒绝")
	}
	t.Setenv("STELE_SKILL_DIR", "~/skills/stele")
	l, err := DefaultLayout()
	if err != nil {
		t.Fatal(err)
	}
	home, _ := os.UserHomeDir()
	if !strings.HasPrefix(l.Canonical, home) {
		t.Fatalf("~ 应展开成家目录，实际 %s", l.Canonical)
	}
}

// v0.4.4 的 install.sh 只拷 SKILL.md、不写标记，而内容与内嵌版逐字节相同：
// install 报 unchanged 时也必须把标记补上，否则卸载永远认不出它。
func TestInstallAddsMarkerWhenContentAlreadyCurrent(t *testing.T) {
	l := testLayout(t)
	mustMkdir(t, l.Canonical)
	path := filepath.Join(l.Canonical, FileName)
	if err := os.WriteFile(path, []byte(Content()), 0o644); err != nil {
		t.Fatal(err)
	}
	if hasMarker(l.Canonical) {
		t.Fatal("前置条件：这里不该有标记")
	}
	res, err := Install(l, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.Action != "unchanged" {
		t.Fatalf("内容一致应报 unchanged，实际 %s", res.Action)
	}
	if !hasMarker(l.Canonical) {
		t.Fatal("unchanged 时也要补标记（否则老机器卸载不掉）")
	}
	// 补上标记之后卸载应当认得它。
	res, err = Uninstall(l, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.Action != "removed" {
		t.Fatalf("补标记后应能卸载，实际 %s", res.Action)
	}
}

// 复制目录里被用户改过的 SKILL.md：卸载不能删、升级前要先备份。
func TestCopyDirModifiedContentIsKeptAndBackedUp(t *testing.T) {
	l := testLayout(t)
	l.symlink = failingSymlink(t)
	mustMkdir(t, l.Harnesses[0])
	if _, err := Install(l, false); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(l.Harnesses[0], DirName)
	edited := Content() + "\n## 我加的备注\n别删\n"
	if err := os.WriteFile(filepath.Join(link, FileName), []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}

	// 卸载：被改过 → 保留并说明
	res, err := Uninstall(l, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, rep := range res.Links {
		if rep.Path == link && rep.Action != "skipped" {
			t.Fatalf("复制目录里被改过的文件应保留，实际 %s", rep.Action)
		}
	}
	if got, _ := os.ReadFile(filepath.Join(link, FileName)); string(got) != edited {
		t.Fatal("用户改过的复制文件被删了")
	}

	// 升级：先备份再覆盖
	res, err = Install(l, false)
	if err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(link, backupName)
	got, err := os.ReadFile(backup)
	if err != nil {
		t.Fatalf("升级复制目录前应留备份: %v", err)
	}
	if string(got) != edited {
		t.Fatalf("备份里应是用户改过的内容，实际 %q", got)
	}
	found := false
	for _, rep := range res.Links {
		if rep.Path == link && rep.Action == "updated" {
			found = true
			if !strings.Contains(rep.Detail, "备份") {
				t.Fatalf("升级时要说清备份到哪了: %q", rep.Detail)
			}
		}
	}
	if !found {
		t.Fatalf("应报告复制目录被更新，实际 %+v", res.Links)
	}
}

// 复制目录「正常卸载成功」这条路径也要有测试（评审的 M9 变异能存活）。
func TestUninstallRemovesManagedCopyDir(t *testing.T) {
	l := testLayout(t)
	l.symlink = failingSymlink(t)
	mustMkdir(t, l.Harnesses[0])
	if _, err := Install(l, false); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(l.Harnesses[0], DirName)
	res, err := Uninstall(l, false)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, rep := range res.Links {
		if rep.Path == link {
			found = true
			if rep.Action != "removed" {
				t.Fatalf("复制目录应被移除，实际 %s（%s）", rep.Action, rep.Detail)
			}
		}
	}
	if !found {
		t.Fatalf("报告里没有那个复制目录: %+v", res.Links)
	}
	if _, err := os.Lstat(link); !os.IsNotExist(err) {
		t.Fatal("复制目录没删掉")
	}
}

// 软链建不了、复制也建不了时，错误里要带真实原因（不能是 <nil>）。
func TestLinkOrCopyErrorKeepsReason(t *testing.T) {
	root := t.TempDir()
	parent := filepath.Join(root, "readonly")
	mustMkdir(t, parent)
	if err := os.Chmod(parent, 0o555); err != nil {
		t.Skipf("改不了目录权限: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(parent, 0o755) })
	link := filepath.Join(parent, "stele")
	_, _, err := linkOrCopy(filepath.Join(root, "canon"), link, func(_, _ string) error {
		return &os.LinkError{Op: "symlink", Err: os.ErrPermission}
	})
	if err == nil {
		t.Skip("以 root 运行时权限拦不住（此处跳过）")
	}
	if strings.Contains(err.Error(), "<nil>") {
		t.Fatalf("错误信息里是 <nil>：%v", err)
	}
	if !strings.Contains(err.Error(), "软链不可用") {
		t.Fatalf("错误应说明软链不可用：%v", err)
	}
}

// 软链指向规范目录，但规范目录里已经没有 SKILL.md：status 要报悬空，不是 unchanged。
func TestStatusReportsDanglingSymlink(t *testing.T) {
	l := testLayout(t)
	mustMkdir(t, l.Harnesses[0])
	if _, err := Install(l, false); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(l.Canonical, FileName)); err != nil {
		t.Fatal(err)
	}
	st, err := Status(l)
	if err != nil {
		t.Fatal(err)
	}
	if st.Present {
		t.Fatal("规范文件删了就不该报 present")
	}
	for _, rep := range st.Links {
		if rep.Path == filepath.Join(l.Harnesses[0], DirName) {
			if rep.Action != "skipped" || !strings.Contains(rep.Detail, "没有 SKILL.md") {
				t.Fatalf("悬空软链应报出来，实际 %s（%s）", rep.Action, rep.Detail)
			}
		}
	}
}

// 备份每次覆盖前刷新为最新一份：用户第二次修改的内容不能被「只留第一次」丢掉。
func TestBackupRefreshesToLatestContent(t *testing.T) {
	l := testLayout(t)
	mustMkdir(t, l.Canonical)
	path := filepath.Join(l.Canonical, FileName)
	first := "第一版用户内容\n"
	if err := os.WriteFile(path, []byte(first), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Install(l, false); err != nil {
		t.Fatal(err)
	}
	second := "第二版用户内容\n"
	if err := os.WriteFile(path, []byte(second), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Install(l, false); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(l.Canonical, backupName))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != second {
		t.Fatalf("备份应是最近一次的用户内容，实际 %q", got)
	}
}

// 复制目录里只有 stele 的文件 + 用户的备份：卸载要撤掉 stele 的文件、留下备份与目录。
func TestUninstallCopyDirRemovesOwnFilesKeepsBackup(t *testing.T) {
	l := testLayout(t)
	l.symlink = failingSymlink(t)
	mustMkdir(t, l.Harnesses[0])
	if _, err := Install(l, false); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(l.Harnesses[0], DirName)
	edited := Content() + "\n## 我的备注\n"
	if err := os.WriteFile(filepath.Join(link, FileName), []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Install(l, false); err != nil { // 生成备份 + 覆盖
		t.Fatal(err)
	}
	res, err := Uninstall(l, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, rep := range res.Links {
		if rep.Path == link {
			if rep.Action != "removed" {
				t.Fatalf("应有 stele 的文件被撤掉，实际 %s（%s）", rep.Action, rep.Detail)
			}
			if !strings.Contains(rep.Detail, backupName) {
				t.Fatalf("要说明备份留在目录里: %q", rep.Detail)
			}
		}
	}
	if _, err := os.Stat(filepath.Join(link, FileName)); !os.IsNotExist(err) {
		t.Fatal("SKILL.md 应已撤掉（否则 harness 还会加载它）")
	}
	if _, err := os.Stat(filepath.Join(link, backupName)); err != nil {
		t.Fatal("用户的备份被删了")
	}
}

// 只读的规范目录上，内容一致的重复安装不该失败（标记也不需要重写）。
func TestInstallOnReadOnlyDirWhenAlreadyCurrent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 的只读属性语义不同")
	}
	l := testLayout(t)
	mustMkdir(t, l.Canonical)
	if _, err := Install(l, false); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(l.Canonical, 0o555); err != nil {
		t.Skipf("改不了目录权限: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(l.Canonical, 0o755) })
	res, err := Install(l, false)
	if err != nil {
		t.Fatalf("只读目录上的幂等安装不该失败: %v", err)
	}
	if res.Action != "unchanged" {
		t.Fatalf("应报 unchanged，实际 %s", res.Action)
	}
}

// 0.5.0 之前预发布构建写进复制目录的是固定文本标记（不含哈希）：内容正好等于
// 当前内嵌版就认作我们写的（可以撤掉）；内容不同则保留。
func TestUninstallLegacyFixedTextMarker(t *testing.T) {
	l := testLayout(t)
	mustMkdir(t, l.Canonical)
	path := filepath.Join(l.Canonical, FileName)
	if err := os.WriteFile(path, []byte(Content()), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(l.Canonical, markerName), []byte(legacyMarkerText+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := Uninstall(l, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.Action != "removed" {
		t.Fatalf("内容与内嵌版一致的预发布目录应可卸载，实际 %s", res.Action)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("文件没删掉")
	}

	// 内容不一致：没有哈希可比，保留。
	mustMkdir(t, l.Canonical)
	if err := os.WriteFile(path, []byte("用户改过的内容\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(l.Canonical, markerName), []byte(legacyMarkerText+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err = Uninstall(l, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.Action != "kept" {
		t.Fatalf("预发布标记 + 改过的内容应保留，实际 %s", res.Action)
	}
}

// status 对复制目录的粒度要和 uninstall 一致：有额外文件时两边都不能说没事。
func TestStatusReportsCopyDirExtrasAndBackup(t *testing.T) {
	l := testLayout(t)
	l.symlink = failingSymlink(t)
	mustMkdir(t, l.Harnesses[0])
	if _, err := Install(l, false); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(l.Harnesses[0], DirName)

	// 只有 stele 的文件：unchanged，不带多余说明。
	st, err := Status(l)
	if err != nil {
		t.Fatal(err)
	}
	for _, rep := range st.Links {
		if rep.Path == link && rep.Action != "unchanged" {
			t.Fatalf("干净的复制目录应报 unchanged，实际 %s（%s）", rep.Action, rep.Detail)
		}
	}

	// 目录里还有用户的备份：仍是 unchanged，但说明备份会被保留。
	backup := filepath.Join(link, backupName)
	if err := os.WriteFile(backup, []byte("旧内容\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	st, _ = Status(l)
	for _, rep := range st.Links {
		if rep.Path == link {
			if rep.Action != "unchanged" {
				t.Fatalf("只剩备份时仍应报 unchanged，实际 %s", rep.Action)
			}
			if !strings.Contains(rep.Detail, backupName) {
				t.Fatalf("应说明备份会被保留: %q", rep.Detail)
			}
		}
	}

	// 目录里还有别的用户文件：skipped，并列出文件名（与卸载一致）。
	if err := os.WriteFile(filepath.Join(link, "reference.md"), []byte("我的\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	st, _ = Status(l)
	for _, rep := range st.Links {
		if rep.Path == link {
			if rep.Action != "skipped" {
				t.Fatalf("有额外文件时应报 skipped（卸载不会动它），实际 %s", rep.Action)
			}
			if !strings.Contains(rep.Detail, "reference.md") {
				t.Fatalf("应列出多余的文件: %q", rep.Detail)
			}
		}
	}
}

// 复制目录里的 SKILL.md 读不到（权限）要报错，不能当成「没有 SKILL.md」——
// 那会让用户以为没装、或者以为装了又没了。
func TestStatusReportsUnreadableCopyDirFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 的权限位语义不同")
	}
	l := testLayout(t)
	l.symlink = failingSymlink(t)
	mustMkdir(t, l.Harnesses[0])
	if _, err := Install(l, false); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(l.Harnesses[0], DirName)
	path := filepath.Join(link, FileName)
	if err := os.Chmod(path, 0o000); err != nil {
		t.Skipf("改不了权限: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o644) })
	if os.Geteuid() == 0 {
		t.Skip("root 读得到 0000 的文件")
	}
	if _, err := Status(l); err == nil {
		t.Fatal("读不到复制目录里的 SKILL.md 时应报错，而不是当成不存在")
	}
}

// 相对软链指向规范目录（同一处）不能算「指向别处」：status 应认成自己的、
// uninstall 应能删掉它。
func TestRelativeSymlinkToCanonicalIsRecognized(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 软链语义不同")
	}
	l := testLayout(t)
	mustMkdir(t, l.Harnesses[0])
	if _, err := Install(l, false); err != nil {
		t.Fatalf("install 失败: %v", err)
	}
	// 把 .claude 的链接换成相对链接（从落点目录指向规范目录）。
	link := filepath.Join(l.Harnesses[0], DirName)
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	rel, err := filepath.Rel(filepath.Dir(link), l.Canonical)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(rel, link); err != nil {
		t.Skipf("本机不能建软链: %v", err)
	}
	rep, err := Status(l)
	if err != nil {
		t.Fatalf("status 失败: %v", err)
	}
	var found bool
	for _, lr := range rep.Links {
		if lr.Path == link {
			found = true
			if lr.Action != "unchanged" || lr.Mode != "link" {
				t.Fatalf("相对软链应认成自己的链接（unchanged/link），实际 %+v", lr)
			}
		}
	}
	if !found {
		t.Fatalf("status 里没有 %s: %+v", link, rep.Links)
	}
	res, err := Uninstall(l, false)
	if err != nil {
		t.Fatalf("uninstall 失败: %v", err)
	}
	var removed bool
	for _, lr := range res.Links {
		if lr.Path == link && lr.Action == "removed" {
			removed = true
		}
	}
	if !removed {
		t.Fatalf("uninstall 应删掉指向规范目录的相对软链: %+v", res.Links)
	}
	if _, lerr := os.Lstat(link); !os.IsNotExist(lerr) {
		t.Fatalf("卸载后软链应已删除: %v", lerr)
	}
}

// 软链目标与规范目录词法不同但实际是同一处（HOME/目录本身是软链）时也要认出来。
func TestSymlinkThroughAliasedPathIsRecognized(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 软链语义不同")
	}
	realRoot := t.TempDir()
	aliasParent := t.TempDir()
	alias := filepath.Join(aliasParent, "home")
	if err := os.Symlink(realRoot, alias); err != nil {
		t.Skipf("本机不能建软链: %v", err)
	}
	l := Layout{
		Canonical: filepath.Join(alias, ".agents", "skills", DirName),
		Harnesses: []string{filepath.Join(alias, ".claude", "skills")},
	}
	mustMkdir(t, l.Harnesses[0])
	if _, err := Install(l, false); err != nil {
		t.Fatalf("install 失败: %v", err)
	}
	// 用真实路径（不带标志软链）重建落点链接：词法不同、指向同一处。
	link := filepath.Join(l.Harnesses[0], DirName)
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	realCanonical := filepath.Join(realRoot, ".agents", "skills", DirName)
	if err := os.Symlink(realCanonical, link); err != nil {
		t.Fatalf("重建软链失败: %v", err)
	}
	rep, err := Status(l)
	if err != nil {
		t.Fatalf("status 失败: %v", err)
	}
	for _, lr := range rep.Links {
		if lr.Path == link && lr.Action != "unchanged" {
			t.Fatalf("经别名路径指向同一处的软链应认成自己的，实际 %+v", lr)
		}
	}
	// 真卸载：dry-run 不删规范目录；真跑会先删规范目录再比较链接目标，
	// 这时解析必须仍认得出别名路径（否则留下悬空软链）。
	if res, err := Uninstall(l, true); err != nil {
		t.Fatalf("uninstall --dry-run 失败: %v", err)
	} else {
		for _, lr := range res.Links {
			if lr.Path == link && lr.Action != "removed" {
				t.Fatalf("dry-run 应报 removed，实际 %+v", lr)
			}
		}
	}
	res, err := Uninstall(l, false)
	if err != nil {
		t.Fatalf("uninstall 失败: %v", err)
	}
	for _, lr := range res.Links {
		if lr.Path == link && lr.Action != "removed" {
			t.Fatalf("别名路径下真卸载应删掉软链，实际 %+v", lr)
		}
	}
	if _, lerr := os.Lstat(link); !os.IsNotExist(lerr) {
		t.Fatalf("真卸载后软链应已删除（不能留悬空链接）: %v", lerr)
	}
}

func TestEmbeddedSkillOpeningEntryIsLimited(t *testing.T) {
	content := Content()
	for _, want := range []string{
		"不带参数的 `stele` 等价于 `stele ls --scope all`",
		"列表不为空但任务需要更多线索时用 `stele find <关键词>`",
		"`--limit N`，通常 20",
	} {
		if !strings.Contains(content, want) {
			t.Fatalf("内嵌 skill 应包含 %q，实际：%s", want, content)
		}
	}

	section := strings.Index(content, "## 先跑这条")
	if section < 0 {
		t.Fatal("内嵌 skill 缺少「先跑这条」")
	}
	after := content[section:]
	const fence = "```sh\n"
	start := strings.Index(after, fence)
	if start < 0 {
		t.Fatalf("「先跑这条」后没有 sh 代码块：%s", after)
	}
	start += len(fence)
	end := strings.Index(after[start:], "\n```")
	if end < 0 {
		t.Fatalf("「先跑这条」的代码块没有闭合：%s", after[start:])
	}
	command := after[start : start+end]
	if command != "stele ls --limit 20" {
		t.Fatalf("「先跑这条」应只给限流入口，实际：%q", command)
	}
}

func TestStatusReportsOldVersion(t *testing.T) {
	l := testLayout(t)
	mustMkdir(t, l.Canonical)
	path := filepath.Join(l.Canonical, FileName)
	old := "旧版本 skill 内容\n"
	if err := os.WriteFile(path, []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(l.Canonical, markerName), []byte(hashOf(old)), 0o644); err != nil {
		t.Fatal(err)
	}

	st, err := Status(l)
	if err != nil {
		t.Fatal(err)
	}
	if !st.Present || st.Current || !st.Owned {
		t.Fatalf("应报告 stele 装的旧 skill：present=%v current=%v owned=%v", st.Present, st.Current, st.Owned)
	}
	if !strings.Contains(st.Message, "旧版本") {
		t.Fatalf("状态消息应报告旧版本: %q", st.Message)
	}
}
