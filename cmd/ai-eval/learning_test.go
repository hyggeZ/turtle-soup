package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"slices"
	"testing"
)

type constantEmbedding struct{}

func (constantEmbedding) Embed(_ context.Context, inputs []string) ([][]float64, error) {
	out := make([][]float64, len(inputs))
	for i := range out {
		out[i] = []float64{1, 0}
	}
	return out, nil
}
func TestLearningExport(t *testing.T) {
	var a, b bytes.Buffer
	for _, out := range []*bytes.Buffer{&a, &b} {
		if err := learningExport(t.Context(), constantEmbedding{}, out, false); err != nil {
			t.Fatal(err)
		}
	}
	if !bytes.Equal(a.Bytes(), b.Bytes()) {
		t.Fatal("unstable export")
	}
	var d trainingData
	if err := json.Unmarshal(a.Bytes(), &d); err != nil || len(d.Sets) != 3 || len(d.Fingerprint) != 64 {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for i, set := range d.Sets {
		if set.Name != []string{"train", "validation", "test"}[i] {
			t.Fatal(set.Name)
		}
		ids := map[int64]bool{}
		for _, doc := range set.Documents {
			if seen[doc.Surface] || ids[doc.ID] {
				t.Fatal("story leakage")
			}
			seen[doc.Surface] = true
			ids[doc.ID] = true
		}
		for _, q := range set.Queries {
			if seen[q.Text] || q.ID == "" {
				t.Fatal("query leakage")
			}
			seen[q.Text] = true
			for _, id := range append(slices.Clone(q.Expected), q.Retrieved...) {
				if !ids[id] {
					t.Fatal("foreign id", id)
				}
			}
		}
	}
	if err := learningExport(t.Context(), fakeVectors{}, &a, false); err == nil {
		t.Fatal("bad embedding accepted")
	}
	if err := runLearningData([]string{"external-file"}, &b); err == nil {
		t.Fatal("arbitrary input")
	}
}

func TestShadowReplayRejectsManipulation(t *testing.T) {
	set := trainingSet{Queries: []trainingQuery{{ID: "x", Expected: []int64{1, 2}, Retrieved: []int64{1, 2, 3}}}}
	y, n := true, false
	low, high, cut := .1, .9, .5
	pred := []prediction{{"x", 1, 1, &y, &low, nil}, {"x", 2, 2, &y, &high, nil}, {"x", 3, 3, &n, &low, nil}}
	r, err := replayExperiment(set, experiment{Threshold: &cut, TestCandidates: pred})
	if err != nil || !r.Eligible || r.Kept != 2 {
		t.Fatal(r, err)
	}
	for _, bad := range [][]prediction{pred[:2], append(slices.Clone(pred), pred[2]), {pred[0], pred[1], {"x", 3, 3, &y, &low, nil}}, {pred[0], pred[1], {"x", 3, 1, &n, &low, nil}}} {
		if _, err := replayExperiment(set, experiment{Threshold: &cut, TestCandidates: bad}); err == nil {
			t.Fatal("accepted bad scores")
		}
	}
	pred[1].Score = &low
	r, err = replayExperiment(set, experiment{Threshold: &cut, TestCandidates: pred})
	if err != nil || r.Eligible || len(r.Lost) != 1 {
		t.Fatal(r, err)
	}
	if err := verifyLearningReport(bytes.NewBufferString("{}"), &bytes.Buffer{}); err == nil {
		t.Fatal("missing digest")
	}
}

func TestFrozenLoRAReportIsBlocked(t *testing.T) {
	f, err := os.Open("../../docs/engineering/evidence/learning-lora-absolute.json")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out bytes.Buffer
	if err := verifyLearningReport(f, &out); err != errShadowBlocked {
		t.Fatalf("unexpected decision %v", err)
	}
	var stats struct{ LoRA replayStats }
	if err := json.Unmarshal(out.Bytes(), &stats); err != nil || stats.LoRA.Returned != 23 || stats.LoRA.SecondaryPositive != 4 || stats.LoRA.ErrorsAfter != 3 || len(stats.LoRA.Lost) != 0 {
		t.Fatal(out.String())
	}
}

func TestNewStoriesShadowGate(t *testing.T) {
	raw, err := os.ReadFile("../../docs/engineering/evidence/learning-lora-secondary.json")
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err = verifyLearningReport(bytes.NewReader(raw), &out); err != nil {
		t.Fatal(err)
	}
	var stats struct {
		Head, LoRA replayStats
		PreferLoRA bool
	}
	if err = json.Unmarshal(out.Bytes(), &stats); err != nil || stats.Head.ErrorsAfter != 7 || stats.LoRA.ErrorsAfter != 4 || stats.LoRA.SecondaryPositive != 8 || len(stats.LoRA.Lost) != 0 || !stats.PreferLoRA {
		t.Fatal(out.String())
	}
	var tampered map[string]any
	if err = json.Unmarshal(raw, &tampered); err != nil {
		t.Fatal(err)
	}
	tampered["lora"].(map[string]any)["testCandidates"].([]any)[0].(map[string]any)["probability"] = 0.01
	change, _ := json.Marshal(tampered)
	if err := verifyLearningReport(bytes.NewReader(change), &out); err == nil {
		t.Fatal("inconsistent probability accepted")
	}
}
