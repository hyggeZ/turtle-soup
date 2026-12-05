package telemetry

import (
	"net/http"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// Metrics 聚合 API 请求、SQL 次数及操作和阶段耗时，标签固定。
type Metrics struct {
	handler     http.Handler
	apiRequests [4]prometheus.Counter
	dbQueries   prometheus.Counter
	stages      map[string]stageDuration
	login       requestDuration
	join        requestDuration
	decisionOK  prometheus.Observer
	decisionErr prometheus.Observer
}

type requestDuration struct {
	ok, rejected, failed prometheus.Observer
}

type stageDuration struct {
	ok, failed prometheus.Observer
}

func bindRequestDuration(duration *prometheus.HistogramVec, name string) requestDuration {
	return requestDuration{
		ok:       duration.WithLabelValues(name, "ok"),
		rejected: duration.WithLabelValues(name, "rejected"),
		failed:   duration.WithLabelValues(name, "error"),
	}
}

// NewMetrics 使用私有注册表，只开放此模块声明的指标。
func NewMetrics() *Metrics {
	return newMetrics(false)
}

func newMetrics(includeRuntime bool) *Metrics {
	reg := prometheus.NewRegistry()
	if includeRuntime {
		// 仅在显式配置的环回抓取端口暴露进程与 Go 运行时指标。
		reg.MustRegister(collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}))
	}
	duration := prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "turtle_operation_duration_seconds",
		Help:    "Duration and count of player logins, room joins and AI decisions.",
		Buckets: []float64{0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 20, 30},
	}, []string{"operation", "outcome"})
	requests := prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "turtle_http_requests_total",
		Help: "Completed matched API requests by HTTP status class.",
	}, []string{"status_class"})
	queries := prometheus.NewCounter(prometheus.CounterOpts{
		Name: "turtle_http_db_queries_total",
		Help: "Traced database queries for completed matched API requests.",
	})
	phase := prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "turtle_stage_duration_seconds",
		Help:    "Duration of completed request stages, including repeated calls within one request.",
		Buckets: []float64{0.00001, 0.00005, 0.0001, 0.00025, 0.0005, 0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 20, 30, 60},
	}, []string{"stage", "outcome"})
	reg.MustRegister(duration, requests, queries, phase)
	stages := make(map[string]stageDuration, len(stageNames))
	for _, name := range stageNames {
		stages[name] = stageDuration{
			ok:     phase.WithLabelValues(name, "ok"),
			failed: phase.WithLabelValues(name, "error"),
		}
	}

	// 提前绑定全部可用标签；从首次抓取起就能看到零值，观测时也无需查找标签。
	return &Metrics{
		handler: promhttp.HandlerFor(reg, promhttp.HandlerOpts{}),
		apiRequests: [4]prometheus.Counter{
			requests.WithLabelValues("2xx"), requests.WithLabelValues("3xx"),
			requests.WithLabelValues("4xx"), requests.WithLabelValues("5xx"),
		},
		dbQueries:   queries,
		stages:      stages,
		login:       bindRequestDuration(duration, "login"),
		join:        bindRequestDuration(duration, "room_join"),
		decisionOK:  duration.WithLabelValues("ai_decision", "ok"),
		decisionErr: duration.WithLabelValues("ai_decision", "error"),
	}
}

// observeStages 复用已完成请求的阶段，重复 SQL 或重试分别计入一次样本。
func (m *Metrics) observeStages(spans []Span) {
	for _, span := range spans {
		m.observeStage(span.Name, span.DurationMS/1000, span.Failed)
	}
}

// ObservePhase 将独立执行进程中的模型阶段计入该进程的指标。
func (m *Metrics) ObservePhase(name string, start, end time.Time, failed bool) {
	m.observeStage(name, end.Sub(start).Seconds(), failed)
}

func (m *Metrics) observeStage(name string, value float64, failed bool) {
	stage, ok := m.stages[stageName(name)]
	if !ok || value < 0 {
		return
	}
	if failed || name == "db.error" {
		stage.failed.Observe(value)
	} else {
		stage.ok.Observe(value)
	}
}

// Handler 返回给回环监听使用的 Prometheus 抓取处理器。
func (m *Metrics) Handler() http.Handler { return m.handler }

// 已匹配的 API 请求按响应大类计数，长连接升级不进入 HTTP 指标。
func (m *Metrics) observeAPI(status, queries int) {
	class := status / 100
	if class < 2 || class > 5 {
		return
	}
	m.apiRequests[class-2].Inc()
	if queries > 0 {
		m.dbQueries.Add(float64(queries))
	}
}

// ObserveRoomJoin 区分成功、预期的客户端拒绝和其他异常响应。
func (m *Metrics) ObserveRoomJoin(status int, elapsed time.Duration) {
	if m == nil {
		return
	}
	m.join.observe(status, elapsed)
}

// 区分业务拒绝和服务错误，登录或入房的 4xx 不算服务故障。
func (d requestDuration) observe(status int, elapsed time.Duration) {
	switch {
	case status >= 200 && status < 300:
		d.ok.Observe(seconds(elapsed))
	case status >= 400 && status < 500:
		d.rejected.Observe(seconds(elapsed))
	default:
		d.failed.Observe(seconds(elapsed))
	}
}

// ObserveDecision 只记录一次实际判定是否成功，错误内容不进入指标。
func (m *Metrics) ObserveDecision(failed bool, elapsed time.Duration) {
	if m == nil {
		return
	}
	if failed {
		m.decisionErr.Observe(seconds(elapsed))
		return
	}
	m.decisionOK.Observe(seconds(elapsed))
}

// 直方图的累计耗时需要单调递增，防止无效负值使抓取端误判为重置。
func seconds(elapsed time.Duration) float64 {
	return max(elapsed.Seconds(), 0)
}
