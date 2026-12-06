package agent

import "context"

// ReviewQuestions adds a blind evidence check in the offline evaluation.
// It preserves the existing restore check and leaves live games on their baseline.
type ReviewQuestions struct {
	Model *Qwen
}

func (j ReviewQuestions) JudgeRestore(ctx context.Context, soup Soup, history []Exchange, input string) (Decision, error) {
	return j.Model.JudgeRestore(ctx, soup, history, input)
}

func (j ReviewQuestions) DecideQuestion(ctx context.Context, soup Soup, history []Exchange, input string) (Decision, error) {
	initial, err := j.Model.DecideQuestion(ctx, soup, history, input)
	if err != nil {
		return initial, err
	}
	prompt := questionPrompt + groundedQuestionPrompt + `
你是独立审题法官。从反证角度检查问题，先检查指代和多个命题，再检查是否把未交代的事实误当反证。
不要查看或猜测其他法官的回答。明确的反证才判否。只返回原约定的 JSON。`
	historyData, excerpt, err := EncodeHistoryForEvaluation(history, input, j.Model.ContextStrategy)
	if err != nil {
		return initial, err
	}
	inputData := struct {
		Soup    Soup   `json:"soup"`
		History any    `json:"history"`
		Excerpt bool   `json:"history_is_excerpt"`
		Input   string `json:"input"`
	}{soup.forJudgment(), historyData, excerpt, questionForModel(input)}
	review, raw, err := j.Model.complete(ctx, prompt, inputData, 260)
	initial.LatencyMS += review.LatencyMS
	initial.PromptTokens += review.PromptTokens
	initial.CompletionTokens += review.CompletionTokens
	if err != nil {
		return initial, err
	}
	var verdict struct {
		Result   string `json:"result"`
		Evidence []int  `json:"evidence"`
		Quote    string `json:"quote"`
	}
	if !decodeChoice(raw, &verdict) || !validEvidence(verdict.Evidence, factCount(soup)) {
		return initial, ErrInvalidOutput
	}
	if verdict.Result == "澄清" {
		return initial, ErrClarify
	}
	if !validDecision("question", verdict.Result) ||
		(oneOf(verdict.Result, "是", "否") && len(verdict.Evidence) == 0 && !sourceQuote(soup.Answer, verdict.Quote)) {
		return initial, ErrInvalidOutput
	}
	if initial.Result != verdict.Result {
		return initial, ErrJudgeDisagreement
	}
	return initial, nil
}
