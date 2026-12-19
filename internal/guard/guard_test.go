package guard

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestScanSecretsCoversAllRules(t *testing.T) {
	cases := map[string]string{
		"private_key":          "-----BEGIN OPENSSH PRIVATE KEY-----",
		"anthropic_key":        "token sk-ant-api03-AbCdEfGhIjKlMnOp",
		"openai_key":           "sk-AbCdEfGhIjKlMnOpQrStUvWx",
		"github_token":         "ghp_AbCdEfGhIjKlMnOpQrStUvWxYz0123456789",
		"github_pat":           "github_pat_11ABCDEFGHiJKLMNOPqrstuv",
		"aws_access_key":       "AKIAIOSFODNN7EXAMPLE",
		"google_api_key":       "AIzaSyA1234567890abcdefghijklmnopqrstuv",
		"slack_token":          "xoxb-1234567890-abcdefghij",
		"stripe_live_key":      "sk_live_51Habcdefghijklmn",
		"jwt":                  "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0",
		"db_uri_with_password": "postgres://user:secret@db.example.com:5432/app",
	}
	for rule, payload := range cases {
		content := "这是正文\n还有一行\n" + payload + "\n"
		finding, ok := ScanSecrets(content)
		if !ok {
			t.Errorf("规则 %s 没命中: %q", rule, payload)
			continue
		}
		if finding.Rule != rule {
			t.Errorf("规则 %s 命中了 %s", rule, finding.Rule)
		}
		if finding.Line != 3 {
			t.Errorf("规则 %s 行号 = %d, want 3", rule, finding.Line)
		}
	}

	clean := "构建用 go build ./...\n发版前找小周审批\nsk-短得不像密钥\n"
	if finding, ok := ScanSecrets(clean); ok {
		t.Fatalf("干净文本被误判: %+v", finding)
	}
}

func TestStripPrivate(t *testing.T) {
	in := "开头\n<private>这里是秘密\n跨行也要剔除</private>\n结尾"
	got := StripPrivate(in)
	if strings.Contains(strings.ToLower(got), "private") || strings.Contains(got, "秘密") {
		t.Fatalf("没剔除干净: %q", got)
	}
	if !strings.Contains(got, "开头") || !strings.Contains(got, "结尾") {
		t.Fatalf("正文被误删: %q", got)
	}

	upper := "a<PRIVATE>b</PRIVATE>c"
	if got := StripPrivate(upper); strings.Contains(got, "b") {
		t.Fatalf("大小写不敏感剥离失败: %q", got)
	}
}

func TestFileNameFor(t *testing.T) {
	cases := []struct{ name, want string }{
		{"发版审批人约定", "发版审批人约定.md"},
		{"my pref/v2", "my_pref_v2.md"},
		{"a b", "a_b.md"},
		{"", "note.md"},
	}
	for _, c := range cases {
		if got := FileNameFor(c.name); got != c.want {
			t.Errorf("FileNameFor(%q) = %q, want %q", c.name, got, c.want)
		}
	}

	long := FileNameFor(strings.Repeat("长", 80))
	if n := len([]rune(strings.TrimSuffix(long, ".md"))); n != 48 {
		t.Fatalf("slug 长度 = %d, want 48", n)
	}
}

func TestValidateFileName(t *testing.T) {
	bad := []string{"", "a/b.md", `a\b.md`, "..md", "x..y.md", "../x.md", "MEMORY.md", "note.txt"}
	for _, name := range bad {
		if err := ValidateFileName(name); err == nil {
			t.Errorf("%q 应当被拒绝", name)
		}
	}
	if err := ValidateFileName("project_发版.md"); err != nil {
		t.Errorf("中文文件名应通过: %v", err)
	}
	if err := ValidateFileName("user_note.md"); err != nil {
		t.Errorf("user_note.md 应通过: %v", err)
	}
	if err := ValidateFileName("x..y"); err == nil {
		t.Error("x..y 缺少 .md 后缀，应被拒绝")
	}
}

func TestEnsureNoSymlink(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "evil")); err != nil {
		t.Skipf("当前环境不支持软链: %v", err)
	}
	if err := EnsureNoSymlink(root, filepath.Join(root, "evil", "a.md")); err == nil {
		t.Fatal("软链目录应被拒绝")
	}

	ok := filepath.Join(root, "global", "a.md")
	if err := EnsureNoSymlink(root, ok); err != nil {
		t.Fatalf("普通路径被误判: %v", err)
	}
	if err := EnsureNoSymlink(root, filepath.Join(filepath.Dir(root), "a.md")); !errors.Is(err, ErrInvalidName) {
		t.Fatalf("越界路径应被拒绝: %v", err)
	}
}

// 评审实测放行过的形态，逐条锁死。
func TestScanSecretsCoversCommonLeaks(t *testing.T) {
	cases := map[string]string{
		// 假凭据拆成拼接：GitHub push protection 会把源码里静态出现的
		// 真格式 token（哪怕一眼假）当成泄漏拦下推送。运行时拼出的值
		// 与原来完全一致，扫描器照样命中。
		"gitlab_pat":        "token = " + "glpat" + "-AbCdEf1234567890XyZa",
		"huggingface_token": "hf_AbCdEfGhIjKlMnOpQrStUvWxYz012345",
		"npm_token":         "//registry.npmjs.org/:_authToken=npm_AbCdEfGhIjKlMnOpQrStUvWxYz0123456789",
		"slack_webhook":     "https://hooks.slack" + ".com/services/T00000000/B00000000/AbCdEfGhIjKlMnOpQrStUvWx",
		"bearer_token":      "Authorization: Bearer AbCdEfGhIjKlMnOpQrStUvWxYz012345",
		"url_credential":    "https://api.example.com/v1?access_token=AbCdEfGhIjKlMnOpQrStUv",
	}
	for want, text := range cases {
		finding, hit := ScanSecrets(text)
		if !hit {
			t.Errorf("%s 未被拦截: %s", want, text)
			continue
		}
		if finding.Rule != want {
			t.Errorf("期望规则 %s，实际 %s（%s）", want, finding.Rule, text)
		}
	}
}

// 正常文风不能被误拦（说明性文字里出现规则名不该写不进去）。
func TestScanSecretsAllowsProse(t *testing.T) {
	for _, text := range []string{
		"这里记录的是发版流程，不涉及任何凭证。",
		"参见 docs/secrets.md 里关于 sk- 前缀的说明（不含真实 key）。",
		"命令是 stele write --type project --name 标题。",
	} {
		if finding, hit := ScanSecrets(text); hit {
			t.Errorf("误拦: %q（规则 %s）", text, finding.Rule)
		}
	}
}

// 官方 OpenAI 项目的 sk-proj- 形态带连字符，旧的 [A-Za-z0-9]{24,} 匹配不到。
func TestScanSecretsOpenAIProjectKeys(t *testing.T) {
	for _, s := range []string{
		"sk-proj-AbCdEfGhIjKlMnOpQrStUvWxYz012345",
		"sk-svcacct-AbCdEfGhIjKlMnOpQrStUvWxYz012345",
		"sk-ant-api03-AbCdEfGhIjKlMnOpQrStUvWxYz",
	} {
		if _, hit := ScanSecrets("key = " + s); !hit {
			t.Errorf("未拦截: %s", s[:20])
		}
	}
}

// Windows 保留设备名与控制字符：Unix 上合法但拿到 Windows 上用不了，或者会
// 搅乱终端——写路径必须挡住（跨平台校验，不在 Windows 上才拦）。
func TestValidateFileNameRejectsDevicesAndControlChars(t *testing.T) {
	for _, bad := range []string{"NUL.md", "con.md", "COM1.md", "LPT9.md", "aux.md", "带\x1b控制.md", "带\x00空字节.md",
		"NUL.tar.gz.md", "COM¹.md", "LPT³.md", "CONIN$.md", "CLOCK$.md"} {
		if err := ValidateFileName(bad); err == nil {
			t.Fatalf("%q 应被拒绝", bad)
		}
	}
	for _, good := range []string{"正常.md", "console.md", "com10.md", "topic.md"} {
		if err := ValidateFileName(good); err != nil {
			t.Fatalf("%q 不应被拒绝: %v", good, err)
		}
	}
}
