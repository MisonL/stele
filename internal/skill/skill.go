// Package skill 安装与卸载 stele 的 Agent skill。
//
// skill 文件随二进制内嵌，和规则段同一个原则（ADR 0004）：安装链只依赖
// stele 自己。原先 SKILL.md 只存在于仓库里，只有 clone 过仓库的人装得上；
// 从 GitHub Release 只下二进制的用户只能自己去 raw 抓文件。
package skill

import (
	_ "embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

//go:embed SKILL.md
var content string

// Content 返回内嵌的 skill 内容。
func Content() string { return content }

// DirName 是 skill 目录名，也是 harness 识别出的 skill 名。
const DirName = "stele"

// FileName 是 skill 目录里的文件名。
const FileName = "SKILL.md"

// markerName 标记「这个目录是 stele 复制出来的」。
//
// Windows 上没有软链权限（需开发者模式或管理员）时只能复制一份。复制出的
// 目录若不带标记，下次安装就无法区分「我们上次复制的」和「用户自己写的同名
// skill」，也就不能安全地升级它。
const markerName = ".stele-managed"

// Layout 是 skill 的落点。
type Layout struct {
	// Canonical 是规范安装目录，里面放 SKILL.md。
	Canonical string
	// Harnesses 是各 harness 的 skills 目录，只对存在的目录建链。
	Harnesses []string
}

// DefaultLayout 解析落点：环境变量优先，其次按家目录取默认值。
//
//	STELE_SKILL_DIR      规范目录，默认 ~/.agents/skills/stele
//	STELE_CLAUDE_SKILLS  默认 ~/.claude/skills
//	STELE_CODEX_SKILLS   默认 ~/.codex/skills
func DefaultLayout() Layout {
	pick := func(env, def string) string {
		if v := strings.TrimSpace(os.Getenv(env)); v != "" {
			return filepath.Clean(v)
		}
		return def
	}
	home, err := os.UserHomeDir()
	if err != nil {
		home = "."
	}
	return Layout{
		Canonical: pick("STELE_SKILL_DIR", filepath.Join(home, ".agents", "skills", DirName)),
		Harnesses: []string{
			pick("STELE_CLAUDE_SKILLS", filepath.Join(home, ".claude", "skills")),
			pick("STELE_CODEX_SKILLS", filepath.Join(home, ".codex", "skills")),
		},
	}
}

// LinkReport 是一个 harness 落点的处理结果。
type LinkReport struct {
	Dir    string `json:"dir"`
	Path   string `json:"path"`
	Action string `json:"action"`           // created | updated | unchanged | skipped | removed | absent
	Mode   string `json:"mode,omitempty"`   // link | copy
	Detail string `json:"detail,omitempty"` // 需要人知道的原因（被跳过、退化成复制）
}

// Result 是一次 install / uninstall 的结果。
type Result struct {
	Canonical string       `json:"canonical"`
	File      string       `json:"file"`
	Action    string       `json:"action"` // installed | updated | unchanged | removed | absent | kept
	Links     []LinkReport `json:"links"`
	DryRun    bool         `json:"dryRun"`
	Message   string       `json:"message"`
}

// StatusResult 是 skill 的当前落点状态。
type StatusResult struct {
	Canonical string       `json:"canonical"`
	File      string       `json:"file"`
	Present   bool         `json:"present"`
	Matches   bool         `json:"matches"` // 内容与内嵌版一致
	Links     []LinkReport `json:"links"`
	Message   string       `json:"message"`
}

// Install 写入规范目录的 SKILL.md，并把 skill 接进各 harness。
//
// 幂等：内容一致就不动。规范位置的文件由本工具生成，升级时直接覆盖——
// 那是 stele 自己的内容，不是用户写的（用户自己的 skill 放别的目录名）。
// harness 侧的非软链真实目录不会被改动，除非它带着我们留下的标记。
func Install(l Layout, dryRun bool) (Result, error) {
	res := Result{Canonical: l.Canonical, File: filepath.Join(l.Canonical, FileName), DryRun: dryRun}

	old, err := os.ReadFile(res.File)
	switch {
	case os.IsNotExist(err):
		res.Action = "installed"
	case err != nil:
		return res, fmt.Errorf("读取 %s 失败: %w", res.File, err)
	case string(old) == content:
		res.Action = "unchanged"
	default:
		res.Action = "updated"
	}
	if res.Action != "unchanged" && !dryRun {
		if err := os.MkdirAll(l.Canonical, 0o755); err != nil {
			return res, fmt.Errorf("创建 %s 失败: %w", l.Canonical, err)
		}
		if err := writeFile(res.File, []byte(content), 0o644); err != nil {
			return res, fmt.Errorf("写入 %s 失败: %w", res.File, err)
		}
	}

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
// 只删自己放下去的东西：软链必须指向规范目录，复制目录必须带标记，
// 规范目录里的文件必须与内嵌内容一致——对不上就留着并说明。
func Uninstall(l Layout, dryRun bool) (Result, error) {
	res := Result{Canonical: l.Canonical, File: filepath.Join(l.Canonical, FileName), DryRun: dryRun}

	old, err := os.ReadFile(res.File)
	switch {
	case os.IsNotExist(err):
		res.Action = "absent"
	case err != nil:
		return res, fmt.Errorf("读取 %s 失败: %w", res.File, err)
	case string(old) != content:
		// 用户改过这个文件，不能当成自己的产物删掉。
		res.Action = "kept"
	default:
		res.Action = "removed"
		if !dryRun {
			if err := os.Remove(res.File); err != nil {
				return res, fmt.Errorf("删除 %s 失败: %w", res.File, err)
			}
			// 目录空了就一并撤掉；不空（用户放了别的东西）就留着。
			_ = os.Remove(l.Canonical)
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
	st := StatusResult{Canonical: l.Canonical, File: filepath.Join(l.Canonical, FileName)}
	old, err := os.ReadFile(st.File)
	switch {
	case os.IsNotExist(err):
		st.Message = "skill 未安装"
	case err != nil:
		return st, fmt.Errorf("读取 %s 失败: %w", st.File, err)
	default:
		st.Present = true
		st.Matches = string(old) == content
		if st.Matches {
			st.Message = "skill 已安装，内容与当前版本一致"
		} else {
			st.Message = "skill 已安装，但内容与当前版本不一致（被改过或是旧版）"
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
		rep.Mode = "link"
		if dryRun {
			return rep, nil
		}
		mode, detail, lerr := linkOrCopy(l.Canonical, rep.Path)
		rep.Mode, rep.Detail = mode, detail
		return rep, lerr

	case err != nil:
		return rep, fmt.Errorf("检查 %s 失败: %w", rep.Path, err)

	case fi.Mode()&os.ModeSymlink != 0:
		target, rerr := os.Readlink(rep.Path)
		if rerr == nil && samePath(target, l.Canonical) {
			rep.Action, rep.Mode = "unchanged", "link"
			return rep, nil
		}
		rep.Action, rep.Mode = "updated", "link"
		if rerr != nil {
			rep.Detail = "原软链读不出来，重建"
		} else {
			rep.Detail = fmt.Sprintf("原软链指向 %s，已改指规范目录", target)
		}
		if dryRun {
			return rep, nil
		}
		if err := os.Remove(rep.Path); err != nil {
			return rep, fmt.Errorf("移除旧软链 %s 失败: %w", rep.Path, err)
		}
		mode, detail, lerr := linkOrCopy(l.Canonical, rep.Path)
		rep.Mode, rep.Detail = mode, detail
		return rep, lerr

	default:
		// 真实目录：只有带我们标记的才升级，否则是用户自己的东西。
		if !hasMarker(rep.Path) {
			rep.Action = "skipped"
			rep.Detail = "已存在同名真实目录，不是 stele 装的，未改动"
			return rep, nil
		}
		cur, err := os.ReadFile(filepath.Join(rep.Path, FileName))
		if err == nil && string(cur) == content {
			rep.Action, rep.Mode = "unchanged", "copy"
			return rep, nil
		}
		rep.Action, rep.Mode = "updated", "copy"
		if dryRun {
			return rep, nil
		}
		return rep, writeFile(filepath.Join(rep.Path, FileName), []byte(content), 0o644)
	}
}

// linkOrCopy 优先建软链；建不了（Windows 无权限）退化成复制。
func linkOrCopy(canonical, link string) (mode, detail string, err error) {
	if err := os.Symlink(canonical, link); err == nil {
		return "link", "", nil
	} else if !symlinkUnsupported(err) {
		return "link", "", fmt.Errorf("创建软链 %s → %s 失败: %w", link, canonical, err)
	}
	if mkErr := os.MkdirAll(link, 0o755); mkErr != nil {
		return "copy", "", fmt.Errorf("软链不可用（%v），建复制目录也失败: %w", err, mkErr)
	}
	if wErr := writeFile(filepath.Join(link, FileName), []byte(content), 0o644); wErr != nil {
		return "copy", "", fmt.Errorf("软链不可用（%v），复制 SKILL.md 失败: %w", err, wErr)
	}
	if wErr := writeFile(filepath.Join(link, markerName), []byte("stele skill install 复制的目录\n"), 0o644); wErr != nil {
		return "copy", "", fmt.Errorf("写入 %s 标记失败: %w", link, wErr)
	}
	return "copy", "无法创建软链（Windows 需开发者模式），已改为复制一份", nil
}

// symlinkUnsupported 判断错误是不是「这个系统/权限下不让建软链」。
// 别的错误（磁盘满、路径非法）不能吞掉退化成复制。
func symlinkUnsupported(err error) bool {
	if errors.Is(err, os.ErrPermission) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "privilege") || // Windows: A required privilege is not held
		strings.Contains(msg, "not supported") || strings.Contains(msg, "unsupported")
}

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
		if rerr != nil || !samePath(target, l.Canonical) {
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
		if !hasMarker(rep.Path) {
			rep.Action = "skipped"
			rep.Detail = "真实目录不是 stele 复制的，未改动"
			return rep, nil
		}
		rep.Action, rep.Mode = "removed", "copy"
		if dryRun {
			return rep, nil
		}
		_ = os.Remove(filepath.Join(rep.Path, FileName))
		_ = os.Remove(filepath.Join(rep.Path, markerName))
		if err := os.Remove(rep.Path); err != nil && !os.IsNotExist(err) {
			return rep, fmt.Errorf("移除复制目录 %s 失败（目录可能非空）: %w", rep.Path, err)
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
		case !samePath(target, l.Canonical):
			rep.Action, rep.Detail = "skipped", fmt.Sprintf("软链指向 %s，不是 stele 的规范目录", target)
		default:
			rep.Action = "unchanged"
		}
		return rep, nil
	default:
		rep.Mode = "copy"
		if !hasMarker(rep.Path) {
			rep.Action, rep.Detail = "skipped", "同名真实目录不是 stele 装的"
			return rep, nil
		}
		cur, err := os.ReadFile(filepath.Join(rep.Path, FileName))
		if err != nil || string(cur) != content {
			rep.Action, rep.Detail = "skipped", "复制目录里的 SKILL.md 与当前版本不一致"
			return rep, nil
		}
		rep.Action = "unchanged"
		return rep, nil
	}
}

func hasMarker(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, markerName))
	return err == nil
}

func dirExists(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}

func samePath(a, b string) bool {
	return filepath.Clean(a) == filepath.Clean(b)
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
		return fmt.Sprintf("保留 %s：内容与当前版本不一致，不是 stele 装的", res.File)
	case "removed":
		if res.DryRun {
			return fmt.Sprintf("将移除 skill：%s", res.File)
		}
		return fmt.Sprintf("已移除 skill：%s", res.File)
	}
	return res.Action
}

// writeFile 原子写：临时文件 + rename，避免留下半截 SKILL.md。
func writeFile(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".stele-skill-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Chmod(perm); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}
