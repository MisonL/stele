# stele 工程入口。本地与 CI 跑同一条命令，避免「本地过了 CI 挂」。
#
#   make            构建（带版本元数据）
#   make check      全部质量门禁：格式 / vet / 单测 / 竞态 / 覆盖率 / lint
#   make ci         CI 用的那条（比 check 多跑验收与容器检查）
#
SHELL := /bin/sh
GO ?= go
BIN := stele
PKG := ./cmd/stele
VERSION_PKG := stele/internal/version

# 构建缓存默认放临时目录：外置盘上的 Go 缓存常常没有写权限。
GOCACHE ?= $(or $(TMPDIR),/tmp)/stele-gocache
export GOCACHE

# 版本号单一来源是 internal/version/version.go；提取失败要立刻报错，
# 不能让 make 静默产出 version=unknown 的二进制。
VERSION := $(shell sed -n 's/^var Version = "\([^"]*\)".*/\1/p' internal/version/version.go)
ifeq ($(strip $(VERSION)),)
$(error 无法从 internal/version/version.go 提取版本号；检查 var Version 那一行的格式)
endif
COMMIT := $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
# 构建时间戳默认取当前时间。要可复现构建就设 SOURCE_DATE_EPOCH（Unix 秒），
# 同一 commit + 同一 SOURCE_DATE_EPOCH 的两次构建产物逐字节一致。
ifneq ($(strip $(SOURCE_DATE_EPOCH)),)
DATE := $(shell date -u -r $(SOURCE_DATE_EPOCH) +%Y-%m-%dT%H:%M:%SZ)
else
DATE := $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
endif
LDFLAGS := -s -w \
	-X $(VERSION_PKG).Version=$(VERSION) \
	-X $(VERSION_PKG).Commit=$(COMMIT) \
	-X $(VERSION_PKG).Date=$(DATE)
GOFLAGS := -trimpath

.DEFAULT_GOAL := build
.PHONY: all check ci build install test race cover lint fmt fmt-check vet fuzz fuzz-real bench verify acceptance versioning docker bump changelog-audit release-check clean help

## all: 质量门禁全集（不含验收与容器检查）
all: fmt-check vet test race cover lint build

## check: all 的别名。历史上有过「声明了 check 却没定义规则」的事故——
## GNU make 对这种目标打印 Nothing to be done 还返回 0，门禁被静默跳过。
## 这里显式定义，并对缺规则做不了守卫，只能靠这一行注释提醒后来人。
check: all

## ci: CI 跑的那条（ci.yml 的每个 job 与这里一一对应：fuzz 也在里面）
ci: check verify acceptance versioning docker fuzz

## fuzz-real: 真模糊（逐目标时间盒；门禁不跑它，见 fuzz-nightly.yml）
FUZZTIME ?= 30s
fuzz-real:
	$(GO) test -run '^$$' -fuzz FuzzPatchRoundTrip -fuzztime "$(FUZZTIME)" ./internal/rules
	$(GO) test -run '^$$' -fuzz FuzzPatchIdempotent -fuzztime "$(FUZZTIME)" ./internal/rules
	$(GO) test -run '^$$' -fuzz FuzzPatchReplacePath -fuzztime "$(FUZZTIME)" ./internal/rules
	$(GO) test -run '^$$' -fuzz FuzzFrontmatter -fuzztime "$(FUZZTIME)" ./internal/store
	$(GO) test -run '^$$' -fuzz FuzzSlug -fuzztime "$(FUZZTIME)" ./internal/guard
	$(GO) test -run '^$$' -fuzz FuzzScanSecrets -fuzztime "$(FUZZTIME)" ./internal/guard

## version: 打印当前版本号（CI 与发版脚本用）
version:
	@echo $(VERSION)

## build: 构建带版本元数据的二进制
build:
	$(GO) build $(GOFLAGS) -ldflags "$(LDFLAGS)" -o $(BIN) $(PKG)

## install: 把当前构建装到 ~/.local/bin（不碰任何 Agent 配置）
install: build
	@test -n "$(HOME)" || { echo "HOME 未设置，拒绝安装到 /.local/bin" >&2; exit 1; }
	@mkdir -p $(HOME)/.local/bin
	install -m 0755 $(BIN) $(HOME)/.local/bin/stele
	@echo "已安装 $(HOME)/.local/bin/stele"

## test: 单元测试
test:
	$(GO) test ./...

## race: 竞态检测（比普通测试慢）
race:
	$(GO) test -race ./...

## cover: 覆盖率（-func 的退出码不能被 tail 吞掉）
cover:
	$(GO) test -coverprofile=coverage.out ./...
	@$(GO) tool cover -func=coverage.out > coverage.txt; status=$$?; tail -1 coverage.txt; rm -f coverage.txt; exit $$status

## lint: golangci-lint。缺工具要显式失败：静默跳过会让「质量门禁全过」变成假话。
lint:
	@command -v golangci-lint >/dev/null 2>&1 || { \
		echo "没有 golangci-lint：brew install golangci-lint，或 go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@latest" >&2; exit 1; }
	@GOLANGCI_LINT_CACHE="$${GOLANGCI_LINT_CACHE:-$$(pwd)/.golangci-cache}" golangci-lint run ./...

## fmt: 格式化
fmt:
	gofmt -w .

## fmt-check: 格式检查（CI 用）
fmt-check:
	@out=$$(gofmt -l .); \
	if [ -n "$$out" ]; then echo "以下文件格式不对："; echo "$$out"; exit 1; fi

## vet: go vet
vet:
	$(GO) vet ./...

## fuzz: 模糊测试目标作为普通测试跑一遍（种子语料冒烟，快）
fuzz:
	$(GO) test -run Fuzz ./internal/rules ./internal/store ./internal/guard

## bench: 基准测试
bench:
	$(GO) test -run '^$$' -bench . -benchmem ./internal/cli ./internal/search

## verify: 仓库自带的九步验收
verify:
	./verify.sh

## acceptance: 隔离安装验收（不触碰真实家目录）
acceptance:
	./tests/acceptance.sh

## docker: Linux 容器里的验收（含大小写碰撞等 Linux 专项）
docker:
	./tests/docker/run.sh

## bump: 切版本：make bump BUMP=PATCH|MINOR|MAJOR [TAG=1]
bump:
	@if [ -z "$(BUMP)" ]; then \
		echo "用法: make bump BUMP=PATCH|MINOR|MAJOR [TAG=1]" >&2; exit 2; \
	fi
	@scripts/bump.sh $(BUMP) $(if $(TAG),--tag,)

## release-tag: 发布已切版待发布的当前版本（打 annotated tag，不切版本）
release-tag:
	@scripts/bump.sh --tag-current

## changelog-audit: 版本号 / CHANGELOG / tag 三方一致性审计
changelog-audit:
	@scripts/changelog-audit.sh

## versioning: 版本体系端到端测试（临时克隆里真跑 bump.sh）
versioning:
	@./tests/versioning.sh

## release-check: 发版前检查：tag、版本号、CHANGELOG 是否一致
release-check:
	@echo "版本: $(VERSION)  commit: $(COMMIT)"
	@grep -q "^## \[$(VERSION)\]" CHANGELOG.md || { echo "CHANGELOG 里没有 [$(VERSION)] 段"; exit 1; }
	@grep -q "Version = \"$(VERSION)\"" internal/version/version.go || { echo "internal/version/version.go 的版本号与 Makefile 不一致"; exit 1; }
	@if [ -n "$(VERSION_TAG)" ]; then \
		[ "$(VERSION_TAG)" = "v$(VERSION)" ] || { echo "tag $(VERSION_TAG) 与代码版本 v$(VERSION) 不一致"; exit 1; }; \
	fi
	@scripts/changelog-audit.sh --quiet || { echo "changelog-audit 未通过（见上方输出）"; exit 1; }
	@echo "发版检查通过"

## clean: 清理构建产物
clean:
	rm -f $(BIN) coverage.out

## help: 列出所有目标
help:
	@grep -E '^## ' $(MAKEFILE_LIST) | sed 's/^## /  /'
