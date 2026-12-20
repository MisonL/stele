#!/bin/sh
# check-release-version.sh — 校验 release 工作流收到的 tag 版本号。
#
#   scripts/check-release-version.sh 0.5.5   # 合法 → exit 0
#   scripts/check-release-version.sh 0.6.0-rc.1  # 预发布不支持 → exit 2
#
# 为什么单独成脚本：release.yml 只由 v* tag 触发，`v0.6.0-rc.1` 也会进来；内联在 YAML
# 里的 shell 测不到，改成脚本就能在 tests/versioning.sh 里钉住。
set -eu

ver=${1:-}
case "$ver" in
  ''|*[!0-9.]*|.*|*.|*..*)
    printf 'check-release-version: 版本号 %s 不是三段式数字（预发布/构建元数据暂不支持，见 ADR 0006）\n' "$ver" >&2
    exit 2
    ;;
esac
printf '%s' "$ver" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+$' || {
  printf 'check-release-version: 版本号 %s 不是三段式数字（见 ADR 0006）\n' "$ver" >&2
  exit 2
}
