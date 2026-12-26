package harness

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"testing"
	"time"
)

func TestTraceUsesMeasuredOffsetsAndPreservesLegacyEvents(t *testing.T) {
	start := time.Now()
	first := measured(start, start, Event{Kind: "model"})
	raw, err := json.Marshal([]Event{first, {Kind: "tool", MS: 1}})
	var restored []Event
	if err != nil || json.Unmarshal(raw, &restored) != nil || len(restored) != 2 ||
		restored[0].StartMS == nil || *restored[0].StartMS != 0 || restored[1].StartMS != nil {
		t.Fatalf("offsets lost in JSON round trip: %s, %v", raw, err)
	}
	var events []Event
	model := &formattingModel{last: "{}"}
	_, err = Run(t.Context(), model, "private", "secret", nil, func(e Event) {
		events = append(events, e)
		if len(events) == 1 {
			time.Sleep(12 * time.Millisecond) // simulate a blocking trace writer
		}
	})
	if err != nil || len(events) != 2 || events[0].StartMS == nil || events[1].StartMS == nil ||
		*events[1].StartMS < *events[0].StartMS+events[0].MS+10 {
		t.Fatalf("missing gap between calls: %+v, %v", events, err)
	}
}

type repeatingModel struct{ turns int }

func (*repeatingModel) Ready() bool { return true }
func (m *repeatingModel) Next(_ context.Context, _ []Message, _ []Definition) (Reply, error) {
	m.turns++
	call := Call{ID: strconv.Itoa(m.turns), Type: "function"}
	call.Function.Name = "read"
	call.Function.Arguments = "{}"
	return Reply{Message: Message{ToolCalls: []Call{call}}}, nil
}

func TestRunBoundsToolLoop(t *testing.T) {
	model := &repeatingModel{}
	calls := 0
	tools := []Tool{{Definition: Definition{Name: "read"}, Execute: func(context.Context, json.RawMessage) (any, error) {
		calls++
		return "ok", nil
	}}}
	_, err := Run(t.Context(), model, "system", "task", tools, func(Event) {})
	if !errors.Is(err, ErrBudget) || model.turns != MaxTurns || calls > MaxCalls {
		t.Fatalf("expected bounded loop, turns=%d calls=%d error=%v", model.turns, calls, err)
	}
}

func TestRunHonorsCancellationBeforeCallingModel(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	model := &repeatingModel{}
	_, err := Run(ctx, model, "system", "task", nil, func(Event) {})
	if !errors.Is(err, context.Canceled) || model.turns != 0 {
		t.Fatalf("calls=%d err=%v", model.turns, err)
	}
}

type formattingModel struct {
	turns int
	last  string
}

func (*formattingModel) Ready() bool { return true }

func (m *formattingModel) Next(_ context.Context, messages []Message, tools []Definition) (Reply, error) {
	m.turns++
	if m.turns == 1 {
		return Reply{Message: Message{Content: "这里是普通文本建议。"}}, nil
	}
	if len(tools) != 0 || len(messages) != 4 || messages[2].Role != "assistant" || messages[2].Content == "" {
		return Reply{}, errors.New("格式整理不能重新调用工具，且要保留模型原答复")
	}
	return Reply{Message: Message{Content: m.last}}, nil
}

func TestRunFormatsNonJSONOnceWithoutTools(t *testing.T) {
	for _, final := range []string{`{"advice":"完成"}`, `不是 JSON`} {
		model := &formattingModel{last: final}
		tools := []Tool{{Definition: Definition{Name: "read"}, Execute: func(context.Context, json.RawMessage) (any, error) {
			return nil, errors.New("不应执行工具")
		}}}
		content, err := Run(t.Context(), model, "system", "task", tools, func(Event) {})
		if model.turns != 2 {
			t.Fatalf("expected exactly one formatting attempt, got %d turns", model.turns)
		}
		if json.Valid([]byte(final)) {
			if err != nil || content != final {
				t.Fatalf("content=%q err=%v", content, err)
			}
		} else if !errors.Is(err, ErrProtocol) {
			t.Fatalf("expected protocol error, got %v", err)
		}
	}
}
