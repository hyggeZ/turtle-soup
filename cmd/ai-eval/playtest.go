package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"strings"
	"time"

	"turtle-soup/internal/agent"
	"turtle-soup/internal/aiexec"
	"turtle-soup/internal/harness"
	"turtle-soup/internal/hosteval"
	"turtle-soup/internal/playtest"
	"turtle-soup/internal/puzzleqa"
)

func runPlaytests(args []string, stdout io.Writer) error {
	flags := flag.NewFlagSet("playtest", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	trials := flags.Int("trials", 1, "repetitions per original fixture")
	synthetic := flags.Bool("synthetic", false, "use only public toy examples created for the smoke test")
	if flags.Parse(args) != nil || flags.NArg() != 0 || *trials < 1 || *trials > 3 {
		return errors.New("试玩评测参数无效")
	}
	player := aiexec.NewCreatorProviderFromEnv()
	host := agent.NewQwenFromEnv()
	flow := playtest.Flow{Player: harness.ChatProvider{Provider: player}, Host: host, Reviewer: puzzleqa.NewPlaytestQwen(host.Executor())}
	if !flow.Ready() {
		return errors.New("需要可用的模型配置")
	}
	suite := hosteval.Suite{Version: "synthetic-playtest-v1", Stories: []hosteval.Story{
		{ID: "sample-gallery-label", Soup: agent.Soup{
			Title: "展签与纸张", Surface: "台灯关了，纸张出现在书架上。", Answer: "摆放者先把纸移到书架，随后关灯。两个动作彼此无因果。",
		}},
		{ID: "sample-printer-label", Soup: agent.Soup{
			Title: "多出一张标签", Surface: "午休结束后，标签机旁多了一张标签，却没有人按过机器。", Answer: "机器先前收到定时任务，时钟到点时自动打印。",
		}},
	}}
	if !*synthetic {
		var err error
		suite, err = hosteval.LoadSuite()
		if err != nil {
			return err
		}
		suite.Version = "original-host-stories-playtest-v1"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	type item struct {
		Story          string           `json:"story"`
		Trial          int              `json:"trial"`
		Completed      bool             `json:"completed"`
		Failure        string           `json:"failure,omitempty"`
		Clarifications int              `json:"clarifications"`
		Restore        string           `json:"restore,omitempty"`
		Issues         int              `json:"issues"`
		Unresolved     int              `json:"unresolvedSteps"`
		Events         []playtest.Event `json:"steps"`
		ElapsedMS      int64            `json:"elapsedMs"`
	}
	redact := strings.NewReplacer(host.Key, "[REDACTED]", player.Key, "[REDACTED]").Replace
	report := struct {
		Suite                 string `json:"suite"`
		Model                 string `json:"model"`
		OutputFloor           int    `json:"outputFloor"`
		ReasoningEffort       string `json:"reasoningEffort,omitempty"`
		PlayerModel           string `json:"playerModel"`
		PlayerReasoningEffort string `json:"playerReasoningEffort,omitempty"`
		Items                 []item `json:"items"`
	}{Suite: suite.Version, Model: redact(host.Model), OutputFloor: host.OutputFloor, ReasoningEffort: redact(host.ReasoningEffort),
		PlayerModel: redact(player.Model), PlayerReasoningEffort: redact(player.ReasoningEffort)}
	for _, story := range suite.Stories {
		soup := story.Soup
		draft := playtest.Draft{Title: soup.Title, Surface: soup.Surface, Answer: soup.Answer, Truth: soup.Truth, Genre: "本格", Difficulty: 3}
		for trial := 1; trial <= *trials; trial++ {
			start := time.Now()
			next := item{Story: story.ID, Trial: trial}
			var checkpoint playtest.Checkpoint
			for range playtest.QuestionCount + 3 {
				step, cancelStep := context.WithTimeout(ctx, playtest.StageTimeout)
				saved, done, err := flow.Step(step, draft, checkpoint)
				cancelStep()
				if err != nil {
					next.Failure = "step_failed"
					switch {
					case errors.Is(err, aiexec.ErrOutputLimit):
						next.Failure = "output_limit"
					case errors.Is(err, harness.ErrProtocol), errors.Is(err, agent.ErrInvalidOutput):
						next.Failure = "invalid_output"
					case errors.Is(err, context.DeadlineExceeded):
						next.Failure = "timeout"
					}
					break
				}
				// Exercise the durable format between calls, just as separate claims do.
				data, err := json.Marshal(saved)
				if err != nil {
					return err
				}
				checkpoint = playtest.Checkpoint{}
				if err := json.Unmarshal(data, &checkpoint); err != nil {
					return err
				}
				if done {
					next.Completed = true
					break
				}
			}
			for _, answer := range checkpoint.Answers {
				if answer.Result == "澄清" {
					next.Clarifications++
				}
			}
			if checkpoint.Review != nil {
				next.Issues = len(checkpoint.Review.Issues)
			}
			next.Restore = checkpoint.Restore
			next.Events = checkpoint.Events
			for i, event := range next.Events {
				next.Events[i].Model = redact(event.Model)
				if event.ErrorCode != "" {
					next.Unresolved++
				}
			}
			next.ElapsedMS = time.Since(start).Milliseconds()
			report.Items = append(report.Items, next)
		}
	}
	encoder := json.NewEncoder(stdout)
	encoder.SetIndent("", "  ")
	return encoder.Encode(report)
}
