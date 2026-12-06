package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"os"
	"slices"
	"time"

	"turtle-soup/internal/creator"
)

func runRetrieval(args []string, stdout io.Writer) error {
	flags := flag.NewFlagSet("retrieval", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	withEmbedding := flags.Bool("embedding", false, "添加真实向量服务对照")
	if flags.Parse(args) != nil || flags.NArg() != 0 {
		return errors.New("检索评测参数无效")
	}
	corpus := evalCatalog{
		{ID: 1, Title: "钟表店", Surface: "钟表每到正午都停止走动。店员却从不修理。"},
		{ID: 2, Title: "错过的列车", Surface: "女孩来到空荡荡的车站，却转身离开。"},
		{ID: 3, Title: "被锁的门", Surface: "门从里面锁着，窗户也没有打开。"},
		{ID: 4, Title: "考试结束", Surface: "教室的计时器突然停止工作，考生继续写卷。"},
		{ID: 5, Title: "相框上的人", Surface: "他认出了照片里的人，却把名字说错。"},
		{ID: 6, Title: "最后一分钟", Surface: "停电后，抽签机重启，屏幕倒计时归零。"},
	}
	tests := []struct {
		id, query string
		expected  []int64
	}{
		{"clock", "钟表 正午", []int64{1}},
		{"stopped-timer", "计时装置突然停下", []int64{1, 4}},
		{"station", "空车站 列车", []int64{2}},
		{"locked-room", "无法从外面进入的房间", []int64{3}},
		{"identification", "认错照片里的身份", []int64{5}},
	}
	search := creator.Search{Catalog: corpus}
	modes := []bool{false}
	if *withEmbedding {
		base, model, key := os.Getenv("EMBEDDING_BASE_URL"), os.Getenv("EMBEDDING_MODEL"), os.Getenv("EMBEDDING_API_KEY")
		if base == "" || model == "" || key == "" {
			return errors.New("未配置完整的向量服务")
		}
		embedding := creator.NewHTTPEmbedding(base, model, key)
		if embedding == nil {
			return errors.New("向量服务地址须使用 HTTPS，或使用本机测试地址")
		}
		search.Embedding = embedding
		modes = append(modes, true)
	}
	type item struct {
		ID        string  `json:"id"`
		Mode      string  `json:"mode"`
		Recall    float64 `json:"recallAt5"`
		Rank      int     `json:"firstRelevantRank,omitempty"`
		ElapsedMS int64   `json:"elapsedMs"`
		Returned  []int64 `json:"returnedIds"`
	}
	report := struct {
		Suite string `json:"suite"`
		Items []item `json:"items"`
	}{Suite: "public-reference-v1"}
	for _, semantic := range modes {
		for _, test := range tests {
			start := time.Now()
			result, err := search.Find(context.Background(), test.query, semantic)
			if err != nil {
				return err
			}
			next := item{ID: test.id, Mode: result.Mode, ElapsedMS: time.Since(start).Milliseconds(), Returned: []int64{}}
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
			next.Recall = float64(matched) / float64(len(test.expected))
			report.Items = append(report.Items, next)
		}
	}
	encoder := json.NewEncoder(stdout)
	encoder.SetIndent("", "  ")
	return encoder.Encode(report)
}
