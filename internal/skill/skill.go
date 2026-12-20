// Package skill 安装与卸载 stele 的 Agent skill。
//
// skill 文件随二进制内嵌，和规则段同一个原则（ADR 0004）：安装链只依赖
// stele 自己。原先 SKILL.md 只存在于仓库里，只有 clone 过仓库的人装得上；
// 从 GitHub Release 只下二进制的用户只能自己去 raw 抓文件。
//
// 归属判定用「标记文件 + 内容哈希」，不用「内容相等」：
// 内容相等在三种情况下都不成立——二进制升级后内容就变了（卸载会把旧版
// 当成「不是 stele 装的」留着）、用户手工改过（内容不再相等，判定失效）、
// Windows 复制模式下目录与内容都可能偏离。标记里记着我们写入内容的哈希，
// 三种情况才分得清。
package skill

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"stele/internal/atomicfile"
)

//go:embed SKILL.md
var content string

// Content 返回内嵌的 skill 内容（LF 结尾规范）。
func Content() string { return content }

// DirName 是 skill 目录名，也是 harness 识别出的 skill 名。
const DirName = "stele"

// FileName 是 skill 目录里的文件名。
const FileName = "SKILL.md"

// legacyMarkerText 是 0.5.0 之前预发布构建写进复制目录的固定文本（不含哈希）。
// 那种目录没法靠哈希判断内容有没有被改过，所以只在「文件内容正好等于当前内嵌版」
// 时认作我们写的（可以撤掉），其余情况一律保留——宁可留一个旧文件。
const legacyMarkerText = "stele skill install 复制的目录"

// markerName 是「这个目录由 stele 管理」的标记文件，里面记着我们写入内容的哈希。
//
// 它同时解决三件事：区分「是我们装的」与「用户自己写的」；区分「旧版」与
// 「被改过」；以及 Windows 上软链不可用时复制出来的目录归谁所有。
const markerName = ".stele-managed"

// backupName 是覆盖前留下的备份（隐藏名：skill 目录里的 .md 会被 harness 扫到）。
// 每次覆盖「不是我们写的内容」时都会刷新它——留最新的一份，才不会在用户
// 第二次修改后把内容弄丢。
const backupName = ".stele-backup"

// Layout 是 skill 的落点。
type Layout struct {
	// Canonical 是规范安装目录，里面放 SKILL.md。
	Canonical string
	// Harnesses 是各 harness 的 skills 目录，只对存在的目录建链。
	Harnesses []string
	// symlink 便于测试注入「建不了软链」的场景（Windows 没有开发者模式时）。
	// nil 表示用 os.Symlink。
	symlink func(oldname, newname string) error
}

// linkFn 返回建软链用的函数。
func (l Layout) linkFn() func(string, string) error {
	if l.symlink != nil {
		return l.symlink
	}
	return os.Symlink
}

// DefaultLayout 解析落点：环境变量优先，其次按家目录取默认值。
//
//	STELE_SKILL_DIR      规范目录，默认 ~/.agents/skills/stele
//	STELE_CLAUDE_SKILLS  默认 ~/.claude/skills
//	STELE_CODEX_SKILLS   默认 ~/.codex/skills
//
// 只接受绝对路径：相对路径会按当前工作目录解释，等于往用户的仓库里写文件。
func DefaultLayout() (Layout, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return Layout{}, fmt.Errorf("无法确定用户主目录: %w", err)
	}
	pick := func(env, def string) (string, error) {
		raw := strings.TrimSpace(os.Getenv(env))
		if raw == "" {
			return def, nil
		}
		if raw == "~" || strings.HasPrefix(raw, "~/") {
			raw = filepath.Join(home, strings.TrimPrefix(strings.TrimPrefix(raw, "~"), "/"))
		}
		if !filepath.IsAbs(raw) {
			return "", fmt.Errorf("%s 必须是绝对路径（当前值 %q 会按当前工作目录解释）", env, raw)
		}
		clean := filepath.Clean(raw)
		// ~/ 展开成家目录本身这种写法会把 SKILL.md 写到家目录根下：拦掉。
		if clean == string(filepath.Separator) || clean == filepath.Clean(home) {
			return "", fmt.Errorf("%s 不能是根目录或家目录本身（当前值 %q）", env, raw)
		}
		return clean, nil
	}
	canonical, err := pick("STELE_SKILL_DIR", filepath.Join(home, ".agents", "skills", DirName))
	if err != nil {
		return Layout{}, err
	}
	claude, err := pick("STELE_CLAUDE_SKILLS", filepath.Join(home, ".claude", "skills"))
	if err != nil {
		return Layout{}, err
	}
	codex, err := pick("STELE_CODEX_SKILLS", filepath.Join(home, ".codex", "skills"))
	if err != nil {
		return Layout{}, err
	}
	return Layout{Canonical: canonical, Harnesses: []string{claude, codex}}, nil
}

// LinkReport 是一个 harness 落点的处理结果。
type LinkReport struct {
	Dir    string `json:"dir"`
	Path   string `json:"path"`
	Action string `json:"action"`           // installed | created | updated | unchanged | skipped | removed | absent
	Mode   string `json:"mode,omitempty"`   // link | copy
	Detail string `json:"detail,omitempty"` // 需要人知道的原因（被跳过、退化成复制）
}

// Result 是一次 install / uninstall 的结果。
type Result struct {
	Canonical string       `json:"canonical"`
	File      string       `json:"file"`
	Action    string       `json:"action"` // installed | updated | unchanged | removed | absent | kept
	Backup    string       `json:"backup,omitempty"`
	Warnings  []string     `json:"warnings,omitempty"`
	Links     []LinkReport `json:"links"`
	DryRun    bool         `json:"dry_run"`
	Message   string       `json:"message"`
}

// StatusResult 是 skill 的当前落点状态。
type StatusResult struct {
	Canonical string       `json:"canonical"`
	File      string       `json:"file"`
	Present   bool         `json:"present"`
	Current   bool         `json:"current"` // 内容与内嵌版一致
	Owned     bool         `json:"owned"`   // 标记与文件一致 → 是 stele 装的
	Links     []LinkReport `json:"links"`
	Message   string       `json:"message"`
}

// Install 写入规范目录的 SKILL.md，并把 skill 接进各 harness。
//
// 幂等：内容一致就不动 SKILL.md。规范位置的文件由本工具生成，升级时覆盖——
// 覆盖前若内容不是我们上次写的，先留一份备份（每次刷新），用户手改过的内容不会
// 凭空消失。标记缺失时会补写（v0.4.4 升上来的机器靠这一步才能卸载）。
// harness 侧：不指向规范目录的软链、没带标记的真实目录，一律不动。
func Install(l Layout, dryRun bool) (Result, error) {
	res := Result{Canonical: l.Canonical, File: filepath.Join(l.Canonical, FileName),
		DryRun: dryRun, Links: []LinkReport{}}

	outcome, err := writeSkill(l.Canonical, dryRun)
	if err != nil {
		return res, err
	}
	res.Action = outcome.action
	res.Backup = outcome.backup
	res.Warnings = append(res.Warnings, outcome.warnings...)

	for _, dir := range l.Harnesses {
		rep, err := installLink(l, dir, dryRun)
		if err != nil {
			return res, err
		}
		res.Links = append(res.Links, rep)
	}
	res.Message = installMessage(res)
	return res, nil
}

// Uninstall 移除 skill：规范目录里的文件 + 各 harness 的软链或复制目录。
//
// 只删自己放下的东西，判定看标记与内容哈希：
//   - 标记在、哈希对得上 → 是我们写的（哪怕是旧版），删。
//   - 标记在、哈希对不上 → 用户改过，保留并说明。
//   - 没有标记 → 不是我们装的，保留并说明。
func Uninstall(l Layout, dryRun bool) (Result, error) {
	res := Result{Canonical: l.Canonical, File: filepath.Join(l.Canonical, FileName),
		DryRun: dryRun, Links: []LinkReport{}}

	old, err := os.ReadFile(res.File)
	switch {
	case os.IsNotExist(err):
		res.Action = "absent"
	case err != nil:
		return res, fmt.Errorf("读取 %s 失败: %w", res.File, err)
	default:
		owned, why := ownership(l.Canonical, old)
		switch {
		case owned:
			res.Action = "removed"
			if !dryRun {
				if err := os.Remove(res.File); err != nil {
					return res, fmt.Errorf("删除 %s 失败: %w", res.File, err)
				}
				if err := os.Remove(filepath.Join(l.Canonical, markerName)); err != nil && !os.IsNotExist(err) {
					res.Warnings = append(res.Warnings,
						fmt.Sprintf("标记文件没删掉：%s（%v），请手工删除",
							filepath.Join(l.Canonical, markerName), err))
				}
				// 目录里还有别的东西就留着，并说出来。
				left, derr := dirExtras(l.Canonical)
				if derr != nil {
					res.Warnings = append(res.Warnings, fmt.Sprintf("%v", derr))
				}
				if len(left) > 0 {
					res.Warnings = append(res.Warnings,
						fmt.Sprintf("目录保留：%s 里还有 %s（请自行处理）",
							l.Canonical, strings.Join(left, "、")))
				} else if !isSymlink(l.Canonical) {
					if err := os.Remove(l.Canonical); err != nil && !os.IsNotExist(err) {
						res.Warnings = append(res.Warnings,
							fmt.Sprintf("目录保留：%s 删除失败（%v）", l.Canonical, err))
					}
				}
			}
		case why == "modified":
			res.Action = "kept"
			res.Warnings = append(res.Warnings,
				fmt.Sprintf("保留 %s：内容被改过，不是 stele 写的了", res.File))
		default:
			res.Action = "kept"
			res.Warnings = append(res.Warnings,
				fmt.Sprintf("保留 %s：没有 stele 的标记，不是我们装的", res.File))
		}
	}

	for _, dir := range l.Harnesses {
		rep, err := uninstallLink(l, dir, dryRun)
		if err != nil {
			return res, err
		}
		res.Links = append(res.Links, rep)
	}
	res.Message = uninstallMessage(res)
	return res, nil
}

// Status 报告落点状态，不写任何东西。
func Status(l Layout) (StatusResult, error) {
	st := StatusResult{Canonical: l.Canonical, File: filepath.Join(l.Canonical, FileName),
		Links: []LinkReport{}}
	old, err := os.ReadFile(st.File)
	switch {
	case os.IsNotExist(err):
		st.Message = "skill 未安装"
	case err != nil:
		return st, fmt.Errorf("读取 %s 失败: %w", st.File, err)
	default:
		st.Present = true
		st.Current = string(old) == content
		owned, why := ownership(l.Canonical, old)
		st.Owned = owned
		switch {
		case st.Current && owned:
			st.Message = "skill 已安装，内容与当前版本一致"
		case st.Current:
			st.Message = "skill 已安装且内容与当前版本一致，但没有 stele 的标记；" +
				"跑一次 stele skill install 补上，否则 stele skill uninstall 认不出它"
		case owned:
			st.Message = "skill 已安装，是旧版本（stele 装的），跑一次 stele skill install 即可升级"
		case why == "modified":
			st.Message = "skill 已安装，但内容被改过（不是 stele 写的了）"
		default:
			st.Message = "skill 已安装，但不是 stele 装的（没有标记）"
		}
	}
	for _, dir := range l.Harnesses {
		rep, err := statusLink(l, dir)
		if err != nil {
			return st, err
		}
		st.Links = append(st.Links, rep)
	}
	return st, nil
}

// writeOutcome 是一次「把内嵌内容写进某目录」的结果。
type writeOutcome struct {
	action   string // installed | updated | unchanged
	backup   string
	warnings []string
}

// writeSkill 把内嵌的 SKILL.md 写进 dir，并保证标记与内容对齐。
//
// 三条规则：
//   - 内容已经是最新的 → 不动 SKILL.md，但标记照旧补齐：老版本 install.sh 装出来的
//     机器没有标记，不补上，卸载就认不出这是我们写的文件（v0.4.4 升上来的每台都中招）。
//   - 标记哈希对得上当前文件 → 是我们上次写的（可能是旧版）→ 直接升级。
//   - 对不上或没标记 → 可能是用户改过，也可能是老版本装的 → 先备份再覆盖。
func writeSkill(dir string, dryRun bool) (writeOutcome, error) {
	out := writeOutcome{}
	file := filepath.Join(dir, FileName)
	cur, err := os.ReadFile(file)
	switch {
	case os.IsNotExist(err):
		out.action = "installed"
	case err != nil:
		return out, fmt.Errorf("读取 %s 失败: %w", file, err)
	case string(cur) == content:
		out.action = "unchanged"
	default:
		out.action = "updated"
	}

	if out.action == "updated" {
		owned, _ := ownership(dir, cur)
		if !owned {
			out.backup = filepath.Join(dir, backupName)
			if dryRun {
				out.warnings = append(out.warnings,
					fmt.Sprintf("原内容不是 stele 写的：将备份到 %s 后覆盖", out.backup))
			} else if werr := writeFile(out.backup, cur, 0o644); werr != nil {
				return out, fmt.Errorf("备份 %s 失败: %w", out.backup, werr)
			} else {
				out.warnings = append(out.warnings,
					fmt.Sprintf("原内容不是 stele 写的，已备份到 %s", out.backup))
			}
		}
	}
	if dryRun {
		return out, nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return out, fmt.Errorf("创建 %s 失败: %w", dir, err)
	}
	if out.action != "unchanged" {
		if err := writeFile(file, []byte(content), 0o644); err != nil {
			return out, fmt.Errorf("写入 %s 失败: %w", file, err)
		}
	}
	marker := filepath.Join(dir, markerName)
	want := hashOf(content)
	if raw, err := os.ReadFile(marker); err != nil || strings.TrimSpace(string(raw)) != want {
		if err := writeFile(marker, []byte(want), 0o644); err != nil {
			return out, fmt.Errorf("写入 %s 标记失败: %w", dir, err)
		}
	}
	return out, nil
}

// ownership 判断目录是不是 stele 管的、以及文件有没有被改过。
//
// 返回 (是否归我们, 原因)。原因取值："ok"（是我们写的）、"modified"（标记在
// 但内容被改过）、"foreign"（没有标记）。
func ownership(dir string, file []byte) (bool, string) {
	raw, err := os.ReadFile(filepath.Join(dir, markerName))
	if err != nil {
		return false, "foreign"
	}
	recorded := strings.TrimSpace(string(raw))
	if recorded == "" {
		return false, "foreign"
	}
	if recorded == hashOf(string(file)) {
		return true, "ok"
	}
	if recorded == legacyMarkerText && string(file) == content {
		// 预发布构建留下的标记：没有哈希可比，内容一致才认。
		return true, "ok"
	}
	return false, "modified"
}

// hashOf 算内容的哈希，写进标记文件。
func hashOf(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// installLink 把一个 harness 的 skills 目录接上规范 skill。
func installLink(l Layout, dir string, dryRun bool) (LinkReport, error) {
	rep := LinkReport{Dir: dir, Path: filepath.Join(dir, DirName)}
	fi, err := os.Lstat(rep.Path)
	switch {
	case err != nil && os.IsNotExist(err):
		if !dirExists(dir) {
			rep.Action = "skipped"
			rep.Detail = "该 harness 不存在（目录缺失），不创建"
			return rep, nil
		}
		rep.Action = "created"
		if dryRun {
			rep.Mode = "link"
			rep.Detail = "将建立软链；系统不支持软链时改为复制一份"
			return rep, nil
		}
		mode, detail, lerr := linkOrCopy(l.Canonical, rep.Path, l.linkFn())
		rep.Mode, rep.Detail = mode, detail
		return rep, lerr

	case err != nil:
		return rep, fmt.Errorf("检查 %s 失败: %w", rep.Path, err)

	case fi.Mode()&os.ModeSymlink != 0:
		target, rerr := os.Readlink(rep.Path)
		switch {
		case rerr != nil:
			rep.Action = "skipped"
			rep.Detail = "已存在软链但读不出目标，未改动"
		case samePath(absLinkTarget(rep.Path, target), l.Canonical):
			rep.Action, rep.Mode = "unchanged", "link"
		default:
			// 指向别处的软链是用户自己建的：不接管，也不删。
			rep.Action = "skipped"
			rep.Detail = fmt.Sprintf("已存在指向别处的软链（%s），未改动；要接管请先移走它", target)
		}
		return rep, nil

	default:
		// 真实目录：只有带我们标记的才升级，否则是用户自己的东西。
		if !hasMarker(rep.Path) {
			rep.Action = "skipped"
			rep.Detail = "已存在同名真实目录，不是 stele 装的，未改动"
			return rep, nil
		}
		// 带标记的目录归我们管，但里面的文件可能被用户改过：
		// 交给 writeSkill 统一判定（不是我们写的内容就先备份再覆盖）。
		outcome, err := writeSkill(rep.Path, dryRun)
		if err != nil {
			return rep, err
		}
		rep.Action, rep.Mode = outcome.action, "copy"
		if len(outcome.warnings) > 0 {
			rep.Detail = strings.Join(outcome.warnings, "；")
		}
		return rep, nil
	}
}

// linkOrCopy 优先建软链；建不了（Windows 无权限）退化成复制。
//
// symlink 可注入：测试用它在不支持软链的路径上确定性地走复制分支。
func linkOrCopy(canonical, link string, symlink func(string, string) error) (mode, detail string, err error) {
	if serr := symlink(canonical, link); serr == nil {
		return "link", "", nil
	} else if !symlinkUnsupported(serr) {
		return "link", "", fmt.Errorf("创建软链 %s → %s 失败: %w", link, canonical, serr)
	} else if mkErr := os.MkdirAll(link, 0o755); mkErr != nil {
		return "copy", "", fmt.Errorf("软链不可用（%v），建复制目录也失败: %w", serr, mkErr)
	} else if wErr := writeFile(filepath.Join(link, FileName), []byte(content), 0o644); wErr != nil {
		return "copy", "", fmt.Errorf("软链不可用（%v），复制 SKILL.md 失败: %w", serr, wErr)
	} else if wErr := writeFile(filepath.Join(link, markerName), []byte(hashOf(content)), 0o644); wErr != nil {
		return "copy", "", fmt.Errorf("软链不可用（%v），写标记失败: %w", serr, wErr)
	}
	return "copy", "无法创建软链（Windows 需开发者模式或管理员），已改为复制一份", nil
}

// symlinkUnsupported 判断错误是不是「这个系统/权限下不让建软链」。
// 别的错误（磁盘满、路径非法）不能吞掉退化成复制。
func symlinkUnsupported(err error) bool {
	if errors.Is(err, os.ErrPermission) {
		return true
	}
	if errors.Is(err, errors.ErrUnsupported) {
		return true
	}
	return privilegeNotHeld(err)
}

// uninstallLink 移除一个 harness 落点，只删我们自己放下的东西。
func uninstallLink(l Layout, dir string, dryRun bool) (LinkReport, error) {
	rep := LinkReport{Dir: dir, Path: filepath.Join(dir, DirName)}
	fi, err := os.Lstat(rep.Path)
	switch {
	case err != nil && os.IsNotExist(err):
		rep.Action = "absent"
		return rep, nil
	case err != nil:
		return rep, fmt.Errorf("检查 %s 失败: %w", rep.Path, err)
	case fi.Mode()&os.ModeSymlink != 0:
		target, rerr := os.Readlink(rep.Path)
		if rerr != nil || !samePath(absLinkTarget(rep.Path, target), l.Canonical) {
			rep.Action = "skipped"
			rep.Detail = "软链不是指向 stele 的规范目录，未改动"
			return rep, nil
		}
		rep.Action, rep.Mode = "removed", "link"
		if dryRun {
			return rep, nil
		}
		if err := os.Remove(rep.Path); err != nil {
			return rep, fmt.Errorf("删除软链 %s 失败: %w", rep.Path, err)
		}
		return rep, nil
	default:
		cur, rerr := os.ReadFile(filepath.Join(rep.Path, FileName))
		owned, why := ownership(rep.Path, cur)
		switch {
		case rerr != nil && !os.IsNotExist(rerr):
			return rep, fmt.Errorf("读取 %s 失败: %w", filepath.Join(rep.Path, FileName), rerr)
		case !owned && why == "foreign":
			rep.Action = "skipped"
			rep.Detail = "真实目录不是 stele 复制的，未改动"
			return rep, nil
		case os.IsNotExist(rerr):
			rep.Action = "skipped"
			rep.Detail = "目录里有标记但没有 SKILL.md，未改动"
			return rep, nil
		case !owned:
			// 标记在、哈希对不上：用户改过这份内容，不能删。
			rep.Action = "skipped"
			rep.Detail = "目录里的 SKILL.md 被改过，不是 stele 写的内容，未改动"
			return rep, nil
		}
		// .stele-backup 是 stele 自己放的备份，不能挡住卸载；里面有别的
		// 用户文件时才整目录保留。
		extra, xerr := dirExtras(rep.Path, FileName, markerName, backupName)
		if xerr != nil {
			return rep, xerr
		}
		if len(extra) > 0 {
			rep.Action = "skipped"
			rep.Detail = fmt.Sprintf("目录里有 %d 个非 stele 文件（%s），未改动",
				len(extra), strings.Join(extra, "、"))
			return rep, nil
		}
		backupKept := false
		if _, err := os.Stat(filepath.Join(rep.Path, backupName)); err == nil {
			backupKept = true
		}
		rep.Action, rep.Mode = "removed", "copy"
		if dryRun {
			return rep, nil
		}
		if err := os.Remove(filepath.Join(rep.Path, FileName)); err != nil && !os.IsNotExist(err) {
			return rep, fmt.Errorf("删除 %s 失败: %w", filepath.Join(rep.Path, FileName), err)
		}
		if err := os.Remove(filepath.Join(rep.Path, markerName)); err != nil && !os.IsNotExist(err) {
			return rep, fmt.Errorf("删除 %s 失败: %w", filepath.Join(rep.Path, markerName), err)
		}
		if backupKept {
			// 备份是用户上次写的内容，留着；目录不空，删不掉也不该删。
			rep.Detail = fmt.Sprintf("已撤掉 stele 的文件，目录保留：里面是你的备份 %s", backupName)
			return rep, nil
		}
		if err := os.Remove(rep.Path); err != nil && !os.IsNotExist(err) {
			return rep, fmt.Errorf("移除复制目录 %s 失败: %w", rep.Path, err)
		}
		return rep, nil
	}
}

func statusLink(l Layout, dir string) (LinkReport, error) {
	rep := LinkReport{Dir: dir, Path: filepath.Join(dir, DirName)}
	fi, err := os.Lstat(rep.Path)
	switch {
	case err != nil && os.IsNotExist(err):
		rep.Action = "absent"
		return rep, nil
	case err != nil:
		return rep, fmt.Errorf("检查 %s 失败: %w", rep.Path, err)
	case fi.Mode()&os.ModeSymlink != 0:
		rep.Mode = "link"
		target, rerr := os.Readlink(rep.Path)
		switch {
		case rerr != nil:
			rep.Action, rep.Detail = "skipped", "软链读不出目标"
		case !samePath(absLinkTarget(rep.Path, target), l.Canonical):
			rep.Action, rep.Detail = "skipped", fmt.Sprintf("软链指向 %s，不是 stele 的规范目录", target)
		default:
			if _, serr := os.Stat(filepath.Join(l.Canonical, FileName)); os.IsNotExist(serr) {
				rep.Action = "skipped"
				rep.Detail = "软链指向规范目录，但那边没有 SKILL.md（跑一次 stele skill install）"
				return rep, nil
			}
			rep.Action = "unchanged"
		}
		return rep, nil
	default:
		cur, rerr := os.ReadFile(filepath.Join(rep.Path, FileName))
		owned, why := ownership(rep.Path, cur)
		if why == "foreign" {
			rep.Action = "skipped"
			rep.Detail = "同名真实目录不是 stele 装的"
			return rep, nil
		}
		rep.Mode = "copy"
		// 与 uninstallLink 同一套粒度：目录里还有别的文件时卸载会整目录跳过，
		// status 也要说出来，否则同一落点两边说法不一致。
		extra, xerr := dirExtras(rep.Path, FileName, markerName, backupName)
		if xerr != nil {
			return rep, xerr
		}
		switch {
		case rerr != nil && !os.IsNotExist(rerr):
			// 读不到不等于没有：权限错误要报出来，别让用户以为没装。
			return rep, fmt.Errorf("读取 %s 失败: %w", filepath.Join(rep.Path, FileName), rerr)
		case rerr != nil:
			rep.Action, rep.Detail = "skipped", "复制目录里没有 SKILL.md"
		case len(extra) > 0:
			rep.Action, rep.Detail = "skipped", fmt.Sprintf(
				"目录里还有 %d 个非 stele 文件（%s），卸载不会动它",
				len(extra), strings.Join(extra, "、"))
		case string(cur) == content:
			rep.Action = "unchanged"
			if _, berr := os.Stat(filepath.Join(rep.Path, backupName)); berr == nil {
				rep.Detail = fmt.Sprintf("目录里还留着你的备份 %s（卸载时保留）", backupName)
			}
		case owned:
			rep.Action, rep.Detail = "skipped", "复制目录里是旧版本，跑 stele skill install 升级"
		default:
			rep.Action, rep.Detail = "skipped", "复制目录里的 SKILL.md 被改过，与当前版本不一致"
		}
		return rep, nil
	}
}

// dirExtras 列出目录里除给定条目之外的东西。读不到目录要当错误返回：
// 返回空列表会被当成「目录是空的」，于是做出删除目录这种判断。
func dirExtras(dir string, allowed ...string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("读取目录 %s 失败: %w", dir, err)
	}
	skip := map[string]bool{}
	for _, a := range allowed {
		skip[a] = true
	}
	var out []string
	for _, e := range entries {
		if !skip[e.Name()] {
			out = append(out, e.Name())
		}
	}
	return out, nil
}

func hasMarker(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, markerName))
	return err == nil
}

func dirExists(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}

func isSymlink(p string) bool {
	fi, err := os.Lstat(p)
	return err == nil && fi.Mode()&os.ModeSymlink != 0
}

// samePath 比较两个路径。
//
// 只在 Windows 上折叠大小写：macOS 默认大小写不敏感，但 APFS 可以建成大小写
// 敏感卷，那里把不同路径认成同一个会导致删错东西。比较不上时卸载只会跳过并说明，
// 这个方向上的错是安全的。
// absLinkTarget 把 readlink 读到的目标变成绝对路径：相对目标按链接所在目录
// 解析（`ln -s ../../../canon/stele ~/.claude/skills/stele` 是常见写法）。
func absLinkTarget(link, target string) string {
	if !filepath.IsAbs(target) {
		return filepath.Clean(filepath.Join(filepath.Dir(link), target))
	}
	return filepath.Clean(target)
}

// samePath 比较两个路径是否指向同一处：绝对化、Clean、尽量解析软链。
// 以前只做字符串比较——相对软链（哪怕指向同一目录）会被当成「指向别处」，
// status/uninstall 就跳过它，留下一个删不掉的链接。
func samePath(a, b string) bool {
	ca, cb := resolvePath(a), resolvePath(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(ca, cb)
	}
	return ca == cb
}

// resolvePath 归一化路径：绝对化 → Clean → 能解析软链就解析。
//
// 尾部可能已经不存在（uninstall 先删掉规范目录，再去比较 harness 落点的软链目标）：
// 这时从最长存在的祖先解析软链，再把剩余后缀接回去。否则别名路径（HOME 本身是软链）
// 会因为 EvalSymlinks 失败退回词法路径，卸载时认不出自己的链接而留下悬空软链。
func resolvePath(p string) string {
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	p = filepath.Clean(p)
	cur := p
	var suffix []string
	for {
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			parts := append([]string{resolved}, reverseStrings(suffix)...)
			return filepath.Clean(filepath.Join(parts...))
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return p
		}
		suffix = append(suffix, filepath.Base(cur))
		cur = parent
	}
}

func reverseStrings(in []string) []string {
	out := make([]string, len(in))
	for i, s := range in {
		out[len(in)-1-i] = s
	}
	return out
}

func installMessage(res Result) string {
	verb := map[string]string{"installed": "已安装", "updated": "已更新", "unchanged": "已是最新"}[res.Action]
	if res.DryRun && res.Action != "unchanged" {
		verb = map[string]string{"installed": "将安装", "updated": "将更新"}[res.Action]
	}
	return fmt.Sprintf("skill %s：%s（%s）", verb, DirName, res.File)
}

func uninstallMessage(res Result) string {
	switch res.Action {
	case "absent":
		return "skill 未安装，无需移除"
	case "kept":
		return fmt.Sprintf("保留 %s：不是 stele 写的内容", res.File)
	case "removed":
		if res.DryRun {
			return fmt.Sprintf("将移除 skill：%s", res.File)
		}
		return fmt.Sprintf("已移除 skill：%s", res.File)
	}
	return res.Action
}

// writeFile 原子写（原语在 internal/atomicfile）：同目录临时文件 + fsync + rename，
// 避免留下半截 SKILL.md；Windows 上目标被短暂占用时的退避重试也在那里。
func writeFile(path string, data []byte, perm os.FileMode) error {
	return atomicfile.Write(path, data, perm, ".stele-skill-*")
}
