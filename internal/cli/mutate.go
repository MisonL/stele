package cli

import (
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"stele/internal/guard"
	"stele/internal/store"
)

// mutationJSON 是 add/edit/rm 的 JSON 形态。
type mutationJSON struct {
	// Action 区分 add / edit / rm：此前三者的 JSON 同形（新建与更新只能靠猜）。
	Action  string `json:"action"`
	Scope   string `json:"scope"`
	ID      string `json:"id"`
	File    string `json:"file"`
	ETag    string `json:"etag"`
	DryRun  bool   `json:"dry_run"`
	Renamed bool   `json:"renamed,omitempty"`
	Deleted bool   `json:"deleted,omitempty"`
}

func newMutationJSON(action string, sc *store.Scope, res *store.Result, deleted, dryRun bool) mutationJSON {
	return mutationJSON{
		Action:  action,
		Scope:   string(sc.Kind),
		ID:      idOf(res.File),
		File:    res.File,
		ETag:    res.ETag,
		DryRun:  dryRun,
		Renamed: res.Renamed,
		Deleted: deleted,
	}
}

// idOf 把文件名压成 ID（去掉 .md 后缀，大小写不敏感，与 Entry.ID() 同口径）。
func idOf(file string) string {
	return strings.TrimSuffix(file, filepath.Ext(file))
}

// requireUTF8 拒绝非 UTF-8 输入：原字节写进磁盘后 --json 会替换成 U+FFFD，
// 同一份记忆两个样子（往返对不上）。
func (c *ctx) requireUTF8(label, s string) int {
	if utf8.ValidString(s) {
		return 0
	}
	return c.usage("%s 不是合法的 UTF-8 文本（含无效字节）", label)
}

// oneLine 把多行/多余空白压成一行，标题与 when 都是单行值。
func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func (c *ctx) runAdd(argv []string) int {
	p, err := parseFlags(flagSpec{
		"title": true, "when": true, "desc": true, "scope": true,
		"stdin": false, "no-when": false, "dry-run": false, "json": false,
	}, argv)
	if err != nil {
		return c.usage("%v", err)
	}

	body, code := c.readBody(p)
	if code != 0 {
		return code
	}
	if strings.TrimSpace(body) == "" {
		return c.usage("add 需要正文：用位置参数或 --stdin 提供")
	}
	if code := c.requireUTF8("正文", body); code != 0 {
		return code
	}
	rawTitle := p.str("title", "")
	if code := c.requireUTF8("--title", rawTitle); code != 0 {
		return code
	}
	title := oneLine(guard.StripPrivate(rawTitle))
	if title == "" {
		return c.usage("add 需要 --title")
	}
	when, hasWhen := whenFlag(p)
	if hasWhen {
		if code := c.requireUTF8("--when", when); code != 0 {
			return code
		}
		// 给了 --when 但值是空串：以前会被当成「提供了 when」而静默通过，
		// 落成的文件没有 when——绕过了「--when 或 --no-when」的显式决定。
		if oneLine(guard.StripPrivate(when)) == "" {
			return c.usage("--when 不能给空值：要触发条件就写「涉及…时」，不需要就显式加 --no-when")
		}
	}
	noWhen := p.boolean("no-when")
	if !hasWhen && !noWhen {
		// 触发条件是列表里唯一的检索信号，缺了会退化成正文首行（噪声）。
		// 让它成为一次显式决定，而不是静默留空。
		return c.usage("add 需要 --when（什么场景该想起它），或显式加 --no-when 表示这条不需要触发条件")
	}
	if hasWhen && noWhen {
		return c.usage("--when 与 --no-when 不能同时用")
	}
	sc, code := c.singleScope(p.str("scope", "project"))
	if code != 0 {
		return code
	}

	dry := p.boolean("dry-run")
	res, err := sc.Add(store.AddRequest{
		Title:  title,
		When:   oneLine(guard.StripPrivate(when)),
		Body:   guard.StripPrivate(body),
		DryRun: dry,
	})
	if err != nil {
		return c.mutationFailure(sc, "", "", err)
	}
	// 提醒走 stderr，所以 --json 下也照发（stdout 仍是纯 JSON）。
	c.noteCrossScopeTwin(sc, res.File)
	if p.boolean("json") {
		return c.writeJSON(newMutationJSON("add", sc, res, false, dry))
	}
	if dry {
		fmt.Fprintf(c.out, "将写入 %s/%s（etag %s）（dry-run，未写入）\n", sc.Kind, displayName(res.File), res.ETag)
		return 0
	}
	fmt.Fprintf(c.out, "已写入 %s/%s（etag %s）\n", sc.Kind, displayName(res.File), res.ETag)
	return 0
}

// noteCrossScopeTwin 在另一作用域已有同名条目时提醒一次。
// 不阻止写入（project 里放项目特定的覆盖是合法需求），但歧义是在这里制造的，
// 所以也在这里提前说一声，而不是等下次 cat 撞墙。
func (c *ctx) noteCrossScopeTwin(just *store.Scope, file string) {
	others := c.allScopes()
	for _, sc := range others {
		if sc.Kind == just.Kind {
			continue
		}
		entry, err := sc.Read(file)
		if err != nil {
			continue
		}
		// 提醒走 stderr：stdout 是命令的正经输出（脚本会拿它做解析），
		// 提醒不该混进去。
		fmt.Fprintf(c.errw, "注意: %s 里已有同名条目（etag %s）；以后 stele cat %s 会报歧义，\n"+
			"      请写 stele cat %s/%s 或先删掉其中一条。\n",
			sc.Kind, entry.ETag, displayName(idOf(file)), just.Kind, displayName(idOf(file)))
	}
}

func (c *ctx) runEdit(argv []string) int {
	p, err := parseFlags(flagSpec{
		"title": true, "when": true, "desc": true, "scope": true,
		"etag": true, "stdin": false, "dry-run": false, "json": false,
	}, argv)
	if err != nil {
		return c.usage("%v", err)
	}
	if len(p.pos) == 0 {
		return c.usage("edit 需要一个 ID")
	}
	sc, file, id, code := c.writeTarget(p.pos[0], p.str("scope", "project"), p.has("scope"))
	if code != 0 {
		return code
	}
	req := store.EditRequest{File: file, ETag: p.str("etag", ""), DryRun: p.boolean("dry-run")}

	if p.has("title") {
		rawTitle := p.str("title", "")
		if code := c.requireUTF8("--title", rawTitle); code != 0 {
			return code
		}
		title := oneLine(guard.StripPrivate(rawTitle))
		if title == "" {
			return c.usage("--title 不能为空（要改标题就给出新标题）")
		}
		req.Title, req.SetTitle = title, true
	}
	if p.has("when") || p.has("desc") {
		when, _ := whenFlag(p)
		if code := c.requireUTF8("--when", when); code != 0 {
			return code
		}
		trimmed := strings.TrimSpace(when)
		if trimmed == "" {
			return c.usage("--when 不能给空值：清空触发条件会让这条记忆从列表里失去检索信号；这条记忆没用了就 rm 它")
		}
		req.When, req.SetWhen = oneLine(guard.StripPrivate(trimmed)), true
	}

	bodyArgs := p.pos[1:]
	if p.boolean("stdin") {
		if len(bodyArgs) > 0 {
			return c.usage("--stdin 与位置参数正文不能同时使用")
		}
		data, err := io.ReadAll(c.in)
		if err != nil {
			return c.fail("读取标准输入失败: %v", err)
		}
		req.Body, req.SetBody = guard.StripPrivate(string(data)), true
	} else if len(bodyArgs) > 0 {
		req.Body, req.SetBody = guard.StripPrivate(strings.Join(bodyArgs, " ")), true
	}
	if req.SetBody && strings.TrimSpace(req.Body) == "" {
		return c.usage("剔除 <private> 后正文为空，拒绝写入（不想改正文就别给正文）")
	}
	if req.SetBody {
		if code := c.requireUTF8("正文", req.Body); code != 0 {
			return code
		}
	}
	if !req.SetTitle && !req.SetWhen && !req.SetBody {
		return c.usage("edit 至少要改一样：--title、--when 或正文")
	}

	res, err := sc.Edit(req)
	if err != nil {
		return c.mutationFailure(sc, id, req.ETag, err)
	}
	dry := p.boolean("dry-run")
	if p.boolean("json") {
		return c.writeJSON(newMutationJSON("edit", sc, res, false, dry))
	}
	if dry {
		if res.Renamed {
			fmt.Fprintf(c.out, "将重命名为 %s/%s（etag %s）（dry-run，未写入）\n", sc.Kind, displayName(res.File), res.ETag)
		} else {
			fmt.Fprintf(c.out, "将更新 %s/%s（etag %s）（dry-run，未写入）\n", sc.Kind, displayName(res.File), res.ETag)
		}
		return 0
	}
	if res.Renamed {
		fmt.Fprintf(c.out, "已重命名为 %s/%s（etag %s，旧文件已删除）\n", sc.Kind, displayName(res.File), res.ETag)
	} else {
		fmt.Fprintf(c.out, "已更新 %s/%s（etag %s）\n", sc.Kind, displayName(res.File), res.ETag)
	}
	return 0
}

func (c *ctx) runRm(argv []string) int {
	p, err := parseFlags(flagSpec{"scope": true, "etag": true, "dry-run": false, "json": false}, argv)
	if err != nil {
		return c.usage("%v", err)
	}
	if len(p.pos) != 1 {
		return c.usage("rm 需要一个 ID")
	}
	sc, file, id, code := c.writeTarget(p.pos[0], p.str("scope", "project"), p.has("scope"))
	if code != 0 {
		return code
	}
	etag := p.str("etag", "")
	dry := p.boolean("dry-run")
	res, err := sc.Remove(file, etag, dry)
	if err != nil {
		return c.mutationFailure(sc, id, etag, err)
	}
	if p.boolean("json") {
		return c.writeJSON(newMutationJSON("rm", sc, res, true, dry))
	}
	if dry {
		fmt.Fprintf(c.out, "将删除 %s/%s（dry-run，未删除）\n", sc.Kind, displayName(res.File))
		return 0
	}
	fmt.Fprintf(c.out, "已删除 %s/%s\n", sc.Kind, displayName(res.File))
	return 0
}

// allScopes 返回当前可用的全部作用域（有仓库时 project 在前）。
func (c *ctx) allScopes() []*store.Scope {
	scopes, err := c.scopesFor("all")
	if err != nil {
		return []*store.Scope{c.store.GlobalScope()}
	}
	return scopes
}

// writeTarget 解析写操作的目标：
//  1. id 带 scope/ 前缀 → 用它；与 --scope 同时给出且冲突 → 用法错误
//  2. 显式 --scope → 用它
//  3. 都没给 → 自动定位：唯一作用域有它就改它；多个作用域并存必须显式；都没有则报不存在
//
// 第 3 条是「读默认 all、写默认 project」这两个默认值能安全共存的关键：
// 只有当不存在歧义时，默认值才会生效。
func (c *ctx) writeTarget(raw, scopeFlag string, scopeSet bool) (*store.Scope, string, string, int) {
	wantScope, file := parseRef(raw)

	// id 不合法（空、含路径分隔符、保留名、非 .md）是用法错误，不是「记忆不存在」。
	if err := store.ValidateReadName(primaryName(file)); err != nil {
		return nil, "", "", c.usage("ID 不合法: %v", err)
	}
	// --scope all 在写路径上没有意义：写必须落到一个具体作用域。
	// 以前它被当成「没写」，于是悄悄退化成自动定位——与 add --scope all 被拒不一致。
	if scopeSet && scopeFlag == "all" {
		return nil, "", "", c.usage("写操作必须指定 project 或 global（--scope all 只用于读）")
	}
	// 两个方向都要拦：以前只拦 --scope global + project/，反方向的
	// --scope project global/ 会被静默写成 global。
	if wantScope != "" && wantScope != "all" && scopeSet && scopeFlag != wantScope {
		return nil, "", "", c.usage("--scope %s 与 id 里的 %s/ 冲突", scopeFlag, wantScope)
	}

	all := c.allScopes()
	pick := func(kind string) *store.Scope {
		for _, sc := range all {
			if string(sc.Kind) == kind {
				return sc
			}
		}
		return nil
	}

	// 显式作用域也要解析文件名：ls 打印的 id 可能带首尾空格/转义形式，用户拿标题
	// 原文来改也是常见输入——按候选顺序试，第一个命中的就是目标文件。
	resolveIn := func(sc *store.Scope, raw string) string {
		for _, name := range idCandidates(raw) {
			if _, err := sc.Read(name); err == nil {
				return name
			}
		}
		for _, name := range idCandidates(raw) {
			base := strings.TrimSuffix(name, filepath.Ext(name))
			if slug := guard.Slug(base); slug != "" && slug != base {
				if cand := slug + ".md"; cand != name {
					if _, err := sc.Read(cand); err == nil {
						return cand
					}
				}
			}
		}
		return ""
	}

	if wantScope != "" && wantScope != "all" {
		sc := pick(wantScope)
		if sc == nil {
			return nil, "", "", c.fail("id 里的作用域 %s 不可用（当前可用：%s）", wantScope, describeScopes(all))
		}
		got := resolveIn(sc, file)
		if got == "" {
			// 没找到也要用归一化后的名字继续走 store 的校验/报错：直接用原始 id
			// （例如 `nope` 没有 .md）会变成「非法文件名: 必须以 .md 结尾」，把
			// 「这条记忆不存在」的提示盖掉。
			got = primaryName(file)
		}
		return sc, got, idOf(got), 0
	}
	if scopeSet && scopeFlag != "all" {
		sc := pick(scopeFlag)
		if sc == nil {
			return nil, "", "", c.fail("作用域 %s 不可用（当前可用：%s）", scopeFlag, describeScopes(all))
		}
		got := resolveIn(sc, file)
		if got == "" {
			got = primaryName(file)
		}
		return sc, got, idOf(got), 0
	}

	// 自动定位：看这个 id 在哪些作用域里真实存在（精确名优先，再试标题 slug）。
	var hits []found
	for _, sc := range all {
		if got := resolveIn(sc, file); got != "" {
			hits = append(hits, found{scope: sc, entry: store.Entry{File: got}})
		}
	}
	id := idOf(file)
	switch len(hits) {
	case 1:
		file = hits[0].entry.File
		return hits[0].scope, file, idOf(file), 0
	case 0:
		return nil, "", "", c.fail("记忆 %s 不存在（%s 现有：%s）", displayName(id), describeScopes(all), listFiles(all))
	default:
		fmt.Fprintf(c.errw, "错误: %s 在 %s 里都有，写哪一个必须指定：\n", displayName(id), describeScopesOf(hits))
		for _, h := range hits {
			entry, _ := h.scope.Read(h.entry.File)
			etag := ""
			if entry != nil {
				etag = entry.ETag
			}
			fmt.Fprintf(c.errw, "  stele %s %s/%s --etag %s ...\n", c.currentVerb(), h.scope.Kind, displayName(idOf(h.entry.File)), etag)
		}
		return nil, "", "", 2
	}
}
func describeScopesOf(hits []found) string {
	names := make([]string, 0, len(hits))
	for _, h := range hits {
		names = append(names, string(h.scope.Kind))
	}
	return strings.Join(names, " 和 ")
}

// currentVerb 只用于拼错误里的修复命令。
func (c *ctx) currentVerb() string {
	if c.verb != "" {
		return c.verb
	}
	return "edit"
}

type etagOwner struct {
	scope *store.Scope
	etag  string
}

// etagOwners 找出「同名条目里，etag 等于给定值」的其它作用域。
func (c *ctx) etagOwners(exclude *store.Scope, id, etag string) []etagOwner {
	if etag == "" {
		return nil
	}
	var out []etagOwner
	for _, sp := range c.allScopes() {
		if sp.Kind == exclude.Kind {
			continue
		}
		entry, err := readAny(sp, id)
		if err != nil {
			continue
		}
		if entry.ETag == etag {
			out = append(out, etagOwner{scope: sp, etag: entry.ETag})
		}
	}
	return out
}

// whenFlag 读 --when，并把 --desc 当作隐藏别名。
func whenFlag(p *parsed) (string, bool) {
	if p.has("when") {
		return p.str("when", ""), true
	}
	if p.has("desc") {
		return p.str("desc", ""), true
	}
	return "", false
}

// readBody 从 --stdin 或位置参数取正文。
func (c *ctx) readBody(p *parsed) (string, int) {
	if p.boolean("stdin") {
		if len(p.pos) > 0 {
			return "", c.usage("--stdin 与位置参数正文不能同时使用")
		}
		data, err := io.ReadAll(c.in)
		if err != nil {
			return "", c.fail("读取标准输入失败: %v", err)
		}
		return string(data), 0
	}
	return strings.Join(p.pos, " "), 0
}

// mutationFailure 把存储层错误翻译成可操作的中文提示。
func (c *ctx) mutationFailure(sc *store.Scope, id, etag string, err error) int {
	var secret *store.SecretError
	var titleExists *store.TitleExistsError
	var etagReq *store.ETagRequiredError
	var mismatch *store.ETagMismatchError
	// 回显的 id 可能来自 ls 的 \xNN 转义形式（还原后含控制字符）：打印前一律转义，
	// 否则错误信息本身就成了终端注入的入口。
	shown := displayName(id)

	switch {
	case errors.As(err, &secret):
		return c.fail("检测到密钥（规则 %s，第 %d 行），拒绝写入", secret.Rule, secret.Line)
	case errors.Is(err, store.ErrInvalidTitle):
		// 标题落成的文件名不合法（Windows 保留设备名、控制字符、保留名）属参数问题：
		// 改标题就能解决，不该跟运行时失败混在一起。
		// 注意别按 guard.ErrInvalidName 判：软链拒绝也包着它，那是运行时环境问题（1）。
		return c.usage("%v", err)
	case errors.As(err, &titleExists):
		return c.fail("已存在同名记忆 %s/%s（etag %s）；把它当同一条记忆更新就用 stele edit %s --etag %s，否则换个标题",
			sc.Kind, displayName(titleExists.File), titleExists.ETag, displayName(idOf(titleExists.File)), titleExists.ETag)
	case errors.Is(err, store.ErrFileNotExists):
		return c.fail("记忆 %s 在 %s 里不存在（%s 现有：%s）%s", shown, sc.Kind, describeScopes(c.allScopes()),
			listFiles(c.allScopes()), leftoverHint(c.allScopes(), idCandidates(id)))
	case errors.As(err, &etagReq):
		if etagReq.Current == "" {
			return c.usage("%s 必须带 --etag", shown)
		}
		return c.usage("%s 需要 --etag：当前 etag 是 %s，重跑并带 --etag %s", shown, etagReq.Current, etagReq.Current)
	case errors.As(err, &mismatch):
		// etag 只标识内容，不标识对象：先查它是不是属于另一个作用域的同名条目。
		owners := c.etagOwners(sc, id, etag)
		switch len(owners) {
		case 1:
			o := owners[0]
			fmt.Fprintf(c.errw, "错误: 这个 etag 属于 %s 的 %s，不是 %s 的\n", o.scope.Kind, shown, sc.Kind)
			fmt.Fprintf(c.errw, "  %s/%s  etag %s\n", o.scope.Kind, shown, o.etag)
			fmt.Fprintf(c.errw, "改 %s 那条: stele %s %s/%s --etag %s ...\n", o.scope.Kind, c.currentVerb(), o.scope.Kind, shown, o.etag)
			return 1
		case 0:
			return c.fail("etag 不匹配（当前 %s）：先 stele cat %s/%s 拿到最新 etag 再重试", mismatch.Current, sc.Kind, shown)
		default:
			fmt.Fprintf(c.errw, "错误: etag %s 同时匹配 %d 个作用域的同名条目（内容相同），无法判断改哪一条：\n", etag, len(owners))
			for _, o := range owners {
				fmt.Fprintf(c.errw, "  stele %s %s/%s --etag %s ...\n", c.currentVerb(), o.scope.Kind, shown, o.etag)
			}
			fmt.Fprintln(c.errw, "etag 只标识内容，不标识对象；有歧义时请带上作用域。")
			return 1
		}
	case errors.Is(err, store.ErrTitleRequired):
		return c.usage("标题不能为空")
	default:
		return c.fail("%v", err)
	}
}

// readAny 按 idCandidates 的顺序找一个作用域里能读到的条目（etag 归属诊断用）。
func readAny(sc *store.Scope, raw string) (*store.Entry, error) {
	var firstErr error
	for _, name := range idCandidates(raw) {
		entry, err := sc.Read(name)
		if err == nil {
			return entry, nil
		}
		if firstErr == nil {
			firstErr = err
		}
	}
	return nil, firstErr
}
