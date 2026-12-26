package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"time"

	"turtle-soup/internal/creator"
)

// This exporter is intentionally closed over synthetic fixtures. There is no
// database URL, file import or way to include a user's query in a cloud batch.
type trainingQuery struct {
	ID        string  `json:"id"`
	Text      string  `json:"text"`
	Expected  []int64 `json:"expected"`
	Retrieved []int64 `json:"retrieved"`
}
type trainingSet struct {
	Name      string          `json:"name"`
	Documents evalCatalog     `json:"documents"`
	Queries   []trainingQuery `json:"queries"`
}
type trainingData struct {
	Schema      string        `json:"schema"`
	Model       string        `json:"embedding"`
	Sets        []trainingSet `json:"sets"`
	Fingerprint string        `json:"sha256"`
}

// Held out alongside challenge. Several stories can satisfy each query.
// Keep secondary positives in the gate even if every top hit is correct.
var secondaryQueries = []queryCase{
	{"recurring-signal", "反复出现的信号，商场旋转门定时转动或列车经过时放飞气球", []int64{201, 206}},
	{"silent-event", "刻意的沉默使人得出结论，录音无声或者裁判没有吹哨", []int64{207, 212}},
	{"missing-writing", "字迹消失的奖状，或者空白的菜单也能让人读懂", []int64{202, 204}},
	{"time-paper", "从纸面日期发现异常，明信片的邮戳或图书馆借书卡的日期", []int64{203, 210}},
	{"objects-recovered", "找到了失物却令人不安，失物招领处的雨伞或拼图中失踪的人", []int64{208, 211}},
	{"physical-tricks", "反常的物理现象，冷藏出现签名或吹灭没有点燃的蜡烛", []int64{202, 209}},
}

func learningSet(ctx context.Context, e creator.Embedder, name string, docs evalCatalog, queries []queryCase) (trainingSet, error) {
	set := trainingSet{Name: name, Documents: docs}
	texts := make([]string, len(docs))
	for i, doc := range docs {
		texts[i] = doc.Title + "\n" + doc.Surface
	}
	vectors, err := embedBatches(ctx, e, texts, 0)
	if err != nil {
		return set, err
	}
	frozen, err := freezeQueries(ctx, e, queries, len(vectors[0]))
	if err != nil {
		return set, err
	}
	// Keep inference comparisons pinned to the exact first-round retrieval policy.
	search := creator.Search{Catalog: docs, Index: evalVectorIndex{corpus: docs, vectors: vectors}, Embedding: frozen, MinSimilarity: creator.DefaultV4Similarity, EvidenceFloor: 0.45}
	for _, q := range queries {
		out, err := search.Find(ctx, q.query, true)
		if err != nil || out.Mode != "hybrid_index" {
			return set, fmt.Errorf("%s/%s 向量检索降级或失败", name, q.id)
		}
		row := trainingQuery{ID: q.id, Text: q.query, Expected: append([]int64{}, q.expected...), Retrieved: []int64{}}
		for _, item := range out.References {
			row.Retrieved = append(row.Retrieved, item.ID)
		}
		set.Queries = append(set.Queries, row)
	}
	return set, nil
}

func learningExport(ctx context.Context, e creator.Embedder, stdout io.Writer, audit bool) error {
	d := trainingData{Schema: "synthetic-reference-v1", Model: "text-embedding-v4"}
	parts := []struct {
		name  string
		docs  evalCatalog
		tests []queryCase
	}{
		{"train", referenceCorpus, append(slices.Clone(referenceQueries), referenceDevelopmentNegatives...)},
		{"validation", referenceHoldoutCorpus, referenceHoldoutQueries},
		{"test", challengeCorpus, append(slices.Clone(challengeQueries), secondaryQueries...)},
	}
	if audit {
		parts[1].tests = append(slices.Clone(referenceHoldoutQueries), calibrationMulti...)
		parts[2].docs, parts[2].tests = auditCorpus, auditQueries
	}
	for _, part := range parts {
		set, err := learningSet(ctx, e, part.name, part.docs, part.tests)
		if err != nil {
			return err
		}
		d.Sets = append(d.Sets, set)
	}
	raw, err := json.Marshal(d.Sets)
	if err != nil {
		return err
	}
	d.Fingerprint = fmt.Sprintf("%x", sha256.Sum256(raw))
	return json.NewEncoder(stdout).Encode(d)
}

func runLearningData(args []string, stdout io.Writer) error {
	audit := len(args) == 1 && args[0] == "-audit"
	if len(args) != 0 && !audit {
		return errors.New("learning-data 仅使用内置合成题集")
	}
	base, model, key := os.Getenv("EMBEDDING_BASE_URL"), os.Getenv("EMBEDDING_MODEL"), os.Getenv("EMBEDDING_API_KEY")
	e := creator.NewHTTPEmbedding(base, model, key)
	if model != "text-embedding-v4" || e == nil || key == "" {
		return errors.New("需要配置 text-embedding-v4 向量服务")
	}
	ctx, stop := context.WithTimeout(context.Background(), 3*time.Minute)
	defer stop()
	return learningExport(ctx, e, stdout, audit)
}
