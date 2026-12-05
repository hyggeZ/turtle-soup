package puzzleqa

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
	"turtle-soup/internal/account"
)

var queueDraft = Draft{Title: "测试问题", Surface: "夜里一扇门开了。", Answer: "房主收到提醒后开门。", Genre: "本格", Difficulty: 1}

func qaOwner(t *testing.T, ctx context.Context, db *pgxpool.Pool, name string) int64 {
	t.Helper()
	var owner int64
	if err := db.QueryRow(ctx, `INSERT INTO users(username,password_hash) VALUES($1,'test') RETURNING id`, name).Scan(&owner); err != nil {
		t.Fatal(err)
	}
	return owner
}

func TestAsyncReviewIsPrivateAndIdempotent(t *testing.T) {
	ctx, db := qaTestDB(t)
	owner := qaOwner(t, ctx, db, "qa_author")
	other := qaOwner(t, ctx, db, "qa_other")
	jobs := NewJobs(db)
	auth := func(c *gin.Context) (account.User, error) {
		id, err := strconv.ParseInt(c.GetHeader("test-user"), 10, 64)
		if err != nil {
			return account.User{}, account.ErrNotFound
		}
		return account.User{ID: id}, nil
	}
	reviewer := reviewerFunc(func(context.Context, Draft) (Report, error) {
		return Report{Verdict: "pass", Issues: []Issue{}}, nil
	})
	h := newHandler(auth, reviewer, func(ctx context.Context, id int64) error { return chargeDaily(ctx, db, id) })
	router := gin.New()
	h.Register(router)
	h.RegisterJobs(router, jobs, nil)
	call := func(method, path string, user int64, key string, draft Draft) *httptest.ResponseRecorder {
		t.Helper()
		var body io.Reader
		if method == http.MethodPost {
			data, _ := json.Marshal(draft)
			body = bytes.NewReader(data)
		}
		req := httptest.NewRequest(method, path, body)
		if user > 0 {
			req.Header.Set("test-user", strconv.FormatInt(user, 10))
		}
		if key != "" {
			req.Header.Set("Prefer", "return=minimal, respond-async")
			req.Header.Set("Idempotency-Key", key)
		}
		out := httptest.NewRecorder()
		router.ServeHTTP(out, req)
		return out
	}
	const submit = "/api/soups/qa"
	res := call(http.MethodPost, submit, owner, "same-job-key", queueDraft)
	if res.Code != http.StatusAccepted || res.Header().Get("Preference-Applied") != "respond-async" || res.Header().Get("Location") == "" {
		t.Fatalf("提交失败：%d %s", res.Code, res.Body.String())
	}
	path := res.Header().Get("Location")
	res = call(http.MethodPost, submit, owner, "same-job-key", queueDraft)
	if res.Code != http.StatusAccepted || res.Header().Get("Location") != path {
		t.Fatalf("重复提交没有复用任务：%d %s", res.Code, res.Body.String())
	}
	changed := queueDraft
	changed.Answer = "这次提供一份不同的谜底。"
	if res := call(http.MethodPost, submit, owner, "same-job-key", changed); res.Code != http.StatusConflict {
		t.Fatalf("同一编号的新内容应被拒绝：%d", res.Code)
	}
	if res := call(http.MethodGet, path, other, "", Draft{}); res.Code != http.StatusNotFound {
		t.Fatalf("其他作者不应查到任务：%d", res.Code)
	}
	if res := call(http.MethodGet, path, 0, "", Draft{}); res.Code != http.StatusUnauthorized {
		t.Fatalf("游客不应查到任务：%d", res.Code)
	}
	res = call(http.MethodGet, path, owner, "", Draft{})
	if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), `"status":"queued"`) || strings.Contains(res.Body.String(), queueDraft.Answer) {
		t.Fatalf("任务查询响应错误：%d %s", res.Code, res.Body.String())
	}
	if res := call(http.MethodPost, submit, owner, "", queueDraft); res.Code != http.StatusOK {
		t.Fatalf("未请求异步时应仍支持同步审题：%d", res.Code)
	}
	var charged int
	if err := db.QueryRow(ctx, `SELECT calls FROM ai_qa_daily_usage WHERE user_id=$1 AND usage_day=CURRENT_DATE`, owner).Scan(&charged); err != nil || charged != 2 {
		t.Fatalf("两种模式应共享日额度，重复和冲突不扣：%d %v", charged, err)
	}
}

func TestJobLeaseFencesRedeliveryAndClearsDraft(t *testing.T) {
	ctx, db := qaTestDB(t)
	owner := qaOwner(t, ctx, db, "qa_retry")
	jobs := NewJobs(db)
	job, err := jobs.Enqueue(ctx, owner, "retry-job-key", queueDraft, nil)
	if err != nil {
		t.Fatal(err)
	}
	due, err := jobs.Due(ctx, 10)
	if err != nil || len(due) != 1 || due[0] != job.ID {
		t.Fatalf("新任务未就绪：%v %v", due, err)
	}
	if err := jobs.MarkPublished(ctx, job.ID); err != nil {
		t.Fatal(err)
	}
	if due, err := jobs.Due(ctx, 10); err != nil || len(due) != 0 {
		t.Fatalf("收到投递确认后不应立刻补投：%v %v", due, err)
	}
	first, ok, err := jobs.Claim(ctx, job.ID)
	if err != nil || !ok || first.Attempt != 1 || first.Draft.Answer != queueDraft.Answer {
		t.Fatalf("初次领取失败：%v %v", ok, err)
	}
	if _, ok, err := jobs.Claim(ctx, job.ID); err != nil || ok {
		t.Fatalf("并发投递不应有第二个有效租约：%v %v", ok, err)
	}
	if _, err := db.Exec(ctx, `UPDATE qa_jobs SET lease_until=NOW()-INTERVAL '1 second',publish_at=NOW() WHERE id=$1`, job.ID); err != nil {
		t.Fatal(err)
	}
	if due, err := jobs.Due(ctx, 10); err != nil || len(due) != 1 || due[0] != job.ID {
		t.Fatalf("失效租约应可补投：%v %v", due, err)
	}
	second, ok, err := jobs.Claim(ctx, job.ID)
	if err != nil || !ok || second.Attempt != 2 {
		t.Fatalf("恢复领取失败：%v %v", ok, err)
	}
	report := Report{Verdict: "pass", Issues: []Issue{}}
	if written, err := jobs.Finish(ctx, first, report, nil); err != nil || written {
		t.Fatalf("旧租约不允许写入：%v %v", written, err)
	}
	if written, err := jobs.Finish(ctx, second, report, nil); err != nil || !written {
		t.Fatalf("当前租约保存失败：%v %v", written, err)
	}
	completed, err := jobs.Get(ctx, owner, job.ID)
	if err != nil || completed.Status != "succeeded" || completed.Report == nil || completed.Report.Verdict != "pass" {
		t.Fatalf("报告不可用：%+v %v", completed, err)
	}
	var cleared bool
	if err := db.QueryRow(ctx, `SELECT draft IS NULL FROM qa_jobs WHERE id=$1`, job.ID).Scan(&cleared); err != nil || !cleared {
		t.Fatalf("完成任务后草稿应清空：%v %v", cleared, err)
	}
	if _, ok, err := jobs.Claim(ctx, job.ID); err != nil || ok {
		t.Fatalf("终态重投不应再次调用模型：%v %v", ok, err)
	}
}

func TestJobRetryUsesSharedQuota(t *testing.T) {
	ctx, db := qaTestDB(t)
	owner := qaOwner(t, ctx, db, "qa_cap")
	jobs := NewJobs(db)
	job, err := jobs.Enqueue(ctx, owner, "quota-job-key", queueDraft, nil)
	if err != nil {
		t.Fatal(err)
	}
	claim, ok, err := jobs.Claim(ctx, job.ID)
	if err != nil || !ok {
		t.Fatalf("任务应当可执行：%v %v", ok, err)
	}
	if written, err := jobs.Finish(ctx, claim, Report{}, errors.New("外部服务暂不可用")); err != nil || !written {
		t.Fatalf("第一次失败应待重试：%v %v", written, err)
	}
	if _, ok, err := jobs.Claim(ctx, job.ID); err != nil || ok {
		t.Fatalf("退避期内不应被领取：%v %v", ok, err)
	}
	for range accountDailyLimit - 1 {
		if err := chargeDaily(ctx, db, owner); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(ctx, `UPDATE qa_jobs SET run_at=NOW() WHERE id=$1`, job.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := jobs.Claim(ctx, job.ID); err != nil || ok {
		t.Fatalf("用完同步额度后不应绕过额度执行重试：%v %v", ok, err)
	}
	result, err := jobs.Get(ctx, owner, job.ID)
	if err != nil || result.Status != "failed" || result.Error == "" {
		t.Fatalf("重试被拒绝后应进入终态：%+v %v", result, err)
	}
	var global int
	if err := db.QueryRow(ctx, `SELECT calls FROM ai_qa_daily_usage WHERE user_id=0 AND usage_day=CURRENT_DATE`).Scan(&global); err != nil || global != accountDailyLimit {
		t.Fatalf("重试额度检查失败不应扣全站额度：%d %v", global, err)
	}
}

func TestExpiredJobsRemovePrivateData(t *testing.T) {
	ctx, db := qaTestDB(t)
	owner := qaOwner(t, ctx, db, "qa_expiry")
	jobs := NewJobs(db)
	job, err := jobs.Enqueue(ctx, owner, "expiry-job-key", queueDraft, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `UPDATE qa_jobs SET run_before=NOW()-INTERVAL '1 second' WHERE id=$1`, job.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := jobs.Claim(ctx, job.ID); err != nil || ok {
		t.Fatalf("过期任务不应再执行：%v %v", ok, err)
	}
	view, err := jobs.Get(ctx, owner, job.ID)
	if err != nil || view.Status != "failed" || view.Error == "" {
		t.Fatalf("清理前也应显示任务过期：%+v %v", view, err)
	}
	if err := jobs.Cleanup(ctx); err != nil {
		t.Fatal(err)
	}
	var cleared bool
	if err := db.QueryRow(ctx, `SELECT draft IS NULL FROM qa_jobs WHERE id=$1`, job.ID).Scan(&cleared); err != nil || !cleared {
		t.Fatalf("过期任务应清除私有草稿：%v %v", cleared, err)
	}
	if _, err := db.Exec(ctx, `UPDATE qa_jobs SET expires_at=NOW()-INTERVAL '1 second' WHERE id=$1`, job.ID); err != nil {
		t.Fatal(err)
	}
	if err := jobs.Cleanup(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := jobs.Get(ctx, owner, job.ID); !errors.Is(err, errJobNotFound) {
		t.Fatalf("结果留存到期后应删除：%v", err)
	}
}
