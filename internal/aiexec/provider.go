// Package aiexec 执行受限的模型请求，供主站或独立 AI 进程使用。
package aiexec

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"turtle-soup/internal/observability"
)

const (
	defaultBaseURL   = "https://dashscope.aliyuncs.com/compatible-mode/v1"
	defaultModel     = "qwen-plus"
	MaxInputBytes    = 128 << 10
	MaxPromptBytes   = 16 << 10
	MaxResponseBytes = 64 << 10
	MaxOutputTokens  = 1200
)

var (
	ErrUnavailable    = errors.New("AI 服务未配置或暂时不可用")
	ErrInvalidRequest = errors.New("AI 请求格式无效")
	ErrInvalidOutput  = errors.New("AI 返回了无效判定")
	ErrOutputLimit    = fmt.Errorf("%w: generation reached the output limit", ErrInvalidOutput)
)

// Request 携带主站已经选好的提示词和输入，模型配置由执行端持有。
type Request struct {
	Prompt    string
	Input     json.RawMessage
	MaxTokens int
}

// Result 只保留选中的模型输出、用量和供应商调用耗时。
type Result struct {
	Content          string
	Model            string
	PromptTokens     int
	CompletionTokens int
	LatencyMS        float64
}

type Executor interface {
	Complete(context.Context, Request) (Result, error)
	Ready() bool
}

type HTTPClient interface {
	Do(*http.Request) (*http.Response, error)
}

type Provider struct {
	Key             string
	BaseURL         string
	Model           string
	Client          HTTPClient
	OutputFloor     int
	ReasoningEffort string
}

// NewProviderFromEnv 读取百炼配置。默认禁止重定向，以免转发私有题目和凭据。
func NewProviderFromEnv() *Provider {
	base := strings.TrimSpace(os.Getenv("QWEN_BASE_URL"))
	if base == "" {
		base = defaultBaseURL
	}
	model := strings.TrimSpace(os.Getenv("QWEN_MODEL"))
	if model == "" {
		model = defaultModel
	}
	floor, _ := strconv.Atoi(strings.TrimSpace(os.Getenv("QWEN_MIN_OUTPUT_TOKENS")))
	return &Provider{
		Key:             strings.TrimSpace(os.Getenv("DASHSCOPE_API_KEY")),
		BaseURL:         base,
		Model:           model,
		OutputFloor:     min(max(0, floor), MaxOutputTokens),
		ReasoningEffort: strings.TrimSpace(os.Getenv("QWEN_REASONING_EFFORT")),
		Client: &http.Client{
			Timeout:       15 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

// NewCreatorProviderFromEnv 供创作助手和盲测玩家共用。仅覆盖显式配置的字段，
// 主持和审题仍由自己的执行器负责。是否开放创作入口由主站控制。
func NewCreatorProviderFromEnv() *Provider {
	p := NewProviderFromEnv()
	if key := strings.TrimSpace(os.Getenv("CREATOR_API_KEY")); key != "" {
		p.Key = key
	}
	if base := strings.TrimSpace(os.Getenv("CREATOR_BASE_URL")); base != "" {
		p.BaseURL = base
	}
	if model := strings.TrimSpace(os.Getenv("CREATOR_MODEL")); model != "" {
		p.Model = model
	}
	if effort := strings.TrimSpace(os.Getenv("CREATOR_REASONING_EFFORT")); effort != "" {
		p.ReasoningEffort = effort
	}
	return p
}

func (p *Provider) Ready() bool {
	if p == nil || p.Key == "" || p.BaseURL == "" || p.Model == "" || p.Client == nil {
		return false
	}
	client, standard := p.Client.(*http.Client)
	return !standard || client != nil
}

// ValidateRequest 限制本地和跨进程调用共同接受的输入。
func ValidateRequest(req Request) bool {
	if len(req.Prompt) > MaxPromptBytes || strings.TrimSpace(req.Prompt) == "" || !utf8.ValidString(req.Prompt) ||
		len(req.Input) > MaxInputBytes || req.MaxTokens < 1 || req.MaxTokens > MaxOutputTokens {
		return false
	}
	input := bytes.TrimSpace(req.Input)
	return len(input) > 0 && input[0] == '{' && utf8.Valid(input) && json.Valid(input)
}

type ChatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// ChatRequest 是发送给百炼兼容接口的 JSON 格式。
type ChatRequest struct {
	Model           string          `json:"model"`
	Messages        []ChatMessage   `json:"messages"`
	ResponseFormat  json.RawMessage `json:"response_format"`
	EnableThinking  bool            `json:"enable_thinking"`
	ReasoningEffort string          `json:"reasoning_effort,omitempty"`
	MaxOutputTokens int             `json:"max_tokens"`
	Temperature     float64         `json:"temperature"`
}

type chatResponse struct {
	Model   string `json:"model"`
	Choices []struct {
		FinishReason string      `json:"finish_reason"`
		Message      ChatMessage `json:"message"`
	} `json:"choices"`
	Usage struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
	} `json:"usage"`
}

func (p *Provider) Complete(ctx context.Context, req Request) (_ Result, err error) {
	if !p.Ready() {
		return Result{}, ErrUnavailable
	}
	if !ValidateRequest(req) {
		return Result{}, ErrInvalidRequest
	}
	payload := ChatRequest{
		Model:           p.Model,
		Messages:        []ChatMessage{{Role: "system", Content: req.Prompt}, {Role: "user", Content: string(req.Input)}},
		ResponseFormat:  json.RawMessage(`{"type":"json_object"}`),
		ReasoningEffort: p.ReasoningEffort,
		MaxOutputTokens: max(req.MaxTokens, min(p.OutputFloor, MaxOutputTokens)),
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return Result{}, ErrInvalidRequest
	}
	base := strings.TrimRight(p.BaseURL, "/")
	if !strings.HasSuffix(base, "/chat/completions") {
		base += "/chat/completions"
	}
	startRequest := time.Now()
	ctx, span := observability.StartChild(ctx, "llm.request", trace.WithSpanKind(trace.SpanKindClient),
		trace.WithTimestamp(startRequest), trace.WithAttributes(attribute.String("http.request.method", http.MethodPost)))
	tracked := observability.TracksPhases(ctx)
	if tracked {
		defer func() {
			end := time.Now()
			if span != nil {
				if err != nil {
					span.SetAttributes(attribute.String("error.type", providerErrorType(err)))
				}
				observability.Finish(span, err != nil, trace.WithTimestamp(end))
			}
			observability.PublishPhase(ctx, "llm.request", startRequest, end, err != nil)
		}()
	}
	ctx, finishHTTP := watchProviderHTTP(ctx)
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, base, bytes.NewReader(data))
	if err != nil {
		return Result{}, ErrUnavailable
	}
	request.Header.Set("Authorization", "Bearer "+p.Key)
	request.Header.Set("Content-Type", "application/json")

	started := time.Now()
	response, err := p.Client.Do(request)
	finishHTTP(err)
	if err != nil {
		return Result{}, transportError(err)
	}
	if response == nil || response.Body == nil {
		return Result{}, ErrUnavailable
	}
	defer response.Body.Close()
	if span != nil {
		span.SetAttributes(attribute.Int("http.response.status_code", response.StatusCode))
	}
	if response.StatusCode != http.StatusOK {
		// 上游的错误正文可能包含私有题目，仅保留状态码。
		return Result{}, fmt.Errorf("%w: HTTP %d", ErrUnavailable, response.StatusCode)
	}
	startBody := time.Now()
	raw, err := io.ReadAll(io.LimitReader(response.Body, MaxResponseBytes+1))
	if tracked {
		observability.RecordPhase(ctx, "llm.body", startBody, time.Now(), err != nil || len(raw) > MaxResponseBytes)
	}
	if err != nil {
		return Result{}, transportError(err)
	}
	startDecode := time.Now()
	var result chatResponse
	decoded := len(raw) <= MaxResponseBytes && json.Unmarshal(raw, &result) == nil && len(result.Choices) == 1
	valid := decoded && result.Choices[0].FinishReason == "stop"
	if tracked {
		observability.RecordPhase(ctx, "llm.decode", startDecode, time.Now(), !valid)
	}
	if !valid {
		if decoded && result.Choices[0].FinishReason == "length" {
			return Result{Model: p.Model, PromptTokens: result.Usage.PromptTokens, CompletionTokens: result.Usage.CompletionTokens,
				LatencyMS: float64(time.Since(started)) / float64(time.Millisecond)}, ErrOutputLimit
		}
		return Result{}, ErrInvalidOutput
	}
	model := result.Model
	if model == "" {
		model = p.Model
	}
	return Result{
		Content:          result.Choices[0].Message.Content,
		Model:            model,
		PromptTokens:     result.Usage.PromptTokens,
		CompletionTokens: result.Usage.CompletionTokens,
		LatencyMS:        float64(time.Since(started)) / float64(time.Millisecond),
	}, nil
}

func providerErrorType(err error) string {
	switch {
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, ErrOutputLimit):
		return "output_limit"
	case errors.Is(err, ErrInvalidOutput):
		return "invalid_output"
	default:
		return "upstream_unavailable"
	}
}

// transportError 保留取消和超时语义，避免 URL 等内容从底层错误流出。
func transportError(err error) error {
	switch {
	case errors.Is(err, context.Canceled):
		return fmt.Errorf("%w: %w", ErrUnavailable, context.Canceled)
	case errors.Is(err, context.DeadlineExceeded):
		return fmt.Errorf("%w: %w", ErrUnavailable, context.DeadlineExceeded)
	default:
		return ErrUnavailable
	}
}
