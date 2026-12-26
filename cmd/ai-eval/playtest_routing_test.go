package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"turtle-soup/internal/aiexec"
	"turtle-soup/internal/playtest"
)

// Exercise the CLI through both HTTP routes, including all six checkpoint stages.
func TestPlaytestModelRouting(t *testing.T) {
	var plans, judgments, reviews atomic.Int32
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req aiexec.ChatRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req.Messages) != 2 {
			t.Error("invalid model request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		input := req.Messages[1].Content
		var content string
		switch r.URL.Path {
		case "/author/chat/completions":
			plans.Add(1)
			if req.Model != "author-model" || req.ReasoningEffort != "none" || r.Header.Get("Authorization") != "Bearer author-fixture" {
				t.Error("blind player did not use creator settings")
			}
			var public map[string]string
			if json.Unmarshal([]byte(input), &public) != nil || len(public) != 2 || public["title"] == "" || public["surface"] == "" {
				t.Error("blind player must receive only the title and surface")
			}
			content = `{"questions":["有人在场吗？","时间重要吗？","是意外吗？"],"guess":"设备定时启动。"}`
		case "/host/chat/completions":
			if req.Model != "host-model" || req.ReasoningEffort != "low" || r.Header.Get("Authorization") != "Bearer host-fixture" {
				t.Error("judgment or review used creator credentials")
			}
			var data struct{ Input string }
			if json.Unmarshal([]byte(input), &data) != nil {
				t.Error("invalid host payload")
			}
			switch data.Input {
			case "":
				reviews.Add(1)
				content = `{"verdict":"pass","issues":[]}`
			case "设备定时启动。":
				judgments.Add(1)
				content = `{"result":"不完整"}`
			default:
				judgments.Add(1)
				content = `{"result":"无关"}`
			}
		default:
			t.Error("unexpected endpoint")
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{
			"finish_reason": "stop", "message": map[string]string{"role": "assistant", "content": content},
		}}})
	}))
	defer mock.Close()
	t.Setenv("DASHSCOPE_API_KEY", "host-fixture")
	t.Setenv("QWEN_MODEL", "host-model")
	t.Setenv("QWEN_BASE_URL", mock.URL+"/host")
	t.Setenv("QWEN_REASONING_EFFORT", "low")
	t.Setenv("CREATOR_API_KEY", "author-fixture")
	t.Setenv("CREATOR_MODEL", "author-model")
	t.Setenv("CREATOR_BASE_URL", mock.URL+"/author")
	t.Setenv("CREATOR_REASONING_EFFORT", "none")
	t.Setenv("CREATOR_ENABLED", "false")
	var out bytes.Buffer
	if err := runPlaytests([]string{"-synthetic"}, &out); err != nil {
		t.Fatal(err)
	}
	var report struct {
		Model, PlayerModel, ReasoningEffort, PlayerReasoningEffort string
		Items                                                      []struct {
			Completed       bool
			UnresolvedSteps int
			Steps           []playtest.Event
		}
	}
	if json.Unmarshal(out.Bytes(), &report) != nil || report.Model != "host-model" || report.PlayerModel != "author-model" ||
		report.ReasoningEffort != "low" || report.PlayerReasoningEffort != "none" || strings.Contains(out.String(), "-fixture") {
		t.Fatal("report must distinguish models without exposing credentials")
	}
	if len(report.Items) != 2 || plans.Load() != 2 || judgments.Load() != 8 || reviews.Load() != 2 {
		t.Fatalf("unexpected calls: plan=%d judgment=%d review=%d", plans.Load(), judgments.Load(), reviews.Load())
	}
	for _, item := range report.Items {
		if !item.Completed || item.UnresolvedSteps != 0 || len(item.Steps) != 6 ||
			item.Steps[0].Model != "author-model" || item.Steps[1].Model != "host-model" {
			t.Fatal("expected all six stages to complete with the assigned roles")
		}
	}
}
