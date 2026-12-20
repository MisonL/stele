package search

import (
	"reflect"
	"testing"
)

func TestTokenizeCJKBigrams(t *testing.T) {
	tokens := Tokenize("生产发版审批")
	want := []string{"生产发版审批", "生产", "产发", "发版", "版审", "审批"}
	for _, w := range want {
		if !contains(tokens, w) {
			t.Fatalf("缺少 token %q（得到 %v）", w, tokens)
		}
	}
	single := Tokenize("锁")
	if !contains(single, "锁") {
		t.Fatalf("单字 CJK 应保留: %v", single)
	}
}

func TestTokenizeIdentifierSplitting(t *testing.T) {
	tokens := Tokenize("deployPipeline_Config")
	for _, want := range []string{"deploypipeline_config", "deploy", "pipeline", "config"} {
		if !contains(tokens, want) {
			t.Fatalf("缺少 token %q（得到 %v）", want, tokens)
		}
	}
	if !contains(Tokenize("USER_PREF"), "user") {
		t.Fatalf("大写 snake_case 没拆: %v", Tokenize("USER_PREF"))
	}
	if contains(tokens, "deployPipeline_Config") {
		t.Fatal("token 不应保留原大小写")
	}
}

func TestRankFieldWeightsAndStability(t *testing.T) {
	docs := []Doc{
		{File: "b_body.md", Title: "无关标题", When: "无关", Body: "这里提到部署流水线"},
		{File: "c_name.md", Title: "部署流水线约定", When: "无关", Body: "无关"},
		{File: "a_desc.md", Title: "无关标题", When: "部署流水线触发", Body: "无关"},
		{File: "d_none.md", Title: "别的", When: "别的", Body: "别的"},
	}
	hits := Rank("部署流水线", docs)
	if len(hits) != len(docs) {
		t.Fatalf("结果数 = %d", len(hits))
	}
	order := make([]string, 0, len(hits))
	for _, hit := range hits {
		order = append(order, docs[hit.Index].File)
	}
	if order[0] != "c_name.md" {
		t.Fatalf("name 命中的应排第一: %v", order)
	}
	if order[1] != "a_desc.md" {
		t.Fatalf("description 命中应排第二: %v", order)
	}
	if order[2] != "b_body.md" {
		t.Fatalf("正文命中应排第三: %v", order)
	}
	if hits[len(hits)-1].Score > hits[0].Score {
		t.Fatalf("分数没降序: %v", order)
	}

	// 并列按文件名升序，重复跑结果一致。
	tie := []Doc{
		{File: "b.md", Title: "同名条目", Body: ""},
		{File: "a.md", Title: "同名条目", Body: ""},
	}
	first := Rank("同名条目", tie)
	second := Rank("同名条目", tie)
	if first[0].Index != second[0].Index {
		t.Fatal("排序不稳定")
	}
	if tie[first[0].Index].File != "a.md" {
		t.Fatalf("并列应按文件名升序，得到 %s", tie[first[0].Index].File)
	}
}

func TestScoreZeroForEmptyQuery(t *testing.T) {
	if got := Score(nil, Doc{Title: "x"}); got != 0 {
		t.Fatalf("空查询分数 = %v", got)
	}
}

func TestTokenizeDedupes(t *testing.T) {
	tokens := Tokenize("abc abc")
	if !reflect.DeepEqual(tokens, []string{"abc"}) {
		t.Fatalf("去重且保序: %v", tokens)
	}
}

func contains(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
}

// 单字查询也要能命中（此前文档侧只有整串与二元组，查询「审」恒不命中）。
func TestSingleCharCJKQueryHits(t *testing.T) {
	docs := []Doc{{File: "发版审批人.md", Title: "发版审批人", When: "涉及生产发布时", Body: "找小周"}}
	hits := Rank("审", docs)
	if len(hits) != 1 || hits[0].Score <= 0 {
		t.Fatalf("单字查询应命中: %+v", hits)
	}
	// 单字命中不能把不相干的条目也算进去。
	docs = append(docs, Doc{File: "别的.md", Title: "别的", When: "无关", Body: "无关"})
	hits = Rank("审", docs)
	if hits[0].Score <= 0 || hits[1].Score != 0 {
		t.Fatalf("只有含该字的条目该得分: %+v", hits)
	}
}
