package telemetry

import "slices"

// 固定标签只来自代码中的阶段名；具体路由、玩家和对局不作为指标标签。
var stageNames = []string{
	"auth.session", "db.acquire", "db.query",
	"ai.claim", "ai.decision", "ai.history", "ai.model", "ai.verify",
	"ai.validate", "ai.attempt", "ai.persist", "ai.release", "ai.qa", "ai.qa.quota",
	"ai.qa.enqueue", "ai.qa.status", "ai.qa.publish", "ai.qa.wait", "ai.qa.claim", "ai.qa.slot", "ai.qa.settle",
	"llm.request", "llm.connection", "llm.dns", "llm.connect", "llm.tls",
	"llm.write", "llm.first_byte", "llm.body", "llm.decode",
	"cache.redis.get", "cache.redis.set", "cache.feed.hit", "cache.feed.miss", "cache.feed.fallback",
}

func stageName(name string) string {
	if name == "db.error" {
		return "db.query"
	}
	return name
}

type StageStats struct {
	Name string `json:"name"`
	LatencyStats
}

type StageRouteStats struct {
	Method string       `json:"method"`
	Route  string       `json:"route"`
	Stages []StageStats `json:"stages"`
}

type LatencyStats struct {
	Count  int     `json:"count"`
	Errors int     `json:"errors"`
	AvgMS  float64 `json:"avgMs"`
	P50MS  float64 `json:"p50Ms"`
	P95MS  float64 `json:"p95Ms"`
	P99MS  float64 `json:"p99Ms"`
}

type samples struct {
	times  []float64
	errors int
}

func (s *samples) add(elapsed float64, failed bool) {
	s.times = append(s.times, elapsed)
	if failed {
		s.errors++
	}
}

// stats 使用最近秩，P95 为排序后的第 ⌈0.95 × 样本数⌉ 个值。
func (s *samples) stats() LatencyStats {
	slices.Sort(s.times)
	count := len(s.times)
	var sum float64
	for _, value := range s.times {
		sum += value
	}
	return LatencyStats{
		Count: count, Errors: s.errors, AvgMS: sum / float64(count),
		P50MS: s.times[(50*count+99)/100-1],
		P95MS: s.times[(95*count+99)/100-1],
		P99MS: s.times[(99*count+99)/100-1],
	}
}

type stageSamples map[string]*samples

func (s stageSamples) add(name string, elapsed float64, failed bool) {
	if s[name] == nil {
		s[name] = &samples{}
	}
	s[name].add(elapsed, failed)
}

func (s stageSamples) stats() []StageStats {
	result := make([]StageStats, 0, len(s))
	for _, name := range stageNames {
		if values := s[name]; values != nil {
			result = append(result, StageStats{Name: name, LatencyStats: values.stats()})
		}
	}
	return result
}
