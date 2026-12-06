package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"strconv"
	"strings"
	"time"

	"turtle-soup/internal/agent"
	"turtle-soup/internal/aiexec"
	"turtle-soup/internal/hosteval"
)

type hostRun struct {
	Strategy    agent.ContextStrategy `json:"strategy"`
	Trial       int                   `json:"trial"`
	Report      hosteval.Report       `json:"report"`
	Policy      string                `json:"policy,omitempty"`
	OutputFloor int                   `json:"outputFloor"`
}

func runHost(args []string, stdout io.Writer) error {
	flags := flag.NewFlagSet("host", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	mode := flags.String("mode", "fixed", "fixed、chain 或 both")
	strategy := flags.String("strategy", "retrieved", "retrieved、recent24、full 或 all")
	trials := flags.Int("trials", 1, "每组运行次数")
	replaySeed := flags.Bool("replay-seed", false, "真实请求前置历史中的每一问")
	timeout := flags.Duration("timeout", 10*time.Minute, "整次评测时限")
	out := flags.String("out", "-", "JSON 输出文件，- 表示标准输出")
	judges := flags.String("judges", "baseline", "baseline、review 或 both")
	floorsArg := flags.String("output-floors", "", "用逗号分隔的输出 Token 下限；空值沿用环境配置")
	if flags.Parse(args) != nil || flags.NArg() != 0 || *trials < 1 || *trials > 5 || *timeout <= 0 || *out == "" {
		return errors.New("主持评测参数无效")
	}
	policies := []string{*judges}
	switch *judges {
	case "baseline", "review":
	case "both":
		policies = []string{"baseline", "review"}
	default:
		return errors.New("判定策略须为 baseline、review 或 both")
	}
	modes, strategies, err := hostVariants(*mode, *strategy)
	if err != nil {
		return err
	}
	suite, err := hosteval.LoadSuite()
	if err != nil {
		return err
	}
	if *replaySeed {
		suite, err = suite.WithSeedReplay()
		if err != nil {
			return err
		}
	}
	model := agent.NewQwenFromEnv()
	if !model.Ready() {
		return errors.New("需要配置 DASHSCOPE_API_KEY 和有效的模型地址")
	}
	floors := []int{model.OutputFloor}
	if *floorsArg != "" {
		floors = nil
		for _, raw := range strings.Split(*floorsArg, ",") {
			value, err := strconv.Atoi(strings.TrimSpace(raw))
			if err != nil || value < 0 || value > aiexec.MaxOutputTokens || len(floors) >= 4 {
				return errors.New("输出下限须为最多四个 0 至 1200 的整数")
			}
			floors = append(floors, value)
		}
	}
	result := struct {
		Model         string    `json:"model"`
		PromptVersion string    `json:"promptVersion"`
		Runs          []hostRun `json:"runs"`
	}{Model: strings.ReplaceAll(model.Model, model.Key, "[REDACTED]"), PromptVersion: agent.PromptVersion}
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	for trial := 1; trial <= *trials; trial++ {
		for _, mode := range modes {
			for _, strategy := range strategies {
				model.ContextStrategy = strategy
				for _, floor := range floors {
					model.OutputFloor = floor
					for _, policy := range policies {
						var decider agent.Decider = model
						if policy == "review" {
							decider = agent.ReviewQuestions{Model: model}
						}
						report, err := hosteval.Evaluate(ctx, decider, suite, mode)
						if err != nil {
							return err
						}
						result.Runs = append(result.Runs, hostRun{Strategy: strategy, Trial: trial, Report: report, Policy: policy, OutputFloor: floor})
					}
				}
			}
		}
	}
	if *out == "-" {
		encoder := json.NewEncoder(stdout)
		encoder.SetIndent("", "  ")
		return encoder.Encode(result)
	}
	data, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(*out, append(data, '\n'))
}

func hostVariants(mode, strategy string) ([]hosteval.Mode, []agent.ContextStrategy, error) {
	modes := []hosteval.Mode{hosteval.Mode(mode)}
	switch mode {
	case "fixed", "chain":
	case "both":
		modes = []hosteval.Mode{hosteval.ModeFixed, hosteval.ModeChain}
	default:
		return nil, nil, errors.New("模式须为 fixed、chain 或 both")
	}
	strategies := []agent.ContextStrategy{agent.ContextStrategy(strategy)}
	switch strategy {
	case "retrieved", "recent24", "full":
	case "all":
		strategies = []agent.ContextStrategy{agent.ContextRecent, agent.ContextRetrieved, agent.ContextFull}
	default:
		return nil, nil, errors.New("历史策略须为 recent24、retrieved、full 或 all")
	}
	return modes, strategies, nil
}
