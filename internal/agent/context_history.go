package agent

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

const (
	contextHistoryTurns  = 100
	contextEvidenceTurns = 6
	contextEvidenceBytes = 1024
)

var contextQuotes = regexp.MustCompile(`“([^”]{2,20})”|「([^」]{2,20})」|‘([^’]{2,20})’|"([^"]{2,20})"`)

// ContextStrategy 用于离线评测不同历史输入，线上主持使用 ContextRetrieved。
type ContextStrategy string

const (
	ContextRetrieved ContextStrategy = "retrieved"
	ContextRecent    ContextStrategy = "recent24"
	ContextFull      ContextStrategy = "full"
)

// EncodeHistoryForEvaluation 复用线上选择规则，并提供受整局轮数限制的原文对照。
// 完整原文仅用于显式离线评测，用量与其他两组分别报告。
func EncodeHistoryForEvaluation(history []Exchange, input string, strategy ContextStrategy) (json.RawMessage, bool, error) {
	switch strategy {
	case "", ContextRetrieved:
		return contextHistory(history, input)
	case ContextRecent:
		data, err := encodeHistory(history)
		return data, false, err
	case ContextFull:
		data, err := json.Marshal(history[max(0, len(history)-contextHistoryTurns):])
		return data, false, err
	default:
		return nil, false, fmt.Errorf("未知历史策略: %q", strategy)
	}
}

type contextQuote struct {
	label      string
	start, end int
}

func contextQuotesIn(text string) []contextQuote {
	if !strings.ContainsAny(text, `“「‘"`) {
		return nil
	}
	var quotes []contextQuote
	for _, match := range contextQuotes.FindAllStringSubmatchIndex(text, -1) {
		for i := 2; i < len(match); i += 2 {
			if match[i] >= 0 {
				quotes = append(quotes, contextQuote{text[match[i]:match[i+1]], match[0], match[1]})
				break
			}
		}
	}
	return quotes
}

// 补入同局较早的原始问答。先确定实际近期边界，再按需预留证据占用的空间。
func contextHistory(history []Exchange, input string) (json.RawMessage, bool, error) {
	history = history[max(0, len(history)-contextHistoryTurns):]
	recent, start, err := encodeHistoryTail(history, historyTurns, historyBytes)
	if err != nil || start == 0 {
		return recent, false, err
	}
	aliases := contextAliases(history, input)
	older, err := pickContextEvidence(history[:start], input, aliases, contextEvidenceBytes)
	if err != nil || len(older) <= 2 {
		return recent, false, err
	}
	if len(older)+len(recent)-1 > historyBytes {
		reserved, boundary, err := encodeHistoryTail(history, historyTurns, historyBytes-len(older)+1)
		if err != nil || len(reserved) <= 2 {
			return recent, false, err
		}
		older, err = pickContextEvidence(history[:boundary], input, aliases, len(older))
		if err != nil || len(older) <= 2 {
			return recent, false, err
		}
		recent = reserved
	}
	if len(recent) <= 2 {
		return older, true, nil
	}
	combined := make(json.RawMessage, 0, len(older)+len(recent)-1)
	combined = append(combined, older[:len(older)-1]...)
	combined = append(combined, ',')
	combined = append(combined, recent[1:]...)
	return combined, true, nil
}

// 省略引号时只识别已确认过定义的代号。显式改名后跳过旧定义及其引用。
func contextAliases(history []Exchange, input string) map[string]int {
	aliases := make(map[string]int)
	inputQuotes := contextQuotesIn(input)
	for _, quote := range inputQuotes {
		aliases[quote.label] = 0
	}
	for i, item := range history {
		if item.Answer != "是" {
			continue
		}
		for _, quote := range contextQuotesIn(item.Question) {
			if !definesContextAlias(item.Question, quote) {
				continue
			}
			from, known := aliases[quote.label]
			if !known && !hasUnquotedAlias(input, inputQuotes, quote.label) {
				continue
			}
			if strings.Contains(item.Question, "改名") || strings.Contains(item.Question, "改成") ||
				strings.Contains(item.Question, "旧定义作废") || strings.Contains(item.Question, "重新命名") {
				from = i
			}
			aliases[quote.label] = from
		}
	}
	return aliases
}

func definesContextAlias(question string, quote contextQuote) bool {
	before := strings.TrimRight(question[:quote.start], " \t：:")
	after := strings.TrimLeft(question[quote.end:], " \t：:，,")
	for _, prefix := range []string{"叫", "叫它", "叫作", "叫做", "称为", "简称", "简称为", "名为", "命名为", "代号是"} {
		if strings.HasSuffix(before, prefix) {
			return true
		}
	}
	for _, suffix := range []string{"指", "表示", "代表", "就是", "改成", "叫作", "叫做"} {
		if strings.HasPrefix(after, suffix) {
			return true
		}
	}
	return false
}

func hasUnquotedAlias(input string, quotes []contextQuote, label string) bool {
	start := 0
	for _, quote := range quotes {
		if containsContextLiteral(input[start:quote.start], label) {
			return true
		}
		start = quote.end
	}
	return containsContextLiteral(input[start:], label)
}

// ASCII 代号要求词边界，避免把 A1 匹配到 A10。连续的中文使用字面匹配。
func containsContextLiteral(text, phrase string) bool {
	for at := strings.Index(text, phrase); at >= 0; at = strings.Index(text, phrase) {
		end := at + len(phrase)
		left := at == 0 || !contextASCIIWord(phrase[0]) || !contextASCIIWord(text[at-1])
		right := end == len(text) || !contextASCIIWord(phrase[len(phrase)-1]) || !contextASCIIWord(text[end])
		if left && right {
			return true
		}
		text = text[at+1:]
	}
	return false
}

func contextASCIIWord(ch byte) bool {
	return ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || ch == '_'
}

func contextLiteralQuestion(text string) string {
	return strings.TrimRight(strings.TrimSpace(text), "？?。.!！")
}

// 先选择最近的相关旧问答，跳过单条超限的记录，编码前恢复真实提问顺序。
func pickContextEvidence(history []Exchange, input string, aliases map[string]int, budget int) (json.RawMessage, error) {
	literal := contextLiteralQuestion(input)
	if utf8.RuneCountInString(literal) < 4 {
		literal = ""
	}
	if literal == "" && len(aliases) == 0 {
		return nil, nil
	}
	parts := make([]json.RawMessage, 0, contextEvidenceTurns)
	size := 2
	for i := len(history) - 1; i >= 0 && len(parts) < contextEvidenceTurns; i-- {
		if !matchesContextEvidence(history[i].Question, literal, aliases, i) {
			continue
		}
		item, err := json.Marshal(history[i])
		if err != nil {
			return nil, err
		}
		cost := len(item)
		if len(parts) > 0 {
			cost++
		}
		if size+cost > budget {
			continue
		}
		parts = append(parts, item)
		size += cost
	}
	slices.Reverse(parts)
	return json.Marshal(parts)
}

func matchesContextEvidence(question, literal string, aliases map[string]int, at int) bool {
	if literal != "" && contextLiteralQuestion(question) == literal {
		for label, from := range aliases {
			if at < from && containsContextLiteral(question, label) {
				return false
			}
		}
		return true
	}
	if len(aliases) == 0 {
		return false
	}
	quotes := contextQuotesIn(question)
	for _, quote := range quotes {
		if from, ok := aliases[quote.label]; ok && at >= from {
			return true
		}
	}
	for label, from := range aliases {
		if at >= from && utf8.RuneCountInString(label) >= 4 && hasUnquotedAlias(question, quotes, label) {
			return true
		}
	}
	return false
}
