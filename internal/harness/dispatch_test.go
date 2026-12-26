package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type batchModel struct {
	batch []Call
	got   []Message
}

func (*batchModel) Ready() bool { return true }

func (m *batchModel) Next(_ context.Context, messages []Message, _ []Definition) (Reply, error) {
	if len(messages) == 2 {
		return Reply{Message: Message{ToolCalls: m.batch}}, nil
	}
	m.got = messages[3:]
	return Reply{Message: Message{Content: "{}"}}, nil
}

func batch(names ...string) []Call {
	calls := make([]Call, len(names))
	for i, name := range names {
		calls[i].ID = fmt.Sprint(i)
		calls[i].Type = "function"
		calls[i].Function.Name = name
		calls[i].Function.Arguments = "{}"
	}
	return calls
}

func independent(name string, fn func(context.Context) (any, error)) Tool {
	return Tool{Definition: Definition{Name: name}, Independent: true,
		Execute: func(ctx context.Context, _ json.RawMessage) (any, error) { return fn(ctx) }}
}

func TestIndependentToolsJoinInModelOrder(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	secondDone := make(chan struct{})
	first := independent("review", func(ctx context.Context) (any, error) {
		select {
		case <-secondDone:
			return "first", nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	})
	second := independent("search", func(context.Context) (any, error) {
		close(secondDone)
		return "second", nil
	})
	m := &batchModel{batch: batch("review", "search")}
	var got []Event
	_, err := Run(ctx, m, "", "", []Tool{first, second}, func(e Event) { got = append(got, e) }, "search", "review")
	if err != nil || len(m.got) != 2 || m.got[0].Content != `"first"` || m.got[1].Content != `"second"` ||
		m.got[0].ToolCallID != "0" || m.got[1].ToolCallID != "1" || len(got) != 4 ||
		got[1].Name != "review" || got[2].Name != "search" || got[2].StartMS == nil {
		t.Fatalf("out of order: %v %+v %+v", err, m.got, got)
	}
}

func TestBatchRejectsDuplicateBeforeAnyTool(t *testing.T) {
	calls := batch("tool", "tool")
	calls[1].ID = calls[0].ID
	var n atomic.Int32
	tool := independent("tool", func(context.Context) (any, error) { n.Add(1); return nil, nil })
	_, err := Run(t.Context(), &batchModel{batch: calls}, "", "", []Tool{tool}, func(Event) {})
	if !errors.Is(err, ErrProtocol) || n.Load() != 0 {
		t.Fatalf("invalid batch ran %d tools, %v", n.Load(), err)
	}
}

func TestBatchRejectsInvalidArgumentsBeforeAnyTool(t *testing.T) {
	for _, args := range []string{"", "null", "[]", "{", "{}{}"} {
		calls := batch("a", "b")
		calls[1].Function.Arguments = args
		var n atomic.Int32
		tool := independent("a", func(context.Context) (any, error) { n.Add(1); return nil, nil })
		_, err := Run(t.Context(), &batchModel{batch: calls}, "", "", []Tool{tool}, func(Event) {})
		if !errors.Is(err, ErrProtocol) || n.Load() != 0 {
			t.Fatalf("invalid arguments %q ran %d tools, %v", args, n.Load(), err)
		}
	}
}

func TestSameNameAndDefaultToolsAreBarriers(t *testing.T) {
	var active, maxActive atomic.Int32
	fn := func(context.Context) (any, error) {
		count := active.Add(1)
		defer active.Add(-1)
		maxActive.CompareAndSwap(count-1, count)
		time.Sleep(2 * time.Millisecond)
		return true, nil
	}
	a, b := independent("a", fn), independent("b", fn)
	b.Independent = false
	m := &batchModel{batch: batch("a", "a", "b", "a")}
	_, err := Run(t.Context(), m, "", "", []Tool{a, b}, func(Event) {})
	if err != nil || len(m.got) != 4 || maxActive.Load() != 1 {
		t.Fatalf("concurrent serial calls: %v %d", err, maxActive.Load())
	}
}

func TestCancellationJoinsWorkersAndSkipsRest(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	var started, finished atomic.Int32
	fn := func(ctx context.Context) (any, error) {
		if started.Add(1) == 2 {
			cancel()
		}
		<-ctx.Done()
		finished.Add(1)
		return nil, ctx.Err()
	}
	m := &batchModel{batch: batch("a", "b", "a", "b")}
	_, err := Run(ctx, m, "", "", []Tool{independent("a", fn), independent("b", fn)}, func(Event) {})
	if !errors.Is(err, context.Canceled) || started.Load() != 2 || finished.Load() != 2 {
		t.Fatalf("cancellation: started %d, finished %d, %v", started.Load(), finished.Load(), err)
	}
}

func TestFailedWorkerIsRedactedAndDoesNotSatisfyRequiredTool(t *testing.T) {
	a := independent("a", func(context.Context) (any, error) { return true, nil })
	b := independent("b", func(context.Context) (any, error) { panic("private input") })
	m := &batchModel{batch: batch("a", "b")}
	_, err := Run(t.Context(), m, "", "", []Tool{a, b}, func(Event) {}, "b")
	if !errors.Is(err, ErrRequiredTool) || len(m.got) < 2 || strings.Contains(m.got[1].Content, "private input") ||
		!strings.Contains(m.got[1].Content, "error") {
		t.Fatalf("worker failure: %v %+v", err, m.got)
	}
}

func BenchmarkToolPair(b *testing.B) {
	for _, parallel := range []bool{false, true} {
		b.Run(fmt.Sprintf("independent=%t", parallel), func(b *testing.B) {
			fn := func(context.Context) (any, error) { time.Sleep(20 * time.Millisecond); return true, nil }
			a, c := independent("a", fn), independent("b", fn)
			a.Independent = parallel
			registry := map[string]Tool{"a": a, "b": c}
			calls := batch("a", "b")
			for b.Loop() {
				if err := dispatch(b.Context(), time.Now(), registry, calls, func(toolResult) {}); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
