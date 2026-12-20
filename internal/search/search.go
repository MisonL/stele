package search

import (
	"sort"
	"strings"
	"unicode"
)

// Doc 是一个可检索条目。
type Doc struct {
	File  string
	Title string
	When  string
	Body  string
	// Rank 是同分时的作用域权重：0 = project（更具体，优先），1 = global。
	Rank int
}

// Hit 是一条结果，Index 指向调用方传入的切片下标。
type Hit struct {
	Index int
	Score float64
}

// Rank 按分数降序排序，同分按文件名升序，保证结果稳定。
func Rank(query string, docs []Doc) []Hit {
	tokens := QueryTokens(query)
	hits := make([]Hit, 0, len(docs))
	for i := range docs {
		hits = append(hits, Hit{Index: i, Score: Score(tokens, docs[i])})
	}
	sort.SliceStable(hits, func(a, b int) bool {
		if hits[a].Score != hits[b].Score {
			return hits[a].Score > hits[b].Score
		}
		da, db := docs[hits[a].Index], docs[hits[b].Index]
		if da.Rank != db.Rank {
			return da.Rank < db.Rank // project 在前
		}
		return da.File < db.File
	})
	return hits
}

const (
	weightTitle = 5
	weightWhen  = 3
	weightFile  = 2
	weightBody  = 1
)

// Score 先按字段权重累积命中，再乘以查询覆盖率。
func Score(queryTokens []string, d Doc) float64 {
	if len(queryTokens) == 0 {
		return 0
	}
	total := 0.0
	matched := make(map[string]bool, len(queryTokens))
	fields := []struct {
		weight float64
		values map[string]bool
	}{
		{weightTitle, tokenSet(d.Title)},
		{weightWhen, tokenSet(d.When)},
		{weightFile, tokenSet(d.File)},
		{weightBody, tokenSet(d.Body)},
	}
	for _, field := range fields {
		for _, token := range queryTokens {
			if field.values[token] {
				total += field.weight
				matched[token] = true
			}
		}
	}
	if total == 0 {
		return 0
	}
	coverage := float64(len(matched)) / float64(len(queryTokens))
	return total * coverage
}

func tokenSet(s string) map[string]bool {
	set := make(map[string]bool)
	for _, token := range Tokenize(s) {
		set[token] = true
	}
	return set
}

// QueryTokens 是查询侧的分词：CJK 连续串只产出原串与相邻二元组（单字查询本身就是
// 一个单字段，原串就是那个字）。文档侧索引比查询侧多出单字（见 Tokenize），
// 但查询侧不能产出单字——否则多字查询会命中只含其中某个字的无关条目，
// 分数与命中集合都会变。
func QueryTokens(s string) []string {
	return tokenize(s, false)
}

// Tokenize 是文档侧索引的分词：归一化小写；CJK 连续串产出原串、相邻二元组与
// 每个单字（单字查询靠它命中）；ASCII 按非字母数字切分，并额外拆 snake_case 与
// camelCase。
func Tokenize(s string) []string {
	return tokenize(s, true)
}

func tokenize(s string, indexDocs bool) []string {
	var (
		out  []string
		seen = make(map[string]bool)
	)
	add := func(token string) {
		token = strings.ToLower(token)
		if token == "" || seen[token] {
			return
		}
		seen[token] = true
		out = append(out, token)
	}
	runes := []rune(s)
	for i := 0; i < len(runes); {
		switch {
		case isCJK(runes[i]):
			j := i
			for j < len(runes) && isCJK(runes[j]) {
				j++
			}
			seg := runes[i:j]
			add(string(seg))
			for k := 0; k+1 < len(seg); k++ {
				add(string(seg[k : k+2]))
			}
			// 单字只进文档索引：查询「审」只有这一个字，文档侧没有单字 token 就恒
			// 不命中；反过来查询侧产出单字会让「发布」命中只含「发」的条目。
			if indexDocs && len(seg) > 1 {
				for _, r := range seg {
					add(string(r))
				}
			}
			i = j
		case isWordRune(runes[i]):
			j := i
			for j < len(runes) && isWordRune(runes[j]) {
				j++
			}
			addWord(string(runes[i:j]), add)
			i = j
		default:
			i++
		}
	}
	return out
}

func addWord(word string, add func(string)) {
	add(word)
	parts := []string{word}
	if strings.Contains(word, "_") {
		parts = strings.Split(word, "_")
		for _, part := range parts {
			add(part)
		}
	}
	for _, part := range parts {
		if pieces := splitCamel(part); len(pieces) > 1 {
			for _, piece := range pieces {
				add(piece)
			}
		}
	}
}

func splitCamel(word string) []string {
	runes := []rune(word)
	var parts []string
	start := 0
	for i := 1; i < len(runes); i++ {
		if unicode.IsLower(runes[i-1]) && unicode.IsUpper(runes[i]) {
			parts = append(parts, string(runes[start:i]))
			start = i
		}
	}
	if start > 0 {
		parts = append(parts, string(runes[start:]))
	}
	return parts
}

func isWordRune(r rune) bool {
	return r == '_' || r < 128 && (unicode.IsLetter(r) || unicode.IsDigit(r))
}

func isCJK(r rune) bool {
	return unicode.Is(unicode.Han, r) ||
		unicode.Is(unicode.Hiragana, r) ||
		unicode.Is(unicode.Katakana, r) ||
		unicode.Is(unicode.Hangul, r)
}
