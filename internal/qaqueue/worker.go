// Package qaqueue 用 RabbitMQ 投递审题任务；任务内容和状态由 PostgreSQL 持久化。
package qaqueue

import (
	"context"
	"errors"
	"log"
	"strconv"
	"time"

	"go.opentelemetry.io/otel/trace"

	"turtle-soup/internal/observability"
	"turtle-soup/internal/puzzleqa"
)

const (
	queueName     = "turtle-soup.qa.v1"
	workerCount   = 3
	batchLimit    = 32
	dbTimeout     = 2 * time.Second
	modelTimeout  = 12 * time.Second
	relayInterval = time.Second
)

// Store 在数据库中锁定、完成任务并修复没有确认投递的任务。
type Store interface {
	Due(context.Context, int) ([]int64, error)
	MarkPublished(context.Context, int64) error
	Claim(context.Context, int64) (puzzleqa.JobClaim, bool, error)
	Finish(context.Context, puzzleqa.JobClaim, puzzleqa.Report, error) (bool, error)
}

type worker struct {
	store    Store
	reviewer puzzleqa.Reviewer
	tracer   trace.Tracer
	observe  observability.PhaseSink
	wake     <-chan struct{}
}

// Start 启动后台投递与固定大小的消费池。Broker 暂不可用时保留数据库任务并重试连接。
func Start(parent context.Context, endpoint string, store Store, reviewer puzzleqa.Reviewer,
	tracer trace.Tracer, observe observability.PhaseSink, wake <-chan struct{},
) (stop func(), err error) {
	if err := validateEndpoint(endpoint); err != nil {
		return nil, err
	}
	if store == nil || reviewer == nil {
		return nil, errors.New("审题队列缺少任务存储或审题器")
	}
	ctx, cancel := context.WithCancel(parent)
	closed := make(chan struct{})
	w := worker{store: store, reviewer: reviewer, tracer: tracer, observe: observe, wake: wake}
	go func() {
		defer close(closed)
		w.run(ctx, endpoint)
	}()
	return func() {
		cancel()
		<-closed
	}, nil
}

func (w worker) run(ctx context.Context, endpoint string) {
	delay := time.Second
	for ctx.Err() == nil {
		start := time.Now()
		err := w.session(ctx, endpoint)
		if ctx.Err() != nil {
			return
		}
		// 错误由本模块固定生成，不输出库错误里的地址、凭据或任务原文。
		log.Print("审题队列重连：", err)
		if time.Since(start) >= 30*time.Second {
			delay = time.Second
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
		case <-timer.C:
			delay = min(delay*2, 10*time.Second)
		}
	}
}

// handle 返回 nil 即可 ACK。会话异常造成的重投，由数据库租约决定是否再次执行。
func (w worker) handle(ctx context.Context, body []byte) (err error) {
	if len(body) == 0 || len(body) > 19 {
		return nil
	}
	id, err := strconv.ParseInt(string(body), 10, 64)
	if err != nil || id < 1 {
		return nil
	}
	if w.observe != nil {
		ctx = observability.WithPhaseSink(ctx, w.observe)
	}
	claimStart := time.Now()
	claimCtx, cancel := context.WithTimeout(ctx, dbTimeout)
	claim, found, err := w.store.Claim(claimCtx, id)
	cancel()
	claimEnd := time.Now()
	start := claimStart
	if found && claim.Attempt == 1 && !claim.CreatedAt.IsZero() && claim.CreatedAt.Before(claimStart) {
		start = claim.CreatedAt
	}
	if w.tracer != nil {
		var span trace.Span
		ctx, span = w.tracer.Start(ctx, "ai.qa.consume", trace.WithSpanKind(trace.SpanKindConsumer), trace.WithTimestamp(start))
		defer func() { observability.Finish(span, err != nil) }()
	}
	observability.RecordPhase(ctx, "ai.qa.claim", claimStart, claimEnd, err != nil)
	if err != nil {
		return errors.New("领取审题任务失败")
	}
	if !found {
		return nil
	}
	if start.Before(claimStart) {
		observability.RecordPhase(ctx, "ai.qa.wait", start, claimStart, false)
	}
	reviewCtx, cancel := context.WithTimeout(ctx, modelTimeout)
	reviewCtx, endReview := phase(reviewCtx, "ai.qa")
	report, reviewErr := puzzleqa.ReviewDraft(reviewCtx, w.reviewer, claim.Draft)
	endReview(reviewErr)
	cancel()
	if ctx.Err() != nil {
		// 进程或连接被关闭时让未确认消息交回 Broker，再由数据库租约回收。
		return ctx.Err()
	}

	settleCtx, cancel := context.WithTimeout(ctx, dbTimeout)
	defer cancel()
	settleCtx, endSettle := phase(settleCtx, "ai.qa.settle")
	_, err = w.store.Finish(settleCtx, claim, report, reviewErr)
	endSettle(err)
	if err != nil {
		return errors.New("提交审题任务结果失败")
	}
	return nil
}

func phase(ctx context.Context, name string) (context.Context, func(error)) {
	start := time.Now()
	ctx, span := observability.StartChild(ctx, name, trace.WithTimestamp(start))
	return ctx, func(err error) {
		end := time.Now()
		observability.Finish(span, err != nil, trace.WithTimestamp(end))
		observability.PublishPhase(ctx, name, start, end, err != nil)
	}
}
