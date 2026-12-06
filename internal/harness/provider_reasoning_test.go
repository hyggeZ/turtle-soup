package harness

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"turtle-soup/internal/aiexec"
)

func TestChatProviderCreatorReasoningEffort(t *testing.T) {
	for _, config := range []struct {
		name   string
		effort string
		tools  []Definition
	}{
		{name: "provider default", tools: []Definition{{Name: "read_draft", Parameters: json.RawMessage("{}")}}},
		{name: "explicit no reasoning", effort: "none"},
	} {
		t.Run(config.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body map[string]json.RawMessage
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Errorf("decode request: %v", err)
				}
				effort, configured := body["reasoning_effort"]
				if configured != (config.effort != "") || (configured && string(effort) != `"none"`) {
					t.Errorf("unexpected reasoning effort %s", effort)
				}
				_, hasFormat := body["response_format"]
				_, hasTools := body["tools"]
				if hasFormat == hasTools || hasTools != (len(config.tools) > 0) {
					t.Errorf("expected tools or JSON response mode")
				}
				_, _ = w.Write([]byte(`{"choices":[{"finish_reason":"stop","message":{"content":"{\"advice\":\"完成\"}"}}]}`))
			}))
			defer server.Close()

			provider := ChatProvider{Provider: &aiexec.Provider{
				Key: "fixture", BaseURL: server.URL, Client: server.Client(), Model: "fixture", ReasoningEffort: config.effort,
			}}
			reply, err := provider.Next(t.Context(), []Message{{Role: "user", Content: "返回 JSON"}}, config.tools)
			if err != nil || !json.Valid([]byte(reply.Message.Content)) {
				t.Fatalf("invalid structured result: %v", err)
			}
		})
	}
}
