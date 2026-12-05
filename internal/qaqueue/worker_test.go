package qaqueue

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"turtle-soup/internal/puzzleqa"
)

type fakeTasks struct {
	mu         sync.Mutex
	published  int
	claims     int
	finishes   int
	claimError error
	finishErr  error
	reviewErr  error
	createdAt  time.Time
}

func (s *fakeTasks) Due(context.Context, int) ([]int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.published > 0 || s.finishes > 0 {
		return nil, nil
	}
	return []int64{41}, nil
}

func (s *fakeTasks) MarkPublished(context.Context, int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.published++
	return nil
}

func (s *fakeTasks) Claim(_ context.Context, id int64) (puzzleqa.JobClaim, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if id != 41 {
		return puzzleqa.JobClaim{}, false, nil
	}
	s.claims++
	return puzzleqa.JobClaim{
		ID: id, Attempt: 1, CreatedAt: s.createdAt, Draft: puzzleqa.Draft{Title: "私有草稿"},
	}, s.claims == 1, s.claimError
}

func (s *fakeTasks) Finish(_ context.Context, _ puzzleqa.JobClaim, _ puzzleqa.Report, err error) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.finishes++
	s.reviewErr = err
	return true, s.finishErr
}

func (s *fakeTasks) Cleanup(context.Context) error { return nil }

type reviewFunc func(context.Context, puzzleqa.Draft) (puzzleqa.Report, error)

func (f reviewFunc) Review(ctx context.Context, d puzzleqa.Draft) (puzzleqa.Report, error) {
	return f(ctx, d)
}

func TestEndpointValidationKeepsCredentialsPrivate(t *testing.T) {
	addresses := []struct {
		address string
		valid   bool
	}{
		{"amqp://user:secret@127.0.0.1:5672/test", true},
		{"amqp://user:secret@[::1]:5672/", true},
		{"amqps://user:secret@rabbitmq.example/jobs", true},
		{"amqp://user:secret@rabbitmq.example/jobs", false},
		{"amqp://user:secret@127.0.0.1:5672/?heartbeat=0", false},
		{"amqp://user:secret@127.0.0.1:70000/", false},
		{"http://user:secret@127.0.0.1:5672/", false},
		{"amqp:///jobs", false},
	}
	for _, item := range addresses {
		err := validateEndpoint(item.address)
		if item.valid != (err == nil) {
			t.Errorf("地址校验结果有误: %v", err)
		}
		if err != nil && strings.Contains(err.Error(), "secret") {
			t.Fatal("地址错误中包含凭据")
		}
	}
}

func TestWorkerTraceIncludesQueueWait(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	defer provider.Shutdown(t.Context())
	created := time.Now().Add(-500 * time.Millisecond)
	w := worker{
		store:  &fakeTasks{createdAt: created},
		tracer: provider.Tracer("审题测试"),
		reviewer: reviewFunc(func(context.Context, puzzleqa.Draft) (puzzleqa.Report, error) {
			return puzzleqa.Report{Verdict: "pass", Issues: []puzzleqa.Issue{}}, nil
		}),
	}
	if err := w.handle(t.Context(), []byte("41")); err != nil {
		t.Fatal(err)
	}
	byName := map[string]sdktrace.ReadOnlySpan{}
	for _, span := range recorder.Ended() {
		byName[span.Name()] = span
	}
	root := byName["ai.qa.consume"]
	wait := byName["ai.qa.wait"]
	claim := byName["ai.qa.claim"]
	if root == nil || wait == nil || claim == nil {
		t.Fatal("审题记录缺少独立的等待或领取阶段")
	}
	if !root.StartTime().Equal(created) || !wait.StartTime().Equal(created) ||
		!wait.EndTime().Equal(claim.StartTime()) || wait.Parent().SpanID() != root.SpanContext().SpanID() {
		t.Fatal("等待阶段应从数据库提交时间起点记录到领取开始")
	}
}

func TestConsumerDoesNotAckBeforeStateIsDurable(t *testing.T) {
	modelErr := errors.New("私有模型错误")
	w := worker{store: &fakeTasks{finishErr: errors.New("私有数据库错误")}, reviewer: reviewFunc(
		func(context.Context, puzzleqa.Draft) (puzzleqa.Report, error) {
			return puzzleqa.Report{}, modelErr
		},
	)}
	if err := w.handle(t.Context(), []byte("41")); err == nil || strings.Contains(err.Error(), "私有") {
		t.Fatalf("数据库写入失败应拒绝确认，并返回固定错误，实际为 %v", err)
	}
	store := w.store.(*fakeTasks)
	if store.finishes != 1 || !errors.Is(store.reviewErr, modelErr) {
		t.Fatal("瞬时模型错误没有交给数据库作重试决策")
	}
	if err := w.handle(t.Context(), []byte("41")); err != nil || store.finishes != 1 {
		t.Fatalf("重复收件由数据库拦截并确认，实际为 %v", err)
	}
	if err := w.handle(t.Context(), []byte("无效消息")); err != nil || store.claims != 2 {
		t.Fatalf("无法解析的内部消息不应该查询数据库或触发重试，实际为 %v", err)
	}
}

func TestRabbitMQConfirmedDeliveryAndDuplicate(t *testing.T) {
	endpoint := os.Getenv("TEST_RABBITMQ_URL")
	if endpoint == "" {
		t.Skip("请使用隔离 RabbitMQ vhost 设置 TEST_RABBITMQ_URL")
	}
	store := &fakeTasks{}
	var reviewed atomic.Int32
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	stop, err := Start(ctx, endpoint, store, reviewFunc(func(_ context.Context, draft puzzleqa.Draft) (puzzleqa.Report, error) {
		if draft.Title == "私有草稿" {
			reviewed.Add(1)
		}
		return puzzleqa.Report{Verdict: "pass", Issues: []puzzleqa.Issue{}}, nil
	}), nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	waitTester(t, ctx, func() bool {
		store.mu.Lock()
		defer store.mu.Unlock()
		return store.published == 1 && store.finishes == 1
	})

	conn, socket, err := connect(ctx, endpoint)
	if err != nil {
		t.Fatal(err)
	}
	defer socket.Close()
	if err := socket.SetDeadline(time.Now().Add(connectTimeout)); err != nil {
		t.Fatal(err)
	}
	pub, err := conn.Channel()
	if err != nil {
		t.Fatal("无法启动重复投递测试通道")
	}
	if err := pub.Confirm(false); err != nil {
		t.Fatal("无法启用重复投递测试确认")
	}
	b := broker{publish: pub, returned: pub.NotifyReturn(make(chan amqp.Return, 1))}
	if err := b.send(ctx, 41); err != nil {
		t.Fatal(err)
	}
	waitTester(t, ctx, func() bool {
		store.mu.Lock()
		defer store.mu.Unlock()
		return store.claims >= 2
	})
	if calls := reviewed.Load(); calls != 1 {
		t.Fatalf("同一个任务调用了审题器 %d 次", calls)
	}
}

func waitTester(t *testing.T, ctx context.Context, ready func() bool) {
	t.Helper()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for !ready() {
		select {
		case <-ctx.Done():
			t.Fatal("等待 RabbitMQ 状态超时")
		case <-tick.C:
		}
	}
}
