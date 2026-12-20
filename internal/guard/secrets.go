package guard

import (
	"regexp"
	"strings"
)

// Rule 是一条凭证检测规则。
type Rule struct {
	Name    string
	Pattern *regexp.Regexp
}

// Finding 是一次密钥命中的位置，只带规则名与行号，不回显原文。
type Finding struct {
	Rule string
	Line int
}

// Rules 是写入前必须通过的 17 条凭证规则。
var Rules = []Rule{
	{Name: "private_key", Pattern: regexp.MustCompile(`-----BEGIN [A-Za-z0-9 ]*PRIVATE KEY-----`)},
	{Name: "anthropic_key", Pattern: regexp.MustCompile(`sk-ant-[A-Za-z0-9_-]{4,}`)},
	{Name: "openai_key", Pattern: regexp.MustCompile(`\bsk-(?:proj-|svcacct-|admin-|None-)?[A-Za-z0-9_-]{24,}`)},
	{Name: "github_token", Pattern: regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9]{30,}`)},
	{Name: "github_pat", Pattern: regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]{20,}`)},
	{Name: "aws_access_key", Pattern: regexp.MustCompile(`\b(?:AKIA|ASIA)[A-Z0-9]{16}\b`)},
	{Name: "google_api_key", Pattern: regexp.MustCompile(`\bAIza[A-Za-z0-9_-]{35}`)},
	{Name: "slack_token", Pattern: regexp.MustCompile(`\bxox[baprs]-[A-Za-z0-9-]{10,}`)},
	{Name: "stripe_live_key", Pattern: regexp.MustCompile(`\b[rs]k_live_[A-Za-z0-9]{10,}`)},
	{Name: "jwt", Pattern: regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.eyJ[A-Za-z0-9_-]{10,}`)},
	{Name: "db_uri_with_password", Pattern: regexp.MustCompile(`(?i)\b(?:postgres(?:ql)?|mysql|mongodb(?:\+srv)?|redis|amqp)://[^\s:/?#]+:[^\s@]+@`)},
	{Name: "gitlab_pat", Pattern: regexp.MustCompile(`\bglpat-[A-Za-z0-9_-]{20,}`)},
	{Name: "huggingface_token", Pattern: regexp.MustCompile(`\bhf_[A-Za-z0-9]{30,}`)},
	{Name: "npm_token", Pattern: regexp.MustCompile(`\bnpm_[A-Za-z0-9]{30,}`)},
	{Name: "slack_webhook", Pattern: regexp.MustCompile(`https://hooks\.slack\.com/services/[A-Za-z0-9/+]{20,}`)},
	{Name: "bearer_token", Pattern: regexp.MustCompile(`(?i)\bBearer\s+[A-Za-z0-9._~+/-]{24,}=*`)},
	{Name: "url_credential", Pattern: regexp.MustCompile(`(?i)[?&](?:access_token|api[_-]?key|token|secret)=[A-Za-z0-9._~+/-]{20,}`)},
}

// ScanSecrets 逐行扫描内容，返回第一处命中的规则名与行号。
func ScanSecrets(content string) (Finding, bool) {
	for i, line := range strings.Split(content, "\n") {
		for _, rule := range Rules {
			if rule.Pattern.MatchString(line) {
				return Finding{Rule: rule.Name, Line: i + 1}, true
			}
		}
	}
	return Finding{}, false
}

var privateBlock = regexp.MustCompile(`(?is)<private>.*?</private>`)

// StripPrivate 剔除 <private>...</private> 区块（大小写不敏感、跨行）。
func StripPrivate(s string) string {
	if !strings.Contains(strings.ToLower(s), "<private>") {
		return s
	}
	stripped := privateBlock.ReplaceAllString(s, "")
	if stripped == s {
		// 只有字面的 `<private>` 字样、没有闭合的 `</private>`：什么都没剔除，
		// 就不能动格式（以前会顺手折叠正文里的连续空行）。
		return s
	}
	return collapseBlankRuns(stripped)
}

func collapseBlankRuns(s string) string {
	lines := strings.Split(s, "\n")
	out := make([]string, 0, len(lines))
	blank := 0
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			blank++
			if blank > 1 {
				continue
			}
		} else {
			blank = 0
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}
