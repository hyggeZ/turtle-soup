package main

import (
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"slices"
)

//go:embed testdata/learning-reference.json
var learningFixture []byte

//go:embed testdata/learning-audit.json
var auditFixture []byte

type prediction struct {
	Query       string
	Doc         int64
	Rank        int
	Expected    *bool
	Score       *float64
	Probability *float64
}

type experiment struct {
	Mode           string
	Threshold      *float64
	TestCandidates []prediction
}

type replayStats struct {
	Returned          int      `json:"returned"`
	Kept              int      `json:"kept"`
	ErrorsBefore      int      `json:"errorsBefore"`
	ErrorsAfter       int      `json:"errorsAfter"`
	SecondaryPositive int      `json:"secondaryPositive"`
	Lost              []string `json:"lost"`
	Eligible          bool     `json:"eligibleForShadow"`
}

// This is a replay gate, not an attestation of the model's provenance. Ignore
// the training script's aggregate metrics and recompute from individual scores.
func replayExperiment(test trainingSet, model experiment) (replayStats, error) {
	out := replayStats{Lost: []string{}}
	if model.Threshold == nil || *model.Threshold < 0 || *model.Threshold > 1 {
		return out, errors.New("阈值无效")
	}
	type key struct {
		q string
		d int64
	}
	scores := map[key]prediction{}
	for _, p := range model.TestCandidates {
		k := key{p.Query, p.Doc}
		if _, exists := scores[k]; exists || p.Score == nil || p.Expected == nil || *p.Score < 0 || *p.Score > 1 {
			return out, errors.New("候选重复或评分无效")
		}
		scores[k] = p
	}
	for _, q := range test.Queries {
		var first float64
		for i, id := range q.Retrieved {
			k := key{q.ID, id}
			p, ok := scores[k]
			relevant := slices.Contains(q.Expected, id)
			if !ok || p.Rank != i+1 || *p.Expected != relevant {
				return out, fmt.Errorf("候选次序、标签或编号不一致 %s/%d", q.ID, id)
			}
			if model.Mode != "" {
				if p.Probability == nil || *p.Probability < 0 || *p.Probability > 1 {
					return out, errors.New("概率无效")
				}
				if i == 0 {
					first = *p.Probability
				}
				score := *p.Probability
				switch model.Mode {
				case "absolute":
				case "relative":
					score = (1 + score - first) / 2
				default:
					return out, errors.New("未知校准方式")
				}
				if math.Abs(*p.Score-score) > 1e-9 {
					return out, errors.New("校准评分与概率不符")
				}
			}
			delete(scores, k)
			out.Returned++
			if !relevant {
				out.ErrorsBefore++
			} else if i > 0 {
				out.SecondaryPositive++
			}
			if i == 0 || *p.Score >= *model.Threshold {
				out.Kept++
				if !relevant {
					out.ErrorsAfter++
				}
			} else if relevant {
				out.Lost = append(out.Lost, fmt.Sprintf("%s/%d", q.ID, id))
			}
		}
	}
	if len(scores) != 0 {
		return out, errors.New("报告出现未检索到的候选")
	}
	out.Eligible = out.SecondaryPositive > 0 && len(out.Lost) == 0 && out.ErrorsAfter < out.ErrorsBefore
	return out, nil
}

var errShadowBlocked = errors.New("候选没有通过影子评测门槛")

func runLearningCheck(args []string, out io.Writer) error {
	if len(args) != 1 {
		return errors.New("请提供单个离线训练报告路径")
	}
	f, err := os.Open(args[0])
	if err != nil {
		return err
	}
	defer f.Close()
	return verifyLearningReport(f, out)
}

func verifyLearningReport(src io.Reader, out io.Writer) error {
	var fixture trainingData
	if err := json.Unmarshal(learningFixture, &fixture); err != nil {
		return err
	}
	var report struct {
		DataSHA256 string
		TrainedOn  string
		Head, LoRA experiment
	}
	const maxReport = 2 << 20
	raw, err := io.ReadAll(io.LimitReader(src, maxReport+1))
	if err != nil || len(raw) > maxReport || json.Unmarshal(raw, &report) != nil {
		return errors.New("无法解析评测报告")
	}
	if report.DataSHA256 != fixture.Fingerprint {
		if report.TrainedOn != fixture.Fingerprint || report.Head.Mode == "" || report.LoRA.Mode == "" {
			return errors.New("未提供原始训练数据指纹或校准方法")
		}
		if err := json.Unmarshal(auditFixture, &fixture); err != nil {
			return err
		}
	}
	sets, _ := json.Marshal(fixture.Sets)
	if len(fixture.Sets) != 3 || fixture.Sets[2].Name != "test" || report.DataSHA256 != fixture.Fingerprint ||
		fixture.Fingerprint != fmt.Sprintf("%x", sha256.Sum256(sets)) {
		return errors.New("报告与冻结题集不一致")
	}
	head, err := replayExperiment(fixture.Sets[2], report.Head)
	if err != nil {
		return err
	}
	lora, err := replayExperiment(fixture.Sets[2], report.LoRA)
	if err != nil {
		return err
	}
	// A more expensive model must also beat a safe head-only alternative.
	pass := lora.Eligible && (!head.Eligible || lora.ErrorsAfter < head.ErrorsAfter)
	if err := json.NewEncoder(out).Encode(map[string]any{"dataSha256": fixture.Fingerprint, "head": head, "lora": lora, "preferLoRA": pass}); err != nil {
		return err
	}
	if !pass {
		return errShadowBlocked
	}
	return nil
}
