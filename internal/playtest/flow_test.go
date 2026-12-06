package playtest

import (
	"context"
	"testing"

	"turtle-soup/internal/agent"
	"turtle-soup/internal/aiexec"
	"turtle-soup/internal/puzzleqa"
)

type truncatedVerdictHost struct{ t *testing.T }

func (h truncatedVerdictHost) DecideQuestion(_ context.Context, _ agent.Soup, history []agent.Exchange, question string) (agent.Decision, error) {
	if len(history) != 0 {
		h.t.Fatal("unresolved verdict leaked into model history")
	}
	if question == "第二问" {
		return agent.Decision{Result: "是"}, nil
	}
	return agent.Decision{}, aiexec.ErrOutputLimit
}

func (truncatedVerdictHost) JudgeRestore(context.Context, agent.Soup, []agent.Exchange, string) (agent.Decision, error) {
	return agent.Decision{Result: "不完整"}, nil
}

type invalidReviewer struct{}

func (invalidReviewer) Review(context.Context, puzzleqa.Draft) (puzzleqa.Report, error) {
	return puzzleqa.Report{}, puzzleqa.ErrInvalidReport
}

func TestPlaytestKeepsPartialEvidenceAfterUnusableOutput(t *testing.T) {
	flow := Flow{Host: truncatedVerdictHost{t}, Reviewer: invalidReviewer{}}
	saved := Checkpoint{Plan: &Plan{Questions: []string{"第一问", "第二问"}, Guess: "初始猜测"}}
	for step := 1; step <= 4; step++ {
		next, done, err := flow.Step(t.Context(), Draft{}, saved)
		if err != nil || done != (step == 4) {
			t.Fatalf("step %d: done=%v, error=%v", step, done, err)
		}
		saved = next
	}
	if saved.Answers[0].Result != "未判定" || saved.Answers[1].Result != "是" ||
		saved.Restore != "不完整" || saved.Review != nil || saved.ReviewError != "invalid_output" ||
		saved.Events[0].ErrorCode != "output_limit" || saved.Events[3].ErrorCode != "invalid_output" {
		t.Fatalf("unexpected partial report: %+v", saved)
	}
}
