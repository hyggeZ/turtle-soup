package harness

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"turtle-soup/internal/telemetry"
)

// Check the whole batch before starting any tool, including IDs from earlier turns.
func validateCalls(calls []Call, seen map[string]bool) error {
	for _, call := range calls {
		args := call.Function.Arguments
		if call.Type != "function" || len(call.ID) == 0 || len(call.ID) > 128 || seen[call.ID] ||
			len(call.Function.Name) == 0 || len(call.Function.Name) > 64 || len(args) > 2048 ||
			!strings.HasPrefix(strings.TrimSpace(args), "{") || !json.Valid([]byte(args)) {
			return ErrProtocol
		}
		seen[call.ID] = true
	}
	return nil
}

type toolResult struct {
	event   Event
	message Message
}

// Run adjacent independent calls in pairs. Join before invoking a callback or starting the
// next pair: a caller may keep mutable state, and model replies must follow request order.
func dispatch(ctx context.Context, origin time.Time, registry map[string]Tool, calls []Call, accept func(toolResult)) error {
	for len(calls) > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		first := calls[0]
		calls = calls[1:]
		tool := registry[first.Function.Name]
		if len(calls) == 0 || !tool.Independent || calls[0].Function.Name == first.Function.Name ||
			!registry[calls[0].Function.Name].Independent {
			accept(execute(ctx, origin, tool, first))
			continue
		}
		second := calls[0]
		calls = calls[1:]
		done := make(chan toolResult, 1)
		go func() {
			done <- execute(ctx, origin, registry[second.Function.Name], second)
		}()
		left := execute(ctx, origin, tool, first)
		right := <-done
		accept(left)
		accept(right)
	}
	return ctx.Err()
}

func execute(ctx context.Context, origin time.Time, tool Tool, call Call) toolResult {
	start := time.Now()
	var raw []byte
	err := ErrProtocol
	if tool.Execute != nil {
		raw, err = invoke(ctx, tool, call.Function.Arguments)
	}
	if err != nil {
		raw = []byte(`{"error":"工具未返回可用结果，请修正参数、选择其他工具或说明无法完成"}`)
	}
	return toolResult{
		event:   measured(origin, start, Event{Kind: "tool", Name: tool.Definition.Name, Status: status(err)}),
		message: Message{Role: "tool", ToolCallID: call.ID, Content: string(raw)},
	}
}

func invoke(ctx context.Context, tool Tool, arguments string) (raw []byte, err error) {
	ctx, finish := telemetry.StartStage(ctx, "ai.creator.tool")
	defer func() {
		// A goroutine is outside HTTP middleware recovery. Keep private input out of errors.
		if recover() != nil {
			raw, err = nil, ErrProtocol
		}
		finish(err)
	}()
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	result, err := tool.Execute(ctx, json.RawMessage(arguments))
	if err != nil {
		return nil, err
	}
	raw, err = json.Marshal(result)
	if err != nil || len(raw) > 28<<10 {
		return nil, ErrProtocol
	}
	return raw, nil
}
