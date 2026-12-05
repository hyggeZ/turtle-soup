package observability

import (
	"context"
	"time"

	"go.opentelemetry.io/otel/trace"
)

type phaseSinkKey struct{}

// PhaseSink 同时把底层阶段写入当前请求的本地时间线，独立执行器可只导出 OTel。
type PhaseSink func(name string, start, end time.Time, failed bool)

func WithPhaseSink(ctx context.Context, sink PhaseSink) context.Context {
	return context.WithValue(ctx, phaseSinkKey{}, sink)
}

func TracksPhases(ctx context.Context) bool {
	return trace.SpanFromContext(ctx).IsRecording() || ctx.Value(phaseSinkKey{}) != nil
}

func PublishPhase(ctx context.Context, name string, start, end time.Time, failed bool) {
	if sink, ok := ctx.Value(phaseSinkKey{}).(PhaseSink); ok {
		sink(name, start, end, failed)
	}
}

// RecordPhase 用真实的起止时刻记录 httptrace 等底层回调观察到的阶段。
func RecordPhase(ctx context.Context, name string, start, end time.Time, failed bool) {
	_, span := StartChild(ctx, name, trace.WithTimestamp(start))
	Finish(span, failed, trace.WithTimestamp(end))
	PublishPhase(ctx, name, start, end, failed)
}
