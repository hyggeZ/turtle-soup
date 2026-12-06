package main

import (
	"context"
	"os"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
	"turtle-soup/internal/account"
	"turtle-soup/internal/agent"
	"turtle-soup/internal/aiexec"
	"turtle-soup/internal/creator"
	"turtle-soup/internal/harness"
	"turtle-soup/internal/playtest"
	"turtle-soup/internal/puzzleqa"
)

func registerCreator(router *gin.Engine, db *pgxpool.Pool, auth *account.Handler, host *agent.Qwen, reviewer puzzleqa.Reviewer) func() {
	search := creator.Search{Catalog: creator.PGCatalog{DB: db}}
	base, model, key := env("EMBEDDING_BASE_URL"), env("EMBEDDING_MODEL"), env("EMBEDDING_API_KEY")
	if base != "" && model != "" && key != "" {
		if embedding := creator.NewHTTPEmbedding(base, model, key); embedding != nil {
			search.Embedding = embedding
			search.Index = creator.ReferenceIndex{DB: db, Space: creator.EmbeddingSpace(base, model)}
		}
	}
	service := creator.Service{Model: creatorModel(), Reviewer: reviewer, Search: search}
	creator.Handler{Auth: auth, Service: service, Runs: creator.RunStore{DB: db}}.Register(router)
	flow := playtest.Flow{Player: service.Model, Host: host, Reviewer: puzzleqa.NewPlaytestQwen(host)}
	jobs := playtest.Store{DB: db}
	playtest.Handler{Auth: auth, Store: jobs, Flow: flow}.Register(router)
	return playtest.Start(context.Background(), jobs, flow)
}

// 双进程主站的创作编排使用专用配置，单进程仍可复用现有模型配置。
func creatorModel() harness.Model {
	if env("CREATOR_ENABLED") != "true" {
		return nil
	}
	provider := aiexec.NewProviderFromEnv()
	if key := env("CREATOR_API_KEY"); key != "" {
		provider.Key = key
	}
	if base := env("CREATOR_BASE_URL"); base != "" {
		provider.BaseURL = base
	}
	if model := env("CREATOR_MODEL"); model != "" {
		provider.Model = model
	}
	if effort := env("CREATOR_REASONING_EFFORT"); effort != "" {
		provider.ReasoningEffort = effort
	}
	return harness.ChatProvider{Provider: provider}
}

func env(name string) string { return strings.TrimSpace(os.Getenv(name)) }
