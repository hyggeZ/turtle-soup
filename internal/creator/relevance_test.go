package creator

import (
	"context"
	"errors"
	"testing"
)

type relevanceVector []ScoredReference

func (r relevanceVector) Nearest(context.Context, []float64, int) ([]ScoredReference, error) {
	return r, nil
}

type relevanceEmbedding bool

func (ok relevanceEmbedding) Embed(context.Context, []string) ([][]float64, error) {
	if !ok {
		return nil, errors.New("fixture provider unavailable")
	}
	return [][]float64{{1, 0}}, nil
}

func TestIndexedRelevanceSeparatesEmptyFromFallback(t *testing.T) {
	weak := Reference{ID: 1, Title: "荒漠旅行", Surface: "一位游客在荒漠里的钟表店等人。"}
	strong := Reference{ID: 2, Title: "静止的计时器", Surface: "没有通电的计时装置在正午停住。"}
	search := Search{
		Catalog: fixedReferences{weak, strong}, Embedding: relevanceEmbedding(true), MinSimilarity: 0.5,
		Index: relevanceVector{{Reference: strong, Similarity: 0.8}, {Reference: weak, Similarity: 0.2}},
	}
	result, err := search.Find(t.Context(), "钟表停止工作", true)
	if err != nil || result.Mode != "hybrid_index" || len(result.References) != 1 || result.References[0].ID != 2 {
		t.Fatalf("weak keyword candidate should be dropped: %+v %v", result, err)
	}
	search.Index = relevanceVector{{Reference: strong, Similarity: 0.2}}
	result, err = search.Find(t.Context(), "火星采样", true)
	if err != nil || result.Mode != "hybrid_index" || len(result.References) != 0 {
		t.Fatalf("empty relevance result should be successful: %+v %v", result, err)
	}
	search.Embedding = relevanceEmbedding(false)
	weakFallback, err := search.Find(t.Context(), "钟表修理更换电池", true)
	if err != nil || weakFallback.Mode != "keyword_fallback" || len(weakFallback.References) != 0 {
		t.Fatalf("weak keyword evidence should not become a fallback hit: %+v %v", weakFallback, err)
	}
	result, err = search.Find(t.Context(), "钟表", true)
	if err != nil || result.Mode != "keyword_fallback" || len(result.References) != 1 {
		t.Fatalf("upstream failure should fall back to keywords: %+v %v", result, err)
	}
}
