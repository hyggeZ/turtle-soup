package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
	"turtle-soup/internal/account"
	"turtle-soup/internal/agent"
	"turtle-soup/internal/aiexec"
	"turtle-soup/internal/creator"
	"turtle-soup/internal/harness"
	"turtle-soup/internal/learning"
	"turtle-soup/internal/playtest"
	"turtle-soup/internal/puzzleqa"
)

func registerCreator(router *gin.Engine, db *pgxpool.Pool, auth *account.Handler, host agent.Decider, reviewer, compactReviewer puzzleqa.Reviewer) func() {
	search := creator.Search{Filter: learning.Store{DB: db}, Catalog: creator.PGCatalog{DB: db}}
	base, model, key := env("EMBEDDING_BASE_URL"), env("EMBEDDING_MODEL"), env("EMBEDDING_API_KEY")
	if base != "" && model != "" && key != "" {
		if embedding := creator.NewHTTPEmbedding(base, model, key); embedding != nil {
			search.Embedding = embedding
			search.Index = creator.ReferenceIndex{DB: db, Space: creator.EmbeddingSpace(base, model)}
			if model == "text-embedding-v4" {
				search.MinSimilarity = creator.DefaultV4Similarity
			}
			if minimum, err := strconv.ParseFloat(env("EMBEDDING_MIN_SIMILARITY"), 64); err == nil && minimum >= 0 && minimum <= 1 {
				search.MinSimilarity = minimum
			}
			if model == "text-embedding-v4" && search.MinSimilarity == creator.DefaultV4Similarity {
				search.EvidenceFloor = creator.DefaultV4EvidenceFloor
				search.CombineEvidence = true
				search.CheckTopic = true
			}
		}
	}
	if command, catalogURL := env("CREATOR_MCP_COMMAND"), env("CATALOG_DATABASE_URL"); filepath.IsAbs(command) && catalogURL != "" {
		search.MCP = creator.NewCatalogMCP(func() *exec.Cmd {
			child := exec.Command(command)
			child.Env = []string{"CATALOG_DATABASE_URL=" + catalogURL}
			return child
		})
	}
	service := creator.Service{Model: creatorModel(), Reviewer: reviewer, ReviewFallback: compactReviewer, Search: search}
	creator.Handler{Auth: auth, Service: service, Runs: creator.NewRunStore(db)}.Register(router)
	flow := playtest.Flow{Player: service.Model, Host: host, Reviewer: compactReviewer}
	jobs := playtest.Store{DB: db}
	playtest.Handler{Auth: auth, Store: jobs, Flow: flow}.Register(router)
	stop := playtest.Start(context.Background(), jobs, flow)
	return func() {
		stop()
		if search.MCP != nil {
			search.MCP.Close()
		}
	}
}

// 双进程主站的创作编排使用专用配置，单进程仍可复用现有模型配置。
func creatorModel() harness.Model {
	if env("CREATOR_ENABLED") != "true" {
		return nil
	}
	return harness.ChatProvider{Provider: aiexec.NewCreatorProviderFromEnv()}
}

func env(name string) string { return strings.TrimSpace(os.Getenv(name)) }
