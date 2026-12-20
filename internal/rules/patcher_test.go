package rules

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const sampleDoc = "# 总则\n\n第一段。\n\n## 第二部分\n\n正文。\n"

func TestPatchInsertsBeforeFirstHeading(t *testing.T) {
	out, action, changed, err := Patch(sampleDoc, DefaultBlock(), false)
	if err != nil {
		t.Fatal(err)
	}
	if action != ActionInserted || !changed {
		t.Fatalf("应报告 inserted，实际 %s changed=%v", action, changed)
	}
	i := strings.Index(out, StartMarker)
	j := strings.Index(out, "## 第二部分")
	if i < 0 || j < 0 || i > j {
		t.Fatalf("规则段应插在第一个二级标题之前：marker=%d heading=%d", i, j)
	}
	if !strings.Contains(out, "第一段。") {
		t.Fatal("原有内容被弄丢了")
	}
}

func TestPatchIsIdempotent(t *testing.T) {
	once, _, _, err := Patch(sampleDoc, DefaultBlock(), false)
	if err != nil {
		t.Fatal(err)
	}
	twice, action, changed, err := Patch(once, DefaultBlock(), false)
	if err != nil {
		t.Fatal(err)
	}
	if twice != once {
		t.Fatal("再插一次内容变了")
	}
	if action != ActionAbsent || changed {
		t.Fatalf("第二次应报告 absent，实际 %s changed=%v", action, changed)
	}
	if strings.Count(twice, StartMarker) != 1 {
		t.Fatal("规则段出现了两次")
	}
}

// 最关键的一条：装完再卸，主档必须逐字节回到原样。
func TestPatchRoundTripIsByteExact(t *testing.T) {
	installed, _, _, err := Patch(sampleDoc, DefaultBlock(), false)
	if err != nil {
		t.Fatal(err)
	}
	back, action, changed, err := Patch(installed, DefaultBlock(), true)
	if err != nil {
		t.Fatal(err)
	}
	if action != ActionRemoved || !changed {
		t.Fatalf("应报告 removed，实际 %s changed=%v", action, changed)
	}
	if back != sampleDoc {
		t.Fatalf("往返后不逐字节一致:\n--- 期望 ---\n%q\n--- 实际 ---\n%q", sampleDoc, back)
	}
}

func TestPatchRemoveWhenAbsent(t *testing.T) {
	out, action, changed, err := Patch(sampleDoc, DefaultBlock(), true)
	if err != nil {
		t.Fatal(err)
	}
	if action != ActionAbsent || changed || out != sampleDoc {
		t.Fatalf("没有规则段时不该改内容：action=%s changed=%v", action, changed)
	}
}

func TestPatchRejectsCorruptMarkers(t *testing.T) {
	broken := sampleDoc + "\n" + StartMarker + "\n半截\n"
	_, _, _, err := Patch(broken, DefaultBlock(), false)
	if err == nil {
		t.Fatal("只有一个标记时必须报错，不能继续写")
	}
	if !strings.Contains(err.Error(), "标记不完整") {
		t.Fatalf("错误信息要说清原因: %v", err)
	}
}

func TestPatchRejectsBlockWithoutMarkers(t *testing.T) {
	if _, _, _, err := Patch(sampleDoc, "没有标记的块", false); err == nil {
		t.Fatal("缺标记的块必须被拒")
	}
}

func TestPatchEmptyDocument(t *testing.T) {
	out, action, _, err := Patch("", DefaultBlock(), false)
	if err != nil {
		t.Fatal(err)
	}
	if action != ActionInserted || !strings.Contains(out, StartMarker) {
		t.Fatalf("空文档也应能插入: %s", action)
	}
}

func TestApplyBackupIsMadeOnceAndRestoreIsExact(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "AGENTS.md")
	if err := os.WriteFile(path, []byte(sampleDoc), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := Apply(path, DefaultBlock(), false, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.Action != ActionInserted {
		t.Fatalf("应插入，实际 %s", res.Action)
	}
	if res.Backup == "" {
		t.Fatal("应生成备份")
	}
	backupData, err := os.ReadFile(res.Backup)
	if err != nil || string(backupData) != sampleDoc {
		t.Fatalf("备份内容不对: %v %q", err, backupData)
	}

	// 再装一次：备份不该被覆盖，文件内容也不该变。
	before, _ := os.ReadFile(path)
	if _, err := Apply(path, DefaultBlock(), false, false); err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(path)
	if string(before) != string(after) {
		t.Fatal("重复安装改动了文件")
	}
	backupAgain, _ := os.ReadFile(res.Backup)
	if string(backupAgain) != sampleDoc {
		t.Fatal("重复安装覆盖了原始备份")
	}

	// 卸载：逐字节还原。
	if _, err := Apply(path, DefaultBlock(), true, false); err != nil {
		t.Fatal(err)
	}
	restored, _ := os.ReadFile(path)
	if string(restored) != sampleDoc {
		t.Fatalf("卸载后没有逐字节还原:\n%q", restored)
	}
}

func TestApplyKeepsFileMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 没有 POSIX 权限位：Go 的 chmod 只映射只读属性，权限断言只在 unix 上成立")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "AGENTS.md")
	if err := os.WriteFile(path, []byte(sampleDoc), 0o640); err != nil {
		t.Fatal(err)
	}
	if _, err := Apply(path, DefaultBlock(), false, false); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o640 {
		t.Fatalf("权限被改成了 %o，主档可能被别的用户读不到", fi.Mode().Perm())
	}
}

// 主档是软链时必须写真实目标，不能把软链换成普通文件。
func TestApplyFollowsSymlink(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "real.md")
	link := filepath.Join(dir, "AGENTS.md")
	if err := os.WriteFile(real, []byte(sampleDoc), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("本机不支持软链: %v", err)
	}
	if _, err := Apply(link, DefaultBlock(), false, false); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Lstat(link)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode()&os.ModeSymlink == 0 {
		t.Fatal("软链被替换成了普通文件")
	}
	content, _ := os.ReadFile(real)
	if !strings.Contains(string(content), StartMarker) {
		t.Fatal("真实目标没有被写入")
	}
}

func TestApplyDryRunDoesNotWrite(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "AGENTS.md")
	if err := os.WriteFile(path, []byte(sampleDoc), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := Apply(path, DefaultBlock(), false, true)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Message, "dry-run") {
		t.Fatalf("dry-run 应说明不写盘: %s", res.Message)
	}
	content, _ := os.ReadFile(path)
	if string(content) != sampleDoc {
		t.Fatal("dry-run 写动了文件")
	}
	if _, err := os.Stat(path + ".bak-stele"); !os.IsNotExist(err) {
		t.Fatal("dry-run 不该产生备份")
	}
}

func TestInspectReportsState(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "AGENTS.md")
	if err := os.WriteFile(path, []byte(sampleDoc), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := Inspect(path)
	if err != nil {
		t.Fatal(err)
	}
	if st.Present {
		t.Fatal("没装时不该报告存在")
	}
	if _, err := Apply(path, DefaultBlock(), false, false); err != nil {
		t.Fatal(err)
	}
	st, err = Inspect(path)
	if err != nil {
		t.Fatal(err)
	}
	if !st.Present || st.Offset < 0 {
		t.Fatalf("装完应能查到规则段: %+v", st)
	}
	if st.Offset > 4096 {
		t.Fatalf("规则段偏移 %d 太靠后，部分 harness 读不到", st.Offset)
	}
}

// 规则段内容的演进（例如新增降级说明行）也必须被卸载完整带走。
func TestPatchRoundTripWithEvolvedBlock(t *testing.T) {
	block := DefaultBlock()
	if !strings.Contains(block, "环境里没有") {
		t.Skip("当前内嵌块没有降级说明行，此用例针对该行")
	}
	installed, _, _, err := Patch(sampleDoc, block, false)
	if err != nil {
		t.Fatal(err)
	}
	back, _, _, err := Patch(installed, block, true)
	if err != nil {
		t.Fatal(err)
	}
	if back != sampleDoc {
		t.Fatalf("演进后的块卸载不干净:\n%q", back)
	}
}

// 对抗性评审发现：两对标记时静默覆盖用户内容。必须拒绝。
func TestPatchRejectsDuplicateMarkers(t *testing.T) {
	doc := "A\n" + StartMarker + "\n用户甲段\n" + EndMarker + "\n中段\n" +
		StartMarker + "\n用户乙段\n" + EndMarker + "\nD\n"
	_, _, _, err := Patch(doc, DefaultBlock(), false)
	if err == nil {
		t.Fatal("两对标记必须拒绝改写")
	}
	if !strings.Contains(err.Error(), "不止一组") {
		t.Fatalf("错误信息要说清计数: %v", err)
	}
	// 卸载同样拒绝。
	if _, _, _, err := Patch(doc, DefaultBlock(), true); err == nil {
		t.Fatal("卸载也必须拒绝两对标记")
	}
}

// 顺序颠倒（end 在 start 前）也要拒绝。
func TestPatchRejectsReversedMarkers(t *testing.T) {
	doc := "A\n" + EndMarker + "\n中间\n" + StartMarker + "\nB\n"
	if _, _, _, err := Patch(doc, DefaultBlock(), false); err == nil {
		t.Fatal("标记顺序颠倒必须拒绝")
	}
}

// 只读主档必须拒绝改写，且不改文件。
func TestApplyRefusesReadOnlyFile(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root 不受权限位约束")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "AGENTS.md")
	if err := os.WriteFile(path, []byte(sampleDoc), 0o400); err != nil {
		t.Fatal(err)
	}
	_, err := Apply(path, DefaultBlock(), false, false)
	if err == nil {
		t.Fatal("只读主档应被拒绝")
	}
	if !strings.Contains(err.Error(), "只读") {
		t.Fatalf("错误信息要说清是只读: %v", err)
	}
	got, _ := os.ReadFile(path)
	if string(got) != sampleDoc {
		t.Fatal("只读主档不该被改写")
	}
}

// 悬空软链必须报错，不能把软链换成普通文件。
func TestApplyRefusesDanglingSymlink(t *testing.T) {
	dir := t.TempDir()
	link := filepath.Join(dir, "AGENTS.md")
	if err := os.Symlink(filepath.Join(dir, "missing.md"), link); err != nil {
		t.Skipf("本机不支持软链: %v", err)
	}
	_, err := Apply(link, DefaultBlock(), false, false)
	if err == nil {
		t.Fatal("悬空软链应被拒绝")
	}
	if !strings.Contains(err.Error(), "悬空软链") {
		t.Fatalf("错误信息要说清原因: %v", err)
	}
	if fi, err := os.Lstat(link); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatal("软链本身被改动了")
	}
}

// 有备份且内容未被手工改过时，卸载必须逐字节回到备份（含退化文档形态）。
func TestUninstallRestoresBytesFromBackup(t *testing.T) {
	for name, doc := range map[string]string{
		"无尾换行":    "hello",
		"end后单换行": "# T\n\n## A\n正文\n",
		"多空行":     "# T\n\n\n\n## A\n\n\n正文\n\n\n",
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "AGENTS.md")
			if err := os.WriteFile(path, []byte(doc), 0o644); err != nil {
				t.Fatal(err)
			}
			if _, err := Apply(path, DefaultBlock(), false, false); err != nil {
				t.Fatal(err)
			}
			if _, err := Apply(path, DefaultBlock(), true, false); err != nil {
				t.Fatal(err)
			}
			got, _ := os.ReadFile(path)
			if string(got) != doc {
				t.Fatalf("未逐字节还原:\n原: %q\n回: %q", doc, got)
			}
		})
	}
}

// 备份之外用户手工加的内容不能被备份还原覆盖掉。
func TestUninstallKeepsUserEdits(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "AGENTS.md")
	if err := os.WriteFile(path, []byte(sampleDoc), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Apply(path, DefaultBlock(), false, false); err != nil {
		t.Fatal(err)
	}
	// 用户在规则段之后手工追加了一行。
	f, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	_, _ = f.WriteString("\n用户手加的行\n")
	_ = f.Close()
	if _, err := Apply(path, DefaultBlock(), true, false); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(path)
	if !strings.Contains(string(got), "用户手加的行") {
		t.Fatal("用户手工加的内容被备份还原覆盖了")
	}
}

// Inspect 必须报出重复标记。
func TestInspectReportsDuplicateMarkers(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "AGENTS.md")
	doc := "A\n" + StartMarker + "\nx\n" + EndMarker + "\n" + StartMarker + "\ny\n" + EndMarker + "\n"
	if err := os.WriteFile(path, []byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := Inspect(path)
	if err != nil {
		t.Fatal(err)
	}
	if st.Present || !st.Corrupt {
		t.Fatalf("重复标记应报 corrupt 且不算 present: %+v", st)
	}
	if !strings.Contains(st.Message, "不止一组") {
		t.Fatalf("信息要说清是不止一组: %s", st.Message)
	}
}

// 没有 H2 的文档也要插在文档前部（第一个段落之后）——
// 追加到末尾会落进部分 harness 的截断区之外。
func TestPatchInsertsAfterFirstParagraphWhenNoH2(t *testing.T) {
	doc := "# 标题\n\n正文一段，很长很长的正文。\n"
	out, action, changed, err := Patch(doc, DefaultBlock(), false)
	if err != nil {
		t.Fatal(err)
	}
	if action != ActionInserted || !changed {
		t.Fatalf("应报告 inserted: %s changed=%v", action, changed)
	}
	i := strings.Index(out, StartMarker)
	j := strings.Index(out, "正文一段")
	if i < 0 || j < 0 || i > j {
		t.Fatalf("规则段应插在正文之前：marker=%d 正文=%d", i, j)
	}
	if !strings.HasPrefix(out, "# 标题") {
		t.Fatal("文档标题被挪动了")
	}
}

// 备份检查出错（权限等）必须中止，不能静默继续覆盖主档。
func TestApplyRefusesWhenBackupUnreadable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root 不受权限位约束")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "AGENTS.md")
	if err := os.WriteFile(path, []byte(sampleDoc), 0o644); err != nil {
		t.Fatal(err)
	}
	// 备份位置被一个目录占住：既不是普通文件，也没法写备份。
	backup := path + ".bak-stele"
	if err := os.Mkdir(backup, 0o755); err != nil {
		t.Fatal(err)
	}
	_, err := Apply(path, DefaultBlock(), false, false)
	if err == nil {
		t.Fatal("备份不是普通文件时应拒绝改写")
	}
	if !strings.Contains(err.Error(), "不是普通文件") {
		t.Fatalf("错误信息要说清原因: %v", err)
	}
	got, _ := os.ReadFile(path)
	if string(got) != sampleDoc {
		t.Fatal("主档不该被改写")
	}
}

// 规则块的换行必须跟主档一致：块带 CRLF、主档是 LF 时，
// 不能把 CRLF 混着插进去（那会让「再装一次」变成有改动）。
func TestPatchNormalizesCRLFBlock(t *testing.T) {
	lfBlock := DefaultBlock()
	crlfBlock := strings.ReplaceAll(lfBlock, "\n", "\r\n")
	outLF, _, _, err := Patch(sampleDoc, lfBlock, false)
	if err != nil {
		t.Fatal(err)
	}
	outCRLF, _, _, err := Patch(sampleDoc, crlfBlock, false)
	if err != nil {
		t.Fatal(err)
	}
	if outCRLF != outLF {
		t.Fatalf("CRLF 块与 LF 块的结果应一致：\n%q\n%q", outLF, outCRLF)
	}
	if strings.Contains(outCRLF, "\r") {
		t.Fatalf("LF 主档里混进了 CR: %q", outCRLF)
	}
}

// CRLF 主档：插进去的段也是 CRLF，卸载后逐字节回到原样。
func TestPatchCRLFDocumentKeepsCRLF(t *testing.T) {
	crlfDoc := strings.ReplaceAll(sampleDoc, "\n", "\r\n")
	out, action, _, err := Patch(crlfDoc, DefaultBlock(), false)
	if err != nil {
		t.Fatal(err)
	}
	if action != ActionInserted {
		t.Fatalf("应报告 inserted，实际 %s", action)
	}
	if strings.Contains(out, "\n") && strings.Contains(strings.ReplaceAll(out, "\r\n", ""), "\n") {
		t.Fatalf("CRLF 主档里混进了裸 LF: %q", out)
	}
	back, action, _, err := Patch(out, DefaultBlock(), true)
	if err != nil {
		t.Fatal(err)
	}
	if action != ActionRemoved {
		t.Fatalf("应报告 removed，实际 %s", action)
	}
	if back != crlfDoc {
		t.Fatalf("卸载后没逐字节还原:\n原: %q\n回: %q", crlfDoc, back)
	}
}

// 内嵌块可能被检出成 CRLF（Windows 的 autocrlf）：DefaultBlock 必须归一化。
func TestDefaultBlockNormalizesEmbeddedEOL(t *testing.T) {
	orig := defaultBlock
	t.Cleanup(func() { defaultBlock = orig })
	defaultBlock = strings.ReplaceAll(orig, "\n", "\r\n")
	got := DefaultBlock()
	if strings.Contains(got, "\r") {
		t.Fatalf("DefaultBlock 里还有 CR: %q", got)
	}
	if got != strings.TrimRight(strings.ReplaceAll(orig, "\r\n", "\n"), "\n") {
		t.Fatalf("归一化后的块与 LF 版不一致:\n%q", got)
	}
}

// 文件级往返：CRLF 主档装完卸完，逐字节回到原样。
func TestApplyCRLFFileRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "AGENTS.md")
	crlfDoc := strings.ReplaceAll(sampleDoc, "\n", "\r\n")
	if err := os.WriteFile(path, []byte(crlfDoc), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Apply(path, DefaultBlock(), false, false); err != nil {
		t.Fatal(err)
	}
	if _, err := Apply(path, DefaultBlock(), true, false); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != crlfDoc {
		t.Fatalf("CRLF 主档往返后不一致:\n原: %q\n回: %q", crlfDoc, string(got))
	}
}

// 旧版在 Windows 上写脏过的主档（LF 主档 + CRLF 规则段）必须能修好：
// install 把段重写成与主档一致的 LF，uninstall 还能从备份逐字节还原。
func TestPatchHealsPollutedDocument(t *testing.T) {
	doc := sampleDoc
	crlfBlock := strings.ReplaceAll(DefaultBlock(), "\n", "\r\n")
	idx := strings.Index(doc, "## 第二部分")
	polluted := doc[:idx] + crlfBlock + "\n\n" + doc[idx:]

	out, action, changed, err := Patch(polluted, DefaultBlock(), false)
	if err != nil {
		t.Fatal(err)
	}
	if !changed || action != ActionReplaced {
		t.Fatalf("应重写脏段，实际 action=%s changed=%v", action, changed)
	}
	if strings.Contains(out, "\r") {
		t.Fatalf("LF 主档里不该再有 CR: %q", out)
	}

	// 文件级：脏掉的主档卸载后要能从备份逐字节还原。
	dir := t.TempDir()
	path := filepath.Join(dir, "AGENTS.md")
	if err := os.WriteFile(path, []byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Apply(path, DefaultBlock(), false, false); err != nil {
		t.Fatal(err)
	}
	cur, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	dirty := strings.Replace(string(cur), DefaultBlock(), crlfBlock, 1)
	if err := os.WriteFile(path, []byte(dirty), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Apply(path, DefaultBlock(), true, false); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != doc {
		t.Fatalf("脏主档卸载后没从备份逐字节还原:\n原: %q\n回: %q", doc, got)
	}
}

// 混排主档：一处 CRLF 不该决定整份文件的换行风格——看的是写入点外侧。
func TestPatchMixedDocumentUsesLocalEOL(t *testing.T) {
	doc := "# T\n\n段落里有一处 crlf\r\n第二行\n\n## S\n\n正文\n"
	out, _, _, err := Patch(doc, DefaultBlock(), false)
	if err != nil {
		t.Fatal(err)
	}
	i, j := strings.Index(out, StartMarker), strings.Index(out, EndMarker)
	if i < 0 || j < 0 {
		t.Fatal("规则段没插进去")
	}
	if strings.Contains(out[i:j], "\r") {
		t.Fatalf("块里混进了 CR: %q", out[i:j])
	}
	if n := strings.Count(out, "\r\n"); n != 1 {
		t.Fatalf("不该新增 CRLF，实际 %d 处: %q", n, out)
	}
}

// 裸 CR 文档：第二次安装必须仍然幂等（不能被自己上次写的分隔符翻转）。
func TestPatchBareCRDocumentIsIdempotent(t *testing.T) {
	for _, doc := range []string{"a\r", "a\rb\r", "## H\rbody\r"} {
		once, _, _, err := Patch(doc, DefaultBlock(), false)
		if err != nil {
			t.Fatalf("%q 首次插入失败: %v", doc, err)
		}
		twice, action, changed, err := Patch(once, DefaultBlock(), false)
		if err != nil {
			t.Fatalf("%q 二次插入失败: %v", doc, err)
		}
		if twice != once || action != ActionAbsent || changed {
			t.Fatalf("%q 二次插入不幂等:\n一次: %q\n两次: %q (action=%s)", doc, once, twice, action)
		}
	}
}

// 移除不能吃掉用户内容里的裸 CR。
func TestPatchRemoveKeepsBareCR(t *testing.T) {
	doc := "line1\rline2\r"
	installed, _, _, err := Patch(doc, DefaultBlock(), false)
	if err != nil {
		t.Fatal(err)
	}
	back, _, _, err := Patch(installed, DefaultBlock(), true)
	if err != nil {
		t.Fatal(err)
	}
	if back != doc {
		t.Fatalf("移除丢了用户内容里的裸 CR:\n原: %q\n回: %q", doc, back)
	}
}

// CRLF 主档上已有规则段（replace 路径）：装一次就稳定，再装是 absent。
func TestPatchCRLFReplacePathIsStable(t *testing.T) {
	crlfDoc := strings.ReplaceAll(sampleDoc, "\n", "\r\n")
	// 旧版写进去的是 LF 段。
	lfBlock := DefaultBlock()
	idx := strings.Index(crlfDoc, "## 第二部分")
	old := crlfDoc[:idx] + lfBlock + "\n\n" + crlfDoc[idx:]

	out, action, changed, err := Patch(old, DefaultBlock(), false)
	if err != nil {
		t.Fatal(err)
	}
	if !changed || action != ActionReplaced {
		t.Fatalf("应重写为 CRLF 段，实际 action=%s changed=%v", action, changed)
	}
	twice, action, changed, err := Patch(out, DefaultBlock(), false)
	if err != nil {
		t.Fatal(err)
	}
	if twice != out || action != ActionAbsent || changed {
		t.Fatalf("CRLF 主档上二次安装不幂等: action=%s changed=%v", action, changed)
	}
}

// CRLF 主档 + 文件末尾没有换行：往返要仍然逐字节回到原样。
func TestPatchCRLFDocumentWithoutTrailingNewline(t *testing.T) {
	doc := "# 总则\r\n\r\n第一段。\r\n\r\n## 第二部分\r\n\r\n正文。"
	installed, action, changed, err := Patch(doc, DefaultBlock(), false)
	if err != nil {
		t.Fatal(err)
	}
	if action != ActionInserted || !changed {
		t.Fatalf("应插入，实际 action=%s changed=%v", action, changed)
	}
	again, action, changed, err := Patch(installed, DefaultBlock(), false)
	if err != nil {
		t.Fatal(err)
	}
	if again != installed || action != ActionAbsent || changed {
		t.Fatalf("二次安装不幂等: action=%s changed=%v", action, changed)
	}
	back, _, _, err := Patch(installed, DefaultBlock(), true)
	if err != nil {
		t.Fatal(err)
	}
	if back != doc {
		t.Fatalf("往返后不逐字节一致:\n原: %q\n回: %q", doc, back)
	}
}

// 接缝处没有终止符时，要往外看最近的终止符：CRLF 主档不能拿到 LF 段。
func TestPatchCRLFDocWithUnterminatedJunction(t *testing.T) {
	for _, doc := range []string{
		"# Title\r\npara",
		"# Title\r\n ",
		"没有标题的文档\r\n只有正文",
	} {
		out, _, _, err := Patch(doc, DefaultBlock(), false)
		if err != nil {
			t.Fatalf("%q: %v", doc, err)
		}
		i, j := strings.Index(out, StartMarker), strings.Index(out, EndMarker)
		if i < 0 || j < 0 {
			t.Fatalf("%q 规则段没插进去", doc)
		}
		seg := out[i:j]
		if !strings.Contains(seg, "\r\n") {
			t.Fatalf("%q 的规则段应是 CRLF: %q", doc, seg)
		}
		if strings.Contains(strings.ReplaceAll(seg, "\r\n", ""), "\n") {
			t.Fatalf("%q 的规则段里混进了裸 LF: %q", doc, seg)
		}
	}
}

// 「卸载后再装」这条日常路径不能把 CRLF 主档的段翻成 LF。
func TestPatchCRLFUninstallReinstallKeepsEOL(t *testing.T) {
	doc := "没有标题的文档\r\n只有正文\r\n"
	once, _, _, err := Patch(doc, DefaultBlock(), false)
	if err != nil {
		t.Fatal(err)
	}
	removed, _, _, err := Patch(once, DefaultBlock(), true)
	if err != nil {
		t.Fatal(err)
	}
	again, _, _, err := Patch(removed, DefaultBlock(), false)
	if err != nil {
		t.Fatal(err)
	}
	i, j := strings.Index(again, StartMarker), strings.Index(again, EndMarker)
	if i < 0 || j < 0 {
		t.Fatal("规则段没插进去")
	}
	seg := again[i:j]
	if !strings.Contains(seg, "\r\n") {
		t.Fatalf("卸载再装后规则段变成了 LF: %q", seg)
	}
	if strings.Contains(strings.ReplaceAll(seg, "\r\n", ""), "\n") {
		t.Fatalf("卸载再装后规则段混进了裸 LF: %q", seg)
	}
}

// 混排主档（CRLF 与裸 LF 混在同一文件里）的接缝：纯函数拿不到「分隔空行原来
// 归谁」的信息，卸载后可能与原文差一个尾终止符——这是包注释里写明的降级
// （「宁可差一个空行，也不覆盖用户的新内容」）。文件级路径靠 .bak-stele 逐字节
// 还原，见 TestApplyCRLFFileRoundTrip / TestUninstallRestoresBytesFromBackup。
// 这里钉住纯函数路径上仍然成立的三条：用户内容不丢、装两次结果一样、卸完再装
// 后用户文本仍在。
//
// 刻意不钉字节：这一例恰好逐字节一致，但那是输入的巧合，不是契约——把它写成
// 断言等于把降级钉死成规范。
func TestPatchMixedDocumentKeepsInvariants(t *testing.T) {
	doc := "## 标题\r\n第一行\r\n\n裸 LF 行\n"
	installed, action, changed, err := Patch(doc, DefaultBlock(), false)
	if err != nil || !changed || action != ActionInserted {
		t.Fatalf("首次安装应 inserted：action=%s changed=%v err=%v", action, changed, err)
	}
	if !strings.Contains(installed, "第一行") || !strings.Contains(installed, "裸 LF 行") {
		t.Fatalf("安装后用户文本不该丢:\n%s", installed)
	}
	again, action, changed, _ := Patch(installed, DefaultBlock(), false)
	if action != ActionAbsent || changed || again != installed {
		t.Fatalf("装两次结果应一样：action=%s changed=%v", action, changed)
	}
	removed, action, _, _ := Patch(installed, DefaultBlock(), true)
	if action != ActionRemoved {
		t.Fatalf("卸载应 removed，实际 %s", action)
	}
	if !strings.Contains(removed, "第一行") || !strings.Contains(removed, "裸 LF 行") {
		t.Fatalf("卸载后用户文本不该丢: %q", removed)
	}
	// 再装一次：幂等 + 内容完整（与第一次相比最多差分隔符的换行形态）。
	reinstalled, action, _, _ := Patch(removed, DefaultBlock(), false)
	if action != ActionInserted {
		t.Fatalf("再装应 inserted，实际 %s", action)
	}
	for _, want := range []string{"第一行", "裸 LF 行", StartMarker, EndMarker} {
		if !strings.Contains(reinstalled, want) {
			t.Fatalf("再装后缺 %q:\n%s", want, reinstalled)
		}
	}
}

// 主档所在目录不存在时要建出来（README 快速开始里 stele rules install 是独立
// 一条命令，不能要求用户先手工 mkdir）；dry-run 则说清「将创建目录」而不写盘。
func TestApplyCreatesMissingParentDir(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "sub", "deeper", "AGENTS.md")
	if _, err := Apply(target, DefaultBlock(), false, false); err != nil {
		t.Fatalf("父目录不存在时应创建并安装: %v", err)
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatalf("主档应已生成: %v", err)
	}
	// dry-run：不写盘，但要说清会创建目录。
	target2 := filepath.Join(dir, "a", "b", "AGENTS.md")
	res, err := Apply(target2, DefaultBlock(), false, true)
	if err != nil {
		t.Fatalf("dry-run 不应失败: %v", err)
	}
	if !strings.Contains(res.Message, "将创建目录") {
		t.Fatalf("dry-run 应说明会创建目录: %q", res.Message)
	}
	if _, err := os.Stat(target2); err == nil {
		t.Fatal("dry-run 不该写出主档")
	}
	if _, err := os.Stat(filepath.Dir(target2)); err == nil {
		t.Fatal("dry-run 不该创建目录")
	}
}

// 目录不可写时：真跑与 dry-run 都要早说清楚，且错误只有一个前缀
// （此前是「写主档失败: 写入主档失败: open …」）。
func TestApplyRejectsUnwritableParentDir(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("权限模型不同，跳过")
	}
	dir := t.TempDir()
	ro := filepath.Join(dir, "ro")
	if err := os.MkdirAll(ro, 0o700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(ro, "AGENTS.md")
	if err := os.Chmod(ro, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(ro, 0o700) })

	for _, dry := range []bool{false, true} {
		_, err := Apply(target, DefaultBlock(), false, dry)
		if err == nil {
			t.Fatalf("目录不可写时 dry=%v 应报错", dry)
		}
		if !strings.Contains(err.Error(), "不可写") {
			t.Fatalf("错误应说清目录不可写（dry=%v）: %v", dry, err)
		}
		if strings.Contains(err.Error(), "写主档失败: 写入主档失败") {
			t.Fatalf("错误不该套两层前缀: %v", err)
		}
	}
}

// 错误前缀只能有一层：writePreserving 不加前缀，由调用方按用途包
// （写主档 / 写备份）。此前两层叠起来是「写主档失败: 写入主档失败: …」。
func TestWritePreservingDoesNotWrap(t *testing.T) {
	err := writePreserving(filepath.Join(t.TempDir(), "nope", "AGENTS.md"), []byte("x"), 0o600)
	if err == nil {
		t.Fatal("写到不存在的目录应报错")
	}
	if strings.Contains(err.Error(), "写入主档失败") {
		t.Fatalf("writePreserving 不该自己加前缀（调用方会包）: %v", err)
	}
}

// permAllowsWrite 要按「当前身份 vs 目录属主/属组」挑位：只看 owner 位会把别人
// 拥有的 0755 目录（/usr/local、/etc）判成可写。纯函数，任何平台都能测。
func TestPermAllowsWritePicksRightBits(t *testing.T) {
	cases := []struct {
		name    string
		perm    os.FileMode
		isOwner bool
		member  bool
		want    bool
	}{
		{"属主 0755 可写", 0o755, true, true, true},
		{"属主 0555 不可写", 0o555, true, true, false},
		{"非属主 0755 不可写（别人拥有的 /usr/local 就是这种）", 0o755, false, true, false},
		{"属组 0775 可写", 0o775, false, true, true},
		{"属组 0755 不可写", 0o755, false, true, false},
		{"其它 0777 可写", 0o777, false, false, true},
		{"其它 0700 不可写", 0o700, false, false, false},
	}
	for _, tc := range cases {
		if got := permAllowsWrite(tc.perm, tc.isOwner, tc.member); got != tc.want {
			t.Errorf("%s: permAllowsWrite(%04o, %v, %v) = %v，want %v",
				tc.name, tc.perm, tc.isOwner, tc.member, got, tc.want)
		}
	}
}

// writableByMode 只在权限位可信时给结论：Windows 的 POSIX 位是合成的、root 无视
// 模式位——这两种情况一律当作「可写」，真的写不写得了由写的那一步报错。
func TestWritableByModeOnlyTrustsRealModeBits(t *testing.T) {
	dir := t.TempDir()
	ro := filepath.Join(dir, "ro")
	if err := os.MkdirAll(ro, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(ro, 0o700) })
	fi, err := os.Stat(ro)
	if err != nil {
		t.Fatal(err)
	}
	got := writableByMode(fi)
	want := runtime.GOOS == "windows" || os.Geteuid() == 0
	if got != want {
		t.Fatalf("writableByMode(%04o) = %v，want %v（只有非 Windows 非 root 才看模式位）", fi.Mode().Perm(), got, want)
	}
}

// 目录不存在、且最近的上级目录不可写：dry-run 不能报「将创建目录」并 exit 0，
// 真跑会 mkdir 失败。
func TestApplyDryRunRejectsUnwritableAncestor(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("权限模型不同，跳过")
	}
	dir := t.TempDir()
	ro := filepath.Join(dir, "ro")
	if err := os.MkdirAll(ro, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(ro, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(ro, 0o700) })
	target := filepath.Join(ro, "newdir", "AGENTS.md")
	for _, dry := range []bool{true, false} {
		_, err := Apply(target, DefaultBlock(), false, dry)
		if err == nil {
			t.Fatalf("上级目录不可写时 dry=%v 应报错，不能报「将创建目录」", dry)
		}
		if !strings.Contains(err.Error(), "不可写") {
			t.Fatalf("错误应说清上级目录不可写（dry=%v）: %v", dry, err)
		}
	}
}

// Inspect（rules status）与 Patch（rules install）必须对同一份主档给出一致判断：
// 标记顺序颠倒时 install 会拒绝改写，status 不能还说「规则段在」。
func TestInspectDetectsReversedMarkers(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "AGENTS.md")
	body := "# 主档\n\n" + EndMarker + "\n规则内容\n" + StartMarker + "\n\n尾部\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := Inspect(path)
	if err != nil {
		t.Fatal(err)
	}
	if st.Present {
		t.Fatal("顺序颠倒时不该认为规则段存在")
	}
	if !st.Corrupt {
		t.Fatal("顺序颠倒属主档被改坏")
	}
	if !strings.Contains(st.Message, "顺序颠倒") {
		t.Fatalf("状态信息应说明顺序颠倒: %q", st.Message)
	}
	// install 也要拒绝（两边判断一致）。
	if _, _, _, err := Patch(body, "规则内容", false); err == nil {
		t.Fatal("顺序颠倒时 Patch 应拒绝改写")
	}
}

// dry-run 也要把关备份位置：备份不是普通文件时真跑是硬失败，dry-run 不能报「将插入」。
func TestApplyDryRunChecksBackup(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "AGENTS.md")
	if err := os.WriteFile(path, []byte("# 主档\n\n正文\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "AGENTS.md.bak-stele"), 0o700); err != nil {
		t.Fatal(err)
	}
	// 安装：备份是目录 → dry-run 就该报同样的错。
	if _, err := Apply(path, DefaultBlock(), false, true); err == nil || !strings.Contains(err.Error(), "不是普通文件") {
		t.Fatalf("install dry-run 应报备份不是普通文件，实际: %v", err)
	}
	// 卸载：主档里得有规则段才会走到备份检查。先清掉目录备份装好，再把备份换成目录。
	if err := os.Remove(filepath.Join(dir, "AGENTS.md.bak-stele")); err != nil {
		t.Fatal(err)
	}
	if _, err := Apply(path, DefaultBlock(), false, false); err != nil {
		t.Fatalf("install 失败: %v", err)
	}
	if err := os.RemoveAll(path + ".bak-stele"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path+".bak-stele", 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := Apply(path, DefaultBlock(), true, true); err == nil || !strings.Contains(err.Error(), "不是普通文件") {
		t.Fatalf("uninstall dry-run 应报备份不是普通文件，实际: %v", err)
	}
}

// 装到原本不存在的 AGENTS.md 再卸载：不留假备份、不留 0 字节主档，文案说清是移除。
func TestUninstallOfFreshInstallRemovesEmptyFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "AGENTS.md")
	if res, err := Apply(path, DefaultBlock(), false, false); err != nil {
		t.Fatalf("install 失败: %v", err)
	} else if res.Backup != "" {
		t.Fatalf("新文件安装不该写备份: %q", res.Backup)
	}
	res, err := Apply(path, DefaultBlock(), true, false)
	if err != nil {
		t.Fatalf("uninstall 失败: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("卸载后空主档应被删掉: %v", err)
	}
	if _, err := os.Stat(path + ".bak-stele"); !os.IsNotExist(err) {
		t.Fatalf("卸载不该写出 .bak-stele: %v", err)
	}
	if strings.Contains(res.Message, "已更新主档") || !strings.Contains(res.Message, "移除") {
		t.Fatalf("文案应说清是移除: %q", res.Message)
	}
}

// 原本就存在的 0 字节主档：安装会留备份，卸载应把它还原成 0 字节文件（而不是删掉）；
// 软链主档的 0 字节目标也不能被删掉。
func TestUninstallKeepsPreExistingEmptyFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "AGENTS.md")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if res, err := Apply(path, DefaultBlock(), false, false); err != nil {
		t.Fatalf("install 失败: %v", err)
	} else if res.Backup == "" {
		t.Fatal("原本存在的 0 字节主档也应写备份")
	}
	if res, err := Apply(path, DefaultBlock(), true, false); err != nil {
		t.Fatalf("uninstall 失败: %v", err)
	} else if strings.Contains(res.Message, "删除") {
		t.Fatalf("原本存在的空主档不该被删: %q", res.Message)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("卸载后空主档应还在: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("卸载后应还原为 0 字节，实际 %q", got)
	}
}

// 软链主档指向一个 0 字节文件：卸载后软链还在，目标也还在。
func TestUninstallKeepsSymlinkToEmptyFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 软链语义不同")
	}
	dir := t.TempDir()
	real := filepath.Join(dir, "real.md")
	if err := os.WriteFile(real, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "AGENTS.md")
	if err := os.Symlink(real, path); err != nil {
		t.Skipf("本机不能建软链: %v", err)
	}
	if _, err := Apply(path, DefaultBlock(), false, false); err != nil {
		t.Fatalf("install 失败: %v", err)
	}
	if _, err := Apply(path, DefaultBlock(), true, false); err != nil {
		t.Fatalf("uninstall 失败: %v", err)
	}
	if li, err := os.Lstat(path); err != nil || li.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("主档软链应保留: %v %v", li, err)
	}
	if _, err := os.Stat(real); err != nil {
		t.Fatalf("软链目标 0 字节文件应保留: %v", err)
	}
}

// 备份是软链（指向普通文件）也要拒：Lstat 不认软链为普通文件。
func TestApplyRejectsSymlinkBackup(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 软链语义不同")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "AGENTS.md")
	if err := os.WriteFile(path, []byte(sampleDoc), 0o644); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(dir, "other.txt")
	if err := os.WriteFile(other, []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, path+".bak-stele"); err != nil {
		t.Skipf("本机不能建软链: %v", err)
	}
	if _, err := Apply(path, DefaultBlock(), false, true); err == nil || !strings.Contains(err.Error(), "不是普通文件") {
		t.Fatalf("软链备份应被拒，实际: %v", err)
	}
}

// 「备份在 + 没被手工改过」时各主档形态都要逐字节还原：插入/移除的分隔空行并不严格
// 互逆（移除会多留一个空行），以前按连续空行折叠比较仍会被这个单空行漂移挡住，
// 于是这类主档静默降级成「内容等价移除」。现在比较忽略所有空白行差异。
func TestUninstallRestoresBytesForTrickyShapes(t *testing.T) {
	shapes := map[string]string{
		"h2_after_text":  "# 全局约定\n正文\n## 第一节\n内容\n",
		"h2_after_list":  "# 全局约定\n- a\n## 第一节\n内容\n",
		"h2_in_fence":    "# 全局约定\n```markdown\n## 假标题\n```\n内容\n",
		"no_trailing_nl": "# 全局约定\n正文\n## 第一节\n内容",
		"leading_blank":  "\n## 标题\n\n内容\n",
		"only_para":      "只有一段话\n",
		"empty_file":     "",
	}
	for name, src := range shapes {
		dir := t.TempDir()
		path := filepath.Join(dir, "AGENTS.md")
		if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
		res, err := Apply(path, DefaultBlock(), false, false)
		if err != nil {
			t.Fatalf("%s install: %v", name, err)
		}
		if !strings.Contains(res.Message, "已更新主档") {
			t.Fatalf("%s install 文案异常: %q", name, res.Message)
		}
		if res, err = Apply(path, DefaultBlock(), true, false); err != nil {
			t.Fatalf("%s uninstall: %v", name, err)
		}
		if !strings.Contains(res.Message, "逐字节还原") {
			t.Fatalf("%s 应走备份逐字节还原，实际 %q", name, res.Message)
		}
		got, _ := os.ReadFile(path)
		if string(got) != src {
			t.Fatalf("%s 未逐字节还原\nsrc=%q\ngot=%q", name, src, got)
		}
	}
}

// 规则段落在 dsh 只读预算（65536 字节）之外时要给出警告字段。
func TestApplyWarnsWhenOffsetBeyondHarnessBudget(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "AGENTS.md")
	big := strings.Repeat("前言内容\n", 20000) + "# 标题\n\n内容\n"
	if err := os.WriteFile(path, []byte(big), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := Apply(path, DefaultBlock(), false, false)
	if err != nil {
		t.Fatalf("install 失败: %v", err)
	}
	if res.Offset < 65536 {
		t.Fatalf("测试数据应让规则段落到预算之外: offset=%d", res.Offset)
	}
	if !strings.Contains(res.Warning, "65536") {
		t.Fatalf("应给出 dsh 预算警告: %q", res.Warning)
	}
	// 正常形态不该有警告。
	dir2 := t.TempDir()
	path2 := filepath.Join(dir2, "AGENTS.md")
	if err := os.WriteFile(path2, []byte("# 全局\n\n## 一\n\n内容\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if res, err := Apply(path2, DefaultBlock(), false, false); err != nil {
		t.Fatalf("install 失败: %v", err)
	} else if res.Warning != "" {
		t.Fatalf("正常形态不该警告: %q", res.Warning)
	}
}

// 预算警告的边界：完全在预算外 vs 跨过 65536（被截断，更糟——dsh 读到半截规则）。
func TestHarnessBudgetWarningBoundaries(t *testing.T) {
	block := DefaultBlock()
	// 正常：完整在预算内。
	if w := harnessBudgetWarning("前言\n"+block+"\n尾", 65536); w != "" {
		t.Fatalf("完整在预算内不该警告: %q", w)
	}
	// 起始在预算外。
	big := strings.Repeat("x", 70000)
	if w := harnessBudgetWarning(big+"\n"+block, 65536); !strings.Contains(w, "超出") {
		t.Fatalf("完全在预算外应报超出: %q", w)
	}
	// 跨过预算：整段长度 > 预算余量。
	pad := 65536 - 100
	if w := harnessBudgetWarning(strings.Repeat("y", pad)+"\n"+block, 65536); !strings.Contains(w, "跨过") || !strings.Contains(w, "半截") {
		t.Fatalf("跨过预算应报截断: %q", w)
	}
}

// dry-run 也要给预算警告（预检脚本要能提前看到）。
func TestApplyDryRunCarriesBudgetWarning(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "AGENTS.md")
	big := strings.Repeat("前言内容\n", 20000) + "# 标题\n\n内容\n"
	if err := os.WriteFile(path, []byte(big), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := Apply(path, DefaultBlock(), false, true)
	if err != nil {
		t.Fatalf("dry-run 失败: %v", err)
	}
	if res.Warning == "" {
		t.Fatal("dry-run 也应带预算警告")
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); string(b) != big {
		t.Fatal("dry-run 不该改文件")
	}
}

// 用户真改过内容（改一行/删一行/加一段）仍走内容等价移除，不能被备份覆盖；
// 只动空行的编辑会被当成「没改过」按备份还原——这是显式契约，钉住它。
func TestUninstallRespectsUserEdits(t *testing.T) {
	src := "# 全局约定\n正文\n\n## 第一节\n内容\n"
	cases := []struct {
		name    string
		edit    func(string) string
		restore bool   // true 表示应走「逐字节还原」
		want    string // 非还原时应保留在结果里的用户内容
	}{
		{"改一行", func(s string) string { return strings.Replace(s, "正文", "用户改过的正文", 1) }, false, "用户改过的正文"},
		{"删一行", func(s string) string { return strings.Replace(s, "正文\n", "", 1) }, false, "## 第一节"},
		{"加一段", func(s string) string { return s + "\n用户新加的一段\n" }, false, "用户新加的一段"},
		{"只加空行", func(s string) string { return strings.Replace(s, "正文\n", "正文\n\n\n", 1) }, true, ""},
	}
	for _, tc := range cases {
		dir := t.TempDir()
		path := filepath.Join(dir, "AGENTS.md")
		if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Apply(path, DefaultBlock(), false, false); err != nil {
			t.Fatalf("%s install: %v", tc.name, err)
		}
		cur, _ := os.ReadFile(path)
		if err := os.WriteFile(path, []byte(tc.edit(string(cur))), 0o600); err != nil {
			t.Fatal(err)
		}
		res, err := Apply(path, DefaultBlock(), true, false)
		if err != nil {
			t.Fatalf("%s uninstall: %v", tc.name, err)
		}
		got, _ := os.ReadFile(path)
		restored := strings.Contains(res.Message, "逐字节还原")
		if restored != tc.restore {
			t.Fatalf("%s: 期望 restore=%v，实际 %q", tc.name, tc.restore, res.Message)
		}
		if strings.Contains(string(got), StartMarker) {
			t.Fatalf("%s: 规则段应被移除", tc.name)
		}
		if tc.want != "" && !strings.Contains(string(got), tc.want) {
			t.Fatalf("%s: 用户内容被覆盖了:\n%q", tc.name, got)
		}
	}
}
