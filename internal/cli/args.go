package cli

import (
	"fmt"
	"path/filepath"
	"strings"
)

// parsed 是 --flag value / --flag=value 与位置参数混合解析的结果。
type parsed struct {
	strs  map[string]string
	bools map[string]bool
	pos   []string
}

// flagSpec 描述一个命令认识的参数：true 表示该参数要取值。
type flagSpec map[string]bool

func parseFlags(spec flagSpec, argv []string) (*parsed, error) {
	p := &parsed{strs: map[string]string{}, bools: map[string]bool{}}
	for i := 0; i < len(argv); i++ {
		arg := argv[i]
		switch {
		case arg == "--":
			p.pos = append(p.pos, argv[i+1:]...)
			return p, nil
		case strings.HasPrefix(arg, "--"):
			name, inline, hasInline := strings.Cut(strings.TrimPrefix(arg, "--"), "=")
			takesValue, ok := spec[name]
			if !ok {
				return nil, fmt.Errorf("未知参数 --%s", name)
			}
			if !takesValue {
				if hasInline {
					return nil, fmt.Errorf("参数 --%s 不接受取值", name)
				}
				p.bools[name] = true
				continue
			}
			if hasInline {
				p.strs[name] = inline
				continue
			}
			if i+1 >= len(argv) {
				return nil, fmt.Errorf("参数 --%s 缺少取值", name)
			}
			i++
			p.strs[name] = argv[i]
		default:
			p.pos = append(p.pos, arg)
		}
	}
	return p, nil
}

func (p *parsed) str(name, fallback string) string {
	if v, ok := p.strs[name]; ok {
		return v
	}
	return fallback
}

func (p *parsed) has(name string) bool {
	_, ok := p.strs[name]
	return ok || p.bools[name]
}

func (p *parsed) boolean(name string) bool {
	return p.bools[name]
}

// normalizeID 让 add 之后从 ls 复制出来的 id 能直接用于 cat/edit/rm。
// ls 展示的是去后缀的 id，这里补回 .md；已经带 .md 的原样返回。
func normalizeID(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return s
	}
	s = unescapeID(s)
	if strings.EqualFold(filepath.Ext(s), ".md") {
		return s
	}
	return s + ".md"
}

// parseRef 解析「可选的 scope/ 前缀 + id」。
// scope 只认 project / global / all；其它前缀整串当 id（保护手写的怪文件名，
// 最终由文件名校验报出「不能包含 /」这种更准确的错）。
func parseRef(raw string) (scope, id string) {
	raw = strings.TrimSpace(raw)
	if i := strings.IndexByte(raw, '/'); i > 0 {
		switch head := raw[:i]; head {
		case "project", "global", "all":
			return head, normalizeID(raw[i+1:])
		}
	}
	return "", normalizeID(raw)
}
