package creator

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

func TestEmbeddingHTTPProtocol(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/v1/embeddings" || r.Header.Get("Authorization") != "Bearer fixture" {
			t.Error("invalid embedding request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var body struct {
			Model string   `json:"model"`
			Input []string `json:"input"`
		}
		if json.NewDecoder(r.Body).Decode(&body) != nil || body.Model != "embedding-fixture" ||
			!slices.Equal(body.Input, []string{"钟表", "公开汤面"}) {
			t.Error("invalid embedding body")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		fmt.Fprint(w, `{"data":[{"index":1,"embedding":[0,1]},{"index":0,"embedding":[1,0]}]}`)
	}))
	defer server.Close()
	adapter := NewHTTPEmbedding(server.URL+"/v1", "embedding-fixture", "fixture")
	vectors, err := adapter.Embed(t.Context(), []string{"钟表", "公开汤面"})
	if err != nil || len(vectors) != 2 || !slices.Equal(vectors[0], []float64{1, 0}) || !slices.Equal(vectors[1], []float64{0, 1}) {
		t.Fatalf("vectors=%v err=%v", vectors, err)
	}
	if NewHTTPEmbedding("http://public.example/v1", "embedding-fixture", "fixture") != nil {
		t.Fatal("a remote plaintext endpoint must not receive credentials")
	}
}
