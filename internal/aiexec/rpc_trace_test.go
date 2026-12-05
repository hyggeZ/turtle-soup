package aiexec

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc/metadata"

	"turtle-soup/internal/aiexec/wire"
	"turtle-soup/internal/telemetry"
)

func TestTraceJoinsGinRPCAndProvider(t *testing.T) {
	mainSpans := tracetest.NewInMemoryExporter()
	mainTrace := sdktrace.NewTracerProvider(sdktrace.WithSyncer(mainSpans))
	defer mainTrace.Shutdown(context.Background())
	runtimeSpans := tracetest.NewInMemoryExporter()
	runtimeTrace := sdktrace.NewTracerProvider(sdktrace.WithSyncer(runtimeSpans))
	defer runtimeTrace.Shutdown(context.Background())

	const private = "private-fixture-credential"
	provider := &Provider{
		Key: private, BaseURL: "https://fixture.example/private-provider-path", Model: "fixture",
		Client: providerClient(func(req *http.Request) (*http.Response, error) {
			if req.Header.Get("traceparent") != "" || req.Header.Get("tracestate") != "" {
				t.Error("外部模型请求携带内部追踪头")
			}
			return nil, fmt.Errorf("%s: %w", private, context.DeadlineExceeded)
		}),
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	server := NewRPCServer(provider, fixtureRPCToken, runtimeTrace.Tracer("test-runtime"))
	defer server.Stop()
	go func() { _ = server.Serve(listener) }()
	remote, err := Dial(listener.Addr().String(), fixtureRPCToken)
	if err != nil {
		t.Fatal(err)
	}
	defer remote.Close()

	store, err := telemetry.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	store.SetTracer(mainTrace.Tracer("test-main"))
	router := gin.New()
	router.Use(store.Middleware())
	router.POST("/test/:id", func(c *gin.Context) {
		ctx, end := telemetry.StartStage(c.Request.Context(), "ai.model")
		_, err := remote.Complete(ctx, fixtureRPCRequest)
		end(err)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("错误分类不正确：%v", err)
		}
		c.Status(http.StatusGatewayTimeout)
	})
	const forged = "a1b2c3d4e5f6a1b2c3d4e5f6a1b2c3d4"
	req := httptest.NewRequest("POST", "/test/private-id?token="+private, nil)
	req.Header.Set("traceparent", "00-"+forged+"-a1b2c3d4e5f6a1b2-01")
	writer := httptest.NewRecorder()
	router.ServeHTTP(writer, req)
	id := writer.Header().Get("X-Trace-ID")
	snapshot := store.Snapshot()
	if writer.Code != http.StatusGatewayTimeout || id == "" || id == forged ||
		len(snapshot.Recent) != 1 || snapshot.Recent[0].TraceID != id {
		t.Fatal("HTTP 根链路未与 JSONL 关联，或接收了公网伪造的追踪头")
	}

	main := mainSpans.GetSpans()
	rt := runtimeSpans.GetSpans()
	find := func(spans tracetest.SpanStubs, name string, kind trace.SpanKind) tracetest.SpanStub {
		t.Helper()
		for _, span := range spans {
			if span.Name == name && span.SpanKind == kind {
				return span
			}
		}
		t.Fatalf("缺少阶段 %s (%v)", name, kind)
		return tracetest.SpanStub{}
	}
	path := []tracetest.SpanStub{
		find(main, "POST /test/:id", trace.SpanKindServer),
		find(main, "ai.model", trace.SpanKindInternal),
		find(main, rpcSpan, trace.SpanKindClient),
		find(rt, rpcSpan, trace.SpanKindServer),
		find(rt, "llm.request", trace.SpanKindClient),
	}
	for i, span := range path {
		if span.SpanContext.TraceID().String() != id || span.Status.Code != codes.Error ||
			(i > 0 && span.Parent.SpanID() != path[i-1].SpanContext.SpanID()) {
			t.Fatalf("阶段串联或超时标记错误：%s", span.Name)
		}
		data := fmt.Sprint(span.Attributes, span.Events, span.Status.Description)
		for _, secret := range []string{private, "private-id", "private-provider-path", fixtureRPCToken, fixtureRPCRequest.Prompt} {
			if strings.Contains(data, secret) {
				t.Fatalf("阶段 %s 导出私有数据", span.Name)
			}
		}
	}
	// 未授权连接无法利用内部头让执行进程导出指定链路。
	bad := metadata.AppendToOutgoingContext(context.Background(), "traceparent", req.Header.Get("traceparent"))
	_, err = remote.client.Complete(bad, &wire.CompleteRequest{InputJson: []byte("{}"), Prompt: "demo", MaxTokens: 8})
	if err == nil || len(runtimeSpans.GetSpans()) != len(rt) {
		t.Fatal("认证应先于执行器链路提取")
	}
}
