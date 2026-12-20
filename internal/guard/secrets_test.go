package guard

import (
	"strings"
	"testing"
)

// 只有字面 <private> 字样、没有闭合标签时什么都没剔除，就不能顺手折叠正文空行。
func TestStripPrivateLeavesFormatWhenNothingStripped(t *testing.T) {
	in := "a\n\n\n\nb\n\ndocs: 用 <private> 包住\n"
	if got := StripPrivate(in); got != in {
		t.Fatalf("没有可剔除的区块时不该改格式:\n in=%q\nout=%q", in, got)
	}
	// 真剔除时仍折叠。
	withBlock := "a\n\n\n<private>secret</private>\n\n\nb\n"
	if got := StripPrivate(withBlock); strings.Contains(got, "secret") {
		t.Fatalf("应剔除区块: %q", got)
	}
}
