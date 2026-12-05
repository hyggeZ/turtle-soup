package agent

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"turtle-soup/internal/puzzletruth"
)

func structuredReply(content string) *http.Response {
	data, _ := json.Marshal(content)
	return modelResponse(`{"choices":[{"finish_reason":"stop","message":{"content":` + string(data) + `}}],"usage":{"prompt_tokens":20,"completion_tokens":8}}`)
}

func TestVerifyRestoreChecksCurrentTextAndEveryRequiredFact(t *testing.T) {
	soup := Soup{Truth: &puzzletruth.Truth{Facts: []puzzletruth.Fact{
		{Text: "冰柜断电", Required: true}, {Text: "冰融化后释放钥匙", Required: true}, {Text: "旁观者在场"},
	}}}
	const input = "停电后冰柜失去电源，冰化了才露出钥匙。"
	for _, test := range []struct {
		name   string
		review string
		result string
		verify bool
	}{
		{"覆盖全部必需项", `{"result":"正确","matches":[{"fact":1,"span":"冰柜失去电源"},{"fact":2,"span":"冰化了才露出钥匙"}]}`, "正确", true},
		{"缺少关键项", `{"result":"正确","matches":[{"fact":1,"span":"冰柜失去电源"}]}`, "不完整", false},
		{"捏造玩家原话", `{"result":"正确","matches":[{"fact":1,"span":"冰柜失去电源"},{"fact":2,"span":"硬币掉下来了"}]}`, "不完整", false},
		{"重复使用同一摘录", `{"result":"正确","matches":[{"fact":1,"span":"冰柜失去电源"},{"fact":2,"span":"冰柜失去电源"}]}`, "不完整", false},
		{"引用未知编号", `{"result":"正确","matches":[{"fact":1,"span":"冰柜失去电源"},{"fact":2,"span":"冰化了才露出钥匙"},{"fact":99,"span":"露出钥匙"}]}`, "不完整", false},
		{"复核发现矛盾", `{"result":"错误"}`, "错误", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			calls, charged := 0, 0
			client := mockHTTP{respond: func(request *http.Request) *http.Response {
				calls++
				if calls == 1 {
					return structuredReply(`{"result":"正确"}`)
				}
				var data chatRequest
				if err := json.NewDecoder(request.Body).Decode(&data); err != nil {
					t.Fatal(err)
				}
				if len(data.Messages) != 2 || strings.Contains(data.Messages[1].Content, "旧回答") {
					t.Fatal("独立复核看到了历史或初判")
				}
				return structuredReply(test.review)
			}}
			model := &Qwen{Key: "test", BaseURL: "https://example.test", Model: "mock", Client: client}
			result, err := model.judgeRestore(context.Background(), soup, []Exchange{{Question: "旧回答", Answer: "是"}}, input, func(context.Context) error {
				charged++
				return nil
			})
			if err != nil || result.Result != test.result || result.verified != test.verify || calls != 2 || charged != 1 || result.PromptTokens != 40 {
				t.Fatalf("结果 %+v 调用 %d / 额度 %d 错误 %v", result, calls, charged, err)
			}
		})
	}
}

func TestQuestionRequiresGroundingAndCanClarify(t *testing.T) {
	soup := Soup{Answer: "冰融化之后钥匙掉出来", Truth: &puzzletruth.Truth{
		Facts: []puzzletruth.Fact{{Text: "冰融化", Required: true}},
	}}
	for _, test := range []struct {
		response string
		want     string
		err      error
	}{
		{`{"result":"是","evidence":[1]}`, "是", nil},
		{`{"result":"是","quote":"钥匙掉出来"}`, "是", nil},
		{`{"result":"否","evidence":[2]}`, "", ErrInvalidOutput},
		{`{"result":"否","quote":"钥匙被人拿走"}`, "", ErrInvalidOutput},
		{`{"result":"无关"}`, "无关", nil},
		{`{"result":"澄清"}`, "", ErrClarify},
	} {
		client := mockHTTP{respond: func(*http.Request) *http.Response { return structuredReply(test.response) }}
		model := &Qwen{Key: "test", BaseURL: "https://example.test", Model: "mock", Client: client}
		got, err := model.DecideQuestion(context.Background(), soup, nil, "他把冰化了并且他认识店主吗")
		if got.Result != test.want || !errors.Is(err, test.err) {
			t.Fatalf("%s 判定 %+v，错误 %v", test.response, got, err)
		}
	}
}
