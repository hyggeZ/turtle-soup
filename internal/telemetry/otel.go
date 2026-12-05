package telemetry

import (
	"context"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"turtle-soup/internal/observability"
)

func (s *Store) startRequest(c *gin.Context, started time.Time) (context.Context, trace.Span) {
	ctx := c.Request.Context()
	if s.tracer == nil {
		return ctx, nil
	}
	method := safeMethod(c.Request.Method)
	name := method
	attrs := []attribute.KeyValue{attribute.String("http.request.method", method)}
	if route := c.FullPath(); route != "" {
		name += " " + route
		attrs = append(attrs, attribute.String("http.route", route))
	}
	// 公网请求新建链路，仅在经过身份验证的内部 gRPC 边界接收 traceparent。
	return s.tracer.Start(ctx, name, trace.WithSpanKind(trace.SpanKindServer),
		trace.WithNewRoot(), trace.WithTimestamp(started), trace.WithAttributes(attrs...))
}

func safeMethod(method string) string {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch,
		http.MethodDelete, http.MethodConnect, http.MethodOptions, http.MethodTrace:
		return method
	default:
		return "_OTHER"
	}
}

type stageTimer struct {
	start time.Time
	span  trace.Span
}

func startTimer(ctx context.Context, name string) (context.Context, stageTimer) {
	start := time.Now()
	ctx, span := observability.StartChild(ctx, name, trace.WithTimestamp(start))
	return ctx, stageTimer{start: start, span: span}
}

func (stage stageTimer) end(failed bool) time.Time {
	end := time.Now()
	if stage.span != nil {
		observability.Finish(stage.span, failed, trace.WithTimestamp(end))
	}
	return end
}

// StartStage 返回子上下文，让 SQL、内部调用和其他阶段归入实际的父阶段。
func StartStage(ctx context.Context, name string) (context.Context, func(error)) {
	current, _ := ctx.Value(contextKey{}).(*requestTrace)
	if current == nil && !trace.SpanFromContext(ctx).IsRecording() {
		return ctx, func(error) {}
	}
	ctx, timer := startTimer(ctx, name)
	return ctx, func(err error) {
		end := timer.end(err != nil)
		if current != nil {
			addSpan(current, name, timer.start, end, err != nil)
		}
	}
}
