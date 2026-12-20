package store

import (
	"path/filepath"
	"strings"
	"unicode"
)

// WhenLimit 是 when 降级读取时的截断长度（字符数）。
const WhenLimit = 120

// Doc 是一份记忆文件的解析结果。
//
// Title / When 是「生效值」，已经包含降级（frontmatter → 标题行 → 文件名 /
// 首个非空非标题行）。StoredTitle / StoredWhen 是 frontmatter 里实际写着的值，
// 更新时用它做继承，避免把降级出来的值固化成 frontmatter。
// fm 保存 frontmatter 原始行的顺序，人写的自定义键在改写时原样保留。
type Doc struct {
	Title          string
	When           string
	Body           string
	HasFrontmatter bool
	StoredTitle    string
	StoredWhen     string
	fm             []fmLine
}

// fmLine 是 frontmatter 里的一行。canon 非空表示这是工具认识的键
// （title 或 when 的各种别名），其余键只保留原文。
type fmLine struct {
	raw   string
	key   string // 用户实际写的键名（可能是 name/desc 这类别名），写回时保留
	canon string
	value string
	// cont 是 YAML 块标量（`title: >` / `when: |`）的续行原文。解析时折叠进 value，
	// 写回时随该键一起重写；不认识的键则原样保留（raw + cont）。
	cont []string
}

// ParseDoc 解析记忆文件内容。容忍无 frontmatter、多余字段、CRLF。
func ParseDoc(fileName, content string) Doc {
	content = strings.TrimPrefix(content, "\ufeff")
	d := Doc{}
	body := content
	lines := strings.Split(content, "\n")
	if len(lines) > 0 && strings.TrimRight(lines[0], "\r") == "---" {
		if end := closingFrontmatter(lines); end > 0 && looksLikeFrontmatter(lines[1:end]) {
			d.fm = parseFrontmatterLines(lines[1:end])
			d.HasFrontmatter = true
			body = strings.Join(lines[end+1:], "\n")
			for _, l := range d.fm {
				switch l.canon {
				case "title":
					if d.StoredTitle == "" {
						d.StoredTitle = l.value
					}
				case "when":
					if d.StoredWhen == "" {
						d.StoredWhen = l.value
					}
				}
			}
		}
	}

	d.Body = trimBody(body)
	d.Title = d.StoredTitle
	if d.Title == "" {
		d.Title = headingText(d.Body)
	}
	if d.Title == "" {
		d.Title = strings.TrimSuffix(filepath.Base(fileName), filepath.Ext(fileName))
	}

	d.When = d.StoredWhen
	if d.When == "" {
		d.When = TruncateRunes(firstMeaningfulLine(d.Body), WhenLimit)
	}
	// 无论哪条路径产出的字段都不带换行：frontmatter 按行解析，但 \r 可能
	// 藏在行中间（CI 真模糊抓到的 "000\r00000" 案例）；降级读正文首行
	// 时同理。字段最终进 ls 的列表行，多行会拆坏列表。
	d.Title = singleLine(d.Title)
	d.When = singleLine(d.When)
	d.StoredTitle = singleLine(d.StoredTitle)
	d.StoredWhen = singleLine(d.StoredWhen)
	return d
}

// FrontmatterLines 返回 frontmatter 的原始行（不含 --- 分隔行），供体检与测试使用。
func (d Doc) FrontmatterLines() []string {
	out := make([]string, 0, len(d.fm))
	for _, l := range d.fm {
		out = append(out, l.raw)
	}
	return out
}

// RenderDoc 生成文件内容：frontmatter 保留原有行序，title/when 就地更新，
// 缺失时补在开头。
func RenderDoc(d Doc) string {
	body := trimBody(d.Body)
	var b strings.Builder
	if fm := renderFrontmatter(d.fm, d.Title, d.When); fm != "" {
		b.WriteString("---\n")
		b.WriteString(fm)
		b.WriteString("---\n\n")
	}
	b.WriteString(body)
	if body != "" {
		b.WriteString("\n")
	}
	return b.String()
}

func renderFrontmatter(fm []fmLine, title, when string) string {
	lines := make([]string, 0, len(fm)+2)
	titleAt, whenAt := -1, -1
	for _, l := range fm {
		switch l.canon {
		case "title":
			if title == "" || titleAt >= 0 {
				continue
			}
			titleAt = len(lines)
			lines = appendKeyValue(lines, keyOrDefault(l.key, "title"), title)
		case "when":
			if when == "" || whenAt >= 0 {
				continue
			}
			whenAt = len(lines)
			lines = appendKeyValue(lines, keyOrDefault(l.key, "when"), when)
		default:
			lines = append(lines, l.raw)
			lines = append(lines, l.cont...)
		}
	}
	if title != "" && titleAt < 0 {
		lines = append([]string{keyValue("title", title)}, lines...)
		titleAt = 0
		if whenAt >= 0 {
			whenAt++
		}
	}
	if when != "" && whenAt < 0 {
		at := 0
		if titleAt >= 0 {
			at = titleAt + 1
		}
		lines = append(lines, "")
		copy(lines[at+1:], lines[at:])
		lines[at] = keyValue("when", when)
	}
	if len(lines) == 0 {
		return ""
	}
	return strings.Join(lines, "\n") + "\n"
}

func keyValue(key, value string) string {
	return keyOrDefault(key, "") + ": " + quoteValue(singleLine(value))
}

func keyOrDefault(key, fallback string) string {
	if strings.TrimSpace(key) == "" {
		return fallback
	}
	return key
}

// quoteValue 在值可能被标准 YAML 解析器误读时加双引号：
// 含 ": "、" #"、引号或首尾空白，或以 YAML 指示符开头。
func quoteValue(v string) string {
	if v == "" {
		return v
	}
	need := strings.Contains(v, ": ") || strings.Contains(v, " #") ||
		strings.ContainsAny(v, "\"") ||
		// 单引号开头/结尾必须引：否则 unquote 会把 `'abc'` 当成 YAML 单引号标量剥掉引号，
		// 写回时又落成 `abc`——标题里的引号就这么永久丢了。
		strings.HasPrefix(v, "'") || strings.HasSuffix(v, "'") ||
		strings.HasPrefix(v, " ") || strings.HasSuffix(v, " ")
	if !need {
		switch v[0] {
		case '-', '[', ']', '{', '}', '&', '*', '!', '?', '|', '>', '@', '`', '#', '%', ',':
			need = true
		}
	}
	if !need && looksLikeYAMLScalar(v) {
		need = true
	}
	if !need {
		return v
	}
	escaped := strings.ReplaceAll(v, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `"`, `\"`)
	return `"` + escaped + `"`
}

func parseFrontmatterLines(raw []string) []fmLine {
	out := make([]fmLine, 0, len(raw))
	for i := 0; i < len(raw); i++ {
		line := strings.TrimRight(raw[i], "\r")
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			out = append(out, fmLine{raw: line})
			continue
		}
		canon := canonicalKey(key)
		val := strings.TrimSpace(value)
		if !isBlockIndicator(val) {
			if canon == "" {
				// 不认识的键：原样保留。
				out = append(out, fmLine{raw: line})
				continue
			}
			out = append(out, fmLine{raw: line, key: strings.TrimSpace(key), canon: canon, value: unquote(val)})
			continue
		}
		// YAML 块标量：| 与 > 后面的缩进行属于这个键。把续行折叠成值，同时留着原文
		// （不认识的键要原样写回；认识的键会整体重写成单行）。
		var cont []string
		j := i + 1
		for ; j < len(raw); j++ {
			next := strings.TrimRight(raw[j], "\r")
			if strings.TrimSpace(next) == "" || next[0] == ' ' || next[0] == '\t' {
				cont = append(cont, next)
				continue
			}
			break
		}
		out = append(out, fmLine{
			raw:   line,
			key:   strings.TrimSpace(key),
			canon: canon,
			value: blockValue(val, cont),
			cont:  cont,
		})
		i = j - 1
	}
	return out
}

// isBlockIndicator 判断 `key:` 后面的值是不是 YAML 块标量指示符（|、> 及其修饰）。
func isBlockIndicator(v string) bool {
	// 块标量头后面允许跟注释（YAML 要求 `#` 前有空白，如 `title: | # 说明`）。
	if i := strings.Index(v, " #"); i >= 0 {
		v = strings.TrimSpace(v[:i])
	}
	if v == "" || (v[0] != '|' && v[0] != '>') {
		return false
	}
	// 头部允许 chomping（+/-）与缩进指示符（1-9 位数字），两者顺序不限：
	// `|`、`|-`、`|2`、`|+2`、`|2-` 都是合法的块标量头。
	rest := v[1:]
	digits, signs := 0, 0
	for _, r := range rest {
		switch {
		case r >= '0' && r <= '9':
			digits++
		case r == '+' || r == '-':
			signs++
		default:
			return false
		}
	}
	if signs > 1 {
		return false
	}
	_ = digits
	return true
}

// blockValue 把块标量的续行折叠成字符串：`>` 折成空格，`|` 保留换行；
// 目的是别再把 `>` 当成标题。
func blockValue(indicator string, cont []string) string {
	keepBreaks := strings.HasPrefix(indicator, "|")
	var parts []string
	for _, line := range cont {
		line = strings.TrimRight(line, "\r")
		line = strings.TrimLeft(line, " \t")
		parts = append(parts, line)
	}
	for len(parts) > 0 && parts[len(parts)-1] == "" {
		parts = parts[:len(parts)-1]
	}
	if keepBreaks {
		return strings.TrimSpace(strings.Join(parts, "\n"))
	}
	return strings.TrimSpace(strings.Join(parts, " "))
}

// canonicalKey 把工具认识的键（含历史别名）归一到 title / when。
// 不认识的键返回空，读写都原样保留。
func canonicalKey(key string) string {
	k := strings.ToLower(strings.TrimSpace(key))
	if k == "" || strings.ContainsAny(k, " \t") {
		return ""
	}
	switch k {
	case "title", "name":
		return "title"
	case "when", "desc", "description":
		return "when"
	}
	return ""
}

func unquote(v string) string {
	if len(v) < 2 {
		return v
	}
	switch {
	case v[0] == '"' && v[len(v)-1] == '"':
		inner := v[1 : len(v)-1]
		inner = strings.ReplaceAll(inner, `\"`, `"`)
		inner = strings.ReplaceAll(inner, `\\`, `\`)
		return strings.TrimSpace(inner)
	case v[0] == '\'' && v[len(v)-1] == '\'':
		return strings.TrimSpace(strings.ReplaceAll(v[1:len(v)-1], `''`, `'`))
	}
	return v
}

func closingFrontmatter(lines []string) int {
	for i := 1; i < len(lines); i++ {
		if strings.TrimSpace(strings.TrimRight(lines[i], "\r")) == "---" {
			return i
		}
	}
	return -1
}

func trimBody(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.Trim(s, "\n")
}

// HeadingText 取正文里第一个 Markdown 标题的文本；没有标题行时返回空串。
func HeadingText(body string) string { return headingText(body) }

// headingText 取正文里第一个 Markdown 标题的文本。
func headingText(body string) string {
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "#") {
			continue
		}
		if text := strings.TrimSpace(strings.TrimLeft(line, "#")); text != "" {
			return text
		}
	}
	return ""
}

// firstMeaningfulLine 取正文里第一个适合当触发条件的行。
// 跳过空行、标题、结构性行（代码围栏/引用/表格/列表/强调/注释）和过短的行：
// 触发条件写成 "**Why:** …" 或 "```sh" 只会让列表变噪声，宁可留空。
func firstMeaningfulLine(body string) string {
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if isStructuralLine(line) || len([]rune(line)) < 8 {
			continue
		}
		return line
	}
	return ""
}

func isStructuralLine(s string) bool {
	for _, prefix := range []string{"```", "~~~", ">", "|", "- ", "* ", "+ ", "**", "__", "<!--", "1. "} {
		if strings.HasPrefix(s, prefix) {
			return true
		}
	}
	return false
}

// looksLikeFrontmatter 判断 --- 之间是否真的是 frontmatter：
// 至少要有一行形如 `key: value`。手写文档常用 --- 当分隔线，
// 不能把这种正文整段吃掉（吃掉后所有读取路径都看不到它）。
func looksLikeFrontmatter(raw []string) bool {
	for _, line := range raw {
		line = strings.TrimRight(line, "\r")
		if line == "" || strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") {
			continue
		}
		key, _, ok := strings.Cut(line, ":")
		if !ok || !isFrontmatterKey(key) {
			continue
		}
		return true
	}
	return false
}

func isFrontmatterKey(key string) bool {
	key = strings.TrimSpace(key)
	if key == "" {
		return false
	}
	for _, r := range key {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-':
		case unicode.Is(unicode.Han, r):
		default:
			return false
		}
	}
	return true
}

func singleLine(s string) string {
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	return strings.TrimSpace(s)
}

// TruncateRunes 按字符截断，不切坏多字节字符。
func TruncateRunes(s string, n int) string {
	if n <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return string(runes[:n])
}

// looksLikeYAMLScalar 判断值会不会被标准 YAML 解析器读成非字符串标量（或语法坏掉）：
// 布尔/null/数字/日期/尾冒号。对这些值 `title: true` 在 PyYAML 里是 bool 而不是 "true"，
// `title: 123` 是 int，`title: null` 是 None，`title: 2026-12-20` 是 date，
// `title: a:` 直接解析失败。它们必须是带引号的字符串。
func looksLikeYAMLScalar(v string) bool {
	if strings.HasSuffix(v, ":") {
		return true
	}
	low := strings.ToLower(v)
	switch low {
	case "true", "false", "yes", "no", "on", "off", "y", "n",
		"null", "~", ".inf", "+.inf", "-.inf", ".nan":
		return true
	}
	if looksLikeNumber(v) || looksLikeDate(v) {
		return true
	}
	return false
}

// looksLikeNumber 覆盖 YAML 数字：可选正负号、整数、小数、科学计数、下划线与
// 0x/0o 前缀。只要「像一个数」就加引号，宁严勿松。
func looksLikeNumber(v string) bool {
	s := v
	if strings.HasPrefix(s, "+") || strings.HasPrefix(s, "-") {
		s = s[1:]
	}
	if s == "" {
		return false
	}
	digits := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= '0' && c <= '9':
			digits++
		case c == '.' || c == '_' || c == 'e' || c == 'E' || c == 'x' || c == 'X' ||
			c == 'o' || c == 'O' || c == '+' || c == '-':
		default:
			return false
		}
	}
	if digits == 0 {
		return false
	}
	// 至少得真的是个数值形状：首位是数字或 '.'，或 0x/0o。
	if (s[0] >= '0' && s[0] <= '9') || s[0] == '.' {
		return true
	}
	if strings.HasPrefix(s, "0x") || strings.HasPrefix(s, "0X") || strings.HasPrefix(s, "0o") || strings.HasPrefix(s, "0O") {
		return true
	}
	return false
}

// looksLikeDate 覆盖 YYYY-MM-DD（PyYAML 会解析成 datetime.date）。
func looksLikeDate(v string) bool {
	if len(v) != 10 {
		return false
	}
	for i, c := range []byte(v) {
		if i == 4 || i == 7 {
			if c != '-' {
				return false
			}
			continue
		}
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// appendKeyValue 写一个标量键；值里带换行时写成块标量（`key: |` + 缩进续行），
// 否则用 keyValue。块标量在解析侧会折叠回同一个值，往返稳定。
func appendKeyValue(lines []string, key, val string) []string {
	if strings.Contains(val, "\n") {
		lines = append(lines, key+": |")
		for _, line := range strings.Split(val, "\n") {
			lines = append(lines, "  "+line)
		}
		return lines
	}
	return append(lines, keyValue(key, val))
}
