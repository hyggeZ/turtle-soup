package puzzleqa

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"turtle-soup/internal/aiexec"
	"turtle-soup/internal/puzzletruth"
)

const validReport = `{"verdict":"pass","issues":[]}`
const modelResponseBytes = aiexec.MaxResponseBytes

type message = aiexec.ChatMessage
type modelRequest = aiexec.ChatRequest

type fakeTransport func(*http.Request) (*http.Response, error)

func (f fakeTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func modelForTest(transport fakeTransport) *Qwen {
	return NewQwen(&aiexec.Provider{
		Key: "synthetic-test-key", Model: "qwen-plus", BaseURL: "https://qwen.example.test/compatible-mode/v1",
		Client: &http.Client{Transport: transport},
	})
}

func fakeResponse(status int, content string) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(content)), Header: make(http.Header)}
}

func choiceResponse(reason, content string) string {
	data, _ := json.Marshal(map[string]any{
		"choices": []any{map[string]any{"finish_reason": reason, "message": message{Role: "assistant", Content: content}}},
		"usage":   map[string]int{"completion_tokens": 20},
	})
	return string(data)
}

func TestReviewerDoesNotMutateHostProvider(t *testing.T) {
	client := &http.Client{}
	const base = "https://model.example.test/v1"
	shared := &aiexec.Provider{BaseURL: base, Key: "fixture", Model: "test", Client: client}
	for _, reviewer := range []*Qwen{NewQwen(shared), NewPlaytestQwen(shared)} {
		local, ok := reviewer.exec.(*aiexec.Provider)
		if !ok || local == shared || local.BaseURL != base+"/chat/completions" {
			t.Fatal("reviewer should normalize a private copy of the provider")
		}
		localClient := local.Client.(*http.Client)
		if localClient == client || localClient.CheckRedirect == nil || localClient.CheckRedirect(nil, nil) != http.ErrUseLastResponse {
			t.Fatal("reviewer must keep redirects disabled")
		}
	}
	if shared.BaseURL != base || shared.Client != client || client.CheckRedirect != nil {
		t.Fatal("reviewer changed the host provider")
	}
}

func TestQwenReview(t *testing.T) {
	var draft Draft
	if err := json.Unmarshal([]byte(goodDraft), &draft); err != nil {
		t.Fatal(err)
	}
	calls := 0
	model := modelForTest(fakeTransport(func(req *http.Request) (*http.Response, error) {
		calls++
		defer req.Body.Close()
		if req.Method != http.MethodPost || req.URL.String() != "https://qwen.example.test/compatible-mode/v1/chat/completions" ||
			req.Header.Get("Authorization") != "Bearer synthetic-test-key" || req.Header.Get("Content-Type") != "application/json" {
			t.Errorf("路由、方法或请求头错误: %s %s", req.Method, req.URL)
		}
		var got modelRequest
		if err := json.NewDecoder(req.Body).Decode(&got); err != nil || got.Model != "qwen-plus" ||
			got.MaxOutputTokens != maxReportTokens || got.EnableThinking || got.Temperature != 0 ||
			string(got.ResponseFormat) != `{"type":"json_object"}` || len(got.Messages) != 2 {
			t.Errorf("请求格式错误: %+v %v", got, err)
			return fakeResponse(http.StatusBadRequest, ""), nil
		}
		if got.Messages[0].Role != "system" || strings.Contains(got.Messages[0].Content, draft.Answer) ||
			got.Messages[1].Role != "user" {
			t.Fatal("审题提示和作者草稿未分别传递")
		}
		var input Draft
		if err := json.Unmarshal([]byte(got.Messages[1].Content), &input); err != nil || input != draft {
			t.Errorf("草稿数据不完整: %v", err)
		}
		return fakeResponse(http.StatusOK, choiceResponse("stop", validReport)), nil
	}))
	got, err := model.Review(context.Background(), draft)
	if err != nil || got.Verdict != "pass" || got.Issues == nil || len(got.Issues) != 0 || calls != 1 {
		t.Fatalf("模型调用或返回有误: %+v %v %d", got, err, calls)
	}
}

func TestQwenReviewDrillsAlternativeExplanations(t *testing.T) {
	draft := Draft{
		Title: "钟声与盒子", Surface: "午夜钟声响起后，锁着的盒子自己打开了。桌面很湿。",
		Answer: "冰块卡住了弹簧开关。冰融化后，开关弹回，盒子刚好在钟响时打开。", Genre: "本格", Difficulty: 3,
		Truth: &puzzletruth.Truth{
			Facts:        []puzzletruth.Fact{{Text: "冰化后弹簧开关复位", Required: true}},
			Alternatives: []string{"冰块融化后，不再卡住开关，盒子打开了。"},
		},
	}
	model := modelForTest(func(req *http.Request) (*http.Response, error) {
		defer req.Body.Close()
		var sent modelRequest
		if err := json.NewDecoder(req.Body).Decode(&sent); err != nil || len(sent.Messages) != 2 {
			t.Fatalf("审题请求格式错误: %v", err)
		}
		for _, requirement := range []string{"不同因果", "反例", "等价说法", "是或否"} {
			if !strings.Contains(sent.Messages[0].Content, requirement) {
				t.Errorf("审题提示遗漏: %s", requirement)
			}
		}
		var got Draft
		if err := json.Unmarshal([]byte(sent.Messages[1].Content), &got); err != nil || got.Truth == nil ||
			len(got.Truth.Alternatives) != 1 || got.Truth.Alternatives[0] != draft.Truth.Alternatives[0] {
			t.Fatalf("作者确认的等价表述未传给模型: %v", err)
		}
		return fakeResponse(http.StatusOK, choiceResponse("stop", `{"verdict":"revise","issues":[{
			"code":"insufficient_clues","severity":"warning","detail":"目前仍可能是定时装置开锁。",
			"suggestion":"试玩时问「开锁机构是否由定时器控制？」并补充可区分的线索。"
		}]}`)), nil
	})
	report, err := model.Review(context.Background(), draft)
	if err != nil || report.normalize() != nil || report.Verdict != "revise" || len(report.Issues) != 1 ||
		!strings.Contains(report.Issues[0].Suggestion, "定时器") {
		t.Fatalf("未接受可直接试玩的澄清问题: %+v %v", report, err)
	}
}

func TestQwenRejectsInvalidResponses(t *testing.T) {
	for _, test := range []struct {
		name    string
		status  int
		content string
		err     error
	}{
		{"供应商不可用", http.StatusServiceUnavailable, "", errUnavailable},
		{"无效外层 JSON", http.StatusOK, "{", ErrInvalidReport},
		{"输出截断", http.StatusOK, choiceResponse("length", validReport), ErrInvalidReport},
		{"多于一个候选", http.StatusOK, `{"choices":[{},{}]}`, ErrInvalidReport},
		{"额外报告字段", http.StatusOK, choiceResponse("stop", `{"verdict":"pass","issues":[],"draft":"私有内容"}`), ErrInvalidReport},
		{"额外报告对象", http.StatusOK, choiceResponse("stop", validReport+" {}"), ErrInvalidReport},
		{"模型报告超长", http.StatusOK, choiceResponse("stop", validReport+strings.Repeat(" ", reportBytes)), ErrInvalidReport},
		{"完整响应超长", http.StatusOK, choiceResponse("stop", validReport) + strings.Repeat(" ", modelResponseBytes), ErrInvalidReport},
	} {
		t.Run(test.name, func(t *testing.T) {
			calls := 0
			model := modelForTest(func(req *http.Request) (*http.Response, error) {
				defer req.Body.Close()
				calls++
				return fakeResponse(test.status, test.content), nil
			})
			if _, err := model.Review(context.Background(), Draft{}); !errors.Is(err, test.err) || calls != 1 {
				t.Fatalf("错误类型或调用次数有误: %v %d", err, calls)
			}
		})
	}
}

func TestQwenDoesNotRedirectDraft(t *testing.T) {
	calls := 0
	model := modelForTest(func(req *http.Request) (*http.Response, error) {
		defer req.Body.Close()
		calls++
		res := fakeResponse(http.StatusTemporaryRedirect, "")
		res.Header.Set("Location", "https://other.example.test/collect")
		return res, nil
	})
	if _, err := model.Review(context.Background(), Draft{}); !errors.Is(err, errUnavailable) || calls != 1 {
		t.Fatalf("跟随了重定向或返回错误不符: %d %v", calls, err)
	}
}

func TestQAEndpoint(t *testing.T) {
	for input, want := range map[string]string{
		"https://example.test/v1/":                 "https://example.test/v1/chat/completions",
		"https://example.test/v1/chat/completions": "https://example.test/v1/chat/completions",
		"http://[::1]:5555/v1":                     "http://[::1]:5555/v1/chat/completions",
		"http://example.test/v1":                   "",
		"https://user@example.test/v1":             "",
		"https://example.test/v1?query=1":          "",
	} {
		if got := aiexec.SecureEndpoint(input); got != want {
			t.Errorf("SecureEndpoint(%q) = %q, want %q", input, got, want)
		}
	}
}
