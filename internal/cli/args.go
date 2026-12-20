package cli

import (
	"fmt"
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

// parseRef 解析「可选的 scope/ 前缀 + 原始 id」。
// scope 只认 project / global / all；其它前缀整串当 id（保护手写的怪文件名，
// 最终由文件名校验报出「不能包含 /」这种更准确的错）。
//
// id 不做归一化：ls 打印的 id 可能带首尾空格、反斜杠或 `.md.md` 这类形状，
// 归一化（trim / 反转义 / 补后缀）会改变它指向的文件。归一化只在真查文件时按
// 候选顺序尝试（见 idCandidates）。
func parseRef(raw string) (scope, id string) {
	// 作用域前缀的探测忽略前导空白（复制粘贴常带），但 id 仍保留原文。
	probe := strings.TrimLeft(raw, " \t")
	if i := strings.IndexByte(probe, '/'); i > 0 {
		switch head := probe[:i]; head {
		case "project", "global", "all":
			return head, probe[i+1:]
		}
	}
	return "", raw
}
