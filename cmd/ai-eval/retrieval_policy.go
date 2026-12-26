package main

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"

	"turtle-soup/internal/creator"
)

// See docs/engineering/evidence/rag-parallel-after.json.
const holdoutBaseline = "35d7c59324e2a16122ec1001a56541bd9843d9c35b1a352e98f70a7742b9be72"

type retrievalSummary struct {
	Mode            string  `json:"mode"`
	Queries         int     `json:"queries"`
	LabeledQueries  int     `json:"positiveQueries"`
	NegativeQueries int     `json:"negativeQueries"`
	MeanRecall      float64 `json:"meanRecallAt5"`
	MRR             float64 `json:"mrrAt5"`
	HitAt1          int     `json:"firstRelevant"`
	Returned        int     `json:"returned"`
	Relevant        int     `json:"relevant"`
	NegativeHits    int     `json:"negativeQueriesWithResults"`
	Fallback        int     `json:"fallbackQueries"`
	P95US           int64   `json:"p95Us"`
}

// The frozen holdout uses one relevant document per positive query.
// When changing the data, review the reference results before changing the gate.
func (s retrievalSummary) checkHoldout() error {
	if s.LabeledQueries != 14 || s.NegativeQueries != 12 || s.Queries != 26 {
		return errors.New("留出集规模已变，请重新核验基线")
	}
	if s.MeanRecall != 1 || s.HitAt1 != 14 || s.NegativeHits != 0 || s.Fallback != 0 {
		return fmt.Errorf("检索未达到留出集基线，召回 %.3f，首位命中 %d/14，误返回 %d/12，回退 %d", s.MeanRecall, s.HitAt1, s.NegativeHits, s.Fallback)
	}
	return nil
}

// Only synthetic evaluation inputs are batched. Nothing is cached across processes.
func embedBatches(ctx context.Context, e creator.Embedder, inputs []string, dimension int) ([][]float64, error) {
	if len(inputs) == 0 {
		return nil, errors.New("输入集为空")
	}
	result := make([][]float64, 0, len(inputs))
	for len(inputs) > 0 {
		n := min(8, len(inputs))
		vectors, err := e.Embed(ctx, inputs[:n])
		if err != nil || len(vectors) != n {
			return nil, errors.New("向量服务失败或返回条数不符")
		}
		for _, v := range vectors {
			if dimension == 0 {
				dimension = len(v)
			}
			var norm float64
			for _, x := range v {
				norm += x * x
			}
			if len(v) != dimension || norm == 0 || math.IsNaN(norm) || math.IsInf(norm, 0) {
				return nil, errors.New("向量维度不一致或无法归一化")
			}
			result = append(result, v)
		}
		inputs = inputs[n:]
	}
	return result, nil
}

type frozenVectors map[string][]float64

func freezeQueries(ctx context.Context, e creator.Embedder, tests []queryCase, dimension int) (frozenVectors, error) {
	inputs := make([]string, len(tests))
	for i, test := range tests {
		inputs[i] = strings.ToLower(strings.TrimSpace(test.query))
	}
	vectors, err := embedBatches(ctx, e, inputs, dimension)
	if err != nil {
		return nil, err
	}
	frozen := make(frozenVectors, len(tests))
	for i, input := range inputs {
		frozen[input] = vectors[i]
	}
	return frozen, nil
}

func (f frozenVectors) Embed(ctx context.Context, inputs []string) ([][]float64, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(inputs) != 1 || f[inputs[0]] == nil {
		return nil, errors.New("未预取该查询向量")
	}
	return [][]float64{f[inputs[0]]}, nil
}
