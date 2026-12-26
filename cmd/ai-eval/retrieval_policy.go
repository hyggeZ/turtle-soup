package main

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"

	"turtle-soup/internal/creator"
)

// Strict acceptance uses predeclared story, question and relevance fingerprints.
// Stress cases stay in the suite even when they currently fail the gate.
type retrievalGate struct {
	digest                       string
	positive, negative, maxExtra int
}

var retrievalGates = map[string]retrievalGate{
	"holdout":    {"35d7c59324e2a16122ec1001a56541bd9843d9c35b1a352e98f70a7742b9be72", 14, 12, 6},
	"multi":      {"2d19cea7cd948dfe6fcdb302cccf856e3677afc0f7fcd9dfc4807962f10b5825", 18, 12, 3},
	"audit":      {"3d8b9be6fae0d081a175e22c40019f72a20f412e19a972bcb523852824791cde", 24, 8, 10},
	"transfer":   {"3fca13edda00ef19a44233b5bd3fad9160b5982c5ca5da062f6029b6201da245", 12, 12, 3},
	"events":     {"03daf025fefd70edde19ee6ff945cf9876901c437aebfc9cdc681ea8056ebaa1", 16, 16, 3},
	"paraphrase": {"9b7004d2f68d08399213f53096f86dc80a67d850b344ca8cc5f9622bb158fb0e", 16, 0, 3},
	"contrast":   {"f86e87a8b367646051abd449abfa0efc7fe0a56b0e49e8d5848e9907d53784f0", 10, 10, 2},
}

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

func (g retrievalGate) check(s retrievalSummary) error {
	if s.LabeledQueries != g.positive || s.NegativeQueries != g.negative || s.Queries != g.positive+g.negative {
		return errors.New("题集规模已变，请重新核验基线")
	}
	if s.MeanRecall != 1 || s.HitAt1 != g.positive || s.NegativeHits != 0 || s.Fallback != 0 || s.Returned-s.Relevant > g.maxExtra || s.Relevant < g.positive || s.Returned < s.Relevant {
		negative := "无负例"
		if g.negative != 0 {
			negative = fmt.Sprintf("误返回 %d/%d", s.NegativeHits, g.negative)
		}
		return fmt.Errorf("检索未达标，召回 %.3f，首位命中 %d/%d，%s，多余候选 %d，回退 %d", s.MeanRecall, s.HitAt1, g.positive, negative, s.Returned-s.Relevant, s.Fallback)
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
