package creator

import (
	"context"
	"math"
	"slices"
	"strings"
	"unicode"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Reference contains only fields visible in the public feed.
type Reference struct {
	ID      int64  `json:"id"`
	Title   string `json:"title"`
	Surface string `json:"surface"`
}

type Catalog interface {
	PublicReferences(context.Context) ([]Reference, error)
}

type PGCatalog struct{ DB *pgxpool.Pool }

func (c PGCatalog) PublicReferences(ctx context.Context) ([]Reference, error) {
	rows, err := c.DB.Query(ctx, `SELECT id,title,left(surface,600) FROM soups
		WHERE deleted_at IS NULL AND hidden_at IS NULL ORDER BY created_at DESC,id DESC LIMIT 200`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]Reference, 0)
	for rows.Next() {
		var ref Reference
		if err := rows.Scan(&ref.ID, &ref.Title, &ref.Surface); err != nil {
			return nil, err
		}
		items = append(items, ref)
	}
	return items, rows.Err()
}

type Embedder interface {
	Embed(context.Context, []string) ([][]float64, error)
}

type Search struct {
	Catalog   Catalog
	Embedding Embedder
}

type SearchResult struct {
	Mode       string      `json:"mode"`
	References []Reference `json:"references"`
}

func (s Search) Find(ctx context.Context, query string, semantic bool) (SearchResult, error) {
	items, err := s.Catalog.PublicReferences(ctx)
	if err != nil {
		return SearchResult{}, err
	}
	query = strings.ToLower(strings.TrimSpace(query))
	words := grams(query)
	type ranked struct {
		ref   Reference
		score float64
	}
	ranks := make([]ranked, 0, len(items))
	mode := "keyword"
	for _, item := range items {
		body := strings.ToLower(item.Title + " " + item.Surface)
		hits := 0.0
		for _, word := range words {
			if strings.Contains(body, word) {
				hits++
			}
		}
		if query != "" && strings.Contains(body, query) {
			hits += 2
		}
		ranks = append(ranks, ranked{item, hits / float64(max(1, len(words)))})
	}
	sortRanks := func() {
		slices.SortStableFunc(ranks, func(a, b ranked) int {
			if a.score > b.score {
				return -1
			}
			if a.score < b.score {
				return 1
			}
			return 0
		})
	}
	sortRanks()
	if semantic && s.Embedding != nil && len(ranks) > 0 {
		// Re-rank a bounded candidate set without indexing any private content.
		inputs := []string{query}
		for _, item := range ranks[:min(8, len(ranks))] {
			inputs = append(inputs, item.ref.Title+"\n"+item.ref.Surface)
		}
		if vectors, embedErr := s.Embedding.Embed(ctx, inputs); embedErr == nil && len(vectors) == len(inputs) {
			mode = "semantic_rerank"
			ranks = ranks[:len(inputs)-1]
			for i := range ranks {
				ranks[i].score = min(1, ranks[i].score)*0.35 + max(0, cosine(vectors[0], vectors[i+1]))*0.65
			}
			sortRanks()
		} else {
			mode = "keyword_fallback"
		}
	}
	result := SearchResult{Mode: mode, References: make([]Reference, 0, 5)}
	for _, item := range ranks {
		if item.score <= 0 || len(result.References) >= 5 {
			break
		}
		result.References = append(result.References, item.ref)
	}
	return result, ctx.Err()
}

func grams(text string) []string {
	out := make([]string, 0)
	for _, field := range strings.FieldsFunc(text, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) }) {
		runes := []rune(field)
		if !strings.ContainsFunc(field, func(r rune) bool { return unicode.Is(unicode.Han, r) }) || len(runes) == 1 {
			out = append(out, field)
			continue
		}
		for i := 1; i < len(runes); i++ {
			out = append(out, string(runes[i-1:i+1]))
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func cosine(a, b []float64) float64 {
	if len(a) != len(b) {
		return 0
	}
	dot, aa, bb := 0.0, 0.0, 0.0
	for i := range a {
		dot += a[i] * b[i]
		aa += a[i] * a[i]
		bb += b[i] * b[i]
	}
	if aa == 0 || bb == 0 {
		return 0
	}
	return dot / math.Sqrt(aa*bb)
}
