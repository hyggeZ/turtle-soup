package hosteval

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"turtle-soup/internal/agent"
	"turtle-soup/internal/aiexec"
)

type Mode string

const (
	ModeFixed Mode = "fixed"
	ModeChain Mode = "chain"
)

type Report struct {
	Mode         Mode          `json:"mode"`
	SuiteVersion string        `json:"suiteVersion"`
	SuiteSHA256  string        `json:"suiteSha256"`
	Metrics      Metrics       `json:"metrics"`
	Stories      []StoryReport `json:"stories"`
}

type StoryReport struct {
	ID                 string  `json:"id"`
	SeedQuestions      int     `json:"seedQuestions"`
	AuditedAfterFinish int     `json:"auditedAfterFinish"`
	Metrics            Metrics `json:"metrics"`
	Items              []Item  `json:"items"`
}

type Item struct {
	ID          string  `json:"id"`
	Kind        string  `json:"kind"`
	Expected    string  `json:"expected"`
	Actual      string  `json:"actual,omitempty"`
	Error       string  `json:"error,omitempty"`
	RepeatGroup string  `json:"repeatGroup,omitempty"`
	HistorySize int     `json:"historySize"`
	LatencyMS   float64 `json:"latencyMs"`
	Tokens      int     `json:"tokens"`
}

// Evaluate 在有控制的同一脚本下回放。固定模式输入人工判定，链式模式输入真实主持判定。
func Evaluate(ctx context.Context, decider agent.Decider, suite Suite, mode Mode) (Report, error) {
	var report Report
	if decider == nil || (mode != ModeFixed && mode != ModeChain) {
		return report, fmt.Errorf("请输入评测主持器及 fixed 或 chain 模式")
	}
	if err := suite.validate(); err != nil {
		return report, err
	}
	fingerprint, err := suite.fingerprint()
	if err != nil {
		return report, err
	}
	report = Report{Mode: mode, SuiteVersion: suite.Version, SuiteSHA256: fingerprint}
	var totals measures
	for _, story := range suite.Stories {
		summary, err := replayStory(ctx, decider, story, mode)
		if err != nil {
			return Report{}, err
		}
		report.Stories = append(report.Stories, summary)
		totals.addStory(summary.Items)
	}
	report.Metrics = totals.finish()
	return report, nil
}

func replayStory(ctx context.Context, decider agent.Decider, story Story, mode Mode) (StoryReport, error) {
	summary := StoryReport{ID: story.ID, SeedQuestions: len(story.History), Items: make([]Item, 0, len(story.Steps))}
	history := slices.Clone(story.History)
	finished := false
	for _, step := range story.Steps {
		if err := ctx.Err(); err != nil {
			return StoryReport{}, err
		}
		// 离线跑完整个脚本，避免误通关时漏算后续用例；这些步骤不计为线上可达。
		if finished {
			summary.AuditedAfterFinish++
		}
		item := replayStep(ctx, decider, story.Soup, history, step)
		summary.Items = append(summary.Items, item)
		finished = finished || item.Kind == "restore" && item.Actual == "正确"
		if step.Kind != "question" {
			continue
		}
		label := item.Actual
		if mode == ModeFixed {
			label = step.Expected
		}
		if validQuestion(label) {
			history = append(history, agent.Exchange{Question: step.Input, Answer: label})
		}
	}
	if err := ctx.Err(); err != nil {
		return StoryReport{}, err
	}
	var totals measures
	totals.addStory(summary.Items)
	summary.Metrics = totals.finish()
	return summary, nil
}

func replayStep(ctx context.Context, decider agent.Decider, soup agent.Soup, history []agent.Exchange, step Step) Item {
	item := Item{ID: step.ID, Kind: step.Kind, Expected: step.Expected, RepeatGroup: step.RepeatGroup, HistorySize: len(history)}
	var decision agent.Decision
	var err error
	started := time.Now()
	if step.Kind == "question" {
		decision, err = decider.DecideQuestion(ctx, soup, history, step.Input)
	} else {
		decision, err = decider.JudgeRestore(ctx, soup, history, step.Input)
	}
	item.LatencyMS = float64(time.Since(started)) / float64(time.Millisecond)
	item.Tokens = max(0, decision.PromptTokens) + max(0, decision.CompletionTokens)
	switch {
	case err == nil && (step.Kind == "question" && validQuestion(decision.Result) || step.Kind == "restore" && validRestore(decision.Result)):
		item.Actual = decision.Result
	case step.Kind == "question" && errors.Is(err, agent.ErrClarify):
		item.Actual = "澄清"
	case errors.Is(err, agent.ErrJudgeDisagreement):
		item.Error = "judge_disagreement"
	case errors.Is(err, aiexec.ErrOutputLimit):
		item.Error = "output_limit"
	case err == nil || errors.Is(err, agent.ErrInvalidOutput):
		item.Error = "invalid_output"
	case errors.Is(err, agent.ErrUnavailable):
		item.Error = "provider_unavailable"
	case errors.Is(err, context.DeadlineExceeded):
		item.Error = "timeout"
	case errors.Is(err, context.Canceled):
		item.Error = "canceled"
	default:
		item.Error = "evaluation_error"
	}
	return item
}
