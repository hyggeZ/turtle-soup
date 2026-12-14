package harness

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

type requiredToolFixture struct {
	t     *testing.T
	turns int
}

func (m *requiredToolFixture) Ready() bool { return true }

func (m *requiredToolFixture) Next(_ context.Context, messages []Message, _ []Definition) (Reply, error) {
	m.turns++
	if m.turns == 2 {
		if !strings.Contains(messages[len(messages)-1].Content, "read") {
			m.t.Fatal("missing required tool was not requested again")
		}
		var call Call
		call.ID, call.Type = "read-1", "function"
		call.Function.Name, call.Function.Arguments = "read", "{}"
		return Reply{Message: Message{ToolCalls: []Call{call}}}, nil
	}
	return Reply{Message: Message{Content: `{"advice":"fixture"}`}}, nil
}

func TestRequiredToolMustSucceedBeforeFinishing(t *testing.T) {
	for _, fail := range []bool{false, true} {
		model := &requiredToolFixture{t: t}
		tool := Tool{
			Definition: Definition{Name: "read"},
			Execute: func(context.Context, json.RawMessage) (any, error) {
				if fail {
					return nil, errors.New("fixture failure")
				}
				return map[string]bool{"ok": true}, nil
			},
		}
		got, err := Run(t.Context(), model, "test", "test", []Tool{tool}, func(Event) {}, "read")
		if fail && !errors.Is(err, ErrRequiredTool) || !fail && (err != nil || got == "") || model.turns != 3 {
			t.Fatalf("fail=%v: result=%q error=%v turns=%d", fail, got, err, model.turns)
		}
	}
}
