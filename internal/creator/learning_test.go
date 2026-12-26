package creator

import (
	"context"
	"testing"
	"turtle-soup/internal/learning"
)

type fixedFilter struct{ valid bool }

func (f fixedFilter) Live(context.Context) (learning.Weights, bool) {
	return learning.Weights{-4, 8}, f.valid
}
func TestLearningCannotExpandOrRemoveFirst(t *testing.T) {
	r := SearchResult{References: []Reference{{ID: 1, Title: "首条"}, {ID: 2, Title: "红伞"}, {ID: 3, Title: "黄昏"}}}
	out := applyLearning(t.Context(), fixedFilter{true}, "红伞", r)
	if len(out.References) != 2 || out.References[0].ID != 1 || out.References[1].ID != 2 {
		t.Fatal(out)
	}
	if len(applyLearning(t.Context(), fixedFilter{}, "红伞", r).References) != 3 {
		t.Fatal("fallback altered")
	}
	if len(applyLearning(t.Context(), fixedFilter{true}, "红伞", SearchResult{}).References) != 0 {
		t.Fatal("resurrected rejection")
	}
}
