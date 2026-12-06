package puzzleqa

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
	"turtle-soup/internal/account"
	"turtle-soup/internal/observability"
	"turtle-soup/internal/ratelimit"
	"turtle-soup/internal/telemetry"
)

const (
	draftBytes    = 64 << 10
	reviewLimit   = 4
	globalLimit   = 30
	reviewWindow  = time.Minute
	maxConcurrent = 3
	reviewTimeout = 12 * time.Second
)

type Handler struct {
	current  func(*gin.Context) (account.User, error)
	reviewer Reviewer
	limit    *ratelimit.Window
	running  chan struct{}
	charge   func(context.Context, int64) error
	jobs     *Jobs
	wake     func()
}

func NewHandler(auth *account.Handler, reviewer Reviewer, db *pgxpool.Pool) *Handler {
	return newHandler(auth.CurrentUser, reviewer, func(ctx context.Context, user int64) error {
		return chargeDaily(ctx, db, user)
	})
}

func newHandler(current func(*gin.Context) (account.User, error), reviewer Reviewer, charge func(context.Context, int64) error) *Handler {
	if charge == nil {
		charge = func(context.Context, int64) error { return nil }
	}
	return &Handler{current: current, reviewer: reviewer, limit: ratelimit.New(4096), running: make(chan struct{}, maxConcurrent), charge: charge}
}

func (h *Handler) Register(router *gin.Engine) { router.POST("/api/soups/qa", h.review) }

// QueueReviewer 让异步任务与同步请求共享模型并发名额。
func (h *Handler) QueueReviewer() Reviewer {
	return queueReviewer{reviewer: h.reviewer, slots: h.running}
}

type queueReviewer struct {
	reviewer Reviewer
	slots    chan struct{}
}

func (r queueReviewer) Review(ctx context.Context, draft Draft) (Report, error) {
	start := time.Now()
	select {
	case r.slots <- struct{}{}:
		defer func() { <-r.slots }()
	case <-ctx.Done():
		observability.RecordPhase(ctx, "ai.qa.slot", start, time.Now(), true)
		return Report{}, ctx.Err()
	}
	err := ctx.Err()
	observability.RecordPhase(ctx, "ai.qa.slot", start, time.Now(), err != nil)
	if err != nil {
		return Report{}, err
	}
	return r.reviewer.Review(ctx, draft)
}

func (h *Handler) review(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	user, ok := h.owner(c)
	if !ok {
		return
	}
	draft, err := readDraft(c)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if model, ok := h.reviewer.(*Qwen); ok && !model.ready() {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "审题服务暂不可用，请稍后再试"})
		return
	}
	if h.jobs != nil && prefersAsync(c.GetHeader("Prefer")) {
		h.enqueue(c, user, draft)
		return
	}
	// 并发名额用尽时直接返回，限额检查通过后才会请求模型。
	select {
	case h.running <- struct{}{}:
		defer func() { <-h.running }()
	default:
		c.JSON(http.StatusTooManyRequests, gin.H{"error": "审题请求较多，请稍后再试"})
		return
	}
	if !h.allowReview(user) {
		c.JSON(http.StatusTooManyRequests, gin.H{"error": "审题请求较多，请稍后再试"})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), reviewTimeout)
	defer cancel()
	quotaCtx, stop := context.WithTimeout(ctx, 2*time.Second)
	quotaCtx, endQuota := telemetry.StartStage(quotaCtx, "ai.qa.quota")
	err = h.charge(quotaCtx, user)
	endQuota(err)
	stop()
	if errors.Is(err, errDailyQuota) {
		c.JSON(http.StatusTooManyRequests, gin.H{"error": "今日审题次数已达上限，请明天再试"})
		return
	}
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "审题服务暂不可用，请稍后再试"})
		return
	}
	ctx, end := telemetry.StartStage(ctx, "ai.qa")
	report, err := ReviewDraft(ctx, h.reviewer, draft)
	end(err)
	if errors.Is(err, ErrInvalidReport) {
		c.JSON(http.StatusBadGateway, gin.H{"error": "审题结果不符合格式，请重试"})
		return
	}
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "审题服务暂不可用，请稍后再试"})
		return
	}
	c.JSON(http.StatusOK, report)
}

func (h *Handler) owner(c *gin.Context) (int64, bool) {
	user, err := h.current(c)
	if errors.Is(err, account.ErrNotFound) {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "请先登录"})
		return 0, false
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "读取登录状态失败"})
		return 0, false
	}
	return user.ID, true
}

func (h *Handler) allowReview(user int64) bool {
	return h.limit.Allow(time.Now,
		ratelimit.Rule{Key: "account:" + strconv.FormatInt(user, 10), Max: reviewLimit, Window: reviewWindow},
		ratelimit.Rule{Key: "global", Max: globalLimit, Window: reviewWindow},
	)
}

func readDraft(c *gin.Context) (Draft, error) {
	body := http.MaxBytesReader(c.Writer, c.Request.Body, draftBytes)
	defer body.Close()
	var draft Draft
	reader := json.NewDecoder(body)
	reader.DisallowUnknownFields()
	if reader.Decode(&draft) != nil || reader.Decode(new(any)) != io.EOF {
		return Draft{}, errors.New("请按草稿格式提交审题内容")
	}
	if err := draft.normalize(); err != nil {
		return Draft{}, err
	}
	return draft, nil
}
