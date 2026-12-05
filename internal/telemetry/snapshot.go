package telemetry

import (
	"cmp"
	"os"
	"path/filepath"
	"slices"
)

type RouteStats struct {
	Route string `json:"route"`
	LatencyStats
}

type Snapshot struct {
	LogBytes    int64             `json:"logBytes"`
	MaxLogBytes int64             `json:"maxLogBytes"`
	WriteError  string            `json:"writeError,omitempty"`
	RecentCount int               `json:"recentCount"`
	ErrorCount  int               `json:"errorCount"`
	Connections int               `json:"connections"`
	Routes      []RouteStats      `json:"routes"`
	Stages      []StageStats      `json:"stages"`
	StageRoutes []StageRouteStats `json:"stageRoutes"`
	Recent      []Record          `json:"recent"`
}

// Snapshot 汇总最近 300 次请求。复制记录后在锁外排序，避免阻塞请求写日志。
func (s *Store) Snapshot() Snapshot {
	records, size, writeError := s.snapshotRecords()
	result := summarize(records)
	result.LogBytes = size
	result.MaxLogBytes = 2 * maxFileBytes
	result.WriteError = writeError
	return result
}

func (s *Store) snapshotRecords() ([]Record, int64, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var size int64
	for _, name := range []string{"requests.jsonl", "requests.previous.jsonl"} {
		if info, err := os.Stat(filepath.Join(s.dir, name)); err == nil {
			size += info.Size()
		}
	}
	return slices.Clone(s.records), size, s.writeError
}

func summarize(records []Record) Snapshot {
	result := Snapshot{
		RecentCount: len(records), Routes: []RouteStats{},
		StageRoutes: []StageRouteStats{}, Recent: []Record{},
	}
	routes := make(map[string]*samples)
	stages := make(stageSamples)
	byRoute := make(map[requestRoute]stageSamples)
	for i := len(records) - 1; i >= 0; i-- {
		record := records[i]
		failed := record.Status >= 400
		if failed {
			result.ErrorCount++
		}
		if len(result.Recent) < 50 {
			result.Recent = append(result.Recent, record)
		}
		if record.Status == 101 {
			result.Connections++
			continue
		}
		if routes[record.Route] == nil {
			routes[record.Route] = &samples{}
		}
		routes[record.Route].add(record.DurationMS, failed)
		collectStages(record, stages, byRoute)
	}
	for route, values := range routes {
		result.Routes = append(result.Routes, RouteStats{Route: route, LatencyStats: values.stats()})
	}
	slices.SortFunc(result.Routes, func(a, b RouteStats) int {
		if count := cmp.Compare(b.Count, a.Count); count != 0 {
			return count
		}
		return cmp.Compare(a.Route, b.Route)
	})
	result.Stages = stages.stats()
	for key, values := range byRoute {
		result.StageRoutes = append(result.StageRoutes, StageRouteStats{Method: key.method, Route: key.route, Stages: values.stats()})
	}
	slices.SortFunc(result.StageRoutes, func(a, b StageRouteStats) int {
		if route := cmp.Compare(a.Route, b.Route); route != 0 {
			return route
		}
		return cmp.Compare(a.Method, b.Method)
	})
	return result
}

type requestRoute struct{ method, route string }

func collectStages(record Record, total stageSamples, routes map[requestRoute]stageSamples) {
	for _, span := range record.Spans {
		name := stageName(span.Name)
		if !slices.Contains(stageNames, name) || span.DurationMS < 0 {
			continue
		}
		failed := span.Failed || span.Name == "db.error"
		total.add(name, span.DurationMS, failed)
		key := requestRoute{method: record.Method, route: record.Route}
		if routes[key] == nil {
			routes[key] = make(stageSamples)
		}
		routes[key].add(name, span.DurationMS, failed)
	}
}
