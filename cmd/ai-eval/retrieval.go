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
	set := flags.String("suite", "v2", "冻结题集：v2、development、holdout、challenge、multi、audit、transfer、events、paraphrase、contrast")
	topic := flags.Bool("topic", true, "复核长查询是否仅命中主体")
	evidence := flags.Bool("evidence", false, "要求语义强匹配或字面交叉证据")
	joint := flags.Bool("joint", true, "两条独立证据可共同支持较长查询")
	anchor := flags.Float64("anchor", creator.DefaultV4EvidenceFloor, "整次查询所需余弦证据下限，仅对 -evidence 生效")
	similarities := flags.String("thresholds", "0", "逗号分隔的余弦阈值，0 保留原始融合")
	freeze := flags.Bool("freeze-queries", false, "预取并复用查询向量，只计本地排序耗时")
	check := flags.Bool("check", false, "按冻结题集验收真实向量检索，未达标时输出报告后返回失败")
	if flags.Parse(args) != nil || flags.NArg() != 0 {
		return errors.New("检索评测参数无效")
	}
	if math.IsNaN(*anchor) || *anchor <= 0 || *anchor > 1 {
		return errors.New("证据阈值须大于 0 且不超过 1")
	}
	if *freeze && !*withEmbedding {
		return errors.New("预取查询向量需要 -embedding")
	}
	if *check {
		*evidence = true
		if _, ok := retrievalGates[*set]; !ok || !*withEmbedding || *freeze || strings.Contains(*similarities, ",") {
			return errors.New("检索验收需要 holdout、multi、audit、transfer、events、paraphrase 或 contrast 题集、-embedding 和单一实测阈值")
		}
		explicit := false
		flags.Visit(func(f *flag.Flag) { explicit = explicit || f.Name == "thresholds" })
		if !explicit {
			*similarities = strconv.FormatFloat(creator.DefaultV4Similarity, 'f', -1, 64)
		}
	}
	corpus, tests := referenceCorpus, referenceQueries
	switch *set {
	case "v2":
	case "development":
		tests = append(slices.Clone(referenceQueries), referenceDevelopmentNegatives...)
	case "holdout":
		corpus, tests = referenceHoldoutCorpus, referenceHoldoutQueries
	case "multi":
		corpus, tests = challengeCorpus, append(slices.Clone(challengeQueries), secondaryQueries...)
	case "audit":
		corpus, tests = auditCorpus, auditQueries
	case "transfer":
		corpus, tests = transferCorpus, transferQueries
	case "events":
		corpus, tests = eventCorpus, eventQueries
	case "paraphrase":
		corpus, tests = eventCorpus, paraphraseQueries
	case "contrast":
		corpus, tests = contrastCorpus, contrastQueries
	case "challenge":
		corpus, tests = challengeCorpus, challengeQueries
	default:
		return errors.New("未知的检索题集")
	}
	rawCorpus, _ := json.Marshal(corpus)
	fingerprint := sha256.New()
	_, _ = fingerprint.Write(rawCorpus)
	for _, item := range tests {
		line, _ := json.Marshal([]any{item.id, item.query, item.expected})
		_, _ = fingerprint.Write(line)
	}
	digest := fmt.Sprintf("%x", fingerprint.Sum(nil))
	if *check && digest != retrievalGates[*set].digest {
		return errors.New("留出集内容或标签已变，请重新核验基线")
	}
	if *evidence && !*withEmbedding {
		return errors.New("证据筛选需要 -embedding")
	}
	search := creator.Search{Catalog: corpus}
	if *evidence {
		search.EvidenceFloor = *anchor
		search.CombineEvidence = *joint
		search.CheckTopic = *topic
	}
	policies := []float64{-1}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	embeddingModel := ""
	timing := "local_keyword"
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
		timing = "live_query_embedding"
		documents := make([]string, len(corpus))
		for i, item := range corpus {
			documents[i] = item.Title + "\n" + item.Surface
		}
		vectors, err := embedBatches(ctx, embedding, documents, 0)
		if err != nil {
			return fmt.Errorf("预取题库向量失败: %w", err)
		}
		search.Index = evalVectorIndex{corpus: corpus, vectors: vectors}
		if *freeze {
			timing = "local_frozen_queries"
			search.Embedding, err = freezeQueries(ctx, embedding, tests, len(vectors[0]))
			if err != nil {
				return fmt.Errorf("预取查询向量失败: %w", err)
			}
		}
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
	report := struct {
		Suite           string             `json:"suite"`
		Fingerprint     string             `json:"suiteSha256"`
		Documents       int                `json:"documents"`
		Embedding       string             `json:"embeddingModel,omitempty"`
		Timing          string             `json:"timingScope"`
		CombineEvidence bool               `json:"combineEvidence,omitempty"`
		CheckTopic      bool               `json:"checkTopic"`
		EvidenceFloor   float64            `json:"evidenceFloor,omitempty"`
		RequireEvidence bool               `json:"requireEvidence"`
		Summary         []retrievalSummary `json:"summary"`
		Items           []item             `json:"items"`
	}{Suite: "public-reference-" + *set, Fingerprint: digest, Documents: len(corpus), Embedding: embeddingModel, Timing: timing, RequireEvidence: *evidence, EvidenceFloor: search.EvidenceFloor, CombineEvidence: search.CombineEvidence}
	report.CheckTopic = search.CheckTopic
	for _, minimum := range policies {
		semantic := minimum >= 0
		total := retrievalSummary{Mode: "keyword", Queries: len(tests)}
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
	if err := encoder.Encode(report); err != nil {
		return err
	}
	if *check {
		return retrievalGates[*set].check(report.Summary[len(report.Summary)-1])
	}
	return nil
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
