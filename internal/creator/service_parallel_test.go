package creator

import (
	"context"
	"testing"
	"time"

	"turtle-soup/internal/harness"
	"turtle-soup/internal/puzzleqa"
)

type waitingReviewer struct{ catalogRead <-chan struct{} }

func (r waitingReviewer) Review(ctx context.Context, _ puzzleqa.Draft) (puzzleqa.Report, error) {
	select {
	case <-r.catalogRead:
		return puzzleqa.Report{Verdict: "pass", Issues: []puzzleqa.Issue{}}, nil
	case <-ctx.Done():
		return puzzleqa.Report{}, ctx.Err()
	}
}

func TestReviewAndPublicSearchPreserveReferencesAndDraftIsolation(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	read := make(chan struct{})
	model := fixtureModel(func(messages []harness.Message, _ []harness.Definition) (harness.Reply, error) {
		if len(messages) == 2 {
			var calls []harness.Call
			for _, reply := range []harness.Reply{
				requested("1", "read_draft", "{}"),
				requested("2", "review_draft", "{}"),
				requested("3", "search_public", `{"query":"末班车"}`),
			} {
				calls = append(calls, reply.Message.ToolCalls...)
			}
			return harness.Reply{Message: harness.Message{ToolCalls: calls}}, nil
		}
		if len(messages) != 6 || messages[4].ToolCallID != "2" || messages[5].ToolCallID != "3" {
			t.Fatalf("tool replies out of order")
		}
		return harness.Reply{Message: harness.Message{Content: `{"advice":"可参考末班车","referenceIds":[5]}`}}, nil
	})
	service := Service{Model: model, Reviewer: waitingReviewer{read}, Search: Search{
		Catalog: blockingCatalog(func(context.Context) ([]Reference, error) {
			close(read)
			return []Reference{{ID: 5, Title: "末班车", Surface: "无人乘车。"}}, nil
		}),
		Embedding: blockingEmbedding(func(context.Context, []string) ([][]float64, error) {
			t.Error("model-supplied query sent to embedding provider")
			return nil, nil
		}),
	}}
	input := Input{Task: "复核草稿", Skill: "review", Draft: puzzleqa.Draft{
		Title: "深夜", Surface: "他错过了末班车。", Answer: "仅供作者查看的私有汤底。",
	}}
	var events []harness.Event
	out, err := service.Run(ctx, input, func(e harness.Event) { events = append(events, e) })
	if err != nil || out.Review == nil || out.Review.Verdict != "pass" || len(out.References) != 1 || out.References[0].ID != 5 ||
		len(events) != 5 || events[2].Name != "review_draft" || events[3].Name != "search_public" {
		t.Fatalf("review or references lost: %v, %+v", err, events)
	}
}
