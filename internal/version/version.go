// Package version 是版本号的唯一来源。
//
// 构建时可注入元数据，不需要额外依赖：
//
//	go build -ldflags "-X stele/internal/version.Commit=$(git rev-parse --short HEAD) \
//	  -X stele/internal/version.Date=$(date -u +%FT%TZ)" ./cmd/stele
//
// 未注入时回退到 runtime/debug 里的 VCS 信息（在 git 工作区内构建会自动带上），
// 都没有就明确报 unknown——不假装知道。
package version

import (
	"runtime"
	"runtime/debug"
	"strings"
)

// Version 是发布版本号，与 CHANGELOG.md 和 git tag 保持一致。
var Version = "0.6.1"

// 构建元数据，由 -ldflags -X 注入。
var (
	Commit = ""
	Date   = ""
	Dirty  = ""
)

// Info 是一次构建的完整身份。
type Info struct {
	Version string `json:"version"`
	Commit  string `json:"commit,omitempty"`
	Date    string `json:"date,omitempty"`
	Dirty   bool   `json:"dirty,omitempty"`
	Go      string `json:"go"`
	Path    string `json:"path,omitempty"`
}

// Get 返回当前构建的版本信息，按「显式注入 > VCS 构建信息 > unknown」取值。
func Get() Info {
	info := Info{
		Version: strings.TrimSpace(Version),
		Commit:  strings.TrimSpace(Commit),
		Date:    strings.TrimSpace(Date),
		Dirty:   strings.EqualFold(strings.TrimSpace(Dirty), "true"),
		Go:      runtime.Version(),
	}
	if bi, ok := debug.ReadBuildInfo(); ok {
		info.Path = bi.Path
		if info.Commit == "" || !info.Dirty {
			for _, s := range bi.Settings {
				switch s.Key {
				case "vcs.revision":
					if info.Commit == "" && len(s.Value) >= 7 {
						info.Commit = s.Value[:7]
					}
				case "vcs.modified":
					if !info.Dirty {
						info.Dirty = s.Value == "true"
					}
				}
			}
		}
	}
	if info.Version == "" {
		info.Version = "unknown"
	}
	return info
}

// String 是人读的单行形式。
func (i Info) String() string {
	s := "stele v" + i.Version
	if i.Commit != "" {
		s += " (" + i.Commit
		if i.Dirty {
			s += "+dirty"
		}
		s += ")"
	} else if i.Dirty {
		s += " (dirty)"
	}
	return s
}

// Detail 是 --verbose 的多行形式。
func (i Info) Detail() string {
	var b strings.Builder
	b.WriteString(i.String() + "\n")
	b.WriteString("commit: " + or(i.Commit) + "\n")
	b.WriteString("built:  " + or(i.Date) + "\n")
	tree := "clean"
	if i.Dirty {
		tree = "modified"
	}
	b.WriteString("tree:   " + tree + "\n")
	b.WriteString("go:     " + i.Go + "\n")
	return b.String()
}

func or(s string) string {
	if s == "" {
		return "unknown"
	}
	return s
}
