package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"turtle-soup/internal/agent"
	"turtle-soup/internal/aiexec"
	"turtle-soup/internal/creator"
	"turtle-soup/internal/harness"
	"turtle-soup/internal/puzzleqa"
)

type workflowCase struct {
	ID         string
	Input      creator.Input
	Tools      []string
	References []int64
}

type workflowItem struct {
	ID            string  `json:"id"`
	Trial         int     `json:"trial"`
	Skill         string  `json:"skill"`
	Passed        bool    `json:"passed"`
	Failure       string  `json:"failure,omitempty"`
	ElapsedMS     int64   `json:"elapsedMs"`
	PromptTokens  int     `json:"promptTokens"`
	OutputTokens  int     `json:"outputTokens"`
	ReviewTokens  int     `json:"reviewTokens"`
	ToolCalls     int     `json:"toolCalls"`
	ToolFailures  int     `json:"toolFailures"`
	SearchMode    string  `json:"searchMode,omitempty"`
	SearchSource  string  `json:"searchSource,omitempty"`
	References    []int64 `json:"referenceIds,omitempty"`
	CitationTotal int     `json:"labeledCitations"`
	CitationHits  int     `json:"relevantCitations"`
}

type workflowRun struct {
	Transport     string         `json:"transport"`
	Passed        int            `json:"passed"`
	Total         int            `json:"total"`
	P95MS         int64          `json:"p95Ms"`
	PromptTokens  int            `json:"promptTokens"`
	OutputTokens  int            `json:"outputTokens"`
	ReviewTokens  int            `json:"reviewTokens"`
	ToolCalls     int            `json:"toolCalls"`
	ToolFailures  int            `json:"toolFailures"`
	MCPCalls      int            `json:"mcpTasks"`
	MCPFallbacks  int            `json:"mcpFallbacks"`
	CitationTotal int            `json:"labeledCitations"`
	CitationHits  int            `json:"relevantCitations"`
	Items         []workflowItem `json:"items"`
}

type workflowReviewMeter struct {
	aiexec.Executor
	prompt, output int
}

func (m *workflowReviewMeter) Complete(ctx context.Context, request aiexec.Request) (aiexec.Result, error) {
	result, err := m.Executor.Complete(ctx, request)
	m.prompt += result.PromptTokens
	m.output += result.CompletionTokens
	return result, err
}

func runCreatorE2E(args []string, stdout io.Writer) error {
	flags := flag.NewFlagSet("creator-e2e", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	output := flags.String("out", "-", "JSON 评测报告路径")
	transport := flags.String("transport", "both", "both、direct 或 mcp")
	trials := flags.Int("trials", 1, "每组重复次数")
	minPass := flags.Int("min-pass", 0, "每组至少通过的任务数，0 只记录")
	if flags.Parse(args) != nil || flags.NArg() != 0 || *trials < 1 || *trials > 3 ||
		*output == "" || *minPass < 0 || !slices.Contains([]string{"both", "direct", "mcp"}, *transport) {
		return errors.New("创作端到端评测参数无效")
	}
	provider := aiexec.NewProviderFromEnv()
	if key := strings.TrimSpace(os.Getenv("CREATOR_API_KEY")); key != "" {
		provider.Key = key
	}
	if base := strings.TrimSpace(os.Getenv("CREATOR_BASE_URL")); base != "" {
		provider.BaseURL = base
	}
	if model := strings.TrimSpace(os.Getenv("CREATOR_MODEL")); model != "" {
		provider.Model = model
	}
	if effort := strings.TrimSpace(os.Getenv("CREATOR_REASONING_EFFORT")); effort != "" {
		provider.ReasoningEffort = effort
	}
	model := harness.ChatProvider{Provider: provider}
	if !model.Ready() {
		return errors.New("需要可用的创作模型和配置")
	}
	cases := creatorWorkflows()
	if *minPass > len(cases)*(*trials) {
		return errors.New("要求的通过数超过任务总数")
	}
	raw, err := json.Marshal(struct {
		Corpus evalCatalog
		Cases  []workflowCase
	}{referenceCorpus, cases})
	if err != nil {
		return err
	}
	report := struct {
		Suite string        `json:"suite"`
		Hash  string        `json:"suiteSha256"`
		Model string        `json:"model"`
		Runs  []workflowRun `json:"runs"`
	}{Suite: "creator-workflows-v1", Hash: fmt.Sprintf("%x", sha256.Sum256(raw)),
		Model: strings.ReplaceAll(provider.Model, provider.Key, "[REDACTED]")}
	reviewProvider := aiexec.NewProviderFromEnv()
	reviewProvider.BaseURL = aiexec.SecureEndpoint(reviewProvider.BaseURL)
	meter := &workflowReviewMeter{Executor: reviewProvider}
	reviewModel := agent.NewQwenWithRuntime(meter)
	service := creator.Service{
		Model: model, Reviewer: puzzleqa.NewQwen(reviewModel), ReviewFallback: puzzleqa.NewPlaytestQwen(reviewModel),
		Search: creator.Search{Catalog: referenceCorpus},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
	defer cancel()
	if *transport != "mcp" {
		report.Runs = append(report.Runs, evaluateCreator(ctx, service, meter, cases, *trials, "direct"))
	}
	if *transport != "direct" {
		path, err := os.Executable()
		if err != nil {
			return errors.New("无法定位评测用 MCP 子进程")
		}
		service.Search.MCP = creator.NewCatalogMCP(func() *exec.Cmd {
			cmd := exec.Command(path, "creator-mcp-fixture")
			cmd.Env = []string{}
			return cmd
		})
		defer service.Search.MCP.Close()
		report.Runs = append(report.Runs, evaluateCreator(ctx, service, meter, cases, *trials, "mcp"))
	}
	raw, err = json.MarshalIndent(report, "", "  ")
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
	for _, run := range report.Runs {
		if run.Passed < *minPass {
			return errors.New("创作端到端评测未达到通过门槛")
		}
	}
	return ctx.Err()
}

func evaluateCreator(ctx context.Context, service creator.Service, meter *workflowReviewMeter, cases []workflowCase, trials int, transport string) workflowRun {
	run := workflowRun{Transport: transport, Total: len(cases) * trials}
	durations := make([]int64, 0, run.Total)
	for trial := 1; trial <= trials; trial++ {
		for _, c := range cases {
			start := time.Now()
			item := workflowItem{ID: c.ID, Trial: trial, Skill: c.Input.Skill}
			meter.prompt, meter.output = 0, 0
			completed := make(map[string]bool)
			result, err := service.Run(ctx, c.Input, func(event harness.Event) {
				item.PromptTokens += event.PromptTokens
				item.OutputTokens += event.CompletionTokens
				if event.Kind == "tool" {
					item.ToolCalls++
					if event.Status == "ok" {
						completed[event.Name] = true
					} else {
						item.ToolFailures++
					}
				}
			})
			item.ElapsedMS = time.Since(start).Milliseconds()
			item.PromptTokens += meter.prompt
			item.OutputTokens += meter.output
			item.ReviewTokens = meter.prompt + meter.output
			item.SearchMode, item.SearchSource = result.SearchMode, result.SearchSource
			item.Failure = workflowFailure(c, result, completed, transport, err)
			item.Passed = item.Failure == ""
			if item.Passed {
				run.Passed++
			}
			for _, ref := range result.References {
				item.References = append(item.References, ref.ID)
				if c.References != nil {
					item.CitationTotal++
					if slices.Contains(c.References, ref.ID) {
						item.CitationHits++
					}
				}
			}
			switch item.SearchSource {
			case "mcp":
				run.MCPCalls++
			case "mcp_fallback":
				run.MCPFallbacks++
			}
			run.PromptTokens += item.PromptTokens
			run.OutputTokens += item.OutputTokens
			run.ReviewTokens += item.ReviewTokens
			run.ToolCalls += item.ToolCalls
			run.ToolFailures += item.ToolFailures
			run.CitationTotal += item.CitationTotal
			run.CitationHits += item.CitationHits
			run.Items = append(run.Items, item)
			durations = append(durations, item.ElapsedMS)
		}
	}
	slices.Sort(durations)
	run.P95MS = durations[int(math.Ceil(float64(len(durations))*0.95))-1]
	return run
}

func workflowFailure(c workflowCase, result creator.Output, completed map[string]bool, transport string, err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return "timeout"
	case errors.Is(err, aiexec.ErrOutputLimit):
		return "output_limit"
	case errors.Is(err, harness.ErrBudget):
		return "budget"
	case errors.Is(err, harness.ErrRequiredTool):
		return "required_tool"
	case errors.Is(err, harness.ErrProtocol):
		return "invalid_output"
	case err != nil:
		return "upstream"
	}
	for _, tool := range c.Tools {
		if !completed[tool] {
			return "required_tool"
		}
	}
	if transport == "mcp" && c.Input.PublicQuery != "" && result.SearchSource != "mcp" {
		return "mcp_path"
	}
	switch c.Input.Skill {
	case "compose":
		if result.Proposal == nil {
			return "missing_proposal"
		}
	case "hints":
		if len(result.Hints) != 3 || len(slices.Compact(slices.Sorted(slices.Values(result.Hints)))) != 3 ||
			slices.ContainsFunc(result.Hints, func(hint string) bool { return strings.Contains(hint, c.Input.Draft.Answer) }) {
			return "invalid_hints"
		}
	case "review":
		if result.Review == nil {
			return "missing_review"
		}
	case "reference":
		if len(c.References) > 0 && len(result.References) == 0 {
			return "missing_citation"
		}
		if len(c.References) == 0 && !strings.Contains(result.Advice, "没有") &&
			!strings.Contains(result.Advice, "未") && !strings.Contains(result.Advice, "无") {
			return "missing_empty_notice"
		}
	}
	for _, ref := range result.References {
		if c.References != nil && !slices.Contains(c.References, ref.ID) {
			return "irrelevant_citation"
		}
	}
	return ""
}
