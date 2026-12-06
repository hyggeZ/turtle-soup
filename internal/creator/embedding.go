package creator

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"time"

	"turtle-soup/internal/aiexec"
)

type HTTPEmbedding struct {
	url, model, key string
	client          *http.Client
}

func NewHTTPEmbedding(base, model, key string) *HTTPEmbedding {
	endpoint := aiexec.SecureEmbeddingEndpoint(base)
	if endpoint == "" {
		return nil
	}
	return &HTTPEmbedding{
		url: endpoint, model: model, key: key,
		client: &http.Client{Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}
}

func (e *HTTPEmbedding) Embed(ctx context.Context, inputs []string) ([][]float64, error) {
	unavailable := errors.New("向量服务未返回可用结果")
	body, err := json.Marshal(map[string]any{"input": inputs, "model": e.model})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.url, bytes.NewReader(body))
	if err != nil {
		return nil, unavailable
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+e.key)
	resp, err := e.client.Do(req)
	if err != nil {
		return nil, unavailable
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, unavailable
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20+1))
	var result struct {
		Data []struct {
			Index     int       `json:"index"`
			Embedding []float64 `json:"embedding"`
		} `json:"data"`
	}
	if err != nil || len(raw) > 1<<20 || json.Unmarshal(raw, &result) != nil || len(result.Data) != len(inputs) || len(inputs) == 0 {
		return nil, unavailable
	}
	vectors := make([][]float64, len(inputs))
	dim := len(result.Data[0].Embedding)
	if dim < 1 || dim > 4096 {
		return nil, unavailable
	}
	for _, row := range result.Data {
		if row.Index < 0 || row.Index >= len(inputs) || vectors[row.Index] != nil || len(row.Embedding) != dim {
			return nil, unavailable
		}
		for _, value := range row.Embedding {
			if math.IsNaN(value) || math.IsInf(value, 0) || math.Abs(value) > 10000 {
				return nil, unavailable
			}
		}
		vectors[row.Index] = row.Embedding
	}
	return vectors, nil
}
