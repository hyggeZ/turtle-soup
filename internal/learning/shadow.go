package learning

import (
	"context"
	"encoding/json"
	"errors"
	"math"
)

const ShadowAlgorithm = "uer-tiny-lora-10458b58-ec075c95-secondary-v1"

type ShadowReport struct {
	Positive      int `json:"positive"`
	Negative      int `json:"negative"`
	Kept          int `json:"kept"`
	FalsePositive int `json:"falsePositive"`
}

type PublicPair struct {
	Query   string `json:"query"`
	Title   string `json:"title"`
	Surface string `json:"surface"`
}

type Scorer func(context.Context, []PublicPair) ([]float64, error)

func Probabilities(values []float64, n int) error {
	if len(values) != n {
		return errors.New("评分数量不匹配")
	}
	for _, p := range values {
		if math.IsNaN(p) || p < 0 || p > 1 {
			return errors.New("评分超出范围")
		}
	}
	return nil
}

// Shadow runs on approved data only and cannot publish a ranking policy.
// No connection or transaction is held while the local model loads.
func (s Store) Shadow(ctx context.Context, score Scorer, cut float64) (ShadowReport, error) {
	var out ShadowReport
	if err := Probabilities([]float64{cut}, 1); err != nil {
		return out, err
	}
	samples, fp, err := snapshot(ctx, s.DB)
	if err != nil {
		return out, err
	}
	unique, _ := deduplicate(samples)
	labels := make([]bool, 0, len(unique))
	input := make([]PublicPair, 0, len(unique))
	for _, e := range unique {
		input = append(input, PublicPair{e.Query, e.Title, e.Surface})
		labels = append(labels, e.Helpful)
		if e.Helpful {
			out.Positive++
		} else {
			out.Negative++
		}
	}
	if out.Positive == 0 || out.Negative == 0 {
		return ShadowReport{}, ErrConflict
	}
	values, err := score(ctx, input)
	if err != nil {
		return ShadowReport{}, err
	}
	if err := Probabilities(values, len(input)); err != nil {
		return ShadowReport{}, err
	}
	for i, p := range values {
		if p < cut {
			continue
		}
		if labels[i] {
			out.Kept++
		} else {
			out.FalsePositive++
		}
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return ShadowReport{}, err
	}
	tag, err := s.DB.Exec(ctx, `INSERT INTO learning_candidates(algorithm,fingerprint,report)
 SELECT $1,fingerprint,$3 FROM learning_snapshot WHERE fingerprint=$2
 ON CONFLICT(algorithm,fingerprint) DO UPDATE SET report=excluded.report,created_at=statement_timestamp()`, ShadowAlgorithm, fp, raw)
	if err != nil {
		return ShadowReport{}, err
	}
	if tag.RowsAffected() != 1 {
		return ShadowReport{}, ErrConflict
	}
	return out, nil
}
