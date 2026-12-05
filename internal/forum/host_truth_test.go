package forum_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"turtle-soup/internal/account"
	"turtle-soup/internal/agent"
	"turtle-soup/internal/puzzletruth"
)

type hostHTTP func(*http.Request) (*http.Response, error)

func (call hostHTTP) Do(req *http.Request) (*http.Response, error) { return call(req) }

func TestAuthorTruthEditingAndSoloRevealGate(t *testing.T) {
	f := newDeletionFixture(t, nil, nil)
	ctx := context.Background()
	const answer = "钟楼停电，冰融化后露出了门锁钥匙"
	truth := puzzletruth.Truth{
		Facts: []puzzletruth.Fact{
			{Text: " 钟楼停电 ", Required: true},
			{Text: "冰融化露出门锁钥匙", Required: true},
		},
		Alternatives: []string{"冰化了才发现开门的钥匙"},
	}
	draft := soupEditInput("钟楼夜谜", 1)
	draft["answer"] = answer
	draft["truth"] = puzzletruth.Truth{Facts: []puzzletruth.Fact{{Text: "作者未标必需"}}}
	if res := f.call(http.MethodPost, "/api/soups", 0, draft); res.Code != http.StatusBadRequest {
		t.Fatalf("没有必需事实的依据被接受：%d %s", res.Code, res.Body)
	}
	draft["truth"] = truth
	created := f.call(http.MethodPost, "/api/soups", 0, draft)
	var result struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &result); err != nil || created.Code != http.StatusCreated || result.ID < 1 {
		t.Fatalf("发布带依据的题目失败：%d %s %v", created.Code, created.Body, err)
	}
	path := fmt.Sprintf("/api/soups/%d", result.ID)
	version := int64(1)
	checkAuthor := func() {
		t.Helper()
		res := f.call(http.MethodGet, path, 0, nil)
		var view struct {
			Version int64             `json:"version"`
			Truth   puzzletruth.Truth `json:"truth"`
		}
		err := json.Unmarshal(res.Body.Bytes(), &view)
		if err != nil || res.Code != http.StatusOK || res.Header().Get("Cache-Control") != "private, no-store" ||
			view.Version != version || len(view.Truth.Facts) != 2 || view.Truth.Facts[0].Text != "钟楼停电" {
			t.Fatalf("作者依据不正确：%d %s %v", res.Code, res.Body, err)
		}
	}
	checkAuthor()
	delete(draft, "truth")
	if updated := f.call(http.MethodPatch, path, 0, draft); updated.Code != http.StatusOK {
		t.Fatalf("旧客户端编辑失败：%d %s", updated.Code, updated.Body)
	}
	version++
	checkAuthor()
	for _, view := range []struct {
		path string
		user int
	}{{path, -1}, {path, 1}, {"/api/soups", 0}} {
		res := f.call(http.MethodGet, view.path, view.user, nil)
		if res.Code != http.StatusOK || strings.Contains(res.Body.String(), `"truth"`) || strings.Contains(res.Body.String(), answer) {
			t.Fatalf("公开接口暴露了依据或汤底：%d %s", res.Code, res.Body)
		}
	}

	var calls int
	model := &agent.Qwen{Key: "test", BaseURL: "https://example.test", Model: "mock",
		Client: hostHTTP(func(req *http.Request) (*http.Response, error) {
			calls++
			var body struct {
				Messages []struct{ Content string }
			}
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil || len(body.Messages) != 2 {
				t.Fatalf("无法解析模型请求：%v", err)
			}
			var payload struct {
				Soup  agent.Soup `json:"soup"`
				Input string     `json:"input"`
			}
			if err := json.Unmarshal([]byte(body.Messages[1].Content), &payload); err != nil || payload.Soup.Version != version {
				t.Fatalf("模型没有收到正确的版本快照：%v", err)
			}
			content := `{"result":"正确"}`
			verify := strings.Contains(body.Messages[0].Content, "独立核对")
			switch {
			case strings.Contains(payload.Input, "吗"):
				content = `{"result":"澄清"}`
			case verify && strings.Contains(payload.Input, "中断"):
				return &http.Response{StatusCode: 503, Body: io.NopCloser(strings.NewReader("故障"))}, nil
			case verify && strings.Contains(payload.Input, "冰化了"):
				content = `{"result":"正确","matches":[{"fact":1,"span":"钟楼停电"},{"fact":2,"span":"冰化了才露出开门钥匙"}]}`
			case verify:
				content = `{"result":"正确","matches":[{"fact":1,"span":"钟楼停电"}]}`
			}
			encoded, _ := json.Marshal(content)
			envelope := `{"choices":[{"finish_reason":"stop","message":{"content":` + string(encoded) + `}}]}`
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(envelope))}, nil
		})}
	auth := account.NewHandler(account.NewPGStore(f.db), false)
	agent.NewHandler(agent.NewStore(f.db), auth, model).Register(f.router)
	started := f.call(http.MethodPost, "/api/ai/solo", 1, map[string]any{"soupId": result.ID})
	var game agent.Game
	if err := json.Unmarshal(started.Body.Bytes(), &game); err != nil || started.Code != http.StatusCreated || game.ID < 1 {
		t.Fatalf("不能开始单人局：%d %s", started.Code, started.Body)
	}
	gamePath := fmt.Sprintf("/api/ai/solo/%d", game.ID)
	action := func(kind, body, op string) *httptest.ResponseRecorder {
		return f.call(http.MethodPost, gamePath+"/actions", 1, map[string]string{"type": kind, "body": body, "operationId": op})
	}
	checkActive := func(events int) {
		t.Helper()
		res := f.call(http.MethodGet, gamePath, 1, nil)
		var snapshot agent.Game
		err := json.Unmarshal(res.Body.Bytes(), &snapshot)
		if err != nil || res.Code != http.StatusOK || snapshot.Status != "active" || snapshot.Answer != "" ||
			len(snapshot.Events) != events || strings.Contains(res.Body.String(), `"truth"`) {
			t.Fatalf("对局不应提前结束或公开私有字段：%d %s %v", res.Code, res.Body, err)
		}
	}

	if res := action("question", "钟楼停电了吗而且他在场吗", "test_clarify_01"); res.Code != 422 || !strings.Contains(res.Body.String(), "AI_CLARIFY") {
		t.Fatalf("澄清未返回可重写提示：%+v", res)
	}
	checkActive(0)
	if res := action("restore", "钟楼停电，其他原因不明", "test_restore_01"); res.Code != 200 || !strings.Contains(res.Body.String(), "不完整") {
		t.Fatalf("首判正确但复核缺因果时未拦截：%+v", res)
	}
	checkActive(1)
	if res := action("restore", "钟楼停电，模型响应中断", "test_restore_02"); res.Code != 503 {
		t.Fatalf("复核失败未返回可重试状态：%+v", res)
	}
	checkActive(1)
	quotaFor := func(want int) {
		t.Helper()
		if _, err := f.db.Exec(ctx, `UPDATE ai_daily_usage SET calls=$2 WHERE user_id=$1 AND usage_day=CURRENT_DATE`, f.users[1], want); err != nil {
			t.Fatal(err)
		}
	}
	quotaFor(119)
	if res := action("restore", "钟楼停电，额度测试", "test_restore_quota"); res.Code != 429 || calls != 6 {
		t.Fatalf("复核不应在额度耗尽后调用模型：%d，调用数 %d", res.Code, calls)
	}
	checkActive(1)
	quotaFor(6)
	if res := action("restore", "钟楼停电，冰化了才露出开门钥匙", "test_restore_03"); res.Code != 200 || !strings.Contains(res.Body.String(), answer) {
		t.Fatalf("有效等价答案未完成对局：%+v", res)
	}
	if res := action("restore", "钟楼停电，冰化了才露出开门钥匙", "test_restore_03"); res.Code != 200 ||
		!strings.Contains(res.Body.String(), `"duplicate":true`) || calls != 8 {
		t.Fatalf("完成重放再次调用模型或丢失结果：%+v，调用数 %d", res, calls)
	}
	var verified, revealed bool
	var evidence string
	var quota, global, clarifications int
	err := f.db.QueryRow(ctx, `SELECT verified,evidence::text,
		EXISTS(SELECT 1 FROM soup_reveals WHERE soup_id=$2 AND user_id=$3),
		(SELECT calls FROM ai_daily_usage WHERE user_id=$3 AND usage_day=CURRENT_DATE),
		(SELECT calls FROM ai_global_usage WHERE usage_day=CURRENT_DATE),
		(SELECT count(*) FROM ai_attempts WHERE game_id=$1 AND error_kind='clarification')
		FROM ai_events WHERE game_id=$1 AND operation_id='test_restore_03'`, game.ID, result.ID, f.users[1]).
		Scan(&verified, &evidence, &revealed, &quota, &global, &clarifications)
	if err != nil || !verified || !revealed || evidence != "[1, 2]" || quota != 8 || global != 8 || clarifications != 1 {
		t.Fatalf("复核、揭底或额度记录不符：已核对=%t 依据=%s 揭底=%t 个人=%d 全局=%d 澄清=%d 错误=%v",
			verified, evidence, revealed, quota, global, clarifications, err)
	}
	draft["version"], draft["truth"] = version, puzzletruth.Truth{}
	if cleared := f.call(http.MethodPatch, path, 0, draft); cleared.Code != 200 || !strings.Contains(cleared.Body.String(), `"truth":{}`) {
		t.Fatalf("作者无法清空答案依据：%d %s", cleared.Code, cleared.Body)
	}
}
