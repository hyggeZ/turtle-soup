package aiexec

import (
	"context"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"

	"turtle-soup/internal/observability"
)

const rpcSpan = "turtle_soup.ai.v1.ModelRuntime/Complete"

// 只传播 W3C 链路头，不传 baggage 或复制请求中的其他 HTTP 头。
type traceMetadata struct{ metadata.MD }

func (carrier traceMetadata) Get(key string) string {
	values := carrier.MD.Get(key)
	if len(values) != 1 {
		return ""
	}
	return values[0]
}

func (carrier traceMetadata) Keys() []string { return []string{"traceparent", "tracestate"} }

func (carrier traceMetadata) Set(key, value string) { carrier.MD.Set(key, value) }

func startRPCClient(ctx context.Context) (context.Context, trace.Span) {
	if !trace.SpanContextFromContext(ctx).IsValid() {
		return ctx, nil
	}
	ctx, span := observability.StartChild(ctx, rpcSpan, trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(attribute.String("rpc.system.name", "grpc"), attribute.String("rpc.method", rpcSpan)))
	md, _ := metadata.FromOutgoingContext(ctx)
	if md == nil {
		md = metadata.MD{}
	}
	propagation.TraceContext{}.Inject(ctx, traceMetadata{md})
	return metadata.NewOutgoingContext(ctx, md), span
}

func startRPCServer(ctx context.Context, tracer trace.Tracer) (context.Context, trace.Span) {
	md, _ := metadata.FromIncomingContext(ctx)
	ctx = propagation.TraceContext{}.Extract(ctx, traceMetadata{md})
	return tracer.Start(ctx, rpcSpan, trace.WithSpanKind(trace.SpanKindServer),
		trace.WithAttributes(attribute.String("rpc.system.name", "grpc"), attribute.String("rpc.method", rpcSpan)))
}

func finishRPC(span trace.Span, status codes.Code, failed bool) {
	if span == nil {
		return
	}
	span.SetAttributes(attribute.Int("rpc.grpc.status_code", int(status)))
	observability.Finish(span, failed)
}
