// Package agent 提供海龟汤 AI 主持决策和单人对局。
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"

	"turtle-soup/internal/aiexec"
	"turtle-soup/internal/puzzletruth"
)

const PromptVersion = "v8"

var ErrUnavailable = errors.New("AI 服务未配置或暂时不可用")
var ErrInvalidOutput = errors.New("AI 返回了无效判定")

// Soup 是一次对局固定使用的题目内容，不能在请求时重新读取可编辑的作品。
type Soup struct {
	Title   string             `json:"title"`
	Surface string             `json:"surface"`
	Answer  string             `json:"answer"`
	Truth   *puzzletruth.Truth `json:"truth,omitempty"`
	Version int64              `json:"version,omitempty"`
}

func (s Soup) forJudgment() Soup {
	if s.Truth != nil && len(s.Truth.Hints) > 0 {
		truth := *s.Truth
		truth.Hints = nil
		s.Truth = &truth
	}
	return s
}

type Exchange struct {
	Question string `json:"question"`
	Answer   string `json:"answer"`
}

// Decision 对外只返回枚举和调用指标。依据序号只在服务端保存。
type Decision struct {
	Result           string  `json:"result"`
	Model            string  `json:"model"`
	LatencyMS        float64 `json:"latencyMs"`
	PromptTokens     int     `json:"promptTokens"`
	CompletionTokens int     `json:"completionTokens"`
	PromptVersion    string  `json:"promptVersion"`
	evidence         []int
	verified         bool
}

// Decider 可用 Qwen 实现，也可在离线测试中替换。
type Decider interface {
	DecideQuestion(ctx context.Context, soup Soup, history []Exchange, question string) (Decision, error)
	JudgeRestore(ctx context.Context, soup Soup, history []Exchange, restore string) (Decision, error)
}

type HTTPClient = aiexec.HTTPClient

type Qwen struct {
	Key             string
	BaseURL         string
	Model           string
	Client          HTTPClient
	ContextStrategy ContextStrategy
	OutputFloor     int
	ReasoningEffort string
	runtime         aiexec.Executor
}

// NewQwenFromEnv 保留主站直接调用百炼的方式，也供离线评测使用。
func NewQwenFromEnv() *Qwen {
	provider := aiexec.NewProviderFromEnv()
	return &Qwen{Key: provider.Key, BaseURL: provider.BaseURL, Model: provider.Model, Client: provider.Client,
		OutputFloor: provider.OutputFloor, ReasoningEffort: provider.ReasoningEffort}
}

// NewQwenWithRuntime 只更换模型执行方式。主持规则和判词校验仍在主站。
func NewQwenWithRuntime(runtime aiexec.Executor) *Qwen {
	return &Qwen{runtime: runtime, Model: "ai-runtime"}
}

// Executor 供主持和草稿质检共用一条模型执行路径。
func (q *Qwen) Executor() aiexec.Executor {
	if q == nil {
		return nil
	}
	if q.runtime != nil {
		return q.runtime
	}
	return &aiexec.Provider{Key: q.Key, BaseURL: q.BaseURL, Model: q.Model, Client: q.Client,
		OutputFloor: q.OutputFloor, ReasoningEffort: q.ReasoningEffort}
}

func (q *Qwen) Ready() bool {
	exec := q.Executor()
	return exec != nil && exec.Ready()
}

func (q *Qwen) DecideQuestion(ctx context.Context, soup Soup, history []Exchange, question string) (Decision, error) {
	return q.decide(ctx, soup, history, "question", question)
}

func (q *Qwen) JudgeRestore(ctx context.Context, soup Soup, history []Exchange, restore string) (Decision, error) {
	return q.judgeRestore(ctx, soup, history, restore, nil)
}

func (q *Qwen) decide(ctx context.Context, soup Soup, history []Exchange, kind, input string) (Decision, error) {
	if !q.Ready() {
		return Decision{}, ErrUnavailable
	}
	historyData, excerpt, err := EncodeHistoryForEvaluation(history, input, q.ContextStrategy)
	if err != nil {
		return Decision{}, err
	}
	if kind == "question" {
		input = questionForModel(input)
	}
	userData := struct {
		Soup    Soup            `json:"soup"`
		History json.RawMessage `json:"history"`
		Excerpt bool            `json:"history_is_excerpt,omitempty"`
		Input   string          `json:"input"`
	}{Soup: soup.forJudgment(), History: historyData, Excerpt: excerpt, Input: input}
	prompt := questionPrompt
	maxTokens := 80
	if kind == "restore" {
		prompt = restorePrompt
	} else if factCount(soup) > 0 {
		prompt += groundedQuestionPrompt
		maxTokens = 230
	}
	decision, content, err := q.complete(ctx, prompt, userData, maxTokens)
	if err != nil {
		return decision, err
	}
	var choice struct {
		Result   string `json:"result"`
		Evidence []int  `json:"evidence"`
		Quote    string `json:"quote"`
	}
	if !decodeChoice(content, &choice) || !validEvidence(choice.Evidence, factCount(soup)) {
		return decision, ErrInvalidOutput
	}
	if kind == "question" && choice.Result == "澄清" {
		return decision, ErrClarify
	}
	if !validDecision(kind, choice.Result) {
		return decision, ErrInvalidOutput
	}
	if kind == "question" && factCount(soup) > 0 && oneOf(choice.Result, "是", "否") &&
		len(choice.Evidence) == 0 && !sourceQuote(soup.Answer, choice.Quote) {
		return decision, ErrInvalidOutput
	}
	decision.Result = choice.Result
	decision.evidence = choice.Evidence
	return decision, nil
}

// complete 将组装好的提示词交给执行器，再把调用指标带回业务判定。
func (q *Qwen) complete(ctx context.Context, prompt string, payload any, maxTokens int) (Decision, string, error) {
	exec := q.Executor()
	if exec == nil {
		return Decision{}, "", ErrUnavailable
	}
	userData, err := json.Marshal(payload)
	if err != nil {
		return Decision{}, "", err
	}
	reply, err := exec.Complete(ctx, aiexec.Request{Prompt: prompt, Input: userData, MaxTokens: maxTokens})
	decision := Decision{Model: reply.Model, LatencyMS: reply.LatencyMS, PromptTokens: reply.PromptTokens,
		CompletionTokens: reply.CompletionTokens, PromptVersion: PromptVersion}
	if errors.Is(err, aiexec.ErrOutputLimit) {
		return decision, "", errors.Join(ErrInvalidOutput, aiexec.ErrOutputLimit)
	}
	if errors.Is(err, aiexec.ErrInvalidOutput) {
		return Decision{}, "", ErrInvalidOutput
	}
	if err != nil {
		return Decision{}, "", ErrUnavailable
	}
	return decision, reply.Content, nil
}

func decodeChoice(content string, target any) bool {
	reader := json.NewDecoder(strings.NewReader(content))
	reader.DisallowUnknownFields()
	return reader.Decode(target) == nil && reader.Decode(new(any)) == io.EOF
}

func oneOf(value string, choices ...string) bool {
	for _, choice := range choices {
		if value == choice {
			return true
		}
	}
	return false
}
