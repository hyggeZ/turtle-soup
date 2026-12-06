// catalog-mcp provides a local, read-only MCP tool for the public puzzle catalog.
package main

import (
	"context"
	"log"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"turtle-soup/internal/creator"
)

func main() {
	url := os.Getenv("CATALOG_DATABASE_URL")
	if url == "" {
		log.Fatal("请配置 CATALOG_DATABASE_URL")
	}
	ctx := context.Background()
	start, cancel := context.WithTimeout(ctx, 5*time.Second)
	db, err := pgxpool.New(start, url)
	if err == nil {
		err = db.Ping(start)
	}
	cancel()
	if err != nil {
		log.Fatal("无法连接题库数据库")
	}
	defer db.Close()
	if err = creator.ServeMCP(ctx, os.Stdin, os.Stdout, creator.Search{Catalog: creator.PGCatalog{DB: db}}); err != nil {
		log.Fatal("MCP 会话结束：读取或写入失败")
	}
}
