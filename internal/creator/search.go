package creator

import (
	"context"
	"log"
	"math"
	"slices"
	"strings"
	"time"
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

// DefaultV4Similarity is calibrated on the public-reference development suite.
const DefaultV4Similarity = 0.45

type Search struct {
	CombineEvidence bool
	CheckTopic      bool
	Filter          ReferenceFilter
	Catalog         Catalog
	Embedding       Embedder
	Index           VectorIndex
	MCP             *CatalogMCP
	MinSimilarity   float64
	EvidenceFloor   float64
}

type SearchResult struct {
	Mode       string      `json:"mode"`
	References []Reference `json:"references"`
	Source     string      `json:"source,omitempty"`
}

func (s Search) Find(ctx context.Context, query string, semantic bool) (SearchResult, error) {
	query = strings.ToLower(strings.TrimSpace(query))
	if err := ctx.Err(); err != nil {
		return SearchResult{}, err
	}
	var result SearchResult
	var err error
	if semantic && s.Embedding != nil && s.Index != nil {
		result, err = s.findIndexed(ctx, query)
	} else {
		result, err = s.catalogResults(ctx, query, semantic)
	}
	if err == nil && semantic {
		result = applyLearning(ctx, s.Filter, query, result)
		err = ctx.Err()
	}
	return result, err
}

func (s Search) catalogResults(ctx context.Context, query string, semantic bool) (SearchResult, error) {
	source := ""
	// The caller grants semantic/external lookup only for an explicit public query.
	if semantic && s.MCP != nil {
		keyword, err := s.MCP.Search(ctx, query)
		if err == nil {
			if s.Embedding != nil && s.Index != nil {
				return SearchResult{References: keyword, Source: "mcp"}, nil
			}
			return SearchResult{Mode: "keyword", Source: "mcp", References: credibleKeywords(query, keyword, nil)}, ctx.Err()
		}
		if ctx.Err() != nil {
			return SearchResult{}, ctx.Err()
		}
		log.Printf("creator catalog lookup fell back: %v", err)
		source = "mcp_fallback"
	}
	items, err := s.Catalog.PublicReferences(ctx)
	if err != nil {
		return SearchResult{}, err
	}
	words := grams(query)
	type ranked struct {
		ref   Reference
		score float64
	}
	ranks := make([]ranked, 0, len(items))
	mode := "keyword"
	for _, item := range items {
		ranks = append(ranks, ranked{item, lexicalScore(query, words, item)})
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
	if semantic && s.Embedding != nil && s.Index != nil {
		keyword := make([]Reference, 0, 12)
		for _, item := range ranks {
			if item.score <= 0 || len(keyword) >= 12 {
				break
			}
			keyword = append(keyword, item.ref)
		}
		return SearchResult{References: keyword, Source: source}, nil
	} else if semantic && s.Embedding != nil && len(ranks) > 0 {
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
	result := SearchResult{Mode: mode, Source: source, References: make([]Reference, 0, 5)}
	for _, item := range ranks {
		if item.score <= 0 || len(result.References) >= 5 {
			break
		}
		if semantic && mode != "semantic_rerank" && item.score < minLexicalCoverage {
			break
		}
		result.References = append(result.References, item.ref)
	}
	return result, ctx.Err()
}

// With an index, only the author-approved query is needed to start embedding.
// Join the request even when the catalog fails, before releasing a task slot.
func (s Search) findIndexed(ctx context.Context, query string) (SearchResult, error) {
	request, stop := context.WithTimeout(ctx, 9*time.Second)
	defer stop()
	ready := make(chan []float64, 1)
	go func() {
		var vector []float64
		defer func() {
			if recover() != nil {
				vector = nil
			}
			ready <- vector
		}()
		if vectors, err := s.Embedding.Embed(request, []string{query}); err == nil && len(vectors) == 1 {
			vector = vectors[0]
		}
	}()
	result, err := s.catalogResults(ctx, query, true)
	if err != nil {
		stop()
		<-ready
		return SearchResult{}, err
	}
	vector := <-ready
	if err := ctx.Err(); err != nil {
		return SearchResult{}, err
	}
	keyword, source := result.References, result.Source
	fallback := SearchResult{Mode: "keyword_fallback", Source: source}
	keywordFallback := func() (SearchResult, error) {
		refs := credibleKeywords(query, keyword, nil)
		fallback.References = refs[:min(5, len(refs))]
		return fallback, ctx.Err()
	}
	if len(vector) == 0 || request.Err() != nil {
		return keywordFallback()
	}
	matches, err := s.Index.Nearest(request, vector, 12)
	if err != nil || len(matches) == 0 {
		return keywordFallback()
	}
	minimum := max(s.MinSimilarity, s.EvidenceFloor)
	if s.EvidenceFloor > 0 && (!credibleQuery(query, matches, minimum, s.CombineEvidence) ||
		(s.CheckTopic && topicOnly(query, matches))) {
		// A rejection is a successful lookup. Keep only strong literal matches.
		literal := credibleKeywords(query, keyword, nil)
		return SearchResult{Mode: "hybrid_index", Source: source, References: literal[:min(5, len(literal))]}, ctx.Err()
	}
	dense := make([]Reference, 0, len(matches))
	accepted := make(map[int64]bool, len(matches))
	for _, match := range matches {
		if match.Similarity >= s.MinSimilarity {
			dense = append(dense, match.Reference)
			accepted[match.ID] = true
		}
	}
	if s.MinSimilarity > 0 {
		keyword = credibleKeywords(query, keyword, accepted)
	}
	return SearchResult{Mode: "hybrid_index", Source: source, References: fuseReferences(keyword, dense)}, ctx.Err()
}

const minLexicalCoverage = 0.66

func credibleKeywords(query string, keyword []Reference, accepted map[int64]bool) []Reference {
	words := grams(query)
	lexical := make([]Reference, 0, len(keyword))
	for _, ref := range keyword {
		if accepted[ref.ID] || lexicalScore(query, words, ref) >= minLexicalCoverage {
			lexical = append(lexical, ref)
		}
	}
	return lexical
}

func lexicalScore(query string, words []string, ref Reference) float64 {
	body := strings.ToLower(ref.Title + " " + ref.Surface)
	hits := 0.0
	for _, word := range words {
		if strings.Contains(body, word) {
			hits++
		}
	}
	if query != "" && strings.Contains(body, query) {
		hits += 2
	}
	return hits / float64(max(1, len(words)))
}

func fuseReferences(keyword, dense []Reference) []Reference {
	type candidate struct {
		ref   Reference
		score float64
	}
	items := map[int64]candidate{}
	for _, results := range [][]Reference{keyword, dense} {
		for i, ref := range results {
			item := items[ref.ID]
			item.ref = ref
			item.score += 1 / float64(60+i+1)
			items[ref.ID] = item
		}
	}
	ranks := make([]candidate, 0, len(items))
	for _, item := range items {
		ranks = append(ranks, item)
	}
	slices.SortFunc(ranks, func(a, b candidate) int {
		if a.score > b.score {
			return -1
		}
		if a.score < b.score {
			return 1
		}
		if a.ref.ID < b.ref.ID {
			return -1
		}
		if a.ref.ID > b.ref.ID {
			return 1
		}
		return 0
	})
	result := make([]Reference, 0, min(5, len(ranks)))
	for _, item := range ranks[:min(5, len(ranks))] {
		result = append(result, item.ref)
	}
	return result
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
