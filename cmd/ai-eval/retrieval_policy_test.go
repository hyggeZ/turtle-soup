package main

import (
	"bytes"
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
)

func TestRetrievalHoldoutGate(t *testing.T) {
	ok := retrievalSummary{Queries: 26, LabeledQueries: 14, NegativeQueries: 12, MeanRecall: 1, HitAt1: 14, NegativeHits: 0, Returned: 20, Relevant: 14}
	if err := retrievalGates["holdout"].check(ok); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*retrievalSummary){
		"extra candidates": func(s *retrievalSummary) { s.Returned++ },
		"lost positives":   func(s *retrievalSummary) { s.LabeledQueries-- },
		"lost negatives":   func(s *retrievalSummary) { s.NegativeQueries-- },
		"recall":           func(s *retrievalSummary) { s.MeanRecall = 0.99 },
		"rank":             func(s *retrievalSummary) { s.HitAt1-- },
		"false hits":       func(s *retrievalSummary) { s.NegativeHits++ },
		"silent fallback":  func(s *retrievalSummary) { s.Fallback++ },
	} {
		t.Run(name, func(t *testing.T) {
			s := ok
			change(&s)
			if retrievalGates["holdout"].check(s) == nil {
				t.Fatal("regression accepted")
			}
		})
	}
}

type fakeVectors [][]float64

func (v fakeVectors) Embed(context.Context, []string) ([][]float64, error) { return v, nil }

func TestBatchVectorValidation(t *testing.T) {
	for _, v := range []fakeVectors{nil, {{1}}, {{0, 0}}, {{math.NaN(), 1}}, {{1, math.Inf(1)}}} {
		if _, err := embedBatches(t.Context(), v, []string{"query"}, 2); err == nil {
			t.Fatalf("bad vector accepted: %v", v)
		}
	}
	f, err := freezeQueries(t.Context(), fakeVectors{{1, 0}}, []queryCase{{query: " ABC "}}, 2)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.Embed(t.Context(), []string{"abc"}); err != nil {
		t.Fatal(err)
	}
	if _, err = f.Embed(t.Context(), []string{"other"}); err == nil {
		t.Fatal("unknown query reused a vector")
	}
}

func TestRetrievalCLIReusesQueriesAndKeepsFailedReport(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var body struct {
			Input []string `json:"input"`
		}
		if json.NewDecoder(r.Body).Decode(&body) != nil || len(body.Input) == 0 || len(body.Input) > 8 {
			t.Error("invalid batch size")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		data := make([]map[string]any, len(body.Input))
		for i := range data {
			data[i] = map[string]any{"index": i, "embedding": []float64{1, 0}}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	defer server.Close()
	t.Setenv("EMBEDDING_BASE_URL", server.URL+"/v1")
	t.Setenv("EMBEDDING_MODEL", "fixture")
	t.Setenv("EMBEDDING_API_KEY", "fixture")
	var out bytes.Buffer
	for _, args := range [][]string{
		{"-anchor", "NaN"}, {"-anchor", "0"}, {"-anchor", "1.01"}, {"-freeze-queries"}, {"-check", "-suite", "development", "-embedding"},
		{"-suite", "holdout", "-check", "-embedding", "-freeze-queries"},
		{"-suite", "holdout", "-check", "-embedding", "-thresholds", "0.4,0.5"},
	} {
		if runRetrieval(args, &out) == nil || calls.Load() != 0 {
			t.Fatalf("invalid args called provider: %v", args)
		}
	}
	if err := runRetrieval([]string{"-suite", "holdout", "-embedding", "-thresholds", "0.4,0.45,0.5", "-freeze-queries"}, &out); err != nil {
		t.Fatal(err)
	}
	var report struct {
		Timing  string             `json:"timingScope"`
		Summary []retrievalSummary `json:"summary"`
	}
	// 14 documents in two batches, 26 queries in four. Policies must not trigger more calls.
	if err := json.Unmarshal(out.Bytes(), &report); err != nil || report.Timing != "local_frozen_queries" || len(report.Summary) != 4 || calls.Load() != 6 {
		t.Fatalf("frozen evaluation: calls=%d report=%+v err=%v", calls.Load(), report, err)
	}
	for _, s := range report.Summary {
		if s.Fallback != 0 {
			t.Fatalf("lost vectors: %+v", s)
		}
	}
	calls.Store(0)
	out.Reset()
	err := runRetrieval([]string{"-suite", "holdout", "-embedding", "-check"}, &out)
	if err == nil || json.Unmarshal(out.Bytes(), &report) != nil || report.Timing != "live_query_embedding" ||
		len(report.Summary) != 2 || report.Summary[1].NegativeHits != 12 || calls.Load() != 28 {
		t.Fatalf("expected rejected report: calls=%d report=%+v err=%v", calls.Load(), report, err)
	}
}

func TestRecordedRetrievalGateDecisions(t *testing.T) {
	raw, err := os.ReadFile("../../docs/engineering/evidence/rag-anchor-comparison.json")
	if err != nil {
		t.Fatal(err)
	}
	var evidence struct {
		StrictGates []struct {
			Suite string `json:"suite"`
			retrievalSummary
		} `json:"strictGates"`
	}
	if err := json.Unmarshal(raw, &evidence); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, s := range evidence.StrictGates {
		name := strings.TrimPrefix(s.Suite, "public-reference-")
		gate, ok := retrievalGates[name]
		if !ok || seen[name] {
			t.Fatal("unknown or duplicate gate", name)
		}
		seen[name] = true
		err := gate.check(s.retrievalSummary)
		if name == "transfer" {
			if err == nil || s.NegativeHits != 5 {
				t.Fatal("historical stress failure lost")
			}
		} else if err != nil {
			t.Error(name, err)
		}
	}
	for _, name := range []string{"holdout", "multi", "audit", "transfer"} {
		if !seen[name] {
			t.Fatalf("missing historical report: %s", name)
		}
	}
}

func TestTopicEvidenceRecordsFailuresWithoutLosingPositiveCandidates(t *testing.T) {
	raw, err := os.ReadFile("../../docs/engineering/evidence/rag-topic-comparison.json")
	if err != nil {
		t.Fatal(err)
	}
	var results struct {
		Suites []struct {
			Suite, SuiteSha256, AfterTiming string
			Before, After                   retrievalSummary
			FalseReturns                    map[string][]int64
			MissingRecall                   []string
		}
	}
	if err := json.Unmarshal(raw, &results); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, r := range results.Suites {
		if seen[r.Suite] || r.Before.HitAt1 != r.After.HitAt1 || r.Before.MeanRecall != r.After.MeanRecall ||
			r.Before.Relevant != r.After.Relevant || r.After.Fallback != 0 || r.After.NegativeHits > r.Before.NegativeHits ||
			r.After.NegativeHits != len(r.FalseReturns) || (r.After.MeanRecall == 1) != (len(r.MissingRecall) == 0) {
			t.Fatalf("inconsistent comparison %s", r.Suite)
		}
		seen[r.Suite] = true
		if r.Suite == "development" {
			continue
		}
		gate, ok := retrievalGates[r.Suite]
		if !ok || gate.digest != r.SuiteSha256 || r.AfterTiming != "live_query_embedding" {
			t.Fatal(r.Suite)
		}
		wantFailure := r.Suite == "events" || r.Suite == "paraphrase" || r.Suite == "contrast"
		if (gate.check(r.After) != nil) != wantFailure {
			t.Fatalf("wrong gate decision for %s", r.Suite)
		}
	}
	for name := range retrievalGates {
		if !seen[name] {
			t.Fatal("missing gate", name)
		}
	}
}
