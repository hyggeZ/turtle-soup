package creator

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

type blockingCatalog func(context.Context) ([]Reference, error)

func (f blockingCatalog) PublicReferences(ctx context.Context) ([]Reference, error) { return f(ctx) }

type blockingEmbedding func(context.Context, []string) ([][]float64, error)

func (f blockingEmbedding) Embed(ctx context.Context, in []string) ([][]float64, error) {
	return f(ctx, in)
}

func TestIndexedSearchOverlapsCatalogAndJoinsCanceledEmbedding(t *testing.T) {
	for _, fail := range []bool{false, true} {
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		started, ready, joined := make(chan struct{}), make(chan struct{}), make(chan struct{})
		catalogErr := errors.New("catalog offline")
		ref := Reference{ID: 3, Title: "钟表"}
		search := Search{
			Catalog: blockingCatalog(func(ctx context.Context) ([]Reference, error) {
				select {
				case <-started:
					if fail {
						return nil, catalogErr
					}
					close(ready)
					return []Reference{ref}, nil
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}),
			Embedding: blockingEmbedding(func(ctx context.Context, inputs []string) ([][]float64, error) {
				defer close(joined)
				if len(inputs) != 1 || inputs[0] != "钟表" {
					t.Errorf("unexpected vector input: %v", inputs)
				}
				close(started)
				select {
				case <-ready:
					return [][]float64{{1, 0}}, nil
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}),
			Index: relevanceVector{{Reference: ref, Similarity: 0.9}},
		}
		result, err := search.Find(ctx, "钟表", true)
		cancel()
		select {
		case <-joined:
		default:
			t.Fatal("embedding still running after Find")
		}
		if fail && !errors.Is(err, catalogErr) || !fail && (err != nil || result.Mode != "hybrid_index" || len(result.References) != 1) {
			t.Fatalf("fail=%v, result=%+v err=%v", fail, result, err)
		}
	}
}

func TestPrivateOrCanceledQuerySkipsVectorization(t *testing.T) {
	var calls atomic.Int32
	search := Search{Catalog: fixtureCatalog{{ID: 1, Title: "钟表"}}, Index: relevanceVector{},
		Embedding: blockingEmbedding(func(context.Context, []string) ([][]float64, error) {
			calls.Add(1)
			return nil, nil
		})}
	if _, err := search.Find(t.Context(), "钟表", false); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := search.Find(ctx, "钟表", true)
	if !errors.Is(err, context.Canceled) || calls.Load() != 0 {
		t.Fatalf("calls=%d error=%v", calls.Load(), err)
	}
}

func TestNoIndexFallbackRejectsWeakKeywords(t *testing.T) {
	s := Search{Catalog: fixtureCatalog{{ID: 1, Title: "钟表"}}, Embedding: relevanceEmbedding(false)}
	got, err := s.Find(t.Context(), "钟表修理更换电池", true)
	if err != nil || got.Mode != "keyword_fallback" || len(got.References) != 0 {
		t.Fatalf("%+v %v", got, err)
	}
}
