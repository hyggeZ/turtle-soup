package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"turtle-soup/internal/creator"
)

func runRetrieval(args []string, stdout io.Writer) error {
	flags := flag.NewFlagSet("retrieval", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	withEmbedding := flags.Bool("embedding", false, "添加真实向量服务对照")
	set := flags.String("suite", "v2", "冻结题集：v2、development、holdout")
	similarities := flags.String("thresholds", "0", "逗号分隔的余弦阈值，0 保留原始融合")
	if flags.Parse(args) != nil || flags.NArg() != 0 {
		return errors.New("检索评测参数无效")
	}
	corpus, tests := referenceCorpus, referenceQueries
	switch *set {
	case "v2":
	case "development":
		tests = append(slices.Clone(referenceQueries), referenceDevelopmentNegatives...)
	case "holdout":
		corpus, tests = referenceHoldoutCorpus, referenceHoldoutQueries
	default:
		return errors.New("未知的检索题集")
	}
	search := creator.Search{Catalog: corpus}
	policies := []float64{-1}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	embeddingModel := ""
	if *withEmbedding {
		for _, raw := range strings.Split(*similarities, ",") {
			minimum, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
			if err != nil || math.IsNaN(minimum) || minimum < 0 || minimum > 1 || len(policies) >= 10 || slices.Contains(policies, minimum) {
				return errors.New("余弦阈值须为 0 到 1 的有限数值，最多九档且不可重复")
			}
			policies = append(policies, minimum)
		}
		base, model, key := os.Getenv("EMBEDDING_BASE_URL"), os.Getenv("EMBEDDING_MODEL"), os.Getenv("EMBEDDING_API_KEY")
		if base == "" || model == "" || key == "" {
			return errors.New("未配置完整的向量服务")
		}
		embedding := creator.NewHTTPEmbedding(base, model, key)
		if embedding == nil {
			return errors.New("向量服务地址须使用 HTTPS，或使用本机测试地址")
		}
		search.Embedding = embedding
		embeddingModel = model
		index := evalVectorIndex{corpus: corpus}
		for i := 0; i < len(corpus); i += 8 {
			batch := corpus[i:min(i+8, len(corpus))]
			inputs := make([]string, len(batch))
			for j, item := range batch {
				inputs[j] = item.Title + "\n" + item.Surface
			}
			vectors, err := embedding.Embed(ctx, inputs)
			if err != nil {
				return errors.New("无法预先向量化原创题库")
			}
			index.vectors = append(index.vectors, vectors...)
		}
		search.Index = index
	}
	type item struct {
		ID        string   `json:"id"`
		Mode      string   `json:"mode"`
		Policy    string   `json:"policy"`
		Recall    *float64 `json:"recallAt5,omitempty"`
		Rank      int      `json:"firstRelevantRank,omitempty"`
		ElapsedUS int64    `json:"elapsedUs"`
		Returned  []int64  `json:"returnedIds"`
	}
	type summary struct {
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
	rawCorpus, _ := json.Marshal(corpus)
	fingerprint := sha256.New()
	_, _ = fingerprint.Write(rawCorpus)
	for _, item := range tests {
		line, _ := json.Marshal([]any{item.id, item.query, item.expected})
		_, _ = fingerprint.Write(line)
	}
	report := struct {
		Suite       string    `json:"suite"`
		Fingerprint string    `json:"suiteSha256"`
		Documents   int       `json:"documents"`
		Embedding   string    `json:"embeddingModel,omitempty"`
		Summary     []summary `json:"summary"`
		Items       []item    `json:"items"`
	}{Suite: "public-reference-" + *set, Fingerprint: fmt.Sprintf("%x", fingerprint.Sum(nil)), Documents: len(corpus), Embedding: embeddingModel}
	for _, minimum := range policies {
		semantic := minimum >= 0
		total := summary{Mode: "keyword", Queries: len(tests)}
		if semantic {
			total.Mode = "hybrid_index"
			search.MinSimilarity = minimum
		}
		if minimum > 0 {
			total.Mode = "hybrid_min_" + strconv.FormatFloat(minimum, 'f', -1, 64)
		}
		durations := make([]int64, 0, len(tests))
		for _, test := range tests {
			start := time.Now()
			result, err := search.Find(ctx, test.query, semantic)
			if err != nil {
				return err
			}
			next := item{ID: test.id, Mode: result.Mode, Policy: total.Mode, ElapsedUS: time.Since(start).Microseconds(), Returned: []int64{}}
			durations = append(durations, next.ElapsedUS)
			if semantic && result.Mode != "hybrid_index" {
				total.Fallback++
			}
			matched := 0
			for i, ref := range result.References {
				next.Returned = append(next.Returned, ref.ID)
				if slices.Contains(test.expected, ref.ID) {
					matched++
					if next.Rank == 0 {
						next.Rank = i + 1
					}
				}
			}
			total.Returned += len(next.Returned)
			total.Relevant += matched
			if next.Rank == 1 {
				total.HitAt1++
			}
			if len(test.expected) > 0 {
				ratio := float64(matched) / float64(len(test.expected))
				next.Recall = &ratio
				total.MeanRecall += ratio
				total.LabeledQueries++
				if next.Rank > 0 {
					total.MRR += 1 / float64(next.Rank)
				}
			} else {
				total.NegativeQueries++
				if len(next.Returned) > 0 {
					total.NegativeHits++
				}
			}
			report.Items = append(report.Items, next)
		}
		total.MeanRecall /= float64(total.LabeledQueries)
		total.MRR /= float64(total.LabeledQueries)
		slices.Sort(durations)
		total.P95US = durations[int(math.Ceil(float64(len(durations))*0.95))-1]
		report.Summary = append(report.Summary, total)
	}
	encoder := json.NewEncoder(stdout)
	encoder.SetIndent("", "  ")
	return encoder.Encode(report)
}

// Uses the same cosine and fusion semantics as production, without needing a database.
type evalVectorIndex struct {
	corpus  []creator.Reference
	vectors [][]float64
}

func (index evalVectorIndex) Nearest(ctx context.Context, query []float64, limit int) ([]creator.ScoredReference, error) {
	results := make([]creator.ScoredReference, 0, len(index.corpus))
	for i, vector := range index.vectors {
		if len(vector) != len(query) {
			return nil, errors.New("评测向量维度不一致")
		}
		dot, a, b := 0.0, 0.0, 0.0
		for j, value := range vector {
			dot += value * query[j]
			a += value * value
			b += query[j] * query[j]
		}
		if dot > 0 && a > 0 && b > 0 {
			results = append(results, creator.ScoredReference{Reference: index.corpus[i], Similarity: dot / math.Sqrt(a*b)})
		}
	}
	slices.SortStableFunc(results, func(a, b creator.ScoredReference) int {
		if a.Similarity > b.Similarity {
			return -1
		}
		if a.Similarity < b.Similarity {
			return 1
		}
		return 0
	})
	return results[:min(limit, len(results))], ctx.Err()
}
