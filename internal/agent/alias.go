package agent

import "strings"

// 对明确的代号约定只核对描述在题里是否成立。对局仍保存玩家原话，供后续查找代号。
func questionForModel(input string) string {
	quotes := contextQuotesIn(input)
	if len(quotes) != 1 {
		return input
	}
	quote := quotes[0]
	tail := strings.Trim(input[quote.end:], " \t，,。？?!！")
	if !oneOf(tail, "", "吗", "可以吗", "行吗", "好吗", "吧") {
		return input
	}
	description := aliasDescription(strings.TrimSpace(input[:quote.start]))
	description = strings.Trim(description, " \t，,：:")
	if description == "" || strings.ContainsAny(description, "？?！!；;\n") {
		return input
	}
	return "题目里是否有符合这个描述的对象：" + description + "？"
}

func aliasDescription(text string) string {
	for _, suffix := range []string{"我们就叫它", "我们就叫", "我们叫它", "我们叫", "简称为", "简称"} {
		if description, ok := strings.CutSuffix(text, suffix); ok {
			return description
		}
	}
	// “把……叫……”和“能把……称为……”也用于玩家约定代号。
	for _, prefix := range []string{"能把", "可以把", "能将", "可以将", "把"} {
		rest, ok := strings.CutPrefix(text, prefix)
		if !ok {
			continue
		}
		for _, suffix := range []string{"叫", "叫作", "叫做", "称为", "命名为"} {
			if description, ok := strings.CutSuffix(rest, suffix); ok {
				return description
			}
		}
		return ""
	}
	return ""
}
