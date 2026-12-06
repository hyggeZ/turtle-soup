package agent

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"turtle-soup/internal/telemetry"
)

type factMatch struct {
	Fact int    `json:"fact"`
	Span string `json:"span"`
}

type restoreReview struct {
	Result  string      `json:"result"`
	Matches []factMatch `json:"matches"`
	Quote   string      `json:"quote"`
}

// judgeRestore 只复核可能通关的还原。复核不读取历史，也不接收首轮判词。
func (q *Qwen) judgeRestore(ctx context.Context, soup Soup, history []Exchange, input string, charge func(context.Context) error) (Decision, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	first, err := q.decide(ctx, soup, history, "restore", input)
	if err != nil || first.Result != "正确" {
		return first, err
	}
	ctx, end := telemetry.StartStage(ctx, "ai.verify")
	result, err := q.verifyRestore(ctx, soup, input, first, charge)
	end(err)
	return result, err
}

func (q *Qwen) verifyRestore(ctx context.Context, soup Soup, input string, first Decision, charge func(context.Context) error) (Decision, error) {
	if charge != nil {
		if err := charge(ctx); err != nil {
			return first, err
		}
	}
	payload := struct {
		Soup  Soup   `json:"soup"`
		Input string `json:"input"`
	}{Soup: soup.forJudgment(), Input: input}
	second, content, err := q.complete(ctx, verifyRestorePrompt, payload, 900)
	first.LatencyMS += second.LatencyMS
	first.PromptTokens += second.PromptTokens
	first.CompletionTokens += second.CompletionTokens
	if err != nil {
		return first, err
	}
	var review restoreReview
	if !decodeChoice(content, &review) || !validDecision("restore", review.Result) {
		return first, ErrInvalidOutput
	}
	first.Result = review.Result
	if first.Result != "正确" {
		return first, nil
	}
	evidence, ok := reviewEvidence(soup, input, review)
	if !ok {
		first.Result = "不完整"
		return first, nil
	}
	first.evidence = evidence
	first.verified = true
	return first, nil
}

func factCount(soup Soup) int {
	if soup.Truth == nil {
		return 0
	}
	return len(soup.Truth.Facts)
}

func validEvidence(ids []int, count int) bool {
	seen := make(map[int]bool, len(ids))
	for _, id := range ids {
		if id < 1 || id > count || seen[id] {
			return false
		}
		seen[id] = true
	}
	return true
}

func sourceQuote(source, quote string) bool {
	quote = strings.TrimSpace(quote)
	size := utf8.RuneCountInString(quote)
	return size >= 2 && size <= 500 && strings.Contains(source, quote)
}

// reviewEvidence 确认模型没有无中生有地引用内容，且每项必需事实均有摘录。
func reviewEvidence(soup Soup, input string, review restoreReview) ([]int, bool) {
	count := factCount(soup)
	if count == 0 {
		return nil, sourceQuote(input, review.Quote)
	}
	ids := make([]int, 0, len(review.Matches))
	spans := make(map[string]bool, len(review.Matches))
	for _, match := range review.Matches {
		span := strings.TrimSpace(match.Span)
		if spans[span] || !sourceQuote(input, span) {
			return nil, false
		}
		spans[span] = true
		ids = append(ids, match.Fact)
	}
	if !validEvidence(ids, count) {
		return nil, false
	}
	matched := make(map[int]bool, len(ids))
	for _, id := range ids {
		matched[id] = true
	}
	for i, fact := range soup.Truth.Facts {
		if fact.Required && !matched[i+1] {
			return nil, false
		}
	}
	return ids, true
}
