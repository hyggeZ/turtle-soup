package harness

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"testing"
)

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
