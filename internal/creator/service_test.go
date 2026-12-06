package creator

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"turtle-soup/internal/harness"
	"turtle-soup/internal/puzzleqa"
)

type fixtureModel func([]harness.Message, []harness.Definition) (harness.Reply, error)

func (fixtureModel) Ready() bool { return true }
func (m fixtureModel) Next(_ context.Context, messages []harness.Message, tools []harness.Definition) (harness.Reply, error) {
	return m(messages, tools)
}

type fixtureCatalog []Reference

func (f fixtureCatalog) PublicReferences(context.Context) ([]Reference, error) { return f, nil }

func requested(id, name, args string) harness.Reply {
	call := harness.Call{ID: id, Type: "function"}
	call.Function.Name, call.Function.Arguments = name, args
	return harness.Reply{Message: harness.Message{ToolCalls: []harness.Call{call}}}
}

func TestCreatorChecksToolAccessAndCitationProvenance(t *testing.T) {
	catalog := fixtureCatalog{{ID: 4, Title: "深夜列车", Surface: "最后一班列车空着。"}}
	model := fixtureModel(func(messages []harness.Message, tools []harness.Definition) (harness.Reply, error) {
		if len(tools) != 1 || tools[0].Name != "search_public" {
			t.Fatalf("参考技能工具范围：%+v", tools)
		}
		for _, message := range messages {
			if strings.Contains(message.Content, "SECRET_ANSWER") {
				t.Fatal("参考任务向模型发送了私有草稿")
			}
		}
		switch len(messages) {
		case 2:
			return requested("illegal", "read_draft", "{}"), nil
		case 4:
			if !strings.Contains(messages[3].Content, `"error"`) {
				t.Fatal("未注册工具应失败")
			}
			return requested("search", "search_public", `{"query":"列车"}`), nil
		case 6:
			if !strings.Contains(messages[5].Content, "深夜列车") || messages[5].ToolCallID != "search" {
				t.Fatal("缺少可追溯的工具结果")
			}
			return harness.Reply{Message: harness.Message{Content: `{"advice":"可参考列车题","referenceIds":[4]}`}}, nil
		}
		t.Fatal("不应再请求模型")
		return harness.Reply{}, nil
	})
	var events []harness.Event
	input := Input{Task: "找列车题", Skill: "reference", Draft: puzzleqa.Draft{Answer: "SECRET_ANSWER"}}
	service := Service{Model: model, Search: Search{Catalog: catalog}}
	result, err := service.Run(t.Context(), input, func(event harness.Event) { events = append(events, event) })
	if err != nil || len(result.References) != 1 || result.References[0].Title != "深夜列车" || len(events) != 5 ||
		events[1].Status != "failed" || events[3].Name != "search_public" {
		t.Fatalf("输出 %+v，轨迹 %+v，错误 %v", result, events, err)
	}
	service.Model = fixtureModel(func([]harness.Message, []harness.Definition) (harness.Reply, error) {
		return harness.Reply{Message: harness.Message{Content: `{"advice":"这是参考","referenceIds":[4]}`}}, nil
	})
	if _, err = service.Run(t.Context(), input, func(harness.Event) {}); !errors.Is(err, harness.ErrProtocol) {
		t.Fatalf("编造引用应被拒绝：%v", err)
	}
}

func TestMCPPublicCatalog(t *testing.T) {
	in := strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}
{"jsonrpc":"2.0","method":"notifications/initialized"}
{"jsonrpc":"2.0","id":2,"method":"tools/list"}
{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"search_public","arguments":{"query":"怀表"}}}
{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"read_draft","arguments":{}}}
`)
	var out bytes.Buffer
	err := ServeMCP(t.Context(), in, &out, Search{Catalog: fixtureCatalog{{ID: 7, Title: "怀表", Surface: "公开汤面"}}})
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 4 {
		t.Fatalf("协议返回了 %d 行", len(lines))
	}
	for _, line := range lines {
		if !json.Valid([]byte(line)) {
			t.Fatal("标准输出含非 JSON 内容")
		}
	}
	if !strings.Contains(lines[1], `"name":"search_public"`) || !strings.Contains(lines[2], "公开汤面") || !strings.Contains(lines[3], "-32602") {
		t.Fatalf("工具目录、查询与拒绝结果不符：%s", &out)
	}
}

type fixtureEmbedding func([]string) ([][]float64, error)

func (f fixtureEmbedding) Embed(_ context.Context, inputs []string) ([][]float64, error) {
	return f(inputs)
}

func TestReferenceRankingAndEmbeddingFallback(t *testing.T) {
	search := Search{Catalog: fixtureCatalog{{ID: 1, Title: "机械钟", Surface: "正午停摆"}, {ID: 2, Title: "计时器", Surface: "每到十二点自动断电"}},
		Embedding: fixtureEmbedding(func(inputs []string) ([][]float64, error) {
			if len(inputs) != 3 || inputs[0] != "机械钟" {
				t.Fatalf("unexpected embedding inputs %v", inputs)
			}
			return [][]float64{{1, 0}, {0, 1}, {1, 0}}, nil
		})}
	baseline, err := search.Find(t.Context(), "机械钟", false)
	if err != nil || len(baseline.References) != 1 || baseline.References[0].ID != 1 {
		t.Fatalf("keyword: %+v %v", baseline, err)
	}
	candidate, err := search.Find(t.Context(), "机械钟", true)
	if err != nil || candidate.Mode != "semantic_rerank" || len(candidate.References) != 2 || candidate.References[0].ID != 2 {
		t.Fatalf("semantic: %+v %v", candidate, err)
	}
	search.Embedding = fixtureEmbedding(func([]string) ([][]float64, error) { return nil, errors.New("offline") })
	fallback, err := search.Find(t.Context(), "机械钟", true)
	if err != nil || fallback.Mode != "keyword_fallback" || len(fallback.References) != 1 || fallback.References[0].ID != 1 {
		t.Fatalf("fallback: %+v %v", fallback, err)
	}
}
