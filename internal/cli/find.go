package cli

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"stele/internal/search"
	"stele/internal/store"
)

type findResult struct {
	itemJSON
	Score float64 `json:"score"`
}

type findStatsResult struct {
	Query     string       `json:"query"`
	Total     int          `json:"total"`
	Returned  int          `json:"returned"`
	Limit     int          `json:"limit"`
	Truncated bool         `json:"truncated"`
	Results   []findResult `json:"results"`
}

func (c *ctx) runFind(argv []string) int {
	p, err := parseFlags(flagSpec{"scope": true, "limit": true, "json": false, "stats": false}, argv)
	if err != nil {
		return c.usage("%v", err)
	}
	query := strings.Join(p.pos, " ")
	if strings.TrimSpace(query) == "" {
		return c.usage("find 需要关键词")
	}
	limit := 8
	if p.has("limit") {
		n, err := strconv.Atoi(p.str("limit", ""))
		if err != nil || n <= 0 {
			return c.usage("--limit 需要正整数")
		}
		limit = n
	}
	scopes, err := c.scopesFor(p.str("scope", "all"))
	c.noteNoProject()
	if err != nil {
		if errors.Is(err, errBadScope) {
			return c.usage("%v", err)
		}
		return c.fail("%v", err)
	}

	type candidate struct {
		scope *store.Scope
		entry store.Entry
	}
	var candidates []candidate
	var unreadable []string
	for _, sc := range scopes {
		res, err := sc.ListDetailed()
		if err != nil {
			return c.fail("%v", err)
		}
		for _, e := range res.Entries {
			candidates = append(candidates, candidate{scope: sc, entry: e})
		}
		for _, f := range res.Unreadable {
			unreadable = append(unreadable, string(sc.Kind)+"/"+displayName(f))
		}
	}

	docs := make([]search.Doc, len(candidates))
	for i, cand := range candidates {
		rank := 0
		if cand.scope.Kind == store.KindGlobal {
			rank = 1
		}
		docs[i] = search.Doc{
			File:  cand.entry.File,
			Title: cand.entry.Doc.Title,
			When:  cand.entry.Doc.When,
			Body:  cand.entry.Doc.Body,
			Rank:  rank,
		}
	}
	hits := search.Rank(query, docs)
	// 只返回真正命中的条目：分数为 0 的是「一个 token 都没对上」，列出来只是噪音。
	matched := hits[:0]
	for _, h := range hits {
		if h.Score > 0 {
			matched = append(matched, h)
		}
	}
	hits = matched
	total := len(hits)
	if total > limit {
		hits = hits[:limit]
	}

	results := make([]findResult, 0, len(hits))
	for _, hit := range hits {
		cand := candidates[hit.Index]
		results = append(results, findResult{
			itemJSON: itemFor(cand.scope, cand.entry),
			Score:    hit.Score,
		})
	}
	truncated := total > limit
	stats := findStatsResult{
		Query: query, Total: total, Returned: len(results), Limit: limit, Truncated: truncated, Results: results,
	}

	if len(unreadable) > 0 {
		// 检索结果里少了读不动的文件，就必须说：否则「没搜到」会被当成
		// 「不存在」。名单走 stderr（--json 的 stdout 必须是纯 JSON）。
		for _, name := range unreadable {
			fmt.Fprintf(c.errw, "读取失败: %s（权限或内容损坏，未纳入检索）\n", name)
		}
	}
	if total > limit {
		// --json 的 stdout 是数组（形状固定），截断信息只能走 stderr：
		// 否则脚本和人都看不出「还有 N 条被 --limit 截掉」。
		fmt.Fprintf(c.errw, "还有 %d 条匹配未显示（用 --limit %d 查看全部）\n", total-limit, total)
	}
	if p.boolean("json") {
		var payload any = results
		if p.boolean("stats") {
			payload = stats
		}
		if code := c.writeJSON(payload); code != 0 {
			return code
		}
		if len(unreadable) > 0 {
			return 1
		}
		return 0
	}
	for _, r := range results {
		line := fmt.Sprintf("%s  %s/%s  %s", formatScore(r.Score), r.Scope, displayName(r.ID), displayName(r.Title))
		if r.When != "" {
			line += " — " + displayName(r.When)
		}
		fmt.Fprintln(c.out, line)
	}
	if p.boolean("stats") {
		fmt.Fprintf(c.out, "共 %d 条匹配，显示 %d 条（limit %d）\n", stats.Total, stats.Returned, stats.Limit)
	}
	if len(unreadable) > 0 {
		return 1
	}
	return 0
}
