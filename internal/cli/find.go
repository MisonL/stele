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

func (c *ctx) runFind(argv []string) int {
	p, err := parseFlags(flagSpec{"scope": true, "limit": true, "json": false}, argv)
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
	for _, sc := range scopes {
		entries, err := sc.List()
		if err != nil {
			return c.fail("%v", err)
		}
		for _, e := range entries {
			candidates = append(candidates, candidate{scope: sc, entry: e})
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
	if len(hits) > limit {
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

	if p.boolean("json") {
		return c.writeJSON(results)
	}
	for _, r := range results {
		line := fmt.Sprintf("%s  %s/%s  %s", formatScore(r.Score), r.Scope, displayName(r.ID), displayName(r.Title))
		if r.When != "" {
			line += " — " + displayName(r.When)
		}
		fmt.Fprintln(c.out, line)
	}
	return 0
}
