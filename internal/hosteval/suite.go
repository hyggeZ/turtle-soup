// Package hosteval 回放有人类标注的多轮单人主持脚本。
package hosteval

import (
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"turtle-soup/internal/agent"
)

//go:embed testdata/host_cases_v1.json
var builtIn []byte

var idPattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

type Suite struct {
	Version string  `json:"version"`
	Stories []Story `json:"stories"`
}

type Story struct {
	ID      string           `json:"id"`
	Soup    agent.Soup       `json:"soup"`
	History []agent.Exchange `json:"history,omitempty"`
	Steps   []Step           `json:"steps"`
}

type Step struct {
	ID          string `json:"id"`
	Kind        string `json:"kind"`
	Input       string `json:"input"`
	Expected    string `json:"expected"`
	RepeatGroup string `json:"repeatGroup,omitempty"`
}

// LoadSuite 返回随源码版本固定的原创脚本。
func LoadSuite() (Suite, error) {
	var suite Suite
	if err := json.Unmarshal(builtIn, &suite); err != nil {
		return suite, fmt.Errorf("无法读取主持评测夹具: %w", err)
	}
	return suite, suite.validate()
}

// WithSeedReplay 把固定前置问答展开成评测请求，支持从空历史开始跑完整长局。
func (s Suite) WithSeedReplay() (Suite, error) {
	full := Suite{Version: s.Version + "-full", Stories: make([]Story, 0, len(s.Stories))}
	for _, story := range s.Stories {
		steps := make([]Step, 0, len(story.History)+len(story.Steps))
		for i, item := range story.History {
			steps = append(steps, Step{
				ID: fmt.Sprintf("seed-%03d", i+1), Kind: "question", Input: item.Question, Expected: item.Answer,
			})
		}
		story.Steps = append(steps, story.Steps...)
		story.History = nil
		full.Stories = append(full.Stories, story)
	}
	return full, full.validate()
}

func (s Suite) fingerprint() (string, error) {
	data, err := json.Marshal(s)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(data)), nil
}

func (s Suite) validate() error {
	if !idPattern.MatchString(s.Version) || len(s.Stories) == 0 {
		return fmt.Errorf("主持评测需要版本和故事")
	}
	stories := make(map[string]bool, len(s.Stories))
	for _, story := range s.Stories {
		if !idPattern.MatchString(story.ID) || stories[story.ID] {
			return fmt.Errorf("主持评测的故事 ID 无效或重复")
		}
		stories[story.ID] = true
		if err := story.validate(); err != nil {
			return fmt.Errorf("故事 %s: %w", story.ID, err)
		}
	}
	return nil
}

func (s Story) validate() error {
	if strings.TrimSpace(s.Soup.Title) == "" || strings.TrimSpace(s.Soup.Surface) == "" || strings.TrimSpace(s.Soup.Answer) == "" {
		return fmt.Errorf("需提供题目、汤面和汤底")
	}
	if len(s.Steps) == 0 || len(s.History)+len(s.Steps) > 100 {
		return fmt.Errorf("问答脚本和前置问答合计须为 1 至 100 条")
	}
	for _, exchange := range s.History {
		if strings.TrimSpace(exchange.Question) == "" || !validQuestion(exchange.Answer) {
			return fmt.Errorf("前置问答需要有效问题和三类判定之一")
		}
	}
	return validateSteps(s.Steps)
}

func validateSteps(steps []Step) error {
	ids := make(map[string]bool, len(steps))
	repeats := make(map[string]Step)
	counts := make(map[string]int)
	for _, step := range steps {
		if !idPattern.MatchString(step.ID) || ids[step.ID] || strings.TrimSpace(step.Input) == "" || !validExpected(step) {
			return fmt.Errorf("存在无效或重复的步骤")
		}
		ids[step.ID] = true
		if step.RepeatGroup == "" {
			continue
		}
		first, exists := repeats[step.RepeatGroup]
		if !idPattern.MatchString(step.RepeatGroup) || (exists && (first.Kind != step.Kind || first.Expected != step.Expected)) {
			return fmt.Errorf("同组等义问法必须使用相同类型和标签")
		}
		repeats[step.RepeatGroup] = step
		counts[step.RepeatGroup]++
	}
	for _, count := range counts {
		if count < 2 {
			return fmt.Errorf("每组等义问法至少需要两条步骤")
		}
	}
	return nil
}

func validExpected(step Step) bool {
	switch step.Kind {
	case "question":
		return validQuestion(step.Expected) || step.Expected == "澄清"
	case "restore":
		return validRestore(step.Expected)
	default:
		return false
	}
}

func validQuestion(label string) bool { return label == "是" || label == "否" || label == "无关" }

func validRestore(label string) bool {
	return label == "正确" || label == "不完整" || label == "错误"
}
