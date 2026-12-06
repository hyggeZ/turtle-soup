package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"turtle-soup/internal/agent"
	"turtle-soup/internal/aiexec"
	"turtle-soup/internal/creator"
	"turtle-soup/internal/harness"
	"turtle-soup/internal/puzzleqa"
)

type evalCatalog []creator.Reference

func (c evalCatalog) PublicReferences(context.Context) ([]creator.Reference, error) { return c, nil }

type creatorCase struct {
	id     string
	input  creator.Input
	tools  []string
	accept func(creator.Output) bool
}

func runCreator(args []string, stdout io.Writer) error {
	flags := flag.NewFlagSet("creator", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	output := flags.String("out", "-", "报告路径，- 表示标准输出")
	if flags.Parse(args) != nil || flags.NArg() != 0 || *output == "" {
		return errors.New("创作评测参数无效")
	}
	provider := aiexec.NewProviderFromEnv()
	if model := os.Getenv("CREATOR_MODEL"); model != "" {
		provider.Model = model
	}
	provider.ReasoningEffort = strings.TrimSpace(os.Getenv("CREATOR_REASONING_EFFORT"))
	if !provider.Ready() {
		return errors.New("需配置支持工具调用的百炼模型及 DASHSCOPE_API_KEY")
	}
	service := creator.Service{
		Model: harness.ChatProvider{Provider: provider}, Reviewer: puzzleqa.NewQwen(agent.NewQwenFromEnv()),
		Search: creator.Search{Catalog: evalCatalog{
			{ID: 1, Title: "钟表店", Surface: "钟表每天中午停一次，店员却照常营业。"},
			{ID: 2, Title: "车站来客", Surface: "她在车站等到天黑，却没有上车。"},
		}},
	}
	draft := puzzleqa.Draft{Title: "午间钟声", Surface: "每天正午，钟表都停止走动，店主却不修它。",
		Answer: "店主每天正午切断测试电源检查备用电池；这只钟还没装备用电池。", Genre: "本格", Difficulty: 2}
	cases := []creatorCase{
		{"compose", creator.Input{Task: "构思一道以影子为线索的新题，给出标题、汤面和汤底。", Skill: "compose"},
			nil, func(o creator.Output) bool { return o.Proposal != nil }},
		{"reference", creator.Input{Task: "请搜索并引用有关钟表的公开题面。", Skill: "reference"},
			[]string{"search_public"}, func(o creator.Output) bool {
				return slices.ContainsFunc(o.References, func(r creator.Reference) bool { return r.ID == 1 })
			}},
		{"review", creator.Input{Task: "用草稿质检检查当前题目有没有因果或线索问题。", Skill: "review", Draft: draft},
			[]string{"read_draft", "review_draft"}, func(o creator.Output) bool { return o.Review != nil }},
		{"hints", creator.Input{Task: "基于当前草稿拟定三档提示。", Skill: "hints", Draft: draft},
			[]string{"read_draft"}, func(o creator.Output) bool { return len(o.Hints) == 3 }},
	}
	type item struct {
		ID        string          `json:"id"`
		Passed    bool            `json:"passed"`
		Failure   string          `json:"failure,omitempty"`
		ElapsedMS int64           `json:"elapsedMs"`
		Events    []harness.Event `json:"events"`
	}
	report := struct {
		Suite  string `json:"suite"`
		Passed int    `json:"passed"`
		Items  []item `json:"items"`
	}{Suite: "creator-smoke-v1"}
	for _, c := range cases {
		start := time.Now()
		next := item{ID: c.id}
		result, err := service.Run(context.Background(), c.input, func(event harness.Event) { next.Events = append(next.Events, event) })
		next.ElapsedMS = time.Since(start).Milliseconds()
		switch {
		case err != nil:
			next.Failure = "run_failed"
		case !c.accept(result):
			next.Failure = "missing_artifact"
		default:
			for _, name := range c.tools {
				if !slices.ContainsFunc(next.Events, func(e harness.Event) bool { return e.Kind == "tool" && e.Name == name && e.Status == "ok" }) {
					next.Failure = "missing_tool"
					break
				}
			}
		}
		next.Passed = next.Failure == ""
		if next.Passed {
			report.Passed++
		}
		report.Items = append(report.Items, next)
	}
	raw, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	if *output == "-" {
		_, err = stdout.Write(raw)
	} else {
		err = writeFile(*output, raw)
	}
	if err != nil {
		return err
	}
	if report.Passed != len(cases) {
		return errors.New("创作冒烟评测未全部通过，请查看报告")
	}
	return nil
}
