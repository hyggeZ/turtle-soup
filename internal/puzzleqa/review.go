// Package puzzleqa 为作者提供独立的草稿审题。
package puzzleqa

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"turtle-soup/internal/puzzletruth"
)

const maxIssues = 6
const maxIssueText = 180

var errUnavailable = errors.New("审题服务暂不可用")
var ErrInvalidReport = errors.New("审题结果不符合格式")

// Draft 只包含作者本次提交的内容，没有可用于读取其他题目的 ID。
type Draft struct {
	Title      string             `json:"title"`
	Surface    string             `json:"surface"`
	Answer     string             `json:"answer"`
	Genre      string             `json:"genre"`
	Difficulty int                `json:"difficulty"`
	Horror     int                `json:"horror"`
	Truth      *puzzletruth.Truth `json:"truth,omitempty"`
}

func (d *Draft) normalize() error {
	d.Title = strings.TrimSpace(d.Title)
	d.Surface = strings.TrimSpace(d.Surface)
	d.Answer = strings.TrimSpace(d.Answer)
	d.Genre = strings.TrimSpace(d.Genre)
	if !validText(d.Title, 2, 80) || !validText(d.Surface, 5, 2000) || !validText(d.Answer, 5, 5000) ||
		(d.Genre != "本格" && d.Genre != "变格") || d.Difficulty < 1 || d.Difficulty > 5 || d.Horror < 0 || d.Horror > 5 {
		return errors.New("请检查标题、汤面、汤底及分类评分")
	}
	if d.Truth != nil {
		return d.Truth.Normalize()
	}
	return nil
}

func validText(text string, min, max int) bool {
	n := utf8.RuneCountInString(text)
	return n >= min && n <= max && !strings.ContainsRune(text, 0)
}

type Issue struct {
	Code       string `json:"code"`
	Severity   string `json:"severity"`
	Detail     string `json:"detail"`
	Suggestion string `json:"suggestion"`
}

// Report 是给作者看的审题反馈，发布仍走现有接口。
type Report struct {
	Verdict string  `json:"verdict"`
	Issues  []Issue `json:"issues"`
}

type Reviewer interface {
	Review(context.Context, Draft) (Report, error)
}

// ReviewDraft 在调用方统计审题结果前校验模型返回的报告。
func ReviewDraft(ctx context.Context, reviewer Reviewer, draft Draft) (Report, error) {
	report, err := reviewer.Review(ctx, draft)
	if err != nil {
		return Report{}, err
	}
	return report, report.normalize()
}

func (r *Report) normalize() error {
	if r.Verdict != "pass" && r.Verdict != "revise" ||
		r.Issues == nil || len(r.Issues) > maxIssues || (r.Verdict == "revise" && len(r.Issues) == 0) {
		return ErrInvalidReport
	}
	for i := range r.Issues {
		issue := &r.Issues[i]
		issue.Detail = strings.TrimSpace(issue.Detail)
		issue.Suggestion = strings.TrimSpace(issue.Suggestion)
		if !validIssueCode(issue.Code) || (issue.Severity != "warning" && issue.Severity != "error") ||
			(r.Verdict == "pass" && issue.Severity == "error") ||
			!validText(issue.Detail, 1, maxIssueText) || !validText(issue.Suggestion, 1, maxIssueText) {
			return ErrInvalidReport
		}
	}
	return nil
}

func validIssueCode(code string) bool {
	switch code {
	case "surface_spoiler", "unclear_surface", "answer_gap", "insufficient_clues", "ambiguous_fact", "rubric_mismatch", "other":
		return true
	}
	return false
}
