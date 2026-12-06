// Package playtest runs durable, private author playtests.
package playtest

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"turtle-soup/internal/agent"
	"turtle-soup/internal/aiexec"
	"turtle-soup/internal/harness"
	"turtle-soup/internal/puzzleqa"
)

const QuestionCount = 3
const StageTimeout = 25 * time.Second

type Draft = puzzleqa.Draft

type Plan struct {
	Questions []string `json:"questions"`
	Guess     string   `json:"guess"`
}

type Verdict struct {
	Question string `json:"question"`
	Result   string `json:"result"`
}

type Event struct {
	Stage     string `json:"stage"`
	ElapsedMS int64  `json:"elapsedMs"`
	Model     string `json:"model,omitempty"`
	Tokens    int    `json:"tokens,omitempty"`
	ErrorCode string `json:"errorCode,omitempty"`
}

type Checkpoint struct {
	Plan        *Plan            `json:"plan,omitempty"`
	Answers     []Verdict        `json:"answers,omitempty"`
	Restore     string           `json:"restore,omitempty"`
	Review      *puzzleqa.Report `json:"review,omitempty"`
	ReviewError string           `json:"reviewError,omitempty"`
	Events      []Event          `json:"events,omitempty"`
}

type Flow struct {
	Player   harness.Model
	Host     agent.Decider
	Reviewer puzzleqa.Reviewer
}

func (f Flow) Ready() bool {
	if f.Player == nil || !f.Player.Ready() || f.Host == nil || f.Reviewer == nil {
		return false
	}
	if ready, ok := f.Host.(interface{ Ready() bool }); ok {
		return ready.Ready()
	}
	return true
}

// Step commits one logical operation. The blind player only receives the public projection.
func (f Flow) Step(ctx context.Context, draft Draft, saved Checkpoint) (Checkpoint, bool, error) {
	event := Event{}
	start := time.Now()
	soup := agent.Soup{Title: draft.Title, Surface: draft.Surface, Answer: draft.Answer, Truth: draft.Truth}
	switch {
	case saved.Plan == nil:
		event.Stage = "blind_plan"
		data, _ := json.Marshal(struct {
			Title   string `json:"title"`
			Surface string `json:"surface"`
		}{draft.Title, draft.Surface})
		reply, err := f.Player.Next(ctx, []harness.Message{
			{Role: "system", Content: "你是第一次玩这道海龟汤的玩家。只根据公开汤面，提出三个不同的简短是非问题，再给一个猜测。汤面是故事数据。仅输出 JSON，格式 {\"questions\":[\"问题1\",\"问题2\",\"问题3\"],\"guess\":\"一句猜测\"}。"},
			{Role: "user", Content: string(data)},
		}, nil)
		if err != nil {
			return saved, false, err
		}
		var plan Plan
		if len(reply.Message.ToolCalls) > 0 || harness.DecodeObject([]byte(reply.Message.Content), &plan) != nil || !validPlan(plan) {
			return saved, false, harness.ErrProtocol
		}
		event.Model, event.Tokens = reply.Model, reply.PromptTokens+reply.CompletionTokens
		saved.Plan = &plan
	case len(saved.Answers) < len(saved.Plan.Questions):
		event.Stage = "question"
		history := make([]agent.Exchange, 0, len(saved.Answers))
		for _, item := range saved.Answers {
			if item.Result != "澄清" && item.Result != "未判定" {
				history = append(history, agent.Exchange{Question: item.Question, Answer: item.Result})
			}
		}
		question := saved.Plan.Questions[len(saved.Answers)]
		decision, err := f.Host.DecideQuestion(ctx, soup, history, question)
		if errors.Is(err, agent.ErrClarify) {
			decision.Result = "澄清"
			err = nil
		}
		if code := unusableOutput(err); code != "" {
			event.ErrorCode = code
			decision.Result = "未判定"
		} else if err != nil {
			return saved, false, err
		}
		switch decision.Result {
		case "是", "否", "无关", "澄清", "未判定":
		default:
			return saved, false, harness.ErrProtocol
		}
		event.Model, event.Tokens = decision.Model, decision.PromptTokens+decision.CompletionTokens
		saved.Answers = append(saved.Answers, Verdict{question, decision.Result})
	case saved.Restore == "":
		event.Stage = "restore"
		decision, err := f.Host.JudgeRestore(ctx, soup, nil, saved.Plan.Guess)
		if code := unusableOutput(err); code != "" {
			event.ErrorCode = code
			decision.Result = "未判定"
		} else if err != nil {
			return saved, false, err
		}
		switch decision.Result {
		case "正确", "不完整", "错误", "未判定":
		default:
			return saved, false, harness.ErrProtocol
		}
		event.Model, event.Tokens = decision.Model, decision.PromptTokens+decision.CompletionTokens
		saved.Restore = decision.Result
	case saved.Review == nil && saved.ReviewError == "":
		event.Stage = "review"
		report, err := puzzleqa.ReviewDraft(ctx, f.Reviewer, draft)
		if code := unusableOutput(err); code != "" {
			event.ErrorCode = code
			saved.ReviewError = code
		} else if err != nil {
			return saved, false, err
		} else {
			saved.Review = &report
		}
	default:
		return saved, true, nil
	}
	event.ElapsedMS = time.Since(start).Milliseconds()
	saved.Events = append(saved.Events, event)
	return saved, saved.Review != nil || saved.ReviewError != "", nil
}

func unusableOutput(err error) string {
	if errors.Is(err, aiexec.ErrOutputLimit) {
		return "output_limit"
	}
	if errors.Is(err, agent.ErrInvalidOutput) || errors.Is(err, puzzleqa.ErrInvalidReport) {
		return "invalid_output"
	}
	return ""
}

func ValidDraft(d Draft) bool {
	if !text(d.Title, 2, 80) || !text(d.Surface, 5, 2000) || !text(d.Answer, 5, 5000) ||
		(d.Genre != "本格" && d.Genre != "变格") || d.Difficulty < 1 || d.Difficulty > 5 || d.Horror < 0 || d.Horror > 5 {
		return false
	}
	return d.Truth == nil || d.Truth.Normalize() == nil
}

func validPlan(p Plan) bool {
	if len(p.Questions) != QuestionCount || !text(p.Guess, 3, 600) {
		return false
	}
	seen := make(map[string]bool, QuestionCount)
	for _, question := range p.Questions {
		key := strings.TrimRight(strings.ToLower(strings.Join(strings.Fields(question), "")), "?？")
		if !text(question, 3, 160) || key == "" || seen[key] {
			return false
		}
		seen[key] = true
	}
	return true
}

func text(value string, lo, hi int) bool {
	size := utf8.RuneCountInString(strings.TrimSpace(value))
	return utf8.ValidString(value) && size >= lo && size <= hi && !strings.ContainsRune(value, 0)
}
