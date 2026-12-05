// Package observability 负责 OpenTelemetry 链路的采样、导出与上下文传递。
package observability

import (
	"context"
	"errors"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.37.0"
	"go.opentelemetry.io/otel/trace"
)

const scope = "turtle-soup"

// OpenTracer 向本机接收端异步导出链路。空地址保留轻量的本地日志路径。
func OpenTracer(service string) (trace.Tracer, func(context.Context) error, error) {
	endpoint := strings.TrimSpace(os.Getenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT"))
	if endpoint == "" {
		return nil, func(context.Context) error { return nil }, nil
	}
	address, err := collectorURL(endpoint)
	if err != nil {
		return nil, nil, err
	}
	ratio, err := sampleRatio(os.Getenv("OTEL_TRACES_SAMPLER_ARG"))
	if err != nil {
		return nil, nil, err
	}
	// 单独的 HTTP 传输不读取代理配置，也不接受重定向。
	transport := &http.Transport{IdleConnTimeout: 30 * time.Second}
	client := &http.Client{
		Transport:     transport,
		Timeout:       2 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	exporter, err := otlptracehttp.New(context.Background(),
		otlptracehttp.WithEndpointURL(address),
		otlptracehttp.WithHTTPClient(client),
		otlptracehttp.WithHeaders(nil),
		otlptracehttp.WithTimeout(2*time.Second),
		otlptracehttp.WithRetry(otlptracehttp.RetryConfig{}),
	)
	if err != nil {
		return nil, nil, errors.New("无法初始化 OTLP 追踪导出器")
	}
	provider := sdktrace.NewTracerProvider(
		sdktrace.WithResource(resource.NewSchemaless(semconv.ServiceName(service))),
		sdktrace.WithSampler(sdktrace.ParentBased(sdktrace.TraceIDRatioBased(ratio))),
		sdktrace.WithBatcher(exporterErrors{exporter},
			sdktrace.WithMaxQueueSize(2048), sdktrace.WithMaxExportBatchSize(256),
			sdktrace.WithBatchTimeout(time.Second), sdktrace.WithExportTimeout(2*time.Second)),
	)
	return provider.Tracer(scope), func(ctx context.Context) error {
		defer transport.CloseIdleConnections()
		return provider.Shutdown(ctx)
	}, nil
}

func collectorURL(address string) (string, error) {
	u, err := url.Parse(address)
	if err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.User == nil &&
		u.RawQuery == "" && !u.ForceQuery && u.Fragment == "" {
		ip, ipErr := netip.ParseAddr(u.Hostname())
		port, portErr := strconv.Atoi(u.Port())
		if ipErr == nil && ip.Zone() == "" && ip.Unmap().IsLoopback() && portErr == nil && port >= 1 && port <= 65535 {
			if u.Path == "" {
				u.Path = "/v1/traces"
			}
			return u.String(), nil
		}
	}
	return "", errors.New("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT 必须是带端口的 HTTP(S) 数字环回地址")
}

func sampleRatio(raw string) (float64, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 1, nil
	}
	ratio, err := strconv.ParseFloat(raw, 64)
	if err != nil || !(ratio >= 0 && ratio <= 1) {
		return 0, errors.New("OTEL_TRACES_SAMPLER_ARG 必须为 0 到 1 之间的采样比例")
	}
	return ratio, nil
}

// 接收端的错误正文可能包含原始数据，SDK 只收到固定错误说明。
type exporterErrors struct{ sdktrace.SpanExporter }

func (e exporterErrors) ExportSpans(ctx context.Context, spans []sdktrace.ReadOnlySpan) error {
	if err := e.SpanExporter.ExportSpans(ctx, spans); err != nil {
		return errors.New("OTLP 链路导出失败，请检查本机接收端")
	}
	return nil
}

// StartChild 只有在当前链路启用采样时创建子 span。
func StartChild(ctx context.Context, name string, options ...trace.SpanStartOption) (context.Context, trace.Span) {
	parent := trace.SpanFromContext(ctx)
	if !parent.SpanContext().IsSampled() {
		return ctx, nil
	}
	return parent.TracerProvider().Tracer(scope).Start(ctx, name, options...)
}

// Finish 只记通用错误状态，不传递业务数据或上游错误正文。
func Finish(span trace.Span, failed bool, options ...trace.SpanEndOption) {
	if span == nil {
		return
	}
	if failed {
		span.SetStatus(codes.Error, "")
	}
	span.End(options...)
}
