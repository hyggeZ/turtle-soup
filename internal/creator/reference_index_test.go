package creator

import (
	"context"
	"testing"

	"turtle-soup/internal/testfixture"
)

type testVectorizer struct{}

func (testVectorizer) Embed(context.Context, []string) ([][]float64, error) {
	return [][]float64{{1, 0}}, nil
}

func TestReferenceIndexRecallsBeyondKeywordsAndRespectsVisibility(t *testing.T) {
	db := testfixture.Postgres(t)
	ctx := t.Context()
	var owner, id int64
	if err := db.QueryRow(ctx, `INSERT INTO users(username,password_hash) VALUES('catalog_author','unused') RETURNING id`).Scan(&owner); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, `INSERT INTO soups(author_id,title,surface,answer,genre,difficulty,horror)
		VALUES($1,'坏掉的钟','大厅时间慢了五分钟','PRIVATE_ANSWER','本格',3,0) RETURNING id`, owner).Scan(&id); err != nil {
		t.Fatal(err)
	}
	index := ReferenceIndex{DB: db, Space: "fixture"}
	items, err := index.Pending(ctx, 10)
	if err != nil || len(items) != 1 || items[0].Surface != "大厅时间慢了五分钟" {
		t.Fatalf("pending: %+v %v", items, err)
	}
	if count, err := index.Put(ctx, items, [][]float64{{2, 0}}); err != nil || count != 1 {
		t.Fatalf("indexing: %d %v", count, err)
	}
	search := Search{Catalog: PGCatalog{DB: db}, Embedding: testVectorizer{}, Index: index}
	result, err := search.Find(ctx, "计时器停止运转", false)
	if err != nil || len(result.References) != 0 {
		t.Fatalf("keyword fixture unexpectedly matched: %+v %v", result, err)
	}
	result, err = search.Find(ctx, "计时器停止运转", true)
	if err != nil || result.Mode != "hybrid_index" || len(result.References) != 1 || result.References[0].ID != id {
		t.Fatalf("missing vector recall: %+v %v", result, err)
	}
	if _, err := db.Exec(ctx, `UPDATE soups SET version=version+1,surface='钟已经修好' WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	stale, err := index.Nearest(ctx, []float64{1, 0}, 5)
	if err != nil || len(stale) != 0 {
		t.Fatalf("old version leaked: %+v %v", stale, err)
	}
	items, err = index.Pending(ctx, 10)
	if err != nil || len(items) != 1 {
		t.Fatal("edited item must be reindexed", err)
	}
	if _, err := index.Put(ctx, items, [][]float64{{2, 0}}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `UPDATE soups SET hidden_at=now(),hidden_by=$2 WHERE id=$1`, id, owner); err != nil {
		t.Fatal(err)
	}
	result, err = search.Find(ctx, "坏掉的钟", true)
	if err != nil || len(result.References) != 0 {
		t.Fatalf("hidden reference returned: %+v %v", result, err)
	}
}
