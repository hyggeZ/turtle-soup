package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"turtle-soup/internal/learning"
)

type shadowConfig struct{ python, base, adapter string }
type boundedScores struct{ buf bytes.Buffer }

func (b *boundedScores) Write(p []byte) (int, error) {
	if b.buf.Len()+len(p) > 64<<10 {
		return 0, errors.New("评分输出过大")
	}
	return b.buf.Write(p)
}

func (c shadowConfig) scores(ctx context.Context, pairs []learning.PublicPair) ([]float64, error) {
	raw, err := json.Marshal(pairs)
	if err != nil || len(pairs) == 0 || len(pairs) > 500 || len(raw) > 4<<20 {
		return nil, errors.New("样本不符合批量推理限制")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, c.python, "-B", "training/reference/shadow.py", "--base", c.base, "--adapter", c.adapter)
	cmd.Env = []string{"HF_HUB_OFFLINE=1", "TRANSFORMERS_OFFLINE=1", "PYTHONUTF8=1", "TOKENIZERS_PARALLELISM=false"}
	for _, k := range []string{"SYSTEMROOT", "WINDIR", "TEMP", "TMP", "HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "PATH"} {
		if v := os.Getenv(k); v != "" {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
	}
	var buf boundedScores
	cmd.Stdin = bytes.NewReader(raw)
	// Do not expose raw evidence in a traceback or process log.
	cmd.Stdout = &buf
	if err := cmd.Run(); err != nil {
		return nil, errors.New("离线评分失败，请核对虚拟环境、固定底座和模型参数")
	}
	var values []*float64
	if err := json.Unmarshal(buf.buf.Bytes(), &values); err != nil || len(values) != len(pairs) {
		return nil, errors.New("评分数量不匹配")
	}
	probs := make([]float64, len(values))
	for i, p := range values {
		if p == nil {
			return nil, errors.New("评分缺失")
		}
		probs[i] = *p
	}
	return probs, learning.Probabilities(probs, len(pairs))
}

func auditModel(ctx context.Context, score learning.Scorer, report experiment) (replayStats, error) {
	var fixture trainingData
	if err := json.Unmarshal(auditFixture, &fixture); err != nil {
		return replayStats{}, err
	}
	test := fixture.Sets[2]
	var inputs []learning.PublicPair
	for _, p := range report.TestCandidates {
		for _, q := range test.Queries {
			if q.ID != p.Query {
				continue
			}
			for _, d := range test.Documents {
				if d.ID == p.Doc {
					inputs = append(inputs, learning.PublicPair{Query: q.Text, Title: d.Title, Surface: d.Surface})
				}
			}
		}
	}
	probs, err := score(ctx, inputs)
	if err != nil {
		return replayStats{}, err
	}
	if err := learning.Probabilities(probs, len(report.TestCandidates)); err != nil {
		return replayStats{}, err
	}
	for i, p := range probs {
		item := &report.TestCandidates[i]
		if item.Probability == nil || math.Abs(*item.Probability-p) > 1e-5 {
			return replayStats{}, errors.New("本机预测与验收模型不一致")
		}
		item.Score = &probs[i]
		item.Probability = &probs[i]
	}
	return replayExperiment(test, report)
}

func runLearningShadow(args []string, out io.Writer) error {
	flags := flag.NewFlagSet("learning-shadow", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	c := shadowConfig{}
	flags.StringVar(&c.python, "python", "", "本地 Python 解释器路径")
	flags.StringVar(&c.base, "base", "", "底座目录")
	flags.StringVar(&c.adapter, "adapter", "", "已验证的 LoRA 目录")
	reviewed := flags.Bool("reviewed", false, "对已审核且授权的样本评分并写入汇总")
	if flags.Parse(args) != nil || flags.NArg() != 0 || c.python == "" || c.base == "" || c.adapter == "" {
		return errors.New("需要 -python、-base 和 -adapter 路径")
	}
	data, err := os.ReadFile(filepath.FromSlash("docs/engineering/evidence/learning-lora-secondary.json"))
	if err != nil {
		return err
	}
	if err = verifyLearningReport(bytes.NewReader(data), io.Discard); err != nil {
		return err
	}
	var report struct{ LoRA experiment }
	if err = json.Unmarshal(data, &report); err != nil || report.LoRA.Mode != "absolute" || report.LoRA.Threshold == nil || *report.LoRA.Threshold != 0.5315343642234802 {
		return errors.New("无法复现已验收的模型版本")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	stats, err := auditModel(ctx, c.scores, report.LoRA)
	if err != nil {
		return err
	}
	if !stats.Eligible {
		return errShadowBlocked
	}
	result := map[string]any{"model": learning.ShadowAlgorithm, "audit": stats}
	if *reviewed {
		url := os.Getenv("DATABASE_URL")
		if url == "" {
			return errors.New("未指定审核数据库")
		}
		db, err := pgxpool.New(ctx, url)
		if err != nil {
			return errors.New("无法连接审核数据库")
		}
		defer db.Close()
		summary, err := (learning.Store{DB: db}).Shadow(ctx, c.scores, *report.LoRA.Threshold)
		if err != nil {
			return errors.New("没有足够的正负标注、授权窗口已变更或影子评测不可用")
		}
		result["reviewed"] = summary
	}
	return json.NewEncoder(out).Encode(result)
}
