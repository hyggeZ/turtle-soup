package hosteval

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"turtle-soup/internal/agent"
)

type answerFunc func(string, []agent.Exchange, string) (agent.Decision, error)

func (f answerFunc) DecideQuestion(_ context.Context, _ agent.Soup, history []agent.Exchange, input string) (agent.Decision, error) {
	return f("question", history, input)
}

func (f answerFunc) JudgeRestore(_ context.Context, _ agent.Soup, history []agent.Exchange, input string) (agent.Decision, error) {
	return f("restore", history, input)
}

func replayFixture() Suite {
	return Suite{Version: "test-v1", Stories: []Story{{
		ID: "train", Soup: agent.Soup{Title: "SECRET_TITLE", Surface: "SECRET_SURFACE", Answer: "SECRET_ANSWER"},
		History: []agent.Exchange{{Question: "SECRET_SEED", Answer: "无关"}},
		Steps: []Step{
			{ID: "first", Kind: "question", Input: "SECRET_FIRST", Expected: "是", RepeatGroup: "same"},
			{ID: "ambiguous", Kind: "question", Input: "SECRET_AMBIGUOUS", Expected: "澄清"},
			{ID: "timeout", Kind: "question", Input: "SECRET_TIMEOUT", Expected: "无关"},
			{ID: "repeat", Kind: "question", Input: "SECRET_REPEAT", Expected: "是", RepeatGroup: "same"},
			{ID: "false-pass", Kind: "restore", Input: "SECRET_FALSE", Expected: "不完整"},
			{ID: "failed-review", Kind: "restore", Input: "SECRET_FAILED", Expected: "错误"},
			{ID: "legitimate", Kind: "restore", Input: "SECRET_VALID", Expected: "正确"},
		},
	}}}
}

func TestReplayHistoryAndMetrics(t *testing.T) {
	for _, mode := range []Mode{ModeFixed, ModeChain} {
		t.Run(string(mode), func(t *testing.T) {
			seen := make(map[string][]agent.Exchange)
			decider := answerFunc(func(_ string, history []agent.Exchange, input string) (agent.Decision, error) {
				seen[input] = slices.Clone(history)
				decision := agent.Decision{PromptTokens: 20, CompletionTokens: 5}
				switch input {
				case "SECRET_FIRST":
					decision.Result = "否"
				case "SECRET_AMBIGUOUS":
					return decision, agent.ErrClarify
				case "SECRET_TIMEOUT":
					return decision, context.DeadlineExceeded
				case "SECRET_REPEAT":
					decision.Result = "是"
				case "SECRET_FAILED":
					decision.Result = "正确"
					return decision, errors.New("SECRET_INTERNAL")
				default:
					decision.Result = "正确"
				}
				return decision, nil
			})
			report, err := Evaluate(t.Context(), decider, replayFixture(), mode)
			if err != nil {
				t.Fatal(err)
			}
			want := []agent.Exchange{{Question: "SECRET_SEED", Answer: "无关"}, {Question: "SECRET_FIRST", Answer: "是"}}
			if mode == ModeFixed {
				want = append(want, agent.Exchange{Question: "SECRET_TIMEOUT", Answer: "无关"})
			} else {
				want[1].Answer = "否"
			}
			if !slices.Equal(seen["SECRET_REPEAT"], want) {
				t.Fatalf("repeat history=%+v, want %+v", seen["SECRET_REPEAT"], want)
			}
			want = append(want, agent.Exchange{Question: "SECRET_REPEAT", Answer: "是"})
			if !slices.Equal(seen["SECRET_VALID"], want) {
				t.Fatalf("restore history=%+v, want %+v", seen["SECRET_VALID"], want)
			}
			assertReplayReport(t, report)
		})
	}
}

func assertReplayReport(t *testing.T, report Report) {
	t.Helper()
	m := report.Metrics
	if m.Total != 7 || m.Correct != 3 || m.Errors != 2 || m.Clarifications != 1 || m.ExpectedClarifications != 1 || m.TrueClarifications != 1 {
		t.Fatalf("unexpected label counts: %+v", m)
	}
	if m.NonCorrectRestores != 2 || m.EvaluatedNonCorrect != 1 || m.FalsePasses != 1 || *m.FalsePassRate != 1 || m.LegitimateRestores != 1 || m.TruePasses != 1 || *m.LegitimateRecall != 1 {
		t.Fatalf("unexpected restore counts: %+v", m)
	}
	if m.RepeatPairs != 1 || m.ComparablePairs != 1 || m.ConsistentPairs != 0 || *m.ConsistencyRate != 0 || m.TotalTokens != 175 || m.P95Tokens != 25 {
		t.Fatalf("unexpected consistent pairs or token usage: %+v", m)
	}
	story := report.Stories[0]
	if story.SeedQuestions != 1 || story.AuditedAfterFinish != 2 || !reflect.DeepEqual(story.Metrics, m) || story.Items[5].Actual != "" {
		t.Fatalf("unexpected story report: %+v", story)
	}
	data, err := json.Marshal(report)
	if err != nil || len(report.SuiteSHA256) != 64 || strings.Contains(string(data), "SECRET_") {
		t.Fatalf("report includes private fields or misses its fingerprint: err=%v", err)
	}
}

func TestBuiltInSuiteIncludesLongAndUnseededPlay(t *testing.T) {
	suite, err := LoadSuite()
	if err != nil {
		t.Fatal(err)
	}
	var long, unseeded bool
	for _, story := range suite.Stories {
		if len(story.History) >= 65 {
			long = true
			assertLongHistoryStrategies(t, story)
		}
		unseeded = unseeded || len(story.History) == 0 && len(story.Steps) >= 4
	}
	if !long || !unseeded {
		t.Fatal("expected both an unseeded chain and a history older than 64 rounds")
	}
}

func assertLongHistoryStrategies(t *testing.T, story Story) {
	t.Helper()
	want := story.History[0]
	for _, strategy := range []agent.ContextStrategy{agent.ContextRecent, agent.ContextRetrieved, agent.ContextFull} {
		data, excerpt, err := agent.EncodeHistoryForEvaluation(story.History, story.Steps[0].Input, strategy)
		if err != nil {
			t.Fatalf("strategy %s: %v", strategy, err)
		}
		var exchanges []agent.Exchange
		if err := json.Unmarshal(data, &exchanges); err != nil {
			t.Fatalf("strategy %s: %v", strategy, err)
		}
		if slices.Contains(exchanges, want) != (strategy != agent.ContextRecent) || excerpt != (strategy == agent.ContextRetrieved) {
			t.Fatalf("strategy %s returned wrong evidence visibility", strategy)
		}
	}
}

func TestFullChainReplaysEverySeedQuestion(t *testing.T) {
	suite, err := LoadSuite()
	if err != nil {
		t.Fatal(err)
	}
	full, err := suite.WithSeedReplay()
	if err != nil {
		t.Fatal(err)
	}
	for i, story := range full.Stories {
		source := suite.Stories[i]
		if len(story.History) != 0 || len(story.Steps) != len(source.Steps)+len(source.History) {
			t.Fatalf("历史没有完整展开：%s", story.ID)
		}
		if len(source.History) > 0 && (story.Steps[0].Input != source.History[0].Question || story.Steps[0].Expected != source.History[0].Answer) {
			t.Fatalf("前置问题与人工判词没有保留：%s", story.ID)
		}
	}
}

func TestReplayRejectsInvalidGroups(t *testing.T) {
	suite := replayFixture()
	suite.Stories[0].Steps[3].Expected = "否"
	if _, err := Evaluate(t.Context(), answerFunc(nil), suite, ModeFixed); err == nil {
		t.Fatal("expected incompatible equivalent steps to fail before invoking the host")
	}
}
