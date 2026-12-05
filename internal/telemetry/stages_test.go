package telemetry

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

// 采用真实阶段样本的最近秩，数据库错误与成功用同一个阶段汇总。
func TestStageSnapshotPercentilesAndFilters(t *testing.T) {
	const route = "/api/soups/:id"
	var records []Record
	for i := 100; i >= 1; i-- {
		db := Span{Name: "db.query", DurationMS: float64(i)}
		if i%10 == 0 {
			db.Name = "db.error"
		}
		records = append(records, Record{Method: "GET", Route: route, Status: 200, Spans: []Span{db}})
	}
	records = append(records, Record{Method: "POST", Route: route, Status: 422, Spans: []Span{
		{Name: "db.query", DurationMS: 200}, {Name: "db.query", DurationMS: 300, Failed: true},
		{Name: "auth.session", DurationMS: 1}, {Name: "invalid-user-provided", DurationMS: 2000},
		{Name: "llm.first_byte", DurationMS: 50},
	}})
	records = append(records, Record{Method: "GET", Route: "/socket", Status: 101, Spans: []Span{{Name: "db.query", DurationMS: 1000}}})
	got := summarize(records)
	if got.Connections != 1 || len(got.StageRoutes) != 2 || len(got.Stages) != 3 {
		t.Fatalf("阶段分组错误：%+v / %+v", got.Stages, got.StageRoutes)
	}
	if got.StageRoutes[0].Method != "GET" || got.StageRoutes[0].Route != route || got.StageRoutes[0].Stages[0] != (StageStats{
		Name: "db.query", LatencyStats: LatencyStats{Count: 100, Errors: 10, AvgMS: 50.5, P50MS: 50, P95MS: 95, P99MS: 99},
	}) {
		t.Fatalf("GET 数据库分位数错误：%+v", got.StageRoutes[0])
	}
	if got.StageRoutes[1].Method != "POST" || got.StageRoutes[1].Stages[1] != (StageStats{
		Name: "db.query", LatencyStats: LatencyStats{Count: 2, Errors: 1, AvgMS: 250, P50MS: 200, P95MS: 300, P99MS: 300},
	}) {
		t.Fatalf("POST 的多次查询应分别计算样本：%+v", got.StageRoutes[1])
	}
	if stats := got.Stages[1]; stats.Name != "db.query" || stats.Count != 102 || stats.Errors != 11 || stats.P99MS != 200 {
		t.Fatalf("全局查询汇总错误：%+v", stats)
	}
}

func TestStageMetricsCountsOnlyKnownCompletedStages(t *testing.T) {
	m := NewMetrics()
	store := &Store{metrics: m}
	store.observeRequest(Record{Method: "POST", Route: "/api/ai/solo/:id/actions", Status: http.StatusBadGateway, Spans: []Span{
		{Name: "db.query", DurationMS: 1.25}, {Name: "db.error", DurationMS: 2.5},
		{Name: "db.query", DurationMS: 3.75}, {Name: "ai.model", DurationMS: 50, Failed: true},
		{Name: "llm.first_byte", DurationMS: 20}, {Name: "secret_value", DurationMS: 400},
	}}, 100*time.Millisecond)
	store.observeRequest(Record{Status: http.StatusSwitchingProtocols, Spans: []Span{{Name: "db.query", DurationMS: 30}}}, 0)
	body := scrapeMetrics(t, m)
	checkMetricLines(t, body,
		"# TYPE turtle_stage_duration_seconds histogram",
		`turtle_stage_duration_seconds_count{outcome="ok",stage="db.query"} 2`,
		`turtle_stage_duration_seconds_sum{outcome="ok",stage="db.query"} 0.005`,
		`turtle_stage_duration_seconds_count{outcome="error",stage="db.query"} 1`,
		`turtle_stage_duration_seconds_count{outcome="error",stage="ai.model"} 1`,
		`turtle_stage_duration_seconds_count{outcome="ok",stage="llm.first_byte"} 1`,
	)
	for _, hidden := range []string{"secret_value", "db.error", "/api/ai/solo"} {
		if strings.Contains(body, hidden) {
			t.Fatalf("阶段指标出现非预期标签：%s", hidden)
		}
	}
}
