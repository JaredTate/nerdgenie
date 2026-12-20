package memory

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/JaredTate/nerdgenie/internal/contract"
)

// SearchFiltered finds facts, notes, episodes, and past messages matching
// options, trying an exact all-words match first and relaxing to any-word match
// when exact matching returns nothing. Results are mildly re-ranked so recent
// episodes and facts outrank noisy automated logs.
func (memory *Memory) SearchFiltered(ctx context.Context, options contract.SearchOptions) ([]contract.Fact, error) {
	limit := options.Limit
	if limit <= 0 || limit > maxSearchResults {
		limit = maxSearchResults
	}
	words := distinctWords(options.Query, anyWord)
	fetchLimit := limit * 3
	if fetchLimit > maxSearchResults {
		fetchLimit = maxSearchResults
	}

	var hits []searchHit
	var err error
	if len(words) == 0 {
		hits, err = memory.queryFilteredHits(ctx, "", options.Since, options.Until, fetchLimit, options.Query)
	} else {
		hits, err = memory.queryFilteredHits(ctx, andExpressionOf(words), options.Since, options.Until, fetchLimit, options.Query)
		if err == nil && len(hits) == 0 && len(words) > 1 {
			hits, err = memory.queryFilteredHits(ctx, expressionOf(words), options.Since, options.Until, fetchLimit, options.Query)
		}
	}
	if err != nil {
		return nil, err
	}
	ranked := rankSearchHits(hits, memory.clock.Now())
	if len(ranked) > limit {
		ranked = ranked[:limit]
	}
	found := make([]contract.Fact, 0, len(ranked))
	for _, hit := range ranked {
		found = append(found, hit.asFact())
	}
	return found, nil
}

// queryFilteredHits runs one bounded SQL search with optional time-window bounds.
func (memory *Memory) queryFilteredHits(ctx context.Context, expression string, since time.Time, until time.Time, limit int, rawQuery string) ([]searchHit, error) {
	clauses := []string{}
	arguments := []any{}
	if expression != "" {
		clauses = append(clauses, "memory_search MATCH ?")
		arguments = append(arguments, expression)
	}
	if !since.IsZero() {
		clauses = append(clauses, "indexed.recorded >= ?")
		arguments = append(arguments, asStoredTime(since))
	}
	if !until.IsZero() {
		clauses = append(clauses, "indexed.recorded <= ?")
		arguments = append(arguments, asStoredTime(until))
	}

	statement := searchColumns + searchTables
	if len(clauses) > 0 {
		statement += " WHERE " + strings.Join(clauses, " AND ")
	}
	if expression != "" {
		statement += " ORDER BY bm25(memory_search), indexed.recorded DESC LIMIT ?"
	} else {
		statement += " ORDER BY indexed.recorded DESC, indexed.row_id DESC LIMIT ?"
	}
	arguments = append(arguments, limit)
	return memory.searchHits(ctx, statement, arguments, rawQuery)
}

// andExpressionOf joins query tokens with AND so every word must appear.
func andExpressionOf(words []string) string {
	terms := make([]string, 0, len(words))
	for _, word := range words {
		terms = append(terms, `"`+word+`"`)
	}
	return strings.Join(terms, " AND ")
}

// rankSearchHits applies a gentle preference for episodes and facts over raw
// message snippets while preserving recency within the same tier.
func rankSearchHits(hits []searchHit, now time.Time) []searchHit {
	if len(hits) <= 1 {
		return hits
	}
	type weighted struct {
		hit   searchHit
		score int
	}
	scored := make([]weighted, 0, len(hits))
	for index, hit := range hits {
		weight := (len(hits) - index) * 4
		switch hit.kind {
		case episodeEntry:
			weight += 12
		case factEntry:
			if hit.supersededBy == "" {
				weight += 8
			} else {
				weight -= 6
			}
		case noteEntry:
			weight += 4
		}
		recorded := fromStoredTime(hit.recorded)
		if !recorded.IsZero() && !now.IsZero() {
			age := now.Sub(recorded)
			if age >= 0 && age <= 48*time.Hour {
				weight += 6
			} else if age >= 0 && age <= 14*24*time.Hour {
				weight += 3
			}
		}
		scored = append(scored, weighted{hit: hit, score: weight})
	}
	slices.SortStableFunc(scored, func(first weighted, second weighted) int {
		return second.score - first.score
	})
	ordered := make([]searchHit, 0, len(scored))
	for _, item := range scored {
		ordered = append(ordered, item.hit)
	}
	return ordered
}
