package harness

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"

	"turtle-soup/internal/aiexec"
)

type ChatProvider struct {
	*aiexec.Provider
}

func (p ChatProvider) Ready() bool {
	return p.Provider.Ready() && aiexec.SecureEndpoint(p.BaseURL) != ""
}

func (p ChatProvider) Next(ctx context.Context, messages []Message, tools []Definition) (Reply, error) {
	if !p.Ready() {
		return Reply{}, ErrUnavailable
	}
	type function struct {
		Type     string     `json:"type"`
		Function Definition `json:"function"`
	}
	definitions := make([]function, 0, len(tools))
	for _, tool := range tools {
		definitions = append(definitions, function{Type: "function", Function: tool})
	}
	payload := struct {
		Model           string          `json:"model"`
		Messages        []Message       `json:"messages"`
		Tools           []function      `json:"tools,omitempty"`
		MaxTokens       int             `json:"max_tokens"`
		Temperature     float64         `json:"temperature"`
		EnableThinking  bool            `json:"enable_thinking"`
		ReasoningEffort string          `json:"reasoning_effort,omitempty"`
		ResponseFormat  json.RawMessage `json:"response_format,omitempty"`
	}{Model: p.Model, Messages: messages, Tools: definitions, MaxTokens: 1800, ReasoningEffort: p.ReasoningEffort}
	if len(tools) == 0 {
		payload.ResponseFormat = json.RawMessage(`{"type":"json_object"}`)
	}
	body, err := json.Marshal(payload)
	if err != nil || len(body) > 128<<10 {
		return Reply{}, ErrBudget
	}
	url := aiexec.SecureEndpoint(p.BaseURL)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return Reply{}, ErrUnavailable
	}
	req.Header.Set("Authorization", "Bearer "+p.Key)
	req.Header.Set("Content-Type", "application/json")
	res, err := p.Client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return Reply{}, ctx.Err()
		}
		return Reply{}, ErrUnavailable
	}
	if res == nil || res.Body == nil {
		return Reply{}, ErrUnavailable
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return Reply{}, ErrUnavailable
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, 64<<10+1))
	var envelope struct {
		Choices []struct {
			Finish  string  `json:"finish_reason"`
			Message Message `json:"message"`
		} `json:"choices"`
		Usage struct {
			Prompt     int `json:"prompt_tokens"`
			Completion int `json:"completion_tokens"`
		} `json:"usage"`
	}
	if err != nil || len(raw) > 64<<10 || json.Unmarshal(raw, &envelope) != nil || len(envelope.Choices) != 1 {
		return Reply{}, ErrProtocol
	}
	choice := envelope.Choices[0]
	reply := Reply{Model: p.Model, PromptTokens: envelope.Usage.Prompt, CompletionTokens: envelope.Usage.Completion}
	if choice.Finish == "length" {
		return reply, aiexec.ErrOutputLimit
	}
	if choice.Finish != "stop" && choice.Finish != "tool_calls" || (choice.Finish == "tool_calls") != (len(choice.Message.ToolCalls) > 0) {
		return Reply{}, ErrProtocol
	}
	// Record the configured model name, never arbitrary text from the response.
	reply.Message = choice.Message
	return reply, nil
}
