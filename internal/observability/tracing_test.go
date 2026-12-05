package observability

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"go.opentelemetry.io/otel/trace"
	collector "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/protobuf/proto"
)

func TestCollectorConfig(t *testing.T) {
	for _, raw := range []string{
		"file:///secret", "http://example.com:4318", "http://0.0.0.0:4318",
		"http://localhost:4318", "http://127.0.0.1", "http://127.0.0.1:0",
		"http://user@127.0.0.1:4318", "http://127.0.0.1:4318?data=secret",
	} {
		if _, err := collectorURL(raw); err == nil {
			t.Errorf("错误接受收集端地址 %q", raw)
		}
	}
	if got, err := collectorURL("http://[::1]:4318"); err != nil || got != "http://[::1]:4318/v1/traces" {
		t.Fatalf("处理 IPv6 收集端错误：%q %v", got, err)
	}
	for _, raw := range []string{"NaN", "Inf", "-0.1", "1.01", "invalid"} {
		if _, err := sampleRatio(raw); err == nil {
			t.Errorf("错误接受采样率 %q", raw)
		}
	}
}

func TestOpenTracerExportsOTLPOnShutdown(t *testing.T) {
	exports := make(chan *collector.ExportTraceServiceRequest, 2)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, err := io.ReadAll(req.Body)
		in := new(collector.ExportTraceServiceRequest)
		if req.Method != "POST" || req.URL.Path != "/v1/traces" || req.Header.Get("Content-Type") != "application/x-protobuf" ||
			req.Header.Get("Authorization") != "" || err != nil || proto.Unmarshal(body, in) != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		exports <- in
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	t.Setenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", srv.URL)
	t.Setenv("OTEL_EXPORTER_OTLP_TRACES_HEADERS", "Authorization=dont-send")
	t.Setenv("OTEL_TRACES_SAMPLER_ARG", "1")
	tracer, stop, err := OpenTracer("fixture-traced-service")
	if err != nil {
		t.Fatal(err)
	}
	ctx, root := tracer.Start(context.Background(), "root")
	_, child := StartChild(ctx, "child", trace.WithSpanKind(trace.SpanKindClient))
	Finish(child, false)
	Finish(root, false)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := stop(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-exports:
		items := got.GetResourceSpans()
		if len(items) != 1 || len(items[0].GetScopeSpans()) != 1 {
			t.Fatalf("导出资源不正确：%v", got)
		}
		resource := items[0].GetResource().GetAttributes()
		if len(resource) != 1 || resource[0].GetKey() != "service.name" ||
			resource[0].GetValue().GetStringValue() != "fixture-traced-service" {
			t.Fatal("导出的资源未绑定服务")
		}
		spans := items[0].GetScopeSpans()[0].GetSpans()
		if len(spans) != 2 || spans[0].GetName() != "child" || spans[1].GetName() != "root" ||
			string(spans[0].GetTraceId()) != string(spans[1].GetTraceId()) ||
			string(spans[0].GetParentSpanId()) != string(spans[1].GetSpanId()) {
			t.Fatal("导出内容未保留父子关系")
		}
	default:
		t.Fatal("退出后未收到 OTLP 链路")
	}
}
