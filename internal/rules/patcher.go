// Package rules 负责把 stele 的规则段写进 Agent 的共享主档。
//
// 这段逻辑原来在 install.sh 里用 python3 实现，等于给安装链加了一个宿主依赖。
// 现在它在这里：规则块随二进制内嵌，安装只依赖 stele 自己。
//
// 三条不变量：
//
//  1. 幂等：装两次结果一样，不会出现两段规则。
//  2. 可逆：卸载时若 .bak-stele 备份仍在、且主档除规则段外没被手工改过，
//     按备份逐字节还原；备份缺失或内容已被改过，退化为「内容等价」移除，
//     宁可差一个空行，也不覆盖用户的新内容。
//  3. 不越界：只动主档里带标记的那一段，其余内容一个字节都不碰。
package rules

import (
	_ "embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// StartMarker 与 EndMarker 标出规则段边界。
const (
	StartMarker = "<!-- stele:start -->"
	EndMarker   = "<!-- stele:end -->"
)

//go:embed AGENTS.md.block
var defaultBlock string

// DefaultBlock 返回内嵌的规则段内容（不含尾部换行，且统一成 LF）。
//
// 统一换行是必要的：go:embed 嵌的是检出后的工作树文件，Windows 上
// core.autocrlf=true 会把 .block 变成 CRLF。带着 CRLF 插进用户的 LF 主档，
// 第二次安装就会因为换行差异判定「内容不同」而重复改写，逐字节还原也失效。
func DefaultBlock() string {
	return normalizeEOL(defaultBlock, "\n")
}

// eolAt 判断写入点外侧文本的行终止符：先看 head 结尾，再看 tail 开头，
// 都没有就按 LF。只认 CRLF 与 LF（内容里的裸 CR 不算终止符）。
//
// 只在规则段**之外**的文本上看，这是关键：规则段是我们自己写的，拿它来投票
// 会把「旧版写脏的文件」（LF 主档 + CRLF 段）永远判成 CRLF、修不好；也会让
// 裸 CR 文档在第二次安装时被自己上次写的分隔符翻转成 CRLF，破坏幂等。
func eolAt(head, tail string) string {
	switch {
	case strings.HasSuffix(head, "\r\n"):
		return "\r\n"
	case strings.HasSuffix(head, "\n"):
		return "\n"
	case strings.HasPrefix(tail, "\r\n"):
		return "\r\n"
	case strings.HasPrefix(tail, "\n"):
		return "\n"
	}
	// 接缝处没有终止符（head 以内容结尾且 tail 为空，或接缝两侧是内容）：
	// 往外找最近的终止符，仍然只看规则段之外的文本。
	// 不这么做的话，CRLF 主档会拿到 LF 段——尤其是「卸载再装」这条日常路径：
	// 卸载会吃掉尾部的分隔空行，下一次安装的接缝就没终止符了。
	if i := strings.LastIndexByte(head, '\n'); i >= 0 {
		if i > 0 && head[i-1] == '\r' {
			return "\r\n"
		}
		return "\n"
	}
	if j := strings.IndexByte(tail, '\n'); j >= 0 {
		if j > 0 && tail[j-1] == '\r' {
			return "\r\n"
		}
		return "\n"
	}
	// 整篇都没有终止符（或文件里只有规则段）：按 LF 写，之后的安装会稳定在 LF。
	return "\n"
}

// trimSuffixEOL 按选定的 eol 裁掉结尾的行终止符，不碰内容里的裸 CR。
//
// 只裁当前 eol：CRLF 主档裁成对的 "\r\n"（留一个裸 "\r" 会被当成内容丢掉），
// LF 主档裁 "\n"（裸 "\r" 是用户内容，不能连带删掉）。
func trimSuffixEOL(s, eol string) string {
	for {
		switch {
		case eol == "\r\n" && strings.HasSuffix(s, "\r\n"):
			s = s[:len(s)-2]
		case eol != "\r\n" && strings.HasSuffix(s, "\n"):
			s = s[:len(s)-1]
		default:
			return s
		}
	}
}

// trimPrefixEOL 是 trimSuffixEOL 的镜像。
func trimPrefixEOL(s, eol string) string {
	for {
		switch {
		case eol == "\r\n" && strings.HasPrefix(s, "\r\n"):
			s = s[2:]
		case eol != "\r\n" && strings.HasPrefix(s, "\n"):
			s = s[1:]
		default:
			return s
		}
	}
}

// normalizeEOL 把 CRLF / 裸 CR 统一成 LF、去掉尾部换行，再转换成目标 eol。
func normalizeEOL(s, eol string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = strings.TrimRight(s, "\n")
	if eol == "\r\n" {
		return strings.ReplaceAll(s, "\n", "\r\n")
	}
	return s
}

// ErrBadBlock 表示规则块自身缺少标记——宁可不写，也不要写出无法再识别的段。
var ErrBadBlock = errors.New("规则块缺少边界标记")

// Action 是这次操作实际做了什么。
type Action string

const (
	ActionInserted Action = "inserted" // 首次插入
	ActionReplaced Action = "replaced" // 已有段，被整体替换
	ActionRemoved  Action = "removed"  // 移除了段
	ActionAbsent   Action = "absent"   // 目标状态已满足，无需改动
)

// Result 是一次规则段操作的结果。
type Result struct {
	Path    string `json:"path"`
	Action  Action `json:"action"`
	Changed bool   `json:"changed"`
	Backup  string `json:"backup,omitempty"`
	Offset  int    `json:"offset"`
	// CreatedDir 是这次新建的主档目录（之前不存在时创建）。
	CreatedDir string `json:"created_dir,omitempty"`
	// DryRun 与其它命令的 `dry_run` 一致：dry-run 时 changed/action 描述的是
	// 「真跑会发生什么」，脚本必须先看这个字段再决定要不要落盘。
	DryRun bool `json:"dry_run"`
	// Warning 是可选的提示（例如规则段落在 dsh 只读预算之外）；CLI 送到 stderr，
	// JSON 模式下不进 stdout。
	Warning string `json:"warning,omitempty"`
	Message string `json:"message"`
}

// harnessBudget 是 dsh / dsh-tui 只读主档的前缀字节数（docs/HARNESS.md）。
const harnessBudget = 65536

// harnessBudgetWarning 在规则段落在预算之外/被截断时返回提示；完整可见时返回空。
func harnessBudgetWarning(newText string, budget int) string {
	start := strings.Index(newText, StartMarker)
	if start < 0 {
		return ""
	}
	end := strings.Index(newText, EndMarker)
	endPos := start
	if end >= 0 {
		endPos = end + len(EndMarker)
	}
	switch {
	case start >= budget:
		return fmt.Sprintf(
			"规则段在偏移 %d 字节，超出 dsh 只读的前 %d 字节预算：dsh/dsh-tui 看不到它；建议把主档第一个二级标题前移，或换一份更短的主档",
			start, budget)
	case endPos > budget:
		return fmt.Sprintf(
			"规则段从偏移 %d 字节开始、到 %d 字节结束，跨过 dsh 只读的前 %d 字节预算：dsh/dsh-tui 只能看到前 %d 字节（没有结束标记的半截规则）；建议把主档第一个二级标题前移",
			start, endPos, budget, budget-start)
	}
	return ""
}

// Patch 计算主档的新内容。remove=true 表示移除规则段。
//
// 纯函数，不碰磁盘——这样往返性和边界情况都能直接测。文件级操作见 Apply。
func Patch(text, block string, remove bool) (out string, action Action, changed bool, err error) {
	if !remove && (!strings.Contains(block, StartMarker) || !strings.Contains(block, EndMarker)) {
		return "", "", false, fmt.Errorf("%w: %s / %s", ErrBadBlock, StartMarker, EndMarker)
	}

	starts := strings.Count(text, StartMarker)
	ends := strings.Count(text, EndMarker)

	switch {
	case starts > 1 || ends > 1:
		// 不止一组标记：分不清哪一段是 stele 的。继续写会覆盖用户内容，
		// 这里必须停下并说清楚计数，让人手工清理。
		return "", "", false, fmt.Errorf(
			"主档里有不止一组规则段标记（start %d 个、end %d 个），拒绝改写；请先手工删除多余的标记", starts, ends)

	case starts == 1 && ends == 1:
		head, rest := splitOnce(text, StartMarker)
		_, tail := splitOnce(rest, EndMarker)
		if strings.Index(text, EndMarker) < strings.Index(text, StartMarker) {
			return "", "", false, fmt.Errorf("主档里的规则段标记顺序颠倒（end 在 start 之前），请手工检查后重试")
		}
		// 换行风格只看规则段外侧的文本，再据此重写块与分隔空行。
		eol := eolAt(head, tail)
		block = normalizeEOL(block, eol)
		if remove {
			// 分隔空行只在两侧都有内容时才补：
			// 规则段在文件末尾时，尾段为空就不该凭空多出换行——
			// fuzz 用循环不变量（remove→insert→remove == remove）抓到的就是这个。
			headTrimmed := trimSuffixEOL(head, eol)
			tailTrimmed := trimPrefixEOL(tail, eol)
			var newText string
			switch {
			case strings.TrimSpace(headTrimmed) != "" && strings.TrimSpace(tailTrimmed) != "":
				// 两侧都有内容：补一个分隔空行。
				newText = headTrimmed + eol + eol + tailTrimmed
			case head != "" && strings.TrimSpace(head) == "":
				// head 只有空白：插入时保留了它，移除也原样保留。
				newText = head + tailTrimmed
			case tailTrimmed != "" && strings.TrimSpace(tailTrimmed) == "":
				// tail 只剩空白行（\v\f 这类垂直空白也是空白行）：
				// 保留原始换行结构，不把空白字符粘到正文上（fuzz 语料案例）。
				newText = headTrimmed + tail
			default:
				// 规则段在文件末尾或开头：不凭空补换行。
				newText = headTrimmed + tailTrimmed
			}
			if newText == text {
				return text, ActionAbsent, false, nil
			}
			return newText, ActionRemoved, true, nil
		}
		newText := head + block + tail
		if newText == text {
			return text, ActionAbsent, false, nil
		}
		return newText, ActionReplaced, true, nil

	case starts != ends:
		// 只有一个标记：主档被改坏或被人手删了一半。继续写只会更糟，直接停下。
		only := StartMarker
		if starts == 0 {
			only = EndMarker
		}
		return "", "", false, fmt.Errorf("主档里的规则段标记不完整（只有 %s），请手工检查后重试", only)

	case remove:
		return text, ActionAbsent, false, nil

	default:
		// 首次插入：放在第一个二级标题之前。部分 harness 只读文档开头若干字节，
		// 插在前部才能保证规则真的进得了上下文。
		// 全程用原始字节偏移，不做 split/join 重建——行级重建会在边界丢换行
		//（fuzz 语料抓到过：join(lines[:i]) 丢掉行分隔符）。
		offset := findInsertOffset(text)
		head, tail := text[:offset], text[offset:]
		eol := eolAt(head, tail)
		block = normalizeEOL(block, eol)

		var sep1 string
		switch {
		case strings.TrimSpace(head) == "":
			// head 为空或纯空白：原样保留（"\n## 标题" 与 "## 标题" 的差别
			// 在移除时无法复原，所以插入时也不能动它）。
			sep1 = head
		case strings.HasSuffix(head, eol+eol):
			sep1 = ""
		case strings.HasSuffix(head, eol):
			sep1 = eol
		default:
			// head 不以换行结尾（EOF 无换行）。
			sep1 = eol + eol
		}

		var sep2 string
		switch {
		case tail == "":
			sep2 = eol // 让文件以换行结尾
		case strings.HasPrefix(tail, eol+eol):
			sep2 = ""
		case strings.HasPrefix(tail, eol):
			sep2 = eol
		default:
			sep2 = eol + eol
		}

		return head + sep1 + block + sep2 + tail, ActionInserted, true, nil
	}
}

// findInsertOffset 返回规则段的插入字节偏移（一定落在行首或文本末尾）：
// 优先第一个二级标题的行首；没有 H2 就插到第一个段落之后（第一个空行行的行首）；
// 都没有就追加到末尾。追加到末尾会让规则段落进部分 harness 的截断区之外，
// 所以只在文档真的没有结构时才这么做。
func findInsertOffset(text string) int {
	lines := strings.SplitAfter(text, "\n") // 保留行终止符，偏移可直接累加
	offset := 0
	for i, line := range lines {
		start := offset
		offset += len(line)
		if i > 0 && strings.HasPrefix(line, "## ") {
			return start
		}
	}
	prevBlank := false
	offset = 0
	for i, line := range lines {
		start := offset
		offset += len(line)
		if i > 0 && prevBlank {
			return start
		}
		prevBlank = strings.TrimSpace(strings.TrimSuffix(line, "\n")) == ""
	}
	return len(text)
}

// splitOnce 在第一次出现 sep 处切分，返回 sep 之前与之后的内容。
func splitOnce(s, sep string) (before, after string) {
	i := strings.Index(s, sep)
	if i < 0 {
		return s, ""
	}
	return s[:i], s[i+len(sep):]
}

// Apply 对主档文件执行插入或移除，负责备份与写入。dryRun 时只算不写。
//
// 已知边界：这里没有加锁（主档不在 stele 管的目录里，借用 store 的锁会把
// 锁文件写进用户的 dotfiles）。读-改-写窗口内如果有别的进程编辑主档，
// stele 会覆盖它——安装/卸载是少见的低频操作，且失败可用 .bak-stele 恢复；
// 真正的并发编辑场景请先手工确认主档没有被别的会话打开。
func Apply(path, block string, remove, dryRun bool) (Result, error) {
	res := Result{Path: path, DryRun: dryRun}

	// 主档可能是软链（有些 harness 把 AGENTS.md 链到同一份共享文件）。
	// 临时文件 + rename 会把软链本身替换成普通文件，所以先解析真实目标。
	target, err := resolveTarget(path)
	if err != nil {
		return res, err
	}
	res.Path = target

	fi, statErr := os.Stat(target)
	if statErr != nil && !os.IsNotExist(statErr) {
		return res, statErr
	}
	exists := statErr == nil
	if exists && fi.Mode().Perm()&0o200 == 0 {
		// rename 只看目录权限，文件权限 0400 挡不住它。
		// 用户把主档设成只读通常是有意的，这里不该绕过。
		return res, fmt.Errorf("主档 %s 是只读的（%04o），拒绝改写；先 chmod u+w 或手工编辑", target, fi.Mode().Perm())
	}

	var data []byte
	if exists {
		raw, readErr := os.ReadFile(target)
		if readErr != nil {
			return res, readErr
		}
		data = raw
	}

	newText, action, changed, err := Patch(string(data), block, remove)
	res.Action = action
	res.Changed = changed
	if err != nil {
		return res, err
	}
	res.Offset = strings.Index(newText, StartMarker)

	if action == ActionAbsent {
		res.Message = "规则段状态已符合要求，无需改动"
		return res, nil
	}
	// 备份位置先查一遍：真跑时备份不是普通文件是硬失败（没法安全保存原始内容），
	// dry-run 也得报同样的错——不能 dry-run 说「将插入」而真跑失败。
	// 必须放在 restoreFromBackup 之前：对 FIFO 做 os.ReadFile 会挂死。
	// 用 Lstat 而不是 Stat：软链备份同样要拒（注释说的「不是普通文件」）。
	// 只要主档原本存在（包括 0 字节）就要查：安装时会为它写备份。
	backup := target + ".bak-stele"
	backupExists := false
	if exists {
		bfi, statErr := os.Lstat(backup)
		switch {
		case statErr == nil && bfi.Mode().IsRegular():
			backupExists = true
		case statErr == nil:
			// 备份位置不是普通文件（目录、软链、设备、FIFO）：没法安全保存原始内容。
			return res, fmt.Errorf("备份 %s 不是普通文件（%s），拒绝改写主档；先手工处理它", backup, bfi.Mode())
		case os.IsNotExist(statErr):
			// 还没备份，安装时真跑会写。
		default:
			// 备份状态未知（权限、IO 错误）就不能继续覆盖主档。
			return res, fmt.Errorf("检查备份 %s 失败: %w", backup, statErr)
		}
	}

	restoredFromBackup := false
	if remove && action == ActionRemoved && backupExists {
		if restored, ok := restoreFromBackup(backup, newText); ok {
			newText = restored
			restoredFromBackup = true
			res.Message = "已按安装前备份逐字节还原主档"
		}
	}
	// 主档所在目录：不在就不在（报出来并建掉）——「stele rules install」是
	// 独立一条命令，README 的快速开始里就是这么用的，不能要求用户先手工建目录。
	dir := filepath.Dir(target)
	if fi, dirErr := os.Stat(dir); dirErr != nil {
		if !os.IsNotExist(dirErr) {
			return res, fmt.Errorf("检查主档目录 %s 失败: %w", dir, dirErr)
		}
		// 目录还不存在：建不建得出来取决于最近那个已存在的祖先目录——
		// dry-run 也要检查它，否则「将创建目录」报得出来、真跑却 mkdir 失败。
		base, ok := nearestExistingDir(dir)
		baseFI, statErr := os.Stat(base)
		if !ok || statErr != nil {
			return res, fmt.Errorf("主档目录 %s 没有可用的上级目录（%s 不是目录）", dir, base)
		}
		if !writableByMode(baseFI) {
			return res, fmt.Errorf("主档目录 %s 建不出来：最近的上级目录 %s 不可写（%04o）", dir, base, baseFI.Mode().Perm())
		}
		if dryRun {
			res.Message = fmt.Sprintf("[dry-run] 将创建目录 %s 并把规则段插入 %s", dir, target)
			return res, nil
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return res, fmt.Errorf("创建主档目录 %s 失败: %w", dir, err)
		}
		res.CreatedDir = dir
	} else if !fi.IsDir() {
		return res, fmt.Errorf("主档目录 %s 不是目录", dir)
	} else if !writableByMode(fi) {
		// 目录不可写时 rename 一定失败——早说清楚，别等真跑时给一句裸的
		// "permission denied"（dry-run 更要提前说）。
		//
		// 模式位只在它们可信时才是代理：Windows 上的 POSIX 位是合成的，
		// root 根本不看模式位——这两种情况下别拿它当结论。
		return res, fmt.Errorf("主档目录 %s 不可写（%04o），拒绝改写；先 chmod u+w", dir, fi.Mode().Perm())
	}

	if dryRun {
		verb := map[Action]string{ActionInserted: "插入规则段到", ActionReplaced: "替换规则段于", ActionRemoved: "移除规则段于"}[action]
		res.Message = "[dry-run] 将" + verb + " " + target
		// dry-run 的 action/changed 描述的就是「真跑会发生什么」，预算警告同理：
		// 预检脚本要能在这里看到问题。
		if action != ActionRemoved {
			res.Warning = harnessBudgetWarning(newText, harnessBudget)
		}
		return res, nil
	}

	// 只有安装才留备份：卸载时的主档里带着我们刚写进去的规则段，把它当「原始版本」
	// 存成 .bak-stele 会把还原点写脏（装到新文件再卸，会得到一份带规则段的假备份）。
	// 备份只留第一次：反复重装不该覆盖掉安装前的原始版本。
	// 按 exists 而不是 len(data)>0：原本就是 0 字节的主档也要留下备份，
	// 否则卸载时它会被当成「安装新建的空文件」删掉（软链目标也会一起没）。
	if exists && !remove && !backupExists {
		if err := writePreserving(backup, data, fileMode(target)); err != nil {
			return res, fmt.Errorf("写备份失败: %w", err)
		}
		res.Backup = backup
	}

	// 移除后主档只剩空白（原本只有规则段）：删掉文件，别留一个 0 字节的 AGENTS.md。
	// 有安装前备份且还原成空串时不删——那说明安装前它就是一个空文件，原样还原。
	if remove && action == ActionRemoved && !restoredFromBackup && strings.TrimSpace(newText) == "" {
		if err := os.Remove(target); err != nil && !os.IsNotExist(err) {
			return res, fmt.Errorf("删除空主档失败: %w", err)
		}
		res.Message = fmt.Sprintf("已从 %s 移除规则段并删除空主档", target)
		return res, nil
	}

	if err := writePreserving(target, []byte(newText), fileMode(target)); err != nil {
		return res, fmt.Errorf("写主档失败: %w", err)
	}
	// dsh / dsh-tui 只读主档前 65536 字节（docs/HARNESS.md）：规则段落在预算之外
	// 时它根本看不见，而安装仍然成功——必须明确说出来。判据用「起始 + 块长」而不是
	// 只看起始：跨过 65536 的规则段会被截断（dsh 读到没有 end marker 的半截），
	// 比完全看不到更糟。
	if !remove {
		res.Warning = harnessBudgetWarning(newText, harnessBudget)
	}
	if remove {
		if !restoredFromBackup {
			res.Message = fmt.Sprintf("已从 %s 移除规则段", target)
		}
	} else {
		res.Message = fmt.Sprintf("已更新主档 %s", target)
	}
	return res, nil
}

// permAllowsWrite 按「当前身份相对于目录属主/属组」挑对应的位：
// 属主看 owner 位，属组成员看 group 位，其它人看 other 位。
// 只看 owner 位会把别人拥有的 0755 目录（/usr/local、/etc）判成「可写」。
func permAllowsWrite(perm os.FileMode, isOwner, member bool) bool {
	switch {
	case isOwner:
		return perm&0o200 != 0
	case member:
		return perm&0o020 != 0
	default:
		return perm&0o002 != 0
	}
}

// writableByMode 用权限位判断目录能不能写。
//
// 只有在权限位可信时才用：Windows 上的 POSIX 位是合成的（可写与否由 ACL 决定），
// root 也根本不看模式位，拿不到属主信息时也不下结论。这些情况下返回 true ——
// 真的写不写得了，写的那一步自己会给出真实错误（权限不足、只读卷……），
// 比拿模式位猜要准。
func writableByMode(fi os.FileInfo) bool {
	if runtime.GOOS == "windows" {
		return true
	}
	if os.Geteuid() == 0 {
		return true
	}
	return writableFor(fi, os.Geteuid(), inGroup)
}

// writableFor 是 writableByMode 去掉「当前身份」硬编码后的版本：
// 把 euid 与「是否在某个组」传进来，这样属主/属组/其它三档都能直接测。
func writableFor(fi os.FileInfo, euid int, member func(int) bool) bool {
	uid, gid, ok := dirOwner(fi)
	if !ok {
		return true
	}
	return permAllowsWrite(fi.Mode().Perm(), uid == euid, member(gid))
}

// nearestExistingDir 找出 path 最近的、已经存在的祖先目录。
// 用来判断「要新建的目录」能不能建：真正卡住的是最近那个已存在目录的写权限。
func nearestExistingDir(path string) (string, bool) {
	dir := path
	for {
		if fi, err := os.Stat(dir); err == nil {
			return dir, fi.IsDir()
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return dir, false
		}
		dir = parent
	}
}

// Status 报告主档里规则段的状态，用于排查「注入到底生效了没有」。
type Status struct {
	Path      string `json:"path"`
	Present   bool   `json:"present"`
	Offset    int    `json:"offset"`
	TotalSize int    `json:"total_size"`
	Corrupt   bool   `json:"corrupt"`
	Message   string `json:"message"`
}

// Inspect 读取主档并报告规则段状态，不写任何东西。
func Inspect(path string) (Status, error) {
	st := Status{Path: path, Offset: -1}
	target, err := resolveTarget(path)
	if err != nil {
		return st, err
	}
	st.Path = target
	data, err := os.ReadFile(target)
	if err != nil {
		if os.IsNotExist(err) {
			st.Message = "主档不存在"
			return st, nil
		}
		return st, err
	}
	text := string(data)
	st.TotalSize = len(data)
	hasStart := strings.Contains(text, StartMarker)
	hasEnd := strings.Contains(text, EndMarker)
	dup := strings.Count(text, StartMarker) > 1 || strings.Count(text, EndMarker) > 1
	// 顺序也要看：install（Patch）在 end 早于 start 时会拒绝改写，
	// status 若只数个数就会说「规则段在」——排查工具自相矛盾最容易误判。
	startIdx := strings.Index(text, StartMarker)
	endIdx := strings.Index(text, EndMarker)
	reversed := hasStart && hasEnd && endIdx < startIdx
	st.Corrupt = hasStart != hasEnd || dup || reversed
	st.Present = hasStart && hasEnd && !dup && !reversed
	st.Offset = startIdx
	switch {
	case dup:
		st.Message = "规则段标记不止一组，主档可能被改坏"
	case reversed:
		st.Message = "规则段标记顺序颠倒（end 在 start 之前），主档可能被改坏；install 会拒绝改写"
	case st.Corrupt:
		st.Message = "规则段标记不完整，主档可能被改坏"
	case st.Present:
		st.Message = fmt.Sprintf("规则段在偏移 %d，主档共 %d 字节", st.Offset, st.TotalSize)
	default:
		st.Message = "主档里没有 stele 规则段"
	}
	return st, nil
}

// resolveTarget 把主档路径解析成真实可写的文件。
// 悬空软链必须报错：否则读不到内容会被当成空文件，随后 rename 把软链换成普通文件。
func resolveTarget(path string) (string, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return path, nil
		}
		return "", err
	}
	if fi.Mode()&os.ModeSymlink == 0 {
		return path, nil
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", fmt.Errorf("主档是悬空软链 %s: %w", path, err)
	}
	return resolved, nil
}

// restoreFromBackup 在卸载时给出逐字节还原的结果。
//
// 只做「归一化后内容一致」这一种判断：说明主档除了规则段之外没被手工改过，
// 此时直接写回备份字节，连空行差异都不会留下。备份被删或内容被改过就返回 false，
// 走常规的归一化移除——宁可差一个空行，也不覆盖用户的新内容。
func restoreFromBackup(backupPath, currentRemoved string) (string, bool) {
	raw, err := os.ReadFile(backupPath)
	if err != nil {
		return "", false
	}
	// 比较时忽略所有空白行差异：insert 与 remove 的「两侧都有内容」分支对分隔空行
	// 并不严格互逆（移除会多留一个空行，fuzz 的 contentShape 口径同样只保证内容
	// 等价），按连续空行折叠仍会被这个单空行漂移挡住，导致「备份在且内容没被改过」
	// 时放弃逐字节还原。这里只比较非空行内容。
	if !sameIgnoringBlankLines(string(raw), currentRemoved) {
		return "", false
	}
	return string(raw), true
}

// sameIgnoringBlankLines 比较两段文本的非空行内容是否一致（空白行一律忽略）。
func sameIgnoringBlankLines(a, b string) bool {
	fa, fb := nonBlankLines(a), nonBlankLines(b)
	if len(fa) != len(fb) {
		return false
	}
	for i := range fa {
		if fa[i] != fb[i] {
			return false
		}
	}
	return true
}

// nonBlankLines 返回去掉空白行后的行（统一 CRLF 为 LF，仅用于比较）。
func nonBlankLines(s string) []string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	var out []string
	for _, line := range strings.Split(s, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		out = append(out, line)
	}
	return out
}

func fileMode(path string) os.FileMode {
	fi, err := os.Stat(path)
	if err != nil {
		return 0o644
	}
	return fi.Mode().Perm()
}
