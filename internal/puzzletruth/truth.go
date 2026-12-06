// Package puzzletruth 定义作者确认的事实与可以接受的等价还原。
package puzzletruth

import (
	"errors"
	"strings"
	"unicode/utf8"
)

type Fact struct {
	Text     string `json:"text"`
	Required bool   `json:"required"`
}

type Truth struct {
	Facts        []Fact   `json:"facts,omitempty"`
	Alternatives []string `json:"alternatives,omitempty"`
	Hints        []string `json:"hints,omitempty"`
}

// Normalize 检查草稿和已发布题共用的限制。完整为空时兼容旧题。
func (t *Truth) Normalize() error {
	if t == nil {
		return nil
	}
	if len(t.Facts) > 8 || len(t.Alternatives) > 4 {
		return errors.New("最多填写八条事实和四条等价还原")
	}
	required := false
	seen := make(map[string]bool, len(t.Facts))
	for i := range t.Facts {
		fact := &t.Facts[i]
		fact.Text = strings.TrimSpace(fact.Text)
		if fact.Text == "" || strings.ContainsRune(fact.Text, 0) || utf8.RuneCountInString(fact.Text) > 240 || seen[fact.Text] {
			return errors.New("事实须为 1 至 240 字，且不能重复")
		}
		seen[fact.Text] = true
		required = required || fact.Required
	}
	for i, text := range t.Alternatives {
		text = strings.TrimSpace(text)
		if text == "" || strings.ContainsRune(text, 0) || utf8.RuneCountInString(text) > 500 {
			return errors.New("每条等价还原须为 1 至 500 字")
		}
		t.Alternatives[i] = text
	}
	if !required && (len(t.Facts) > 0 || len(t.Alternatives) > 0) {
		return errors.New("请至少标记一条通关必需事实")
	}
	if len(t.Hints) > 3 {
		return errors.New("最多三档提示")
	}
	for i, hint := range t.Hints {
		hint = strings.TrimSpace(hint)
		if hint == "" || strings.ContainsRune(hint, 0) || utf8.RuneCountInString(hint) > 180 {
			return errors.New("每档提示须为 1 至 180 字，请按顺序填写")
		}
		t.Hints[i] = hint
	}
	return nil
}
