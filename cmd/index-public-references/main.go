// index-public-references indexes explicitly selected batches of public puzzle excerpts.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"turtle-soup/internal/creator"
)

func main() {
	apply := flag.Bool("apply", false, "call the configured embedding provider and write vectors")
	limit := flag.Int("limit", 75, "maximum number of pending public puzzles")
	flag.Parse()
	if *limit < 1 || *limit > 500 || flag.NArg() != 0 {
		log.Fatal("limit must be between 1 and 500")
	}
	base := strings.TrimSpace(os.Getenv("EMBEDDING_BASE_URL"))
	model := strings.TrimSpace(os.Getenv("EMBEDDING_MODEL"))
	key := strings.TrimSpace(os.Getenv("EMBEDDING_API_KEY"))
	database := strings.TrimSpace(os.Getenv("DATABASE_URL"))
	if base == "" || model == "" || database == "" {
		log.Fatal("configure DATABASE_URL, EMBEDDING_BASE_URL and EMBEDDING_MODEL")
	}
	embed := creator.NewHTTPEmbedding(base, model, key)
	if embed == nil || (*apply && key == "") {
		log.Fatal("configure a valid embedding endpoint and key")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
	defer cancel()
	db, err := pgxpool.New(ctx, database)
	if err != nil {
		log.Fatal("database configuration unavailable")
	}
	defer db.Close()
	index := creator.ReferenceIndex{DB: db, Space: creator.EmbeddingSpace(base, model)}
	items, err := index.Pending(ctx, *limit)
	if err != nil {
		log.Fatal("cannot list index candidates; run database migrations first")
	}
	fmt.Printf("selected_public_puzzles=%d apply=%t\n", len(items), *apply)
	if !*apply {
		return
	}
	written := 0
	for start := 0; start < len(items); start += 8 {
		batch := items[start:min(start+8, len(items))]
		inputs := make([]string, len(batch))
		for i, item := range batch {
			inputs[i] = item.Title + "\n" + item.Surface
		}
		vectors, err := embed.Embed(ctx, inputs)
		if err != nil {
			log.Fatalf("embedding batch failed; %d vectors already committed", written)
		}
		count, err := index.Put(ctx, batch, vectors)
		if err != nil {
			log.Fatalf("cannot store batch; %d vectors already committed", written)
		}
		written += count
	}
	fmt.Printf("vectors_written=%d\n", written)
}
