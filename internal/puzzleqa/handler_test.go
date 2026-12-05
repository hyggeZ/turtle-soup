package puzzleqa

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"turtle-soup/internal/account"
)

const goodDraft = `{"title":"车站钟声","surface":"雨停后，车站依旧安静。","answer":"守门人让坏掉的钟走起来。","genre":"本格","difficulty":2,"horror":0}`

type reviewerFunc func(context.Context, Draft) (Report, error)

func (f reviewerFunc) Review(ctx context.Context, draft Draft) (Report, error) {
	return f(ctx, draft)
}

type qaSessionStore struct {
	account.Store
	user account.User
}

func (s qaSessionStore) FindSessionUser(context.Context, []byte) (account.User, error) {
	return s.user, nil
}

func qaRouter(handler *Handler) *gin.Engine {
	router := gin.New()
	handler.Register(router)
	return router
}

func postDraft(router *gin.Engine, body string, cookie bool, id int64) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/soups/qa", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Test-Account", strconv.FormatInt(id, 10))
	if cookie {
		req.AddCookie(&http.Cookie{Name: "turtle_session", Value: base64.RawURLEncoding.EncodeToString(make([]byte, 32))})
	}
	res := httptest.NewRecorder()
	router.ServeHTTP(res, req)
	return res
}

func TestQueuedReviewSharesModelCapacity(t *testing.T) {
	calls := 0
	h := newHandler(nil, reviewerFunc(func(context.Context, Draft) (Report, error) {
		calls++
		return Report{Verdict: "pass", Issues: []Issue{}}, nil
	}), nil)
	for range maxConcurrent {
		h.running <- struct{}{}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := h.QueueReviewer().Review(ctx, Draft{}); !errors.Is(err, context.Canceled) || calls != 0 {
		t.Fatalf("并发已满时排队任务不应调用模型: calls=%d err=%v", calls, err)
	}
	<-h.running
	if _, err := h.QueueReviewer().Review(context.Background(), Draft{}); err != nil || calls != 1 || len(h.running) != maxConcurrent-1 {
		t.Fatalf("空闲名额应归还: calls=%d running=%d err=%v", calls, len(h.running), err)
	}
}

func TestReviewDraft(t *testing.T) {
	auth := account.NewHandler(qaSessionStore{user: account.User{ID: 12}}, false)
	want := Report{Verdict: "revise", Issues: []Issue{{
		Code: "insufficient_clues", Severity: "warning", Detail: "缺少可以逐步发现的线索", Suggestion: "补充一个与题目场景有关的细节",
	}}}
	var seen []Draft
	router := qaRouter(newHandler(auth.CurrentUser, reviewerFunc(func(ctx context.Context, draft Draft) (Report, error) {
		seen = append(seen, draft)
		deadline, ok := ctx.Deadline()
		if remaining := time.Until(deadline); !ok || remaining <= 0 || remaining > reviewTimeout {
			t.Errorf("调用期限不符合约定: %v %t", remaining, ok)
		}
		return want, nil
	}), nil))
	truth := strings.TrimSuffix(goodDraft, "}") + `,"truth":{"facts":[{"text":" 有人修好了一座钟 ","required":true}],"alternatives":[" 钟重新报时 "]}}`
	for _, test := range []struct {
		name   string
		body   string
		cookie bool
		status int
	}{
		{"需登录", goodDraft, false, http.StatusUnauthorized},
		{"只接受草稿字段", strings.TrimSuffix(goodDraft, "}") + `,"soupId":12}`, true, http.StatusBadRequest},
		{"不接受额外 JSON", goodDraft + " {}", true, http.StatusBadRequest},
		{"不接受超大正文", goodDraft + strings.Repeat(" ", draftBytes), true, http.StatusBadRequest},
		{"拒绝无通关必需事实", strings.Replace(truth, "true", "false", 1), true, http.StatusBadRequest},
		{"接受无事实旧稿", goodDraft, true, http.StatusOK},
		{"接受并整理有事实的草稿", truth, true, http.StatusOK},
	} {
		t.Run(test.name, func(t *testing.T) {
			res := postDraft(router, test.body, test.cookie, 0)
			if res.Code != test.status || res.Header().Get("Cache-Control") != "private, no-store" {
				t.Fatalf("状态、缓存策略有误: %d %s", res.Code, res.Header().Get("Cache-Control"))
			}
			if strings.Contains(res.Body.String(), "守门人让坏掉的钟走起来") {
				t.Fatal("响应中含有草稿的汤底原文")
			}
			if test.status == http.StatusOK {
				var got Report
				if err := json.Unmarshal(res.Body.Bytes(), &got); err != nil || got.Verdict != want.Verdict || len(got.Issues) != 1 || got.Issues[0] != want.Issues[0] {
					t.Fatalf("审题报告错误: %+v %v", got, err)
				}
			}
		})
	}
	if len(seen) != 2 || seen[0].Truth != nil || seen[1].Truth == nil ||
		seen[1].Truth.Facts[0].Text != "有人修好了一座钟" || seen[1].Truth.Alternatives[0] != "钟重新报时" {
		t.Fatalf("模型接收的草稿错误: %+v", seen)
	}
}

func testCurrent(c *gin.Context) (account.User, error) {
	id, err := strconv.ParseInt(c.GetHeader("X-Test-Account"), 10, 64)
	return account.User{ID: id}, err
}

func TestReviewDailyQuotaPrecedesModel(t *testing.T) {
	for _, test := range []struct {
		name   string
		err    error
		status int
	}{
		{"剩余额度", nil, http.StatusOK},
		{"今日已满", errDailyQuota, http.StatusTooManyRequests},
		{"读写故障", errors.New("private database error"), http.StatusServiceUnavailable},
	} {
		t.Run(test.name, func(t *testing.T) {
			calls, charges := 0, 0
			reviewer := reviewerFunc(func(context.Context, Draft) (Report, error) {
				if charges != 1 {
					t.Error("未占用额度就调用了模型")
				}
				calls++
				return Report{Verdict: "pass", Issues: []Issue{}}, nil
			})
			router := qaRouter(newHandler(testCurrent, reviewer, func(ctx context.Context, user int64) error {
				charges++
				deadline, ok := ctx.Deadline()
				if user != 9 || !ok || time.Until(deadline) > 2*time.Second {
					t.Errorf("请求账号或期限错误: %d %s", user, deadline)
				}
				return test.err
			}))
			res := postDraft(router, goodDraft, false, 9)
			if res.Code != test.status || charges != 1 || (calls == 1) != (test.err == nil) || strings.Contains(res.Body.String(), "private database error") {
				t.Fatalf("状态、额度或调用不符合约定: %d %d %d", res.Code, charges, calls)
			}
		})
	}
}

func TestReviewProviderFailures(t *testing.T) {
	for _, test := range []struct {
		name   string
		report Report
		err    error
		status int
	}{
		{"隐藏供应商错误", Report{}, errors.New("provider failure has sensitive draft"), http.StatusServiceUnavailable},
		{"禁止未知判断", Report{Verdict: "unsure", Issues: []Issue{}}, nil, http.StatusBadGateway},
		{"拒绝缺失问题数组", Report{Verdict: "pass"}, nil, http.StatusBadGateway},
		{"修改意见不能缺省", Report{Verdict: "revise", Issues: []Issue{}}, nil, http.StatusBadGateway},
		{"成功报告", Report{Verdict: "pass", Issues: []Issue{}}, nil, http.StatusOK},
		{"不能通过有错误的报告", Report{Verdict: "pass", Issues: []Issue{
			{Code: "answer_gap", Severity: "error", Detail: "没有交代因果", Suggestion: "补充因果链"},
		}}, nil, http.StatusBadGateway},
		{"拒绝无限制的建议", Report{Verdict: "revise", Issues: []Issue{
			{Code: "other", Severity: "warning", Detail: "需要细化", Suggestion: strings.Repeat("字", maxIssueText+1)},
		}}, nil, http.StatusBadGateway},
	} {
		t.Run(test.name, func(t *testing.T) {
			router := qaRouter(newHandler(testCurrent, reviewerFunc(func(context.Context, Draft) (Report, error) {
				return test.report, test.err
			}), nil))
			res := postDraft(router, goodDraft, false, 1)
			if res.Code != test.status || strings.Contains(res.Body.String(), "sensitive draft") {
				t.Fatalf("状态或错误内容有误: %d %s", res.Code, res.Body)
			}
		})
	}
}

func TestReviewLimits(t *testing.T) {
	t.Run("账号和共享额度", func(t *testing.T) {
		calls := 0
		router := qaRouter(newHandler(testCurrent, reviewerFunc(func(context.Context, Draft) (Report, error) {
			calls++
			return Report{Verdict: "pass", Issues: []Issue{}}, nil
		}), nil))
		for range reviewLimit {
			if res := postDraft(router, goodDraft, false, 1); res.Code != http.StatusOK {
				t.Fatalf("账号额度内被拒绝: %d", res.Code)
			}
		}
		if res := postDraft(router, goodDraft, false, 1); res.Code != http.StatusTooManyRequests {
			t.Fatalf("超出账号额度未被拒绝: %d", res.Code)
		}
		for i := range globalLimit - reviewLimit {
			if res := postDraft(router, goodDraft, false, int64(i)+2); res.Code != http.StatusOK {
				t.Fatalf("共享额度内被拒绝: %d", res.Code)
			}
		}
		if res := postDraft(router, goodDraft, false, 1000); res.Code != http.StatusTooManyRequests || calls != globalLimit {
			t.Fatalf("共享额度未生效: 状态 %d 调用 %d", res.Code, calls)
		}
	})

	t.Run("并发上限与恢复", func(t *testing.T) {
		entered := make(chan struct{}, maxConcurrent+1)
		release := make(chan struct{})
		unblocked := false
		defer func() {
			if !unblocked {
				close(release)
			}
		}()
		router := qaRouter(newHandler(testCurrent, reviewerFunc(func(ctx context.Context, _ Draft) (Report, error) {
			entered <- struct{}{}
			select {
			case <-release:
				return Report{Verdict: "pass", Issues: []Issue{}}, nil
			case <-ctx.Done():
				return Report{}, ctx.Err()
			}
		}), nil))
		done := make(chan int, maxConcurrent)
		for i := range maxConcurrent {
			go func() { done <- postDraft(router, goodDraft, false, int64(i)+1).Code }()
		}
		for range maxConcurrent {
			select {
			case <-entered:
			case <-time.After(2 * time.Second):
				t.Fatal("等待发起模型调用超时")
			}
		}
		if res := postDraft(router, goodDraft, false, 1000); res.Code != http.StatusTooManyRequests {
			t.Fatalf("并发额度用完未拒绝请求: %d", res.Code)
		}
		close(release)
		unblocked = true
		for range maxConcurrent {
			select {
			case status := <-done:
				if status != http.StatusOK {
					t.Fatalf("已进入的请求未完成: %d", status)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("等待已进入的请求完成超时")
			}
		}
		if res := postDraft(router, goodDraft, false, 1000); res.Code != http.StatusOK {
			t.Fatalf("并发额度未恢复: %d", res.Code)
		}
	})
}
