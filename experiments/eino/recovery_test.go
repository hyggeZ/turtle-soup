package experiment

import (
	"bytes"
	"context"
	"testing"

	"github.com/cloudwego/eino/compose"
)

type checkpointStore map[string][]byte

func (s checkpointStore) Get(_ context.Context, key string) ([]byte, bool, error) {
	value, found := s[key]
	return bytes.Clone(value), found, nil
}

func (s checkpointStore) Set(_ context.Context, key string, value []byte) error {
	s[key] = bytes.Clone(value)
	return nil
}

func TestEinoReviewResumesWithoutReplayingDraftStep(t *testing.T) {
	ctx := t.Context()
	store := checkpointStore{}
	draftCalls, reviewCalls := 0, 0
	build := func() compose.Runnable[string, string] {
		graph := compose.NewGraph[string, string]()
		add := func(err error) {
			if err != nil {
				t.Fatal(err)
			}
		}
		add(graph.AddLambdaNode("draft", compose.InvokableLambda(func(_ context.Context, draft string) (string, error) {
			draftCalls++
			return "checked:" + draft, nil
		})))
		add(graph.AddLambdaNode("review", compose.InvokableLambda(func(_ context.Context, draft string) (string, error) {
			reviewCalls++
			return "reviewed:" + draft, nil
		})))
		add(graph.AddEdge(compose.START, "draft"))
		add(graph.AddEdge("draft", "review"))
		add(graph.AddEdge("review", compose.END))
		runnable, err := graph.Compile(ctx, compose.WithCheckPointStore(store), compose.WithInterruptBeforeNodes([]string{"review"}))
		add(err)
		return runnable
	}
	if _, err := build().Invoke(ctx, "fixture", compose.WithCheckPointID("fixture-1")); err == nil || len(store) != 1 || draftCalls != 1 || reviewCalls != 0 {
		t.Fatalf("expected durable interruption: store=%d draft=%d review=%d err=%v", len(store), draftCalls, reviewCalls, err)
	}
	result, err := build().Invoke(ctx, "unused", compose.WithCheckPointID("fixture-1"))
	if err != nil || draftCalls != 1 || reviewCalls != 1 || result != "reviewed:checked:fixture" {
		t.Fatalf("resume replayed prior work or lost state: output=%q calls=%d/%d err=%v", result, draftCalls, reviewCalls, err)
	}
}
