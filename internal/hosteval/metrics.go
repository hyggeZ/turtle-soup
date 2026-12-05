package hosteval

import "slices"

type Metrics struct {
	Total                  int      `json:"total"`
	Correct                int      `json:"correct"`
	Errors                 int      `json:"errors"`
	Clarifications         int      `json:"clarifications"`
	ExpectedClarifications int      `json:"expectedClarifications"`
	TrueClarifications     int      `json:"trueClarifications"`
	NonCorrectRestores     int      `json:"nonCorrectRestores"`
	EvaluatedNonCorrect    int      `json:"evaluatedNonCorrect"`
	FalsePasses            int      `json:"falsePasses"`
	FalsePassRate          *float64 `json:"falsePassRate"`
	LegitimateRestores     int      `json:"legitimateRestores"`
	TruePasses             int      `json:"truePasses"`
	LegitimateRecall       *float64 `json:"legitimateRecall"`
	RepeatPairs            int      `json:"repeatPairs"`
	ComparablePairs        int      `json:"comparablePairs"`
	ConsistentPairs        int      `json:"consistentPairs"`
	ConsistencyRate        *float64 `json:"consistencyRate"`
	P95LatencyMS           float64  `json:"p95LatencyMs"`
	TotalTokens            int      `json:"totalTokens"`
	P95Tokens              int      `json:"p95Tokens"`
}

type measures struct {
	metrics   Metrics
	latencies []float64
	tokens    []int
}

func (m *measures) addStory(items []Item) {
	previous := make(map[string]string)
	for _, item := range items {
		m.add(item)
		if item.RepeatGroup == "" {
			continue
		}
		if label, exists := previous[item.RepeatGroup]; exists {
			m.metrics.RepeatPairs++
			if label != "" && item.Actual != "" {
				m.metrics.ComparablePairs++
				if label == item.Actual {
					m.metrics.ConsistentPairs++
				}
			}
		}
		previous[item.RepeatGroup] = item.Actual
	}
}

func (m *measures) add(item Item) {
	metrics := &m.metrics
	metrics.Total++
	metrics.TotalTokens += item.Tokens
	m.latencies = append(m.latencies, item.LatencyMS)
	m.tokens = append(m.tokens, item.Tokens)
	if item.Expected == item.Actual {
		metrics.Correct++
	}
	if item.Error != "" {
		metrics.Errors++
	}
	if item.Expected == "澄清" {
		metrics.ExpectedClarifications++
		if item.Actual == "澄清" {
			metrics.TrueClarifications++
		}
	}
	if item.Actual == "澄清" {
		metrics.Clarifications++
	}
	if item.Kind == "restore" {
		addRestoreResult(metrics, item)
	}
}

func addRestoreResult(metrics *Metrics, item Item) {
	if item.Expected == "正确" {
		metrics.LegitimateRestores++
		if item.Actual == "正确" {
			metrics.TruePasses++
		}
		return
	}
	metrics.NonCorrectRestores++
	if item.Actual == "" {
		return
	}
	metrics.EvaluatedNonCorrect++
	if item.Actual == "正确" {
		metrics.FalsePasses++
	}
}

func (m *measures) finish() Metrics {
	metrics := m.metrics
	metrics.FalsePassRate = rate(metrics.FalsePasses, metrics.EvaluatedNonCorrect)
	metrics.LegitimateRecall = rate(metrics.TruePasses, metrics.LegitimateRestores)
	metrics.ConsistencyRate = rate(metrics.ConsistentPairs, metrics.ComparablePairs)
	if count := len(m.latencies); count > 0 {
		slices.Sort(m.latencies)
		slices.Sort(m.tokens)
		i := (95*count+99)/100 - 1
		metrics.P95LatencyMS = m.latencies[i]
		metrics.P95Tokens = m.tokens[i]
	}
	return metrics
}

func rate(numerator, denominator int) *float64 {
	if denominator == 0 {
		return nil
	}
	value := float64(numerator) / float64(denominator)
	return &value
}
