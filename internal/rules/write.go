package rules

import (
	"fmt"
	"os"

	"stele/internal/atomicfile"
)

// writePreserving 原子写一个文件，并保留原权限。
//
// 与 store 里的写入不同，这里的目标是用户的主档：它原来是 0644 就还是 0644，
// 不能因为 stele 改写过就变成只有自己能读——很多 harness 用别的用户或容器读它。
//
// 主档所在目录通常不是 stele 管的，所以不能用 store 里那套 0700/0600 约定。
func writePreserving(path string, data []byte, mode os.FileMode) error {
	if err := atomicfile.Write(path, data, mode, ".stele-agents-*"); err != nil {
		return fmt.Errorf("替换主档失败: %w", err)
	}
	return nil
}
