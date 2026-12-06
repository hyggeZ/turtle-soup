package agent

import (
	"context"
	"errors"
	"strings"
	"testing"

	"turtle-soup/internal/aiexec"
	"turtle-soup/internal/puzzletruth"
)

type judgeFixture func(aiexec.Request) aiexec.Result

func (judgeFixture) Ready() bool { return true }
func (f judgeFixture) Complete(_ context.Context, req aiexec.Request) (aiexec.Result, error) {
	return f(req), nil
}

func TestQuestionReviewIsBlindAndRecordsDisagreement(t *testing.T) {
	calls := 0
	model := NewQwenWithRuntime(judgeFixture(func(req aiexec.Request) aiexec.Result {
		calls++
		if strings.Contains(string(req.Input), "HINT_SENTINEL") {
			t.Fatal("作者提示不应进入判定上下文")
		}
		if calls == 1 {
			return aiexec.Result{Content: `{"result":"是","evidence":[1]}`, PromptTokens: 20, CompletionTokens: 4}
		}
		if !strings.Contains(req.Prompt, "反证") || strings.Contains(string(req.Input), `"evidence"`) {
			t.Fatal("复核应独立检查，不应收到首轮判词")
		}
		return aiexec.Result{Content: `{"result":"无关"}`, PromptTokens: 22, CompletionTokens: 6}
	}))
	soup := Soup{Title: "钟表", Answer: "钟是停摆的。", Truth: &puzzletruth.Truth{
		Facts: []puzzletruth.Fact{{Text: "钟是停摆的", Required: true}}, Hints: []string{"HINT_SENTINEL"},
	}}
	result, err := (ReviewQuestions{Model: model}).DecideQuestion(t.Context(), soup, nil, "钟停了吗？")
	if !errors.Is(err, ErrJudgeDisagreement) || calls != 2 || result.PromptTokens != 42 || result.CompletionTokens != 10 {
		t.Fatalf("calls=%d result=%+v error=%v", calls, result, err)
	}
}
