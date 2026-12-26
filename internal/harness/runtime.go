// Package harness runs bounded tool calls. Domain data is supplied by registered tools.
package harness

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"turtle-soup/internal/telemetry"
)

const MaxTurns = 5
const MaxCalls = 5
const RunTimeout = 45 * time.Second

var (
	ErrBudget       = errors.New("任务达到执行上限")
	ErrProtocol     = errors.New("模型返回的任务结果无效")
	ErrRequiredTool = fmt.Errorf("%w: 必需工具尚未成功执行", ErrProtocol)
	ErrUnavailable  = errors.New("创作助手暂不可用")
)

type Definition struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
}

type Call struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type Message struct {
	Role       string `json:"role"`
	Content    string `json:"content,omitempty"`
	ToolCalls  []Call `json:"tool_calls,omitempty"`
	ToolCallID string `json:"tool_call_id,omitempty"`
}

type Reply struct {
	Message          Message
	Model            string
	PromptTokens     int
	CompletionTokens int
}

type Model interface {
	Ready() bool
	Next(context.Context, []Message, []Definition) (Reply, error)
}

type Tool struct {
	Definition Definition
	Execute    func(context.Context, json.RawMessage) (any, error)
}

// Event contains only operational metadata and can be exposed to administrators.
type Event struct {
	Kind   string `json:"kind"`
	Name   string `json:"name,omitempty"`
	Status string `json:"status"`
	// Milliseconds since Run started. nil identifies traces recorded before offsets existed.
	StartMS          *int64 `json:"startMs,omitempty"`
	MS               int64  `json:"ms"`
	PromptTokens     int    `json:"promptTokens,omitempty"`
	CompletionTokens int    `json:"completionTokens,omitempty"`
}

func measured(origin, start time.Time, event Event) Event {
	offset := start.Sub(origin).Milliseconds()
	event.StartMS = &offset
	event.MS = time.Since(start).Milliseconds()
	return event
}

func Run(ctx context.Context, model Model, system, input string, tools []Tool, record func(Event), required ...string) (string, error) {
	origin := time.Now()
	if model == nil || !model.Ready() {
		return "", ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, RunTimeout)
	defer cancel()
	definitions := make([]Definition, 0, len(tools))
	registry := make(map[string]Tool, len(tools))
	for _, tool := range tools {
		name := tool.Definition.Name
		if name == "" || registry[name].Execute != nil || tool.Execute == nil {
			return "", ErrProtocol
		}
		definitions = append(definitions, tool.Definition)
		registry[name] = tool
	}
	for _, name := range required {
		if _, ok := registry[name]; !ok {
			return "", ErrProtocol
		}
	}
	messages := []Message{{Role: "system", Content: system}, {Role: "user", Content: input}}
	seen := make(map[string]bool)
	calls, tokens := 0, 0
	repairing := false
	reminded := false
	pending := slices.Clone(required)
	for turn := range MaxTurns {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		start := time.Now()
		modelCtx, finishModel := telemetry.StartStage(ctx, "ai.creator.model")
		reply, err := model.Next(modelCtx, messages, definitions)
		finishModel(err)
		record(measured(origin, start, Event{Kind: "model", Name: reply.Model, Status: status(err),
			PromptTokens: reply.PromptTokens, CompletionTokens: reply.CompletionTokens}))
		if err != nil {
			return "", err
		}
		if reply.PromptTokens < 0 || reply.CompletionTokens < 0 || reply.PromptTokens > 32000 || reply.CompletionTokens > 32000 {
			return "", ErrProtocol
		}
		tokens += reply.PromptTokens + reply.CompletionTokens
		if tokens > 32000 {
			return "", ErrBudget
		}
		message := reply.Message
		message.Role = "assistant"
		if len(message.ToolCalls) == 0 {
			if len(message.Content) > 12<<10 || strings.TrimSpace(message.Content) == "" {
				return "", ErrProtocol
			}
			content := strings.TrimSpace(message.Content)
			if len(pending) > 0 {
				if reminded || repairing || turn == MaxTurns-1 || calls == MaxCalls {
					return "", ErrRequiredTool
				}
				reminded = true
				messages = append(messages, message, Message{Role: "user",
					Content: "请先成功调用以下必需工具，再提交结果：" + strings.Join(pending, "、")})
				continue
			}
			if content[0] == '{' && json.Valid([]byte(content)) {
				return content, ctx.Err()
			}
			if repairing || turn == MaxTurns-1 {
				return "", ErrProtocol
			}
			// 仅补一次结构化整理，沿用本轮工具证据和原有预算。整理阶段不再调工具。
			repairing = true
			definitions = nil
			messages = append(messages, message, Message{Role: "user", Content: "根据原任务和已取得的工具结果，按系统要求完成最终建议。仅输出一个 JSON 对象，不要围栏；没有依据的可选字段请省略。"})
			continue
		}
		if repairing {
			return "", ErrProtocol
		}
		if turn == MaxTurns-1 || calls+len(message.ToolCalls) > MaxCalls {
			return "", ErrBudget
		}
		message.Content = ""
		messages = append(messages, message)
		for _, call := range message.ToolCalls {
			if err := ctx.Err(); err != nil {
				return "", err
			}
			name := call.Function.Name
			if call.Type != "function" || len(call.ID) == 0 || len(call.ID) > 128 || seen[call.ID] ||
				len(name) > 64 || len(call.Function.Arguments) > 2048 {
				return "", ErrProtocol
			}
			seen[call.ID] = true
			calls++
			start := time.Now()
			tool, exists := registry[name]
			var result any
			var err error
			if exists {
				toolCtx, finishTool := telemetry.StartStage(ctx, "ai.creator.tool")
				result, err = tool.Execute(toolCtx, json.RawMessage(call.Function.Arguments))
				finishTool(err)
			} else {
				name = ""
				err = ErrProtocol
			}
			raw, encodeErr := json.Marshal(result)
			if err != nil || encodeErr != nil || len(raw) > 28<<10 {
				err = ErrProtocol
				raw = []byte(`{"error":"工具未返回可用结果，请修正参数、选择其他工具或说明无法完成"}`)
			} else {
				pending = slices.DeleteFunc(pending, func(requiredName string) bool { return requiredName == name })
			}
			record(measured(origin, start, Event{Kind: "tool", Name: name, Status: status(err)}))
			messages = append(messages, Message{Role: "tool", ToolCallID: call.ID, Content: string(raw)})
		}
	}
	return "", ErrBudget
}

func status(err error) string {
	if err != nil {
		return "failed"
	}
	return "ok"
}

// DecodeObject rejects unexpected fields and trailing JSON values.
func DecodeObject(data []byte, dst any) error {
	data = bytes.TrimSpace(data)
	if len(data) < 2 || data[0] != '{' {
		return ErrProtocol
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if dec.Decode(dst) != nil || dec.Decode(new(any)) != io.EOF {
		return ErrProtocol
	}
	return nil
}
