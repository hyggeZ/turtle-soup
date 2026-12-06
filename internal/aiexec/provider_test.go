package aiexec

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type providerClient func(*http.Request) (*http.Response, error)

func (c providerClient) Do(req *http.Request) (*http.Response, error) { return c(req) }

func TestValidateRequestRejectsInvalidOrUnboundedInputs(t *testing.T) {
	for _, test := range []struct {
		name string
		req  Request
		want bool
	}{
		{"合法草稿", Request{"规则", json.RawMessage(`{"title":"旧城"}`), MaxOutputTokens}, true},
		{"多个对象", Request{"规则", json.RawMessage(`{}{}`), 80}, false},
		{"数组", Request{"规则", json.RawMessage(`[]`), 80}, false},
		{"空提示词", Request{" \n", json.RawMessage(`{}`), 80}, false},
		{"提示词超限", Request{strings.Repeat("a", MaxPromptBytes+1), json.RawMessage(`{}`), 80}, false},
		{"正文超限", Request{"规则", json.RawMessage("{}" + strings.Repeat(" ", MaxInputBytes)), 80}, false},
		{"额度超限", Request{"规则", json.RawMessage(`{}`), MaxOutputTokens + 1}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := ValidateRequest(test.req); got != test.want {
				t.Fatalf("校验结果为 %v，应为 %v", got, test.want)
			}
		})
	}
}

func TestProviderProducesCompatibleRequest(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	request := Request{Prompt: "主持规则", Input: json.RawMessage(`{"input":"旧车在吗"}`), MaxTokens: 80}
	provider := &Provider{Key: "fixture-key", BaseURL: "https://provider.example/compatible-mode/v1/", Model: "test-model"}
	provider.Client = providerClient(func(req *http.Request) (*http.Response, error) {
		if req.Method != http.MethodPost || req.URL.Path != "/compatible-mode/v1/chat/completions" ||
			req.Header.Get("Authorization") != "Bearer fixture-key" || req.Context() != ctx {
			t.Fatal("请求路径、认证或上下文错误")
		}
		var payload ChatRequest
		if err := json.NewDecoder(req.Body).Decode(&payload); err != nil {
			t.Fatal(err)
		}
		if payload.Model != "test-model" || payload.MaxOutputTokens != 80 || payload.EnableThinking ||
			payload.Temperature != 0 || payload.ReasoningEffort != "" || string(payload.ResponseFormat) != `{"type":"json_object"}` ||
			len(payload.Messages) != 2 || payload.Messages[0] != (ChatMessage{"system", request.Prompt}) ||
			payload.Messages[1] != (ChatMessage{"user", string(request.Input)}) {
			t.Fatalf("模型请求参数不符合契约：%#v", payload)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(
			`{"choices":[{"finish_reason":"stop","message":{"content":"{\"result\":\"是\"}"}}],"usage":{"prompt_tokens":30,"completion_tokens":8}}`))}, nil
	})
	got, err := provider.Complete(ctx, request)
	if err != nil || got.Content != `{"result":"是"}` || got.Model != "test-model" || got.PromptTokens != 30 || got.CompletionTokens != 8 {
		t.Fatalf("未保留模型结果或用量：%#v %v", got, err)
	}
}

func TestProviderReportsTruncationAndPreservesUsage(t *testing.T) {
	provider := &Provider{Key: "fixture", BaseURL: "https://provider.example/v1", Model: "fixture", OutputFloor: 900, ReasoningEffort: "none"}
	provider.Client = providerClient(func(req *http.Request) (*http.Response, error) {
		var body ChatRequest
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil || body.MaxOutputTokens != 900 || body.ReasoningEffort != "none" {
			t.Fatalf("unexpected budget or reasoning settings: %d %q; %v", body.MaxOutputTokens, body.ReasoningEffort, err)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(
			`{"choices":[{"finish_reason":"length","message":{"content":"private truncated result"}}],"usage":{"prompt_tokens":800,"completion_tokens":900}}`))}, nil
	})
	out, err := provider.Complete(t.Context(), Request{Prompt: "规则", Input: json.RawMessage(`{}`), MaxTokens: 80})
	if !errors.Is(err, ErrOutputLimit) || !errors.Is(err, ErrInvalidOutput) || out.CompletionTokens != 900 || out.PromptTokens != 800 || out.Content != "" {
		t.Fatalf("unexpected truncation result: %+v %v", out, err)
	}
}

func TestProviderKeepsPrivateTransportErrorsOutOfResult(t *testing.T) {
	provider := &Provider{Key: "fixture-key", BaseURL: "https://provider.example/compatible-mode/v1", Model: "model"}
	request := Request{Prompt: "规则", Input: json.RawMessage(`{}`), MaxTokens: 80}
	provider.Client = providerClient(func(*http.Request) (*http.Response, error) {
		return nil, fmt.Errorf("private-provider-url: %w", context.Canceled)
	})
	_, err := provider.Complete(context.Background(), request)
	if !errors.Is(err, ErrUnavailable) || !errors.Is(err, context.Canceled) || strings.Contains(err.Error(), "private-provider-url") {
		t.Fatalf("错误分类或脱敏失败：%v", err)
	}
}

func TestProviderDoesNotForwardDraftOnRedirect(t *testing.T) {
	received := make(chan struct{}, 1)
	redirected := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		select {
		case received <- struct{}{}:
		default:
		}
	}))
	defer redirected.Close()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		http.Redirect(w, req, redirected.URL, http.StatusTemporaryRedirect)
	}))
	defer upstream.Close()
	t.Setenv("DASHSCOPE_API_KEY", "synthetic-test-key")
	t.Setenv("QWEN_BASE_URL", upstream.URL)
	t.Setenv("QWEN_MODEL", "synthetic")
	_, err := NewProviderFromEnv().Complete(context.Background(), Request{Prompt: "规则", Input: json.RawMessage(`{}`), MaxTokens: 80})
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("重定向必须返回暂不可用：%v", err)
	}
	select {
	case <-received:
		t.Fatal("私有请求被转发到重定向地址")
	default:
	}
}
