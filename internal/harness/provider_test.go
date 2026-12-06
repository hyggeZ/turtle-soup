package harness

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"turtle-soup/internal/aiexec"
)

func TestChatProviderReportsOutputLimit(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			ReasoningEffort string            `json:"reasoning_effort"`
			ResponseFormat  map[string]string `json:"response_format"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil ||
			body.ReasoningEffort != "none" || body.ResponseFormat["type"] != "json_object" {
			t.Errorf("reasoning and response format not sent: %+v %v", body, err)
		}
		_, _ = w.Write([]byte(`{"choices":[{"finish_reason":"length","message":{"content":"partial"}}]}`))
	}))
	defer server.Close()
	provider := ChatProvider{Provider: &aiexec.Provider{
		Key: "fixture", BaseURL: server.URL, Client: server.Client(), Model: "fixture", ReasoningEffort: "none",
	}}
	reply, err := provider.Next(t.Context(), []Message{{Role: "user", Content: "返回 JSON"}}, nil)
	if !errors.Is(err, aiexec.ErrOutputLimit) || reply.Message.Content != "" {
		t.Fatalf("partial response must be discarded and classified as truncated: %+v %v", reply, err)
	}
}
